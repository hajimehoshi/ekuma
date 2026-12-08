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
	key   *Object
	kind  CtorFieldKind
	param int32
	val   Value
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
	fields      []CtorField
	fastKind    uint8
	cachedRoot  *Shape
	cachedOut   *Shape
	cachedEpoch uint32
}

func (sc *SimpleCtor) CachedRoot() *Shape  { return sc.cachedRoot }
func (sc *SimpleCtor) CachedOut() *Shape   { return sc.cachedOut }
func (sc *SimpleCtor) CachedEpoch() uint32 { return sc.cachedEpoch }

func newSimpleCtor(fields []CtorField) *SimpleCtor {
	sc := &SimpleCtor{fields: fields}
	if len(fields) >= 1 && len(fields) <= 4 {
		allDirect, allFalsy := true, true
		for i, f := range fields {
			if f.param != int32(i) {
				allDirect, allFalsy = false, false
				break
			}
			if f.kind != CtorFieldParam {
				allDirect = false
			}
			if f.kind != CtorFieldParamOrFalsyDefault {
				allFalsy = false
			}
		}
		switch {
		case allDirect:
			sc.fastKind = simpleCtorDirectParams
		case allFalsy:
			sc.fastKind = simpleCtorFalsyDefaultParams
		}
	}
	return sc
}

// SimpleNewWrapper describes a function whose body is `return new GlobalCtor(arg0, ...)`.
type SimpleNewWrapper struct {
	global         *GlobalCache
	site           *PropCache
	params         []int32
	identityParams bool
}

func (w *SimpleNewWrapper) Global() *GlobalCache { return w.global }
func (w *SimpleNewWrapper) Site() *PropCache     { return w.site }
func (w *SimpleNewWrapper) Params() []int32      { return w.params }
func (w *SimpleNewWrapper) IdentityParams() bool { return w.identityParams }

// ForwardCtorEntry caches one resolved forwarding target and optional SimpleCtor final shape
// keyed by the instance root shape.
type ForwardCtorEntry struct {
	root   *Shape
	final  *Shape
	target *Object
	ref    *Value
	epoch  uint32
}

// ForwardCtor describes a constructor whose body is `this.<methodKey>.apply(this, arguments)`
// followed by returning `this` (or `undefined`).
type ForwardCtor struct {
	methodKey  *Object
	applyKey   *Object
	applyRef   *Value
	applyEpoch uint32
	entries    [8]ForwardCtorEntry
	entryCount int
	nextSlot   int
}

