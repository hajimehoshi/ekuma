// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package bytecode

import (
	"strconv"
)

// OperandKind is what an operand of an instruction holds.
type OperandKind uint8

const (
	// operandUnused is an operand that the instruction does not use, which is 0.
	operandUnused OperandKind = iota

	// operandReg is a register.
	operandReg

	// operandOptReg is a register, or -1 for none.
	operandOptReg

	// operandConst is an index into [Func.Consts].
	operandConst

	// operandConstRun is an index into [Func.Consts] at which a run of constants starts. It is
	// the operand b of an instruction whose operand c, an [operandInt], is the length of the run.
	operandConstRun

	// OperandKey is an index into [Func.Keys].
	OperandKey

	// OperandSite is an index into [Func.Keys] that also names an inline cache.
	OperandSite

	// OperandTarget is the index of the instruction that a jump goes to.
	OperandTarget

	// operandInt is an integer.
	operandInt

	// OperandCount is the number of registers that it adds to a [Regs] with Counted set.
	OperandCount

	// operandFlag is 0 or 1.
	operandFlag

	// operandUpval is an index into the upvalues of the running function.
	operandUpval

	// operandProto is an index into [Func.Protos].
	operandProto

	// operandRegExp is an index into [Func.RegExps].
	operandRegExp

	// operandTemplate is an index into [Func.Templates].
	operandTemplate

	// operandObjectLit is an index into [Func.ObjectLits].
	operandObjectLit

	// operandEvalScope is an index into [Func.EvalScopes].
	operandEvalScope

	// operandThrow is one of the Throw kinds, such as [ThrowTypeError].
	operandThrow

	// operandDecl is one of the Decl kinds, such as [DeclVar].
	operandDecl

	// operandIter is one of the Iter kinds, such as [IterSync].
	operandIter

	// operandElem is an Elem kind, such as [ElemField], combined as [ElemStatic] and [ElemValue] allow.
	operandElem

	// operandDispose is one of the Dispose hints, such as [DisposeSync].
	operandDispose

	// operandNamePrefix is one of the NamePrefix kinds, such as [NamePrefixNone].
	operandNamePrefix

	// operandPrim is one of the Prim values, such as [PrimUndefined].
	operandPrim

	// operandGlobalVar is a set of GlobalVar flags, such as [GlobalVarFunc].
	operandGlobalVar

	// operandGlobalCache is the index of an inline cache of a global variable, below
	// [Func.NumGlobalCaches].
	operandGlobalCache
)

// Field names an operand: a, b or c of an instruction, or x.a or x.b of the [OpExtra] after it.
type Field uint8

const (
	FieldA Field = iota
	FieldB
	FieldC
	FieldXA
	FieldXB
)

// Regs is a run of consecutive registers that an instruction uses. It starts Offset registers
// after the register in the operand At.
type Regs struct {
	At     Field
	Offset int8

	// Len is the number of registers, or [RegsToEnd]. With Counted, the value of the operand
	// of the kind [OperandCount] adds to it.
	Len     int8
	Counted bool
}

// RegsToEnd as [Regs.Len] makes the run go on through the last register of the function.
const RegsToEnd = -1

// operands describes the operands of an opcode and the registers that its instructions use.
type operands struct {
	// A, B and C are what the operands a, b and c hold.
	A, B, C OperandKind

	// Extra says whether an [OpExtra] follows the instruction. XA and XB are what its operands
	// x.a and x.b hold, and its operand c is unused.
	Extra  bool
	XA, XB OperandKind

	// Reads are the registers that the instruction may read, and Writes are the registers that
	// it may write. They leave out the registers that no operand names, such as the parameters
	// behind an arguments object and the variables that closures capture. Reads also leaves out
	// the strings before a that [OpToString] and [OpToAddString] check, and Writes the register a
	// of the [OpIterNext] that [OpIterNextPair] skips. Reads names the register b+2 of an
	// [OpSuperSpread] whose c is 1, which does not read it. They must not be modified.
	Reads, Writes []Regs
}

// Operands returns the description of the operands of op, which must be an opcode.
func (op Opcode) Operands() operands {
	return opcodes[op].operands
}

// TargetMask returns a bitmask of fields (1<<FieldA .. 1<<FieldXB) that hold [OperandTarget].
func (ops operands) TargetMask() uint8 {
	var m uint8
	if ops.A == OperandTarget {
		m |= 1 << FieldA
	}
	if ops.B == OperandTarget {
		m |= 1 << FieldB
	}
	if ops.C == OperandTarget {
		m |= 1 << FieldC
	}
	if ops.XA == OperandTarget {
		m |= 1 << FieldXA
	}
	if ops.XB == OperandTarget {
		m |= 1 << FieldXB
	}
	return m
}

// CountMask returns a bitmask of fields (1<<FieldA .. 1<<FieldXB) that hold [OperandCount].
func (ops operands) CountMask() uint8 {
	var m uint8
	if ops.A == OperandCount {
		m |= 1 << FieldA
	}
	if ops.B == OperandCount {
		m |= 1 << FieldB
	}
	if ops.C == OperandCount {
		m |= 1 << FieldC
	}
	if ops.XA == OperandCount {
		m |= 1 << FieldXA
	}
	if ops.XB == OperandCount {
		m |= 1 << FieldXB
	}
	return m
}

// KeyMask returns a bitmask of fields (1<<FieldA .. 1<<FieldXB) that hold [OperandKey].
func (ops operands) KeyMask() uint8 {
	var m uint8
	if ops.A == OperandKey {
		m |= 1 << FieldA
	}
	if ops.B == OperandKey {
		m |= 1 << FieldB
	}
	if ops.C == OperandKey {
		m |= 1 << FieldC
	}
	if ops.XA == OperandKey {
		m |= 1 << FieldXA
	}
	if ops.XB == OperandKey {
		m |= 1 << FieldXB
	}
	return m
}

// Flow says where an instruction can continue within its function, besides its jump targets
// and the handlers of the exceptions that it throws. The next instruction is the one after the
// instruction and its [OpExtra].
type Flow uint8

