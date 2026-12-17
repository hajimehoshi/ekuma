// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"
	"errors"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func (v Value) owner() *VM {
	owner, _ := v.value.HostDefined().(*VM)
	return owner
}

const maxForeignPanicStringBytes = 256

func foreignValueSummary(v Value) string {
	if v.value.IsString() {
		s := v.value.ReadString()
		if len(s) > maxForeignPanicStringBytes {
			end := wtf8.ChunkEnd(s, maxForeignPanicStringBytes-3)
			return wtf8.DisplayUTF8(s[:end]) + "..."
		}
		return wtf8.DisplayUTF8(s)
	}
	return v.String()
}

// acceptValue checks ownership before passing v to the engine.
func (vm *VM) acceptValue(v Value) storage.Value {
	if owner := v.owner(); owner != nil {
		if owner.e.Unusable() {
			panic("ekuma: VM is unusable")
		}
		if owner != vm {
			panic("ekuma: value belongs to another VM: " + foreignValueSummary(v))
		}
	}
	return v.value
}

// acceptResult checks a host result inside an interrupt-protected call.
func (vm *VM) acceptResult(v Value) storage.Value {
	if !vm.e.OwnsValue(v.value) {
		return vm.acceptValue(v)
	}
	return v.value
}

func entryRealm(vm *VM, r *Realm, useRealm bool) *Realm {
	if useRealm {
		r.checkInit()
		r.vm.initIfNeeded()
		return r
	}
	vm.initIfNeeded()
	return vm.initialRealm
}

func enterValueOf(vm *VM, r *Realm, useRealm bool, x any) Value {
	realm := entryRealm(vm, r, useRealm)
	return fromEngineIn(realm.cx, realm.vm.valueOfUnpolled(realm.cx, x))
}

func enterSyncValue(vm *VM, r *Realm, useRealm bool, v Value) *Realm {
	realm := entryRealm(vm, r, useRealm)
	realm.vm.acceptValue(v)
	return realm
}

func enterSyncValueMap(vm *VM, r *Realm, useRealm bool, exports map[string]Value) (*Realm, []string, []Value) {
	realm := entryRealm(vm, r, useRealm)
	names := make([]string, 0, len(exports))
	for exportName := range exports {
		names = append(names, exportName)
	}
	slices.Sort(names)
	vals := make([]Value, len(names))
	for i, exportName := range names {
		vals[i] = exports[exportName]
		realm.vm.acceptValue(vals[i])
	}

	return realm, names, vals
}

func enterPromiseSettle(ctx context.Context, r *PromiseResolver, x any, reject bool) error {
	r.checkInit()
	vm := r.realm.vm
	vm.initIfNeeded()
	if err := vm.resume(); err != nil {
		return err
	}
	if v, ok := x.(Value); ok {
		vm.acceptValue(v)
	}
	if reject {
		checkRejection(x)
	}
	_, err := vm.run(ctx, r.realm.cx, func() (storage.Value, error) {
		return storage.Undefined, r.settle(x, reject)
	})
	return err
}

// A primitive receiver can lack an owner. In that case the first bound operand
// determines which VM the remaining direct operands must belong to.
func (vm *VM) checkOperand(v Value) *VM {
	if vm == nil {
		vm = v.owner()
	}
	vm.acceptValue(v)
	return vm
}

func (v Value) runOp(ctx context.Context, method string, kind valueReceiverKind, direct Value, args []any, f func(vm *VM, cx *engine.ExecutionContext) (storage.Value, error)) (Value, error) {
	host := v.owner()
	host.checkReentry()
	if host != nil && host.e.Unusable() {
		host.e.CheckUsable()
		if err := host.resume(); err != nil {
			return Value{}, err
		}
	}
	target := host.checkOperand(direct)
	for _, arg := range args {
		if val, ok := arg.(Value); ok {
			target = target.checkOperand(val)
		}
	}
	if host == nil || v.value.IsSymbol() || (kind == valueReceiverFunction && v.Type() != TypeFunction) {
		return Value{}, &ValueError{
			Method: method,
			Type:   v.Type(),
		}
	}
	cx := v.resultContext(host.hostContext())
	return host.runIn(ctx, cx, func() (storage.Value, error) {
		return f(host, cx)
	})
}

func (vm *VM) runIn(ctx context.Context, cx *engine.ExecutionContext, f func() (storage.Value, error)) (Value, error) {
	vm.initIfNeeded()
	return vm.run(ctx, cx, f)
}

func (vm *VM) acceptHostResult(cx *engine.ExecutionContext, res any, err error) storage.Value {
	if err != nil {
		se, _ := errors.AsType[*ScriptError](err)
		cx.Throw(vm.thrownValue(cx, se, err))
	}
	return vm.valueOfWith(cx, res, true)
}

func (vm *VM) acceptLoadedModule(m *Module, err error) (*engine.Module, error) {
	if err != nil {
		se, _ := errors.AsType[*ScriptError](err)
		var sy *SyntaxError
		if se == nil {
			sy, _ = errors.AsType[*SyntaxError](err)
		}
		return nil, vm.engineError(se, sy, err)
	}
	if m == nil {
		return nil, nil
	}
	if m.vm == nil || m.m == nil {
		panic("ekuma: module loader returned an uninitialized Module")
	}
	m.vm.initIfNeeded()
	if m.vm != vm {
		panic("ekuma: module loader returned a Module of another VM")
	}
	return m.m, nil
}

func (vm *VM) acceptImportMeta(cx *engine.ExecutionContext, props map[string]any) ([]storage.PropKey, []storage.Value) {
	var state valueOfState
	return vm.mapProperties(cx, props, &state)
}
