// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

// arrayIterCache is what [SpaceArrayIterationUnmodified] found for arrays with the initial shape.
type arrayIterCache struct {
	// iterRef and nextRef point to the live data slots for iteration at epoch, or are both nil.
	// The interpreter reads these slots without modifying them.
	iterRef *Value
	nextRef *Value

	// epoch is the value of [SpaceProtoEpoch] at which the slots were found.
	epoch   uint64
	checked bool
	// noReturn reports whether array iterators had no return method at epoch.
	noReturn bool

	// forInEpoch is the value of [SpaceProtoEpoch] at which forInPlain was checked.
	forInEpoch   uint64
	forInChecked bool
	forInPlain   bool
}

// hasOriginalMethods reports whether the cached slots still hold the original iterator methods.
func (c *arrayIterCache) hasOriginalMethods(r *RealmPart) bool {
	// Existing data slots can change value while the epoch stays the same.
	return c.iterRef != nil && c.iterRef.o == r.intrinsics[IntrinsicArrayPrototypeValues] &&
		c.nextRef.o == r.intrinsics[IntrinsicArrayIteratorPrototypeNext]
}

// RealmArrayIterEpoch returns the prototype epoch at which the cached array iterator slots were recorded.
func RealmArrayIterEpoch(r *RealmPart) uint64 {
	return r.arrayIter.epoch
}

// RealmArrayIterValues returns the current object in the cached %Array.prototype%[@@iterator] slot,
// or nil when no slot is cached.
func RealmArrayIterValues(r *RealmPart) *Object {
	if r.arrayIter.iterRef == nil {
		return nil
	}
	return r.arrayIter.iterRef.o
}

// RealmArrayIterNext returns the current object in the cached %ArrayIteratorPrototype%.next slot.
// The caller must have checked that [RealmArrayIterValues] is non-nil.
func RealmArrayIterNext(r *RealmPart) *Object {
	return r.arrayIter.nextRef.o
}

// RealmArrayIterFastNoReturn reports whether the cached array iterator state for r is current at epoch
// and has no return method.
func RealmArrayIterFastNoReturn(r *RealmPart, epoch uint64) bool {
	c := &r.arrayIter
	return c.epoch == epoch && c.noReturn
}

// RealmArrayForInFast reports whether arrays with the initial shape have no enumerable
// prototype properties or indexed prototype elements at epoch.
func RealmArrayForInFast(r *RealmPart, epoch uint64) bool {
	c := &r.arrayIter
	return c.forInEpoch == epoch && c.forInPlain && !r.protoElemsDirty
}

// SpaceArrayForInPlain reports whether arrays with the initial shape have no enumerable
// prototype properties or indexed prototype elements.
func SpaceArrayForInPlain(sp *Space, r *RealmPart) bool {
	c := &r.arrayIter
	if c.forInEpoch != sp.protoEpoch || !c.forInChecked {
		plain := true
		var i int64
		for p := r.intrinsics[IntrinsicArrayPrototype]; p != nil; i, p = i+1, p.shape.proto {
			PollerPollAtIndex(&sp.Poller, i)
			sp.markPrototype(p)
			if p.class == ClassProxy || p.class == ClassModuleNamespace ||
				(p.flags&objExotic != 0 && !ObjectIsLazyPrototype(p)) ||
				(p.class == ClassString && len(ObjectRawString(ObjectExtState(p).(*Object))) > 0) ||
				ObjectHasElement(p) || p.shape.HasEnumerableString() {
				plain = false
				i++
				break
			}
		}
		if i >= fastProtoWalkLimit {
			PollerFinishPollAt(&sp.Poller, i)
		}
		c.forInPlain = plain
		c.forInChecked = true
		c.forInEpoch = sp.protoEpoch
	}
	return c.forInPlain && !sp.protoElemsDirty
}

// RealmArrayIterationPlain reports whether o uses the original array values and next methods.
// Reading an element can still invoke a getter.
func RealmArrayIterationPlain(r *RealmPart, o *Object) bool {
	plain := o.shape == r.shapes.array && SpaceArrayIterationUnmodified(r.Space, r)
	if ValidateExec && plain {
		RealmCheckPlainArrayIteration(r, o)
	}
	return plain
}

// uninitializedArrayIterNext is the zero Value pointed to by arrayIterCache.nextRef while
// %ArrayIteratorPrototype% has not been initialized yet (so IntrinsicArrayIteratorPrototypeNext
// is also nil). Once %ArrayIteratorPrototype% initializes, the intrinsic becomes non-nil and
// cached pointer comparisons fail immediately.
var uninitializedArrayIterNext Value