const (
	// flowNext continues with the next instruction. As a fusion or a fast path, it may also do
	// the work of one or more of the instructions that follow and continue after them.
	flowNext Flow = iota + 1

	// FlowEnd never continues with the next instruction, as a jump, a return or a throw.
	FlowEnd

	// FlowNextOrSkip continues with the next instruction, or does the work of the next
	// instruction itself and continues with the one after it. Unlike the skips of [flowNext],
	// this skip is one that the flow passes model, and only the opcodes whose skip they model
	// have this flow.
	FlowNextOrSkip
)

// Flow returns where an instruction of op can continue, or 0 when op is not an opcode.
func (op Opcode) Flow() Flow {
	if int(op) < len(opcodes) {
		return opcodes[op].flow
	}
	return 0
}

// String returns the name of op.
func (op Opcode) String() string {
	if int(op) < len(opcodes) {
		if n := opcodes[op].name; n != "" {
			return n
		}
	}
	return "Opcode(" + strconv.Itoa(int(op)) + ")"
}

// The runs of single registers that most instructions use.
var (
	regA   = []Regs{{At: FieldA, Len: 1}}
	regB   = []Regs{{At: FieldB, Len: 1}}
	regC   = []Regs{{At: FieldC, Len: 1}}
	regAB  = []Regs{{At: FieldA, Len: 1}, {At: FieldB, Len: 1}}
	regAC  = []Regs{{At: FieldA, Len: 1}, {At: FieldC, Len: 1}}
	regBC  = []Regs{{At: FieldB, Len: 1}, {At: FieldC, Len: 1}}
	regABC = []Regs{{At: FieldA, Len: 1}, {At: FieldB, Len: 1}, {At: FieldC, Len: 1}}

	// regPairA is a and a+1.
	regPairA = []Regs{{At: FieldA, Len: 2}}

	// superStoreReads holds the this value, the key and the value of a super property store, and
	// its super base in x.a.
	superStoreReads = []Regs{{At: FieldA, Len: 1}, {At: FieldB, Len: 1}, {At: FieldC, Len: 1}, {At: FieldXA, Len: 1}}
)

// The runs of the calls. The callee is in b and the this value in b+1, and the arguments follow
// them. The frame of a callee can take the place of the registers from the arguments on.
var (
	callReads  = []Regs{{At: FieldB, Len: 2, Counted: true}}
	callWrites = []Regs{{At: FieldA, Len: 1}, {At: FieldB, Offset: 2, Len: RegsToEnd}}

	// callUndefReads skips the this value, which the instruction sets.
	callUndefReads  = []Regs{{At: FieldB, Len: 1}, {At: FieldB, Offset: 2, Counted: true}}
	callUndefWrites = []Regs{{At: FieldA, Len: 1}, {At: FieldB, Offset: 1, Len: RegsToEnd}}

	// spreadReads holds the callee, the this value and the array of the arguments.
	spreadReads = []Regs{{At: FieldB, Len: 3}}

	// fwdReads holds the callee, the this value and the arguments object in c.
	fwdReads = []Regs{{At: FieldB, Len: 2}, {At: FieldC, Len: 1}}

	// applyFwdReads holds the callee, the function, the this value and the arguments object.
	applyFwdReads  = []Regs{{At: FieldB, Len: 2}, {At: FieldC, Len: 1}, {At: FieldXA, Len: 1}}
	applyFwdWrites = []Regs{{At: FieldA, Len: 1}, {At: FieldB, Offset: 2, Len: RegsToEnd}, {At: FieldXA, Len: 1}}
)

