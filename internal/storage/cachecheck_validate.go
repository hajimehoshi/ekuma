// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ekumavalidate

package storage

import (
	"fmt"
	"slices"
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
	Kind   peekKind
	Holder *Object
	Prop   Prop

	// Length is the value of a PeekLength.
	Length float64

	// Why describes the object of a PeekOpaque.
	Why string
}

// Slot returns the slot of a data property or an accessor property.
func (p *Peeked) Slot() *Value {
	return p.Holder.slotAt(int(p.Prop.Slot))
}

func (p *Peeked) String() string {
	switch p.Kind {
	case PeekMiss:
		return "no property"
	case PeekNumericMiss:
		return "no property of a typed array"
	case PeekData:
		return fmt.Sprintf("a data property in slot %d of the object %p with the attributes %#x", p.Prop.Slot, p.Holder, p.Prop.Flags)
	case PeekAccessor:
		v := p.Slot()
		if v.o.class == classDeferredAccessor {
			return fmt.Sprintf("a deferred accessor property in slot %d of the object %p", p.Prop.Slot, p.Holder)
		}
		a := v.Accessor()
		return fmt.Sprintf("an accessor property in slot %d of the object %p with the getter %p and the setter %p", p.Prop.Slot, p.Holder, a.getter, a.setter)
	case PeekLength:
		return fmt.Sprintf("the length %v", p.Length)
	}
	return "an operation of " + p.Why
}

// Peek looks the named property key of v up without running JavaScript.
func (r *RealmPart) Peek(v Value, key *Object) Peeked {
	start := v.o
	switch {
	case v.IsNullish():
		return Peeked{
			Kind: PeekOpaque,
			Why:  "a value without properties",
		}
	case v.o == NumberObject:
		start = r.Intrinsic(IntrinsicNumberPrototype)
	case v.IsString():
		if key == r.Key(KeyLength) {
			return Peeked{
				Kind:   PeekLength,
				Length: float64(v.StringLength()),
			}
		}
		start = r.Intrinsic(IntrinsicStringPrototype)
	case v.IsBool():
		start = r.Intrinsic(IntrinsicBooleanPrototype)
	case v.IsSymbol():
		start = r.Intrinsic(IntrinsicSymbolPrototype)
	case v.IsBigInt():
		start = r.Intrinsic(IntrinsicBigIntPrototype)
	}
	return r.PeekFrom(start, key)
}

// PeekFrom is [RealmPart.Peek] from the object start on.
func (r *RealmPart) PeekFrom(start, key *Object) Peeked {
	for h := start; h != nil; h = h.shape.Proto {
		p, why := r.PeekOwn(h, key)
		if why != "" {
			return Peeked{
				Kind:   PeekOpaque,
				Holder: h,
				Why:    why,
			}
		}
		if p.Kind != PeekMiss {
			return p
		}
	}
	return Peeked{}
}

