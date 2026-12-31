// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func waitForWeakShapeNil(t *testing.T, wp weak.Pointer[heap.Shape], label string) {
	t.Helper()
	for range 20 {
		runtime.GC()
		if wp.Value() == nil {
			return
		}
	}
	t.Errorf("%s was still retained after GC", label)
}

func waitForWeakValueNil(t *testing.T, wp weak.Pointer[heap.Value], label string) {
	t.Helper()
	for range 20 {
		runtime.GC()
		if wp.Value() == nil {
			return
		}
	}
	t.Errorf("%s was still retained after GC", label)
}

func TestGlobalCacheClearsOnNonCacheableMiss(t *testing.T) {
	tests := []struct {
		name   string
		prime  string
		mutate string
		miss   string
	}{
		{
			name: "GetGlobalAbsentTypeof",
			prime: `
				globalThis.g = 1;
				function readG() { return typeof g; }
				if (readG() !== "number") throw new Error("prime failed");
			`,
			mutate: `delete globalThis.g;`,
			miss: `
				if (readG() !== "undefined") throw new Error("miss failed");
			`,
		},
		{
			name: "GetGlobalAccessor",
			prime: `
				globalThis.g = 1;
				function readG() { return g; }
				if (readG() !== 1) throw new Error("prime failed");
			`,
			mutate: `
				delete globalThis.g;
				Object.defineProperty(globalThis, "g", { get() { return 2; }, configurable: true });
			`,
			miss: `
				if (readG() !== 2) throw new Error("miss failed");
			`,
		},
		{
			name: "GetGlobalInherited",
			prime: `
				globalThis.g = 1;
				function readG() { return g; }
				if (readG() !== 1) throw new Error("prime failed");
			`,
			mutate: `
				delete globalThis.g;
				Object.getPrototypeOf(globalThis).g = 3;
			`,
			miss: `
				if (readG() !== 3) throw new Error("miss failed");
			`,
		},
		{
			name: "SetGlobalReadOnly",
			prime: `
				globalThis.g = 1;
				function writeG(v) { g = v; }
				writeG(2);
			`,
			mutate: `
				delete globalThis.g;
				Object.defineProperty(globalThis, "g", { value: 2, writable: false, configurable: true });
			`,
			miss: `
				writeG(3);
				if (globalThis.g !== 2) throw new Error("miss failed");
			`,
		},
		{
			name: "PutGlobalStrictDeleted",
			prime: `
				globalThis.g = 1;
				function writeG(v) { "use strict"; g = v; }
				writeG(2);
			`,
			mutate: `delete globalThis.g;`,
			miss: `
				let threw = false;
				try { writeG(3); } catch (e) { threw = e instanceof ReferenceError; }
				if (!threw) throw new Error("expected ReferenceError");
			`,
		},
		{
			name: "SetGlobalConstThrow",
			prime: `
				globalThis.g = 1;
				function writeG(v) { g = v; }
				writeG(2);
			`,
			mutate: `
				delete globalThis.g;
			`,
			miss: `
				const g = 10;
				let threw = false;
				try { writeG(3); } catch (e) { threw = e instanceof TypeError; }
				if (!threw) throw new Error("expected TypeError");
			`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			evalHelperTestScript(t, cx, "prime.js", tc.prime)
			oldShape := weak.Make(heap.ObjectShape(cx.GlobalObject().Object()))
			evalHelperTestScript(t, cx, "mutate.js", tc.mutate)
			evalHelperTestScript(t, cx, "miss.js", tc.miss)
			waitForWeakShapeNil(t, oldShape, tc.name+" old global shape")
		})
	}
}

func TestDefineFieldKClearsStalePropCache(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fallback string
	}{
		{
			name:     "ExistingKey",
			fallback: `new Sub({ f: 0 });`,
		},
		{
			name:     "ProxyTarget",
			fallback: `new Sub(new Proxy({}, {}));`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			var trackedProto weak.Pointer[heap.Object]
			cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
				if len(args) > 0 && args[0].IsObject() {
					trackedProto = weak.Make(args[0].Object())
				}
				return args[0]
			}), heap.FlagsData)

			evalHelperTestScript(t, cx, "definefield.js", `
				class Base {
					constructor(x) { return x; }
				}
				class Sub extends Base {
					f = 1;
				}
				(function() {
					let p = track({ marker: 1 });
					let o = new Sub(Object.create(p));
					if (o.f !== 1) throw new Error("prime failed");
				})();
			`)
			evalHelperTestScript(t, cx, "fallback.js", tc.fallback)
			waitForWeakNil(t, trackedProto, tc.name+" old field prototype")
		})
	}
}

func TestManyPrivateAccessors(t *testing.T) {
	const count = 200
	var plainSrc strings.Builder
	plainSrc.WriteString("class Plain {\n")
	for i := range count {
		fmt.Fprintf(&plainSrc, "\t#v%d = %d;\n", i, i)
		fmt.Fprintf(&plainSrc, "\tget #a%d() { return this.#v%d; }\n", i, i)
	}
	for i := range count {
		fmt.Fprintf(&plainSrc, "\tset #a%d(x) { this.#v%d = x; }\n", i, i)
	}
	plainSrc.WriteString("\tcheck() {\n\t\tlet sum = 0;\n")
	for i := range count {
		fmt.Fprintf(&plainSrc, "\t\tthis.#a%d = this.#a%d + 1;\n\t\tsum += this.#a%d;\n", i, i, i)
	}
	plainSrc.WriteString("\t\treturn sum;\n\t}\n}\n")
	fmt.Fprintf(&plainSrc, "if (new Plain().check() !== %d) throw new Error('plain mismatch');\n", count*(count+1)/2)

	var decSrc strings.Builder
	decSrc.WriteString("function id(v) { return v; }\n@id class Dec {\n")
	for i := range count {
		fmt.Fprintf(&decSrc, "\t#v%d = %d;\n", i, i)
		fmt.Fprintf(&decSrc, "\tget #a%d() { return this.#v%d; }\n", i, i)
	}
	for i := range count {
		fmt.Fprintf(&decSrc, "\tset #a%d(x) { this.#v%d = x; }\n", i, i)
	}
	decSrc.WriteString("\tcheck() {\n\t\tlet sum = 0;\n")
	for i := range count {
		fmt.Fprintf(&decSrc, "\t\tthis.#a%d = this.#a%d + 1;\n\t\tsum += this.#a%d;\n", i, i, i)
	}
	decSrc.WriteString("\t\treturn sum;\n\t}\n}\n")
	fmt.Fprintf(&decSrc, "if (new Dec().check() !== %d) throw new Error('decorated mismatch');\n", count*(count+1)/2)

	for _, tc := range []struct {
		name string
		src  string
	}{
		{name: "PlainClass", src: plainSrc.String()},
		{name: "DecoratedClass", src: decSrc.String()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			evalHelperTestScript(t, cx, tc.name+".js", tc.src)
		})
	}
}

func TestCopyDataPropertiesManyExcluded(t *testing.T) {
	const excluded = 200
	const total = 250
	var src strings.Builder
	src.WriteString("const symSkip = Symbol('skip');\nconst symKeep = Symbol('keep');\n")
	src.WriteString("const obj = { [symSkip]: -1, [symKeep]: 999, 0: 100, 1: 101 };\n")
	for i := range total {
		fmt.Fprintf(&src, "obj.k%d = %d;\n", i, i)
	}
	src.WriteString("const { [symSkip]: _s, 0: _z, ")
	for i := range excluded {
		fmt.Fprintf(&src, "k%d: _k%d, ", i, i)
	}
	src.WriteString("...rest } = obj;\n")
	src.WriteString("if (rest[symSkip] !== undefined || rest[symKeep] !== 999) throw new Error('symbol mismatch');\n")
	src.WriteString("if (rest[0] !== undefined || rest[1] !== 101) throw new Error('index mismatch');\n")
	fmt.Fprintf(&src, "for (let i = 0; i < %d; i++) { if ('k' + i in rest) throw new Error('excluded key kept: ' + i); }\n", excluded)
	fmt.Fprintf(&src, "for (let i = %d; i < %d; i++) { if (rest['k' + i] !== i) throw new Error('kept key mismatch: ' + i); }\n", excluded, total)

	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "rest.js", src.String())
}

