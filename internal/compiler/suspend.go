// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler

import (
	"cmp"
	"math/bits"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/poll"
)

// maxSuspendBitsetWords caps total bitset storage to ~1 MiB so pathological functions fall back
// to emission watermarks.
const maxSuspendBitsetWords = 1 << 17

// suspendBitsetWithinBudget reports whether the liveness bitsets for a function of codeLen
// instructions, handlerLen handlers, and numRegs registers fit within maxSuspendBitsetWords
// without overflowing 32-bit int.
func suspendBitsetWithinBudget(codeLen, handlerLen, numRegs int) bool {
	if codeLen <= 0 || handlerLen < 0 || numRegs <= 0 {
		return false
	}
	words := (numRegs-1)/64 + 1
	return int64(codeLen)+int64(handlerLen) <= int64(maxSuspendBitsetWords/words)
}

// clearDeadAtSuspensions computes exact backward register liveness for a generator or async
// function, tightens the live register ceiling C of OpYield and OpAwait, sets FlagClearExtra
// where extra arguments are dead, and populates the compact per-suspension live-register bitmask
// table on f.f.
func (f *fn) clearDeadAtSuspensions() {
	b := f.f
	code := b.Code
	numRegs := b.NumRegs
	if len(code) == 0 || numRegs <= 0 {
		return
	}

	pcs := poll.MakeSliceCap[int](f.c.poll, 0, len(code))
	suspendCount := 0
	mappedArgs := false
	pinAllRegs := false
	for pc := 0; pc < len(code); pc = bytecode.NextPC(code, pc) {
		f.c.step()
		in := code[pc]
		if in.Op.HasDynamicScope() && !isKnownDynamicScopeOp(in.Op) {
			pinAllRegs = true
		}
		switch in.Op {
		case bytecode.OpInitialYield, bytecode.OpYield, bytecode.OpAwait:
			suspendCount++
		}
		if mayMapParams(in, b, pc) {
			mappedArgs = true
		}
		pcs = append(pcs, pc)
	}
	if suspendCount == 0 {
		return
	}

	if !suspendBitsetWithinBudget(len(code), len(b.Handlers), numRegs) {
		return
	}
	words := (numRegs-1)/64 + 1
	hOrder, handlersNested, maxHandlerDepth := f.sortNestedHandlers()

	pinned := poll.MakeSlice[uint64](f.c.poll, words)
	var mappedAt []bool
	if pinAllRegs {
		setRangeBits(f.c, pinned, numRegs)
	} else if mappedArgs && b.NumParams > 0 {
		var ok bool
		mappedAt, ok = f.computeMappedArgs(pcs, hOrder, handlersNested)
		if !ok {
			setMappedParamBits(f.c, pinned, b, numRegs)
		}
	}
	hasByRefCapture := len(b.EvalEnvs) > 0
	if !hasByRefCapture {
		for _, p := range b.Protos {
			f.c.step()
			for _, u := range p.Upvals {
				f.c.step()
				if u.Local && !u.ByValue && int(u.Index) < numRegs {
					hasByRefCapture = true
					break
				}
			}
			if hasByRefCapture {
				break
			}
		}
	}
	var openAt []uint64
	if hasByRefCapture && !pinAllRegs {
		var ok bool
		openAt, ok = f.computeOpenUpvals(pcs, numRegs, words, hOrder, handlersNested)
		if !ok {
			for _, p := range b.Protos {
				f.c.step()
				for _, u := range p.Upvals {
					f.c.step()
					if u.Local && !u.ByValue && int(u.Index) < numRegs {
						pinned[u.Index/64] |= 1 << uint(u.Index%64)
					}
				}
			}
			for _, env := range b.EvalEnvs {
				f.c.step()
				for _, r := range env.Regs {
					f.c.step()
					if r >= 0 && int(r) < numRegs {
						pinned[r/64] |= 1 << uint(r%64)
					}
				}
			}
		}
	}

	// Maintain the union of live[h.Target] \ {h.Reg} over covering handlers during each backward
	// sweep. Properly nested handlers use a word-level stack (O(words) push, O(1) pop); arbitrary
	// overlapping handlers fall back to boundary bucketing with per-bit counts.
	hasHandlers := len(hOrder) > 0
	var backOrder []int32
	var activeStack []int32
	var stackMask []uint64
	var stackExtra []bool
	var enterHead, leaveHead []int32
	var enterNext, leaveNext []int32
	var hMask []uint64
	var hExtra []bool
	var bitCount []int32
	var activeMask []uint64
	if hasHandlers && handlersNested {
		backOrder = poll.MakeSlice[int32](f.c.poll, len(hOrder))
		poll.Copy(f.c.poll, backOrder, hOrder)
		poll.SortFunc(f.c.poll, backOrder, poll.Interval, func(a, c int32) int {
			ha, hc := b.Handlers[a], b.Handlers[c]
			if d := cmp.Compare(hc.End, ha.End); d != 0 {
				return d
			}
			if d := cmp.Compare(ha.Start, hc.Start); d != 0 {
				return d
			}
			return cmp.Compare(a, c)
		})
		activeStack = poll.MakeSliceCap[int32](f.c.poll, 0, maxHandlerDepth)
		stackMask = poll.MakeSlice[uint64](f.c.poll, maxHandlerDepth*words)
		if b.NeedsExtra {
			stackExtra = poll.MakeSlice[bool](f.c.poll, maxHandlerDepth)
		}
	} else if hasHandlers {
		enterHead = poll.MakeSlice[int32](f.c.poll, len(code))
		leaveHead = poll.MakeSlice[int32](f.c.poll, len(code))
		for i := range enterHead {
			f.c.step()
			enterHead[i] = -1
			leaveHead[i] = -1
		}
		enterNext = poll.MakeSlice[int32](f.c.poll, len(b.Handlers))
		leaveNext = poll.MakeSlice[int32](f.c.poll, len(b.Handlers))
		hMask = poll.MakeSlice[uint64](f.c.poll, len(b.Handlers)*words)
		if b.NeedsExtra {
			hExtra = poll.MakeSlice[bool](f.c.poll, len(b.Handlers))
		}
		bitCount = poll.MakeSlice[int32](f.c.poll, numRegs)
		activeMask = poll.MakeSlice[uint64](f.c.poll, words)
		for _, hi := range hOrder {
			f.c.step()
			h := b.Handlers[hi]
			start := max(int(h.Start), 0)
			end := min(int(h.End), len(code))
			enterNext[hi] = enterHead[end-1]
			enterHead[end-1] = hi
			if start > 0 {
				leaveNext[hi] = leaveHead[start-1]
				leaveHead[start-1] = hi
			}
		}
	}

	live := poll.MakeSlice[uint64](f.c.poll, len(code)*words)
	var extraLive []bool
	if b.NeedsExtra {
		extraLive = poll.MakeSlice[bool](f.c.poll, len(code))
	}
	activeExtraCount := 0
	outBuf := poll.MakeSlice[uint64](f.c.poll, words)
	skipBuf := poll.MakeSlice[uint64](f.c.poll, words)

	var nextBackH int
	var evPC int
	resetHandlers := func() {
		if !hasHandlers {
			return
		}
		if handlersNested {
			activeStack = activeStack[:0]
			nextBackH = 0
			return
		}
		poll.Clear(f.c.poll, activeMask)
		poll.Clear(f.c.poll, bitCount)
		activeExtraCount = 0
		evPC = len(code) - 1
	}

	advanceHandlers := func(targetPC int) ([]uint64, bool) {
		if !hasHandlers {
			return nil, false
		}
		if handlersNested {
			for len(activeStack) > 0 && int(b.Handlers[activeStack[len(activeStack)-1]].Start) > targetPC {
				f.c.step()
				activeStack = activeStack[:len(activeStack)-1]
			}
			for nextBackH < len(backOrder) && int(b.Handlers[backOrder[nextBackH]].End) > targetPC {
				f.c.step()
				hi := backOrder[nextBackH]
				nextBackH++
				h := b.Handlers[hi]
				if int(h.Start) > targetPC {
					continue
				}
				d := len(activeStack)
				dst := stackMask[d*words : (d+1)*words]
				src := live[int(h.Target)*words : (int(h.Target)+1)*words]
				if d > 0 {
					prev := stackMask[(d-1)*words : d*words]
					for w := range words {
						f.c.step()
						m := src[w]
						if h.Reg >= 0 && int(h.Reg)/64 == w {
							m &^= 1 << uint(h.Reg%64)
						}
						dst[w] = prev[w] | m
					}
					if b.NeedsExtra {
						stackExtra[d] = stackExtra[d-1] || extraLive[h.Target]
					}
				} else {
					for w := range words {
						f.c.step()
						m := src[w]
						if h.Reg >= 0 && int(h.Reg)/64 == w {
							m &^= 1 << uint(h.Reg%64)
						}
						dst[w] = m
					}
					if b.NeedsExtra {
						stackExtra[0] = extraLive[h.Target]
					}
				}
				activeStack = append(activeStack, hi)
			}
			if len(activeStack) == 0 {
				return nil, false
			}
			d := len(activeStack) - 1
			return stackMask[d*words : (d+1)*words], b.NeedsExtra && stackExtra[d]
		}
		for ; evPC >= targetPC; evPC-- {
			f.c.step()
			for hi := enterHead[evPC]; hi >= 0; hi = enterNext[hi] {
				f.c.step()
				h := b.Handlers[hi]
				src := live[int(h.Target)*words : (int(h.Target)+1)*words]
				dst := hMask[int(hi)*words : (int(hi)+1)*words]
				for w := range words {
					f.c.step()
					m := src[w]
					if h.Reg >= 0 && int(h.Reg)/64 == w {
						m &^= 1 << uint(h.Reg%64)
					}
					dst[w] = m
					for x := m; x != 0; x &= x - 1 {
						f.c.step()
						bit := w*64 + bits.TrailingZeros64(x)
						if bitCount[bit] == 0 {
							activeMask[w] |= 1 << uint(bit%64)
						}
						bitCount[bit]++
					}
				}
				if b.NeedsExtra {
					ex := extraLive[h.Target]
					hExtra[hi] = ex
					if ex {
						activeExtraCount++
					}
				}
			}
			for hi := leaveHead[evPC]; hi >= 0; hi = leaveNext[hi] {
				f.c.step()
				m := hMask[int(hi)*words : (int(hi)+1)*words]
				for w := range words {
					f.c.step()
					for x := m[w]; x != 0; x &= x - 1 {
						f.c.step()
						bit := w*64 + bits.TrailingZeros64(x)
						bitCount[bit]--
						if bitCount[bit] == 0 {
							activeMask[w] &^= 1 << uint(bit%64)
						}
					}
				}
				if b.NeedsExtra && hExtra[hi] {
					activeExtraCount--
				}
			}
		}
		return activeMask, b.NeedsExtra && activeExtraCount > 0
	}

	const maxLivenessIters = 32
	converged := false
	for range maxLivenessIters {
		changed := false
		resetHandlers()
		for _, pc := range slices.Backward(pcs) {
			f.c.step()
			curHandlerMask, curHandlerExtra := advanceHandlers(pc)
			in := code[pc]
			poll.Clear(f.c.poll, outBuf)
			extraOut := false
			next := -1
			if flow := in.Op.Flow(); flow != bytecode.FlowEnd {
				if n := bytecode.NextPC(code, pc); n < len(code) {
					next = n
					orBits(f.c, outBuf, live[next*words:(next+1)*words])
					if in.Op.FallthroughDefA() && in.A >= 0 && int(in.A) < numRegs {
						outBuf[in.A/64] &^= 1 << uint(in.A%64)
					}
					if b.NeedsExtra && extraLive[next] {
						extraOut = true
					}
					if flow == bytecode.FlowNextOrSkip {
						if skip := bytecode.NextPC(code, next); skip < len(code) {
							poll.Copy(f.c.poll, skipBuf, live[skip*words:(skip+1)*words])
							bytecode.ClearUnconditionalWrites(code, next, skipBuf, numRegs)
							orBits(f.c, outBuf, skipBuf)
							if b.NeedsExtra && extraLive[skip] {
								extraOut = true
							}
						}
					}
				}
			}
			for mask := in.Op.Operands().TargetMask(); mask != 0; mask &= mask - 1 {
				f.c.step()
				var t int
				switch flowFields[bits.TrailingZeros8(mask)] {
				case bytecode.FieldA:
					t = int(in.A)
				case bytecode.FieldB:
					t = int(in.B)
				case bytecode.FieldC:
					t = int(in.C)
				case bytecode.FieldXA:
					t = int(code[pc+1].A)
				case bytecode.FieldXB:
					t = int(code[pc+1].B)
				}
				if t >= 0 && t < len(code) {
					switch {
					case in.Op == bytecode.OpIterNext && t == next:
						// When OpIterNext jumps to the next instruction, it also clears in.A;
						// live[next] without in.A is already in outBuf.
					case in.Op == bytecode.OpIterNextPair:
						poll.Copy(f.c.poll, skipBuf, live[t*words:(t+1)*words])
						if in.A >= 0 && int(in.A) < numRegs {
							skipBuf[in.A/64] &^= 1 << uint(in.A%64)
						}
						if xa := int(code[pc+1].A); xa >= 0 && xa < numRegs {
							skipBuf[xa/64] &^= 1 << uint(xa%64)
						}
						orBits(f.c, outBuf, skipBuf)
					default:
						orBits(f.c, outBuf, live[t*words:(t+1)*words])
					}
					if b.NeedsExtra && extraLive[t] {
						extraOut = true
					}
				}
			}
			bytecode.ClearUnconditionalWrites(code, pc, outBuf, numRegs)
			if (in.Op == bytecode.OpYield || in.Op == bytecode.OpAwait) &&
				in.A >= 0 && int(in.A) < numRegs {
				outBuf[in.A/64] &^= 1 << uint(in.A%64)
			}
			if curHandlerMask != nil {
				orBits(f.c, outBuf, curHandlerMask)
				if curHandlerExtra {
					extraOut = true
				}
			}
			switch {
			case in.Op == bytecode.OpClosure:
				for _, u := range b.Protos[in.B].Upvals {
					f.c.step()
					if u.Local && int(u.Index) < numRegs {
						outBuf[u.Index/64] |= 1 << uint(u.Index%64)
					}
				}
			case in.Op != bytecode.OpCloseUpvals:
				bytecode.MarkReads(code, pc, outBuf, numRegs)
			}
			if isDirectEvalOp(in.Op) {
				// Because direct eval's argument is dynamic, any binding visible in its scope
				// (and, for sloppy simple-parameter functions, parameter slots and extra args
				// needed to materialize lazy arguments) must remain live at suspensions that
				// can reach this eval.
				es := &b.EvalScopes[code[pc+1].A]
				markEvalScopeRegs(f.c, es, outBuf, numRegs)
				if es.LazyArguments {
					setRangeBits(f.c, outBuf, min(b.NumParams, numRegs))
					if b.NeedsExtra {
						extraOut = true
					}
				}
			} else if in.Op == bytecode.OpEvalEnv {
				for _, r := range b.EvalEnvs[in.B].Regs {
					f.c.step()
					if r >= 0 && int(r) < numRegs {
						outBuf[r/64] |= 1 << uint(r%64)
					}
				}
			}
			if readsParamRegs(in) {
				setRangeBits(f.c, outBuf, min(b.NumParams, numRegs))
				if b.NeedsExtra {
					extraOut = true
				}
			} else if in.Op == bytecode.OpRestArgs {
				from := max(int(in.B), 0)
				to := min(b.NumParams, numRegs)
				for r := from; r < to; r++ {
					f.c.step()
					outBuf[r/64] |= 1 << uint(r%64)
				}
				if b.NeedsExtra {
					extraOut = true
				}
			}

			dst := live[pc*words : (pc+1)*words]
			for w := range words {
				f.c.step()
				if dst[w] != outBuf[w] {
					dst[w] = outBuf[w]
					changed = true
				}
			}
			if b.NeedsExtra && extraLive[pc] != extraOut {
				extraLive[pc] = extraOut
				changed = true
			}
		}
		if !changed {
			converged = true
			break
		}
	}
	if !converged {
		return
	}

	suspendPCs := poll.MakeSlice[int32](f.c.poll, suspendCount)
	suspendLive := poll.MakeSlice[uint64](f.c.poll, suspendCount*words)
	si := suspendCount

	resetHandlers()
	for _, pc := range slices.Backward(pcs) {
		f.c.step()
		curHandlerMask, curHandlerExtra := advanceHandlers(pc)
		in := code[pc]
		switch in.Op {
		case bytecode.OpInitialYield:
			if b.NeedsExtra && !pinAllRegs {
				extraNeeded := curHandlerExtra
				if next := bytecode.NextPC(code, pc); next < len(code) && extraLive[next] {
					extraNeeded = true
				}
				if !extraNeeded {
					code[pc].Flags |= bytecode.FlagClearExtra
				}
			}
			poll.Copy(f.c.poll, outBuf, pinned)
			if mappedAt != nil && mappedAt[pc] {
				setMappedParamBits(f.c, outBuf, b, numRegs)
			}
			if openAt != nil {
				orBits(f.c, outBuf, openAt[pc*words:(pc+1)*words])
			}
			if curHandlerMask != nil {
				orBits(f.c, outBuf, curHandlerMask)
			}
			if next := bytecode.NextPC(code, pc); next < len(code) {
				orBits(f.c, outBuf, live[next*words:(next+1)*words])
			}
			si--
			suspendPCs[si] = int32(pc)
			poll.Copy(f.c.poll, suspendLive[si*words:(si+1)*words], outBuf)
		case bytecode.OpYield, bytecode.OpAwait:
			origC := int(in.C)
			if b.NeedsExtra && !pinAllRegs {
				extraNeeded := curHandlerExtra
				if next := bytecode.NextPC(code, pc); next < len(code) && extraLive[next] {
					extraNeeded = true
				}
				if !extraNeeded {
					code[pc].Flags |= bytecode.FlagClearExtra
				}
			}
			poll.Clear(f.c.poll, outBuf)
			if next := bytecode.NextPC(code, pc); next < len(code) {
				orBits(f.c, outBuf, live[next*words:(next+1)*words])
				if in.A >= 0 && int(in.A) < numRegs {
					outBuf[in.A/64] &^= 1 << uint(in.A%64)
				}
			}
			if curHandlerMask != nil {
				orBits(f.c, outBuf, curHandlerMask)
			}
			orBits(f.c, outBuf, pinned)
			if origC >= 0 && origC < numRegs {
				clearRangeBitsFrom(f.c, outBuf, origC, numRegs)
			}
			if mappedAt != nil && mappedAt[pc] {
				setMappedParamBits(f.c, outBuf, b, numRegs)
			}
			if openAt != nil {
				orBits(f.c, outBuf, openAt[pc*words:(pc+1)*words])
			}
			newC := highestBitPlusOne(f.c, outBuf, numRegs)
			code[pc].C = int32(newC)
			si--
			suspendPCs[si] = int32(pc)
			poll.Copy(f.c.poll, suspendLive[si*words:(si+1)*words], outBuf)
		}
	}

	b.SuspendPCs = suspendPCs
	b.SuspendStride = words
	b.SuspendLive = suspendLive
}

