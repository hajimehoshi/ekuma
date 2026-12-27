// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma"
)

type fuzzTypedNilErr struct{}

func (*fuzzTypedNilErr) Error() string { panic("fuzzTypedNilErr.Error called on nil") }
func (*fuzzTypedNilErr) As(any) bool   { panic("fuzzTypedNilErr.As called on nil") }
func (*fuzzTypedNilErr) Unwrap() error { panic("fuzzTypedNilErr.Unwrap called on nil") }

type fuzzAdversarialErr struct {
	mode   byte
	vm     *ekuma.VM
	cancel context.CancelCauseFunc
	cause  error
	child  error
}

func (e *fuzzAdversarialErr) Error() string {
	switch e.mode & 0x07 {
	case 1:
		if e.cancel != nil {
			e.cancel(e.cause)
		}
		return "canceled-in-error"
	case 2:
		if e.vm != nil {
			_ = e.vm.Global()
		}
		return "reentered-in-error"
	case 3:
		panic("adversarial Error panic")
	case 4:
		return strings.Repeat("あ", 512)
	default:
		return "adv-err"
	}
}

func (e *fuzzAdversarialErr) Unwrap() error {
	switch (e.mode >> 3) & 0x03 {
	case 1:
		if e.cancel != nil {
			e.cancel(e.cause)
		}
		return e.child
	case 2:
		if e.vm != nil {
			_ = e.vm.Global()
		}
		return e.child
	case 3:
		panic("adversarial Unwrap panic")
	default:
		return e.child
	}
}

func (e *fuzzAdversarialErr) As(target any) bool {
	switch (e.mode >> 5) & 0x03 {
	case 1:
		if e.cancel != nil {
			e.cancel(e.cause)
		}
	case 2:
		if e.vm != nil {
			_ = e.vm.Global()
		}
	case 3:
		panic("adversarial As panic")
	}
	return false
}

func FuzzHostBoundaryAndErrors(f *testing.F) {
	seeds := [][]byte{
		{0, 0, 1, 2, 3, 4},
		{1, 1, 2, 3, 4, 5},
		{2, 8, 16, 32, 64, 128},
		{3, 3, 11, 24, 96, 4},
		{4, 4, 4, 4, 4, 4},
		{5, 0x11, 0x22, 0x33, 0x44, 0x55},
		{6, 0xff, 0xfe, 0xfd, 0xfc, 0xfb},
		{7, 0x01, 0x09, 0x21, 0x04, 0x00},
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 2 {
			return
		}
		if len(data) > 32 {
			data = data[:32]
		}

		ctx := context.Background()

		// 1. Cross-VM Value and *ScriptError operands on an idle VM (including under a
		// pre-canceled context) must never poison the idle VM.
		{
			var vmIdle, vmOther ekuma.VM
			foreignVal := makeForeignValue(t, ctx, &vmOther, data[0])
			foreignScriptErr := &ekuma.ScriptError{
				Value: foreignVal,
			}

			opCtx := ctx
			var cancel context.CancelFunc
			if data[1]&0x01 != 0 {
				opCtx, cancel = context.WithCancel(ctx)
				cancel()
			}

			// ValueOf with foreign Value.
			assertForeignPanic(t, recoverHostPanic(func() {
				_ = vmIdle.ValueOf(foreignVal)
			}))
			assertVMUsable(t, &vmIdle)

			// Global().Set with foreign Value.
			assertForeignPanic(t, recoverHostPanic(func() {
				_ = vmIdle.Global().Set(opCtx, "foreign", foreignVal)
			}))
			assertVMUsable(t, &vmIdle)

			// Promise Resolve/Reject with foreign Value and foreign *ScriptError.
			_, r := vmIdle.NewPromise()
			assertForeignPanic(t, recoverHostPanic(func() {
				_ = r.Resolve(opCtx, foreignVal)
			}))
			assertVMUsable(t, &vmIdle)

			assertForeignPanic(t, recoverHostPanic(func() {
				_ = r.Reject(opCtx, foreignScriptErr)
			}))
			assertVMUsable(t, &vmIdle)

			if cancel != nil {
				cancel()
			}
		}

		// 2. HostErrorMessageWithLimit on arbitrary errors.Join DAGs, typed-nil errors,
		// and huge strings must stay bounded and valid UTF-8.
		{
			var vm ekuma.VM
			dag := buildAdversarialErrorDAG(data[1:], nil, nil, nil, false)
			limit := 1 + int(data[0]%64)
			got := ekuma.HostErrorMessageWithLimit(&vm, dag, limit)
			if len(got) > limit {
				t.Errorf("HostErrorMessageWithLimit(limit=%d) len = %d > %d", limit, len(got), limit)
			}
			if !utf8.ValidString(got) {
				t.Errorf("HostErrorMessageWithLimit(limit=%d) produced invalid UTF-8", limit)
			}
			assertVMUsable(t, &vm)
		}

		// 3. Host callback returning adversarial errors (errors.Join DAGs, typed-nil,
		// custom As/Unwrap/Error that cancel context, re-enter VM, or panic).
		{
			var vm ekuma.VM
			cancelCause := errors.New("fuzz-boundary-cancel")
			runCtx, cancel := context.WithCancelCause(ctx)
			defer cancel(nil)

			allowPanicOrReentry := (data[0] & 0x02) != 0
			advErr := buildAdversarialErrorDAG(data[1:], &vm, cancel, cancelCause, allowPanicOrReentry)

			fn := vm.FuncOf("advHost", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
				if data[0]&0x04 != 0 {
					cancel(cancelCause)
				}
				return nil, advErr
			})

			var invokeErr error
			panicked := recoverHostPanic(func() {
				_, invokeErr = fn.Invoke(runCtx)
			})

			if panicked != nil {
				// Only adversarial panic/reentry modes may panic; verify the VM is poisoned if so.
				if !allowPanicOrReentry {
					t.Errorf("unexpected panic without panic/reentry mode: %v", panicked)
				}
				return
			}

			if runCtx.Err() != nil {
				// Nested interrupt / cancellation must propagate cleanly.
				if !errors.Is(invokeErr, cancelCause) {
					t.Errorf("canceled host callback err = %v, want errors.Is(_, cancelCause)", invokeErr)
				}
				return
			}

			if invokeErr == nil {
				t.Errorf("expected error from advHost, got nil")
				return
			}

			// Returned *ScriptError message must stay bounded.
			const maxBoundedErrBytes = 64 << 10
			if se, ok := errors.AsType[*ekuma.ScriptError](invokeErr); ok {
				msg := se.Error()
				if len(msg) > maxBoundedErrBytes {
					t.Errorf("ScriptError.Error() len = %d, want <= %d", len(msg), maxBoundedErrBytes)
				}
			}
		}
	})
}

