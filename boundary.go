// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

const maxErrorPoisonSteps = 1024

func (v Value) owner() *VM {
	owner, _ := v.value.HostDefined().(*VM)
	return owner
}

func (vm *VM) isEngineUnwind(r any) bool {
	return vm != nil && vm.e != nil && vm.e.IsEngineUnwind(r)
}

func (vm *VM) poisonRunningForeign(v Value) {
	if owner := v.owner(); owner != nil && owner != vm && owner.e != nil && owner.e.Running() {
		owner.e.Discard()
	}
}

func (vm *VM) poisonRunningForeignAny(x any) {
	var path []containerID
	var steps int64
	vm.poisonRunningForeignAnyRec(x, &path, &steps, 0)
}

func (vm *VM) poisonRunningForeignAnyRec(x any, path *[]containerID, steps *int64, depth int) {
	if depth >= maxValueDepth {
		return
	}
	switch x := x.(type) {
	case Value:
		vm.poisonRunningForeign(x)
	case []any:
		*steps++
		if *steps > maxValueElements || len(x) == 0 {
			return
		}
		if hasSliceCycleInPath(*path, x) {
			return
		}
		idx := len(*path)
		*path = append(*path, containerID{})
		defer func() {
			(*path)[idx] = containerID{}
			*path = (*path)[:idx]
		}()
		for i := range x {
			*steps++
			if *steps > maxValueElements {
				return
			}
			(*path)[idx].elem = &x[i]
			vm.poisonRunningForeignAnyRec(x[i], path, steps, depth+1)
		}
	case map[string]any:
		*steps++
		if *steps > maxValueElements || len(x) == 0 {
			return
		}
		id := mapContainerID(x)
		if slices.Contains(*path, id) {
			return
		}
		idx := len(*path)
		*path = append(*path, id)
		defer func() {
			(*path)[idx] = containerID{}
			*path = (*path)[:idx]
		}()
		for _, v := range x {
			*steps++
			if *steps > maxValueElements {
				return
			}
			vm.poisonRunningForeignAnyRec(v, path, steps, depth+1)
		}
	}
}

func (vm *VM) poisonRunningForeignModule(m *Module) {
	if m != nil && m.vm != nil && m.vm != vm && m.vm.e != nil && m.vm.e.Running() {
		m.vm.e.Discard()
	}
}

func (vm *VM) poisonRunningForeignError(err error) {
	if err == nil {
		return
	}
	var buf [16]error
	work := append(buf[:0], err)
	for steps := 0; len(work) > 0 && steps < maxErrorPoisonSteps; steps++ {
		n := len(work) - 1
		cur := work[n]
		work[n] = nil
		work = work[:n]
		if cur == nil {
			continue
		}
		if se, ok := cur.(*ScriptError); ok && se != nil {
			vm.poisonRunningForeign(se.Value)
		}
		switch u := cur.(type) {
		case interface{ Unwrap() error }:
			if next := u.Unwrap(); next != nil {
				work = append(work, next)
			}
		case interface{ Unwrap() []error }:
			for _, next := range u.Unwrap() {
				if len(work) >= maxErrorPoisonSteps {
					break
				}
				if next != nil {
					work = append(work, next)
				}
			}
		}
	}
}

type hostOperands struct {
	direct    Value
	hasSingle bool
	single    any
	rest      []any
}

func noOperands() hostOperands {
	return hostOperands{}
}

func directOperand(v Value) hostOperands {
	return hostOperands{
		direct: v,
	}
}

func singleOperand(x any) hostOperands {
	return hostOperands{
		hasSingle: true,
		single:    x,
	}
}

func keyAndSingleOperands(key Value, x any) hostOperands {
	return hostOperands{
		direct:    key,
		hasSingle: true,
		single:    x,
	}
}

func variadicOperands(direct Value, args []any) hostOperands {
	return hostOperands{
		direct: direct,
		rest:   args,
	}
}

func (op hostOperands) poisonRunningForeign(target *VM) {
	target.poisonRunningForeign(op.direct)
	if op.hasSingle {
		target.poisonRunningForeignAny(op.single)
	}
	for _, arg := range op.rest {
		target.poisonRunningForeignAny(arg)
	}
}

