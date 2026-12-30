// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ekumavalidate

package heap

import (
	"fmt"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// peekKind is the kind of the outcome of a lookup that runs no JavaScript.
type peekKind uint8

const (
	// PeekMiss is the end of the prototype chain.
	PeekMiss peekKind = iota

	// PeekNumericMiss is a typed array that answers for a key that is not an array index.
	PeekNumericMiss

	PeekData
	PeekAccessor

	// PeekLength is the length of an array or a primitive string, which has no slot.
	PeekLength

	// PeekOpaque is an object that has to perform the operation itself.
	PeekOpaque
)

type Peeked struct {
	kind   peekKind
	holder *Object
	prop   Prop

	// length is the value of a PeekLength.
	length float64

	// why describes the object of a PeekOpaque.
	why string
}

func NewPeekedData(holder *Object, prop Prop) Peeked {
	return Peeked{
		kind:   PeekData,
		holder: holder,
		prop:   prop,
	}
}

func NewPeekedOpaque(holder *Object, why string) Peeked {
	return Peeked{
		kind:   PeekOpaque,
		holder: holder,
		why:    why,
	}
}

func (p Peeked) Kind() peekKind  { return p.kind }
func (p Peeked) Holder() *Object { return p.holder }
func (p Peeked) Prop() Prop      { return p.prop }
func (p Peeked) Length() float64 { return p.length }

// Unpacked returns the boxed sibling shape when s is a packedNum shape, or nil.
func (s *Shape) Unpacked() *Shape {
	return s.unpacked
}

// LookupTransition returns the existing shared transition from s (or its boxed sibling when
// s is a packedNum shape) for key and flags without allocating, polling, or mutating caches.
func (s *Shape) LookupTransition(key *Object, flags uint8) *Shape {
	if s.unpacked != nil {
		s = s.unpacked
	}
	return s.transitions.get(key, flags)
}

// IsAddedDataShape reports whether next is the shared shape that adds the data property key to s.
func (s *Shape) IsAddedDataShape(key *Object, next *Shape) bool {
	if s.unpacked != nil {
		s = s.unpacked
	}
	return next.parent == s && next.key == key && next.flags == FlagsData && next.count == s.count+1 &&
		!next.private && next.proto == s.proto && next.realm == s.realm && next.family == s.family
}

// IsEmptyOrdinaryRoot reports whether s is an empty shared ordinary root shape for proto in r and sp.
func (s *Shape) IsEmptyOrdinaryRoot(proto *Object, r *RealmPart, sp *Space) bool {
	return s.proto == proto && s.realm == r && s.space == sp && s.family == OrdinaryRoot && s.parent == nil && s.count == 0 && !s.private
}

// Slot returns the slot of a data property or an accessor property.
func (p *Peeked) Slot() *Value {
	return p.holder.slotAt(int(p.prop.slot))
}

// Value returns the value of a data property, supporting both boxed and packed numeric slots.
func (p *Peeked) Value() Value {
	return p.holder.readSlot(int(p.prop.slot))
}

func (p *Peeked) String() string {
	switch p.kind {
	case PeekMiss:
		return "no property"
	case PeekNumericMiss:
		return "no property of a typed array"
	case PeekData:
		return fmt.Sprintf("a data property in slot %d of the object %p with the attributes %#x", p.prop.slot, p.holder, p.prop.flags)
	case PeekAccessor:
		v := p.Slot()
		if v.o.class == classDeferredAccessor {
			return fmt.Sprintf("a deferred accessor property in slot %d of the object %p", p.prop.slot, p.holder)
		}
		a := ValueAccessor(*v)
		return fmt.Sprintf("an accessor property in slot %d of the object %p with the getter %p and the setter %p", p.prop.slot, p.holder, a.getter, a.setter)
	case PeekLength:
		return fmt.Sprintf("the length %v", p.length)
	}
	return "an operation of " + p.why
}

// RealmPeek looks the named property key of v up without running JavaScript.
func RealmPeek(r *RealmPart, v Value, key *Object) Peeked {
	start := v.o
	switch {
	case v.IsNullish():
		return Peeked{
			kind: PeekOpaque,
			why:  "a value without properties",
		}
	case v.o == numberObject:
		start = RealmIntrinsic(r, IntrinsicNumberPrototype)
	case v.IsString():
		if key == r.Key(KeyLength) {
			return Peeked{
				kind:   PeekLength,
				length: float64(v.StringLengthUnpolled()),
			}
		}
		start = RealmIntrinsic(r, IntrinsicStringPrototype)
		if !ObjectIsProto(start) {
			panic("storage: unmarked string prototype")
		}
	case v.IsBool():
		start = RealmIntrinsic(r, IntrinsicBooleanPrototype)
	case v.IsSymbol():
		start = RealmIntrinsic(r, IntrinsicSymbolPrototype)
	case v.IsBigInt():
		start = RealmIntrinsic(r, IntrinsicBigIntPrototype)
	}
	return RealmPeekFrom(r, start, key)
}

// RealmPeekFrom is [RealmPeek] from the object start on.
func RealmPeekFrom(r *RealmPart, start, key *Object) Peeked {
	for h := start; h != nil; h = h.shape.proto {
		p, why := SpacePeekOwn(r.Space, h, key)
		if why != "" {
			return Peeked{
				kind:   PeekOpaque,
				holder: h,
				why:    why,
			}
		}
		if p.kind != PeekMiss {
			if h != start && !ObjectIsProto(h) {
				panic("storage: unmarked prototype in property lookup")
			}
			return p
		}
	}
	return Peeked{}
}

// SpacePeekOwn looks the own named property key of h up. why describes h when h has to perform the
// operation itself.
func SpacePeekOwn(sp *Space, h, key *Object) (p Peeked, why string) {
	switch {
	case h.class == ClassProxy:
		return Peeked{}, "a proxy"
	case h.class == ClassModuleNamespace:
		return Peeked{}, "a module namespace"
	case h.class == ClassLazy:
		return Peeked{}, "an object whose properties are not defined yet"
	case h.kind == KindArray && key == sp.Key(KeyLength):
		return Peeked{
			kind:   PeekLength,
			holder: h,
			length: float64(h.length),
		}, ""
	case ObjectIsLazyPrototype(h):
		if h == h.shape.realm.intrinsics[IntrinsicObjectPrototype] && !IsObjectPrototypeKey(key) {
			return Peeked{kind: PeekMiss}, ""
		}
		return Peeked{}, "a prototype whose properties are not defined yet"
	case ObjectFn(h) != nil && !h.fn.materialized && SpaceIsLazyKey(sp, key):
		return Peeked{}, "a function whose initial properties are not stored yet"
	case h.class == ClassTypedArray && IsCanonicalNumericString(key):
		return Peeked{
			kind:   PeekNumericMiss,
			holder: h,
		}, ""
	}
	q, ok := h.shape.Lookup(key)
	if !ok {
		if h.pinned&pinnedGlobalSlots != 0 && h == h.shape.realm.global {
			if _, _, pending := RealmPendingBuiltinGlobal(h.shape.realm, key); pending {
				return Peeked{}, "an unmaterialized built-in global"
			}
		}
		return Peeked{}, ""
	}
	p = Peeked{
		kind:   PeekData,
		holder: h,
		prop:   q,
	}
	if q.flags&FlagAccessor != 0 {
		p.kind = PeekAccessor
	}
	return p, ""
}

// originalFailure is agent.cacheFailure for a check that does not know the running instruction.
func originalFailure(cache string, key *Object, got, want string) string {
	if key != nil {
		cache += " of " + DisplayString(ObjectValue(key))
	}
	return "storage: " + CacheMismatch(cache, got, want)
}

// CacheMismatch describes a cache that answered with got where the lookup finds want.
func CacheMismatch(cache, got, want string) string {
	return cache + " answered " + got + ", but the lookup finds " + want
}

// checkArrayIteration checks what r.arrayIter, which [SpaceArrayIterationUnmodified] has brought up
// to date, says about the iteration of the arrays of r.
func (r *RealmPart) checkArrayIteration() {
	c := &r.arrayIter
	values := r.intrinsics[IntrinsicArrayPrototypeValues]
	next := r.intrinsics[IntrinsicArrayIteratorPrototypeNext]
	if c.hasOriginalMethods(r) {
		if ap := r.intrinsics[IntrinsicArrayPrototype]; !ObjectIsLazyPrototype(ap) {
			r.checkOriginal(ap, r.WellKnownSymbol(SymbolIterator), values)
		}
		if proto := r.intrinsics[IntrinsicArrayIteratorPrototype]; proto != nil {
			r.checkOriginal(proto, r.Key(KeyNext), next)
		}
	}
	if c.noReturn {
		RealmCheckNoIteratorReturn(r)
	}
}

// RealmCheckNoIteratorReturn checks that the array iterators of r have no return method.
func RealmCheckNoIteratorReturn(r *RealmPart) {
	key := r.Key(KeyReturn)
	proto := r.intrinsics[IntrinsicArrayIteratorPrototype]
	if proto == nil {
		proto = r.intrinsics[IntrinsicObjectPrototype]
		if ObjectIsLazyPrototype(proto) {
			return
		}
	}
	if p := RealmPeekFrom(r, proto, key); p.kind != PeekMiss {
		panic(originalFailure("the array iteration cache", key, "no property", p.String()))
	}
}

// RealmCheckPlainArrayIteration checks the array iteration cache for o.
func RealmCheckPlainArrayIteration(r *RealmPart, o *Object) {
	if o.shape != r.shapes.array || !r.arrayIter.checked || r.arrayIter.epoch != r.Space.protoEpoch || !r.arrayIter.hasOriginalMethods(r) {
		panic("storage: plain array iteration check called without current unmodified array iteration cache")
	}
	r.checkArrayIteration()
	if ObjectIsLazyPrototype(r.intrinsics[IntrinsicArrayPrototype]) {
		return
	}
	r.checkOriginal(o, r.WellKnownSymbol(SymbolIterator), RealmIntrinsic(r, IntrinsicArrayPrototypeValues))
}

// checkOriginal checks that the property key of o is a data property whose value is want.
func (r *RealmPart) checkOriginal(o, key, want *Object) {
	if p := RealmPeekFrom(r, o, key); p.kind != PeekData || p.Slot().o != want {
		panic(originalFailure("the cache of original properties", key, fmt.Sprintf("the function %p", want), p.String()))
	}
}

// checkUnmodifiedRegExp checks that o finds the properties recorded by
// [RealmPart.RecordRegExpOriginals].
func (r *RealmPart) checkUnmodifiedRegExp(o *Object) {
	proto := RealmIntrinsic(r, IntrinsicRegExpPrototype)
	for i := range r.regExpOriginals.props {
		q := &r.regExpOriginals.props[i]
		start := q.holder
		if start == proto {
			start = o
		}
		p := RealmPeekFrom(r, start, q.key)
		ok := p.holder == q.holder
		switch p.kind {
		case PeekData:
			ok = ok && q.flags&FlagAccessor == 0 && p.Slot().o == q.value
		case PeekAccessor:
			ok = ok && q.flags&FlagAccessor != 0 && ValueAccessor(*p.Slot()).getter == q.value
		default:
			ok = false
		}
		if !ok {
			panic(originalFailure("the cache of RegExp properties", q.key, fmt.Sprintf("the function %p", q.value), p.String()))
		}
	}
}

// checkRegExpShape checks that the own lastIndex property of o is a writable data property in slot
// 0, if o has the shape that says so.
func (r *RealmPart) checkRegExpShape(o *Object) {
	s := r.shapes.regExp
	if s == nil || o.shape != s {
		return
	}
	p, _ := SpacePeekOwn(r.Space, o, r.Key(KeyLastIndex))
	if p.kind != PeekData || p.prop.slot != 0 || p.prop.flags != FlagWritable || s.proto != RealmIntrinsic(r, IntrinsicRegExpPrototype) {
		panic(originalFailure("the RegExp shape", r.Key(KeyLastIndex), "the slot 0", p.String()))
	}
}

// checkEnumerable checks what the shared shape s remembers about its enumerable properties.
func (s *Shape) checkEnumerable() {
	if want := s.sharedHasEnumerableString(); (s.enumerable == enumerableSome) != want {
		panic("storage: " + CacheMismatch("the cache of enumerable properties", fmt.Sprint(!want), fmt.Sprint(want)))
	}
}

const (
	// maxCheckedSparseIndices is the number of properties up to which checkSparseIndices and
	// checkLargeIndices validate the cached B-tree against the shape's keys.
	maxCheckedSparseIndices = 4096

	// sparseIndexCheckBudget is the number of shape properties worth of validation work paid
	// per cache hit. Shapes up to this size are checked on every hit; larger shapes are checked
	// proportionally less often so repeated lookups stay linear in the number of operations.
	sparseIndexCheckBudget = 64
)

type sparseIndexCheckState struct {
	hits int32
}

func (c *sparseIndexCheckState) shouldCheck(count int32) bool {
	if count > maxCheckedSparseIndices {
		return false
	}
	c.hits++
	if int64(c.hits)*sparseIndexCheckBudget < int64(count) {
		return false
	}
	c.hits = 0
	return true
}

// checkSparseIndices checks the array indices that e remembers of the shape s.
func (e *sparseIndexEntry) checkSparseIndices(s *Shape) {
	if !e.check.shouldCheck(s.count) {
		return
	}
	var want []uint32
	for _, k := range keysMode(s, poll.Noop{}) {
		if k.kind == KindString {
			if i, ok := StringIndex(ObjectRawString(k)); ok {
				want = append(want, i)
			}
		}
	}
	slices.Sort(want)
	e.tree.checkInvariants()
	got := e.tree.collect(nil)
	if !slices.Equal(got, want) {
		panic("storage: " + CacheMismatch("the cache of array indices", fmt.Sprint(got), fmt.Sprint(want)))
	}
}

// checkLargeIndices checks the large indices that e remembers of the shape s.
func (e *largeIndexEntry) checkLargeIndices(s *Shape) {
	if !e.check.shouldCheck(s.count) {
		return
	}
	var want []int64
	for _, k := range keysMode(s, poll.Noop{}) {
		if k.kind == KindString {
			if i, ok := largeStringIndex(ObjectRawString(k)); ok {
				want = append(want, i)
			}
		}
	}
	slices.Sort(want)
	e.tree.checkInvariants()
	got := e.tree.collect(nil)
	if !slices.Equal(got, want) {
		panic("storage: " + CacheMismatch("the cache of large indices", fmt.Sprint(got), fmt.Sprint(want)))
	}
}

func (t *sparseIndexTree[K]) checkInvariants() {
	if t.root == nil {
		if t.length != 0 {
			panic(fmt.Sprintf("storage: sparse index tree has nil root with length %d", t.length))
		}
		return
	}
	leafDepth := -1
	count := 0
	var check func(n *sparseIndexNode[K], depth int, hasMin bool, minKey K, hasMax bool, maxKey K)
	check = func(n *sparseIndexNode[K], depth int, hasMin bool, minKey K, hasMax bool, maxKey K) {
		if depth > 0 && (int(n.n) < sparseTreeMinKeys || int(n.n) > sparseTreeMaxKeys) {
			panic(fmt.Sprintf("storage: sparse index tree node has %d keys outside [%d, %d]", n.n, sparseTreeMinKeys, sparseTreeMaxKeys))
		}
		if depth == 0 && (n.n == 0 || int(n.n) > sparseTreeMaxKeys) {
			panic(fmt.Sprintf("storage: sparse index tree root has %d keys", n.n))
		}
		for i := 0; i < int(n.n); i++ {
			k := n.keys[i]
			if i > 0 && k <= n.keys[i-1] {
				panic("storage: sparse index tree node keys are not strictly ascending")
			}
			if hasMin && k <= minKey {
				panic("storage: sparse index tree key violates lower bound")
			}
			if hasMax && k >= maxKey {
				panic("storage: sparse index tree key violates upper bound")
			}
		}
		count += int(n.n)
		if n.children == nil {
			if leafDepth < 0 {
				leafDepth = depth
			} else if leafDepth != depth {
				panic("storage: sparse index tree leaves have uneven depth")
			}
			return
		}
		for i := 0; i <= int(n.n); i++ {
			if n.children[i] == nil {
				panic("storage: sparse index tree internal node has nil child")
			}
			cHasMin, cMin := hasMin, minKey
			if i > 0 {
				cHasMin, cMin = true, n.keys[i-1]
			}
			cHasMax, cMax := hasMax, maxKey
			if i < int(n.n) {
				cHasMax, cMax = true, n.keys[i]
			}
			check(n.children[i], depth+1, cHasMin, cMin, cHasMax, cMax)
		}
	}
	check(t.root, 0, false, 0, false, 0)
	if count != t.length {
		panic(fmt.Sprintf("storage: sparse index tree length = %d, actual key count = %d", t.length, count))
	}
}

// CheckPropCache verifies realm-retention and dependent-entry invariants of c for r.
func (r *RealmPart) CheckPropCache(c *PropCache) {
	if c == nil {
		return
	}
	r.checkCacheEntry(c.first)
	r.checkCacheEntry(c.second)
	if c.second.kind == CacheSimpleCtor {
		if c.first.kind != CacheOwn {
			panic(fmt.Sprintf("storage: orphaned CacheSimpleCtor in PropCache.second with first.kind=%d", c.first.kind))
		}
		if c.reads != nil {
			panic("storage: PropCache retains reads alongside CacheSimpleCtor")
		}
	}
	if c.first.kind == cacheInstanceof || (c.first.kind == CacheOwn && (c.first.holder != nil || c.first.next != nil)) {
		if c.reads != nil {
			panic("storage: PropCache retains reads alongside OpNew/OpInstanceof entry")
		}
		if c.second.kind != cacheNone && c.second.kind != CacheSimpleCtor {
			panic(fmt.Sprintf("storage: PropCache retains unused second entry (kind=%d) alongside OpNew/OpInstanceof entry", c.second.kind))
		}
	}
	if p := c.overflow(); p != nil {
		for i := range PolyCacheSize {
			r.checkCacheEntry(p.getSlot(i))
		}
	}
}

func (r *RealmPart) checkCacheEntry(e CacheEntry) {
	if e == (CacheEntry{}) {
		return
	}
	if !r.canCacheShape(poll.Noop{}, e.shape) {
		panic("storage: inline cache entry retains foreign-realm shape")
	}
	if !r.canCacheShape(poll.Noop{}, e.next) {
		panic("storage: inline cache entry retains foreign-realm next shape")
	}
	if !r.canCacheObject(poll.Noop{}, e.holder) {
		panic("storage: inline cache entry retains foreign-realm holder")
	}
}

// CheckGlobalCache verifies realm-retention invariants of c for r.
func (r *RealmPart) CheckGlobalCache(c *GlobalCache) {
	if c == nil {
		return
	}
	if !r.canCacheShape(poll.Noop{}, c.shape) {
		panic("storage: global cache retains foreign-realm shape")
	}
	if !r.canCacheObject(poll.Noop{}, c.holder) {
		panic("storage: global cache retains foreign-realm holder")
	}
	if !r.canCacheObject(poll.Noop{}, c.slotHolder) {
		panic("storage: global cache retains foreign-realm slot holder")
	}
}