// FuncProto is the compiled code of a function in the form the interpreter runs,
// shared by all closures made from it.
type FuncProto struct {
	*bytecode.Func

	name   wtf8.String
	code   []bytecode.Instr
	consts []Value
	keys   []*Object

	// caches holds the inline caches, and is nil until a frame of the function is pushed.
	caches []PropCache
	protos []*FuncProto

	templates       []TemplateSite
	regExps         []RegExpSite
	objectLitShapes []*Shape

	// ncopied is the number of the upvalues that are copies of the variables, by
	// [bytecode.UpvalDesc.ByValue].
	ncopied int

	length  int
	nparams int
	nclear  int
	nregs   int

	// clearFrom is the first register from nparams on that a new frame clears. The first
	// instructions write the registers between nparams and clearFrom before anything reads them.
	clearFrom int

	strict             bool
	isGenerator        bool
	isAsync            bool
	isConstructor      bool
	isClassConstructor bool
	isDerived          bool
	needsExtra         bool

	// legacyCallerArguments says whether the functions have the own properties caller and arguments
	// that implementations add to non-strict ordinary functions.
	legacyCallerArguments bool

	// script is the [[ScriptOrModule]] of the functions. Only scriptOrModuleOf reads it.
	script any

	// realm is the [[Realm]] of the functions. Each frame enters the context of the realm of its
	// linked code, including a replacement tail frame.
	realm *RealmPart

	// thisReg is the register that the first instruction loads this into, or -1 when the
	// first instruction does not load this. thisSloppy says whether it converts this the way
	// a non-strict function sees it.
	thisReg    int32
	thisSloppy bool

	// heapRegs says whether the frames of the functions keep their registers in their
	// generator instead of on the stack.
	heapRegs bool

	// inlineFrames says whether the fast paths of the interpreter loop may push frames of the
	// functions: the inline caches exist, and the functions are neither generators, async
	// functions nor class constructors.
	inlineFrames bool

	// inlineNew says whether OpNew may push frames of the constructor without re-entering exec.
	inlineNew bool

	// plainReturn says whether returns from frames of the function may skip polling interrupts.
	plainReturn bool

	// returnedProperty is the cache for x when the function starts with return this.x.
	returnedProperty *PropCache

	// simpleCtor is non-nil when the function is a simple field-initializing constructor.
	simpleCtor *SimpleCtor

	// forwardCtor is non-nil when the function forwards construction to this.<method>.apply(this, arguments).
	forwardCtor *ForwardCtor

	// simpleNewWrapper is non-nil when the function returns `new GlobalCtor(arg0, ...)`.
	simpleNewWrapper *SimpleNewWrapper

	leafKind    LeafKind
	leafOp      bytecode.Opcode
	leafIndex   int32
	leafIndex2  int32
	leafCache   *PropCache
	leafCache2  *PropCache
	leafCache3  *PropCache
	leafCache4  *PropCache
	leafGlobal  *GlobalCache
	leafGlobal2 *GlobalCache
	leafValue   Value
	leafStep    float64

	// globals holds the inline caches of global variables, which Prepare allocates with
	// caches. It comes after the fields that calls read.
	globals []GlobalCache

	// plainFunction is the initial state of ordinary closures without upvalues.
	plainFunction *Function
}

// NewFuncProto returns a linked function prototype initialized from f for realm.
func NewFuncProto(f *bytecode.Func, realm *RealmPart) *FuncProto {
	legacy := !f.Strict && !f.IsArrow && !f.IsMethod && !f.IsGenerator && !f.IsAsync && !f.IsClassConstructor
	p := &FuncProto{
		Func:                  f,
		name:                  f.Name,
		code:                  f.Code,
		consts:                make([]Value, len(f.Consts)),
		keys:                  make([]*Object, len(f.Keys)),
		protos:                make([]*FuncProto, len(f.Protos)),
		templates:             make([]TemplateSite, len(f.Templates)),
		regExps:               make([]RegExpSite, len(f.RegExps)),
		length:                f.Length,
		nparams:               f.NumParams,
		nclear:                f.NumClear,
		nregs:                 f.NumRegs,
		strict:                f.Strict,
		isGenerator:           f.IsGenerator,
		isAsync:               f.IsAsync,
		isConstructor:         f.IsConstructor,
		isClassConstructor:    f.IsClassConstructor,
		isDerived:             f.IsDerived,
		needsExtra:            f.NeedsExtra || legacy,
		legacyCallerArguments: legacy,
		realm:                 realm,
		thisReg:               -1,
		heapRegs:              f.IsGenerator || f.IsAsync,
	}
	if len(f.ObjectLits) > 0 {
		p.objectLitShapes = make([]*Shape, len(f.ObjectLits))
	}
	if len(f.Code) > 0 {
		switch i := f.Code[0]; i.Op {
		case bytecode.OpLoadThis:
			p.thisReg = i.A
		case bytecode.OpLoadThisSloppy:
			p.thisReg, p.thisSloppy = i.A, true
		}
	}
	p.clearFrom = f.NumParams
	for _, i := range f.Code {
		switch i.Op {
		case bytecode.OpLoadThis, bytecode.OpLoadThisSloppy, bytecode.OpLoadNewTarget, bytecode.OpLoadHome, bytecode.OpLoadCallee, bytecode.OpLoadTDZ:
			if int(i.A) == p.clearFrom {
				p.clearFrom++
				continue
			}
		}
		break
	}
	for _, d := range f.Upvals {
		if d.ByValue {
			p.ncopied++
		}
	}
	return p
}

