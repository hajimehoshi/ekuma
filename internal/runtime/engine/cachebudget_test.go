// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func TestAgentCodeCacheHitsAndIsolation(t *testing.T) {
	cx := newTestContext(t)
	other := cx.CreateRealm(builtin.Install)

	// Direct eval hits for the same site and isolates distinct call sites.
	v := evalHelperTestScript(t, cx, "direct.js", `
		function run() {
			let x = 1;
			const a = eval("() => x + 1");
			let b;
			{
				let y = 2;
				b = eval("() => x + 1");
			}
			return [a, b];
		}
		const first = run();
		const second = run();
		[first[0], first[1], second[0], second[1]];
	`)
	var directProtos [4]*heap.FuncProto
	cx.Run(func() {
		arr := v.Object()
		for i := range directProtos {
			elem := cx.Get(arr, heap.IndexKey(uint32(i)))
			directProtos[i] = heap.ObjectFn(elem.Object()).Code()
		}
	})
	if directProtos[0] != directProtos[2] {
		t.Error("direct eval at site 0 missed cache on second call")
	}
	if directProtos[1] != directProtos[3] {
		t.Error("direct eval at site 1 missed cache on second call")
	}
	if directProtos[0] == directProtos[1] {
		t.Error("direct eval shared cache entry across distinct call sites")
	}

	// Indirect eval hits within the same script and isolates across scripts and realms.
	v = evalHelperTestScript(t, cx, "indirect1.js", `
		[(0, eval)("() => 1"), (0, eval)("() => 1")]
	`)
	var indA, indB *heap.FuncProto
	cx.Run(func() {
		arr := v.Object()
		indA = heap.ObjectFn(cx.Get(arr, heap.IndexKey(0)).Object()).Code()
		indB = heap.ObjectFn(cx.Get(arr, heap.IndexKey(1)).Object()).Code()
	})
	if indA != indB {
		t.Error("indirect eval missed cache within the same script")
	}
	indOtherScript := heap.ObjectFn(evalHelperTestScript(t, cx, "indirect2.js", `(0, eval)("() => 1")`).Object()).Code()
	if indA == indOtherScript {
		t.Error("indirect eval shared cache entry across distinct scripts")
	}
	indOtherRealm := heap.ObjectFn(evalHelperTestScript(t, other, "indirect1.js", `(0, eval)("() => 1")`).Object()).Code()
	if indA == indOtherRealm {
		t.Error("indirect eval shared cache entry across distinct realms")
	}

	// Dynamic Function hits for the same kind and isolates across function kinds and realms.
	v = evalHelperTestScript(t, cx, "func.js", `
		const Gen = (function*() {}).constructor;
		const Async = (async function() {}).constructor;
		const AsyncGen = (async function*() {}).constructor;
		[
			new Function("a", "return a"),
			new Function("a", "return a"),
			new Gen("a", "return a"),
			new Async("a", "return a"),
			new AsyncGen("a", "return a"),
		]
	`)
	var fnProtos [5]*heap.FuncProto
	cx.Run(func() {
		arr := v.Object()
		for i := range fnProtos {
			fnProtos[i] = heap.ObjectFn(cx.Get(arr, heap.IndexKey(uint32(i))).Object()).Code()
		}
	})
	if fnProtos[0] != fnProtos[1] {
		t.Error("new Function missed cache for identical params and body")
	}
	for i := 2; i < len(fnProtos); i++ {
		if fnProtos[0] == fnProtos[i] {
			t.Errorf("dynamic Function shared cache entry with functionKind index %d", i)
		}
	}
	otherFn := heap.ObjectFn(evalHelperTestScript(t, other, "func.js", `new Function("a", "return a")`).Object()).Code()
	if fnProtos[0] == otherFn {
		t.Error("dynamic Function shared cache entry across distinct realms")
	}
}

