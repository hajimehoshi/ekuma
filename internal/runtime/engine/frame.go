// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"cmp"
	"slices"
	"sort"
	"strconv"
	"sync"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

// frame is the activation of a function written in JavaScript.
// Unused frames have zero values for newTarget, gen, scopes, and isNew. The ordinary call path
// leaves those fields alone. It may leave the other fields behind when popping a frame.
type frame struct {
	fp *heap.FuncProto
	cl *heap.Object
	pc int

	// base is the stack index of register 0. For a generator, whose registers are not on the stack,
	// it is the stack index from which the frame may place the arguments of its calls.
	base int

	this heap.Value

	// ret is the register of the calling frame that receives the result.
	ret int32

	// isNew is set when the function was called as a constructor that creates its own this.
	isNew bool

	// plainReturn permits a fast pop in the caller's realm. The frame has no generator state,
	// has opened no dynamic scopes, creates its own this if it constructs, and has code shorter
	// than heap.PollReturnCodeLen.
	plainReturn bool

	// skipActiveScript marks a synthetic frame that stays visible to stack traces and
	// Function.prototype.caller without being reported by GetActiveScriptOrModule.
	skipActiveScript bool

	// fuseReturn reports whether the caller invoked this frame with a fused OpCallUndef.
	fuseReturn bool

	argc int

	// extraBase is the stack index of the arguments beyond the parameters, which stay below
	// the registers when the function needs them, and -1 otherwise.
	extraBase int

	newTarget *heap.Object

	// gen is the generator that the frame is an activation of.
	gen *generator

	_ framePad

	// scopes are the dynamic scopes that with statements open and those that hold the variables
	// of non-strict direct evals, innermost last.
	scopes []*heap.Object
}

// framePad pads frame to 128 bytes on 64-bit builds so frame indexing compiles to a shift.
type framePad [16 * (strconv.IntSize / 64)]byte

// frame must stay a power of two in size: 128 bytes on 64-bit builds and 64 bytes on 32-bit builds.
const (
	expectedFrameSize = 64 * (strconv.IntSize / 32)
	_                 = uint(int(unsafe.Sizeof(frame{})) - expectedFrameSize)
	_                 = uint(expectedFrameSize - int(unsafe.Sizeof(frame{})))
)

// pushScope pushes a dynamic scope onto fr and disables plain returns so frame cleanup
// always clears the scope before reuse.
func (fr *frame) pushScope(o *heap.Object) {
	fr.scopes = append(fr.scopes, o)
	fr.plainReturn = false
}

// attachGenerator binds a generator activation to fr and disables plain returns.
func (fr *frame) attachGenerator(g *generator) {
	fr.gen = g
	fr.scopes = g.scopes
	fr.plainReturn = false
}

// leaveScopes leaves the dynamic scopes of fr beyond the first n. It stays out of line to keep
// exec small.
//
//go:noinline
func (fr *frame) leaveScopes(n int) {
	//ekuma:bounded-loop pops dynamic scopes of one frame during block or exception unwind
	for len(fr.scopes) > n {
		fr.scopes = heap.WithoutLast(fr.scopes)
	}
	if len(fr.scopes) == 0 {
		fr.scopes = nil
	}
}

// thrownErrorKinds maps the error kinds of OpThrowError to [ErrorKind] values.
var thrownErrorKinds = [...]ErrorKind{
	bytecode.ThrowTypeError:      ErrorKindType,
	bytecode.ThrowReferenceError: ErrorKindReference,
}

// primObjects maps the values that OpJumpNotSEqP compares with to their o.
var primObjects = [...]*heap.Object{
	bytecode.PrimUndefined: nil,
	bytecode.PrimNull:      heap.ValueRawObject(heap.Null),
	bytecode.PrimFalse:     heap.ValueRawObject(heap.False),
	bytecode.PrimTrue:      heap.ValueRawObject(heap.True),
}

// maxFrames is the call depth at which a RangeError is thrown.
const maxFrames = 10000

const (
	frameBlockShift    = 6
	frameBlockSize     = 1 << frameBlockShift
	frameBlockMask     = frameBlockSize - 1
	maxFrameBlocks     = (maxFrames + frameBlockSize - 1) / frameBlockSize
	maxIdleFrameBlocks = maxIdleFrames / frameBlockSize
)

// frameStack holds active JS call frames in fixed-size blocks so frame pointers
// stay valid as call depth grows.
type frameStack struct {
	depth int
	limit int
	high  int
	//ekuma:retention-policy fixed-size call-frame block table owned by agent; cleared on truncate and idle exit via clearStale, and shrunk to maxIdleFrameBlocks when idle
	blocks [maxFrameBlocks]*[frameBlockSize]frame
}

func (s *frameStack) len() int {
	return s.depth
}

func (s *frameStack) at(i int) *frame {
	return &s.blocks[uint(i)>>frameBlockShift][uint(i)&frameBlockMask]
}

// top returns the innermost frame. Its cost must stay within the inline budget of exec.
func (s *frameStack) top() *frame {
	return &s.blocks[(s.depth-1)>>frameBlockShift][(s.depth-1)&frameBlockMask]
}

func (s *frameStack) hasSlot(i int) bool {
	return uint(i) < uint(s.limit)
}

// pushFast allocates the next frame slot in an already allocated block.
func (s *frameStack) pushFast() *frame {
	n := s.depth
	s.depth = n + 1
	s.high = max(s.high, n+1)
	return &s.blocks[uint(n)>>frameBlockShift][uint(n)&frameBlockMask]
}

// push appends a new frame, allocating a block if needed.
func (s *frameStack) push() *frame {
	n := s.depth
	if n >= maxFrames {
		panic("engine: too many frames")
	}
	bi := uint(n) >> frameBlockShift
	blk := s.blocks[bi]
	if blk == nil {
		blk = new([frameBlockSize]frame)
		s.blocks[bi] = blk
		s.limit = min(int(bi+1)<<frameBlockShift, maxFrames)
	}
	s.depth = n + 1
	s.high = max(s.high, n+1)
	return &blk[uint(n)&frameBlockMask]
}

// pop removes the innermost frame without zeroing its slot.
func (s *frameStack) pop() {
	s.depth--
}

// truncate drops frames from index n onward and zeros their slots.
func (s *frameStack) truncate(n int) {
	//ekuma:bounded-loop drops frames bounded by maxFrames call stack limit during unwind
	for i := n; i < s.depth; i++ {
		*s.at(i) = frame{}
	}
	s.depth = n
}

