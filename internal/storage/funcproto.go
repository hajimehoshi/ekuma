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
	LeafBinaryNum
	LeafParamProp
	LeafParamInstanceof
	LeafThisPropLength
	LeafThisPropIndex
	LeafThisPropSetGlobal
	LeafThisPropBitGlobal
	LeafThisPropBitOrEqGlobal
	LeafThisPropCmpGlobalProp
	LeafThisPropSelect
	LeafThisPropSetConst
)

type CtorFieldKind uint8

const (
	CtorFieldParam CtorFieldKind = iota
	CtorFieldConst
	CtorFieldParamOrDefault
	CtorFieldParamOrFalsyDefault
)

type CtorField struct {
	Key   *Object
	Kind  CtorFieldKind
	Param int32
	Val   Value
}

const (
	simpleCtorGeneral uint8 = iota
	simpleCtorDirectParams
	simpleCtorFalsyDefaultParams
)

// SimpleCtor describes a plain constructor that only assigns parameters or constants to own
// properties of this and then returns this or nothing. The field initializers of a class
// constructor are not part of what it describes.
type SimpleCtor struct {
	Fields      []CtorField
	FastKind    uint8
	CachedRoot  *Shape
	CachedOut   *Shape
	CachedEpoch uint32
}

func newSimpleCtor(fields []CtorField) *SimpleCtor {
	sc := &SimpleCtor{Fields: fields}
	if len(fields) >= 1 && len(fields) <= 4 {
		allDirect, allFalsy := true, true
		for i, f := range fields {
			if f.Param != int32(i) {
				allDirect, allFalsy = false, false
				break
			}
			if f.Kind != CtorFieldParam {
				allDirect = false
			}
			if f.Kind != CtorFieldParamOrFalsyDefault {
				allFalsy = false
			}
		}
		switch {
		case allDirect:
			sc.FastKind = simpleCtorDirectParams
		case allFalsy:
			sc.FastKind = simpleCtorFalsyDefaultParams
		}
	}
	return sc
}

// SimpleNewWrapper describes a function whose body is `return new GlobalCtor(arg0, ...)`.
type SimpleNewWrapper struct {
	Global         *GlobalCache
	Site           *PropCache
	Params         []int32
	IdentityParams bool
}

// ForwardCtorEntry caches one resolved forwarding target and optional SimpleCtor final shape
// keyed by the instance root shape.
type ForwardCtorEntry struct {
	Root   *Shape
	Final  *Shape
	Target *Object
	Ref    *Value
	Epoch  uint32
}

