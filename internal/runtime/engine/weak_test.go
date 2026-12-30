// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	intlbuiltin "github.com/hajimehoshi/ekuma/internal/builtin/intl"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func TestFinalizationRegistryDeadTokenCleanup(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	cb := cx.NewFunction("cb", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		return heap.Undefined
	})
	frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
	fr := engine.FinalizationRegistryData(heap.ObjectValue(frObj))
	if fr == nil {
		t.Fatal("FinalizationRegistryData returned nil")
	}

	target := cx.NewPlainObject()
	const count = 64
	func() {
		for i := range count {
			tok := cx.NewPlainObject()
			fr.Register(nil, target, heap.Number(float64(i)), tok)
		}
	}()

	var cells, tokens, tokenCleanups int
	for range 40 {
		runtime.GC()
		engine.RunFinalizationCleanups(cx)
		cells, tokens, tokenCleanups, _, _ = engine.FinalizationRegistryStats(fr)
		if tokens == 0 && tokenCleanups == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if cells != count {
		t.Errorf("cells = %d, want %d (live target must stay registered)", cells, count)
	}
	if tokens != 0 {
		t.Errorf("tokens = %d, want 0 after ephemeral tokens collected", tokens)
	}
	if tokenCleanups != 0 {
		t.Errorf("tokenCleanups = %d, want 0 after ephemeral tokens collected", tokenCleanups)
	}

	// Re-registering the same live token after Unregister must remain active.
	liveTok := cx.NewPlainObject()
	fr.Register(nil, target, heap.Number(1), liveTok)
	if !fr.Unregister(nil, liveTok) {
		t.Errorf("first Unregister(liveTok) = false, want true")
	}
	fr.Register(nil, target, heap.Number(2), liveTok)
	runtime.GC()
	engine.RunFinalizationCleanups(cx)
	if !fr.Unregister(nil, liveTok) {
		t.Errorf("second Unregister(liveTok) after re-register = false, want true")
	}
	runtime.KeepAlive(target)
	runtime.KeepAlive(liveTok)
	runtime.KeepAlive(frObj)
}

func TestFinalizationRegistryMapShrinkAndQueueCap(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	cb := cx.NewFunction("cb", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		return heap.Undefined
	})
	frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
	fr := engine.FinalizationRegistryData(heap.ObjectValue(frObj))
	if fr == nil {
		t.Fatal("FinalizationRegistryData returned nil")
	}

	const peak = 256
	target := cx.NewPlainObject()
	toks := make([]heap.Value, peak)
	for i := range peak {
		toks[i] = cx.NewPlainObject()
		fr.Register(nil, target, heap.Number(float64(i)), toks[i])
	}

	// Unregister most tokens to trigger partial map compaction.
	const keep = 6
	for i := range peak - keep {
		if !fr.Unregister(nil, toks[i]) {
			t.Fatalf("Unregister(%d) = false, want true", i)
		}
	}
	cells, tokens, tokenCleanups, peakCells, peakTokens := engine.FinalizationRegistryStats(fr)
	if cells != keep || tokens != keep || tokenCleanups != keep {
		t.Errorf("after partial unregister: cells=%d tokens=%d tokenCleanups=%d, want %d", cells, tokens, tokenCleanups, keep)
	}
	if peakCells >= peak || peakTokens >= peak {
		t.Errorf("after partial unregister: peakCells=%d peakTokens=%d, want < %d", peakCells, peakTokens, peak)
	}

	// Unregister the rest and verify the tables remain compacted below the shrink threshold.
	for i := peak - keep; i < peak; i++ {
		if !fr.Unregister(nil, toks[i]) {
			t.Fatalf("Unregister(%d) = false, want true", i)
		}
	}
	cells, tokens, tokenCleanups, peakCells, peakTokens = engine.FinalizationRegistryStats(fr)
	if cells != 0 || tokens != 0 || tokenCleanups != 0 {
		t.Errorf("after full unregister: cells=%d tokens=%d tokenCleanups=%d, want all 0", cells, tokens, tokenCleanups)
	}
	if peakCells >= 64 || peakTokens >= 64 {
		t.Errorf("after full unregister: peakCells=%d peakTokens=%d, want < 64", peakCells, peakTokens)
	}

	// Draining a large burst of dead cells must release the oversized backing array.
	if got := engine.DrainFinalizationBurst(2048); got != 0 {
		t.Errorf("FinalizationQueueDeadCap after burst drain = %d, want 0", got)
	}

	runtime.KeepAlive(target)
	runtime.KeepAlive(toks)
	runtime.KeepAlive(frObj)
}

func TestFinalizationRegistryDiscardStopsCleanups(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	cb := cx.NewFunction("cb", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		return heap.Undefined
	})
	frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
	fr := engine.FinalizationRegistryData(heap.ObjectValue(frObj))
	if fr == nil {
		t.Fatal("FinalizationRegistryData returned nil")
	}

	target := cx.NewPlainObject()
	tok := cx.NewPlainObject()
	fr.Register(nil, target, heap.Number(1), tok)

	if got := engine.FinalizationQueueActiveRegistries(cx); got != 1 {
		t.Fatalf("active registries before discard = %d, want 1", got)
	}

	engine.DiscardAgent(cx)

	if got := engine.FinalizationQueueActiveRegistries(cx); got != 0 {
		t.Errorf("active registries after discard = %d, want 0", got)
	}
	_, _, tokenCleanups, _, _ := engine.FinalizationRegistryStats(fr)
	if tokenCleanups != 0 {
		t.Errorf("tokenCleanups after discard = %d, want 0", tokenCleanups)
	}

	// Dropping target and token after discard must not re-populate the queue or panic.
	target = heap.Undefined
	tok = heap.Undefined
	for range 5 {
		runtime.GC()
		time.Sleep(time.Millisecond)
	}
	if got := engine.FinalizationQueueDeadCap(cx); got != 0 {
		t.Errorf("FinalizationQueueDeadCap after discard and GC = %d, want 0", got)
	}
	runtime.KeepAlive(frObj)
}