func TestRealmPartCachesDoNotRetainStaleEntries(t *testing.T) {
	t.Run("ArrayIter", func(t *testing.T) {
		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "setup.js", `
			const customProto = {};
			for (let i = 0; i < 100; i++) customProto["k" + i] = i;
			customProto[Symbol.iterator] = function() {
				return { next() { return { done: true, value: undefined }; } };
			};
			Object.setPrototypeOf(Array.prototype, customProto);
			delete Array.prototype[Symbol.iterator];
			for (const x of [1, 2]) {}
			globalThis.__customProto = customProto;
		`)
		customProto := cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("__customProto")).Object()
		oldShape := weak.Make(heap.ObjectShape(customProto))
		evalHelperTestScript(t, cx, "shrink.js", `
			const p = globalThis.__customProto;
			for (let i = 0; i < 100; i++) delete p["k" + i];
			delete globalThis.__customProto;
		`)
		customProto = nil
		waitForWeakShapeNil(t, oldShape, "arrayIter old prototype shape")
	})

	t.Run("ArrayCtor", func(t *testing.T) {
		cx := newTestContext(t)
		var foreignWeak weak.Pointer[heap.Object]
		func() {
			other := cx.CreateRealm(func(*engine.ExecutionContext) {})
			foreignObj := other.NewOrdinaryObject()
			foreignWeak = weak.Make(foreignObj)
			cx.Define(cx.GlobalObject().Object(), cx.Intern("__foreign"), heap.RawObjectValue(foreignObj), heap.FlagsData)
		}()
		evalHelperTestScript(t, cx, "arrayctor.js", `
			[1, 2].slice();
			Object.setPrototypeOf(Array, globalThis.__foreign);
			Object.setPrototypeOf(Array, Function.prototype);
			delete globalThis.__foreign;
		`)
		waitForWeakNil(t, foreignWeak, "arrayCtor foreign prototype")
	})

	t.Run("RegExpOriginals", func(t *testing.T) {
		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "setup.js", `
			for (let i = 0; i < 100; i++) RegExp.prototype["k" + i] = i;
			/a/.exec("a");
		`)
		reProto := cx.Intrinsic(heap.IntrinsicRegExpPrototype)
		oldShape := weak.Make(heap.ObjectShape(reProto))
		evalHelperTestScript(t, cx, "shrink.js", `
			delete RegExp.prototype.flags;
			/a/.exec("a");
			for (let i = 0; i < 100; i++) delete RegExp.prototype["k" + i];
		`)
		reProto = nil
		waitForWeakShapeNil(t, oldShape, "regExpOriginals old prototype shape")
	})
}

func TestCrossRealmICPruning(t *testing.T) {
	attachForeign := func(cx *engine.ExecutionContext) weak.Pointer[heap.Object] {
		other := cx.CreateRealm(func(*engine.ExecutionContext) {})
		foreignObj := other.NewOrdinaryObject()
		cx.Define(cx.GlobalObject().Object(), cx.Intern("__foreign"), heap.RawObjectValue(foreignObj), heap.FlagsData)
		return weak.Make(foreignObj)
	}

	t.Run("NonProtoSetPrototypeOf", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "nonproto.js", `
			(function() {
				function makeGetter() { return 42; }
				const proto = {};
				Object.defineProperty(proto, "v", { get: makeGetter, configurable: true });
				const obj = Object.create(proto);
				function readV(x) { return x.v; }
				if (readV(obj) !== 42) throw new Error("prime failed");
				// makeGetter is not marked objIsProto, yet is cached in CacheGetter.holder.
				Object.setPrototypeOf(makeGetter, globalThis.__foreign);
				delete globalThis.__foreign;
				Object.setPrototypeOf(makeGetter, Function.prototype);
				// Re-run readV after cross-realm epoch bump so PruneInlineCaches runs.
				if (readV(obj) !== 42) throw new Error("post failed");
			})();
		`)
		waitForWeakNil(t, foreignWeak, "non-proto CacheGetter holder foreign prototype")
	})

	t.Run("GetNamedNullishPrunesCache", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "nullish.js", `
			function readX(o) { return o.x; }
			(function() {
				const p = {};
				const o = Object.create(p);
				o.x = 1;
				if (readX(o) !== 1) throw new Error("prime failed");
				Object.setPrototypeOf(p, globalThis.__foreign);
				delete globalThis.__foreign;
			})();
			let threw = false;
			try { readX(null); } catch (e) { threw = e instanceof TypeError; }
			if (!threw) throw new Error("expected TypeError");
		`)
		waitForWeakNil(t, foreignWeak, "getNamed nullish stale foreign prototype")
	})

	t.Run("PlainReturnPrunesCaller", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "plainreturn.js", `
			(function() {
				let p = {};
				let obj = Object.create(p);
				obj.x = 7;
				function mutate() {
					Object.setPrototypeOf(p, globalThis.__foreign);
					delete globalThis.__foreign;
					p = null;
					obj = null;
					return 1;
				}
				function outer(x, doMutate) {
					let s = 0;
					if (x) s += x.x;
					if (doMutate) s += mutate();
					return s;
				}
				for (let i = 0; i < 10; i++) outer(obj, false);
				outer(obj, true);
				globalThis.__outer = outer;
			})();
			globalThis.__outer(null, false);
			delete globalThis.__outer;
		`)
		waitForWeakNil(t, foreignWeak, "plainReturn caller stale foreign prototype")
	})

	t.Run("SimpleAndForwardCtorAndAfterSimpleNew", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "ctor.js", `
			function Simple(a, b) { this.a = a; this.b = b; }
			function Fwd() { this.init.apply(this, arguments); }
			Fwd.prototype.init = function(a, b) { this.a = a; this.b = b; };
			function makeSimple(a, b) { return new Simple(a, b); }
			function makeFwd(a, b) { return new Fwd(a, b); }
			for (let i = 0; i < 5; i++) {
				makeSimple(1, 2);
				makeFwd(3, 4);
			}
			Object.setPrototypeOf(Fwd.prototype.init, globalThis.__foreign);
			delete globalThis.__foreign;
			Object.setPrototypeOf(Fwd.prototype.init, Function.prototype);
			makeSimple(5, 6);
			makeFwd(7, 8);
		`)
		waitForWeakNil(t, foreignWeak, "forwardCtor target foreign prototype")
	})

	t.Run("SameRealmProxyWrappingForeignTarget", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "proxyproto.js", `
			function readX(o) { return o.x; }
			(function() {
				const proxy = new Proxy(globalThis.__foreign, {});
				delete globalThis.__foreign;
				const o = Object.create(proxy);
				o.x = 99;
				if (readX(o) !== 99) throw new Error("prime failed");
			})();
		`)
		waitForWeakNil(t, foreignWeak, "same-realm proxy wrapping foreign target")
	})

	t.Run("ReturnedProperty", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "returnedprop.js", `
			function getHit() { return this.hit; }
			function callGetHit(o) { return o.getHit(); }
			const mainObj = { hit: 1, getHit };
			for (let i = 0; i < 5; i++) {
				if (callGetHit(mainObj) !== 1) throw new Error("prime own failed");
			}
			(function() {
				const proto = { hit: 2, getHit };
				const child = Object.create(proto);
				if (getHit.call(child) !== 2) throw new Error("prime proto failed");
				Object.setPrototypeOf(proto, globalThis.__foreign);
				delete globalThis.__foreign;
			})();
			if (callGetHit(mainObj) !== 1) throw new Error("post-prune call failed");
		`)
		getHitCode := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("getHit")).Object()).Code()
		if getHitCode.ReturnedProperty() == nil || getHitCode.LeafKind() != heap.LeafThisProp {
			t.Fatalf("getHit shortcuts = (ReturnedProperty=%v, LeafKind=%v), want non-nil and LeafThisProp", getHitCode.ReturnedProperty() != nil, getHitCode.LeafKind())
		}
		if got, want := getHitCode.CrossRealmEpoch(), heap.SpaceCrossRealmProtoEpoch(engine.RealmPartOf(cx).Space); got != want {
			t.Errorf("getHit CrossRealmEpoch = %d, want %d", got, want)
		}
		waitForWeakNil(t, foreignWeak, "ReturnedProperty stale CacheProto foreign prototype")
		if engine.ValidateExec {
			callFn := cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("callGetHit"))
			var counts engine.TierStepCounts
			engine.TraceTierSteps(callFn, &counts)
			evalHelperTestScript(t, cx, "returnedprop_fast.js", `
				for (let i = 0; i < 5; i++) {
					if (callGetHit(mainObj) !== 1) throw new Error("fast call failed");
				}
			`)
			if counts.Fast == 0 || counts.Slow != 0 {
				t.Errorf("callGetHit tier steps after prune = %+v, want Fast > 0 and Slow == 0", counts)
			}
		}
	})

	t.Run("SimpleNewWrapperTargetCtor", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "script1.js", `
			function makeTarget(x) { return new Target(x); }
		`)
		evalHelperTestScript(t, cx, "script2.js", `
			function TargetA(x) { this.x = x; }
			function TargetB(x) { this.x = x; }
			TargetB.prototype = TargetA.prototype;
			let Target = TargetA;
			(function() {
				const oldProto = {};
				TargetB.call(Object.create(oldProto), 1);
				makeTarget(1);
				makeTarget(2);
				Object.setPrototypeOf(oldProto, globalThis.__foreign);
				delete globalThis.__foreign;
			})();
			// Re-warm makeTarget on TargetA so makeTarget's CrossRealmEpoch is current while
			// TargetB's remains stale.
			makeTarget(3);
			makeTarget(4);
			Target = TargetB;
			if (makeTarget(5).x !== 5) throw new Error("TargetB call failed");
		`)
		waitForWeakNil(t, foreignWeak, "SimpleNewWrapper wrapped SimpleCtor foreign prototype")
	})
}

