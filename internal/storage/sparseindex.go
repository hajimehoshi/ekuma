// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"math/bits"
	"slices"
)

// sparseIndexCache holds the array indices that the keys of one shape contain.
type sparseIndexCache struct {
	// shape and count identify the shape whose array index keys indices holds in ascending
	// order. A private shape only grows in place, so its count tells whether the keys changed.
	shape   *Shape
	count   int32
	indices []uint32
}

// list returns the array indices that o stores in its shape, in ascending order.
// The result must not be modified.
func (c *sparseIndexCache) list(o *Object) []uint32 {
	s := o.shape
	if c.shape == s && c.count == s.Count {
		if ValidateExec {
			c.checkSparseIndices(s)
		}
		return c.indices
	}
	// addedKeys appends at most maxSparseIndexInserts keys, so buf holds them all.
	var buf [maxSparseIndexInserts]*Object
	if added, ok := c.addedKeys(s, buf[:0]); ok {
		idxs := c.indices
		for _, k := range added {
			if k.kind != KindString {
				continue
			}
			if i, ok := StringIndex(k.Text()); ok {
				if p, found := slices.BinarySearch(idxs, i); !found {
					idxs = slices.Insert(idxs, p, i)
				}
			}
		}
		c.shape = s
		c.count = s.Count
		c.indices = idxs
		return idxs
	}
	idxs := c.indices[:0]
	for _, k := range s.Keys() {
		if k.kind != KindString {
			continue
		}
		if i, ok := StringIndex(k.Text()); ok {
			idxs = append(idxs, i)
		}
	}
	slices.Sort(idxs)
	c.shape = s
	c.count = s.Count
	c.indices = idxs
	return idxs
}

// remove updates the cache for the deletion of key from the shape old, which made the shape s.
func (c *sparseIndexCache) remove(old, s *Shape, key *Object) {
	if c.shape != old || c.count != old.Count {
		return
	}
	if key.kind == KindString {
		if i, ok := StringIndex(key.Text()); ok {
			if p, found := slices.BinarySearch(c.indices, i); found {
				c.indices = slices.Delete(c.indices, p, p+1)
			}
		}
	}
	c.shape = s
	c.count = s.Count
}

// maxSparseIndexInserts is the number of new keys above which sparseIndexCache.list rebuilds
// the list instead of inserting each one.
const maxSparseIndexInserts = 16

// addedKeys returns the keys that s has in addition to those of the cached shape, appended to
// buf, and reports whether s has all of those keys in the same slots and they are at most
// maxSparseIndexInserts.
func (c *sparseIndexCache) addedKeys(s *Shape, buf []*Object) ([]*Object, bool) {
	cached, n := c.shape, c.count
	if cached == nil || s.Count < n {
		return nil, false
	}
	if s.Private {
		// A private shape only grows in place.
		if cached != s || s.Count-n > maxSparseIndexInserts {
			return nil, false
		}
		// Without deletions since, the added keys are the last ones.
		return s.Order[len(s.Order)-int(s.Count-n):], true
	}
	if cached.Private {
		return nil, false
	}
	if s.Count-n > maxSparseIndexInserts {
		return nil, false
	}
	added := buf
	t := s
	for ; t.Count > n; t = t.Parent {
		if t.Parent == nil {
			return nil, false
		}
		added = append(added, t.Key)
	}
	if t != cached {
		return nil, false
	}
	return added, true
}

// denseFactor is the largest number of slots per element for which [RealmPart.densify] moves the
// array index properties of an object into elems.
const denseFactor = 4

// minSparsifyElems is the smallest dense elems length at which deletions or growth check whether
// mostly-hole elements should move to sparse storage.
const minSparsifyElems = 2048

// sparsifyFactor is the number of slots per live element from which dense elems move to sparse
// storage. It is larger than denseFactor to avoid oscillating.
const sparsifyFactor = 16

// denseArrayIndices is the maximum array length for which a descending second store
// (such as a[--n] = x) promotes a sparse single-element array into dense elems.
const denseArrayIndices = 1024