func isDirectEvalOp(op bytecode.Opcode) bool {
	switch op {
	case bytecode.OpCallEval, bytecode.OpCallEvalSpread, bytecode.OpTailCallEval, bytecode.OpTailCallEvalSpread:
		return true
	default:
		return false
	}
}

func isKnownDynamicScopeOp(op bytecode.Opcode) bool {
	switch op {
	case bytecode.OpCallEval, bytecode.OpCallEvalSpread, bytecode.OpTailCallEval, bytecode.OpTailCallEvalSpread,
		bytecode.OpEvalEnv, bytecode.OpWith, bytecode.OpPopScope, bytecode.OpResolveName,
		bytecode.OpGetScoped, bytecode.OpSetScoped, bytecode.OpDeleteScoped,
		bytecode.OpCaptureScopes, bytecode.OpEvalScope, bytecode.OpScopeThis, bytecode.OpDeclareEvalVar:
		return true
	default:
		return false
	}
}

func markEvalScopeRegs(c *compiler, es *bytecode.EvalScope, dst []uint64, numRegs int) {
	markVar := func(v *bytecode.EvalVar) {
		if v.Local && v.EnvDepth == 0 && v.Index >= 0 && int(v.Index) < numRegs {
			dst[v.Index/64] |= 1 << uint(v.Index%64)
		}
		if v.InVarEnv && v.VarLocal && v.VarEnvDepth == 0 && v.VarIndex >= 0 && int(v.VarIndex) < numRegs {
			dst[v.VarIndex/64] |= 1 << uint(v.VarIndex%64)
		}
	}
	for i := range es.Vars {
		c.step()
		markVar(&es.Vars[i])
	}
	for node := es.Bindings; node != nil && !node.EnvLink; node = node.Parent {
		c.step()
		for i := range node.Vars {
			c.step()
			markVar(&node.Vars[i])
		}
		if node.CrossFunc {
			break
		}
	}
	if es.LazyArguments && es.LazyArgsReg >= 0 && int(es.LazyArgsReg) < numRegs {
		dst[es.LazyArgsReg/64] |= 1 << uint(es.LazyArgsReg%64)
	}
}

