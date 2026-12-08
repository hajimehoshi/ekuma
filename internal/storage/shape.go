// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"maps"
	"slices"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/shortstrings"
)

type Prop struct {
	Slot  int32
	Flags uint8
}

type ShapeKey struct {
	Key   *Object
	Flags uint8
}

// PrivateShapeThreshold is the number of properties above which an object stops sharing its shape.
const PrivateShapeThreshold = 128

// A shapeFamily determines which receivers can share a tree of named property layouts.
type shapeFamily uint8

const (
	OrdinaryRoot shapeFamily = iota
	ArrayRoot
	TypedArrayRoot
	LazyFunctionRoot
	// These families start a separate tree for each request.
	DelegatedRoot
	PrimitiveStringRoot
)

// Shape describes the layout of an object: which property lives in which slot, and the prototype.
//
// The root fixes the creation realm, prototype, and behavior of named properties. Objects built
// from that root by adding the same properties in the same order share a shape, until one
// gets a private shape, which is changed in place.
//
// A shared shape never changes, so an inline cache that remembers one stays valid for as long
// as the prototypes it looked through keep their properties.
type Shape struct {
	// Space and Realm identify where the objects with this shape were created.
	Space *Space
	Realm *RealmPart

	Proto  *Object
	Parent *Shape
	root   *Shape

	// Key is the property this shape adds to Parent, stored in slot Count-1.
	// It is an interned string or a symbol.
	Key    *Object
	Flags  uint8
	Family shapeFamily

	// enumerable tells whether a shared shape has an enumerable property whose key is a
	// string, once that is known: one of the enumerable* values.
	enumerable uint8

	Count int32

	// Table maps every property of the shape to its slot. A private shape always has one.
	// A shared shape with more than smallShapeSize properties builds it on first lookup,
	// or takes it over from its parent.
	Table map[*Object]Prop

	// Transitions maps a property to the shared shape that adds it to this one.
	Transitions transitionTable

	// Small lists the properties of a shared shape with at most smallShapeSize properties,
	// by slot. It is nil for any other shape.
	Small []ShapeEntry

	Private bool

	// renewOnAdd is set on a private shape when a cache relies on a key being absent.
	// Adding a property must then give the object a new shape.
	renewOnAdd bool

	// flatBased is set for a shared shape without parent that has properties of its own
	// (see [Space.FinishBuiltins]) and for the shapes that add properties to it. Such a shape with
	// more than smallShapeSize properties keeps a table from the start.
	flatBased bool

	// plainData is set when every transition from root to this shape added a string-keyed
	// property with FlagsData.
	plainData bool

	// extraSlots is the number of extra property slots reserved for new instances of this shape,
	// up to maxInstanceSlots.
	extraSlots uint8

	// transSlot indexes [Space.transCache] for fast lookup of a recent transition from
	// this shape.
	transSlot uint8

	// allocCount counts instances allocated at this shape while extraSlots is non-zero.
	allocCount uint8

	// extraEpoch is the GC epoch in which extraSlots was last checked.
	extraEpoch uint32

	// sample is a weakly-held recent instance allocated at this shape, used to measure the
	// actual property count reached by typical instances.
	sample weak.Pointer[Object]

	// ReadID identifies this shape in its agent's megamorphic read caches. Zero is unassigned.
	ReadID uint32

	// Order lists the keys of a private shape in insertion order, at the indices of their
	// slots. A deleted key leaves nil behind until the shape is compacted, so Count is the number
	// of keys and len(Order) the number of slots.
	Order []*Object

	// deletion is the result of the last deletion of a property from a shared shape, or nil.
	deletion *deletion
}

// deletion is the shared shape that deleting the property key from a shared shape gives.
type deletion struct {
	key          *Object
	shape        weak.Pointer[Shape]
	slot         int32
	configurable bool
}

// ShapeEntry is a property of a shape and where it is.
type ShapeEntry struct {
	Key *Object
	Prop
}

