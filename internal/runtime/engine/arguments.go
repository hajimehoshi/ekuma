// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

// minShrinkArgumentsParams is the minimum capacity of argumentsMap.params above which
// unmapArgument shrinks or sparsifies the parameter slice.
const minShrinkArgumentsParams = 64

// argumentsMap is the parameter map of a mapped arguments object.
type argumentsMap struct {
	// params holds, by index, the storage of the parameter that the index property is mapped to,
	// or nil for a property that is not mapped. The slot of a mapped property holds undefined, so
	// that it does not keep a value alive that the parameter no longer has.
	// Once params becomes heavily sparse, live entries move to sparse and params becomes nil.
	//ekuma:retention-policy fixed-size parameter map slice; entries nilled on unmap and migrated to sparse PeakMap when sparse
	params []*heap.Upvalue
	// sparse holds mapped parameters after params is released due to sparsity.
	sparse poll.PeakMap[uint32, *heap.Upvalue]
	// remaining is the number of live mapped parameters in params or sparse.
	remaining int
}

// forwardedArguments returns the arguments object shared by forwarding calls in the running frame.
func (cx *ExecutionContext) forwardedArguments(argsReg int32) heap.Value {
	fr := cx.frames.top()
	regs := cx.frameRegs(fr)
	if regs[argsReg].IsUndefined() {
		// Only functions with a simple parameter list forward their arguments.
		regs[argsReg] = heap.RawObjectValue(cx.newArguments(fr, !fr.fp.Strict()))
		if fr.gen != nil {
			fr.gen.extra = nil
		}
	}
	return regs[argsReg]
}

// newArguments returns the arguments object of the frame fr.
// A mapped object links the indices below both the argument count and the parameter count to the parameters.
func (cx *ExecutionContext) newArguments(fr *frame, mapped bool) *heap.Object {
	cx.Intrinsic(heap.IntrinsicArrayPrototypeValues)
	n := min(fr.argc, fr.fp.Nparams())
	args := cx.frameRegs(fr)[:n]
	extra := cx.extraArgs(fr)
	if !mapped {
		o := heap.RealmNewArgumentsObject(cx.realmPart, fr.argc, args, extra)
		if heap.RealmStrictCallee(&cx.realm.realmPart).IsUndefined() {
			// An accessor pair is never changed in place, so the objects share it.
			throwTypeError := cx.Intrinsic(heap.IntrinsicThrowTypeError)
			heap.RealmSetStrictCallee(&cx.realm.realmPart, heap.NewAccessor(throwTypeError, throwTypeError))
		}
		heap.SpaceAdd(cx.space, o, cx.Key(heap.KeyCallee), heap.RealmStrictCallee(&cx.realm.realmPart), heap.FlagAccessor)
		return o
	}
	if n == 0 {
		o := heap.RealmNewArgumentsObject(cx.realmPart, fr.argc, nil, extra)
		heap.SpaceAdd(cx.space, o, cx.Key(heap.KeyCallee), heap.RawObjectValue(fr.cl), heap.FlagsHidden)
		return o
	}
	shadowed := fr.fp.ShadowedParams
	shadowedCount := 0
	for i := range min(n, len(shadowed)) {
		cx.PollAt(int64(i))
		if shadowed[i] {
			shadowedCount++
		}
	}
	cx.FinishPollAt(int64(min(n, len(shadowed))))
	unmapped := len(extra) + shadowedCount
	mappedCount := n - shadowedCount
	// Avoid allocating dense elems when all arguments are mapped or dense storage would be
	// mostly holes.
	const argumentsSparsifyFactor = 16
	sparseAll := unmapped == 0 || unmapped*argumentsSparsifyFactor <= fr.argc
	var o *heap.Object
	if sparseAll {
		o = heap.RealmNewArgumentsObject(cx.realmPart, fr.argc, nil, nil)
	} else {
		o = heap.RealmNewArgumentsObject(cx.realmPart, fr.argc, args, extra)
	}
	if mappedCount > 0 {
		m := &argumentsMap{}
		useSparse := n > minShrinkArgumentsParams && mappedCount <= n/4
		if useSparse {
			poll.BeforeAllocFor[struct {
				key uint32
				val *heap.Upvalue
			}](cx, mappedCount)
		} else {
			m.params = poll.MakeSlice[*heap.Upvalue](cx, n)
		}
		cx.captureMappedParams(fr, n, shadowed, mappedCount, m, useSparse)
		heap.ObjectSetExtState(o, m)
	}
	for i := range n {
		cx.PollAt(int64(i))
		if i < len(shadowed) && shadowed[i] {
			if sparseAll {
				heap.SpaceAdd(cx.space, o, heap.RealmIndexName(cx.realmPart, uint32(i)), args[i], heap.FlagsData)
			}
			continue
		}
		heap.RealmAddMappedElement(cx.realmPart, o, uint32(i))
	}
	cx.FinishPollAt(int64(n))
	if sparseAll {
		for i, v := range extra {
			cx.PollAt(int64(i))
			heap.SpaceAdd(cx.space, o, heap.RealmIndexName(cx.realmPart, uint32(n+i)), v, heap.FlagsData)
		}
		cx.FinishPollAt(int64(len(extra)))
	}
	heap.SpaceAdd(cx.space, o, cx.Key(heap.KeyCallee), heap.RawObjectValue(fr.cl), heap.FlagsHidden)
	return o
}

