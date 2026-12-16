// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hajimehoshi/ekuma"
	"github.com/hajimehoshi/ekuma/internal/limits"
)

type entryMatrixFixture struct {
	vm       *ekuma.VM
	realm    *ekuma.Realm
	obj      ekuma.Value
	fn       ekuma.Value
	ctor     ekuma.Value
	sym      ekuma.Value
	script   *ekuma.Script
	module   *ekuma.Module
	resolver *ekuma.PromiseResolver
	unboundS *ekuma.UnboundScript
	unboundM *ekuma.UnboundModule
}

func newEntryMatrixFixture(t *testing.T) *entryMatrixFixture {
	t.Helper()
	ctx := t.Context()
	vm := &ekuma.VM{}
	realm := vm.NewRealm()

	obj, err := runScript(ctx, vm, "obj.js", `({ m() { return 1; }, x: 1, 0: 1 })`)
	if err != nil {
		t.Fatalf("create obj: %v", err)
	}
	fn := vm.FuncOf("fn", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		return 1, nil
	})
	ctor, err := runScript(ctx, vm, "ctor.js", `(function C() {})`)
	if err != nil {
		t.Fatalf("create ctor: %v", err)
	}
	sym, err := runScript(ctx, vm, "sym.js", `Symbol("s")`)
	if err != nil {
		t.Fatalf("create sym: %v", err)
	}
	script, err := realm.ParseScript(ctx, "s.js", `1 + 1`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	mod, err := realm.ParseModule(ctx, "m.mjs", `export const a = 1;`)
	if err != nil {
		t.Fatalf("ParseModule: %v", err)
	}
	_, resolver := realm.NewPromise()

	unboundS, err := ekuma.ParseUnboundScript(ctx, "u.js", `1`)
	if err != nil {
		t.Fatalf("ParseUnboundScript: %v", err)
	}
	unboundM, err := ekuma.ParseUnboundModule(ctx, "u.mjs", `export const b = 2;`)
	if err != nil {
		t.Fatalf("ParseUnboundModule: %v", err)
	}

	return &entryMatrixFixture{
		vm:       vm,
		realm:    realm,
		obj:      obj,
		fn:       fn,
		ctor:     ctor,
		sym:      sym,
		script:   script,
		module:   mod,
		resolver: resolver,
		unboundS: unboundS,
		unboundM: unboundM,
	}
}

func poisonVM(t *testing.T, vm *ekuma.VM) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := vm.AwaitJobs(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("poisonVM AwaitJobs: got %v, want context.Canceled", err)
	}
}

func assertVMUsable(t *testing.T, vm *ekuma.VM) {
	t.Helper()
	v, err := runScript(t.Context(), vm, "usable.js", `1 + 2`)
	if err != nil {
		t.Errorf("VM became unusable: %v", err)
		return
	}
	if v.Int() != 3 {
		t.Errorf("usable check = %d, want 3", v.Int())
	}
}

func assertForeignPanic(t *testing.T, p any) {
	t.Helper()
	s, ok := p.(string)
	if !ok || !strings.HasPrefix(s, "ekuma: value belongs to another VM") {
		t.Errorf("panic = %T(%v), want string with prefix %q", p, p, "ekuma: value belongs to another VM")
	}
}

type contextMethodCase struct {
	name string
	call func(ctx context.Context, f *entryMatrixFixture) error
}

func allContextMethodCases() []contextMethodCase {
	return []contextMethodCase{
		{
			name: "VM.ParseScript",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.vm.ParseScript(ctx, "p.js", `1`)
				return err
			},
		},
		{
			name: "VM.ParseModule",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.vm.ParseModule(ctx, "p.mjs", `export const x = 1;`)
				return err
			},
		},
		{
			name: "VM.ParseJSONModule",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.vm.ParseJSONModule(ctx, "p.json", `{"a":1}`)
				return err
			},
		},
		{
			name: "VM.AwaitJobs",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.vm.AwaitJobs(ctx)
				return err
			},
		},
		{
			name: "Realm.ParseScript",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.realm.ParseScript(ctx, "rp.js", `1`)
				return err
			},
		},
		{
			name: "Realm.ParseModule",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.realm.ParseModule(ctx, "rp.mjs", `export const x = 1;`)
				return err
			},
		},
		{
			name: "Realm.ParseJSONModule",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.realm.ParseJSONModule(ctx, "rp.json", `{"a":1}`)
				return err
			},
		},
		{
			name: "Script.Evaluate",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.script.Evaluate(ctx)
				return err
			},
		},
		{
			name: "Module.LoadRequestedModules",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.module.LoadRequestedModules(ctx)
			},
		},
		{
			name: "Module.Link",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.module.Link(ctx)
			},
		},
		{
			name: "Module.Evaluate",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.module.Evaluate(ctx)
				return err
			},
		},
		{
			name: "Module.Namespace",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.module.Namespace(ctx)
				return err
			},
		},
		{
			name: "PromiseResolver.Resolve",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.resolver.Resolve(ctx, 1)
			},
		},
		{
			name: "PromiseResolver.Reject",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.resolver.Reject(ctx, 1)
			},
		},
		{
			name: "Value.Get",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.obj.Get(ctx, "x")
				return err
			},
		},
		{
			name: "Value.GetWithValueKey",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.obj.GetWithValueKey(ctx, f.vm.ValueOf("x"))
				return err
			},
		},
		{
			name: "Value.Set",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.obj.Set(ctx, "x", 2)
			},
		},
		{
			name: "Value.SetWithValueKey",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.obj.SetWithValueKey(ctx, f.vm.ValueOf("x"), 2)
			},
		},
		{
			name: "Value.Delete",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.obj.Delete(ctx, "x")
			},
		},
		{
			name: "Value.DeleteWithValueKey",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.obj.DeleteWithValueKey(ctx, f.vm.ValueOf("x"))
			},
		},
		{
			name: "Value.Index",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.obj.Index(ctx, 0)
				return err
			},
		},
		{
			name: "Value.SetIndex",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.obj.SetIndex(ctx, 0, 2)
			},
		},
		{
			name: "Value.Call",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.obj.Call(ctx, "m")
				return err
			},
		},
		{
			name: "Value.CallWithValueKey",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.obj.CallWithValueKey(ctx, f.vm.ValueOf("m"))
				return err
			},
		},
		{
			name: "Value.Invoke",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.fn.Invoke(ctx)
				return err
			},
		},
		{
			name: "Value.InvokeWithThis",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.fn.InvokeWithThis(ctx, f.obj)
				return err
			},
		},
		{
			name: "Value.New",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.ctor.New(ctx)
				return err
			},
		},
		{
			name: "Value.InstanceOf",
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.obj.InstanceOf(ctx, f.ctor)
				return err
			},
		},
	}
}

