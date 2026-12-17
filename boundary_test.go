// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hajimehoshi/ekuma"
)

func nestSlice(depth int, leaf any) any {
	cur := leaf
	for range depth {
		cur = []any{cur}
	}
	return cur
}

type cyclicError struct {
	next error
	se   *ekuma.ScriptError
}

func (e *cyclicError) Error() string {
	return "cyclic"
}

func (e *cyclicError) Unwrap() error {
	return e.next
}

func (e *cyclicError) As(target any) bool {
	if p, ok := target.(**ekuma.ScriptError); ok && e.se != nil {
		*p = e.se
		return true
	}
	return false
}

type valueMultiErr struct {
	errs []error
}

func (e valueMultiErr) Error() string {
	return "value-multi"
}

func (e valueMultiErr) Unwrap() []error {
	return e.errs
}

type valueAnnotatedErr struct {
	meta any
	err  error
}

func (e valueAnnotatedErr) Error() string {
	return "value-annotated"
}

func (e valueAnnotatedErr) Unwrap() error {
	return e.err
}

type valueNaNCyclicErr struct {
	tag  float64
	errs []error
}

func (e valueNaNCyclicErr) Error() string {
	return "value-nan-cyclic"
}

func (e valueNaNCyclicErr) Unwrap() []error {
	return e.errs
}

type cancelOnUnwrapErr struct {
	onUnwrap func()
	next     error
}

func (e *cancelOnUnwrapErr) Error() string {
	return "cancel-on-unwrap"
}

func (e *cancelOnUnwrapErr) Unwrap() error {
	if e.onUnwrap != nil {
		e.onUnwrap()
	}
	return e.next
}

func makeLargeForeignScriptError(v ekuma.Value) error {
	errs := make([]error, 10500)
	for i := range 10499 {
		errs[i] = errors.New("filler")
	}
	errs[10499] = &ekuma.ScriptError{
		Value: v,
	}
	return errors.Join(errs...)
}