func TestAgentCodeCacheOversizedDoesNotEvict(t *testing.T) {
	// Disable automatic GC and drain any in-flight cycle so background GC
	// cannot advance the epoch and evict seeded entries during the test.
	oldGC := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(oldGC)
	runtime.GC()

	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "seed.js", `
		globalThis.keepEval = (0, eval)("() => 'eval'");
		globalThis.keepFunc = new Function("return 'func'");
	`)
	wantLen := engine.CodeCacheLen(cx)
	wantBytes := engine.CodeCacheBytes(cx)
	if wantLen != 2 || wantBytes == 0 {
		t.Fatalf("initial cache state: len=%d bytes=%d, want len=2 bytes>0", wantLen, wantBytes)
	}

	// Oversized eval and Function sources must not evict existing entries.
	evalHelperTestScript(t, cx, "oversized.js", `
		const big = "/*" + "x".repeat(140000) + "*/0";
		(0, eval)(big);
		new Function("return " + big)();
	`)
	// Oversized script filename must also not cache or evict existing entries.
	if _, err := runScript(cx, strings.Repeat("f", 200<<10), `(0, eval)("1"); new Function("return 1")()`); err != nil {
		t.Fatal(err)
	}

	if gotLen, gotBytes := engine.CodeCacheLen(cx), engine.CodeCacheBytes(cx); gotLen != wantLen || gotBytes != wantBytes {
		t.Errorf("oversized entries altered cache: len=%d bytes=%d, want len=%d bytes=%d", gotLen, gotBytes, wantLen, wantBytes)
	}
}

func TestAgentCodeCacheSkipsTaggedTemplates(t *testing.T) {
	cx := newTestContext(t)
	v := evalHelperTestScript(t, cx, "tpl.js", `
		const tag = s => s;
		const src = "tag" + String.fromCharCode(96) + "a" + String.fromCharCode(96);
		const d1 = eval(src);
		const d2 = eval(src);
		const i1 = (0, eval)(src);
		const i2 = (0, eval)(src);
		const f1 = new Function("tag", "return " + src)(tag);
		const f2 = new Function("tag", "return " + src)(tag);
		[d1 !== d2, i1 !== i2, f1 !== f2].every(Boolean);
	`)
	if !heap.ToBoolean(v) {
		t.Error("tagged templates reused template objects across eval or Function calls")
	}
	if got := engine.CodeCacheLen(cx); got != 0 {
		t.Errorf("code cache retained %d entries with tagged templates, want 0", got)
	}
}

func TestAgentCodeCacheGenerationalPromotionAndReclaim(t *testing.T) {
	// Disable automatic GC and drain any in-flight cycle so only the test's
	// explicit runtime.GC calls advance the cache sweep epoch.
	oldGC := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(oldGC)
	runtime.GC()

	cx := newTestContext(t)

	// 1. Promotion from cold back to hot keeps an accessed entry alive across a second sweep.
	first := heap.ObjectFn(evalHelperTestScript(t, cx, "promo.js", `
		globalThis.runPromo = () => new Function("return 42");
		globalThis.runPromo();
	`).Object()).Code()
	runtime.GC()
	runtime.GC()
	evalHelperTestScript(t, cx, "idle1.js", "0")
	hot, cold := engine.CodeCacheGenCounts(cx)
	if hot != 0 || cold != 1 {
		t.Fatalf("after 1st sweep: hot=%d cold=%d, want 0, 1", hot, cold)
	}
	second := heap.ObjectFn(evalHelperTestScript(t, cx, "hit.js", `globalThis.runPromo()`).Object()).Code()
	if first != second {
		t.Error("expected cache hit from cold generation")
	}
	hot, cold = engine.CodeCacheGenCounts(cx)
	if hot != 1 || cold != 0 {
		t.Fatalf("after cold hit promotion: hot=%d cold=%d, want 1, 0", hot, cold)
	}
	runtime.GC()
	runtime.GC()
	evalHelperTestScript(t, cx, "idle2.js", "0")
	if got := engine.CodeCacheLen(cx); got != 1 {
		t.Errorf("promoted entry dropped too early: len=%d, want 1", got)
	}

	// 2. Unaccessed entry is dropped on the next GC-epoch sweep.
	runtime.GC()
	runtime.GC()
	evalHelperTestScript(t, cx, "idle3.js", "0")
	if got := engine.CodeCacheLen(cx); got != 0 {
		t.Errorf("cold entry survived second GC-epoch sweep: len=%d, want 0", got)
	}
}

