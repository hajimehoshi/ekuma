// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler

import (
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
	words := (numRegs + 63) / 64
	return int64(codeLen)+int64(handlerLen) <= int64(maxSuspendBitsetWords/words)
}

// clearDeadAtSuspensions computes exact backward register liveness for a generator or async
// function, tightens the live register ceiling C of OpYield and OpAwait, and inserts
// OpLoadUndef before OpInitialYield, OpYield, and OpAwait for dead written registers that lie
// below the ceiling.
func (f *fn) clearDeadAtSuspensions() {
	b := f.f
	code := b.Code
	numRegs := b.NumRegs
	if len(code) == 0 || numRegs <= 0 {
		return
	}

	pcs := poll.MakeSliceCap[int](f.c.poll, 0, len(code))
	hasSuspend := false
	mappedArgs := false
	initialYieldPC := -1
	for pc := 0; pc < len(code); pc = bytecode.NextPC(code, pc) {
		f.c.step()
		in := code[pc]
		switch in.Op {
		case bytecode.OpEvalScope, bytecode.OpEvalEnv, bytecode.OpWith,
			bytecode.OpCallEval, bytecode.OpCallEvalSpread,
			bytecode.OpTailCallEval, bytecode.OpTailCallEvalSpread,
			bytecode.OpResolveName:
			return
		case bytecode.OpInitialYield:
			hasSuspend = true
			initialYieldPC = pc
		case bytecode.OpYield, bytecode.OpAwait:
			hasSuspend = true
		}
		if mayMapParams(in, b.Strict) {
			mappedArgs = true
		}
		pcs = append(pcs, pc)
	}
	if !hasSuspend {
		return
	}

	if !suspendBitsetWithinBudget(len(code), len(b.Handlers), numRegs) {
		return
	}
	words := (numRegs + 63) / 64

	pinned := poll.MakeSlice[uint64](f.c.poll, words)
	for _, p := range b.Protos {
		f.c.step()
		for _, u := range p.Upvals {
			f.c.step()
			if u.Local && int(u.Index) < numRegs {
				pinned[u.Index/64] |= 1 << uint(u.Index%64)
			}
		}
	}
	if mappedArgs {
		setRangeBits(f.c, pinned, min(b.NumParams, numRegs))
	}

	everWritten := poll.MakeSlice[uint64](f.c.poll, words)
	setRangeBits(f.c, everWritten, min(b.NumParams, numRegs))
	var writtenBeforeInit []uint64
	if initialYieldPC >= 0 {
		writtenBeforeInit = poll.MakeSlice[uint64](f.c.poll, words)
		setRangeBits(f.c, writtenBeforeInit, min(b.NumParams, numRegs))
	}
	for _, pc := range pcs {
		f.c.step()
		bytecode.MarkWrites(code, pc, everWritten, numRegs)
		if initialYieldPC >= 0 && pc < initialYieldPC {
			bytecode.MarkWrites(code, pc, writtenBeforeInit, numRegs)
		}
	}
	for _, h := range b.Handlers {
		f.c.step()
		if h.Reg >= 0 && int(h.Reg) < numRegs {
			everWritten[h.Reg/64] |= 1 << uint(h.Reg%64)
			if initialYieldPC >= 0 && int(h.Target) < initialYieldPC {
				writtenBeforeInit[h.Reg/64] |= 1 << uint(h.Reg%64)
			}
		}
	}

	// Bucket handler start/end boundaries so each backward sweep maintains the union of
	// live[h.Target] \ {h.Reg} over covering handlers in linear time.
	var enterHead, leaveHead []int32
	var enterNext, leaveNext []int32
	var hMask []uint64
	var hExtra []bool
	var bitCount []int32
	hasHandlers := false
	if len(b.Handlers) > 0 {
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
		for i, h := range b.Handlers {
			f.c.step()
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

	live := poll.MakeSlice[uint64](f.c.poll, len(code)*words)
	var extraLive []bool
	if b.NeedsExtra {
		extraLive = poll.MakeSlice[bool](f.c.poll, len(code))
	}
	activeMask := poll.MakeSlice[uint64](f.c.poll, words)
	activeExtraCount := 0
	outBuf := poll.MakeSlice[uint64](f.c.poll, words)

	advanceHandlers := func(evPC *int, targetPC int) {
		for ; *evPC >= targetPC; *evPC-- {
			f.c.step()
			for hi := enterHead[*evPC]; hi >= 0; hi = enterNext[hi] {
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
			for hi := leaveHead[*evPC]; hi >= 0; hi = leaveNext[hi] {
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
	}

	const maxLivenessIters = 32
	converged := false
	for range maxLivenessIters {
		changed := false
		if hasHandlers {
			poll.Clear(f.c.poll, activeMask)
			poll.Clear(f.c.poll, bitCount)
			activeExtraCount = 0
		}
		evPC := len(code) - 1
		for _, pc := range slices.Backward(pcs) {
			f.c.step()
			if hasHandlers {
				advanceHandlers(&evPC, pc)
			}
			in := code[pc]
			poll.Clear(f.c.poll, outBuf)
			extraOut := false
			if flow := in.Op.Flow(); flow != bytecode.FlowEnd {
				if next := bytecode.NextPC(code, pc); next < len(code) {
					orBits(f.c, outBuf, live[next*words:(next+1)*words])
					if b.NeedsExtra && extraLive[next] {
						extraOut = true
					}
					if flow == bytecode.FlowNextOrSkip {
						if skip := bytecode.NextPC(code, next); skip < len(code) {
							skipSlice := live[skip*words : (skip+1)*words]
							defNext := -1
							if bytecode.WritesAUnconditionally(code, next) && code[next].A >= 0 && int(code[next].A) < numRegs {
								defNext = int(code[next].A)
							}
							for w := range words {
								f.c.step()
								v := skipSlice[w]
								if defNext >= 0 && defNext/64 == w {
									v &^= 1 << uint(defNext%64)
								}
								outBuf[w] |= v
							}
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
					orBits(f.c, outBuf, live[t*words:(t+1)*words])
					if b.NeedsExtra && extraLive[t] {
						extraOut = true
					}
				}
			}
			if (bytecode.WritesAUnconditionally(code, pc) || in.Op == bytecode.OpYield || in.Op == bytecode.OpAwait) &&
				in.A >= 0 && int(in.A) < numRegs {
				outBuf[in.A/64] &^= 1 << uint(in.A%64)
			}
			if hasHandlers {
				orBits(f.c, outBuf, activeMask)
				if b.NeedsExtra && activeExtraCount > 0 {
					extraOut = true
				}
			}
			if in.Op != bytecode.OpCloseUpvals {
				bytecode.MarkReads(code, pc, outBuf, numRegs)
			}
			if readsParamRegs(in) {
				setRangeBits(f.c, outBuf, min(b.NumParams, numRegs))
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

	type suspendPatch struct {
		pc       int
		moveDst  int32
		moveSrc  int32
		clearReg []int32
	}
	var patches []suspendPatch
	// Bound inserted clearing instructions linearly in the function size to prevent quadratic
	// bytecode blowup when many registers are dead across many suspension points.
	maxInserted := len(code) + b.NumParams
	totalInserted := 0

	if hasHandlers {
		poll.Clear(f.c.poll, activeMask)
		poll.Clear(f.c.poll, bitCount)
		activeExtraCount = 0
	}
	evPC := len(code) - 1
	for _, pc := range slices.Backward(pcs) {
		f.c.step()
		if hasHandlers {
			advanceHandlers(&evPC, pc)
		}
		in := code[pc]
		switch in.Op {
		case bytecode.OpInitialYield:
			if b.NeedsExtra {
				extraNeeded := hasHandlers && activeExtraCount > 0
				if next := bytecode.NextPC(code, pc); next < len(code) && extraLive[next] {
					extraNeeded = true
				}
				if !extraNeeded {
					code[pc].Flags |= bytecode.FlagClearExtra
				}
			}
			poll.Copy(f.c.poll, outBuf, pinned)
			if next := bytecode.NextPC(code, pc); next < len(code) {
				orBits(f.c, outBuf, live[next*words:(next+1)*words])
			}
			remaining := maxInserted - totalInserted
			var clears []int32
			for w := range words {
				f.c.step()
				if len(clears) >= remaining {
					break
				}
				dead := writtenBeforeInit[w] &^ outBuf[w]
				for x := dead; x != 0 && len(clears) < remaining; x &= x - 1 {
					f.c.step()
					r := w*64 + bits.TrailingZeros64(x)
					if r < numRegs {
						clears = append(clears, int32(r))
					}
				}
			}
			if len(clears) > 0 {
				patches = append(patches, suspendPatch{
					pc:       pc,
					moveDst:  -1,
					clearReg: clears,
				})
				totalInserted += len(clears)
			}
		case bytecode.OpYield, bytecode.OpAwait:
			if b.NeedsExtra {
				extraNeeded := hasHandlers && activeExtraCount > 0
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
			if hasHandlers {
				orBits(f.c, outBuf, activeMask)
			}
			orBits(f.c, outBuf, pinned)

			newC := min(highestBitPlusOne(f.c, outBuf, numRegs), int(in.C))
			code[pc].C = int32(newC)

			remaining := maxInserted - totalInserted
			var clears []int32
			moveDst := int32(-1)
			moveSrc := int32(-1)
			insertedHere := 0
			for w := range words {
				f.c.step()
				if w*64 >= newC || insertedHere >= remaining {
					break
				}
				dead := everWritten[w] &^ outBuf[w]
				for x := dead; x != 0 && insertedHere < remaining; x &= x - 1 {
					f.c.step()
					r := w*64 + bits.TrailingZeros64(x)
					if r >= newC {
						break
					}
					if r == int(in.B) {
						if newC < maxRegs && insertedHere+2 <= remaining {
							moveDst = int32(newC)
							moveSrc = in.B
							code[pc].B = moveDst
							if newC >= b.NumRegs {
								b.NumRegs = newC + 1
							}
							clears = append(clears, int32(r))
							insertedHere += 2
						}
						continue
					}
					clears = append(clears, int32(r))
					insertedHere++
				}
			}
			if moveDst >= 0 || len(clears) > 0 {
				patches = append(patches, suspendPatch{
					pc:       pc,
					moveDst:  moveDst,
					moveSrc:  moveSrc,
					clearReg: clears,
				})
				totalInserted += insertedHere
			}
		}
	}

	if totalInserted == 0 {
		return
	}

	// patches were collected in reverse PC order; reverse them for the forward rewrite pass.
	for i, j := 0, len(patches)-1; i < j; i, j = i+1, j-1 {
		f.c.step()
		patches[i], patches[j] = patches[j], patches[i]
	}
	out := poll.MakeSliceCap[bytecode.Instr](f.c.poll, 0, len(code)+totalInserted)
	newPCs := poll.MakeSlice[int32](f.c.poll, len(code)+1)
	pi := 0
	for pc, in := range code {
		f.c.step()
		newPCs[pc] = int32(len(out))
		if pi < len(patches) && patches[pi].pc == pc {
			p := patches[pi]
			pi++
			if p.moveDst >= 0 {
				out = append(out, bytecode.Instr{
					Op: bytecode.OpMove,
					A:  p.moveDst,
					B:  p.moveSrc,
				})
			}
			for _, r := range p.clearReg {
				f.c.step()
				out = append(out, bytecode.Instr{
					Op: bytecode.OpLoadUndef,
					A:  r,
				})
			}
		}
		out = append(out, in)
	}
	newPCs[len(code)] = int32(len(out))
	remapBytecode(f.c, b, out, newPCs)
}

func usesForwardedArgs(op bytecode.Opcode) bool {
	switch op {
	case bytecode.OpApplyFwd, bytecode.OpCallFwd,
		bytecode.OpTailApplyFwd, bytecode.OpTailCallFwd,
		bytecode.OpGetArgsLength, bytecode.OpGetArgsIndex, bytecode.OpGetArgsIndexInt:
		return true
	default:
		return false
	}
}

func readsParamRegs(in bytecode.Instr) bool {
	if usesForwardedArgs(in.Op) {
		return true
	}
	switch in.Op {
	case bytecode.OpArguments, bytecode.OpRestArgs:
		return true
	case bytecode.OpSuperSpread:
		return in.C != 0
	default:
		return false
	}
}

func mayMapParams(in bytecode.Instr, strict bool) bool {
	if in.Op == bytecode.OpArguments {
		return in.B != 0
	}
	return !strict && usesForwardedArgs(in.Op)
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
