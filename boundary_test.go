// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma"
	"github.com/hajimehoshi/ekuma/internal/poll"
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

type nilHostError struct{}

func (*nilHostError) Error() string { panic("unexpected Error") }
func (*nilHostError) As(any) bool   { panic("unexpected As") }
func (*nilHostError) Unwrap() error { panic("unexpected Unwrap") }

// wrappedNilPathError wraps a nil *os.PathError without calling its Error method.
type wrappedNilPathError struct{}

func (wrappedNilPathError) Error() string { return "wrap: <nil>" }
func (wrappedNilPathError) Unwrap() error { return (*os.PathError)(nil) }

func TestTypedNilHostError(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name    string
		err     error
		message string
		wrapped bool
	}{
		{
			name:    "PathError",
			err:     (*os.PathError)(nil),
			message: "<nil>",
		},
		{
			name:    "As",
			err:     (*nilHostError)(nil),
			message: "<nil>",
		},
		{
			name:    "Wrapped",
			err:     wrappedNilPathError{},
			message: "wrap: <nil>",
			wrapped: true,
		},
		{
			name:    "Joined",
			err:     errors.Join(errors.New("first"), (*os.PathError)(nil)),
			message: "first\n<nil>",
			wrapped: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var vm ekuma.VM
			check := func(method string, err error) {
				t.Helper()
				se, ok := errors.AsType[*ekuma.ScriptError](err)
				if !ok {
					t.Errorf("%s returned %T, want *ScriptError", method, err)
					return
				}
				if se.Unwrap() != tc.err {
					t.Errorf("%s lost the original error", method)
				}
				if got := toString(t, &vm, se.Value); got != "Error: "+tc.message {
					t.Errorf("%s threw %q, want %q", method, got, "Error: "+tc.message)
				}
			}
			f := vm.FuncOf("f", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, tc.err
			})
			_, err := f.Invoke(ctx)
			check("Invoke", err)

			vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
				return nil, tc.err
			})
			m, err := vm.ParseModule(ctx, "main", "import 'dep'")
			if err != nil {
				t.Fatal(err)
			}
			check("LoadRequestedModules", m.LoadRequestedModules(ctx))

			if tc.wrapped {
				p, r := vm.NewPromise()
				if err := r.Reject(ctx, tc.err); err != nil {
					t.Fatal(err)
				}
				_, reason := p.PromiseState()
				check("Reject", &ekuma.ScriptError{
					Value: reason,
				})
			}
		})
	}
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
	assertVMUsable(t, &owner)
}

func TestPromiseRejectForeignBeforeCancellation(t *testing.T) {
	var vm, other ekuma.VM
	_, r := vm.NewPromise()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	se := &ekuma.ScriptError{
		Value: other.Global(),
	}
	assertForeignPanic(t, recoverHostPanic(func() { r.Reject(ctx, se) }))
	assertVMUsable(t, &vm)
}

func TestPromiseRejectForeignScriptError(t *testing.T) {
	var owner, bad ekuma.VM
	foreign, unusable := owner.Global(), bad.Global()
	poisonVM(t, &bad)
	for _, tc := range []struct {
		name  string
		value ekuma.Value
		want  string
	}{
		{
			name:  "foreign",
			value: foreign,
			want:  "ekuma: value belongs to another VM: <object>",
		},
		{
			name:  "unusable",
			value: unusable,
			want:  "ekuma: VM is unusable",
		},
	} {
		for _, form := range []string{"direct", "joined"} {
			var reason error = &ekuma.ScriptError{
				Value: tc.value,
			}
			if form == "joined" {
				reason = errors.Join((*ekuma.ScriptError)(nil), reason)
			}
			for _, state := range []string{"pending", "settled"} {
				t.Run(tc.name+"/"+form+"/"+state, func(t *testing.T) {
					var vm ekuma.VM
					p, r := vm.NewPromise()
					if state == "settled" {
						if err := r.Resolve(t.Context(), 1); err != nil {
							t.Fatal(err)
						}
					}
					before, _ := p.PromiseState()
					if got := recoverHostPanic(func() { r.Reject(t.Context(), reason) }); got != tc.want {
						t.Errorf("idle Reject panic = %v, want %q", got, tc.want)
					}
					if after, _ := p.PromiseState(); after != before {
						t.Errorf("Reject changed promise state from %v to %v", before, after)
					}
					assertVMUsable(t, &vm)

					f := vm.FuncOf("reject", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
						return nil, r.Reject(ctx, reason)
					})
					if got := recoverHostPanic(func() { f.Invoke(t.Context()) }); got != tc.want {
						t.Errorf("nested Reject panic = %v, want %q", got, tc.want)
					}
					checkUnusable(t, func() { vm.Global() })
				})
			}
		}
	}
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

func TestOwnerlessReceiverDuringStop(t *testing.T) {
	var vm ekuma.VM
	obj := vm.Global()
	child, cancel := context.WithCancel(t.Context())
	cancel()
	f := vm.FuncOf("f", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
		if _, err := obj.Get(child, "x"); !errors.Is(err, context.Canceled) {
			t.Fatalf("nested Get returned %v", err)
		}
		if _, err := obj.InstanceOf(ctx, ekuma.Undefined()); !errors.Is(err, context.Canceled) {
			t.Errorf("InstanceOf returned %v, want cancellation", err)
		}
		buf := vm.NewArrayBuffer(nil)
		vm.DetachArrayBuffer(vm.ValueOf(buf))
		vm.NewSyntheticModule("named", map[string]ekuma.Value{"x": obj})
		vm.NewDefaultExportSyntheticModule("default", obj)
		return nil, nil
	})
	if _, err := f.Invoke(t.Context()); !errors.Is(err, context.Canceled) {
		t.Errorf("Invoke returned %v, want cancellation", err)
	}
}

func TestOwnerlessReceiverInPureCallback(t *testing.T) {
	for _, operand := range []string{"key", "argument"} {
		t.Run(operand, func(t *testing.T) {
			var vm ekuma.VM
			obj := vm.Global()
			vm.SetClock(func() time.Time {
				if operand == "key" {
					ekuma.Undefined().GetWithValueKey(t.Context(), obj)
				} else {
					ekuma.Null().Invoke(t.Context(), nil, obj)
				}
				return time.Time{}
			})
			if p := recoverHostPanic(func() { evalScript(t.Context(), &vm, "Date.now()") }); p == nil {
				t.Error("reentry did not panic")
			}
			checkUnusable(t, func() { vm.Global() })
		})
	}
}