// clearStale zeros frames in [depth, high), resets high to depth, and reports whether
// high exceeded maxIdleFrames.
func (s *frameStack) clearStale() bool {
	n := s.depth
	high := s.high
	deep := high > maxIdleFrames
	//ekuma:bounded-loop clears stale frame blocks bounded by maxFrameBlocks (<= 157 iterations) during idle cleanup
	for i := n; i < high; {
		bi := uint(i) >> frameBlockShift
		lo := i & frameBlockMask
		hi := min(frameBlockSize, lo+(high-i))
		clear(s.blocks[bi][lo:hi])
		i += hi - lo
	}
	s.high = n
	return deep
}

// releaseIdle drops allocated blocks beyond maxIdleFrames when no frames are active.
func (s *frameStack) releaseIdle() {
	if s.depth != 0 {
		return
	}
	for i := maxIdleFrameBlocks; i < maxFrameBlocks; i++ {
		s.blocks[i] = nil
	}
	if s.limit > maxIdleFrames {
		s.limit = maxIdleFrames
	}
}

// reset clears all active and idle frame blocks.
func (s *frameStack) reset() {
	*s = frameStack{}
}

// cap returns the number of frame slots backed by currently allocated blocks.
func (s *frameStack) cap() int {
	return s.limit
}

// MaxCallArgs is the maximum number of arguments passed to a call before a RangeError is thrown.
const MaxCallArgs = min(1<<24, limits.DefaultMaxStackSlots)

var tdzObject = heap.NewMarker(nil)

// tdz is the content of a binding that is not initialized yet.
var tdz = heap.RawObjectValue(tdzObject)

type execStatus uint8

const (
	// execReturn: the frame the loop was started for returned.
	execReturn execStatus = iota

	// execThrow: an exception left the frame the loop was started for.
	execThrow

	// execPanic: Go code called by the loop threw. The frames are still in place.
	execPanic

	// execYield: the generator the loop was started for suspended.
	execYield

	// execCatch: unwind found a handler and execution can continue there.
	execCatch
)

// stackHeadroom is the number of values that [agent.ensureStack] keeps free above what it is asked for.
const stackHeadroom = 64

func stackLimitFor(n int) uint {
	if n >= stackHeadroom {
		return uint(n - stackHeadroom + 1)
	}
	return 0
}

// hasStack reports whether the stack already has room for n values and the headroom, updating
// stackHigh on the fast path. Keeping growStack out of this helper lets the large exec loop
// inline the fast-path check.
func (ag *agent) hasStack(n int) bool {
	if uint(n) < ag.stackLimit {
		ag.stackHigh = max(ag.stackHigh, n)
		if validateExec {
			ag.moveStack()
		}
		return true
	}
	return false
}

func (ag *agent) ensureStack(n int) {
	if uint(n) < ag.stackLimit {
		ag.stackHigh = max(ag.stackHigh, n)
		if validateExec {
			ag.moveStack()
		}
		return
	}
	ag.growStack(n)
}

func (cx *ExecutionContext) ensureStackInRealm(n int) {
	if cx.hasStack(n) {
		return
	}
	cx.Run(func() {
		cx.growStack(n)
	})
}

// growStackTarget returns the geometric target size when growing a stack of cur slots.
// Small stacks double; stacks at or above maxIdleStack grow by 1.25x to cap single-shot spikes.
func growStackTarget(cur int) int {
	if cur < maxIdleStack {
		return cur * 2
	}
	return cur + cur/4
}

// growStack replaces the stack with a larger one that has room for n values and the headroom.
func (ag *agent) growStack(n int) {
	limit := ag.maxStackSlots
	if limit <= 0 {
		limit = limits.DefaultMaxStackSlots
	}
	if n < 0 || n > limit-stackHeadroom {
		ag.active.ThrowRangeError("maximum call stack size exceeded")
	}
	var s []heap.Value
	if len(ag.stack) == 0 && n+stackHeadroom <= initialStackSize && initialStackSize <= limit {
		s = takeIdleStack()
	}
	if s == nil {
		size := min(max(n+stackHeadroom, growStackTarget(len(ag.stack)), initialStackSize), limit)
		poll.BeforeAllocFor[heap.Value](&ag.Poller, size)
		//ekuma:bounded-alloc VM value stack growth bounded by ag.maxStackSlots (defaultMaxStackSlots = 1<<25 on !wasm, 1<<23 on wasm) and polls before large allocations
		s = make([]heap.Value, size)
		heap.Copy(&ag.Poller, s, ag.stack)
	}
	if validateExec {
		ag.abandonStack()
	}
	ag.stack = s
	ag.stackLimit = stackLimitFor(len(s))
	// The open upvalues point into the old stack.
	//ekuma:bounded-loop relocates active open upvalues after geometric stack growth; cannot interrupt mid-relocation
	for _, u := range ag.openUpvals {
		u.Relocate(&s[u.Index()])
	}
	ag.stackHigh = max(ag.stackHigh, n)
}

// idleStacks holds the stacks of initialStackSize slots that agents have given up, all cleared.
var idleStacks sync.Pool

// takeIdleStack returns a stack of initialStackSize cleared slots that an agent has given up, or
// nil if there is none.
func takeIdleStack() []heap.Value {
	s, ok := idleStacks.Get().(*[initialStackSize]heap.Value)
	if !ok {
		return nil
	}
	if validateExec {
		checkClearedStack(s[:])
	}
	return s[:]
}

// putIdleStack gives up the stack s of initialStackSize cleared slots for any agent to take.
func putIdleStack(s []heap.Value) {
	if validateExec {
		checkClearedStack(s)
	}
	idleStacks.Put((*[initialStackSize]heap.Value)(s))
}

// maxIdleStack is the number of stack slots that the stack keeps between calls into the engine.
const maxIdleStack = 1 << 16

// maxIdleFrames is the capacity kept after two consecutive shallow calls.
const maxIdleFrames = 2048

