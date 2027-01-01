// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"math"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Property attributes.
const (
	FlagEnumerable uint8 = 1 << iota
	FlagWritable
	FlagConfigurable
	FlagAccessor

	FlagsData   = FlagEnumerable | FlagWritable | FlagConfigurable
	FlagsHidden = FlagWritable | FlagConfigurable
)

var pendingGlobalMarker = NewMarker(nil)

// pendingGlobal returns a marker value for an uninitialized global property of family.
func pendingGlobal(family BuiltinFamily) Value {
	return Value{
		n: float64(family),
		o: pendingGlobalMarker,
	}
}

// ValueIsPendingGlobal reports whether v marks an uninitialized global property.
func ValueIsPendingGlobal(v Value) bool {
	return v.o == pendingGlobalMarker
}

// ValuePendingGlobalFamily returns the built-in family of a pending global marker.
func ValuePendingGlobalFamily(v Value) BuiltinFamily {
	return BuiltinFamily(v.n)
}

// RealmReserveGlobal creates the global property key before its value is available.
func RealmReserveGlobal(r *RealmPart, key *Object, family BuiltinFamily) {
	spaceAddMode(r.Space, poll.Noop{}, r.global, key, pendingGlobal(family), FlagsHidden)
}

// RealmFillPendingGlobal supplies the value of the global property key if it is still pending.
func RealmFillPendingGlobal(r *RealmPart, key *Object, v Value) {
	g := r.global
	if p, ok := g.shape.Lookup(key); ok {
		if ObjectIsPendingGlobalSlot(g, p) {
			*g.slotAt(int(p.slot)) = v
		}
		return
	}
	if spec, id, ok := RealmPendingBuiltinGlobal(r, key); ok {
		RealmClearPendingGlobal(r, id)
		spaceAddMode(r.Space, poll.Noop{}, g, key, v, spec.Flags)
	}
}

// ObjectIsPendingGlobalSlot reports whether p is an uninitialized global property of o.
func ObjectIsPendingGlobalSlot(o *Object, p Prop) bool {
	return o.flags&objPackedNumSlots == 0 && ValueIsPendingGlobal(*o.slotAt(int(p.slot)))
}

// getOwn returns the own named property key of o.
func (o *Object) getOwn(key *Object) (Prop, bool) {
	return o.shape.Lookup(key)
}

// SpaceAdd gives o the new own property key. The caller has checked that o has no such property.
func SpaceAdd(sp *Space, o *Object, key *Object, val Value, flags uint8) {
	spaceAddMode(sp, &sp.Poller, o, key, val, flags)
}

// SpaceAddUnpolled is [SpaceAdd] without polling for interruptions.
func SpaceAddUnpolled(sp *Space, o *Object, key *Object, val Value, flags uint8) {
	spaceAddMode(sp, poll.Noop{}, o, key, val, flags)
}

func spaceAddMode[P poll.Mode](sp *Space, p P, o *Object, key *Object, val Value, flags uint8) {
	if ValidateExec && ObjectIsLazyPrototype(o) && key.class != ClassPrivateName {
		panic("storage: property addition on an uninitialized lazy prototype")
	}
	if o.flags&objPackedNumSlots != 0 {
		o.unpackNumSlots()
	}
	o.ensureArraySlotMeta()
	old := o.shape
	oldCount := old.count
	s := old
	if !s.private && (s.count >= PrivateShapeThreshold || sp.builtins.building) {
		s = privateCopyMode(s, p)
		o.shape = s
		if sp.builtins.building {
			sp.builtins.objects = append(sp.builtins.objects, o)
		}
	}
	if s.private {
		if poll.Enabled[P]() && !sp.builtins.building {
			poll.BeforeAllocFor[struct {
				key   *Object
				value Prop
			}](p, 1)
			if len(s.order) == cap(s.order) {
				poll.BeforeAllocFor[*Object](p, max(1, cap(s.order)*2))
			}
			if ObjectSlotCount(o) == o.slotRoom() {
				poll.BeforeAllocFor[Value](p, max(1, o.slotRoom()*2))
			}
		}
		// Growing the slots moves the addresses held by global variable caches, which
		// rely on the shape.
		if s.renewOnAdd || ObjectSlotCount(o) == o.slotRoom() {
			s = handOverMode(s, p)
			o.shape = s
		}
		s.table[key] = Prop{
			slot:  int32(len(s.order)),
			flags: flags,
		}
		s.order = append(s.order, key)
		s.count++
		if !s.hasLargeIndex && isLargeIndexKey(key) {
			s.hasLargeIndex = true
		}
	} else {
		if poll.Enabled[P]() && !sp.builtins.building && ObjectSlotCount(o) == o.slotRoom() {
			poll.BeforeAllocFor[Value](p, max(1, o.slotRoom()*2))
		}
		o.shape = shapeWithMode(s, p, key, flags)
	}
	oldSlots := o.slots
	appendSlotMode(o, p, val)
	if oldSlots != nil && o.slots != oldSlots && (o.flags&objIsProto != 0 || o.pinned&pinnedGlobalSlots != 0) {
		sp.crossRealmProtoEpoch++
	}
	if sp.sparseIndices.count != 0 {
		if sp.builtins.building {
			sparseIndexCacheAdd(&sp.sparseIndices, poll.Noop{}, old, oldCount, o.shape, key)
		} else {
			sparseIndexCacheAdd(&sp.sparseIndices, p, old, oldCount, o.shape, key)
		}
	}
	if sp.largeIndices.count != 0 {
		if sp.builtins.building {
			largeIndexCacheAdd(&sp.largeIndices, poll.Noop{}, old, oldCount, o.shape, key)
		} else {
			largeIndexCacheAdd(&sp.largeIndices, p, old, oldCount, o.shape, key)
		}
	}
	sp.touchProto(o)
}

// Define creates or replaces the own named property key of o with the given attributes,
// without any of the checks of the JavaScript operations. An object of
// ExecutionContext.NewLazyObject or a lazy prototype must be initialized already.
func (r *RealmPart) Define(o *Object, key *Object, val Value, flags uint8) {
	defineMode(r, poll.Noop{}, o, key, val, flags)
}

func defineMode[P poll.Mode](r *RealmPart, poller P, o *Object, key *Object, val Value, flags uint8) {
	if ValidateExec && (o.class == ClassLazy || ObjectIsLazyPrototype(o)) {
		panic("storage: property definition on an uninitialized lazy object")
	}
	if o.flags&objExotic != 0 && ObjectFn(o) != nil {
		realmMaterialize(r, poll.Noop{}, o)
	}
	if o.pinned&pinnedGlobalSlots != 0 {
		if or := ObjectCreationRealm(o); or != nil && o == or.global {
			if _, id, ok := RealmPendingBuiltinGlobal(or, key); ok {
				RealmClearPendingGlobal(or, id)
			}
		}
	}
	p, ok := o.shape.Lookup(key)
	if !ok {
		spaceAddMode(r.Space, poller, o, key, val, flags)
		return
	}
	if p.flags != flags {
		setFlagsMode(r.Space, poller, o, key, p, flags)
	}
	o.writeSlot(int(p.slot), val)
	r.touchProto(o)
}

// DefineAccessor creates or replaces the own accessor property key of o with the given
// attributes. getter and setter may be nil.
func (r *RealmPart) DefineAccessor(o *Object, key *Object, getter, setter *Object, flags uint8) {
	r.Define(o, key, NewAccessor(getter, setter), flags|FlagAccessor)
}