func (p *FuncProto) Name() wtf8.String                   { return p.name }
func (p *FuncProto) Code() []bytecode.Instr              { return p.code }
func (p *FuncProto) SetCode(code []bytecode.Instr)       { p.code = code }
func (p *FuncProto) Consts() []Value                     { return p.consts }
func (p *FuncProto) Keys() []*Object                     { return p.keys }
func (p *FuncProto) Caches() []PropCache                 { return p.caches }
func (p *FuncProto) Protos() []*FuncProto                { return p.protos }
func (p *FuncProto) Templates() []TemplateSite           { return p.templates }
func (p *FuncProto) RegExps() []RegExpSite               { return p.regExps }
func (p *FuncProto) ObjectLitShapes() []*Shape           { return p.objectLitShapes }
func (p *FuncProto) Ncopied() int                        { return p.ncopied }
func (p *FuncProto) Length() int                         { return p.length }
func (p *FuncProto) Nparams() int                        { return p.nparams }
func (p *FuncProto) Nclear() int                         { return p.nclear }
func (p *FuncProto) SetNclear(n int)                     { p.nclear = n }
func (p *FuncProto) Nregs() int                          { return p.nregs }
func (p *FuncProto) ClearFrom() int                      { return p.clearFrom }
func (p *FuncProto) Strict() bool                        { return p.strict }
func (p *FuncProto) IsGenerator() bool                   { return p.isGenerator }
func (p *FuncProto) IsAsync() bool                       { return p.isAsync }
func (p *FuncProto) IsConstructor() bool                 { return p.isConstructor }
func (p *FuncProto) IsClassConstructor() bool            { return p.isClassConstructor }
func (p *FuncProto) IsDerived() bool                     { return p.isDerived }
func (p *FuncProto) NeedsExtra() bool                    { return p.needsExtra }
func (p *FuncProto) LegacyCallerArguments() bool         { return p.legacyCallerArguments }
func (p *FuncProto) Script() any                         { return p.script }
func (p *FuncProto) SetScript(script any)                { p.script = script }
func (p *FuncProto) Realm() *RealmPart                   { return p.realm }
func (p *FuncProto) ThisReg() int32                      { return p.thisReg }
func (p *FuncProto) ThisSloppy() bool                    { return p.thisSloppy }
func (p *FuncProto) HeapRegs() bool                      { return p.heapRegs }
func (p *FuncProto) InlineFrames() bool                  { return p.inlineFrames }
func (p *FuncProto) InlineNew() bool                     { return p.inlineNew }
func (p *FuncProto) PlainReturn() bool                   { return p.plainReturn }
func (p *FuncProto) ReturnedProperty() *PropCache        { return p.returnedProperty }
func (p *FuncProto) SimpleCtor() *SimpleCtor             { return p.simpleCtor }
func (p *FuncProto) ForwardCtor() *ForwardCtor           { return p.forwardCtor }
func (p *FuncProto) SimpleNewWrapper() *SimpleNewWrapper { return p.simpleNewWrapper }
func (p *FuncProto) LeafKind() LeafKind                  { return p.leafKind }
func (p *FuncProto) LeafOp() bytecode.Opcode             { return p.leafOp }
func (p *FuncProto) LeafIndex() int32                    { return p.leafIndex }
func (p *FuncProto) LeafIndex2() int32                   { return p.leafIndex2 }
func (p *FuncProto) LeafCache() *PropCache               { return p.leafCache }
func (p *FuncProto) LeafCache2() *PropCache              { return p.leafCache2 }
func (p *FuncProto) LeafCache3() *PropCache              { return p.leafCache3 }
func (p *FuncProto) LeafCache4() *PropCache              { return p.leafCache4 }
func (p *FuncProto) LeafGlobal() *GlobalCache            { return p.leafGlobal }
func (p *FuncProto) LeafGlobal2() *GlobalCache           { return p.leafGlobal2 }
func (p *FuncProto) LeafValue() Value                    { return p.leafValue }
func (p *FuncProto) LeafStep() float64                   { return p.leafStep }
func (p *FuncProto) Globals() []GlobalCache              { return p.globals }