// releaseStack gives up the stack when nothing uses it and it has initialStackSize slots.
// Otherwise, it moves the values in use to a smaller stack, of at least initialStackSize slots,
// when the stack is larger than maxIdleStack.
func (ag *agent) releaseStack() {
	if ag.sp == 0 && len(ag.openUpvals) == 0 && len(ag.stack) == initialStackSize {
		// clearStale has cleared the stack.
		putIdleStack(ag.stack)
		ag.stack = nil
		ag.stackLimit = 0
		ag.stackHigh = 0
	}
	if validateExec {
		ag.checkIdleStack()
	}
	if len(ag.stack) <= maxIdleStack || ag.sp+stackHeadroom > maxIdleStack {
		return
	}
	if ag.sp == 0 && len(ag.openUpvals) == 0 {
		if validateExec {
			ag.abandonStack()
		}
		ag.stack = nil
		ag.stackLimit = 0
		ag.stackHigh = 0
		return
	}
	//ekuma:bounded-alloc VM value stack shrink bounded by ag.sp+stackHeadroom <= maxIdleStack
	s := make([]heap.Value, max(ag.sp+stackHeadroom, initialStackSize))
	//ekuma:bounded-bulk guarded by ag.sp+stackHeadroom <= maxIdleStack (1<<16 << PollChunk)
	copy(s, ag.stack[:ag.sp])
	if validateExec {
		ag.abandonStack()
	}
	ag.stack = s
	ag.stackLimit = stackLimitFor(len(s))
	ag.stackHigh = ag.sp
	// The open upvalues point into the old stack.
	//ekuma:bounded-loop relocates active open upvalues on host exit; cannot interrupt mid-relocation
	for _, u := range ag.openUpvals {
		u.Relocate(&s[u.Index()])
	}
}

// clearStale clears the stack slots and frames above the ones in use, which the calls since the
// outermost call into the engine started may have left values in.
func (ag *agent) clearStale() {
	if len(ag.stack) > maxIdleStack && ag.sp+stackHeadroom <= maxIdleStack {
		ag.releaseStack()
	} else {
		//ekuma:bounded-bulk exit/unwind cleanup; oversized stacks dropped via releaseStack before clearing, remaining clear bounded by maxIdleStack (1<<16) and maxFrames (10000)
		clear(ag.stack[ag.sp:min(ag.stackHigh+stackHeadroom, len(ag.stack))])
		ag.stackHigh = ag.sp
	}
	if ag.frames.clearStale() {
		ag.deepCall = true
	}
}

// maxIdleOpenUpvals is the largest openUpvals slice capacity retained at outermost exit.
const maxIdleOpenUpvals = 256

// releaseFrames counts only outermost exits. Running jobs can clear stale frames
// several times during the same call.
func (ag *agent) releaseFrames() {
	if !ag.deepCall && ag.lastCallShallow {
		ag.frames.releaseIdle()
		if len(ag.natives) == 0 && cap(ag.natives) > maxIdleFrames {
			ag.natives = nil
		}
	}
	ag.lastCallShallow = !ag.deepCall
	ag.deepCall = false
}

// releaseOpenUpvals drops an oversized empty openUpvals backing slice at outermost exit.
func (ag *agent) releaseOpenUpvals() {
	if len(ag.openUpvals) == 0 && cap(ag.openUpvals) > maxIdleOpenUpvals {
		ag.openUpvals = nil
	}
}

// appendFrame appends a frame whose fields the caller must initialize. The frames have room for
// at most maxFrames, which the caller does not exceed.
func (ag *agent) appendFrame() *frame {
	return ag.frames.push()
}

// pushFrame starts the activation of the closure f, whose argc arguments are already at base.
// It returns the stack index of register 0 of the new frame.
func (ag *agent) pushFrame(f *heap.Object, this heap.Value, base, argc int, ret int32, isNew bool, newTarget *heap.Object) int {
	// execFast builds the same frame inline. So do two cases in exec: OpApplyFwd, when the
	// callee needs no surplus arguments, and OpNew, for a constructor and for the constructor
	// that it forwards its arguments to.
	fp := heap.ObjectFn(f).Code()
	fp.Prepare()
	extraBase := -1
	if argc > fp.Nparams() && fp.NeedsExtra() {
		// The surplus arguments stay where they are, and the registers start above them.
		extraBase = base + fp.Nparams()
		newBase := base + argc
		ag.ensureStack(newBase + fp.Nregs() + 1)
		// The parameters move above the surplus arguments, so the two places do not overlap.
		stack := ag.stack
		//ekuma:bounded-loop copies frame parameters during call frame setup; cannot interrupt mid-setup
		for i := range fp.Nparams() {
			stack[newBase+i] = stack[base+i]
		}
		base = newBase
	} else {
		ag.ensureStack(base + fp.Nregs() + 1)
	}
	if from, to := fp.FirstCleared(argc), fp.Nclear(); from < to {
		clearFrameRegs(ag.stack[base:], from, to)
	}
	if validateExec {
		poisonFrameRegs(ag.stack[base:], fp)
	}
	fr := ag.appendFrame()
	fr.fp, fr.cl, fr.this, fr.newTarget, fr.gen, fr.scopes = fp, f, this, newTarget, nil, nil
	fr.pc, fr.base, fr.ret, fr.isNew, fr.fuseReturn, fr.argc, fr.extraBase = 0, base, ret, isNew, false, argc, extraBase
	n := ag.frames.len() - 1
	fr.plainReturn = ret >= 0 && n > 0 && (isNew || newTarget == nil) && ag.frames.at(n-1).fp.Realm() == fp.Realm() && fp.PlainReturn()
	ag.sp = base + fp.Nregs() + 1
	return base
}

func clearFrameRegs(regs []heap.Value, first, end int) {
	//ekuma:bounded-loop clears frame registers during call frame setup; cannot interrupt mid-setup
	for j := first; j < end; j++ {
		if !regs[j].IsUndefined() {
			regs[j] = heap.Value{}
		}
	}
}

// frameRegs returns fr's registers, including the slot for discarded results.
// The slice is only valid until stack growth or reentry.
func (ag *agent) frameRegs(fr *frame) []heap.Value {
	return slices.Clip(fr.registers(ag.stack))
}

// placeCallArgs returns the stack index of the argc outgoing arguments starting at firstReg.
// The caller's register slice stays valid.
func (ag *agent) placeCallArgs(firstReg, argc, pc int) int {
	if validateExec {
		ag.checkFramePC(pc)
	}
	fr := ag.frames.top()
	if fr.gen == nil {
		return fr.base + firstReg
	}
	fr.pc = pc
	base := fr.base
	ag.ensureStack(base + argc)
	heap.Copy(&ag.Poller, ag.stack[base:], slices.Clip(fr.gen.regs)[firstReg:firstReg+argc])
	return base
}

// placeSpreadArgs copies the arguments in o onto the stack.
func (ag *agent) placeSpreadArgs(cx *ExecutionContext, o *heap.Object, base, pc int) int {
	if validateExec {
		ag.checkFramePC(pc)
	}
	ag.frames.top().pc = pc
	argc := heap.ObjectElemCount(o)
	if argc > MaxCallArgs {
		cx.ThrowRangeError("too many arguments")
	}
	ag.ensureStack(base + argc)
	heap.PollerCopyElementsTo(&ag.space.Poller, ag.stack[base:base+argc], o)
	return argc
}

