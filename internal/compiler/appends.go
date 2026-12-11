// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler

import (
	"math"
	"math/bits"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/ast"
	"github.com/hajimehoshi/ekuma/internal/bytecode"
)

// Appending or prepending to a variable can leave a string in its register that the next
// instruction growing it may extend in place. settleAppends tracks escaping reads over the
// finished bytecode CFG and inserts OpSeal before reads that can retain a reference to the
// string (reading its length needs no seal), disabling in-place growth only when a register
// has a hidden reader, self-append, or an unsealable adjacent read. sealLoop hoists a single
// OpSeal before a read-only loop so CFG analysis sees the register already sealed inside it.

// sealLoop emits, before the loop s, an OpSeal of each variable with OpAppends that s mentions but
// does not append to, so that its reads in s need no seals. It returns the mark to pass to
// endLoop after s.
func (f *fn) sealLoop(s ast.Stmt) int {
	mark := len(f.loopSeals)
	for _, b := range f.appendBindings {
		if b.loopSealed || f.uncheckedLocal(b.name) != b {
			continue
		}
		if mentioned, appended, ok := f.loopUse(s, b.name); !ok || !mentioned || appended {
			continue
		}
		f.emit(bytecode.OpSeal, b.reg, 0, 0)
		b.loopSealed = true
		f.loopSeals = append(f.loopSeals, b)
	}
	return mark
}

// endLoop ends what sealLoop started for the loop that returned mark.
func (f *fn) endLoop(mark int) {
	for _, b := range f.loopSeals[mark:] {
		b.loopSealed = false
	}
	clear(f.loopSeals[mark:])
	f.loopSeals = f.loopSeals[:mark]
}

// maxLoopScanNodes is the number of nodes that the walks of loopUse visit at most in a function,
// so that the walks of nested loops stay linear in the size of the function.
const maxLoopScanNodes = 1 << 16

// loopScan is the state of the walks of loopUse in a function.
type loopScan struct {
	name      string
	mentioned bool
	appended  bool

	// nodes is the number of nodes visited so far in the function.
	nodes int

	// visit is the function that walks the nodes, made once.
	visit func(ast.Node) bool
}

// loopUse reports whether n mentions the variable name, and whether it has an assignment to the
// variable that can be an append. ok is false when the function walked too many nodes to tell.
func (f *fn) loopUse(n ast.Node, name string) (mentioned, appended, ok bool) {
	ls := &f.loopScan
	if ls.nodes >= maxLoopScanNodes {
		return false, false, false
	}
	if ls.visit == nil {
		ls.visit = ls.node
	}
	ls.name = name
	ls.mentioned = false
	ls.appended = false
	walk(n, ls.visit)
	return ls.mentioned, ls.appended, ls.nodes < maxLoopScanNodes
}

func (ls *loopScan) node(n ast.Node) bool {
	ls.nodes++
	if ls.appended || ls.nodes >= maxLoopScanNodes {
		return false
	}
	switch n := n.(type) {
	case *ast.Identifier:
		ls.mentioned = ls.mentioned || n.Name == ls.name
	case *ast.AssignExpr:
		id, ok := n.Target.(*ast.Identifier)
		if !ok || id.Name != ls.name {
			break
		}
		switch n.Op {
		case ast.OpAdd:
			ls.appended = true
		case ast.OpNone:
			if v, ok := n.Value.(*ast.BinaryExpr); ok && v.Op == ast.OpAdd {
				l, lok := v.Left.(*ast.Identifier)
				r, rok := v.Right.(*ast.Identifier)
				ls.appended = lok && l.Name == ls.name || rok && r.Name == ls.name
			}
		}
	}
	return !ls.appended
}

// appends prepares b for in-place string growth. The caller must preserve operand evaluation order.
func (f *fn) appends(b *binding, value ast.Expr) bool {
	if b.appended {
		return true
	}
	name := b.name
	if f.node == nil || f.eval != nil || f.anyMutated || f.withsAround() > 0 || name == "arguments" {
		return false
	}
	// A variable whose first append may not add a string is left alone, so that seals do not
	// slow down the reads of variables that hold numbers.
	if !stringValued(value) {
		return false
	}
	// Only the appends in the loops of the function, which repeat, extend their result in place,
	// since extending in place requires seals before the other reads of the variable.
	if !f.inLoop() {
		return false
	}
	// An arguments object can read and write a parameter.
	if f.isParam(name) && (f.node.UsesArguments || f.mutated[name]) {
		return false
	}
	// A nested function can read the variable through an upvalue.
	if f.node.Nested != 0 && f.nestedMentions(name) {
		return false
	}
	b.appended = true
	if !slices.Contains(f.appendRegs, b.reg) {
		f.appendRegs = append(f.appendRegs, b.reg)
	}
	f.appendBindings = append(f.appendBindings, b)
	return true
}