// ClearShortcuts clears the frameless call shortcuts on p and its nested prototypes.
func (p *FuncProto) ClearShortcuts() {
	p.Prepare()
	p.leafKind = LeafNone
	p.returnedProperty = nil
	p.simpleCtor = nil
	p.forwardCtor = nil
	p.simpleNewWrapper = nil
	for _, q := range p.protos {
		q.ClearShortcuts()
	}
}

type TemplateSite struct {
	cooked []Value
	raw    []Value
	object *Object
}

func NewTemplateSite(cooked, raw []Value) TemplateSite {
	return TemplateSite{
		cooked: cooked,
		raw:    raw,
	}
}

func (t *TemplateSite) Cooked() []Value     { return t.cooked }
func (t *TemplateSite) Raw() []Value        { return t.raw }
func (t *TemplateSite) Object() *Object     { return t.object }
func (t *TemplateSite) SetObject(o *Object) { t.object = o }

// FirstCleared returns the first register that a new frame of p for argc arguments clears.
func (p *FuncProto) FirstCleared(argc int) int {
	if argc < p.nparams {
		return argc
	}
	return p.clearFrom
}

// PollReturnCodeLen is the smallest bytecode length of a function whose returns to a JavaScript
// caller check for a pending interruption.
const PollReturnCodeLen = 1024