func TestScriptErrorReentryInPureCallback(t *testing.T) {
	sentinel := errors.New("host boom")
	for _, kind := range []string{"Unsnapshotted", "Snapshotted"} {
		for _, hook := range []string{"SetClock", "SetRandomSource"} {
			for _, method := range []string{"Error", "Unwrap"} {
				t.Run(kind+"/"+hook+"/"+method, func(t *testing.T) {
					var vm ekuma.VM
					fail := vm.FuncOf("fail", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
						return nil, sentinel
					})
					_, err := fail.Invoke(t.Context())
					snapshotted, ok := errors.AsType[*ekuma.ScriptError](err)
					if !ok {
						t.Fatalf("got %T, want *ekuma.ScriptError", err)
					}
					se := snapshotted
					if kind == "Unsnapshotted" {
						se = &ekuma.ScriptError{
							Value: snapshotted.Value,
						}
					}
					var gotMsg string
					var gotUnwrap error
					call := func() {
						if method == "Error" {
							gotMsg = se.Error()
						} else {
							gotUnwrap = se.Unwrap()
						}
					}
					var expr string
					if hook == "SetClock" {
						vm.SetClock(func() time.Time {
							call()
							return time.Time{}
						})
						expr = "Date.now()"
					} else {
						vm.SetRandomSource(funcRandSource(func() uint64 {
							call()
							return 0
						}))
						expr = "Math.random()"
					}
					if kind == "Unsnapshotted" {
						if got := recoverHostPanic(func() { evalScript(t.Context(), &vm, expr) }); got != "ekuma: SetClock or SetRandomSource callback cannot call into VM" {
							t.Errorf("panic = %v, want reentry panic", got)
						}
						checkUnusable(t, func() { vm.Global() })
						return
					}
					if _, err := evalScript(t.Context(), &vm, expr); err != nil {
						t.Errorf("snapshotted ScriptError.%s in %s failed: %v", method, hook, err)
					}
					if method == "Error" && gotMsg == "" {
						t.Error("snapshotted ScriptError.Error() returned empty string")
					}
					if method == "Unwrap" && !errors.Is(gotUnwrap, sentinel) {
						t.Errorf("snapshotted ScriptError.Unwrap() = %v, want %v", gotUnwrap, sentinel)
					}
					assertVMUsable(t, &vm)
				})
			}
		}
	}
}

func TestInstanceOfBoundaryOrder(t *testing.T) {
	t.Run("PureCallbackWithForeignTarget", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		v := vm1.Global()
		foreignCtor, err := vm2.Global().Get(t.Context(), "Object")
		if err != nil {
			t.Fatal(err)
		}
		vm1.SetClock(func() time.Time {
			_, _ = v.InstanceOf(t.Context(), foreignCtor)
			return time.Time{}
		})
		if got := recoverHostPanic(func() { evalScript(t.Context(), &vm1, "Date.now()") }); got != "ekuma: SetClock or SetRandomSource callback cannot call into VM" {
			t.Errorf("panic = %v, want reentry panic", got)
		}
		checkUnusable(t, func() { vm1.Global() })
		assertVMUsable(t, &vm2)
	})

	t.Run("ForeignTargetHostOrder", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		v := vm1.Global()
		foreignTarget := vm2.ValueOf("foreign-target")
		if got := recoverHostPanic(func() { _, _ = v.InstanceOf(t.Context(), foreignTarget) }); got != "ekuma: value belongs to another VM: foreign-target" {
			t.Errorf("panic = %v, want foreign target panic", got)
		}
		assertVMUsable(t, &vm1)
		assertVMUsable(t, &vm2)
	})

	t.Run("NestedStopChecksReceiverFirst", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		v := vm1.Global()
		foreignCtor, err := vm2.Global().Get(t.Context(), "Object")
		if err != nil {
			t.Fatal(err)
		}
		child, cancel := context.WithCancel(t.Context())
		cancel()
		var instErr error
		trigger := vm1.FuncOf("trigger", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			if _, err := v.Get(child, "x"); !errors.Is(err, context.Canceled) {
				t.Fatalf("nested Get err = %v, want context.Canceled", err)
			}
			_, instErr = v.InstanceOf(ctx, foreignCtor)
			return nil, nil
		})
		if _, err := trigger.Invoke(t.Context()); !errors.Is(err, context.Canceled) {
			t.Errorf("Invoke err = %v, want context.Canceled", err)
		}
		if !errors.Is(instErr, context.Canceled) {
			t.Errorf("InstanceOf err = %v, want context.Canceled", instErr)
		}
		assertVMUsable(t, &vm2)
	})

	t.Run("PrimitiveReceiver", func(t *testing.T) {
		var vm ekuma.VM
		ctx := t.Context()
		ctor, err := vm.Global().Get(ctx, "Object")
		if err != nil {
			t.Fatal(err)
		}
		customCtor, err := runScript(ctx, &vm, "has-instance.js", `({ [Symbol.hasInstance](x) { return x === undefined; } })`)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := vm.ValueOf(1).InstanceOf(ctx, ctor); err != nil || ok {
			t.Errorf("1 instanceof Object = (%v, %v), want (false, nil)", ok, err)
		}
		if ok, err := ekuma.Undefined().InstanceOf(ctx, ctor); err != nil || ok {
			t.Errorf("undefined instanceof Object = (%v, %v), want (false, nil)", ok, err)
		}
		if ok, err := ekuma.Undefined().InstanceOf(ctx, customCtor); err != nil || !ok {
			t.Errorf("undefined instanceof customCtor = (%v, %v), want (true, nil)", ok, err)
		}
	})
}

func TestForeignOwnerInPureCallback(t *testing.T) {
	var owner, other ekuma.VM
	obj := owner.Global()
	dep := owner.NewSyntheticModule("dep", nil)
	other.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
		return dep, nil
	})
	m, err := other.ParseModule(t.Context(), "main", "import 'dep'")
	if err != nil {
		t.Fatal(err)
	}
	owner.SetClock(func() time.Time {
		assertForeignPanic(t, recoverHostPanic(func() { other.ValueOf(obj) }))
		if p := recoverHostPanic(func() { m.LoadRequestedModules(t.Context()) }); p != "ekuma: module loader returned a Module of another VM" {
			t.Errorf("unexpected loader panic %v", p)
		}
		return time.Unix(0, 0)
	})
	run(t, &owner, "Date.now()")
	assertVMUsable(t, &owner)
	checkUnusable(t, func() { other.Global() })
}