func readsParamRegs(in bytecode.Instr) bool {
	if in.Op.UsesForwardedArgs() && in.Op != bytecode.OpGetArgsLength {
		return true
	}
	switch in.Op {
	case bytecode.OpArguments:
		return true
	case bytecode.OpSuperSpread:
		return in.C != 0
	default:
		return false
	}
}

func mayMapParams(in bytecode.Instr, b *bytecode.Func, pc int) bool {
	if in.Op == bytecode.OpArguments {
		return in.B != 0
	}
	if !b.Strict && in.Op.UsesForwardedArgs() && in.Op != bytecode.OpGetArgsLength {
		return true
	}
	// Direct eval with LazyArguments materializes mapped arguments only when the evaluated code
	// references arguments, which installs open upvalues for mapped parameters in g.openUpvals.
	// (*generator).suspend preserves every register in g.openUpvals at runtime, so a direct eval
	// that never touches arguments does not need to pin parameter slots at later suspensions.
	return false
}

func setMappedParamBits(c *compiler, dst []uint64, b *bytecode.Func, numRegs int) {
	limit := min(b.NumParams, numRegs)
	if len(b.ShadowedParams) == 0 {
		setRangeBits(c, dst, limit)
		return
	}
	for r := range limit {
		c.step()
		if r < len(b.ShadowedParams) && b.ShadowedParams[r] {
			continue
		}
		dst[r/64] |= 1 << uint(r%64)
	}
}

