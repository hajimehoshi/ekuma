// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma"
)

func evalScript(ctx context.Context, vm *ekuma.VM, src string) (ekuma.Value, error) {
	s, err := vm.ParseScript(ctx, "test.js", src)
	if err != nil {
		return ekuma.Undefined(), err
	}
	return s.Evaluate(ctx)
}

func TestScriptErrorValueMutation(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM

	sentinelA := errors.New("sentinel A")
	sentinelB := errors.New("sentinel B")

	if err := vm.Global().Set(ctx, "throwA", vm.FuncOf("throwA", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
		return nil, sentinelA
	})); err != nil {
		t.Fatal(err)
	}
	if err := vm.Global().Set(ctx, "throwB", vm.FuncOf("throwB", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
		return nil, sentinelB
	})); err != nil {
		t.Fatal(err)
	}

	_, errA := evalScript(ctx, &vm, "throwA()")
	seA, ok := errors.AsType[*ekuma.ScriptError](errA)
	if !ok {
		t.Fatalf("Eval(throwA) err = %T, want *ScriptError", errA)
	}
	_, errB := evalScript(ctx, &vm, "throwB()")
	seB, ok := errors.AsType[*ekuma.ScriptError](errB)
	if !ok {
		t.Fatalf("Eval(throwB) err = %T, want *ScriptError", errB)
	}

	// Concurrent reads on an unmutated ScriptError must stay race-free.
	origMsg := seA.Error()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 100 {
				if got := seA.Error(); got != origMsg {
					t.Errorf("concurrent Error() = %q, want %q", got, origMsg)
				}
				if !errors.Is(seA, sentinelA) {
					t.Errorf("concurrent Unwrap() lost sentinelA")
				}
			}
		})
	}
	wg.Wait()

	// Mutating seA.Value to another thrown error updates Error() and Unwrap().
	seA.Value = seB.Value
	if !errors.Is(seA, sentinelB) {
		t.Errorf("after Value reassignment: errors.Is(seA, sentinelB) = false, want true")
	}
	if errors.Is(seA, sentinelA) {
		t.Errorf("after Value reassignment: errors.Is(seA, sentinelA) = true, want false")
	}
	wantB := (&ekuma.ScriptError{
		Value: seB.Value,
	}).Error()
	if got := seA.Error(); got != wantB {
		t.Errorf("after Value reassignment: Error() = %q, want %q", got, wantB)
	}

	// Mutating seA.Value to zero Value clears Unwrap() and updates Error().
	seA.Value = ekuma.Value{}
	if seA.Unwrap() != nil {
		t.Errorf("after zeroing Value: Unwrap() = %v, want nil", seA.Unwrap())
	}
	wantZero := (&ekuma.ScriptError{}).Error()
	if got := seA.Error(); got != wantZero {
		t.Errorf("after zeroing Value: Error() = %q, want %q", got, wantZero)
	}
}

func TestExceptionDescriptionLargeFunction(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM

	// Large function body whose source exceeds 128 UTF-16 code units, including a
	// supplementary character near the end.
	src := "throw (function f() { /*" + strings.Repeat("a", 4096) + "😀*/ return 1; });"
	_, err := evalScript(ctx, &vm, src)
	se, ok := errors.AsType[*ekuma.ScriptError](err)
	if !ok {
		t.Fatalf("Eval err = %T, want *ScriptError", err)
	}
	msg := se.Error()
	if len(msg) > 256 {
		t.Errorf("ExceptionDescription length = %d, want clipped preview", len(msg))
	}
}

type cyclicFuncError struct {
	fn   func()
	next *error
}

func (e cyclicFuncError) Error() string { return "cyclicFuncError" }
func (e cyclicFuncError) Unwrap() error {
	if e.next == nil {
		return nil
	}
	return *e.next
}

type diamondValueError struct {
	fn       func()
	slice    []byte
	m        map[string]int
	f        float64
	children []error
}

func (e diamondValueError) Error() string   { return "diamondValueError" }
func (e diamondValueError) Unwrap() []error { return e.children }

type bigByteArrayError struct {
	data [16 << 20]byte
	next error
}

func (e bigByteArrayError) Error() string { return "bigByteArrayError" }
func (e bigByteArrayError) Unwrap() error { return e.next }

type infiniteGenError struct {
	depth int
}

func (e infiniteGenError) Error() string { return "infiniteGenError" }
func (e infiniteGenError) Unwrap() error {
	return infiniteGenError{
		depth: e.depth + 1,
	}
}

type closureStructMultiErr struct {
	unwrap func() []error
}

func (e closureStructMultiErr) Error() string   { return "closureStructMultiErr" }
func (e closureStructMultiErr) Unwrap() []error { return e.unwrap() }

type funcMultiErr func() []error

