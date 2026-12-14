// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"unsafe"
	"weak"

	"github.com/hajimehoshi/ekuma"
)

func TestModuleNamespaceRealm(t *testing.T) {
	var vm ekuma.VM
	ctx := t.Context()
	m, err := vm.ParseModule(ctx, "dep", `export const name = "length"`)
	if err != nil {
		t.Fatal(err)
	}
	vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
		return m, nil
	})
	importer := func() weak.Pointer[ekuma.Realm] {
		r := vm.NewRealm()
		for _, src := range []string{`import.defer("dep")`, `import("dep")`} {
			p, err := runScriptInRealm(ctx, r, "import", src)
			if err != nil {
				t.Fatal(err)
			}
			state, ns := p.PromiseState()
			if state != ekuma.PromiseFulfilled {
				t.Fatalf("%s: %v, %v", src, state, ns)
			}
			if ekuma.ObjectCreationRealm(ns) != vm.InitialRealm() {
				t.Errorf("%s returned a namespace outside the module realm", src)
			}
		}
		return weak.Make(r)
	}()
	runtime.GC()
	if importer.Value() != nil {
		t.Error("cached namespaces retained the importing realm")
	}
	ns, err := m.Namespace(ctx)
	if err != nil {
		t.Fatal(err)
	}
	name, err := ns.Get(ctx, "name")
	if err != nil {
		t.Fatal(err)
	}
	if ekuma.ObjectCreationRealm(name) != vm.InitialRealm() {
		t.Error("namespace export was localized outside the module realm")
	}
}

func TestModuleEvaluationAndMetaRealm(t *testing.T) {
	var vm ekuma.VM
	ctx := t.Context()
	m, err := vm.ParseModule(ctx, "dep", `
		void import.meta;
		await Promise.resolve();
		export const v = 42;
	`)
	if err != nil {
		t.Fatal(err)
	}
	vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
		return m, nil
	})
	importer := func() weak.Pointer[ekuma.Realm] {
		r := vm.NewRealm()
		p, err := runScriptInRealm(ctx, r, "imp", `
			const sr = new ShadowRealm();
			Promise.all([import("dep"), import.defer("dep"), sr.importValue("dep", "v")]);
		`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vm.AwaitJobs(ctx); err != nil {
			t.Fatal(err)
		}
		state, res := p.PromiseState()
		if state != ekuma.PromiseFulfilled {
			t.Fatalf("imports did not fulfill: %v, %v", state, res)
		}
		return weak.Make(r)
	}()
	for range 3 {
		runtime.GC()
	}
	if importer.Value() != nil {
		t.Error("module evaluation capabilities or metadata retained the importing realm")
	}
	runtime.KeepAlive(m)
	runtime.KeepAlive(&vm)
}

func TestShortIdentifierSourceLifetime(t *testing.T) {
	var vm ekuma.VM
	source := func() weak.Pointer[byte] {
		src := "({qz: 1, zqxname: 2})" + strings.Repeat(" ", 16<<20)
		if _, err := vm.ParseScript(t.Context(), "keys", src); err != nil {
			t.Fatal(err)
		}
		return weak.Make(unsafe.StringData(src))
	}()
	runtime.GC()
	if source.Value() != nil {
		t.Error("interned identifiers retained the script source")
	}
	runtime.KeepAlive(&vm)
}

func TestForeignUnusableOperands(t *testing.T) {
	var vm, other ekuma.VM
	buf := other.NewArrayBuffer(nil)
	dep := other.NewDefaultExportSyntheticModule("dep", buf)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := other.AwaitJobs(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	checkUnusable(t, func() { vm.ValueOf(buf) })
	checkUnusable(t, func() { vm.DetachArrayBuffer(buf) })
	checkUnusable(t, func() { vm.NewSyntheticModule("m", map[string]ekuma.Value{"x": buf}) })
	vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
		return dep, nil
	})
	m, err := vm.ParseModule(t.Context(), "main", `import "dep"`)
	if err != nil {
		t.Fatal(err)
	}
	checkUnusable(t, func() { m.LoadRequestedModules(t.Context()) })
	checkUnusable(t, func() { vm.Global() })
}