func setRangeBits(c *compiler, dst []uint64, n int) {
	full := n / 64
	for w := range full {
		c.step()
		dst[w] = ^uint64(0)
	}
	if rem := n % 64; rem > 0 {
		dst[full] |= (uint64(1) << uint(rem)) - 1
	}
}

func orBits(c *compiler, dst, src []uint64) {
	for w := range dst {
		c.step()
		dst[w] |= src[w]
	}
}

func highestBitPlusOne(c *compiler, src []uint64, limit int) int {
	for w, m := range slices.Backward(src) {
		c.step()
		if m != 0 {
			top := w*64 + 64 - bits.LeadingZeros64(m)
			if top > limit {
				return limit
			}
			return top
		}
	}
	return 0
}

func clearRangeBitsFrom(c *compiler, dst []uint64, from, limit int) {
	if from <= 0 {
		poll.Clear(c.poll, dst)
		return
	}
	if from >= limit {
		return
	}
	w := from / 64
	if w < len(dst) {
		dst[w] &= (uint64(1) << uint(from%64)) - 1
		if w+1 < len(dst) {
			poll.Clear(c.poll, dst[w+1:])
		}
	}
}

func orBitsChanged(c *compiler, dst, src []uint64) bool {
	changed := false
	for w := range dst {
		c.step()
		v := dst[w] | src[w]
		if v != dst[w] {
			dst[w] = v
			changed = true
		}
	}
	return changed
}