// registers returns the registers of fr given its agent's stack.
func (fr *frame) registers(stack []heap.Value) []heap.Value {
	// Keep the storage selection small enough to inline in exec.
	if fr.gen != nil {
		return fr.gen.regs
	}
	return stack[fr.base:][:fr.fp.Nregs()+1]
}

// captureRegister returns the shared upvalue for a register of fr.
func (ag *agent) captureRegister(fr *frame, index int) *heap.Upvalue {
	if fr.gen != nil {
		return fr.gen.findUpval(&ag.Poller, index)
	}
	return ag.findUpval(fr.base + index)
}

// captureMappedParams captures the unshadowed parameters in [0, n) of fr into m in linear time
// relative to n and the existing open upvalue list.
func (ag *agent) captureMappedParams(fr *frame, n int, shadowed []bool, mappedCount int, m *argumentsMap, useSparse bool) {
	regs := ag.frameRegs(fr)
	var open []*heap.Upvalue
	var base int
	if fr.gen != nil {
		open, base = fr.gen.openUpvals, 0
	} else {
		open, base = ag.openUpvals, fr.base
	}
	store := func(i int, u *heap.Upvalue) {
		if useSparse {
			m.sparse.Set(uint32(i), u)
		} else {
			m.params[i] = u
		}
		m.remaining++
	}
	if len(open) == 0 || open[len(open)-1].Index() < base {
		if need := len(open) + mappedCount; cap(open) < need {
			next := poll.MakeSliceCap[*heap.Upvalue](&ag.Poller, len(open), max(need, len(open)+len(open)/4))
			poll.Copy(&ag.Poller, next, open)
			open = next
		}
		var pacer poll.Pacer
		for i := range n {
			pacer.Step(&ag.Poller)
			if i < len(shadowed) && shadowed[i] {
				continue
			}
			u := heap.NewOpenUpvalue(&regs[i], base+i)
			open = append(open, u)
			store(i, u)
		}
		pacer.Flush(&ag.Poller)
		if fr.gen != nil {
			fr.gen.openUpvals = open
		} else {
			ag.openUpvals = open
		}
		return
	}
	split := sort.Search(len(open), func(j int) bool {
		return open[j].Index() >= base
	})
	out := poll.MakeSliceCap[*heap.Upvalue](&ag.Poller, split, len(open)+mappedCount)
	poll.Copy(&ag.Poller, out, open[:split])
	j := split
	var pacer poll.Pacer
	for i := range n {
		pacer.Step(&ag.Poller)
		if i < len(shadowed) && shadowed[i] {
			continue
		}
		idx := base + i
		for j < len(open) && open[j].Index() < idx {
			pacer.Step(&ag.Poller)
			out = append(out, open[j])
			j++
		}
		var u *heap.Upvalue
		if j < len(open) && open[j].Index() == idx {
			u = open[j]
			j++
		} else {
			u = heap.NewOpenUpvalue(&regs[i], idx)
		}
		out = append(out, u)
		store(i, u)
	}
	pacer.Flush(&ag.Poller)
	if rem := len(open) - j; rem > 0 {
		prev := len(out)
		out = out[:prev+rem]
		poll.Copy(&ag.Poller, out[prev:], open[j:])
	}
	if fr.gen != nil {
		fr.gen.openUpvals = out
	} else {
		ag.openUpvals = out
	}
}

// closeFrameUpvals detaches captured registers of fr starting at from.
func (ag *agent) closeFrameUpvals(fr *frame, from int) {
	if fr.gen != nil {
		fr.gen.closeUpvals(from)
	} else if len(ag.openUpvals) > 0 {
		ag.closeUpvals(fr.base + from)
	}
}

// extraArgs returns the arguments of the frame fr beyond its parameters.
// The result is only valid until the stack grows.
func (ag *agent) extraArgs(fr *frame) []heap.Value {
	if fr.gen != nil {
		return fr.gen.extra
	}
	if fr.extraBase < 0 {
		return nil
	}
	return ag.stack[fr.extraBase : fr.extraBase+fr.argc-fr.fp.Nparams()]
}

// insertOpenUpval finds or inserts the open upvalue for slot at index in the sorted slice open.
func insertOpenUpval(poller poll.Poller, open []*heap.Upvalue, slot *heap.Value, index int) ([]*heap.Upvalue, *heap.Upvalue) {
	i := len(open)
	const tail = 4
	if i > 2*tail && open[i-tail].Index() > index {
		// Every slot in the tail is above index.
		i = sort.Search(i-tail, func(j int) bool {
			return open[j].Index() > index
		})
	} else {
		//ekuma:bounded-loop linear tail scan only runs for at most 2*tail (8) elements before binary search
		for i > 0 && open[i-1].Index() > index {
			i--
		}
	}
	if i > 0 && open[i-1].Index() == index {
		return open, open[i-1]
	}
	u := heap.NewOpenUpvalue(slot, index)
	n := len(open)
	shift := n - i
	if shift > poll.Interval || n >= poll.Interval && n == cap(open) {
		next := poll.MakeSliceCap[*heap.Upvalue](poller, n+1, max(n+1, n+n/4))
		poll.Copy(poller, next, open[:i])
		next[i] = u
		poll.Copy(poller, next[i+1:], open[i:])
		return next, u
	}
	if shift > 0 {
		poll.Work(poller, shift)
	}
	open = append(open, nil)
	//ekuma:bounded-bulk in-place copy guarded by shift <= poll.Interval and charged via poll.Work; larger shifts stage with poll.Copy
	copy(open[i+1:], open[i:])
	open[i] = u
	return open, u
}

// findUpval returns the upvalue for the stack slot index.
func (ag *agent) findUpval(index int) *heap.Upvalue {
	var u *heap.Upvalue
	ag.openUpvals, u = insertOpenUpval(&ag.Poller, ag.openUpvals, &ag.stack[index], index)
	return u
}

type localCapture struct {
	index int
	slot  int
}

// fillClosureUpvals populates fnUpvals for a closure with many upvalues, batch-inserting
// local captures in sorted order to avoid quadratic open-upvalue shifts.
func (ag *agent) fillClosureUpvals(curFr *frame, regs []heap.Value, descs []bytecode.UpvalDesc, fnUpvals []*heap.Upvalue, copies []heap.Upvalue) {
	poller := &ag.Poller
	var base int
	if curFr.gen == nil {
		base = curFr.base
	}
	var captures []localCapture
	parentUpvals := heap.ObjectFn(curFr.cl).Upvals()
	var pacer poll.Pacer
	for j, d := range descs {
		pacer.Step(poller)
		switch {
		case !d.Local:
			fnUpvals[j] = parentUpvals[d.Index]
		case d.ByValue:
			u := &copies[0]
			copies = copies[1:]
			u.InitClosed(regs[d.Index])
			fnUpvals[j] = u
		default:
			if captures == nil {
				captures = poll.MakeSliceCap[localCapture](poller, 0, len(descs)-j)
			}
			captures = append(captures, localCapture{
				index: base + int(d.Index),
				slot:  j,
			})
		}
	}
	pacer.Flush(poller)
	if len(captures) > 0 {
		ag.captureLocalBatch(poller, curFr, regs, captures, fnUpvals)
	}
}