func TestErrorTreeValidation(t *testing.T) {
	t.Run("FuncTypedNilMasksSiblingSameVM", func(t *testing.T) {
		var vm ekuma.VM
		fn := vm.FuncOf("fn", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			var nilSE *ekuma.ScriptError
			return nil, errors.Join(
				nilSE,
				&ekuma.ScriptError{
					Value: vm.ValueOf("real-error"),
				},
			)
		})
		if err := vm.Global().Set(t.Context(), "fn", fn); err != nil {
			t.Fatal(err)
		}
		v, err := runScript(t.Context(), &vm, "test.js", `try { fn(); } catch (e) { e; }`)
		if err != nil {
			t.Fatalf("runScript: %v", err)
		}
		if got := v.String(); got != "real-error" {
			t.Errorf("caught = %q, want %q", got, "real-error")
		}
	})

	t.Run("FuncTypedNilMasksSiblingForeign", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				var nilSE *ekuma.ScriptError
				return nil, errors.Join(
					nilSE,
					&ekuma.ScriptError{
						Value: v2,
					},
				)
			})
			if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			p := recoverHostPanic(func() {
				_, _ = runScript(ctx, &vm1, "vm1.js", `fn1()`)
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("ModuleLoaderTypedNilSyntaxError", func(t *testing.T) {
		var vm ekuma.VM
		vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
			var nilSyn *ekuma.SyntaxError
			return nil, errors.Join(
				nilSyn,
				&ekuma.SyntaxError{
					File:    "dep.mjs",
					Line:    1,
					Message: "bad syntax",
				},
			)
		})
		m, err := vm.ParseModule(t.Context(), "main.mjs", `import "dep";`)
		if err != nil {
			t.Fatal(err)
		}
		err = m.LoadRequestedModules(t.Context())
		var se *ekuma.ScriptError
		if !errors.As(err, &se) {
			t.Fatalf("LoadRequestedModules err = %T (%v), want *ScriptError", err, err)
		}
		name, err := se.Value.Get(t.Context(), "name")
		if err != nil {
			t.Fatalf("Get name: %v", err)
		}
		if got := name.String(); got != "SyntaxError" {
			t.Errorf("error name = %q, want %q", got, "SyntaxError")
		}
	})

	t.Run("SiblingScriptErrorUnusableBeforeForeign", func(t *testing.T) {
		var vm1, vm2, vm3 ekuma.VM
		v3 := vm3.Global()
		poisonVM(t, &vm3)

		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, errors.Join(
					&ekuma.ScriptError{
						Value: vm1.Global(),
					},
					&ekuma.ScriptError{
						Value: v2,
					},
					&ekuma.ScriptError{
						Value: v3,
					},
				)
			})
			if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			checkUnusable(t, func() {
				_, _ = runScript(ctx, &vm1, "vm1.js", `fn1()`)
			})
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("ModuleLoaderSyntaxAndSiblingForeignScriptError", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			vm1.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
				return nil, errors.Join(
					&ekuma.SyntaxError{
						File:    "dep.mjs",
						Line:    1,
						Message: "bad",
					},
					&ekuma.ScriptError{
						Value: v2,
					},
				)
			})
			m, err := vm1.ParseModule(ctx, "main.mjs", `import "dep";`)
			if err != nil {
				t.Errorf("ParseModule: %v", err)
				return nil, nil
			}
			p := recoverHostPanic(func() {
				_ = m.LoadRequestedModules(ctx)
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("CyclicErrorGraphWithForeignScriptError", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			e1 := &cyclicError{}
			e2 := &cyclicError{
				next: e1,
				se: &ekuma.ScriptError{
					Value: v2,
				},
			}
			e1.next = e2
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, e1
			})
			if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			p := recoverHostPanic(func() {
				_, _ = runScript(ctx, &vm1, "vm1.js", `fn1()`)
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("LargeErrorTreeBeyond1024NodesPoisonsRunningForeign", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			errs := make([]error, 1500)
			for i := range 1499 {
				errs[i] = errors.New("filler")
			}
			errs[1499] = &ekuma.ScriptError{
				Value: v2,
			}
			bigErr := errors.Join(errs...)
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, bigErr
			})
			if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			p := recoverHostPanic(func() {
				_, _ = runScript(ctx, &vm1, "vm1.js", `fn1()`)
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("CyclicValueStructSliceErrorWithForeignScriptError", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			errs := make([]error, 2)
			e := valueMultiErr{
				errs: errs,
			}
			errs[0] = e
			errs[1] = &ekuma.ScriptError{
				Value: v2,
			}
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, e
			})
			if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			p := recoverHostPanic(func() {
				_, _ = runScript(ctx, &vm1, "vm1.js", `fn1()`)
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("ValueStructUncomparableInterfaceField", func(t *testing.T) {
		var vm ekuma.VM
		fn := vm.FuncOf("fn", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			annotated := valueAnnotatedErr{
				meta: []string{"x"},
				err:  errors.New("inner"),
			}
			return nil, errors.Join(
				annotated,
				&ekuma.ScriptError{
					Value: vm.ValueOf("ok-error"),
				},
			)
		})
		if err := vm.Global().Set(t.Context(), "fn", fn); err != nil {
			t.Fatal(err)
		}
		v, err := runScript(t.Context(), &vm, "test.js", `try { fn(); } catch (e) { e; }`)
		if err != nil {
			t.Fatalf("runScript: %v", err)
		}
		if got := v.String(); got != "ok-error" {
			t.Errorf("caught = %q, want %q", got, "ok-error")
		}
	})

	t.Run("CyclicValueStructNaNFieldWithForeignScriptError", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			errs := make([]error, 2)
			e := valueNaNCyclicErr{
				tag:  math.NaN(),
				errs: errs,
			}
			errs[0] = e
			errs[1] = &ekuma.ScriptError{
				Value: v2,
			}
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, e
			})
			if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			p := recoverHostPanic(func() {
				_, _ = runScript(ctx, &vm1, "vm1.js", `fn1()`)
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})
}

func TestCallbackReturnBothOutputsValidated(t *testing.T) {
	t.Run("FuncForeignResWithNonNilErr", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return v2, errors.New("ordinary error")
			})
			if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			p := recoverHostPanic(func() {
				_, _ = runScript(ctx, &vm1, "vm1.js", `fn1()`)
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("FuncForeignErrWithUnusableResPrecedence", func(t *testing.T) {
		var vm1, vm2, vm3 ekuma.VM
		v3 := vm3.Global()
		poisonVM(t, &vm3)

		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return v3, &ekuma.ScriptError{
					Value: v2,
				}
			})
			if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			checkUnusable(t, func() {
				_, _ = runScript(ctx, &vm1, "vm1.js", `fn1()`)
			})
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("ModuleLoaderUninitializedModWithErr", func(t *testing.T) {
		var vm ekuma.VM
		vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
			return &ekuma.Module{}, errors.New("load error")
		})
		m, err := vm.ParseModule(t.Context(), "main.mjs", `import "dep";`)
		if err != nil {
			t.Fatal(err)
		}
		p := recoverHostPanic(func() {
			_ = m.LoadRequestedModules(t.Context())
		})
		if p == nil {
			t.Error("expected panic for uninitialized Module with non-nil error")
		}
		checkUnusable(t, func() { vm.Global() })
	})

	t.Run("ModuleLoaderForeignModWithErr", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		mod2, err := vm2.ParseModule(t.Context(), "dep.mjs", `export const x = 1;`)
		if err != nil {
			t.Fatal(err)
		}
		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			vm1.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
				return mod2, errors.New("load error")
			})
			m1, err := vm1.ParseModule(ctx, "main.mjs", `import "dep";`)
			if err != nil {
				t.Errorf("ParseModule: %v", err)
				return nil, nil
			}
			p := recoverHostPanic(func() {
				_ = m1.LoadRequestedModules(ctx)
			})
			if p == nil {
				t.Error("expected panic for foreign Module with non-nil error")
			}
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("ModuleLoaderUnusableModPrecedesForeignErr", func(t *testing.T) {
		var vm1, vm2, vm3 ekuma.VM
		mod3, err := vm3.ParseModule(t.Context(), "dep.mjs", `export const x = 1;`)
		if err != nil {
			t.Fatal(err)
		}
		poisonVM(t, &vm3)

		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			vm1.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
				return mod3, &ekuma.ScriptError{
					Value: v2,
				}
			})
			m1, err := vm1.ParseModule(ctx, "main.mjs", `import "dep";`)
			if err != nil {
				t.Errorf("ParseModule: %v", err)
				return nil, nil
			}
			checkUnusable(t, func() {
				_ = m1.LoadRequestedModules(ctx)
			})
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})
}