// Prepare allocates the inline caches of p, which a frame of p needs.
func (p *FuncProto) Prepare() {
	if p.caches == nil {
		p.caches = make([]PropCache, p.NumCaches)
		p.globals = make([]GlobalCache, p.NumGlobalCaches)
		p.inlineFrames = !p.heapRegs && !p.isClassConstructor
		p.inlineNew = !p.heapRegs
		p.plainReturn = len(p.code) < PollReturnCodeLen
		p.prepareLeaf()
		if p.inlineFrames && p.thisReg >= 0 && len(p.code) >= 3 {
			get, ret := p.code[1], p.code[2]
			if get.Op == bytecode.OpGetProp && get.B == p.thisReg && ret.Op == bytecode.OpReturn && ret.A == get.A {
				p.returnedProperty = &p.caches[get.C]
			}
		}
		if p.inlineNew && p.thisReg >= 0 && p.isConstructor && !p.isDerived && len(p.Handlers) == 0 && p.returnedProperty == nil {
			p.simpleCtor = p.detectSimpleCtor()
			if p.simpleCtor == nil {
				p.forwardCtor = p.detectForwardCtor()
			}
		}
		if p.inlineFrames && !p.Func.NeedsExtra && p.thisReg < 0 && len(p.Handlers) == 0 && p.leafKind == LeafNone {
			p.simpleNewWrapper = p.detectSimpleNewWrapper()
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
		return p.consts[in.B], true
	}
	return Undefined, false
}

func (p *FuncProto) detectSimpleCtor() *SimpleCtor {
	code := p.code
	thisReg := p.thisReg
	// The shortcut takes the arguments from the call, which loading this would change.
	if int(thisReg) < p.nparams {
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
			if f.key == key {
				return false
			}
		}
		fields = append(fields, cf)
		return true
	}
	pc := 1
	if p.isClassConstructor && len(code) >= 3 &&
		code[1].Op == bytecode.OpLoadCallee && int(code[1].A) >= p.nparams &&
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
			if in.A != int32(pc+2) || in.B < 0 || int(in.B) >= p.nparams || int(in.B) >= len(defaultKind) || defaultKind[in.B] != 0 || pc+1 >= len(code) {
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
			if in.A != int32(pc+2) || in.B < 0 || int(in.B) >= p.nparams || int(in.B) >= len(defaultKind) || defaultKind[in.B] != 0 || pc+1 >= len(code) {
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
			if int(tmp) < p.nparams || tmp == thisReg || param < 0 || int(param) >= p.nparams {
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
			key := p.keys[set.B]
			if !addField(key, CtorField{
				key:   key,
				kind:  CtorFieldParamOrFalsyDefault,
				param: param,
				val:   val,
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
			if in.A != int32(pc+3) || param < 0 || int(param) >= p.nparams {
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
			if mv.Op != bytecode.OpMove || mv.B != param || int(tmp) < p.nparams || tmp == thisReg {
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
			key := p.keys[set.B]
			if !addField(key, CtorField{
				key:   key,
				kind:  CtorFieldParamOrFalsyDefault,
				param: param,
				val:   val,
			}) {
				return nil
			}
			pc += 5
		case bytecode.OpSetProp, bytecode.OpSetPropStrict:
			if in.A != thisReg || in.C < 0 || int(in.C) >= p.nparams || in.C == thisReg || len(fields) >= MaxInlineObjectValues {
				return nil
			}
			key := p.keys[in.B]
			cf := CtorField{
				key:   key,
				kind:  CtorFieldParam,
				param: in.C,
			}
			if int(in.C) < len(defaultKind) && defaultKind[in.C] != 0 {
				cf.kind = defaultKind[in.C]
				cf.val = paramDefaults[in.C]
			}
			if !addField(key, cf) {
				return nil
			}
			pc++
		case bytecode.OpLoadNull, bytecode.OpLoadTrue, bytecode.OpLoadFalse, bytecode.OpLoadUndef, bytecode.OpLoadInt, bytecode.OpLoadK:
			if int(in.A) < p.nparams || in.A == thisReg || pc+1 >= len(code) || len(fields) >= MaxInlineObjectValues {
				return nil
			}
			set := code[pc+1]
			if (set.Op != bytecode.OpSetProp && set.Op != bytecode.OpSetPropStrict) || set.A != thisReg || set.C != in.A {
				return nil
			}
			key := p.keys[set.B]
			val, _ := p.loadConstValue(in)
			if !addField(key, CtorField{
				key:  key,
				kind: CtorFieldConst,
				val:  val,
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
	code := p.code
	if len(code) != 6 {
		return nil
	}
	thisReg := p.thisReg
	// The shortcut takes the arguments from the call, which loading this would change.
	if int(thisReg) < p.nparams {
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
	if ex.Op != bytecode.OpExtra || int(ex.A) < p.nparams || ex.A == thisReg || ex.A == get.A || ex.A == gm.A || ex.A == gm.A+1 {
		return nil
	}
	ret := code[5]
	if ret.Op != bytecode.OpReturnUndef && (ret.Op != bytecode.OpReturn || ret.A != thisReg || ap.A == thisReg) {
		return nil
	}
	return &ForwardCtor{
		methodKey: p.keys[get.C],
		applyKey:  p.keys[gm.C],
	}
}

func (p *FuncProto) prepareLeaf() {
	// These prefixes cannot expose the running frame through the legacy arguments property.
	// Any parameter initialization that runs code precedes the body in the instruction stream.
	if !p.inlineFrames || p.Func.NeedsExtra || len(p.code) == 0 {
		return
	}
	if p.thisReg >= 0 {
		// The shortcuts take this and the arguments from the call, so no instruction may write
		// p.thisReg or a parameter that a later one reads.
		if len(p.code) >= 4 {
			get, second, ret := p.code[1], p.code[2], p.code[3]
			if get.Op == bytecode.OpGetProp && get.B == p.thisReg && ret.Op == bytecode.OpReturn && ret.A == second.A {
				switch second.Op {
				case bytecode.OpGetLength:
					if second.B == get.A {
						p.leafKind, p.leafCache = LeafThisPropLength, &p.caches[get.C]
						return
					}
				case bytecode.OpGetIndex:
					if second.B == get.A && uint(second.C) < uint(p.nparams) && second.C != p.thisReg && second.C != get.A {
						p.leafKind, p.leafCache, p.leafIndex = LeafThisPropIndex, &p.caches[get.C], second.C
						return
					}
				}
			}
			if (get.Op == bytecode.OpGetGlobal || get.Op == bytecode.OpGetGlobalStrict) && get.A != p.thisReg &&
				(second.Op == bytecode.OpSetProp || second.Op == bytecode.OpSetPropStrict) &&
				second.A == p.thisReg && second.C == get.A &&
				ret.Op == bytecode.OpReturnUndef {
				p.leafKind, p.leafGlobal, p.leafCache = LeafThisPropSetGlobal, &p.globals[get.C], &p.caches[second.B]
				return
			}
			if val, ok := p.loadConstValue(get); ok && get.A != p.thisReg &&
				(second.Op == bytecode.OpSetProp || second.Op == bytecode.OpSetPropStrict) &&
				second.A == p.thisReg && second.C == get.A &&
				ret.Op == bytecode.OpReturnUndef {
				p.leafKind, p.leafValue, p.leafCache = LeafThisPropSetConst, val, &p.caches[second.B]
				return
			}
		}
		if len(p.code) >= 6 {
			get, g, bit, set, ret := p.code[1], p.code[2], p.code[3], p.code[4], p.code[5]
			if get.Op == bytecode.OpGetProp && get.B == p.thisReg && get.A != p.thisReg &&
				(g.Op == bytecode.OpGetGlobal || g.Op == bytecode.OpGetGlobalStrict) && g.A != get.A && g.A != p.thisReg &&
				(bit.Op == bytecode.OpBitAnd || bit.Op == bytecode.OpBitOr || bit.Op == bytecode.OpBitXor) &&
				((bit.B == get.A && bit.C == g.A) || (bit.B == g.A && bit.C == get.A)) && bit.A != p.thisReg &&
				(set.Op == bytecode.OpSetProp || set.Op == bytecode.OpSetPropStrict) &&
				set.A == p.thisReg && set.C == bit.A &&
				ret.Op == bytecode.OpReturnUndef {
				p.leafKind = LeafThisPropBitGlobal
				p.leafOp = bit.Op
				p.leafCache = &p.caches[get.C]
				p.leafGlobal = &p.globals[g.C]
				p.leafCache2 = &p.caches[set.B]
				return
			}
			if get.Op == bytecode.OpGetProp && get.B == p.thisReg &&
				(g.Op == bytecode.OpGetGlobal || g.Op == bytecode.OpGetGlobalStrict) && g.A != get.A &&
				bit.Op == bytecode.OpGetProp && bit.B == g.A && bit.A != get.A &&
				(set.Op == bytecode.OpEq || set.Op == bytecode.OpNe || set.Op == bytecode.OpStrictEq || set.Op == bytecode.OpStrictNe) &&
				((set.B == get.A && set.C == bit.A) || (set.B == bit.A && set.C == get.A)) &&
				ret.Op == bytecode.OpReturn && ret.A == set.A {
				p.leafKind = LeafThisPropCmpGlobalProp
				p.leafOp = set.Op
				p.leafCache = &p.caches[get.C]
				p.leafGlobal = &p.globals[g.C]
				p.leafCache2 = &p.caches[bit.C]
				return
			}
		}
		if len(p.code) >= 9 {
			get, g, gp, jmp, p1, jend, p2, ret := p.code[1], p.code[2], p.code[3], p.code[4], p.code[5], p.code[6], p.code[7], p.code[8]
			if get.Op == bytecode.OpGetProp && get.B == p.thisReg && get.A != p.thisReg &&
				(g.Op == bytecode.OpGetGlobal || g.Op == bytecode.OpGetGlobalStrict) && g.A != get.A && g.A != p.thisReg &&
				gp.Op == bytecode.OpGetProp && gp.B == g.A && gp.A != get.A && gp.A != p.thisReg &&
				(jmp.Op == bytecode.OpJumpNotEq || jmp.Op == bytecode.OpJumpNotSEq) && jmp.A == 7 &&
				((jmp.B == get.A && jmp.C == gp.A) || (jmp.B == gp.A && jmp.C == get.A)) &&
				p1.Op == bytecode.OpGetProp && p1.B == p.thisReg &&
				jend.Op == bytecode.OpJump && jend.A == 8 &&
				p2.Op == bytecode.OpGetProp && p2.B == p.thisReg && p2.A == p1.A &&
				ret.Op == bytecode.OpReturn && ret.A == p1.A {
				p.leafKind = LeafThisPropSelect
				p.leafCache = &p.caches[get.C]
				p.leafGlobal = &p.globals[g.C]
				p.leafCache2 = &p.caches[gp.C]
				p.leafCache3 = &p.caches[p1.C]
				p.leafCache4 = &p.caches[p2.C]
				return
			}
		}
		if len(p.code) >= 11 {
			get1, g1, bit, zero, ne, jif, get2, g2, eq, ret := p.code[1], p.code[2], p.code[3], p.code[4], p.code[5], p.code[6], p.code[7], p.code[8], p.code[9], p.code[10]
			if get1.Op == bytecode.OpGetProp && get1.B == p.thisReg && get1.A != p.thisReg &&
				(g1.Op == bytecode.OpGetGlobal || g1.Op == bytecode.OpGetGlobalStrict) && g1.A != get1.A && g1.A != p.thisReg &&
				bit.Op == bytecode.OpBitAnd &&
				((bit.B == get1.A && bit.C == g1.A) || (bit.B == g1.A && bit.C == get1.A)) && bit.A != p.thisReg &&
				zero.Op == bytecode.OpLoadInt && zero.B == 0 && zero.A != bit.A && zero.A != p.thisReg &&
				(ne.Op == bytecode.OpNe || ne.Op == bytecode.OpStrictNe) &&
				((ne.B == bit.A && ne.C == zero.A) || (ne.B == zero.A && ne.C == bit.A)) && ne.A != p.thisReg &&
				jif.Op == bytecode.OpJumpIf && jif.A == 10 && jif.B == ne.A &&
				get2.Op == bytecode.OpGetProp && get2.B == p.thisReg && p.keys[get2.C] == p.keys[get1.C] &&
				(g2.Op == bytecode.OpGetGlobal || g2.Op == bytecode.OpGetGlobalStrict) && g2.A != get2.A &&
				(eq.Op == bytecode.OpEq || eq.Op == bytecode.OpStrictEq) && eq.A == ne.A &&
				((eq.B == get2.A && eq.C == g2.A) || (eq.B == g2.A && eq.C == get2.A)) &&
				ret.Op == bytecode.OpReturn && ret.A == ne.A {
				p.leafKind = LeafThisPropBitOrEqGlobal
				p.leafCache = &p.caches[get1.C]
				p.leafGlobal = &p.globals[g1.C]
				p.leafGlobal2 = &p.globals[g2.C]
				return
			}
		}
		return
	}
	first := p.code[0]
	switch first.Op {
	case bytecode.OpReturnUndef:
		p.leafKind = LeafReturnConst
		return
	case bytecode.OpReturn:
		if uint(first.A) < uint(p.nparams) {
			p.leafKind, p.leafIndex = LeafReturnParam, first.A
		}
		return
	}
	if len(p.code) >= 4 {
		g, inst, extra, ret := p.code[0], p.code[1], p.code[2], p.code[3]
		if (g.Op == bytecode.OpGetGlobal || g.Op == bytecode.OpGetGlobalStrict) &&
			inst.Op == bytecode.OpInstanceof && !inst.FuseCompound &&
			uint(inst.B) < uint(p.nparams) && g.A != inst.B && inst.C == g.A &&
			extra.Op == bytecode.OpExtra &&
			ret.Op == bytecode.OpReturn && ret.A == inst.A {
			p.leafKind = LeafParamInstanceof
			p.leafIndex = inst.B
			p.leafGlobal = &p.globals[g.C]
			p.leafCache = &p.caches[extra.A]
			return
		}
	}
	if len(p.code) < 2 {
		return
	}
	ret := p.code[1]
	if ret.Op == bytecode.OpReturnUndef {
		switch first.Op {
		case bytecode.OpIncUpval:
			p.leafKind, p.leafIndex, p.leafStep = LeafStepUpval, first.A, 1
		case bytecode.OpDecUpval:
			p.leafKind, p.leafIndex, p.leafStep = LeafStepUpval, first.A, -1
		}
		return
	}
	if ret.Op != bytecode.OpReturn || ret.A != first.A {
		return
	}
	var v Value
	switch first.Op {
	case bytecode.OpLoadK:
		v = p.consts[first.B]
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
		if uint(first.B) < uint(p.nparams) {
			p.leafKind, p.leafIndex = LeafReturnParam, first.B
		}
		return
	case bytecode.OpAdd, bytecode.OpSub, bytecode.OpMul:
		if uint(first.B) < uint(p.nparams) && uint(first.C) < uint(p.nparams) {
			p.leafKind, p.leafOp, p.leafIndex, p.leafIndex2 = LeafBinaryNum, first.Op, first.B, first.C
		}
		return
	case bytecode.OpGetProp:
		if uint(first.B) < uint(p.nparams) {
			p.leafKind, p.leafIndex, p.leafCache = LeafParamProp, first.B, &p.caches[first.C]
		}
		return
	default:
		return
	}
	p.leafKind, p.leafValue = LeafReturnConst, v
}

func (p *FuncProto) detectSimpleNewWrapper() *SimpleNewWrapper {
	if len(p.code) < 4 {
		return nil
	}
	g := p.code[0]
	if g.Op != bytecode.OpGetGlobal && g.Op != bytecode.OpGetGlobalStrict {
		return nil
	}
	// The shortcut takes the arguments from the call, so the callee and the arguments of OpNew
	// go above the parameters that the moves read.
	base := g.A
	if int(base) < p.nparams {
		return nil
	}
	pc := 1
	var params []int32
	identity := true
	for pc+2 < len(p.code) && p.code[pc].Op == bytecode.OpMove {
		mv := p.code[pc]
		j := pc - 1
		if mv.A != base+2+int32(j) || uint(mv.B) >= uint(p.nparams) {
			return nil
		}
		if mv.B != int32(j) {
			identity = false
		}
		params = append(params, mv.B)
		pc++
	}
	if pc+2 >= len(p.code) {
		return nil
	}
	opNew, extra, ret := p.code[pc], p.code[pc+1], p.code[pc+2]
	if opNew.Op != bytecode.OpNew || opNew.B != base || opNew.C != int32(len(params)) {
		return nil
	}
	if extra.Op != bytecode.OpExtra || ret.Op != bytecode.OpReturn || ret.A != opNew.A {
		return nil
	}
	return &SimpleNewWrapper{
		global:         &p.globals[g.C],
		site:           &p.caches[extra.A],
		params:         params,
		identityParams: identity,
	}
}

// ClosurePrototypeIntrinsic returns the intrinsic prototype of closures of p.
func (p *FuncProto) ClosurePrototypeIntrinsic() Intrinsic {
	switch {
	case p.isGenerator && p.isAsync:
		return IntrinsicAsyncGeneratorFunctionPrototype
	case p.isGenerator:
		return IntrinsicGeneratorFunctionPrototype
	case p.isAsync:
		return IntrinsicAsyncFunctionPrototype
	}
	return IntrinsicFunctionPrototype
}
