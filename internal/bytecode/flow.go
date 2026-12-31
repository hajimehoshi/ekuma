// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package bytecode

import (
	"math/bits"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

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
// at to by itself, without throwing. The skips of [flowNext] count as continuing with the next
// instruction.
func CanContinueAt(code []Instr, pc, to int) bool {
	in, x, ops := instrAt(code, pc)
	switch opcodes[in.Op].flow {
	case flowNext:
		if to == NextPC(code, pc) {
			return true
		}
	case FlowNextOrSkip:
		next := NextPC(code, pc)
		if to == next || next < len(code) && to == NextPC(code, next) {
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

// SkippedReadReg returns the register index named by ops.Reads that in does not read, and
// whether in has such a register.
func SkippedReadReg(in Instr) (int32, bool) {
	meta := opcodes[in.Op].meta
	if meta&metaSkipSuperSpreadArg != 0 && in.C == 1 {
		return in.B + 2, true
	}
	if meta&metaSkipRegExpArgA != 0 && in.A == in.C+2 {
		return in.A, true
	}
	return 0, false
}

// MayRead reports whether the instruction at pc of code, which must be valid, may read the
// register r.
func MayRead(code []Instr, pc, r int) bool {
	in, x, ops := instrAt(code, pc)
	if skip, ok := SkippedReadReg(in); ok && r == int(skip) {
		return false
	}
	if ops.covers(in, x, ops.Reads, r) {
		return true
	}
	if opcodes[in.Op].meta&metaCheckPrefixStrings != 0 && in.C > 0 {
		return r >= int(in.A-in.C) && r < int(in.A)
	}
	return false
}

// MayWrite reports whether the instruction at pc of code, which must be valid, may write the
// register r.
func MayWrite(code []Instr, pc, r int) bool {
	in, x, ops := instrAt(code, pc)
	if ops.covers(in, x, ops.Writes, r) {
		return true
	}
	if opcodes[in.Op].meta&metaWritesNextIterA != 0 && pc+2 < len(code) && r == int(code[pc+2].A) {
		return true
	}
	return false
}

// mayReadRange reports whether any instruction in code[from:to] may read register r.
// The instructions in code[from:to] must be valid.
func mayReadRange(code []Instr, from, to, r int) bool {
	//ekuma:bounded-loop operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)
	for pc := from; pc < to; pc = NextPC(code, pc) {
		if MayRead(code, pc, r) {
			return true
		}
	}
	return false
}

// MayWriteRange reports whether any instruction in code[from:to] may write register r.
// The instructions in code[from:to] must be valid.
func MayWriteRange(code []Instr, from, to, r int) bool {
	//ekuma:bounded-loop operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)
	for pc := from; pc < to; pc = NextPC(code, pc) {
		if MayWrite(code, pc, r) {
			return true
		}
	}
	return false
}

// covers reports whether one of the runs of registers rs of the instruction in, followed by x,
// holds the register r.
func (ops *operands) covers(in, x Instr, rs []Regs, r int) bool {
	//ekuma:bounded-loop operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)
	for _, w := range rs {
		start := operand(in, x, w.At)
		if start < 0 {
			continue
		}
		first := int64(start) + int64(w.Offset)
		if int64(r) < first {
			continue
		}
		if w.Len == RegsToEnd {
			return true
		}
		n := int64(w.Len)
		if w.Counted {
			n += int64(ops.count(in, x))
		}
		if int64(r) < first+n {
			return true
		}
	}
	return false
}

// instrAt returns the instruction at pc of code, its OpExtra if it takes one, and the
// description of its operands.
func instrAt(code []Instr, pc int) (in, x Instr, ops *operands) {
	in = code[pc]
	ops = &opcodes[in.Op].operands
	if ops.Extra {
		x = code[pc+1]
	}
	return in, x, ops
}

// count returns the count operand of the instruction in, followed by x when it takes an OpExtra,
// or 0 when it has none.
func (ops *operands) count(in, x Instr) int {
	for field := FieldA; field <= FieldXB; field++ {
		if ops.kind(field) == OperandCount {
			return int(operand(in, x, field))
		}
	}
	return 0
}

// canAccumulate reports whether in satisfies the structural preconditions for FlagAccumulate.
func canAccumulate(in Instr) bool {
	return in.Op == OpAdd && in.A == in.B || in.Op == OpMulAddAcc
}

// canUnusedResult reports whether in satisfies the structural preconditions for FlagUnusedResult.
func canUnusedResult(in Instr) bool {
	switch in.Op {
	case OpCall, OpCallUndef, OpCallCall:
		return in.A == in.B
	default:
		return false
	}
}

// MarkFusions records which consecutive instructions can run together.
// poller, when not nil, is called periodically during long scans.
func (f *Func) MarkFusions(poller poll.Poller) {
	var pacer poll.Pacer
	for pc := range f.Code {
		pacer.Step(poller)
		first := &f.Code[pc]
		first.Flags &^= FlagUnrollIncGetIndex | FlagFuseNext | FlagFuseCompound | FlagSameProp
		if pc+1 < len(f.Code) && fusionPair(*first, f.Code[pc+1], pc) {
			first.Flags |= FlagFuseNext
		}
		if pc+2 < len(f.Code) && fusionTriple(f.Code[pc:pc+3], pc) {
			first.Flags |= FlagFuseCompound
		}
		if first.Op == OpGetPropAdd && canSamePropGetPropAdd(poller, f.Code, f.Keys, pc) {
			first.Flags |= FlagSameProp
		}
		if first.Flags&FlagAccumulate != 0 && !canAccumulate(*first) {
			first.Flags &^= FlagAccumulate
		}
		if first.Flags&FlagUnusedResult != 0 && !canUnusedResult(*first) {
			first.Flags &^= FlagUnusedResult
		}
	}
	for pc := 0; pc+2 < len(f.Code); pc++ {
		pacer.Step(poller)
		if canUnrollIncGetIndex(f.Code[pc : pc+3]) {
			f.Code[pc].Flags |= FlagUnrollIncGetIndex
		}
	}
	pacer.Flush(poller)
}

// canUnrollIncGetIndex reports whether the three instructions of seq form three consecutive
// OpIncGetIndexAdd instructions reading from the same array register into the same accumulator
// with no register aliasing that would invalidate reusing the array lookup across all three.
func canUnrollIncGetIndex(seq []Instr) bool {
	i0, i1, i2 := seq[0], seq[1], seq[2]
	if i0.Op != OpIncGetIndexAdd || i1.Op != OpIncGetIndexAdd || i2.Op != OpIncGetIndexAdd {
		return false
	}
	acc, arr := i0.A, i0.B
	if i1.A != acc || i1.B != arr || i2.A != acc || i2.B != arr {
		return false
	}
	return acc != arr &&
		i0.C != acc && i0.C != arr &&
		i1.C != acc && i1.C != arr &&
		i2.C != acc && i2.C != arr &&
		i0.C != i1.C && i0.C != i2.C && i1.C != i2.C
}

func fusionPair(first, second Instr, pc int) bool {
	switch first.Op {
	case OpGetGlobal, OpGetGlobalOrUndef,
		OpGetProp, OpGetLength, OpGetArgsLength, OpGetIndexInt, OpGetArgsIndex, OpGetArgsIndexInt,
		OpMulK, OpShlK, OpShrK, OpIterNext, OpCall, OpCallUndef, OpCall1:
		return second.Op == OpAdd &&
			(second.A == second.B && second.C == first.A || second.A == second.C && second.B == first.A)
	case OpAdd:
		return second.Op == OpGetIndex && second.C == first.A && second.B != first.A
	case OpMul:
		return (second.Op == OpAdd && (second.A == second.B && second.C == first.A || second.A == second.C && second.B == first.A)) ||
			(second.Op == OpSetIndex && second.C == first.A)
	case OpMulAddAcc:
		return (second.Op == OpSetIndex && second.C == first.A) ||
			(second.Op == OpMul && (second.B == first.A) != (second.C == first.A))
	case OpMulSubAcc:
		return second.Op == OpSetIndex && second.C == first.A
	case OpPostIncGetIndex:
		return (second.Op == OpShrK || second.Op == OpBitAndK) && second.B == first.A
	case OpGetIndex:
		return (second.Op == OpAdd && (second.A == second.B && second.C == first.A || second.A == second.C && second.B == first.A)) ||
			((second.Op == OpBitAndK || second.Op == OpShrK) && second.B == first.A)
	case OpBitAndK:
		return (second.Op == OpShlK && second.B == first.A) ||
			(second.Op == OpSetIndex && second.C == first.A && second.A != first.A && second.B != first.A) ||
			(second.Op == OpAdd && (second.A == second.B && second.C == first.A || second.A == second.C && second.B == first.A))
	case OpInc, OpDec:
		return first.A == first.B && (second.Op == OpJump || second.Op.IsLoopBack()) && int(second.A) <= pc
	case OpPostInc, OpPostDec, OpIncUpval, OpDecUpval, OpAddK, OpSubK:
		return (second.Op == OpJump || second.Op.IsLoopBack()) && int(second.A) <= pc
	case OpSetProp:
		return second.Op == OpSetProp && second.A == first.A
	case OpAddProp:
		return second.Op == OpAddProp && second.A == first.A
	case OpSetIndexInt:
		return second.Op == OpSetIndexInt && second.A == first.A
	case OpAddIndexInt:
		return second.Op == OpAddIndexInt && second.A == first.A
	case OpNewObject:
		return second.Op == OpCopyProps && second.A == first.A && second.B != first.A
	case OpForInNext:
		return second.Op == OpGetIndex && second.C == first.A && second.B != first.A
	}
	return false
}

// isCompoundAddStep reports whether second adds to the value produced in first.A.
func isCompoundAddStep(first, second Instr) bool {
	return second.Op == OpAdd && second.B == first.A && second.C != first.A ||
		(second.Op == OpAddK || second.Op == OpInc || second.Op == OpDec) && second.B == first.A
}

// isCompoundIndexStep reports whether second adds to or subtracts from the value produced in first.A.
func isCompoundIndexStep(first, second Instr) bool {
	return isCompoundAddStep(first, second) ||
		second.Op == OpSub && second.B == first.A && second.C != first.A ||
		second.Op == OpSubK && second.B == first.A
}

func fusionTriple(seq []Instr, pc int) bool {
	first, second, third := seq[0], seq[1], seq[2]
	switch first.Op {
	case OpIterNext:
		return second.Op == OpAdd &&
			(second.A == second.B && second.C == first.A || second.A == second.C && second.B == first.A) &&
			third.Op == OpJump && int(third.A) <= pc
	case OpGetGlobal:
		return second.Op == OpMove && second.A == first.A+2 && second.B != first.A &&
			third.Op == OpCallUndef && third.B == first.A && third.C == 1
	case OpGetIndex:
		return isCompoundIndexStep(first, second) &&
			!MayWriteRange(seq, 0, 2, int(first.B)) && !MayWriteRange(seq, 0, 2, int(first.C)) &&
			third.Op == OpSetIndex && third.A == first.B && third.B == first.C && third.C == second.A
	case OpGetIndexInt:
		return isCompoundIndexStep(first, second) &&
			!MayWriteRange(seq, 0, 2, int(first.B)) &&
			third.Op == OpSetIndexInt && third.A == first.B && third.B == first.C && third.C == second.A
	case OpInc:
		return second.Op == OpGetUpval && (third.Op == OpLoopLt || third.Op == OpLoopLe) &&
			third.B == first.A && third.C == second.A && !MayWriteRange(seq, 1, 2, int(first.A))
	case OpPostInc:
		return first.A != first.B &&
			second.Op == OpBitAndK && !MayWriteRange(seq, 1, 2, int(first.A)) && !mayReadRange(seq, 1, 2, int(first.A)) &&
			third.Op == OpSetIndex &&
			third.B == first.A && third.C == second.A &&
			third.A != first.A && third.A != second.A
	case OpInstanceof, OpInstanceofGlobal:
		return second.Op == OpExtra && (third.Op == OpJumpIf || third.Op == OpJumpIfNot) && third.B == first.A
	case OpMulAdd:
		return second.Op == OpExtra &&
			(third.Op == OpSetIndex && third.C == first.A ||
				third.Op == OpMul && (third.B == first.A) != (third.C == first.A))
	case OpMulSub:
		return second.Op == OpExtra && third.Op == OpSetIndex && third.C == first.A
	case OpAdd:
		return second.Op == OpInc && second.A == second.B &&
			(third.Op == OpLoopLt || third.Op == OpLoopLtK) &&
			third.B == second.A && int(third.A) <= pc
	case OpCallGlobal1:
		return second.Op == OpExtra && third.Op == OpAdd &&
			(third.A == third.B && third.C == first.A || third.A == third.C && third.B == first.A)
	case OpShrK:
		return second.Op == OpShrK && second.B != first.A && second.A != first.A &&
			third.Op == OpAdd &&
			(third.B == first.A && third.C == second.A || third.B == second.A && third.C == first.A)
	}
	return false
}

// CanFusePair reports whether the interpreter may execute code[pc] and the instruction
// after it in one step.
func CanFusePair(code []Instr, pc int) bool {
	second := NextPC(code, pc)
	if second >= len(code) {
		return false
	}
	first, next := code[pc], code[second]
	if first.FuseNext() && second == pc+1 && fusionPair(first, next, pc) {
		return true
	}
	switch first.Op {
	case OpCopyPropToGlobal, OpResolveGlobal:
		return next.Op == OpGetProp
	case OpGetPropChain:
		return (next.Op == OpGetProp || next.Op == OpGetPropChain) && next.B == first.A
	case OpGetMethod:
		return next.Op == OpCall && next.B == first.A
	case OpIterNextPair:
		return next.Op == OpIterNext && next.B == first.B
	case OpInstanceof, OpInstanceofGlobal, OpMulAdd, OpMulSub, OpCallGlobal1:
		return first.FuseCompound() && fusionTriple(code[pc:second+1], pc)
	}
	return false
}

// CanFuseTriple reports whether the interpreter may execute code[pc] and the two
// instructions after it in one step.
func CanFuseTriple(code []Instr, pc int) bool {
	second := NextPC(code, pc)
	if second >= len(code) {
		return false
	}
	third := NextPC(code, second)
	if third >= len(code) {
		return false
	}
	if second != pc+1 || third != pc+2 {
		return false
	}
	if code[pc].FuseCompound() && fusionTriple(code[pc:pc+3], pc) {
		return true
	}
	if code[pc].Flags&FlagUnrollIncGetIndex != 0 && canUnrollIncGetIndex(code[pc:pc+3]) {
		return true
	}
	return code[pc].Op == OpGetPropAdd && CanPromoteGetPropAdd(code, pc)
}

// CanPromoteGetPropAdd reports whether code[pc] is an [OpGetProp] (or [OpGetPropAdd]) followed by
// an [OpAdd], [OpAddK], [OpInc], or [OpDec] and an [OpSetProp] forming a compound property update.
func CanPromoteGetPropAdd(code []Instr, pc int) bool {
	if pc < 0 || pc+2 >= len(code) {
		return false
	}
	first, second, third := code[pc], code[pc+1], code[pc+2]
	if first.Op != OpGetProp && first.Op != OpGetPropAdd {
		return false
	}
	if first.Op == OpGetProp && pc > 0 && (code[pc-1].Op == OpGetPropChain || code[pc-1].Op == OpCopyPropToGlobal) {
		return false
	}
	return isCompoundAddStep(first, second) &&
		second.A != first.B && first.A != first.B &&
		third.Op == OpSetProp && third.A == first.B && third.C == second.A
}

// canSamePropGetPropAdd reports whether code[pc] is an [OpGetPropAdd] whose read key matches the
// write key of its paired [OpSetProp].
func canSamePropGetPropAdd(poller poll.Poller, code []Instr, keys []wtf8.String, pc int) bool {
	if !CanPromoteGetPropAdd(code, pc) || code[pc].Op != OpGetPropAdd {
		return false
	}
	readKey, writeKey := int(code[pc].C), int(code[pc+2].B)
	return readKey >= 0 && readKey < len(keys) && writeKey >= 0 && writeKey < len(keys) && poll.EqualString(poller, keys[readKey], keys[writeKey])
}

// WritesAUnconditionally reports whether code[pc] always writes register A on normal completion.
func WritesAUnconditionally(code []Instr, pc int) bool {
	return code[pc].Op.UnconditionalDefA()
}

// ClearFrom returns the first register from [Func.NumParams] on that a new frame must clear.
// poller, when not nil, is called periodically during long scans.
func ClearFrom(poller poll.Poller, f *Func) int {
	clearFrom := f.NumParams
	var pacer poll.Pacer
	for _, instr := range f.Code {
		pacer.Step(poller)
		switch instr.Op {
		case OpLoadThis, OpLoadThisSloppy, OpLoadNewTarget, OpLoadHome, OpLoadCallee, OpLoadTDZ:
			if int(instr.A) == clearFrom {
				clearFrom++
				continue
			}
		}
		break
	}
	pacer.Flush(poller)
	return clearFrom
}

// TrimClear returns the smallest prefix end in [clearFrom, f.NumClear] such that every register
// in [result, f.NumClear) is uncaptured and never read before being unconditionally overwritten
// on any path from function entry. It returns f.NumClear for generators, async functions,
// functions whose NumClear exceeds 64, and functions that use eval or with or that materialize
// the arguments object.
// poller, when not nil, is called periodically during long runs.
func TrimClear(poller poll.Poller, f *Func, clearFrom int) int {
	nclear := f.NumClear
	code := f.Code
	if clearFrom >= nclear || nclear > 64 || f.IsGenerator || f.IsAsync || len(code) == 0 {
		return nclear
	}
	var pacer poll.Pacer
	defer pacer.Flush(poller)
	var captured uint64
	for _, p := range f.Protos {
		pacer.Step(poller)
		for _, u := range p.Upvals {
			pacer.Step(poller)
			if u.Local && int(u.Index) < nclear {
				captured |= 1 << uint(u.Index)
			}
		}
	}
	const trimPollWeight = poll.Interval / 1024
	pcs := poll.MakeSliceCap[int](poller, 0, len(code))
	for pc := 0; pc < len(code); pc = NextPC(code, pc) {
		pacer.Steps(poller, trimPollWeight)
		op := code[pc].Op
		if op.HasDynamicScope() || op == OpArguments || op == OpYield || op == OpAwait {
			return nclear
		}
		pcs = append(pcs, pc)
	}
	cand := ((uint64(1) << uint(nclear)) - 1) &^ ((uint64(1) << uint(clearFrom)) - 1)
	if captured&cand == cand {
		return nclear
	}
	// Bucket handler start/end boundaries so each backward pass maintains the union of
	// live[h.Target] over active handlers in O(len(code) + len(f.Handlers)) time.
	var enterHead, leaveHead []int32
	var enterNext, leaveNext []int32
	var hMask []uint64
	hasHandlers := false
	if len(f.Handlers) > 0 {
		enterHead = poll.MakeSlice[int32](poller, len(code))
		leaveHead = poll.MakeSlice[int32](poller, len(code))
		for i := range enterHead {
			pacer.Step(poller)
			enterHead[i] = -1
			leaveHead[i] = -1
		}
		enterNext = poll.MakeSlice[int32](poller, len(f.Handlers))
		leaveNext = poll.MakeSlice[int32](poller, len(f.Handlers))
		hMask = poll.MakeSlice[uint64](poller, len(f.Handlers))
		for i, h := range f.Handlers {
			pacer.Steps(poller, trimPollWeight)
			start := max(int(h.Start), 0)
			end := min(int(h.End), len(code))
			if start >= end || h.Target < 0 || int(h.Target) >= len(code) {
				continue
			}
			hasHandlers = true
			enterNext[i] = enterHead[end-1]
			enterHead[end-1] = int32(i)
			if start > 0 {
				leaveNext[i] = leaveHead[start-1]
				leaveHead[start-1] = int32(i)
			}
		}
	}
	const maxTrimClearIters = 16
	live := poll.MakeSlice[uint64](poller, len(code))
	converged := false
	for range maxTrimClearIters {
		changed := false
		var activeMask uint64
		var bitCount [64]int32
		evPC := len(code) - 1
		for _, pc := range slices.Backward(pcs) {
			pacer.Steps(poller, trimPollWeight)
			if hasHandlers {
				//ekuma:bounded-loop compiler basic-block clear trimming bounded by basic block length
				for ; evPC >= pc; evPC-- {
					for hi := enterHead[evPC]; hi >= 0; hi = enterNext[hi] {
						pacer.Step(poller)
						m := live[f.Handlers[hi].Target] & cand
						hMask[hi] = m
						for x := m; x != 0; x &= x - 1 {
							b := bits.TrailingZeros64(x)
							if bitCount[b] == 0 {
								activeMask |= 1 << uint(b)
							}
							bitCount[b]++
						}
					}
					for hi := leaveHead[evPC]; hi >= 0; hi = leaveNext[hi] {
						pacer.Step(poller)
						m := hMask[hi]
						for x := m; x != 0; x &= x - 1 {
							b := bits.TrailingZeros64(x)
							bitCount[b]--
							if bitCount[b] == 0 {
								activeMask &^= 1 << uint(b)
							}
						}
					}
				}
			}
			in, x, ops := instrAt(code, pc)
			var out uint64
			def := clearedDef(code, pc, nclear)
			if flow := opcodes[in.Op].flow; flow == flowNext || flow == FlowNextOrSkip {
				if next := NextPC(code, pc); next < len(code) {
					out |= live[next]
					if flow == FlowNextOrSkip {
						// A skip does the work of the skipped instruction, its write included.
						if skip := NextPC(code, next); skip < len(code) {
							out |= live[skip] &^ clearedDef(code, next, nclear)
						}
					}
				}
			}
			for field := FieldA; field <= FieldXB; field++ {
				if ops.kind(field) == OperandTarget {
					if t := int(operand(in, x, field)); t >= 0 && t < len(code) {
						out |= live[t]
					}
				}
			}
			use := ops.readMask(in, x, nclear)
			inLive := ((out &^ def) | activeMask | use) & cand
			if inLive != live[pc] {
				live[pc] = inLive
				changed = true
			}
		}
		if !changed {
			converged = true
			break
		}
	}
	pacer.Flush(poller)
	if !converged {
		return nclear
	}
	needed := live[0] | captured
	//ekuma:bounded-loop compiler basic-block clear trimming bounded by basic block length
	for nclear > clearFrom && needed&(uint64(1)<<uint(nclear-1)) == 0 {
		nclear--
	}
	return nclear
}

// clearedDef returns the mask of registers below limit that the instruction at pc always
// overwrites on normal completion, or 0.
func clearedDef(code []Instr, pc, limit int) uint64 {
	in, x, ops := instrAt(code, pc)
	meta := opcodes[in.Op].meta
	if meta&metaUnconditionalWritesAll != 0 {
		return ops.regMask(in, x, ops.Writes, limit)
	}
	if meta&metaUnconditionalDefA != 0 && in.A >= 0 && int(in.A) < limit {
		return 1 << uint(in.A)
	}
	return 0
}

func (ops *operands) regMask(in, x Instr, rs []Regs, limit int) uint64 {
	var mask uint64
	//ekuma:bounded-loop operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)
	for _, r := range rs {
		start := operand(in, x, r.At)
		if start < 0 {
			continue
		}
		first := int64(start) + int64(r.Offset)
		if first >= int64(limit) {
			continue
		}
		var end int
		if r.Len == RegsToEnd {
			end = limit
		} else {
			n := int64(r.Len)
			if r.Counted {
				n += int64(ops.count(in, x))
			}
			//ekuma:bounded-narrow register index bounded by bytecode register count (<= 65535)
			end = int(min(max(first+n, 0), int64(limit)))
		}
		//ekuma:bounded-loop operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)
		//ekuma:bounded-narrow register index bounded by bytecode register count (<= 65535)
		for reg := int(max(first, 0)); reg < end; reg++ {
			mask |= 1 << uint(reg)
		}
	}
	return mask
}

func (ops *operands) readMask(in, x Instr, limit int) uint64 {
	mask := ops.regMask(in, x, ops.Reads, limit)
	if skip, ok := SkippedReadReg(in); ok && skip >= 0 && int(skip) < limit {
		mask &^= 1 << uint(skip)
	}
	if opcodes[in.Op].meta&metaCheckPrefixStrings != 0 && in.C > 0 {
		//ekuma:bounded-loop operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)
		for reg := max(int(in.A-in.C), 0); reg < min(int(in.A), limit); reg++ {
			mask |= 1 << uint(reg)
		}
	}
	return mask
}

// MarkReads sets the bit in dst for every register below limit that code[pc] may read.
// dst must have length at least (limit+63)/64.
func MarkReads(code []Instr, pc int, dst []uint64, limit int) {
	in, x, ops := instrAt(code, pc)
	skipReg := -1
	if skip, ok := SkippedReadReg(in); ok {
		skipReg = int(skip)
	}
	ops.markRegs(in, x, ops.Reads, dst, limit, skipReg)
	if opcodes[in.Op].meta&metaCheckPrefixStrings != 0 && in.C > 0 {
		//ekuma:bounded-loop operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)
		for reg := max(int(in.A-in.C), 0); reg < min(int(in.A), limit); reg++ {
			dst[reg/64] |= 1 << uint(reg%64)
		}
	}
}

// MarkWrites sets the bit in dst for every register below limit that code[pc] may write.
// dst must have length at least (limit+63)/64.
func MarkWrites(code []Instr, pc int, dst []uint64, limit int) {
	in, x, ops := instrAt(code, pc)
	ops.markRegs(in, x, ops.Writes, dst, limit, -1)
	if opcodes[in.Op].meta&metaWritesNextIterA != 0 && pc+2 < len(code) {
		if reg := int(code[pc+2].A); reg >= 0 && reg < limit {
			dst[reg/64] |= 1 << uint(reg%64)
		}
	}
}

// ClearUnconditionalWrites clears the bit in dst for every register below limit that code[pc]
// unconditionally overwrites on normal completion.
// dst must have length at least (limit+63)/64.
func ClearUnconditionalWrites(code []Instr, pc int, dst []uint64, limit int) {
	in, x, ops := instrAt(code, pc)
	meta := opcodes[in.Op].meta
	if meta&metaUnconditionalWritesAll != 0 {
		ops.clearRegs(in, x, ops.Writes, dst, limit)
		return
	}
	if meta&metaUnconditionalDefA != 0 && in.A >= 0 && int(in.A) < limit {
		dst[in.A/64] &^= 1 << uint(in.A%64)
	}
}

// UnconditionallyWrites reports whether code[pc] unconditionally overwrites register r on normal
// completion.
func UnconditionallyWrites(code []Instr, pc, r int) bool {
	in, x, ops := instrAt(code, pc)
	meta := opcodes[in.Op].meta
	if meta&metaUnconditionalWritesAll != 0 {
		return ops.covers(in, x, ops.Writes, r)
	}
	return meta&metaUnconditionalDefA != 0 && in.A >= 0 && int(in.A) == r
}

func (ops *operands) clearRegs(in, x Instr, rs []Regs, dst []uint64, limit int) {
	//ekuma:bounded-loop operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)
	for _, r := range rs {
		start := operand(in, x, r.At)
		if start < 0 {
			continue
		}
		first := int64(start) + int64(r.Offset)
		if first >= int64(limit) {
			continue
		}
		var end int
		if r.Len == RegsToEnd {
			end = limit
		} else {
			n := int64(r.Len)
			if r.Counted {
				n += int64(ops.count(in, x))
			}
			//ekuma:bounded-narrow register index bounded by bytecode register count (<= 65535)
			end = int(min(max(first+n, 0), int64(limit)))
		}
		//ekuma:bounded-loop operand-flow analysis over register range bounded by NumRegs (<= 65535)
		//ekuma:bounded-narrow register index bounded by bytecode register count (<= 65535)
		for reg := int(max(first, 0)); reg < end; reg++ {
			dst[reg/64] &^= 1 << uint(reg%64)
		}
	}
}

func (ops *operands) markRegs(in, x Instr, rs []Regs, dst []uint64, limit, skipReg int) {
	//ekuma:bounded-loop operand-flow analysis over fixed instruction operand descriptors (<= 4 operands)
	for _, r := range rs {
		start := operand(in, x, r.At)
		if start < 0 {
			continue
		}
		first := int64(start) + int64(r.Offset)
		if first >= int64(limit) {
			continue
		}
		var end int
		if r.Len == RegsToEnd {
			end = limit
		} else {
			n := int64(r.Len)
			if r.Counted {
				n += int64(ops.count(in, x))
			}
			//ekuma:bounded-narrow register index bounded by bytecode register count (<= 65535)
			end = int(min(max(first+n, 0), int64(limit)))
		}
		//ekuma:bounded-loop operand-flow analysis over register range bounded by NumRegs (<= 65535)
		//ekuma:bounded-narrow register index bounded by bytecode register count (<= 65535)
		for reg := int(max(first, 0)); reg < end; reg++ {
			if reg != skipReg {
				dst[reg/64] |= 1 << uint(reg%64)
			}
		}
	}
}