// inLoop reports whether the code being compiled is in a loop of f.
func (f *fn) inLoop() bool {
	for _, c := range f.control {
		if c.isLoop {
			return true
		}
	}
	return false
}

// emitStringGrowth compiles an append or prepend to local and leaves its value in dst if needed.
func (f *fn) emitStringGrowth(local int32, value ast.Expr, dst int32, op bytecode.Opcode) {
	if s, ok := value.(*ast.StringLit); ok {
		if op == bytecode.OpAppend {
			op = bytecode.OpAppendK
		} else {
			op = bytecode.OpPrependK
		}
		f.emit(op, local, f.constStr(s.Value), 0)
	} else {
		mark := f.top
		r := f.immediateOperand(value)
		f.emit(op, local, r, 0)
		f.free(mark)
	}
	if dst >= 0 && dst != local {
		f.emit(bytecode.OpMove, dst, local, 0)
	}
}

// emitConcatK compiles the assignment local = local + s of a local variable that has no
// OpAppends, and leaves its value in dst unless dst is -1.
func (f *fn) emitConcatK(local int32, s *ast.StringLit, dst int32) {
	f.emit(bytecode.OpConcatK, local, local, f.constStr(s.Value))
	if dst >= 0 && dst != local {
		f.emit(bytecode.OpMove, dst, local, 0)
	}
}

// stringValued reports whether the value of e is always a string.
func stringValued(e ast.Expr) bool {
	var work []ast.Expr
	for {
		switch x := e.(type) {
		case *ast.StringLit, *ast.TemplateLit:
			return true
		case *ast.BinaryExpr:
			if x.Op == ast.OpAdd {
				work = append(work, x.Right)
				e = x.Left
				continue
			}
		case *ast.CondExpr:
			if stringValued(x.Consequent) && stringValued(x.Alternate) {
				return true
			}
		}
		if len(work) == 0 {
			return false
		}
		e = work[len(work)-1]
		work = work[:len(work)-1]
	}
}

// nestedMentions reports whether a function or a class nested in f mentions the name.
func (f *fn) nestedMentions(name string) bool {
	if !f.nestedScanned {
		f.nestedScanned = true
		collect := func(m ast.Node) bool {
			if id, ok := m.(*ast.Identifier); ok {
				if f.nestedNames == nil {
					f.nestedNames = map[string]bool{}
				}
				f.nestedNames[id.Name] = true
			}
			return true
		}
		visit := func(n ast.Node) bool {
			switch n.(type) {
			case *ast.Function, *ast.Class:
				walk(n, collect)
				return false
			}
			return true
		}
		for _, p := range f.node.Params {
			walk(p, visit)
		}
		for _, s := range f.node.Body {
			walk(s, visit)
		}
		walk(f.node.ExprBody, visit)
	}
	return f.nestedNames[name]
}

// sealPlan records the CFG-computed OpSeal insertions for one exclusive-ownership pass.
type sealPlan struct {
	regs    []int32
	seals   []uint64
	refused uint64
}