func TestPromiseRejectWrappedForeignSkipsPendingJobs(t *testing.T) {
	for _, form := range []string{"fmt.Errorf", "errors.Join"} {
		for _, state := range []string{"pending", "settled"} {
			for _, jobAction := range []string{"record", "cancel", "panic"} {
				t.Run(form+"/"+state+"/"+jobAction, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						var vm1, vm2 ekuma.VM
						foreign := vm2.Global()
						var wrapped error = &ekuma.ScriptError{
							Value: foreign,
						}
						if form == "fmt.Errorf" {
							wrapped = fmt.Errorf("wrap: %w", wrapped)
						} else {
							wrapped = errors.Join(errors.New("first"), wrapped)
						}

						ctx, cancel := context.WithCancel(t.Context())
						defer cancel()

						var jobRan bool
						var inReject bool
						onJob := vm1.FuncOf("onJob", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
							jobRan = true
							if inReject {
								switch jobAction {
								case "cancel":
									cancel()
								case "panic":
									panic("pending job must not run")
								}
							}
							return nil, nil
						})
						if err := vm1.Global().Set(t.Context(), "onJob", onJob); err != nil {
							t.Fatal(err)
						}
						// Queue an Atomics.waitAsync job whose deadline expires while vm1 is idle.
						if _, err := runScript(t.Context(), &vm1, "wait.js", `
							const ia = new Int32Array(new SharedArrayBuffer(4));
							Atomics.waitAsync(ia, 0, 0, 1).value.then(() => { onJob(); });
						`); err != nil {
							t.Fatal(err)
						}
						time.Sleep(2 * time.Millisecond)

						p, r := vm1.NewPromise()
						if state == "settled" {
							// Settle without letting the timed-out waitAsync job run beforehand:
							// create a fresh pending waitAsync after settling instead.
							if err := r.Resolve(t.Context(), 1); err != nil {
								t.Fatal(err)
							}
							jobRan = false
							if _, err := runScript(t.Context(), &vm1, "wait2.js", `
								Atomics.waitAsync(ia, 0, 0, 1).value.then(() => { onJob(); });
							`); err != nil {
								t.Fatal(err)
							}
							time.Sleep(2 * time.Millisecond)
						}

						before, _ := p.PromiseState()
						inReject = true
						panicVal := recoverHostPanic(func() {
							_ = r.Reject(ctx, wrapped)
						})
						inReject = false
						assertForeignPanic(t, panicVal)
						if jobRan {
							t.Error("pending job ran before foreign-value ownership panic")
						}
						if after, _ := p.PromiseState(); after != before {
							t.Errorf("promise state changed from %v to %v", before, after)
						}
						assertVMUsable(t, &vm1)
						assertVMUsable(t, &vm2)

						if jobAction == "record" && !jobRan {
							t.Error("pending waitAsync job did not run when vm1 subsequently executed")
						}
					})
				})
			}
		}
	}
}

func TestHostErrorJoinEdgeCases(t *testing.T) {
	ctx := t.Context()
	joinType := reflect.TypeOf(errors.Join(errors.New("x")))

	typedNilJoin := reflect.Zero(joinType).Interface().(error)
	emptyJoin := reflect.New(joinType.Elem()).Interface().(error)
	mutatedJoin := errors.Join(errors.New("a"), errors.New("b"))
	mutatedJoin.(interface{ Unwrap() []error }).Unwrap()[0] = nil

	for _, tc := range []struct {
		name      string
		err       error
		wantMsg   string
		directRej bool
	}{
		{
			name:      "TypedNilJoin",
			err:       typedNilJoin,
			wantMsg:   "<nil>",
			directRej: false,
		},
		{
			name:      "WrappedTypedNilJoin",
			err:       errors.Join(errors.New("before"), typedNilJoin),
			wantMsg:   "before\n<nil>",
			directRej: true,
		},
		{
			name:      "EmptyJoin",
			err:       emptyJoin,
			wantMsg:   "",
			directRej: true,
		},
		{
			name:      "NestedEmptyJoin",
			err:       errors.Join(emptyJoin, errors.New("after")),
			wantMsg:   "\nafter",
			directRej: true,
		},
		{
			name:      "MutatedNilChild",
			err:       mutatedJoin,
			wantMsg:   "<nil>\nb",
			directRej: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var vm ekuma.VM
			f := vm.FuncOf("fail", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				return nil, tc.err
			})
			_, err := f.Invoke(ctx)
			se, ok := errors.AsType[*ekuma.ScriptError](err)
			if !ok {
				t.Fatalf("Invoke returned %T (%v), want *ScriptError", err, err)
			}
			msg, err := se.Value.Get(ctx, "message")
			if err != nil {
				t.Fatal(err)
			}
			if got := msg.String(); got != tc.wantMsg {
				t.Errorf("Func message = %q, want %q", got, tc.wantMsg)
			}
			assertVMUsable(t, &vm)

			if tc.directRej {
				p, r := vm.NewPromise()
				vm.SetUnhandledRejection(func(context.Context, ekuma.Value, ekuma.Value) {})
				if err := r.Reject(ctx, tc.err); err != nil {
					t.Fatalf("Reject: %v", err)
				}
				_, reason := p.PromiseState()
				msg, err := reason.Get(ctx, "message")
				if err != nil {
					t.Fatal(err)
				}
				if got := msg.String(); got != tc.wantMsg {
					t.Errorf("Reject message = %q, want %q", got, tc.wantMsg)
				}
				assertVMUsable(t, &vm)
			}
		})
	}
}

func TestHostErrorMessageDAGPollBudgetAndClip(t *testing.T) {
	t.Run("DAGPollBudget", func(t *testing.T) {
		var vm ekuma.VM
		leaf := errors.New(strings.Repeat("a", 16<<10))
		dag := leaf
		for range 14 {
			dag = errors.Join(dag, dag)
		}
		fn := vm.FuncOf("failDAG", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			return nil, dag
		})
		if err := vm.Global().Set(t.Context(), "failDAG", fn); err != nil {
			t.Fatal(err)
		}
		script, err := vm.ParseScript(t.Context(), "dag.js", "failDAG()")
		if err != nil {
			t.Fatal(err)
		}
		var evalErr error
		polls, maxGap := ekuma.MeasureVMPoll(&vm, 1, func() {
			_, evalErr = script.Evaluate(t.Context())
		})
		if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("Evaluate error = %v, want ErrPollBudgetExceeded", evalErr)
		}
		if polls < 1 {
			t.Errorf("polls = %d, want >= 1", polls)
		}
		checkAllocGap(t, maxGap, 4<<20)
	})

	t.Run("ClipUTF8Boundary", func(t *testing.T) {
		var vm ekuma.VM
		// Each "あ" is 3 bytes in UTF-8; clipping at 7 bytes must produce "ああ" (6 bytes).
		joined := errors.Join(errors.New("あああ"), errors.New("いいい"))
		got := ekuma.HostErrorMessageWithLimit(&vm, joined, 7)
		if !utf8.ValidString(got) {
			t.Errorf("clipped string %q is not valid UTF-8", got)
		}
		if got != "ああ" {
			t.Errorf("clipped string = %q, want %q", got, "ああ")
		}
		// Clipping across a newline and second leaf must stop at the limit.
		joined2 := errors.Join(errors.New("ab"), errors.New("あああ"), errors.New("zzz"))
		got2 := ekuma.HostErrorMessageWithLimit(&vm, joined2, 7)
		if !utf8.ValidString(got2) {
			t.Errorf("clipped string %q is not valid UTF-8", got2)
		}
		if got2 != "ab\nあ" {
			t.Errorf("clipped string = %q, want %q", got2, "ab\nあ")
		}
	})
}