// PeekOwn looks the own named property key of h up. why describes h when h has to perform the
// operation itself.
func (sp *Space) PeekOwn(h, key *Object) (p Peeked, why string) {
	switch {
	case h.class == ClassProxy:
		return Peeked{}, "a proxy"
	case h.class == ClassModuleNamespace:
		return Peeked{}, "a module namespace"
	case h.class == ClassLazy:
		return Peeked{}, "an object whose properties are not defined yet"
	case h.IsLazyPrototype():
		if h == h.shape.Realm.intrinsics[IntrinsicObjectPrototype] && !IsObjectPrototypeKey(key) {
			return Peeked{Kind: PeekMiss}, ""
		}
		return Peeked{}, "a prototype whose properties are not defined yet"
	case h.fn != nil && !h.fn.materialized && sp.IsLazyKey(key):
		return Peeked{}, "a function whose initial properties are not stored yet"
	case h.kind == KindArray && key == sp.Key(KeyLength):
		return Peeked{
			Kind:   PeekLength,
			Holder: h,
			Length: float64(h.length),
		}, ""
	case h.class == ClassTypedArray && IsCanonicalNumericString(key):
		return Peeked{
			Kind:   PeekNumericMiss,
			Holder: h,
		}, ""
	}
	q, ok := h.shape.Lookup(key)
	if !ok {
		if h.pinned&PinnedGlobalSlots != 0 && h == h.shape.Realm.global {
			if _, _, pending := h.shape.Realm.PendingBuiltinGlobal(key); pending {
				return Peeked{}, "an unmaterialized built-in global"
			}
		}
		return Peeked{}, ""
	}
	p = Peeked{
		Kind:   PeekData,
		Holder: h,
		Prop:   q,
	}
	if q.Flags&FlagAccessor != 0 {
		p.Kind = PeekAccessor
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

// checkArrayIteration checks what r.ArrayIter, which [Space.ArrayIterationUnmodified] has brought up
// to date, says about the iteration of the arrays of r.
func (r *RealmPart) checkArrayIteration() {
	c := &r.arrayIter
	values := r.intrinsics[IntrinsicArrayPrototypeValues]
	next := r.intrinsics[IntrinsicArrayIteratorPrototypeNext]
	if c.hasOriginalMethods(r) {
		if ap := r.intrinsics[IntrinsicArrayPrototype]; !ap.IsLazyPrototype() {
			r.checkOriginal(ap, r.WellKnownSymbol(SymbolIterator), values)
		}
		if proto := r.intrinsics[IntrinsicArrayIteratorPrototype]; proto != nil {
			r.checkOriginal(proto, r.Key(KeyNext), next)
		}
	}
	if c.noReturn {
		r.CheckNoIteratorReturn()
	}
}

// CheckNoIteratorReturn checks that the array iterators of r have no return method.
func (r *RealmPart) CheckNoIteratorReturn() {
	key := r.Key(KeyReturn)
	proto := r.intrinsics[IntrinsicArrayIteratorPrototype]
	if proto == nil {
		proto = r.intrinsics[IntrinsicObjectPrototype]
		if proto.IsLazyPrototype() {
			return
		}
	}
	if p := r.PeekFrom(proto, key); p.Kind != PeekMiss {
		panic(originalFailure("the array iteration cache", key, "no property", p.String()))
	}
}

// CheckPlainArrayIteration checks the array iteration cache for o.
func (r *RealmPart) CheckPlainArrayIteration(o *Object) {
	if o.shape != r.shapes.array || !r.ArrayIterationUnmodified(r) {
		return
	}
	if r.intrinsics[IntrinsicArrayPrototype].IsLazyPrototype() {
		return
	}
	r.checkOriginal(o, r.WellKnownSymbol(SymbolIterator), r.Intrinsic(IntrinsicArrayPrototypeValues))
}

// checkOriginal checks that the property key of o is a data property whose value is want.
func (r *RealmPart) checkOriginal(o, key, want *Object) {
	if p := r.PeekFrom(o, key); p.Kind != PeekData || p.Slot().o != want {
		panic(originalFailure("the cache of original properties", key, fmt.Sprintf("the function %p", want), p.String()))
	}
}

// checkUnmodifiedRegExp checks that o finds the properties recorded by
// [RealmPart.RecordRegExpOriginals].
func (r *RealmPart) checkUnmodifiedRegExp(o *Object) {
	proto := r.Intrinsic(IntrinsicRegExpPrototype)
	for i := range r.regExpOriginals.props {
		q := &r.regExpOriginals.props[i]
		start := q.holder
		if start == proto {
			start = o
		}
		p := r.PeekFrom(start, q.key)
		ok := p.Holder == q.holder
		switch p.Kind {
		case PeekData:
			ok = ok && q.flags&FlagAccessor == 0 && p.Slot().o == q.value
		case PeekAccessor:
			ok = ok && q.flags&FlagAccessor != 0 && p.Slot().Accessor().getter == q.value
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
	p, _ := r.PeekOwn(o, r.Key(KeyLastIndex))
	if p.Kind != PeekData || p.Prop.Slot != 0 || p.Prop.Flags != FlagWritable || s.Proto != r.Intrinsic(IntrinsicRegExpPrototype) {
		panic(originalFailure("the RegExp shape", r.Key(KeyLastIndex), "the slot 0", p.String()))
	}
}

// checkEnumerable checks what the shared shape s remembers about its enumerable properties.
func (s *Shape) checkEnumerable() {
	if want := s.sharedHasEnumerableString(); (s.enumerable == enumerableSome) != want {
		panic("storage: " + CacheMismatch("the cache of enumerable properties", fmt.Sprint(!want), fmt.Sprint(want)))
	}
}

// maxCheckedSparseIndices is the number of properties up to which checkSparseIndices lists them
// again, which bounds its cost.
const maxCheckedSparseIndices = 4096

// checkSparseIndices checks the array indices that c remembers of the shape s.
func (c *sparseIndexCache) checkSparseIndices(s *Shape) {
	if s.Count > maxCheckedSparseIndices {
		return
	}
	var want []uint32
	for _, k := range s.Keys() {
		if k.kind == KindString {
			if i, ok := StringIndex(k.Text()); ok {
				want = append(want, i)
			}
		}
	}
	slices.Sort(want)
	if !slices.Equal(c.indices, want) {
		panic("storage: " + CacheMismatch("the cache of array indices", fmt.Sprint(c.indices), fmt.Sprint(want)))
	}
}
