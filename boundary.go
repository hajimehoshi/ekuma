// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"
	"encoding/binary"
	"math"
	"reflect"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func (v Value) owner() *VM {
	owner, _ := v.value.HostDefined().(*VM)
	return owner
}

func (vm *VM) isEngineUnwind(r any) bool {
	return vm != nil && vm.e != nil && vm.e.IsEngineUnwind(r)
}

func (vm *VM) isEngineThrow(r any) bool {
	if _, ok := r.(*storage.InterruptSignal); ok {
		return false
	}
	return vm.isEngineUnwind(r)
}

func (vm *VM) poisonRunningForeign(v Value) {
	if owner := v.owner(); owner != nil && owner != vm && owner.e != nil && owner.e.Running() {
		owner.e.Discard()
	}
}

type visitedContainer struct {
	sliceFirst *any
	sliceLen   int
	mapPtr     uintptr
}

type anyValueVisitor struct {
	seen       map[visitedContainer]struct{}
	sortedMaps bool
}

func visitAnyValues(x any, sortedMaps bool, fn func(Value) bool) bool {
	switch x := x.(type) {
	case Value:
		return fn(x)
	case []any, map[string]any:
		state := anyValueVisitor{
			sortedMaps: sortedMaps,
		}
		return visitAnyValuesRec(x, &state, 0, fn)
	default:
		return true
	}
}