// settleAppends disables in-place string growth for registers with unsafe reads in the
// completed code of f and returns the OpSeal insertions needed before escaping reads.
func (f *fn) settleAppends() sealPlan {
	if len(f.appendRegs) == 0 {
		return sealPlan{}
	}
	regs := f.appendRegs
	f.appendRegs = f.appendRegs[:0]
	clear(f.appendBindings)
	f.appendBindings = f.appendBindings[:0]
	code := f.f.Code
	var refused uint64
	var seals []uint64
	allRefused := len(regs) > 64 || f.readsByName()
	if allRefused {
		refused = ^uint64(0)
	} else {
		refused, seals = f.exclusiveReads(regs, false)
		refused |= f.hiddenReads(regs)
	}
	if allRefused || refused != 0 {
		isRefused := func(reg int32) bool {
			k := slices.Index(regs, reg)
			return k >= 0 && (allRefused || k >= 64 || refused&(1<<k) != 0)
		}
		for pc := range code {
			in := &code[pc]
			switch in.Op {
			case bytecode.OpAppend, bytecode.OpAppendK, bytecode.OpPrepend, bytecode.OpPrependK:
				if !isRefused(in.A) {
					continue
				}
			default:
				continue
			}
			switch in.Op {
			case bytecode.OpAppend:
				in.Op, in.B, in.C = bytecode.OpAdd, in.A, in.B
			case bytecode.OpAppendK:
				in.Op, in.B, in.C = bytecode.OpConcatK, in.A, in.B
			case bytecode.OpPrepend:
				in.Op, in.C = bytecode.OpAdd, in.A
			case bytecode.OpPrependK:
				in.C = 1
			}
		}
	}
	if allRefused || len(seals) == 0 {
		return sealPlan{}
	}
	return sealPlan{
		regs:    regs,
		seals:   seals,
		refused: refused,
	}
}

func (f *fn) canAccumulate(reg int32) bool {
	// Legacy function.arguments can read parameters even when the function never uses arguments.
	if int(reg) < f.f.NumParams || f.node == nil || f.eval != nil ||
		f.anyMutated || f.withsAround() > 0 || !f.inLoop() {
		return false
	}
	if slices.Contains(f.accumRegs, reg) {
		return true
	}
	if len(f.accumRegs) >= 64 {
		return false
	}
	f.accumRegs = append(f.accumRegs, reg)
	return true
}

// settleAccums disallows ownership of registers with hidden readers and returns the OpSeal
// insertions needed before explicit escapes. Registers may be reused by bindings with disjoint scopes.
func (f *fn) settleAccums() sealPlan {
	regs := f.accumRegs
	if len(regs) == 0 {
		return sealPlan{}
	}
	var refused uint64
	var seals []uint64
	allRefused := len(regs) > 64 || f.readsByName()
	if !allRefused {
		refused, seals = f.exclusiveReads(regs, true)
		refused |= f.hiddenReads(regs)
	}
	if allRefused || refused != 0 {
		for pc := range f.f.Code {
			in := &f.f.Code[pc]
			if in.Accumulate() && (allRefused || refused&(1<<slices.Index(regs, in.A)) != 0) {
				in.Flags &^= bytecode.FlagAccumulate
			}
		}
	}
	if allRefused || len(seals) == 0 {
		return sealPlan{}
	}
	return sealPlan{
		regs:    regs,
		seals:   seals,
		refused: refused,
	}
}

// insertSeals inserts the OpSeal instructions recorded in a and b in a single PC-remapping pass
// and updates jump targets, exception handlers, and source positions.
func (f *fn) insertSeals(a, b sealPlan) {
	var count int
	for _, mask := range a.seals {
		count += bits.OnesCount64(mask &^ a.refused)
	}
	for _, mask := range b.seals {
		count += bits.OnesCount64(mask &^ b.refused)
	}
	if count == 0 {
		return
	}
	fn := f.f
	code := make([]bytecode.Instr, 0, len(fn.Code)+count)
	// A jump to an instruction must run any seals immediately before it.
	newPCs := make([]int32, len(fn.Code)+1)
	for pc, in := range fn.Code {
		newPCs[pc] = int32(len(code))
		firstSeal := len(code)
		if len(a.seals) > 0 {
			for mask := a.seals[pc] &^ a.refused; mask != 0; mask &= mask - 1 {
				code = append(code, bytecode.Instr{
					Op: bytecode.OpSeal,
					A:  a.regs[bits.TrailingZeros64(mask)],
				})
			}
		}
		if len(b.seals) > 0 {
			for mask := b.seals[pc] &^ b.refused; mask != 0; mask &= mask - 1 {
				reg := b.regs[bits.TrailingZeros64(mask)]
				dup := false
				for _, prev := range code[firstSeal:] {
					if prev.A == reg {
						dup = true
						break
					}
				}
				if !dup {
					code = append(code, bytecode.Instr{
						Op: bytecode.OpSeal,
						A:  reg,
					})
				}
			}
		}
		code = append(code, in)
	}
	newPCs[len(fn.Code)] = int32(len(code))
	for pc := range code {
		in := &code[pc]
		mask := opFlows[in.Op].targets
		for ; mask != 0; mask &= mask - 1 {
			switch flowFields[bits.TrailingZeros8(mask)] {
			case bytecode.FieldA:
				in.A = newPCs[in.A]
			case bytecode.FieldB:
				in.B = newPCs[in.B]
			case bytecode.FieldC:
				in.C = newPCs[in.C]
			case bytecode.FieldXA:
				x := &code[pc+1]
				x.A = newPCs[x.A]
			case bytecode.FieldXB:
				x := &code[pc+1]
				x.B = newPCs[x.B]
			}
		}
	}
	for i := range fn.Handlers {
		h := &fn.Handlers[i]
		h.Start, h.End, h.Target = newPCs[h.Start], newPCs[h.End], newPCs[h.Target]
	}
	for i := range fn.Positions {
		fn.Positions[i].PC = newPCs[fn.Positions[i].PC]
	}
	fn.Code = code
}