// mappedParam returns the storage of the parameter that the index property i of o is mapped to,
// or nil when o is not an arguments object that maps i.
func mappedParam(o *heap.Object, i uint32) *heap.Upvalue {
	if heap.ObjectClass(o) != heap.ClassArguments {
		return nil
	}
	m, _ := heap.ObjectExtState(o).(*argumentsMap)
	if m == nil {
		return nil
	}
	if m.params != nil {
		if int64(i) >= int64(len(m.params)) {
			return nil
		}
		return m.params[i]
	}
	return m.sparse.At(i)
}

// unmapArgument removes the parameter mapping for index i of o and releases or shrinks the
// parameter map once it is no longer needed.
func (cx *ExecutionContext) unmapArgument(o *heap.Object, m *argumentsMap, i uint32) {
	if m.params == nil {
		m.sparse.Delete(i)
		m.remaining--
		if m.remaining == 0 {
			m.sparse.Reset()
			heap.ObjectSetExtState(o, nil)
			return
		}
		m.sparse.ShrinkIfNeeded(cx, minShrinkArgumentsParams)
		return
	}
	m.params[i] = nil
	m.remaining--
	if m.remaining == 0 {
		m.params = nil
		heap.ObjectSetExtState(o, nil)
		return
	}
	if int64(i) == int64(len(m.params)-1) {
		n := len(m.params) - 1
		for n > 0 && m.params[n-1] == nil {
			cx.PollAt(int64(len(m.params) - n))
			n--
		}
		cx.FinishPollAt(int64(len(m.params) - n))
		m.params = m.params[:n]
		m.params = poll.ShrinkSlice(cx, m.params, minShrinkArgumentsParams)
	}
	if cap(m.params) > minShrinkArgumentsParams && m.remaining <= cap(m.params)/4 {
		cx.sparsifyArgumentsMap(m)
	}
}

// sparsifyArgumentsMap moves live parameter mappings from m.params into m.sparse so the
// oversized m.params backing slice can be collected.
func (cx *ExecutionContext) sparsifyArgumentsMap(m *argumentsMap) {
	poll.BeforeAllocFor[struct {
		key uint32
		val *heap.Upvalue
	}](cx, m.remaining)
	var sparse poll.PeakMap[uint32, *heap.Upvalue]
	for idx, u := range m.params {
		cx.PollAt(int64(idx))
		if u != nil {
			sparse.Set(uint32(idx), u)
		}
	}
	cx.FinishPollAt(int64(len(m.params)))
	m.sparse = sparse
	m.params = nil
}

// defineMappedArgument implements [[DefineOwnProperty]] of an arguments exotic object
// for the index i, which is mapped to the parameter u.
func (cx *ExecutionContext) defineMappedArgument(o *heap.Object, i uint32, u *heap.Upvalue, d heap.PropDesc) bool {
	m := heap.ObjectExtState(o).(*argumentsMap)
	readOnly := d.HasWritable() && !d.Writable()
	if d.IsData() && !d.HasValue() && readOnly {
		d.SetValue(u.Get())
	}
	if !cx.defineOrdinaryOwnProperty(o, heap.IndexKey(i), d) {
		return false
	}
	if d.IsAccessor() {
		cx.unmapArgument(o, m, i)
		return true
	}
	if d.HasValue() {
		u.Set(d.Value())
	}
	if readOnly {
		cx.unmapArgument(o, m, i)
		return true
	}
	p, ok := heap.ObjectShape(o).Lookup(heap.RealmIndexName(cx.realmPart, i))
	if validateExec && !ok {
		panic("engine: mapped argument missing from shape")
	}
	heap.ObjectStoreMapped(o, p, heap.Undefined)
	return true
}

// deleteMappedArgument implements [[Delete]] of an arguments exotic object for the index i,
// which is mapped to a parameter.
func (cx *ExecutionContext) deleteMappedArgument(o *heap.Object, i uint32) bool {
	key := heap.RealmIndexName(cx.realmPart, i)
	p, ok := heap.ObjectShape(o).Lookup(key)
	if validateExec && !ok {
		panic("engine: mapped argument missing from shape")
	}
	if p.Flags()&heap.FlagConfigurable == 0 {
		return false
	}
	heap.SpaceRemove(cx.space, o, key)
	m := heap.ObjectExtState(o).(*argumentsMap)
	cx.unmapArgument(o, m, i)
	heap.RealmMaybeSparsifyElems(cx.realmPart, o)
	return true
}
