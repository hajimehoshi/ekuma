// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"

	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
)

// PromiseResolver resolves or rejects the promise that [Realm.NewPromise] returns with it, as
// the resolving functions of the promise do: once the promise is resolved, later calls of
// [PromiseResolver.Resolve] and [PromiseResolver.Reject] have no effect. A PromiseResolver
// must not be used while its VM is used on another goroutine.
type PromiseResolver struct {
	realm   *Realm
	c       *engine.PromiseCapability
	settled bool
}

// NewPromise is [Realm.NewPromise] of the initial realm.
func (vm *VM) NewPromise() (Value, *PromiseResolver) {
	vm.initIfNeeded()
	return vm.initialRealm.NewPromise()
}

// Resolve resolves the promise with [VM.ValueOf](v), or with [Realm.ValueOf](v) of its realm for
// a promise of another realm. A thenable is adopted, and reading its then property can run
// JavaScript. The pending jobs run before Resolve returns, unless it is called from a host
// callback. Top-level [Value] ownership is checked before entering the VM boundary; nested
// values inside []any or map[string]any are validated during interrupt-polled conversion.
// If ctx stops resolution or its jobs, the VM becomes unusable.
func (r *PromiseResolver) Resolve(ctx context.Context, v any) error {
	r.checkInit()
	_, err := enterContext(ctx, entrySpec{
		vm:           r.realm.vm,
		cx:           r.realm.cx,
		singleArg:    v,
		hasSingleArg: true,
	}, func(_ *VM, _ *engine.ExecutionContext) (value.Value, error) {
		return value.Undefined, r.settle(v, false)
	})
	return err
}

// Reject is like [PromiseResolver.Resolve], but rejects the promise with v.
// For an error, Reject uses the value of the first non-nil [*ScriptError] matched as
// for [Func]. If there is no match, it uses a new Error object of the promise's realm
// whose [ScriptError.Unwrap] returns v. Reject panics if v itself is a typed-nil error
// or if the matched [*ScriptError] holds a value from another VM. Top-level [Value] and
// [*ScriptError] ownership is checked before entering the VM boundary; nested values and
// wrapped [*ScriptError] chains are validated during interrupt-polled conversion.
//
// If the promise still has no handler after the jobs run, the callback set by
// [VM.SetUnhandledRejection] receives the rejection unless ctx stops the jobs.
func (r *PromiseResolver) Reject(ctx context.Context, v any) error {
	r.checkInit()
	_, err := enterContext(ctx, entrySpec{
		vm:           r.realm.vm,
		cx:           r.realm.cx,
		singleArg:    v,
		hasSingleArg: true,
		reject:       true,
	}, func(_ *VM, _ *engine.ExecutionContext) (value.Value, error) {
		return value.Undefined, r.settle(v, true)
	})
	return err
}

func (r *PromiseResolver) checkInit() {
	if r == nil || r.realm == nil || r.realm.vm == nil || r.realm.cx == nil || (!r.settled && r.c == nil) {
		panic("ekuma: uninitialized PromiseResolver")
	}
}

func checkRejection(x any) {
	if err, ok := x.(error); ok && isNilError(err) {
		panic("ekuma: PromiseResolver.Reject: nil error")
	}
}

func (r *PromiseResolver) settle(x any, reject bool) error {
	vm, cx := r.realm.vm, r.realm.cx
	// Complete value conversion, error-tree inspection, and ownership validation inside
	// vm.run (pollDepth > 0) before entering enterBoundary so invalid inputs panic without
	// draining pending jobs or poisoning an idle VM.
	var v value.Value
	if reject {
		if err, ok := x.(error); ok {
			se, _, msg := vm.inspectHostError(cx, err, false)
			v = vm.thrownValue(cx, se, err, msg)
		} else {
			v = vm.valueOf(cx, x)
		}
	} else {
		v = vm.valueOf(cx, x)
	}
	vm.checkInterrupt()
	return cx.HostSettlePromise(func() {
		if r.settled {
			return
		}
		c := r.c
		r.settled = true
		r.c = nil
		if reject {
			cx.RejectCapability(c, v)
		} else {
			cx.ResolveCapability(c, v)
		}
	})
}