func TestForeignValidationOrderUnderCancelledContext(t *testing.T) {
	t.Run("IdleCancelledContext", func(t *testing.T) {
		var vm, other ekuma.VM
		foreign := other.Global()
		_, r := vm.NewPromise()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		assertForeignPanic(t, recoverHostPanic(func() { _ = r.Resolve(ctx, foreign) }))
		assertVMUsable(t, &vm)

		assertForeignPanic(t, recoverHostPanic(func() {
			_ = r.Reject(ctx, &ekuma.ScriptError{
				Value: foreign,
			})
		}))
		assertVMUsable(t, &vm)

		assertForeignPanic(t, recoverHostPanic(func() { _ = vm.Global().Set(ctx, "x", foreign) }))
		assertVMUsable(t, &vm)
		assertVMUsable(t, &other)
	})

	t.Run("RunningOuterCancelNotRaised", func(t *testing.T) {
		for _, op := range []string{"PromiseResolve", "PromiseReject", "ValueSet"} {
			t.Run(op, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var vm, other ekuma.VM
					foreign := other.Global()
					_, r := vm.NewPromise()
					outerCause := errors.New("outer done")
					outerCtx, cancel := context.WithCancelCause(t.Context())
					defer cancel(nil)

					var panicVal any
					trigger := vm.FuncOf("trigger", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
						cancel(outerCause)
						synctest.Wait()
						panicVal = recoverHostPanic(func() {
							switch op {
							case "PromiseResolve":
								_ = r.Resolve(context.Background(), foreign)
							case "PromiseReject":
								_ = r.Reject(context.Background(), &ekuma.ScriptError{
									Value: foreign,
								})
							case "ValueSet":
								_ = vm.Global().Set(context.Background(), "x", foreign)
							}
						})
						return nil, nil
					})
					if _, err := trigger.Invoke(outerCtx); !errors.Is(err, outerCause) {
						t.Errorf("outer Invoke err = %v, want %v", err, outerCause)
					}
					assertForeignPanic(t, panicVal)
					assertVMUsable(t, &other)
				})
			})
		}
	})

	t.Run("RunningAlreadyRaisedStop", func(t *testing.T) {
		for _, op := range []string{"PromiseResolve", "ValueSet"} {
			t.Run(op, func(t *testing.T) {
				var vm, other ekuma.VM
				foreign := other.Global()
				_, r := vm.NewPromise()
				child, cancel := context.WithCancel(t.Context())
				cancel()

				var opErr error
				trigger := vm.FuncOf("trigger", func(ctx context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
					if _, err := vm.Global().Get(child, "x"); !errors.Is(err, context.Canceled) {
						t.Fatalf("nested Get err = %v, want context.Canceled", err)
					}
					switch op {
					case "PromiseResolve":
						opErr = r.Resolve(ctx, foreign)
					case "ValueSet":
						opErr = vm.Global().Set(ctx, "x", foreign)
					}
					return nil, nil
				})
				if _, err := trigger.Invoke(t.Context()); !errors.Is(err, context.Canceled) {
					t.Errorf("outer Invoke err = %v, want context.Canceled", err)
				}
				if !errors.Is(opErr, context.Canceled) {
					t.Errorf("%s err = %v, want context.Canceled", op, opErr)
				}
				assertVMUsable(t, &other)
			})
		}
	})
}

func TestPromiseRejectMidExecutionNestedCancel(t *testing.T) {
	var vm ekuma.VM
	p, r := vm.NewPromise()

	innerCause := errors.New("inner mid-execution stop")
	innerCtx, innerCancel := context.WithCancelCause(t.Context())
	defer innerCancel(nil)

	cancelFn := vm.FuncOf("cancelInner", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
		innerCancel(innerCause)
		return nil, nil
	})
	if err := vm.Global().Set(t.Context(), "cancelInner", cancelFn); err != nil {
		t.Fatal(err)
	}
	script, err := vm.ParseScript(t.Context(), "mid.js", `cancelInner(); while (true) {}`)
	if err != nil {
		t.Fatal(err)
	}

	var innerErr error
	reason := callbackWrapper(func() {
		// Swallow the nested cancellation error; the outer Reject must still observe it.
		_, innerErr = script.Evaluate(innerCtx)
	})

	err = r.Reject(t.Context(), reason)
	if !errors.Is(innerErr, innerCause) {
		t.Errorf("inner Evaluate err = %v, want %v", innerErr, innerCause)
	}
	if !errors.Is(err, innerCause) {
		t.Errorf("outer Reject err = %v, want %v", err, innerCause)
	}
	if st, _ := p.PromiseState(); st != ekuma.PromisePending {
		t.Errorf("promise state = %v, want pending", st)
	}
	checkUnusable(t, func() { vm.Global() })
}

type countingHostError struct {
	inner         error
	asScriptCalls int
	asSyntaxCalls int
	unwrapCalls   int
	errorCalls    int
}

func (e *countingHostError) Error() string {
	e.errorCalls++
	return "counting host error"
}

func (e *countingHostError) As(target any) bool {
	switch target.(type) {
	case **ekuma.ScriptError:
		e.asScriptCalls++
	case **ekuma.SyntaxError:
		e.asSyntaxCalls++
	}
	return false
}

func (e *countingHostError) Unwrap() error {
	e.unwrapCalls++
	return e.inner
}

func TestInspectHostErrorSinglePass(t *testing.T) {
	t.Run("PlainError", func(t *testing.T) {
		var vm ekuma.VM
		ce := &countingHostError{
			inner: errors.New("leaf"),
		}
		vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
			return nil, ce
		})
		m, err := vm.ParseModule(t.Context(), "main.js", `import "dep";`)
		if err != nil {
			t.Fatal(err)
		}
		err = m.LoadRequestedModules(t.Context())
		if !errors.Is(err, ce) {
			t.Fatalf("LoadRequestedModules err = %v, want wrapped countingHostError", err)
		}
		if ce.unwrapCalls != 1 {
			t.Errorf("Unwrap calls = %d, want 1", ce.unwrapCalls)
		}
		if ce.asScriptCalls != 1 {
			t.Errorf("As(*ScriptError) calls = %d, want 1", ce.asScriptCalls)
		}
		if ce.asSyntaxCalls != 1 {
			t.Errorf("As(*SyntaxError) calls = %d, want 1", ce.asSyntaxCalls)
		}
		if ce.errorCalls != 1 {
			t.Errorf("Error calls = %d, want 1", ce.errorCalls)
		}
	})

	t.Run("WrappedSyntaxError", func(t *testing.T) {
		var vm ekuma.VM
		ce := &countingHostError{
			inner: &ekuma.SyntaxError{
				File:    "dep.js",
				Line:    1,
				Column:  1,
				Message: "bad syntax",
			},
		}
		vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
			return nil, ce
		})
		m, err := vm.ParseModule(t.Context(), "main.js", `import "dep";`)
		if err != nil {
			t.Fatal(err)
		}
		err = m.LoadRequestedModules(t.Context())
		se, ok := errors.AsType[*ekuma.ScriptError](err)
		if !ok {
			t.Fatalf("LoadRequestedModules err = %T (%v), want *ScriptError", err, err)
		}
		ctor, err := vm.Global().Get(t.Context(), "SyntaxError")
		if err != nil {
			t.Fatal(err)
		}
		isSyntax, err := se.Value.InstanceOf(t.Context(), ctor)
		if err != nil || !isSyntax {
			t.Errorf("error instanceof SyntaxError = (%v, %v), want (true, nil)", isSyntax, err)
		}
		if ce.unwrapCalls != 1 {
			t.Errorf("Unwrap calls = %d, want 1", ce.unwrapCalls)
		}
		if ce.errorCalls != 0 {
			t.Errorf("Error calls = %d, want 0", ce.errorCalls)
		}
	})

	t.Run("ScriptErrorPriorityOverSyntaxError", func(t *testing.T) {
		var vm ekuma.VM
		thrown := vm.ValueOf("priority")
		ce := &countingHostError{
			inner: &ekuma.ScriptError{
				Value: thrown,
			},
		}
		joined := errors.Join(
			&ekuma.SyntaxError{
				File:    "dep.js",
				Line:    1,
				Message: "ignored syntax",
			},
			ce,
		)
		vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
			return nil, joined
		})
		m, err := vm.ParseModule(t.Context(), "main.js", `import "dep";`)
		if err != nil {
			t.Fatal(err)
		}
		err = m.LoadRequestedModules(t.Context())
		se, ok := errors.AsType[*ekuma.ScriptError](err)
		if !ok {
			t.Fatalf("LoadRequestedModules err = %T (%v), want *ScriptError", err, err)
		}
		if !se.Value.Equal(thrown) {
			t.Errorf("thrown = %v, want %v", se.Value, thrown)
		}
		if ce.unwrapCalls != 1 {
			t.Errorf("Unwrap calls = %d, want 1", ce.unwrapCalls)
		}
		if ce.errorCalls != 0 {
			t.Errorf("Error calls = %d, want 0", ce.errorCalls)
		}
	})
}

