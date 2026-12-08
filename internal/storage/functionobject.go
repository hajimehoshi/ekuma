// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

// closureObject is a function object together with its function state.
type closureObject struct {
	PropertyObject
	state Function
}

// closureObjectWith is a closureObject together with the storage of its upvalues and of the
// upvalues that hold copies of variables.
type closureObjectWith[U, C any] struct {
	closureObject

	// copies comes first so that an empty C adds no padding at the end.
	copies C
	upvals U
}

// NewClosure returns a function object with the function state of a new closure of p, whose
// upvalues are nil, and the storage for its copied upvalues.
func NewClosure(p *FuncProto) (*Object, []Upvalue) {
	if len(p.Upvals) == 0 && !p.IsMethod && !p.IsClassConstructor {
		if p.plainFunction == nil {
			p.plainFunction = &Function{
				Code:        p,
				Constructor: p.IsConstructor,
				shared:      true,
			}
		}
		return (&PropertyObject{
			kind:  KindFunction,
			class: ClassFunction,
			flags: ObjExotic,
			fn:    p.plainFunction,
		}).Init(), nil
	}
	o, copies := newClosureObject(len(p.Upvals), p.Ncopied)
	o.kind = KindFunction
	o.class = ClassFunction
	o.flags = ObjExotic
	o.fn.Code = p
	o.fn.Constructor = p.IsConstructor
	o.fn.ClassConstructor = p.IsClassConstructor
	o.fn.Derived = p.IsDerived
	return o, copies
}

// OwnFunction gives o its own function state before an instance-specific change.
func (o *Object) OwnFunction() *Function {
	if o.fn.shared {
		f := *o.fn
		f.shared = false
		o.fn = &f
	}
	return o.fn
}

// newClosureObject returns a zero object whose function state has n nil upvalues, and
// storage for the ncopied of them that hold copies of variables. Small closures are a single
// allocation.
func newClosureObject(n, ncopied int) (*Object, []Upvalue) {
	var c *closureObject
	var upvals []*Upvalue
	var copies []Upvalue
	switch n<<2 | ncopied {
	case 0:
		c = &closureObject{}
	case 1 << 2:
		w := &closureObjectWith[[1]*Upvalue, struct{}]{}
		c, upvals = &w.closureObject, w.upvals[:]
	case 1<<2 | 1:
		w := &closureObjectWith[[1]*Upvalue, [1]Upvalue]{}
		c, upvals, copies = &w.closureObject, w.upvals[:], w.copies[:]
	case 2 << 2:
		w := &closureObjectWith[[2]*Upvalue, struct{}]{}
		c, upvals = &w.closureObject, w.upvals[:]
	case 2<<2 | 1:
		w := &closureObjectWith[[2]*Upvalue, [1]Upvalue]{}
		c, upvals, copies = &w.closureObject, w.upvals[:], w.copies[:]
	case 2<<2 | 2:
		w := &closureObjectWith[[2]*Upvalue, [2]Upvalue]{}
		c, upvals, copies = &w.closureObject, w.upvals[:], w.copies[:]
	case 3 << 2:
		w := &closureObjectWith[[3]*Upvalue, struct{}]{}
		c, upvals = &w.closureObject, w.upvals[:]
	case 3<<2 | 1:
		w := &closureObjectWith[[3]*Upvalue, [1]Upvalue]{}
		c, upvals, copies = &w.closureObject, w.upvals[:], w.copies[:]
	case 3<<2 | 2:
		w := &closureObjectWith[[3]*Upvalue, [2]Upvalue]{}
		c, upvals, copies = &w.closureObject, w.upvals[:], w.copies[:]
	case 3<<2 | 3:
		w := &closureObjectWith[[3]*Upvalue, [3]Upvalue]{}
		c, upvals, copies = &w.closureObject, w.upvals[:], w.copies[:]
	default:
		c, upvals, copies = newLargeClosureObject(n, ncopied)
	}
	c.state.Upvals = upvals
	c.fn = &c.state
	return c.Init(), copies
}