func TestForeignInterruption(t *testing.T) {
	var vm, other ekuma.VM
	r := other.InitialRealm()
	obj := r.Global()
	bad := vm.FuncOf("bad", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		return []any{obj}, nil
	})
	fn := other.FuncOf("interrupt", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
		signal := recoverHostPanic(func() { ekuma.InterruptNow(r, context.Canceled) })
		if got := recoverHostPanic(func() { bad.Invoke(ctx) }); got != signal {
			t.Errorf("foreign callback result panicked with %v, want %v", got, signal)
		}
		return nil, nil
	})
	if _, err := fn.Invoke(t.Context()); !errors.Is(err, context.Canceled) {
		t.Errorf("Invoke: got %v, want context.Canceled", err)
	}
	checkUnusable(t, func() { vm.Global() })
}

func TestNestedForeignPanicPropagation(t *testing.T) {
	t.Run("ForeignInterrupt", func(t *testing.T) {
		var vm, other ekuma.VM
		r := other.InitialRealm()
		obj := r.Global()
		inner := vm.FuncOf("inner", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			return []any{obj}, nil
		})
		outer := vm.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			// Nested vm.run frame: inner unwinds while vm is still running.
			return inner.Invoke(ctx)
		})
		fn := other.FuncOf("interrupt", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			signal := recoverHostPanic(func() { ekuma.InterruptNow(r, context.Canceled) })
			var gotErr error
			gotPanic := recoverHostPanic(func() {
				_, gotErr = outer.Invoke(ctx)
			})
			if gotPanic != signal {
				t.Errorf("nested foreign panic = %v (err=%v), want %v", gotPanic, gotErr, signal)
			}
			return nil, nil
		})
		if _, err := fn.Invoke(t.Context()); !errors.Is(err, context.Canceled) {
			t.Errorf("Invoke: got %v, want context.Canceled", err)
		}
		checkUnusable(t, func() { vm.Global() })
	})

	t.Run("ForeignInternalError", func(t *testing.T) {
		var vm, other ekuma.VM
		sentinel := errors.New("boom")
		fail := ekuma.InternalFailureFunc(&other, sentinel)
		obj := other.Global()
		inner := vm.FuncOf("inner", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			return []any{obj}, nil
		})
		outer := vm.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			return inner.Invoke(ctx)
		})
		trigger := other.FuncOf("trigger", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			signal := recoverHostPanic(func() { fail.Invoke(ctx) })
			var gotErr error
			gotPanic := recoverHostPanic(func() {
				_, gotErr = outer.Invoke(ctx)
			})
			if gotPanic != signal {
				t.Errorf("nested foreign internal error panic = %v (err=%v), want %v", gotPanic, gotErr, signal)
			}
			return nil, nil
		})
		var ie *ekuma.InternalError
		if _, err := trigger.Invoke(t.Context()); !errors.As(err, &ie) || !errors.Is(err, sentinel) {
			t.Errorf("Invoke: got %T (%v), want *ekuma.InternalError wrapping sentinel", err, err)
		}
		checkUnusable(t, func() { vm.Global() })
	})
}

func TestForeignPanicPoisonsVM(t *testing.T) {
	assertForeignValuePanic := func(t *testing.T, p any) {
		t.Helper()
		s, ok := p.(string)
		if !ok || !strings.HasPrefix(s, "ekuma: value belongs to another VM") {
			t.Errorf("recovered panic = %T(%v), want string with prefix %q", p, p, "ekuma: value belongs to another VM")
		}
	}

	for _, tc := range []struct {
		name string
		call func(ctx context.Context, vm *ekuma.VM, foreign ekuma.Value)
	}{
		{
			name: "RecoveredInOuterCallbackCannotResumeJS",
			call: func(ctx context.Context, vm *ekuma.VM, foreign ekuma.Value) {
				inner := vm.FuncOf("inner", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					return foreign, nil
				})
				_, _ = inner.Invoke(ctx)
			},
		},
		{
			name: "ContainerConversionInOuterCallback",
			call: func(ctx context.Context, vm *ekuma.VM, foreign ekuma.Value) {
				_ = vm.Global().Set(ctx, "k", []any{foreign})
			},
		},
		{
			name: "DirectForeignSetInOuterCallback",
			call: func(ctx context.Context, vm *ekuma.VM, foreign ekuma.Value) {
				_ = vm.Global().Set(ctx, "k", foreign)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var vm, other ekuma.VM
			foreign := other.Global()
			outer := vm.FuncOf("outer", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				p := recoverHostPanic(func() { tc.call(ctx, &vm, foreign) })
				assertForeignValuePanic(t, p)
				return 42, nil
			})
			if err := vm.Global().Set(t.Context(), "outer", outer); err != nil {
				t.Fatal(err)
			}
			checkUnusable(t, func() { runScript(t.Context(), &vm, "resume.js", `outer() + 1`) })
			checkUnusable(t, func() { vm.Global() })
		})
	}

	t.Run("ImportMetaForeignPanicPoisonsVM", func(t *testing.T) {
		var vm, other ekuma.VM
		foreign := other.Global()
		vm.SetImportMeta(func(context.Context, *ekuma.Module) map[string]any {
			return map[string]any{"x": foreign}
		})
		m, err := vm.ParseModule(t.Context(), "meta", `export const v = import.meta.x`)
		if err != nil {
			t.Fatal(err)
		}
		p := recoverHostPanic(func() { m.Evaluate(t.Context()) })
		assertForeignValuePanic(t, p)
		checkUnusable(t, func() { vm.Global() })
	})
}