func TestConcurrentMultiVMExitReclaim(t *testing.T) {
	const workers = 4
	const rounds = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var vm ekuma.VM
			ctx := t.Context()
			for round := range rounds {
				src := fmt.Sprintf(`
					Symbol.for("k_%d_%d");
					eval("1 + %d");
					/foo(\d+)/.exec("foo%d")[1];
				`, id, round, round, round)
				v, err := runScript(ctx, &vm, "reclaim.js", src)
				if err != nil {
					errs <- err
					return
				}
				if got := v.String(); got != fmt.Sprintf("%d", round) {
					errs <- fmt.Errorf("worker %d round %d got %q, want %d", id, round, got, round)
					return
				}
				if round%5 == 0 {
					runtime.GC()
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestShadowRealmHostAPIIsolation(t *testing.T) {
	newShadowFixture := func(t *testing.T) (vm *ekuma.VM, shadowRealm *ekuma.Realm, outerObj, shadowObj, shadowFn, shadowCtor ekuma.Value) {
		t.Helper()
		vm = &ekuma.VM{}
		ctx := t.Context()
		outerObj = vm.ValueOf(map[string]any{
			"secret": 1,
		})
		vm.SetModuleLoader(func(ctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
			shadowRealm = req.Realm
			return req.Realm.ParseModule(ctx, req.Specifier, `export const ok = 1;`)
		})
		if _, err := runScript(ctx, vm, "seed", `
			const sr = new ShadowRealm();
			sr.importValue("seed", "ok");
		`); err != nil {
			t.Fatal(err)
		}
		if shadowRealm == nil {
			t.Fatal("ShadowRealm was not captured")
		}
		shadowObj = shadowRealm.ValueOf(map[string]any{
			"k": 1,
		})
		var err error
		shadowFn, err = runScriptInRealm(ctx, shadowRealm, "fn", `(function(x) { return x; })`)
		if err != nil {
			t.Fatal(err)
		}
		shadowCtor, err = runScriptInRealm(ctx, shadowRealm, "ctor", `(class C {})`)
		if err != nil {
			t.Fatal(err)
		}
		return vm, shadowRealm, outerObj, shadowObj, shadowFn, shadowCtor
	}

	t.Run("IdleVMPanicsLeaveVMUsable", func(t *testing.T) {
		ctx := t.Context()
		cases := []struct {
			name string
			call func(vm *ekuma.VM, sr *ekuma.Realm, outerObj, shadowObj, shadowFn, shadowCtor ekuma.Value)
		}{
			{
				name: "ShadowRealm.ValueOf direct",
				call: func(_ *ekuma.VM, sr *ekuma.Realm, outerObj, _, _, _ ekuma.Value) {
					sr.ValueOf(outerObj)
				},
			},
			{
				name: "ShadowRealm.ValueOf nested map",
				call: func(_ *ekuma.VM, sr *ekuma.Realm, outerObj, _, _, _ ekuma.Value) {
					sr.ValueOf(map[string]any{
						"leak": outerObj,
					})
				},
			},
			{
				name: "ShadowRealm.ValueOf nested slice",
				call: func(_ *ekuma.VM, sr *ekuma.Realm, outerObj, _, _, _ ekuma.Value) {
					sr.ValueOf([]any{outerObj})
				},
			},
			{
				name: "VM.ValueOf shadow object",
				call: func(vm *ekuma.VM, _ *ekuma.Realm, _, shadowObj, _, _ ekuma.Value) {
					vm.ValueOf(shadowObj)
				},
			},
			{
				name: "ShadowRealm.NewSyntheticModule",
				call: func(_ *ekuma.VM, sr *ekuma.Realm, outerObj, _, _, _ ekuma.Value) {
					sr.NewSyntheticModule("syn", map[string]ekuma.Value{
						"leak": outerObj,
					})
				},
			},
			{
				name: "ShadowRealm.NewDefaultExportSyntheticModule",
				call: func(_ *ekuma.VM, sr *ekuma.Realm, outerObj, _, _, _ ekuma.Value) {
					sr.NewDefaultExportSyntheticModule("syn", outerObj)
				},
			},
			{
				name: "VM.NewDefaultExportSyntheticModule shadow object",
				call: func(vm *ekuma.VM, _ *ekuma.Realm, _, shadowObj, _, _ ekuma.Value) {
					vm.NewDefaultExportSyntheticModule("syn", shadowObj)
				},
			},
			{
				name: "Value.Set direct",
				call: func(_ *ekuma.VM, _ *ekuma.Realm, outerObj, shadowObj, _, _ ekuma.Value) {
					_ = shadowObj.Set(ctx, "leak", outerObj)
				},
			},
			{
				name: "Value.Set nested",
				call: func(_ *ekuma.VM, _ *ekuma.Realm, outerObj, shadowObj, _, _ ekuma.Value) {
					_ = shadowObj.Set(ctx, "leak", map[string]any{
						"x": outerObj,
					})
				},
			},
			{
				name: "Value.GetWithValueKey",
				call: func(_ *ekuma.VM, _ *ekuma.Realm, outerObj, shadowObj, _, _ ekuma.Value) {
					_, _ = shadowObj.GetWithValueKey(ctx, outerObj)
				},
			},
			{
				name: "Value.Invoke direct",
				call: func(_ *ekuma.VM, _ *ekuma.Realm, outerObj, _, shadowFn, _ ekuma.Value) {
					_, _ = shadowFn.Invoke(ctx, outerObj)
				},
			},
			{
				name: "Value.Invoke nested",
				call: func(_ *ekuma.VM, _ *ekuma.Realm, outerObj, _, shadowFn, _ ekuma.Value) {
					_, _ = shadowFn.Invoke(ctx, []any{outerObj})
				},
			},
			{
				name: "Value.InvokeWithThis",
				call: func(_ *ekuma.VM, _ *ekuma.Realm, outerObj, _, shadowFn, _ ekuma.Value) {
					_, _ = shadowFn.InvokeWithThis(ctx, outerObj)
				},
			},
			{
				name: "Value.InstanceOf",
				call: func(_ *ekuma.VM, _ *ekuma.Realm, outerObj, _, _, shadowCtor ekuma.Value) {
					_, _ = outerObj.InstanceOf(ctx, shadowCtor)
				},
			},
			{
				name: "Value.InstanceOf shadow receiver",
				call: func(vm *ekuma.VM, _ *ekuma.Realm, _, shadowObj, _, _ ekuma.Value) {
					outerCtor, err := vm.Global().Get(ctx, "Object")
					if err != nil {
						t.Fatal(err)
					}
					_, _ = shadowObj.InstanceOf(ctx, outerCtor)
				},
			},
			{
				name: "PromiseResolver.Resolve direct",
				call: func(_ *ekuma.VM, sr *ekuma.Realm, outerObj, _, _, _ ekuma.Value) {
					_, r := sr.NewPromise()
					_ = r.Resolve(ctx, outerObj)
				},
			},
			{
				name: "PromiseResolver.Resolve nested",
				call: func(_ *ekuma.VM, sr *ekuma.Realm, outerObj, _, _, _ ekuma.Value) {
					_, r := sr.NewPromise()
					_ = r.Resolve(ctx, map[string]any{
						"leak": outerObj,
					})
				},
			},
			{
				name: "PromiseResolver.Reject direct ScriptError",
				call: func(_ *ekuma.VM, sr *ekuma.Realm, outerObj, _, _, _ ekuma.Value) {
					_, r := sr.NewPromise()
					_ = r.Reject(ctx, &ekuma.ScriptError{
						Value: outerObj,
					})
				},
			},
			{
				name: "PromiseResolver.Reject wrapped ScriptError",
				call: func(_ *ekuma.VM, sr *ekuma.Realm, outerObj, _, _, _ ekuma.Value) {
					_, r := sr.NewPromise()
					_ = r.Reject(ctx, fmt.Errorf("wrap: %w", &ekuma.ScriptError{
						Value: outerObj,
					}))
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				vm, sr, outerObj, shadowObj, shadowFn, shadowCtor := newShadowFixture(t)
				p := recoverHostPanic(func() {
					tc.call(vm, sr, outerObj, shadowObj, shadowFn, shadowCtor)
				})
				if p == nil {
					t.Errorf("%s: expected panic on cross-ShadowRealm object", tc.name)
					return
				}
				v, err := runScript(ctx, vm, "usable", `1 + 2`)
				if err != nil {
					t.Errorf("%s: VM became unusable after pre-execution panic: %v", tc.name, err)
					return
				}
				if v.Int() != 3 {
					t.Errorf("%s: got %d, want 3", tc.name, v.Int())
				}
			})
		}
	})

	t.Run("SetImportMetaFuncAndRealmFuncOf", func(t *testing.T) {
		ctx := t.Context()
		cases := []struct {
			name string
			fn   func(outerObj ekuma.Value) ekuma.Func
		}{
			{
				name: "return direct",
				fn: func(outerObj ekuma.Value) ekuma.Func {
					return func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
						return outerObj, nil
					}
				},
			},
			{
				name: "return nested",
				fn: func(outerObj ekuma.Value) ekuma.Func {
					return func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
						return map[string]any{
							"leak": []any{outerObj},
						}, nil
					}
				},
			},
			{
				name: "throw direct ScriptError",
				fn: func(outerObj ekuma.Value) ekuma.Func {
					return func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
						return nil, &ekuma.ScriptError{
							Value: outerObj,
						}
					}
				},
			},
			{
				name: "throw wrapped ScriptError",
				fn: func(outerObj ekuma.Value) ekuma.Func {
					return func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
						return nil, fmt.Errorf("wrap: %w", &ekuma.ScriptError{
							Value: outerObj,
						})
					}
				},
			},
		}

		for _, tc := range cases {
			t.Run("SetImportMeta/"+tc.name, func(t *testing.T) {
				var vm ekuma.VM
				outerObj := vm.ValueOf(map[string]any{
					"secret": 1,
				})
				vm.SetModuleLoader(func(ctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
					return req.Realm.ParseModule(ctx, req.Specifier, `export const v = import.meta.leak();`)
				})
				vm.SetImportMeta(func(_ context.Context, _ *ekuma.Module) map[string]any {
					return map[string]any{
						"leak": tc.fn(outerObj),
					}
				})
				p := recoverHostPanic(func() {
					_, _ = runScript(ctx, &vm, "main", `new ShadowRealm().importValue("mod", "v");`)
				})
				if p == nil {
					t.Errorf("SetImportMeta/%s: expected panic", tc.name)
				}
				checkUnusable(t, func() { vm.Global() })
			})

			t.Run("RealmFuncOf/"+tc.name, func(t *testing.T) {
				vm, sr, outerObj, _, _, _ := newShadowFixture(t)
				fn := sr.FuncOf("leak", tc.fn(outerObj))
				p := recoverHostPanic(func() {
					_, _ = fn.Invoke(ctx)
				})
				if p == nil {
					t.Errorf("RealmFuncOf/%s: expected panic", tc.name)
				}
				checkUnusable(t, func() { vm.Global() })
			})
		}
	})

	t.Run("AllowedSameRealmPrimitivesAndDetach", func(t *testing.T) {
		vm, sr, _, shadowObj, _, _ := newShadowFixture(t)
		outerPrim := vm.ValueOf("ok")
		if got := sr.ValueOf(outerPrim); got.String() != "ok" {
			t.Errorf("sr.ValueOf(primitive) = %q, want %q", got.String(), "ok")
		}
		if got := sr.ValueOf(shadowObj); !got.Equal(shadowObj) {
			t.Error("sr.ValueOf(sameShadowObj) did not preserve object identity")
		}
		ab := sr.NewArrayBuffer([]byte{1, 2, 3})
		vm.DetachArrayBuffer(ab)
	})
}