func TestSlotReallocICDoesNotPinOldBacking(t *testing.T) {
	t.Run("CacheProto", func(t *testing.T) {
		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "setup.js", `
			const proto = {};
			for (let i = 0; i < 100; i++) proto["k" + i] = i;
			proto.hit = 42;
			const child = Object.create(proto);
			function readHit(o) { return o.hit; }
			for (let i = 0; i < 10; i++) {
				if (readHit(child) !== 42) throw new Error("prime failed");
			}
			globalThis.__protoObj = proto;
			globalThis.__child = child;
		`)
		protoObj := cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("__protoObj")).Object()
		oldShape := weak.Make(heap.ObjectShape(protoObj))
		evalHelperTestScript(t, cx, "shrink.js", `
			const p = globalThis.__protoObj;
			for (let i = 0; i < 100; i++) delete p["k" + i];
			// Re-run readHit so PruneInlineCaches runs on the slot-realloc epoch bump.
			if (readHit(globalThis.__child) !== 42) throw new Error("post failed");
		`)
		protoObj = nil
		waitForWeakShapeNil(t, oldShape, "CacheProto old prototype shape")
	})

	t.Run("GlobalCache", func(t *testing.T) {
		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "setup.js", `
			for (let i = 0; i < 100; i++) globalThis["gk" + i] = i;
			globalThis.gKeep = 77;
			function readGKeep() { return gKeep; }
			for (let i = 0; i < 10; i++) {
				if (readGKeep() !== 77) throw new Error("prime failed");
			}
		`)
		oldShape := weak.Make(heap.ObjectShape(cx.GlobalObject().Object()))
		evalHelperTestScript(t, cx, "shrink.js", `
			for (let i = 0; i < 100; i++) delete globalThis["gk" + i];
			if (readGKeep() !== 77) throw new Error("post failed");
		`)
		waitForWeakShapeNil(t, oldShape, "GlobalCache old global shape")
	})

	t.Run("SimpleNewWrapperGlobalLex", func(t *testing.T) {
		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "script1.js", `
			function makeTarget(x) { return new Target(x); }
		`)
		evalHelperTestScript(t, cx, "script2.js", `
			let Target = function OldCtor(x) { this.x = x; };
			if (makeTarget(1).x !== 1) throw new Error("warm 1 failed");
			if (makeTarget(2).x !== 2) throw new Error("warm 2 failed");
		`)
		lexBacking := weak.Make(heap.ObjectRaw(heap.RealmGlobalLex(engine.RealmPartOf(cx))).SlotRef(0))
		var script3 strings.Builder
		for i := range 64 {
			fmt.Fprintf(&script3, "let g%d = %d;\n", i, i)
		}
		script3.WriteString(`
			if (makeTarget(3).x !== 3) throw new Error("post-realloc failed");
		`)
		evalHelperTestScript(t, cx, "script3.js", script3.String())
		waitForWeakValueNil(t, lexBacking, "SimpleNewWrapper discarded globalLex slot backing")
	})
}

