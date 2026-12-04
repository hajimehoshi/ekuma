// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package bytecode

// IsTailCall reports whether an instruction of op can replace the running frame with the frame
// of a callee.
func (op Opcode) IsTailCall() bool {
	switch op {
	case OpTailCall, OpTailCallUndef, OpTailCallSpread, OpTailCallEval, OpTailCallEvalSpread,
		OpTailApplyFwd, OpTailCallFwd:
		return true
	}
	return false
}

// Covers reports whether h catches the exceptions of the instruction at pc.
func (h Handler) Covers(pc int) bool {
	return int(h.Start) <= pc && pc < int(h.End)
}

// NextPC returns the index of the instruction after the one at pc of code, which must be valid.
func NextPC(code []Instr, pc int) int {
	if opcodes[code[pc].Op].operands.Extra {
		return pc + 2
	}
	return pc + 1
}

// CanContinueAt reports whether the instruction at pc of code, which must be valid, can continue
// at to by itself, without throwing.
func CanContinueAt(code []Instr, pc, to int) bool {
	in, x, ops := instrAt(code, pc)
	switch opcodes[in.Op].flow {
	case FlowNext, FlowNextOrSkip:
		if to == NextPC(code, pc) {
			return true
		}
	}
	for field := FieldA; field <= FieldXB; field++ {
		if ops.kind(field) == OperandTarget && int(operand(in, x, field)) == to {
			return true
		}
	}
	return false
}

// MayRead reports whether the instruction at pc of code, which must be valid, may read the
// register r as [Operands.Reads] describes.
func MayRead(code []Instr, pc, r int) bool {
	in, x, ops := instrAt(code, pc)
	return ops.covers(in, x, ops.Reads, r)
}

// MayWrite reports whether the instruction at pc of code, which must be valid, may write the
// register r as [Operands.Writes] describes.
func MayWrite(code []Instr, pc, r int) bool {
	in, x, ops := instrAt(code, pc)
	return ops.covers(in, x, ops.Writes, r)
}

// covers reports whether one of the runs of registers rs of the instruction in, followed by x,
// holds the register r.
func (ops *Operands) covers(in, x Instr, rs []Regs, r int) bool {
	for _, w := range rs {
		start := operand(in, x, w.At)
		if start < 0 {
			continue
		}
		first := int(start) + w.Offset
		if r < first {
			continue
		}
		if w.Len == RegsToEnd {
			return true
		}
		n := w.Len
		if w.Counted {
			n += ops.count(in, x)
		}
		if r < first+n {
			return true
		}
	}
	return false
}

// instrAt returns the instruction at pc of code, its OpExtra if it takes one, and the
// description of its operands.
func instrAt(code []Instr, pc int) (in, x Instr, ops *Operands) {
	in = code[pc]
	ops = &opcodes[in.Op].operands
	if ops.Extra {
		x = code[pc+1]
	}
	return in, x, ops
}

// count returns the count operand of the instruction in, followed by x when it takes an OpExtra,
// or 0 when it has none.
func (ops *Operands) count(in, x Instr) int {
	for field := FieldA; field <= FieldXB; field++ {
		if ops.kind(field) == OperandCount {
			return int(operand(in, x, field))
		}
	}
	return 0
}

// MarkFusions records which consecutive instructions can run together.
func (f *Func) MarkFusions() {
	for pc := range f.Code {
		first := &f.Code[pc]
		first.Flags &^= FlagUnrollIncGetIndex
		first.FuseNext = pc+1 < len(f.Code) && fusionPair(*first, f.Code[pc+1], pc)
		first.FuseCompound = pc+2 < len(f.Code) && fusionTriple(*first, f.Code[pc+1], f.Code[pc+2])
	}
	for pc := 0; pc+8 < len(f.Code); pc++ {
		if f.Code[pc].FuseCompound && canUnrollIncGetIndex(f.Code[pc:pc+9]) {
			f.Code[pc].Flags |= FlagUnrollIncGetIndex
		}
	}
}