func TestParseNamePollingAndSyntaxErrorClipping(t *testing.T) {
	hugeName := strings.Repeat("a", 3<<20)

	t.Run("PollingCancellation", func(t *testing.T) {
		parseCases := []struct {
			name string
			run  func(ctx context.Context) error
		}{
			{
				name: "ParseScript",
				run: func(ctx context.Context) error {
					var vm ekuma.VM
					_, err := vm.ParseScript(ctx, hugeName, `1`)
					return err
				},
			},
			{
				name: "ParseUnboundScript",
				run: func(ctx context.Context) error {
					_, err := ekuma.ParseUnboundScript(ctx, hugeName, `1`)
					return err
				},
			},
			{
				name: "ParseModule",
				run: func(ctx context.Context) error {
					var vm ekuma.VM
					_, err := vm.ParseModule(ctx, hugeName, `export const x = 1;`)
					return err
				},
			},
			{
				name: "ParseUnboundModule",
				run: func(ctx context.Context) error {
					_, err := ekuma.ParseUnboundModule(ctx, hugeName, `export const x = 1;`)
					return err
				},
			},
		}
		for _, tc := range parseCases {
			t.Run(tc.name, func(t *testing.T) {
				var gotErr error
				polls, _ := ekuma.MeasureParsePoll(1, func(ctx context.Context) {
					gotErr = tc.run(ctx)
				})
				if polls == 0 {
					t.Errorf("%s: expected polls while cloning huge name", tc.name)
				}
				if !errors.Is(gotErr, ekuma.ErrPollBudgetExceeded) {
					t.Errorf("%s: err = %v, want %v", tc.name, gotErr, ekuma.ErrPollBudgetExceeded)
				}
			})
		}

		t.Run("ParseJSONModule", func(t *testing.T) {
			var vm ekuma.VM
			var gotErr error
			polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, gotErr = vm.ParseJSONModule(t.Context(), hugeName, `{}`)
			})
			if polls == 0 {
				t.Error("ParseJSONModule: expected polls while cloning huge name")
			}
			if !errors.Is(gotErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("ParseJSONModule: err = %v, want %v", gotErr, ekuma.ErrPollBudgetExceeded)
			}
		})
	})

	t.Run("SyntaxErrorClipping", func(t *testing.T) {
		ctx := t.Context()
		var vm ekuma.VM
		for _, tc := range []struct {
			name string
			fn   func(file string) error
		}{
			{
				name: "ParseScript",
				fn: func(file string) error {
					_, err := vm.ParseScript(ctx, file, `var =`)
					return err
				},
			},
			{
				name: "ParseUnboundScript",
				fn: func(file string) error {
					_, err := ekuma.ParseUnboundScript(ctx, file, `var =`)
					return err
				},
			},
			{
				name: "ParseModule",
				fn: func(file string) error {
					_, err := vm.ParseModule(ctx, file, `export =`)
					return err
				},
			},
			{
				name: "ParseUnboundModule",
				fn: func(file string) error {
					_, err := ekuma.ParseUnboundModule(ctx, file, `export =`)
					return err
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := tc.fn(hugeName)
				se, ok := errors.AsType[*ekuma.SyntaxError](err)
				if !ok {
					t.Fatalf("%s: err = %T (%v), want *SyntaxError", tc.name, err, err)
				}
				if len(se.Error()) >= 2048 {
					t.Errorf("%s: SyntaxError.Error() length = %d, want clipped (< 2048)", tc.name, len(se.Error()))
				}
				shortErr := tc.fn("dir/main.js")
				shortSE, ok := errors.AsType[*ekuma.SyntaxError](shortErr)
				if !ok {
					t.Fatalf("%s short: err = %T (%v), want *SyntaxError", tc.name, shortErr, shortErr)
				}
				if shortSE.File != "dir/main.js" {
					t.Errorf("%s short: File = %q, want %q", tc.name, shortSE.File, "dir/main.js")
				}
			})
		}

		t.Run("ModuleLoaderSyntaxError", func(t *testing.T) {
			var loaderVM ekuma.VM
			loaderVM.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
				return nil, &ekuma.SyntaxError{
					File:    hugeName,
					Line:    1,
					Column:  1,
					Message: "bad",
				}
			})
			v, err := runScript(ctx, &loaderVM, "main", `
				var msgLen = -1;
				import("bad").catch(e => { msgLen = e.message.length; });
			`)
			if err != nil {
				t.Fatal(err)
			}
			_ = v
			got, err := runScript(ctx, &loaderVM, "check", `msgLen`)
			if err != nil {
				t.Fatal(err)
			}
			if got.Int() <= 0 || got.Int() >= 2048 {
				t.Errorf("module SyntaxError message length = %d, want in (0, 2048)", got.Int())
			}
		})
	})
}