// setFlags changes the attributes of the existing own property key of o.
func (sp *Space) setFlags(o *Object, key *Object, p Prop, flags uint8) {
	setFlagsMode(sp, &sp.Poller, o, key, p, flags)
}

func setFlagsMode[P poll.Mode](sp *Space, poller P, o *Object, key *Object, p Prop, flags uint8) {
	// An inline cache may remember the shape, so the changed layout needs another one.
	objectRenewShapeMode(o, poller)
	o.shape.table[key] = Prop{
		slot:  p.slot,
		flags: flags,
	}
	sp.touchProto(o)
}

// RealmReplaceOwn stores the value and attributes of the existing own property k of o.
func RealmReplaceOwn(r *RealmPart, o *Object, k PropKey, val Value, flags uint8) {
	name := k.key
	if name == nil {
		if ObjectHasElementAt(o, k.idx) {
			if flags == FlagsData {
				o.storeElem(k.idx, val)
				return
			}
			// The property no longer fits in elems.
			o.ownElems()
			o.valueElems()[k.idx] = Hole
			o.flags |= objSparse
			SpaceAdd(r.Space, o, RealmIndexName(r, k.idx), val, flags)
			r.maybeSparsifyElems(o)
			return
		}
		name = RealmIndexName(r, k.idx)
	}
	defineMode(r, &r.Poller, o, name, val, flags)
}

// removeFromPrivate deletes the own named property key of o, which must exist, from the private
// shape of o. The new shape takes over the storage of the old one, which only o has.
func (sp *Space) removeFromPrivate(o *Object, key *Object) {
	o.ensureArraySlotMeta()
	old := o.shape
	s := handOverMode(old, &sp.Poller)
	o.shape = s
	s.count--
	i := s.table[key].slot
	delete(s.table, key)
	s.order[i] = nil
	o.writeSlot(int(i), Value{})
	// Trailing deleted slots go at once, and the others once they outnumber the keys, which
	// bounds the cost of compacting by that of the deletions.
	n := len(s.order)
	var steps int64
	for n > 0 && s.order[n-1] == nil {
		PollerPollAtIndex(&sp.Poller, steps)
		steps++
		n--
	}
	PollerFinishPollAt(&sp.Poller, steps)
	s.order = s.order[:n]
	o.truncateSlots(&sp.Poller, n)
	if n-int(s.count) > int(s.count) {
		o.compact(&o.shape.space.Poller)
	}
	oldSlots := o.slots
	o.shrinkPrivate()
	if oldSlots != nil && o.slots != oldSlots && (o.flags&objIsProto != 0 || o.pinned&pinnedGlobalSlots != 0) {
		sp.crossRealmProtoEpoch++
	}
	if sp.sparseIndices.count != 0 && sp.sparseIndices.remove(old, s, key) {
		o.clearSparse()
	}
	if sp.largeIndices.count != 0 {
		sp.largeIndices.remove(old, s, key)
	}
	sp.touchProto(o)
}

type namedLookupKind uint8

const (
	LookupAbsent      namedLookupKind = iota // The chain ended. A miss or property addition can be cached.
	LookupSlot                               // A slot supplies the value or accessor.
	LookupLength                             // The implicit length of an array or string has no slot.
	LookupNumericMiss                        // A typed array answers undefined on reads and handles stores itself.
	LookupDelegate                           // The holder must perform each operation.
)

type NamedLookup struct {
	kind   namedLookupKind
	holder *Object
	prop   Prop
}

func (r NamedLookup) Kind() namedLookupKind { return r.kind }
func (r NamedLookup) Holder() *Object       { return r.holder }
func (r NamedLookup) Prop() Prop            { return r.prop }

func (r NamedLookup) Length(poller poll.Poller, receiver Value) Value {
	if r.holder.kind == KindString {
		return Number(float64(receiver.StringLength(poller)))
	}
	return Number(float64(r.holder.length))
}

// RealmLookup finds the named property key on o and its prototype chain. A string inherits from the
// String.prototype of r.
func RealmLookup(r *RealmPart, o *Object, key *Object) NamedLookup {
	if o != nil && o.kind == KindString {
		if key == r.Key(KeyLength) {
			return NamedLookup{
				kind:   LookupLength,
				holder: o,
			}
		}
		o = RealmIntrinsic(r, IntrinsicStringPrototype)
	}
	var i int64
	for h := o; h != nil; i, h = i+1, h.shape.proto {
		PollerPollAtIndex(&r.Space.Poller, i)
		switch h.shape.family {
		case DelegatedRoot:
			if ObjectIsLazyPrototype(h) && h == h.shape.realm.intrinsics[IntrinsicObjectPrototype] && !IsObjectPrototypeKey(key) {
				continue
			}
			if i >= fastProtoWalkLimit {
				PollerFinishPollAt(&r.Space.Poller, i+1)
			}
			return NamedLookup{
				kind:   LookupDelegate,
				holder: h,
			}
		case ArrayRoot, primitiveStringRoot:
			if key == r.Key(KeyLength) {
				if i >= fastProtoWalkLimit {
					PollerFinishPollAt(&r.Space.Poller, i+1)
				}
				return NamedLookup{
					kind:   LookupLength,
					holder: h,
				}
			}
		case typedArrayRoot:
			if IsCanonicalNumericString(key) {
				if i >= fastProtoWalkLimit {
					PollerFinishPollAt(&r.Space.Poller, i+1)
				}
				return NamedLookup{
					kind:   LookupNumericMiss,
					holder: h,
				}
			}
		case LazyFunctionRoot:
			if SpaceIsLazyKey(r.Space, key) {
				if ObjectNeedsFunctionIntrinsics(h) {
					if i >= fastProtoWalkLimit {
						PollerFinishPollAt(&r.Space.Poller, i+1)
					}
					return NamedLookup{
						kind:   LookupDelegate,
						holder: h,
					}
				}
				RealmMaterialize(r, h)
			}
		}
		if p, ok := h.shape.Lookup(key); ok {
			if i >= fastProtoWalkLimit {
				PollerFinishPollAt(&r.Space.Poller, i+1)
			}
			return NamedLookup{
				kind:   LookupSlot,
				holder: h,
				prop:   p,
			}
		}
		if h.pinned&pinnedGlobalSlots != 0 && h == h.shape.realm.global {
			if _, _, ok := RealmPendingBuiltinGlobal(h.shape.realm, key); ok {
				if i >= fastProtoWalkLimit {
					PollerFinishPollAt(&r.Space.Poller, i+1)
				}
				return NamedLookup{
					kind:   LookupDelegate,
					holder: h,
				}
			}
		}
	}
	if i >= fastProtoWalkLimit {
		PollerFinishPollAt(&r.Space.Poller, i)
	}
	return NamedLookup{
		kind: LookupAbsent,
	}
}

