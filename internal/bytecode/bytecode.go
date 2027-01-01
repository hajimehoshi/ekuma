// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package bytecode defines the register-based instruction set that internal/compiler emits and
// internal/runtime/engine executes, along with function, module, exception handler, and
// liveness metadata.
//
// Key invariants:
//   - Each [Instr] is a fixed 16-byte word carrying an [Opcode], fusion hints ([Instr.FuseNext],
//     [Instr.FuseCompound]), per-instruction [InstrFlags] (such as [FlagStrict]), and three int32
//     operands (A, B, C). Instructions needing additional operands are followed by an [OpExtra] word.
//   - [Opcode.Operands] describes register reads, writes, and operand kinds as data for analysis,
//     disassembly, and validation.
//   - [TrimClear] computes the minimal register prefix that must be cleared on frame entry to
//     prevent observing stale registers from reused call windows.
//   - Static bytecode verification ([Func.Validate]) is exercised under the ekumavalidate build tag.
package bytecode

import (
	"cmp"
	"encoding/binary"
	"math/big"
	"math/bits"
	"slices"
	"sort"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/srcpos"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

//go:generate go run gen.go

// Opcode is the operation of an instruction.
type Opcode uint16

// The comments of the opcodes give the meaning of the operands a, b and c, which
// [Opcode.Operands] describes as data, with these conventions:
//
//   - An operand is a register unless its comment says otherwise. An operand that may name no
//     register is -1 then.
//   - Consts[x] and Keys[x] are the elements of [Func.Consts] and [Func.Keys] at the index x.
//   - A site is an index into [Func.Keys] that also names an inline cache of its own.
//   - A global cache is an index of an inline cache of a global variable, which only its
//     instruction uses.
//   - A flag is 0 or 1.
//   - An instruction writes the value that it produces to a. A jump has its target in a, or in
//     c when it also produces a value. Some instructions also update registers that they read,
//     such as the variable of [OpPostInc] and the iterator of [OpIterNext].
//   - A property read takes the object and the key in b and c, and a property store takes the
//     object, the key and the value in a, b and c. A variable store takes the value in a.
//   - An instruction that behaves differently in strict code sets [FlagStrict] in [Instr.Flags].
//     [OpLoadThisSloppy] is a separate opcode for non-strict functions.
//   - An instruction whose operands do not fit in a, b and c is followed by an [OpExtra] with
//     the rest, written x.a and x.b.
//   - Some instructions work together with the next instruction. [OpResolveGlobal] and
//     [OpCopyPropToGlobal] may run a following [OpGetProp]. [OpGetPropChain] may run the
//     next named read and [OpGetMethod] may run the following [OpCall]. [OpGetPropAdd] may run
//     the following [OpAdd], [OpAddK], [OpInc] or [OpDec] and its following [OpSetProp].
//     [OpIterNextPair] may supply the value of the following [OpIterNext]. [OpRegExpArg] and
//     [OpSpreadArgs] prepare the call that follows them.
//
// The kinds of error that [OpThrowError] throws.
const (
	ThrowTypeError = iota
	ThrowReferenceError
)

// The values that [OpJumpNotSEqP], [OpJumpNotSNeP], [OpLoopSEqP] and [OpLoopSNeP] compare with.
const (
	PrimUndefined = iota
	PrimNull
	PrimFalse
	PrimTrue
)

// The flags of [OpDeclareGlobalVar] and [OpDeclareAnnexB].
const (
	// GlobalVarFunc declares a function.
	GlobalVarFunc = 1 << iota

	// GlobalVarDeletable declares a binding of eval code, which can be deleted.
	GlobalVarDeletable
)

// The kinds of top-level declaration that [OpCheckGlobalDecl] checks.
const (
	DeclVarName = iota // check a var or function name against global lexical declarations
	DeclVar
	DeclLexical
	DeclFunction
)

// The ways a generator is resumed, as [OpGenResumeMode] reports them.
const (
	ResumeNext = iota
	ResumeThrow
	ResumeReturn
)

// The prefixes that [OpSetFuncName] adds to a function name.
const (
	NamePrefixNone = iota
	NamePrefixGet  // "get "
	NamePrefixSet  // "set "
)

// The kinds of class element that [OpAddField] and [OpDecorateElement] add. [ElemStatic] may be
// combined with any of the others, and [ElemValue] with [ElemField].
const (
	ElemField = iota
	ElemMethod
	ElemGetter
	ElemSetter
	ElemStatic = 8
	// ElemValue makes c the initial value of the field instead of its initializer.
	ElemValue = 16
)

// Additional kinds of class element.
const (
	ElemAccessor = ElemSetter + 1 + iota
	ElemStaticBlock
)

// The hints of the resources that [OpUsing] adds.
const (
	DisposeSync = iota
	DisposeAsync
)

// The kinds of iterator that [OpGetIterator] gets.
const (
	IterSync     = iota // a sync iterator, or a plain array to be iterated by index
	IterAsync           // an async iterator
	IterSyncNext        // a sync iterator whose next method can be called directly
)

// InstrFlags are optional per-instruction hints set by the compiler.
type InstrFlags uint16

const (
	// FlagAccumulate allows an OpAdd with a == b or an OpMulAddAcc to grow a BigInt owned by a in place.
	FlagAccumulate InstrFlags = 1 << iota

	// FlagUnusedResult says that the return value of OpCall, OpCallUndef, or OpCallCall (with a == b)
	// is unused by the caller, allowing quiet method kernels to skip constructing a return value.
	FlagUnusedResult

	// FlagUnrollIncGetIndex allows an OpIncGetIndexAdd to run two immediately following
	// OpIncGetIndexAdd instructions on the same array and accumulator in one unrolled fast path.
	FlagUnrollIncGetIndex

	// FlagStrict selects strict-mode semantics on opcodes where [Opcode.SupportsStrict] is true.
	FlagStrict

	// FlagFuseNext allows the interpreter to consume the next instruction as part of this one.
	FlagFuseNext

	// FlagFuseCompound allows the interpreter to fuse a 3-instruction sequence starting here.
	FlagFuseCompound

	// FlagSameProp says that an OpGetPropAdd reads and its paired OpSetProp writes the same property key.
	FlagSameProp

	// FlagYieldDelegate marks an OpYield emitted for yield*, leaving every resume kind to the code
	// that follows and passing the yielded result through.
	FlagYieldDelegate

	// FlagClearExtra marks an OpArguments, OpInitialYield, OpYield, or OpAwait after which no
	// remaining instruction can read the frame's extra arguments, allowing a generator or async
	// frame to release its extra-argument slice.
	FlagClearExtra
)

// Instr is one instruction.
type Instr struct {
	Op Opcode

	// Flags holds optional per-instruction hints and fusion flags.
	Flags   InstrFlags
	A, B, C int32
}

// FuseNext reports whether FlagFuseNext is set on i.
func (i Instr) FuseNext() bool {
	return i.Flags&FlagFuseNext != 0
}

// FuseCompound reports whether FlagFuseCompound is set on i.
func (i Instr) FuseCompound() bool {
	return i.Flags&FlagFuseCompound != 0
}

// Accumulate reports whether FlagAccumulate is set on i.
func (i Instr) Accumulate() bool {
	return i.Flags&FlagAccumulate != 0
}

// UnusedResult reports whether FlagUnusedResult is set on i.
func (i Instr) UnusedResult() bool {
	return i.Flags&FlagUnusedResult != 0
}

// Strict reports whether FlagStrict is set on i.
func (i Instr) Strict() bool {
	return i.Flags&FlagStrict != 0
}

// Handler is a region of code whose exceptions are caught.
type Handler struct {
	Start, End int32
	Target     int32

	// Reg receives the thrown value.
	Reg int32

	// Finally is set for a handler that also intercepts a generator being closed.
	Finally bool

	// Scopes is the number of dynamic scopes that are open at the target.
	Scopes int32
}

// HandlerSpan records the innermost covering exception handler and finally handler
// starting at PC. Spans are sorted by strictly increasing PC.
type HandlerSpan struct {
	PC      int32
	Handler int32
	Finally int32
}

// handlerSpanThreshold is the minimum handler count at which BuildHandlerSpans builds
// a binary-searchable span table instead of relying on linear scan.
const handlerSpanThreshold = 16

// UpvalDesc says where a closure finds a variable of an enclosing function.
type UpvalDesc struct {
	Index int32

	// EnvDepth is nonzero for eval code upvalues fetched from the caller's captured evalEnv
	// chain (1 = innermost evalEnv, 2 = its parent, and so on). When EnvDepth is 1 and Index
	// is -1, the upvalue receives the caller's evalEnv object itself for nested direct eval.
	EnvDepth uint32

	// Local says whether [UpvalDesc.Index] is a register of the enclosing function or one of its
	// upvalues.
	Local bool

	// ByValue says that the register [UpvalDesc.Index] of the enclosing function holds the
	// final value of the variable whenever the closure is created, so that the closure can keep
	// a copy instead of sharing the variable. It is only set with [UpvalDesc.Local].
	ByValue bool
}

// EvalEnvDesc lists the registers of one lexical scope captured into a shared evalEnv.
type EvalEnvDesc struct {
	Regs []int32
}

// Pos says that the instructions from [Pos.PC] on belong to the source position at the byte offset
// [Pos.Offset] of the text of [Func.Lines].
type Pos struct {
	PC     int32
	Offset int32
}

// ConstKind is the type of a constant.
type ConstKind uint8

const (
	ConstUndefined ConstKind = iota
	ConstNull
	ConstFalse
	ConstTrue
	ConstNumber
	ConstString
	ConstBigInt
)

// Const is a constant of a function. A string is in [Const.Str], and the magnitude of a
// BigInt is in [Const.Bytes], which [BigIntConst] and [Const.BigInt] convert. The kinds before
// [ConstNumber] have no other fields.
type Const struct {
	Kind  ConstKind
	Num   float64
	Str   wtf8.String
	Bytes []byte
}

const wordBytes = bits.UintSize / 8

func putBigIntWordBE(dst []byte, w big.Word) {
	if wordBytes == 8 {
		binary.BigEndian.PutUint64(dst, uint64(w))
		return
	}
	binary.BigEndian.PutUint32(dst, uint32(w))
}

func bigIntWordBE(src []byte) big.Word {
	if wordBytes == 8 {
		//ekuma:bounded-narrow big.Word is 64 bits when wordBytes == 8
		return big.Word(binary.BigEndian.Uint64(src))
	}
	return big.Word(binary.BigEndian.Uint32(src))
}

// BigIntConst returns the constant of the BigInt x, which is not negative.
func BigIntConst(poller poll.Poller, x *big.Int) Const {
	words := x.Bits()
	if len(words) == 0 {
		return Const{
			Kind: ConstBigInt,
		}
	}
	top := words[len(words)-1]
	topBytes := (bits.Len(uint(top)) + 7) / 8
	n := (len(words)-1)*wordBytes + topBytes
	buf := poll.MakeSlice[byte](poller, n)
	for start, end := range poll.Ranges(poller, len(words)-1, poll.Interval) {
		for i := start; i < end; i++ {
			off := n - (i+1)*wordBytes
			putBigIntWordBE(buf[off:off+wordBytes], words[i])
		}
	}
	for j := topBytes - 1; j >= 0; j-- {
		buf[j] = byte(top)
		top >>= 8
	}
	return Const{
		Kind:  ConstBigInt,
		Bytes: buf,
	}
}

// BigInt returns the value of c, a constant of [BigIntConst]. The result is a new integer.
func (c Const) BigInt(poller poll.Poller) *big.Int {
	b := c.Bytes
	var pacer poll.Pacer
	for len(b) > 0 && b[0] == 0 {
		pacer.Step(poller)
		b = b[1:]
	}
	pacer.Flush(poller)
	if len(b) == 0 {
		return new(big.Int)
	}
	nWords := (len(b) + wordBytes - 1) / wordBytes
	words := poll.MakeSlice[big.Word](poller, nWords)
	fullWords := len(b) / wordBytes
	for start, end := range poll.Ranges(poller, fullWords, poll.Interval) {
		for i := start; i < end; i++ {
			off := len(b) - (i+1)*wordBytes
			words[i] = bigIntWordBE(b[off : off+wordBytes])
		}
	}
	if rem := len(b) % wordBytes; rem > 0 {
		var top big.Word
		//ekuma:bounded-loop rem < wordBytes (at most 7)
		for j := range rem {
			top = (top << 8) | big.Word(b[j])
		}
		words[fullWords] = top
	}
	//ekuma:bounded-stdlib leading zero bytes stripped above so top word is non-zero and nat.norm is O(1)
	return new(big.Int).SetBits(words)
}

// Template is the site of a tagged template. A cooked string is absent where [Template.HasCooked]
// is false.
type Template struct {
	Cooked    []wtf8.String
	HasCooked []bool
	Raw       []wtf8.String
}

// RegExp is a regular expression literal.
type RegExp struct {
	Pattern wtf8.String
	Flags   wtf8.String
}

// Func is the compiled code of a function.
type Func struct {
	Name wtf8.String
	File string

	// Source is the text of the function.
	Source wtf8.String

	// SourceBackingLen is the byte length of the backing source buffer when Source may slice a
	// larger parent source.
	SourceBackingLen int

	Code         []Instr
	Consts       []Const
	Handlers     []Handler
	HandlerSpans []HandlerSpan
	Upvals       []UpvalDesc
	Protos       []*Func

	// SuspendPCs holds the sorted instruction indices of suspension points with live-register
	// bitmasks stored in SuspendLive, each spanning SuspendStride uint64 words.
	SuspendPCs    []int32
	SuspendStride int
	SuspendLive   []uint64

	// Keys are the property names and variable names that instructions refer to.
	Keys []wtf8.String

	// NumCaches is the number of inline caches that the instructions refer to.
	NumCaches int

	// NumGlobalCaches is the number of inline caches of global variables that the
	// instructions refer to.
	NumGlobalCaches int

	Templates  []Template
	ObjectLits [][]int32

	RegExps []RegExp

	// EvalScopes describe the call sites of direct evals, which [OpCallEval] and its spread and tail-call forms refer to.
	EvalScopes []EvalScope

	// EvalEnvs describe the lexical scopes captured by [OpEvalEnv] for nested direct evals.
	EvalEnvs []EvalEnvDesc

	// Positions maps instructions to source positions, ordered by PC.
	Positions []Pos

	// Lines converts the offsets of [Func.Positions] into lines and columns. It may be nil when
	// there are no positions.
	Lines *srcpos.Table

	// Length is the value of the length property of the function.
	Length int

	// NumParams is the number of leading registers that receive arguments.
	NumParams int

	// ShadowedParams marks, by index, the parameters whose name a later parameter repeats.
	// It is nil when no name repeats.
	ShadowedParams []bool

	// ClearFrom is the first register from [Func.NumParams] on that a new frame must clear.
	ClearFrom int

	// NumClear is the number of leading registers that must not hold stale values when the function starts.
	NumClear int
	NumRegs  int

	// LazyArgsReg is the register of the lazy arguments binding, or -1 when the function has none.
	LazyArgsReg int32

	// Shortcuts holds static index-based shortcut descriptors, or nil when none apply.
	Shortcuts *FuncShortcuts

	Strict      bool
	IsArrow     bool
	IsEval      bool
	IsGenerator bool
	IsAsync     bool
	IsMethod    bool

	// IsScript says whether the code is the top level of a script.
	IsScript bool

	// IsConstructor says whether closures of the function can be called with new.
	IsConstructor        bool
	IsClassConstructor   bool
	IsDerived            bool
	IsDefaultConstructor bool

	// NeedsExtra is set when the function reads the arguments beyond its parameters.
	NeedsExtra bool

	// NeedsHome is set when the function needs its [[HomeObject]] internal slot.
	NeedsHome bool
}

// LegacyCallerArguments reports whether functions have own caller and arguments properties.
func (f *Func) LegacyCallerArguments() bool {
	return !f.Strict && !f.IsArrow && !f.IsMethod && !f.IsGenerator && !f.IsAsync && !f.IsClassConstructor
}

// EvalBindings is one lexical scope's bindings in a parent-linked chain for direct eval.
type EvalBindings struct {
	// Parent is the enclosing lexical scope's bindings, or nil at the outermost scope.
	Parent *EvalBindings

	// Vars are the bindings declared in this scope.
	Vars []EvalVar

	// Withs is the number of dynamic scopes open inside this node's function when this
	// lexical scope was entered.
	Withs int32

	// OuterWithDepth is the enclosing function's withDepth at the point this function
	// was compiled (used when CrossFunc is set).
	OuterWithDepth int32

	// IsVarEnv reports whether this node is its function's variable environment.
	IsVarEnv bool

	// IsEvalOuter reports whether this node carries the outer eval scope of an enclosing eval.
	IsEvalOuter bool

	// CrossFunc reports whether Parent belongs to an enclosing function for dynamic-scope depth.
	CrossFunc bool

	// OuterFunc reports whether Parent is outside the calling function's variable environment.
	OuterFunc bool

	// EnvLink reports whether this node corresponds to one runtime evalEnv object in the
	// captured environment chain.
	EnvLink bool
}

// EvalScope is what eval code sees at the call site of a direct eval.
type EvalScope struct {
	// Strict says whether the calling code is strict.
	Strict bool

	// The constructs that the calling context allows in eval code.
	NewTarget     bool
	SuperProperty bool
	SuperCall     bool
	InFieldInit   bool

	// Vars are the variables visible at the call, one for each name, sorted by name.
	// When Bindings is non-nil, Bindings holds the parent-linked lexical scope chain instead.
	Vars []EvalVar

	// Bindings is the innermost lexical scope's bindings linked to enclosing scopes.
	Bindings *EvalBindings

	// WithDepth is the number of dynamic scopes open inside the calling function at the call.
	WithDepth int32

	// Depth is the number of dynamic scopes open at the call.
	Depth int32

	// LazyArguments says whether the variable arguments, when it is a register of the calling
	// function, holds the TDZ marker until a direct eval that refers to it creates the mapped
	// arguments object of the calling function.
	LazyArguments bool

	// LazyArgsReg is the register of the lazy arguments binding when LazyArguments is set.
	LazyArgsReg int32

	// HasVarEnv reports whether the calling function has a local variable environment scope
	// for non-strict eval declarations.
	HasVarEnv bool

	// HasEvalEnv reports whether the calling function holds an upvalue referencing the
	// enclosing captured evalEnv chain at EvalEnvUpval.
	HasEvalEnv   bool
	EvalEnvUpval int32

	// VarDepth says which of the dynamic scopes, counted from the innermost one starting at 1,
	// is the scope of [OpEvalScope] that the var declarations of non-strict eval code go to.
	// It is 0 when they go to the global object.
	VarDepth int32

	// HasEvalScope reports whether a scope of [OpEvalScope] can be among the dynamic scopes
	// open at the call.
	HasEvalScope bool
}

// EvalVarKind is the kind of a variable that eval code sees.
type EvalVarKind uint8

const (
	EvalVarVar EvalVarKind = iota
	EvalVarLet
	EvalVarConst
	EvalVarClass
	EvalVarImport

	// EvalVarFuncName is the name of a named function expression inside that function.
	EvalVarFuncName

	// EvalVarPseudo is a value that the engine provides, such as this, or a private name.
	EvalVarPseudo
)

// EvalVar is a variable that eval code sees.
type EvalVar struct {
	Name string

	// Local and [EvalVar.Index] say where the variable is, as in [UpvalDesc].
	Index int32

	// VarLocal, [EvalVar.VarIndex], and [EvalVar.VarCheck] locate the binding in the
	// variable environment when InVarEnv is set. They differ from Local, Index, and Check
	// when a catch parameter shadows a binding of the variable environment.
	VarIndex int32

	// Depth is the number of dynamic scopes that a reference searches before the variable.
	Depth int32

	Kind EvalVarKind

	// InVarEnv says whether this binding belongs to the variable environment of non-strict eval.
	InVarEnv bool

	// BlocksVar says whether a lexical declaration between the call and its variable
	// environment forbids var declarations of this name, even if a catch parameter hides it.
	BlocksVar bool

	// Check says whether a read can find the variable uninitialized.
	Check bool

	EnvDepth    uint32
	VarEnvDepth uint32
	Local       bool
	VarLocal    bool
	VarCheck    bool
	Catch       bool
}

// BuildHandlerSpans builds a sorted PC-span index for f.Handlers when len(f.Handlers)
// exceeds handlerSpanThreshold.
func (f *Func) BuildHandlerSpans(poller poll.Poller) {
	n := len(f.Handlers)
	if n <= handlerSpanThreshold {
		f.HandlerSpans = nil
		return
	}
	order := poll.MakeSliceCap[int32](poller, 0, n)
	var pacer poll.Pacer
	for i, h := range f.Handlers {
		pacer.Step(poller)
		if h.Start < h.End {
			order = append(order, int32(i))
		}
	}
	if len(order) == 0 {
		pacer.Flush(poller)
		f.HandlerSpans = []HandlerSpan{{
			PC:      0,
			Handler: -1,
			Finally: -1,
		}}
		return
	}
	poll.SortFunc(poller, order, poll.Interval, func(a, b int32) int {
		ha, hb := f.Handlers[a], f.Handlers[b]
		if c := cmp.Compare(ha.Start, hb.Start); c != 0 {
			return c
		}
		if c := cmp.Compare(hb.End, ha.End); c != 0 {
			return c
		}
		return cmp.Compare(b, a)
	})
	type stackEntry struct {
		idx int32
		end int32
		fin int32
	}
	spans := poll.MakeSliceCap[HandlerSpan](poller, 0, len(order)*2)
	emit := func(pc, handler, fin int32) {
		if len(spans) > 0 && spans[len(spans)-1].PC == pc {
			spans[len(spans)-1].Handler = handler
			spans[len(spans)-1].Finally = fin
			if len(spans) >= 2 &&
				spans[len(spans)-2].Handler == handler &&
				spans[len(spans)-2].Finally == fin {
				spans = spans[:len(spans)-1]
			}
			return
		}
		if len(spans) > 0 &&
			spans[len(spans)-1].Handler == handler &&
			spans[len(spans)-1].Finally == fin {
			return
		}
		if len(spans) == 0 && handler < 0 && fin < 0 {
			return
		}
		spans = append(spans, HandlerSpan{
			PC:      pc,
			Handler: handler,
			Finally: fin,
		})
	}
	var stack []stackEntry
	for _, idx := range order {
		pacer.Step(poller)
		h := f.Handlers[idx]
		for len(stack) > 0 && stack[len(stack)-1].end <= h.Start {
			pacer.Step(poller)
			popPC := stack[len(stack)-1].end
			stack = stack[:len(stack)-1]
			handler, fin := int32(-1), int32(-1)
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				handler, fin = top.idx, top.fin
			}
			emit(popPC, handler, fin)
		}
		fin := int32(-1)
		if len(stack) > 0 {
			fin = stack[len(stack)-1].fin
		}
		if h.Finally {
			fin = idx
		}
		stack = append(stack, stackEntry{
			idx: idx,
			end: h.End,
			fin: fin,
		})
		emit(h.Start, idx, fin)
	}
	for len(stack) > 0 {
		pacer.Step(poller)
		popPC := stack[len(stack)-1].end
		stack = stack[:len(stack)-1]
		handler, fin := int32(-1), int32(-1)
		if len(stack) > 0 {
			top := stack[len(stack)-1]
			handler, fin = top.idx, top.fin
		}
		emit(popPC, handler, fin)
	}
	pacer.Flush(poller)
	if len(spans) == 0 {
		spans = []HandlerSpan{{
			PC:      0,
			Handler: -1,
			Finally: -1,
		}}
	}
	f.HandlerSpans = spans
}