// pruneDeadOps removes no-op instructions (self-OpMove, and OpSeal on registers for which no
// instruction in the function produces an exclusive value) and remaps all jump targets, handlers,
// and positions.
func (f *fn) pruneDeadOps() {
	b := f.f
	code := b.Code
	var exclusiveMask uint64
	var exclusiveHigh map[int32]bool
	hasSelfMove := false
	hasSeal := false
	for pc, in := range code {
		if in.Accumulate() || in.Op == bytecode.OpAppend || in.Op == bytecode.OpAppendK ||
			in.Op == bytecode.OpPrepend || (in.Op == bytecode.OpPrependK && in.C == 0) {
			if uint32(in.A) < 64 {
				exclusiveMask |= 1 << uint(in.A)
			} else {
				if exclusiveHigh == nil {
					exclusiveHigh = make(map[int32]bool)
				}
				exclusiveHigh[in.A] = true
			}
		}
		if in.Op == bytecode.OpMove && in.A == in.B {
			if pc == 0 || opFlows[code[pc-1].Op].flow != bytecode.FlowNextOrSkip {
				hasSelfMove = true
			}
		} else if in.Op == bytecode.OpSeal {
			if pc == 0 || opFlows[code[pc-1].Op].flow != bytecode.FlowNextOrSkip {
				hasSeal = true
			}
		}
	}
	isExclusive := func(reg int32) bool {
		if uint32(reg) < 64 {
			return exclusiveMask&(1<<uint(reg)) != 0
		}
		return exclusiveHigh[reg]
	}
	if !hasSelfMove {
		if !hasSeal {
			return
		}
		anyDeadSeal := false
		for pc, in := range code {
			if in.Op == bytecode.OpSeal && !isExclusive(in.A) &&
				(pc == 0 || opFlows[code[pc-1].Op].flow != bytecode.FlowNextOrSkip) {
				anyDeadSeal = true
				break
			}
		}
		if !anyDeadSeal {
			return
		}
	}
	newPCs := make([]int32, len(code)+1)
	out := make([]bytecode.Instr, 0, len(code))
	removed := 0
	for pc, in := range code {
		newPCs[pc] = int32(len(out))
		canDrop := pc == 0 || opFlows[code[pc-1].Op].flow != bytecode.FlowNextOrSkip
		if canDrop && ((in.Op == bytecode.OpMove && in.A == in.B) || (in.Op == bytecode.OpSeal && !isExclusive(in.A))) {
			removed++
			continue
		}
		out = append(out, in)
	}
	if removed == 0 {
		return
	}
	newPCs[len(code)] = int32(len(out))
	for pc := range out {
		in := &out[pc]
		mask := opFlows[in.Op].targets
		for ; mask != 0; mask &= mask - 1 {
			switch flowFields[bits.TrailingZeros8(mask)] {
			case bytecode.FieldA:
				in.A = newPCs[in.A]
			case bytecode.FieldB:
				in.B = newPCs[in.B]
			case bytecode.FieldC:
				in.C = newPCs[in.C]
			case bytecode.FieldXA:
				x := &out[pc+1]
				x.A = newPCs[x.A]
			case bytecode.FieldXB:
				x := &out[pc+1]
				x.B = newPCs[x.B]
			}
		}
	}
	for i := range b.Handlers {
		h := &b.Handlers[i]
		h.Start, h.End, h.Target = newPCs[h.Start], newPCs[h.End], newPCs[h.Target]
	}
	if len(b.Positions) > 0 {
		dst := b.Positions[:0]
		for _, pos := range b.Positions {
			npc := newPCs[pos.PC]
			if int(npc) >= len(out) {
				continue
			}
			pos.PC = npc
			if len(dst) > 0 && dst[len(dst)-1].PC == npc {
				dst[len(dst)-1] = pos
			} else {
				dst = append(dst, pos)
			}
		}
		b.Positions = dst
	}
	b.Code = out
}