// sortNestedHandlers returns valid handler indices ordered by Start ascending, End descending,
// index descending, whether all handlers are properly nested, and the maximum nesting depth.
func (f *fn) sortNestedHandlers() ([]int32, bool, int) {
	b := f.f
	codeLen := len(b.Code)
	if len(b.Handlers) == 0 {
		return nil, true, 0
	}
	order := poll.MakeSliceCap[int32](f.c.poll, 0, len(b.Handlers))
	for i, h := range b.Handlers {
		f.c.step()
		start := max(int(h.Start), 0)
		end := min(int(h.End), codeLen)
		if start < end && h.Target >= 0 && int(h.Target) < codeLen {
			order = append(order, int32(i))
		}
	}
	if len(order) == 0 {
		return nil, true, 0
	}
	poll.SortFunc(f.c.poll, order, poll.Interval, func(a, c int32) int {
		ha, hc := b.Handlers[a], b.Handlers[c]
		if d := cmp.Compare(ha.Start, hc.Start); d != 0 {
			return d
		}
		if d := cmp.Compare(hc.End, ha.End); d != 0 {
			return d
		}
		return cmp.Compare(c, a)
	})
	nested := true
	maxDepth := 0
	checkStack := poll.MakeSliceCap[int32](f.c.poll, 0, len(order))
	for _, hi := range order {
		f.c.step()
		h := b.Handlers[hi]
		for len(checkStack) > 0 && b.Handlers[checkStack[len(checkStack)-1]].End <= h.Start {
			f.c.step()
			checkStack = checkStack[:len(checkStack)-1]
		}
		if len(checkStack) > 0 && b.Handlers[checkStack[len(checkStack)-1]].End < h.End {
			nested = false
			break
		}
		checkStack = append(checkStack, hi)
		if len(checkStack) > maxDepth {
			maxDepth = len(checkStack)
		}
	}
	return order, nested, maxDepth
}