// transCacheEntry caches one recent shape transition in [Space.transCache].
// The table itself is held weakly so garbage collection clears all cached references.
type transCacheEntry struct {
	from  *Shape
	key   *Object
	to    *Shape
	flags uint8
}

// transitionTable maps a property to the shared shape that adds it to a shape.
// The zero value is an empty table.
type transitionTable struct {
	// only is the shape of the sole transition while there is only one, and zero otherwise.
	// Its Key and Flags are the key of the transition.
	only weak.Pointer[Shape]

	// rest holds the transitions once there is more than one.
	rest sweptTable[ShapeKey, Shape]
}

// Get returns the shape under k, or nil.
func (t *transitionTable) Get(k ShapeKey) *Shape {
	if s := t.only.Value(); s != nil {
		if s.Key == k.Key && s.Flags == k.Flags {
			return s
		}
		return nil
	}
	return t.rest.get(k)
}

// put adds s under the key that s adds to its parent, which the table must not have.
func (t *transitionTable) put(s *Shape) {
	if t.rest.Entries == nil {
		only := t.only.Value()
		if only == nil {
			t.only = weak.Make(s)
			return
		}
		t.only = weak.Pointer[Shape]{}
		t.rest.put(ShapeKey{
			Key:   only.Key,
			Flags: only.Flags,
		}, only, transitionsMinSweep, true, nil)
	}
	if len(s.Key.Text()) > 1024 && len(t.rest.Entries) > 0 && currentGCEpoch() != t.rest.epoch {
		t.rest.sweep(nil)
	}
	t.rest.put(ShapeKey{
		Key:   s.Key,
		Flags: s.Flags,
	}, s, transitionsMinSweep, true, nil)
}

// empty reports whether no transition was ever added.
func (t *transitionTable) empty() bool {
	return t.only == (weak.Pointer[Shape]{}) && t.rest.Entries == nil
}

// Len returns the number of entries.
func (t *transitionTable) Len() int {
	if t.only.Value() != nil {
		return 1
	}
	return len(t.rest.Entries)
}

// transitionsMinSweep is the number of transitions from one shape below which its table is not
// swept.
const transitionsMinSweep = 8

// smallShapeSize is the number of properties up to which a shared shape is searched linearly.
const smallShapeSize = 8

func (s *Shape) Lookup(key *Object) (Prop, bool) {
	if s.Small == nil {
		if s.Table == nil {
			s.Table = make(map[*Object]Prop, s.Count)
			for t := s; t.Parent != nil; t = t.Parent {
				s.Table[t.Key] = Prop{
					Slot:  t.Count - 1,
					Flags: t.Flags,
				}
			}
		}
		p, ok := s.Table[key]
		return p, ok
	}
	for _, e := range s.Small {
		if e.Key == key {
			return e.Prop, true
		}
	}
	return Prop{}, false
}

// Keys returns the property keys in insertion order. The result must not be modified.
func (s *Shape) Keys() []*Object {
	if s.Private {
		if len(s.Order) != int(s.Count) {
			return slices.DeleteFunc(slices.Clone(s.Order), func(k *Object) bool {
				return k == nil
			})
		}
		return s.Order
	}
	keys := make([]*Object, s.Count)
	t := s
	for ; t.Parent != nil; t = t.Parent {
		keys[t.Count-1] = t.Key
	}
	// A shared shape without parent may have properties of its own: see [Space.FinishBuiltins].
	for _, e := range t.Small {
		keys[e.Slot] = e.Key
	}
	for k, p := range t.Table {
		keys[p.Slot] = k
	}
	return keys
}

// StringKeys returns the property keys of s that are strings, in insertion order.
func (s *Shape) StringKeys() []PropKey {
	if s.Private {
		keys := make([]PropKey, 0, len(s.Order))
		for _, k := range s.Order {
			if k != nil && k.Kind == KindString {
				keys = append(keys, NamedKey(k))
			}
		}
		return keys
	}
	keys := make([]PropKey, s.Count)
	t := s
	for ; t.Parent != nil; t = t.Parent {
		keys[t.Count-1] = NamedKey(t.Key)
	}
	for _, e := range t.Small {
		keys[e.Slot] = NamedKey(e.Key)
	}
	for k, p := range t.Table {
		keys[p.Slot] = NamedKey(k)
	}
	return slices.DeleteFunc(keys, PropKey.IsSymbol)
}

