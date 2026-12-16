// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestFinalizationRegistryDeadTokenCleanup(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	cb := cx.NewFunction("cb", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
		return storage.Undefined
	})
	frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(storage.IntrinsicObjectPrototype), cb.Object())
	fr := engine.FinalizationRegistryData(storage.ObjectValue(frObj))
	if fr == nil {
		t.Fatal("FinalizationRegistryData returned nil")
	}

	target := cx.NewPlainObject()
	const count = 64
	func() {
		for i := range count {
			tok := cx.NewPlainObject()
			fr.Register(nil, target, storage.Number(float64(i)), tok)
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
	fr.Register(nil, target, storage.Number(1), liveTok)
	if !fr.Unregister(nil, liveTok) {
		t.Errorf("first Unregister(liveTok) = false, want true")
	}
	fr.Register(nil, target, storage.Number(2), liveTok)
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
	cb := cx.NewFunction("cb", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
		return storage.Undefined
	})
	frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(storage.IntrinsicObjectPrototype), cb.Object())
	fr := engine.FinalizationRegistryData(storage.ObjectValue(frObj))
	if fr == nil {
		t.Fatal("FinalizationRegistryData returned nil")
	}

	const peak = 256
	target := cx.NewPlainObject()
	toks := make([]storage.Value, peak)
	for i := range peak {
		toks[i] = cx.NewPlainObject()
		fr.Register(nil, target, storage.Number(float64(i)), toks[i])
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
	engine.PushPopFinalizationDeadBurst(cx, 2048)
	if got := engine.FinalizationQueueDeadCap(cx); got != 0 {
		t.Errorf("FinalizationQueueDeadCap after burst drain = %d, want 0", got)
	}

	runtime.KeepAlive(target)
	runtime.KeepAlive(toks)
	runtime.KeepAlive(frObj)
}

func TestFinalizationRegistryDiscardStopsCleanups(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	cb := cx.NewFunction("cb", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
		return storage.Undefined
	})
	frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(storage.IntrinsicObjectPrototype), cb.Object())
	fr := engine.FinalizationRegistryData(storage.ObjectValue(frObj))
	if fr == nil {
		t.Fatal("FinalizationRegistryData returned nil")
	}

	target := cx.NewPlainObject()
	tok := cx.NewPlainObject()
	fr.Register(nil, target, storage.Number(1), tok)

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
	target = storage.Undefined
	tok = storage.Undefined
	for range 5 {
		runtime.GC()
		time.Sleep(time.Millisecond)
	}
	if got := engine.FinalizationQueueDeadCap(cx); got != 0 {
		t.Errorf("FinalizationQueueDeadCap after discard and GC = %d, want 0", got)
	}
	runtime.KeepAlive(frObj)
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
			fnVal := cx.Get(ns.Object(), storage.NamedKey(cx.Intern("f")))
			got := cx.Call(fnVal.Object(), storage.Undefined)
			if got.Number() != 42 {
				t.Errorf("f() = %v, want 42", got)
			}
			runtime.KeepAlive(m)
		})
	}
}