// readsByName reports whether the code of f can reach its variables by name, through a direct
// eval or a with statement.
func (f *fn) readsByName() bool {
	for _, in := range f.f.Code {
		switch in.Op {
		case bytecode.OpCallEval, bytecode.OpCallEvalSpread, bytecode.OpTailCallEval, bytecode.OpTailCallEvalSpread,
			bytecode.OpEvalScope, bytecode.OpWith, bytecode.OpResolveName:
			return true
		}
	}
	return false
}

// hiddenReads returns the set of the indices in regs of the registers that code can read without
// an instruction of f that names them: through a closure that captures the register, or for a
// parameter, through the arguments of the frame.
func (f *fn) hiddenReads(regs []int32) uint64 {
	var refused uint64
	for _, p := range f.f.Protos {
		for _, d := range p.Upvals {
			if !d.Local {
				continue
			}
			for k, r := range regs {
				if d.Index == r {
					refused |= 1 << k
				}
			}
		}
	}
	// An arguments object, which can stay mapped to the parameters, or the forwarded arguments
	// read the parameters whenever they are read.
	argsRead := false
	for _, in := range f.f.Code {
		switch in.Op {
		case bytecode.OpArguments, bytecode.OpGetArgsLength, bytecode.OpGetArgsIndex, bytecode.OpGetArgsIndexInt,
			bytecode.OpApplyFwd, bytecode.OpCallFwd, bytecode.OpTailApplyFwd, bytecode.OpTailCallFwd:
			argsRead = true
		}
	}
	if argsRead {
		for k, r := range regs {
			if int(r) < f.f.NumParams {
				refused |= 1 << k
			}
		}
	}
	return refused
}

// exclusiveReads tracks registers that may own an exclusive value and records where to insert
// an OpSeal before each escaping read, or refuses ownership when an instruction must stay
// adjacent to its predecessor, performs an unsealed self-append/prepend, or (for strings) can
// never reach a growth instruction with an exclusive value.
func (f *fn) exclusiveReads(regs []int32, bigint bool) (refused uint64, seals []uint64) {
	code := f.f.Code
	handlers := f.f.Handlers
	// in holds, by instruction, the set of the registers that may own a value before it.
	in := make([]uint64, len(code))
	seen := make([]bool, len(code))
	var reused uint64
	stack := []int32{0}
	seen[0] = true
	flow := func(pc int, state uint64) {
		if pc >= len(code) {
			return
		}
		if seen[pc] && in[pc]|state == in[pc] {
			return
		}
		in[pc] |= state
		seen[pc] = true
		stack = append(stack, int32(pc))
	}
	s := &f.c.scratch.copies
	s.innerHandlers, s.innerFinals, s.handlerNext = buildHandlerCovers(s.innerHandlers, s.innerFinals, s.handlerNext, handlers, len(code))
	for len(stack) > 0 {
		pc := int(stack[len(stack)-1])
		stack = stack[:len(stack)-1]
		inst := code[pc]
		if inst.Op == bytecode.OpExtra {
			continue
		}
		fl := &opFlows[inst.Op]
		grows := inst.Op == bytecode.OpAppend || inst.Op == bytecode.OpAppendK ||
			inst.Op == bytecode.OpPrepend || inst.Op == bytecode.OpPrependK && inst.C == 0
		if bigint {
			grows = inst.Accumulate()
		}
		before := in[pc]
		after := before
		var grewBit uint64
		if grows {
			if k := slices.Index(regs, inst.A); k >= 0 {
				bit := uint64(1) << k
				grewBit = bit
				if !bigint && before&bit != 0 {
					if (inst.Op == bytecode.OpAppend || inst.Op == bytecode.OpPrepend) && inst.B == inst.A {
						refused |= bit
					} else {
						reused |= bit
					}
				}
				after |= bit
			}
		}
		if mask := before &^ grewBit; mask != 0 {
			if inst.Op == bytecode.OpSeal {
				if k := slices.Index(regs, inst.A); k >= 0 {
					bit := uint64(1) << k
					after &^= bit
					mask &^= bit
				}
			}
			for ; mask != 0; mask &= mask - 1 {
				k := bits.TrailingZeros64(mask)
				bit := uint64(1) << k
				r := regs[k]
				if f.escapesExclusive(pc, r, bigint) {
					if canInsertSeal(code, pc) {
						if seals == nil {
							seals = make([]uint64, len(code))
						}
						seals[pc] |= bit
						after &^= bit
					} else {
						refused |= bit
					}
				}
				if definitelyWrites(code, pc, fl, r) {
					after &^= bit
				}
			}
		}
		if fl.flow != bytecode.FlowEnd {
			flow(s.next(code, pc), after)
		}
		if fl.flow == bytecode.FlowNextOrSkip {
			flow(pc+2, after)
		}
		if fl.targets != 0 {
			for _, t := range s.targets(code, pc, fl) {
				if t < 0 {
					break
				}
				flow(int(t), after)
			}
		}
		if len(s.innerHandlers) > 0 {
			if hi := s.innerHandlers[pc]; hi >= 0 {
				// An instruction that throws may have written its registers or not.
				flow(int(handlers[hi].Target), before|after)
				if len(s.innerFinals) > 0 {
					if fi := s.innerFinals[pc]; fi >= 0 && fi != hi {
						flow(int(handlers[fi].Target), before|after)
					}
				}
			}
		}
	}
	if !bigint {
		all := ^uint64(0)
		if len(regs) < 64 {
			all = uint64(1)<<len(regs) - 1
		}
		refused |= all &^ reused
	}
	return refused, seals
}