// Values of Shape.enumerable.
const (
	enumerableUnknown uint8 = iota
	enumerableNone
	enumerableSome
)

// HasEnumerableString reports whether s has an enumerable property whose key is a string, checking
// for an interruption while it looks at many.
func (s *Shape) HasEnumerableString() bool {
	if s.Private {
		var n int
		for k, p := range s.Table {
			if isEnumerableString(k, p.Flags) {
				return true
			}
			if n++; n%PollInterval == 0 {
				s.Space.Poll()
			}
		}
		return false
	}
	// A shared shape does not change.
	if s.enumerable == enumerableUnknown {
		s.enumerable = enumerableNone
		if s.sharedHasEnumerableString() {
			s.enumerable = enumerableSome
		}
	}
	if ValidateExec {
		s.checkEnumerable()
	}
	return s.enumerable == enumerableSome
}

// sharedHasEnumerableString reports whether the shared shape s has an enumerable property
// whose key is a string.
func (s *Shape) sharedHasEnumerableString() bool {
	t := s
	for ; t.Parent != nil; t = t.Parent {
		if isEnumerableString(t.Key, t.Flags) {
			return true
		}
	}
	// A shared shape without parent may have properties of its own: see [Space.FinishBuiltins].
	for _, e := range t.Small {
		if isEnumerableString(e.Key, e.Flags) {
			return true
		}
	}
	for k, p := range t.Table {
		if isEnumerableString(k, p.Flags) {
			return true
		}
	}
	return false
}

// With returns the shared shape that has key in addition to the properties of s.
func (s *Shape) With(key *Object, flags uint8) *Shape {
	sp := s.Space
	var cache *[256]transCacheEntry
	if sp != nil {
		if cache = sp.transCache.Value(); cache != nil {
			e := &cache[s.transSlot]
			if e.from == s && e.key == key && e.flags == flags {
				return e.to
			}
		}
	}
	k := ShapeKey{
		Key:   key,
		Flags: flags,
	}
	if t := s.Transitions.Get(k); t != nil {
		if sp != nil {
			if cache == nil {
				cache = new([256]transCacheEntry)
				sp.transCache = weak.Make(cache)
			}
			cache[s.transSlot] = transCacheEntry{
				from:  s,
				key:   key,
				to:    t,
				flags: flags,
			}
		}
		return t
	}
	var transSlot uint8
	if sp != nil {
		sp.nextTransSlot++
		transSlot = sp.nextTransSlot
	}
	t := &Shape{
		Space:     sp,
		Realm:     s.Realm,
		Proto:     s.Proto,
		Family:    s.Family,
		Parent:    s,
		root:      s.root,
		Key:       key,
		Flags:     flags,
		Count:     s.Count + 1,
		plainData: s.plainData && flags == FlagsData && key.Kind == KindString,
		transSlot: transSlot,
	}
	if t.Count <= smallShapeSize {
		t.Small = append(make([]ShapeEntry, 0, t.Count), s.Small...)
		t.Small = append(t.Small, ShapeEntry{
			Key:   key,
			Slot:  s.Count,
			Flags: flags,
		})
	}
	switch {
	case s.flatBased:
		t.flatBased = true
		if t.Small == nil {
			// The chain of t does not list the properties of its base, so t cannot build its
			// table from the chain.
			t.Table = make(map[*Object]Prop, t.Count)
			maps.Copy(t.Table, s.Table)
			for _, e := range s.Small {
				t.Table[e.Key] = e.Prop
			}
			t.Table[key] = Prop{
				Slot:  s.Count,
				Flags: flags,
			}
		}
	case s.Table != nil && s.Transitions.empty() && !s.Private:
		// An object that gains properties one by one looks each intermediate shape up once, so the
		// first child takes over the table, and s builds a new one only if it is looked up again.
		t.Table, s.Table = s.Table, nil
		t.Table[key] = Prop{
			Slot:  s.Count,
			Flags: flags,
		}
	}
	s.Transitions.put(t)
	d := 1
	for p := s; p != nil && d <= maxInstanceSlots; p = p.Parent {
		p.extraSlots = max(p.extraSlots, uint8(d))
		d++
	}
	return t
}