func TestEntryMatrixPreCanceledContext(t *testing.T) {
	for _, tc := range allContextMethodCases() {
		t.Run(tc.name, func(t *testing.T) {
			f := newEntryMatrixFixture(t)
			cause := errors.New("pre-canceled")
			ctx, cancel := context.WithCancelCause(t.Context())
			cancel(cause)

			err := tc.call(ctx, f)
			if !errors.Is(err, cause) {
				t.Errorf("%s(canceled) err = %v, want %v", tc.name, err, cause)
			}
			checkUnusable(t, func() { f.vm.Global() })
		})
	}
}

func TestEntryMatrixReentrantOuterCanceled(t *testing.T) {
	for _, tc := range allContextMethodCases() {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newEntryMatrixFixture(t)
				outerCause := errors.New("outer-canceled")
				outerCtx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil)

				var innerReturned bool
				trigger := f.vm.FuncOf("trigger", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					cancel(outerCause)
					synctest.Wait()
					_ = tc.call(context.Background(), f)
					innerReturned = true
					return nil, nil
				})

				_, err := trigger.Invoke(outerCtx)
				if !errors.Is(err, outerCause) {
					t.Errorf("outer Invoke err = %v, want %v", err, outerCause)
				}
				if innerReturned {
					t.Errorf("%s returned normally despite canceled outer context", tc.name)
				}
				checkUnusable(t, func() { f.vm.Global() })
			})
		})
	}
}