// FindHandler returns the index in f.Handlers of the innermost handler covering pc,
// or -1 if none covers pc. When closing is true, only Finally handlers match.
func (f *Func) FindHandler(pc int32, closing bool) int {
	if len(f.HandlerSpans) > 0 {
		i := sort.Search(len(f.HandlerSpans), func(i int) bool {
			return f.HandlerSpans[i].PC > pc
		}) - 1
		if i < 0 {
			return -1
		}
		if closing {
			return int(f.HandlerSpans[i].Finally)
		}
		return int(f.HandlerSpans[i].Handler)
	}
	//ekuma:bounded-loop linear scan only runs when HandlerSpans is absent (len(Handlers) <= handlerSpanThreshold)
	for i, h := range f.Handlers {
		if pc >= h.Start && pc < h.End && (!closing || h.Finally) {
			return i
		}
	}
	return -1
}

// SuspendLiveMask returns the live-register bitmask for the suspension instruction at pc,
// or nil when no bitmask is recorded for pc.
func (f *Func) SuspendLiveMask(pc int) []uint64 {
	if len(f.SuspendPCs) == 0 || f.SuspendStride <= 0 {
		return nil
	}
	i, ok := slices.BinarySearch(f.SuspendPCs, int32(pc))
	if !ok {
		return nil
	}
	start := i * f.SuspendStride
	return f.SuspendLive[start : start+f.SuspendStride]
}