func TestCallbackCancelUnwindPoisoning(t *testing.T) {
	t.Run("CallHostFuncCancelPoisonsForeign", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cause := errors.New("vm1 canceled")
		ctx1, cancel1 := context.WithCancelCause(t.Context())
		defer cancel1(nil)

		cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				cancel1(cause)
				return v2, nil
			})
			if err := vm1.Global().Set(t.Context(), "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			_, err := runScript(ctx1, &vm1, "vm1.js", `fn1()`)
			if !errors.Is(err, cause) {
				t.Errorf("vm1 err = %v, want %v", err, cause)
			}
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("CallHostModuleLoaderCancelPoisonsForeign", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		mod2, err := vm2.ParseModule(t.Context(), "dep.mjs", `export const x = 1;`)
		if err != nil {
			t.Fatal(err)
		}
		cause := errors.New("vm1 loader canceled")
		ctx1, cancel1 := context.WithCancelCause(t.Context())
		defer cancel1(nil)

		cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			vm1.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
				cancel1(cause)
				return mod2, nil
			})
			m1, err := vm1.ParseModule(t.Context(), "main.mjs", `import "dep";`)
			if err != nil {
				t.Errorf("ParseModule: %v", err)
				return nil, nil
			}
			err = m1.LoadRequestedModules(ctx1)
			if !errors.Is(err, cause) {
				t.Errorf("LoadRequestedModules err = %v, want %v", err, cause)
			}
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("CallHostImportMetaCancelPoisonsForeign", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cause := errors.New("vm1 meta canceled")
		ctx1, cancel1 := context.WithCancelCause(t.Context())
		defer cancel1(nil)

		cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			vm1.SetImportMeta(func(context.Context, *ekuma.Module) map[string]any {
				cancel1(cause)
				return map[string]any{
					"foreign": v2,
				}
			})
			m1, err := vm1.ParseModule(t.Context(), "main.mjs", `export const u = import.meta.foreign;`)
			if err != nil {
				t.Errorf("ParseModule: %v", err)
				return nil, nil
			}
			_, err = m1.Evaluate(ctx1)
			if !errors.Is(err, cause) {
				t.Errorf("Evaluate err = %v, want %v", err, cause)
			}
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("CallHostFuncCancelPoisonsDeepForeign", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cause := errors.New("vm1 deep canceled")
		ctx1, cancel1 := context.WithCancelCause(t.Context())
		defer cancel1(nil)

		cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				cancel1(cause)
				return nestSlice(3001, v2), nil
			})
			if err := vm1.Global().Set(t.Context(), "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			_, err := runScript(ctx1, &vm1, "vm1.js", `fn1()`)
			if !errors.Is(err, cause) {
				t.Errorf("vm1 err = %v, want %v", err, cause)
			}
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("CallHostFuncCancelPoisonsLargeErrorForeign", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cause := errors.New("vm1 large error canceled")
		ctx1, cancel1 := context.WithCancelCause(t.Context())
		defer cancel1(nil)

		cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				cancel1(cause)
				return nil, makeLargeForeignScriptError(v2)
			})
			if err := vm1.Global().Set(t.Context(), "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			_, err := runScript(ctx1, &vm1, "vm1.js", `fn1()`)
			if !errors.Is(err, cause) {
				t.Errorf("vm1 err = %v, want %v", err, cause)
			}
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("CallHostModuleLoaderCancelPoisonsLargeErrorForeign", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cause := errors.New("vm1 loader large error canceled")
		ctx1, cancel1 := context.WithCancelCause(t.Context())
		defer cancel1(nil)

		cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			vm1.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
				cancel1(cause)
				return nil, makeLargeForeignScriptError(v2)
			})
			m1, err := vm1.ParseModule(t.Context(), "main.mjs", `import "dep";`)
			if err != nil {
				t.Errorf("ParseModule: %v", err)
				return nil, nil
			}
			err = m1.LoadRequestedModules(ctx1)
			if !errors.Is(err, cause) {
				t.Errorf("LoadRequestedModules err = %v, want %v", err, cause)
			}
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})
}

