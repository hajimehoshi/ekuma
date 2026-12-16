// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"

	"github.com/hajimehoshi/ekuma/internal/engine"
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
	return r.settle(ctx, v, false)
}

// Reject is like [PromiseResolver.Resolve], but rejects the promise with v. A rejected promise
// without a handler is reported to the callback of [VM.SetUnhandledRejection] after the jobs ran,
// unless ctx stops them.
func (r *PromiseResolver) Reject(ctx context.Context, v any) error {
	return r.settle(ctx, v, true)
}

// settle implements [PromiseResolver.Resolve] and [PromiseResolver.Reject].
func (r *PromiseResolver) settle(ctx context.Context, x any, reject bool) error {
	return enterPromiseSettle(ctx, r, x, func(vm *VM, cx *engine.ExecutionContext) error {
		v := vm.valueOf(cx, x)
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
	})
}