// Position returns the 1-based source line and column of the instruction at pc,
// or zeros when it has none, calling a non-nil poller periodically during long scans.
func (f *Func) Position(poller poll.Poller, pc int) (line, column int) {
	offset := f.SourceOffset(pc)
	if offset < 0 {
		return 0, 0
	}
	return f.Lines.Position(poller, offset)
}

// SourceOffset returns the byte offset in the source for the instruction at pc, or -1 if unknown.
func (f *Func) SourceOffset(pc int) int32 {
	i := sort.Search(len(f.Positions), func(i int) bool {
		return int(f.Positions[i].PC) > pc
	}) - 1
	if i < 0 {
		return -1
	}
	return f.Positions[i].Offset
}

// Module describes what a module imports and exports, and the bindings of its top level.
//
// The compiled code of a module is a function that reaches every binding of the top level as an
// upvalue: an [UpvalDesc] of the module function with Local set refers to [Module.Bindings] by
// index.
type Module struct {
	// Requests are the [[RequestedModules]], in source order without duplicates.
	Requests []ModuleRequest

	// Bindings are the bindings of the top level, including the imported ones.
	Bindings []ModuleBinding

	// Imports are the import entries, except those of namespace and source-phase imports.
	Imports []ImportEntry

	// LocalExports, [Module.IndirectExports] and [Module.StarExports] are the export entries.
	LocalExports    []LocalExport
	IndirectExports []IndirectExport
	StarExports     []int32

	// Funcs are the function declarations of the top level, which are instantiated before the
	// module is evaluated.
	Funcs []ModuleFunc

	// HasTLA says whether the top level contains await.
	HasTLA bool
}