func TestMapPropertiesModeLargeKeyComparisonPolling(t *testing.T) {
	prefix := strings.Repeat("k", 512<<10)
	largeMap := map[string]any{
		prefix + "d": 4,
		prefix + "b": 2,
		prefix + "c": 3,
		prefix + "a": 1,
	}

	t.Run("CancelsDuringKeySort", func(t *testing.T) {
		var vm ekuma.VM
		obj := vm.ValueOf(map[string]any{})
		var gotErr error
		polls, _ := ekuma.MeasureVMPoll(&vm, 2, func() {
			gotErr = obj.Set(t.Context(), "m", largeMap)
		})
		if polls == 0 {
			t.Error("expected polls during large-key map sorting")
		}
		if !errors.Is(gotErr, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("Set err = %v, want %v", gotErr, ekuma.ErrPollBudgetExceeded)
		}
	})

	t.Run("PreservesSortedKeyOrder", func(t *testing.T) {
		var vm ekuma.VM
		obj := vm.ValueOf(map[string]any{})
		var setErr error
		polls, _ := ekuma.MeasureVMPoll(&vm, 0, func() {
			setErr = obj.Set(t.Context(), "m", largeMap)
		})
		if setErr != nil {
			t.Fatal(setErr)
		}
		if polls < 8 {
			t.Errorf("polls = %d, want >= 8 for multi-chunk large-key comparison", polls)
		}
		if err := vm.Global().Set(t.Context(), "obj", obj); err != nil {
			t.Fatal(err)
		}
		got, err := runScript(t.Context(), &vm, "check", `Object.keys(obj.m).map(k => k[k.length - 1]).join("")`)
		if err != nil {
			t.Fatal(err)
		}
		if got.String() != "abcd" {
			t.Errorf("sorted key suffixes = %q, want %q", got.String(), "abcd")
		}
	})
}