func TestEntryMatrixDirectForeignOperand(t *testing.T) {
	type directForeignCase struct {
		name string
		call func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value)
	}
	cases := []directForeignCase{
		{
			name: "VM.ValueOf",
			call: func(_ context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				f.vm.ValueOf(foreign)
			},
		},
		{
			name: "Realm.ValueOf",
			call: func(_ context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				f.realm.ValueOf(foreign)
			},
		},
		{
			name: "VM.DetachArrayBuffer",
			call: func(_ context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				f.vm.DetachArrayBuffer(foreign)
			},
		},
		{
			name: "VM.NewSyntheticModule",
			call: func(_ context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				f.vm.NewSyntheticModule("m", map[string]ekuma.Value{
					"\xff": f.vm.ValueOf(1),
					"x":    foreign,
				})
			},
		},
		{
			name: "Realm.NewSyntheticModule",
			call: func(_ context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				f.realm.NewSyntheticModule("m", map[string]ekuma.Value{
					"\xff": f.realm.ValueOf(1),
					"x":    foreign,
				})
			},
		},
		{
			name: "VM.NewDefaultExportSyntheticModule",
			call: func(_ context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				f.vm.NewDefaultExportSyntheticModule("m", foreign)
			},
		},
		{
			name: "Realm.NewDefaultExportSyntheticModule",
			call: func(_ context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				f.realm.NewDefaultExportSyntheticModule("m", foreign)
			},
		},
		{
			name: "PromiseResolver.Resolve",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_ = f.resolver.Resolve(ctx, foreign)
			},
		},
		{
			name: "PromiseResolver.Reject",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_ = f.resolver.Reject(ctx, foreign)
			},
		},
		{
			name: "Value.GetWithValueKey",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_, _ = f.obj.GetWithValueKey(ctx, foreign)
			},
		},
		{
			name: "Value.Set",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_ = f.obj.Set(ctx, "k", foreign)
			},
		},
		{
			name: "Value.SetWithValueKey/key",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_ = f.obj.SetWithValueKey(ctx, foreign, 1)
			},
		},
		{
			name: "Value.SetWithValueKey/val",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_ = f.obj.SetWithValueKey(ctx, f.vm.ValueOf("k"), foreign)
			},
		},
		{
			name: "Value.DeleteWithValueKey",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_ = f.obj.DeleteWithValueKey(ctx, foreign)
			},
		},
		{
			name: "Value.SetIndex",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_ = f.obj.SetIndex(ctx, 0, foreign)
			},
		},
		{
			name: "Value.Call",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_, _ = f.obj.Call(ctx, "m", foreign)
			},
		},
		{
			name: "Value.CallWithValueKey/key",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_, _ = f.obj.CallWithValueKey(ctx, foreign)
			},
		},
		{
			name: "Value.CallWithValueKey/arg",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_, _ = f.obj.CallWithValueKey(ctx, f.vm.ValueOf("m"), foreign)
			},
		},
		{
			name: "Value.Invoke",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_, _ = f.fn.Invoke(ctx, foreign)
			},
		},
		{
			name: "Value.InvokeWithThis/this",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_, _ = f.fn.InvokeWithThis(ctx, foreign)
			},
		},
		{
			name: "Value.InvokeWithThis/arg",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_, _ = f.fn.InvokeWithThis(ctx, f.obj, foreign)
			},
		},
		{
			name: "Value.New",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_, _ = f.ctor.New(ctx, foreign)
			},
		},
		{
			name: "Value.InstanceOf/lhs",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_, _ = foreign.InstanceOf(ctx, f.ctor)
			},
		},
		{
			name: "Value.InstanceOf/rhs",
			call: func(ctx context.Context, f *entryMatrixFixture, foreign ekuma.Value) {
				_, _ = f.obj.InstanceOf(ctx, foreign)
			},
		},
	}

	for _, tc := range cases {
		t.Run("IdleHealthyForeign/"+tc.name, func(t *testing.T) {
			f := newEntryMatrixFixture(t)
			var other ekuma.VM
			foreign := other.Global()
			// Pass a pre-canceled ctx to confirm foreign-VM check precedes ctx.Err().
			canceled, cancel := context.WithCancel(t.Context())
			cancel()

			p := recoverHostPanic(func() { tc.call(canceled, f, foreign) })
			assertForeignPanic(t, p)
			assertVMUsable(t, f.vm)
			assertVMUsable(t, &other)
		})

		t.Run("IdleUnusableForeign/"+tc.name, func(t *testing.T) {
			f := newEntryMatrixFixture(t)
			var other ekuma.VM
			foreign := other.Global()
			poisonVM(t, &other)
			canceled, cancel := context.WithCancel(t.Context())
			cancel()

			checkUnusable(t, func() { tc.call(canceled, f, foreign) })
			assertVMUsable(t, f.vm)
		})

		t.Run("RunningHealthyForeignPoisonsVM/"+tc.name, func(t *testing.T) {
			f := newEntryMatrixFixture(t)
			var other ekuma.VM
			foreign := other.Global()

			outer := f.vm.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				p := recoverHostPanic(func() { tc.call(ctx, f, foreign) })
				assertForeignPanic(t, p)
				return 42, nil
			})
			if err := f.vm.Global().Set(t.Context(), "outer", outer); err != nil {
				t.Fatalf("Set outer: %v", err)
			}
			checkUnusable(t, func() { _, _ = runScript(t.Context(), f.vm, "call.js", `outer() + 1`) })
			checkUnusable(t, func() { f.vm.Global() })
			assertVMUsable(t, &other)
		})

		t.Run("RunningUnusableForeignPoisonsVM/"+tc.name, func(t *testing.T) {
			f := newEntryMatrixFixture(t)
			var other ekuma.VM
			foreign := other.Global()
			poisonVM(t, &other)

			outer := f.vm.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				checkUnusable(t, func() { tc.call(ctx, f, foreign) })
				return 42, nil
			})
			if err := f.vm.Global().Set(t.Context(), "outer", outer); err != nil {
				t.Fatalf("Set outer: %v", err)
			}
			checkUnusable(t, func() { _, _ = runScript(t.Context(), f.vm, "call.js", `outer() + 1`) })
			checkUnusable(t, func() { f.vm.Global() })
		})
	}

	t.Run("RunningOperandPassedToIdleHealthyOtherVM", func(t *testing.T) {
		f := newEntryMatrixFixture(t)
		var other ekuma.VM

		outer := f.vm.FuncOf("outer", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			p := recoverHostPanic(func() { other.ValueOf(f.obj) })
			assertForeignPanic(t, p)
			return 42, nil
		})
		if err := f.vm.Global().Set(t.Context(), "outer", outer); err != nil {
			t.Fatalf("Set outer: %v", err)
		}
		checkUnusable(t, func() { _, _ = runScript(t.Context(), f.vm, "call.js", `outer() + 1`) })
		checkUnusable(t, func() { f.vm.Global() })
		assertVMUsable(t, &other)
	})

	t.Run("RunningOperandPassedToIdleUnusableOtherVM", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			call func(other *ekuma.VM, v ekuma.Value)
		}{
			{
				name: "VM.ValueOf",
				call: func(other *ekuma.VM, v ekuma.Value) {
					other.ValueOf(v)
				},
			},
			{
				name: "VM.NewSyntheticModule",
				call: func(other *ekuma.VM, v ekuma.Value) {
					other.NewSyntheticModule("m", map[string]ekuma.Value{
						"x": v,
					})
				},
			},
			{
				name: "VM.NewDefaultExportSyntheticModule",
				call: func(other *ekuma.VM, v ekuma.Value) {
					other.NewDefaultExportSyntheticModule("m", v)
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newEntryMatrixFixture(t)
				var other ekuma.VM
				poisonVM(t, &other)

				outer := f.vm.FuncOf("outer", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					checkUnusable(t, func() { tc.call(&other, f.obj) })
					return 42, nil
				})
				if err := f.vm.Global().Set(t.Context(), "outer", outer); err != nil {
					t.Fatalf("Set outer: %v", err)
				}
				checkUnusable(t, func() { _, _ = runScript(t.Context(), f.vm, "call.js", `outer() + 1`) })
				checkUnusable(t, func() { f.vm.Global() })
			})
		}
	})
}

