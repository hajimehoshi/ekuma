// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"math"
	"slices"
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

// IsPendingGlobal reports whether v marks an uninitialized global property.
func (v Value) IsPendingGlobal() bool {
	return v.o == pendingGlobalMarker
}

// PendingGlobalFamily returns the built-in family of a pending global marker.
func (v Value) PendingGlobalFamily() BuiltinFamily {
	return BuiltinFamily(v.n)
}

// ReserveGlobal creates the global property key before its value is available.
func (r *RealmPart) ReserveGlobal(key *Object, family BuiltinFamily) {
	r.Add(r.global, key, pendingGlobal(family), FlagsHidden)
}

// FillPendingGlobal supplies the value of the global property key if it is still pending.
func (r *RealmPart) FillPendingGlobal(key *Object, v Value) {
	g := r.global
	if p, ok := g.shape.Lookup(key); ok {
		if g.IsPendingGlobalSlot(p) {
			*g.slotAt(int(p.slot)) = v
		}
		return
	}
	if spec, id, ok := r.PendingBuiltinGlobal(key); ok {
		r.ClearPendingGlobal(id)
		r.Add(g, key, v, spec.Flags)
	}
}

// IsPendingGlobalSlot reports whether p is an uninitialized global property of o.
func (o *Object) IsPendingGlobalSlot(p Prop) bool {
	return o.slotAt(int(p.slot)).IsPendingGlobal()
}

// getOwn returns the own named property key of o.
func (o *Object) getOwn(key *Object) (Prop, bool) {
	return o.shape.Lookup(key)
}

// Add gives o the new own property key. The caller has checked that o has no such property.
func (sp *Space) Add(o *Object, key *Object, val Value, flags uint8) {
	if ValidateExec && o.IsLazyPrototype() && key.class != ClassPrivateName {
		panic("storage: property addition on an uninitialized lazy prototype")
	}
	o.ensureArraySlotMeta()
	s := o.shape
	if !s.private && (s.count >= PrivateShapeThreshold || sp.builtins.building) {
		s = s.privateCopy()
		o.shape = s
		if sp.builtins.building {
			sp.builtins.objects = append(sp.builtins.objects, o)
		}
	}
	if s.private {
		// Growing the slots moves the addresses held by global variable caches, which
		// rely on the shape.
		if s.renewOnAdd || o.SlotCount() == o.slotRoom() {
			s = s.handOver()
			o.shape = s
		}
		s.table[key] = Prop{
			slot:  int32(len(s.order)),
			flags: flags,
		}
		s.order = append(s.order, key)
		s.count++
	} else {
		o.shape = s.With(key, flags)
	}
	o.appendSlot(val)
	sp.touchProto(o)
}

// Define creates or replaces the own named property key of o with the given attributes,
// without any of the checks of the JavaScript operations. An object of
// ExecutionContext.NewLazyObject or a lazy prototype must be initialized already.
func (r *RealmPart) Define(o *Object, key *Object, val Value, flags uint8) {
	if ValidateExec && (o.class == ClassLazy || o.IsLazyPrototype()) {
		panic("storage: property definition on an uninitialized lazy object")
	}
	if o.flags&objExotic != 0 && o.fn != nil {
		r.Materialize(o)
	}
	if o.pinned&pinnedGlobalSlots != 0 {
		if or := o.CreationRealm(); or != nil && o == or.global {
			if _, id, ok := or.PendingBuiltinGlobal(key); ok {
				or.ClearPendingGlobal(id)
			}
		}
	}
	p, ok := o.shape.Lookup(key)
	if !ok {
		r.Add(o, key, val, flags)
		return
	}
	if p.flags != flags {
		r.setFlags(o, key, p, flags)
	}
	*o.slotAt(int(p.slot)) = val
	r.touchProto(o)
}

// DefineAccessor creates or replaces the own accessor property key of o with the given
// attributes. getter and setter may be nil.
func (r *RealmPart) DefineAccessor(o *Object, key *Object, getter, setter *Object, flags uint8) {
	r.Define(o, key, NewAccessor(getter, setter), flags|FlagAccessor)
}