// RealmReadNamedSlot reads p and returns its getter separately for the caller to invoke. It does not
// fill c for a pending global marker, which it returns, or for an inherited accessor without a
// getter, which reads as undefined. displaced reports whether filling c displaced an entry for a
// third distinct shape.
func RealmReadNamedSlot(r *RealmPart, start, holder *Object, p Prop, c *PropCache) (val Value, getter *Object, displaced bool) {
	if c != nil && !r.canCacheReadSlot(start, holder, p) {
		r.prunePropCache(c)
		if ValidateExec {
			r.CheckPropCache(c)
		}
		c = nil
	}
	if ValidateExec && c != nil && holder != start && !ObjectIsProto(holder) {
		panic("storage: cached property holder is not marked as a prototype")
	}
	val = holder.readSlot(int(p.slot))
	if ValueIsPendingGlobal(val) {
		return val, nil, false
	}
	if p.flags&FlagAccessor != 0 {
		// Objects of one shape can hold different own accessors, and replacing an own accessor
		// keeps the shape, so the cache of an own accessor remembers its slot, not its getter.
		if c != nil && holder == start {
			displaced = r.cacheOwnGetter(c, start.shape, p.slot, cacheWriteKeep)
		}
		g := ObjectAccessorAt(holder, p.slot).getter
		if g == nil {
			if c != nil && holder != start {
				r.prunePropCache(c)
				if ValidateExec {
					r.CheckPropCache(c)
				}
			}
			return Undefined, nil, displaced
		}
		if c != nil && holder != start {
			displaced = r.cacheGetter(c, start.shape, holder, g, cacheWriteKeep)
		}
		return Undefined, g, displaced
	}
	if c != nil {
		if holder == start {
			displaced = r.cacheOwn(c, start.shape, p.slot, cacheWriteKeep)
		} else {
			displaced = r.cacheProto(c, start.shape, holder, holder.slotAt(int(p.slot)), cacheWriteKeep)
		}
	}
	return val, nil, displaced
}

// RealmRefillNamedSlot reads p from holder and caches the result in c's primary entry.
// When rotate is true, the displaced entry is rotated through the second and polymorphic entries.
func RealmRefillNamedSlot(r *RealmPart, start, holder *Object, p Prop, c *PropCache, rotate bool) (val Value, getter *Object) {
	if c == nil {
		val, getter, _ = RealmReadNamedSlot(r, start, holder, p, nil)
		return val, getter
	}
	if !r.canCacheReadSlot(start, holder, p) {
		r.prunePropCache(c)
		if ValidateExec {
			r.CheckPropCache(c)
		}
		val, getter, _ = RealmReadNamedSlot(r, start, holder, p, nil)
		return val, getter
	}
	if rotate {
		val, getter, _ = RealmReadNamedSlot(r, start, holder, p, c)
		return val, getter
	}
	if ValidateExec && holder != start && !ObjectIsProto(holder) {
		panic("storage: cached property holder is not marked as a prototype")
	}
	val = holder.readSlot(int(p.slot))
	if ValueIsPendingGlobal(val) {
		return val, nil
	}
	if p.flags&FlagAccessor != 0 {
		if holder == start {
			r.cacheOwnGetter(c, start.shape, p.slot, cacheWriteReplace)
		}
		g := ObjectAccessorAt(holder, p.slot).getter
		if g == nil {
			if holder != start {
				r.prunePropCache(c)
				if ValidateExec {
					r.CheckPropCache(c)
				}
			}
			return Undefined, nil
		}
		if holder != start {
			r.cacheGetter(c, start.shape, holder, g, cacheWriteReplace)
		}
		return Undefined, g
	}
	if holder == start {
		r.cacheOwn(c, start.shape, p.slot, cacheWriteReplace)
	} else {
		r.cacheProto(c, start.shape, holder, holder.slotAt(int(p.slot)), cacheWriteReplace)
	}
	return val, nil
}

// dataSlot is the slot of a data property in the object that holds it.
type dataSlot struct {
	holder *Object
	slot   int32
}

func (d dataSlot) Holder() *Object { return d.holder }

// RealmLookupDataSlot returns the named data slot on o or its prototypes, or a zero slot
// if the lookup cannot establish one without running code.
func RealmLookupDataSlot(r *RealmPart, o, key *Object) dataSlot {
	l := RealmLookup(r, o, key)
	if l.kind != LookupSlot || l.prop.flags&FlagAccessor != 0 || ObjectIsPendingGlobalSlot(l.holder, l.prop) {
		return dataSlot{}
	}
	return dataSlot{
		holder: l.holder,
		slot:   l.prop.slot,
	}
}

// Value returns the current value of the slot.
func (d *dataSlot) Value() Value {
	return d.holder.readSlot(int(d.slot))
}

// ObjectTakeDataProperties gives the empty ordinary object dst the properties and elements of from, as
// creating them on dst one by one would, and reports whether it did. It does nothing when it
// reports false.
func ObjectTakeDataProperties(dst *Object, from *Object) bool {
	s := takenShape(dst, from)
	if s == nil {
		return false
	}
	if from.isPacked() {
		if !from.isPackedNums() {
			return false
		}
		nums := from.float64Elems()
		ns := int(s.count)
		if len(nums) > 0 {
			dst.packNums(appendSlice(&s.space.Poller, nil, nums))
		}
		dst.shape = s
		if from.flags&objPackedNumSlots != 0 {
			var tmp [4]Value
			from.copySlotsInto(tmp[:ns], ns)
			dst.fillSlots(tmp[:ns])
		} else {
			dst.fillSlots(from.slotsSlice()[:ns])
		}
		return true
	}
	fromElems := from.valueElems()
	if hasHole(&s.space.Poller, fromElems) {
		return false
	}
	// The keys of the elements come first, in index order, so the elements of dst are those of
	// from.
	ne := len(fromElems)
	ns := int(s.count)
	var packedBuf [4]Value
	var fromSlots []Value
	if from.flags&objPackedNumSlots != 0 {
		from.copySlotsInto(packedBuf[:ns], ns)
		fromSlots = packedBuf[:ns]
		if s.unpacked != nil {
			s = s.unpacked
		}
	} else {
		fromSlots = from.slotsSlice()[:ns]
	}
	if ne > 0 && ne <= MaxInlineObjectValues && dst.slotRoom() < ns {
		buf := poll.MakeSlice[Value](&s.space.Poller, ne+ns)
		copy(buf[:ne], fromElems)
		//ekuma:bounded-bulk guarded by ne <= poll.Interval and non-private shared shape count (<= PrivateShapeThreshold)
		copy(buf[ne:], fromSlots)
		dst.shape = s
		dst.initCombinedElemsAndSlots(buf, ne, ns)
		return true
	}
	if ne > 0 {
		dst.initElems(appendSlice(&s.space.Poller, nil, fromElems))
	}
	dst.shape = s
	dst.fillSlots(fromSlots)
	return true
}

