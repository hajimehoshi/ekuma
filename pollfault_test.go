// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"testing"

	"github.com/hajimehoshi/ekuma"
)

func vmPollFaultPoints(total uint64) []uint64 {
	if total == 0 {
		return nil
	}
	var edge, mid uint64 = 32, 64
	if testing.Short() || runtime.GOARCH == "wasm" {
		edge, mid = 8, 8
	}
	if total <= edge*2+mid {
		pts := make([]uint64, total)
		for i := range total {
			pts[i] = i + 1
		}
		return pts
	}
	pts := make([]uint64, 0, edge*2+mid)
	for k := uint64(1); k <= edge; k++ {
		pts = append(pts, k)
	}
	lo, hi := edge+1, total-edge
	if lo <= hi && mid > 1 {
		span := hi - lo
		for i := range mid {
			k := lo + (span*i)/(mid-1)
			if len(pts) == 0 || pts[len(pts)-1] < k {
				pts = append(pts, k)
			}
		}
	}
	for k := total - edge + 1; k <= total; k++ {
		if len(pts) == 0 || pts[len(pts)-1] < k {
			pts = append(pts, k)
		}
	}
	return pts
}

func runVMPollFaultScenario(t *testing.T, run func(ctx context.Context, vm *ekuma.VM) error) {
	t.Helper()
	ctx := context.Background()

	var totalPolls uint64
	func() {
		var baseVM ekuma.VM
		var baseErr error
		totalPolls, _ = ekuma.MeasureVMPoll(&baseVM, 0, func() {
			baseErr = run(ctx, &baseVM)
		})
		if baseErr != nil {
			t.Fatalf("baseline run failed: %v", baseErr)
		}
	}()
	runtime.GC()
	runtime.GC()

	if totalPolls == 0 {
		t.Fatal("baseline run performed 0 polls")
	}

	var interrupted int
	for _, k := range vmPollFaultPoints(totalPolls) {
		func() {
			var vm ekuma.VM
			var evalErr error
			polls, _ := ekuma.MeasureVMPoll(&vm, k, func() {
				evalErr = run(ctx, &vm)
			})
			if polls >= k {
				interrupted++
				if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
					t.Errorf("k=%d/%d (polls=%d): err = %v, want ErrPollBudgetExceeded", k, totalPolls, polls, evalErr)
				}
				checkUnusable(t, func() {
					_ = vm.Global()
				})
			} else if evalErr != nil {
				t.Errorf("k=%d/%d (polls=%d): unexpected err = %v before poll limit", k, totalPolls, polls, evalErr)
			}
		}()
		runtime.GC()
		runtime.GC()
	}
	if interrupted == 0 {
		t.Errorf("no fault point reached its poll limit (baseline totalPolls=%d)", totalPolls)
	}
}

func runVMScriptPollFault(t *testing.T, name, src string, setup func(ctx context.Context, vm *ekuma.VM) error) {
	t.Helper()
	runVMPollFaultScenario(t, func(ctx context.Context, vm *ekuma.VM) error {
		if setup != nil {
			if err := setup(ctx, vm); err != nil {
				return err
			}
		}
		script, err := vm.ParseScript(ctx, name, src)
		if err != nil {
			return err
		}
		_, err = script.Evaluate(ctx)
		return err
	})
}