func TestAgentCodeCacheReclaimsRealmModuleAndFuncProto(t *testing.T) {
	cx := newTestContext(t)

	// Unreachable secondary Realm with cached indirect eval and Function.
	wRealm := func() weak.Pointer[engine.ExecutionContext] {
		r := cx.CreateRealm(builtin.Install)
		evalHelperTestScript(t, r, "realm.js", `(0, eval)("1+1"); new Function("return 2")();`)
		return weak.Make(r)
	}()

	// Unreachable Module with cached direct eval, indirect eval, and Function.
	wMod := func() weak.Pointer[engine.Module] {
		m, err := cx.ParseModule(nil, "temp.mjs", `
			const x = 1;
			eval("x + 1");
			(0, eval)("2 + 2");
			new Function("return 3")();
		`, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Evaluate(); err != nil {
			t.Fatal(err)
		}
		return weak.Make(m)
	}()

	// Unreachable enclosing FuncProto and its cached direct-eval FuncProto.
	wEncloser, wEvalProto := func() (weak.Pointer[heap.FuncProto], weak.Pointer[heap.FuncProto]) {
		v := evalHelperTestScript(t, cx, "direct_gc.js", `
			(() => {
				function outer() {
					let x = 7;
					return [outer, eval("() => x")];
				}
				return outer();
			})();
		`)
		var outerFP, evalFP *heap.FuncProto
		cx.Run(func() {
			arr := v.Object()
			outerFP = heap.ObjectFn(cx.Get(arr, heap.IndexKey(0)).Object()).Code()
			evalFP = heap.ObjectFn(cx.Get(arr, heap.IndexKey(1)).Object()).Code()
		})
		return weak.Make(outerFP), weak.Make(evalFP)
	}()

	if engine.CodeCacheLen(cx) == 0 {
		t.Fatal("expected code cache to be populated before sweep")
	}

	for range 10 {
		runtime.GC()
		runtime.GC()
		evalHelperTestScript(t, cx, "idle.js", "0")
		if wRealm.Value() == nil && wMod.Value() == nil && wEncloser.Value() == nil && wEvalProto.Value() == nil && engine.CodeCacheLen(cx) == 0 {
			break
		}
	}
	if wRealm.Value() != nil {
		t.Error("code cache retained unreachable Realm after GC-epoch sweeps")
	}
	if wMod.Value() != nil {
		t.Error("code cache retained unreachable Module after GC-epoch sweeps")
	}
	if wEncloser.Value() != nil {
		t.Error("code cache retained unreachable enclosing FuncProto after GC-epoch sweeps")
	}
	if wEvalProto.Value() != nil {
		t.Error("code cache retained unreachable cached direct-eval FuncProto after GC-epoch sweeps")
	}
	if got := engine.CodeCacheLen(cx); got != 0 {
		t.Errorf("code cache still has %d entries after GC-epoch sweeps, want 0", got)
	}
	runtime.KeepAlive(cx)
}

func TestDynamicCacheFilenameBudget(t *testing.T) {
	cx := newTestContext(t)
	if _, err := runScript(cx, strings.Repeat("x", 513<<10), `new Function("return 1"); (0, eval)("1")`); err != nil {
		t.Fatal(err)
	}
	if got := engine.CodeCacheBytes(cx); got != 0 {
		t.Errorf("cached %d bytes for oversized script filename", got)
	}
}

func TestAgentCodeCacheReclaimsShadowRealmsDuringSingleEvaluate(t *testing.T) {
	cx := newTestContext(t)

	var tracked []weak.Pointer[heap.Object]
	var liveDuringEval int
	cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
		if len(args) > 0 && args[0].IsObject() {
			tracked = append(tracked, weak.Make(args[0].Object()))
		}
		return heap.Undefined
	}), heap.FlagsData)
	cx.Define(cx.GlobalObject().Object(), cx.Intern("checkCollected"), cx.NewFunction("checkCollected", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		for range 10 {
			runtime.GC()
			alive := 0
			for _, wp := range tracked {
				if wp.Value() != nil {
					alive++
				}
			}
			liveDuringEval = alive
			if alive == 0 {
				break
			}
		}
		return heap.Undefined
	}), heap.FlagsData)

	evalHelperTestScript(t, cx, "shadowrealm-loop.js", `
		for (let i = 0; i < 200; i++) {
			let sr = new ShadowRealm();
			if (i < 32) {
				track(sr);
			}
			sr.evaluate("1 + 1");
			sr = null;
		}
		((a, b, c, d, e, f, g, h) => {})(0, 0, 0, 0, 0, 0, 0, 0);
		checkCollected();
	`)

	if len(tracked) != 32 {
		t.Fatalf("tracked %d ShadowRealms, want 32", len(tracked))
	}
	if liveDuringEval != 0 {
		t.Errorf("%d/%d discarded ShadowRealms were still live during single Evaluate", liveDuringEval, len(tracked))
	}
	runtime.KeepAlive(cx)
}