func (e funcMultiErr) Error() string   { return "funcMultiErr" }
func (e funcMultiErr) Unwrap() []error { return e() }

type largeClosureStructMultiErr struct {
	pad    [8192]byte
	unwrap func() []error
}

func (e largeClosureStructMultiErr) Error() string   { return "largeClosureStructMultiErr" }
func (e largeClosureStructMultiErr) Unwrap() []error { return e.unwrap() }

func TestBoundaryErrorGraphTraversal(t *testing.T) {
	t.Run("CyclicFuncField", func(t *testing.T) {
		for _, withNil := range []bool{false, true} {
			var vm ekuma.VM
			var slot error
			var fn func()
			if !withNil {
				fn = func() {}
			}
			slot = cyclicFuncError{
				fn:   fn,
				next: &slot,
			}
			ctx := t.Context()
			if err := vm.Global().Set(ctx, "fail", vm.FuncOf("fail", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				return nil, slot
			})); err != nil {
				t.Fatal(err)
			}
			_, err := evalScript(ctx, &vm, "fail()")
			if _, ok := errors.AsType[*ekuma.ScriptError](err); !ok {
				t.Errorf("withNil=%v: Eval err = %T, want *ScriptError", withNil, err)
			}
		}
	})

	t.Run("DiamondDAGWithUncomparableAndNaN", func(t *testing.T) {
		var vm ekuma.VM
		leaf := errors.New("leaf")
		sharedSlice := []byte{1, 2, 3}
		sharedMap := map[string]int{"k": 1}
		sharedFn := func() {}
		cur := error(leaf)
		for range 40 {
			cur = diamondValueError{
				fn:       sharedFn,
				slice:    sharedSlice,
				m:        sharedMap,
				f:        math.NaN(),
				children: []error{cur, cur},
			}
		}
		ctx := t.Context()
		if err := vm.Global().Set(ctx, "fail", vm.FuncOf("fail", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			return nil, cur
		})); err != nil {
			t.Fatal(err)
		}
		_, err := evalScript(ctx, &vm, "fail()")
		if !errors.Is(err, leaf) {
			t.Errorf("errors.Is(err, leaf) = false, want true (err=%v)", err)
		}
	})

	t.Run("LargeByteArrayError", func(t *testing.T) {
		var vm ekuma.VM
		leaf := errors.New("leaf")
		root := bigByteArrayError{
			next: leaf,
		}
		ctx := t.Context()
		if err := vm.Global().Set(ctx, "fail", vm.FuncOf("fail", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			return nil, root
		})); err != nil {
			t.Fatal(err)
		}
		_, err := evalScript(ctx, &vm, "fail()")
		if !errors.Is(err, leaf) {
			t.Errorf("errors.Is(err, leaf) = false, want true (err=%v)", err)
		}
	})

	t.Run("InfiniteUnwrapGeneratorHostFunc", func(t *testing.T) {
		var vm ekuma.VM
		ctx := t.Context()
		if err := vm.Global().Set(ctx, "fail", vm.FuncOf("fail", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
			return nil, infiniteGenError{}
		})); err != nil {
			t.Fatal(err)
		}
		dctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		_, err := evalScript(dctx, &vm, "fail()")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Eval err = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("InfiniteUnwrapGeneratorModuleLoader", func(t *testing.T) {
		var vm ekuma.VM
		ctx := t.Context()
		vm.SetModuleLoader(func(_ context.Context, _ ekuma.ModuleRequest) (*ekuma.Module, error) {
			return nil, infiniteGenError{}
		})
		m, err := vm.ParseModule(ctx, "main.mjs", `import "./dep.mjs";`)
		if err != nil {
			t.Fatal(err)
		}
		dctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		_, err = m.Evaluate(dctx)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Evaluate err = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("SiblingClosures", func(t *testing.T) {
		wrappers := []struct {
			name string
			wrap func(children ...error) error
		}{
			{
				name: "ClosureStruct",
				wrap: func(children ...error) error {
					return closureStructMultiErr{
						unwrap: func() []error { return children },
					}
				},
			},
			{
				name: "FuncError",
				wrap: func(children ...error) error {
					return funcMultiErr(func() []error { return children })
				},
			},
			{
				name: "LargeClosureStruct",
				wrap: func(children ...error) error {
					return largeClosureStructMultiErr{
						unwrap: func() []error { return children },
					}
				},
			},
		}

		for _, tc := range wrappers {
			for _, scriptFirst := range []bool{true, false} {
				orderName := "PlainFirst"
				if scriptFirst {
					orderName = "ScriptFirst"
				}
				t.Run(tc.name+"/"+orderName, func(t *testing.T) {
					ctx := t.Context()
					plainErr := errors.New("plain")
					makeTree := func(target error) error {
						if scriptFirst {
							return tc.wrap(tc.wrap(target), tc.wrap(plainErr))
						}
						return tc.wrap(tc.wrap(plainErr), tc.wrap(target))
					}

					// Same-VM *ScriptError must be unwrapped and preserved.
					var vm ekuma.VM
					sentinel := errors.New("script sentinel")
					if err := vm.Global().Set(ctx, "throwSentinel", vm.FuncOf("throwSentinel", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
						return nil, sentinel
					})); err != nil {
						t.Fatal(err)
					}
					_, err := evalScript(ctx, &vm, "throwSentinel()")
					scriptErr, ok := errors.AsType[*ekuma.ScriptError](err)
					if !ok {
						t.Fatalf("throwSentinel err = %T, want *ScriptError", err)
					}
					if err := vm.Global().Set(ctx, "failSame", vm.FuncOf("failSame", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
						return nil, makeTree(scriptErr)
					})); err != nil {
						t.Fatal(err)
					}
					_, err = evalScript(ctx, &vm, "failSame()")
					gotSE, ok := errors.AsType[*ekuma.ScriptError](err)
					if !ok {
						t.Fatalf("failSame err = %T, want *ScriptError", err)
					}
					if !errors.Is(err, sentinel) {
						t.Errorf("failSame: errors.Is(err, sentinel) = false, want true")
					}
					if !gotSE.Value.Equal(scriptErr.Value) {
						t.Errorf("failSame: thrown ScriptError.Value did not preserve original value")
					}

					// Foreign-VM *ScriptError must panic and poison both the calling VM and the running foreign VM.
					var vm1, vm2 ekuma.VM
					_, err2 := evalScript(ctx, &vm2, `throw new Error("foreign")`)
					foreignSE, ok := errors.AsType[*ekuma.ScriptError](err2)
					if !ok {
						t.Fatalf("foreign throw err = %T, want *ScriptError", err2)
					}
					if err := vm1.Global().Set(ctx, "failForeign", vm1.FuncOf("failForeign", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
						return nil, makeTree(foreignSE)
					})); err != nil {
						t.Fatal(err)
					}
					var foreignPanicked bool
					if err := vm2.Global().Set(ctx, "triggerVM1", vm2.FuncOf("triggerVM1", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
						defer func() {
							if recover() != nil {
								foreignPanicked = true
							}
						}()
						_, _ = evalScript(ctx, &vm1, "failForeign()")
						return nil, nil
					})); err != nil {
						t.Fatal(err)
					}
					var vm2Panicked bool
					func() {
						defer func() {
							if recover() != nil {
								vm2Panicked = true
							}
						}()
						_, _ = evalScript(ctx, &vm2, "triggerVM1()")
					}()
					if !foreignPanicked {
						t.Errorf("failForeign did not panic on foreign *ScriptError")
					}
					if !vm2Panicked {
						t.Errorf("running foreign VM was not poisoned when its *ScriptError crossed into vm1")
					}
					for _, pair := range []struct {
						name string
						vm   *ekuma.VM
					}{
						{name: "vm1", vm: &vm1},
						{name: "vm2", vm: &vm2},
					} {
						var unusable bool
						func() {
							defer func() {
								if recover() != nil {
									unusable = true
								}
							}()
							_ = pair.vm.Global()
						}()
						if !unusable {
							t.Errorf("%s remained usable after foreign *ScriptError boundary violation", pair.name)
						}
					}
				})
			}
		}
	})
}