// The operands of the families of opcodes.
var (
	loadOperands = operands{
		A:      operandReg,
		Writes: regA,
	}
	unaryOperands = operands{
		A:      operandReg,
		B:      operandReg,
		Reads:  regB,
		Writes: regA,
	}
	binaryOperands = operands{
		A:      operandReg,
		B:      operandReg,
		C:      operandReg,
		Reads:  regBC,
		Writes: regA,
	}
	binaryKOperands = operands{
		A:      operandReg,
		B:      operandReg,
		C:      operandConst,
		Reads:  regB,
		Writes: regA,
	}
	binaryIntOperands = operands{
		A:      operandReg,
		B:      operandReg,
		C:      operandInt,
		Reads:  regB,
		Writes: regA,
	}
	getGlobalOperands = operands{
		A:      operandReg,
		B:      OperandKey,
		C:      operandGlobalCache,
		Writes: regA,
	}
	setGlobalOperands = operands{
		A:     operandReg,
		B:     OperandKey,
		C:     operandGlobalCache,
		Reads: regA,
	}
	getPropOperands = operands{
		A:      operandReg,
		B:      operandReg,
		C:      OperandSite,
		Reads:  regB,
		Writes: regA,
	}
	setPropOperands = operands{
		A:     operandReg,
		B:     OperandSite,
		C:     operandReg,
		Reads: regAC,
	}
	storeOperands = operands{
		A:     operandReg,
		B:     operandReg,
		C:     operandReg,
		Reads: regABC,
	}
	storeIntOperands = operands{
		A:     operandReg,
		B:     operandInt,
		C:     operandReg,
		Reads: regAC,
	}
	superStoreOperands = operands{
		A:     operandReg,
		B:     operandReg,
		C:     operandReg,
		Extra: true,
		XA:    operandReg,
		Reads: superStoreReads,
	}
	accessorOperands = operands{
		A:     operandReg,
		B:     operandReg,
		C:     operandReg,
		Extra: true,
		XA:    operandFlag,
		XB:    operandFlag,
		Reads: regABC,
	}
	jumpIfOperands = operands{
		A:     OperandTarget,
		B:     operandReg,
		Reads: regB,
	}
	jumpNullishOperands = operands{
		A:     OperandTarget,
		B:     operandReg,
		C:     operandFlag,
		Reads: regB,
	}
	jumpCmpOperands = operands{
		A:     OperandTarget,
		B:     operandReg,
		C:     operandReg,
		Reads: regBC,
	}
	jumpCmpKOperands = operands{
		A:     OperandTarget,
		B:     operandReg,
		C:     operandConst,
		Reads: regB,
	}
	jumpCmpPOperands = operands{
		A:     OperandTarget,
		B:     operandReg,
		C:     operandPrim,
		Reads: regB,
	}
	// valueOrJumpOperands is for the instructions that produce a value or jump.
	valueOrJumpOperands = operands{
		A:      operandReg,
		B:      operandReg,
		C:      OperandTarget,
		Reads:  regB,
		Writes: regA,
	}
	callOperands = operands{
		A:      operandReg,
		B:      operandReg,
		C:      OperandCount,
		Reads:  callReads,
		Writes: callWrites,
	}
	callUndefOperands = operands{
		A:      operandReg,
		B:      operandReg,
		C:      OperandCount,
		Reads:  callUndefReads,
		Writes: callUndefWrites,
	}
	applyFwdOperands = operands{
		A:      operandReg,
		B:      operandReg,
		C:      operandReg,
		Extra:  true,
		XA:     operandReg,
		Reads:  applyFwdReads,
		Writes: applyFwdWrites,
	}
	callFwdOperands = operands{
		A:      operandReg,
		B:      operandReg,
		C:      operandReg,
		Reads:  fwdReads,
		Writes: regAC,
	}
	callSpreadOperands = operands{
		A:      operandReg,
		B:      operandReg,
		Reads:  spreadReads,
		Writes: regA,
	}
	callEvalOperands = operands{
		A:      operandReg,
		B:      operandReg,
		C:      OperandCount,
		Extra:  true,
		XA:     operandEvalScope,
		Reads:  callReads,
		Writes: callWrites,
	}
	callEvalSpreadOperands = operands{
		A:      operandReg,
		B:      operandReg,
		Extra:  true,
		XA:     operandEvalScope,
		Reads:  spreadReads,
		Writes: regA,
	}
	getScopedOperands = operands{
		A:      operandReg,
		B:      operandReg,
		C:      OperandKey,
		Reads:  regB,
		Writes: regA,
	}
	setScopedOperands = operands{
		A:     operandReg,
		B:     operandReg,
		C:     OperandKey,
		Reads: regAB,
	}
	useOperands = operands{
		A:     operandReg,
		Reads: regA,
	}
	usePairOperands = operands{
		A:     operandReg,
		B:     operandReg,
		Reads: regAB,
	}
)

// opcodeMeta holds order-independent boolean metadata for an opcode.
type opcodeMeta uint8

const (
	// metaStrict says the opcode accepts [FlagStrict] for strict-mode semantics.
	metaStrict opcodeMeta = 1 << iota

	// metaLoopBack says the opcode is a loop-back branch that can fuse with a preceding counter update.
	metaLoopBack

	// metaNoBigIntEscape says the opcode may read a BigInt operand without letting it escape.
	metaNoBigIntEscape

	// metaUnconditionalDefA says the opcode always overwrites register a on normal completion.
	metaUnconditionalDefA

	// metaCoupledHead says the opcode is structurally coupled with the instruction that follows it.
	metaCoupledHead
)

// SupportsStrict reports whether op accepts [FlagStrict].
func (op Opcode) SupportsStrict() bool {
	return int(op) < len(opcodes) && opcodes[op].meta&metaStrict != 0
}

// IsLoopBack reports whether op is a loop-back branch that can fuse with a preceding counter update.
func (op Opcode) IsLoopBack() bool {
	return int(op) < len(opcodes) && opcodes[op].meta&metaLoopBack != 0
}

// ReadsBigIntWithoutEscape reports whether op reads BigInt operands without allowing them to escape.
func (op Opcode) ReadsBigIntWithoutEscape() bool {
	return int(op) < len(opcodes) && opcodes[op].meta&metaNoBigIntEscape != 0
}

// UnconditionalDefA reports whether op always overwrites register a on normal completion.
func (op Opcode) UnconditionalDefA() bool {
	return int(op) < len(opcodes) && opcodes[op].meta&metaUnconditionalDefA != 0
}

// IsCoupledHead reports whether op is structurally coupled with the instruction immediately following it.
func (op Opcode) IsCoupledHead() bool {
	return int(op) < len(opcodes) && opcodes[op].meta&metaCoupledHead != 0
}