func TestConstructorFastPathsLazyMaterializeEpochSync(t *testing.T) {
	t.Run("SimpleCtor", func(t *testing.T) {
		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "simple_lazy.js", `
			function Simple(x) { this.prototype = x; }
			Simple.prototype = () => {};
			const o1 = new Simple(10);
			const o2 = new Simple(20);
			if (o1.prototype !== 10 || o2.prototype !== 20) throw new Error("SimpleCtor mismatch");
		`)
		fnCode := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("Simple")).Object()).Code()
		if got, want := fnCode.CrossRealmEpoch(), heap.SpaceCrossRealmProtoEpoch(engine.RealmPartOf(cx).Space); got != want {
			t.Errorf("Simple CrossRealmEpoch = %d, want %d", got, want)
		}
	})

	t.Run("ForwardCtorSimpleTarget", func(t *testing.T) {
		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "fwd_simple_lazy.js", `
			function FwdSimple() { this.init.apply(this, arguments); }
			function initSimple(x) { this.prototype = x; }
			const lazy = () => {};
			FwdSimple.prototype = Object.create(lazy);
			FwdSimple.prototype.init = initSimple;
			const o1 = new FwdSimple(30);
			const o2 = new FwdSimple(40);
			if (o1.prototype !== 30 || o2.prototype !== 40) throw new Error("ForwardCtor simple mismatch");
		`)
		fnCode := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("FwdSimple")).Object()).Code()
		tCode := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("initSimple")).Object()).Code()
		want := heap.SpaceCrossRealmProtoEpoch(engine.RealmPartOf(cx).Space)
		if got := fnCode.CrossRealmEpoch(); got != want {
			t.Errorf("FwdSimple CrossRealmEpoch = %d, want %d", got, want)
		}
		if got := tCode.CrossRealmEpoch(); got != want {
			t.Errorf("initSimple CrossRealmEpoch = %d, want %d", got, want)
		}
	})

	t.Run("ForwardCtorInlineFrames", func(t *testing.T) {
		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "fwd_frames_lazy.js", `
			function FwdFrames() { this.prototype.apply(this, arguments); }
			function initFrames(x) { if (x) this.v = x + 1; }
			const lazy = () => {};
			Object.setPrototypeOf(lazy, { prototype: initFrames });
			FwdFrames.prototype = lazy;
			const o1 = new FwdFrames(41);
			const o2 = new FwdFrames(99);
			if (o1.v !== 42 || o2.v !== 100) throw new Error("ForwardCtor frames mismatch");
		`)
		fnCode := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("FwdFrames")).Object()).Code()
		tCode := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("initFrames")).Object()).Code()
		want := heap.SpaceCrossRealmProtoEpoch(engine.RealmPartOf(cx).Space)
		if got := fnCode.CrossRealmEpoch(); got != want {
			t.Errorf("FwdFrames CrossRealmEpoch = %d, want %d", got, want)
		}
		if got := tCode.CrossRealmEpoch(); got != want {
			t.Errorf("initFrames CrossRealmEpoch = %d, want %d", got, want)
		}
	})

	t.Run("SimpleNewWrapper", func(t *testing.T) {
		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "wrap_lazy1.js", `
			function makeWrap(x) { return new WrapCtor(x); }
		`)
		evalHelperTestScript(t, cx, "wrap_lazy2.js", `
			function WrapA(x) { this.a = x; }
			function WrapB(x) { this.prototype = x; }
			const lazy = () => {};
			WrapA.prototype = lazy;
			WrapB.prototype = lazy;
			let WrapCtor = WrapA;
			if (makeWrap(1).a !== 1 || makeWrap(2).a !== 2) throw new Error("WrapA warm failed");
			WrapCtor = WrapB;
			if (makeWrap(5).prototype !== 5 || makeWrap(6).prototype !== 6) throw new Error("WrapB call failed");
		`)
		wrapCode := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("makeWrap")).Object()).Code()
		bCode := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("WrapB")).Object()).Code()
		want := heap.SpaceCrossRealmProtoEpoch(engine.RealmPartOf(cx).Space)
		if got := wrapCode.CrossRealmEpoch(); got != want {
			t.Errorf("makeWrap CrossRealmEpoch = %d, want %d", got, want)
		}
		if got := bCode.CrossRealmEpoch(); got != want {
			t.Errorf("WrapB CrossRealmEpoch = %d, want %d", got, want)
		}
	})
}

func TestClassElementCacheCrossRealmRetention(t *testing.T) {
	attachForeign := func(cx *engine.ExecutionContext) weak.Pointer[heap.Object] {
		other := cx.CreateRealm(func(*engine.ExecutionContext) {})
		foreignObj := other.NewOrdinaryObject()
		cx.Define(cx.GlobalObject().Object(), cx.Intern("__foreign"), heap.RawObjectValue(foreignObj), heap.FlagsData)
		return weak.Make(foreignObj)
	}

	tests := []struct {
		name string
		src  string
	}{
		{
			name: "EarlyReturnBeforeSuper",
			src: `
				class Base {
					constructor(x) { return x; }
				}
				class Sub extends Base {
					constructor(x, early) {
						if (early) return {};
						super(x);
					}
					f = 1;
				}
				(function() {
					const p = {};
					const o = new Sub(Object.create(p), false);
					if (o.f !== 1) throw new Error("prime failed");
					Object.setPrototypeOf(p, globalThis.__foreign);
					delete globalThis.__foreign;
				})();
				new Sub(null, true);
			`,
		},
		{
			name: "BaseCtorThrows",
			src: `
				class Base {
					constructor(x, fail) {
						if (fail) throw new Error("base boom");
						return x;
					}
				}
				class Sub extends Base {
					f = 1;
				}
				(function() {
					const p = {};
					const o = new Sub(Object.create(p), false);
					if (o.f !== 1) throw new Error("prime failed");
					Object.setPrototypeOf(p, globalThis.__foreign);
					delete globalThis.__foreign;
				})();
				try { new Sub(null, true); } catch {}
			`,
		},
		{
			name: "EarlierFieldThrows",
			src: `
				let shouldThrow = false;
				class Base {
					constructor(x) { return x; }
				}
				class Sub extends Base {
					a = (() => { if (shouldThrow) throw new Error("field boom"); return 1; })();
					b = 2;
				}
				(function() {
					const p = {};
					const o = new Sub(Object.create(p));
					if (o.b !== 2) throw new Error("prime failed");
					Object.setPrototypeOf(p, globalThis.__foreign);
					delete globalThis.__foreign;
				})();
				shouldThrow = true;
				try { new Sub({}); } catch {}
			`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			foreignWeak := attachForeign(cx)
			evalHelperTestScript(t, cx, tc.name+".js", tc.src)
			waitForWeakNil(t, foreignWeak, tc.name+" ClassElement.Cache foreign prototype")
		})
	}
}

func TestCrossRealmICExclusionForShadowRealmWrappedAndBoundProxy(t *testing.T) {
	t.Run("ShadowRealmInstance", func(t *testing.T) {
		cx := newTestContext(t)
		var srWeak weak.Pointer[heap.Object]
		cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 && args[0].IsObject() {
				srWeak = weak.Make(args[0].Object())
			}
			return args[0]
		}), heap.FlagsData)
		evalHelperTestScript(t, cx, "sr_ic.js", `
			function readX(o) { return o.x; }
			(function() {
				const sr = track(new ShadowRealm());
				const o = Object.create(sr);
				o.x = 7;
				if (readX(o) !== 7) throw new Error("prime failed");
			})();
		`)
		waitForWeakNil(t, srWeak, "ShadowRealm instance cached in inline cache")
	})

	t.Run("WrappedFunction", func(t *testing.T) {
		cx := newTestContext(t)
		var wfWeak weak.Pointer[heap.Object]
		cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 && args[0].IsObject() {
				wfWeak = weak.Make(args[0].Object())
			}
			return args[0]
		}), heap.FlagsData)
		evalHelperTestScript(t, cx, "wrapped_ic.js", `
			function readV(o) { return o.v; }
			function readX(o) { return o.x; }
			(function() {
				const sr = new ShadowRealm();
				const wf = track(sr.evaluate("() => 42"));
				const proto = {};
				Object.defineProperty(proto, "v", { get: wf, configurable: true });
				try { readV(Object.create(proto)); } catch {}
				const o = Object.create(wf);
				o.x = 9;
				if (readX(o) !== 9) throw new Error("proto prime failed");
			})();
		`)
		waitForWeakNil(t, wfWeak, "ShadowRealm wrapped function cached in inline cache")
	})

	t.Run("BoundProxyForeignFunction", func(t *testing.T) {
		cx := newTestContext(t)
		var foreignWeak weak.Pointer[heap.Object]
		func() {
			other := cx.CreateRealm(func(*engine.ExecutionContext) {})
			foreignFn := other.NewFunction("foreign", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				return heap.Number(123)
			})
			foreignWeak = weak.Make(foreignFn.Object())
			cx.Define(cx.GlobalObject().Object(), cx.Intern("__foreignFn"), foreignFn, heap.FlagsData)
		}()
		evalHelperTestScript(t, cx, "bound_proxy_ic.js", `
			function readV(o) { return o.v; }
			function readX(o) { return o.x; }
			(function() {
				const proxy = new Proxy(globalThis.__foreignFn, {
					getPrototypeOf() { return Function.prototype; },
				});
				delete globalThis.__foreignFn;
				const bound = Function.prototype.bind.call(proxy, null);
				const proto = {};
				Object.defineProperty(proto, "v", { get: bound, configurable: true });
				if (readV(Object.create(proto)) !== 123) throw new Error("getter prime failed");
				const o = Object.create(bound);
				o.x = 11;
				if (readX(o) !== 11) throw new Error("proto prime failed");
			})();
		`)
		waitForWeakNil(t, foreignWeak, "bound Proxy(foreignFn) cached in inline cache")
	})
}