// canUnrollIncGetIndex reports whether the nine instructions of seq form three consecutive
// OpIncGetIndex + OpGetIndex + OpAdd triples reading from the same array register with no
// register aliasing that would invalidate reusing the first array lookup across all three.
func canUnrollIncGetIndex(seq []Instr) bool {
	i, n, n2 := seq[0], seq[1], seq[2]
	m1, mn1, ma1 := seq[3], seq[4], seq[5]
	m2, mn2, ma2 := seq[6], seq[7], seq[8]
	if i.Op != OpIncGetIndex || !fusionTriple(i, n, n2) ||
		m1.Op != OpIncGetIndex || m1.A != m1.B || !fusionTriple(m1, mn1, ma1) ||
		m2.Op != OpIncGetIndex || m2.A != m2.B || !fusionTriple(m2, mn2, ma2) ||
		m1.B == m2.B {
		return false
	}
	accReg := n2.A
	return mn1.B == n.B && mn2.B == n.B &&
		n.A != n.B && accReg != n.B && mn1.A != n.B &&
		m1.B != n.B && m2.B != n.B &&
		ma1.A == accReg && ma1.B == accReg && ma1.C == mn1.A &&
		ma2.B == accReg && ma2.C == mn2.A &&
		m1.B != accReg && m2.B != accReg &&
		mn1.A != accReg && mn2.A != accReg &&
		mn1.A != m1.B && mn1.A != m2.B &&
		mn2.A != m1.B && mn2.A != m2.B &&
		ma2.A != m1.B && ma2.A != m2.B
}

func fusionPair(first, second Instr, pc int) bool {
	switch first.Op {
	case OpGetGlobal, OpGetGlobalStrict, OpGetGlobalOrUndef, OpGetGlobalOrUndefStrict,
		OpGetProp, OpGetLength, OpGetArgsLength, OpGetIndexInt, OpGetArgsIndex, OpGetArgsIndexInt,
		OpMulAdd, OpMulK, OpShlK, OpShrK, OpIterNext, OpCallUndef:
		return second.Op == OpAdd &&
			(second.A == second.B && second.C == first.A || second.A == second.C && second.B == first.A)
	case OpMul:
		return (second.Op == OpAdd && (second.A == second.B && second.C == first.A || second.A == second.C && second.B == first.A)) ||
			((second.Op == OpSetIndex || second.Op == OpSetIndexStrict) && second.C == first.A)
	case OpGetIndex:
		return (second.Op == OpAdd && (second.A == second.B && second.C == first.A || second.A == second.C && second.B == first.A)) ||
			((second.Op == OpBitAndK || second.Op == OpShrK) && second.B == first.A)
	case OpBitAndK:
		return (second.Op == OpShlK && second.B == first.A) ||
			((second.Op == OpSetIndex || second.Op == OpSetIndexStrict) && second.C == first.A && second.A != first.A && second.B != first.A) ||
			(second.Op == OpAdd && (second.A == second.B && second.C == first.A || second.A == second.C && second.B == first.A))
	case OpInc, OpDec, OpPostInc, OpPostDec, OpIncUpval, OpDecUpval, OpAddK, OpSubK:
		return (second.Op == OpJump || second.Op >= OpLoopIf && second.Op <= OpLoopGeK) && int(second.A) <= pc
	case OpSetIndexInt, OpSetIndexIntStrict:
		return (second.Op == OpSetIndexInt || second.Op == OpSetIndexIntStrict) && second.A == first.A
	}
	return false
}

func fusionTriple(first, second, third Instr) bool {
	isAddStep := second.Op == OpAdd && second.B == first.A && second.C != first.A ||
		(second.Op == OpAddK || second.Op == OpInc || second.Op == OpDec) && second.B == first.A
	switch first.Op {
	case OpGetIndex:
		return isAddStep &&
			second.A != first.B && first.A != first.B && second.A != first.C && first.A != first.C &&
			(third.Op == OpSetIndex || third.Op == OpSetIndexStrict) && third.A == first.B && third.B == first.C && third.C == second.A
	case OpGetIndexInt:
		return isAddStep &&
			second.A != first.B && first.A != first.B &&
			(third.Op == OpSetIndexInt || third.Op == OpSetIndexIntStrict) && third.A == first.B && third.B == first.C && third.C == second.A
	case OpInc:
		return second.Op == OpGetUpval && (third.Op == OpLoopLt || third.Op == OpLoopLe) &&
			third.B == first.A && third.C == second.A && second.A != first.A
	case OpIncGetIndex:
		return second.Op == OpGetIndex && second.C == first.A &&
			third.Op == OpAdd && (third.B == second.A) != (third.C == second.A)
	case OpPostInc:
		return first.A != first.B &&
			second.Op == OpBitAndK && second.A != first.A && second.B != first.A &&
			(third.Op == OpSetIndex || third.Op == OpSetIndexStrict) &&
			third.B == first.A && third.C == second.A &&
			third.A != first.A && third.A != second.A
	case OpPostIncGetIndex:
		return second.Op == OpGetIndex && second.C == first.A &&
			(third.Op == OpShrK || third.Op == OpBitAndK) && third.B == second.A
	case OpInstanceof:
		return second.Op == OpExtra && (third.Op == OpJumpIf || third.Op == OpJumpIfNot) && third.B == first.A
	case OpMulAdd:
		return second.Op == OpAdd &&
			(third.Op == OpSetIndex || third.Op == OpSetIndexStrict) && third.C == second.A
	}
	return false
}