func TestFinalizationRegistryDeduplicatedCleanups(t *testing.T) {
	t.Run("MultiCellAndMultiRegistryCorrectness", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		var got1, got2 []float64
		cb1 := cx.NewFunction("cb1", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 {
				got1 = append(got1, args[0].Number())
			}
			return heap.Undefined
		})
		cb2 := cx.NewFunction("cb2", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 {
				got2 = append(got2, args[0].Number())
			}
			return heap.Undefined
		})
		frObj1 := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb1.Object())
		frObj2 := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb2.Object())
		fr1 := engine.FinalizationRegistryData(heap.ObjectValue(frObj1))
		fr2 := engine.FinalizationRegistryData(heap.ObjectValue(frObj2))

		tokKeep := cx.NewPlainObject()
		tokDrop := cx.NewPlainObject()
		func() {
			target := cx.NewPlainObject()
			fr1.Register(nil, target, heap.Number(1), tokKeep)
			fr1.Register(nil, target, heap.Number(2), tokDrop)
			fr1.Register(nil, target, heap.Number(3), heap.Undefined)
			fr2.Register(nil, target, heap.Number(10), tokDrop)
			fr2.Register(nil, target, heap.Number(20), tokKeep)
			if !fr1.Unregister(nil, tokDrop) {
				t.Errorf("fr1.Unregister(tokDrop) = false, want true")
			}
		}()

		for range 40 {
			runtime.GC()
			engine.RunFinalizationCleanups(cx)
			if len(got1) == 2 && len(got2) == 2 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if len(got1) != 2 {
			t.Errorf("fr1 callbacks = %v, want 2 calls (1 and 3)", got1)
		}
		if len(got2) != 2 {
			t.Errorf("fr2 callbacks = %v, want 2 calls (10 and 20)", got2)
		}
		runtime.KeepAlive(tokKeep)
		runtime.KeepAlive(tokDrop)
		runtime.KeepAlive(frObj1)
		runtime.KeepAlive(frObj2)
	})

	scale := func(full, short int) int {
		if testing.Short() || runtime.GOARCH == "wasm" {
			return short
		}
		return full
	}

	t.Run("ManyCellsSingleTargetDiscard", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			return heap.Undefined
		})
		frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
		fr := engine.FinalizationRegistryData(heap.ObjectValue(frObj))
		target := cx.NewPlainObject()
		n := scale(100000, 10000)
		for i := range n {
			fr.Register(nil, target, heap.Number(float64(i)), heap.Undefined)
		}
		engine.DiscardAgent(cx)
		if got := engine.FinalizationQueueActiveRegistries(cx); got != 0 {
			t.Errorf("active registries after discard = %d, want 0", got)
		}
		runtime.KeepAlive(target)
		runtime.KeepAlive(frObj)
	})

	t.Run("ManyRegistriesSingleTargetDiscard", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			return heap.Undefined
		})
		target := cx.NewPlainObject()
		n := scale(50000, 5000)
		regs := make([]*heap.Object, n)
		for i := range n {
			regs[i] = cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
			engine.FinalizationRegistryData(heap.ObjectValue(regs[i])).Register(nil, target, heap.Number(float64(i)), heap.Undefined)
		}
		engine.DiscardAgent(cx)
		if got := engine.FinalizationQueueActiveRegistries(cx); got != 0 {
			t.Errorf("active registries after discard = %d, want 0", got)
		}
		runtime.KeepAlive(target)
		runtime.KeepAlive(regs)
	})

	t.Run("ManyRegistriesSingleTokenDiscard", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			return heap.Undefined
		})
		tok := cx.NewPlainObject()
		n := scale(50000, 5000)
		regs := make([]*heap.Object, n)
		targets := make([]heap.Value, n)
		for i := range n {
			regs[i] = cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
			targets[i] = cx.NewPlainObject()
			engine.FinalizationRegistryData(heap.ObjectValue(regs[i])).Register(nil, targets[i], heap.Number(float64(i)), tok)
		}
		engine.DiscardAgent(cx)
		if got := engine.FinalizationQueueActiveRegistries(cx); got != 0 {
			t.Errorf("active registries after discard = %d, want 0", got)
		}
		runtime.KeepAlive(tok)
		runtime.KeepAlive(targets)
		runtime.KeepAlive(regs)
	})

	t.Run("UnregisterSubsetBehindManySameTargetCells", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			return heap.Undefined
		})
		frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
		fr := engine.FinalizationRegistryData(heap.ObjectValue(frObj))
		target := cx.NewPlainObject()
		tok1 := cx.NewPlainObject()
		tok2 := cx.NewPlainObject()
		n1 := scale(4000, 1000)
		n2 := scale(50000, 5000)
		for i := range n2 {
			fr.Register(nil, target, heap.Number(float64(i)), tok2)
		}
		for i := range n1 {
			fr.Register(nil, target, heap.Number(float64(i)), tok1)
		}
		if !fr.Unregister(nil, tok1) {
			t.Fatalf("Unregister(tok1) = false, want true")
		}
		cells, tokens, tokenCleanups, _, _ := engine.FinalizationRegistryStats(fr)
		if cells != n2 || tokens != 1 || tokenCleanups != 1 {
			t.Errorf("after Unregister(tok1): cells=%d tokens=%d tokenCleanups=%d, want %d, 1, 1", cells, tokens, tokenCleanups, n2)
		}
		runtime.KeepAlive(target)
		runtime.KeepAlive(tok1)
		runtime.KeepAlive(tok2)
		runtime.KeepAlive(frObj)
	})

	t.Run("GCRegistryWithManyCellsSingleTarget", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			return heap.Undefined
		})
		target := cx.NewPlainObject()
		n := scale(50000, 5000)
		func() {
			frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
			fr := engine.FinalizationRegistryData(heap.ObjectValue(frObj))
			for i := range n {
				fr.Register(nil, target, heap.Number(float64(i)), heap.Undefined)
			}
		}()
		for range 40 {
			runtime.GC()
			if engine.FinalizationQueueActiveRegistries(cx) == 0 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if got := engine.FinalizationQueueActiveRegistries(cx); got != 0 {
			t.Errorf("active registries after registry GC = %d, want 0", got)
		}
		runtime.KeepAlive(target)
	})
}

func TestEvaluatedModuleReleasesBodyAndFn(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "Sync",
			src:  `const _unused = "` + strings.Repeat("A", 1<<14) + `".length; export function f() { return 42; }`,
		},
		{
			name: "TLA",
			src:  `await Promise.resolve(); const _unused = "` + strings.Repeat("B", 1<<14) + `".length; export function f() { return 42; }`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)

			m, err := cx.ParseModule(nil, "mod.mjs", tc.src, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Link(); err != nil {
				t.Fatal(err)
			}
			bodyWeak, fnWeak := engine.WeakModuleBodyAndFn(m)
			if bodyWeak.Value() == nil || fnWeak.Value() == nil {
				t.Fatal("linked module missing body or fn before evaluation")
			}

			p, err := m.Evaluate()
			if err != nil {
				t.Fatal(err)
			}
			for {
				ran, err := cx.RunJobs()
				if err != nil {
					t.Fatal(err)
				}
				if !ran {
					break
				}
			}
			if st, _ := engine.PromiseStateOf(p); st != engine.PromiseFulfilled {
				t.Fatalf("module promise state = %v, want fulfilled", st)
			}

			for range 20 {
				runtime.GC()
				if bodyWeak.Value() == nil && fnWeak.Value() == nil {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if bodyWeak.Value() != nil {
				t.Error("evaluated module still retains m.body")
			}
			if fnWeak.Value() != nil {
				t.Error("evaluated module still retains m.fn")
			}

			// Verify exported function still works after m.body and m.fn are cleared.
			ns, err := m.GetModuleNamespace()
			if err != nil {
				t.Fatal(err)
			}
			fnVal := cx.Get(ns.Object(), heap.NamedKey(cx.Intern("f")))
			got := cx.Call(fnVal.Object(), heap.Undefined)
			if got.Number() != 42 {
				t.Errorf("f() = %v, want 42", got)
			}
			runtime.KeepAlive(m)
		})
	}
}

