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

func TestUninitializedReceiversAndCrossVMPoisoning(t *testing.T) {
	ctx := t.Context()
	canceled, cancel := context.WithCancelCause(ctx)
	cancel(errors.New("pre-canceled"))

	t.Run("UninitializedRealm", func(t *testing.T) {
		var zero ekuma.Realm
		for _, rCase := range []struct {
			name string
			r    *ekuma.Realm
		}{
			{
				name: "nil",
				r:    nil,
			},
			{
				name: "zero",
				r:    &zero,
			},
		} {
			r := rCase.r
			for _, tc := range []struct {
				name string
				fn   func()
			}{
				{
					name: "Global",
					fn:   func() { _ = r.Global() },
				},
				{
					name: "ValueOf",
					fn:   func() { _ = r.ValueOf(1) },
				},
				{
					name: "FuncOf",
					fn: func() {
						_ = r.FuncOf("f", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) { return nil, nil })
					},
				},
				{
					name: "NewArrayBuffer",
					fn:   func() { _ = r.NewArrayBuffer(nil) },
				},
				{
					name: "NewPromise",
					fn:   func() { _, _ = r.NewPromise() },
				},
				{
					name: "ParseScript",
					fn:   func() { _, _ = r.ParseScript(ctx, "a.js", "1") },
				},
				{
					name: "ParseScriptCanceled",
					fn:   func() { _, _ = r.ParseScript(canceled, "a.js", "1") },
				},
				{
					name: "BindScript",
					fn:   func() { _ = r.BindScript(nil) },
				},
				{
					name: "ParseModule",
					fn:   func() { _, _ = r.ParseModule(ctx, "a.mjs", "export default 1;") },
				},
				{
					name: "ParseModuleCanceled",
					fn:   func() { _, _ = r.ParseModule(canceled, "a.mjs", "export default 1;") },
				},
				{
					name: "BindModule",
					fn:   func() { _ = r.BindModule(nil) },
				},
				{
					name: "ParseJSONModule",
					fn:   func() { _, _ = r.ParseJSONModule(ctx, "a.json", "1") },
				},
				{
					name: "ParseJSONModuleCanceled",
					fn:   func() { _, _ = r.ParseJSONModule(canceled, "a.json", "1") },
				},
				{
					name: "NewSyntheticModule",
					fn:   func() { _ = r.NewSyntheticModule("m", nil) },
				},
				{
					name: "NewDefaultExportSyntheticModule",
					fn:   func() { _ = r.NewDefaultExportSyntheticModule("m", ekuma.Undefined) },
				},
			} {
				p := recoverHostPanic(tc.fn)
				if p != "ekuma: uninitialized Realm" {
					t.Errorf("(%s Realm).%s panicked with %T(%v), want %q", rCase.name, tc.name, p, p, "ekuma: uninitialized Realm")
				}
			}
		}
	})

	t.Run("UninitializedPromiseResolver", func(t *testing.T) {
		var zero ekuma.PromiseResolver
		for _, rCase := range []struct {
			name string
			r    *ekuma.PromiseResolver
		}{
			{
				name: "nil",
				r:    nil,
			},
			{
				name: "zero",
				r:    &zero,
			},
		} {
			r := rCase.r
			for _, tc := range []struct {
				name string
				fn   func()
			}{
				{
					name: "Resolve",
					fn:   func() { _ = r.Resolve(ctx, 1) },
				},
				{
					name: "ResolveCanceled",
					fn:   func() { _ = r.Resolve(canceled, 1) },
				},
				{
					name: "Reject",
					fn:   func() { _ = r.Reject(ctx, 1) },
				},
				{
					name: "RejectCanceled",
					fn:   func() { _ = r.Reject(canceled, 1) },
				},
			} {
				p := recoverHostPanic(tc.fn)
				if p != "ekuma: uninitialized PromiseResolver" {
					t.Errorf("(%s PromiseResolver).%s panicked with %T(%v), want %q", rCase.name, tc.name, p, p, "ekuma: uninitialized PromiseResolver")
				}
			}
		}
	})

	t.Run("UninitializedScript", func(t *testing.T) {
		var zero ekuma.Script
		for _, sCase := range []struct {
			name string
			s    *ekuma.Script
		}{
			{
				name: "nil",
				s:    nil,
			},
			{
				name: "zero",
				s:    &zero,
			},
		} {
			s := sCase.s
			for _, tc := range []struct {
				name string
				fn   func()
			}{
				{
					name: "Evaluate",
					fn:   func() { _, _ = s.Evaluate(ctx) },
				},
				{
					name: "EvaluateCanceled",
					fn:   func() { _, _ = s.Evaluate(canceled) },
				},
			} {
				p := recoverHostPanic(tc.fn)
				if p != "ekuma: uninitialized Script" {
					t.Errorf("(%s Script).%s panicked with %T(%v), want %q", sCase.name, tc.name, p, p, "ekuma: uninitialized Script")
				}
			}
		}
	})

	t.Run("CrossVMPoisoningFromRunningCallback", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			want string
			call func(ctx context.Context, v2 ekuma.Value)
		}{
			{
				name: "ZeroRealmValueOfDirect",
				want: "ekuma: uninitialized Realm",
				call: func(_ context.Context, v2 ekuma.Value) {
					(&ekuma.Realm{}).ValueOf(v2)
				},
			},
			{
				name: "NilRealmValueOfSlice",
				want: "ekuma: uninitialized Realm",
				call: func(_ context.Context, v2 ekuma.Value) {
					(*ekuma.Realm)(nil).ValueOf([]any{v2})
				},
			},
			{
				name: "ZeroRealmValueOfMap",
				want: "ekuma: uninitialized Realm",
				call: func(_ context.Context, v2 ekuma.Value) {
					(&ekuma.Realm{}).ValueOf(map[string]any{"a": v2})
				},
			},
			{
				name: "ZeroRealmNewSyntheticModule",
				want: "ekuma: uninitialized Realm",
				call: func(_ context.Context, v2 ekuma.Value) {
					(&ekuma.Realm{}).NewSyntheticModule("m", map[string]ekuma.Value{"a": v2})
				},
			},
			{
				name: "ZeroRealmNewDefaultExportSyntheticModule",
				want: "ekuma: uninitialized Realm",
				call: func(_ context.Context, v2 ekuma.Value) {
					(&ekuma.Realm{}).NewDefaultExportSyntheticModule("m", v2)
				},
			},
			{
				name: "ZeroPromiseResolverResolve",
				want: "ekuma: uninitialized PromiseResolver",
				call: func(ctx context.Context, v2 ekuma.Value) {
					_ = (&ekuma.PromiseResolver{}).Resolve(ctx, v2)
				},
			},
			{
				name: "NilPromiseResolverRejectNested",
				want: "ekuma: uninitialized PromiseResolver",
				call: func(ctx context.Context, v2 ekuma.Value) {
					_ = (*ekuma.PromiseResolver)(nil).Reject(ctx, []any{v2})
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var vm2 ekuma.VM
				cb := vm2.FuncOf("cb", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					v2 := vm2.Global()
					p := recoverHostPanic(func() { tc.call(ctx, v2) })
					if p != tc.want {
						t.Errorf("recovered panic = %T(%v), want %q", p, p, tc.want)
					}
					return 1, nil
				})
				if err := vm2.Global().Set(ctx, "cb", cb); err != nil {
					t.Fatal(err)
				}
				checkUnusable(t, func() { runScript(ctx, &vm2, "test.js", `cb() + 1`) })
				checkUnusable(t, func() { vm2.Global() })
			})
		}
	})
}