func TestEntryMatrixNestedForeignOperand(t *testing.T) {
	type nestedCase struct {
		name string
		call func(ctx context.Context, f *entryMatrixFixture, container any)
	}
	cases := []nestedCase{
		{
			name: "VM.ValueOf",
			call: func(_ context.Context, f *entryMatrixFixture, container any) {
				f.vm.ValueOf(container)
			},
		},
		{
			name: "Realm.ValueOf",
			call: func(_ context.Context, f *entryMatrixFixture, container any) {
				f.realm.ValueOf(container)
			},
		},
		{
			name: "PromiseResolver.Resolve",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_ = f.resolver.Resolve(ctx, container)
			},
		},
		{
			name: "PromiseResolver.Reject",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_ = f.resolver.Reject(ctx, container)
			},
		},
		{
			name: "Value.Set",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_ = f.obj.Set(ctx, "k", container)
			},
		},
		{
			name: "Value.SetWithValueKey",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_ = f.obj.SetWithValueKey(ctx, f.vm.ValueOf("k"), container)
			},
		},
		{
			name: "Value.SetIndex",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_ = f.obj.SetIndex(ctx, 0, container)
			},
		},
		{
			name: "Value.Call",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_, _ = f.obj.Call(ctx, "m", container)
			},
		},
		{
			name: "Value.CallWithValueKey",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_, _ = f.obj.CallWithValueKey(ctx, f.vm.ValueOf("m"), container)
			},
		},
		{
			name: "Value.Invoke",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_, _ = f.fn.Invoke(ctx, container)
			},
		},
		{
			name: "Value.InvokeWithThis",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_, _ = f.fn.InvokeWithThis(ctx, f.obj, container)
			},
		},
		{
			name: "Value.New",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_, _ = f.ctor.New(ctx, container)
			},
		},
	}

	wrapVariants := []struct {
		name string
		wrap func(v ekuma.Value) any
	}{
		{
			name: "Slice",
			wrap: func(v ekuma.Value) any {
				return []any{v}
			},
		},
		{
			name: "Map",
			wrap: func(v ekuma.Value) any {
				return map[string]any{
					"k": v,
				}
			},
		},
	}

	for _, wv := range wrapVariants {
		for _, tc := range cases {
			t.Run("IdleHealthyForeign/"+wv.name+"/"+tc.name, func(t *testing.T) {
				f := newEntryMatrixFixture(t)
				var other ekuma.VM
				// Pass a pre-canceled ctx to confirm nested foreign-VM check precedes ctx.Err().
				canceled, cancel := context.WithCancel(t.Context())
				cancel()

				p := recoverHostPanic(func() { tc.call(canceled, f, wv.wrap(other.Global())) })
				assertForeignPanic(t, p)
				assertVMUsable(t, f.vm)
				assertVMUsable(t, &other)
			})

			t.Run("IdleUnusableForeign/"+wv.name+"/"+tc.name, func(t *testing.T) {
				f := newEntryMatrixFixture(t)
				var other ekuma.VM
				foreign := other.Global()
				poisonVM(t, &other)
				canceled, cancel := context.WithCancel(t.Context())
				cancel()

				checkUnusable(t, func() { tc.call(canceled, f, wv.wrap(foreign)) })
				assertVMUsable(t, f.vm)
			})

			t.Run("RunningHealthyForeignPoisonsVM/"+wv.name+"/"+tc.name, func(t *testing.T) {
				f := newEntryMatrixFixture(t)
				var other ekuma.VM
				foreign := other.Global()
				outer := f.vm.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					p := recoverHostPanic(func() { tc.call(ctx, f, wv.wrap(foreign)) })
					assertForeignPanic(t, p)
					return 42, nil
				})
				if err := f.vm.Global().Set(t.Context(), "outer", outer); err != nil {
					t.Fatalf("Set outer: %v", err)
				}
				checkUnusable(t, func() { _, _ = runScript(t.Context(), f.vm, "call.js", `outer() + 1`) })
				checkUnusable(t, func() { f.vm.Global() })
				assertVMUsable(t, &other)
			})

			t.Run("PreCanceledRunningForeignOperandPoisonsForeignVM/"+wv.name+"/"+tc.name, func(t *testing.T) {
				f := newEntryMatrixFixture(t)
				var other ekuma.VM
				foreign := other.Global()
				canceled, cancel := context.WithCancel(t.Context())
				cancel()

				outer := other.FuncOf("outer", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					p := recoverHostPanic(func() { tc.call(canceled, f, wv.wrap(foreign)) })
					assertForeignPanic(t, p)
					return 42, nil
				})
				if err := other.Global().Set(t.Context(), "outer", outer); err != nil {
					t.Fatalf("Set outer: %v", err)
				}
				checkUnusable(t, func() { _, _ = runScript(t.Context(), &other, "call.js", `outer() + 1`) })
				checkUnusable(t, func() { other.Global() })
				assertVMUsable(t, f.vm)
			})
		}
	}
}

func TestEntryMatrixUnsupportedReceiverType(t *testing.T) {
	type unsupportedCase struct {
		name     string
		wantType ekuma.Type
		call     func(ctx context.Context, f *entryMatrixFixture) error
	}
	cases := []unsupportedCase{
		{
			name:     "Value.Get/Symbol",
			wantType: ekuma.TypeSymbol,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.sym.Get(ctx, "x")
				return err
			},
		},
		{
			name:     "Value.GetWithValueKey/Symbol",
			wantType: ekuma.TypeSymbol,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.sym.GetWithValueKey(ctx, f.vm.ValueOf("x"))
				return err
			},
		},
		{
			name:     "Value.Set/Symbol",
			wantType: ekuma.TypeSymbol,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.sym.Set(ctx, "x", 1)
			},
		},
		{
			name:     "Value.SetWithValueKey/Symbol",
			wantType: ekuma.TypeSymbol,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.sym.SetWithValueKey(ctx, f.vm.ValueOf("x"), 1)
			},
		},
		{
			name:     "Value.Delete/Symbol",
			wantType: ekuma.TypeSymbol,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.sym.Delete(ctx, "x")
			},
		},
		{
			name:     "Value.DeleteWithValueKey/Symbol",
			wantType: ekuma.TypeSymbol,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.sym.DeleteWithValueKey(ctx, f.vm.ValueOf("x"))
			},
		},
		{
			name:     "Value.Index/Symbol",
			wantType: ekuma.TypeSymbol,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.sym.Index(ctx, 0)
				return err
			},
		},
		{
			name:     "Value.SetIndex/Symbol",
			wantType: ekuma.TypeSymbol,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				return f.sym.SetIndex(ctx, 0, 1)
			},
		},
		{
			name:     "Value.Call/Symbol",
			wantType: ekuma.TypeSymbol,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.sym.Call(ctx, "m")
				return err
			},
		},
		{
			name:     "Value.CallWithValueKey/Symbol",
			wantType: ekuma.TypeSymbol,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.sym.CallWithValueKey(ctx, f.vm.ValueOf("m"))
				return err
			},
		},
		{
			name:     "Value.Invoke/Object",
			wantType: ekuma.TypeObject,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.obj.Invoke(ctx)
				return err
			},
		},
		{
			name:     "Value.InvokeWithThis/Object",
			wantType: ekuma.TypeObject,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.obj.InvokeWithThis(ctx, f.obj)
				return err
			},
		},
		{
			name:     "Value.New/Object",
			wantType: ekuma.TypeObject,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.obj.New(ctx)
				return err
			},
		},
		{
			name:     "Value.InstanceOf/Symbol",
			wantType: ekuma.TypeSymbol,
			call: func(ctx context.Context, f *entryMatrixFixture) error {
				_, err := f.obj.InstanceOf(ctx, f.sym)
				return err
			},
		},
		{
			name:     "Value.Get/Undefined",
			wantType: ekuma.TypeUndefined,
			call: func(ctx context.Context, _ *entryMatrixFixture) error {
				_, err := ekuma.Undefined().Get(ctx, "x")
				return err
			},
		},
		{
			name:     "Value.Invoke/Undefined",
			wantType: ekuma.TypeUndefined,
			call: func(ctx context.Context, _ *entryMatrixFixture) error {
				_, err := ekuma.Undefined().Invoke(ctx)
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newEntryMatrixFixture(t)
			canceled, cancel := context.WithCancel(t.Context())
			cancel()

			err := tc.call(canceled, f)
			ve, ok := errors.AsType[*ekuma.ValueError](err)
			if !ok || ve == nil {
				t.Errorf("%s(canceled) err = %T(%v), want *ekuma.ValueError", tc.name, err, err)
			} else if ve.Type != tc.wantType {
				t.Errorf("%s(canceled) ValueError.Type = %v, want %v", tc.name, ve.Type, tc.wantType)
			}
			assertVMUsable(t, f.vm)
		})
	}

	t.Run("VM.DetachArrayBuffer/Object", func(t *testing.T) {
		f := newEntryMatrixFixture(t)
		p := recoverHostPanic(func() { f.vm.DetachArrayBuffer(f.obj) })
		ve, ok := p.(*ekuma.ValueError)
		if !ok || ve == nil || ve.Type != ekuma.TypeObject {
			t.Errorf("DetachArrayBuffer(obj) panic = %T(%v), want *ekuma.ValueError(object)", p, p)
		}
		assertVMUsable(t, f.vm)
	})
}