// setFlags changes the attributes of the existing own property key of o.
func (sp *Space) setFlags(o *Object, key *Object, p Prop, flags uint8) {
	// An inline cache may remember the shape, so the changed layout needs another one.
	o.RenewShape()
	o.shape.table[key] = Prop{
		slot:  p.slot,
		flags: flags,
	}
	sp.touchProto(o)
}

// ReplaceOwn stores the value and attributes of the existing own property k of o.
func (r *RealmPart) ReplaceOwn(o *Object, k PropKey, val Value, flags uint8) {
	name := k.key
	if name == nil {
		if o.HasElementAt(k.idx) {
			if flags == FlagsData {
				o.storeElem(k.idx, val)
				return
			}
			// The property no longer fits in elems.
			o.ownElems()
			o.valueElems()[k.idx] = Hole
			o.flags |= objSparse
			r.Add(o, r.IndexName(k.idx), val, flags)
			return
		}
		name = r.IndexName(k.idx)
	}
	r.Define(o, name, val, flags)
}

// removeFromPrivate deletes the own named property key of o, which must exist, from the private
// shape of o. The new shape takes over the storage of the old one, which only o has.
func (sp *Space) removeFromPrivate(o *Object, key *Object) {
	o.ensureArraySlotMeta()
	old := o.shape
	s := old.handOver()
	o.shape = s
	s.count--
	i := s.table[key].slot
	delete(s.table, key)
	s.order[i] = nil
	*o.slotAt(int(i)) = Value{}
	// Trailing deleted slots go at once, and the others once they outnumber the keys, which
	// bounds the cost of compacting by that of the deletions.
	n := len(s.order)
	var steps int64
	for n > 0 && s.order[n-1] == nil {
		sp.PollAtIndex(steps)
		steps++
		n--
	}
	s.order = s.order[:n]
	o.truncateSlots(n)
	if n-int(s.count) > int(s.count) {
		o.compact(&o.shape.space.Poller)
	}
	o.shrinkPrivate()
	sp.sparseIndices.remove(old, s, key)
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
		return Number(float64(receiver.stringLength(poller)))
	}
	return Number(float64(r.holder.length))
}

// Lookup finds the named property key on o and its prototype chain. A string inherits from the
// String.prototype of r.
func (r *RealmPart) Lookup(o *Object, key *Object) NamedLookup {
	if o != nil && o.kind == KindString {
		if key == r.Key(KeyLength) {
			return NamedLookup{
				kind:   LookupLength,
				holder: o,
			}
		}
		o = r.Intrinsic(IntrinsicStringPrototype)
	}
	for i, h := int64(0), o; h != nil; i, h = i+1, h.shape.proto {
		r.PollAtIndex(i)
		switch h.shape.family {
		case DelegatedRoot:
			if h.IsLazyPrototype() && h == h.shape.realm.intrinsics[IntrinsicObjectPrototype] && !IsObjectPrototypeKey(key) {
				continue
			}
			return NamedLookup{
				kind:   LookupDelegate,
				holder: h,
			}
		case ArrayRoot, primitiveStringRoot:
			if key == r.Key(KeyLength) {
				return NamedLookup{
					kind:   LookupLength,
					holder: h,
				}
			}
		case typedArrayRoot:
			if IsCanonicalNumericString(key) {
				return NamedLookup{
					kind:   LookupNumericMiss,
					holder: h,
				}
			}
		case LazyFunctionRoot:
			if r.IsLazyKey(key) {
				if h.NeedsFunctionIntrinsics() {
					return NamedLookup{
						kind:   LookupDelegate,
						holder: h,
					}
				}
				r.Materialize(h)
			}
		}
		if p, ok := h.shape.Lookup(key); ok {
			return NamedLookup{
				kind:   LookupSlot,
				holder: h,
				prop:   p,
			}
		}
		if h.pinned&pinnedGlobalSlots != 0 && h == h.shape.realm.global {
			if _, _, ok := h.shape.realm.PendingBuiltinGlobal(key); ok {
				return NamedLookup{
					kind:   LookupDelegate,
					holder: h,
				}
			}
		}
	}
	return NamedLookup{
		kind: LookupAbsent,
	}
}

