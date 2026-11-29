// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

type LeafKind uint8

const (
	LeafNone LeafKind = iota
	LeafReturnConst
	LeafReturnParam
	LeafStepUpval
)

type CtorFieldKind uint8

const (
	CtorFieldParam CtorFieldKind = iota
	CtorFieldConst
	CtorFieldParamOrDefault
)

type CtorField struct {
	Key   *Object
	Kind  CtorFieldKind
	Param int32
	Val   Value
}

// SimpleCtor describes a plain constructor that only assigns parameters or constants to own
// properties of this and returns this.
type SimpleCtor struct {
	Fields      []CtorField
	CachedRoot  *Shape
	CachedOut   *Shape
	CachedEpoch uint32
}

// ForwardCtor describes a constructor whose body is `this.<MethodKey>.apply(this, arguments)`
// followed by returning `this` (or `undefined`).
type ForwardCtor struct {
	MethodKey    *Object
	ApplyKey     *Object
	ApplyRef     *Value
	CachedProto  *Object
	CachedTarget *Object
	CachedRef    *Value
	CachedShape  *Shape
	CachedEpoch  uint32
}

// FuncProto is the compiled code of a function in the form the interpreter runs,
// shared by all closures made from it.
type FuncProto struct {
	*bytecode.Func

	Name   wtf8.String
	Code   []bytecode.Instr
	Consts []Value
	Keys   []*Object

	// Caches holds the inline caches, and is nil until a frame of the function is pushed.
	Caches []PropCache
	Protos []*FuncProto

	Templates []TemplateSite
	RegExps   []RegExpSite

	// Ncopied is the number of the upvalues that are copies of the variables, by
	// [bytecode.UpvalDesc.ByValue].
	Ncopied int

	Length  int
	Nparams int
	Nclear  int
	Nregs   int

	// ClearFrom is the first register from Nparams on that a new frame clears. The first
	// instructions write the registers between Nparams and ClearFrom before anything reads them.
	ClearFrom int

	Strict             bool
	IsGenerator        bool
	IsAsync            bool
	IsConstructor      bool
	IsClassConstructor bool
	IsDerived          bool
	NeedsExtra         bool

	// LegacyCallerArguments says whether the functions have the own properties caller and arguments
	// that implementations add to non-strict ordinary functions.
	LegacyCallerArguments bool

	// Script is the [[ScriptOrModule]] of the functions. Only scriptOrModuleOf reads it.
	Script any

	// Realm is the [[Realm]] of the functions. Each frame enters the context of the realm of its
	// linked code, including a replacement tail frame.
	Realm *RealmPart

	// ThisReg is the register that the first instruction loads this into, or -1 when the
	// first instruction does not load this. ThisSloppy says whether it converts this the way
	// a non-strict function sees it.
	ThisReg    int32
	ThisSloppy bool

	// HeapRegs says whether the frames of the functions keep their registers in their
	// generator instead of on the stack.
	HeapRegs bool

	// InlineFrames says whether the fast paths of the interpreter loop may push frames of the
	// functions: the inline caches exist, and the functions are neither generators, async
	// functions nor class constructors.
	InlineFrames bool

	// ReturnedProperty is the cache for x when the function starts with return this.x.
	ReturnedProperty *PropCache

	// SimpleCtor is non-nil when the function is a simple field-initializing constructor.
	SimpleCtor *SimpleCtor

	// ForwardCtor is non-nil when the function forwards construction to this.<method>.apply(this, arguments).
	ForwardCtor *ForwardCtor

	LeafKind  LeafKind
	LeafIndex int32
	LeafValue Value
	LeafStep  float64

	// Globals holds the inline caches of global variables, which Prepare allocates with
	// Caches. It comes after the fields that calls read.
	Globals []GlobalCache

	// plainFunction is the initial state of ordinary closures without upvalues.
	plainFunction *Function
}

type TemplateSite struct {
	Cooked []Value
	Raw    []Value
	Object *Object
}

// FirstCleared returns the first register that a new frame of p for argc arguments clears.
func (p *FuncProto) FirstCleared(argc int) int {
	if argc < p.Nparams {
		return argc
	}
	return p.ClearFrom
}