func TestVMPollFaultExhaustive(t *testing.T) {
	t.Run("FinalizationRegistry", func(t *testing.T) {
		const src = `
			const fr = new FinalizationRegistry(v => v);
			const tok = {};
			const shared = {};
			for (let i = 0; i < 400; i++) {
				fr.register(shared, i, tok);
				fr.register({}, i, tok);
			}
			fr.unregister(tok);
			(() => {
				for (let i = 0; i < 64; i++) {
					fr.register({}, i);
				}
			})();
			hostGC();
			const pad = 'x'.repeat(70000);
			pad.length;
		`
		runVMScriptPollFault(t, "finalization.js", src, func(ctx context.Context, vm *ekuma.VM) error {
			return vm.Global().Set(ctx, "hostGC", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				runtime.GC()
				runtime.GC()
				return nil, nil
			})
		})
	})

	t.Run("WeakMapAndWeakSet", func(t *testing.T) {
		const src = `
			const wm1 = new WeakMap();
			const wm2 = new WeakMap();
			const ws = new WeakSet();
			const keys = [];
			for (let i = 0; i < 2400; i++) {
				const k = {};
				keys.push(k);
				wm1.set(k, i);
				wm2.set(k, { v: i });
				ws.add(k);
			}
			for (let i = 400; i < keys.length; i++) {
				wm2.delete(keys[i]);
				ws.delete(keys[i]);
			}
			for (let i = 0; i < 400; i++) {
				wm2.set(keys[i], i);
			}
			for (let i = 0; i < 300; i++) {
				wm1.delete(keys[i]);
				wm2.delete(keys[i]);
			}
			keys.length;
		`
		runVMScriptPollFault(t, "weakcollections.js", src, nil)
	})

	t.Run("AtomicsWaitAsync", func(t *testing.T) {
		const src = `
			const sab = new SharedArrayBuffer(16);
			const ia = new Int32Array(sab);
			const promises = [];
			for (let i = 0; i < 400; i++) {
				const r = Atomics.waitAsync(ia, 0, 0, i % 2 === 0 ? 60000 : Infinity);
				promises.push(r.value);
			}
			Atomics.notify(ia, 0, 380);
			const pad = 'a'.repeat(70000);
			pad.length + promises.length;
		`
		runVMScriptPollFault(t, "atomics_waitasync.js", src, nil)
	})

	t.Run("LazyFunctionMaterialize", func(t *testing.T) {
		const src = `
			const longKey = 'f'.repeat(70000);
			const obj = { [longKey](a, b, c) { return a + b + c; } };
			const fn = obj[longKey];
			fn.name.length + fn.length;
		`
		runVMScriptPollFault(t, "materialize.js", src, nil)
	})

	t.Run("ArraySpliceAndUnshift", func(t *testing.T) {
		const src = `
			const a = new Array(70000);
			for (let i = 0; i < a.length; i++) a[i] = { i };
			a.push(1, 2, 3, 4);
			a.splice(4, 32, 10, 20);
			a.unshift(1, 2, 3, 4, 5, 6, 7, 8);
			const p = [];
			for (let i = 0; i < 70000; i++) p.push(i);
			p.splice(4, 16, 1, 2, 3, 4);
			p.unshift(9, 8, 7, 6);
			a.length + p.length;
		`
		runVMScriptPollFault(t, "array_shifts.js", src, nil)
	})

	t.Run("AsyncModuleGraph", func(t *testing.T) {
		runVMPollFaultScenario(t, func(ctx context.Context, vm *ekuma.VM) error {
			vm.SetModuleLoader(func(ctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
				switch req.Specifier {
				case "leaf":
					return req.Realm.ParseModule(ctx, "leaf.mjs", `
						const s = 'x'.repeat(70000);
						await Promise.resolve(s.length);
						export const base = s.length;
					`)
				case "mid":
					return req.Realm.ParseModule(ctx, "mid.mjs", `
						import { base } from "leaf";
						await Promise.resolve(base);
						const t = 'y'.repeat(70000);
						export const val = base + t.length;
					`)
				default:
					return nil, fmt.Errorf("unexpected specifier %q", req.Specifier)
				}
			})
			mainMod, err := vm.ParseModule(ctx, "main.mjs", `
				import { val } from "mid";
				await Promise.resolve(val);
				const u = 'z'.repeat(70000);
				export const total = val + u.length;
			`)
			if err != nil {
				return err
			}
			_, err = mainMod.Evaluate(ctx)
			return err
		})
	})
}