// computeOpenUpvals runs a forward may-analysis to determine, for each instruction pc, which
// registers may have an open by-reference upvalue upon entering pc.
func (f *fn) computeOpenUpvals(pcs []int, numRegs, words int, hOrder []int32, handlersNested bool) ([]uint64, bool) {
	if len(hOrder) > 0 && !handlersNested {
		return nil, false
	}
	b := f.f
	code := b.Code

	openAt := poll.MakeSlice[uint64](f.c.poll, len(code)*words)
	afterBuf := poll.MakeSlice[uint64](f.c.poll, words)
	var hOpen []uint64
	var active []int32
	if len(hOrder) > 0 {
		hOpen = poll.MakeSlice[uint64](f.c.poll, len(b.Handlers)*words)
		active = poll.MakeSliceCap[int32](f.c.poll, 0, len(hOrder))
	}

	const maxOpenIters = 32
	for range maxOpenIters {
		changed := false
		active = active[:0]
		nextH := 0
		popHandler := func() {
			hi := active[len(active)-1]
			active = active[:len(active)-1]
			h := b.Handlers[hi]
			src := hOpen[int(hi)*words : (int(hi)+1)*words]
			if len(active) > 0 {
				parent := active[len(active)-1]
				orBits(f.c, hOpen[int(parent)*words:(int(parent)+1)*words], src)
			}
			poll.Copy(f.c.poll, afterBuf, src)
			clearRangeBitsFrom(f.c, afterBuf, int(h.Reg), numRegs)
			if orBitsChanged(f.c, openAt[int(h.Target)*words:(int(h.Target)+1)*words], afterBuf) {
				changed = true
			}
		}

		for _, pc := range pcs {
			f.c.step()
			for len(active) > 0 && int(b.Handlers[active[len(active)-1]].End) <= pc {
				f.c.step()
				popHandler()
			}
			for nextH < len(hOrder) && int(b.Handlers[hOrder[nextH]].Start) <= pc {
				f.c.step()
				hi := hOrder[nextH]
				nextH++
				if int(b.Handlers[hi].End) > pc {
					poll.Clear(f.c.poll, hOpen[int(hi)*words:(int(hi)+1)*words])
					active = append(active, hi)
				}
			}

			cur := openAt[pc*words : (pc+1)*words]
			if len(active) > 0 {
				top := active[len(active)-1]
				orBits(f.c, hOpen[int(top)*words:(int(top)+1)*words], cur)
			}

			poll.Copy(f.c.poll, afterBuf, cur)
			in := code[pc]
			switch {
			case in.Op == bytecode.OpClosure:
				for _, u := range b.Protos[in.B].Upvals {
					f.c.step()
					if u.Local && !u.ByValue && int(u.Index) < numRegs {
						afterBuf[u.Index/64] |= 1 << uint(u.Index%64)
					}
				}
			case in.Op == bytecode.OpCloseUpvals:
				clearRangeBitsFrom(f.c, afterBuf, int(in.A), numRegs)
			case in.Op == bytecode.OpEvalEnv:
				// Direct eval is omitted here because it captures registers into g.openUpvals
				// only when the evaluated code actually references them, and (*generator).suspend
				// preserves every open-upvalue register at runtime.
				for _, r := range b.EvalEnvs[in.B].Regs {
					f.c.step()
					if r >= 0 && int(r) < numRegs {
						afterBuf[r/64] |= 1 << uint(r%64)
					}
				}
				if len(active) > 0 {
					top := active[len(active)-1]
					orBits(f.c, hOpen[int(top)*words:(int(top)+1)*words], afterBuf)
				}
			}

			if flow := in.Op.Flow(); flow != bytecode.FlowEnd {
				if next := bytecode.NextPC(code, pc); next < len(code) {
					if orBitsChanged(f.c, openAt[next*words:(next+1)*words], afterBuf) {
						changed = true
					}
					if flow == bytecode.FlowNextOrSkip {
						if skip := bytecode.NextPC(code, next); skip < len(code) {
							if orBitsChanged(f.c, openAt[skip*words:(skip+1)*words], afterBuf) {
								changed = true
							}
						}
					}
				}
			}
			for mask := in.Op.Operands().TargetMask(); mask != 0; mask &= mask - 1 {
				f.c.step()
				var t int
				switch flowFields[bits.TrailingZeros8(mask)] {
				case bytecode.FieldA:
					t = int(in.A)
				case bytecode.FieldB:
					t = int(in.B)
				case bytecode.FieldC:
					t = int(in.C)
				case bytecode.FieldXA:
					t = int(code[pc+1].A)
				case bytecode.FieldXB:
					t = int(code[pc+1].B)
				}
				if t >= 0 && t < len(code) {
					if orBitsChanged(f.c, openAt[t*words:(t+1)*words], afterBuf) {
						changed = true
					}
				}
			}
		}
		for len(active) > 0 {
			f.c.step()
			popHandler()
		}
		if !changed {
			return openAt, true
		}
	}
	return nil, false
}