// checkExtraSlots updates extraSlots from a previously sampled instance or, when no live sample
// is available, from the live shape transition tree. It returns whether the caller should record
// the newly allocated instance as the next sample.
func (s *Shape) checkExtraSlots() bool {
	if prev := s.sample.Value(); prev != nil {
		s.sample = weak.Pointer[Object]{}
		used := max(int(prev.shape.Count)-int(s.Count), 0)
		s.extraSlots = uint8(min(used, maxInstanceSlots))
		s.extraEpoch = currentGCEpoch()
		return false
	}
	ep := currentGCEpoch()
	if ep == s.extraEpoch {
		return false
	}
	s.refreshExtraSlots()
	if s.extraSlots == 0 {
		s.extraEpoch = ep
		return false
	}
	return true
}

// refreshExtraSlots recomputes extraSlots by walking live transitions from s.
func (s *Shape) refreshExtraSlots() {
	var n uint8
	for t := s; n < maxInstanceSlots; {
		next := t.Transitions.only.Value()
		if next != nil {
			n++
			t = next
			continue
		}
		if t.Transitions.rest.Entries != nil {
			var best uint8
			for _, ref := range t.Transitions.rest.Entries {
				c := ref.strong
				if c == nil {
					c = ref.weak.Value()
				}
				if c != nil {
					best = max(best, 1+c.extraSlots)
				}
			}
			n = min(n+best, maxInstanceSlots)
		}
		break
	}
	s.extraSlots = n
}

// maxReadded is the largest number of properties after a deleted one for which the deletion
// gives a shared shape.
const maxReadded = 16

// Without returns the shared shape with the properties of the shared shape s other than key, in
// the same order and with the same attributes. It returns nil when the chain of s does not add
// key or adds more than maxReadded properties after it.
func (s *Shape) Without(key *Object) *Shape {
	if d := s.deletion; d != nil && d.key == key {
		if t := d.shape.Value(); t != nil {
			return t
		}
	}
	// The properties after key, from the last one. Each can make a shape that the tree of shapes
	// did not have yet.
	var buf [maxReadded]ShapeKey
	later := buf[:0]
	p := s
	for p != nil && p.Key != key {
		if len(later) == maxReadded {
			return nil
		}
		later = append(later, ShapeKey{
			Key:   p.Key,
			Flags: p.Flags,
		})
		p = p.Parent
	}
	if p == nil {
		return nil
	}
	t := p.Parent
	for _, k := range slices.Backward(later) {
		t = t.With(k.Key, k.Flags)
	}
	if s.deletion == nil {
		s.deletion = &deletion{}
	}
	s.deletion.key = key
	s.deletion.shape = weak.Make(t)
	s.deletion.slot = p.Count - 1
	s.deletion.configurable = p.Flags&FlagConfigurable != 0
	return t
}

// privateCopy returns a private shape with the properties of s in the same slots.
func (s *Shape) privateCopy() *Shape {
	return s.privateCopyBuilt(false, false, false)
}