// captureLocalBatch sorts captures by open-upvalue index and merges them into fr's openUpvals
// slice, populating dst[c.slot] for each capture.
func (ag *agent) captureLocalBatch(poller poll.Poller, fr *frame, regs []heap.Value, captures []localCapture, dst []*heap.Upvalue) {
	if len(captures) == 0 {
		return
	}
	var base int
	var openPtr *[]*heap.Upvalue
	if fr.gen != nil {
		openPtr = &fr.gen.openUpvals
	} else {
		base = fr.base
		openPtr = &ag.openUpvals
	}
	poll.SortFunc(poller, captures, poll.Interval, func(a, b localCapture) int {
		return cmp.Compare(a.index, b.index)
	})
	var pacer poll.Pacer
	open := *openPtr
	if len(open) == 0 || captures[0].index > open[len(open)-1].Index() {
		need := len(open) + len(captures)
		if need > cap(open) {
			next := poll.MakeSliceCap[*heap.Upvalue](poller, len(open), max(need, len(open)+len(open)/4))
			poll.Copy(poller, next, open)
			open = next
		}
		lastIdx := -1
		var lastU *heap.Upvalue
		for _, c := range captures {
			pacer.Step(poller)
			if c.index == lastIdx {
				dst[c.slot] = lastU
				continue
			}
			u := heap.NewOpenUpvalue(&regs[c.index-base], c.index)
			open = append(open, u)
			dst[c.slot] = u
			lastIdx = c.index
			lastU = u
		}
		*openPtr = open
		pacer.Flush(poller)
		return
	}
	oi := sort.Search(len(open), func(j int) bool {
		return open[j].Index() >= captures[0].index
	})
	var ci int
	for ci < len(captures) {
		pacer.Step(poller)
		cIdx := captures[ci].index
		if oi < len(open) && open[oi].Index() < cIdx {
			oi++
			if oi < len(open) && open[oi].Index() < cIdx {
				oi += sort.Search(len(open)-oi, func(j int) bool {
					return open[oi+j].Index() >= cIdx
				})
			}
		}
		if oi >= len(open) || open[oi].Index() != cIdx {
			break
		}
		ou := open[oi]
		for ci < len(captures) && captures[ci].index == cIdx {
			pacer.Step(poller)
			dst[captures[ci].slot] = ou
			ci++
		}
		oi++
	}
	if ci == len(captures) {
		pacer.Flush(poller)
		return
	}
	if oi == len(open) {
		need := len(open) + len(captures) - ci
		if need > cap(open) {
			next := poll.MakeSliceCap[*heap.Upvalue](poller, len(open), max(need, len(open)+len(open)/4))
			poll.Copy(poller, next, open)
			open = next
		}
		for ci < len(captures) {
			pacer.Step(poller)
			cIdx := captures[ci].index
			u := heap.NewOpenUpvalue(&regs[cIdx-base], cIdx)
			open = append(open, u)
			for ci < len(captures) && captures[ci].index == cIdx {
				pacer.Step(poller)
				dst[captures[ci].slot] = u
				ci++
			}
		}
		*openPtr = open
		pacer.Flush(poller)
		return
	}
	merged := poll.MakeSliceCap[*heap.Upvalue](poller, oi, len(open)+len(captures)-ci)
	poll.Copy(poller, merged, open[:oi])
	for oi < len(open) && ci < len(captures) {
		pacer.Step(poller)
		ou := open[oi]
		oIdx := ou.Index()
		cIdx := captures[ci].index
		switch {
		case oIdx < cIdx:
			merged = append(merged, ou)
			oi++
		case oIdx == cIdx:
			merged = append(merged, ou)
			for ci < len(captures) && captures[ci].index == oIdx {
				pacer.Step(poller)
				dst[captures[ci].slot] = ou
				ci++
			}
			oi++
		default:
			u := heap.NewOpenUpvalue(&regs[cIdx-base], cIdx)
			merged = append(merged, u)
			for ci < len(captures) && captures[ci].index == cIdx {
				pacer.Step(poller)
				dst[captures[ci].slot] = u
				ci++
			}
		}
	}
	if oi < len(open) {
		start := len(merged)
		merged = merged[:start+len(open)-oi]
		poll.Copy(poller, merged[start:], open[oi:])
	}
	for ci < len(captures) {
		pacer.Step(poller)
		cIdx := captures[ci].index
		u := heap.NewOpenUpvalue(&regs[cIdx-base], cIdx)
		merged = append(merged, u)
		for ci < len(captures) && captures[ci].index == cIdx {
			pacer.Step(poller)
			dst[captures[ci].slot] = u
			ci++
		}
	}
	*openPtr = merged
	pacer.Flush(poller)
}

// closeUpvals detaches the upvalues that refer to the stack from index from on.
func (ag *agent) closeUpvals(from int) {
	n := len(ag.openUpvals)
	//ekuma:bounded-loop detaches stack open upvalues during frame exit or unwind; cannot interrupt mid-unwind
	for n > 0 && ag.openUpvals[n-1].Index() >= from {
		ag.openUpvals[n-1].Close()
		ag.openUpvals[n-1] = nil
		n--
	}
	ag.openUpvals = ag.openUpvals[:n]
}

