// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"weak"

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