// RealmCloneOrdinaryObject returns a new object of r with the shape, properties and elements of from,
// and reports whether it made one. It makes one only for an ordinary object of r whose prototype
// is %Object.prototype%, with at least one property, only plain data properties, and at most
// [poll.Interval] elements without holes.
func RealmCloneOrdinaryObject(r *RealmPart, from *Object) (*Object, bool) {
	if from.kind != KindObject || from.class != ClassObject || from.flags&objSparse != 0 || from.hasSpecialNamedProperties() {
		return nil, false
	}
	s := from.shape
	if s.private || s.flatBased || s.count == 0 || !s.plainData || s.root != r.shapes.object {
		return nil, false
	}
	ns := int(s.count)
	r.Poller.ChargeAlloc(int(unsafe.Sizeof(plainObject{}) + uintptr(ns)*unsafe.Sizeof(Value{})))
	if from.isPacked() {
		if !from.isPackedNums() {
			return nil, false
		}
		nums := from.float64Elems()
		ne := len(nums)
		if ne > poll.Interval {
			return nil, false
		}
		r.Poller.ChargeWork(ne)
		if s.unpacked != nil {
			s = s.unpacked
		}
		if ne > 0 {
			if o, slots, dstNums := newTailObjectWithSlotsAndNums(ns, ne); o != nil {
				o.kind = KindObject
				o.pinned = pinnedSlots | packedNums
				o.shape = s
				from.copySlotsInto(slots, ns)
				o.initInlineSlots(&slots[0], ns, cap(slots))
				//ekuma:bounded-bulk guarded by ne <= 16 in newTailObjectWithSlotsAndNums
				copy(dstNums, nums)
				o.initInlinePackedNums(&dstNums[0], ne, cap(dstNums))
				return o, true
			}
		}
		o, buf := newTailObjectWithStorage(ns)
		o.kind = KindObject
		o.pinned &^= pinnedElems
		o.shape = s
		from.copySlotsInto(buf[:ns], ns)
		o.initSlots(buf[:ns])
		o.packNums(appendSlice(&r.Poller, nil, nums))
		return o, true
	}
	fromElems := from.valueElems()
	ne := len(fromElems)
	if ne > poll.Interval {
		return nil, false
	}
	if ne == 0 {
		if from.flags&objPackedNumSlots != 0 {
			switch ns {
			case 1:
				w := &objectWithNums[[1]float64]{
					kind:    KindObject,
					flags:   objPackedNumSlots,
					length:  1 | 1<<16,
					shape:   s,
					storage: [1]float64{*from.numSlotPtr(0)},
				}
				return &w.Object, true
			case 2:
				w := &objectWithNums[[2]float64]{
					kind:    KindObject,
					flags:   objPackedNumSlots,
					length:  2 | 2<<16,
					shape:   s,
					storage: [2]float64{*from.numSlotPtr(0), *from.numSlotPtr(1)},
				}
				return &w.Object, true
			case 3:
				w := &objectWithNums[[3]float64]{
					kind:    KindObject,
					flags:   objPackedNumSlots,
					length:  3 | 3<<16,
					shape:   s,
					storage: [3]float64{*from.numSlotPtr(0), *from.numSlotPtr(1), *from.numSlotPtr(2)},
				}
				return &w.Object, true
			case 4:
				w := &objectWithNums[[4]float64]{
					kind:    KindObject,
					flags:   objPackedNumSlots,
					length:  4 | 4<<16,
					shape:   s,
					storage: [4]float64{*from.numSlotPtr(0), *from.numSlotPtr(1), *from.numSlotPtr(2), *from.numSlotPtr(3)},
				}
				return &w.Object, true
			}
		}
		fromSlots := from.slotsSlice()[:ns]
		if ns <= 4 && s.extraSlots == 0 {
			switch ns {
			case 1:
				if fromSlots[0].o == numberObject {
					w := &objectWithNums[[1]float64]{
						kind:    KindObject,
						flags:   objPackedNumSlots,
						length:  1 | 1<<16,
						shape:   s.packedNumShape(),
						storage: [1]float64{fromSlots[0].n},
					}
					return &w.Object, true
				}
			case 2:
				if fromSlots[0].o == numberObject && fromSlots[1].o == numberObject {
					w := &objectWithNums[[2]float64]{
						kind:    KindObject,
						flags:   objPackedNumSlots,
						length:  2 | 2<<16,
						shape:   s.packedNumShape(),
						storage: [2]float64{fromSlots[0].n, fromSlots[1].n},
					}
					return &w.Object, true
				}
			case 3:
				if fromSlots[0].o == numberObject && fromSlots[1].o == numberObject && fromSlots[2].o == numberObject {
					w := &objectWithNums[[3]float64]{
						kind:    KindObject,
						flags:   objPackedNumSlots,
						length:  3 | 3<<16,
						shape:   s.packedNumShape(),
						storage: [3]float64{fromSlots[0].n, fromSlots[1].n, fromSlots[2].n},
					}
					return &w.Object, true
				}
			case 4:
				if fromSlots[0].o == numberObject && fromSlots[1].o == numberObject && fromSlots[2].o == numberObject && fromSlots[3].o == numberObject {
					w := &objectWithNums[[4]float64]{
						kind:    KindObject,
						flags:   objPackedNumSlots,
						length:  4 | 4<<16,
						shape:   s.packedNumShape(),
						storage: [4]float64{fromSlots[0].n, fromSlots[1].n, fromSlots[2].n, fromSlots[3].n},
					}
					return &w.Object, true
				}
			}
		}
		o, buf := newObjectWithStorage(ns)
		o.kind = KindObject
		o.shape = s
		//ekuma:bounded-bulk guarded by non-private shared shape count (<= PrivateShapeThreshold)
		copy(buf[:ns], fromSlots)
		o.initInlineSlots(&buf[0], ns, cap(buf))
		return o, true
	}
	r.Poller.ChargeWork(ne)
	allNums := true
	//ekuma:bounded-chunk guarded by ne <= poll.Interval
	for _, v := range fromElems {
		if v.o != numberObject {
			if v.o == holeObject {
				return nil, false
			}
			allNums = false
		}
	}
	if allNums {
		if o, slots, dstNums := newTailObjectWithSlotsAndNums(ns, ne); o != nil {
			if s.unpacked != nil {
				s = s.unpacked
			}
			o.kind = KindObject
			o.pinned = pinnedSlots | packedNums
			o.shape = s
			from.copySlotsInto(slots, ns)
			o.initInlineSlots(&slots[0], ns, cap(slots))
			//ekuma:bounded-loop guarded by ne <= 16 in newTailObjectWithSlotsAndNums
			for i, v := range fromElems {
				dstNums[i] = v.n
			}
			o.initInlinePackedNums(&dstNums[0], ne, cap(dstNums))
			return o, true
		}
	}
	var packedBuf [4]Value
	var fromSlots []Value
	if from.flags&objPackedNumSlots != 0 {
		from.copySlotsInto(packedBuf[:ns], ns)
		fromSlots = packedBuf[:ns]
		if s.unpacked != nil {
			s = s.unpacked
		}
	} else {
		fromSlots = from.slotsSlice()[:ns]
	}
	if ne > MaxInlineObjectValues {
		// Keep named property slots separate from large element arrays so deleting
		// elements can release the element backing storage independently.
		poll.BeforeAllocFor[Value](r, ns)
		o, slots := newTailObjectWithStorage(ns)
		o.kind = KindObject
		o.pinned &^= pinnedElems
		o.shape = s
		//ekuma:bounded-bulk guarded by ne <= poll.Interval and non-private shared shape count (<= PrivateShapeThreshold)
		copy(slots[:ns], fromSlots)
		o.initSlots(slots[:ns])
		elems := poll.MakeSlice[Value](&r.Poller, ne)
		//ekuma:bounded-bulk guarded by ne <= poll.Interval and non-private shared shape count (<= PrivateShapeThreshold)
		copy(elems, fromElems)
		o.initElems(elems)
		return o, true
	}
	total := ne + ns
	var o *Object
	var buf []Value
	switch {
	case total <= MaxInlineObjectValues:
		o, buf = newTailObjectWithStorage(total)
	case total <= 20:
		w := &tailObjectWith[[20]Value]{}
		o = w.init()
		buf = w.storage[:total]
	case total <= 24:
		w := &tailObjectWith[[24]Value]{}
		o = w.init()
		buf = w.storage[:total]
	default:
		o = (&PropertyObject{}).init()
		buf = poll.MakeSlice[Value](&r.Poller, total)
	}
	o.kind = KindObject
	o.pinned = pinnedSlots | pinnedElems
	o.shape = s
	copy(buf[:ne], fromElems)
	//ekuma:bounded-bulk guarded by ne <= poll.Interval and non-private shared shape count (<= PrivateShapeThreshold)
	copy(buf[ne:total], fromSlots)
	o.initInlineBoxedElems(&buf[0], ne, ne)
	o.initInlineSlots(&buf[ne], ns, ns)
	return o, true
}