func (f *fn) escapesExclusive(pc int, reg int32, bigint bool) bool {
	code := f.f.Code
	op := code[pc].Op
	switch {
	case op == bytecode.OpCloseUpvals:
		// hiddenReads already refuses any register an upvalue refers to.
		return false
	case op == bytecode.OpRestArgs:
		return int(reg) < f.f.NumParams
	case !bigint && op == bytecode.OpGetLength:
		return false
	case bigint && readsBigIntWithoutEscape(op):
		return false
	}
	return bytecode.MayRead(code, pc, int(reg))
}

func readsBigIntWithoutEscape(op bytecode.Opcode) bool {
	// Addition and subtraction can return a zero operand's counterpart. The engine
	// seals it when the destination does not own that reference.
	switch {
	case op >= bytecode.OpAdd && op <= bytecode.OpUShrK,
		op >= bytecode.OpLt && op <= bytecode.OpStrictNe,
		op >= bytecode.OpJumpIf && op <= bytecode.OpLoopNotNullish:
		return true
	}
	switch op {
	case bytecode.OpMulAdd, bytecode.OpMulSub, bytecode.OpNeg, bytecode.OpNot, bytecode.OpBitNot, bytecode.OpTypeof,
		bytecode.OpToString, bytecode.OpToAddString, bytecode.OpInc, bytecode.OpDec, bytecode.OpCheckTDZ:
		return true
	}
	return false
}

func canInsertSeal(code []bytecode.Instr, pc int) bool {
	if pc == 0 {
		return true
	}
	prev := code[pc-1].Op
	if opFlows[prev].flow == bytecode.FlowNextOrSkip || prev == bytecode.OpCopyPropToGlobal || prev == bytecode.OpMulAdd || prev == bytecode.OpMulSub {
		return false
	}
	return pc < 2 || prev != bytecode.OpExtra || code[pc-2].Op != bytecode.OpIterNextPair
}

// definitelyWrites reports whether the instruction at pc of code, whose flow is fl, writes the
// register r whenever it continues in the function.
func definitelyWrites(code []bytecode.Instr, pc int, fl *opFlow, r int32) bool {
	// An instruction that can jump may do so without the write, and a call writes the registers
	// from its arguments on only when the frame of the callee takes their place.
	if fl.targets != 0 {
		return false
	}
	for _, w := range fl.writes {
		if w.Len == bytecode.RegsToEnd {
			continue
		}
		if first, end := writtenRegs(code, pc, fl, w, math.MaxInt32-1); first <= r && r < end {
			return true
		}
	}
	return false
}