// newLargeClosureObject is newClosureObject for more than three upvalues.
func newLargeClosureObject(n, ncopied int) (*closureObject, []*Upvalue, []Upvalue) {
	// Up to 32 upvalues and up to 8 copies share the allocation of the closure. The capacities
	// fill an allocation size class up to 512 bytes. A larger block also carries a malloc header,
	// so it leaves part of its size class unused.
	switch {
	case n > 32:
		var copies []Upvalue
		if ncopied > 0 {
			copies = make([]Upvalue, ncopied)
		}
		return &closureObject{}, make([]*Upvalue, n), copies
	case ncopied > 8:
		c, upvals, _ := newLargeClosureObject(n, 0)
		return c, upvals, make([]Upvalue, ncopied)
	case ncopied == 0:
		switch {
		case n <= 6:
			w := &closureObjectWith[[6]*Upvalue, struct{}]{}
			return &w.closureObject, w.upvals[:n:n], nil
		case n <= 8:
			w := &closureObjectWith[[8]*Upvalue, struct{}]{}
			return &w.closureObject, w.upvals[:n:n], nil
		case n <= 12:
			w := &closureObjectWith[[12]*Upvalue, struct{}]{}
			return &w.closureObject, w.upvals[:n:n], nil
		case n <= 16:
			w := &closureObjectWith[[16]*Upvalue, struct{}]{}
			return &w.closureObject, w.upvals[:n:n], nil
		case n <= 24:
			w := &closureObjectWith[[24]*Upvalue, struct{}]{}
			return &w.closureObject, w.upvals[:n:n], nil
		default:
			w := &closureObjectWith[[32]*Upvalue, struct{}]{}
			return &w.closureObject, w.upvals[:n:n], nil
		}
	case n <= 4:
		switch {
		case ncopied <= 1:
			w := &closureObjectWith[[4]*Upvalue, [1]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		case ncopied <= 2:
			w := &closureObjectWith[[4]*Upvalue, [2]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		default:
			w := &closureObjectWith[[4]*Upvalue, [4]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		}
	case n <= 8:
		switch {
		case ncopied <= 1:
			w := &closureObjectWith[[8]*Upvalue, [1]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		case ncopied <= 2:
			w := &closureObjectWith[[8]*Upvalue, [2]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		case ncopied <= 4:
			w := &closureObjectWith[[8]*Upvalue, [4]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		default:
			w := &closureObjectWith[[8]*Upvalue, [8]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		}
	case n <= 16:
		switch {
		case ncopied <= 1:
			w := &closureObjectWith[[16]*Upvalue, [1]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		case ncopied <= 2:
			w := &closureObjectWith[[16]*Upvalue, [2]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		case ncopied <= 4:
			w := &closureObjectWith[[16]*Upvalue, [4]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		default:
			w := &closureObjectWith[[16]*Upvalue, [8]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		}
	default:
		switch {
		case ncopied <= 1:
			w := &closureObjectWith[[32]*Upvalue, [1]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		case ncopied <= 2:
			w := &closureObjectWith[[32]*Upvalue, [2]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		case ncopied <= 4:
			w := &closureObjectWith[[32]*Upvalue, [4]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		default:
			w := &closureObjectWith[[32]*Upvalue, [8]Upvalue]{}
			return &w.closureObject, w.upvals[:n:n], w.copies[:ncopied:ncopied]
		}
	}
}

// NewFunctionObject returns a new function object with the shape s and the function state fn,
// whose initial properties are implicit (see [RealmPart.FunctionShapeFor]).
func NewFunctionObject(s *Shape, fn *Function) *Object {
	return (&PropertyObject{
		kind:  KindFunction,
		class: ClassFunction,
		flags: ObjExotic,
		shape: s,
		fn:    fn,
	}).Init()
}

// InitFunction makes o, which must be zero, what [NewFunctionObject] returns, with the internal
// state state.
func (o *PropertyObject) InitFunction(s *Shape, fn *Function, state any) *Object {
	o.kind = KindFunction
	o.class = ClassFunction
	o.flags = ObjExotic
	o.shape = s
	o.fn = fn
	o.ext = state
	return o.Init()
}

// InitMaterializedFunction makes o, which must be zero, a function object with the shape s and the
// function state fn, none of whose properties are implicit. room, which is in the allocation of o,
// is the storage of its properties.
func (o *PropertyObject) InitMaterializedFunction(s *Shape, fn *Function, room []Value) *Object {
	o.kind = KindFunction
	o.class = ClassFunction
	o.shape = s
	o.fn = fn
	o.InitSlots(room[:0])
	o.pinned = PinnedSlots
	return o.Init()
}

// MakeHTMLDDA gives the function object o the internal slot [[IsHTMLDDA]].
func (o *Object) MakeHTMLDDA() {
	o.kind = KindHTMLDDA
}

// Materialize creates the properties that a function has from the start but that are only
// stored once something looks at them.
func (r *RealmPart) Materialize(o *Object) {
	if o.fn.Materialized {
		return
	}
	f := o.OwnFunction()
	f.Materialized = true
	o.flags &^= ObjExotic
	if r := o.shape.Realm; o.shape == r.Shapes.Function {
		o.shape = r.Shapes.MaterializedFunction
	} else {
		r.rebuildShape(o, o.shape.Proto, OrdinaryRoot)
	}
	if c := f.Code; c != nil {
		r.Add(o, r.Key(KeyLength), Number(float64(c.Length)), FlagConfigurable)
		r.Add(o, r.Key(KeyName), r.SharedString(c.Name), FlagConfigurable)
		if c.LegacyCallerArguments {
			// Accessors, as the values change while the properties are neither writable nor
			// configurable.
			r.Add(o, r.Key(KeyArguments), NewAccessor(c.Realm.Intrinsics[IntrinsicFunctionArgumentsGetter], nil), FlagAccessor)
			r.Add(o, r.Key(KeyCaller), NewAccessor(c.Realm.Intrinsics[IntrinsicFunctionCallerGetter], nil), FlagAccessor)
		}
		switch {
		case c.IsGenerator:
			proto := c.Realm.Intrinsics[IntrinsicGeneratorPrototype]
			if c.IsAsync {
				proto = c.Realm.Intrinsics[IntrinsicAsyncGeneratorPrototype]
			}
			p := NewObject(r.ShapeForRealm(proto, c.Realm))
			r.Add(o, r.Key(KeyPrototype), Value{o: p}, FlagWritable)
		case f.Constructor:
			proto := c.Realm.Intrinsics[IntrinsicObjectPrototype]
			p := NewObject(r.ShapeForRealm(proto, c.Realm))
			r.Add(p, r.Key(KeyConstructor), Value{o: o}, FlagsHidden)
			flags := FlagWritable
			if f.ClassConstructor {
				flags = 0
			}
			r.Add(o, r.Key(KeyPrototype), Value{o: p}, flags)
		}
		return
	}
	var length int32
	if f.Info != nil {
		length = f.Info.length
	}
	r.Add(o, r.Key(KeyLength), Number(float64(length)), FlagConfigurable)
	r.Add(o, r.Key(KeyName), r.SharedString(f.NativeName()), FlagConfigurable)
}

// IsLazyKey reports whether key names a property that [RealmPart.Materialize] creates.
func (sp *Space) IsLazyKey(key *Object) bool {
	return key == sp.Key(KeyPrototype) || key == sp.Key(KeyName) || key == sp.Key(KeyLength) || key == sp.Key(KeyCaller) || key == sp.Key(KeyArguments)
}

// NeedsFunctionIntrinsics reports whether Materialize(o) needs %Function% intrinsics
// that are not initialized yet.
func (o *Object) NeedsFunctionIntrinsics() bool {
	if o.fn == nil || o.fn.Materialized || o.fn.Code == nil {
		return false
	}
	c := o.fn.Code
	return c.LegacyCallerArguments && c.Realm.Intrinsics[IntrinsicFunctionArgumentsGetter] == nil
}

// OwnFunctionPrototypeSlot returns the own prototype slot of an ordinary function, or nil.
func (r *RealmPart) OwnFunctionPrototypeSlot(ctor *Object, site *PropCache) *Value {
	if ctor.class != ClassFunction {
		return nil
	}
	if ctor.flags&ObjExotic != 0 {
		if ctor.IsLazyPrototype() || ctor.NeedsFunctionIntrinsics() {
			return nil
		}
		r.Materialize(ctor)
	}
	p, ok := ctor.shape.Lookup(r.Key(KeyPrototype))
	if !ok {
		return nil
	}
	slot := ctor.slotAt(int(p.Slot))
	if site != nil && ctor.flags&ObjExotic == 0 && slot.IsObject() {
		// Caching the constructor's own prototype slot also relies on @@hasInstance staying inherited.
		site.SetInherited(ctor.shape, CacheOwn, r.ProtoEpoch)
		site.Slot = p.Slot
	}
	return slot
}

// StartMaterialized makes the function o, which has no properties, one with the shape s and no
// implicit properties, and returns its state.
func (o *Object) StartMaterialized(s *Shape) *Function {
	fn := o.OwnFunction()
	fn.Materialized = true
	o.flags &^= ObjExotic
	o.shape = s
	return fn
}