func TestAgentCodeCacheReclaimsModuleWithoutSweep(t *testing.T) {
	cx := newTestContext(t)

	wMod := func() weak.Pointer[engine.Module] {
		m, err := cx.ParseModule(nil, "ephemeral-cache.mjs", `
			const x = 1;
			eval("x + 1");
			(0, eval)("2 + 2");
			new Function("return 3")();
		`, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Evaluate(); err != nil {
			t.Fatal(err)
		}
		return weak.Make(m)
	}()

	for range 10 {
		runtime.GC()
		if wMod.Value() == nil {
			break
		}
	}
	if wMod.Value() != nil {
		t.Error("code cache retained unreachable Module before any exitReclaim sweep")
	}
	runtime.KeepAlive(cx)
}

func TestAgentCodeCacheReclaimsInlineCachesDuringSingleEvaluate(t *testing.T) {
	cx := newTestContext(t)

	var protos []weak.Pointer[heap.Object]
	var codes []weak.Pointer[heap.FuncProto]
	var liveProtos, liveCodes int
	cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
		protos = append(protos, weak.Make(args[0].Object()))
		codes = append(codes, weak.Make(heap.ObjectFn(args[1].Object()).Code()))
		return heap.Undefined
	}), heap.FlagsData)
	cx.Define(cx.GlobalObject().Object(), cx.Intern("countLive"), cx.NewFunction("countLive", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		for range 10 {
			runtime.GC()
			liveProtos, liveCodes = 0, 0
			for i := range protos {
				if protos[i].Value() != nil {
					liveProtos++
				}
				if codes[i].Value() != nil {
					liveCodes++
				}
			}
			if liveProtos == 0 && liveCodes == 0 {
				break
			}
		}
		return heap.Undefined
	}), heap.FlagsData)

	evalHelperTestScript(t, cx, "new-function-dropped.js", `
		function step(i) {
			const proto = { x: 1, big: new Uint8Array(1024) };
			const o = Object.create(proto);
			const f = new Function("o", "return o.x;//" + i);
			for (let j = 0; j < 20; j++) f(o);
			if (i < 32) track(proto, f);
		}
		for (let i = 0; i < 100; i++) step(i);
		countLive();
	`)

	if len(protos) != 32 {
		t.Fatalf("tracked %d prototypes, want 32", len(protos))
	}
	if liveProtos != 0 || liveCodes != 0 {
		t.Errorf("%d prototypes and %d functions of 32 dropped ones were still live during single Evaluate", liveProtos, liveCodes)
	}
	runtime.KeepAlive(cx)
}

func TestAgentCodeCacheRelinksCollectedCode(t *testing.T) {
	// Only the explicit runtime.GC calls may collect code or advance the cache sweep epoch.
	oldGC := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(oldGC)
	runtime.GC()

	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "Function",
			src:  `new Function("return 42")`,
		},
		{
			// The function captures a variable of the script that evaluates to it.
			name: "FunctionWithDirectEval",
			src:  `new Function("return eval('var a = 42; a')")`,
		},
		{
			name: "eval",
			src:  `(0, eval)("() => 42")`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			evalHelperTestScript(t, cx, "setup.js", `globalThis.make = () => `+tc.src+`;`)
			makeCode := func() *heap.FuncProto {
				return heap.ObjectFn(evalHelperTestScript(t, cx, "make.js", `make()`).Object()).Code()
			}

			bc, wfp := func() (*bytecode.Func, weak.Pointer[heap.FuncProto]) {
				fp := makeCode()
				return fp.Func, weak.Make(fp)
			}()
			evalHelperTestScript(t, cx, "clobber.js", `((a, b, c, d, e, f, g, h) => {})(0, 0, 0, 0, 0, 0, 0, 0)`)
			runtime.GC()
			if wfp.Value() != nil {
				t.Fatal("code of the dropped function was not collected")
			}

			v := evalHelperTestScript(t, cx, "make.js", `globalThis.keep = make(); [keep, make(), keep()]`)
			var code, again *heap.FuncProto
			var result heap.Value
			cx.Run(func() {
				code = heap.ObjectFn(cx.Get(v.Object(), heap.IndexKey(0)).Object()).Code()
				again = heap.ObjectFn(cx.Get(v.Object(), heap.IndexKey(1)).Object()).Code()
				result = cx.Get(v.Object(), heap.IndexKey(2))
			})
			if code.Func != bc {
				t.Error("source was compiled again while its bytecode was cached")
			}
			if again != code {
				t.Error("live code was linked again")
			}
			if got := result.Number(); got != 42 {
				t.Errorf("relinked function returned %v, want 42", got)
			}
			if got := engine.FuncCacheLen(cx) + engine.EvalCacheLen(cx); got != 1 {
				t.Errorf("cache has %d entries for the source, want 1", got)
			}
		})
	}
}