func (op hostOperands) firstDirectOwner() *VM {
	if owner := op.direct.owner(); owner != nil {
		return owner
	}
	if op.hasSingle {
		if a, ok := op.single.(Value); ok {
			if owner := a.owner(); owner != nil {
				return owner
			}
		}
	}
	for _, arg := range op.rest {
		if a, ok := arg.(Value); ok {
			if owner := a.owner(); owner != nil {
				return owner
			}
		}
	}
	return nil
}

func (vm *VM) checkDirectUsable(v Value) {
	if owner := v.owner(); owner != nil && owner.e.Unusable() {
		if owner != vm && vm.e.Running() {
			vm.e.Discard()
		}
		owner.e.ResumeInterruption()
	}
}

func (vm *VM) checkDirectForeign(v Value) {
	if owner := v.owner(); owner != nil && owner != vm {
		if vm.e.Running() {
			vm.e.Discard()
		}
		panic("ekuma: value belongs to another VM: " + v.String())
	}
}

// acceptDirect validates direct Value operands in deterministic two-pass order.
func (vm *VM) acceptDirect(op hostOperands) {
	vm.checkDirectUsable(op.direct)
	if op.hasSingle {
		if a, ok := op.single.(Value); ok {
			vm.checkDirectUsable(a)
		}
	}
	for _, arg := range op.rest {
		if a, ok := arg.(Value); ok {
			vm.checkDirectUsable(a)
		}
	}
	vm.checkDirectForeign(op.direct)
	if op.hasSingle {
		if a, ok := op.single.(Value); ok {
			vm.checkDirectForeign(a)
		}
	}
	for _, arg := range op.rest {
		if a, ok := arg.(Value); ok {
			vm.checkDirectForeign(a)
		}
	}
}

// acceptValues validates direct Value operands in deterministic two-pass order.
func (vm *VM) acceptValues(vals ...Value) {
	for _, v := range vals {
		vm.checkDirectUsable(v)
	}
	for _, v := range vals {
		vm.checkDirectForeign(v)
	}
}

// checkValueOwner checks the lifetime of v's owning VM, poisoning any running VM involved
// when v belongs to another VM.
func (vm *VM) checkValueOwner(v Value) *VM {
	owner := v.owner()
	if owner != nil {
		if owner != vm && vm.e.Running() {
			vm.e.Discard()
		}
		owner.e.ResumeInterruption()
		if owner != vm && owner.e.Running() {
			owner.e.Discard()
		}
	}
	return owner
}