func TestContainerDepthAndMemoization(t *testing.T) {
	t.Run("Depth3000UnusableLeafOnUndefinedSet", func(t *testing.T) {
		var vm ekuma.VM
		v := vm.Global()
		poisonVM(t, &vm)
		checkUnusable(t, func() {
			_ = ekuma.Undefined().Set(t.Context(), "k", nestSlice(3000, v))
		})
	})

	t.Run("Depth3000UnusablePrecedesForeignInValueOf", func(t *testing.T) {
		var vm1, vm2, vm3 ekuma.VM
		v3 := vm3.Global()
		poisonVM(t, &vm3)

		cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			checkUnusable(t, func() {
				_ = vm1.ValueOf([]any{v2, nestSlice(2999, v3)})
			})
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("Depth3001ForeignPoisonedOnValueOfPanic", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			p := recoverHostPanic(func() {
				_ = vm1.ValueOf(nestSlice(3001, v2))
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("Depth3001FuncReturnForeignNotSwallowed", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{
				name: "NilErr",
			},
			{
				name: "NonNilErr",
				err:  errors.New("boom"),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var vm1, vm2 ekuma.VM
				cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					v2 := vm2.Global()
					fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
						return nestSlice(3001, v2), tc.err
					})
					if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
						t.Errorf("Set: %v", err)
						return nil, nil
					}
					p := recoverHostPanic(func() {
						_, _ = runScript(ctx, &vm1, "vm1.js", `try { fn1(); } catch (e) { "caught"; }`)
					})
					assertForeignPanic(t, p)
					return 1, nil
				})
				if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
					t.Fatal(err)
				}
				checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
				checkUnusable(t, func() { vm1.Global() })
				checkUnusable(t, func() { vm2.Global() })
			})
		}
	})

	t.Run("Depth3001RunOpEarlyValueErrorPaths", func(t *testing.T) {
		t.Run("UndefinedSetUnusable", func(t *testing.T) {
			var vm ekuma.VM
			v := vm.Global()
			poisonVM(t, &vm)
			checkUnusable(t, func() {
				_ = ekuma.Undefined().Set(t.Context(), "k", nestSlice(3001, v))
			})
		})

		t.Run("SymbolSetForeign", func(t *testing.T) {
			var vm1, vm2 ekuma.VM
			sym1, err := runScript(t.Context(), &vm1, "sym.js", `Symbol("s")`)
			if err != nil {
				t.Fatal(err)
			}
			cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				v2 := vm2.Global()
				fn1 := vm1.FuncOf("fn1", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					_ = sym1.Set(ctx, "k", nestSlice(3001, v2))
					return nil, nil
				})
				if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
					t.Errorf("Set: %v", err)
					return nil, nil
				}
				p := recoverHostPanic(func() {
					_, _ = runScript(ctx, &vm1, "vm1.js", `fn1()`)
				})
				assertForeignPanic(t, p)
				return 1, nil
			})
			if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
				t.Fatal(err)
			}
			checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
			checkUnusable(t, func() { vm1.Global() })
			checkUnusable(t, func() { vm2.Global() })
		})

		t.Run("NonFunctionInvokeForeign", func(t *testing.T) {
			var vm1, vm2 ekuma.VM
			obj1, err := runScript(t.Context(), &vm1, "obj.js", `({})`)
			if err != nil {
				t.Fatal(err)
			}
			cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				v2 := vm2.Global()
				fn1 := vm1.FuncOf("fn1", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					_, _ = obj1.Invoke(ctx, nestSlice(3001, v2))
					return nil, nil
				})
				if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
					t.Errorf("Set: %v", err)
					return nil, nil
				}
				p := recoverHostPanic(func() {
					_, _ = runScript(ctx, &vm1, "vm1.js", `fn1()`)
				})
				assertForeignPanic(t, p)
				return 1, nil
			})
			if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
				t.Fatal(err)
			}
			checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
			checkUnusable(t, func() { vm1.Global() })
			checkUnusable(t, func() { vm2.Global() })
		})
	})

	t.Run("Depth3001Precedence", func(t *testing.T) {
		var vm1, vm2, vm3 ekuma.VM
		v2 := vm2.Global()
		v3 := vm3.Global()
		poisonVM(t, &vm3)

		checkUnusable(t, func() {
			_ = vm1.ValueOf([]any{v2, nestSlice(3001, v3)})
		})
		checkUnusable(t, func() {
			_ = vm1.ValueOf(nestSlice(3001, v3))
		})
		checkUnusable(t, func() {
			_ = vm1.ValueOf(nestSlice(3001, map[string]any{
				"a": v2,
				"b": v3,
			}))
		})
	})

	t.Run("CycleDeepPathThenShallowPath", func(t *testing.T) {
		var vm1, vm2, vm3 ekuma.VM
		v2 := vm2.Global()
		v3 := vm3.Global()
		poisonVM(t, &vm3)

		b := make([]any, 1)
		a := []any{b, nestSlice(2, v3)}
		b[0] = a

		checkUnusable(t, func() {
			_ = vm1.ValueOf([]any{v2, nestSlice(2997, a), b})
		})
		checkUnusable(t, func() {
			_ = ekuma.Undefined().Set(t.Context(), "k", []any{nestSlice(2997, a), b})
		})
	})

	t.Run("OverlappingSubSliceCycleMemoization", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			backing := make([]any, 3)
			sA := backing[0:2]
			sB := backing[1:3]
			wrapper := []any{sB}
			backing[1] = wrapper
			backing[2] = v2
			root := []any{sA, wrapper}

			p := recoverHostPanic(func() {
				_ = vm1.ValueOf(root)
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("AcyclicBinaryDAGMemoized", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		v2 := vm2.Global()
		var cur any = []any{v2}
		for i := range 35 {
			if i%2 == 0 {
				cur = []any{cur, cur}
			} else {
				cur = map[string]any{
					"a": cur,
					"b": cur,
				}
			}
		}
		p := recoverHostPanic(func() {
			_ = vm1.ValueOf(cur)
		})
		assertForeignPanic(t, p)
	})

	t.Run("FuncResultForeignPastMaxValueElements", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		large := make([]any, 1<<24)

		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			fn1 := vm1.FuncOf("fn1", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return []any{large, v2}, nil
			})
			if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
				t.Errorf("Set: %v", err)
				return nil, nil
			}
			p := recoverHostPanic(func() {
				_, _ = runScript(ctx, &vm1, "vm1.js", `try { fn1(); } catch (e) { "caught"; }`)
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})
}