func TestPromiseRejectNestedFailureDoesNotPoisonBeforeUnwind(t *testing.T) {
	t.Run("Interrupt", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var vm ekuma.VM
			sentinel := errors.New("nested reject interrupt")
			var innerCancel context.CancelCauseFunc
			cancelInner := vm.FuncOf("cancelInner", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				innerCancel(sentinel)
				synctest.Wait()
				return nil, nil
			})
			if err := vm.Global().Set(t.Context(), "cancelInner", cancelInner); err != nil {
				t.Fatal(err)
			}
			innerScript, err := vm.ParseScript(t.Context(), "inner.js", `cancelInner(); 1`)
			if err != nil {
				t.Fatal(err)
			}
			p, r := vm.NewPromise()
			var firstErr, secondErr error
			var secondPanic any
			reason := callbackError(func() {
				var innerCtx context.Context
				innerCtx, innerCancel = context.WithCancelCause(context.Background())
				defer innerCancel(nil)
				_, firstErr = innerScript.Evaluate(innerCtx)
				// While the outer PromiseResolver.Reject is still active (pollDepth > 1),
				// another nested VM call must return the stop cause rather than panicking
				// "ekuma: VM is unusable".
				secondPanic = recoverHostPanic(func() {
					_, secondErr = vm.Global().Get(context.Background(), "x")
				})
			})
			outerErr := r.Reject(t.Context(), reason)
			if !errors.Is(firstErr, sentinel) {
				t.Errorf("first nested err = %v, want %v", firstErr, sentinel)
			}
			if secondPanic != nil {
				t.Errorf("second nested call panicked: %v", secondPanic)
			}
			if !errors.Is(secondErr, sentinel) {
				t.Errorf("second nested err = %v, want %v", secondErr, sentinel)
			}
			if !errors.Is(outerErr, sentinel) {
				t.Errorf("outer Reject err = %v, want %v", outerErr, sentinel)
			}
			if st, _ := p.PromiseState(); st != ekuma.PromisePending {
				t.Errorf("promise state = %v, want pending", st)
			}
			checkUnusable(t, func() { vm.Global() })
		})
	})

	t.Run("InternalError", func(t *testing.T) {
		var vm ekuma.VM
		sentinel := errors.New("nested internal failure")
		failFn := ekuma.InternalFailureFunc(&vm, sentinel)
		p, r := vm.NewPromise()
		var firstErr, secondErr error
		var secondPanic any
		reason := callbackError(func() {
			_, firstErr = failFn.Invoke(context.Background())
			secondPanic = recoverHostPanic(func() {
				_, secondErr = vm.Global().Get(context.Background(), "x")
			})
		})
		outerErr := r.Reject(t.Context(), reason)
		if _, ok := errors.AsType[*ekuma.InternalError](firstErr); !ok || !errors.Is(firstErr, sentinel) {
			t.Errorf("first nested err = %v, want *InternalError wrapping %v", firstErr, sentinel)
		}
		if secondPanic != nil {
			t.Errorf("second nested call panicked: %v", secondPanic)
		}
		if _, ok := errors.AsType[*ekuma.InternalError](secondErr); !ok || !errors.Is(secondErr, sentinel) {
			t.Errorf("second nested err = %v, want *InternalError wrapping %v", secondErr, sentinel)
		}
		if _, ok := errors.AsType[*ekuma.InternalError](outerErr); !ok || !errors.Is(outerErr, sentinel) {
			t.Errorf("outer Reject err = %v, want *InternalError wrapping %v", outerErr, sentinel)
		}
		if st, _ := p.PromiseState(); st != ekuma.PromisePending {
			t.Errorf("promise state = %v, want pending", st)
		}
		checkUnusable(t, func() { vm.Global() })
	})
}

func TestPromiseRejectIdlePollingOnErrorConstruction(t *testing.T) {
	invalidUTF8 := errors.New(strings.Repeat("\xff", 4*poll.Interval))

	t.Run("PollsDuringUTF8Repair", func(t *testing.T) {
		var vm ekuma.VM
		vm.SetUnhandledRejection(func(context.Context, ekuma.Value, ekuma.Value) {})
		_, r := vm.NewPromise()
		var rejErr error
		polls, _ := ekuma.MeasureVMPoll(&vm, 0, func() {
			rejErr = r.Reject(t.Context(), invalidUTF8)
		})
		if rejErr != nil {
			t.Fatalf("Reject: %v", rejErr)
		}
		if polls < 4 {
			t.Errorf("polls = %d, want >= 4 during idle PromiseResolver.Reject UTF-8 repair", polls)
		}
	})

	t.Run("CancelsDuringUTF8Repair", func(t *testing.T) {
		var vm ekuma.VM
		p, r := vm.NewPromise()
		var rejErr error
		polls, maxGap := ekuma.MeasureVMPoll(&vm, 3, func() {
			rejErr = r.Reject(t.Context(), invalidUTF8)
		})
		if !errors.Is(rejErr, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("Reject err = %v, want %v", rejErr, ekuma.ErrPollBudgetExceeded)
		}
		if polls < 1 {
			t.Errorf("polls = %d, want >= 1", polls)
		}
		checkAllocGap(t, maxGap, 4<<20)
		if st, _ := p.PromiseState(); st != ekuma.PromisePending {
			t.Errorf("promise state = %v, want pending", st)
		}
		checkUnusable(t, func() { vm.Global() })
	})
}

func TestHostErrorJoinAllocAccounting(t *testing.T) {
	t.Run("PendingStackGrowthPolls", func(t *testing.T) {
		var vm ekuma.VM
		var leafCalled bool
		var err error = callbackError(func() {
			leafCalled = true
		})
		depth := poll.AllocLimit[[]error]() + 64
		sibling := errors.New("s")
		for range depth {
			err = errors.Join(err, sibling)
		}
		fn := vm.FuncOf("failDeepJoin", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			return nil, err
		})
		var evalErr error
		polls, _ := ekuma.MeasureVMPoll(&vm, 1, func() {
			_, evalErr = fn.Invoke(t.Context())
		})
		if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("Invoke err = %v, want %v", evalErr, ekuma.ErrPollBudgetExceeded)
		}
		if polls != 1 {
			t.Errorf("polls = %d, want 1", polls)
		}
		if leafCalled {
			t.Error("leaf error was reached without polling on pending slice growth")
		}
	})

	t.Run("JoinedBuilderGrowthPolls", func(t *testing.T) {
		var vm ekuma.VM
		chunk := errors.New(strings.Repeat("x", 16<<10))
		parts := make([]error, 64)
		for i := range parts {
			parts[i] = chunk
		}
		joined := errors.Join(parts...)
		fn := vm.FuncOf("failWideJoin", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			return nil, joined
		})
		var evalErr error
		polls, maxGap := ekuma.MeasureVMPoll(&vm, 2, func() {
			_, evalErr = fn.Invoke(t.Context())
		})
		if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
			t.Errorf("Invoke err = %v, want %v", evalErr, ekuma.ErrPollBudgetExceeded)
		}
		if polls < 1 {
			t.Errorf("polls = %d, want >= 1", polls)
		}
		checkAllocGap(t, maxGap, 4<<20)
	})
}

func TestModuleLoaderSyntaxErrorMessagePolling(t *testing.T) {
	var vm ekuma.VM
	hugeMsg := strings.Repeat("m", 1<<20)
	vm.SetModuleLoader(func(context.Context, ekuma.ModuleRequest) (*ekuma.Module, error) {
		return nil, &ekuma.SyntaxError{
			File:    "dep.js",
			Line:    1,
			Column:  1,
			Message: hugeMsg,
		}
	})
	m, err := vm.ParseModule(t.Context(), "main.js", `import "dep";`)
	if err != nil {
		t.Fatal(err)
	}
	var loadErr error
	polls, maxGap := ekuma.MeasureVMPoll(&vm, 2, func() {
		loadErr = m.LoadRequestedModules(t.Context())
	})
	if !errors.Is(loadErr, ekuma.ErrPollBudgetExceeded) {
		t.Errorf("LoadRequestedModules err = %v, want %v", loadErr, ekuma.ErrPollBudgetExceeded)
	}
	if polls < 1 {
		t.Errorf("polls = %d, want >= 1", polls)
	}
	checkAllocGap(t, maxGap, 4<<20)
	checkUnusable(t, func() { vm.Global() })
}