func TestExecQuietDeleteSyncsEpochAndRecoversFastPath(t *testing.T) {
	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "quiet_delete_setup.js", `
		const proto = {};
		for (let i = 0; i < 100; i++) proto["k" + i] = i;
		proto.hit = 55;
		const child = Object.create(proto);
		function helper(x) { return x + 1; }
		function run(o, p, doDelete) {
			let v = o.hit;
			if (doDelete) {
				for (let i = 0; i < 100; i++) {
					delete p["k" + i];
				}
			}
			return helper(v);
		}
		for (let i = 0; i < 5; i++) {
			if (run(child, proto, false) !== 56) throw new Error("warm failed");
		}
		globalThis.__protoObj = proto;
		globalThis.__child = child;
	`)
	protoObj := cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("__protoObj")).Object()
	oldBacking := weak.Make(heap.ObjectRaw(protoObj).SlotRef(0))
	protoObj = nil

	evalHelperTestScript(t, cx, "quiet_delete_run.js", `
		if (run(globalThis.__child, globalThis.__protoObj, true) !== 56) throw new Error("delete run failed");
	`)

	runCode := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("run")).Object()).Code()
	if got, want := runCode.CrossRealmEpoch(), heap.SpaceCrossRealmProtoEpoch(engine.RealmPartOf(cx).Space); got != want {
		t.Errorf("run CrossRealmEpoch = %d, want %d", got, want)
	}
	waitForWeakValueNil(t, oldBacking, "execQuiet delete discarded prototype slot backing")

	if engine.ValidateExec {
		runFn := cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("run"))
		var counts engine.TierStepCounts
		engine.TraceTierSteps(runFn, &counts)
		evalHelperTestScript(t, cx, "quiet_delete_fast.js", `
			for (let i = 0; i < 5; i++) {
				if (run(globalThis.__child, globalThis.__protoObj, false) !== 56) throw new Error("fast run failed");
			}
		`)
		if counts.Fast == 0 || counts.Slow != 0 {
			t.Errorf("run tier steps after execQuiet delete = %+v, want Fast > 0 and Slow == 0", counts)
		}
	}
}

func TestSharedFuncProtoClassFieldsCrossRealmPruning(t *testing.T) {
	attachForeign := func(cx *engine.ExecutionContext) weak.Pointer[heap.Object] {
		other := cx.CreateRealm(func(*engine.ExecutionContext) {})
		foreignObj := other.NewOrdinaryObject()
		cx.Define(cx.GlobalObject().Object(), cx.Intern("__foreign"), heap.RawObjectValue(foreignObj), heap.FlagsData)
		return weak.Make(foreignObj)
	}

	t.Run("SiblingClassClosure", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "shared_class_fields.js", `
			class Base {
				constructor(x) { return x; }
			}
			function makeSub(val) {
				return class Sub extends Base {
					f = val;
				};
			}
			const Sub1 = makeSub(1);
			const Sub2 = makeSub(2);
			(function() {
				const p = {};
				const o = new Sub1(Object.create(p));
				if (o.f !== 1) throw new Error("Sub1 prime failed");
				Object.setPrototypeOf(p, globalThis.__foreign);
				delete globalThis.__foreign;
			})();
			// Running Sub2 syncs the shared FuncProto and prunes Sub1's classFields cache too.
			const o2 = new Sub2({});
			if (o2.f !== 2) throw new Error("Sub2 failed");
		`)
		waitForWeakNil(t, foreignWeak, "shared FuncProto sibling classFields foreign prototype")
	})

	t.Run("SyncedFieldsWithoutReenteringFuncProto", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "synced_fields_direct.js", `
			class Base {
				constructor(x) { return x; }
			}
			class Sub extends Base {
				f = 1;
			}
			globalThis.__Sub = Sub;
			(function() {
				const p = {};
				const o = new Sub(Object.create(p));
				if (o.f !== 1) throw new Error("prime failed");
				Object.setPrototypeOf(p, globalThis.__foreign);
				delete globalThis.__foreign;
			})();
		`)
		subObj := cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("__Sub")).Object()
		// Calling SyncedFields directly prunes ClassElement.Cache even without re-entering Sub's FuncProto.
		_, _ = heap.ObjectFn(subObj).SyncedFields()
		waitForWeakNil(t, foreignWeak, "direct SyncedFields ClassElement.Cache foreign prototype")
	})
}

func TestFuncProtoAccessorsSelfSyncCrossRealmEpoch(t *testing.T) {
	attachForeign := func(cx *engine.ExecutionContext) weak.Pointer[heap.Object] {
		other := cx.CreateRealm(func(*engine.ExecutionContext) {})
		foreignObj := other.NewOrdinaryObject()
		cx.Define(cx.GlobalObject().Object(), cx.Intern("__foreign"), heap.RawObjectValue(foreignObj), heap.FlagsData)
		return weak.Make(foreignObj)
	}

	t.Run("SimpleCtor", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "selfsync_simplector.js", `
			function Simple(x) { this.x = x; }
			(function() {
				const p = {};
				Simple.prototype = p;
				const o = new Simple(1);
				if (o.x !== 1) throw new Error("prime failed");
				Object.setPrototypeOf(p, globalThis.__foreign);
				delete globalThis.__foreign;
				Simple.prototype = {};
			})();
		`)
		fp := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("Simple")).Object()).Code()
		if fp.SimpleCtor() == nil {
			t.Fatal("Simple: expected SimpleCtor() != nil")
		}
		if got, want := fp.CrossRealmEpoch(), heap.SpaceCrossRealmProtoEpoch(engine.RealmPartOf(cx).Space); got != want {
			t.Errorf("Simple CrossRealmEpoch = %d, want %d", got, want)
		}
		waitForWeakNil(t, foreignWeak, "SimpleCtor self-sync foreign prototype")
	})

	t.Run("ForwardCtor", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "selfsync_fwdctor.js", `
			function Fwd() { this.init.apply(this, arguments); }
			Fwd.prototype.init = function(x) { this.x = x; };
			if (new Fwd(1).x !== 1) throw new Error("prime failed");
			Object.setPrototypeOf(Fwd.prototype.init, globalThis.__foreign);
			delete globalThis.__foreign;
			Object.setPrototypeOf(Fwd.prototype.init, Function.prototype);
		`)
		fp := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("Fwd")).Object()).Code()
		if fp.ForwardCtor() == nil {
			t.Fatal("Fwd: expected ForwardCtor() != nil")
		}
		if got, want := fp.CrossRealmEpoch(), heap.SpaceCrossRealmProtoEpoch(engine.RealmPartOf(cx).Space); got != want {
			t.Errorf("Fwd CrossRealmEpoch = %d, want %d", got, want)
		}
		waitForWeakNil(t, foreignWeak, "ForwardCtor self-sync foreign prototype")
	})

	t.Run("SimpleNewWrapper", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "selfsync_wrapper.js", `
			function makeBox(x) { return new Box(x); }
			function Box(x) { this.x = x; }
			(function() {
				const p = {};
				Box.prototype = p;
				if (makeBox(1).x !== 1) throw new Error("prime failed");
				Object.setPrototypeOf(p, globalThis.__foreign);
				delete globalThis.__foreign;
				Box.prototype = {};
			})();
		`)
		fp := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("makeBox")).Object()).Code()
		if fp.SimpleNewWrapper() == nil {
			t.Fatal("makeBox: expected SimpleNewWrapper() != nil")
		}
		if got, want := fp.CrossRealmEpoch(), heap.SpaceCrossRealmProtoEpoch(engine.RealmPartOf(cx).Space); got != want {
			t.Errorf("makeBox CrossRealmEpoch = %d, want %d", got, want)
		}
		waitForWeakNil(t, foreignWeak, "SimpleNewWrapper self-sync foreign prototype")
	})

	t.Run("LeafAndReturnedProperty", func(t *testing.T) {
		cx := newTestContext(t)
		foreignWeak := attachForeign(cx)
		evalHelperTestScript(t, cx, "selfsync_leaf.js", `
			function getHit() { return this.hit; }
			(function() {
				const proto = { hit: 2 };
				const child = Object.create(proto);
				if (getHit.call(child) !== 2) throw new Error("prime failed");
				Object.setPrototypeOf(proto, globalThis.__foreign);
				delete globalThis.__foreign;
			})();
		`)
		fp := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("getHit")).Object()).Code()
		if fp.Leaf() == nil || fp.ReturnedProperty() == nil {
			t.Fatal("getHit: expected Leaf() != nil and ReturnedProperty() != nil")
		}
		if got, want := fp.CrossRealmEpoch(), heap.SpaceCrossRealmProtoEpoch(engine.RealmPartOf(cx).Space); got != want {
			t.Errorf("getHit CrossRealmEpoch = %d, want %d", got, want)
		}
		waitForWeakNil(t, foreignWeak, "Leaf/ReturnedProperty self-sync foreign prototype")
	})
}