// RealmAssignDataProperties is quiet.Context.AssignDataProperties.
func RealmAssignDataProperties(r *RealmPart, to, from *Object) bool {
	s := takenShape(to, from)
	if s != nil && s.count <= PrivateShapeThreshold && ObjectElemCount(from) == 0 {
		// Set creates an own data property when the prototype lookup finds a writable data property or no property.
		if proto := to.shape.proto; proto != nil {
			for t := s; t.parent != nil; t = t.parent {
				// The prototype chain can be long.
				if PollerInterrupted(&r.Poller) {
					r.Poll()
				}
				switch l := RealmLookup(r, proto, t.key); l.kind {
				case LookupAbsent:
				case LookupSlot:
					if l.prop.flags&(FlagAccessor|FlagWritable) != FlagWritable {
						return false
					}
				default:
					return false
				}
			}
		}
		to.shape = s
		if from.flags&objPackedNumSlots != 0 {
			var tmp [4]Value
			from.copySlotsInto(tmp[:s.count], int(s.count))
			to.fillSlots(tmp[:s.count])
		} else {
			to.fillSlots(from.slotsSlice()[:s.count])
		}
		return true
	}
	return r.mergePlainData(to, from, true)
}

// RealmMergeDataProperties copies the own properties of from into dst as CreateDataProperty does, and
// reports whether it did. It does so only when both are ordinary objects of [ClassObject] with
// only plain data properties, from has no elements, and dst is extensible and is neither a
// prototype nor an object for global bindings.
func RealmMergeDataProperties(r *RealmPart, dst, from *Object) bool {
	return r.mergePlainData(dst, from, false)
}

func (r *RealmPart) mergePlainData(to, from *Object, checkProto bool) bool {
	if from.kind != KindObject || from.class != ClassObject || from.flags&(objExotic|objSparse) != 0 || ObjectElemCount(from) != 0 || from.isPacked() || from.pinned&pinnedGlobalSlots != 0 {
		return false
	}
	fs := from.shape
	if fs.private || fs.flatBased || !fs.plainData {
		return false
	}
	if to.kind != KindObject || to.class != ClassObject || to.flags&(objExotic|objNotExtensible|objSparse|objIsProto) != 0 || to.pinned&pinnedGlobalSlots != 0 || !to.shape.plainData {
		return false
	}
	n := int(fs.count)
	if n == 0 || to == from {
		return true
	}
	var stackKeys [PrivateShapeThreshold]*Object
	if n > len(stackKeys) {
		return false
	}
	var keys []*Object
	if fs.small == nil {
		keys = stackKeys[:n]
		//ekuma:bounded-loop operates only on shared shapes bounded by PrivateShapeThreshold (128)
		for t := fs; t.parent != nil; t = t.parent {
			keys[t.count-1] = t.key
		}
	}
	if checkProto {
		if proto := to.shape.proto; proto != nil {
			if fs.small != nil {
				for _, e := range fs.small {
					if PollerInterrupted(&r.Poller) {
						r.Poll()
					}
					if _, ok := to.shape.Lookup(e.key); ok {
						continue
					}
					switch l := RealmLookup(r, proto, e.key); l.kind {
					case LookupAbsent:
					case LookupSlot:
						if l.prop.flags&(FlagAccessor|FlagWritable) != FlagWritable {
							return false
						}
					default:
						return false
					}
				}
			} else {
				for _, key := range keys {
					if PollerInterrupted(&r.Poller) {
						r.Poll()
					}
					if _, ok := to.shape.Lookup(key); ok {
						continue
					}
					switch l := RealmLookup(r, proto, key); l.kind {
					case LookupAbsent:
					case LookupSlot:
						if l.prop.flags&(FlagAccessor|FlagWritable) != FlagWritable {
							return false
						}
					default:
						return false
					}
				}
			}
		}
	}
	var packedBuf [4]Value
	var fromSlots []Value
	if from.flags&objPackedNumSlots != 0 {
		from.copySlotsInto(packedBuf[:n], n)
		fromSlots = packedBuf[:n]
	} else {
		fromSlots = from.slotsSlice()[:n]
	}
	ObjectReserveSlots(to, n)
	if fs.small != nil {
		//ekuma:bounded-loop operates only on shared shapes bounded by PrivateShapeThreshold (128)
		for idx, e := range fs.small {
			val := fromSlots[idx]
			if p, ok := to.shape.Lookup(e.key); ok {
				ValueSeal(val)
				to.writeSlot(int(p.slot), val)
			} else {
				SpaceAdd(r.Space, to, e.key, val, FlagsData)
			}
		}
	} else {
		//ekuma:bounded-loop operates only on shared shapes bounded by PrivateShapeThreshold (128)
		for idx, key := range keys {
			val := fromSlots[idx]
			if p, ok := to.shape.Lookup(key); ok {
				ValueSeal(val)
				to.writeSlot(int(p.slot), val)
			} else {
				SpaceAdd(r.Space, to, key, val, FlagsData)
			}
		}
	}
	return true
}

// RealmPlainEnumerableOwn returns the values of the own enumerable string-keyed properties of o,
// or their [key, value] pairs when entries is set, if o is an ordinary object with only plain
// data properties and no elements.
func RealmPlainEnumerableOwn(r *RealmPart, o *Object, entries bool) ([]Value, bool) {
	if o.kind != KindObject || o.class != ClassObject || o.flags&(objExotic|objSparse) != 0 || ObjectElemCount(o) != 0 || o.pinned&pinnedGlobalSlots != 0 {
		return nil, false
	}
	s := o.shape
	if s.private || s.flatBased || !s.plainData {
		return nil, false
	}
	if int64(s.count) > maxDenseValueSliceLen.Load() {
		return nil, false
	}
	n := int(s.count)
	if n == 0 {
		return nil, true
	}
	if !entries {
		out := poll.MakeSlice[Value](&r.Poller, n)
		o.copySlotsInto(out, n)
		return out, true
	}
	out := poll.MakeSlice[Value](&r.Poller, n)
	var i int64
	for t := s; t.parent != nil; t = t.parent {
		PollerPollAtIndex(&r.Space.Poller, i)
		i++
		idx := int(t.count) - 1
		out[idx] = ObjectValue(r.NewArrayPair(ObjectValue(t.key), o.readSlot(idx)))
	}
	PollerFinishPollAt(&r.Space.Poller, i)
	return out, true
}

// takenShape returns the shape of from, or nil. A non-nil result is the shape that dst, an empty
// ordinary object, would have after creating the properties of from other than its elements on
// it one by one, and from then has only enumerable, writable and configurable data properties
// with string keys besides its elements.
func takenShape(dst, from *Object) *Shape {
	if dst.kind != KindObject || dst.class != ClassObject || dst.flags&(objNotExtensible|objIsProto|objExotic|objSparse) != 0 || dst.shape.count != 0 || ObjectElemCount(dst) != 0 {
		return nil
	}
	// An ordinary object that is not sparse has the properties with array index keys in its
	// elements, and the others in insertion order, which is the order of its slots.
	if from.kind != KindObject || from.class != ClassObject || from.flags&(objExotic|objSparse) != 0 {
		return nil
	}
	// Global slots can hold pending values that must be resolved individually.
	s := from.shape
	if s.private || s.flatBased || s.count == 0 || from.pinned&pinnedGlobalSlots != 0 || !s.plainData || s.root != dst.shape {
		return nil
	}
	if s.unpacked != nil {
		return s.unpacked
	}
	return s
}

