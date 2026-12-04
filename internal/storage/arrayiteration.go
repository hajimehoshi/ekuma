// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

// arrayIterCache is what [Space.ArrayIterationUnmodified] found for arrays with the initial shape.
type arrayIterCache struct {
	// IterRef and NextRef point to the live data slots for iteration at Epoch, or are both nil.
	// The interpreter reads these slots without modifying them.
	IterRef *Value
	NextRef *Value

	// Epoch is the value of [Space.ProtoEpoch] at which the slots were found.
	Epoch   uint32
	checked bool
	// NoReturn reports whether array iterators had no return method at Epoch.
	NoReturn bool
}

// hasOriginalMethods reports whether the cached slots still hold the original iterator methods.
func (c *arrayIterCache) hasOriginalMethods(r *RealmPart) bool {
	// Existing data slots can change value while the epoch stays the same.
	return c.IterRef != nil && c.IterRef.O == r.Intrinsics[IntrinsicArrayPrototypeValues] &&
		c.NextRef.O == r.Intrinsics[IntrinsicArrayIteratorPrototypeNext]
}

// ArrayIterationPlain reports whether o uses the original array values and next methods.
// Reading an element can still invoke a getter.
func (r *RealmPart) ArrayIterationPlain(o *Object) bool {
	if ValidateExec {
		r.CheckPlainArrayIteration(o)
	}
	return o.shape == r.Shapes.Array && r.ArrayIterationUnmodified(r)
}

// uninitializedArrayIterNext is the zero Value pointed to by arrayIterCache.NextRef while
// %ArrayIteratorPrototype% has not been initialized yet (so IntrinsicArrayIteratorPrototypeNext
// is also nil). Once %ArrayIteratorPrototype% initializes, the intrinsic becomes non-nil and
// cached pointer comparisons fail immediately.
var uninitializedArrayIterNext Value

// ArrayIterationUnmodified reports whether %Array.prototype%[@@iterator] and
// %ArrayIteratorPrototype%.next are the original functions.
func (sp *Space) ArrayIterationUnmodified(r *RealmPart) bool {
	c := &r.ArrayIter
	if c.Epoch != sp.ProtoEpoch || !c.checked {
		arrayProto := r.Intrinsics[IntrinsicArrayPrototype]
		arrayIterProto := r.Intrinsics[IntrinsicArrayIteratorPrototype]
		c.IterRef, c.NextRef = nil, nil
		if arrayProto.IsLazyPrototype() {
			sp.markPrototype(arrayProto)
			c.IterRef = &uninitializedArrayIterNext
		} else if iter := r.LookupDataSlot(arrayProto, sp.WellKnownSymbol(SymbolIterator)); iter.Holder != nil && r.Intrinsics[IntrinsicArrayPrototypeValues] != nil {
			c.IterRef = iter.Holder.slotAt(int(iter.slot))
		}
		if arrayIterProto == nil {
			if c.IterRef != nil {
				c.NextRef = &uninitializedArrayIterNext
			}
			c.NoReturn = sp.NoArrayIteratorReturn(r.Intrinsics[IntrinsicObjectPrototype])
		} else {
			if next := r.LookupDataSlot(arrayIterProto, sp.Key(KeyNext)); next.Holder != nil && c.IterRef != nil {
				c.NextRef = next.Holder.slotAt(int(next.slot))
			} else {
				c.IterRef = nil
			}
			c.NoReturn = sp.NoArrayIteratorReturn(arrayIterProto)
		}
		c.checked = true
		c.Epoch = sp.ProtoEpoch
	}
	if ValidateExec {
		r.checkArrayIteration()
	}
	return c.hasOriginalMethods(r)
}

// NoArrayIteratorReturn reports whether array iterators have no return method, which closing
// one calls. The prototypes that it looks at count as prototypes from then on, so that adding a
// property to one moves ProtoEpoch.
func (sp *Space) NoArrayIteratorReturn(proto *Object) bool {
	key := sp.Key(KeyReturn)
	for i, p := int64(0), proto; p != nil; i, p = i+1, p.shape.Proto {
		sp.PollAtIndex(i)
		sp.markPrototype(p)
		if _, ok := p.getOwn(key); ok || p.flags&ObjExotic != 0 && !p.IsLazyPrototype() {
			return false
		}
	}
	return true
}

// PairDestructuringPlain reports whether destructuring a new array of two elements into two
// bindings runs nothing that JavaScript could observe.
func (sp *Space) PairDestructuringPlain(r *RealmPart) bool {
	return sp.ArrayIterationUnmodified(r) && r.ArrayIter.NoReturn
}