func TestImportMetaPreValidation(t *testing.T) {
	t.Run("UnusableBeforeForeign", func(t *testing.T) {
		var vm1, vm2, vm3 ekuma.VM
		v3 := vm3.Global()
		poisonVM(t, &vm3)

		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			vm1.SetImportMeta(func(context.Context, *ekuma.Module) map[string]any {
				return map[string]any{
					"a": v2,
					"b": v3,
				}
			})
			m1, err := vm1.ParseModule(ctx, "main.mjs", `export const x = import.meta.a;`)
			if err != nil {
				t.Errorf("ParseModule: %v", err)
				return nil, nil
			}
			checkUnusable(t, func() {
				_, _ = m1.Evaluate(ctx)
			})
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("ForeignBeforeOversizedBigInt", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		tooLargeBigInt := new(big.Int).Lsh(big.NewInt(1), 1<<30)

		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			vm1.SetImportMeta(func(context.Context, *ekuma.Module) map[string]any {
				return map[string]any{
					"a": tooLargeBigInt,
					"b": v2,
				}
			})
			m1, err := vm1.ParseModule(ctx, "main.mjs", `export const x = import.meta.a;`)
			if err != nil {
				t.Errorf("ParseModule: %v", err)
				return nil, nil
			}
			p := recoverHostPanic(func() {
				_, _ = m1.Evaluate(ctx)
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("Depth3001ForeignBeforeOversizedBigInt", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		tooLargeBigInt := new(big.Int).Lsh(big.NewInt(1), 1<<30)
		v2 := vm2.Global()

		vm1.SetImportMeta(func(context.Context, *ekuma.Module) map[string]any {
			return map[string]any{
				"a": tooLargeBigInt,
				"b": nestSlice(3001, v2),
			}
		})
		m1, err := vm1.ParseModule(t.Context(), "main.mjs", `export const x = import.meta.a;`)
		if err != nil {
			t.Fatal(err)
		}
		p := recoverHostPanic(func() {
			_, _ = m1.Evaluate(t.Context())
		})
		assertForeignPanic(t, p)
		checkUnusable(t, func() { vm1.Global() })
	})

	t.Run("Depth3001SortedMapUnusableBeforeForeign", func(t *testing.T) {
		var vm1, vm2, vm3 ekuma.VM
		v2 := vm2.Global()
		v3 := vm3.Global()
		poisonVM(t, &vm3)

		vm1.SetImportMeta(func(context.Context, *ekuma.Module) map[string]any {
			return map[string]any{
				"a": v2,
				"b": nestSlice(3001, map[string]any{
					"a": v2,
					"b": v3,
				}),
			}
		})
		m1, err := vm1.ParseModule(t.Context(), "main.mjs", `export const x = import.meta.a;`)
		if err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() {
			_, _ = m1.Evaluate(t.Context())
		})
		checkUnusable(t, func() { vm1.Global() })
	})
}

func TestRunOpValueErrorUnderOuterCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var vm ekuma.VM
		sym, err := runScript(t.Context(), &vm, "sym.js", `Symbol("s")`)
		if err != nil {
			t.Fatal(err)
		}
		obj, err := runScript(t.Context(), &vm, "obj.js", `({})`)
		if err != nil {
			t.Fatal(err)
		}

		outerCause := errors.New("outer done")
		outerCtx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)

		var symErr, objErr error
		trigger := vm.FuncOf("trigger", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			cancel(outerCause)
			synctest.Wait()
			_, symErr = sym.Get(context.Background(), "x")
			_, objErr = obj.Invoke(context.Background())
			return nil, nil
		})

		_, err = trigger.Invoke(outerCtx)
		if !errors.Is(err, outerCause) {
			t.Errorf("outer Invoke err = %v, want %v", err, outerCause)
		}
		var ve *ekuma.ValueError
		if !errors.As(symErr, &ve) || ve.Type != ekuma.TypeSymbol {
			t.Errorf("sym.Get err = %v, want *ValueError with TypeSymbol", symErr)
		}
		ve = nil
		if !errors.As(objErr, &ve) || ve.Type != ekuma.TypeObject {
			t.Errorf("obj.Invoke err = %v, want *ValueError with TypeObject", objErr)
		}
	})
}

type funcError func() error

func (f funcError) Error() string { return "funcError" }
func (f funcError) Unwrap() error { return f() }

type structFuncError struct {
	fn func() error
}

