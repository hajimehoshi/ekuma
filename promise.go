// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"
	"errors"
	"reflect"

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
// callback.
// If ctx stops resolution or its jobs, the VM becomes unusable.
func (r *PromiseResolver) Resolve(ctx context.Context, v any) error {
	return enterPromiseSettle(ctx, r, v, false)
}

// Reject is like [PromiseResolver.Resolve], but rejects the promise with v.
// When v is a non-nil error, Reject rejects with the value of the first [*ScriptError]
// matched by [errors.AsType], or with a new Error object of the promise's realm whose
// [ScriptError.Unwrap] returns v. It panics if v is a typed-nil error pointer or
// the matched [*ScriptError] holds a value from another VM. Unwrap must not form cycles.
//
// If the promise still has no handler after the jobs run, the callback set by
// [VM.SetUnhandledRejection] receives the rejection unless ctx stops the jobs.
func (r *PromiseResolver) Reject(ctx context.Context, v any) error {
	return enterPromiseSettle(ctx, r, v, true)
}

func (r *PromiseResolver) checkInit() {
	if r == nil || r.realm == nil || r.realm.vm == nil || r.realm.cx == nil || (!r.settled && r.c == nil) {
		panic("ekuma: uninitialized PromiseResolver")
	}
}

func checkRejection(x any) {
	if err, ok := x.(error); ok && reflect.ValueOf(err).Kind() == reflect.Pointer && reflect.ValueOf(err).IsNil() {
		panic("ekuma: PromiseResolver.Reject: nil error")
	}
}

func (r *PromiseResolver) settle(x any, reject bool) error {
	vm, cx := r.realm.vm, r.realm.cx
	var v value.Value
	if err, ok := x.(error); reject && ok {
		se, _ := errors.AsType[*ScriptError](err)
		v = vm.thrownValue(cx, se, err)
	} else {
		v = vm.valueOf(cx, x)
	}
	if r.settled {
		return nil
	}
	c := r.c
	r.settled = true
	r.c = nil
	if reject {
		return cx.HostReject(c, v)
	}
	return cx.HostResolve(c, v)
}