// ReadNamedSlot reads p and returns its getter separately for the caller to invoke. It does not
// fill c for a pending global marker, which it returns, or for an inherited accessor without a
// getter, which reads as undefined. displaced reports whether filling c displaced an entry for a
// third distinct shape.
func (sp *Space) ReadNamedSlot(start, holder *Object, p Prop, c *PropCache) (val Value, getter *Object, displaced bool) {
	val = *holder.slotAt(int(p.slot))
	if val.IsPendingGlobal() {
		return val, nil, false
	}
	if p.flags&FlagAccessor != 0 {
		// Objects of one shape can hold different own accessors, and replacing an own accessor
		// keeps the shape, so the cache of an own accessor remembers its slot, not its getter.
		if c != nil && holder == start {
			displaced = c.Keep(start.shape)
			c.setOwnGetter(start.shape, p.slot)
		}
		g := holder.AccessorAt(p.slot).getter
		if g == nil {
			return Undefined, nil, displaced
		}
		if c != nil && holder != start {
			displaced = c.Keep(start.shape)
			c.setGetter(start.shape, g, sp.protoEpoch)
		}
		return Undefined, g, displaced
	}
	if c != nil {
		displaced = c.Keep(start.shape)
		if holder == start {
			c.SetOwn(start.shape, p.slot)
		} else {
			c.setProto(start.shape, holder.slotAt(int(p.slot)), sp.protoEpoch)
		}
	}
	return val, nil, displaced
}

// RefillNamedSlot reads p from holder and caches the result in c's primary entry.
// When rotate is true, the displaced entry is rotated through the second and polymorphic entries.
func (sp *Space) RefillNamedSlot(start, holder *Object, p Prop, c *PropCache, rotate bool) (val Value, getter *Object) {
	if rotate {
		val, getter, _ = sp.ReadNamedSlot(start, holder, p, c)
		return val, getter
	}
	val = *holder.slotAt(int(p.slot))
	if val.IsPendingGlobal() {
		return val, nil
	}
	if p.flags&FlagAccessor != 0 {
		if holder == start {
			c.setOwnGetter(start.shape, p.slot)
		}
		g := holder.AccessorAt(p.slot).getter
		if g == nil {
			return Undefined, nil
		}
		if holder != start {
			c.setGetter(start.shape, g, sp.protoEpoch)
		}
		return Undefined, g
	}
	if holder == start {
		c.SetOwn(start.shape, p.slot)
	} else {
		c.setProto(start.shape, holder.slotAt(int(p.slot)), sp.protoEpoch)
	}
	return val, nil
}

// dataSlot is the slot of a data property in the object that holds it.
type dataSlot struct {
	holder *Object
	slot   int32
}

func (d dataSlot) Holder() *Object { return d.holder }

// LookupDataSlot returns the named data slot on o or its prototypes, or a zero slot
// if the lookup cannot establish one without running code.
func (r *RealmPart) LookupDataSlot(o, key *Object) dataSlot {
	l := r.Lookup(o, key)
	if l.kind != LookupSlot || l.prop.flags&FlagAccessor != 0 || l.holder.IsPendingGlobalSlot(l.prop) {
		return dataSlot{}
	}
	return dataSlot{
		holder: l.holder,
		slot:   l.prop.slot,
	}
}

// Value returns the current value of the slot.
func (d *dataSlot) Value() Value {
	return *d.holder.slotAt(int(d.slot))
}

// TakeDataProperties gives the empty ordinary object dst the properties and elements of from, as
// creating them on dst one by one would, and reports whether it did. It does nothing when it
// reports false.
func (dst *Object) TakeDataProperties(from *Object) bool {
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
		fromSlots := from.slotsSlice()[:ns]
		if len(nums) > 0 {
			dst.packNums(appendSlice(&s.space.Poller, nil, nums))
		}
		dst.shape = s
		dst.fillSlots(fromSlots)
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
	fromSlots := from.slotsSlice()[:ns]
	if ne > 0 && ne <= PollChunk && dst.slotRoom() < ns {
		buf := make([]Value, ne+ns)
		copy(buf[:ne], fromElems)
		copy(buf[ne:], fromSlots)
		dst.shape = s
		dst.initCombinedElemsAndSlots(buf, ne, ns)
		return true
	}
	switch {
	case ne > PollChunk:
		dst.initElems(appendSlice(&s.space.Poller, nil, fromElems))
	case ne > 0:
		dst.initElems(slices.Clone(fromElems))
	}
	dst.shape = s
	dst.fillSlots(fromSlots)
	return true
}