// growElems reports whether storing the index i should extend elems.
func growElems(elems []Value, i uint32) bool {
	n := int64(len(elems))
	return int64(i) < int64(cap(elems)) || int64(i) <= n+n/2+16
}

// DeleteElement deletes the dense element at index i of o, which must exist. It moves the
// remaining elements of o to sparse storage when o.elems has become mostly holes, which it
// checks only if o.elems has at least minSparsifyElems slots and i is a multiple of a power of
// two between a sixteenth and an eighth of their number.
func (r *RealmPart) DeleteElement(o *Object, i uint32) {
	o.StoreElement(i, Hole)
	n := len(o.elems)
	if n >= minSparsifyElems {
		mask := uint32(1)<<(bits.Len(uint(n))-4) - 1
		if i&mask == 0 {
			r.sparsifyElems(o)
		}
	}
}

// sparsifyElems moves the non-hole elements of o.elems into o's shape and releases o.elems when
// o is an extensible array or ordinary object and at most one in sparsifyFactor of the slots of
// o.elems holds an element. It reports whether it sparsified o.
func (r *RealmPart) sparsifyElems(o *Object) bool {
	if o.kind != KindArray && o.class != ClassObject || o.flags&(ObjExotic|ObjNotExtensible) != 0 {
		return false
	}
	elems := o.elems
	threshold := len(elems) / sparsifyFactor
	live := 0
	for _, e := range elems {
		if !e.IsHole() {
			live++
			if live > threshold {
				return false
			}
		}
	}
	o.flags |= ObjSparse
	elems = o.detachElems()
	if live > PrivateShapeThreshold && !o.shape.Private {
		o.MakePrivate()
	}
	for idx, e := range elems {
		if !e.IsHole() {
			r.Add(o, r.IndexName(uint32(idx)), e, FlagsData)
		}
	}
	o.leaveElems(elems)
	return true
}

// AddIndex creates the data property with the array index i on o, which has no such own property.
// It reports false when o does not allow it.
func (r *RealmPart) AddIndex(o *Object, i uint32, val Value, flags uint8) bool {
	if o.flags&ObjNotExtensible != 0 {
		return false
	}
	o.touchProtoElems()
	if o.isPacked() {
		var extra int
		if flags == FlagsData && uint(i) == uint(len(o.elems)) {
			if val.o == NumberObject {
				o.appendNum(val.n)
				if o.kind == KindArray {
					o.length = max(o.length, i+1)
				}
				return true
			}
			extra = 1
		}
		o.unpackNums(extra)
	}
	if o.kind == KindArray && i >= o.length {
		if o.flags&ObjFrozenLength != 0 {
			return false
		}
		o.length = i + 1
	}
	n := len(o.elems)
	if flags == FlagsData {
		if uint(i) < uint(n) {
			o.elems[i] = val
			return true
		}
		if uint(i) == uint(n) && n == cap(o.elems) && val.o == NumberObject &&
			(n == packElemsThreshold || o.kind == KindObject && n == packObjectElemsThreshold) &&
			o.tryPackNums(val.n) {
			return true
		}
		if growElems(o.elems, i) {
			if int(i) >= cap(o.elems) && len(o.elems) >= minSparsifyElems && r.sparsifyElems(o) {
				// Dense elems were mostly holes and moved to sparse storage; fall through.
			} else {
				o.ReserveElems(int(i) + 1 - n)
				for uint32(len(o.elems)) < i {
					o.pushElem(Hole)
				}
				o.pushElem(val)
				// The elements may have reached the indices in the shape. Checking only when their
				// number passes a power of two bounds the cost of the checks by that of the growth.
				if o.flags&ObjSparse != 0 && bits.Len(uint(n)) != bits.Len(uint(len(o.elems))) {
					r.densify(o)
				}
				return true
			}
		}
	}
	o.flags |= ObjSparse
	r.Add(o, r.IndexName(i), val, flags)
	// Checking only when the number of properties in the shape reaches a power of two bounds
	// the cost of the checks by that of the additions. The elements would need more than i
	// slots.
	if c := int64(o.shape.Count); flags == FlagsData && c&(c-1) == 0 && (int64(len(o.elems))+c)*denseFactor > int64(i) {
		r.densify(o)
	}
	return true
}

