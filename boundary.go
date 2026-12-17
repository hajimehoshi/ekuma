// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"io"
	"math"
	"reflect"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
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

func (vm *VM) hasOtherRunningVM() bool {
	if vm == nil || vm.e == nil {
		return engine.AnyAgentRunning()
	}
	return vm.e.HasOtherRunning()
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

type anyVisitFrame struct {
	slice []any
	m     map[string]any
	keys  []string
	idx   int
}

const (
	boundaryPollInterval  = 1024
	maxUnpolledErrorNodes = 10000
	maxPoisonErrorNodes   = 100000
	maxUnpolledKeySteps   = 65536
)

func visitAnyValues(x any, sortedMaps bool, poll func(), fn func(Value) bool) bool {
	switch x := x.(type) {
	case Value:
		return fn(x)
	case []any:
		if len(x) == 0 {
			return true
		}
	case map[string]any:
		if len(x) == 0 {
			return true
		}
	default:
		return true
	}

	seen := map[visitedContainer]struct{}{}
	var doneSuffix map[*any]int
	var stackBuf [16]anyVisitFrame
	stack := stackBuf[:0]

	pushContainer := func(v any) bool {
		switch c := v.(type) {
		case Value:
			return fn(c)
		case []any:
			if len(c) == 0 {
				return true
			}
			endPtr := &c[len(c)-1]
			if len(c) <= doneSuffix[endPtr] {
				return true
			}
			key := visitedContainer{
				sliceFirst: &c[0],
				sliceLen:   len(c),
			}
			if _, ok := seen[key]; ok {
				return true
			}
			seen[key] = struct{}{}
			stack = append(stack, anyVisitFrame{
				slice: c,
			})
			return true
		case map[string]any:
			if len(c) == 0 {
				return true
			}
			key := visitedContainer{
				mapPtr: mapContainerID(c).mapPtr,
			}
			if _, ok := seen[key]; ok {
				return true
			}
			seen[key] = struct{}{}
			keys := make([]string, 0, len(c))
			for k := range c {
				if poll != nil && len(keys)&(boundaryPollInterval-1) == boundaryPollInterval-1 {
					poll()
				}
				keys = append(keys, k)
			}
			if sortedMaps && len(keys) > 1 {
				slices.Sort(keys)
			}
			stack = append(stack, anyVisitFrame{
				m:    c,
				keys: keys,
			})
			return true
		default:
			return true
		}
	}

	if !pushContainer(x) {
		return false
	}

	var steps int
	for len(stack) > 0 {
		steps++
		if poll != nil && steps&(boundaryPollInterval-1) == 0 {
			poll()
		}
		top := &stack[len(stack)-1]
		if top.slice != nil {
			rem := len(top.slice) - top.idx
			endPtr := &top.slice[len(top.slice)-1]
			if rem == 0 || rem <= doneSuffix[endPtr] {
				if len(top.slice) > doneSuffix[endPtr] {
					if doneSuffix == nil {
						doneSuffix = map[*any]int{}
					}
					doneSuffix[endPtr] = len(top.slice)
				}
				stack[len(stack)-1] = anyVisitFrame{}
				stack = stack[:len(stack)-1]
				continue
			}
			elem := top.slice[top.idx]
			top.idx++
			if !pushContainer(elem) {
				return false
			}
			continue
		}
		if top.idx >= len(top.keys) {
			stack[len(stack)-1] = anyVisitFrame{}
			stack = stack[:len(stack)-1]
			continue
		}
		k := top.keys[top.idx]
		top.idx++
		if !pushContainer(top.m[k]) {
			return false
		}
	}
	return true
}

func (vm *VM) poisonRunningForeignAny(x any) {
	if !vm.hasOtherRunningVM() {
		return
	}
	visitAnyValues(x, false, nil, func(v Value) bool {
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

type compositeErrorKey struct {
	typ    reflect.Type
	digest [sha256.Size]byte
}

func floatBitsCanonical(f float64) uint64 {
	if math.IsNaN(f) {
		return 0x7ff8000000000000
	}
	return math.Float64bits(f)
}

func hashArray(h hash.Hash, cur reflect.Value, poll func(), limitUnpolled bool, steps *int, stack *[]reflect.Value) bool {
	nl := cur.Len()
	if nl == 0 {
		return true
	}
	elemKind := cur.Type().Elem().Kind()
	if elemKind == reflect.Uint8 {
		if cur.CanAddr() {
			b := cur.Bytes()
			for len(b) > 0 {
				if poll != nil {
					poll()
				}
				n := min(len(b), 65536)
				h.Write(b[:n])
				b = b[n:]
			}
			return true
		}
		var chunk [1024]byte
		for i := 0; i < nl; i += len(chunk) {
			if poll != nil {
				poll()
			}
			n := min(len(chunk), nl-i)
			for j := range n {
				chunk[j] = byte(cur.Index(i + j).Uint())
			}
			h.Write(chunk[:n])
		}
		return true
	}
	var scratch [16]byte
	switch elemKind {
	case reflect.Bool:
		for i := range nl {
			*steps++
			if *steps&(boundaryPollInterval-1) == 0 {
				if poll != nil {
					poll()
				} else if limitUnpolled && *steps >= maxUnpolledKeySteps {
					return false
				}
			}
			if cur.Index(i).Bool() {
				scratch[0] = 1
			} else {
				scratch[0] = 0
			}
			h.Write(scratch[:1])
		}
		return true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		for i := range nl {
			*steps++
			if *steps&(boundaryPollInterval-1) == 0 {
				if poll != nil {
					poll()
				} else if limitUnpolled && *steps >= maxUnpolledKeySteps {
					return false
				}
			}
			binary.LittleEndian.PutUint64(scratch[:8], uint64(cur.Index(i).Int()))
			h.Write(scratch[:8])
		}
		return true
	case reflect.Uint, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		for i := range nl {
			*steps++
			if *steps&(boundaryPollInterval-1) == 0 {
				if poll != nil {
					poll()
				} else if limitUnpolled && *steps >= maxUnpolledKeySteps {
					return false
				}
			}
			binary.LittleEndian.PutUint64(scratch[:8], cur.Index(i).Uint())
			h.Write(scratch[:8])
		}
		return true
	case reflect.Float32, reflect.Float64:
		for i := range nl {
			*steps++
			if *steps&(boundaryPollInterval-1) == 0 {
				if poll != nil {
					poll()
				} else if limitUnpolled && *steps >= maxUnpolledKeySteps {
					return false
				}
			}
			binary.LittleEndian.PutUint64(scratch[:8], floatBitsCanonical(cur.Index(i).Float()))
			h.Write(scratch[:8])
		}
		return true
	case reflect.Complex64, reflect.Complex128:
		for i := range nl {
			*steps++
			if *steps&(boundaryPollInterval-1) == 0 {
				if poll != nil {
					poll()
				} else if limitUnpolled && *steps >= maxUnpolledKeySteps {
					return false
				}
			}
			c := cur.Index(i).Complex()
			binary.LittleEndian.PutUint64(scratch[:8], floatBitsCanonical(real(c)))
			binary.LittleEndian.PutUint64(scratch[8:16], floatBitsCanonical(imag(c)))
			h.Write(scratch[:16])
		}
		return true
	default:
		for i := nl - 1; i >= 0; i-- {
			*steps++
			if *steps&(boundaryPollInterval-1) == 0 {
				if poll != nil {
					poll()
				} else if limitUnpolled && *steps >= maxUnpolledKeySteps {
					return false
				}
			}
			*stack = append(*stack, cur.Index(i))
		}
		return true
	}
}

func errorNodeKey(err error, poll func(), limitUnpolled bool) (any, bool) {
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
		if rv.IsNil() {
			return uncomparableErrorKey{
				typ: rv.Type(),
			}, true
		}
		box := reflect.New(rv.Type()).Elem()
		box.Set(rv)
		fnPtr := *(*uintptr)(box.Addr().UnsafePointer())
		return uncomparableErrorKey{
			typ: rv.Type(),
			ptr: fnPtr,
		}, true
	}
	if rv.Type().Size() <= 256 && rv.Comparable() && err == err {
		return err, true
	}

	if key, ok := hashErrorNode(rv, poll, limitUnpolled, false); ok {
		return key, true
	}
	if limitUnpolled {
		return nil, false
	}
	if poll != nil {
		poll()
	}
	return hashErrorNode(rv, poll, false, true)
}

func hashErrorNode(rv reflect.Value, poll func(), limitUnpolled, boxAll bool) (any, bool) {
	if !rv.CanAddr() && (boxAll || rv.Type().Size() <= 4096) {
		box := reflect.New(rv.Type()).Elem()
		box.Set(rv)
		rv = box
	}

	h := sha256.New()
	var stackBuf [16]reflect.Value
	stack := append(stackBuf[:0], rv)
	var scratch [32]byte
	var steps int
	for len(stack) > 0 {
		steps++
		if steps&(boundaryPollInterval-1) == 0 {
			if poll != nil {
				poll()
			} else if limitUnpolled && steps >= maxUnpolledKeySteps {
				return nil, false
			}
		}
		n := len(stack) - 1
		cur := stack[n]
		stack[n] = reflect.Value{}
		stack = stack[:n]
		if !cur.IsValid() {
			scratch[0] = 0
			h.Write(scratch[:1])
			continue
		}
		scratch[0] = byte(cur.Kind())
		hLen := 1
		if tv := reflect.ValueOf(cur.Type()); tv.Kind() == reflect.Pointer {
			binary.LittleEndian.PutUint64(scratch[1:9], uint64(tv.Pointer()))
			hLen = 9
		}
		h.Write(scratch[:hLen])
		switch cur.Kind() {
		case reflect.Bool:
			if cur.Bool() {
				scratch[0] = 1
			} else {
				scratch[0] = 0
			}
			h.Write(scratch[:1])
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			binary.LittleEndian.PutUint64(scratch[:8], uint64(cur.Int()))
			h.Write(scratch[:8])
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			binary.LittleEndian.PutUint64(scratch[:8], cur.Uint())
			h.Write(scratch[:8])
		case reflect.Float32, reflect.Float64:
			binary.LittleEndian.PutUint64(scratch[:8], floatBitsCanonical(cur.Float()))
			h.Write(scratch[:8])
		case reflect.Complex64, reflect.Complex128:
			c := cur.Complex()
			binary.LittleEndian.PutUint64(scratch[:8], floatBitsCanonical(real(c)))
			binary.LittleEndian.PutUint64(scratch[8:16], floatBitsCanonical(imag(c)))
			h.Write(scratch[:16])
		case reflect.String:
			s := cur.String()
			binary.LittleEndian.PutUint64(scratch[:8], uint64(len(s)))
			h.Write(scratch[:8])
			for len(s) > 0 {
				if poll != nil {
					poll()
				}
				n := min(len(s), 65536)
				_, _ = io.WriteString(h, s[:n])
				s = s[n:]
			}
		case reflect.Slice:
			binary.LittleEndian.PutUint64(scratch[:8], uint64(cur.Pointer()))
			binary.LittleEndian.PutUint64(scratch[8:16], uint64(cur.Len()))
			binary.LittleEndian.PutUint64(scratch[16:24], uint64(cur.Cap()))
			h.Write(scratch[:24])
		case reflect.Pointer, reflect.Map, reflect.Chan, reflect.UnsafePointer:
			binary.LittleEndian.PutUint64(scratch[:8], uint64(cur.Pointer()))
			h.Write(scratch[:8])
		case reflect.Func:
			if cur.IsNil() {
				scratch[0] = 0
				h.Write(scratch[:1])
			} else {
				var fnPtr uintptr
				if cur.CanAddr() {
					fnPtr = *(*uintptr)(cur.Addr().UnsafePointer())
				} else if cur.CanInterface() {
					box := reflect.New(cur.Type()).Elem()
					box.Set(cur)
					fnPtr = *(*uintptr)(box.Addr().UnsafePointer())
				} else {
					return nil, false
				}
				scratch[0] = 1
				binary.LittleEndian.PutUint64(scratch[1:9], uint64(fnPtr))
				h.Write(scratch[:9])
			}
		case reflect.Interface:
			if cur.IsNil() {
				scratch[0] = 0
				h.Write(scratch[:1])
			} else {
				scratch[0] = 1
				h.Write(scratch[:1])
				elem := cur.Elem()
				if cur.CanAddr() {
					elem = reflect.NewAt(cur.Type(), cur.Addr().UnsafePointer()).Elem().Elem()
				}
				if (elem.Kind() == reflect.Func || elem.Kind() == reflect.Struct || elem.Kind() == reflect.Array) &&
					!elem.CanAddr() && elem.CanInterface() && (boxAll || elem.Type().Size() <= 4096) {
					if boxAll && poll != nil {
						poll()
					}
					b := reflect.New(elem.Type()).Elem()
					b.Set(elem)
					elem = b
				}
				stack = append(stack, elem)
			}
		case reflect.Struct:
			nf := cur.NumField()
			binary.LittleEndian.PutUint64(scratch[:8], uint64(nf))
			h.Write(scratch[:8])
			for i := nf - 1; i >= 0; i-- {
				if poll != nil && i&(boundaryPollInterval-1) == 0 {
					poll()
				}
				stack = append(stack, cur.Field(i))
			}
		case reflect.Array:
			nl := cur.Len()
			binary.LittleEndian.PutUint64(scratch[:8], uint64(nl))
			h.Write(scratch[:8])
			if !hashArray(h, cur, poll, limitUnpolled, &steps, &stack) {
				return nil, false
			}
		}
	}
	var digest [sha256.Size]byte
	h.Sum(digest[:0])
	return compositeErrorKey{
		typ:    rv.Type(),
		digest: digest,
	}, true
}

func visitErrorTree(err error, poll func(), maxNodes int, fn func(error)) bool {
	if err == nil {
		return true
	}
	limitUnpolled := maxNodes > 0
	var buf [16]error
	work := append(buf[:0], err)
	var seen map[any]struct{}
	ensureSeen := func() {
		if seen == nil {
			seen = map[any]struct{}{}
			if key, ok := errorNodeKey(err, poll, limitUnpolled); ok {
				seen[key] = struct{}{}
			}
		}
	}
	pushChild := func(next error) {
		if next == nil {
			return
		}
		ensureSeen()
		work = append(work, next)
	}
	var visited int
	for len(work) > 0 {
		visited++
		if poll != nil {
			if visited&(boundaryPollInterval-1) == 0 {
				poll()
			}
		} else if limitUnpolled && visited > maxNodes {
			return false
		}
		n := len(work) - 1
		cur := work[n]
		work[n] = nil
		work = work[:n]
		if cur == nil {
			continue
		}
		if seen != nil {
			if key, ok := errorNodeKey(cur, poll, limitUnpolled); ok {
				if _, dup := seen[key]; dup {
					continue
				}
				seen[key] = struct{}{}
			}
		}
		fn(cur)
		switch u := cur.(type) {
		case interface{ Unwrap() error }:
			if next := u.Unwrap(); next != nil {
				pushChild(next)
			}
		case interface{ Unwrap() []error }:
			children := u.Unwrap()
			if len(children) > 0 {
				for i, c := range slices.Backward(children) {
					if poll != nil && i&(boundaryPollInterval-1) == 0 {
						poll()
					}
					pushChild(c)
				}
			}
		}
	}
	return true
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
	if !vm.hasOtherRunningVM() {
		return
	}
	visitErrorTree(err, nil, maxPoisonErrorNodes, func(cur error) {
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

func (op hostOperands) visitValues(sortedMaps bool, poll func(), fn func(Value) bool) {
	if !fn(op.direct) {
		return
	}
	if op.hasSingle && !visitAnyValues(op.single, sortedMaps, poll, fn) {
		return
	}
	for i, arg := range op.rest {
		if poll != nil && i&(boundaryPollInterval-1) == boundaryPollInterval-1 {
			poll()
		}
		if !visitAnyValues(arg, sortedMaps, poll, fn) {
			return
		}
	}
}

func (op hostOperands) poisonRunningForeign(target *VM) {
	op.visitValues(false, nil, func(v Value) bool {
		target.poisonRunningForeign(v)
		return true
	})
}

func (op hostOperands) firstDirectOwner() *VM {
	var found *VM
	op.visitValues(true, nil, func(v Value) bool {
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

func (vm *VM) checkDirectForeign(v Value) {
	if owner := v.owner(); owner != nil && owner != vm {
		if vm.e.Running() {
			vm.e.Discard()
		}
		panic("ekuma: value belongs to another VM: " + foreignValueSummary(v))
	}
}

// acceptDirect validates direct and container-nested Value operands in deterministic two-pass
// order: all unusable-VM checks precede all foreign-VM checks.
func (vm *VM) acceptDirect(op hostOperands, poll func()) {
	var firstForeign Value
	var hasForeign bool
	op.visitValues(true, poll, func(v Value) bool {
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
		panic("ekuma: value belongs to another VM: " + foreignValueSummary(v))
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
	target.acceptDirect(singleOperand(x), nil)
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

func isNilErrorPointer(err error) bool {
	rv := reflect.ValueOf(err)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}

func (vm *VM) validateError(err error, poll func(), maxNodes int, collectSyntax bool) (firstScript *ScriptError, firstSyntax *SyntaxError, firstForeign Value, hasForeign, completed bool) {
	if err == nil {
		return nil, nil, Value{}, false, true
	}
	completed = visitErrorTree(err, poll, maxNodes, func(cur error) {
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
		if collectSyntax && firstSyntax == nil {
			if sy := syntaxErrorOf(cur); sy != nil {
				firstSyntax = sy
			}
		}
	})
	return firstScript, firstSyntax, firstForeign, hasForeign, completed
}

func enterPromiseSettle(ctx context.Context, r *PromiseResolver, x any, reject bool, f func(vm *VM, cx *engine.ExecutionContext, firstScript *ScriptError) error) error {
	var target *VM
	var xErr error
	var isErr bool
	if reject {
		xErr, isErr = x.(error)
	}
	var firstScript *ScriptError
	var firstForeign Value
	var hasForeign bool
	completed := true
	defer func() {
		if p := recover(); p != nil {
			if isErr {
				if hasForeign {
					target.poisonRunningForeign(firstForeign)
				}
				if !isNilErrorPointer(xErr) {
					target.poisonRunningForeignError(xErr)
				}
			} else {
				target.poisonRunningForeignAny(x)
			}
			panic(p)
		}
	}()
	if r == nil || r.realm == nil || r.realm.vm == nil || r.realm.cx == nil || (!r.settled && r.c == nil) {
		panic("ekuma: uninitialized PromiseResolver")
	}
	target = r.realm.vm
	target.initIfNeeded()
	target.resume()
	if isErr {
		if isNilErrorPointer(xErr) {
			panic("ekuma: PromiseResolver.Reject: nil error")
		}
		preScanLimit := maxUnpolledErrorNodes
		if ctx != nil && ctx.Err() != nil {
			preScanLimit = maxPoisonErrorNodes
		}
		firstScript, _, firstForeign, hasForeign, completed = target.validateError(xErr, nil, preScanLimit, false)
		if completed && hasForeign {
			target.checkDirectForeign(firstForeign)
		}
	} else {
		target.acceptDirect(singleOperand(x), nil)
	}
	_, err := target.run(ctx, r.realm.cx, func() (storage.Value, error) {
		if isErr && !completed {
			firstScript, _, firstForeign, hasForeign, completed = target.validateError(xErr, target.pollInterrupt, 0, false)
			if hasForeign {
				target.checkDirectForeign(firstForeign)
			}
		}
		return storage.Undefined, f(target, r.realm.cx, firstScript)
	})
	if err != nil && isErr && !completed {
		target.poisonRunningForeignError(xErr)
	}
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
			firstOwner.acceptDirect(op, nil)
		}
		return Value{}, &ValueError{
			Method: method,
			Type:   v.Type(),
		}
	}
	host.e.ResumeInterruption()
	if v.value.IsSymbol() || (kind == valueReceiverFunction && v.Type() != TypeFunction) {
		host.acceptDirect(op, nil)
		return Value{}, &ValueError{
			Method: method,
			Type:   v.Type(),
		}
	}
	host.resume()
	host.acceptDirect(op, nil)
	cx := v.resultContext(host.hostContext())
	return host.run(ctx, cx, func() (storage.Value, error) {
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
	firstScript, _, firstForeign, hasForeign, _ := vm.validateError(err, vm.pollInterrupt, 0, false)
	singleOperand(res).visitValues(true, vm.pollInterrupt, func(v Value) bool {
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
	firstScript, firstSyntax, firstForeign, hasForeign, _ := vm.validateError(err, vm.pollInterrupt, 0, true)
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
	vm.acceptDirect(singleOperand(props), vm.pollInterrupt)
	var state valueOfState
	return vm.mapProperties(cx, props, &state)
}