// RealmInheritsHasInstance reports whether the @@hasInstance property of c is the one that it
// inherits from %Function.prototype% of r. A false result does not mean the
// opposite.
func RealmInheritsHasInstance(r *RealmPart, c *Object) bool {
	// The property of %Function.prototype% is neither writable nor configurable, so only the
	// objects before it on the chain can hide it.
	fp := RealmIntrinsic(r, IntrinsicFunctionPrototype)
	if fp.flags&objExotic != 0 {
		return false
	}
	key := r.WellKnownSymbol(SymbolHasInstance)
	var i int64
	for h := c; h != fp; i, h = i+1, h.shape.proto {
		PollerPollAtIndex(&r.Space.Poller, i)
		// The properties that an unmaterialized function lacks have string keys.
		if h == nil || ObjectIsLazyPrototype(h) || h.class != ClassFunction && (h.class != ClassObject || h.flags&objExotic != 0) {
			if i >= fastProtoWalkLimit {
				PollerFinishPollAt(&r.Space.Poller, i+1)
			}
			return false
		}
		if _, ok := h.shape.Lookup(key); ok {
			if i >= fastProtoWalkLimit {
				PollerFinishPollAt(&r.Space.Poller, i+1)
			}
			return false
		}
	}
	if i >= fastProtoWalkLimit {
		PollerFinishPollAt(&r.Space.Poller, i)
	}
	return true
}

// RealmGetVWithoutCall is quiet.Context.GetVWithoutCall. It fills c, which may be nil, when the lookup can be
// repeated from the cache.
func RealmGetVWithoutCall(r *RealmPart, v Value, key *Object, c *PropCache) (val Value, ok bool) {
	start := v.o
	switch {
	case v.IsObject():
	case v.IsNumber():
		start = RealmIntrinsic(r, IntrinsicNumberPrototype)
	case v.IsBool():
		start = RealmIntrinsic(r, IntrinsicBooleanPrototype)
	case v.IsSymbol():
		start = RealmIntrinsic(r, IntrinsicSymbolPrototype)
	case v.IsBigInt():
		start = RealmIntrinsic(r, IntrinsicBigIntPrototype)
	case v.IsString() && key != r.Key(KeyLength):
		start = RealmIntrinsic(r, IntrinsicStringPrototype)
	default:
		return Undefined, false
	}
	if start == nil {
		return Undefined, false
	}
	l := RealmLookup(r, start, key)
	switch l.kind {
	case LookupAbsent, LookupNumericMiss:
		// Both misses are stable for this shape and prototype epoch.
		RealmCacheAbsent(r, c, start.shape)
		return Undefined, true
	case LookupLength:
		return l.Length(&r.Poller, v), true
	case LookupSlot:
		if l.prop.flags&FlagAccessor == 0 {
			val, _, _ = RealmReadNamedSlot(r, start, l.holder, l.prop, c)
			if !ValueIsPendingGlobal(val) {
				return val, true
			}
		}
	}
	return Undefined, false
}

// ObjectHasOwnMethod reports whether o directly stores method under key as a data property.
func ObjectHasOwnMethod(o *Object, key, method *Object) bool {
	if o.flags&(objExotic|objPackedNumSlots) != 0 {
		return false
	}
	p, ok := o.shape.Lookup(key)
	return ok && p.flags&FlagAccessor == 0 && o.slotAt(int(p.slot)).o == method
}

// ObjectInheritsMethod reports whether o inherits method under key directly from proto.
func ObjectInheritsMethod(o *Object, proto, key, method *Object) bool {
	if o.flags&objExotic != 0 || o.shape.proto != proto {
		return false
	}
	if _, ok := o.shape.Lookup(key); ok {
		return false
	}
	return ObjectHasOwnMethod(proto, key, method)
}

// maxDiagnosticProtoDepth bounds prototype chain walks in diagnostic lookups, which run
// outside script execution recovery and cannot panic with InterruptSignal.
const maxDiagnosticProtoDepth = 1024

// DiagnosticDataProperty reads stored properties for stack traces and exception descriptions.
// It skips the property operations of exotic objects.
func DiagnosticDataProperty(o, key *Object) (Value, bool) {
	//ekuma:bounded-loop bounded by maxDiagnosticProtoDepth (1024); runs outside script interrupt recovery
	for i, h := 0, o; h != nil && i < maxDiagnosticProtoDepth; i, h = i+1, h.shape.proto {
		if p, ok := h.shape.Lookup(key); ok {
			if p.flags&FlagAccessor != 0 {
				break
			}
			return h.readSlot(int(p.slot)), true
		}
	}
	return Undefined, false
}

// RealmHasOwnPropertyPlain is HasOwnProperty of o and the key k when finding out neither throws nor
// runs code, and takes a short time. It reports false as ok otherwise.
func RealmHasOwnPropertyPlain(r *RealmPart, o *Object, k Value) (has, ok bool) {
	var key QueryKey
	switch {
	case k.IsNumber():
		i, ok := NumberIndex(k.n)
		if !ok {
			return false, false
		}
		key = QueryKey(IndexKey(i))
	case k.IsString():
		if ValueIsShortString(k) && k.o.flags&objInterned == 0 {
			data := shortstrings.Bytes(math.Float64bits(k.n))
			n := len(ObjectRawString(k.o))
			// s does not escape through StringIndex, lookupInterned, or pendingBuiltinGlobalName.
			//ekuma:bounded-wtf8 packed canonical WTF-8 short string bytes
			s := wtf8.String(unsafe.String(&data[0], n))
			if i, ok := StringIndex(s); ok {
				key = QueryKey{idx: i}
			} else if interned := r.lookupShortInterned(s); interned != nil {
				key = QueryKey{key: interned}
			} else {
				switch o.shape.family {
				case OrdinaryRoot, ArrayRoot, LazyFunctionRoot:
				default:
					return false, false
				}
				if o.pinned&pinnedGlobalSlots != 0 && o == o.shape.realm.global {
					if _, _, ok := o.shape.realm.pendingBuiltinGlobalName(s); ok {
						return true, true
					}
				}
				return false, true
			}
		} else {
			key = SpaceQueryStringKey(r.Space, k.o)
		}
	case k.o != nil && k.o.kind == KindSymbol:
		key = QueryKey(NamedKey(k.o))
	default:
		return false, false
	}
	if key.key == nil {
		if ObjectIndicesInElements(o) {
			return ObjectHasElementAt(o, key.idx), true
		}
		if ObjectDelegatesPropertyAccess(o) {
			return false, false
		}
		if ObjectHasElementAt(o, key.idx) {
			return true, true
		}
		switch o.class {
		case ClassTypedArray:
			return TypedArrayHas(o, key.idx), true
		case ClassString:
			s := ObjectExtState(o).(*Object)
			if uint(key.idx) < uint(ObjectStringLength(s, &r.Poller)) {
				return true, true
			}
		}
		if o.flags&objSparse == 0 {
			return false, true
		}
		name := SpaceIndexKey(r.Space, key.idx)
		if name == nil {
			return false, true
		}
		_, has = o.shape.Lookup(name)
		return has, true
	}
	switch o.shape.family {
	case OrdinaryRoot:
	case ArrayRoot:
		if key.key == r.Key(KeyLength) {
			return true, true
		}
	case LazyFunctionRoot:
		if SpaceIsLazyKey(r.Space, key.key) {
			if ObjectNeedsFunctionIntrinsics(o) {
				return false, false
			}
			RealmMaterialize(r, o)
		}
	default:
		return false, false
	}
	if key.Missing() {
		if o.pinned&pinnedGlobalSlots != 0 && o == o.shape.realm.global {
			if _, _, ok := RealmPendingBuiltinGlobal(o.shape.realm, key.key); ok {
				return true, true
			}
		}
		return false, true
	}
	if _, has = o.shape.Lookup(key.key); has {
		return true, true
	}
	if o.pinned&pinnedGlobalSlots != 0 && o == o.shape.realm.global {
		if _, _, ok := RealmPendingBuiltinGlobal(o.shape.realm, key.key); ok {
			return true, true
		}
	}
	return false, true
}