// unwind finds the handler for the pending exception, dropping the frames that have none.
// It returns execCatch at a handler, or the completion that left the frame at stop.
func (ag *agent) unwind(stop int) (heap.Value, execStatus) {
	if ag.frames.len() <= stop {
		return heap.Undefined, execThrow
	}
	//ekuma:bounded-loop unwinds frames bounded by maxFrames during exception handling; cannot interrupt mid-unwind
	for {
		n := ag.frames.len() - 1
		fr := ag.frames.at(n)
		pc := int32(fr.pc - 1)
		closing := heap.ValueRawObject(ag.thrown) == closeSignal
		if hi := fr.fp.FindHandler(pc, closing); hi >= 0 {
			h := fr.fp.Handlers[hi]
			// The registers from h.Reg on belong to the scopes the handler leaves,
			// so their captured variables are detached before h.Reg is overwritten.
			if validateExec {
				ag.recordDetached(n, int(h.Reg))
			}
			ag.closeFrameUpvals(fr, int(h.Reg))
			if fr.gen != nil && !closing {
				fr.gen.closeValue = heap.Undefined
			}
			regs := ag.frameRegs(fr)
			regs[h.Reg] = ag.thrown
			if h.Finally && !closing && ag.captureThrowSites {
				regs[h.Reg] = ag.saveException()
			}
			ag.thrown = heap.Undefined
			ag.dropNatives(n)
			fr.pc = int(h.Target)
			if n := int(h.Scopes); n < len(fr.scopes) {
				fr.leaveScopes(n)
			}
			ag.sp = fr.top()
			return heap.Undefined, execCatch
		}
		var closeValue heap.Value
		if fr.gen != nil {
			closeValue = fr.gen.complete()
		} else if len(ag.openUpvals) > 0 {
			ag.closeUpvals(fr.base)
		}
		*fr = frame{}
		ag.frames.pop()
		if n == stop {
			if closing {
				ag.thrown = heap.Undefined
				ag.dropNatives(n)
				return closeValue, execReturn
			}
			return heap.Undefined, execThrow
		}
	}
}

// top returns the first stack index above the registers of the frame.
func (fr *frame) top() int {
	if fr.gen != nil {
		return fr.base
	}
	return fr.base + fr.fp.Nregs() + 1
}

// run executes the top frame until the frame at index stop returns, and returns its value.
// An exception that leaves that frame is thrown to the Go caller. r is the realm of the frame.
func (cx *ExecutionContext) run(stop int, r *heap.RealmPart) heap.Value {
	v, ok := cx.runFrame(stop, r)
	if !ok {
		panic(errThrow)
	}
	return v
}

// runFrame executes the frame at stop, whose realm is r, until it returns, yields, or unwinds with an
// exception. An unwound frame leaves the exception pending and returns false.
// At the depth limit, the frames from stop are dropped and a RangeError is thrown.
func (cx *ExecutionContext) runFrame(stop int, r *heap.RealmPart) (heap.Value, bool) {
	if cx.depth >= limits.MaxEngineDepth {
		cx.unwindTo(stop)
		cx.ThrowRangeError("maximum call stack size exceeded")
	}
	cx.depth++
	// The frames may belong to other realms than the code that started the loop.
	saved, outer := cx.active, cx.callerRealm
	cx.callerRealm = cx.realmPart
	for {
		if r != cx.active.realmPart {
			executionContextOf(r).activate()
		}
		v, st := cx.exec(stop)
		if validateExec {
			cx.leaveChecks()
		}
		if st == execPanic {
			v, st = cx.unwind(stop)
			if heap.PollerInterrupted(&cx.space.Poller) {
				cx.Poll()
			}
			if st == execCatch {
				r = cx.frames.top().fp.Realm()
				continue
			}
		}
		cx.depth--
		cx.callerRealm = outer
		saved.activate()
		return v, st != execThrow
	}
}

// throwReturnError throws in the caller's realm after the constructor at frame n returns.
func (cx *ExecutionContext) throwReturnError(stop, n, pc int, kind ErrorKind, msg string) {
	r := cx.callerRealm
	if n > stop {
		r = cx.frames.at(n - 1).fp.Realm()
	}
	fr := cx.frames.at(n)
	fr.pc = pc
	cx.recordThrow(executionContextOf(r).NewError(kind, msg))
	// The constructor has returned. Unwind from before its handlers.
	fr.pc = 0
	panic(errThrow)
}

// restArray returns the arguments of fr starting at index start as a fresh array.
func (cx *ExecutionContext) restArray(fr *frame, start int) *heap.Object {
	n := min(fr.argc, fr.fp.Nparams())
	extra := cx.extraArgs(fr)
	if start >= n {
		return cx.NewArrayCopy(extra[start-n:])
	}
	args := MakeValues(cx, int64(fr.argc-start))
	Copy(cx, args, cx.frameRegs(fr)[start:n])
	Copy(cx, args[n-start:], extra)
	return cx.NewArray(args)
}

// unbindPlain returns the target and the this value that a call of the bound function f
// passes its arguments to, following bound functions without bound arguments.
func (ag *agent) unbindPlain(f *heap.Object) (*heap.Object, heap.Value) {
	var this heap.Value
	var i int64
	for b := heap.ObjectFn(f).Bound(); b != nil && len(b.Args()) == 0; i, b = i+1, heap.ObjectFn(f).Bound() {
		ag.PollAt(i)
		f, this = b.Target(), b.This()
	}
	if i >= execFastProtoWalkLimit {
		ag.FinishPollAt(i)
	}
	return f, this
}