func TestEntryMatrixUnusableReceiverVM(t *testing.T) {
	type unusableCase struct {
		name string
		call func(ctx context.Context, f *entryMatrixFixture)
	}
	var cases []unusableCase
	for _, tc := range allContextMethodCases() {
		cases = append(cases, unusableCase{
			name: tc.name,
			call: func(ctx context.Context, f *entryMatrixFixture) {
				_ = tc.call(ctx, f)
			},
		})
	}
	syncCases := []unusableCase{
		{
			name: "VM.InitialRealm",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.InitialRealm()
			},
		},
		{
			name: "VM.Global",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.Global()
			},
		},
		{
			name: "VM.NewRealm",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.NewRealm()
			},
		},
		{
			name: "VM.ValueOf",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.ValueOf(1)
			},
		},
		{
			name: "VM.FuncOf",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.FuncOf("f", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					return nil, nil
				})
			},
		},
		{
			name: "VM.NewArrayBuffer",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.NewArrayBuffer(nil)
			},
		},
		{
			name: "VM.DetachArrayBuffer",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.DetachArrayBuffer(f.obj)
			},
		},
		{
			name: "VM.NewPromise",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.NewPromise()
			},
		},
		{
			name: "VM.BindScript",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.BindScript(f.unboundS)
			},
		},
		{
			name: "VM.BindModule",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.BindModule(f.unboundM)
			},
		},
		{
			name: "VM.NewSyntheticModule",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.NewSyntheticModule("s", nil)
			},
		},
		{
			name: "VM.NewDefaultExportSyntheticModule",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.NewDefaultExportSyntheticModule("s", ekuma.Undefined())
			},
		},
		{
			name: "VM.SetLocale",
			call: func(_ context.Context, f *entryMatrixFixture) {
				_ = f.vm.SetLocale("en")
			},
		},
		{
			name: "VM.SetTimeZone",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.SetTimeZone(time.UTC)
			},
		},
		{
			name: "VM.SetClock",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.SetClock(nil)
			},
		},
		{
			name: "VM.SetRandomSource",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.SetRandomSource(rand.NewPCG(1, 2))
			},
		},
		{
			name: "VM.SetCanBlock",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.SetCanBlock(true)
			},
		},
		{
			name: "VM.SetModuleLoader",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.SetModuleLoader(nil)
			},
		},
		{
			name: "VM.SetImportMeta",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.SetImportMeta(nil)
			},
		},
		{
			name: "VM.SetUnhandledRejection",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.SetUnhandledRejection(nil)
			},
		},
		{
			name: "VM.WithContinuationData",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.WithContinuationData("d", func() {})
			},
		},
		{
			name: "VM.ContinuationData",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.vm.ContinuationData()
			},
		},
		{
			name: "Realm.Global",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.realm.Global()
			},
		},
		{
			name: "Realm.ValueOf",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.realm.ValueOf(1)
			},
		},
		{
			name: "Realm.FuncOf",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.realm.FuncOf("f", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					return nil, nil
				})
			},
		},
		{
			name: "Realm.NewArrayBuffer",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.realm.NewArrayBuffer(nil)
			},
		},
		{
			name: "Realm.NewPromise",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.realm.NewPromise()
			},
		},
		{
			name: "Realm.BindScript",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.realm.BindScript(f.unboundS)
			},
		},
		{
			name: "Realm.BindModule",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.realm.BindModule(f.unboundM)
			},
		},
		{
			name: "Realm.NewSyntheticModule",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.realm.NewSyntheticModule("s", nil)
			},
		},
		{
			name: "Realm.NewDefaultExportSyntheticModule",
			call: func(_ context.Context, f *entryMatrixFixture) {
				f.realm.NewDefaultExportSyntheticModule("s", ekuma.Undefined())
			},
		},
	}
	cases = append(cases, syncCases...)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newEntryMatrixFixture(t)
			poisonVM(t, f.vm)
			checkUnusable(t, func() { tc.call(t.Context(), f) })
		})
	}
}