func TestThreeVMRunningForeignPoisoning(t *testing.T) {
	type threeVMCase struct {
		name        string
		unusableVM2 bool
		vm1Poisoned bool
		checkPanic  func(t *testing.T, p any)
		call        func(ctx context.Context, vm1 *ekuma.VM, r1 *ekuma.Realm, v1 ekuma.Value, resolver1 *ekuma.PromiseResolver, v2, v3 ekuma.Value)
	}

	assertUnusablePanic := func(t *testing.T, p any) {
		t.Helper()
		if p != "ekuma: VM is unusable" {
			t.Errorf("recovered panic = %T(%v), want %q", p, p, "ekuma: VM is unusable")
		}
	}
	assertInvalidValuePanic := func(t *testing.T, p any) {
		t.Helper()
		s, ok := p.(string)
		if !ok || !strings.HasPrefix(s, "ekuma: ValueOf: invalid value of type") {
			t.Errorf("recovered panic = %T(%v), want string with prefix %q", p, p, "ekuma: ValueOf: invalid value of type")
		}
	}

	cases := []threeVMCase{
		{
			name:       "SetWithValueKeyHealthyVM2",
			checkPanic: assertForeignPanic,
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, v1 ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_ = v1.SetWithValueKey(ctx, v2, v3)
			},
		},
		{
			name:        "SetWithValueKeyUnusableVM2",
			unusableVM2: true,
			checkPanic:  assertUnusablePanic,
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, v1 ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_ = v1.SetWithValueKey(ctx, v2, v3)
			},
		},
		{
			name:       "CallDirectArgs",
			checkPanic: assertForeignPanic,
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, v1 ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_, _ = v1.Call(ctx, "m", v2, v3)
			},
		},
		{
			name:       "CallDirectAndNestedArg",
			checkPanic: assertForeignPanic,
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, v1 ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_, _ = v1.Call(ctx, "m", v2, []any{v3})
			},
		},
		{
			name:       "NewSyntheticModuleHealthyVM2",
			checkPanic: assertForeignPanic,
			call: func(_ context.Context, vm1 *ekuma.VM, _ *ekuma.Realm, _ ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_ = vm1.NewSyntheticModule("m", map[string]ekuma.Value{
					"a": v2,
					"b": v3,
				})
			},
		},
		{
			name:        "NewSyntheticModuleUnusableVM2",
			unusableVM2: true,
			checkPanic:  assertUnusablePanic,
			call: func(_ context.Context, vm1 *ekuma.VM, _ *ekuma.Realm, _ ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_ = vm1.NewSyntheticModule("m", map[string]ekuma.Value{
					"a": v2,
					"b": v3,
				})
			},
		},
		{
			name:       "UndefinedCallDirectArgs",
			checkPanic: assertForeignPanic,
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, v1 ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_, _ = ekuma.Undefined.Call(ctx, "m", v1, v2, v3)
			},
		},
		{
			name:       "UndefinedCallDirectAndNestedArg",
			checkPanic: assertForeignPanic,
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, v1 ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_, _ = ekuma.Undefined.Call(ctx, "m", v1, v2, []any{v3})
			},
		},
		{
			name:        "UndefinedCallUnusableVM2",
			unusableVM2: true,
			checkPanic:  assertUnusablePanic,
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, v1 ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_, _ = ekuma.Undefined.Call(ctx, "m", v1, v2, []any{v3})
			},
		},
		{
			name:       "VMValueOfSliceForeign",
			checkPanic: assertForeignPanic,
			call: func(_ context.Context, vm1 *ekuma.VM, _ *ekuma.Realm, _ ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_ = vm1.ValueOf([]any{v2, v3})
			},
		},
		{
			name:       "VMValueOfSliceInvalid",
			checkPanic: assertInvalidValuePanic,
			call: func(_ context.Context, vm1 *ekuma.VM, _ *ekuma.Realm, _ ekuma.Value, _ *ekuma.PromiseResolver, _, v3 ekuma.Value) {
				_ = vm1.ValueOf([]any{struct{}{}, v3})
			},
		},
		{
			name:       "RealmValueOfMapForeign",
			checkPanic: assertForeignPanic,
			call: func(_ context.Context, _ *ekuma.VM, r1 *ekuma.Realm, _ ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_ = r1.ValueOf(map[string]any{
					"a": v2,
					"b": v3,
				})
			},
		},
		{
			name:       "ValueSetSliceForeign",
			checkPanic: assertForeignPanic,
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, v1 ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_ = v1.Set(ctx, "k", []any{v2, v3})
			},
		},
		{
			name:       "PromiseResolverResolveSliceForeign",
			checkPanic: assertForeignPanic,
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, _ ekuma.Value, resolver1 *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_ = resolver1.Resolve(ctx, []any{v2, v3})
			},
		},
		{
			name:       "ValueCallVariadicSlicesForeign",
			checkPanic: assertForeignPanic,
			call: func(ctx context.Context, _ *ekuma.VM, _ *ekuma.Realm, v1 ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				_, _ = v1.Call(ctx, "m", []any{v2}, []any{v3})
			},
		},
		{
			name:        "SetImportMetaMapForeign",
			vm1Poisoned: true,
			checkPanic:  assertForeignPanic,
			call: func(ctx context.Context, vm1 *ekuma.VM, _ *ekuma.Realm, _ ekuma.Value, _ *ekuma.PromiseResolver, v2, v3 ekuma.Value) {
				vm1.SetImportMeta(func(context.Context, *ekuma.Module) map[string]any {
					return map[string]any{
						"a": v2,
						"b": v3,
					}
				})
				m, err := vm1.ParseModule(ctx, "meta.mjs", `void import.meta;`)
				if err != nil {
					t.Errorf("ParseModule: %v", err)
					return
				}
				_, _ = m.Evaluate(ctx)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			var vm1, vm2, vm3 ekuma.VM
			r1 := vm1.NewRealm()
			v1 := vm1.Global()
			_, resolver1 := r1.NewPromise()
			v2 := vm2.Global()
			if tc.unusableVM2 {
				poisonVM(t, &vm2)
			}

			cb := vm3.FuncOf("cb", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				v3 := vm3.Global()
				p := recoverHostPanic(func() {
					tc.call(ctx, &vm1, r1, v1, resolver1, v2, v3)
				})
				tc.checkPanic(t, p)
				return 1, nil
			})
			if err := vm3.Global().Set(ctx, "cb", cb); err != nil {
				t.Fatal(err)
			}

			checkUnusable(t, func() { runScript(ctx, &vm3, "test.js", `cb() + 1`) })
			checkUnusable(t, func() { vm3.Global() })
			if tc.vm1Poisoned {
				checkUnusable(t, func() { vm1.Global() })
			} else {
				assertVMUsable(t, &vm1)
			}
			if !tc.unusableVM2 {
				assertVMUsable(t, &vm2)
			}
		})
	}
}