// Prepare allocates the inline caches of p, which a frame of p needs.
func (p *FuncProto) Prepare() {
	if p.Caches == nil {
		p.Caches = make([]PropCache, p.NumCaches)
		p.Globals = make([]GlobalCache, p.NumGlobalCaches)
		p.InlineFrames = !p.HeapRegs && !p.IsClassConstructor
		p.prepareLeaf()
		if p.InlineFrames && p.ThisReg >= 0 && len(p.Code) >= 3 {
			get, ret := p.Code[1], p.Code[2]
			if get.Op == bytecode.OpGetProp && get.B == p.ThisReg && ret.Op == bytecode.OpReturn && ret.A == get.A {
				p.ReturnedProperty = &p.Caches[get.C]
			}
		}
		if p.InlineFrames && p.ThisReg >= 0 && p.IsConstructor && !p.IsDerived && len(p.Handlers) == 0 && p.ReturnedProperty == nil {
			p.SimpleCtor = p.detectSimpleCtor()
			if p.SimpleCtor == nil {
				p.ForwardCtor = p.detectForwardCtor()
			}
		}
	}
}

func (p *FuncProto) loadConstValue(in bytecode.Instr) (Value, bool) {
	switch in.Op {
	case bytecode.OpLoadNull:
		return Null, true
	case bytecode.OpLoadTrue:
		return True, true
	case bytecode.OpLoadFalse:
		return False, true
	case bytecode.OpLoadUndef:
		return Undefined, true
	case bytecode.OpLoadInt:
		return Number(float64(in.B)), true
	case bytecode.OpLoadK:
		return p.Consts[in.B], true
	}
	return Undefined, false
}

func (p *FuncProto) detectSimpleCtor() *SimpleCtor {
	code := p.Code
	thisReg := p.ThisReg
	var fields []CtorField
	var hasDefault [MaxInlineObjectValues]bool
	var paramDefaults [MaxInlineObjectValues]Value
	pc := 1
	for pc < len(code) {
		in := code[pc]
		switch in.Op {
		case bytecode.OpReturnUndef:
			if len(fields) == 0 {
				return nil
			}
			return &SimpleCtor{Fields: fields}
		case bytecode.OpReturn:
			if in.A != thisReg || len(fields) == 0 {
				return nil
			}
			return &SimpleCtor{Fields: fields}
		case bytecode.OpJumpIfNotUndef:
			if in.A != int32(pc+2) || in.B < 0 || int(in.B) >= p.Nparams || int(in.B) >= len(hasDefault) || hasDefault[in.B] || pc+1 >= len(code) {
				return nil
			}
			load := code[pc+1]
			if load.A != in.B {
				return nil
			}
			val, ok := p.loadConstValue(load)
			if !ok {
				return nil
			}
			hasDefault[in.B] = true
			paramDefaults[in.B] = val
			pc += 2
		case bytecode.OpSetProp, bytecode.OpSetPropStrict:
			if in.A != thisReg || in.C < 0 || int(in.C) >= p.Nparams || in.C == thisReg || len(fields) >= MaxInlineObjectValues {
				return nil
			}
			key := p.Keys[in.B]
			if _, isIdx := key.ArrayIndex(); isIdx {
				return nil
			}
			for _, f := range fields {
				if f.Key == key {
					return nil
				}
			}
			cf := CtorField{
				Key:   key,
				Kind:  CtorFieldParam,
				Param: in.C,
			}
			if int(in.C) < len(hasDefault) && hasDefault[in.C] {
				cf.Kind = CtorFieldParamOrDefault
				cf.Val = paramDefaults[in.C]
			}
			fields = append(fields, cf)
			pc++
		case bytecode.OpLoadNull, bytecode.OpLoadTrue, bytecode.OpLoadFalse, bytecode.OpLoadUndef, bytecode.OpLoadInt, bytecode.OpLoadK:
			if int(in.A) < p.Nparams || in.A == thisReg || pc+1 >= len(code) || len(fields) >= MaxInlineObjectValues {
				return nil
			}
			set := code[pc+1]
			if (set.Op != bytecode.OpSetProp && set.Op != bytecode.OpSetPropStrict) || set.A != thisReg || set.C != in.A {
				return nil
			}
			key := p.Keys[set.B]
			if _, isIdx := key.ArrayIndex(); isIdx {
				return nil
			}
			for _, f := range fields {
				if f.Key == key {
					return nil
				}
			}
			val, _ := p.loadConstValue(in)
			fields = append(fields, CtorField{
				Key:  key,
				Kind: CtorFieldConst,
				Val:  val,
			})
			pc += 2
		default:
			return nil
		}
	}
	return nil
}