func TestFuncProtoFieldCachesPrivateOnlyAndShading(t *testing.T) {
	t.Run("PrivateOnlyDoesNotRegisterFieldCaches", func(t *testing.T) {
		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "private_only_classes.js", `
			function makePrivateClass() {
				return class {
					#x = 1;
					#m() { return this.#x; }
					get #a() { return this.#x; }
					run() { return this.#m() + this.#a; }
				};
			}
			let last;
			for (let i = 0; i < 64; i++) {
				const C = makePrivateClass();
				if (new C().run() !== 2) throw new Error("unexpected result");
				last = C;
			}
			globalThis.__lastPrivateClass = last;
		`)
		cls := cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("__lastPrivateClass")).Object()
		fp := heap.ObjectFn(cls).Code()
		if got := fp.FieldCachesActive(); got != 0 {
			t.Errorf("private-only class FuncProto.FieldCachesActive() = %d, want 0", got)
		}
	})

	t.Run("ComputedSymbolAndInitializerReleasedAcrossEpochBumps", func(t *testing.T) {
		cx := newTestContext(t)
		var symWeaks []weak.Pointer[heap.Object]
		var bigWeaks []weak.Pointer[heap.Object]
		cx.Define(cx.GlobalObject().Object(), cx.Intern("trackSym"), cx.NewFunction("trackSym", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 {
				symWeaks = append(symWeaks, weak.Make(heap.ValueRawObject(args[0])))
			}
			return args[0]
		}), heap.FlagsData)
		cx.Define(cx.GlobalObject().Object(), cx.Intern("trackObj"), cx.NewFunction("trackObj", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 && args[0].IsObject() {
				bigWeaks = append(bigWeaks, weak.Make(args[0].Object()))
			}
			return args[0]
		}), heap.FlagsData)
		evalHelperTestScript(t, cx, "computed_field_shading.js", `
			function makeClass() {
				const sym = trackSym(Symbol("k"));
				const big = trackObj({ payload: 42 });
				return class {
					[sym] = () => big.payload;
				};
			}
			(function() {
				for (let i = 0; i < 32; i++) {
					const C = makeClass();
					new C();
					const o = {};
					Object.setPrototypeOf(o, new Proxy({}, {}));
				}
			})();
			// Keep makeClass and one final class alive while earlier classes are dead.
			const keep = makeClass();
			new keep();
		`)
		// All but the last kept class's Symbol and captured object must be collectible.
		if len(symWeaks) < 2 || len(bigWeaks) < 2 {
			t.Fatalf("expected tracked symbols/objects, got %d/%d", len(symWeaks), len(bigWeaks))
		}
		waitForWeakNil(t, symWeaks[0], "dead class computed Symbol key")
		waitForWeakNil(t, bigWeaks[0], "dead class field-initializer closure capture")
	})

	t.Run("CrossRealmRetentionWithinSameGCEpoch", func(t *testing.T) {
		oldGC := debug.SetGCPercent(-1)
		defer debug.SetGCPercent(oldGC)
		runtime.GC()

		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "field_caches_f11.js", `
			function makeClass() {
				return class {
					x = 1;
				};
			}
			globalThis.__C1 = makeClass();
			globalThis.__C2 = makeClass();
			new __C1();
		`)

		// First cross-realm epoch bump prunes fieldCaches within the current GC epoch.
		evalHelperTestScript(t, cx, "bump1.js", `
			Object.setPrototypeOf({}, new Proxy({}, {}));
			new __C1();
		`)

		// In the same GC epoch, populate C2's public-field IC with a foreign-realm prototype,
		// then trigger a second cross-realm epoch bump via C1 without calling C2 again.
		wForeignProto := func() weak.Pointer[heap.Object] {
			child := cx.CreateRealm(builtin.Install)
			foreignCtor := evalHelperTestScript(t, child, "foreign_ctor.js", `
				function ForeignCtor() {}
				ForeignCtor;
			`)
			foreignProto := evalHelperTestScript(t, child, "foreign_proto.js", `ForeignCtor.prototype`).Object()
			cx.Define(cx.GlobalObject().Object(), cx.Intern("__foreignCtor"), foreignCtor, heap.FlagsData)
			evalHelperTestScript(t, cx, "populate_foreign_ic.js", `
				Reflect.construct(__C2, [], __foreignCtor);
				delete globalThis.__foreignCtor;
			`)
			return weak.Make(foreignProto)
		}()

		// Trigger PruneInlineCaches on the shared FuncProto in the same GC epoch.
		evalHelperTestScript(t, cx, "bump2.js", `
			Object.setPrototypeOf({}, new Proxy({}, {}));
			new __C1();
		`)

		debug.SetGCPercent(oldGC)

		// Do not trigger another crossRealmProtoEpoch bump; C2's foreign-realm IC entry must
		// already have been evicted by bump2 so the foreign prototype is collected.
		waitForWeakNil(t, wForeignProto, "foreign-realm prototype cached in class fieldCaches within same GC epoch")
		runtime.KeepAlive(cx)
	})

	t.Run("UninstantiatedPublicFieldClassDoesNotRegisterFieldCaches", func(t *testing.T) {
		cx := newTestContext(t)
		evalHelperTestScript(t, cx, "uninstantiated_public_fields.js", `
			function makeClass() {
				return class {
					x = 1;
				};
			}
			let last;
			for (let i = 0; i < 64; i++) {
				last = makeClass();
			}
			globalThis.__uninstantiatedClass = last;
		`)
		cls := cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("__uninstantiatedClass")).Object()
		fp := heap.ObjectFn(cls).Code()
		if got := fp.FieldCachesActive(); got != 0 {
			t.Errorf("uninstantiated public-field class FuncProto.FieldCachesActive() = %d, want 0", got)
		}
	})

	t.Run("PruneInlineCachesClearsAndDetachesFieldCaches", func(t *testing.T) {
		cx := newTestContext(t)
		var bigWeaks []weak.Pointer[heap.Object]
		cx.Define(cx.GlobalObject().Object(), cx.Intern("trackObj"), cx.NewFunction("trackObj", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 && args[0].IsObject() {
				bigWeaks = append(bigWeaks, weak.Make(args[0].Object()))
			}
			return args[0]
		}), heap.FlagsData)

		evalHelperTestScript(t, cx, "prune_detach_setup.js", `
			function makeClass() {
				const big = trackObj({ payload: 1 });
				return class {
					x = () => big.payload;
				};
			}
			globalThis.__makeClass = makeClass;
			globalThis.__C1 = makeClass();
			if (new __C1().x() !== 1) throw new Error("C1 init failed");
		`)

		c1 := cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("__C1")).Object()
		fp := heap.ObjectFn(c1).Code()
		if got := fp.FieldCachesActive(); got != 1 {
			t.Errorf("FieldCachesActive after initial new C1() = %d, want 1", got)
		}

		evalHelperTestScript(t, cx, "prune_detach_loop.js", `
			for (let i = 0; i < 64; i++) {
				(function() {
					const C = __makeClass();
					if (new C().x() !== 1) throw new Error("short-lived C init failed");
				})();
				Object.setPrototypeOf({}, new Proxy({}, {}));
				if (new __C1().x() !== 1) throw new Error("C1 loop init failed");
			}
		`)
		if got := fp.FieldCachesActive(); got != 1 {
			t.Errorf("FieldCachesActive after loop with live C1 = %d, want 1", got)
		}

		// PruneInlineCaches clears and detaches all tracked classFieldCaches.
		fp.PruneInlineCaches()
		if got := fp.FieldCachesActive(); got != 0 {
			t.Errorf("FieldCachesActive right after PruneInlineCaches = %d, want 0", got)
		}

		// Dead short-lived class captures (index >= 1; index 0 is live C1) must be reclaimed.
		if len(bigWeaks) < 2 {
			t.Fatalf("expected tracked objects, got %d", len(bigWeaks))
		}
		waitForWeakNil(t, bigWeaks[1], "dead short-lived class field-initializer capture")

		// Re-instantiating C1 repopulates its PropCache and lazily re-registers it once.
		evalHelperTestScript(t, cx, "prune_detach_reregister.js", `
			if (new __C1().x() !== 1) throw new Error("C1 re-instantiation failed");
		`)
		if got := fp.FieldCachesActive(); got != 1 {
			t.Errorf("FieldCachesActive after re-instantiating C1 = %d, want 1", got)
		}

		// A subsequent PruneInlineCaches clears and detaches it back to 0.
		fp.PruneInlineCaches()
		if got := fp.FieldCachesActive(); got != 0 {
			t.Errorf("FieldCachesActive after second PruneInlineCaches = %d, want 0", got)
		}
		runtime.KeepAlive(cx)
	})
}