func (s *Shape) privateCopyBuilt(exact, seal, freeze bool) *Shape {
	hint := int(s.Count)
	if !exact {
		hint += 8
	}
	t := &Shape{
		Space:   s.Space,
		Realm:   s.Realm,
		Proto:   s.Proto,
		Family:  s.Family,
		Count:   s.Count,
		Table:   make(map[*Object]Prop, hint),
		Private: true,
	}
	if s.Private {
		t.Order = slices.Clone(s.Order)
		for k, p := range s.Table {
			if seal && k.Class != ClassPrivateName {
				p.Flags &^= FlagConfigurable
				if freeze && p.Flags&FlagAccessor == 0 {
					p.Flags &^= FlagWritable
				}
			}
			t.Table[k] = p
		}
		return t
	}
	if s.Count == 0 {
		return t
	}
	order := make([]*Object, s.Count)
	cur := s
	for ; cur.Parent != nil; cur = cur.Parent {
		idx := cur.Count - 1
		order[idx] = cur.Key
		f := cur.Flags
		if seal && cur.Key.Class != ClassPrivateName {
			f &^= FlagConfigurable
			if freeze && f&FlagAccessor == 0 {
				f &^= FlagWritable
			}
		}
		t.Table[cur.Key] = Prop{
			Slot:  idx,
			Flags: f,
		}
	}
	for _, e := range cur.Small {
		order[e.Slot] = e.Key
		f := e.Flags
		if seal && e.Key.Class != ClassPrivateName {
			f &^= FlagConfigurable
			if freeze && f&FlagAccessor == 0 {
				f &^= FlagWritable
			}
		}
		t.Table[e.Key] = Prop{
			Slot:  e.Slot,
			Flags: f,
		}
	}
	for key, p := range cur.Table {
		order[p.Slot] = key
		if seal && key.Class != ClassPrivateName {
			p.Flags &^= FlagConfigurable
			if freeze && p.Flags&FlagAccessor == 0 {
				p.Flags &^= FlagWritable
			}
		}
		t.Table[key] = p
	}
	t.Order = order
	return t
}

// SealOrFreezePlain seals or freezes o in one pass and reports whether it did. It does nothing
// unless o is an ordinary object that has no elements and no sparse storage, is not a global
// object, and has at most [PollInterval] properties.
func (o *Object) SealOrFreezePlain(frozen bool) bool {
	if o.Kind != KindObject || o.Class != ClassObject || o.flags&(ObjExotic|ObjSparse) != 0 || len(o.elems) != 0 || o.Pinned&PinnedGlobalSlots != 0 {
		return false
	}
	s := o.shape
	if s.Count > PollInterval {
		return false
	}
	o.flags |= ObjNotExtensible
	if !s.Private {
		o.shape = s.privateCopyBuilt(true, true, frozen)
		if o.flags&ObjIsProto != 0 {
			o.shape.Space.ProtoEpoch++
		}
		return true
	}
	changedWritable := false
	for k, p := range s.Table {
		if k.Class == ClassPrivateName {
			continue
		}
		f := p.Flags &^ FlagConfigurable
		if frozen && f&FlagAccessor == 0 {
			if f&FlagWritable != 0 {
				changedWritable = true
			}
			f &^= FlagWritable
		}
		if f != p.Flags {
			p.Flags = f
			s.Table[k] = p
		}
	}
	if changedWritable {
		o.shape = s.handOver()
		if o.flags&ObjIsProto != 0 {
			o.shape.Space.ProtoEpoch++
		}
	}
	return true
}

// handOver returns a new private shape with the properties of the private shape s, which
// it takes from s. Only the object that has s may call it.
func (s *Shape) handOver() *Shape {
	t := &Shape{
		Space:   s.Space,
		Realm:   s.Realm,
		Proto:   s.Proto,
		Family:  s.Family,
		Count:   s.Count,
		Table:   s.Table,
		Private: true,
		Order:   s.Order,
	}
	s.Table = nil
	s.Order = nil
	return t
}

// DateShape returns the shape of a new Date with %Date.prototype% as its prototype.
func (r *RealmPart) DateShape() *Shape {
	proto := r.Intrinsic(IntrinsicDatePrototype)
	if s := r.Shapes.date; s != nil && s.Proto == proto {
		return s
	}
	s := r.ShapeFor(proto)
	r.Shapes.date = s
	return s
}