func TestSettledPromiseResolveFunctionReleasesPromiseAndResult(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	var weakBig weak.Pointer[heap.Object]
	cx.Define(heap.RealmGlobal(engine.RealmPartOf(cx)), cx.Intern("makeBig"), cx.NewFunction("makeBig", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		o := cx.NewPlainObject()
		weakBig = weak.Make(o.Object())
		return o
	}), heap.FlagsData)

	evalHelperTestScript(t, cx, "resolve_keep.js", `
		var keep;
		new Promise(r => {
			keep = r;
			r(makeBig());
		});
	`)
	if weakBig.Value() == nil {
		t.Fatal("makeBig did not run")
	}

	for range 20 {
		runtime.GC()
		if weakBig.Value() == nil {
			break
		}
	}
	if weakBig.Value() != nil {
		t.Error("retained Promise resolve function still pins the settled Promise and its result")
	}

	// Calling keep again must remain a no-op.
	evalHelperTestScript(t, cx, "resolve_again.js", `keep(123);`)
	runtime.KeepAlive(cx)
}

func TestPromiseCombinatorShortCircuitReleasesValues(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "Promise.all",
			src: `
				var never = new Promise(() => {});
				Promise.all([Promise.resolve(makeBig()), never, Promise.reject("boom")]).catch(() => {});
			`,
		},
		{
			name: "Promise.all retained reject",
			src: `
				var keep;
				function C(executor) { return new Promise(executor); }
				C.resolve = x => x;
				Promise.all.call(C, [
					{then(resolve) { resolve(makeBig()); }},
					{then(resolve, reject) { keep = reject; }}
				]);
			`,
		},
		{
			name: "Promise.allKeyed",
			src: `
				var never = new Promise(() => {});
				Promise.allKeyed({ a: Promise.resolve(makeBig()), b: never, c: Promise.reject("boom") }).catch(() => {});
			`,
		},
		{
			name: "Promise.any",
			src: `
				var never = new Promise(() => {});
				Promise.any([Promise.reject(makeBig()), never, Promise.resolve("ok")]);
			`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)

			var weakBig weak.Pointer[heap.Object]
			cx.Define(heap.RealmGlobal(engine.RealmPartOf(cx)), cx.Intern("makeBig"), cx.NewFunction("makeBig", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				o := cx.NewPlainObject()
				weakBig = weak.Make(o.Object())
				return o
			}), heap.FlagsData)

			evalHelperTestScript(t, cx, "combinator.js", tc.src)
			for {
				ran, err := cx.RunJobs()
				if err != nil {
					t.Fatal(err)
				}
				if !ran {
					break
				}
			}

			for range 20 {
				runtime.GC()
				if weakBig.Value() == nil {
					break
				}
			}
			if weakBig.Value() != nil {
				t.Errorf("%s short-circuit still retains settled element value via pending promise reaction", tc.name)
			}
			runtime.KeepAlive(cx)
		})
	}
}

func TestFinalizationQueueRegistriesShrink(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	cb := cx.NewFunction("cb", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		return heap.Undefined
	})
	const count = 128
	func() {
		regs := make([]*heap.Object, count)
		for i := range regs {
			regs[i] = cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
		}
		if got := engine.FinalizationQueueActiveRegistries(cx); got != count {
			t.Fatalf("active registries = %d, want %d", got, count)
		}
		runtime.KeepAlive(regs)
	}()

	for range 40 {
		runtime.GC()
		if engine.FinalizationQueueActiveRegistries(cx) == 0 && engine.FinalizationQueueRegistriesPeak(cx) == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if got := engine.FinalizationQueueActiveRegistries(cx); got != 0 {
		t.Errorf("active registries after GC = %d, want 0", got)
	}
	if peak := engine.FinalizationQueueRegistriesPeak(cx); peak >= 64 {
		t.Errorf("registriesPeak after GC = %d, want < 64", peak)
	}
}

func TestInternedShortKeysReclaimedAfterGCAndIdleEval(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	evalHelperTestScript(t, cx, "keys.js", `
		(() => {
			const o = {};
			for (let i = 0; i < 200000; i++) {
				o["k" + i] = i;
			}
		})();
	`)
	weakKey := weak.Make(cx.Intern("k199999"))

	// Two GC + top-level evaluation cycles: first demotes strong -> weak, second sweeps and shrinks.
	for range 10 {
		runtime.GC()
		evalHelperTestScript(t, cx, "noop.js", `1 + 1`)
		if weakKey.Value() == nil {
			break
		}
	}
	if weakKey.Value() != nil {
		t.Error("interned short key was not demoted and reclaimed after GC + idle top-level eval")
	}
}

func TestAtomicsWaitAsyncOrphanPrunedInLoops(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "syncLoop",
			src: `
				for (let i = 0; i < 200; i++) {
					const sab = new SharedArrayBuffer(16);
					Atomics.waitAsync(new Int32Array(sab), 0, 0);
					if (i % 20 === 19) hostGC();
				}
			`,
		},
		{
			name: "microtaskLoop",
			src: `
				let i = 0;
				function step() {
					if (i >= 200) return;
					const sab = new SharedArrayBuffer(16);
					Atomics.waitAsync(new Int32Array(sab), 0, 0);
					i++;
					if (i % 20 === 0) hostGC();
					Promise.resolve().then(step);
				}
				Promise.resolve().then(step);
			`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)

			var maxWaiters int
			cx.Define(heap.RealmGlobal(engine.RealmPartOf(cx)), cx.Intern("hostGC"), cx.NewFunction("hostGC", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				runtime.GC()
				time.Sleep(time.Millisecond)
				allLen, _, _, _, _ := engine.AsyncWaitersStats(cx)
				if allLen > maxWaiters {
					maxWaiters = allLen
				}
				return heap.Undefined
			}), heap.FlagsData)

			evalHelperTestScript(t, cx, "waiters.js", tc.src)
			for {
				ran, err := cx.RunJobs()
				if err != nil {
					t.Fatal(err)
				}
				if !ran {
					break
				}
			}
			// Final GC + RunJobs to confirm all orphan waiters are reclaimed.
			for range 10 {
				runtime.GC()
				time.Sleep(time.Millisecond)
				_, _ = cx.RunJobs()
				allLen, _, _, _, _ := engine.AsyncWaitersStats(cx)
				if allLen == 0 {
					break
				}
			}
			allLen, _, _, _, _ := engine.AsyncWaitersStats(cx)
			if maxWaiters >= 150 {
				t.Errorf("%s: peak waiters during loop = %d, want bounded (< 150)", tc.name, maxWaiters)
			}
			if allLen != 0 {
				t.Errorf("%s: waiters remaining after loop and GC = %d, want 0", tc.name, allLen)
			}
		})
	}
}