func TestForeignPendingSignalDirectOperands(t *testing.T) {
	type operandCase struct {
		name string
		call func(ctx context.Context, vm *ekuma.VM, foreign, foreignBuf ekuma.Value, noop ekuma.Value, resolver *ekuma.PromiseResolver)
	}
	cases := []operandCase{
		{
			name: "ValueSet",
			call: func(ctx context.Context, vm *ekuma.VM, foreign, _ ekuma.Value, _ ekuma.Value, _ *ekuma.PromiseResolver) {
				_ = vm.Global().Set(ctx, "x", foreign)
			},
		},
		{
			name: "ValueInvoke",
			call: func(ctx context.Context, _ *ekuma.VM, foreign, _ ekuma.Value, noop ekuma.Value, _ *ekuma.PromiseResolver) {
				_, _ = noop.Invoke(ctx, foreign)
			},
		},
		{
			name: "VMValueOf",
			call: func(_ context.Context, vm *ekuma.VM, foreign, _ ekuma.Value, _ ekuma.Value, _ *ekuma.PromiseResolver) {
				vm.ValueOf(foreign)
			},
		},
		{
			name: "VMDetachArrayBuffer",
			call: func(_ context.Context, vm *ekuma.VM, _, foreignBuf ekuma.Value, _ ekuma.Value, _ *ekuma.PromiseResolver) {
				vm.DetachArrayBuffer(foreignBuf)
			},
		},
		{
			name: "VMNewSyntheticModule",
			call: func(_ context.Context, vm *ekuma.VM, foreign, _ ekuma.Value, _ ekuma.Value, _ *ekuma.PromiseResolver) {
				vm.NewSyntheticModule("m", map[string]ekuma.Value{"x": foreign})
			},
		},
		{
			name: "PromiseResolverResolve",
			call: func(ctx context.Context, _ *ekuma.VM, foreign, _ ekuma.Value, _ ekuma.Value, resolver *ekuma.PromiseResolver) {
				_ = resolver.Resolve(ctx, foreign)
			},
		},
	}

	for _, tc := range cases {
		t.Run("InterruptSignal/"+tc.name, func(t *testing.T) {
			var vm, other ekuma.VM
			r := other.InitialRealm()
			foreign := r.Global()
			foreignBuf := other.NewArrayBuffer(nil)
			noop := vm.FuncOf("noop", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, nil
			})
			_, resolver := vm.NewPromise()
			vmFn := vm.FuncOf("run", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				tc.call(ctx, &vm, foreign, foreignBuf, noop, resolver)
				return nil, nil
			})
			trigger := other.FuncOf("trigger", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				signal := recoverHostPanic(func() { ekuma.InterruptNow(r, context.Canceled) })
				var gotErr error
				gotPanic := recoverHostPanic(func() {
					_, gotErr = vmFn.Invoke(context.Background())
				})
				if gotPanic != signal {
					t.Errorf("vmFn.Invoke panicked with %v (err=%v), want foreign signal %v", gotPanic, gotErr, signal)
				}
				return nil, nil
			})
			if _, err := trigger.Invoke(t.Context()); !errors.Is(err, context.Canceled) {
				t.Errorf("trigger.Invoke: got %v, want context.Canceled", err)
			}
			checkUnusable(t, func() { vm.Global() })
		})

		t.Run("InternalError/"+tc.name, func(t *testing.T) {
			var vm, other ekuma.VM
			sentinel := errors.New("boom")
			fail := ekuma.InternalFailureFunc(&other, sentinel)
			foreign := other.Global()
			foreignBuf := other.NewArrayBuffer(nil)
			noop := vm.FuncOf("noop", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, nil
			})
			_, resolver := vm.NewPromise()
			vmFn := vm.FuncOf("run", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				tc.call(ctx, &vm, foreign, foreignBuf, noop, resolver)
				return nil, nil
			})
			trigger := other.FuncOf("trigger", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				signal := recoverHostPanic(func() { _, _ = fail.Invoke(ctx) })
				var gotErr error
				gotPanic := recoverHostPanic(func() {
					_, gotErr = vmFn.Invoke(context.Background())
				})
				if gotPanic != signal {
					t.Errorf("vmFn.Invoke panicked with %v (err=%v), want foreign signal %v", gotPanic, gotErr, signal)
				}
				return nil, nil
			})
			var ie *ekuma.InternalError
			if _, err := trigger.Invoke(t.Context()); !errors.As(err, &ie) || !errors.Is(err, sentinel) {
				t.Errorf("trigger.Invoke: got %T (%v), want *ekuma.InternalError wrapping sentinel", err, err)
			}
			checkUnusable(t, func() { vm.Global() })
		})
	}
}