func visitAnyValuesRec(x any, state *anyValueVisitor, depth int, fn func(Value) bool) bool {
	switch x := x.(type) {
	case Value:
		return fn(x)
	case []any:
		if len(x) == 0 {
			return true
		}
		if depth < maxValueDepth {
			key := visitedContainer{
				sliceFirst: &x[0],
				sliceLen:   len(x),
			}
			if _, seen := state.seen[key]; seen {
				return true
			}
			if state.seen == nil {
				state.seen = map[visitedContainer]struct{}{}
			}
			state.seen[key] = struct{}{}
			for i := range x {
				if !visitAnyValuesRec(x[i], state, depth+1, fn) {
					return false
				}
			}
			return true
		}
	case map[string]any:
		if len(x) == 0 {
			return true
		}
		if depth < maxValueDepth {
			key := visitedContainer{
				mapPtr: mapContainerID(x).mapPtr,
			}
			if _, seen := state.seen[key]; seen {
				return true
			}
			if state.seen == nil {
				state.seen = map[visitedContainer]struct{}{}
			}
			state.seen[key] = struct{}{}
			if state.sortedMaps && len(x) > 1 {
				keys := make([]string, 0, len(x))
				for k := range x {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				for _, k := range keys {
					if !visitAnyValuesRec(x[k], state, depth+1, fn) {
						return false
					}
				}
			} else {
				for _, v := range x {
					if !visitAnyValuesRec(v, state, depth+1, fn) {
						return false
					}
				}
			}
			return true
		}
	default:
		return true
	}

	if state.seen == nil {
		state.seen = map[visitedContainer]struct{}{}
	}
	work := []any{x}
	for len(work) > 0 {
		n := len(work) - 1
		cur := work[n]
		work[n] = nil
		work = work[:n]
		switch cur := cur.(type) {
		case Value:
			if !fn(cur) {
				return false
			}
		case []any:
			if len(cur) == 0 {
				continue
			}
			key := visitedContainer{
				sliceFirst: &cur[0],
				sliceLen:   len(cur),
			}
			if _, seen := state.seen[key]; seen {
				continue
			}
			state.seen[key] = struct{}{}
			for _, c := range slices.Backward(cur) {
				switch c.(type) {
				case Value, []any, map[string]any:
					work = append(work, c)
				}
			}
		case map[string]any:
			if len(cur) == 0 {
				continue
			}
			key := visitedContainer{
				mapPtr: mapContainerID(cur).mapPtr,
			}
			if _, seen := state.seen[key]; seen {
				continue
			}
			state.seen[key] = struct{}{}
			if state.sortedMaps && len(cur) > 1 {
				keys := make([]string, 0, len(cur))
				for k := range cur {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				for _, k := range slices.Backward(keys) {
					v := cur[k]
					switch v.(type) {
					case Value, []any, map[string]any:
						work = append(work, v)
					}
				}
			} else {
				for _, v := range cur {
					switch v.(type) {
					case Value, []any, map[string]any:
						work = append(work, v)
					}
				}
			}
		}
	}
	return true
}

func (vm *VM) poisonRunningForeignAny(x any) {
	visitAnyValues(x, false, func(v Value) bool {
		vm.poisonRunningForeign(v)
		return true
	})
}

func (vm *VM) poisonRunningForeignModule(m *Module) {
	if m != nil && m.vm != nil && m.vm != vm && m.vm.e != nil && m.vm.e.Running() {
		m.vm.e.Discard()
	}
}

type uncomparableErrorKey struct {
	typ    reflect.Type
	ptr    uintptr
	length int
	cap    int
}

type compositeErrorKey string

func errorNodeKey(err error) (any, bool) {
	rv := reflect.ValueOf(err)
	switch rv.Kind() {
	case reflect.Pointer, reflect.UnsafePointer, reflect.Chan:
		return err, true
	case reflect.Slice:
		return uncomparableErrorKey{
			typ:    rv.Type(),
			ptr:    rv.Pointer(),
			length: rv.Len(),
			cap:    rv.Cap(),
		}, true
	case reflect.Map:
		return uncomparableErrorKey{
			typ: rv.Type(),
			ptr: rv.Pointer(),
		}, true
	case reflect.Func:
		return nil, false
	}
	if rv.Comparable() && err == err {
		return err, true
	}
	var stackBuf [16]reflect.Value
	stack := append(stackBuf[:0], rv)
	var keyBuf [64]byte
	buf := keyBuf[:0]
	for len(stack) > 0 {
		n := len(stack) - 1
		cur := stack[n]
		stack[n] = reflect.Value{}
		stack = stack[:n]
		if !cur.IsValid() {
			buf = append(buf, 0)
			continue
		}
		buf = append(buf, byte(cur.Kind()))
		if tv := reflect.ValueOf(cur.Type()); tv.Kind() == reflect.Pointer {
			buf = binary.LittleEndian.AppendUint64(buf, uint64(tv.Pointer()))
		}
		switch cur.Kind() {
		case reflect.Bool:
			if cur.Bool() {
				buf = append(buf, 1)
			} else {
				buf = append(buf, 0)
			}
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			buf = binary.LittleEndian.AppendUint64(buf, uint64(cur.Int()))
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			buf = binary.LittleEndian.AppendUint64(buf, cur.Uint())
		case reflect.Float32, reflect.Float64:
			buf = binary.LittleEndian.AppendUint64(buf, math.Float64bits(cur.Float()))
		case reflect.Complex64, reflect.Complex128:
			c := cur.Complex()
			buf = binary.LittleEndian.AppendUint64(buf, math.Float64bits(real(c)))
			buf = binary.LittleEndian.AppendUint64(buf, math.Float64bits(imag(c)))
		case reflect.String:
			s := cur.String()
			buf = binary.LittleEndian.AppendUint64(buf, uint64(len(s)))
			buf = append(buf, s...)
		case reflect.Slice:
			buf = binary.LittleEndian.AppendUint64(buf, uint64(cur.Pointer()))
			buf = binary.LittleEndian.AppendUint64(buf, uint64(cur.Len()))
			buf = binary.LittleEndian.AppendUint64(buf, uint64(cur.Cap()))
		case reflect.Pointer, reflect.Map, reflect.Chan, reflect.UnsafePointer:
			buf = binary.LittleEndian.AppendUint64(buf, uint64(cur.Pointer()))
		case reflect.Func:
			return nil, false
		case reflect.Interface:
			if cur.IsNil() {
				buf = append(buf, 0)
			} else {
				buf = append(buf, 1)
				stack = append(stack, cur.Elem())
			}
		case reflect.Struct:
			nf := cur.NumField()
			buf = binary.LittleEndian.AppendUint64(buf, uint64(nf))
			for i := nf - 1; i >= 0; i-- {
				stack = append(stack, cur.Field(i))
			}
		case reflect.Array:
			nl := cur.Len()
			buf = binary.LittleEndian.AppendUint64(buf, uint64(nl))
			for i := nl - 1; i >= 0; i-- {
				stack = append(stack, cur.Index(i))
			}
		}
	}
	return compositeErrorKey(buf), true
}

func visitErrorTree(err error, fn func(error)) {
	if err == nil {
		return
	}
	var buf [16]error
	work := append(buf[:0], err)
	var seen map[any]struct{}
	markSeen := func(e error) bool {
		key, ok := errorNodeKey(e)
		if !ok {
			return true
		}
		if _, dup := seen[key]; dup {
			return false
		}
		seen[key] = struct{}{}
		return true
	}
	ensureSeen := func() {
		if seen == nil {
			seen = map[any]struct{}{}
			markSeen(err)
		}
	}
	for len(work) > 0 {
		n := len(work) - 1
		cur := work[n]
		work[n] = nil
		work = work[:n]
		if cur == nil {
			continue
		}
		if seen != nil && !markSeen(cur) {
			continue
		}
		fn(cur)
		switch u := cur.(type) {
		case interface{ Unwrap() error }:
			if next := u.Unwrap(); next != nil {
				ensureSeen()
				work = append(work, next)
			}
		case interface{ Unwrap() []error }:
			children := u.Unwrap()
			if len(children) > 0 {
				ensureSeen()
				for _, next := range slices.Backward(children) {
					if next != nil {
						work = append(work, next)
					}
				}
			}
		}
	}
}

func scriptErrorOf(err error) *ScriptError {
	if se, ok := err.(*ScriptError); ok {
		return se
	}
	if as, ok := err.(interface{ As(any) bool }); ok {
		var se *ScriptError
		if as.As(&se) {
			return se
		}
	}
	return nil
}

func syntaxErrorOf(err error) *SyntaxError {
	if se, ok := err.(*SyntaxError); ok {
		return se
	}
	if as, ok := err.(interface{ As(any) bool }); ok {
		var se *SyntaxError
		if as.As(&se) {
			return se
		}
	}
	return nil
}

func (vm *VM) poisonRunningForeignError(err error) {
	visitErrorTree(err, func(cur error) {
		if se := scriptErrorOf(cur); se != nil {
			vm.poisonRunningForeign(se.Value)
		}
	})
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

func (op hostOperands) visitValues(sortedMaps bool, fn func(Value) bool) {
	if !fn(op.direct) {
		return
	}
	if op.hasSingle && !visitAnyValues(op.single, sortedMaps, fn) {
		return
	}
	for _, arg := range op.rest {
		if !visitAnyValues(arg, sortedMaps, fn) {
			return
		}
	}
}

func (op hostOperands) poisonRunningForeign(target *VM) {
	op.visitValues(false, func(v Value) bool {
		target.poisonRunningForeign(v)
		return true
	})
}

func (op hostOperands) firstDirectOwner() *VM {
	var found *VM
	op.visitValues(true, func(v Value) bool {
		if owner := v.owner(); owner != nil {
			found = owner
			return false
		}
		return true
	})
	return found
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

// acceptDirect validates direct and container-nested Value operands in deterministic two-pass
// order: all unusable-VM checks precede all foreign-VM checks.
func (vm *VM) acceptDirect(op hostOperands) {
	var firstForeign Value
	var hasForeign bool
	op.visitValues(true, func(v Value) bool {
		vm.checkDirectUsable(v)
		if !hasForeign {
			if owner := v.owner(); owner != nil && owner != vm {
				firstForeign = v
				hasForeign = true
			}
		}
		return true
	})
	if hasForeign {
		vm.checkDirectForeign(firstForeign)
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
	target.acceptDirect(singleOperand(x))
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
	target.resume()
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
	host.e.ResumeInterruption()
	if v.value.IsSymbol() || (kind == valueReceiverFunction && v.Type() != TypeFunction) {
		host.acceptDirect(op)
		return Undefined, &ValueError{
			Method: method,
			Type:   v.Type(),
		}
	}
	host.resume()
	host.acceptDirect(op)
	cx := host.hostContext()
	return host.run(ctx, v.resultContext(cx), func() (storage.Value, error) {
		return f(host, cx)
	})
}

func (vm *VM) runIn(ctx context.Context, cx *engine.ExecutionContext, f func() (storage.Value, error)) (Value, error) {
	vm.initIfNeeded()
	return vm.run(ctx, cx, f)
}

func (vm *VM) recoverHostResult(res *any, err *error) {
	if p := recover(); p != nil {
		if !vm.isEngineThrow(p) {
			vm.poisonRunningForeignError(*err)
			vm.poisonRunningForeignAny(*res)
		}
		panic(p)
	}
}

func (vm *VM) acceptHostResult(cx *engine.ExecutionContext, res any, err error) storage.Value {
	var firstScript *ScriptError
	var firstForeign Value
	var hasForeign bool
	recordForeign := func(v Value) {
		if !hasForeign {
			if owner := v.owner(); owner != nil && owner != vm {
				firstForeign = v
				hasForeign = true
			}
		}
	}
	if err != nil {
		visitErrorTree(err, func(cur error) {
			if se := scriptErrorOf(cur); se != nil {
				if firstScript == nil {
					firstScript = se
				}
				vm.checkDirectUsable(se.Value)
				recordForeign(se.Value)
			}
		})
	}
	singleOperand(res).visitValues(true, func(v Value) bool {
		vm.checkDirectUsable(v)
		recordForeign(v)
		return true
	})
	if hasForeign {
		vm.checkDirectForeign(firstForeign)
	}
	if err != nil {
		cx.Throw(vm.thrownValue(cx, firstScript, err))
	}
	return vm.valueOfWith(cx, res, true)
}

func (vm *VM) recoverLoadedModule(m **Module, err *error) {
	if p := recover(); p != nil {
		if !vm.isEngineThrow(p) {
			vm.poisonRunningForeignError(*err)
			vm.poisonRunningForeignModule(*m)
		}
		panic(p)
	}
}

func (vm *VM) acceptLoadedModule(m *Module, err error) (*engine.Module, error) {
	var firstScript *ScriptError
	var firstSyntax *SyntaxError
	var firstForeign Value
	var hasForeign bool
	if err != nil {
		visitErrorTree(err, func(cur error) {
			if se := scriptErrorOf(cur); se != nil {
				if firstScript == nil {
					firstScript = se
				}
				vm.checkDirectUsable(se.Value)
				if !hasForeign {
					if owner := se.Value.owner(); owner != nil && owner != vm {
						firstForeign = se.Value
						hasForeign = true
					}
				}
			}
			if firstSyntax == nil {
				if sy := syntaxErrorOf(cur); sy != nil {
					firstSyntax = sy
				}
			}
		})
	}
	if m != nil && m.vm != nil && m.vm.e != nil && m.vm.e.Unusable() {
		if m.vm != vm && vm.e.Running() {
			vm.e.Discard()
		}
		m.vm.e.ResumeInterruption()
	}
	if hasForeign {
		vm.checkDirectForeign(firstForeign)
	}
	if m != nil {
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
	}
	if err != nil {
		return nil, vm.engineError(firstScript, firstSyntax, err)
	}
	if m == nil {
		return nil, nil
	}
	m.vm.initIfNeeded()
	return m.m, nil
}

func (vm *VM) recoverImportMeta(props *map[string]any) {
	if p := recover(); p != nil {
		if !vm.isEngineThrow(p) {
			vm.poisonRunningForeignAny(*props)
		}
		panic(p)
	}
}

func (vm *VM) acceptImportMeta(cx *engine.ExecutionContext, props map[string]any) ([]storage.PropKey, []storage.Value) {
	vm.acceptDirect(singleOperand(props))
	var state valueOfState
	return vm.mapProperties(cx, props, &state)
}