// CloneOrdinaryObject returns a new object of r with the shape, properties and elements of from,
// and reports whether it made one. It makes one only for an ordinary object of r whose prototype
// is %Object.prototype%, with at least one property, only plain data properties, and at most
// [PollChunk] elements without holes.
func (r *RealmPart) CloneOrdinaryObject(from *Object) (*Object, bool) {
	if from.kind != KindObject || from.class != ClassObject || from.flags&objSparse != 0 || from.hasSpecialNamedProperties() {
		return nil, false
	}
	s := from.shape
	if s.private || s.flatBased || s.count == 0 || !s.plainData || s.root != r.shapes.object {
		return nil, false
	}
	if from.isPacked() {
		if !from.isPackedNums() {
			return nil, false
		}
		nums := from.float64Elems()
		if len(nums) > PollChunk {
			return nil, false
		}
		ns := int(s.count)
		o, buf := newTailObjectWithStorage(ns)
		o.kind = KindObject
		o.pinned &^= pinnedElems
		o.shape = s
		copy(buf[:ns], from.slotsSlice()[:ns])
		o.initSlots(buf[:ns])
		o.packNums(slices.Clone(nums))
		return o, true
	}
	fromElems := from.valueElems()
	ne := len(fromElems)
	if ne > PollChunk || hasHole(&r.Poller, fromElems) {
		return nil, false
	}
	ns := int(s.count)
	fromSlots := from.slotsSlice()[:ns]
	if ne == 0 {
		o, buf := newObjectWithStorage(ns)
		o.kind = KindObject
		o.shape = s
		copy(buf[:ns], fromSlots)
		o.initSlots(buf[:ns])
		return o, true
	}
	total := ne + ns
	var o *Object
	var buf []Value
	switch {
	case total <= MaxInlineObjectValues:
		o, buf = newTailObjectWithStorage(total)
	case total <= 24:
		w := &tailObjectWith[[24]Value]{}
		o = w.init()
		buf = w.storage[:total]
	default:
		o = (&PropertyObject{}).init()
		buf = make([]Value, total)
	}
	o.kind = KindObject
	o.shape = s
	copy(buf[:ne], fromElems)
	copy(buf[ne:total], fromSlots)
	o.initCombinedElemsAndSlots(buf, ne, ns)
	return o, true
}