func TestAwaitJobsClockEpochInvalidation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var vm ekuma.VM
		ctx := t.Context()
		base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

		var calls int
		vm.SetClock(func() time.Time {
			calls++
			if calls == 3 {
				// First AwaitJobs clock read: replace clock with one past the 1h deadline,
				// while returning the stale pre-deadline time.
				vm.SetClock(func() time.Time {
					return base.Add(2 * time.Hour)
				})
			}
			return base
		})

		if _, err := runScript(ctx, &vm, "wait.js", `
			var status = "pending";
			const sab = new SharedArrayBuffer(4);
			const r = Atomics.waitAsync(new Int32Array(sab), 0, 0, 3600 * 1000);
			r.value.then(v => { status = v; });
		`); err != nil {
			t.Fatalf("runScript: %v", err)
		}

		// With clockEpoch invalidation, AwaitJobs must re-evaluate the new clock immediately
		// rather than sleeping for the stale 1-hour timer.
		awaitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ran, err := vm.AwaitJobs(awaitCtx)
		if err != nil {
			t.Fatalf("AwaitJobs: %v", err)
		}
		if !ran {
			t.Errorf("AwaitJobs ran = false, want true")
		}
		got, err := vm.Global().Get(ctx, "status")
		if err != nil {
			t.Fatalf("Get status: %v", err)
		}
		if got.String() != "timed-out" {
			t.Errorf("status = %q, want %q", got.String(), "timed-out")
		}
	})
}

func TestEntryMatrixReceiverlessValueOperands(t *testing.T) {
	type receiverCase struct {
		name     string
		wantType ekuma.Type
		get      func(vm *ekuma.VM) ekuma.Value
	}
	receivers := []receiverCase{
		{
			name:     "Undefined",
			wantType: ekuma.TypeUndefined,
			get: func(_ *ekuma.VM) ekuma.Value {
				return ekuma.Undefined()
			},
		},
		{
			name:     "Null",
			wantType: ekuma.TypeNull,
			get: func(_ *ekuma.VM) ekuma.Value {
				return ekuma.Null()
			},
		},
		{
			name:     "Number",
			wantType: ekuma.TypeNumber,
			get: func(vm *ekuma.VM) ekuma.Value {
				return vm.ValueOf(1)
			},
		},
	}

	type opCase struct {
		name string
		call func(ctx context.Context, recv, a, b ekuma.Value) error
	}
	ops := []opCase{
		{
			name: "SetWithValueKey",
			call: func(ctx context.Context, recv, a, b ekuma.Value) error {
				return recv.SetWithValueKey(ctx, a, b)
			},
		},
		{
			name: "CallWithValueKey",
			call: func(ctx context.Context, recv, a, b ekuma.Value) error {
				_, err := recv.CallWithValueKey(ctx, a, b)
				return err
			},
		},
		{
			name: "InvokeWithThis",
			call: func(ctx context.Context, recv, a, b ekuma.Value) error {
				_, err := recv.InvokeWithThis(ctx, a, b)
				return err
			},
		},
		{
			name: "Invoke",
			call: func(ctx context.Context, recv, a, b ekuma.Value) error {
				_, err := recv.Invoke(ctx, a, b)
				return err
			},
		},
	}

	t.Run("UnusableAndRunningOperands", func(t *testing.T) {
		orders := []struct {
			name          string
			unusableFirst bool
		}{
			{
				name:          "UnusableFirst",
				unusableFirst: true,
			},
			{
				name:          "RunningFirst",
				unusableFirst: false,
			},
		}
		for _, rc := range receivers {
			for _, oc := range ops {
				for _, ord := range orders {
					t.Run(rc.name+"/"+oc.name+"/"+ord.name, func(t *testing.T) {
						var vm1 ekuma.VM
						v1 := vm1.Global()
						poisonVM(t, &vm1)

						var vm2 ekuma.VM
						recv := rc.get(&vm2)
						v2 := vm2.Global()

						outer := vm2.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
							a, b := v1, v2
							if !ord.unusableFirst {
								a, b = v2, v1
							}
							checkUnusable(t, func() { _ = oc.call(ctx, recv, a, b) })
							return 1, nil
						})
						if err := vm2.Global().Set(t.Context(), "outer", outer); err != nil {
							t.Fatalf("Set outer: %v", err)
						}
						checkUnusable(t, func() { _, _ = runScript(t.Context(), &vm2, "call.js", `outer() + 1`) })
						checkUnusable(t, func() { vm2.Global() })
					})
				}
			}
		}
	})

	t.Run("CrossVMOperands", func(t *testing.T) {
		for _, rc := range receivers {
			for _, oc := range ops {
				t.Run(rc.name+"/"+oc.name+"/BothIdle", func(t *testing.T) {
					var vm1 ekuma.VM
					var vm2 ekuma.VM
					recv := rc.get(&vm1)
					p := recoverHostPanic(func() {
						_ = oc.call(t.Context(), recv, vm1.Global(), vm2.Global())
					})
					assertForeignPanic(t, p)
					assertVMUsable(t, &vm1)
					assertVMUsable(t, &vm2)
				})

				t.Run(rc.name+"/"+oc.name+"/FirstRunning", func(t *testing.T) {
					var vm1 ekuma.VM
					var vm2 ekuma.VM
					recv := rc.get(&vm1)
					v1 := vm1.Global()
					v2 := vm2.Global()

					outer := vm1.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
						p := recoverHostPanic(func() {
							_ = oc.call(ctx, recv, v1, v2)
						})
						assertForeignPanic(t, p)
						return 1, nil
					})
					if err := vm1.Global().Set(t.Context(), "outer", outer); err != nil {
						t.Fatalf("Set outer: %v", err)
					}
					checkUnusable(t, func() { _, _ = runScript(t.Context(), &vm1, "call.js", `outer() + 1`) })
					checkUnusable(t, func() { vm1.Global() })
					assertVMUsable(t, &vm2)
				})

				t.Run(rc.name+"/"+oc.name+"/SecondRunning", func(t *testing.T) {
					var vm1 ekuma.VM
					var vm2 ekuma.VM
					recv := rc.get(&vm2)
					v1 := vm1.Global()
					v2 := vm2.Global()

					outer := vm2.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
						p := recoverHostPanic(func() {
							_ = oc.call(ctx, recv, v1, v2)
						})
						assertForeignPanic(t, p)
						return 1, nil
					})
					if err := vm2.Global().Set(t.Context(), "outer", outer); err != nil {
						t.Fatalf("Set outer: %v", err)
					}
					checkUnusable(t, func() { _, _ = runScript(t.Context(), &vm2, "call.js", `outer() + 1`) })
					checkUnusable(t, func() { vm2.Global() })
					assertVMUsable(t, &vm1)
				})
			}
		}
	})

	t.Run("SameVMHealthyOperands", func(t *testing.T) {
		for _, oc := range ops {
			t.Run(oc.name+"/Idle", func(t *testing.T) {
				var vm ekuma.VM
				err := oc.call(t.Context(), ekuma.Undefined(), vm.ValueOf("k"), vm.Global())
				ve, ok := errors.AsType[*ekuma.ValueError](err)
				if !ok || ve == nil || ve.Type != ekuma.TypeUndefined {
					t.Errorf("%s err = %T(%v), want *ekuma.ValueError(undefined)", oc.name, err, err)
				}
				assertVMUsable(t, &vm)
			})

			t.Run(oc.name+"/Running", func(t *testing.T) {
				var vm ekuma.VM
				k := vm.ValueOf("k")
				g := vm.Global()
				outer := vm.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					err := oc.call(ctx, ekuma.Undefined(), k, g)
					ve, ok := errors.AsType[*ekuma.ValueError](err)
					if !ok || ve == nil || ve.Type != ekuma.TypeUndefined {
						t.Errorf("%s err = %T(%v), want *ekuma.ValueError(undefined)", oc.name, err, err)
					}
					return 1, nil
				})
				if err := vm.Global().Set(t.Context(), "outer", outer); err != nil {
					t.Fatalf("Set outer: %v", err)
				}
				v, err := runScript(t.Context(), &vm, "call.js", `outer() + 1`)
				if err != nil {
					t.Fatalf("runScript: %v", err)
				}
				if v.Float() != 2 {
					t.Errorf("result = %v, want 2", v.Float())
				}
				assertVMUsable(t, &vm)
			})
		}
	})
}