// clearEpochRealmCaches clears per-realm cached slots and shapes that are stale for the current
// prototype epoch without polling.
func (r *RealmPart) clearEpochRealmCaches() {
	epoch := r.Space.protoEpoch
	if r.arrayIter.epoch != epoch {
		r.arrayIter.iterRef = nil
		r.arrayIter.nextRef = nil
		r.arrayIter.checked = false
		r.arrayIter.noReturn = false
	}
	if r.arrayCtor.epoch != epoch {
		r.arrayCtor = arrayCtorCache{}
	}
	if r.regExpOriginals.checked && r.regExpOriginals.epoch != epoch {
		//ekuma:bounded-bulk clears fixed-size RegExp intrinsic data table
		clear(r.regExpOriginals.data)
		r.regExpOriginals.data = r.regExpOriginals.data[:0]
		r.regExpOriginals.checked = false
		r.regExpOriginals.found = false
	}
}

// pruneRealmCaches clears stale or foreign-realm entries from per-realm caches.
func (r *RealmPart) pruneRealmCaches() {
	r.clearEpochRealmCaches()
	if r.arrayCtor.protoShape != nil && !r.canCacheShape(&r.Poller, r.arrayCtor.protoShape) ||
		r.arrayCtor.ctorShape != nil && !r.canCacheShape(&r.Poller, r.arrayCtor.ctorShape) {
		r.arrayCtor = arrayCtorCache{}
	}
}

// SpaceArrayIterationUnmodified reports whether %Array.prototype%[@@iterator] and
// %ArrayIteratorPrototype%.next are the original functions.
func SpaceArrayIterationUnmodified(sp *Space, r *RealmPart) bool {
	c := &r.arrayIter
	if c.epoch != sp.protoEpoch || !c.checked {
		arrayProto := r.intrinsics[IntrinsicArrayPrototype]
		arrayIterProto := r.intrinsics[IntrinsicArrayIteratorPrototype]
		c.iterRef, c.nextRef = nil, nil
		var iterRef, nextRef *Value
		if ObjectIsLazyPrototype(arrayProto) {
			sp.markPrototype(arrayProto)
			iterRef = &uninitializedArrayIterNext
		} else if iter := RealmLookupDataSlot(r, arrayProto, sp.WellKnownSymbol(SymbolIterator)); iter.holder != nil && r.intrinsics[IntrinsicArrayPrototypeValues] != nil && r.canCacheObject(&sp.Poller, iter.holder) {
			iterRef = iter.holder.slotAt(int(iter.slot))
		}
		if arrayIterProto == nil {
			if iterRef != nil {
				nextRef = &uninitializedArrayIterNext
			}
			c.noReturn = SpaceNoArrayIteratorReturn(sp, r.intrinsics[IntrinsicObjectPrototype])
		} else {
			if next := RealmLookupDataSlot(r, arrayIterProto, sp.Key(KeyNext)); next.holder != nil && iterRef != nil && r.canCacheObject(&sp.Poller, next.holder) {
				nextRef = next.holder.slotAt(int(next.slot))
			} else {
				iterRef = nil
			}
			c.noReturn = SpaceNoArrayIteratorReturn(sp, arrayIterProto)
		}
		if iterRef != nil && nextRef != nil &&
			iterRef.o == r.intrinsics[IntrinsicArrayPrototypeValues] &&
			nextRef.o == r.intrinsics[IntrinsicArrayIteratorPrototypeNext] {
			c.iterRef, c.nextRef = iterRef, nextRef
		}
		c.checked = true
		c.epoch = sp.protoEpoch
	}
	if ValidateExec {
		r.checkArrayIteration()
	}
	if !c.hasOriginalMethods(r) {
		c.iterRef, c.nextRef = nil, nil
		return false
	}
	return true
}

// SpaceNoArrayIteratorReturn reports whether array iterators have no return method, which closing
// one calls. The prototypes that it looks at count as prototypes from then on, so that adding a
// property to one advances [SpaceProtoEpoch].
func SpaceNoArrayIteratorReturn(sp *Space, proto *Object) bool {
	key := sp.Key(KeyReturn)
	var i int64
	for p := proto; p != nil; i, p = i+1, p.shape.proto {
		PollerPollAtIndex(&sp.Poller, i)
		sp.markPrototype(p)
		if _, ok := p.getOwn(key); ok || p.flags&objExotic != 0 && !ObjectIsLazyPrototype(p) {
			if i >= fastProtoWalkLimit {
				PollerFinishPollAt(&sp.Poller, i+1)
			}
			return false
		}
	}
	if i >= fastProtoWalkLimit {
		PollerFinishPollAt(&sp.Poller, i)
	}
	return true
}

// SpacePairDestructuringPlain reports whether destructuring a new array of two elements into two
// bindings runs nothing that JavaScript could observe.
func SpacePairDestructuringPlain(sp *Space, r *RealmPart) bool {
	return SpaceArrayIterationUnmodified(sp, r) && r.arrayIter.noReturn
}