// shapeTable holds the shapes that new objects start with.
type shapeTable struct {
	// ShortStrings are immutable sentinels. Per-string caches belong to materialized objects.
	ShortStrings         *[shortstrings.MaxBytes + 1]*Object
	NullProto            [DelegatedRoot]*Shape
	Object               *Shape
	Array                *Shape
	Function             *Shape
	MaterializedFunction *Shape
	String               *Shape
	IterResult           *Shape
	Arguments            *Shape
	date                 *Shape

	// regExp is the shape of a new RegExp object whose prototype is %RegExp.prototype%,
	// once one was made.
	regExp *Shape

	// Proxy is the shape of a new Proxy object. It has no prototype, so that a lookup in shapes
	// stops at a proxy, and only ever gains private names.
	Proxy *Shape
}

// NewShape returns a new empty shared shape for objects whose prototype is proto.
func (sp *Space) NewShape(proto *Object, r *RealmPart, family shapeFamily) *Shape {
	if proto != nil {
		sp.markPrototype(proto)
	}
	sp.nextTransSlot++
	s := &Shape{
		Space:     sp,
		Realm:     r,
		Proto:     proto,
		Family:    family,
		Small:     []ShapeEntry{},
		plainData: true,
		transSlot: sp.nextTransSlot,
	}
	s.root = s
	return s
}

// ShapeFor returns the ordinary root shape in r for prototype proto, which may be nil.
func (r *RealmPart) ShapeFor(proto *Object) *Shape {
	return r.ShapeForRealm(proto, r)
}

// ShapeForRealm returns the ordinary root shape in r for prototype proto, which may be nil.
func (sp *Space) ShapeForRealm(proto *Object, r *RealmPart) *Shape {
	if proto == nil {
		return r.Shapes.NullProto[OrdinaryRoot]
	}
	return proto.ensureMeta().protoShapes.forRealm(sp, proto, r, OrdinaryRoot)
}

// RootShape returns the root shape for receivers of family with the prototype proto in r.
// Receivers of a family before [DelegatedRoot] share it; each call for another family makes a
// new one.
func (sp *Space) RootShape(proto *Object, r *RealmPart, family shapeFamily) *Shape {
	if family == OrdinaryRoot {
		return sp.ShapeForRealm(proto, r)
	}
	if family >= DelegatedRoot {
		return sp.NewShape(proto, r, family)
	}
	if proto == nil {
		s := &r.Shapes.NullProto[family]
		if *s == nil {
			*s = sp.NewShape(nil, r, family)
		}
		return *s
	}
	m := proto.ensureMeta()
	if m.otherProtoShapes == nil {
		m.otherProtoShapes = new([DelegatedRoot - ArrayRoot]prototypeShapeCache)
	}
	return m.otherProtoShapes[family-ArrayRoot].forRealm(sp, proto, r, family)
}

type prototypeShapeCache struct {
	local *Shape
	// A prototype can outlive the realm that created an object with it.
	foreign weak.Pointer[Shape]
}

func (c *prototypeShapeCache) forRealm(sp *Space, proto *Object, r *RealmPart, family shapeFamily) *Shape {
	if proto.shape.Realm != r {
		if s := c.foreign.Value(); s != nil && s.Realm == r {
			return s
		}
		s := sp.NewShape(proto, r, family)
		c.foreign = weak.Make(s)
		return s
	}
	// The shape is stored on proto, so that it and the shapes derived from it are collected
	// together with proto.
	if c.local == nil {
		c.local = sp.NewShape(proto, r, family)
	}
	return c.local
}

// FunctionShapeFor returns the root for functions whose initial named properties are still implicit.
func (r *RealmPart) FunctionShapeFor(proto *Object) *Shape {
	return r.RootShape(proto, r, LazyFunctionRoot)
}

// RenewShape gives o a private shape with the properties of its shape, which no inline cache
// has seen.
func (o *Object) RenewShape() {
	if o.shape.Private {
		o.shape = o.shape.handOver()
	} else {
		o.shape = o.shape.privateCopy()
	}
}