// ModuleRequest is a ModuleRequest Record. [ModuleRequest.Attributes] are sorted by key.
type ModuleRequest struct {
	Specifier  wtf8.String
	Attributes []ImportAttribute
	Phase      Phase
}

// Phase is the phase of an import.
type Phase uint8

const (
	PhaseEvaluation Phase = iota
	PhaseDefer
	PhaseSource
)

// ImportAttribute is an ImportAttribute Record.
type ImportAttribute struct {
	Key   wtf8.String
	Value wtf8.String
}

// ModuleBindingKind is the kind of a binding of the top level of a module.
type ModuleBindingKind uint8

const (
	// ModuleVar is a var declaration, initialized to undefined before evaluation.
	ModuleVar ModuleBindingKind = iota

	// ModuleLexical is a let, const, class or using declaration, or the default export of an
	// expression, which is uninitialized until its declaration is evaluated.
	ModuleLexical

	// ModuleFunction is a function declaration.
	ModuleFunction

	// ModuleImport is a binding of the binding that another module exports.
	ModuleImport

	// ModuleNamespace is a namespace import, initialized to the namespace object of Request.
	ModuleNamespace

	// ModuleDeferredNamespace is a deferred namespace import, initialized to the deferred
	// namespace object of Request.
	ModuleDeferredNamespace

	// ModuleSource is a source phase import, initialized to the module source of Request.
	ModuleSource
)