func TestEntryMatrixUnsupportedReceiverNestedOperands(t *testing.T) {
	wrapVariants := []struct {
		name string
		wrap func(v ekuma.Value) any
	}{
		{
			name: "Slice",
			wrap: func(v ekuma.Value) any {
				return []any{v}
			},
		},
		{
			name: "Map",
			wrap: func(v ekuma.Value) any {
				return map[string]any{
					"k": v,
				}
			},
		},
	}

	hostedUnsupported := []struct {
		name string
		call func(ctx context.Context, f *entryMatrixFixture, container any)
	}{
		{
			name: "Symbol.Set",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_ = f.sym.Set(ctx, "k", container)
			},
		},
		{
			name: "Object.Invoke",
			call: func(ctx context.Context, f *entryMatrixFixture, container any) {
				_, _ = f.obj.Invoke(ctx, container)
			},
		},
	}

	for _, wv := range wrapVariants {
		for _, tc := range hostedUnsupported {
			t.Run(tc.name+"/"+wv.name+"/IdleReceiverRunningForeign", func(t *testing.T) {
				f := newEntryMatrixFixture(t)
				var other ekuma.VM
				foreign := other.Global()

				outer := other.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					p := recoverHostPanic(func() { tc.call(ctx, f, wv.wrap(foreign)) })
					assertForeignPanic(t, p)
					return 1, nil
				})
				if err := other.Global().Set(t.Context(), "outer", outer); err != nil {
					t.Fatalf("Set outer: %v", err)
				}
				checkUnusable(t, func() { _, _ = runScript(t.Context(), &other, "call.js", `outer() + 1`) })
				checkUnusable(t, func() { other.Global() })
				assertVMUsable(t, f.vm)
			})

			t.Run(tc.name+"/"+wv.name+"/RunningReceiverIdleForeign", func(t *testing.T) {
				f := newEntryMatrixFixture(t)
				var other ekuma.VM
				foreign := other.Global()

				outer := f.vm.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					p := recoverHostPanic(func() { tc.call(ctx, f, wv.wrap(foreign)) })
					assertForeignPanic(t, p)
					return 1, nil
				})
				if err := f.vm.Global().Set(t.Context(), "outer", outer); err != nil {
					t.Fatalf("Set outer: %v", err)
				}
				checkUnusable(t, func() { _, _ = runScript(t.Context(), f.vm, "call.js", `outer() + 1`) })
				checkUnusable(t, func() { f.vm.Global() })
				assertVMUsable(t, &other)
			})

			t.Run(tc.name+"/"+wv.name+"/UnusableForeign", func(t *testing.T) {
				f := newEntryMatrixFixture(t)
				var other ekuma.VM
				foreign := other.Global()
				poisonVM(t, &other)

				checkUnusable(t, func() { tc.call(t.Context(), f, wv.wrap(foreign)) })
				assertVMUsable(t, f.vm)
			})
		}

		t.Run("Undefined.Set/"+wv.name+"/UnusableOperand", func(t *testing.T) {
			var other ekuma.VM
			foreign := other.Global()
			poisonVM(t, &other)

			checkUnusable(t, func() { _ = ekuma.Undefined().Set(t.Context(), "k", wv.wrap(foreign)) })
		})

		t.Run("Undefined.Call/"+wv.name+"/MixedVMSecondRunning", func(t *testing.T) {
			var vm1, vm2 ekuma.VM
			v1 := vm1.Global()
			v2 := vm2.Global()

			outer := vm2.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				p := recoverHostPanic(func() {
					_, _ = ekuma.Undefined().Call(ctx, "m", wv.wrap(v1), wv.wrap(v2))
				})
				assertForeignPanic(t, p)
				return 1, nil
			})
			if err := vm2.Global().Set(t.Context(), "outer", outer); err != nil {
				t.Fatalf("Set outer: %v", err)
			}
			checkUnusable(t, func() { _, _ = runScript(t.Context(), &vm2, "call.js", `outer() + 1`) })
			checkUnusable(t, func() { vm2.Global() })
			assertVMUsable(t, &vm1)
		})

		t.Run("Undefined.Call/"+wv.name+"/MixedVMFirstRunning", func(t *testing.T) {
			var vm1, vm2 ekuma.VM
			v1 := vm1.Global()
			v2 := vm2.Global()

			outer := vm1.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				p := recoverHostPanic(func() {
					_, _ = ekuma.Undefined().Call(ctx, "m", wv.wrap(v1), wv.wrap(v2))
				})
				assertForeignPanic(t, p)
				return 1, nil
			})
			if err := vm1.Global().Set(t.Context(), "outer", outer); err != nil {
				t.Fatalf("Set outer: %v", err)
			}
			checkUnusable(t, func() { _, _ = runScript(t.Context(), &vm1, "call.js", `outer() + 1`) })
			checkUnusable(t, func() { vm1.Global() })
			assertVMUsable(t, &vm2)
		})
	}

	t.Run("Undefined.Set/SingleMapMixedVM", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		v1 := vm1.Global()
		v2 := vm2.Global()

		outer := vm2.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			p := recoverHostPanic(func() {
				_ = ekuma.Undefined().Set(ctx, "k", map[string]any{
					"a": v1,
					"b": v2,
				})
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "outer", outer); err != nil {
			t.Fatalf("Set outer: %v", err)
		}
		checkUnusable(t, func() { _, _ = runScript(t.Context(), &vm2, "call.js", `outer() + 1`) })
		checkUnusable(t, func() { vm2.Global() })
		assertVMUsable(t, &vm1)
	})

	t.Run("SharedContainerAfterDepthTruncation", func(t *testing.T) {
		f := newEntryMatrixFixture(t)
		var other ekuma.VM
		foreign := other.Global()

		leaf := []any{foreign}
		deep := leaf
		for range limits.MaxValueDepth - 2 {
			deep = []any{deep}
		}
		// leaf is first reached at limits.MaxValueDepth-1 (truncating leaf[0]), then again at depth 1.
		root := []any{deep, leaf}

		p := recoverHostPanic(func() { _ = f.sym.Set(t.Context(), "k", root) })
		assertForeignPanic(t, p)
		assertVMUsable(t, f.vm)
		assertVMUsable(t, &other)
	})
}