// computeMappedArgs runs a forward may-analysis to determine, for each instruction pc, whether
// a mapped arguments object may have been materialized on some path reaching pc.
func (f *fn) computeMappedArgs(pcs []int, hOrder []int32, handlersNested bool) ([]bool, bool) {
	if len(hOrder) > 0 && !handlersNested {
		return nil, false
	}
	b := f.f
	code := b.Code

	mappedAt := poll.MakeSlice[bool](f.c.poll, len(code))
	var hMapped []bool
	var active []int32
	if len(hOrder) > 0 {
		hMapped = poll.MakeSlice[bool](f.c.poll, len(b.Handlers))
		active = poll.MakeSliceCap[int32](f.c.poll, 0, len(hOrder))
	}

	const maxMappedIters = 32
	for range maxMappedIters {
		changed := false
		active = active[:0]
		nextH := 0
		popHandler := func() {
			hi := active[len(active)-1]
			active = active[:len(active)-1]
			if !hMapped[hi] {
				return
			}
			if len(active) > 0 {
				hMapped[active[len(active)-1]] = true
			}
			h := b.Handlers[hi]
			if !mappedAt[h.Target] {
				mappedAt[h.Target] = true
				changed = true
			}
		}

		for _, pc := range pcs {
			f.c.step()
			for len(active) > 0 && int(b.Handlers[active[len(active)-1]].End) <= pc {
				f.c.step()
				popHandler()
			}
			for nextH < len(hOrder) && int(b.Handlers[hOrder[nextH]].Start) <= pc {
				f.c.step()
				hi := hOrder[nextH]
				nextH++
				if int(b.Handlers[hi].End) > pc {
					hMapped[hi] = false
					active = append(active, hi)
				}
			}

			in := code[pc]
			after := mappedAt[pc] || mayMapParams(in, b, pc)
			if !after {
				continue
			}
			if len(active) > 0 {
				hMapped[active[len(active)-1]] = true
			}
			if flow := in.Op.Flow(); flow != bytecode.FlowEnd {
				if next := bytecode.NextPC(code, pc); next < len(code) {
					if !mappedAt[next] {
						mappedAt[next] = true
						changed = true
					}
					if flow == bytecode.FlowNextOrSkip {
						if skip := bytecode.NextPC(code, next); skip < len(code) && !mappedAt[skip] {
							mappedAt[skip] = true
							changed = true
						}
					}
				}
			}
			for mask := in.Op.Operands().TargetMask(); mask != 0; mask &= mask - 1 {
				f.c.step()
				var t int
				switch flowFields[bits.TrailingZeros8(mask)] {
				case bytecode.FieldA:
					t = int(in.A)
				case bytecode.FieldB:
					t = int(in.B)
				case bytecode.FieldC:
					t = int(in.C)
				case bytecode.FieldXA:
					t = int(code[pc+1].A)
				case bytecode.FieldXB:
					t = int(code[pc+1].B)
				}
				if t >= 0 && t < len(code) && !mappedAt[t] {
					mappedAt[t] = true
					changed = true
				}
			}
		}
		for len(active) > 0 {
			f.c.step()
			popHandler()
		}
		if !changed {
			return mappedAt, true
		}
	}
	return nil, false
}