func TestFinalizationRegistryMicrotaskCheckpoint(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	evalHelperTestScript(t, cx, "fr-microtask.js", `
		var log = [];
		var fr = new FinalizationRegistry(function(held) {
			log.push("cleanup:" + held);
			Promise.resolve().then(function() {
				log.push("micro:" + held);
			});
		});
		(function() {
			fr.register({}, "a");
			fr.register({}, "b");
		})();
	`)
	for range 20 {
		runtime.GC()
		time.Sleep(time.Millisecond)
		if _, err := cx.RunJobs(); err != nil {
			t.Fatal(err)
		}
		v := evalHelperTestScript(t, cx, "check.js", `log.length`)
		if v.Number() >= 4 {
			break
		}
	}
	got := string(cx.ToString(evalHelperTestScript(t, cx, "join.js", `log.join(",")`)))
	if got != "cleanup:a,micro:a,cleanup:b,micro:b" && got != "cleanup:b,micro:b,cleanup:a,micro:a" {
		t.Errorf("log = %q, want microtask to drain between cleanup callbacks", got)
	}
}

func TestLoadImportedModuleReentrantMismatch(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	m1 := cx.CreateDefaultExportSyntheticModule(heap.Number(1), nil)
	m2 := cx.CreateDefaultExportSyntheticModule(heap.Number(2), nil)

	var mainMod *engine.Module
	var err error
	mainMod, err = cx.ParseModule(nil, "main.mjs", `import { default as x } from "dep";`, nil)
	if err != nil {
		t.Fatal(err)
	}
	var calls int
	cx.SetHostLoadImportedModule(func(cx *engine.ExecutionContext, referrer *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
		calls++
		if calls == 1 {
			// Reentrantly link mainMod so ref.loaded["dep"] is populated with m1 before
			// the outer call returns m2.
			if err := mainMod.Link(); err != nil {
				return nil, err
			}
			return m2, nil
		}
		return m1, nil
	})
	err = mainMod.Link()
	if err == nil {
		t.Fatal("Link succeeded when reentrant loader returned a different module, want TypeError")
	}
}

func TestDeferredNamespaceEvaluatedReadZeroAlloc(t *testing.T) {
	if engine.ValidateExec {
		t.Skip("validation checks allocate")
	}
	for _, tc := range []struct {
		name      string
		synthetic bool
	}{
		{
			name:      "SourceText",
			synthetic: false,
		},
		{
			name:      "Synthetic",
			synthetic: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)

			var dep *engine.Module
			var err error
			if tc.synthetic {
				dep = cx.CreateDefaultExportSyntheticModule(heap.Number(42), nil)
			} else {
				dep, err = cx.ParseModule(nil, "dep.mjs", `export default 42;`, nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			cx.SetHostLoadImportedModule(func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, _ engine.ModuleRequest) (*engine.Module, error) {
				return dep, nil
			})
			mainMod, err := cx.ParseModule(nil, "main.mjs", `
				import defer * as ns from "dep";
				globalThis.read = () => ns.default;
			`, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := mainMod.Evaluate(); err != nil {
				t.Fatal(err)
			}
			readFn := cx.Get(heap.RealmGlobal(engine.RealmPartOf(cx)), heap.NamedKey(cx.Intern("read"))).Object()
			// First call evaluates the deferred module.
			if got := cx.Call(readFn, heap.Undefined); got.Number() != 42 {
				t.Fatalf("first read = %v, want 42", got)
			}
			if allocs := testing.AllocsPerRun(50, func() {
				if got := cx.Call(readFn, heap.Undefined); got.Number() != 42 {
					t.Fatalf("read = %v, want 42", got)
				}
			}); allocs != 0 {
				t.Errorf("evaluated deferred namespace read allocated %v times, want 0", allocs)
			}
		})
	}
}

func TestTruncateElementsReleasesBackingAtQuarter(t *testing.T) {
	cx := newTestContext(t)
	const size = 4 * (heap.PollChunk + 1)
	elems := make([]heap.Value, size)
	backing := weak.Make(&elems[0])
	a := cx.NewArray(elems)
	heap.PollerTruncateElements(engine.PollerOf(cx), a, size/2)
	heap.PollerTruncateElements(engine.PollerOf(cx), a, size/4)
	runtime.GC()
	if backing.Value() != nil {
		t.Error("successive truncations retained the original element storage")
	}
	runtime.KeepAlive(a)
}

func TestCachedFunctionReleasesInheritedValue(t *testing.T) {
	// Disable automatic GC and drain any in-flight cycle so background GC
	// cannot advance the epoch and rotate the code cache before the test's
	// explicit sweep.
	oldGC := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(oldGC)
	runtime.GC()

	cx := newTestContext(t)
	v := evalHelperTestScript(t, cx, "holder.js", `
		globalThis.keepScript = () => {};
		(() => {
			const value = {};
			new Function("o", "return (() => o.x)()")(Object.create({x: value}));
			return value;
		})()
	`)
	wp := weak.Make(v.Object())
	runtime.GC()
	evalHelperTestScript(t, cx, "idle.js", "0")
	if engine.FuncCacheLen(cx) != 1 {
		t.Fatal("expected the dynamic function to remain cached")
	}
	for range 10 {
		runtime.GC()
		if wp.Value() == nil {
			break
		}
	}
	if wp.Value() != nil {
		t.Error("cached nested function retained inherited value")
	}
	runtime.KeepAlive(cx)
}