func TestEntryMatrixValueOfNestedContainerOrder(t *testing.T) {
	containers := []struct {
		name string
		make func(v ekuma.Value) any
	}{
		{
			name: "SliceBadFirst",
			make: func(v ekuma.Value) any {
				return []any{struct{}{}, v}
			},
		},
		{
			name: "SliceForeignFirst",
			make: func(v ekuma.Value) any {
				return []any{v, struct{}{}}
			},
		},
		{
			name: "MapBadFirst",
			make: func(v ekuma.Value) any {
				return map[string]any{
					"a": struct{}{},
					"b": v,
				}
			},
		},
		{
			name: "MapForeignFirst",
			make: func(v ekuma.Value) any {
				return map[string]any{
					"a": v,
					"b": struct{}{},
				}
			},
		},
	}

	targets := []struct {
		name string
		call func(f *entryMatrixFixture, x any)
	}{
		{
			name: "VM.ValueOf",
			call: func(f *entryMatrixFixture, x any) {
				_ = f.vm.ValueOf(x)
			},
		},
		{
			name: "Realm.ValueOf",
			call: func(f *entryMatrixFixture, x any) {
				_ = f.realm.ValueOf(x)
			},
		},
	}

	for _, tgt := range targets {
		for _, ctr := range containers {
			t.Run(tgt.name+"/"+ctr.name+"/RunningTargetIdleForeign", func(t *testing.T) {
				f := newEntryMatrixFixture(t)
				var other ekuma.VM
				foreign := other.Global()

				outer := f.vm.FuncOf("outer", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					p := recoverHostPanic(func() { tgt.call(f, ctr.make(foreign)) })
					assertForeignPanic(t, p)
					return 1, nil
				})
				if err := f.vm.Global().Set(t.Context(), "outer", outer); err != nil {
					t.Fatalf("Set outer: %v", err)
				}
				checkUnusable(t, func() { _, _ = runScript(t.Context(), f.vm, "call.js", `outer() + 1`) })
				checkUnusable(t, func() { f.vm.Global() })
				assertVMUsable(t, &other)
			})

			t.Run(tgt.name+"/"+ctr.name+"/RunningTargetUnusableForeign", func(t *testing.T) {
				f := newEntryMatrixFixture(t)
				var other ekuma.VM
				foreign := other.Global()
				poisonVM(t, &other)

				outer := f.vm.FuncOf("outer", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					checkUnusable(t, func() { tgt.call(f, ctr.make(foreign)) })
					return 1, nil
				})
				if err := f.vm.Global().Set(t.Context(), "outer", outer); err != nil {
					t.Fatalf("Set outer: %v", err)
				}
				checkUnusable(t, func() { _, _ = runScript(t.Context(), f.vm, "call.js", `outer() + 1`) })
				checkUnusable(t, func() { f.vm.Global() })
			})
		}
	}
}