func TestAgentCodeCacheRelinksInShadowRealm(t *testing.T) {
	cx := newTestContext(t)
	cx.Define(cx.GlobalObject().Object(), cx.Intern("gc"), cx.NewFunction("gc", func(*engine.ExecutionContext, heap.Value, []heap.Value) heap.Value {
		runtime.GC()
		return heap.Undefined
	}), heap.FlagsData)
	v := evalHelperTestScript(t, cx, "shadowrealm-relink.js", `
		globalThis.where = "outer";
		const sr = new ShadowRealm();
		sr.evaluate("globalThis.where = 'inner'");
		const first = sr.evaluate("where");
		((a, b, c, d, e, f, g, h) => {})(0, 0, 0, 0, 0, 0, 0, 0);
		gc();
		first + "," + sr.evaluate("where");
	`)
	if got, want := string(v.String()), "inner,inner"; got != want {
		t.Errorf("evaluate results = %q, want %q", got, want)
	}
}

func TestAgentCodeCacheCompiledBytecodeBudget(t *testing.T) {
	oldGC := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(oldGC)
	runtime.GC()

	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "seed.js", `
		globalThis.keepEval = (0, eval)("() => 'eval'");
		globalThis.keepFunc = new Function("return 'func'");
	`)
	wantLen := engine.CodeCacheLen(cx)
	wantBytes := engine.CodeCacheBytes(cx)
	if wantLen != 2 || wantBytes == 0 {
		t.Fatalf("initial cache state: len=%d bytes=%d, want len=2 bytes>0", wantLen, wantBytes)
	}

	// ~60 KB source that compiles to >160 KB of bytecode must not be cached or evict existing entries.
	evalHelperTestScript(t, cx, "large-bc.js", `
		const pad = "0,".repeat(30000);
		(0, eval)("([" + pad + "0])");
		new Function("return [" + pad + "0];")();
	`)

	if gotLen, gotBytes := engine.CodeCacheLen(cx), engine.CodeCacheBytes(cx); gotLen != wantLen || gotBytes != wantBytes {
		t.Errorf("large-bytecode entries altered cache: len=%d bytes=%d, want len=%d bytes=%d", gotLen, gotBytes, wantLen, wantBytes)
	}
}

func TestAgentCodeCacheSuspendAndSourceAccounting(t *testing.T) {
	oldGC := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(oldGC)
	runtime.GC()

	cx := newTestContext(t)

	// Dynamic Function with a large source buffer and many suspension points (populating
	// SuspendPCs, SuspendLive, Lines, and distinct concatenated Source) must be bounded by
	// maxCodeCacheGenBytes across repeated distinct inserts.
	evalHelperTestScript(t, cx, "suspend-cache-budget.js", `
		const Gen = (function*() {}).constructor;
		const yields = "yield 1;\n".repeat(400);
		for (let i = 0; i < 40; i++) {
			new Gen("/* " + i + " */" + yields);
		}
	`)

	const maxTwoGenBytes = 2 * (160 << 10)
	if got := engine.CodeCacheBytes(cx); got == 0 || got > maxTwoGenBytes {
		t.Errorf("CodeCacheBytes = %d, want in (0, %d]", got, maxTwoGenBytes)
	}
	if got := engine.CodeCacheLen(cx); got >= 40 {
		t.Errorf("CodeCacheLen = %d, want < 40 (expected byte-budget rotation/eviction)", got)
	}
}