func TestReusedResolvingFunctionsPruneDeadCombinators(t *testing.T) {
	cx := newTestContext(t)
	reject := evalHelperTestScript(t, cx, "pair.js", `
		const pair = Promise.withResolvers();
		function C(executor) {
			executor(pair.resolve, pair.reject);
			return pair.promise;
		}
		C.resolve = x => x;
		function run() {
			Promise.all.call(C, [
				{then(resolve) { resolve({}); }},
				{then() {}}
			]);
		}
		pair.reject
	`)
	for range 8 {
		evalHelperTestScript(t, cx, "reuse.js", "run()")
		runtime.GC()
	}
	if got := engine.CombinatorCount(reject); got > 2 {
		t.Errorf("reused pair kept %d hooks after collection", got)
	}
	runtime.KeepAlive(cx)
}

type countdownPoller struct {
	remaining int
}

type testPollInterrupt struct{}

func (p *countdownPoller) Poll() {
	p.remaining--
	if p.remaining == 0 {
		panic(testPollInterrupt{})
	}
}

func TestCodeCacheRotateWithoutPruneAndNoShadingRealms(t *testing.T) {
	t.Run("RotateWithoutPruneInSameWindow", func(t *testing.T) {
		oldGC := debug.SetGCPercent(-1)
		defer debug.SetGCPercent(oldGC)
		runtime.GC()

		cx := newTestContext(t)

		// Populate one entry in a child realm, drop the realm, and run one GC cycle (< 2 cycles
		// elapsed since pruneEpoch) so the entry is dead when hot fills up.
		var childGlobalWeak weak.Pointer[heap.Object]
		func() {
			child := cx.CreateRealm(builtin.Install)
			childGlobalWeak = weak.Make(child.GlobalObject().Object())
			evalHelperTestScript(t, child, "child.js", `new Function("return -1")`)
		}()
		runtime.GC()
		if childGlobalWeak.Value() != nil {
			t.Fatal("child realm global was not collected by GC")
		}

		// Capture hot/cold counts inside the script before exitReclaim runs sweepCodeCache.
		var gotHot, gotCold int
		cx.Define(heap.RealmGlobal(engine.RealmPartOf(cx)), cx.Intern("captureCounts"), cx.NewFunction("captureCounts", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			gotHot, gotCold = engine.CodeCacheGenCounts(cx)
			return heap.Undefined
		}), heap.FlagsData)

		// 1 dead entry + 256 live entries exceed the hot generation budget; the rotation
		// must skip pruneHotCodeCache (< 2 GC cycles) and move hot -> cold with the dead
		// entry still intact (total 257 entries across hot and cold).
		evalHelperTestScript(t, cx, "fill.js", `
			for (let i = 0; i < 256; i++) {
				new Function("return " + i);
			}
			captureCounts();
		`)
		if gotHot == 0 || gotCold == 0 || gotHot+gotCold != 257 {
			t.Errorf("hot=%d cold=%d after 256 inserts with 1 dead entry, want hot>0, cold>0, hot+cold==257", gotHot, gotCold)
		}
		runtime.KeepAlive(cx)
	})

	t.Run("NoShadingDeadRealmsUnderConcurrentGC", func(t *testing.T) {
		cx := newTestContext(t)

		const deadCount = 16
		deadRealms := make([]weak.Pointer[heap.Object], deadCount)
		func() {
			for i := range deadCount {
				child := cx.CreateRealm(builtin.Install)
				deadRealms[i] = weak.Make(child.GlobalObject().Object())
				evalHelperTestScript(t, child, fmt.Sprintf("child_%d.js", i), fmt.Sprintf(`new Function("return %d")`, i))
			}
		}()

		if runtime.GOARCH == "wasm" {
			for round := range 8 {
				runtime.GC()
				evalHelperTestScript(t, cx, "churn.js", fmt.Sprintf(`
					for (let i = 0; i < 300; i++) {
						new Function("return " + (%d * 1000 + i));
					}
				`, round))
				allDead := true
				for _, ref := range deadRealms {
					if ref.Value() != nil {
						allDead = false
						break
					}
				}
				if allDead {
					break
				}
			}
		} else {
			var cycles atomic.Int32
			var stop atomic.Bool
			var wg sync.WaitGroup
			wg.Go(func() {
				for !stop.Load() {
					runtime.GC()
					cycles.Add(1)
					runtime.Gosched()
				}
			})

			cx.Define(heap.RealmGlobal(engine.RealmPartOf(cx)), cx.Intern("shouldStop"), cx.NewFunction("shouldStop", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				if cycles.Load() >= 6 {
					return heap.True
				}
				runtime.Gosched()
				return heap.False
			}), heap.FlagsData)

			evalHelperTestScript(t, cx, "churn.js", `
				for (let i = 0; !shouldStop(); i++) {
					new Function("return " + i);
				}
			`)
			stop.Store(true)
			wg.Wait()
		}

		var alive int
		for _, ref := range deadRealms {
			if ref.Value() != nil {
				alive++
			}
		}
		if alive != 0 {
			t.Errorf("%d of %d dead child realms were shaded by code cache churn", alive, deadCount)
		}
		runtime.KeepAlive(cx)
	})
}