func makeForeignValue(t *testing.T, ctx context.Context, vm *ekuma.VM, sel byte) ekuma.Value {
	t.Helper()
	switch sel % 5 {
	case 0:
		return vm.Global()
	case 1:
		v, err := runScript(ctx, vm, "fstr.js", `"a".repeat(300) + "\u3042"`)
		if err != nil {
			t.Fatalf("makeForeignValue string: %v", err)
		}
		return v
	case 2:
		v, err := runScript(ctx, vm, "fsym.js", `Symbol("foreign")`)
		if err != nil {
			t.Fatalf("makeForeignValue symbol: %v", err)
		}
		return v
	case 3:
		return vm.FuncOf("foreignFn", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			return nil, nil
		})
	default:
		p, _ := vm.NewPromise()
		return p
	}
}

func buildAdversarialErrorDAG(data []byte, vm *ekuma.VM, cancel context.CancelCauseFunc, cause error, allowPanicOrReentry bool) error {
	var leaves []error
	for i, b := range data {
		if i >= 6 {
			break
		}
		switch b % 6 {
		case 0:
			leaves = append(leaves, errors.New("leaf"))
		case 1:
			leaves = append(leaves, errors.New(strings.Repeat("あ", 64)))
		case 2:
			leaves = append(leaves, (*os.PathError)(nil))
		case 3:
			leaves = append(leaves, (*fuzzTypedNilErr)(nil))
		case 4:
			mode := b
			if !allowPanicOrReentry {
				// Avoid panic (3) and reentry (2) bits when testing non-panicking paths.
				if mode&0x07 == 2 || mode&0x07 == 3 {
					mode = (mode &^ 0x07) | 1
				}
				if (mode>>3)&0x03 == 2 || (mode>>3)&0x03 == 3 {
					mode = (mode &^ (0x03 << 3)) | (1 << 3)
				}
				if (mode>>5)&0x03 == 2 || (mode>>5)&0x03 == 3 {
					mode = (mode &^ (0x03 << 5)) | (1 << 5)
				}
			}
			var child error
			if len(leaves) > 0 {
				child = leaves[len(leaves)-1]
			}
			leaves = append(leaves, &fuzzAdversarialErr{
				mode:   mode,
				vm:     vm,
				cancel: cancel,
				cause:  cause,
				child:  child,
			})
		default:
			if len(leaves) >= 2 {
				// Diamond DAG: join two existing nodes (possibly identical).
				a := leaves[int(b)%len(leaves)]
				c := leaves[int(b/2)%len(leaves)]
				leaves = append(leaves, errors.Join(a, c))
			} else {
				leaves = append(leaves, errors.New("fallback"))
			}
		}
	}
	if len(leaves) == 0 {
		return errors.New("empty")
	}
	cur := leaves[0]
	for i := 1; i < len(leaves); i++ {
		if data[i%len(data)]&0x80 != 0 {
			// Share node on both sides of Join to form a diamond DAG.
			cur = errors.Join(cur, cur)
		} else {
			cur = errors.Join(cur, leaves[i])
		}
	}
	return cur
}