// compact removes the deleted slots of the private shape of o.
func (o *Object) compact() {
	s := o.shape
	if !s.Private || len(s.Order) == int(s.Count) {
		return
	}
	o.ensureArraySlotMeta()
	slots := o.slotsSlice()
	n := 0
	for i, k := range s.Order {
		if k == nil {
			continue
		}
		p := s.Table[k]
		p.Slot = int32(n)
		s.Table[k] = p
		s.Order[n] = k
		slots[n] = slots[i]
		n++
	}
	clear(s.Order[n:])
	s.Order = s.Order[:n]
	o.truncateSlots(n)
}

const minPrivateShrinkCap = 64

// shrinkPrivate rebuilds the table and order slice of o's private shape when the order slice has
// a capacity of at least minPrivateShrinkCap and at most a quarter of it is in use, and then the
// slot buffer of o under the same rule.
func (o *Object) shrinkPrivate() {
	s := o.shape
	if cap(s.Order) < minPrivateShrinkCap || len(s.Order) > cap(s.Order)/4 {
		return
	}
	if len(s.Order) == 0 {
		s.Order = nil
	} else {
		order := make([]*Object, len(s.Order))
		copy(order, s.Order)
		s.Order = order
	}
	table := make(map[*Object]Prop, len(s.Table))
	maps.Copy(table, s.Table)
	s.Table = table
	if slots := o.slotsSlice(); cap(slots) >= minPrivateShrinkCap && len(slots) <= cap(slots)/4 {
		if len(slots) == 0 {
			o.setSlots(nil)
		} else {
			next := make([]Value, len(slots))
			copy(next, slots)
			o.setSlots(next)
		}
	}
}

// rebuildShape preserves the slots of o when its prototype or named property behavior changes.
func (sp *Space) rebuildShape(o *Object, proto *Object, family shapeFamily) {
	old := o.shape
	if old.Private {
		s := old.privateCopy()
		s.Proto = proto
		s.Family = family
		if proto != nil {
			sp.markPrototype(proto)
		}
		o.shape = s
		return
	}
	s := sp.RootShape(proto, old.Realm, family)
	for _, k := range old.Keys() {
		p, _ := old.Lookup(k)
		s = s.With(k, p.Flags)
	}
	o.shape = s
}

// MakePrivate gives o a shape of its own, so that no inline cache filled for another object applies to it.
func (o *Object) MakePrivate() {
	if !o.shape.Private {
		o.shape = o.shape.privateCopy()
	}
}

// builtinLayout is the state of the creation of the built-in objects.
type builtinLayout struct {
	// building is set between [Space.StartBuiltins] and [Space.FinishBuiltins].
	building bool

	// Objects are the objects that a property addition gave a private shape while building.
	Objects []*Object
}

// StartBuiltins starts the creation of built-in objects if no creation is in progress.
// The caller that starts creation must end it with [Space.FinishBuiltins].
func (sp *Space) StartBuiltins() bool {
	if sp.Builtins.building {
		return false
	}
	sp.Builtins.building = true
	sp.Strings.StartKeeping()
	return true
}

// FinishBuiltins ends the creation of the built-in objects.
func (sp *Space) FinishBuiltins() {
	for _, o := range sp.Builtins.Objects {
		o.shareShape()
	}
	sp.Builtins = builtinLayout{}
	sp.Strings.EndKeeping()
	sp.ProtoEpoch++
}

// shareShape turns the private shape of o, unless o is not extensible, into a shared shape
// without parent that holds all the properties itself, so that inline caches apply to o. The
// shape must not change afterwards.
func (o *Object) shareShape() {
	s := o.shape
	if !s.Private || o.flags&ObjNotExtensible != 0 {
		return
	}
	o.compact()
	s = o.shape
	// The keys of a private shape are in the order of their slots.
	s.Private = false
	s.flatBased = true
	order := s.Order
	s.Order = nil
	if s.Count <= smallShapeSize {
		s.Small = make([]ShapeEntry, len(order))
		for i, k := range order {
			s.Small[i] = ShapeEntry{
				Key:  k,
				Prop: s.Table[k],
			}
		}
		s.Table = nil
	}
}
