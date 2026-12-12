// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

// NewObjectWithState returns a new object with the shape s, the class c and the internal state
// state, and no properties.
func NewObjectWithState(s *Shape, c class, state any) *Object {
	return (&PropertyObject{
		kind:  KindObject,
		class: c,
		shape: s,
		ext:   state,
	}).init()
}

// initWithClass makes o, whose internal state and flags must be zero, an object with the shape s
// and the class c.
func (o *PropertyObject) initWithClass(s *Shape, c class) *Object {
	o.kind = KindObject
	o.class = c
	o.shape = s
	return o.init()
}

// InitWithState makes o, which must be zero, what [NewObjectWithState] returns.
func (o *PropertyObject) InitWithState(s *Shape, c class, state any) *Object {
	o.kind = KindObject
	o.class = c
	o.shape = s
	o.ext = state
	return o.init()
}

// NewExoticObject is [NewObjectWithState] for an object whose named properties cannot be found by
// looking at its shape alone.
func NewExoticObject(s *Shape, c class, state any) *Object {
	return (&PropertyObject{
		kind:  KindObject,
		class: c,
		flags: objExotic,
		shape: s,
		ext:   state,
	}).init()
}

// initExotic makes o, which must be zero, what [NewExoticObject] returns.
func (o *PropertyObject) initExotic(s *Shape, c class, state any) *Object {
	o.flags = objExotic
	return o.InitWithState(s, c, state)
}

// NewNamespaceObject is [NewExoticObject] for a module namespace object, which is not extensible.
func NewNamespaceObject(s *Shape, state any) *Object {
	return (&PropertyObject{
		kind:  KindObject,
		class: ClassModuleNamespace,
		flags: objExotic | objNotExtensible,
		shape: s,
		ext:   state,
	}).init()
}

// NewGlobalObject returns a new object for global bindings with the shape s and room for n
// properties. The inline caches of global variables point into its slots.
func NewGlobalObject(s *Shape, n int) *Object {
	o := NewObject(s)
	o.initSlots(make([]Value, 0, n))
	o.pinned = pinnedGlobalSlots
	o.MakePrivate()
	return o
}

// iterResult is an iterator result object together with the storage of its two properties,
// so that creating one is a single allocation.
type iterResult struct {
	plainObject
	props [2]Value
}

// CreateIterResultObject creates an iterator result in the realm r.
func (r *RealmPart) CreateIterResultObject(v Value, done bool) Value {
	s := r.shapes.iterResult
	if s == nil {
		s = r.shapes.object.With(r.Key(KeyValue), FlagsData).With(r.Key(KeyDone), FlagsData)
		r.shapes.iterResult = s
	}
	result := &iterResult{
		kind:       KindObject,
		pinned:     pinnedSlots,
		shape:      s,
		objectTail: &zeroTail,
		props:      [2]Value{v, Bool(done)},
	}
	result.initInlineSlots(&result.props[0], 2, 2)
	return Value{o: &result.Object}
}

// NewArgumentsObject returns an arguments object of args followed by extra, without its callee.
func (r *RealmPart) NewArgumentsObject(args, extra []Value) *Object {
	argc := len(args) + len(extra)
	var a *argumentsObject
	var elems []Value
	switch argc {
	case 0:
		a, elems = &argumentsObject{}, []Value{}
	case 1:
		w := &argumentsObjectWith[[1]Value]{}
		a, elems = &w.argumentsObject, w.elems[:0]
	case 2:
		w := &argumentsObjectWith[[2]Value]{}
		a, elems = &w.argumentsObject, w.elems[:0]
	case 3:
		w := &argumentsObjectWith[[3]Value]{}
		a, elems = &w.argumentsObject, w.elems[:0]
	case 4:
		w := &argumentsObjectWith[[4]Value]{}
		a, elems = &w.argumentsObject, w.elems[:0]
	default:
		a, elems = &argumentsObject{}, make([]Value, 0, argc)
	}
	elems = append(elems, args...)
	elems = append(elems, extra...)
	s := r.shapes.arguments
	if s == nil {
		s = r.shapes.object.With(r.Key(KeyLength), FlagsHidden).With(r.WellKnownSymbol(SymbolIterator), FlagsHidden)
		r.shapes.arguments = s
	}
	o := a.initWithClass(s, ClassArguments)
	a.elems = elems
	a.storage = [3]Value{Number(float64(argc)), {o: r.Intrinsic(IntrinsicArrayPrototypeValues)}}
	a.initInlineSlots(&a.storage[0], 2, 3)
	a.pinned = pinnedSlots | pinnedElems
	return o
}

// argumentsObjectWith is an arguments object together with the storage S of its elements.
type argumentsObjectWith[S any] struct {
	argumentsObject
	elems S
}

// argumentsObject is an arguments object together with the storage of its length,
// its iterator and its callee, so that creating one is a single allocation.
type argumentsObject struct {
	PropertyObject
	storage [3]Value
}