func TestAsyncParentListDefersSweepAndReclaimsModules(t *testing.T) {
	t.Run("DefersSweepWithinTwoCycles", func(t *testing.T) {
		oldGC := debug.SetGCPercent(-1)
		defer debug.SetGCPercent(oldGC)
		runtime.GC()

		cx := newTestContext(t)
		var l engine.TestAsyncParentList

		// Weaken one module, drop it, and run one GC cycle (< 2 cycles elapsed).
		var deadWeak weak.Pointer[engine.Module]
		func() {
			m := cx.CreateDefaultExportSyntheticModule(heap.Number(0), nil)
			deadWeak = weak.Make(m)
			l.Weaken(cx, l.Push(m))
		}()
		runtime.GC()
		if deadWeak.Value() != nil {
			t.Fatal("dead module was not collected by GC")
		}

		// Weakening 15 more modules crosses minWeakParentSweep (8) and 16 without sweeping
		// the dead entry, raising sweepAt instead.
		const extra = 15
		live := make([]*engine.Module, extra)
		for i := range extra {
			live[i] = cx.CreateDefaultExportSyntheticModule(heap.Number(float64(i+1)), nil)
			l.Weaken(cx, l.Push(live[i]))
		}
		if got := l.RetiredLen(); got != extra+1 {
			t.Errorf("retiredLen = %d, want %d (sweep should be deferred)", got, extra+1)
		}
		if got := l.SweepAt(); got < (extra+1)*2 {
			t.Errorf("sweepAt = %d, want >= %d", got, (extra+1)*2)
		}
		runtime.KeepAlive(live)
	})

	t.Run("ReclaimsModulesAcrossGCCycles", func(t *testing.T) {
		cx := newTestContext(t)
		var l engine.TestAsyncParentList

		const deadCount = 16
		deadMods := make([]weak.Pointer[engine.Module], deadCount)
		func() {
			for i := range deadCount {
				m := cx.CreateDefaultExportSyntheticModule(heap.Number(float64(i)), nil)
				deadMods[i] = weak.Make(m)
				l.Weaken(cx, l.Push(m))
			}
		}()

		if runtime.GOARCH == "wasm" {
			for range 8 {
				runtime.GC()
				for i := range 32 {
					m := cx.CreateDefaultExportSyntheticModule(heap.Number(float64(i)), nil)
					l.Weaken(cx, l.Push(m))
				}
				allDead := true
				for _, ref := range deadMods {
					if ref.Value() != nil {
						allDead = false
						break
					}
				}
				if allDead {
					break
				}
			}
		} else {
			var cycles atomic.Int32
			var stop atomic.Bool
			var wg sync.WaitGroup
			wg.Go(func() {
				for !stop.Load() {
					runtime.GC()
					cycles.Add(1)
					runtime.Gosched()
				}
			})

			for i := 0; cycles.Load() < 6; i++ {
				m := cx.CreateDefaultExportSyntheticModule(heap.Number(float64(i)), nil)
				l.Weaken(cx, l.Push(m))
				if i&63 == 0 {
					runtime.Gosched()
				}
			}
			stop.Store(true)
			wg.Wait()
		}

		var alive int
		for _, ref := range deadMods {
			if ref.Value() != nil {
				alive++
			}
		}
		if alive != 0 {
			t.Errorf("%d of %d dead modules were shaded by asyncParentList.sweep during churn", alive, deadCount)
		}

		// After two explicit GC cycles and enough weakens to hit sweepAt, dead nodes are swept.
		runtime.GC()
		runtime.GC()
		need := max(8, l.SweepAt())
		live := make([]*engine.Module, 0, need)
		for l.RetiredLen() < need {
			m := cx.CreateDefaultExportSyntheticModule(heap.Undefined, nil)
			live = append(live, m)
			l.Weaken(cx, l.Push(m))
			if l.RetiredLen() <= len(live) {
				break
			}
		}
		if got := l.RetiredLen(); got > len(live)+1 {
			t.Errorf("retiredLen after >= 2 GC cycles = %d, want <= %d", got, len(live)+1)
		}
		runtime.KeepAlive(live)
	})
}

func TestGetPrototypeFromConstructorIntlDoesNotInitTemporal(t *testing.T) {
	builtin.SetIntlHooks(builtin.IntlHooks{
		InitNamespace:            intlbuiltin.InstallNamespace,
		NumberToLocaleString:     intlbuiltin.NumberToLocaleString,
		BigIntToLocaleString:     intlbuiltin.BigIntToLocaleString,
		ArrayToLocaleString:      intlbuiltin.ArrayToLocaleString,
		TypedArrayToLocaleString: intlbuiltin.TypedArrayToLocaleString,
		DateToLocaleString:       intlbuiltin.DateToLocaleString,
		DateToLocaleDateString:   intlbuiltin.DateToLocaleDateString,
		DateTimeZoneName:         intlbuiltin.DateTimeZoneName,
		InitStringLocale:         intlbuiltin.InitStringLocale,
		InitTemporalLocale:       intlbuiltin.InitTemporalToLocaleString,
	})
	defer builtin.SetIntlHooks(builtin.IntlHooks{})

	cx := newTestContext(t)
	other := cx.CreateRealm(builtin.Install)

	if heap.RealmIntrinsic(engine.RealmPartOf(other), heap.IntrinsicTemporal) != nil {
		t.Fatal("Temporal intrinsic unexpectedly initialized in fresh realm")
	}
	if heap.RealmIntrinsic(engine.RealmPartOf(other), heap.IntrinsicIntlCollatorPrototype) != nil {
		t.Fatal("Intl.Collator.prototype unexpectedly initialized in fresh realm")
	}

	fn := evalHelperTestScript(t, other, "other.js", `
		function F() {}
		F.prototype = null;
		F
	`)
	cx.Define(heap.RealmGlobal(engine.RealmPartOf(cx)), cx.Intern("F"), fn, heap.FlagsData)

	obj := evalHelperTestScript(t, cx, "construct.js", `Reflect.construct(Intl.Collator, [], F)`)

	if heap.RealmIntrinsic(engine.RealmPartOf(other), heap.IntrinsicTemporal) != nil {
		t.Error("Reflect.construct(Intl.Collator, [], F) initialized FamilyTemporal in F's realm")
	}
	wantProto := heap.RealmIntrinsic(engine.RealmPartOf(other), heap.IntrinsicIntlCollatorPrototype)
	if wantProto == nil {
		t.Fatal("Intl.Collator.prototype was not initialized in F's realm")
	}
	if got := cx.ProtoOf(obj.Object()); got != wantProto {
		t.Errorf("prototype = %p, want F's realm Intl.Collator.prototype %p", got, wantProto)
	}
	if wantProto == cx.Intrinsic(heap.IntrinsicIntlCollatorPrototype) {
		t.Error("expected distinct Intl.Collator.prototype per realm")
	}
}

var _ poll.Poller = (*countdownPoller)(nil)

func TestFinalizationRegistryUnregisterPollInterrupt(t *testing.T) {
	// Register enough cells on shared and distinct targets so Unregister polls across
	// pacer.Step, poll.ShrinkSlice (last > 0), and removeTarget (last == 0).
	for interruptAt := 1; interruptAt <= 16; interruptAt++ {
		cx, _ := engine.NewExecutionContext(nil)
		cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			return heap.Undefined
		})
		frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
		fr := engine.FinalizationRegistryData(heap.ObjectValue(frObj))

		tok := cx.NewPlainObject()
		sharedTarget := cx.NewPlainObject()
		// 128 cells on sharedTarget trigger poll.ShrinkSlice during removal.
		for i := range 128 {
			fr.Register(nil, sharedTarget, heap.Number(float64(i)), tok)
		}
		// 128 distinct targets trigger removeTarget and map shrinking.
		distinctTargets := make([]heap.Value, 128)
		for i := range distinctTargets {
			distinctTargets[i] = cx.NewPlainObject()
			fr.Register(nil, distinctTargets[i], heap.Number(float64(i)), tok)
		}

		p := &countdownPoller{remaining: interruptAt}
		var interrupted bool
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(testPollInterrupt); ok {
						interrupted = true
						return
					}
					panic(r)
				}
			}()
			fr.Unregister(p, tok)
		}()

		if err := engine.FinalizationRegistryConsistent(fr); err != nil {
			t.Errorf("interruptAt=%d (interrupted=%v): inconsistent after Unregister interrupt: %v", interruptAt, interrupted, err)
		}

		// Re-invoking Unregister after interruption must complete cleanly without panicking.
		fr.Unregister(nil, tok)
		if err := engine.FinalizationRegistryConsistent(fr); err != nil {
			t.Errorf("interruptAt=%d: inconsistent after Unregister retry: %v", interruptAt, err)
		}
		cells, tokens, tokenCleanups, _, _ := engine.FinalizationRegistryStats(fr)
		if cells != 0 || tokens != 0 || tokenCleanups != 0 {
			t.Errorf("interruptAt=%d (interrupted=%v): after retry cells=%d tokens=%d tokenCleanups=%d, want all 0",
				interruptAt, interrupted, cells, tokens, tokenCleanups)
		}
		runtime.KeepAlive(tok)
		runtime.KeepAlive(sharedTarget)
		runtime.KeepAlive(distinctTargets)
		runtime.KeepAlive(frObj)
	}
}