func (s structFuncError) Error() string { return "structFuncError" }
func (s structFuncError) Unwrap() error { return s.fn() }

func TestFuncErrorClosureNoCollision(t *testing.T) {
	wrapFunc := func(err error) error {
		return funcError(func() error { return err })
	}
	wrapStruct := func(err error) error {
		return structFuncError{
			fn: func() error { return err },
		}
	}

	for _, tc := range []struct {
		name string
		wrap func(error) error
	}{
		{
			name: "DirectFunc",
			wrap: wrapFunc,
		},
		{
			name: "StructWithFunc",
			wrap: wrapStruct,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var vm1, vm2 ekuma.VM
			_, foreignErr := runScript(t.Context(), &vm2, "foreign.js", `throw new Error("foreign")`)
			if foreignErr == nil {
				t.Fatal("expected foreign script error")
			}
			benignErr := errors.New("benign")

			fn := vm1.FuncOf("fn", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, errors.Join(tc.wrap(benignErr), tc.wrap(foreignErr))
			})
			if err := vm1.Global().Set(t.Context(), "fn", fn); err != nil {
				t.Fatal(err)
			}
			p := recoverHostPanic(func() {
				_, _ = runScript(t.Context(), &vm1, "main.js", `try { fn(); } catch (e) { "caught"; }`)
			})
			assertForeignPanic(t, p)
			checkUnusable(t, func() { vm1.Global() })
		})
	}
}

func TestArrayBufferNonNilBytes(t *testing.T) {
	var vm ekuma.VM
	for _, tc := range []struct {
		name string
		buf  ekuma.Value
	}{
		{
			name: "VMNewArrayBufferNil",
			buf:  vm.NewArrayBuffer(nil),
		},
		{
			name: "RealmNewArrayBufferNil",
			buf:  vm.NewRealm().NewArrayBuffer(nil),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ekuma.ArrayBufferBytes(tc.buf)
			if b == nil {
				t.Error("ArrayBufferBytes = nil, want non-nil empty slice")
			}
			if len(b) != 0 {
				t.Errorf("len(ArrayBufferBytes) = %d, want 0", len(b))
			}
		})
	}

	t.Run("SliceToImmutableEmpty", func(t *testing.T) {
		v, err := runScript(t.Context(), &vm, "ab.js", `new ArrayBuffer(4).sliceToImmutable(2, 2)`)
		if err != nil {
			t.Fatal(err)
		}
		b := ekuma.ArrayBufferBytes(v)
		if b == nil {
			t.Error("sliceToImmutable(2, 2) ArrayBufferBytes = nil, want non-nil empty slice")
		}
		if len(b) != 0 {
			t.Errorf("len(ArrayBufferBytes) = %d, want 0", len(b))
		}
	})
}