func (p *FuncProto) detectForwardCtor() *ForwardCtor {
	code := p.Code
	if len(code) != 6 {
		return nil
	}
	thisReg := p.ThisReg
	get := code[1]
	if (get.Op != bytecode.OpGetProp && get.Op != bytecode.OpGetPropChain) || get.B != thisReg {
		return nil
	}
	gm := code[2]
	if gm.Op != bytecode.OpGetMethod || gm.B != get.A {
		return nil
	}
	ap := code[3]
	if ap.Op != bytecode.OpApplyFwd || ap.B != gm.A || ap.C != thisReg {
		return nil
	}
	ex := code[4]
	if ex.Op != bytecode.OpExtra || ex.A == thisReg || ex.A == get.A || ex.A == gm.A || ex.A == gm.A+1 {
		return nil
	}
	ret := code[5]
	if ret.Op != bytecode.OpReturnUndef && (ret.Op != bytecode.OpReturn || ret.A != thisReg) {
		return nil
	}
	return &ForwardCtor{
		MethodKey: p.Keys[get.C],
		ApplyKey:  p.Keys[gm.C],
	}
}

func (p *FuncProto) prepareLeaf() {
	// These prefixes cannot expose the running frame through the legacy arguments property.
	// Any parameter initialization that runs code precedes the body in the instruction stream.
	if !p.InlineFrames || p.Func.NeedsExtra || p.ThisReg >= 0 || len(p.Code) == 0 {
		return
	}
	first := p.Code[0]
	switch first.Op {
	case bytecode.OpReturnUndef:
		p.LeafKind = LeafReturnConst
		return
	case bytecode.OpReturn:
		if uint(first.A) < uint(p.Nparams) {
			p.LeafKind, p.LeafIndex = LeafReturnParam, first.A
		}
		return
	}
	if len(p.Code) < 2 {
		return
	}
	ret := p.Code[1]
	if ret.Op == bytecode.OpReturnUndef {
		switch first.Op {
		case bytecode.OpIncUpval:
			p.LeafKind, p.LeafIndex, p.LeafStep = LeafStepUpval, first.A, 1
		case bytecode.OpDecUpval:
			p.LeafKind, p.LeafIndex, p.LeafStep = LeafStepUpval, first.A, -1
		}
		return
	}
	if ret.Op != bytecode.OpReturn || ret.A != first.A {
		return
	}
	var v Value
	switch first.Op {
	case bytecode.OpLoadK:
		v = p.Consts[first.B]
	case bytecode.OpLoadInt:
		v = Number(float64(first.B))
	case bytecode.OpLoadNull:
		v = Null
	case bytecode.OpLoadTrue:
		v = True
	case bytecode.OpLoadFalse:
		v = False
	case bytecode.OpLoadUndef:
	case bytecode.OpMove:
		if uint(first.B) < uint(p.Nparams) {
			p.LeafKind, p.LeafIndex = LeafReturnParam, first.B
		}
		return
	default:
		return
	}
	p.LeafKind, p.LeafValue = LeafReturnConst, v
}

// ClosurePrototype returns the prototype of the closures of p, which is a generator or async function.
func (p *FuncProto) ClosurePrototype() *Object {
	switch {
	case p.IsGenerator && p.IsAsync:
		return p.Realm.Intrinsics[IntrinsicAsyncGeneratorFunctionPrototype]
	case p.IsGenerator:
		return p.Realm.Intrinsics[IntrinsicGeneratorFunctionPrototype]
	case p.IsAsync:
		return p.Realm.Intrinsics[IntrinsicAsyncFunctionPrototype]
	}
	return p.Realm.Intrinsics[IntrinsicFunctionPrototype]
}