// ModuleBinding is a binding of the top level of a module.
type ModuleBinding struct {
	Name string
	Kind ModuleBindingKind

	// Request indexes [Module.Requests] for [ModuleNamespace], [ModuleDeferredNamespace] and
	// [ModuleSource].
	Request int32
}

// ImportEntry is an ImportEntry Record of a named or default import, which binds Bindings[Binding].
type ImportEntry struct {
	Request    int32
	ImportName string
	Binding    int32
}

// LocalExport exports Bindings[Binding] as [LocalExport.Name].
type LocalExport struct {
	Name    string
	Binding int32
}

// IndirectExport exports as [IndirectExport.Name] the export [IndirectExport.ImportName] of
// Requests[Request], its namespace object when [IndirectExport.All] is set, its deferred
// namespace object when [IndirectExport.DeferAll] is set, or its module source when
// [IndirectExport.Source] is set.
type IndirectExport struct {
	Name       string
	ImportName string
	Request    int32
	All        bool
	DeferAll   bool
	Source     bool
}

// MaxInlineObjectValues is the maximum number of inline property values an object allocation can hold.
const MaxInlineObjectValues = 16

// ModuleFunc says that the closure of Protos[Proto] of the module function initializes Bindings[Binding].
type ModuleFunc struct {
	Proto   int32
	Binding int32
}