func TestPromiseResolverRejectErrorTreeBoundary(t *testing.T) {
	t.Run("UnusableBeforeForeign", func(t *testing.T) {
		var vm1, vm2, vm3 ekuma.VM
		v3 := vm3.Global()
		poisonVM(t, &vm3)

		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			_, res := vm1.NewPromise()
			checkUnusable(t, func() {
				_ = res.Reject(ctx, errors.Join(
					&ekuma.ScriptError{
						Value: v2,
					},
					&ekuma.ScriptError{
						Value: v3,
					},
				))
			})
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("ForeignPoisonsRunningVMs", func(t *testing.T) {
		makeCyclic := func(v2 ekuma.Value) error {
			e1 := &cyclicError{}
			e2 := &cyclicError{
				next: e1,
				se: &ekuma.ScriptError{
					Value: v2,
				},
			}
			e1.next = e2
			return e1
		}
		makeMulti := func(v2 ekuma.Value) error {
			errs := make([]error, 2)
			e := valueMultiErr{
				errs: errs,
			}
			errs[0] = e
			errs[1] = &ekuma.ScriptError{
				Value: v2,
			}
			return e
		}
		makeLarge := func(v2 ekuma.Value) error {
			errs := make([]error, 10500)
			for i := range 10499 {
				errs[i] = errors.New("filler")
			}
			errs[10499] = &ekuma.ScriptError{
				Value: v2,
			}
			return errors.Join(errs...)
		}

		for _, tc := range []struct {
			name    string
			settled bool
			makeErr func(ekuma.Value) error
		}{
			{
				name: "Direct",
				makeErr: func(v2 ekuma.Value) error {
					return &ekuma.ScriptError{
						Value: v2,
					}
				},
			},
			{
				name: "Wrapped",
				makeErr: func(v2 ekuma.Value) error {
					return fmt.Errorf("wrap: %w", &ekuma.ScriptError{
						Value: v2,
					})
				},
			},
			{
				name:    "Cyclic",
				makeErr: makeCyclic,
			},
			{
				name:    "MultiError",
				makeErr: makeMulti,
			},
			{
				name:    "Beyond10000Nodes",
				makeErr: makeLarge,
			},
			{
				name:    "AfterSettleDirect",
				settled: true,
				makeErr: func(v2 ekuma.Value) error {
					return &ekuma.ScriptError{
						Value: v2,
					}
				},
			},
			{
				name:    "AfterSettleBeyond10000Nodes",
				settled: true,
				makeErr: makeLarge,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var vm1, vm2 ekuma.VM
				vm1.SetUnhandledRejection(func(context.Context, ekuma.Value, ekuma.Value) {})
				cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					v2 := vm2.Global()
					_, res := vm1.NewPromise()
					if tc.settled {
						if err := res.Resolve(ctx, 1); err != nil {
							t.Errorf("Resolve: %v", err)
							return nil, nil
						}
					}
					fn1 := vm1.FuncOf("fn1", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
						return nil, res.Reject(ctx, tc.makeErr(v2))
					})
					if err := vm1.Global().Set(ctx, "fn1", fn1); err != nil {
						t.Errorf("Set: %v", err)
						return nil, nil
					}
					p := recoverHostPanic(func() {
						_, _ = runScript(ctx, &vm1, "vm1.js", `fn1()`)
					})
					assertForeignPanic(t, p)
					return 1, nil
				})
				if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
					t.Fatal(err)
				}
				checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
				checkUnusable(t, func() { vm1.Global() })
				checkUnusable(t, func() { vm2.Global() })
			})
		}
	})

	t.Run("Beyond10000NodesSameVM", func(t *testing.T) {
		var vm ekuma.VM
		val := vm.ValueOf("deep-script-error")
		errs := make([]error, 10500)
		for i := range 10499 {
			errs[i] = errors.New("filler")
		}
		errs[10499] = &ekuma.ScriptError{
			Value: val,
		}
		p, res := vm.NewPromise()
		if _, err := runScript(t.Context(), &vm, "handle.js", `0`); err != nil {
			t.Fatal(err)
		}
		vm.SetUnhandledRejection(func(context.Context, ekuma.Value, ekuma.Value) {})
		if err := res.Reject(t.Context(), errors.Join(errs...)); err != nil {
			t.Fatalf("Reject: %v", err)
		}
		st, reason := p.PromiseState()
		if st != ekuma.PromiseRejected || !reason.Equal(val) {
			t.Errorf("PromiseState = %v, %v, want rejected with %v", st, reason, val)
		}
	})

	t.Run("Beyond10000NodesForeignAlreadyCanceled", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cause := errors.New("already canceled")
		canceled, cancel := context.WithCancelCause(t.Context())
		cancel(cause)

		cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			_, res := vm1.NewPromise()
			p := recoverHostPanic(func() {
				_ = res.Reject(canceled, makeLargeForeignScriptError(v2))
			})
			assertForeignPanic(t, p)
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm2.Global() })
		// Idle vm1 was not poisoned by the pre-run foreign-VM panic.
		if _, err := runScript(t.Context(), &vm1, "ok.js", `1 + 1`); err != nil {
			t.Errorf("vm1 should remain usable, got %v", err)
		}
	})

	t.Run("Beyond10000NodesCancelMidRunPoisonsForeign", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		cause := errors.New("canceled mid-scan")
		ctx1, cancel1 := context.WithCancelCause(t.Context())
		defer cancel1(nil)

		cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			errs := make([]error, 12000)
			for i := range errs {
				errs[i] = errors.New("filler")
			}
			errs[10100] = &cancelOnUnwrapErr{
				onUnwrap: func() {
					cancel1(cause)
				},
			}
			errs[11999] = &ekuma.ScriptError{
				Value: v2,
			}
			_, res := vm1.NewPromise()
			if err := res.Reject(ctx1, errors.Join(errs...)); !errors.Is(err, cause) {
				t.Errorf("Reject err = %v, want %v", err, cause)
			}
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm1.Global() })
		checkUnusable(t, func() { vm2.Global() })
	})

	t.Run("Beyond10000NodesEarlyUnusableUnwindPoisonsDeepForeign", func(t *testing.T) {
		var vm1, vm2, vm3 ekuma.VM
		v3 := vm3.Global()
		poisonVM(t, &vm3)

		cb2 := vm2.FuncOf("cb2", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			v2 := vm2.Global()
			errs := make([]error, 10500)
			errs[0] = &ekuma.ScriptError{
				Value: v3,
			}
			for i := 1; i < 10499; i++ {
				errs[i] = errors.New("filler")
			}
			errs[10499] = &ekuma.ScriptError{
				Value: v2,
			}
			_, res := vm1.NewPromise()
			checkUnusable(t, func() {
				_ = res.Reject(ctx, errors.Join(errs...))
			})
			return 1, nil
		})
		if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
			t.Fatal(err)
		}
		checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
		checkUnusable(t, func() { vm2.Global() })
	})

	for _, alreadyCanceled := range []bool{false, true} {
		name := "Beyond10000NodesUnusableBeforeForeignActiveCtx"
		if alreadyCanceled {
			name = "Beyond10000NodesUnusableBeforeForeignCanceledCtx"
		}
		t.Run(name, func(t *testing.T) {
			var vm1, vm2, vm3 ekuma.VM
			v3 := vm3.Global()
			poisonVM(t, &vm3)

			rejectCtx := t.Context()
			if alreadyCanceled {
				var cancel context.CancelCauseFunc
				rejectCtx, cancel = context.WithCancelCause(t.Context())
				cancel(errors.New("already canceled"))
			}

			cb2 := vm2.FuncOf("cb2", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				v2 := vm2.Global()
				errs := make([]error, 10500)
				errs[0] = &ekuma.ScriptError{
					Value: v2,
				}
				for i := 1; i < 10499; i++ {
					errs[i] = errors.New("filler")
				}
				errs[10499] = &ekuma.ScriptError{
					Value: v3,
				}
				_, res := vm1.NewPromise()
				checkUnusable(t, func() {
					_ = res.Reject(rejectCtx, errors.Join(errs...))
				})
				return 1, nil
			})
			if err := vm2.Global().Set(t.Context(), "cb2", cb2); err != nil {
				t.Fatal(err)
			}
			checkUnusable(t, func() { runScript(t.Context(), &vm2, "vm2.js", `cb2()`) })
			checkUnusable(t, func() { vm2.Global() })
		})
	}
}