// ObjectSlotValue returns the value or the accessors of p, an own property of o.
func ObjectSlotValue(o *Object, p Prop) Value {
	return o.readSlot(int(p.slot))
}

// ObjectSlotCount returns the number of slots of o.
func ObjectSlotCount(o *Object) int {
	return o.slotCount()
}

// ObjectStoreData stores v in p, an own property of o, if p is a writable data property, and reports
// whether it did.
func ObjectStoreData(o *Object, p Prop, v Value) bool {
	if p.flags&(FlagAccessor|FlagWritable) != FlagWritable {
		return false
	}
	o.writeSlot(int(p.slot), v)
	return true
}

// ObjectInitBinding sets the value of the binding key of the global lexical bindings o.
func ObjectInitBinding(o *Object, key *Object, v Value) {
	p, _ := o.shape.Lookup(key)
	*o.slotAt(int(p.slot)) = v
}

// ObjectStoreMapped stores v in p, an index property of the arguments object o that maps to a parameter.
func ObjectStoreMapped(o *Object, p Prop, v Value) {
	if ValidateExec && o.class != ClassArguments {
		panic("storage: StoreMapped on an object of another class")
	}
	*o.slotAt(int(p.slot)) = v
}

// SpaceRemove deletes the own named property key of o, which must exist.
func SpaceRemove(sp *Space, o, key *Object) {
	if o.flags&objPackedNumSlots != 0 {
		o.unpackNumSlots()
	}
	o.ensureArraySlotMeta()
	old := o.shape
	if old.private {
		sp.removeFromPrivate(o, key)
		return
	}
	// The shared shape without key has the later properties in the slots after the one of key,
	// so their values move down by one.
	if s := old.without(key); s != nil {
		p, _ := old.Lookup(key)
		o.removeSlot(int(p.slot))
		o.shape = s
		if o.pinned&pinnedSampled != 0 {
			s.recordSamplePeak(o, old.count)
		}
		if sp.sparseIndices.count != 0 && sp.sparseIndices.remove(old, s, key) {
			o.clearSparse()
		}
		if sp.largeIndices.count != 0 {
			sp.largeIndices.remove(old, s, key)
		}
		sp.touchProto(o)
		return
	}
	// Otherwise removing a property moves the later ones, so the object gets a shape that no
	// inline cache has seen.
	s := &Shape{
		id:            sp.allocShapeID(),
		space:         old.space,
		realm:         old.realm,
		proto:         old.proto,
		family:        old.family,
		table:         poll.MakeMap[*Object, Prop](&sp.Poller, int(old.count)),
		order:         poll.MakeSliceCap[*Object](&sp.Poller, 0, max(0, int(old.count)-1)),
		private:       true,
		hasLargeIndex: old.hasLargeIndex,
	}
	slots := poll.MakeSliceCap[Value](&sp.Poller, 0, ObjectSlotCount(o))
	var pacer poll.Pacer
	for _, k := range old.Keys() {
		pacer.Step(&sp.Poller)
		if k == key {
			continue
		}
		q, _ := old.Lookup(k)
		s.table[k] = Prop{
			slot:  s.count,
			flags: q.flags,
		}
		s.order = append(s.order, k)
		s.count++
		slots = append(slots, o.readSlot(int(q.slot)))
	}
	pacer.Flush(&sp.Poller)
	oldSlots := o.slots
	o.replaceSlots(slots)
	if oldSlots != nil && o.slots != oldSlots && (o.flags&objIsProto != 0 || o.pinned&pinnedGlobalSlots != 0) {
		sp.crossRealmProtoEpoch++
	}
	o.shape = s
	if sp.sparseIndices.count != 0 && sp.sparseIndices.remove(old, s, key) {
		o.clearSparse()
	}
	if sp.largeIndices.count != 0 {
		sp.largeIndices.remove(old, s, key)
	}
	sp.touchProto(o)
}

// SpaceDeletePlainNamed deletes an own named property key from a non-exotic object o when possible,
// returning (deleted, handled). key must be an interned non-array-index string or symbol.
func SpaceDeletePlainNamed(sp *Space, o, key *Object) (deleted, handled bool) {
	if o.hasSpecialNamedProperties() {
		return false, false
	}
	if o.kind == KindArray && key == sp.Key(KeyLength) {
		return false, true
	}
	if o.flags&objPackedNumSlots != 0 {
		o.unpackNumSlots()
	}
	old := o.shape
	if !old.private {
		if d := old.deletion; d != nil && d.key == key && d.configurable {
			if next := d.shape.Value(); next != nil {
				o.removeSlot(int(d.slot))
				o.shape = next
				if o.pinned&pinnedSampled != 0 {
					next.recordSamplePeak(o, old.count)
				}
				if sp.sparseIndices.count != 0 && sp.sparseIndices.remove(old, next, key) {
					o.clearSparse()
				}
				if sp.largeIndices.count != 0 {
					sp.largeIndices.remove(old, next, key)
				}
				sp.touchProto(o)
				return true, true
			}
		}
	}
	p, ok := old.Lookup(key)
	if !ok {
		return true, true
	}
	if p.flags&FlagConfigurable == 0 {
		return false, true
	}
	if !old.private {
		if s := old.without(key); s != nil {
			o.removeSlot(int(p.slot))
			o.shape = s
			if o.pinned&pinnedSampled != 0 {
				s.recordSamplePeak(o, old.count)
			}
			if sp.sparseIndices.count != 0 && sp.sparseIndices.remove(old, s, key) {
				o.clearSparse()
			}
			if sp.largeIndices.count != 0 {
				sp.largeIndices.remove(old, s, key)
			}
			sp.touchProto(o)
			return true, true
		}
	}
	SpaceRemove(sp, o, key)
	return true, true
}

// resolveSimpleCtor validates that assigning sc.fields onto a fresh instance with root shape and
// prototype proto cannot invoke prototype setters or fail on non-writable prototype properties,
// and returns the final shared shape (cached on sc for the current epoch).
func resolveSimpleCtor(sc *simpleCtor, root *Shape, proto *Object, epoch uint64) *Shape {
	sc.clearCache()
	if root.family != OrdinaryRoot || root.private {
		return nil
	}
	r := root.realm
	for _, f := range sc.fields {
		switch l := RealmLookup(r, proto, f.key); l.kind {
		case LookupAbsent:
		case LookupSlot:
			if l.prop.flags&(FlagAccessor|FlagWritable) != FlagWritable {
				return nil
			}
		default:
			return nil
		}
	}
	s := root
	//ekuma:bounded-loop iterates simpleCtor fields bounded by MaxInlineObjectValues
	for _, f := range sc.fields {
		s = s.With(f.key, FlagsData)
		if s.private {
			return nil
		}
	}
	// RealmLookup above may materialize a lazy function on proto and advance r.protoEpoch.
	sc.cache(r, root, s, proto, r.protoEpoch)
	return s
}