func TestBoundaryOverlappingSlices(t *testing.T) {
	ctx := t.Context()
	const n = 20000

	t.Run("SuffixChainValueOfAndCall", func(t *testing.T) {
		var vm ekuma.VM
		s := make([]any, n)
		for i := range n - 1 {
			s[i] = s[i+1:]
		}
		s[n-1] = 42

		// VM.ValueOf hits depth limit without O(N^2) blowup in visitAnyValues.
		var panicked bool
		func() {
			defer func() {
				if recover() != nil {
					panicked = true
				}
			}()
			_ = vm.ValueOf(s)
		}()
		if !panicked {
			t.Errorf("ValueOf(overlapping suffix chain) did not panic on depth limit")
		}

		fn, err := evalScript(ctx, &vm, "(function(x) { return x; })")
		if err != nil {
			t.Fatal(err)
		}
		panicked = false
		func() {
			defer func() {
				if recover() != nil {
					panicked = true
				}
			}()
			_, _ = fn.Invoke(ctx, s)
		}()
		if !panicked {
			t.Errorf("Call(overlapping suffix chain) did not panic on depth limit")
		}
	})

	t.Run("SuffixChainForeignTailDetected", func(t *testing.T) {
		var vm1, vm2 ekuma.VM
		foreign, err := evalScript(ctx, &vm2, "({})")
		if err != nil {
			t.Fatal(err)
		}
		s := make([]any, n)
		for i := range n - 1 {
			s[i] = s[i+1:]
		}
		s[n-1] = foreign

		var panicked bool
		func() {
			defer func() {
				if recover() != nil {
					panicked = true
				}
			}()
			_ = vm1.ValueOf(s)
		}()
		if !panicked {
			t.Errorf("ValueOf(suffix chain with foreign tail) did not panic")
		}
	})

	t.Run("WideCyclicContainers", func(t *testing.T) {
		var vm ekuma.VM
		m := map[string]any{}
		a := make([]any, 2000)
		for i := range a {
			a[i] = m
		}
		m["self"] = a

		var panicked bool
		func() {
			defer func() {
				if recover() != nil {
					panicked = true
				}
			}()
			_ = vm.ValueOf(a)
		}()
		if !panicked {
			t.Errorf("ValueOf(wide cyclic container) did not panic")
		}
	})
}