func TestCrossRealmStatefulNativeICRetention(t *testing.T) {
	cases := []struct {
		name      string
		setupSrc  string
		parentSrc string
	}{
		{
			name: "PromiseResolveReject",
			setupSrc: `(() => {
				let resolveFn, rejectFn;
				const p = new Promise((res, rej) => { resolveFn = res; rejectFn = rej; });
				return [resolveFn, rejectFn, p];
			})()`,
			parentSrc: `(() => {
				function readV(o) { return o.v; }
				return function exercise(resolveFn, rejectFn) {
					const p1 = {};
					Object.defineProperty(p1, "v", { get: resolveFn, configurable: true });
					const p2 = {};
					Object.defineProperty(p2, "v", { get: rejectFn, configurable: true });
					const o1 = Object.create(p1);
					const o2 = Object.create(p2);
					for (let i = 0; i < 6; i++) {
						readV(o1);
						readV(o2);
					}
				};
			})()`,
		},
		{
			name: "PromiseFinallyHandlers",
			setupSrc: `(() => {
				const childObj = { tag: "child" };
				const childFn = () => childObj.tag;
				return [childFn, childObj];
			})()`,
			parentSrc: `(() => {
				function readV(o) { return o.v; }
				return function exercise(childFn) {
					let capturedThen, capturedCatch;
					const fakePromise = {
						then(onF, onR) {
							capturedThen = onF;
							capturedCatch = onR;
							return this;
						},
					};
					Promise.prototype.finally.call(fakePromise, childFn);
					const p1 = {};
					Object.defineProperty(p1, "v", { get: capturedThen, configurable: true });
					const p2 = {};
					Object.defineProperty(p2, "v", { get: capturedCatch, configurable: true });
					const o1 = Object.create(p1);
					const o2 = Object.create(p2);
					for (let i = 0; i < 6; i++) {
						try { readV(o1); } catch {}
						try { readV(o2); } catch {}
					}
				};
			})()`,
		},
		{
			name: "DisposableStackAdoptAndAsyncDispose",
			setupSrc: `(() => {
				const childRes = {
					[Symbol.dispose]() {},
				};
				const childDisposer = (v) => v;
				return [childRes, childDisposer];
			})()`,
			parentSrc: `(() => {
				function readV(o) { return o.v; }
				return function exercise(childRes, childDisposer) {
					const s = new DisposableStack();
					s.adopt(childRes, childDisposer);
					s.dispose();
					const a = new AsyncDisposableStack();
					a.use(childRes);
					a.adopt(childRes, childDisposer);
					a.disposeAsync();
					// Warm parent IC with a plain getter for parity.
					const p = {};
					Object.defineProperty(p, "v", { get: childDisposer, configurable: true });
					const o = Object.create(p);
					for (let i = 0; i < 6; i++) {
						readV(o);
					}
				};
			})()`,
		},
		{
			name: "ProxyRevocableRevoke",
			setupSrc: `(() => {
				const target = { x: 1 };
				const handler = {};
				return [target, handler];
			})()`,
			parentSrc: `(() => {
				function readV(o) { return o.v; }
				return function exercise(target, handler) {
					const rev = Proxy.revocable(target, handler);
					const p = {};
					Object.defineProperty(p, "v", { get: rev.revoke, configurable: true });
					const o = Object.create(p);
					for (let i = 0; i < 6; i++) {
						readV(o);
					}
				};
			})()`,
		},
		{
			name:     "ChildStatelessBuiltin",
			setupSrc: `(() => [Array.isArray])()`,
			parentSrc: `(() => {
				function readV(o) { return o.v; }
				return function exercise(childIsArray) {
					const p = {};
					Object.defineProperty(p, "v", { get: childIsArray, configurable: true });
					const o = Object.create(p);
					for (let i = 0; i < 6; i++) {
						readV(o);
					}
				};
			})()`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parentCX := newTestContext(t)
			warmupVal, err := runScript(parentCX, tc.name+"_parent.js", tc.parentSrc)
			if err != nil {
				t.Fatalf("parent setup failed: %v", err)
			}

			var (
				weakChildCX   weak.Pointer[engine.ExecutionContext]
				weakChildGlob weak.Pointer[heap.Object]
			)
			func() {
				childCX := parentCX.CreateRealm(builtin.Install)
				weakChildCX = weak.Make(childCX)
				weakChildGlob = weak.Make(childCX.Global())

				childArgsVal, err := runScript(childCX, tc.name+"_child.js", tc.setupSrc)
				if err != nil {
					t.Fatalf("child setup failed: %v", err)
				}
				var args []heap.Value
				childCX.Run(func() {
					arrObj := childArgsVal.Object()
					n := int(childCX.Get(arrObj, heap.NamedKey(childCX.Key(heap.KeyLength))).Number())
					args = make([]heap.Value, n)
					for i := range args {
						args[i] = childCX.Get(arrObj, heap.IndexKey(uint32(i)))
					}
				})

				parentCX.Run(func() {
					if _, ok := parentCX.Completion(func() {
						parentCX.Call(warmupVal.Object(), heap.Undefined, args...)
					}); !ok {
						t.Errorf("parent exercise threw")
					}
				})
				if _, err := parentCX.RunJobs(); err != nil {
					t.Errorf("RunJobs failed: %v", err)
				}
			}()

			if _, err := runScript(parentCX, "clear_stack.js", "0"); err != nil {
				t.Fatalf("clear stack failed: %v", err)
			}

			waitForWeakNil(t, weakChildGlob, tc.name+" child global object")
			waitWeakNil(t, weakChildCX, tc.name+" child ExecutionContext")
			runtime.KeepAlive(parentCX)
			runtime.KeepAlive(warmupVal)
		})
	}

	t.Run("ExecutionContextNewFunctionClosure", func(t *testing.T) {
		parentCX := newTestContext(t)
		warmupVal, err := runScript(parentCX, "hostfn_parent.js", `(() => {
			function readV(o) { return o.v; }
			return function exercise(goFn) {
				const p = {};
				Object.defineProperty(p, "v", { get: goFn, configurable: true });
				const o = Object.create(p);
				for (let i = 0; i < 6; i++) {
					readV(o);
				}
			};
		})()`)
		if err != nil {
			t.Fatalf("parent setup failed: %v", err)
		}

		var weakChildGlob weak.Pointer[heap.Object]
		func() {
			childCX := parentCX.CreateRealm(builtin.Install)
			childObj := childCX.NewOrdinaryObject()
			weakChildGlob = weak.Make(childCX.Global())

			goFn := parentCX.NewFunction("captureChild", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				return heap.RawObjectValue(childObj)
			})
			parentCX.Run(func() {
				if _, ok := parentCX.Completion(func() {
					parentCX.Call(warmupVal.Object(), heap.Undefined, goFn)
				}); !ok {
					t.Errorf("parent exercise threw")
				}
			})
		}()

		if _, err := runScript(parentCX, "clear_stack.js", "0"); err != nil {
			t.Fatalf("clear stack failed: %v", err)
		}
		waitForWeakNil(t, weakChildGlob, "ExecutionContext.NewFunction captured child global")
		runtime.KeepAlive(parentCX)
		runtime.KeepAlive(warmupVal)
	})
}