// unbind returns the function that a tail call of f ends up calling, with its this value and
// the stack index and count of its arguments, for the argc arguments at argBase on the stack.
// It unwraps bound functions, callable proxies (with or without an apply trap), and
// Function.prototype.call, Function.prototype.apply, and Reflect.apply from any realm.
func (cx *ExecutionContext) unbind(f *heap.Object, this heap.Value, argBase, argc int) (*ExecutionContext, *heap.Object, heap.Value, int, int) {
	hops := 0
	var pacer poll.Pacer
	for f != nil && heap.ObjectFn(f) != nil {
		pacer.Step(cx)
		if b := heap.ObjectFn(f).Bound(); b != nil {
			head := f
			boundTotal := 0
			for {
				if k := len(b.Args()); k > MaxCallArgs-boundTotal {
					cx.Run(func() {
						cx.ThrowRangeError("too many arguments")
					})
				} else {
					boundTotal += k
				}
				f, this = b.Target(), b.This()
				if f == nil || heap.ObjectFn(f) == nil {
					break
				}
				b = heap.ObjectFn(f).Bound()
				if b == nil {
					break
				}
				pacer.Step(cx)
			}
			if boundTotal > 0 {
				if argc > MaxCallArgs-boundTotal {
					cx.Run(func() {
						cx.ThrowRangeError("too many arguments")
					})
				}
				dst := max(argBase, cx.sp)
				cx.ensureStackInRealm(dst + argc + boundTotal)
				CopyWithin(cx, cx.stack[dst+boundTotal:dst+boundTotal+argc], cx.stack[argBase:argBase+argc], true)
				pos := boundTotal
				var i int64
				for cur := head; cur != f; i++ {
					cx.PollAt(i)
					cb := heap.ObjectFn(cur).Bound()
					if k := len(cb.Args()); k > 0 {
						pos -= k
						Copy(cx, cx.stack[dst+pos:], cb.Args())
					}
					cur = cb.Target()
				}
				if i >= execFastProtoWalkLimit {
					cx.FinishPollAt(i)
				}
				argBase = dst
				argc += boundTotal
			}
			continue
		}
		if heap.ObjectClass(f) == heap.ClassProxy {
			st := heap.ObjectExtState(f).(*heap.ProxyState)
			if st.Handler() == nil {
				cx.Run(func() {
					cx.throwRevoked("apply")
				})
			}
			if heap.PollerInterrupted(&cx.space.Poller) {
				cx.Poll()
			}
			if hops >= limits.MaxEngineDepth {
				cx.Run(func() {
					cx.ThrowRangeError("maximum call stack size exceeded")
				})
			}
			hops++
			target, handler := st.Target(), st.Handler()
			prevSP := cx.sp
			if argBase+argc > cx.sp {
				cx.ensureStackInRealm(argBase + argc)
				cx.sp = argBase + argc
			}
			var trap *heap.Object
			cx.Run(func() {
				trap = cx.proxyTrap(handler, heap.KeyApply)
			})
			cx.sp = prevSP
			if trap == nil {
				f = target
				continue
			}
			var argArray *heap.Object
			cx.Run(func() {
				argArray = cx.NewArray(cloneValues(cx, cx.stack[argBase:argBase+argc]))
			})
			argBase = cx.sp
			cx.ensureStackInRealm(argBase + 3)
			cx.stack[argBase] = heap.RawObjectValue(target)
			cx.stack[argBase+1] = this
			cx.stack[argBase+2] = heap.RawObjectValue(argArray)
			argc = 3
			f, this = trap, heap.RawObjectValue(handler)
			continue
		}
		info := heap.ObjectFn(f).Info()
		if info == nil || info.Realm() == nil {
			break
		}
		r := info.Realm()
		switch f {
		case heap.RealmIntrinsic(r, heap.IntrinsicFunctionPrototypeCall):
			if !this.IsCallable() {
				break
			}
			if r != cx.realmPart {
				cx = cx.contextOf(r)
			}
			f, this = heap.ValueRawObject(this), heap.Undefined
			if argc > 0 {
				this = cx.stack[argBase]
				argBase++
				argc--
			}
			continue
		case heap.RealmIntrinsic(r, heap.IntrinsicFunctionPrototypeApply):
			if !this.IsCallable() {
				break
			}
			thisArg := heap.Undefined
			if argc > 0 {
				thisArg = cx.stack[argBase]
			}
			var a heap.Value
			hasList := false
			if argc > 1 {
				if a = cx.stack[argBase+1]; !a.IsNullish() {
					if !a.IsObject() {
						break
					}
					hasList = true
				}
			}
			if r != cx.realmPart {
				cx = cx.contextOf(r)
			}
			f, this = heap.ValueRawObject(this), thisArg
			argBase = cx.sp
			if !hasList {
				argc = 0
			} else {
				argc = cx.unpackApplyArgs(r, a, argBase, tailCalleeRegs(f))
			}
			continue
		case heap.RealmIntrinsic(r, heap.IntrinsicReflectApply):
			if argc < 3 {
				break
			}
			target := cx.stack[argBase]
			thisArg := cx.stack[argBase+1]
			a := cx.stack[argBase+2]
			if !target.IsCallable() || !a.IsObject() {
				break
			}
			if r != cx.realmPart {
				cx = cx.contextOf(r)
			}
			f, this = heap.ValueRawObject(target), thisArg
			argBase = cx.sp
			argc = cx.unpackApplyArgs(r, a, argBase, tailCalleeRegs(f))
			continue
		}
		break
	}
	pacer.Flush(cx)
	return cx, f, this, argBase, argc
}

// unpackApplyArgs writes the elements of the object a, evaluated in realm r, onto the stack
// starting at dstBase, reserving extra slots above them, and returns the argument count.
func (cx *ExecutionContext) unpackApplyArgs(r *heap.RealmPart, a heap.Value, dstBase, extra int) int {
	o := heap.ValueRawObject(a)
	if heap.ObjectElementsPlain(o) {
		n := heap.ObjectElemCount(o)
		if n > MaxCallArgs {
			rcx := cx.contextOf(r)
			rcx.Run(func() {
				rcx.ThrowRangeError("too many arguments")
			})
		}
		rcx := cx.contextOf(r)
		rcx.ensureStackInRealm(dstBase + n + extra)
		heap.PollerCopyElementsTo(&cx.space.Poller, cx.stack[dstBase:dstBase+n], o)
		return n
	}
	if !heap.ObjectIsSparse(o) && heap.ObjectHolesAreAbsent(o) && heap.ObjectLength(o) > MaxCallArgs {
		rcx := cx.contextOf(r)
		rcx.Run(func() {
			rcx.ThrowRangeError("too many arguments")
		})
	}
	if ta, n, ok := cx.tailTypedArray(r, a); ok {
		rcx := cx.contextOf(r)
		rcx.ensureStackInRealm(dstBase + n + extra)
		heap.RealmCopyTypedArrayTo(r, cx.stack[dstBase:dstBase+n], ta)
		return n
	}
	return cx.tailArrayLike(r, a, dstBase, extra)
}

// tailCalleeRegs returns the stack slots that replaceFrame needs above the arguments of f.
func tailCalleeRegs(f *heap.Object) int {
	if f == nil || heap.ObjectFn(f) == nil {
		return 0
	}
	c := heap.ObjectFn(f).Code()
	if c == nil || c.IsGenerator() || c.IsAsync() || heap.ObjectFn(f).IsClassConstructor() {
		return 0
	}
	c.Prepare()
	return c.Nregs() + 1
}

// tailTypedArray returns the TypedArray state and length of a in realm r when its elements can
// be copied directly during tail call unwrapping.
func (cx *ExecutionContext) tailTypedArray(r *heap.RealmPart, a heap.Value) (*heap.TypedArray, int, bool) {
	if heap.ObjectClass(heap.ValueRawObject(a)) != heap.ClassTypedArray {
		return nil, 0, false
	}
	rcx := cx.contextOf(r)
	lr := heap.RealmLookup(rcx.realmPart, heap.ValueRawObject(a), rcx.Key(heap.KeyLength))
	if lr.Kind() != heap.LookupSlot {
		return nil, 0, false
	}
	_, getter, _ := heap.RealmReadNamedSlot(rcx.realmPart, heap.ValueRawObject(a), lr.Holder(), lr.Prop(), nil)
	if getter != rcx.Intrinsic(heap.IntrinsicTypedArrayPrototypeLengthGetter) {
		return nil, 0, false
	}
	ta := heap.ObjectExtState(heap.ValueRawObject(a)).(*heap.TypedArray)
	if ta.ElementType().IsBigInt() {
		return nil, 0, false
	}
	n, _ := ta.Length()
	if n > MaxCallArgs {
		rcx.Run(func() {
			rcx.ThrowRangeError("too many arguments")
		})
	}
	if heap.PollerInterrupted(&rcx.space.Poller) {
		rcx.Poll()
	}
	return ta, n, true
}