// AssignDataProperties is quiet.Context.AssignDataProperties.
func (r *RealmPart) AssignDataProperties(to, from *Object) bool {
	s := takenShape(to, from)
	if s != nil && from.elemsLen == 0 {
		// Set creates an own data property when the prototype lookup finds a writable data property or no property.
		if proto := to.shape.proto; proto != nil {
			for t := s; t.parent != nil; t = t.parent {
				// The prototype chain can be long.
				if r.interruptFlag.Load() {
					r.Poll()
				}
				switch l := r.Lookup(proto, t.key); l.kind {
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
		to.fillSlots(from.slotsSlice()[:s.count])
		return true
	}
	return r.mergePlainData(to, from, true)
}

// MergeDataProperties copies the own properties of from into dst as CreateDataProperty does, and
// reports whether it did. It does so only when both are ordinary objects of [ClassObject] with
// only plain data properties, from has no elements, and dst is extensible and is neither a
// prototype nor an object for global bindings.
func (r *RealmPart) MergeDataProperties(dst, from *Object) bool {
	return r.mergePlainData(dst, from, false)
}

func (r *RealmPart) mergePlainData(to, from *Object, checkProto bool) bool {
	if from.kind != KindObject || from.class != ClassObject || from.flags&(objExotic|objSparse) != 0 || from.elemsLen != 0 || from.isPacked() || from.pinned&pinnedGlobalSlots != 0 {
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
	var stackKeys [32]*Object
	var keys []*Object
	if fs.small == nil {
		if n <= len(stackKeys) {
			keys = stackKeys[:n]
		} else {
			keys = make([]*Object, n)
		}
		for t := fs; t.parent != nil; t = t.parent {
			keys[t.count-1] = t.key
		}
	}
	if checkProto {
		if proto := to.shape.proto; proto != nil {
			if fs.small != nil {
				for _, e := range fs.small {
					if r.interruptFlag.Load() {
						r.Poll()
					}
					if _, ok := to.shape.Lookup(e.key); ok {
						continue
					}
					switch l := r.Lookup(proto, e.key); l.kind {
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
					if r.interruptFlag.Load() {
						r.Poll()
					}
					if _, ok := to.shape.Lookup(key); ok {
						continue
					}
					switch l := r.Lookup(proto, key); l.kind {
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
	fromSlots := from.slotsSlice()[:n]
	to.ReserveSlots(n)
	if fs.small != nil {
		for idx, e := range fs.small {
			val := fromSlots[idx]
			if p, ok := to.shape.Lookup(e.key); ok {
				val.Seal()
				*to.slotAt(int(p.slot)) = val
			} else {
				r.Add(to, e.key, val, FlagsData)
			}
		}
	} else {
		for idx, key := range keys {
			val := fromSlots[idx]
			if p, ok := to.shape.Lookup(key); ok {
				val.Seal()
				*to.slotAt(int(p.slot)) = val
			} else {
				r.Add(to, key, val, FlagsData)
			}
		}
	}
	return true
}

// PlainEnumerableOwn returns the values of the own enumerable string-keyed properties of o,
// or their [key, value] pairs when entries is set, if o is an ordinary object with only plain
// data properties and no elements.
func (r *RealmPart) PlainEnumerableOwn(o *Object, entries bool) ([]Value, bool) {
	if o.kind != KindObject || o.class != ClassObject || o.flags&(objExotic|objSparse) != 0 || o.elemsLen != 0 || o.pinned&pinnedGlobalSlots != 0 {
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
	slots := o.slotsSlice()[:n]
	if !entries {
		out := make([]Value, n)
		copy(out, slots)
		return out, true
	}
	out := make([]Value, n)
	var i int64
	for t := s; t.parent != nil; t = t.parent {
		r.PollAtIndex(i)
		i++
		idx := int(t.count) - 1
		out[idx] = ObjectValue(r.NewArrayPair(ObjectValue(t.key), slots[idx]))
	}
	return out, true
}

// takenShape returns the shape of from, or nil. A non-nil result is the shape that dst, an empty
// ordinary object, would have after creating the properties of from other than its elements on
// it one by one, and from then has only enumerable, writable and configurable data properties
// with string keys besides its elements.
func takenShape(dst, from *Object) *Shape {
	if dst.kind != KindObject || dst.class != ClassObject || dst.flags&(objNotExtensible|objIsProto|objExotic|objSparse) != 0 || dst.shape.count != 0 || dst.elemsLen != 0 {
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
	return s
}

// InheritsHasInstance reports whether the @@hasInstance property of c is the one that it
// inherits from %Function.prototype% of r. A false result does not mean the
// opposite.
func (r *RealmPart) InheritsHasInstance(c *Object) bool {
	// The property of %Function.prototype% is neither writable nor configurable, so only the
	// objects before it on the chain can hide it.
	fp := r.Intrinsic(IntrinsicFunctionPrototype)
	if fp.flags&objExotic != 0 {
		return false
	}
	key := r.WellKnownSymbol(SymbolHasInstance)
	for i, h := int64(0), c; h != fp; i, h = i+1, h.shape.proto {
		r.PollAtIndex(i)
		// The properties that an unmaterialized function lacks have string keys.
		if h == nil || h.IsLazyPrototype() || h.class != ClassFunction && (h.class != ClassObject || h.flags&objExotic != 0) {
			return false
		}
		if _, ok := h.shape.Lookup(key); ok {
			return false
		}
	}
	return true
}

// GetVWithoutCall is quiet.Context.GetVWithoutCall. It fills c, which may be nil, when the lookup can be
// repeated from the cache.
func (r *RealmPart) GetVWithoutCall(v Value, key *Object, c *PropCache) (val Value, ok bool) {
	start := v.o
	switch {
	case v.IsObject():
	case v.IsNumber():
		start = r.Intrinsic(IntrinsicNumberPrototype)
	case v.IsBool():
		start = r.Intrinsic(IntrinsicBooleanPrototype)
	case v.IsSymbol():
		start = r.Intrinsic(IntrinsicSymbolPrototype)
	case v.IsBigInt():
		start = r.Intrinsic(IntrinsicBigIntPrototype)
	case v.IsString() && key != r.Key(KeyLength):
		start = r.Intrinsic(IntrinsicStringPrototype)
	default:
		return Undefined, false
	}
	if start == nil {
		return Undefined, false
	}
	l := r.Lookup(start, key)
	switch l.kind {
	case LookupAbsent, LookupNumericMiss:
		if c != nil && r.CanCacheShape(start.shape) {
			// Both misses are stable for this shape and prototype epoch.
			c.RememberAbsent(r.Space, start.shape)
		}
		return Undefined, true
	case LookupLength:
		return l.Length(&r.Poller, v), true
	case LookupSlot:
		if l.prop.flags&FlagAccessor == 0 {
			cache := c
			if cache != nil && !r.CanCacheReadSlot(start, l.holder, l.prop) {
				cache = nil
			}
			val, _, _ = r.ReadNamedSlot(start, l.holder, l.prop, cache)
			if !val.IsPendingGlobal() {
				return val, true
			}
		}
	}
	return Undefined, false
}

// HasOwnMethod is quiet.Context.HasOwnMethod.
func (o *Object) HasOwnMethod(key, method *Object) bool {
	if o.flags&objExotic != 0 {
		return false
	}
	p, ok := o.shape.Lookup(key)
	return ok && p.flags&FlagAccessor == 0 && o.slotAt(int(p.slot)).o == method
}

// InheritsMethod is quiet.Context.InheritsMethod.
func (o *Object) InheritsMethod(proto, key, method *Object) bool {
	if o.flags&objExotic != 0 || o.shape.proto != proto {
		return false
	}
	if _, ok := o.shape.Lookup(key); ok {
		return false
	}
	return proto.HasOwnMethod(key, method)
}

// maxDiagnosticProtoDepth bounds prototype chain walks in diagnostic lookups, which run
// outside script execution recovery and cannot panic with InterruptSignal.
const maxDiagnosticProtoDepth = 1024

// DiagnosticDataProperty reads stored properties for stack traces and exception descriptions.
// It skips the property operations of exotic objects.
func DiagnosticDataProperty(o, key *Object) (Value, bool) {
	for i, h := 0, o; h != nil && i < maxDiagnosticProtoDepth; i, h = i+1, h.shape.proto {
		if p, ok := h.shape.Lookup(key); ok {
			if p.flags&FlagAccessor != 0 {
				break
			}
			return *h.slotAt(int(p.slot)), true
		}
	}
	return Undefined, false
}

// HasOwnPropertyPlain is HasOwnProperty of o and the key k when finding out neither throws nor
// runs code, and takes a short time. It reports false as ok otherwise.
func (r *RealmPart) HasOwnPropertyPlain(o *Object, k Value) (has, ok bool) {
	var key QueryKey
	switch {
	case k.IsNumber():
		i, ok := NumberIndex(k.n)
		if !ok {
			return false, false
		}
		key = QueryKey(IndexKey(i))
	case k.IsString():
		if k.IsShortString() && k.o.flags&objInterned == 0 {
			data := shortstrings.Bytes(math.Float64bits(k.n))
			n := len(k.o.RawString())
			// s does not escape through StringIndex, lookupInterned, or pendingBuiltinGlobalName.
			s := wtf8.String(unsafe.String(&data[0], n))
			if i, ok := StringIndex(s); ok {
				key = QueryKey{idx: i}
			} else if interned := r.lookupInterned(s); interned != nil {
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
			key = r.QueryStringKey(k.o)
		}
	case k.o != nil && k.o.kind == KindSymbol:
		key = QueryKey(NamedKey(k.o))
	default:
		return false, false
	}
	if key.key == nil {
		if o.IndicesInElements() {
			return o.HasElementAt(key.idx), true
		}
		if o.DelegatesPropertyAccess() {
			return false, false
		}
		if o.HasElementAt(key.idx) {
			return true, true
		}
		switch o.class {
		case ClassTypedArray:
			return TypedArrayHas(o, key.idx), true
		case ClassString:
			s := o.ExtState().(*Object)
			if uint(key.idx) < uint(s.StringLength()) {
				return true, true
			}
		}
		if o.flags&objSparse == 0 {
			return false, true
		}
		name := r.IndexKey(key.idx)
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
		if r.IsLazyKey(key.key) {
			if o.NeedsFunctionIntrinsics() {
				return false, false
			}
			r.Materialize(o)
		}
	default:
		return false, false
	}
	if key.Missing() {
		if o.pinned&pinnedGlobalSlots != 0 && o == o.shape.realm.global {
			if _, _, ok := o.shape.realm.PendingBuiltinGlobal(key.key); ok {
				return true, true
			}
		}
		return false, true
	}
	if _, has = o.shape.Lookup(key.key); has {
		return true, true
	}
	if o.pinned&pinnedGlobalSlots != 0 && o == o.shape.realm.global {
		if _, _, ok := o.shape.realm.PendingBuiltinGlobal(key.key); ok {
			return true, true
		}
	}
	return false, true
}

// SlotValue returns the value or the accessors of p, an own property of o.
func (o *Object) SlotValue(p Prop) Value {
	return *o.slotAt(int(p.slot))
}

// SlotCount returns the number of slots of o.
func (o *Object) SlotCount() int {
	return o.slotCount()
}

// StoreData stores v in p, an own property of o, if p is a writable data property, and reports
// whether it did.
func (o *Object) StoreData(p Prop, v Value) bool {
	if p.flags&(FlagAccessor|FlagWritable) != FlagWritable {
		return false
	}
	*o.slotAt(int(p.slot)) = v
	return true
}

// InitBinding sets the value of the binding key of the global lexical bindings o.
func (o *Object) InitBinding(key *Object, v Value) {
	p, _ := o.shape.Lookup(key)
	*o.slotAt(int(p.slot)) = v
}

// StoreMapped stores v in p, an index property of the arguments object o that maps to a parameter.
func (o *Object) StoreMapped(p Prop, v Value) {
	if ValidateExec && o.class != ClassArguments {
		panic("storage: StoreMapped on an object of another class")
	}
	*o.slotAt(int(p.slot)) = v
}

// Remove deletes the own named property key of o, which must exist.
func (sp *Space) Remove(o, key *Object) {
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
		sp.touchProto(o)
		return
	}
	// Otherwise removing a property moves the later ones, so the object gets a shape that no
	// inline cache has seen.
	s := &Shape{
		space:   old.space,
		realm:   old.realm,
		proto:   old.proto,
		family:  old.family,
		table:   make(map[*Object]Prop, old.count),
		private: true,
	}
	slots := make([]Value, 0, o.SlotCount())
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
		slots = append(slots, *o.slotAt(int(q.slot)))
	}
	o.replaceSlots(slots)
	o.shape = s
	sp.touchProto(o)
}

// DeletePlainNamed deletes an own named property key from a non-exotic object o when possible,
// returning (deleted, handled). key must be an interned non-array-index string or symbol.
func (sp *Space) DeletePlainNamed(o, key *Object) (deleted, handled bool) {
	if o.hasSpecialNamedProperties() {
		return false, false
	}
	if o.kind == KindArray && key == sp.Key(KeyLength) {
		return false, true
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
			sp.touchProto(o)
			return true, true
		}
	}
	sp.Remove(o, key)
	return true, true
}

// ResolveSimpleCtor validates that assigning sc.fields onto a fresh instance with root shape and
// prototype proto cannot invoke prototype setters or fail on non-writable prototype properties,
// and returns the final shared shape (cached on sc for the current epoch).
func ResolveSimpleCtor(sc *simpleCtor, root *Shape, proto *Object, epoch uint64) *Shape {
	if root.family != OrdinaryRoot || root.private {
		return nil
	}
	r := root.realm
	for _, f := range sc.fields {
		switch l := r.Lookup(proto, f.key); l.kind {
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
	for _, f := range sc.fields {
		s = s.With(f.key, FlagsData)
		if s.private {
			return nil
		}
	}
	if r.CanCacheObject(proto) && r.CanCacheShape(s) {
		sc.cachedRoot = root
		sc.cachedOut = s
		sc.cachedEpoch = epoch
	}
	return s
}

// Resolve resolves and caches the forwarding method of fc on fc itself, keyed by the instance
// root shape. It returns the target method and, when the target is a simpleCtor, its resolved
// final instance shape.
func (fc *forwardCtor) Resolve(root *Shape, proto, applyFn *Object, epoch uint64) (*Object, *Shape) {
	if fc.applyEpoch == epoch && fc.applyRef != nil && fc.applyRef.o == applyFn {
		fnShape := root.realm.shapes.function
		for i := range fc.entryCount {
			e := &fc.entries[i]
			if e.root == root && e.epoch == epoch && e.target != nil &&
				e.ref.o == e.target && e.target.shape == fnShape {
				return e.target, e.final
			}
		}
	}
	return fc.resolveSlow(root, proto, applyFn, epoch)
}

func (fc *forwardCtor) resolveSlow(root *Shape, proto, applyFn *Object, epoch uint64) (*Object, *Shape) {
	r := root.realm
	m, methodRef, applyRef := fc.resolveTarget(r, proto, applyFn)
	if m == nil || m.fn.code.realm != r {
		return nil, nil
	}
	var finalShape *Shape
	if sc := m.fn.code.simpleCtor; sc != nil {
		finalShape = sc.cachedOut
		if sc.cachedRoot != root || sc.cachedEpoch != epoch {
			finalShape = ResolveSimpleCtor(sc, root, proto, epoch)
		}
	}
	if m.shape == r.shapes.function && r.CanCacheObject(m) && r.CanCacheShape(root) && r.CanCacheObject(proto) && r.CanCacheObject(applyFn) && r.CanCacheShape(finalShape) {
		fc.applyRef = applyRef
		fc.applyEpoch = epoch
		slot := -1
		for i := range fc.entryCount {
			if fc.entries[i].root == root {
				slot = i
				break
			}
		}
		if slot < 0 {
			if fc.entryCount < len(fc.entries) {
				slot = fc.entryCount
				fc.entryCount++
			} else {
				slot = fc.nextSlot
				fc.nextSlot = (fc.nextSlot + 1) % len(fc.entries)
			}
		}
		fc.entries[slot] = forwardCtorEntry{
			root:   root,
			final:  finalShape,
			target: m,
			ref:    methodRef,
			epoch:  epoch,
		}
	}
	return m, finalShape
}

func (fc *forwardCtor) resolveTarget(r *RealmPart, proto, applyFn *Object) (*Object, *Value, *Value) {
	lm := r.Lookup(proto, fc.methodKey)
	if lm.kind != LookupSlot || lm.prop.flags&FlagAccessor != 0 {
		return nil, nil, nil
	}
	methodRef := lm.holder.slotAt(int(lm.prop.slot))
	m := methodRef.o
	if m == nil || m.fn == nil || m.fn.code == nil || m.fn.bound != nil {
		return nil, nil, nil
	}
	if m.fn.code.caches == nil {
		m.fn.code.Prepare()
	}
	if !m.fn.code.inlineFrames {
		return nil, nil, nil
	}
	la := r.Lookup(m, fc.applyKey)
	if la.kind != LookupSlot || la.prop.flags&FlagAccessor != 0 {
		return nil, nil, nil
	}
	applyRef := la.holder.slotAt(int(la.prop.slot))
	if applyRef.o != applyFn {
		return nil, nil, nil
	}
	return m, methodRef, applyRef
}