func TestPollingNewFunctionParams(t *testing.T) {
	ctx := t.Context()
	var vm ekuma.VM
	if _, err := evalScript(ctx, &vm, `
		var chunk = "a".repeat(1 << 17);
		var args = [];
		for (var i = 0; i < 32; i++) args.push(chunk);
		args.push("");
	`); err != nil {
		t.Fatal(err)
	}
	var runErr error
	polls, _ := ekuma.MeasureVMPoll(&vm, 0, func() {
		_, runErr = evalScript(ctx, &vm, `try { Function.apply(null, args); } catch (e) {}`)
	})
	if runErr != nil {
		t.Fatalf("Function.apply unexpected error: %v", runErr)
	}
	if polls < 10 {
		t.Errorf("CreateDynamicFunction polls = %d, want >= 10", polls)
	}
}

func TestPollingRegExpToStringSurrogateConcatAndASCIICase(t *testing.T) {
	ctx := t.Context()

	t.Run("RegExpToString", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := evalScript(ctx, &vm, `
			var fake = { source: "a".repeat(1 << 21), flags: "g" };
		`); err != nil {
			t.Fatal(err)
		}
		var runErr error
		polls, _ := ekuma.MeasureVMPoll(&vm, 0, func() {
			_, runErr = evalScript(ctx, &vm, `RegExp.prototype.toString.call(fake).length`)
		})
		if runErr != nil {
			t.Fatalf("RegExp.prototype.toString unexpected error: %v", runErr)
		}
		if polls < 10 {
			t.Errorf("RegExp.prototype.toString polls = %d, want >= 10", polls)
		}
	})

	t.Run("SurrogatePairConcat", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := evalScript(ctx, &vm, `
			var a = "a".repeat(1 << 21) + "\uD800";
			var b = "\uDC00" + "b".repeat(1 << 21);
		`); err != nil {
			t.Fatal(err)
		}
		var runErr error
		polls, _ := ekuma.MeasureVMPoll(&vm, 0, func() {
			_, runErr = evalScript(ctx, &vm, `(a + b).length`)
		})
		if runErr != nil {
			t.Fatalf("surrogate concat unexpected error: %v", runErr)
		}
		if polls < 10 {
			t.Errorf("surrogate concat polls = %d, want >= 10", polls)
		}
	})

	t.Run("MapASCIICaseLateChange", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := evalScript(ctx, &vm, `
			var sLower = "a".repeat(1 << 21) + "Z";
			var sUpper = "A".repeat(1 << 21) + "z";
		`); err != nil {
			t.Fatal(err)
		}
		for _, expr := range []string{"sLower.toLowerCase().length", "sUpper.toUpperCase().length"} {
			var runErr error
			polls, _ := ekuma.MeasureVMPoll(&vm, 0, func() {
				_, runErr = evalScript(ctx, &vm, expr)
			})
			if runErr != nil {
				t.Fatalf("%s unexpected error: %v", expr, runErr)
			}
			if polls < 10 {
				t.Errorf("%s polls = %d, want >= 10", expr, polls)
			}
		}
	})

	t.Run("RegExpSplitCustomFlags", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := evalScript(ctx, &vm, `
			var bigFlags = "a".repeat(1 << 21);
			var rx = {
				constructor: {
					[Symbol.species]: function(_r, f) {
						return { exec() { return null; }, flags: f };
					},
				},
				get flags() { return bigFlags; },
			};
		`); err != nil {
			t.Fatal(err)
		}
		var runErr error
		polls, _ := ekuma.MeasureVMPoll(&vm, 0, func() {
			_, runErr = evalScript(ctx, &vm, `RegExp.prototype[Symbol.split].call(rx, "hello")`)
		})
		if runErr != nil {
			t.Fatalf("RegExp[Symbol.split] custom flags unexpected error: %v", runErr)
		}
		if polls < 10 {
			t.Errorf("RegExp[Symbol.split] custom flags polls = %d, want >= 10", polls)
		}
	})
}