// acceptValue checks ownership before passing v to the engine.
func (vm *VM) acceptValue(v Value) storage.Value {
	if owner := vm.checkValueOwner(v); owner != nil && owner != vm {
		panic("ekuma: value belongs to another VM: " + v.String())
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

func enterValueOf(vm *VM, r *Realm, useRealm bool, x any) Value {
	target := vm
	if useRealm && r != nil && r.vm != nil && r.cx != nil {
		target = r.vm
	}
	defer func() {
		if p := recover(); p != nil {
			target.poisonRunningForeignAny(x)
			panic(p)
		}
	}()
	var cx *engine.ExecutionContext
	if useRealm {
		cx = r.context()
		target = r.vm
	} else {
		vm.initIfNeeded()
		cx = vm.initialRealm.cx
	}
	return fromEngineIn(cx, target.valueOfUnpolled(cx, x))
}

func enterSyncValue(vm *VM, r *Realm, useRealm bool, v Value) *Realm {
	target := vm
	if useRealm && r != nil && r.vm != nil && r.cx != nil {
		target = r.vm
	}
	defer func() {
		if p := recover(); p != nil {
			target.poisonRunningForeign(v)
			panic(p)
		}
	}()
	var realm *Realm
	if useRealm {
		r.checkInit()
		r.vm.initIfNeeded()
		realm = r
	} else {
		vm.initIfNeeded()
		realm = vm.initialRealm
	}
	realm.vm.acceptValue(v)
	return realm
}

func enterSyncValueMap(vm *VM, r *Realm, useRealm bool, exports map[string]Value) (*Realm, []string, []Value) {
	target := vm
	if useRealm && r != nil && r.vm != nil && r.cx != nil {
		target = r.vm
	}
	defer func() {
		if p := recover(); p != nil {
			for _, v := range exports {
				target.poisonRunningForeign(v)
			}
			panic(p)
		}
	}()
	var realm *Realm
	if useRealm {
		r.checkInit()
		r.vm.initIfNeeded()
		realm = r
	} else {
		vm.initIfNeeded()
		realm = vm.initialRealm
	}
	names := make([]string, 0, len(exports))
	for exportName := range exports {
		names = append(names, exportName)
	}
	slices.Sort(names)
	vals := make([]Value, len(names))
	for i, exportName := range names {
		vals[i] = exports[exportName]
	}
	realm.vm.acceptValues(vals...)
	return realm, names, vals
}

func enterPromiseSettle(ctx context.Context, r *PromiseResolver, x any, f func(vm *VM, cx *engine.ExecutionContext) error) error {
	var target *VM
	defer func() {
		if p := recover(); p != nil {
			target.poisonRunningForeignAny(x)
			panic(p)
		}
	}()
	if r == nil || r.realm == nil || r.realm.vm == nil || r.realm.cx == nil || r.c == nil {
		panic("ekuma: uninitialized PromiseResolver")
	}
	target = r.realm.vm
	target.initIfNeeded()
	target.acceptDirect(singleOperand(x))
	_, err := target.run(ctx, r.realm.cx, func() (storage.Value, error) {
		return storage.Undefined, f(target, r.realm.cx)
	})
	return err
}

// runOp validates receiver ownership, direct Value operands, and receiver type, then runs f
// inside the receiver VM's interrupt-protected execution boundary.
func (v Value) runOp(ctx context.Context, method string, kind valueReceiverKind, op hostOperands, f func(vm *VM, cx *engine.ExecutionContext) (storage.Value, error)) (Value, error) {
	host := v.owner()
	defer func() {
		if p := recover(); p != nil {
			op.poisonRunningForeign(host)
			panic(p)
		}
	}()
	if host == nil {
		if firstOwner := op.firstDirectOwner(); firstOwner != nil {
			if firstOwner.e.Unusable() {
				firstOwner.e.ResumeInterruption()
			}
			firstOwner.acceptDirect(op)
		}
		return Undefined, &ValueError{
			Method: method,
			Type:   v.Type(),
		}
	}
	if host.e.Unusable() {
		host.e.ResumeInterruption()
	}
	host.acceptDirect(op)
	if v.value.IsSymbol() || (kind == valueReceiverFunction && v.Type() != TypeFunction) {
		return Undefined, &ValueError{
			Method: method,
			Type:   v.Type(),
		}
	}
	cx := host.hostContext()
	return host.run(ctx, v.resultContext(cx), func() (storage.Value, error) {
		return f(host, cx)
	})
}

func (vm *VM) runIn(ctx context.Context, cx *engine.ExecutionContext, f func() (storage.Value, error)) (Value, error) {
	vm.initIfNeeded()
	return vm.run(ctx, cx, f)
}

func (vm *VM) acceptHostResult(cx *engine.ExecutionContext, res any, err error) storage.Value {
	defer func() {
		if p := recover(); p != nil {
			if !vm.isEngineUnwind(p) {
				vm.poisonRunningForeignError(err)
				vm.poisonRunningForeignAny(res)
			}
			panic(p)
		}
	}()
	if err != nil {
		cx.Throw(vm.thrownValue(cx, err))
	}
	return vm.valueOfWith(cx, res, true)
}

func (vm *VM) acceptLoadedModule(m *Module, err error) (*engine.Module, error) {
	defer func() {
		if p := recover(); p != nil {
			if !vm.isEngineUnwind(p) {
				vm.poisonRunningForeignError(err)
				vm.poisonRunningForeignModule(m)
			}
			panic(p)
		}
	}()
	if err != nil {
		return nil, vm.engineError(err)
	}
	if m == nil {
		return nil, nil
	}
	if m.vm == nil || m.m == nil {
		if vm.e.Running() {
			vm.e.Discard()
		}
		panic("ekuma: module loader returned an uninitialized Module")
	}
	if m.vm != vm {
		if vm.e.Running() {
			vm.e.Discard()
		}
		m.vm.initIfNeeded()
		panic("ekuma: module loader returned a Module of another VM")
	}
	m.vm.initIfNeeded()
	return m.m, nil
}

func (vm *VM) acceptImportMeta(cx *engine.ExecutionContext, props map[string]any) ([]storage.PropKey, []storage.Value) {
	defer func() {
		if p := recover(); p != nil {
			if !vm.isEngineUnwind(p) {
				vm.poisonRunningForeignAny(props)
			}
			panic(p)
		}
	}()
	var state valueOfState
	return vm.mapProperties(cx, props, &state)
}