func (sc *simpleCtor) clearCache() {
	sc.cachedRoot = nil
	sc.cachedOut = nil
	sc.cachedEpoch = 0
}

func (sc *simpleCtor) cache(r *RealmPart, root, out *Shape, proto *Object, epoch uint64) {
	if !r.canCacheShape(&r.Poller, root) || !r.canCacheObject(&r.Poller, proto) || !r.canCacheShape(&r.Poller, out) {
		sc.clearCache()
		return
	}
	sc.cachedRoot = root
	sc.cachedOut = out
	sc.cachedEpoch = epoch
}

func clearForwardTargetSimpleCtor(target *Object) {
	if target != nil && target.fn != nil && target.fn.code != nil && target.fn.code.simpleCtor != nil {
		target.fn.code.simpleCtor.clearCache()
	}
}

func (fc *forwardCtor) clearAll() {
	fc.applyRef = nil
	fc.applyEpoch = 0
	//ekuma:bounded-loop clears fixed-size forwardCtor.entries array
	for i := range fc.entryCount {
		clearForwardTargetSimpleCtor(fc.entries[i].target)
		fc.entries[i] = forwardCtorEntry{}
	}
	fc.entryCount = 0
	fc.nextSlot = 0
}

func (fc *forwardCtor) clearStale(r *RealmPart, epoch uint64) {
	if fc.applyEpoch != epoch {
		fc.clearAll()
		return
	}
	for i := fc.entryCount - 1; i >= 0; i-- {
		e := &fc.entries[i]
		if e.epoch != epoch || !r.canCacheObject(&r.Poller, e.target) || !r.canCacheShape(&r.Poller, e.root) || !r.canCacheShape(&r.Poller, e.final) {
			fc.removeSlot(i)
		}
	}
}

func (fc *forwardCtor) removeSlot(slot int) {
	clearForwardTargetSimpleCtor(fc.entries[slot].target)
	last := fc.entryCount - 1
	if slot != last {
		fc.entries[slot] = fc.entries[last]
	}
	fc.entries[last] = forwardCtorEntry{}
	fc.entryCount = last
	if fc.entryCount == 0 {
		fc.applyRef = nil
		fc.applyEpoch = 0
	}
	if fc.nextSlot >= fc.entryCount {
		fc.nextSlot = 0
	}
}

// Resolve resolves and caches the forwarding method of fc on fc itself, keyed by the instance
// root shape. It returns the target method and, when the target is a simpleCtor, its resolved
// final instance shape.
func (fc *forwardCtor) Resolve(root *Shape, proto, applyFn *Object, epoch uint64) (*Object, *Shape) {
	if fc.owner != nil {
		fc.owner.SyncEpoch()
	}
	if fc.applyEpoch == epoch && fc.applyRef != nil && fc.applyRef.o == applyFn {
		fnShape := root.realm.shapes.function
		//ekuma:bounded-loop scans fixed-size forwardCtor.entries array
		for i := range fc.entryCount {
			e := &fc.entries[i]
			if e.root == root && e.epoch == epoch && e.target != nil &&
				e.ref.o == e.target && e.target.shape == fnShape {
				e.target.fn.code.SyncEpoch()
				return e.target, e.final
			}
		}
	}
	return fc.resolveSlow(root, proto, applyFn, epoch)
}

func (fc *forwardCtor) resolveSlow(root *Shape, proto, applyFn *Object, epoch uint64) (*Object, *Shape) {
	r := root.realm
	fc.clearStale(r, epoch)
	slot := -1
	//ekuma:bounded-loop scans fixed-size forwardCtor.entries array
	for i := range fc.entryCount {
		if fc.entries[i].root == root {
			slot = i
			break
		}
	}
	m, methodRef, applyRef := fc.resolveTarget(r, proto, applyFn)
	if m == nil || m.fn.code.realm != r {
		if fc.entryCount > 0 && fc.applyEpoch != r.protoEpoch {
			fc.clearAll()
		} else if slot >= 0 {
			fc.removeSlot(slot)
		}
		if fc.owner != nil {
			fc.owner.SyncEpoch()
		}
		return nil, nil
	}
	curEpoch := r.protoEpoch
	var finalShape *Shape
	if sc := m.fn.code.SimpleCtor(); sc != nil {
		finalShape = sc.cachedOut
		if sc.cachedRoot != root || sc.cachedEpoch != curEpoch {
			finalShape = m.fn.code.ResolveSimpleCtor(root, proto, curEpoch)
		}
	}
	// resolveTarget and ResolveSimpleCtor may materialize a lazy function and advance epochs.
	m.fn.code.SyncEpoch()
	fc.cache(r, slot, root, finalShape, proto, m, applyFn, methodRef, applyRef, r.protoEpoch)
	if fc.owner != nil {
		fc.owner.SyncEpoch()
	}
	return m, finalShape
}

func (fc *forwardCtor) cache(r *RealmPart, slot int, root, finalShape *Shape, proto, m, applyFn *Object, methodRef, applyRef *Value, epoch uint64) {
	// Maintain the invariant that every entry in fc.entries[:fc.entryCount] shares fc.applyEpoch.
	if fc.entryCount > 0 && fc.applyEpoch != epoch {
		fc.clearAll()
		slot = -1
	}
	if m.shape != r.shapes.function || !r.canCacheObject(&r.Poller, m) || !r.canCacheShape(&r.Poller, root) || !r.canCacheObject(&r.Poller, proto) || !r.canCacheObject(&r.Poller, applyFn) || !r.canCacheShape(&r.Poller, finalShape) {
		if slot >= 0 {
			fc.removeSlot(slot)
		}
		return
	}
	fc.applyRef = applyRef
	fc.applyEpoch = epoch
	if slot < 0 {
		if fc.entryCount < len(fc.entries) {
			slot = fc.entryCount
			fc.entryCount++
		} else {
			slot = fc.nextSlot
			fc.nextSlot = (fc.nextSlot + 1) % len(fc.entries)
		}
	}
	if prev := fc.entries[slot].target; prev != nil && prev != m {
		clearForwardTargetSimpleCtor(prev)
	}
	fc.entries[slot] = forwardCtorEntry{
		root:   root,
		final:  finalShape,
		target: m,
		ref:    methodRef,
		epoch:  epoch,
	}
}

func (fc *forwardCtor) resolveTarget(r *RealmPart, proto, applyFn *Object) (*Object, *Value, *Value) {
	lm := RealmLookup(r, proto, fc.methodKey)
	if lm.kind != LookupSlot || lm.prop.flags&FlagAccessor != 0 {
		return nil, nil, nil
	}
	methodRef := lm.holder.slotAt(int(lm.prop.slot))
	m := methodRef.o
	if m == nil || ObjectFn(m) == nil || m.fn.code == nil || m.fn.bound != nil {
		return nil, nil, nil
	}
	if m.fn.code.caches == nil {
		m.fn.code.Prepare()
	}
	if !m.fn.code.inlineFrames {
		return nil, nil, nil
	}
	la := RealmLookup(r, m, fc.applyKey)
	if la.kind != LookupSlot || la.prop.flags&FlagAccessor != 0 {
		return nil, nil, nil
	}
	applyRef := la.holder.slotAt(int(la.prop.slot))
	if applyRef.o != applyFn {
		return nil, nil, nil
	}
	return m, methodRef, applyRef
}