func TestNewSyntheticModuleCheckPrecedence(t *testing.T) {
	var vm, unusable, usable ekuma.VM
	bufUnusable := unusable.NewArrayBuffer(nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := unusable.AwaitJobs(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	bufUsable := usable.NewArrayBuffer(nil)

	// Repeat to verify map iteration order never affects which panic fires first.
	for range 20 {
		checkUnusable(t, func() {
			vm.NewSyntheticModule("m", map[string]ekuma.Value{
				"\xff": vm.ValueOf(1),
				"a":    vm.ValueOf(2),
				"z":    bufUnusable,
			})
		})
		p := recoverHostPanic(func() {
			vm.NewSyntheticModule("m", map[string]ekuma.Value{
				"\xff": vm.ValueOf(1),
				"a":    vm.ValueOf(2),
				"z":    bufUsable,
			})
		})
		s, ok := p.(string)
		if !ok || !strings.Contains(s, "another VM") {
			t.Fatalf("NewSyntheticModule panic = %v, want foreign VM panic before UTF-8 validation", p)
		}
	}
}

func TestContainerForeignPoisoningWhenReceiverUnusable(t *testing.T) {
	cases := []struct {
		name string
		call func(ctx context.Context, unusableVM *ekuma.VM, unusableRealm *ekuma.Realm, unusableObj, unusableFn ekuma.Value, unusableRes *ekuma.PromiseResolver, foreign ekuma.Value)
	}{
		{
			name: "VMValueOfSlice",
			call: func(_ context.Context, vm *ekuma.VM, _ *ekuma.Realm, _, _ ekuma.Value, _ *ekuma.PromiseResolver, foreign ekuma.Value) {
				vm.ValueOf([]any{foreign})
			},
		},
		{
			name: "RealmValueOfMap",
			call: func(_ context.Context, _ *ekuma.VM, r *ekuma.Realm, _, _ ekuma.Value, _ *ekuma.PromiseResolver, foreign ekuma.Value) {
				r.ValueOf(map[string]any{"nested": []any{foreign}})
			},
		},
		{
			name: "ValueSetSlice",
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, obj, _ ekuma.Value, _ *ekuma.PromiseResolver, foreign ekuma.Value) {
				_ = obj.Set(ctx, "k", []any{foreign})
			},
		},
		{
			name: "ValueInvokeMap",
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, _, fn ekuma.Value, _ *ekuma.PromiseResolver, foreign ekuma.Value) {
				_, _ = fn.Invoke(ctx, map[string]any{"k": foreign})
			},
		},
		{
			name: "PromiseResolverResolveSlice",
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, _, _ ekuma.Value, res *ekuma.PromiseResolver, foreign ekuma.Value) {
				_ = res.Resolve(ctx, []any{foreign})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var unusable, running ekuma.VM
			r := unusable.InitialRealm()
			obj := unusable.Global()
			fn := unusable.FuncOf("noop", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, nil
			})
			_, res := unusable.NewPromise()

			canceled, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := unusable.AwaitJobs(canceled); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}

			foreign := running.Global()
			cb := running.FuncOf("cb", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				checkUnusable(t, func() {
					tc.call(ctx, &unusable, r, obj, fn, res, foreign)
				})
				return nil, nil
			})
			// Because cb recovered the panic, running must still be poisoned when cb returns.
			checkUnusable(t, func() { _, _ = cb.Invoke(t.Context()) })
			checkUnusable(t, func() { running.Global() })
		})
	}
}