// opcodes holds the name, the operands, the flow, and the metadata of every opcode.
var opcodes = [...]struct {
	name     string
	operands operands
	flow     Flow
	meta     opcodeMeta
}{
	OpLoadK: {
		name: "OpLoadK",
		operands: operands{
			A:      operandReg,
			B:      operandConst,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpLoadInt: {
		name: "OpLoadInt",
		operands: operands{
			A:      operandReg,
			B:      operandInt,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpLoadUndef: {
		name:     "OpLoadUndef",
		operands: loadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpLoadNull: {
		name:     "OpLoadNull",
		operands: loadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpLoadTrue: {
		name:     "OpLoadTrue",
		operands: loadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpLoadFalse: {
		name:     "OpLoadFalse",
		operands: loadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpLoadTDZ: {
		name:     "OpLoadTDZ",
		operands: loadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpMove: {
		name:     "OpMove",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},

	OpCheckTDZ: {
		name: "OpCheckTDZ",
		operands: operands{
			A:     operandReg,
			B:     OperandKey,
			Reads: regA,
		},
		flow: flowNext,
		meta: metaNoBigIntEscape,
	},
	OpRequireCoercible: {
		name:     "OpRequireCoercible",
		operands: useOperands,
		flow:     flowNext,
	},
	OpThrowConstAssign: {
		name: "OpThrowConstAssign",
		operands: operands{
			A: OperandKey,
		},
		flow: FlowEnd,
	},
	OpThrowError: {
		name: "OpThrowError",
		operands: operands{
			A: operandThrow,
			B: operandConst,
		},
		flow: FlowEnd,
	},

	OpGetGlobal: {
		name:     "OpGetGlobal",
		operands: getGlobalOperands,
		flow:     flowNext,
		meta:     metaStrict | metaUnconditionalDefA,
	},
	OpGetGlobalOrUndef: {
		name:     "OpGetGlobalOrUndef",
		operands: getGlobalOperands,
		flow:     flowNext,
		meta:     metaStrict | metaUnconditionalDefA,
	},
	OpSetGlobal: {
		name:     "OpSetGlobal",
		operands: setGlobalOperands,
		flow:     flowNext,
		meta:     metaStrict,
	},
	OpPutGlobal: {
		name:     "OpPutGlobal",
		operands: setGlobalOperands,
		flow:     flowNext,
		meta:     metaStrict,
	},
	OpCopyPropToGlobal: {
		name: "OpCopyPropToGlobal",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      OperandTarget,
			Reads:  regB,
			Writes: regPairA,
		},
		flow: flowNext,
		meta: metaCoupledHead,
	},
	OpResolveGlobal: {
		name:     "OpResolveGlobal",
		operands: getGlobalOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpDeleteName: {
		name: "OpDeleteName",
		operands: operands{
			A:      operandReg,
			B:      OperandKey,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpDeclareGlobalVar: {
		name: "OpDeclareGlobalVar",
		operands: operands{
			A:     OperandKey,
			B:     operandGlobalVar,
			C:     operandOptReg,
			Reads: regC,
		},
		flow: flowNext,
	},
	OpDeclareGlobalLex: {
		name: "OpDeclareGlobalLex",
		operands: operands{
			A: OperandKey,
			B: operandFlag,
		},
		flow: flowNext,
	},
	OpInitGlobalLex: {
		name: "OpInitGlobalLex",
		operands: operands{
			A:     operandReg,
			B:     OperandKey,
			Reads: regA,
		},
		flow: flowNext,
	},
	OpCheckGlobalDecl: {
		name: "OpCheckGlobalDecl",
		operands: operands{
			A: OperandKey,
			B: operandDecl,
		},
		flow: flowNext,
	},
	OpDeclareAnnexB: {
		name: "OpDeclareAnnexB",
		operands: operands{
			A:      operandReg,
			B:      OperandKey,
			C:      operandGlobalVar,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},

	OpGetUpval: {
		name: "OpGetUpval",
		operands: operands{
			A:      operandReg,
			B:      operandUpval,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpGetUpvalChecked: {
		name: "OpGetUpvalChecked",
		operands: operands{
			A:      operandReg,
			B:      operandUpval,
			C:      OperandKey,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpSetUpval: {
		name: "OpSetUpval",
		operands: operands{
			A:     operandReg,
			B:     operandUpval,
			Reads: regA,
		},
		flow: flowNext,
	},
	OpIncUpval: {
		name: "OpIncUpval",
		operands: operands{
			A: operandUpval,
			B: OperandKey,
		},
		flow: flowNext,
	},
	OpDecUpval: {
		name: "OpDecUpval",
		operands: operands{
			A: operandUpval,
			B: OperandKey,
		},
		flow: flowNext,
	},
	OpCloseUpvals: {
		name: "OpCloseUpvals",
		operands: operands{
			A:     operandReg,
			Reads: []Regs{{At: FieldA, Len: RegsToEnd}},
		},
		flow: flowNext,
	},
	OpClosure: {
		name: "OpClosure",
		operands: operands{
			A:      operandReg,
			B:      operandProto,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},

	OpLoadThis: {
		name:     "OpLoadThis",
		operands: loadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpLoadThisSloppy: {
		name:     "OpLoadThisSloppy",
		operands: loadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpLoadCallee: {
		name:     "OpLoadCallee",
		operands: loadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpLoadNewTarget: {
		name:     "OpLoadNewTarget",
		operands: loadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpLoadHome: {
		name:     "OpLoadHome",
		operands: loadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpArguments: {
		name: "OpArguments",
		operands: operands{
			A:      operandReg,
			B:      operandFlag,
			Writes: regA,
		},
		flow: flowNext,
	},
	OpRestArgs: {
		name: "OpRestArgs",
		operands: operands{
			A:      operandReg,
			B:      operandInt,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpGetArgsLength: {
		name: "OpGetArgsLength",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      OperandSite,
			Reads:  regB,
			Writes: regAB,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpGetArgsIndex: {
		name: "OpGetArgsIndex",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandReg,
			Reads:  regBC,
			Writes: regAB,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpGetArgsIndexInt: {
		name: "OpGetArgsIndexInt",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandInt,
			Reads:  regB,
			Writes: regAB,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},

	OpGetProp: {
		name:     "OpGetProp",
		operands: getPropOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpGetPropAdd: {
		name:     "OpGetPropAdd",
		operands: getPropOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA | metaCoupledHead,
	},
	OpGetPropChain: {
		name:     "OpGetPropChain",
		operands: getPropOperands,
		flow:     FlowNextOrSkip,
		meta:     metaUnconditionalDefA | metaCoupledHead,
	},
	OpGetMethod: {
		name: "OpGetMethod",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      OperandSite,
			Reads:  regB,
			Writes: regPairA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpGetLength: {
		name:     "OpGetLength",
		operands: getPropOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpGetIndex: {
		name:     "OpGetIndex",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpGetIndexInt: {
		name: "OpGetIndexInt",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandInt,
			Reads:  regB,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpSetProp: {
		name:     "OpSetProp",
		operands: setPropOperands,
		flow:     flowNext,
		meta:     metaStrict,
	},
	OpSetIndex: {
		name:     "OpSetIndex",
		operands: storeOperands,
		flow:     flowNext,
		meta:     metaStrict,
	},
	OpSetIndexInt: {
		name:     "OpSetIndexInt",
		operands: storeIntOperands,
		flow:     flowNext,
		meta:     metaStrict,
	},
	OpDeleteProp: {
		name:     "OpDeleteProp",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaStrict | metaUnconditionalDefA,
	},
	OpIn: {
		name:     "OpIn",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpInstanceof: {
		name: "OpInstanceof",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandReg,
			Extra:  true,
			XA:     OperandSite,
			Reads:  regBC,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpToPropertyKey: {
		name: "OpToPropertyKey",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandOptReg,
			Reads:  regBC,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},

	OpSuperBase: {
		name:     "OpSuperBase",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpGetSuper: {
		name: "OpGetSuper",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandReg,
			Extra:  true,
			XA:     operandReg,
			XB:     operandFlag,
			Reads:  []Regs{{At: FieldB, Len: 1}, {At: FieldC, Len: 1}, {At: FieldXA, Len: 1}},
			Writes: regAC,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpSetSuper: {
		name:     "OpSetSuper",
		operands: superStoreOperands,
		flow:     flowNext,
		meta:     metaStrict,
	},

	OpHasPrivate: {
		name:     "OpHasPrivate",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpGetPrivate: {
		name:     "OpGetPrivate",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpSetPrivate: {
		name:     "OpSetPrivate",
		operands: storeOperands,
		flow:     flowNext,
	},

	OpAdd: {
		name:     "OpAdd",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpSub: {
		name:     "OpSub",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpMul: {
		name:     "OpMul",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpMulAdd: {
		name:     "OpMulAdd",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaCoupledHead,
	},
	OpMulSub: {
		name:     "OpMulSub",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaCoupledHead,
	},
	OpDiv: {
		name:     "OpDiv",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpMod: {
		name:     "OpMod",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpExp: {
		name:     "OpExp",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpBitOr: {
		name:     "OpBitOr",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpBitAnd: {
		name:     "OpBitAnd",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpBitXor: {
		name:     "OpBitXor",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpShl: {
		name:     "OpShl",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpShr: {
		name:     "OpShr",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpUShr: {
		name:     "OpUShr",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},

	OpAddK: {
		name:     "OpAddK",
		operands: binaryKOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpSubK: {
		name:     "OpSubK",
		operands: binaryKOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpMulK: {
		name:     "OpMulK",
		operands: binaryKOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpDivK: {
		name:     "OpDivK",
		operands: binaryKOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpModK: {
		name:     "OpModK",
		operands: binaryKOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpBitOrK: {
		name:     "OpBitOrK",
		operands: binaryIntOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpBitAndK: {
		name:     "OpBitAndK",
		operands: binaryIntOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpShlK: {
		name:     "OpShlK",
		operands: binaryIntOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpShrK: {
		name:     "OpShrK",
		operands: binaryIntOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpUShrK: {
		name:     "OpUShrK",
		operands: binaryIntOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},

	OpNeg: {
		name:     "OpNeg",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpPlus: {
		name:     "OpPlus",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpNot: {
		name:     "OpNot",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpBitNot: {
		name:     "OpBitNot",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpTypeof: {
		name:     "OpTypeof",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpInc: {
		name:     "OpInc",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpDec: {
		name:     "OpDec",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpToNumeric: {
		name:     "OpToNumeric",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpPostInc: {
		name: "OpPostInc",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			Reads:  regB,
			Writes: regAB,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpPostDec: {
		name: "OpPostDec",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			Reads:  regB,
			Writes: regAB,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpIncGetIndex: {
		name:     "OpIncGetIndex",
		operands: unaryOperands,
		flow:     FlowNextOrSkip,
		meta:     metaUnconditionalDefA | metaCoupledHead,
	},
	OpPostIncGetIndex: {
		name: "OpPostIncGetIndex",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			Reads:  regB,
			Writes: regAB,
		},
		flow: FlowNextOrSkip,
		meta: metaUnconditionalDefA | metaCoupledHead,
	},
	OpToString: {
		name: "OpToString",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandInt,
			Reads:  regB,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpToAddString: {
		name: "OpToAddString",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandInt,
			Reads:  regB,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpConcat: {
		name: "OpConcat",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      OperandCount,
			Reads:  []Regs{{At: FieldB, Counted: true}},
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpCheckConcat: {
		name: "OpCheckConcat",
		operands: operands{
			B:     operandReg,
			C:     OperandCount,
			Reads: []Regs{{At: FieldB, Counted: true}},
		},
		flow: flowNext,
	},
	OpAppend: {
		name: "OpAppend",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			Reads:  regAB,
			Writes: regA,
		},
		flow: flowNext,
	},
	OpSeal: {
		name: "OpSeal",
		operands: operands{
			A:     operandReg,
			Reads: regA,
		},
		flow: flowNext,
	},
	OpAppendK: {
		name: "OpAppendK",
		operands: operands{
			A:      operandReg,
			B:      operandConst,
			Reads:  regA,
			Writes: regA,
		},
		flow: flowNext,
	},
	OpPrepend: {
		name: "OpPrepend",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			Reads:  regAB,
			Writes: regA,
		},
		flow: flowNext,
	},
	OpPrependK: {
		name: "OpPrependK",
		operands: operands{
			A:      operandReg,
			B:      operandConst,
			C:      operandFlag,
			Reads:  regA,
			Writes: regA,
		},
		flow: flowNext,
	},
	OpConcatK: {
		name:     "OpConcatK",
		operands: binaryKOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},

	OpLt: {
		name:     "OpLt",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpLe: {
		name:     "OpLe",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpGt: {
		name:     "OpGt",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpGe: {
		name:     "OpGe",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpEq: {
		name:     "OpEq",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpNe: {
		name:     "OpNe",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpStrictEq: {
		name:     "OpStrictEq",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},
	OpStrictNe: {
		name:     "OpStrictNe",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape | metaUnconditionalDefA,
	},

	OpJump: {
		name: "OpJump",
		operands: operands{
			A: OperandTarget,
		},
		flow: FlowEnd,
	},
	OpJumpIf: {
		name:     "OpJumpIf",
		operands: jumpIfOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpIfNot: {
		name:     "OpJumpIfNot",
		operands: jumpIfOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpIfNullish: {
		name:     "OpJumpIfNullish",
		operands: jumpNullishOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpIfNotNullish: {
		name:     "OpJumpIfNotNullish",
		operands: jumpNullishOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpIfUndef: {
		name:     "OpJumpIfUndef",
		operands: jumpIfOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpIfNotUndef: {
		name:     "OpJumpIfNotUndef",
		operands: jumpIfOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpIfInt: {
		name: "OpJumpIfInt",
		operands: operands{
			A:     OperandTarget,
			B:     operandReg,
			C:     operandInt,
			Reads: regB,
		},
		flow: flowNext,
		meta: metaNoBigIntEscape,
	},

	OpJumpNotLt: {
		name:     "OpJumpNotLt",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotLe: {
		name:     "OpJumpNotLe",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotGt: {
		name:     "OpJumpNotGt",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotGe: {
		name:     "OpJumpNotGe",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotEq: {
		name:     "OpJumpNotEq",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotNe: {
		name:     "OpJumpNotNe",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotSEq: {
		name:     "OpJumpNotSEq",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotSNe: {
		name:     "OpJumpNotSNe",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotLtK: {
		name:     "OpJumpNotLtK",
		operands: jumpCmpKOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotLeK: {
		name:     "OpJumpNotLeK",
		operands: jumpCmpKOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotGtK: {
		name:     "OpJumpNotGtK",
		operands: jumpCmpKOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotGeK: {
		name:     "OpJumpNotGeK",
		operands: jumpCmpKOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotSEqK: {
		name:     "OpJumpNotSEqK",
		operands: jumpCmpKOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotSNeK: {
		name:     "OpJumpNotSNeK",
		operands: jumpCmpKOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotSEqP: {
		name:     "OpJumpNotSEqP",
		operands: jumpCmpPOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpJumpNotSNeP: {
		name:     "OpJumpNotSNeP",
		operands: jumpCmpPOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},

	OpLoopIf: {
		name:     "OpLoopIf",
		operands: jumpIfOperands,
		flow:     flowNext,
		meta:     metaLoopBack | metaNoBigIntEscape,
	},
	OpLoopLt: {
		name:     "OpLoopLt",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaLoopBack | metaNoBigIntEscape,
	},
	OpLoopLe: {
		name:     "OpLoopLe",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaLoopBack | metaNoBigIntEscape,
	},
	OpLoopGt: {
		name:     "OpLoopGt",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaLoopBack | metaNoBigIntEscape,
	},
	OpLoopGe: {
		name:     "OpLoopGe",
		operands: jumpCmpOperands,
		flow:     flowNext,
		meta:     metaLoopBack | metaNoBigIntEscape,
	},
	OpLoopLtK: {
		name:     "OpLoopLtK",
		operands: jumpCmpKOperands,
		flow:     flowNext,
		meta:     metaLoopBack | metaNoBigIntEscape,
	},
	OpLoopLeK: {
		name:     "OpLoopLeK",
		operands: jumpCmpKOperands,
		flow:     flowNext,
		meta:     metaLoopBack | metaNoBigIntEscape,
	},
	OpLoopGtK: {
		name:     "OpLoopGtK",
		operands: jumpCmpKOperands,
		flow:     flowNext,
		meta:     metaLoopBack | metaNoBigIntEscape,
	},
	OpLoopGeK: {
		name:     "OpLoopGeK",
		operands: jumpCmpKOperands,
		flow:     flowNext,
		meta:     metaLoopBack | metaNoBigIntEscape,
	},
	OpLoopSEqP: {
		name:     "OpLoopSEqP",
		operands: jumpCmpPOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpLoopSNeP: {
		name:     "OpLoopSNeP",
		operands: jumpCmpPOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpLoopNullish: {
		name:     "OpLoopNullish",
		operands: jumpNullishOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},
	OpLoopNotNullish: {
		name:     "OpLoopNotNullish",
		operands: jumpNullishOperands,
		flow:     flowNext,
		meta:     metaNoBigIntEscape,
	},

	OpCall: {
		name:     "OpCall",
		operands: callOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpCallUndef: {
		name:     "OpCallUndef",
		operands: callUndefOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpCallCall: {
		name:     "OpCallCall",
		operands: callOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpApplyFwd: {
		name:     "OpApplyFwd",
		operands: applyFwdOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpCallFwd: {
		name:     "OpCallFwd",
		operands: callFwdOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpCallSpread: {
		name:     "OpCallSpread",
		operands: callSpreadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpCallEval: {
		name:     "OpCallEval",
		operands: callEvalOperands,
		flow:     flowNext,
	},
	OpCallEvalSpread: {
		name:     "OpCallEvalSpread",
		operands: callEvalSpreadOperands,
		flow:     flowNext,
	},
	OpSpreadArgs: {
		name:     "OpSpreadArgs",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},

	OpTailCall: {
		name:     "OpTailCall",
		operands: callOperands,
		flow:     flowNext,
	},
	OpTailCallUndef: {
		name:     "OpTailCallUndef",
		operands: callUndefOperands,
		flow:     flowNext,
	},
	OpTailCallSpread: {
		name:     "OpTailCallSpread",
		operands: callSpreadOperands,
		flow:     flowNext,
	},
	OpTailCallEval: {
		name:     "OpTailCallEval",
		operands: callEvalOperands,
		flow:     flowNext,
	},
	OpTailCallEvalSpread: {
		name:     "OpTailCallEvalSpread",
		operands: callEvalSpreadOperands,
		flow:     flowNext,
	},
	OpTailApplyFwd: {
		name:     "OpTailApplyFwd",
		operands: applyFwdOperands,
		flow:     flowNext,
	},
	OpTailCallFwd: {
		name:     "OpTailCallFwd",
		operands: callFwdOperands,
		flow:     flowNext,
	},

	OpNew: {
		name: "OpNew",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      OperandCount,
			Extra:  true,
			XA:     OperandSite,
			Reads:  callUndefReads,
			Writes: callWrites,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpNewSpread: {
		name:     "OpNewSpread",
		operands: callSpreadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpSuperCall: {
		name:     "OpSuperCall",
		operands: callOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpSuperSpread: {
		name: "OpSuperSpread",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandFlag,
			Reads:  spreadReads,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpCheckThisUninit: {
		name:     "OpCheckThisUninit",
		operands: useOperands,
		flow:     flowNext,
	},

	OpReturn: {
		name:     "OpReturn",
		operands: useOperands,
		flow:     FlowEnd,
	},
	OpReturnUndef: {
		name: "OpReturnUndef",
		flow: FlowEnd,
	},
	OpReturnDerived: {
		name:     "OpReturnDerived",
		operands: usePairOperands,
		flow:     FlowEnd,
	},
	OpThrow: {
		name:     "OpThrow",
		operands: useOperands,
		flow:     FlowEnd,
	},
	OpRethrow: {
		name: "OpRethrow",
		operands: operands{
			A:     operandReg,
			B:     operandOptReg,
			Reads: regAB,
		},
		flow: FlowEnd,
	},

	OpInitialYield: {
		name: "OpInitialYield",
		flow: flowNext,
	},
	OpYield: {
		name: "OpYield",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandFlag,
			Reads:  regB,
			Writes: regA,
		},
		flow: flowNext,
	},
	OpAwait: {
		name:     "OpAwait",
		operands: unaryOperands,
		flow:     flowNext,
	},
	OpYieldDelegateResult: {
		name:     "OpYieldDelegateResult",
		operands: valueOrJumpOperands,
		flow:     flowNext,
	},
	OpGenResumeMode: {
		name:     "OpGenResumeMode",
		operands: loadOperands,
		flow:     flowNext,
	},

	OpGenFinally: {
		name: "OpGenFinally",
		operands: operands{
			A:      operandReg,
			B:      operandInt,
			Reads:  []Regs{{At: FieldA, Offset: 1, Len: 1}},
			Writes: regPairA,
		},
		flow: flowNext,
	},

	OpNewObject: {
		name: "OpNewObject",
		operands: operands{
			A:      operandReg,
			B:      operandFlag,
			C:      operandInt,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpNewObjectLit: {
		name: "OpNewObjectLit",
		operands: operands{
			A:      operandReg,
			B:      operandObjectLit,
			C:      operandReg,
			XA:     OperandCount,
			Extra:  true,
			Reads:  []Regs{{At: FieldC, Counted: true}},
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpNewArray: {
		name: "OpNewArray",
		operands: operands{
			A:      operandReg,
			C:      operandInt,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpNewArrayK: {
		name: "OpNewArrayK",
		operands: operands{
			A:      operandReg,
			B:      operandConstRun,
			C:      operandInt,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpArrayPush: {
		name:     "OpArrayPush",
		operands: usePairOperands,
		flow:     flowNext,
	},
	OpArrayHole: {
		name:     "OpArrayHole",
		operands: useOperands,
		flow:     flowNext,
	},
	OpArraySpread: {
		name: "OpArraySpread",
		operands: operands{
			A:     operandReg,
			B:     operandReg,
			C:     operandFlag,
			Reads: regAB,
		},
		flow: flowNext,
	},
	OpCopyProps: {
		name:     "OpCopyProps",
		operands: usePairOperands,
		flow:     flowNext,
	},
	OpCopyPropsExcept: {
		name: "OpCopyPropsExcept",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandReg,
			Extra:  true,
			XA:     OperandCount,
			Reads:  []Regs{{At: FieldB, Len: 1}, {At: FieldC, Counted: true}},
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpSetProto: {
		name:     "OpSetProto",
		operands: usePairOperands,
		flow:     flowNext,
	},
	OpTemplate: {
		name: "OpTemplate",
		operands: operands{
			A:      operandReg,
			B:      operandTemplate,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpRegExp: {
		name: "OpRegExp",
		operands: operands{
			A:      operandReg,
			B:      operandRegExp,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpRegExpArg: {
		name: "OpRegExpArg",
		operands: operands{
			A:      operandReg,
			B:      operandRegExp,
			C:      operandReg,
			Reads:  regAC,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpRegExpMethod: {
		name: "OpRegExpMethod",
		operands: operands{
			A:      operandReg,
			B:      operandRegExp,
			C:      OperandSite,
			Writes: regPairA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},

	OpDefineField: {
		name:     "OpDefineField",
		operands: storeOperands,
		flow:     flowNext,
	},
	OpDefineFieldK: {
		name:     "OpDefineFieldK",
		operands: setPropOperands,
		flow:     flowNext,
	},
	OpDefineMethod: {
		name:     "OpDefineMethod",
		operands: storeOperands,
		flow:     flowNext,
	},
	OpDefineAccessor: {
		name:     "OpDefineAccessor",
		operands: accessorOperands,
		flow:     flowNext,
	},
	OpSetFuncName: {
		name: "OpSetFuncName",
		operands: operands{
			A:     operandReg,
			B:     operandReg,
			C:     operandNamePrefix,
			Reads: regAB,
		},
		flow: flowNext,
	},
	OpSetHome: {
		name:     "OpSetHome",
		operands: usePairOperands,
		flow:     flowNext,
	},
	OpClass: {
		name: "OpClass",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandOptReg,
			Reads:  regBC,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpPrivateName: {
		name: "OpPrivateName",
		operands: operands{
			A:      operandReg,
			B:      OperandKey,
			C:      operandFlag,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpInitFields: {
		name:     "OpInitFields",
		operands: usePairOperands,
		flow:     flowNext,
	},
	OpAddField: {
		name: "OpAddField",
		operands: operands{
			A:     operandReg,
			B:     operandReg,
			C:     operandOptReg,
			Extra: true,
			XA:    operandElem,
			XB:    operandOptReg,
			Reads: []Regs{{At: FieldA, Len: 1}, {At: FieldB, Len: 1}, {At: FieldC, Len: 1}, {At: FieldXB, Len: 1}},
		},
		flow: flowNext,
	},
	OpAutoAccessor: {
		name: "OpAutoAccessor",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			Reads:  regB,
			Writes: []Regs{{At: FieldA, Len: 3}},
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},

	OpDecorateBegin: {
		name:     "OpDecorateBegin",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpDecorateAdd: {
		name:     "OpDecorateAdd",
		operands: storeOperands,
		flow:     flowNext,
	},
	OpDecorateClass: {
		name:     "OpDecorateClass",
		operands: useOperands,
		flow:     flowNext,
	},
	OpDecorateElement: {
		name: "OpDecorateElement",
		operands: operands{
			A:     operandReg,
			B:     operandOptReg,
			C:     operandOptReg,
			Extra: true,
			XA:    operandElem,
			Reads: regABC,
		},
		flow: flowNext,
	},
	OpDecorateApply: {
		name:     "OpDecorateApply",
		operands: binaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpDecorateFinish: {
		name:     "OpDecorateFinish",
		operands: usePairOperands,
		flow:     flowNext,
	},

	OpForIn: {
		name:     "OpForIn",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpForInNext: {
		name:     "OpForInNext",
		operands: valueOrJumpOperands,
		flow:     flowNext,
	},
	OpGetIterator: {
		name: "OpGetIterator",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandIter,
			Reads:  regB,
			Writes: regPairA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpIterNext: {
		name: "OpIterNext",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      OperandTarget,
			Reads:  []Regs{{At: FieldB, Len: 2}},
			Writes: []Regs{{At: FieldA, Len: 1}, {At: FieldB, Len: 2}},
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpIterElision: {
		name: "OpIterElision",
		operands: operands{
			A:      operandReg,
			Reads:  regPairA,
			Writes: regPairA,
		},
		flow: flowNext,
	},
	OpIterRest: {
		name: "OpIterRest",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			Reads:  []Regs{{At: FieldB, Len: 2}},
			Writes: []Regs{{At: FieldA, Len: 1}, {At: FieldB, Len: 2}},
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpIterNextPair: {
		name: "OpIterNextPair",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      OperandTarget,
			Extra:  true,
			XA:     operandReg,
			Reads:  []Regs{{At: FieldB, Len: 2}},
			Writes: []Regs{{At: FieldA, Len: 1}, {At: FieldB, Len: 2}, {At: FieldXA, Len: 1}},
		},
		flow: flowNext,
		meta: metaCoupledHead,
	},
	OpIterClose: {
		name: "OpIterClose",
		operands: operands{
			A:      operandReg,
			B:      operandOptReg,
			Reads:  []Regs{{At: FieldA, Len: 2}, {At: FieldB, Len: 1}},
			Writes: regPairA,
		},
		flow: flowNext,
	},
	OpIterCall: {
		name: "OpIterCall",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      OperandKey,
			Reads:  regAB,
			Writes: regPairA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpIterReturn: {
		name: "OpIterReturn",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			Reads:  regB,
			Writes: []Regs{{At: FieldA, Len: 2}, {At: FieldB, Len: 1}},
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpIterCheckResult: {
		name:     "OpIterCheckResult",
		operands: useOperands,
		flow:     flowNext,
	},
	OpIterResultValue: {
		name:     "OpIterResultValue",
		operands: valueOrJumpOperands,
		flow:     flowNext,
	},

	OpUsing: {
		name: "OpUsing",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandDispose,
			Reads:  regAB,
			Writes: regA,
		},
		flow: flowNext,
	},
	OpDisposeBegin: {
		name:     "OpDisposeBegin",
		operands: storeOperands,
		flow:     flowNext,
	},
	OpDisposeStep: {
		name:     "OpDisposeStep",
		operands: valueOrJumpOperands,
		flow:     flowNext,
	},
	OpDisposeError: {
		name:     "OpDisposeError",
		operands: usePairOperands,
		flow:     flowNext,
	},
	OpDisposeEnd: {
		name: "OpDisposeEnd",
		operands: operands{
			A:      operandReg,
			Reads:  regA,
			Writes: regA,
		},
		flow: flowNext,
	},

	OpWith: {
		name:     "OpWith",
		operands: useOperands,
		flow:     flowNext,
	},
	OpPopScope: {
		name: "OpPopScope",
		flow: flowNext,
	},
	OpResolveName: {
		name: "OpResolveName",
		operands: operands{
			A:      operandReg,
			B:      OperandKey,
			C:      operandInt,
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpGetScoped: {
		name:     "OpGetScoped",
		operands: getScopedOperands,
		flow:     flowNext,
		meta:     metaStrict | metaUnconditionalDefA,
	},
	OpSetScoped: {
		name:     "OpSetScoped",
		operands: setScopedOperands,
		flow:     flowNext,
		meta:     metaStrict,
	},
	OpDeleteScoped: {
		name:     "OpDeleteScoped",
		operands: getScopedOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpCaptureScopes: {
		name:     "OpCaptureScopes",
		operands: useOperands,
		flow:     flowNext,
	},
	OpEvalScope: {
		name: "OpEvalScope",
		flow: flowNext,
	},
	OpScopeThis: {
		name:     "OpScopeThis",
		operands: unaryOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},
	OpDeclareEvalVar: {
		name: "OpDeclareEvalVar",
		operands: operands{
			A:     OperandKey,
			B:     operandInt,
			C:     operandOptReg,
			Reads: regC,
		},
		flow: flowNext,
	},

	OpImport: {
		name: "OpImport",
		operands: operands{
			A:      operandReg,
			B:      operandReg,
			C:      operandReg,
			Reads:  []Regs{{At: FieldB, Len: 1}, {At: FieldC, Len: 2}},
			Writes: regA,
		},
		flow: flowNext,
		meta: metaUnconditionalDefA,
	},
	OpImportMeta: {
		name:     "OpImportMeta",
		operands: loadOperands,
		flow:     flowNext,
		meta:     metaUnconditionalDefA,
	},

	OpExtra: {
		name: "OpExtra",
		flow: flowNext,
	},
}