// ForwardCtor describes a constructor whose body is `this.<MethodKey>.apply(this, arguments)`
// followed by returning `this` (or `undefined`).
type ForwardCtor struct {
	MethodKey  *Object
	ApplyKey   *Object
	ApplyRef   *Value
	ApplyEpoch uint32
	Entries    [8]ForwardCtorEntry
	EntryCount int
	NextSlot   int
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

	Templates       []TemplateSite
	RegExps         []RegExpSite
	ObjectLitShapes []*Shape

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

	// InlineNew says whether OpNew may push frames of the constructor without re-entering exec.
	InlineNew bool

	// PlainReturn says whether returns from frames of the function may skip polling interrupts.
	PlainReturn bool

	// ReturnedProperty is the cache for x when the function starts with return this.x.
	ReturnedProperty *PropCache

	// SimpleCtor is non-nil when the function is a simple field-initializing constructor.
	SimpleCtor *SimpleCtor

	// ForwardCtor is non-nil when the function forwards construction to this.<method>.apply(this, arguments).
	ForwardCtor *ForwardCtor

	// SimpleNewWrapper is non-nil when the function returns `new GlobalCtor(arg0, ...)`.
	SimpleNewWrapper *SimpleNewWrapper

	LeafKind    LeafKind
	LeafOp      bytecode.Opcode
	LeafIndex   int32
	LeafIndex2  int32
	LeafCache   *PropCache
	LeafCache2  *PropCache
	LeafCache3  *PropCache
	LeafCache4  *PropCache
	LeafGlobal  *GlobalCache
	LeafGlobal2 *GlobalCache
	LeafValue   Value
	LeafStep    float64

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

// PollReturnCodeLen is the smallest bytecode length of a function whose returns to a JavaScript
// caller check for a pending interruption.
const PollReturnCodeLen = 1024

// Prepare allocates the inline caches of p, which a frame of p needs.
func (p *FuncProto) Prepare() {
	if p.Caches == nil {
		p.Caches = make([]PropCache, p.NumCaches)
		p.Globals = make([]GlobalCache, p.NumGlobalCaches)
		p.InlineFrames = !p.HeapRegs && !p.IsClassConstructor
		p.InlineNew = !p.HeapRegs
		p.PlainReturn = len(p.Code) < PollReturnCodeLen
		p.prepareLeaf()
		if p.InlineFrames && p.ThisReg >= 0 && len(p.Code) >= 3 {
			get, ret := p.Code[1], p.Code[2]
			if get.Op == bytecode.OpGetProp && get.B == p.ThisReg && ret.Op == bytecode.OpReturn && ret.A == get.A {
				p.ReturnedProperty = &p.Caches[get.C]
			}
		}
		if p.InlineNew && p.ThisReg >= 0 && p.IsConstructor && !p.IsDerived && len(p.Handlers) == 0 && p.ReturnedProperty == nil {
			p.SimpleCtor = p.detectSimpleCtor()
			if p.SimpleCtor == nil {
				p.ForwardCtor = p.detectForwardCtor()
			}
		}
		if p.InlineFrames && !p.Func.NeedsExtra && p.ThisReg < 0 && len(p.Handlers) == 0 && p.LeafKind == LeafNone {
			p.SimpleNewWrapper = p.detectSimpleNewWrapper()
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
	// The shortcut takes the arguments from the call, which loading this would change.
	if int(thisReg) < p.Nparams {
		return nil
	}
	var fields []CtorField
	var defaultKind [MaxInlineObjectValues]CtorFieldKind
	var paramDefaults [MaxInlineObjectValues]Value
	addField := func(key *Object, cf CtorField) bool {
		if _, isIdx := key.ArrayIndex(); isIdx {
			return false
		}
		for _, f := range fields {
			if f.Key == key {
				return false
			}
		}
		fields = append(fields, cf)
		return true
	}
	pc := 1
	if p.IsClassConstructor && len(code) >= 3 &&
		code[1].Op == bytecode.OpLoadCallee && int(code[1].A) >= p.Nparams &&
		code[2].Op == bytecode.OpInitFields && code[2].A == code[1].A && code[2].B == thisReg {
		pc = 3
	}
	for pc < len(code) {
		in := code[pc]
		switch in.Op {
		case bytecode.OpReturnUndef:
			if len(fields) == 0 {
				return nil
			}
			return newSimpleCtor(fields)
		case bytecode.OpReturn:
			if in.A != thisReg || len(fields) == 0 {
				return nil
			}
			return newSimpleCtor(fields)
		case bytecode.OpJumpIfNotUndef:
			if in.A != int32(pc+2) || in.B < 0 || int(in.B) >= p.Nparams || int(in.B) >= len(defaultKind) || defaultKind[in.B] != 0 || pc+1 >= len(code) {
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
			defaultKind[in.B] = CtorFieldParamOrDefault
			paramDefaults[in.B] = val
			pc += 2
		case bytecode.OpJumpIf:
			// Leading `if (!param) param = const`.
			if in.A != int32(pc+2) || in.B < 0 || int(in.B) >= p.Nparams || int(in.B) >= len(defaultKind) || defaultKind[in.B] != 0 || pc+1 >= len(code) {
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
			defaultKind[in.B] = CtorFieldParamOrFalsyDefault
			paramDefaults[in.B] = val
			pc += 2
		case bytecode.OpMove:
			// Inline `this.k = param || const`:
			// OpMove tmp, param; OpJumpIf pc+3, tmp; OpLoad* tmp, const; OpSetProp* this, k, tmp.
			if pc+3 >= len(code) || len(fields) >= MaxInlineObjectValues {
				return nil
			}
			tmp, param := in.A, in.B
			if int(tmp) < p.Nparams || tmp == thisReg || param < 0 || int(param) >= p.Nparams {
				return nil
			}
			if int(param) < len(defaultKind) && defaultKind[param] != 0 {
				return nil
			}
			jmp := code[pc+1]
			load := code[pc+2]
			set := code[pc+3]
			if jmp.Op != bytecode.OpJumpIf || jmp.A != int32(pc+3) || jmp.B != tmp || load.A != tmp {
				return nil
			}
			val, ok := p.loadConstValue(load)
			if !ok {
				return nil
			}
			if (set.Op != bytecode.OpSetProp && set.Op != bytecode.OpSetPropStrict) || set.A != thisReg || set.C != tmp {
				return nil
			}
			key := p.Keys[set.B]
			if !addField(key, CtorField{
				Key:   key,
				Kind:  CtorFieldParamOrFalsyDefault,
				Param: param,
				Val:   val,
			}) {
				return nil
			}
			pc += 4
		case bytecode.OpJumpIfNot:
			// Inline `this.k = param ? param : const`:
			// OpJumpIfNot pc+3, param; OpMove tmp, param; OpJump pc+4; OpLoad* tmp, const; OpSetProp* this, k, tmp.
			if pc+4 >= len(code) || len(fields) >= MaxInlineObjectValues {
				return nil
			}
			param := in.B
			if in.A != int32(pc+3) || param < 0 || int(param) >= p.Nparams {
				return nil
			}
			if int(param) < len(defaultKind) && defaultKind[param] != 0 {
				return nil
			}
			mv := code[pc+1]
			jmp := code[pc+2]
			load := code[pc+3]
			set := code[pc+4]
			tmp := mv.A
			if mv.Op != bytecode.OpMove || mv.B != param || int(tmp) < p.Nparams || tmp == thisReg {
				return nil
			}
			if jmp.Op != bytecode.OpJump || jmp.A != int32(pc+4) || load.A != tmp {
				return nil
			}
			val, ok := p.loadConstValue(load)
			if !ok {
				return nil
			}
			if (set.Op != bytecode.OpSetProp && set.Op != bytecode.OpSetPropStrict) || set.A != thisReg || set.C != tmp {
				return nil
			}
			key := p.Keys[set.B]
			if !addField(key, CtorField{
				Key:   key,
				Kind:  CtorFieldParamOrFalsyDefault,
				Param: param,
				Val:   val,
			}) {
				return nil
			}
			pc += 5
		case bytecode.OpSetProp, bytecode.OpSetPropStrict:
			if in.A != thisReg || in.C < 0 || int(in.C) >= p.Nparams || in.C == thisReg || len(fields) >= MaxInlineObjectValues {
				return nil
			}
			key := p.Keys[in.B]
			cf := CtorField{
				Key:   key,
				Kind:  CtorFieldParam,
				Param: in.C,
			}
			if int(in.C) < len(defaultKind) && defaultKind[in.C] != 0 {
				cf.Kind = defaultKind[in.C]
				cf.Val = paramDefaults[in.C]
			}
			if !addField(key, cf) {
				return nil
			}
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
			val, _ := p.loadConstValue(in)
			if !addField(key, CtorField{
				Key:  key,
				Kind: CtorFieldConst,
				Val:  val,
			}) {
				return nil
			}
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
	// The shortcut takes the arguments from the call, which loading this would change.
	if int(thisReg) < p.Nparams {
		return nil
	}
	get := code[1]
	if (get.Op != bytecode.OpGetProp && get.Op != bytecode.OpGetPropChain) || get.B != thisReg || get.A == thisReg {
		return nil
	}
	// OpGetMethod writes gm.A and gm.A+1, and OpApplyFwd can write every register from gm.A+2 on.
	gm := code[2]
	if gm.B != get.A || (gm.Op != bytecode.OpGetMethod && (gm.Op != bytecode.OpGetProp || get.A != gm.A+1)) || thisReg >= gm.A {
		return nil
	}
	ap := code[3]
	if ap.Op != bytecode.OpApplyFwd || ap.B != gm.A || ap.C != thisReg {
		return nil
	}
	// ex.A holds the arguments object once materialized, so it starts undefined.
	ex := code[4]
	if ex.Op != bytecode.OpExtra || int(ex.A) < p.Nparams || ex.A == thisReg || ex.A == get.A || ex.A == gm.A || ex.A == gm.A+1 {
		return nil
	}
	ret := code[5]
	if ret.Op != bytecode.OpReturnUndef && (ret.Op != bytecode.OpReturn || ret.A != thisReg || ap.A == thisReg) {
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
	if !p.InlineFrames || p.Func.NeedsExtra || len(p.Code) == 0 {
		return
	}
	if p.ThisReg >= 0 {
		// The shortcuts take this and the arguments from the call, so no instruction may write
		// p.ThisReg or a parameter that a later one reads.
		if len(p.Code) >= 4 {
			get, second, ret := p.Code[1], p.Code[2], p.Code[3]
			if get.Op == bytecode.OpGetProp && get.B == p.ThisReg && ret.Op == bytecode.OpReturn && ret.A == second.A {
				switch second.Op {
				case bytecode.OpGetLength:
					if second.B == get.A {
						p.LeafKind, p.LeafCache = LeafThisPropLength, &p.Caches[get.C]
						return
					}
				case bytecode.OpGetIndex:
					if second.B == get.A && uint(second.C) < uint(p.Nparams) && second.C != p.ThisReg && second.C != get.A {
						p.LeafKind, p.LeafCache, p.LeafIndex = LeafThisPropIndex, &p.Caches[get.C], second.C
						return
					}
				}
			}
			if (get.Op == bytecode.OpGetGlobal || get.Op == bytecode.OpGetGlobalStrict) && get.A != p.ThisReg &&
				(second.Op == bytecode.OpSetProp || second.Op == bytecode.OpSetPropStrict) &&
				second.A == p.ThisReg && second.C == get.A &&
				ret.Op == bytecode.OpReturnUndef {
				p.LeafKind, p.LeafGlobal, p.LeafCache = LeafThisPropSetGlobal, &p.Globals[get.C], &p.Caches[second.B]
				return
			}
			if val, ok := p.loadConstValue(get); ok && get.A != p.ThisReg &&
				(second.Op == bytecode.OpSetProp || second.Op == bytecode.OpSetPropStrict) &&
				second.A == p.ThisReg && second.C == get.A &&
				ret.Op == bytecode.OpReturnUndef {
				p.LeafKind, p.LeafValue, p.LeafCache = LeafThisPropSetConst, val, &p.Caches[second.B]
				return
			}
		}
		if len(p.Code) >= 6 {
			get, g, bit, set, ret := p.Code[1], p.Code[2], p.Code[3], p.Code[4], p.Code[5]
			if get.Op == bytecode.OpGetProp && get.B == p.ThisReg && get.A != p.ThisReg &&
				(g.Op == bytecode.OpGetGlobal || g.Op == bytecode.OpGetGlobalStrict) && g.A != get.A && g.A != p.ThisReg &&
				(bit.Op == bytecode.OpBitAnd || bit.Op == bytecode.OpBitOr || bit.Op == bytecode.OpBitXor) &&
				((bit.B == get.A && bit.C == g.A) || (bit.B == g.A && bit.C == get.A)) && bit.A != p.ThisReg &&
				(set.Op == bytecode.OpSetProp || set.Op == bytecode.OpSetPropStrict) &&
				set.A == p.ThisReg && set.C == bit.A &&
				ret.Op == bytecode.OpReturnUndef {
				p.LeafKind = LeafThisPropBitGlobal
				p.LeafOp = bit.Op
				p.LeafCache = &p.Caches[get.C]
				p.LeafGlobal = &p.Globals[g.C]
				p.LeafCache2 = &p.Caches[set.B]
				return
			}
			if get.Op == bytecode.OpGetProp && get.B == p.ThisReg &&
				(g.Op == bytecode.OpGetGlobal || g.Op == bytecode.OpGetGlobalStrict) && g.A != get.A &&
				bit.Op == bytecode.OpGetProp && bit.B == g.A && bit.A != get.A &&
				(set.Op == bytecode.OpEq || set.Op == bytecode.OpNe || set.Op == bytecode.OpStrictEq || set.Op == bytecode.OpStrictNe) &&
				((set.B == get.A && set.C == bit.A) || (set.B == bit.A && set.C == get.A)) &&
				ret.Op == bytecode.OpReturn && ret.A == set.A {
				p.LeafKind = LeafThisPropCmpGlobalProp
				p.LeafOp = set.Op
				p.LeafCache = &p.Caches[get.C]
				p.LeafGlobal = &p.Globals[g.C]
				p.LeafCache2 = &p.Caches[bit.C]
				return
			}
		}
		if len(p.Code) >= 9 {
			get, g, gp, jmp, p1, jend, p2, ret := p.Code[1], p.Code[2], p.Code[3], p.Code[4], p.Code[5], p.Code[6], p.Code[7], p.Code[8]
			if get.Op == bytecode.OpGetProp && get.B == p.ThisReg && get.A != p.ThisReg &&
				(g.Op == bytecode.OpGetGlobal || g.Op == bytecode.OpGetGlobalStrict) && g.A != get.A && g.A != p.ThisReg &&
				gp.Op == bytecode.OpGetProp && gp.B == g.A && gp.A != get.A && gp.A != p.ThisReg &&
				(jmp.Op == bytecode.OpJumpNotEq || jmp.Op == bytecode.OpJumpNotSEq) && jmp.A == 7 &&
				((jmp.B == get.A && jmp.C == gp.A) || (jmp.B == gp.A && jmp.C == get.A)) &&
				p1.Op == bytecode.OpGetProp && p1.B == p.ThisReg &&
				jend.Op == bytecode.OpJump && jend.A == 8 &&
				p2.Op == bytecode.OpGetProp && p2.B == p.ThisReg && p2.A == p1.A &&
				ret.Op == bytecode.OpReturn && ret.A == p1.A {
				p.LeafKind = LeafThisPropSelect
				p.LeafCache = &p.Caches[get.C]
				p.LeafGlobal = &p.Globals[g.C]
				p.LeafCache2 = &p.Caches[gp.C]
				p.LeafCache3 = &p.Caches[p1.C]
				p.LeafCache4 = &p.Caches[p2.C]
				return
			}
		}
		if len(p.Code) >= 11 {
			get1, g1, bit, zero, ne, jif, get2, g2, eq, ret := p.Code[1], p.Code[2], p.Code[3], p.Code[4], p.Code[5], p.Code[6], p.Code[7], p.Code[8], p.Code[9], p.Code[10]
			if get1.Op == bytecode.OpGetProp && get1.B == p.ThisReg && get1.A != p.ThisReg &&
				(g1.Op == bytecode.OpGetGlobal || g1.Op == bytecode.OpGetGlobalStrict) && g1.A != get1.A && g1.A != p.ThisReg &&
				bit.Op == bytecode.OpBitAnd &&
				((bit.B == get1.A && bit.C == g1.A) || (bit.B == g1.A && bit.C == get1.A)) && bit.A != p.ThisReg &&
				zero.Op == bytecode.OpLoadInt && zero.B == 0 && zero.A != bit.A && zero.A != p.ThisReg &&
				(ne.Op == bytecode.OpNe || ne.Op == bytecode.OpStrictNe) &&
				((ne.B == bit.A && ne.C == zero.A) || (ne.B == zero.A && ne.C == bit.A)) && ne.A != p.ThisReg &&
				jif.Op == bytecode.OpJumpIf && jif.A == 10 && jif.B == ne.A &&
				get2.Op == bytecode.OpGetProp && get2.B == p.ThisReg && p.Keys[get2.C] == p.Keys[get1.C] &&
				(g2.Op == bytecode.OpGetGlobal || g2.Op == bytecode.OpGetGlobalStrict) && g2.A != get2.A &&
				(eq.Op == bytecode.OpEq || eq.Op == bytecode.OpStrictEq) && eq.A == ne.A &&
				((eq.B == get2.A && eq.C == g2.A) || (eq.B == g2.A && eq.C == get2.A)) &&
				ret.Op == bytecode.OpReturn && ret.A == ne.A {
				p.LeafKind = LeafThisPropBitOrEqGlobal
				p.LeafCache = &p.Caches[get1.C]
				p.LeafGlobal = &p.Globals[g1.C]
				p.LeafGlobal2 = &p.Globals[g2.C]
				return
			}
		}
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
	if len(p.Code) >= 4 {
		g, inst, extra, ret := p.Code[0], p.Code[1], p.Code[2], p.Code[3]
		if (g.Op == bytecode.OpGetGlobal || g.Op == bytecode.OpGetGlobalStrict) &&
			inst.Op == bytecode.OpInstanceof && !inst.FuseCompound &&
			uint(inst.B) < uint(p.Nparams) && g.A != inst.B && inst.C == g.A &&
			extra.Op == bytecode.OpExtra &&
			ret.Op == bytecode.OpReturn && ret.A == inst.A {
			p.LeafKind = LeafParamInstanceof
			p.LeafIndex = inst.B
			p.LeafGlobal = &p.Globals[g.C]
			p.LeafCache = &p.Caches[extra.A]
			return
		}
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
	case bytecode.OpAdd, bytecode.OpSub, bytecode.OpMul:
		if uint(first.B) < uint(p.Nparams) && uint(first.C) < uint(p.Nparams) {
			p.LeafKind, p.LeafOp, p.LeafIndex, p.LeafIndex2 = LeafBinaryNum, first.Op, first.B, first.C
		}
		return
	case bytecode.OpGetProp:
		if uint(first.B) < uint(p.Nparams) {
			p.LeafKind, p.LeafIndex, p.LeafCache = LeafParamProp, first.B, &p.Caches[first.C]
		}
		return
	default:
		return
	}
	p.LeafKind, p.LeafValue = LeafReturnConst, v
}

func (p *FuncProto) detectSimpleNewWrapper() *SimpleNewWrapper {
	if len(p.Code) < 4 {
		return nil
	}
	g := p.Code[0]
	if g.Op != bytecode.OpGetGlobal && g.Op != bytecode.OpGetGlobalStrict {
		return nil
	}
	// The shortcut takes the arguments from the call, so the callee and the arguments of OpNew
	// go above the parameters that the moves read.
	base := g.A
	if int(base) < p.Nparams {
		return nil
	}
	pc := 1
	var params []int32
	identity := true
	for pc+2 < len(p.Code) && p.Code[pc].Op == bytecode.OpMove {
		mv := p.Code[pc]
		j := pc - 1
		if mv.A != base+2+int32(j) || uint(mv.B) >= uint(p.Nparams) {
			return nil
		}
		if mv.B != int32(j) {
			identity = false
		}
		params = append(params, mv.B)
		pc++
	}
	if pc+2 >= len(p.Code) {
		return nil
	}
	opNew, extra, ret := p.Code[pc], p.Code[pc+1], p.Code[pc+2]
	if opNew.Op != bytecode.OpNew || opNew.B != base || opNew.C != int32(len(params)) {
		return nil
	}
	if extra.Op != bytecode.OpExtra || ret.Op != bytecode.OpReturn || ret.A != opNew.A {
		return nil
	}
	return &SimpleNewWrapper{
		Global:         &p.Globals[g.C],
		Site:           &p.Caches[extra.A],
		Params:         params,
		IdentityParams: identity,
	}
}

// ClosurePrototypeIntrinsic returns the intrinsic prototype of closures of p.
func (p *FuncProto) ClosurePrototypeIntrinsic() Intrinsic {
	switch {
	case p.IsGenerator && p.IsAsync:
		return IntrinsicAsyncGeneratorFunctionPrototype
	case p.IsGenerator:
		return IntrinsicGeneratorFunctionPrototype
	case p.IsAsync:
		return IntrinsicAsyncFunctionPrototype
	}
	return IntrinsicFunctionPrototype
}