func TestFinalizationQueueNextDeadCellPollInterrupt(t *testing.T) {
	for interruptAt := 1; interruptAt <= 6; interruptAt++ {
		cx, _ := engine.NewExecutionContext(nil)
		cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			return heap.Undefined
		})
		frObj1 := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
		frObj2 := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
		fr1 := engine.FinalizationRegistryData(heap.ObjectValue(frObj1))
		fr2 := engine.FinalizationRegistryData(heap.ObjectValue(frObj2))

		// Keep enough live targets to push the target table peak above minShrinkMapPeak
		// so shrinkTargetEntries polls when the dead target is taken.
		const extraTargets = 256
		liveTargets := make([]heap.Value, extraTargets)
		for i := range liveTargets {
			liveTargets[i] = cx.NewPlainObject()
			fr1.Register(nil, liveTargets[i], heap.Number(float64(i)), heap.Undefined)
		}
		// Unregister most live targets via a token so the next target removal shrinks entries.
		bulkTok := cx.NewPlainObject()
		for range 300 {
			fr1.Register(nil, cx.NewPlainObject(), heap.Undefined, bulkTok)
		}
		fr1.Unregister(nil, bulkTok)

		// Register a target across both registries, then drop it so GC queues it.
		func() {
			deadTarget := cx.NewPlainObject()
			fr1.Register(nil, deadTarget, heap.Number(1), heap.Undefined)
			fr1.Register(nil, deadTarget, heap.Number(2), heap.Undefined)
			fr2.Register(nil, deadTarget, heap.Number(3), heap.Undefined)
		}()

		for range 40 {
			runtime.GC()
			if engine.FinalizationPending(cx) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if !engine.FinalizationPending(cx) {
			t.Fatalf("interruptAt=%d: dead target was not queued after GC", interruptAt)
		}

		p := &countdownPoller{remaining: interruptAt}
		got := map[float64]bool{}
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(testPollInterrupt); ok {
						return
					}
					panic(r)
				}
			}()
			for {
				r, id, held, ok := engine.NextDeadCell(cx, p)
				if !ok {
					return
				}
				got[held.Number()] = true
				engine.RemoveFinalizationCell(r, p, id)
			}
		}()

		// Resume with a non-failing poller; all 3 dead cells must still be delivered.
		for {
			r, id, held, ok := engine.NextDeadCell(cx, nil)
			if !ok {
				break
			}
			got[held.Number()] = true
			engine.RemoveFinalizationCell(r, nil, id)
		}
		for _, want := range []float64{1, 2, 3} {
			if !got[want] {
				t.Errorf("interruptAt=%d: dead cell held=%v was lost across poll interrupt", interruptAt, want)
			}
		}
		if engine.FinalizationPending(cx) {
			t.Errorf("interruptAt=%d: FinalizationPending = true after draining all dead cells", interruptAt)
		}
		runtime.KeepAlive(liveTargets)
		runtime.KeepAlive(frObj1)
		runtime.KeepAlive(frObj2)
	}
}

func TestFinalizationQueueDrainDeadTokensPollInterrupt(t *testing.T) {
	for interruptAt := 1; interruptAt <= 16; interruptAt++ {
		cx, _ := engine.NewExecutionContext(nil)
		cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			return heap.Undefined
		})
		frObj1 := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
		frObj2 := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
		fr1 := engine.FinalizationRegistryData(heap.ObjectValue(frObj1))
		fr2 := engine.FinalizationRegistryData(heap.ObjectValue(frObj2))

		target := cx.NewPlainObject()
		const tokenCount = 4
		const cellsPerToken = 16
		func() {
			for range tokenCount {
				tok := cx.NewPlainObject()
				for i := range cellsPerToken {
					fr1.Register(nil, target, heap.Number(float64(i)), tok)
					fr2.Register(nil, target, heap.Number(float64(i)), tok)
				}
			}
		}()

		for range 40 {
			runtime.GC()
			if engine.FinalizationPending(cx) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if !engine.FinalizationPending(cx) {
			t.Fatalf("interruptAt=%d: dead tokens were not queued after GC", interruptAt)
		}

		p := &countdownPoller{remaining: interruptAt}
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(testPollInterrupt); ok {
						return
					}
					panic(r)
				}
			}()
			engine.DrainDeadTokens(cx, p)
		}()

		if err := engine.FinalizationRegistryConsistent(fr1); err != nil {
			t.Errorf("interruptAt=%d: fr1 inconsistent after DrainDeadTokens interrupt: %v", interruptAt, err)
		}
		if err := engine.FinalizationRegistryConsistent(fr2); err != nil {
			t.Errorf("interruptAt=%d: fr2 inconsistent after DrainDeadTokens interrupt: %v", interruptAt, err)
		}

		// Resume draining after interruption; all remaining tokens and owners must be cleaned up.
		for range 40 {
			runtime.GC()
			engine.DrainDeadTokens(cx, nil)
			_, tok1, tc1, _, _ := engine.FinalizationRegistryStats(fr1)
			_, tok2, tc2, _, _ := engine.FinalizationRegistryStats(fr2)
			if tok1 == 0 && tc1 == 0 && tok2 == 0 && tc2 == 0 && !engine.FinalizationPending(cx) {
				break
			}
			time.Sleep(time.Millisecond)
		}

		wantCells := tokenCount * cellsPerToken
		cells1, tok1, tc1, _, _ := engine.FinalizationRegistryStats(fr1)
		cells2, tok2, tc2, _, _ := engine.FinalizationRegistryStats(fr2)
		if cells1 != wantCells || tok1 != 0 || tc1 != 0 {
			t.Errorf("interruptAt=%d fr1: cells=%d tokens=%d tokenCleanups=%d, want %d/0/0",
				interruptAt, cells1, tok1, tc1, wantCells)
		}
		if cells2 != wantCells || tok2 != 0 || tc2 != 0 {
			t.Errorf("interruptAt=%d fr2: cells=%d tokens=%d tokenCleanups=%d, want %d/0/0",
				interruptAt, cells2, tok2, tc2, wantCells)
		}
		if engine.FinalizationPending(cx) {
			t.Errorf("interruptAt=%d: FinalizationPending = true after resume drain, want false", interruptAt)
		}
		runtime.KeepAlive(target)
		runtime.KeepAlive(frObj1)
		runtime.KeepAlive(frObj2)
	}
}

