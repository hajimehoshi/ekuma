// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/hajimehoshi/ekuma"
)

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

func TestCallbackErrorMatch(t *testing.T) {
	var vm, other ekuma.VM
	local := vm.Global()
	foreign := other.Global()
	f := vm.FuncOf("fail", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		return foreign, errors.Join((*ekuma.ScriptError)(nil), asScriptError{}, &ekuma.ScriptError{
			Value: local,
		}, &ekuma.ScriptError{
			Value: foreign,
		})
	})
	_, err := f.Invoke(t.Context())
	if se, ok := errors.AsType[*ekuma.ScriptError](err); !ok || !se.Value.Equal(local) {
		t.Errorf("Invoke returned %v, want first exception", err)
	}
	dep := other.NewSyntheticModule("dep", nil)
	vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
		return dep, errors.Join((*ekuma.SyntaxError)(nil), &ekuma.SyntaxError{
			Message: "invalid",
		})
	})
	m, err := vm.ParseModule(t.Context(), "main", "import 'dep'")
	if err != nil {
		t.Fatal(err)
	}
	err = m.LoadRequestedModules(t.Context())
	se, ok := errors.AsType[*ekuma.ScriptError](err)
	if !ok {
		t.Fatalf("LoadRequestedModules returned %v", err)
	}
	ctor, err := vm.Global().Get(t.Context(), "SyntaxError")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := se.Value.InstanceOf(t.Context(), ctor); !ok || err != nil {
		t.Errorf("expected SyntaxError, got %v (%v)", se.Value, err)
	}
}

func TestForeignExceptionUnwindsOnlyCallee(t *testing.T) {
	var caller, callee ekuma.VM
	foreign := caller.Global()
	fail := callee.FuncOf("fail", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		return nil, errors.Join((*ekuma.ScriptError)(nil), asScriptError{
			se: &ekuma.ScriptError{
				Value: foreign,
			},
		})
	})
	f := caller.FuncOf("f", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
		assertForeignPanic(t, recoverHostPanic(func() { fail.Invoke(ctx) }))
		return 42, nil
	})
	if v, err := f.Invoke(t.Context()); err != nil || v.Float() != 42 {
		t.Errorf("Invoke = %v, %v", v, err)
	}
	checkUnusable(t, func() { callee.Global() })
}

func TestJoinedForeignScriptError(t *testing.T) {
	var owner ekuma.VM
	joined := errors.Join((*ekuma.ScriptError)(nil), &ekuma.ScriptError{
		Value: owner.Global(),
	})
	t.Run("Loader", func(t *testing.T) {
		var vm ekuma.VM
		vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
			return nil, joined
		})
		m, err := vm.ParseModule(t.Context(), "main", "import 'dep'")
		if err != nil {
			t.Fatal(err)
		}
		assertForeignPanic(t, recoverHostPanic(func() { m.LoadRequestedModules(t.Context()) }))
		checkUnusable(t, func() { vm.Global() })
	})
	t.Run("Reject", func(t *testing.T) {
		var vm ekuma.VM
		_, r := vm.NewPromise()
		assertForeignPanic(t, recoverHostPanic(func() { r.Reject(t.Context(), joined) }))
	})
	assertVMUsable(t, &owner)
}

func TestContainerValidationOrder(t *testing.T) {
	var vm, other, bad ekuma.VM
	first, last := other.Global(), bad.Global()
	poisonVM(t, &bad)
	assertForeignPanic(t, recoverHostPanic(func() { vm.ValueOf([]any{first, last}) }))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := vm.Global().Set(ctx, "x", []any{first}); !errors.Is(err, context.Canceled) {
		t.Errorf("Set returned %v", err)
	}
	assertVMUsable(t, &other)
}
ther)
}

type callbackError func()

func (e callbackError) Error() string {
	e()
	return "host error"
}

type callbackSyntaxError func()

func (e callbackSyntaxError) Error() string { return "syntax error" }

func (e callbackSyntaxError) As(target any) bool {
	if p, ok := target.(**ekuma.SyntaxError); ok {
		e()
		*p = &ekuma.SyntaxError{}
		return true
	}
	return false
}

func TestHostErrorInterrupt(t *testing.T) {
	for _, method := range []string{"Func", "Loader", "LoaderSyntax"} {
		t.Run(method, func(t *testing.T) {
			var vm ekuma.VM
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			cause := errors.New("stop")
			stop := func() { cancel(cause) }
			data := []byte{0}
			if err := vm.Global().Set(ctx, "buf", vm.NewArrayBuffer(data)); err != nil {
				t.Fatal(err)
			}
			var src string
			if method == "Func" {
				fail := vm.FuncOf("fail", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					return nil, callbackError(stop)
				})
				if err := vm.Global().Set(ctx, "fail", fail); err != nil {
					t.Fatal(err)
				}
				src = `const bytes = new Uint8Array(buf); try { fail(); } catch { bytes[0] = 1; }`
			} else {
				vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
					if method == "LoaderSyntax" {
						return nil, callbackSyntaxError(stop)
					}
					return nil, callbackError(stop)
				})
				src = `const bytes = new Uint8Array(buf); import("dep"); bytes[0] = 1;`
			}
			if _, err := evalScript(ctx, &vm, src); !errors.Is(err, cause) {
				t.Errorf("evaluation returned %v, want %v", err, cause)
			}
			if data[0] != 0 {
				t.Error("JavaScript continued after cancellation in the host error")
			}
			checkUnusable(t, func() { vm.Global() })
		})
	}
}

type callbackWrapper func()

func (e callbackWrapper) Error() string { return "wrapper" }

func (e callbackWrapper) Unwrap() error {
	e()
	return nil
}

func TestPromiseRejectInterrupt(t *testing.T) {
	for _, state := range []string{"pending", "settled"} {
		for _, source := range []string{"outer", "nested"} {
			t.Run(state+"/"+source, func(t *testing.T) {
				var vm ekuma.VM
				p, r := vm.NewPromise()
				ctx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil)
				if state == "settled" {
					if err := r.Resolve(ctx, 1); err != nil {
						t.Fatal(err)
					}
				}
				cause := errors.New("stop")
				var reason error = callbackError(func() { cancel(cause) })
				if source == "nested" {
					child, stop := context.WithCancelCause(ctx)
					stop(cause)
					reason = callbackWrapper(func() {
						if _, err := vm.Global().Get(child, "x"); !errors.Is(err, cause) {
							t.Errorf("nested Get returned %v, want %v", err, cause)
						}
					})
				}
				if err := r.Reject(ctx, reason); !errors.Is(err, cause) {
					t.Errorf("Reject returned %v, want %v", err, cause)
				}
				if st, _ := p.PromiseState(); st == ekuma.PromiseRejected {
					t.Error("interrupted rejection settled the promise")
				}
				checkUnusable(t, func() { vm.Global() })
			})
		}
	}
}