func TestModuleLoaderForeignAndZeroGuards(t *testing.T) {
	t.Run("CrossVMModulePoisonsBothRunningVMs", func(t *testing.T) {
		var vm, other ekuma.VM
		ctx := t.Context()
		dep := other.NewDefaultExportSyntheticModule("dep", other.ValueOf(1))
		vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
			return dep, nil
		})
		mainMod, err := vm.ParseModule(ctx, "main", `import "dep"`)
		if err != nil {
			t.Fatal(err)
		}
		cb := other.FuncOf("cb", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			p := recoverHostPanic(func() { _ = mainMod.LoadRequestedModules(ctx) })
			s, ok := p.(string)
			if !ok || !strings.HasPrefix(s, "ekuma:") {
				t.Errorf("panic = %T(%v), want ekuma: string", p, p)
			}
			return nil, nil
		})
		checkUnusable(t, func() { _, _ = cb.Invoke(ctx) })
		checkUnusable(t, func() { vm.Global() })
		checkUnusable(t, func() { other.Global() })
	})

	t.Run("LoaderReturnsZeroModule", func(t *testing.T) {
		var vm ekuma.VM
		ctx := t.Context()
		vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
			return &ekuma.Module{}, nil
		})
		mainMod, err := vm.ParseModule(ctx, "main", `import "dep"`)
		if err != nil {
			t.Fatal(err)
		}
		p := recoverHostPanic(func() { _ = mainMod.LoadRequestedModules(ctx) })
		s, ok := p.(string)
		if !ok || !strings.HasPrefix(s, "ekuma:") {
			t.Errorf("panic = %T(%v), want ekuma: string", p, p)
		}
		checkUnusable(t, func() { vm.Global() })
	})

	t.Run("ZeroModuleMethods", func(t *testing.T) {
		var zero ekuma.Module
		ctx := t.Context()
		for _, tc := range []struct {
			name string
			fn   func()
		}{
			{name: "Name", fn: func() { _ = zero.Name() }},
			{name: "LoadRequestedModules", fn: func() { _ = zero.LoadRequestedModules(ctx) }},
			{name: "Link", fn: func() { _ = zero.Link(ctx) }},
			{name: "Evaluate", fn: func() { _, _ = zero.Evaluate(ctx) }},
			{name: "Namespace", fn: func() { _, _ = zero.Namespace(ctx) }},
		} {
			p := recoverHostPanic(tc.fn)
			s, ok := p.(string)
			if !ok || !strings.HasPrefix(s, "ekuma:") {
				t.Errorf("(&Module{}).%s panicked with %T(%v), want ekuma: string", tc.name, p, p)
			}
		}
	})
}

func TestNilUnboundProgramGuards(t *testing.T) {
	t.Run("UsableVM", func(t *testing.T) {
		var vm ekuma.VM
		r := vm.InitialRealm()
		for _, tc := range []struct {
			name string
			fn   func()
		}{
			{name: "VM.BindScript", fn: func() { vm.BindScript(nil) }},
			{name: "Realm.BindScript", fn: func() { r.BindScript(nil) }},
			{name: "VM.BindModule", fn: func() { vm.BindModule(nil) }},
			{name: "Realm.BindModule", fn: func() { r.BindModule(nil) }},
		} {
			p := recoverHostPanic(tc.fn)
			s, ok := p.(string)
			if !ok || !strings.HasPrefix(s, "ekuma:") {
				t.Errorf("%s(nil) panicked with %T(%v), want ekuma: string", tc.name, p, p)
			}
		}
	})

	t.Run("UnusableVM", func(t *testing.T) {
		var vm ekuma.VM
		r := vm.InitialRealm()
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := vm.AwaitJobs(canceled); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		checkUnusable(t, func() { vm.BindScript(nil) })
		checkUnusable(t, func() { r.BindScript(nil) })
		checkUnusable(t, func() { vm.BindModule(nil) })
		checkUnusable(t, func() { r.BindModule(nil) })
	})
}