// SetSparseIndex stores val at sparse array index i on o when o is a plain sparse array or object
// with no indexed prototype properties. It returns (stored, handled); when handled is false the
// caller must take the general [[Set]] path.
func (r *RealmPart) SetSparseIndex(o *Object, i uint32, val Value) (stored, handled bool) {
	if o.flags&(ObjSparse|ObjExotic|ObjIsProto) != ObjSparse ||
		(o.class != ClassArray && o.class != ClassObject) ||
		uint(i) < uint(len(o.elems)) || !o.InheritsNoIndex() {
		return false, false
	}
	key := r.IndexKey(i)
	if key != nil {
		if p, ok := o.shape.Lookup(key); ok {
			if p.Flags&(FlagAccessor|FlagWritable) == FlagWritable {
				val.Seal()
				*o.slotAt(int(p.Slot)) = val
				return true, true
			}
			return false, false
		}
	}
	if o.flags&ObjNotExtensible != 0 {
		return false, true
	}
	if o.kind == KindArray && i >= o.length {
		if o.flags&ObjFrozenLength != 0 {
			return false, true
		}
		o.length = i + 1
	}
	if o.kind == KindArray && len(o.elems) == 0 && o.length <= denseArrayIndices && i+2 == o.length {
		if promoteReverseFill(o, i, val) {
			return true, true
		}
	}
	if growElems(o.elems, i) {
		if o.isPacked() {
			o.unpackNums(0)
		}
		n := len(o.elems)
		if int(i) >= cap(o.elems) && n >= minSparsifyElems && r.sparsifyElems(o) {
			// Dense elems were mostly holes and moved to sparse storage; fall through.
		} else {
			val.Seal()
			o.ReserveElems(int(i) + 1 - n)
			for uint32(len(o.elems)) < i {
				o.pushElem(Hole)
			}
			o.pushElem(val)
			if bits.Len(uint(n)) != bits.Len(uint(len(o.elems))) {
				r.densify(o)
			}
			return true, true
		}
	}
	if key == nil {
		key = r.IndexName(i)
	}
	r.Add(o, key, val, FlagsData)
	if c := int64(o.shape.Count); c&(c-1) == 0 && (int64(len(o.elems))+c)*denseFactor > int64(i) {
		r.densify(o)
	}
	return true, true
}

// promoteReverseFill promotes an array holding a single sparse data property at i+1 into dense
// elems when i is stored next, keeping reverse fills (such as a[--n] = x) in dense storage.
func promoteReverseFill(o *Object, i uint32, val Value) bool {
	s := o.shape
	if s.Private || s.Count != 1 || s.Parent == nil || s.Parent.Count != 0 || s.Key.kind != KindString {
		return false
	}
	prev, ok := StringIndex(s.Key.Text())
	if !ok || prev != i+1 {
		return false
	}
	p, ok := s.Lookup(s.Key)
	if !ok || p.Flags != FlagsData {
		return false
	}
	prevVal := *o.slotAt(int(p.Slot))
	val.Seal()
	o.ReserveElems(int(o.length))
	for uint32(len(o.elems)) < i {
		o.pushElem(Hole)
	}
	o.pushElem(val)
	o.pushElem(prevVal)
	o.ensureArraySlotMeta()
	o.shape = s.Parent
	slots := o.detachSlots(0, 0)
	o.leaveSlots(slots)
	o.flags &^= ObjSparse
	return true
}