type infiniteUnwrapErr struct {
	depth int
}

func (e *infiniteUnwrapErr) Error() string {
	return "infinite unwrap"
}

func (e *infiniteUnwrapErr) Unwrap() error {
	return &infiniteUnwrapErr{
		depth: e.depth + 1,
	}
}

func TestInfiniteUnwrapErrorBounded(t *testing.T) {
	t.Run("PromiseResolverRejectCanceledCtx", func(t *testing.T) {
		var vm ekuma.VM
		_, resolver := vm.NewPromise()
		canceledCtx, cancel := context.WithCancel(t.Context())
		cancel()

		done := make(chan error, 1)
		go func() {
			done <- resolver.Reject(canceledCtx, &infiniteUnwrapErr{})
		}()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Reject error = %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("PromiseResolver.Reject hung on infinite Unwrap() error with canceled ctx")
		}
	})

	t.Run("HostCallbackWhileOtherVMRunning", func(t *testing.T) {
		var otherVM ekuma.VM
		otherStarted := make(chan struct{})
		otherCtx, otherCancel := context.WithCancel(t.Context())
		defer otherCancel()

		var wg sync.WaitGroup
		wg.Go(func() {
			otherFn := otherVM.FuncOf("signal", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				close(otherStarted)
				return nil, nil
			})
			_ = otherVM.Global().Set(otherCtx, "signal", otherFn)
			_, _ = runScript(otherCtx, &otherVM, "spin.js", `signal(); for (;;) {}`)
		})
		<-otherStarted

		var vm ekuma.VM
		fn := vm.FuncOf("failInf", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			return nil, &infiniteUnwrapErr{}
		})
		if err := vm.Global().Set(t.Context(), "failInf", fn); err != nil {
			t.Fatal(err)
		}

		shortCtx, shortCancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer shortCancel()
		done := make(chan error, 1)
		go func() {
			_, err := runScript(shortCtx, &vm, "call_inf.js", `failInf()`)
			done <- err
		}()
		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Eval error = %v, want context.DeadlineExceeded", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("host callback with infinite Unwrap() hung while another VM was running")
		}

		otherCancel()
		wg.Wait()
	})
}

func TestDiscardEnterBoundaryAndAtomicsWaitWake(t *testing.T) {
	t.Run("CrossGoroutinePoisonDuringEval", func(t *testing.T) {
		for range 10 {
			var vm1, vm2 ekuma.VM
			v1, err := runScript(t.Context(), &vm1, "v1.js", `({})`)
			if err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			wg.Go(func() {
				defer func() { _ = recover() }()
				_, _ = runScript(t.Context(), &vm1, "work.js", `
					let s = 0;
					for (let i = 0; i < 50000; i++) {
						s += i;
					}
					s;
				`)
			})
			func() {
				defer func() { _ = recover() }()
				_ = vm2.Global().Set(t.Context(), "foreign", v1)
			}()
			wg.Wait()
		}
	})

	t.Run("AtomicsWaitWakesOnDiscard", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		v1, err := runScript(t.Context(), &vm1, "init.js", `
			globalThis.sab = new SharedArrayBuffer(4);
			globalThis.ia = new Int32Array(sab);
			({});
		`)
		if err != nil {
			t.Fatal(err)
		}
		waiting := make(chan struct{})
		markWaiting := vm1.FuncOf("markWaiting", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			close(waiting)
			return nil, nil
		})
		if err := vm1.Global().Set(t.Context(), "markWaiting", markWaiting); err != nil {
			t.Fatal(err)
		}

		done := make(chan error, 1)
		go func() {
			_, err := runScript(t.Context(), &vm1, "wait.js", `
				markWaiting();
				Atomics.wait(ia, 0, 0, 30000);
			`)
			done <- err
		}()
		<-waiting
		time.Sleep(10 * time.Millisecond)

		func() {
			defer func() { _ = recover() }()
			_ = vm2.Global().Set(t.Context(), "foreign", v1)
		}()

		select {
		case err := <-done:
			if err == nil {
				t.Errorf("expected error from discarded Atomics.wait, got nil")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Atomics.wait did not wake promptly after VM Discard")
		}
	})
}
