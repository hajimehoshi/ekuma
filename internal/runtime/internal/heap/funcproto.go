// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/cache"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

type LeafKind = bytecode.LeafKind

const (
	LeafNone                  = bytecode.LeafNone
	leafReturnConst           = bytecode.LeafReturnConst
	LeafReturnParam           = bytecode.LeafReturnParam
	LeafStepUpval             = bytecode.LeafStepUpval
	LeafBinaryNum             = bytecode.LeafBinaryNum
	LeafParamProp             = bytecode.LeafParamProp
	LeafThisProp              = bytecode.LeafThisProp
	LeafThisPropLength        = bytecode.LeafThisPropLength
	LeafThisPropIndex         = bytecode.LeafThisPropIndex
	LeafThisPropSetGlobal     = bytecode.LeafThisPropSetGlobal
	LeafThisPropBitGlobal     = bytecode.LeafThisPropBitGlobal
	LeafThisPropBitOrEqGlobal = bytecode.LeafThisPropBitOrEqGlobal
	LeafThisPropCmpGlobalProp = bytecode.LeafThisPropCmpGlobalProp
	LeafThisPropSelect        = bytecode.LeafThisPropSelect
	LeafThisPropSetConst      = bytecode.LeafThisPropSetConst
	LeafThisPropCall          = bytecode.LeafThisPropCall
)

// LeafInfo holds runtime-resolved metadata for a frameless leaf function shortcut.
type LeafInfo struct {
	kind    LeafKind
	op      bytecode.Opcode
	index   int32
	index2  int32
	cache   *PropCache
	cache2  *PropCache
	cache3  *PropCache
	cache4  *PropCache
	global  *GlobalCache
	global2 *GlobalCache
	value   Value
	step    float64
}

func (l *LeafInfo) Kind() LeafKind        { return l.kind }
func (l *LeafInfo) Op() bytecode.Opcode   { return l.op }
func (l *LeafInfo) Index() int32          { return l.index }
func (l *LeafInfo) Index2() int32         { return l.index2 }
func (l *LeafInfo) Cache() *PropCache     { return l.cache }
func (l *LeafInfo) Cache2() *PropCache    { return l.cache2 }
func (l *LeafInfo) Cache3() *PropCache    { return l.cache3 }
func (l *LeafInfo) Cache4() *PropCache    { return l.cache4 }
func (l *LeafInfo) Global() *GlobalCache  { return l.global }
func (l *LeafInfo) Global2() *GlobalCache { return l.global2 }
func (l *LeafInfo) Value() Value          { return l.value }
func (l *LeafInfo) Step() float64         { return l.step }

type ctorFieldKind uint8

const (
	ctorFieldParam ctorFieldKind = iota
	ctorFieldConst
	ctorFieldParamOrDefault
	ctorFieldParamOrFalsyDefault
)

type ctorField struct {
	key   *Object
	kind  ctorFieldKind
	param int32
	val   Value
}

const (
	simpleCtorGeneral uint8 = iota
	simpleCtorDirectParams
	simpleCtorFalsyDefaultParams
)

// simpleCtor describes a plain constructor that only assigns parameters or constants to own
// properties of this and then returns this or nothing. The field initializers of a class
// constructor are not part of what it describes.
type simpleCtor struct {
	//ekuma:retention-policy immutable compile-time field list; lifetime matches FuncProto
	fields      []ctorField
	fastKind    uint8
	cachedRoot  *Shape
	cachedOut   *Shape
	cachedEpoch uint64
}

func (sc *simpleCtor) CachedRoot() *Shape     { return sc.cachedRoot }
func (sc *simpleCtor) CachedOut() *Shape      { return sc.cachedOut }
func (sc *simpleCtor) CachedEpoch() uint64    { return sc.cachedEpoch }
func (sc *simpleCtor) FieldCount() int        { return len(sc.fields) }
func (sc *simpleCtor) FieldKey(i int) *Object { return sc.fields[i].key }

// DirectArity returns the direct-parameter field count (1..4) when finalShape has no extra slots
// and every field is copied directly from its matching parameter, or 0 otherwise.
func (sc *simpleCtor) DirectArity(finalShape *Shape) int32 {
	if finalShape.extraSlots == 0 && sc.fastKind == simpleCtorDirectParams && len(sc.fields) >= 1 && len(sc.fields) <= 4 {
		return int32(len(sc.fields))
	}
	return 0
}