// ShiftSparseElements removes the first element of a plain sparse array whose elements are stored
// in a private shape, shifts its remaining sparse index properties down by one, and returns the
// removed value. It reports false and leaves o unchanged when the general shift path is needed.
func (r *RealmPart) ShiftSparseElements(o *Object) (Value, bool) {
	if o.kind != KindArray || o.flags&(ObjSparse|ObjExotic|ObjIsProto|ObjNotExtensible|ObjFrozenLength) != ObjSparse ||
		len(o.elems) != 0 || !o.shape.Private || !o.InheritsNoIndex() {
		return Undefined, false
	}
	if o.length == 0 {
		return Undefined, true
	}
	old := o.shape
	for slot, k := range old.Order {
		r.PollAtIndex(int64(slot))
		if k == nil {
			continue
		}
		if k.kind != KindString {
			return Undefined, false
		}
		if _, ok := StringIndex(k.Text()); !ok {
			return Undefined, false
		}
		if old.Table[k].Flags != FlagsData {
			return Undefined, false
		}
	}
	o.ensureArraySlotMeta()
	s := old.handOver()
	o.shape = s
	clear(s.Table)
	first := Undefined
	for slot, k := range s.Order {
		if k == nil {
			continue
		}
		idx, _ := StringIndex(k.Text())
		if idx == 0 {
			first = *o.slotAt(slot)
			s.Order[slot] = nil
			*o.slotAt(slot) = Value{}
			s.Count--
			continue
		}
		nk := r.IndexName(idx - 1)
		s.Order[slot] = nk
		s.Table[nk] = Prop{
			Slot:  int32(slot),
			Flags: FlagsData,
		}
	}
	n := len(s.Order)
	for n > 0 && s.Order[n-1] == nil {
		n--
	}
	s.Order = s.Order[:n]
	o.truncateSlots(n)
	if n-int(s.Count) > int(s.Count) {
		o.compact()
	}
	o.shrinkPrivate()
	if s.Count == 0 {
		o.flags &^= ObjSparse
	}
	o.length--
	return first, true
}

// densify moves the array index properties of o from its shape to elems, and clears ObjSparse,
// when they are all writable, enumerable and configurable data properties and elems would have
// at most denseFactor slots per element.
func (r *RealmPart) densify(o *Object) {
	if o.kind != KindArray && o.class != ClassObject || o.flags&(ObjExotic|ObjNotExtensible) != 0 {
		return
	}
	// The new shape adds the named properties to root, which keeps its own properties, if any,
	// in the first base slots.
	s := o.shape
	var root *Shape
	var base int
	if s.Private {
		root = r.RootShape(s.Proto, s.Realm, s.Family)
	} else {
		root = s
		for root.Parent != nil {
			root = root.Parent
		}
		base = int(root.Count)
	}
	keys := s.Keys()
	var count int64
	end := int64(len(o.elems))
	for j, k := range keys {
		if k.kind != KindString {
			continue
		}
		i, ok := StringIndex(k.Text())
		if !ok {
			continue
		}
		if j < base {
			return
		}
		if p, _ := s.Lookup(k); p.Flags != FlagsData {
			return
		}
		count++
		end = max(end, int64(i)+1)
	}
	if (int64(len(o.elems))+count)*denseFactor < end {
		return
	}
	present := count
	for _, e := range o.elems {
		if !e.IsHole() {
			present++
		}
	}
	if present*denseFactor < end {
		return
	}

	o.ReserveElems(int(end) - len(o.elems))
	for int64(len(o.elems)) < end {
		o.pushElem(Hole)
	}
	o.ensureArraySlotMeta()
	o.shape = root
	slots := o.detachSlots(base, o.SlotCount()-int(count))
	for _, k := range keys[base:] {
		p, _ := s.Lookup(k)
		if k.kind == KindString {
			if i, ok := StringIndex(k.Text()); ok {
				o.elems[i] = slots[p.Slot]
				continue
			}
		}
		r.Add(o, k, slots[p.Slot], p.Flags)
	}
	o.leaveSlots(slots)
	o.flags &^= ObjSparse
	if o.kind != KindArray {
		// The shape may be one that o had before, with other slots. The inline caches of
		// global variables point into the slots of the global object while it keeps its
		// shape, so o gets a new one.
		o.MakePrivate()
	}
	r.TouchProto(o)
}