func TestClassElementListLimitAndGrowList(t *testing.T) {
	if got := heap.ListLimit[heap.ClassElement](); got <= 0 || got > heap.MaxValueSliceLen() {
		t.Errorf("ListLimit[ClassElement]() = %d, want in (0, %d]", got, heap.MaxValueSliceLen())
	}
	if got := heap.ListLimit[heap.PropCache](); got <= 0 || got > heap.MaxValueSliceLen() {
		t.Errorf("ListLimit[PropCache]() = %d, want in (0, %d]", got, heap.MaxValueSliceLen())
	}

	prev := heap.SetMaxValueSliceLen(4)
	defer heap.SetMaxValueSliceLen(prev)

	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "class_limit.js", `
		let addFieldThrew = false;
		try {
			class TooManyFields {
				a = 1;
				b = 2;
				c = 3;
				d = 4;
				e = 5;
			}
			new TooManyFields();
		} catch (e) {
			addFieldThrew = e instanceof RangeError;
		}
		if (!addFieldThrew) throw new Error("expected RangeError from AddField limit");

		let addInitThrew = false;
		try {
			function dec(_, ctx) {
				for (let i = 0; i < 6; i++) {
					ctx.addInitializer(() => {});
				}
			}
			class TooManyInits {
				@dec m() {}
			}
			new TooManyInits();
		} catch (e) {
			addInitThrew = e instanceof RangeError;
		}
		if (!addInitThrew) throw new Error("expected RangeError from addInitializer limit");
	`)
}

func TestDeepPrototypeChainICValidate(t *testing.T) {
	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "deep_proto_ic.js", `
		let base = { x: 42 };
		let cur = base;
		for (let i = 0; i < 70000; i++) {
			cur = Object.create(cur);
		}
		function readX(o) { return o.x; }
		function readMissing(o) { return o.missing; }
		for (let i = 0; i < 8; i++) {
			if (readX(cur) !== 42) throw new Error("expected 42");
			if (readMissing(cur) !== undefined) throw new Error("expected undefined");
		}
	`)
}

func TestForwardCtorCacheHitCrossRealmEpochSync(t *testing.T) {
	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "fwd_cache_hit.js", `
		function Fwd() { this.init.apply(this, arguments); }
		function init(x) { this.x = x; }
		Fwd.prototype.init = init;
		const a = new Fwd(1);
		const b = new Fwd(2);
		if (a.x !== 1 || b.x !== 2) throw new Error("warmup mismatch");
	`)

	// Advance crossRealmProtoEpoch from a second realm without mutating cx's own protoEpoch.
	other := cx.CreateRealm(builtin.Install)
	evalHelperTestScript(t, other, "bump_epoch.js", `
		const lazy = () => {};
		Object.create(lazy);
		Object.prototype.hasOwnProperty.call(lazy, "name");
	`)

	// Trigger a forwardCtor cache hit in cx; under -tags=ekumavalidate, checkForwardCtor
	// verifies that the cached target function's cross-realm epoch is synchronized.
	evalHelperTestScript(t, cx, "fwd_cache_hit2.js", `
		const c = new Fwd(3);
		if (c.x !== 3) throw new Error("cache hit mismatch");
	`)
	tCode := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("init")).Object()).Code()
	want := heap.SpaceCrossRealmProtoEpoch(engine.RealmPartOf(cx).Space)
	if got := tCode.CrossRealmEpoch(); got != want {
		t.Errorf("init CrossRealmEpoch = %d, want %d", got, want)
	}
}

func TestInlineCacheForeignScriptRealmNoRetention(t *testing.T) {
	parentCX := newTestContext(t)
	warmupVal, err := runScript(parentCX, "foreign_script_parent.js", `(() => {
		function readV(o) { return o.v; }
		return function exercise(getter) {
			const p = {};
			Object.defineProperty(p, "v", { get: getter, configurable: true });
			const o = Object.create(p);
			for (let i = 0; i < 6; i++) {
				readV(o);
			}
		};
	})()`)
	if err != nil {
		t.Fatalf("parent setup failed: %v", err)
	}

	var weakChildGlob weak.Pointer[heap.Object]
	var weakChildCX weak.Pointer[engine.ExecutionContext]
	func() {
		childCX := parentCX.CreateRealm(builtin.Install)
		weakChildGlob = weak.Make(childCX.Global())
		weakChildCX = weak.Make(childCX)

		// Expose parent's Function constructor to child so child creates a parent-realm
		// function whose [[ScriptOrModule]] (fn.script) belongs to child's realm.
		parentFnCtor := parentCX.Get(parentCX.GlobalObject().Object(), parentCX.KeyOfString("Function"))
		childCX.Define(childCX.GlobalObject().Object(), childCX.Intern("ParentFunction"), parentFnCtor, heap.FlagsData)

		getterVal, err := runScript(childCX, "child_make_parent_fn.js", `
			ParentFunction("return 42;");
		`)
		if err != nil {
			t.Fatalf("child script failed: %v", err)
		}

		parentCX.Run(func() {
			if _, ok := parentCX.Completion(func() {
				parentCX.Call(warmupVal.Object(), heap.Undefined, getterVal)
			}); !ok {
				t.Errorf("parent exercise threw")
			}
		})
	}()

	if _, err := runScript(parentCX, "clear_stack.js", "0"); err != nil {
		t.Fatalf("clear stack failed: %v", err)
	}

	waitForWeakNil(t, weakChildGlob, "foreign-script parent function child global object")
	waitWeakNil(t, weakChildCX, "foreign-script parent function child ExecutionContext")
	runtime.KeepAlive(parentCX)
	runtime.KeepAlive(warmupVal)
}