func TestDedupCleanupTableDetachPollInterrupt(t *testing.T) {
	// Populate enough keys so shrinking ownerKeys and entries polls, then verify detach
	// keeps maps consistent and returns cleanup to stop before any polled shrink can panic.
	const keep = 9000
	const peak = keep*4 + 2
	const minShrink = 64

	var table engine.TestDedupCleanupTable[int, int]
	var owner1Keys poll.PeakMap[int, struct{}]
	var owner2Keys poll.PeakMap[int, struct{}]

	objs := make([]*int, peak)
	for i := range peak {
		objs[i] = new(int)
		table.Add(i, 1, &owner1Keys, func() runtime.Cleanup {
			return runtime.AddCleanup(objs[i], func(int) {}, i)
		})
	}
	// Share key 0 with owner 2 so owner 1 detaching leaves owner 2 attached.
	table.Add(0, 2, &owner2Keys, func() runtime.Cleanup {
		t.Fatal("shared key must not register a second cleanup")
		return runtime.Cleanup{}
	})

	// Detach keys keep..peak-2 so the next detach triggers ShrinkIfNeeded on both maps.
	for i := keep; i < peak-1; i++ {
		if c, stop := table.Detach(i, 1, &owner1Keys); stop {
			c.Stop()
		}
	}

	// Detach key peak-1 (last owner) and interrupt during Shrink.
	c, stop := table.Detach(peak-1, 1, &owner1Keys)
	if !stop {
		t.Fatalf("Detach(last owner) stop = false, want true")
	}
	c.Stop()
	if table.OwnerCount(peak-1) != 0 {
		t.Errorf("OwnerCount(peak-1) = %d, want 0", table.OwnerCount(peak-1))
	}
	var interrupted bool
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(testPollInterrupt); ok {
					interrupted = true
					return
				}
				panic(r)
			}
		}()
		table.Shrink(&countdownPoller{remaining: 1}, peak-1, &owner1Keys, minShrink)
	}()
	if !interrupted {
		t.Error("expected Shrink to poll and interrupt")
	}

	// Detach remaining keys 1..keep-1 so only shared key 0 remains.
	for i := 1; i < keep; i++ {
		if c, stop := table.Detach(i, 1, &owner1Keys); stop {
			c.Stop()
		}
	}

	// Detach shared key 0 from owner 1: owner 2 must remain, stop must be false.
	if _, stop := table.Detach(0, 1, &owner1Keys); stop {
		t.Errorf("Detach(shared key, owner 1) stop = true, want false")
	}
	if got := table.OwnerCount(0); got != 1 {
		t.Errorf("OwnerCount(0) after owner 1 detach = %d, want 1", got)
	}
	if got := table.Len(); got != 1 {
		t.Errorf("table.Len() = %d, want 1", got)
	}

	// Detach shared key 0 from owner 2: cleanup must be returned to stop and table becomes empty.
	if c, stop := table.Detach(0, 2, &owner2Keys); !stop {
		t.Errorf("Detach(shared key, owner 2) stop = false, want true")
	} else {
		c.Stop()
	}
	if got := table.Len(); got != 0 {
		t.Errorf("table.Len() after final detach = %d, want 0", got)
	}
	runtime.KeepAlive(objs)
}

func TestFinalizationRegistryRemoveDeadTokenPollInterrupt(t *testing.T) {
	// Register enough distinct tokens so deleting one triggers r.tokens.ShrinkIfNeeded,
	// and enough cells on one token so removeDeadToken polls inside slices.Backward as well.
	const otherTokens = 100
	const cellsOnDead = poll.Interval + 4
	for interruptAt := 1; interruptAt <= 4; interruptAt++ {
		cx, _ := engine.NewExecutionContext(nil)
		cb := cx.NewFunction("cb", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			return heap.Undefined
		})
		frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
		fr := engine.FinalizationRegistryData(heap.ObjectValue(frObj))

		target := cx.NewPlainObject()
		deadTok := cx.NewPlainObject()
		for i := range cellsOnDead {
			fr.Register(nil, target, heap.Number(float64(i)), deadTok)
		}
		liveToks := make([]heap.Value, otherTokens)
		for i := range liveToks {
			liveToks[i] = cx.NewPlainObject()
			fr.Register(nil, target, heap.Number(float64(i)), liveToks[i])
		}
		// Unregister most live tokens so removing deadTok triggers ShrinkIfNeeded on r.tokens.
		for i := 10; i < otherTokens; i++ {
			fr.Unregister(nil, liveToks[i])
		}

		w := weak.Make(heap.ValueRawObject(deadTok))
		p := &countdownPoller{
			remaining: interruptAt,
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(testPollInterrupt); ok {
						return
					}
					panic(r)
				}
			}()
			engine.RemoveDeadToken(fr, p, w)
		}()

		if err := engine.FinalizationRegistryConsistent(fr); err != nil {
			t.Errorf("interruptAt=%d: inconsistent after RemoveDeadToken interrupt: %v", interruptAt, err)
		}

		// Resuming RemoveDeadToken must complete cleanly and leave no empty token slice.
		engine.RemoveDeadToken(fr, nil, w)
		if err := engine.FinalizationRegistryConsistent(fr); err != nil {
			t.Errorf("interruptAt=%d: inconsistent after RemoveDeadToken resume: %v", interruptAt, err)
		}
		cells, tokens, _, _, _ := engine.FinalizationRegistryStats(fr)
		if cells != cellsOnDead+10 || tokens != 10 {
			t.Errorf("interruptAt=%d: cells=%d tokens=%d, want %d, 10", interruptAt, cells, tokens, cellsOnDead+10)
		}
		runtime.KeepAlive(target)
		runtime.KeepAlive(deadTok)
		runtime.KeepAlive(liveToks)
		runtime.KeepAlive(frObj)
	}
}