func newSimpleCtor(fields []ctorField) *simpleCtor {
	sc := &simpleCtor{fields: fields}
	if len(fields) >= 1 && len(fields) <= 4 {
		allDirect, allFalsy := true, true
		for i, f := range fields {
			if f.param != int32(i) {
				allDirect, allFalsy = false, false
				break
			}
			if f.kind != ctorFieldParam {
				allDirect = false
			}
			if f.kind != ctorFieldParamOrFalsyDefault {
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

// simpleNewWrapper describes a function whose body is `return new GlobalCtor(arg0, ...)`.
type simpleNewWrapper struct {
	global         *GlobalCache
	site           *PropCache
	params         []int32
	identityParams bool
}

func (w *simpleNewWrapper) Global() *GlobalCache { return w.global }
func (w *simpleNewWrapper) Site() *PropCache     { return w.site }
func (w *simpleNewWrapper) Params() []int32      { return w.params }
func (w *simpleNewWrapper) IdentityParams() bool { return w.identityParams }

// forwardCtorEntry caches one resolved forwarding target and optional simpleCtor final shape
// keyed by the instance root shape.
type forwardCtorEntry struct {
	root   *Shape
	final  *Shape
	target *Object
	ref    *Value
	epoch  uint64
}

// forwardCtor describes a constructor whose body is `this.<methodKey>.apply(this, arguments)`
// followed by returning `this` (or `undefined`).
type forwardCtor struct {
	owner      *FuncProto
	methodKey  *Object
	applyKey   *Object
	applyRef   *Value
	applyEpoch uint64
	//ekuma:retention-policy fixed-size 8-entry forwarding constructor cache; stale entries cleared on protoEpoch advance
	entries    [8]forwardCtorEntry
	entryCount int
	nextSlot   int
}

func (fc *forwardCtor) MethodKey() *Object { return fc.methodKey }
func (fc *forwardCtor) ApplyKey() *Object  { return fc.applyKey }

// FuncProto is the compiled code of a function in the form the interpreter runs,
// shared by all closures made from it.
type FuncProto struct {
	*bytecode.Func

	name wtf8.String
	code []bytecode.Instr
	//ekuma:retention-policy immutable compile-time constant pool; lifetime matches FuncProto
	consts []Value
	//ekuma:retention-policy immutable compile-time property key table; lifetime matches FuncProto
	keys []*Object

	// caches holds the inline caches, and is nil until a frame of the function is pushed.
	//ekuma:retention-policy fixed-size per-function inline caches sized at link time; lifetime matches FuncProto
	caches []PropCache
	//ekuma:retention-policy immutable nested function table; lifetime matches FuncProto
	protos []*FuncProto

	//ekuma:retention-policy fixed-size per-function template sites; lifetime matches FuncProto
	templates []TemplateSite
	//ekuma:retention-policy fixed-size per-function RegExp sites; lifetime matches FuncProto
	regExps []RegExpSite
	//ekuma:retention-policy fixed-size per-function object literal shape cache; lifetime matches FuncProto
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

	strict               bool
	isGenerator          bool
	isAsync              bool
	isConstructor        bool
	isClassConstructor   bool
	isDerived            bool
	isDefaultConstructor bool
	needsExtra           bool

	// legacyCallerArguments says whether the functions have the own properties caller and arguments
	// that implementations add to non-strict ordinary functions.
	legacyCallerArguments bool

	// script is the [[ScriptOrModule]] of the functions. Only scriptOrModuleOf reads it.
	script any

	// scriptRealm is the owning realm of script, or nil when script has none.
	scriptRealm *RealmPart

	// realm is the [[Realm]] of the functions. Each frame enters the context of the realm of its
	// linked code, including a replacement tail frame.
	realm *RealmPart

	// thisReg is the register that the first instruction loads this into, or -1 when the
	// first instruction does not load this. thisSloppy says whether it converts this the way
	// a non-strict function sees it.
	thisReg     int32
	thisSloppy  bool
	lazyArgsReg int32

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
	simpleCtor *simpleCtor

	// forwardCtor is non-nil when the function forwards construction to this.<method>.apply(this, arguments).
	forwardCtor *forwardCtor

	// simpleNewWrapper is non-nil when the function returns `new GlobalCtor(arg0, ...)`.
	simpleNewWrapper *simpleNewWrapper

	// leaf is non-nil when the function has a frameless leaf shortcut.
	leaf *LeafInfo

	// globals holds the inline caches of global variables, which Prepare allocates with
	// caches. It comes after the fields that calls read.
	//ekuma:retention-policy fixed-size per-function global inline caches sized at link time; lifetime matches FuncProto
	globals []GlobalCache

	// fieldCaches tracks populated classFieldCaches owned by constructors sharing this FuncProto
	// so PruneInlineCaches and ClearInlineCaches can clear and detach them without shading
	// classFields or ClassElement keys/initializers.
	fieldCaches cache.WeakList[classFieldCaches]

	// plainFunction is the initial state of ordinary closures without upvalues.
	plainFunction *Function

	// crossRealmEpoch is the value of [SpaceCrossRealmProtoEpoch] at which p's inline caches
	// were last known to be free of foreign-realm references.
	crossRealmEpoch uint64
}

// NewFuncProto returns a linked function prototype initialized from f for realm.
func NewFuncProto(poller poll.Poller, f *bytecode.Func, realm *RealmPart) *FuncProto {
	legacy := f.LegacyCallerArguments()
	lazyArgsReg := f.LazyArgsReg
	if lazyArgsReg == 0 && len(f.EvalScopes) == 0 {
		lazyArgsReg = -1
	}
	p := &FuncProto{
		Func:                  f,
		name:                  wtf8.Clone(poller, f.Name),
		code:                  f.Code,
		consts:                poll.MakeSlice[Value](poller, len(f.Consts)),
		keys:                  poll.MakeSlice[*Object](poller, len(f.Keys)),
		protos:                poll.MakeSlice[*FuncProto](poller, len(f.Protos)),
		templates:             poll.MakeSlice[TemplateSite](poller, len(f.Templates)),
		regExps:               poll.MakeSlice[RegExpSite](poller, len(f.RegExps)),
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
		isDefaultConstructor:  f.IsDefaultConstructor,
		needsExtra:            f.NeedsExtra || legacy,
		legacyCallerArguments: legacy,
		realm:                 realm,
		thisReg:               -1,
		lazyArgsReg:           lazyArgsReg,
		heapRegs:              f.IsGenerator || f.IsAsync,
	}
	if realm != nil && realm.Space != nil {
		p.crossRealmEpoch = realm.Space.crossRealmProtoEpoch
	}
	if len(f.ObjectLits) > 0 {
		p.objectLitShapes = poll.MakeSlice[*Shape](poller, len(f.ObjectLits))
	}
	if len(f.Code) > 0 {
		switch i := f.Code[0]; i.Op {
		case bytecode.OpLoadThis:
			p.thisReg = i.A
		case bytecode.OpLoadThisSloppy:
			p.thisReg, p.thisSloppy = i.A, true
		}
	}
	p.clearFrom = f.ClearFrom
	var pacer poll.Pacer
	for _, d := range f.Upvals {
		pacer.Step(poller)
		if d.ByValue {
			p.ncopied++
		}
	}
	pacer.Flush(poller)
	return p
}

func (p *FuncProto) Name() wtf8.String             { return p.name }
func (p *FuncProto) Code() []bytecode.Instr        { return p.code }
func (p *FuncProto) SetCode(code []bytecode.Instr) { p.code = code }
func (p *FuncProto) Consts() []Value               { return p.consts }
func (p *FuncProto) Keys() []*Object               { return p.keys }

// IsPrepared reports whether p's inline caches have been allocated by Prepare.
func (p *FuncProto) IsPrepared() bool { return p.caches != nil }

func (p *FuncProto) Caches() []PropCache {
	if ValidateExec {
		p.checkCrossRealmEpoch()
	}
	return p.caches
}
func (p *FuncProto) Protos() []*FuncProto        { return p.protos }
func (p *FuncProto) Templates() []TemplateSite   { return p.templates }
func (p *FuncProto) RegExps() []RegExpSite       { return p.regExps }
func (p *FuncProto) ObjectLitShapes() []*Shape   { return p.objectLitShapes }
func (p *FuncProto) Length() int                 { return p.length }
func (p *FuncProto) Nparams() int                { return p.nparams }
func (p *FuncProto) ClearFrom() int              { return p.clearFrom }
func (p *FuncProto) Nclear() int                 { return p.nclear }
func (p *FuncProto) Nregs() int                  { return p.nregs }
func (p *FuncProto) Strict() bool                { return p.strict }
func (p *FuncProto) IsGenerator() bool           { return p.isGenerator }
func (p *FuncProto) IsAsync() bool               { return p.isAsync }
func (p *FuncProto) IsDefaultConstructor() bool  { return p.isDefaultConstructor }
func (p *FuncProto) NeedsExtra() bool            { return p.needsExtra }
func (p *FuncProto) LegacyCallerArguments() bool { return p.legacyCallerArguments }
func (p *FuncProto) Script() any                 { return p.script }
func (p *FuncProto) SetScript(script any, realm *RealmPart) {
	p.script = script
	p.scriptRealm = realm
}
func (p *FuncProto) Realm() *RealmPart  { return p.realm }
func (p *FuncProto) ThisReg() int32     { return p.thisReg }
func (p *FuncProto) ThisSloppy() bool   { return p.thisSloppy }
func (p *FuncProto) LazyArgsReg() int32 { return p.lazyArgsReg }
func (p *FuncProto) HeapRegs() bool     { return p.heapRegs }
func (p *FuncProto) InlineFrames() bool { return p.inlineFrames }
func (p *FuncProto) InlineNew() bool    { return p.inlineNew }
func (p *FuncProto) PlainReturn() bool  { return p.plainReturn }

// SyncEpoch prunes p's inline caches if the space's cross-realm prototype epoch has advanced.
func (p *FuncProto) SyncEpoch() {
	if p.realm != nil && p.realm.Space != nil && p.crossRealmEpoch != p.realm.Space.crossRealmProtoEpoch {
		p.PruneInlineCaches()
	}
}

// SyncSpaceEpoch prunes p's inline caches if sp's cross-realm prototype epoch has advanced.
func (p *FuncProto) SyncSpaceEpoch(sp *Space) {
	if p.crossRealmEpoch != sp.crossRealmProtoEpoch {
		p.PruneInlineCaches()
	}
}

func (p *FuncProto) ReturnedProperty() *PropCache {
	p.SyncEpoch()
	return p.returnedProperty
}

func (p *FuncProto) SimpleCtor() *simpleCtor {
	p.SyncEpoch()
	return p.simpleCtor
}

// ResolveSimpleCtor validates and caches p's simple constructor final shape for root and proto,
// keeping p's cross-realm epoch synchronized across lazy materialization.
func (p *FuncProto) ResolveSimpleCtor(root *Shape, proto *Object, epoch uint64) *Shape {
	p.SyncEpoch()
	sc := p.simpleCtor
	if sc == nil {
		return nil
	}
	finalShape := resolveSimpleCtor(sc, root, proto, epoch)
	p.SyncEpoch()
	return finalShape
}

func (p *FuncProto) ForwardCtor() *forwardCtor {
	p.SyncEpoch()
	return p.forwardCtor
}

func (p *FuncProto) SimpleNewWrapper() *simpleNewWrapper {
	p.SyncEpoch()
	return p.simpleNewWrapper
}

// HasSimpleNewWrapper reports whether p has a simpleNewWrapper shortcut without syncing epochs.
func (p *FuncProto) HasSimpleNewWrapper() bool {
	return p.simpleNewWrapper != nil
}

func (p *FuncProto) Leaf() *LeafInfo {
	p.SyncEpoch()
	return p.leaf
}

// LeafFast returns p's frameless leaf shortcut assuming its cross-realm epoch is already current.
func (p *FuncProto) LeafFast() *LeafInfo {
	if ValidateExec {
		p.checkCrossRealmEpoch()
	}
	return p.leaf
}

// DropLeaf makes every later call of p run in a frame.
func (p *FuncProto) DropLeaf() { p.leaf = nil }

func (p *FuncProto) LeafKind() LeafKind {
	if p.leaf == nil {
		return LeafNone
	}
	return p.leaf.kind
}

func (p *FuncProto) Globals() []GlobalCache {
	if ValidateExec {
		p.checkCrossRealmEpoch()
	}
	return p.globals
}

func (p *FuncProto) CrossRealmEpoch() uint64 { return p.crossRealmEpoch }

// FieldCachesActive returns the number of active classFieldCaches tracked by p.
func (p *FuncProto) FieldCachesActive() int { return p.fieldCaches.Active() }

// registerClassFieldCaches records fc weakly on p so inline-cache pruning and clearing cover its
// public-field PropCache entries without retaining or shading dead constructor closures.
func (p *FuncProto) registerClassFieldCaches(poller poll.Poller, fc *classFieldCaches) {
	if fc == nil {
		return
	}
	p.fieldCaches.Add(poller, fc)
}

// PruneInlineCaches evicts stale or foreign-realm inline-cache entries in p and records the
// current cross-realm prototype epoch.
func (p *FuncProto) PruneInlineCaches() {
	r := p.realm
	if r == nil || r.Space == nil {
		return
	}
	r.pruneRealmCaches()
	for i := range p.caches {
		PollerPollAtIndex(&r.Poller, int64(i))
		r.prunePropCache(&p.caches[i])
	}
	PollerFinishPollAt(&r.Poller, int64(len(p.caches)))
	for i := range p.globals {
		PollerPollAtIndex(&r.Poller, int64(i))
		g := &p.globals[i]
		if g.shape != nil && (g.holder == nil || g.holder.shape != g.shape || !r.canCacheShape(&r.Poller, g.shape) || !r.canCacheObject(&r.Poller, g.holder) || !g.hasLiveRef(r)) {
			r.clearGlobalCache(g)
		}
	}
	PollerFinishPollAt(&r.Poller, int64(len(p.globals)))
	if p.fieldCaches.Active() != 0 {
		p.fieldCaches.ForEach(&r.Poller, func(fc *classFieldCaches) {
			fc.clearCaches(&r.Poller, r)
		})
		p.fieldCaches.Clear()
	}
	if sc := p.simpleCtor; sc != nil && (sc.cachedEpoch != r.protoEpoch || !r.canCacheShape(&r.Poller, sc.cachedRoot) || !r.canCacheShape(&r.Poller, sc.cachedOut)) {
		sc.clearCache()
	}
	if fc := p.forwardCtor; fc != nil {
		fc.clearStale(r, r.protoEpoch)
	}
	if ValidateExec {
		p.checkShortcutCaches(p.returnedProperty, p.leaf, p.simpleNewWrapper)
	}
	p.crossRealmEpoch = r.Space.crossRealmProtoEpoch
}

// ClearInlineCaches releases speculative references held by p.
func (p *FuncProto) ClearInlineCaches(poller poll.Poller) {
	// Leaf and constructor shortcuts point into these slices.
	poll.Clear(poller, p.caches)
	poll.Clear(poller, p.globals)
	if p.fieldCaches.Active() != 0 {
		p.fieldCaches.ForEach(poller, func(fc *classFieldCaches) {
			fc.clearCaches(poller, p.realm)
		})
		p.fieldCaches.Clear()
	}
	if sc := p.simpleCtor; sc != nil {
		sc.cachedRoot, sc.cachedOut, sc.cachedEpoch = nil, nil, 0
	}
	if fc := p.forwardCtor; fc != nil {
		fc.clearAll()
	}
	if ValidateExec {
		p.checkShortcutCaches(p.returnedProperty, p.leaf, p.simpleNewWrapper)
	}
	if p.realm != nil && p.realm.Space != nil {
		p.crossRealmEpoch = p.realm.Space.crossRealmProtoEpoch
	}
}

// ClearShortcuts clears the frameless call shortcuts on p and its nested prototypes.
func (p *FuncProto) ClearShortcuts() {
	p.Prepare()
	p.leaf = nil
	p.returnedProperty = nil
	p.simpleCtor = nil
	p.forwardCtor = nil
	p.simpleNewWrapper = nil
	//ekuma:bounded-loop test-only helper called only from internal/runtime/engine/export_test.go
	for _, q := range p.protos {
		q.ClearShortcuts()
	}
}

type TemplateSite struct {
	//ekuma:retention-policy immutable compile-time cooked template strings; lifetime matches FuncProto
	cooked []Value
	//ekuma:retention-policy immutable compile-time raw template strings; lifetime matches FuncProto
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
		var poller poll.Poller
		if p.realm != nil {
			poller = p.realm
		}
		// A non-nil cache slice marks the prototype prepared. Either allocation can interrupt.
		caches := poll.MakeSlice[PropCache](poller, p.NumCaches)
		p.globals = poll.MakeSlice[GlobalCache](poller, p.NumGlobalCaches)
		p.caches = caches
		if p.realm != nil && p.realm.Space != nil {
			p.crossRealmEpoch = p.realm.Space.crossRealmProtoEpoch
		}
		p.inlineFrames = !p.heapRegs && !p.isClassConstructor
		p.inlineNew = !p.heapRegs
		p.plainReturn = len(p.code) < PollReturnCodeLen
		if sc := p.Shortcuts; sc != nil {
			if sc.Leaf != nil {
				if p.realm != nil {
					p.realm.Poller.ChargeAlloc(int(unsafe.Sizeof(LeafInfo{})))
				}
				d := sc.Leaf
				li := &LeafInfo{
					kind:   d.Kind,
					op:     d.Op,
					index:  d.Index,
					index2: d.Index2,
					value:  p.resolveConstSpec(d.Const),
					step:   d.Step,
				}
				if d.Cache >= 0 {
					li.cache = &p.caches[d.Cache]
				}
				if d.Cache2 >= 0 {
					li.cache2 = &p.caches[d.Cache2]
				}
				if d.Cache3 >= 0 {
					li.cache3 = &p.caches[d.Cache3]
				}
				if d.Cache4 >= 0 {
					li.cache4 = &p.caches[d.Cache4]
				}
				if d.Global >= 0 {
					li.global = &p.globals[d.Global]
				}
				if d.Global2 >= 0 {
					li.global2 = &p.globals[d.Global2]
				}
				p.leaf = li
			}
			if sc.ReturnedPropertySite >= 0 {
				p.returnedProperty = &p.caches[sc.ReturnedPropertySite]
			}
			if len(sc.SimpleCtor) > 0 {
				var poller poll.Poller
				if p.realm != nil {
					poller = &p.realm.Poller
				}
				fields := poll.MakeSlice[ctorField](poller, len(sc.SimpleCtor))
				//ekuma:bounded-loop copies SimpleCtor fields bounded by MaxInlineObjectValues (16)
				for i, spec := range sc.SimpleCtor {
					fields[i] = ctorField{
						key:   p.keys[spec.Key],
						kind:  ctorFieldKind(spec.Kind),
						param: spec.Param,
						val:   p.resolveConstSpec(spec.Default),
					}
				}
				if p.realm != nil {
					p.realm.Poller.ChargeAlloc(int(unsafe.Sizeof(simpleCtor{})))
				}
				p.simpleCtor = newSimpleCtor(fields)
			}
			if sc.ForwardCtor != nil {
				if p.realm != nil {
					p.realm.Poller.ChargeAlloc(int(unsafe.Sizeof(forwardCtor{})))
				}
				p.forwardCtor = &forwardCtor{
					owner:     p,
					methodKey: p.keys[sc.ForwardCtor.MethodKey],
					applyKey:  p.keys[sc.ForwardCtor.ApplyKey],
				}
			}
			if sc.SimpleNewWrapper != nil {
				if p.realm != nil {
					p.realm.Poller.ChargeAlloc(int(unsafe.Sizeof(simpleNewWrapper{})))
				}
				p.simpleNewWrapper = &simpleNewWrapper{
					global:         &p.globals[sc.SimpleNewWrapper.Global],
					site:           &p.caches[sc.SimpleNewWrapper.Site],
					params:         sc.SimpleNewWrapper.Params,
					identityParams: sc.SimpleNewWrapper.IdentityParams,
				}
			}
		}
	}
}

func (p *FuncProto) resolveConstSpec(spec bytecode.ConstSpec) Value {
	switch spec.Kind {
	case bytecode.ConstSpecNull:
		return Null
	case bytecode.ConstSpecTrue:
		return True
	case bytecode.ConstSpecFalse:
		return False
	case bytecode.ConstSpecInt:
		return Number(float64(spec.Value))
	case bytecode.ConstSpecPool:
		return p.consts[spec.Value]
	default:
		return Undefined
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