// tailArrayLike implements CreateListFromArrayLike for an object v in the realm r during
// tail call unwrapping, writing the elements directly into the stack starting at dstBase.
// extra reserves stack space above the arguments for the callee's frame.
func (cx *ExecutionContext) tailArrayLike(r *heap.RealmPart, v heap.Value, dstBase, extra int) int {
	rcx := cx.contextOf(r)
	if prev := rcx.activate(); prev != rcx {
		defer prev.activate()
	}
	n := numconv.ToLength(rcx.ToNumber(rcx.GetV(v, rcx.Key(heap.KeyLength))))
	if n == 0 {
		return 0
	}
	//ekuma:bounded-narrow clamped to MaxCallArgs (1<<24)
	limit := int(min(n, int64(MaxCallArgs)))
	prevSP := cx.sp
	defer func() {
		cx.sp = prevSP
	}()
	reserved := InitialArrayLikeCap(n)
	if ta, ok := heap.ObjectTypedArrayState(heap.ValueRawObject(v)); ok {
		if taLen, ok := ta.Length(); ok && n <= int64(MaxCallArgs) && limit <= taLen {
			reserved = limit
		}
	}
	cx.ensureStack(dstBase + reserved + extra)
	cx.sp = dstBase + reserved
	for i := range limit {
		rcx.PollStep()
		if i == reserved {
			reserved = min(growStackTarget(reserved), limit)
			cx.ensureStack(dstBase + reserved + extra)
			cx.sp = dstBase + reserved
		}
		val := rcx.Index(v, uint32(i))
		cx.stack[dstBase+i] = val
	}
	if n > int64(MaxCallArgs) {
		rcx.ThrowRangeError("too many arguments")
	}
	return limit
}

// replaceFrame pushes a frame of f at start for the argc arguments at argBase on the stack,
// taking the place of a retired tail-calling frame whose result goes to ret. It reports false,
// changing nothing, when f is not an ordinary function written in JavaScript.
func (cx *ExecutionContext) replaceFrame(f *heap.Object, this heap.Value, start, argBase, argc int, ret int32) bool {
	if f == nil || heap.ObjectFn(f) == nil {
		return false
	}
	if c := heap.ObjectFn(f).Code(); c == nil || c.IsGenerator() || c.IsAsync() || heap.ObjectFn(f).IsClassConstructor() {
		return false
	}
	if heap.PollerInterrupted(&cx.space.Poller) {
		cx.Poll()
	}
	end := max(cx.sp, argBase+argc)
	if argBase != start {
		CopyWithin(cx, cx.stack[start:start+argc], cx.stack[argBase:argBase+argc], start > argBase)
	}
	cx.pushFrame(f, this, start, argc, ret, false, nil)
	// Nothing above the new frame is in use any more.
	if cx.sp < end {
		poll.Clear(&cx.Poller, cx.stack[cx.sp:end])
	}
	return true
}

// frameBase returns the stack index of the registers of the running frame.
func (ag *agent) frameBase() int {
	return ag.frames.top().base
}

// reload returns the registers of the running frame, which start at base, after a call that may
// have moved the stack.
func (ag *agent) reload(regs []heap.Value, base int, fp *heap.FuncProto) []heap.Value {
	if validateExec {
		ag.checkActive(fp)
		if base != ag.frameBase() {
			panic("engine: reloading the registers of a frame that is not running")
		}
	}
	if fp.HeapRegs() {
		return regs
	}
	if validateExec {
		ag.holdStack()
	}
	return ag.stack[base : base+len(regs)]
}

// loopHolds reports whether the comparison of the loop jump op, one of [bytecode.OpLoopLt]
// through [bytecode.OpLoopGe], holds for x and y.
func (cx *ExecutionContext) loopHolds(op bytecode.Opcode, x, y heap.Value) bool {
	switch op {
	case bytecode.OpLoopLt:
		return cx.compare(x, y, true) == heap.CmpLess
	case bytecode.OpLoopLe:
		c := cx.compare(y, x, false)
		return c == heap.CmpGreater || c == heap.CmpEqual
	case bytecode.OpLoopGt:
		return cx.compare(y, x, false) == heap.CmpLess
	default:
		c := cx.compare(x, y, true)
		return c == heap.CmpGreater || c == heap.CmpEqual
	}
}

// loopHoldsK reports whether the comparison of the loop jump op, one of [bytecode.OpLoopLtK]
// through [bytecode.OpLoopGeK], holds for x and the number k.
func (cx *ExecutionContext) loopHoldsK(op bytecode.Opcode, x, k heap.Value) bool {
	if !x.IsNumber() {
		x = cx.ToNumeric(cx.ToPrimitive(x, HintNumber))
		if !x.IsNumber() {
			c := cx.compareBigIntMixed(x, k)
			switch op {
			case bytecode.OpLoopLtK:
				return c == heap.CmpLess
			case bytecode.OpLoopLeK:
				return c == heap.CmpLess || c == heap.CmpEqual
			case bytecode.OpLoopGtK:
				return c == heap.CmpGreater
			default:
				return c == heap.CmpGreater || c == heap.CmpEqual
			}
		}
	}
	switch op {
	case bytecode.OpLoopLtK:
		return x.Number() < k.Number()
	case bytecode.OpLoopLeK:
		return x.Number() <= k.Number()
	case bytecode.OpLoopGtK:
		return x.Number() > k.Number()
	default:
		return x.Number() >= k.Number()
	}
}

// loopHoldsP reports whether the comparison of the loop jump op, one of [bytecode.OpLoopSEqP]
// through [bytecode.OpLoopNotNullish], holds for x and the operand c.
func (ag *agent) loopHoldsP(op bytecode.Opcode, x heap.Value, c int32) bool {
	switch op {
	case bytecode.OpLoopSEqP:
		return heap.ValueRawObject(x) == primObjects[c]
	case bytecode.OpLoopSNeP:
		return heap.ValueRawObject(x) != primObjects[c]
	case bytecode.OpLoopNullish:
		return x.IsNullish() || c != 0 && heap.ValueIsHTMLDDA(x)
	default:
		return !x.IsNullish() && (c == 0 || !heap.ValueIsHTMLDDA(x))
	}
}
