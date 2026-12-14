// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"math"
	"math/bits"
	"slices"
	"sort"
	"strconv"
	"sync"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/quiet"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// frame is the activation of a function written in JavaScript.
// Unused frames have zero values for newTarget, gen, scopes, and isNew. The ordinary call path
// leaves those fields alone. It may leave the other fields behind when popping a frame.
type frame struct {
	fp *storage.FuncProto
	cl *storage.Object
	pc int

	// base is the stack index of register 0. For a generator, whose registers are not on the stack,
	// it is the stack index from which the frame may place the arguments of its calls.
	base int

	this storage.Value

	// ret is the register of the calling frame that receives the result.
	ret int32

	// isNew is set when the function was called as a constructor that creates its own this.
	isNew bool

	// plainReturn permits a fast pop in the caller's realm. The frame has no generator state,
	// has opened no dynamic scopes, creates its own this if it constructs, and has code shorter
	// than storage.PollReturnCodeLen.
	plainReturn bool

	argc int

	// extraBase is the stack index of the arguments beyond the parameters, which stay below
	// the registers when the function needs them, and -1 otherwise.
	extraBase int

	newTarget *storage.Object

	// gen is the generator that the frame is an activation of.
	gen *generator

	_ framePad

	// scopes are the dynamic scopes that with statements open and those that hold the variables
	// of non-strict direct evals, innermost last.
	scopes []*storage.Object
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
func (fr *frame) pushScope(o *storage.Object) {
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
	for len(fr.scopes) > n {
		fr.scopes = storage.WithoutLast(fr.scopes)
	}
}

// thrownErrorKinds maps the error kinds of OpThrowError to [ErrorKind] values.
var thrownErrorKinds = [...]ErrorKind{
	bytecode.ThrowTypeError:      ErrorKindType,
	bytecode.ThrowReferenceError: ErrorKindReference,
}

// primObjects maps the values that OpJumpNotSEqP compares with to their o.
var primObjects = [...]*storage.Object{
	bytecode.PrimUndefined: nil,
	bytecode.PrimNull:      storage.Null.RawObject(),
	bytecode.PrimFalse:     storage.False.RawObject(),
	bytecode.PrimTrue:      storage.True.RawObject(),
}

// maxFrames is the call depth at which a RangeError is thrown.
const maxFrames = 10000

// MaxCallArgs is the maximum number of arguments passed to a call before a RangeError is thrown.
const MaxCallArgs = 1 << 24

var tdzObject = storage.NewMarker(nil)

// tdz is the content of a binding that is not initialized yet.
var tdz = storage.RawObjectValue(tdzObject)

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

func (ag *agent) ensureStack(n int) {
	if n >= 0 && n <= len(ag.stack)-stackHeadroom {
		ag.stackHigh = max(ag.stackHigh, n)
		if validateExec {
			ag.moveStack()
		}
		return
	}
	ag.growStack(n)
	ag.stackHigh = max(ag.stackHigh, n)
}

// growStack replaces the stack with a larger one that has room for n values and the headroom.
func (ag *agent) growStack(n int) {
	limit := ag.maxStackSlots
	if limit <= 0 {
		limit = defaultMaxStackSlots
	}
	if n < 0 || n > limit-stackHeadroom {
		ag.active.ThrowRangeError("maximum call stack size exceeded")
	}
	var s []storage.Value
	if len(ag.stack) == 0 && n+stackHeadroom <= initialStackSize {
		s = takeIdleStack()
	}
	if s == nil {
		size := min(max(n+stackHeadroom, len(ag.stack)*2, initialStackSize), limit)
		if size > poll.Interval/16 {
			ag.Poll()
		}
		s = make([]storage.Value, size)
		storage.Copy(&ag.Poller, s, ag.stack)
	}
	if validateExec {
		ag.abandonStack()
	}
	ag.stack = s
	// The open upvalues point into the old stack.
	for _, u := range ag.openUpvals {
		u.Relocate(&s[u.Index()])
	}
}

// idleStacks holds the stacks of initialStackSize slots that agents have given up, all cleared.
var idleStacks sync.Pool

// takeIdleStack returns a stack of initialStackSize cleared slots that an agent has given up, or
// nil if there is none.
func takeIdleStack() []storage.Value {
	s, ok := idleStacks.Get().(*[initialStackSize]storage.Value)
	if !ok {
		return nil
	}
	if validateExec {
		checkClearedStack(s[:])
	}
	return s[:]
}

// putIdleStack gives up the stack s of initialStackSize cleared slots for any agent to take.
func putIdleStack(s []storage.Value) {
	if validateExec {
		checkClearedStack(s)
	}
	idleStacks.Put((*[initialStackSize]storage.Value)(s))
}

// maxIdleStack is the number of stack slots that the stack keeps between calls into the engine.
const maxIdleStack = 1 << 16

// maxIdleFrames is the largest capacity of ag.frames and ag.natives kept when idle.
const maxIdleFrames = 256

// releaseStack gives up the stack when nothing uses it and it has initialStackSize slots.
// Otherwise, it moves the values in use to a smaller stack, of at least initialStackSize slots,
// when the stack is larger than maxIdleStack.
func (ag *agent) releaseStack() {
	if ag.sp == 0 && len(ag.openUpvals) == 0 && len(ag.stack) == initialStackSize {
		// clearStale has cleared the stack.
		putIdleStack(ag.stack)
		ag.stack = nil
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
		ag.stackHigh = 0
		return
	}
	s := make([]storage.Value, max(ag.sp+stackHeadroom, initialStackSize))
	copy(s, ag.stack[:ag.sp])
	if validateExec {
		ag.abandonStack()
	}
	ag.stack = s
	ag.stackHigh = ag.sp
	// The open upvalues point into the old stack.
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
		clear(ag.stack[ag.sp:min(ag.stackHigh+stackHeadroom, len(ag.stack))])
		ag.stackHigh = ag.sp
	}
	n := len(ag.frames)
	if n == 0 && cap(ag.frames) > maxIdleFrames {
		ag.frames = nil
		ag.framesHigh = 0
	} else {
		clear(ag.frames[n:min(ag.framesHigh, cap(ag.frames))])
		ag.framesHigh = n
	}
	if len(ag.natives) == 0 && cap(ag.natives) > maxIdleFrames {
		ag.natives = nil
	}
}

// appendFrame appends a frame whose fields the caller must initialize. The frames have room for
// at most maxFrames, which the caller does not exceed.
func (ag *agent) appendFrame() *frame {
	n := len(ag.frames)
	if n == cap(ag.frames) {
		frames := make([]frame, n+1, max(min(2*n, maxFrames), n+1))
		copy(frames, ag.frames)
		ag.frames = frames
	} else {
		ag.frames = ag.frames[:n+1]
	}
	ag.framesHigh = max(ag.framesHigh, len(ag.frames))
	return &ag.frames[n]
}

// pushFrame starts the activation of the closure f, whose argc arguments are already at base.
// It returns the stack index of register 0 of the new frame.
func (ag *agent) pushFrame(f *storage.Object, this storage.Value, base, argc int, ret int32, isNew bool, newTarget *storage.Object) int {
	// execFast builds the same frame inline. So do two cases in exec: OpApplyFwd, when the
	// callee needs no surplus arguments, and OpNew, for a constructor and for the constructor
	// that it forwards its arguments to.
	fp := f.Fn().Code()
	fp.Prepare()
	extraBase := -1
	if argc > fp.Nparams() && fp.NeedsExtra() {
		// The surplus arguments stay where they are, and the registers start above them.
		extraBase = base + fp.Nparams()
		newBase := base + argc
		ag.ensureStack(newBase + fp.Nregs() + 1)
		// The parameters move above the surplus arguments, so the two places do not overlap.
		stack := ag.stack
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
	fr := ag.appendFrame()
	fr.fp, fr.cl, fr.this, fr.newTarget, fr.gen, fr.scopes = fp, f, this, newTarget, nil, nil
	fr.pc, fr.base, fr.ret, fr.isNew, fr.argc, fr.extraBase = 0, base, ret, isNew, argc, extraBase
	n := len(ag.frames) - 1
	fr.plainReturn = n > 0 && (isNew || newTarget == nil) && ag.frames[n-1].fp.Realm() == fp.Realm() && fp.PlainReturn()
	ag.sp = base + fp.Nregs() + 1
	return base
}

func clearFrameRegs(regs []storage.Value, first, end int) {
	for j := first; j < end; j++ {
		if !regs[j].IsUndefined() {
			regs[j] = storage.Value{}
		}
	}
}

// frameRegs returns fr's registers, including the slot for discarded results.
// The slice is only valid until stack growth or reentry.
func (ag *agent) frameRegs(fr *frame) []storage.Value {
	return slices.Clip(fr.registers(ag.stack))
}

// placeCallArgs returns the stack index of the argc outgoing arguments starting at firstReg.
// The caller's register slice stays valid.
func (ag *agent) placeCallArgs(firstReg, argc int) int {
	fr := &ag.frames[len(ag.frames)-1]
	if fr.gen == nil {
		return fr.base + firstReg
	}
	base := fr.base
	ag.ensureStack(base + argc)
	storage.Copy(&ag.Poller, ag.stack[base:], slices.Clip(fr.gen.regs)[firstReg:firstReg+argc])
	return base
}

// placeSpreadArgs copies the arguments in o onto the stack.
func (ag *agent) placeSpreadArgs(cx *ExecutionContext, o *storage.Object, base, pc int) int {
	ag.frames[len(ag.frames)-1].pc = pc
	argc := o.ElemCount()
	if argc > MaxCallArgs {
		cx.ThrowRangeError("too many arguments")
	}
	ag.ensureStack(base + argc)
	ag.CopyElementsTo(ag.stack[base:base+argc], o)
	return argc
}

// registers returns the registers of fr given its agent's stack.
func (fr *frame) registers(stack []storage.Value) []storage.Value {
	// Keep the storage selection small enough to inline in exec.
	if fr.gen != nil {
		return fr.gen.regs
	}
	return stack[fr.base:][:fr.fp.Nregs()+1]
}

// captureRegister returns the shared upvalue for a register of fr.
func (ag *agent) captureRegister(fr *frame, index int) *storage.Upvalue {
	if fr.gen != nil {
		return fr.gen.findUpval(index)
	}
	return ag.findUpval(fr.base + index)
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
func (ag *agent) extraArgs(fr *frame) []storage.Value {
	if fr.gen != nil {
		return fr.gen.extra
	}
	if fr.extraBase < 0 {
		return nil
	}
	return ag.stack[fr.extraBase : fr.extraBase+fr.argc-fr.fp.Nparams()]
}

// findUpval returns the upvalue for the stack slot index.
func (ag *agent) findUpval(index int) *storage.Upvalue {
	i := len(ag.openUpvals)
	const tail = 4
	if i > 2*tail && ag.openUpvals[i-tail].Index() > index {
		// Every slot in the tail is above index.
		i = sort.Search(i-tail, func(j int) bool {
			return ag.openUpvals[j].Index() > index
		})
	} else {
		for i > 0 && ag.openUpvals[i-1].Index() > index {
			i--
		}
	}
	if i > 0 && ag.openUpvals[i-1].Index() == index {
		return ag.openUpvals[i-1]
	}
	u := storage.NewOpenUpvalue(&ag.stack[index], index)
	if len(ag.openUpvals)-i > storage.PollChunk {
		next := make([]*storage.Upvalue, len(ag.openUpvals)+1)
		storage.Copy(&ag.Poller, next, ag.openUpvals[:i])
		next[i] = u
		storage.Copy(&ag.Poller, next[i+1:], ag.openUpvals[i:])
		ag.openUpvals = next
		return u
	}
	ag.openUpvals = append(ag.openUpvals, nil)
	copy(ag.openUpvals[i+1:], ag.openUpvals[i:])
	ag.openUpvals[i] = u
	return u
}

// closeUpvals detaches the upvalues that refer to the stack from index from on.
func (ag *agent) closeUpvals(from int) {
	n := len(ag.openUpvals)
	for n > 0 && ag.openUpvals[n-1].Index() >= from {
		ag.openUpvals[n-1].Close()
		ag.openUpvals[n-1] = nil
		n--
	}
	ag.openUpvals = ag.openUpvals[:n]
}

// unwind finds the handler for the pending exception, dropping the frames that have none.
// It returns execCatch at a handler, or the completion that left the frame at stop.
func (ag *agent) unwind(stop int) (storage.Value, execStatus) {
	if len(ag.frames) <= stop {
		return storage.Undefined, execThrow
	}
	for {
		n := len(ag.frames) - 1
		fr := &ag.frames[n]
		pc := int32(fr.pc - 1)
		closing := ag.thrown.RawObject() == closeSignal
		for _, h := range fr.fp.Handlers {
			if pc < h.Start || pc >= h.End || (closing && !h.Finally) {
				continue
			}
			// The registers from h.Reg on belong to the scopes the handler leaves,
			// so their captured variables are detached before h.Reg is overwritten.
			ag.closeFrameUpvals(fr, int(h.Reg))
			regs := ag.frameRegs(fr)
			regs[h.Reg] = ag.thrown
			if h.Finally && !closing && ag.captureThrowSites {
				regs[h.Reg] = ag.saveException()
			}
			ag.thrown = storage.Undefined
			ag.dropNatives(n)
			fr.pc = int(h.Target)
			if n := int(h.Scopes); n < len(fr.scopes) {
				fr.leaveScopes(n)
			}
			ag.sp = fr.top()
			return storage.Undefined, execCatch
		}
		var closeValue storage.Value
		if fr.gen != nil {
			closeValue = fr.gen.complete()
		} else if len(ag.openUpvals) > 0 {
			ag.closeUpvals(fr.base)
		}
		*fr = frame{}
		ag.frames = ag.frames[:n]
		if n == stop {
			if closing {
				ag.thrown = storage.Undefined
				ag.dropNatives(n)
				return closeValue, execReturn
			}
			return storage.Undefined, execThrow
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
func (cx *ExecutionContext) run(stop int, r *storage.RealmPart) storage.Value {
	v, ok := cx.runFrame(stop, r)
	if !ok {
		panic(errThrow)
	}
	return v
}

// runFrame executes the frame at stop, whose realm is r, until it returns, yields, or unwinds with an
// exception. An unwound frame leaves the exception pending and returns false.
// At the depth limit, the frames from stop are dropped and a RangeError is thrown.
func (cx *ExecutionContext) runFrame(stop int, r *storage.RealmPart) (storage.Value, bool) {
	if cx.depth >= maxDepth {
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
			if st == execCatch {
				r = cx.frames[len(cx.frames)-1].fp.Realm()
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
		r = cx.frames[n-1].fp.Realm()
	}
	cx.frames[n].pc = pc
	cx.recordThrow(executionContextOf(r).NewError(kind, msg))
	// The constructor has returned. Unwind from before its handlers.
	cx.frames[n].pc = 0
	panic(errThrow)
}

// restArray returns the arguments of fr starting at index start as a fresh array.
func (cx *ExecutionContext) restArray(fr *frame, start int) *storage.Object {
	n := min(fr.argc, fr.fp.Nparams())
	extra := cx.extraArgs(fr)
	if start >= n {
		return cx.NewArrayCopy(extra[start-n:])
	}
	args := MakeValuesCap(cx, int64(fr.argc-start))
	args = append(args, cx.frameRegs(fr)[start:n]...)
	args = append(args, extra...)
	return cx.NewArray(args)
}

// execFast returns the PC after the pending instruction and the state of its frame.
//
//go:noinline
func (ag *agent) execFast(stop int, fp *storage.FuncProto, pc int, regs []storage.Value) (*storage.FuncProto, int, []storage.Value) {
	code := fp.Code()
	for {
		if validateExec {
			ag.checkStep(fp, pc, slices.Clip(regs))
		}
		i := &code[pc]
		pc++
		switch i.Op {
		case bytecode.OpLoadK:
			regs[i.A] = fp.Consts()[i.B]
			continue
		case bytecode.OpLoadInt:
			storage.SetNumber(&regs[i.A], float64(i.B))
			continue
		case bytecode.OpLoadUndef:
			regs[i.A] = storage.Value{}
			continue
		case bytecode.OpLoadNull:
			regs[i.A] = storage.Null
			continue
		case bytecode.OpLoadTrue:
			regs[i.A] = storage.True
			continue
		case bytecode.OpLoadFalse:
			regs[i.A] = storage.False
			continue
		case bytecode.OpLoadTDZ:
			regs[i.A] = tdz
			continue
		case bytecode.OpMove:
			regs[i.A] = regs[i.B]
			continue
		case bytecode.OpSeal:
			if o := regs[i.A].RawObject(); o != nil && (o.Kind() == storage.KindString || o.Kind() == storage.KindBigInt) && o.IsExclusive() {
				o.Share()
			}
			continue
		case bytecode.OpRequireCoercible:
			if !regs[i.A].IsNullish() {
				continue
			}
		case bytecode.OpToPropertyKey:
			v := regs[i.B]
			if !v.IsUndefined() && (v.RawObject().Kind() == storage.KindString || v.RawObject().Kind() == storage.KindSymbol) || v.IsNumber() && i.C >= 0 && float64(uint32(v.Number())) == v.Number() {
				regs[i.A] = v
				continue
			}
		case bytecode.OpGetGlobal, bytecode.OpGetGlobalOrUndef:
			c := &fp.Globals()[i.C]
			if h := c.Holder(); h != nil && h.Shape() == c.Shape() {
				if validateExec {
					ag.active.checkGlobalHit(fp, pc-1, fp.Keys()[i.B], c, false)
				}
				regs[i.A] = *c.Ref()
				if i.FuseNext {
					goto addLoaded
				}
				continue
			}
		case bytecode.OpSetGlobal, bytecode.OpPutGlobal:
			// Only setGlobal fills the cache of an assignment. A cached binding also resolves
			// the reference of OpPutGlobal.
			c := &fp.Globals()[i.C]
			if h := c.Holder(); h != nil && h.Shape() == c.Shape() {
				if validateExec {
					ag.active.checkGlobalHit(fp, pc-1, fp.Keys()[i.B], c, true)
				}
				*c.Ref() = regs[i.A]
				continue
			}
		case bytecode.OpGetUpval:
			regs[i.A] = ag.frames[len(ag.frames)-1].cl.Fn().Upvals()[i.B].Get()
			continue
		case bytecode.OpSetUpval:
			ag.frames[len(ag.frames)-1].cl.Fn().Upvals()[i.B].Set(regs[i.A])
			continue
		case bytecode.OpIncUpval:
			if p := ag.frames[len(ag.frames)-1].cl.Fn().Upvals()[i.A].Ref(); p.IsNumber() {
				p.UpdateNumber(p.Number() + 1)
				if i.FuseNext {
					goto loopStep
				}
				continue
			}
		case bytecode.OpDecUpval:
			if p := ag.frames[len(ag.frames)-1].cl.Fn().Upvals()[i.A].Ref(); p.IsNumber() {
				p.UpdateNumber(p.Number() - 1)
				if i.FuseNext {
					goto loopStep
				}
				continue
			}
		case bytecode.OpCopyPropToGlobal:
			g := &fp.Globals()[code[i.C-1].C]
			if h := g.Holder(); h == nil || h.Shape() != g.Shape() {
				break
			}
			if validateExec {
				ag.active.checkGlobalHit(fp, int(i.C-1), fp.Keys()[code[i.C-1].B], g, true)
			}
			regs[i.A] = storage.Value{}
			c := &fp.Caches()[code[pc].C]
			o := regs[i.B].RawObject()
			if o == nil || c.Shape() != o.Shape() {
				continue
			}
			if c.Kind() == storage.CacheOwnGetter || c.Kind() == storage.CacheGetter {
				// The binding is resolved. Dispatch the read with its own call site.
				pc++
				break
			}
			var v storage.Value
			switch c.Kind() {
			case storage.CacheOwn:
				v = o.Raw().Slot(int(c.Slot()))
			case storage.CacheProto:
				if c.Epoch() != ag.ProtoEpoch() {
					continue
				}
				v = *c.Ref()
			default:
				continue
			}
			if validateExec {
				ag.active.checkEntryRead(fp, pc, regs[i.B], o, fp.Keys()[code[pc].C], c.First())
			}
			regs[i.A+1] = v
			*g.Ref() = v
			pc = int(i.C)
			continue
		case bytecode.OpResolveGlobal:
			c := &fp.Globals()[i.C]
			if h := c.Holder(); h == nil || h.Shape() != c.Shape() {
				break
			}
			if validateExec {
				ag.active.checkGlobalExists(fp, pc-1, fp.Keys()[i.B], c)
			}
			regs[i.A] = storage.Value{}
			// A named read may supply the value of the assignment.
			if n := &code[pc]; n.Op == bytecode.OpGetProp {
				c := &fp.Caches()[n.C]
				if o := regs[n.B].RawObject(); o != nil && c.Kind() == storage.CacheOwn && c.Shape() == o.Shape() {
					if validateExec {
						ag.active.checkEntryRead(fp, pc, regs[n.B], o, fp.Keys()[n.C], c.First())
					}
					regs[n.A] = o.Raw().Slot(int(c.Slot()))
					pc++
				}
			}
			continue
		case bytecode.OpGetProp:
			// The destination, cache, and fusion flag are read first, so that the instruction
			// need not stay in registers across the tests of the cache.
			if a, c, fuse, o := i.A, &fp.Caches()[i.C], i.FuseNext, regs[i.B].RawObject(); o != nil {
			getProp:
				{
					e := c.First()
					if o.Shape() != e.Shape() {
						e = c.Second()
						if o.Shape() != e.Shape() {
							goto getPropPoly
						}
					}
				getPropHit:
					if e.Kind() != storage.CacheOwn {
						if e.Kind() != storage.CacheProto || e.Epoch() != ag.ProtoEpoch() {
							goto getPropMiss
						}
						if validateExec {
							cur := &code[pc-1]
							ag.active.checkEntryRead(fp, pc-1, regs[cur.B], o, fp.Keys()[cur.C], e)
						}
						regs[a] = *e.Ref()
						if fuse {
							goto addLoaded
						}
						continue
					}
					if validateExec {
						cur := &code[pc-1]
						ag.active.checkEntryRead(fp, pc-1, regs[cur.B], o, fp.Keys()[cur.C], e)
					}
					regs[a] = o.Raw().Slot(int(e.Slot()))
					if fuse {
						goto addLoaded
					}
					continue
				getPropPoly:
					if p := c.Overflow(); p != nil {
						if e = p.Entry(o.Shape()); e != nil {
							goto getPropHit
						}
					}
					goto getPropMiss
				}
			getPropMiss:
				// A number reads through the caches as Number.prototype, whose shape they hold.
				if o.IsNumber() {
					o = ag.active.realm.Intrinsic(storage.IntrinsicNumberPrototype)
					goto getProp
				}
			}
		case bytecode.OpGetPropChain:
			if a, c, o := i.A, &fp.Caches()[i.C], regs[i.B].RawObject(); o != nil {
			getPropChain:
				{
					var w storage.Value
					e := c.First()
					if o.Shape() != e.Shape() {
						e = c.Second()
						if o.Shape() != e.Shape() {
							goto getPropChainPoly
						}
					}
				getPropChainHit:
					if e.Kind() != storage.CacheOwn {
						if e.Kind() != storage.CacheProto || e.Epoch() != ag.ProtoEpoch() {
							goto getPropChainMiss
						}
						w = *e.Ref()
					} else {
						w = o.Raw().Slot(int(e.Slot()))
					}
					if validateExec {
						cur := &code[pc-1]
						ag.active.checkEntryRead(fp, pc-1, regs[cur.B], o, fp.Keys()[cur.C], e)
					}
					regs[a] = w
					// Consume the next named read of w if its cache supplies a data property.
					// The next instruction reads a number on its own.
					if o := w.RawObject(); o != nil {
						n := &code[pc]
						c := &fp.Caches()[n.C]
						e := c.First()
						if o.Shape() != e.Shape() {
							e = c.Second()
							if o.Shape() != e.Shape() {
								continue
							}
						}
						if e.Kind() != storage.CacheOwn {
							if e.Kind() != storage.CacheProto || e.Epoch() != ag.ProtoEpoch() {
								continue
							}
							if validateExec {
								ag.active.checkEntryRead(fp, pc, w, o, fp.Keys()[n.C], e)
							}
							regs[n.A] = *e.Ref()
						} else {
							if validateExec {
								ag.active.checkEntryRead(fp, pc, w, o, fp.Keys()[n.C], e)
							}
							regs[n.A] = o.Raw().Slot(int(e.Slot()))
						}
						pc++
					}
					continue
				getPropChainPoly:
					if p := c.Overflow(); p != nil {
						if e = p.Entry(o.Shape()); e != nil {
							goto getPropChainHit
						}
					}
				}
			getPropChainMiss:
				if o.IsNumber() {
					o = ag.active.realm.Intrinsic(storage.IntrinsicNumberPrototype)
					goto getPropChain
				}
			}
		case bytecode.OpSetProp:
			if keyIdx, rhsReg, o := i.B, i.C, regs[i.A].RawObject(); o != nil {
				c := &fp.Caches()[keyIdx]
				e := c.First()
				if o.Shape() != e.Shape() {
					e = c.Second()
					if o.Shape() != e.Shape() {
						p := c.Overflow()
						if p != nil {
							e = p.Entry(o.Shape())
						}
						if p == nil || e == nil {
							if o.Kind() == storage.KindArray && o.AllowsDirectElementChanges() && fp.Keys()[keyIdx] == ag.Key(storage.KeyLength) {
								if v := regs[rhsReg]; v.IsNumber() {
									if n := uint32(v.Number()); float64(n) == v.Number() && n <= o.Length() {
										if o.Raw().IsPacked() {
											count := o.Raw().NumCount()
											if uint(n) >= uint(count) {
												o.Raw().SetLength(n)
												continue
											}
											if o.Raw().Ext() == nil && !o.Raw().ElemsShared() && count-int(n) < storage.PollChunk &&
												!storage.ElemsStorageOversized(int(n), o.Raw().NumRoom()) {
												if o.Raw().IsPackedInts() {
													o.Raw().ExtendInts(int(n))
												} else {
													o.Raw().ExtendNums(int(n))
												}
												o.Raw().SetLength(n)
												continue
											}
										} else if room := o.Raw().BoxedElemRoom(); room != 0 {
											count := o.Raw().BoxedElemCount()
											if uint(n) >= uint(count) {
												o.Raw().SetLength(n)
												continue
											}
											if count-int(n) < storage.PollChunk && o.Raw().Ext() == nil && !o.Raw().ElemsShared() &&
												!storage.ElemsStorageOversized(int(n), room) {
												for j := int(n); j < count; j++ {
													if e := o.Raw().Elem(j); !e.IsNumber() && !e.IsHole() {
														o.Raw().SetElem(j, storage.Value{})
													}
												}
												o.Raw().ExtendElems(int(n))
												o.Raw().SetLength(n)
												continue
											}
										}
									}
								}
							}
							break
						}
					}
				}
				if e.Kind() == storage.CacheOwn {
					if validateExec {
						ag.active.checkStoreHit(fp, pc-1, regs[code[pc-1].A], fp.Keys()[keyIdx], o, e.Slot())
					}
					o.Raw().SetSlot(int(e.Slot()), regs[rhsReg])
					continue
				}
				if e.Kind() == storage.CacheAdd && o.HasProperties() && o.Kind() != storage.KindArray && e.Epoch() == ag.ProtoEpoch() && !o.IsProto() {
					if n := o.Raw().SlotCount(); n < o.Raw().SlotRoom() {
						if validateExec {
							ag.active.checkAddHit(fp, pc-1, o, fp.Keys()[keyIdx], e.Next())
						}
						o.Raw().SetShape(e.Next())
						o.Raw().ExtendSlots(n + 1)
						o.Raw().SetSlot(n, regs[rhsReg])
						continue
					}
				}
			}
		case bytecode.OpGetArgsLength:
			// The argument count, while the arguments object is not materialized. Once it is,
			// the length of the object, as in OpGetLength.
			if a, fuse := &regs[i.A], i.FuseNext; regs[i.B].IsUndefined() {
				storage.SetNumber(a, float64(ag.frames[len(ag.frames)-1].argc))
				if fuse {
					goto addLoaded
				}
				continue
			}
			fallthrough
		case bytecode.OpGetLength:
			// The destination, cache, and fusion flag are read first, so that the instruction
			// need not stay in registers across the tests, as in OpGetProp.
			a, b, c, fuse := i.A, i.B, &fp.Caches()[i.C], i.FuseNext
			if o := regs[b].RawObject(); o != nil {
				if o.Kind() == storage.KindArray {
					if validateExec {
						ag.active.checkLengthHit(fp, pc-1, regs[b], float64(o.Length()))
					}
					storage.SetNumber(&regs[a], float64(o.Length()))
					if fuse {
						goto addLoaded
					}
					continue
				}
				if o.Kind() == storage.KindString {
					// The packed payload of a short string can establish ASCII without consulting
					// the sentinel's flags, which do not describe any particular string.
					length := len(o.RawString())
					if o.IsKnownASCII() ||
						length <= shortstrings.MaxBytes && shortstrings.IsASCII(regs[b].ShortStringBits()) {
						if validateExec {
							ag.active.checkLengthHit(fp, pc-1, regs[b], float64(length))
						}
						storage.SetNumber(&regs[a], float64(length))
						if fuse {
							goto addLoaded
						}
						continue
					}
				}
				// The length of a fixed-length typed array in the bounds of its buffer, when the
				// cache says that the length is the original getter, as in getNamed. The data of a
				// shared or detached buffer is empty, so only an empty view of one passes the
				// bounds check.
				if t, ok := o.Raw().Ext().(*storage.TypedArray); ok && !t.IsLengthTracking() && t.ByteOffset()+t.FixedLength()*t.ElementType().Size() <= len(t.ArrayBuffer().Bytes()) {
					if o.Shape() == c.Shape() && c.Kind() == storage.CacheGetter && c.Epoch() == ag.ProtoEpoch() && c.Holder() == ag.active.realm.Intrinsic(storage.IntrinsicTypedArrayPrototypeLengthGetter) {
						if validateExec {
							ag.active.checkTypedArrayLengthHit(fp, pc-1, regs[b], float64(t.FixedLength()))
						}
						storage.SetNumber(&regs[a], float64(t.FixedLength()))
						if fuse {
							goto addLoaded
						}
						continue
					}
				}
				// A length data property that the cache locates, as in OpGetProp.
				e := c.First()
				if o.Shape() != e.Shape() {
					e = c.Second()
				}
				if o.Shape() == e.Shape() {
					if e.Kind() == storage.CacheOwn {
						if validateExec {
							ag.active.checkEntryRead(fp, pc-1, regs[b], o, ag.Key(storage.KeyLength), e)
						}
						regs[a] = o.Raw().Slot(int(e.Slot()))
						if fuse {
							goto addLoaded
						}
						continue
					}
					if e.Kind() == storage.CacheProto && e.Epoch() == ag.ProtoEpoch() {
						if validateExec {
							ag.active.checkEntryRead(fp, pc-1, regs[b], o, ag.Key(storage.KeyLength), e)
						}
						regs[a] = *e.Ref()
						if fuse {
							goto addLoaded
						}
						continue
					}
				}
			}
		case bytecode.OpGetIndex:
			a, fuse, fuse3, v, k := i.A, i.FuseNext, i.FuseCompound, regs[i.B], regs[i.C]
			if o := v.RawObject(); o != nil && k.IsNumber() {
				j := int(k.Number())
				if float64(j) != k.Number() {
					break
				}
				if o.Raw().IsPacked() {
					if o.Raw().IsPackedNums() {
						if nums := o.Raw().Nums(); uint(j) < uint(len(nums)) {
							if !fuse3 || o.Raw().ElemsShared() {
								val := nums[j]
								if fuse && !fuse3 {
									n := &code[pc]
									if n.Op == bytecode.OpAdd {
										other := n.B
										if other == a {
											other = n.C
										}
										if other != a {
											if y := regs[other]; y.IsNumber() {
												storage.SetNumber(&regs[a], val)
												if validateExec {
													ag.checkStep(fp, pc, slices.Clip(regs))
												}
												regs[n.A].UpdateNumber(y.Number() + val)
												pc++
												continue
											}
										}
									} else if numconv.InInt64Range(val) {
										if n.A != a {
											storage.SetNumber(&regs[a], val)
										}
										iv := int32(int64(val))
										if n.Op == bytecode.OpBitAndK {
											storage.SetNumber(&regs[n.A], float64(iv&n.C))
										} else {
											storage.SetNumber(&regs[n.A], float64(iv>>(uint32(n.C)&31)))
										}
										pc++
										continue
									}
								}
								storage.SetNumber(&regs[a], val)
								continue
							}
							n := &code[pc]
							x := nums[j]
							var dy float64
							if n.Op == bytecode.OpAdd {
								y := regs[n.C]
								if !y.IsNumber() {
									storage.SetNumber(&regs[a], x)
									continue
								}
								dy = y.Number()
							} else if n.Op == bytecode.OpSub {
								y := regs[n.C]
								if !y.IsNumber() {
									storage.SetNumber(&regs[a], x)
									continue
								}
								dy = -y.Number()
							} else if n.Op == bytecode.OpAddK {
								dy = fp.Consts()[n.C].Number()
							} else if n.Op == bytecode.OpSubK {
								dy = -fp.Consts()[n.C].Number()
							} else if n.Op == bytecode.OpInc {
								dy = 1
							} else {
								dy = -1
							}
							res := x + dy
							if n.A != a {
								storage.SetNumber(&regs[a], x)
							}
							storage.SetNumber(&regs[n.A], res)
							o.Raw().SetNum(j, res)
							pc += 2
							continue
						}
					} else if ints := o.Raw().Ints(); uint(j) < uint(len(ints)) {
						iv := ints[j]
						if !fuse3 && fuse {
							n := &code[pc]
							switch n.Op {
							case bytecode.OpBitAndK:
								if n.A != a {
									storage.SetNumber(&regs[a], float64(iv))
								}
								storage.SetNumber(&regs[n.A], float64(iv&n.C))
								pc++
								continue
							case bytecode.OpShrK:
								if n.A != a {
									storage.SetNumber(&regs[a], float64(iv))
								}
								storage.SetNumber(&regs[n.A], float64(iv>>(uint32(n.C)&31)))
								pc++
								continue
							}
							storage.SetNumber(&regs[a], float64(iv))
							goto addLoaded
						}
						storage.SetNumber(&regs[a], float64(iv))
						continue
					}
					break
				}
				if uint(j) < uint(o.Raw().BoxedElemCount()) {
					if e := o.Raw().Elem(j); !e.IsHole() {
						if !fuse {
							regs[a] = e
							continue
						}
						if n := &code[pc]; n.Op != bytecode.OpAdd && e.IsNumber() && numconv.InInt64Range(e.Number()) {
							if n.A != a {
								storage.SetNumber(&regs[a], e.Number())
							}
							iv := int32(int64(e.Number()))
							if n.Op == bytecode.OpBitAndK {
								storage.SetNumber(&regs[n.A], float64(iv&n.C))
							} else {
								storage.SetNumber(&regs[n.A], float64(iv>>(uint32(n.C)&31)))
							}
							pc++
							continue
						}
						regs[a] = e
						goto addLoadedIfAdd
					}
				}
				// A unit of a string known to be ASCII, as in asciiUnitAt. An index in its range is an
				// own property that nothing shadows.
				if o.Kind() == storage.KindString && o.IsKnownASCII() {
					if uint(j) < uint(len(o.RawString())) {
						if o.IsReversed() {
							j = len(o.RawString()) - 1 - j
						}
						regs[a] = storage.Character(o.RawString()[j])
						continue
					}
				}
				// The elements of a typed array of numbers other than Float16 whose bytes are all in
				// the data of its buffer, as in TypedArrayGet. The checks and the destination come
				// before the data is loaded: a path to the switch below, or a use of i, that needs
				// a register the load took makes the compiler store loop values at the head of the
				// loop on amd64. The functions of encoding/binary do not inline into exec, so the
				// bytes are combined here.
				if t, ok := o.Raw().Ext().(*storage.TypedArray); ok && t.ElementType() < element.BigInt64 && t.ElementType() != element.Float16 {
					if !t.IsLengthTracking() && uint(j) < uint(t.FixedLength()) {
						if r, s := &regs[a], t.ElementType().Size(); t.ByteOffset()+t.FixedLength()*s <= len(t.ArrayBuffer().Bytes()) {
							b := t.ArrayBuffer().Bytes()[t.ByteOffset()+j*s:]
							var x float64
							if t.ElementType() == element.Int32 {
								_ = b[3]
								x = float64(int32(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24))
							} else {
								switch t.ElementType() {
								case element.Float64:
									_ = b[7]
									x = math.Float64frombits(uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
										uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7])<<56)
								case element.Uint32:
									_ = b[3]
									x = float64(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24)
								case element.Int8:
									x = float64(int8(b[0]))
								case element.Uint8, element.Uint8Clamped:
									x = float64(b[0])
								case element.Int16:
									_ = b[1]
									x = float64(int16(uint16(b[0]) | uint16(b[1])<<8))
								case element.Uint16:
									_ = b[1]
									x = float64(uint16(b[0]) | uint16(b[1])<<8)
								default:
									_ = b[3]
									x = float64(math.Float32frombits(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24))
								}
							}
							storage.SetNumber(r, x)
							if fuse {
								goto addLoadedIfAdd
							}
							continue
						}
					}
				}
			}
		case bytecode.OpGetIndexInt:
			a, j, fuse, fuse3 := i.A, int(i.C), i.FuseNext, i.FuseCompound
			if o := regs[i.B].RawObject(); o != nil {
				if o.Raw().IsPacked() {
					if o.Raw().IsPackedNums() {
						if nums := o.Raw().Nums(); uint(j) < uint(len(nums)) {
							if !fuse3 || o.Raw().ElemsShared() {
								storage.SetNumber(&regs[a], nums[j])
								if fuse && !fuse3 {
									goto addLoaded
								}
								continue
							}
							n := &code[pc]
							x := nums[j]
							var dy float64
							if n.Op == bytecode.OpAdd {
								y := regs[n.C]
								if !y.IsNumber() {
									storage.SetNumber(&regs[a], x)
									continue
								}
								dy = y.Number()
							} else if n.Op == bytecode.OpSub {
								y := regs[n.C]
								if !y.IsNumber() {
									storage.SetNumber(&regs[a], x)
									continue
								}
								dy = -y.Number()
							} else if n.Op == bytecode.OpAddK {
								dy = fp.Consts()[n.C].Number()
							} else if n.Op == bytecode.OpSubK {
								dy = -fp.Consts()[n.C].Number()
							} else if n.Op == bytecode.OpInc {
								dy = 1
							} else {
								dy = -1
							}
							res := x + dy
							if n.A != a {
								storage.SetNumber(&regs[a], x)
							}
							storage.SetNumber(&regs[n.A], res)
							o.Raw().SetNum(j, res)
							pc += 2
							continue
						}
					} else if ints := o.Raw().Ints(); uint(j) < uint(len(ints)) {
						storage.SetNumber(&regs[a], float64(ints[j]))
						if !fuse3 && fuse {
							goto addLoaded
						}
						continue
					}
					break
				}
				if uint(j) < uint(o.Raw().BoxedElemCount()) {
					if e := o.Raw().Elem(j); !e.IsHole() {
						if !fuse3 {
							regs[a] = e
							if fuse {
								goto addLoaded
							}
							continue
						}
						if e.IsNumber() && !o.Raw().ElemsShared() {
							n := &code[pc]
							if n.Op == bytecode.OpAdd || n.Op == bytecode.OpSub {
								if y := regs[n.C]; y.IsNumber() {
									res := e.Number() + y.Number()
									if n.Op == bytecode.OpSub {
										res = e.Number() - y.Number()
									}
									if n.A != a {
										storage.SetNumber(&regs[a], e.Number())
									}
									storage.SetNumber(&regs[n.A], res)
									o.Raw().ElemRef(j).UpdateNumber(res)
									pc += 2
									continue
								}
							} else {
								var dy float64
								if n.Op == bytecode.OpAddK {
									dy = fp.Consts()[n.C].Number()
								} else if n.Op == bytecode.OpSubK {
									dy = -fp.Consts()[n.C].Number()
								} else if n.Op == bytecode.OpInc {
									dy = 1
								} else {
									dy = -1
								}
								res := e.Number() + dy
								if n.A != a {
									storage.SetNumber(&regs[a], e.Number())
								}
								storage.SetNumber(&regs[n.A], res)
								o.Raw().ElemRef(j).UpdateNumber(res)
								pc += 2
								continue
							}
						}
						regs[a] = e
						continue
					}
				}
				// The same as OpGetIndex for typed arrays of numbers other than Float16.
				if t, ok := o.Raw().Ext().(*storage.TypedArray); ok && t.ElementType() < element.BigInt64 && t.ElementType() != element.Float16 && !t.IsLengthTracking() && uint(j) < uint(t.FixedLength()) {
					if r, s := &regs[a], t.ElementType().Size(); t.ByteOffset()+t.FixedLength()*s <= len(t.ArrayBuffer().Bytes()) {
						b := t.ArrayBuffer().Bytes()[t.ByteOffset()+j*s:]
						var x float64
						if t.ElementType() == element.Int32 {
							_ = b[3]
							x = float64(int32(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24))
						} else if t.ElementType() == element.Float64 {
							_ = b[7]
							x = math.Float64frombits(uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
								uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7])<<56)
						} else if t.ElementType() == element.Uint32 {
							_ = b[3]
							x = float64(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24)
						} else {
							switch t.ElementType() {
							case element.Int8:
								x = float64(int8(b[0]))
							case element.Uint8, element.Uint8Clamped:
								x = float64(b[0])
							case element.Int16:
								_ = b[1]
								x = float64(int16(uint16(b[0]) | uint16(b[1])<<8))
							case element.Uint16:
								_ = b[1]
								x = float64(uint16(b[0]) | uint16(b[1])<<8)
							default:
								_ = b[3]
								x = float64(math.Float32frombits(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24))
							}
						}
						storage.SetNumber(r, x)
						if fuse {
							goto addLoaded
						}
						continue
					}
				}
				// The same as OpGetIndex for a string.
				if o.Kind() == storage.KindString && o.IsKnownASCII() && uint(j) < uint(len(o.RawString())) {
					if o.IsReversed() {
						j = len(o.RawString()) - 1 - j
					}
					regs[a] = storage.Character(o.RawString()[j])
					continue
				}
			}
		case bytecode.OpSetIndex:
			// OpSetIndexInt's case below has these fast paths for the key in the instruction, and
			// its Int32Array, Uint32Array and Float64Array stores also do a fused store of the next
			// instruction; a change to a shared one belongs in both.
			v, k, rhsReg := regs[i.A], regs[i.B], i.C
			if o := v.RawObject(); o != nil && k.IsNumber() {
				j := int(k.Number())
				if float64(j) != k.Number() {
					break
				}
				if o.Raw().IsPacked() {
					if o.Raw().HasWritableNums() {
						nums := o.Raw().Nums()
						if uint(j) < uint(len(nums)) {
							if x := regs[rhsReg]; x.IsNumber() {
								o.Raw().SetNum(j, x.Number())
								continue
							}
							break
						} else if j == len(nums) && j < cap(nums) && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() && uint(j) <= storage.MaxArrayIndex {
							if x := regs[rhsReg]; x.IsNumber() {
								switch {
								case o.Kind() == storage.KindArray && uint32(j) == o.Length() && o.Shape() == ag.active.realm.ArrayShape():
									if validateExec {
										ag.active.checkAppend(o)
									}
									o.Raw().ExtendNums(j + 1)
									o.Raw().SetNum(j, x.Number())
									o.Raw().SetLength(uint32(j + 1))
									continue
								case o.Kind() == storage.KindObject && o.Class() == storage.ClassObject &&
									o.Shape().Proto() == ag.active.realm.Intrinsic(storage.IntrinsicObjectPrototype):
									if validateExec {
										ag.active.checkObjectAppend(o)
									}
									o.Raw().ExtendNums(j + 1)
									o.Raw().SetNum(j, x.Number())
									continue
								}
							}
						}
					} else if ints := o.Raw().Ints(); uint(j) < uint(len(ints)) {
						if x := regs[rhsReg]; x.IsNumber() {
							if iv := int32(x.Number()); float64(iv) == x.Number() && (iv != 0 || math.Float64bits(x.Number()) == 0) {
								o.Raw().SetInt(j, iv)
								continue
							}
						}
					} else if j == len(ints) && j < cap(ints) && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() &&
						uint(j) <= storage.MaxArrayIndex && uint32(j) == o.Length() && o.Shape() == ag.active.realm.ArrayShape() {
						if x := regs[rhsReg]; x.IsNumber() {
							if iv := int32(x.Number()); float64(iv) == x.Number() && (iv != 0 || math.Float64bits(x.Number()) == 0) {
								if validateExec {
									ag.active.checkAppend(o)
								}
								o.Raw().ExtendInts(j + 1)
								o.Raw().SetInt(j, iv)
								o.Raw().SetLength(uint32(j + 1))
								continue
							}
						}
					}
					break
				}
				if n := o.Raw().BoxedElemCount(); uint(j) < uint(n) {
					if !o.Raw().ElemsShared() && (!o.Raw().Elem(j).IsHole() ||
						o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() && o.Kind() == storage.KindArray && o.Shape() == ag.active.realm.ArrayShape()) {
						if x := regs[rhsReg]; x.IsNumber() {
							storage.SetNumber(o.Raw().ElemRef(j), x.Number())
						} else {
							o.Raw().SetElem(j, x)
						}
						continue
					}
					// A store into a hole of a non-plain object or into shared elements takes the switch below.
					break
				} else if j == n && j < o.Raw().BoxedElemRoom() && !o.Raw().ElemsShared() && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() &&
					o.Kind() == storage.KindArray && o.Shape() == ag.active.realm.ArrayShape() && uint32(j) < o.Length() {
					if validateExec {
						ag.active.checkObjectAppend(o)
					}
					o.Raw().ExtendElems(j + 1)
					if x := regs[rhsReg]; x.IsNumber() {
						storage.SetNumber(o.Raw().ElemRef(j), x.Number())
					} else {
						o.Raw().SetElem(j, x)
					}
					continue
				}
				// The stores of a number into a typed array of numbers other than Float16, as in
				// typedArraySet, with every check before the data is loaded as in OpGetIndex. A
				// number beyond the range of int64, NaN included, goes to the switch below, so that
				// an integer element takes the low bytes of int64(f).
				if t, ok := o.Raw().Ext().(*storage.TypedArray); ok && t.IsNumberStore() && t.ElementType() != element.Float16 {
					if x := regs[rhsReg]; x.IsNumber() && !t.IsLengthTracking() && uint(j) < uint(t.FixedLength()) && numconv.InInt64Range(x.Number()) {
						if s := t.ElementType().Size(); t.ByteOffset()+t.FixedLength()*s <= len(t.ArrayBuffer().Bytes()) {
							b, f := t.ArrayBuffer().Bytes()[t.ByteOffset()+j*s:], x.Number()
							// The most common types are tested first.
							if u := uint64(int64(f)); t.ElementType() == element.Int32 || t.ElementType() == element.Uint32 {
								_ = b[3]
								b[0] = byte(u)
								b[1] = byte(u >> 8)
								b[2] = byte(u >> 16)
								b[3] = byte(u >> 24)
							} else if t.ElementType() == element.Float64 {
								bits := math.Float64bits(f)
								_ = b[7]
								b[0] = byte(bits)
								b[1] = byte(bits >> 8)
								b[2] = byte(bits >> 16)
								b[3] = byte(bits >> 24)
								b[4] = byte(bits >> 32)
								b[5] = byte(bits >> 40)
								b[6] = byte(bits >> 48)
								b[7] = byte(bits >> 56)
							} else if t.ElementType() == element.Int8 || t.ElementType() == element.Uint8 {
								b[0] = byte(u)
							} else if t.ElementType() == element.Float32 {
								bits := math.Float32bits(float32(f))
								_ = b[3]
								b[0] = byte(bits)
								b[1] = byte(bits >> 8)
								b[2] = byte(bits >> 16)
								b[3] = byte(bits >> 24)
							} else if t.ElementType() == element.Uint8Clamped {
								// ToUint8Clamp, which rounds half to even.
								c := byte(0)
								if f >= 255 {
									c = 255
								} else if f > 0 {
									c = byte(f)
									if r := f - float64(c); r > 0.5 || r == 0.5 && c&1 != 0 {
										c++
									}
								}
								b[0] = c
							} else {
								_ = b[1]
								b[0] = byte(u)
								b[1] = byte(u >> 8)
							}
							continue
						}
					}
					// The append below does not apply to a typed array.
					break
				}
				// A dense append in place requires an extensible receiver with no indexed
				// properties stored in its shape or inherited from its prototypes.
				if j == o.Raw().BoxedElemCount() && j < o.Raw().BoxedElemRoom() && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() {
					switch {
					case o.Kind() == storage.KindArray && uint32(j) == o.Length() && o.Shape() == ag.active.realm.ArrayShape():
						if validateExec {
							ag.active.checkAppend(o)
						}
						o.Raw().ExtendElems(j + 1)
						o.Raw().SetElem(j, regs[rhsReg])
						o.Raw().SetLength(uint32(j + 1))
						continue
					case o.Kind() == storage.KindObject && o.Class() == storage.ClassObject && uint(j) < math.MaxUint32:
						// %Object.prototype% is an ordinary object with an immutable nil prototype.
						if o.Shape().Proto() == ag.active.realm.Intrinsic(storage.IntrinsicObjectPrototype) {
							if validateExec {
								ag.active.checkObjectAppend(o)
							}
							o.Raw().ExtendElems(j + 1)
							o.Raw().SetElem(j, regs[rhsReg])
							continue
						}
					}
				}
			}
		case bytecode.OpAdd:
			a, b := i.A, i.B
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() {
				res := x.Number() + y.Number()
				if i.FuseNext {
					n := &code[pc]
					if j := int(res); float64(j) == res {
						if o := regs[n.B].RawObject(); o != nil && o.Raw().IsPackedNums() {
							if nums := o.Raw().Nums(); uint(j) < uint(len(nums)) {
								if n.A != a {
									storage.SetNumber(&regs[a], res)
								}
								storage.SetNumber(&regs[n.A], nums[j])
								pc++
								continue
							}
						}
					}
				}
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			} else if x.IsBigInt64() && y.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				if result, ok := storage.Add64(x.BigInt64Value(), y.BigInt64Value()); ok {
					storage.SetBigInt64(&regs[a], result)
					continue
				}
			}
		case bytecode.OpConcatK:
			x := regs[i.B]
			if x.IsNumber() && fp.Consts()[i.C].RawObject() == storage.EmptyString().RawObject() {
				if n := uint64(x.Number()); n < 1000 && float64(n) == x.Number() {
					r := ag.active.realm
					if n < 10 {
						regs[i.A] = storage.Character('0' + byte(n))
						continue
					}
					tens := n / 10
					data := (n%10+'0')<<8 | (tens%10 + '0')
					length := 2
					if tens >= 10 {
						data = data<<8 | (tens/10 + '0')
						length = 3
					}
					regs[i.A] = r.PackedShortString(data, length)
					continue
				}
			}
		case bytecode.OpAppend, bytecode.OpAppendK, bytecode.OpPrepend, bytecode.OpPrependK:
			if i.Op == bytecode.OpPrependK && i.C != 0 {
				break
			}
			x := regs[i.A]
			ao := x.RawObject()
			if ao == nil || ao.Kind() != storage.KindString {
				break
			}
			var y storage.Value
			if i.Op == bytecode.OpAppendK || i.Op == bytecode.OpPrependK {
				y = fp.Consts()[i.B]
			} else {
				y = regs[i.B]
			}
			bo := y.RawObject()
			if bo == nil || bo.Kind() != storage.KindString {
				break
			}
			if ao.IsExclusiveASCII() {
				n := len(bo.RawString())
				if n == 0 {
					continue
				}
				isPrepend := i.Op == bytecode.OpPrepend || i.Op == bytecode.OpPrependK
				if ao.IsReversed() == isPrepend {
					var sb *storage.StringBuf
					if isPrepend {
						sb = ao.Raw().HeadBuf()
					} else {
						sb = ao.Raw().TailBuf()
					}
					if sb != nil {
						old := sb.Len()
						if old == len(ao.RawString()) && old+n <= sb.Room() && old+n <= storage.MaxStringLength {
							if n <= shortstrings.MaxBytes {
								if data := y.ShortStringBits(); shortstrings.IsASCII(data) {
									if isPrepend {
										data = bits.ReverseBytes64(data) >> (8 * (8 - uint(n)))
									}
									dst := sb.Extend(old + n)
									if old+8 <= sb.Room() {
										p := dst[old : old+8]
										_ = p[7]
										p[0] = byte(data)
										p[1] = byte(data >> 8)
										p[2] = byte(data >> 16)
										p[3] = byte(data >> 24)
										p[4] = byte(data >> 32)
										p[5] = byte(data >> 40)
										p[6] = byte(data >> 48)
										p[7] = byte(data >> 56)
									} else {
										p := dst[old : old+n]
										for k := range p {
											p[k] = byte(data)
											data >>= 8
										}
									}
									ao.Raw().SetBufText(sb)
									continue
								}
							} else if bo.IsKnownForwardASCII() && n <= 16 {
								ys := bo.RawString()
								p := sb.Extend(old + n)[old : old+n]
								if isPrepend {
									for k := range p {
										p[k] = ys[n-1-k]
									}
								} else {
									for k := range p {
										p[k] = ys[k]
									}
								}
								ao.Raw().SetBufText(sb)
								continue
							}
						}
					}
				}
				break
			}
			xLen := len(ao.RawString())
			if xLen > shortstrings.MaxBytes {
				break
			}
			yLen := len(bo.RawString())
			length := xLen + yLen
			if length > shortstrings.MaxBytes {
				break
			}
			if yLen == 0 {
				continue
			}
			if xLen == 0 {
				regs[i.A] = y
				continue
			}
			a, b := x.ShortStringBits(), y.ShortStringBits()
			if !shortstrings.IsASCII(a | b) {
				break
			}
			// Joining ASCII strings preserves their packed bytes.
			data := a | b<<(8*xLen)
			if i.Op == bytecode.OpPrepend || i.Op == bytecode.OpPrependK {
				data = b | a<<(8*yLen)
			}
			regs[i.A] = ag.active.realm.PackedShortString(data, length)
			continue
		case bytecode.OpSub:
			a, b := i.A, i.B
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() {
				res := x.Number() - y.Number()
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			} else if x.IsBigInt64() && y.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				if result, ok := storage.Sub64(x.BigInt64Value(), y.BigInt64Value()); ok {
					storage.SetBigInt64(&regs[a], result)
					continue
				}
			}
		case bytecode.OpMul:
			a, b, fuse := i.A, i.B, i.FuseNext
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() {
				prod := float64(x.Number() * y.Number())
				if a == b {
					x.UpdateNumber(prod)
				} else {
					storage.SetNumber(&regs[a], prod)
				}
				if fuse {
					n := &code[pc]
					if n.Op == bytecode.OpSetIndex {
						if ao, ak := regs[n.A].RawObject(), regs[n.B]; ao != nil && ak.IsNumber() {
							if j := int(ak.Number()); float64(j) == ak.Number() && ao.Raw().HasWritableNums() {
								if nums := ao.Raw().Nums(); uint(j) < uint(len(nums)) {
									if validateExec {
										ag.checkStep(fp, pc, slices.Clip(regs))
									}
									ao.Raw().SetNum(j, prod)
									pc++
									continue
								}
							}
						}
						continue
					}
					goto addLoaded
				}
				continue
			} else if x.IsBigInt64() && y.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				xa, xb := x.BigInt64Value(), y.BigInt64Value()
				hi, lo := bits.Mul64(uint64(xa), uint64(xb))
				hi -= uint64(xa>>63)&uint64(xb) + uint64(xb>>63)&uint64(xa)
				if product := int64(lo); hi == uint64(product>>63) {
					storage.SetBigInt64(&regs[a], product)
					continue
				}
			}
		case bytecode.OpMulAdd:
			a, b, fuse, fuse3 := i.A, i.B, i.FuseNext, i.FuseCompound
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() {
				prod := float64(x.Number() * y.Number())
				next := &code[pc]
				other := next.C
				if other == a {
					other = next.B
				}
				if z := &regs[other]; z.IsNumber() {
					combined := prod + z.Number()
					if fuse3 {
						n2 := &code[pc+1]
						if n2.Op == bytecode.OpMul {
							mulOther := n2.C
							if mulOther == next.A {
								mulOther = n2.B
							}
							if w := regs[mulOther]; w.IsNumber() {
								prod2 := float64(combined * w.Number())
								if next.A != n2.A {
									if next.A == other {
										z.UpdateNumber(combined)
									} else {
										storage.SetNumber(&regs[next.A], combined)
									}
								}
								storage.SetNumber(&regs[n2.A], prod2)
								if n2.FuseNext {
									n3 := &code[pc+2]
									if n3.Op == bytecode.OpSetIndex {
										if ao, ak := regs[n3.A].RawObject(), regs[n3.B]; ao != nil && ak.IsNumber() {
											if j := int(ak.Number()); float64(j) == ak.Number() && ao.Raw().HasWritableNums() {
												if nums := ao.Raw().Nums(); uint(j) < uint(len(nums)) {
													if validateExec {
														ag.checkStep(fp, pc+2, slices.Clip(regs))
													}
													ao.Raw().SetNum(j, prod2)
													pc += 3
													continue
												}
											}
										}
									}
								}
								pc += 2
								continue
							}
						} else {
							if next.A == other {
								z.UpdateNumber(combined)
							} else {
								storage.SetNumber(&regs[next.A], combined)
							}
							if ao, ak := regs[n2.A].RawObject(), regs[n2.B]; ao != nil && ak.IsNumber() {
								if j := int(ak.Number()); float64(j) == ak.Number() && ao.Raw().HasWritableNums() {
									if nums := ao.Raw().Nums(); uint(j) < uint(len(nums)) {
										if validateExec {
											ag.checkStep(fp, pc+1, slices.Clip(regs))
										}
										ao.Raw().SetNum(j, combined)
										pc += 2
										continue
									}
								}
							}
							pc++
							continue
						}
					}
					if next.A == other {
						z.UpdateNumber(combined)
					} else {
						storage.SetNumber(&regs[next.A], combined)
					}
					pc++
					continue
				}
				if a == b {
					x.UpdateNumber(prod)
				} else {
					storage.SetNumber(&regs[a], prod)
				}
				if fuse {
					goto addLoaded
				}
				continue
			} else if x.IsBigInt64() && y.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				xa, xb := x.BigInt64Value(), y.BigInt64Value()
				hi, lo := bits.Mul64(uint64(xa), uint64(xb))
				hi -= uint64(xa>>63)&uint64(xb) + uint64(xb>>63)&uint64(xa)
				if product := int64(lo); hi == uint64(product>>63) {
					next := &code[pc]
					addend := next.C
					if addend == a {
						addend = next.B
					}
					if z := regs[addend]; z.IsBigInt64() {
						if sum, ok := storage.Add64(product, z.BigInt64Value()); ok {
							storage.SetBigInt64(&regs[next.A], sum)
							pc++
							continue
						}
					}
					storage.SetBigInt64(&regs[a], product)
					continue
				}
			}
		case bytecode.OpMulSub:
			a, b, fuse3 := i.A, i.B, i.FuseCompound
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() {
				prod := float64(x.Number() * y.Number())
				next := &code[pc]
				if validateExec {
					if next.C != a || next.B == a {
						panic("engine: OpMulSub operand mismatch")
					}
				}
				if z := &regs[next.B]; z.IsNumber() {
					combined := z.Number() - prod
					if next.A == next.B {
						z.UpdateNumber(combined)
					} else {
						storage.SetNumber(&regs[next.A], combined)
					}
					if fuse3 {
						n2 := &code[pc+1]
						if ao, ak := regs[n2.A].RawObject(), regs[n2.B]; ao != nil && ak.IsNumber() {
							if j := int(ak.Number()); float64(j) == ak.Number() && ao.Raw().HasWritableNums() {
								if nums := ao.Raw().Nums(); uint(j) < uint(len(nums)) {
									if validateExec {
										ag.checkStep(fp, pc+1, slices.Clip(regs))
									}
									ao.Raw().SetNum(j, combined)
									pc += 2
									continue
								}
							}
						}
					}
					pc++
					continue
				}
				if a == b {
					x.UpdateNumber(prod)
				} else {
					storage.SetNumber(&regs[a], prod)
				}
				continue
			} else if x.IsBigInt64() && y.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				xa, xb := x.BigInt64Value(), y.BigInt64Value()
				hi, lo := bits.Mul64(uint64(xa), uint64(xb))
				hi -= uint64(xa>>63)&uint64(xb) + uint64(xb>>63)&uint64(xa)
				if product := int64(lo); hi == uint64(product>>63) {
					next := &code[pc]
					if z := regs[next.B]; z.IsBigInt64() {
						if diff, ok := storage.Sub64(z.BigInt64Value(), product); ok {
							storage.SetBigInt64(&regs[next.A], diff)
							pc++
							continue
						}
					}
					storage.SetBigInt64(&regs[a], product)
					continue
				}
			}
		case bytecode.OpDiv:
			a, b := i.A, i.B
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() {
				res := x.Number() / y.Number()
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			}
		case bytecode.OpMod:
			a, b := i.A, i.B
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() {
				if xi, yi := int32(x.Number()), int32(y.Number()); (xi > 0 || math.Float64bits(x.Number()) == 0) && yi > 0 && float64(xi) == x.Number() && float64(yi) == y.Number() {
					res := float64(xi % yi)
					if a == b {
						x.UpdateNumber(res)
					} else {
						storage.SetNumber(&regs[a], res)
					}
					continue
				}
			}
		case bytecode.OpBitAnd:
			a, b := i.A, i.B
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() && numconv.InInt64Range(x.Number()) && numconv.InInt64Range(y.Number()) {
				res := float64(int32(int64(x.Number())) & int32(int64(y.Number())))
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			}
		case bytecode.OpBitOr:
			a, b := i.A, i.B
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() && numconv.InInt64Range(x.Number()) && numconv.InInt64Range(y.Number()) {
				res := float64(int32(int64(x.Number())) | int32(int64(y.Number())))
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			}
		case bytecode.OpBitXor:
			a, b := i.A, i.B
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() && numconv.InInt64Range(x.Number()) && numconv.InInt64Range(y.Number()) {
				res := float64(int32(int64(x.Number())) ^ int32(int64(y.Number())))
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			}
		case bytecode.OpShl:
			a, b := i.A, i.B
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() && numconv.InInt64Range(x.Number()) && numconv.InInt64Range(y.Number()) {
				res := float64(int32(int64(x.Number())) << (uint32(int64(y.Number())) & 31))
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			}
		case bytecode.OpShr:
			a, b := i.A, i.B
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() && numconv.InInt64Range(x.Number()) && numconv.InInt64Range(y.Number()) {
				res := float64(int32(int64(x.Number())) >> (uint32(int64(y.Number())) & 31))
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			}
		case bytecode.OpUShr:
			a, b := i.A, i.B
			if x, y := &regs[b], regs[i.C]; x.IsNumber() && y.IsNumber() && numconv.InInt64Range(x.Number()) && numconv.InInt64Range(y.Number()) {
				res := float64(uint32(int64(x.Number())) >> (uint32(int64(y.Number())) & 31))
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			}
		case bytecode.OpAddK:
			a, b := i.A, i.B
			if x := &regs[b]; x.IsNumber() {
				res := x.Number() + fp.Consts()[i.C].Number()
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				if i.FuseNext {
					goto loopStep
				}
				continue
			}
		case bytecode.OpSubK:
			a, b := i.A, i.B
			if x := &regs[b]; x.IsNumber() {
				res := x.Number() - fp.Consts()[i.C].Number()
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				if i.FuseNext {
					goto loopStep
				}
				continue
			}
		case bytecode.OpMulK:
			a, b := i.A, i.B
			if x := &regs[b]; x.IsNumber() {
				res := float64(x.Number() * fp.Consts()[i.C].Number())
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				if i.FuseNext {
					goto addLoaded
				}
				continue
			}
		case bytecode.OpDivK:
			a, b := i.A, i.B
			if x := &regs[b]; x.IsNumber() {
				res := x.Number() / fp.Consts()[i.C].Number()
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			}
		case bytecode.OpModK:
			a, b := i.A, i.B
			if x, y := &regs[b], fp.Consts()[i.C]; x.IsNumber() {
				if xi, yi := int32(x.Number()), int32(y.Number()); (xi > 0 || math.Float64bits(x.Number()) == 0) && yi > 0 && float64(xi) == x.Number() && float64(yi) == y.Number() {
					res := float64(xi % yi)
					if a == b {
						x.UpdateNumber(res)
					} else {
						storage.SetNumber(&regs[a], res)
					}
					continue
				}
			}
		case bytecode.OpBitAndK:
			a, b, mask, fuse := i.A, i.B, i.C, i.FuseNext
			if x := &regs[b]; x.IsNumber() && numconv.InInt64Range(x.Number()) {
				v := int32(int64(x.Number())) & mask
				if fuse {
					n := &code[pc]
					if n.Op == bytecode.OpShlK {
						nA := n.A
						if nA != a {
							storage.SetNumber(&regs[a], float64(v))
						}
						shl := float64(v << (uint32(n.C) & 31))
						if n.FuseNext {
							n2 := &code[pc+1]
							other := n2.B
							if other == nA {
								other = n2.C
							}
							if y := &regs[other]; y.IsNumber() {
								if n.Flags&bytecode.FlagDiscard == 0 {
									storage.SetNumber(&regs[nA], shl)
								}
								if validateExec {
									ag.checkStep(fp, pc+1, slices.Clip(regs))
								}
								y.UpdateNumber(y.Number() + shl)
								pc += 2
								continue
							}
						}
						storage.SetNumber(&regs[nA], shl)
						pc++
						continue
					}
					if a == b {
						x.UpdateNumber(float64(v))
					} else {
						storage.SetNumber(&regs[a], float64(v))
					}
					if n.Op == bytecode.OpSetIndex {
						if ao, ak := regs[n.A].RawObject(), regs[n.B]; ao != nil && ak.IsNumber() {
							if j := int(ak.Number()); float64(j) == ak.Number() {
								if ao.Raw().IsPacked() {
									if ao.Raw().HasWritableNums() {
										if nums := ao.Raw().Nums(); uint(j) < uint(len(nums)) {
											ao.Raw().SetNum(j, float64(v))
											pc++
											continue
										}
									} else if ints := ao.Raw().Ints(); uint(j) < uint(len(ints)) {
										ao.Raw().SetInt(j, v)
										pc++
										continue
									}
								} else if uint(j) < uint(ao.Raw().BoxedElemCount()) && !ao.Raw().Elem(j).IsHole() && !ao.Raw().ElemsShared() {
									storage.SetNumber(ao.Raw().ElemRef(j), float64(v))
									pc++
									continue
								}
							}
						}
						continue
					}
					goto addLoaded
				}
				if a == b {
					x.UpdateNumber(float64(v))
				} else {
					storage.SetNumber(&regs[a], float64(v))
				}
				continue
			}
		case bytecode.OpBitOrK:
			a, b := i.A, i.B
			if x := &regs[b]; x.IsNumber() && numconv.InInt64Range(x.Number()) {
				res := float64(int32(int64(x.Number())) | i.C)
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			}
		case bytecode.OpShlK:
			a, b := i.A, i.B
			if x := &regs[b]; x.IsNumber() && numconv.InInt64Range(x.Number()) {
				res := float64(int32(int64(x.Number())) << (uint32(i.C) & 31))
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				if i.FuseNext {
					goto addLoaded
				}
				continue
			}
		case bytecode.OpShrK:
			a, b, fuse, fuse3 := i.A, i.B, i.FuseNext, i.FuseCompound
			if x := &regs[b]; x.IsNumber() && numconv.InInt64Range(x.Number()) {
				res := float64(int32(int64(x.Number())) >> (uint32(i.C) & 31))
				if fuse3 {
					n := &code[pc]
					if y := regs[n.B]; y.IsNumber() && numconv.InInt64Range(y.Number()) {
						res2 := float64(int32(int64(y.Number())) >> (uint32(n.C) & 31))
						n2 := &code[pc+1]
						if n2.A != a {
							storage.SetNumber(&regs[a], res)
						}
						if n2.A != n.A && n.Flags&bytecode.FlagDiscard == 0 {
							storage.SetNumber(&regs[n.A], res2)
						}
						storage.SetNumber(&regs[n2.A], res+res2)
						pc += 2
						continue
					}
				}
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				if fuse {
					n := &code[pc]
					other := n.B
					if other == a {
						other = n.C
					}
					if y := &regs[other]; y.IsNumber() {
						if validateExec {
							ag.checkStep(fp, pc, slices.Clip(regs))
						}
						y.UpdateNumber(y.Number() + res)
						pc++
					}
				}
				continue
			}
		case bytecode.OpUShrK:
			a, b := i.A, i.B
			if x := &regs[b]; x.IsNumber() && numconv.InInt64Range(x.Number()) {
				res := float64(uint32(int64(x.Number())) >> (uint32(i.C) & 31))
				if a == b {
					x.UpdateNumber(res)
				} else {
					storage.SetNumber(&regs[a], res)
				}
				continue
			}
		case bytecode.OpNeg:
			a, b := i.A, i.B
			if x := &regs[b]; x.IsNumber() {
				if a == b {
					x.UpdateNumber(-x.Number())
				} else {
					storage.SetNumber(&regs[a], -x.Number())
				}
				continue
			}
		case bytecode.OpPlus:
			if x := regs[i.B]; x.IsNumber() {
				storage.SetNumber(&regs[i.A], x.Number())
				continue
			}
		case bytecode.OpInc:
			a, b, fuse, fuse3 := i.A, i.B, i.FuseNext, i.FuseCompound
			if x := &regs[b]; x.IsNumber() {
				k := x.Number() + 1
				if a == b {
					x.UpdateNumber(k)
				} else {
					storage.SetNumber(&regs[a], k)
				}
				if fuse {
					// The comparison can use the value just written to its left operand.
					n := &code[pc]
					if n.Op == bytecode.OpLoopLt && n.B == a {
						if y := regs[n.C]; y.IsNumber() {
							if validateExec {
								ag.checkStep(fp, pc, slices.Clip(regs))
							}
							pc++
							if k < y.Number() {
								if ag.Interrupted() {
									goto slow
								}
								pc = int(n.A)
							}
							continue
						}
					} else if n.B == a {
						switch n.Op {
						case bytecode.OpLoopLe:
							if y := regs[n.C]; y.IsNumber() {
								if validateExec {
									ag.checkStep(fp, pc, slices.Clip(regs))
								}
								pc++
								if k <= y.Number() {
									if ag.Interrupted() {
										goto slow
									}
									pc = int(n.A)
								}
								continue
							}
						case bytecode.OpLoopLtK:
							if validateExec {
								ag.checkStep(fp, pc, slices.Clip(regs))
							}
							pc++
							if k < fp.Consts()[n.C].Number() {
								if ag.Interrupted() {
									goto slow
								}
								pc = int(n.A)
							}
							continue
						case bytecode.OpLoopLeK:
							if validateExec {
								ag.checkStep(fp, pc, slices.Clip(regs))
							}
							pc++
							if k <= fp.Consts()[n.C].Number() {
								if ag.Interrupted() {
									goto slow
								}
								pc = int(n.A)
							}
							continue
						}
					}
					goto loopStep
				}
				if fuse3 && !ag.Interrupted() {
					n := &code[pc]
					n2 := &code[pc+1]
					if y := ag.frames[len(ag.frames)-1].cl.Fn().Upvals()[n.B].Get(); y.IsNumber() {
						if validateExec {
							ag.checkStep(fp, pc, slices.Clip(regs))
						}
						if n.Flags&bytecode.FlagDiscard == 0 {
							storage.SetNumber(&regs[n.A], y.Number())
						}
						if validateExec {
							ag.checkStep(fp, pc+1, slices.Clip(regs))
						}
						var taken bool
						if n2.Op == bytecode.OpLoopLt {
							taken = k < y.Number()
						} else {
							taken = k <= y.Number()
						}
						if taken {
							pc = int(n2.A)
						} else {
							pc += 2
						}
						continue
					}
				}
				continue
			}
		case bytecode.OpDec:
			a, b, fuse := i.A, i.B, i.FuseNext
			if x := &regs[b]; x.IsNumber() {
				k := x.Number() - 1
				if a == b {
					x.UpdateNumber(k)
				} else {
					storage.SetNumber(&regs[a], k)
				}
				if !fuse {
					continue
				}
				n := &code[pc]
				if n.B == a {
					switch n.Op {
					case bytecode.OpLoopGeK:
						if validateExec {
							ag.checkStep(fp, pc, slices.Clip(regs))
						}
						pc++
						if k >= fp.Consts()[n.C].Number() {
							if ag.Interrupted() {
								goto slow
							}
							pc = int(n.A)
						}
						continue
					case bytecode.OpLoopGtK:
						if validateExec {
							ag.checkStep(fp, pc, slices.Clip(regs))
						}
						pc++
						if k > fp.Consts()[n.C].Number() {
							if ag.Interrupted() {
								goto slow
							}
							pc = int(n.A)
						}
						continue
					case bytecode.OpLoopIf:
						if validateExec {
							ag.checkStep(fp, pc, slices.Clip(regs))
						}
						pc++
						if k != 0 && k == k {
							if ag.Interrupted() {
								goto slow
							}
							pc = int(n.A)
						}
						continue
					}
				}
				goto loopStep
			}
		case bytecode.OpPostInc:
			a, b := i.A, i.B
			if x := &regs[b]; x.IsNumber() {
				k := x.Number()
				x.UpdateNumber(k + 1)
				if !i.FuseCompound {
					if a != b {
						storage.SetNumber(&regs[a], k)
					}
					if i.FuseNext {
						goto loopStep
					}
					continue
				}
				if i.Flags&bytecode.FlagDiscard == 0 && a != b {
					storage.SetNumber(&regs[a], k)
				}
				j := int(k)
				if float64(j) != k {
					if i.Flags&bytecode.FlagDiscard != 0 && a != b {
						storage.SetNumber(&regs[a], k)
					}
					continue
				}
				n := &code[pc]
				if bv := regs[n.B]; bv.IsNumber() && numconv.InInt64Range(bv.Number()) {
					v := int32(int64(bv.Number())) & n.C
					n2 := &code[pc+1]
					if ao := regs[n2.A].RawObject(); ao != nil {
						if ao.Raw().IsPacked() {
							if ao.Raw().HasWritableNums() {
								if nums := ao.Raw().Nums(); uint(j) < uint(len(nums)) {
									storage.SetNumber(&regs[n.A], float64(v))
									ao.Raw().SetNum(j, float64(v))
									pc += 2
									continue
								}
							} else if ints := ao.Raw().Ints(); uint(j) < uint(len(ints)) {
								storage.SetNumber(&regs[n.A], float64(v))
								ao.Raw().SetInt(j, v)
								pc += 2
								continue
							}
						} else if uint(j) < uint(ao.Raw().BoxedElemCount()) && !ao.Raw().Elem(j).IsHole() && !ao.Raw().ElemsShared() {
							storage.SetNumber(&regs[n.A], float64(v))
							storage.SetNumber(ao.Raw().ElemRef(j), float64(v))
							pc += 2
							continue
						}
					}
					if prev := &code[pc-1]; prev.Flags&bytecode.FlagDiscard != 0 && prev.A != prev.B {
						storage.SetNumber(&regs[prev.A], float64(j))
					}
					if validateExec {
						ag.checkStep(fp, pc, slices.Clip(regs))
					}
					storage.SetNumber(&regs[n.A], float64(v))
					pc++
					continue
				}
				if prev := &code[pc-1]; prev.Flags&bytecode.FlagDiscard != 0 && prev.A != prev.B {
					storage.SetNumber(&regs[prev.A], float64(j))
				}
				continue
			}
		case bytecode.OpPostDec:
			a, b := i.A, i.B
			if x := &regs[b]; x.IsNumber() {
				k := x.Number()
				if a != b {
					storage.SetNumber(&regs[a], k)
				}
				x.UpdateNumber(k - 1)
				if !i.FuseNext {
					continue
				}
				// The comparison uses the old value when the result has its own register.
				n := &code[pc]
				if n.Op == bytecode.OpLoopGtK && n.B == a && a != b {
					if validateExec {
						ag.checkStep(fp, pc, slices.Clip(regs))
					}
					pc++
					if k > fp.Consts()[n.C].Number() {
						if ag.Interrupted() {
							goto slow
						}
						pc = int(n.A)
					}
					continue
				}
				goto loopStep
			}
		case bytecode.OpIncGetIndex:
			fuse3, unroll := i.FuseCompound, i.Flags&bytecode.FlagUnrollIncGetIndex != 0
			if x := &regs[i.B]; x.IsNumber() {
				k := x.Number() + 1
				if i.A == i.B {
					x.UpdateNumber(k)
				} else {
					storage.SetNumber(&regs[i.A], k)
				}
				// The next instruction is an OpGetIndex with the key k. It runs here only when it
				// reads an element, as in its own fast path, and runs on its own otherwise.
				n := &code[pc]
				if o := regs[n.B].RawObject(); o != nil {
					if j := int(k); float64(j) == k {
						if o.Raw().IsPackedNums() {
							if nums := o.Raw().Nums(); uint(j) < uint(len(nums)) {
								val := nums[j]
								if fuse3 {
									n2 := &code[pc+1]
									other := n2.B
									if other == n.A {
										other = n2.C
									}
									if y := &regs[other]; y.IsNumber() {
										if n2.A != n.A && n.Flags&bytecode.FlagDiscard == 0 {
											storage.SetNumber(&regs[n.A], val)
										}
										acc := y.Number() + val
										accReg := n2.A
										if unroll {
											// fp.Code() is sliced so that the capacity of code need not stay live across the dispatch loop.
											c := fp.Code()[pc+2 : pc+8]
											x1, x2 := &regs[c[0].B], &regs[c[3].B]
											if x1.IsNumber() && x2.IsNumber() {
												k1, k2 := x1.Number()+1, x2.Number()+1
												j1, j2 := int(k1), int(k2)
												if float64(j1) == k1 && float64(j2) == k2 && uint(j1) < uint(len(nums)) && uint(j2) < uint(len(nums)) {
													x1.UpdateNumber(k1)
													x2.UpdateNumber(k2)
													v1, v2 := nums[j1], nums[j2]
													acc1 := acc + v1
													if c[1].Flags&bytecode.FlagDiscard == 0 {
														storage.SetNumber(&regs[c[1].A], v1)
													}
													if c[4].Flags&bytecode.FlagDiscard == 0 {
														storage.SetNumber(&regs[c[4].A], v2)
													}
													if ma2A := c[5].A; ma2A != accReg {
														if accReg == other {
															y.UpdateNumber(acc1)
														} else {
															storage.SetNumber(&regs[accReg], acc1)
														}
														storage.SetNumber(&regs[ma2A], acc1+v2)
													} else if accReg == other {
														y.UpdateNumber(acc1 + v2)
													} else {
														storage.SetNumber(&regs[ma2A], acc1+v2)
													}
													pc += 8
													continue
												}
											}
										}
										if accReg == other {
											y.UpdateNumber(acc)
										} else {
											storage.SetNumber(&regs[accReg], acc)
										}
										pc += 2
										continue
									}
								}
								storage.SetNumber(&regs[n.A], val)
								pc++
							}
						} else if o.Raw().IsPackedInts() {
							// As for PackedNums.
							if ints := o.Raw().Ints(); uint(j) < uint(len(ints)) {
								val := float64(ints[j])
								if fuse3 {
									n2 := &code[pc+1]
									other := n2.B
									if other == n.A {
										other = n2.C
									}
									if y := &regs[other]; y.IsNumber() {
										if n2.A != n.A && n.Flags&bytecode.FlagDiscard == 0 {
											storage.SetNumber(&regs[n.A], val)
										}
										acc := y.Number() + val
										accReg := n2.A
										if unroll {
											c := fp.Code()[pc+2 : pc+8]
											x1, x2 := &regs[c[0].B], &regs[c[3].B]
											if x1.IsNumber() && x2.IsNumber() {
												k1, k2 := x1.Number()+1, x2.Number()+1
												j1, j2 := int(k1), int(k2)
												if float64(j1) == k1 && float64(j2) == k2 && uint(j1) < uint(len(ints)) && uint(j2) < uint(len(ints)) {
													x1.UpdateNumber(k1)
													x2.UpdateNumber(k2)
													v1, v2 := float64(ints[j1]), float64(ints[j2])
													acc1 := acc + v1
													if c[1].Flags&bytecode.FlagDiscard == 0 {
														storage.SetNumber(&regs[c[1].A], v1)
													}
													if c[4].Flags&bytecode.FlagDiscard == 0 {
														storage.SetNumber(&regs[c[4].A], v2)
													}
													if ma2A := c[5].A; ma2A != accReg {
														if accReg == other {
															y.UpdateNumber(acc1)
														} else {
															storage.SetNumber(&regs[accReg], acc1)
														}
														storage.SetNumber(&regs[ma2A], acc1+v2)
													} else if accReg == other {
														y.UpdateNumber(acc1 + v2)
													} else {
														storage.SetNumber(&regs[ma2A], acc1+v2)
													}
													pc += 8
													continue
												}
											}
										}
										if accReg == other {
											y.UpdateNumber(acc)
										} else {
											storage.SetNumber(&regs[accReg], acc)
										}
										pc += 2
										continue
									}
								}
								storage.SetNumber(&regs[n.A], val)
								pc++
							}
						} else if uint(j) < uint(o.Raw().BoxedElemCount()) {
							if e := o.Raw().Elem(j); !e.IsHole() {
								regs[n.A] = e
								pc++
							}
						}
					}
				}
				continue
			}
		case bytecode.OpPostIncGetIndex:
			// Only an integer key can read an element, and a counter that is not one takes the
			// switch below. The test comes before the stores: a write barrier does not keep
			// floating-point registers, so no float may be needed after the second store.
			if x := &regs[i.B]; x.IsNumber() {
				if k, j := x.Number(), int(x.Number()); float64(j) == k {
					fuse3 := i.FuseCompound
					if i.Flags&bytecode.FlagDiscard == 0 {
						storage.SetNumber(&regs[i.A], k)
					}
					x.UpdateNumber(k + 1)
					// As in OpIncGetIndex.
					n := &code[pc]
					if o := regs[n.B].RawObject(); o != nil {
						if o.Raw().IsPackedNums() {
							if nums := o.Raw().Nums(); uint(j) < uint(len(nums)) {
								val := nums[j]
								if fuse3 && numconv.InInt64Range(val) {
									n2 := &code[pc+1]
									if n2.A != n.A && n.Flags&bytecode.FlagDiscard == 0 {
										storage.SetNumber(&regs[n.A], val)
									}
									iv := int32(int64(val))
									if n2.Op == bytecode.OpShrK {
										storage.SetNumber(&regs[n2.A], float64(iv>>(uint32(n2.C)&31)))
									} else {
										storage.SetNumber(&regs[n2.A], float64(iv&n2.C))
									}
									pc += 2
									continue
								}
								storage.SetNumber(&regs[n.A], val)
								pc++
								continue
							}
						} else if o.Raw().IsPackedInts() {
							if ints := o.Raw().Ints(); uint(j) < uint(len(ints)) {
								iv := ints[j]
								if fuse3 {
									n2 := &code[pc+1]
									if n2.A != n.A && n.Flags&bytecode.FlagDiscard == 0 {
										storage.SetNumber(&regs[n.A], float64(iv))
									}
									if n2.Op == bytecode.OpShrK {
										storage.SetNumber(&regs[n2.A], float64(iv>>(uint32(n2.C)&31)))
									} else {
										storage.SetNumber(&regs[n2.A], float64(iv&n2.C))
									}
									pc += 2
									continue
								}
								storage.SetNumber(&regs[n.A], float64(iv))
								pc++
								continue
							}
						} else if uint(j) < uint(o.Raw().BoxedElemCount()) {
							if e := o.Raw().Elem(j); !e.IsHole() {
								if fuse3 && e.IsNumber() && numconv.InInt64Range(e.Number()) {
									n2 := &code[pc+1]
									if n2.A != n.A && n.Flags&bytecode.FlagDiscard == 0 {
										storage.SetNumber(&regs[n.A], e.Number())
									}
									iv := int32(int64(e.Number()))
									if n2.Op == bytecode.OpShrK {
										storage.SetNumber(&regs[n2.A], float64(iv>>(uint32(n2.C)&31)))
									} else {
										storage.SetNumber(&regs[n2.A], float64(iv&n2.C))
									}
									pc += 2
									continue
								}
								regs[n.A] = e
								pc++
								continue
							}
						}
					}
					if prev := &code[pc-1]; prev.Flags&bytecode.FlagDiscard != 0 {
						storage.SetNumber(&regs[prev.A], float64(j))
					}
					continue
				}
			}
		case bytecode.OpLt:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				regs[i.A] = storage.Bool(x.Number() < y.Number())
				continue
			}
		case bytecode.OpLe:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				regs[i.A] = storage.Bool(x.Number() <= y.Number())
				continue
			}
		case bytecode.OpGt:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				regs[i.A] = storage.Bool(x.Number() > y.Number())
				continue
			}
		case bytecode.OpGe:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				regs[i.A] = storage.Bool(x.Number() >= y.Number())
				continue
			}
		case bytecode.OpEq, bytecode.OpNe:
			// IsLooselyEqual, for the operands it can tell without a call, as in looseEquals:
			// two numbers, one value twice, an undefined or null operand, two objects, and two
			// interned strings, which differ in content when they are different objects.
			x, y := regs[i.B], regs[i.C]
			eq, known := false, true
			if x.IsNumber() && y.IsNumber() {
				eq = x.Number() == y.Number()
			} else if x.RawObject() == y.RawObject() && storage.SamePayload(x, y) {
				eq = true
			} else if xn, yn := x.IsNullish(), y.IsNullish(); xn || yn {
				eq = xn && yn || x.IsHTMLDDA() || y.IsHTMLDDA()
			} else if x.RawObject().HasProperties() && y.RawObject().HasProperties() {
				// Neither x nor y is nullish, so both have an object.
				eq = x.RawObject() == y.RawObject()
			} else if x.RawObject() == y.RawObject() || !x.RawObject().IsInterned() || !y.RawObject().IsInterned() {
				known = false
			}
			if known {
				regs[i.A] = storage.Bool(eq == (i.Op == bytecode.OpEq))
				continue
			}
		case bytecode.OpNot:
			// ToBoolean, for the kinds it can tell without a call, as in OpJumpIf.
			if v := regs[i.B]; v.IsNumber() {
				regs[i.A] = storage.Bool(v.Number() == 0 || v.Number() != v.Number())
				continue
			} else if o := v.RawObject(); o == nil || o.Kind() <= storage.KindFalse {
				regs[i.A] = storage.Bool(true)
				continue
			} else if o.Kind() == storage.KindTrue || o.Kind() >= storage.KindObject {
				// storage.KindHTMLDDA is below storage.KindObject and takes the slow path.
				regs[i.A] = storage.Bool(false)
				continue
			}
		case bytecode.OpJump:
			if int(i.A) >= pc || !ag.Interrupted() {
				pc = int(i.A)
				continue
			}
		case bytecode.OpJumpIf, bytecode.OpJumpIfNot:
			// ToBoolean, for the kinds it can tell without a call.
			v := regs[i.B]
			t, known := false, true
			if o := v.RawObject(); v.IsNumber() {
				t = v.Number() != 0 && v.Number() == v.Number()
			} else if o == nil {
				t = false
			} else if k := o.Kind(); k == storage.KindTrue {
				t = true
			} else if k <= storage.KindFalse {
				t = false
			} else if k >= storage.KindObject {
				// storage.KindHTMLDDA is below storage.KindObject and takes the slow path.
				t = true
			} else {
				known = false
			}
			if known {
				if t == (i.Op == bytecode.OpJumpIf) {
					pc = int(i.A)
				}
				continue
			}
		case bytecode.OpJumpIfNullish:
			if x := regs[i.B]; x.IsNullish() || i.C != 0 && x.IsHTMLDDA() {
				pc = int(i.A)
			}
			continue
		case bytecode.OpJumpIfNotNullish:
			if x := regs[i.B]; !x.IsNullish() && (i.C == 0 || !x.IsHTMLDDA()) {
				pc = int(i.A)
			}
			continue
		case bytecode.OpJumpIfUndef:
			if regs[i.B].IsUndefined() {
				pc = int(i.A)
			}
			continue
		case bytecode.OpJumpIfNotUndef:
			if !regs[i.B].IsUndefined() {
				pc = int(i.A)
			}
			continue
		case bytecode.OpJumpNotLt:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				if !(x.Number() < y.Number()) {
					pc = int(i.A)
				}
				continue
			}
		case bytecode.OpJumpNotLe:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				if !(x.Number() <= y.Number()) {
					pc = int(i.A)
				}
				continue
			}
		case bytecode.OpJumpNotGt:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				if !(x.Number() > y.Number()) {
					pc = int(i.A)
				}
				continue
			}
		case bytecode.OpJumpNotGe:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				if !(x.Number() >= y.Number()) {
					pc = int(i.A)
				}
				continue
			}
		case bytecode.OpJumpNotEq, bytecode.OpJumpNotNe:
			// The same cases as OpEq.
			x, y := regs[i.B], regs[i.C]
			eq, known := false, true
			if x.IsNumber() && y.IsNumber() {
				eq = x.Number() == y.Number()
			} else if x.RawObject() == y.RawObject() && storage.SamePayload(x, y) {
				eq = true
			} else if xn, yn := x.IsNullish(), y.IsNullish(); xn || yn {
				eq = xn && yn || x.IsHTMLDDA() || y.IsHTMLDDA()
			} else if x.RawObject().HasProperties() && y.RawObject().HasProperties() {
				// Neither x nor y is nullish, so both have an object.
				eq = x.RawObject() == y.RawObject()
			} else if x.RawObject() == y.RawObject() || !x.RawObject().IsInterned() || !y.RawObject().IsInterned() {
				known = false
			}
			if known {
				if eq != (i.Op == bytecode.OpJumpNotEq) {
					pc = int(i.A)
				}
				continue
			}
		case bytecode.OpJumpNotSEq:
			// All cases of IsStrictlyEqual except two distinct string or BigInt heap values.
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				if x.Number() != y.Number() {
					pc = int(i.A)
				}
				continue
			} else if x.RawObject() == y.RawObject() {
				if !storage.SamePayload(x, y) {
					pc = int(i.A)
				}
				continue
			} else if x.IsUndefined() || y.IsUndefined() || x.RawObject().Kind() != y.RawObject().Kind() ||
				(x.RawObject().Kind() != storage.KindString && x.RawObject().Kind() != storage.KindBigInt) ||
				x.RawObject().IsInterned() && y.RawObject().IsInterned() {
				pc = int(i.A)
				continue
			}
		case bytecode.OpJumpNotSNe:
			// The same cases as OpJumpNotSEq.
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				if x.Number() == y.Number() {
					pc = int(i.A)
				}
				continue
			} else if x.RawObject() == y.RawObject() {
				if storage.SamePayload(x, y) {
					pc = int(i.A)
				}
				continue
			} else if x.IsUndefined() || y.IsUndefined() || x.RawObject().Kind() != y.RawObject().Kind() ||
				(x.RawObject().Kind() != storage.KindString && x.RawObject().Kind() != storage.KindBigInt) ||
				x.RawObject().IsInterned() && y.RawObject().IsInterned() {
				continue
			}
		case bytecode.OpStrictEq, bytecode.OpStrictNe:
			// The same cases as OpJumpNotSEq.
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				regs[i.A] = storage.Bool((x.Number() == y.Number()) == (i.Op == bytecode.OpStrictEq))
				continue
			} else if x.RawObject() == y.RawObject() {
				regs[i.A] = storage.Bool(storage.SamePayload(x, y) == (i.Op == bytecode.OpStrictEq))
				continue
			} else if x.IsUndefined() || y.IsUndefined() || x.RawObject().Kind() != y.RawObject().Kind() ||
				(x.RawObject().Kind() != storage.KindString && x.RawObject().Kind() != storage.KindBigInt) ||
				x.RawObject().IsInterned() && y.RawObject().IsInterned() {
				regs[i.A] = storage.Bool(i.Op != bytecode.OpStrictEq)
				continue
			}
		case bytecode.OpJumpNotLtK:
			if x := regs[i.B]; x.IsNumber() {
				if !(x.Number() < fp.Consts()[i.C].Number()) {
					pc = int(i.A)
				}
				continue
			}
		case bytecode.OpJumpNotLeK:
			if x := regs[i.B]; x.IsNumber() {
				if !(x.Number() <= fp.Consts()[i.C].Number()) {
					pc = int(i.A)
				}
				continue
			}
		case bytecode.OpJumpNotGtK:
			if x := regs[i.B]; x.IsNumber() {
				if !(x.Number() > fp.Consts()[i.C].Number()) {
					pc = int(i.A)
				}
				continue
			}
		case bytecode.OpJumpNotGeK:
			if x := regs[i.B]; x.IsNumber() {
				if !(x.Number() >= fp.Consts()[i.C].Number()) {
					pc = int(i.A)
				}
				continue
			}
		case bytecode.OpJumpNotSEqK:
			if x := regs[i.B]; !x.IsNumber() || x.Number() != fp.Consts()[i.C].Number() {
				pc = int(i.A)
			}
			continue
		case bytecode.OpJumpNotSNeK:
			if x := regs[i.B]; x.IsNumber() && x.Number() == fp.Consts()[i.C].Number() {
				pc = int(i.A)
			}
			continue
		case bytecode.OpJumpNotSEqP:
			if regs[i.B].RawObject() != primObjects[i.C] {
				pc = int(i.A)
			}
			continue
		case bytecode.OpJumpNotSNeP:
			if regs[i.B].RawObject() == primObjects[i.C] {
				pc = int(i.A)
			}
			continue
		case bytecode.OpJumpIfInt:
			if x := regs[i.B]; x.IsNumber() && x.Number() == float64(i.C) {
				pc = int(i.A)
			}
			continue
		case bytecode.OpInstanceof:
			// An ordinary function whose prototype property the cache holds, with the
			// @@hasInstance of %Function.prototype%: OrdinaryHasInstance walks the prototype
			// chain of b, unless a proxy is on it.
			if co := regs[i.C].RawObject(); co != nil && !ag.Interrupted() {
				c := &fp.Caches()[code[pc].A]
				if co.Shape() == c.Shape() && c.Kind() == storage.CacheOwn && c.Epoch() == ag.ProtoEpoch() && co.Class() == storage.ClassFunction && co.Fn() != nil && co.Fn().Bound() == nil {
					if p := co.Raw().Slot(int(c.Slot())); p.IsObject() {
						r, known := false, true
						if o := regs[i.B]; o.IsObject() {
							for steps, h := 0, o.RawObject(); ; steps++ {
								if steps >= poll.Interval {
									known = false
									break
								}
								if h.Class() == storage.ClassProxy {
									known = false
									break
								}
								if h = h.Shape().Proto(); h == nil {
									break
								}
								if h == p.RawObject() {
									r = true
									break
								}
							}
						}
						if known {
							if validateExec {
								ag.active.checkInstanceofHit(fp, pc-1, regs[i.B], co, c.Slot(), r)
							}
							regs[i.A] = storage.Bool(r)
							pc++
							if i.FuseCompound {
								n := &code[pc]
								if r == (n.Op == bytecode.OpJumpIf) {
									pc = int(n.A)
								} else {
									pc++
								}
							}
							continue
						}
					}
				}
			}
		case bytecode.OpArrayPush:
			if o := regs[i.A].RawObject(); o.Raw().IsPacked() {
				// A new length of 0 has wrapped around past the largest array length, which the slow
				// path handles.
				if o.Raw().HasWritableNums() {
					if v := regs[i.B]; v.IsNumber() {
						if nums := o.Raw().Nums(); len(nums) < cap(nums) && uint32(len(nums)+1) != 0 {
							n := len(nums)
							o.Raw().ExtendNums(n + 1)
							o.Raw().SetNum(n, v.Number())
							o.Raw().SetLength(uint32(n + 1))
							continue
						}
					}
				} else if v := regs[i.B]; v.IsNumber() {
					if iv := int32(v.Number()); float64(iv) == v.Number() && (iv != 0 || math.Float64bits(v.Number()) == 0) {
						if ints := o.Raw().Ints(); len(ints) < cap(ints) && uint32(len(ints)+1) != 0 {
							n := len(ints)
							o.Raw().ExtendInts(n + 1)
							o.Raw().SetInt(n, iv)
							o.Raw().SetLength(uint32(n + 1))
							continue
						}
					}
				}
			} else if n := o.Raw().BoxedElemCount(); n < o.Raw().BoxedElemRoom() && uint32(n+1) != 0 {
				o.Raw().ExtendElems(n + 1)
				o.Raw().SetElem(n, regs[i.B])
				o.Raw().SetLength(uint32(n + 1))
				continue
			}
		case bytecode.OpDefineFieldK:
			o := regs[i.A].RawObject()
			if c := &fp.Caches()[i.B]; o.Shape() == c.Shape() && c.Kind() == storage.CacheAdd && o.Kind() != storage.KindArray && o.IsPlainFieldTarget() {
				if n := o.Raw().SlotCount(); n < o.Raw().SlotRoom() {
					if validateExec {
						ag.active.checkDefineHit(fp, pc-1, o, fp.Keys()[i.B], c.Next())
					}
					o.Raw().SetShape(c.Next())
					o.Raw().ExtendSlots(n + 1)
					o.Raw().SetSlot(n, regs[i.C])
					continue
				}
			}
		case bytecode.OpGetMethod, bytecode.OpCall, bytecode.OpCallUndef, bytecode.OpCallCall:
			op, a, b, cArg, fuse := i.Op, i.A, i.B, i.C, i.FuseNext
			if op == bytecode.OpGetMethod {
				// A data property read through the cache, as in OpGetProp's case. An immediately
				// following OpCall on the same register runs here too.
				// The this value goes in place first, as the case in exec does too, so that it
				// does not stay in registers across the tests of the cache.
				v := regs[b]
				regs[a+1] = v
				o := v.RawObject()
				if o == nil {
					break
				}
				c := &fp.Caches()[cArg]
			getMethod:
				e := c.First()
				if o.Shape() != e.Shape() {
					e = c.Second()
					if o.Shape() != e.Shape() {
						p := c.Overflow()
						if p != nil {
							e = p.Entry(o.Shape())
						}
						if p == nil || e == nil {
							// A number reads through the cache as Number.prototype, as in OpGetProp.
							if !o.IsNumber() {
								break
							}
							o = ag.active.realm.Intrinsic(storage.IntrinsicNumberPrototype)
							goto getMethod
						}
					}
				}
				var m storage.Value
				if e.Kind() != storage.CacheOwn {
					if e.Kind() != storage.CacheProto || e.Epoch() != ag.ProtoEpoch() {
						if !o.IsNumber() {
							break
						}
						o = ag.active.realm.Intrinsic(storage.IntrinsicNumberPrototype)
						goto getMethod
					}
					m = *e.Ref()
				} else {
					m = o.Raw().Slot(int(e.Slot()))
				}
				if validateExec {
					ag.active.checkEntryRead(fp, pc-1, v, o, fp.Keys()[cArg], e)
				}
				n := &code[pc]
				regs[a] = m
				if n.Op != bytecode.OpCall || n.B != a {
					continue
				}
				op, a, b, cArg, fuse = bytecode.OpCall, n.A, n.B, n.C, n.FuseNext
				pc++
			}
			if ag.Interrupted() {
				break
			}
			// f is the callee and first the register of its first argument. The this value is in
			// the register before first, and is read only once the frame is certain, so that it
			// takes no registers while the frame is checked.
			f, first, argc := regs[b].RawObject(), int(b)+2, int(cArg)
			if op == bytecode.OpCallCall {
				if f == nil || f != ag.active.realm.Intrinsic(storage.IntrinsicFunctionPrototypeCall) {
					f = nil
				} else {
					f, first, argc = regs[b+1].RawObject(), int(b)+3, max(argc-1, 0)
				}
			}
			if !fp.HeapRegs() && f != nil && f.Fn() != nil {
				if c := f.Fn().Code(); c != nil && c.InlineFrames() && c.Realm() == fp.Realm() {
					n := len(ag.frames)
					if n < cap(ag.frames) {
						if lk := c.LeafKind(); lk != storage.LeafNone {
							if lk <= storage.LeafReturnParam {
								if validateExec {
									ag.active.checkLeafBasic(c, f)
								}
								v := c.LeafValue()
								if lk == storage.LeafReturnParam && int(c.LeafIndex()) < argc {
									v = regs[first+int(c.LeafIndex())]
								}
								regs[a] = v
								if fuse && v.IsNumber() {
									goto addLoaded
								}
								continue
							}
							if lk < storage.LeafThisPropLength {
								switch lk {
								case storage.LeafStepUpval:
									if p := f.Fn().Upvals()[c.LeafIndex()].Ref(); p.IsNumber() {
										if validateExec {
											ag.active.checkLeafBasic(c, f)
										}
										p.UpdateNumber(p.Number() + c.LeafStep())
										regs[a] = storage.Undefined
										continue
									}
								case storage.LeafBinaryNum:
									if int(c.LeafIndex()) < argc && int(c.LeafIndex2()) < argc {
										if x, y := regs[first+int(c.LeafIndex())], regs[first+int(c.LeafIndex2())]; x.IsNumber() && y.IsNumber() {
											if validateExec {
												ag.active.checkLeafBasic(c, f)
											}
											var res float64
											switch c.LeafOp() {
											case bytecode.OpAdd:
												res = x.Number() + y.Number()
											case bytecode.OpSub:
												res = x.Number() - y.Number()
											default:
												res = x.Number() * y.Number()
											}
											storage.SetNumber(&regs[a], res)
											if fuse {
												goto addLoaded
											}
											continue
										}
									}
								case storage.LeafParamProp:
									if int(c.LeafIndex()) < argc {
										if pv := regs[first+int(c.LeafIndex())]; pv.IsObject() {
											po := pv.RawObject()
											if e := c.LeafCache().Entry(po.Shape()); e != nil {
												if e.Kind() == storage.CacheOwn {
													if validateExec {
														ag.active.checkLeafParamProp(c, f, pv, po, e)
													}
													v := po.Raw().Slot(int(e.Slot()))
													regs[a] = v
													if fuse && v.IsNumber() {
														goto addLoaded
													}
													continue
												} else if e.Kind() == storage.CacheProto && e.Epoch() == ag.ProtoEpoch() {
													if validateExec {
														ag.active.checkLeafParamProp(c, f, pv, po, e)
													}
													v := *e.Ref()
													regs[a] = v
													if fuse && v.IsNumber() {
														goto addLoaded
													}
													continue
												}
											}
										}
									}
								case storage.LeafParamInstanceof:
									if gc := c.LeafGlobal(); gc.Holder() != nil && gc.Holder().Shape() == gc.Shape() && !ag.Interrupted() {
										gv := *gc.Ref()
										if co := gv.RawObject(); co != nil {
											lc := c.LeafCache()
											if co.Shape() == lc.Shape() && lc.Kind() == storage.CacheOwn && lc.Epoch() == ag.ProtoEpoch() && co.Class() == storage.ClassFunction && co.Fn() != nil && co.Fn().Bound() == nil {
												if p := co.Raw().Slot(int(lc.Slot())); p.IsObject() {
													r, known := false, true
													if int(c.LeafIndex()) < argc {
														if o := regs[first+int(c.LeafIndex())]; o.IsObject() {
															for steps, h := 0, o.RawObject(); ; steps++ {
																if steps >= poll.Interval {
																	known = false
																	break
																}
																if h.Class() == storage.ClassProxy {
																	known = false
																	break
																}
																if h = h.Shape().Proto(); h == nil {
																	break
																}
																if h == p.RawObject() {
																	r = true
																	break
																}
															}
														}
													}
													if known {
														if validateExec {
															var arg storage.Value
															if int(c.LeafIndex()) < argc {
																arg = regs[first+int(c.LeafIndex())]
															}
															ag.active.checkLeafParamInstanceof(c, f, arg, co, r)
														}
														regs[a] = storage.Bool(r)
														continue
													}
												}
											}
										}
									}
								}
							} else {
								if op != bytecode.OpCallUndef && (op != bytecode.OpCallCall || cArg > 0) {
									if tv := regs[first-1]; tv.IsObject() {
										to := tv.RawObject()
										switch lk {
										case storage.LeafThisPropLength:
											if e := c.LeafCache().Entry(to.Shape()); e != nil && e.Kind() == storage.CacheOwn {
												if ao := to.Raw().Slot(int(e.Slot())).RawObject(); ao != nil && ao.Kind() == storage.KindArray {
													if validateExec {
														ag.active.checkLeafThisPropLength(c, f, tv, to, e, ao)
													}
													storage.SetNumber(&regs[a], float64(ao.Length()))
													if fuse {
														goto addLoaded
													}
													continue
												}
											}
										case storage.LeafThisPropIndex:
											if int(c.LeafIndex()) < argc {
												if e := c.LeafCache().Entry(to.Shape()); e != nil && e.Kind() == storage.CacheOwn {
													if ao := to.Raw().Slot(int(e.Slot())).RawObject(); ao != nil && ao.Kind() == storage.KindArray && !ao.Raw().IsPacked() {
														if kv := regs[first+int(c.LeafIndex())]; kv.IsNumber() {
															if j := int(kv.Number()); float64(j) == kv.Number() && uint(j) < uint(ao.Raw().BoxedElemCount()) {
																if ev := ao.Raw().Elem(j); !ev.IsHole() {
																	if validateExec {
																		ag.active.checkLeafThisPropIndex(c, f, tv, to, e)
																	}
																	regs[a] = ev
																	if fuse && ev.IsNumber() {
																		goto addLoaded
																	}
																	continue
																}
															}
														}
													}
												}
											}
										case storage.LeafThisPropSetGlobal:
											gc := c.LeafGlobal()
											if h := gc.Holder(); h != nil && h.Shape() == gc.Shape() {
												if e := c.LeafCache().Entry(to.Shape()); e != nil && e.Kind() == storage.CacheOwn {
													if validateExec {
														ag.active.checkLeafThisPropSetGlobal(c, f, tv, to, e)
													}
													to.Raw().SetSlot(int(e.Slot()), *gc.Ref())
													regs[a] = storage.Undefined
													continue
												}
											}
										case storage.LeafThisPropBitGlobal:
											s := to.Shape()
											if e := c.LeafCache().Entry(s); e != nil && e.Kind() == storage.CacheOwn {
												if x := to.Raw().Slot(int(e.Slot())); x.IsNumber() && numconv.InInt64Range(x.Number()) {
													if gc := c.LeafGlobal(); gc.Holder() != nil && gc.Holder().Shape() == gc.Shape() {
														if y := *gc.Ref(); y.IsNumber() && numconv.InInt64Range(y.Number()) {
															if e2 := c.LeafCache2().Entry(s); e2 != nil && e2.Kind() == storage.CacheOwn {
																if validateExec {
																	ag.active.checkLeafThisPropBitGlobal(c, f, tv, to, e, e2)
																}
																xi, yi := int32(int64(x.Number())), int32(int64(y.Number()))
																var res int32
																switch c.LeafOp() {
																case bytecode.OpBitAnd:
																	res = xi & yi
																case bytecode.OpBitOr:
																	res = xi | yi
																default:
																	res = xi ^ yi
																}
																ref := to.Raw().SlotRef(int(e2.Slot()))
																if e2.Slot() == e.Slot() {
																	ref.UpdateNumber(float64(res))
																} else {
																	storage.SetNumber(ref, float64(res))
																}
																regs[a] = storage.Undefined
																continue
															}
														}
													}
												}
											}
										case storage.LeafThisPropSetConst:
											if e := c.LeafCache().Entry(to.Shape()); e != nil && e.Kind() == storage.CacheOwn {
												if validateExec {
													ag.active.checkLeafThisPropSetConst(c, f, tv, to, e)
												}
												to.Raw().SetSlot(int(e.Slot()), c.LeafValue())
												regs[a] = storage.Undefined
												continue
											}
										case storage.LeafThisPropBitOrEqGlobal:
											if e := c.LeafCache().Entry(to.Shape()); e != nil && e.Kind() == storage.CacheOwn {
												if x := to.Raw().Slot(int(e.Slot())); x.IsNumber() && numconv.InInt64Range(x.Number()) {
													if gc1 := c.LeafGlobal(); gc1.Holder() != nil && gc1.Holder().Shape() == gc1.Shape() {
														if y1 := *gc1.Ref(); y1.IsNumber() && numconv.InInt64Range(y1.Number()) {
															if gc2 := c.LeafGlobal2(); gc2.Holder() != nil && gc2.Holder().Shape() == gc2.Shape() {
																if y2 := *gc2.Ref(); y2.IsNumber() {
																	if validateExec {
																		ag.active.checkLeafThisPropBitOrEqGlobal(c, f, tv, to, e)
																	}
																	regs[a] = storage.Bool((int32(int64(x.Number()))&int32(int64(y1.Number()))) != 0 || x.Number() == y2.Number())
																	continue
																}
															}
														}
													}
												}
											}
										case storage.LeafThisPropCmpGlobalProp:
											if e1 := c.LeafCache().Entry(to.Shape()); e1 != nil && e1.Kind() == storage.CacheOwn {
												if v1 := to.Raw().Slot(int(e1.Slot())); v1.IsNumber() {
													if gc := c.LeafGlobal(); gc.Holder() != nil && gc.Holder().Shape() == gc.Shape() {
														if gv := *gc.Ref(); gv.IsObject() {
															goObj := gv.RawObject()
															if e2 := c.LeafCache2().Entry(goObj.Shape()); e2 != nil && e2.Kind() == storage.CacheOwn {
																if v2 := goObj.Raw().Slot(int(e2.Slot())); v2.IsNumber() {
																	if validateExec {
																		ag.active.checkLeafThisPropCmpGlobalProp(c, f, tv, to, e1, gv, goObj, e2)
																	}
																	cond := v1.Number() == v2.Number()
																	if c.LeafOp() == bytecode.OpNe || c.LeafOp() == bytecode.OpStrictNe {
																		cond = !cond
																	}
																	regs[a] = storage.Bool(cond)
																	continue
																}
															}
														}
													}
												}
											}
										case storage.LeafThisPropSelect:
											if e1 := c.LeafCache().Entry(to.Shape()); e1 != nil && e1.Kind() == storage.CacheOwn {
												if v1 := to.Raw().Slot(int(e1.Slot())); v1.IsNumber() {
													if gc := c.LeafGlobal(); gc.Holder() != nil && gc.Holder().Shape() == gc.Shape() {
														if gv := *gc.Ref(); gv.IsObject() {
															goObj := gv.RawObject()
															if e2 := c.LeafCache2().Entry(goObj.Shape()); e2 != nil && e2.Kind() == storage.CacheOwn {
																if v2 := goObj.Raw().Slot(int(e2.Slot())); v2.IsNumber() {
																	ec := c.LeafCache4()
																	if v1.Number() == v2.Number() {
																		ec = c.LeafCache3()
																	}
																	if e3 := ec.Entry(to.Shape()); e3 != nil && e3.Kind() == storage.CacheOwn {
																		if validateExec {
																			ag.active.checkLeafThisPropSelect(c, f, tv, to, e1, gv, goObj, e2, v1.Number() == v2.Number(), e3)
																		}
																		regs[a] = to.Raw().Slot(int(e3.Slot()))
																		continue
																	}
																}
															}
														}
													}
												}
											}
										}
									}
								}
								break
							}
						}
					}
					if c.SimpleNewWrapper() != nil {
						break
					}
					base := ag.frames[n-1].base + first
					if argc > c.Nparams() && c.NeedsExtra() {
						// The callee's registers start above the arguments it needs to keep.
						base += argc
					}
					end := base + c.Nregs() + 1
					// The frames have room for at most maxFrames.
					if end+stackHeadroom <= len(ag.stack) && n < cap(ag.frames) {
						var this storage.Value
						if op != bytecode.OpCallUndef && (op != bytecode.OpCallCall || cArg > 0) {
							this = regs[first-1]
						}
						if site := c.ReturnedProperty(); site != nil && this.IsObject() {
							s := this.RawObject().Shape()
							e := site.Entry(s)
							if e == nil {
								if p := site.Overflow(); p != nil {
									e = p.Entry(s)
								}
							}
							if e != nil {
								if e.Kind() == storage.CacheOwn {
									if validateExec {
										ag.active.checkReturnedProperty(c, this, e)
									}
									regs[a] = this.RawObject().Raw().Slot(int(e.Slot()))
									continue
								} else if e.Kind() == storage.CacheProto && e.Epoch() == ag.ProtoEpoch() {
									if validateExec {
										ag.active.checkReturnedProperty(c, this, e)
									}
									regs[a] = *e.Ref()
									continue
								}
							}
						}
						// Reuse the available stack and frame storage for a prepared call. This builds
						// the same frame as pushFrame and the OpApplyFwd case in exec.
						ag.frames[n-1].pc = pc
						ag.stackHigh = max(ag.stackHigh, end)
						extraBase := -1
						if argc > c.Nparams() && c.NeedsExtra() {
							argBase := base - argc
							extraBase = argBase + c.Nparams()
							for j := range c.Nparams() {
								ag.stack[base+j] = ag.stack[argBase+j]
							}
						}
						if from, to := c.FirstCleared(argc), c.Nclear(); from < to {
							for j := from; j < to; j++ {
								if !ag.stack[base+j].IsUndefined() {
									ag.stack[base+j] = storage.Value{}
								}
							}
						}
						ag.frames = ag.frames[:n+1]
						ag.framesHigh = max(ag.framesHigh, n+1)
						fr := &ag.frames[n]
						fr.fp, fr.cl, fr.this = c, f, this
						// The callee belongs to the current realm, which is that of the running frame.
						fr.pc, fr.base, fr.ret, fr.plainReturn, fr.argc, fr.extraBase = 0, base, a, c.PlainReturn(), argc, extraBase
						fp, code, pc = c, c.Code(), 0
						regs = ag.stack[base:end]
						if r := c.ThisReg(); r >= 0 && (!c.ThisSloppy() || this.IsObject()) {
							// Do what the first instruction does, and start after it.
							regs[r] = this
							pc = 1
						}
						continue
					}
				} else if c == nil {
					switch argc {
					case 2:
						// Go's min and max of floats handle NaN and signed zero as Math.min and Math.max do.
						if info := f.Fn().Info(); info != nil && info.Extremum() != extremumNone {
							if x, y := regs[first], regs[first+1]; x.IsNumber() && y.IsNumber() {
								if info.Extremum() == ExtremumMin {
									storage.SetNumber(&regs[a], min(x.Number(), y.Number()))
								} else {
									storage.SetNumber(&regs[a], max(x.Number(), y.Number()))
								}
								continue
							}
						}
					case 0, 1:
						if op == bytecode.OpCallUndef || (op == bytecode.OpCallCall && cArg == 0) {
							break
						}
						r := ag.active.realm
						o := regs[first-1].RawObject()
						if o == nil || o.Kind() != storage.KindArray || !o.AllowsDirectElementChanges() || o.Shape() != r.ArrayShape() {
							break
						}
						length := o.Length()
						if argc == 1 && f == r.Intrinsic(storage.IntrinsicArrayPrototypePush) {
							if uint64(length) > storage.MaxArrayIndex || int64(length) >= math.MaxInt || o.Raw().ElemsShared() {
								break
							}
							n := int(length)
							if ag.ProtoElemsDirty() {
								// The summary may describe an indexed prototype in a different chain.
								a := r.Intrinsic(storage.IntrinsicArrayPrototype)
								p := a.Shape().Proto()
								if p != r.Intrinsic(storage.IntrinsicObjectPrototype) || p.Shape().Proto() != nil ||
									a.Raw().BoxedElemCount() != 0 || p.Raw().BoxedElemCount() != 0 || a.Raw().NumCount() != 0 || p.Raw().NumCount() != 0 ||
									a.IsSparse() || p.IsSparse() {
									break
								}
							}
							v := regs[first]
							if o.Raw().HasWritableNums() {
								room := o.Raw().NumRoom()
								if !v.IsNumber() || n != o.Raw().NumCount() || n >= room {
									break
								}
								if n+1 <= maxPushSampleElems && pushSample(uint32(n+1), room) {
									break
								}
								if validateExec {
									ag.active.checkAppend(o)
								}
								o.Raw().ExtendNums(n + 1)
								o.Raw().SetNum(n, v.Number())
							} else if o.Raw().IsPackedInts() {
								room := o.Raw().NumRoom()
								if !v.IsNumber() || n != o.Raw().NumCount() || n >= room {
									break
								}
								iv := int32(v.Number())
								if float64(iv) != v.Number() || (iv == 0 && math.Float64bits(v.Number()) != 0) {
									break
								}
								if n+1 <= maxPushSampleElems && pushSample(uint32(n+1), room) {
									break
								}
								if validateExec {
									ag.active.checkAppend(o)
								}
								o.Raw().ExtendInts(n + 1)
								o.Raw().SetInt(n, iv)
							} else {
								room := o.Raw().BoxedElemRoom()
								if n != o.Raw().BoxedElemCount() || n >= room {
									break
								}
								if n+1 > storage.MinElems && n+1 <= maxPushSampleElems && pushSample(uint32(n+1), room) {
									break
								}
								if validateExec {
									ag.active.checkAppend(o)
								}
								o.Raw().ExtendElems(n + 1)
								o.Raw().SetElem(n, v)
							}
							o.Raw().SetLength(uint32(n + 1))
							storage.SetNumber(&regs[a], float64(n+1))
							continue
						}
						if argc == 0 && f == r.Intrinsic(storage.IntrinsicArrayPrototypePop) {
							if length == 0 {
								regs[a] = storage.Undefined
								continue
							}
							if int64(length) > math.MaxInt || o.Raw().Ext() != nil {
								break
							}
							n := int(length)
							if o.Raw().HasWritableNums() {
								nums := o.Raw().Nums()
								if n != len(nums) || storage.ElemsStorageOversized(n-1, cap(nums)) {
									break
								}
								storage.SetNumber(&regs[a], nums[n-1])
								o.Raw().ExtendNums(n - 1)
							} else if o.Raw().IsPackedInts() {
								ints := o.Raw().Ints()
								if n != len(ints) || storage.ElemsStorageOversized(n-1, cap(ints)) {
									break
								}
								storage.SetNumber(&regs[a], float64(ints[n-1]))
								o.Raw().ExtendInts(n - 1)
							} else {
								if n != o.Raw().BoxedElemCount() || o.Raw().ElemsShared() || storage.ElemsStorageOversized(n-1, o.Raw().BoxedElemRoom()) {
									break
								}
								v := o.Raw().Elem(n - 1)
								if v.IsHole() {
									break
								}
								if !v.IsNumber() {
									o.Raw().SetElem(n-1, storage.Value{})
								}
								o.Raw().ExtendElems(n - 1)
								regs[a] = v
							}
							o.Raw().SetLength(uint32(n - 1))
							continue
						}
					}
				}
			}
		case bytecode.OpReturn, bytecode.OpReturnUndef:
			// The frame is popped as in the OpReturn case in exec, which handles the check for an
			// interruption, generators, upvalues to close, the return out of the loop and a
			// change of realm; a change to the popping belongs in both. The open upvalues are sorted by stack index, so
			// none refers to the registers of the frame when the last one lies below them.
			// The value is read before the tests, so that the instruction need not stay in
			// registers across them.
			r := storage.Value{}
			if i.Op == bytecode.OpReturn {
				r = regs[i.A]
			}
			n := len(ag.frames) - 1
			if done := &ag.frames[n]; done.plainReturn && n != stop && (len(ag.openUpvals) == 0 || ag.openUpvals[len(ag.openUpvals)-1].Index() < done.base) {
				if validateExec {
					if len(done.scopes) != 0 || done.gen != nil || len(done.fp.Code()) >= storage.PollReturnCodeLen {
						panic("engine: plainReturn frame has active scopes, generator, or long code")
					}
				}
				if done.isNew {
					if !r.IsObject() {
						r = done.this
					}
					// Unused frames keep no construction state.
					done.isNew, done.newTarget = false, nil
				}
				ret := done.ret
				ag.frames = ag.frames[:n]
				fr := &ag.frames[n-1]
				fp, code, pc = fr.fp, fr.fp.Code(), fr.pc
				if fp.HeapRegs() {
					regs = fr.gen.regs
				} else {
					regs = ag.stack[fr.base : fr.base+fp.Nregs()+1]
				}
				regs[ret] = r
				if r.IsNumber() && pc > 0 {
					if caller := &code[pc-1]; caller.Op == bytecode.OpCallUndef && caller.FuseNext {
						goto addLoaded
					}
				}
				continue
			}
		case bytecode.OpGetIterator:
			v := regs[i.B]
			r := ag.active.realm
			if o := v.RawObject(); i.C == bytecode.IterSync && o != nil && o.Kind() == storage.KindArray && o.Shape() == r.ArrayShape() && o.AllowsDirectElementChanges() {
				if r.ArrayIterEpoch() == ag.ProtoEpoch() {
					if iter := r.ArrayIterValues(); iter != nil && iter == r.Intrinsic(storage.IntrinsicArrayPrototypeValues) &&
						r.ArrayIterNext() == r.Intrinsic(storage.IntrinsicArrayIteratorPrototypeNext) {
						if validateExec {
							r.CheckPlainArrayIteration(o)
						}
						storage.SetNumber(&regs[i.A], 0)
						regs[i.A+1] = v
						continue
					}
				}
			}
		case bytecode.OpIterNext:
			a, b, c, fuse := i.A, i.B, i.C, i.FuseNext
			if idx := regs[b]; idx.IsUndefined() {
				regs[a] = storage.Undefined
				pc = int(c)
				continue
			} else if idx.IsNumber() {
				o := regs[b+1].RawObject()
				j := uint32(idx.Number())
				if j >= o.Length() {
					// Closing an exhausted iterator does nothing.
					regs[b] = storage.Undefined
					regs[b+1] = storage.Undefined
					regs[a] = storage.Undefined
					pc = int(c)
					continue
				}
				if o.Raw().IsPackedNums() {
					if nums := o.Raw().Nums(); uint(j) < uint(len(nums)) {
						regs[b].UpdateNumber(idx.Number() + 1)
						storage.SetNumber(&regs[a], nums[j])
						if fuse {
							goto addLoaded
						}
						continue
					}
				} else if o.Raw().IsPackedInts() {
					if ints := o.Raw().Ints(); uint(j) < uint(len(ints)) {
						regs[b].UpdateNumber(idx.Number() + 1)
						storage.SetNumber(&regs[a], float64(ints[j]))
						if fuse {
							goto addLoaded
						}
						continue
					}
				} else if uint(j) < uint(o.Raw().BoxedElemCount()) {
					if e := o.Raw().Elem(int(j)); !e.IsHole() {
						regs[b].UpdateNumber(idx.Number() + 1)
						regs[a] = e
						if fuse {
							goto addLoaded
						}
						continue
					}
				}
			}
		case bytecode.OpIterElision:
			if idx := regs[i.A]; idx.IsUndefined() {
				continue
			} else if idx.IsNumber() {
				o := regs[i.A+1].RawObject()
				j := uint32(idx.Number())
				if j >= o.Length() {
					regs[i.A] = storage.Undefined
					regs[i.A+1] = storage.Undefined
					continue
				}
				var has bool
				if o.Raw().IsPacked() {
					has = uint(j) < uint(o.Raw().NumCount())
				} else {
					has = uint(j) < uint(o.Raw().BoxedElemCount()) && !o.Raw().Elem(int(j)).IsHole()
				}
				if has {
					regs[i.A].UpdateNumber(idx.Number() + 1)
					continue
				}
			}
		case bytecode.OpIterClose:
			if it := regs[i.A].RawObject(); it == nil {
				continue
			} else if regs[i.A].IsNumber() {
				if ag.active.realm.ArrayIterFastNoReturn(ag.ProtoEpoch()) {
					if validateExec {
						ag.active.CheckNoIteratorReturn()
					}
					regs[i.A] = storage.Undefined
					regs[i.A+1] = storage.Undefined
					continue
				}
			}
		case bytecode.OpGetArgsIndex:
			// An argument, while the arguments object is not materialized, where the call left
			// it: in a parameter register, or among the surplus arguments below the registers.
			// Once it is, an element that the object stores, as in OpGetIndex. The destination
			// is read before the tests and the argument after them, as in OpGetIndex.
			if a, fuse, k := &regs[i.A], i.FuseNext, regs[i.C]; k.IsNumber() {
				if o := regs[i.B].RawObject(); o == nil {
					fr := &ag.frames[len(ag.frames)-1]
					if j := int(k.Number()); float64(j) == k.Number() && uint(j) < uint(fr.argc) {
						if n := fp.Nparams(); j < n {
							*a = regs[j]
						} else {
							*a = ag.stack[fr.extraBase+j-n]
						}
						if fuse {
							goto addLoaded
						}
						continue
					}
				} else if j := int(k.Number()); float64(j) == k.Number() && uint(j) < uint(o.Raw().BoxedElemCount()) {
					if e := o.Raw().Elem(j); !e.IsHole() {
						*a = e
						if fuse {
							goto addLoaded
						}
						continue
					}
				}
			}
		case bytecode.OpGetArgsIndexInt:
			// The fast paths of OpGetArgsIndex's case for the index c.
			a, j, fuse := i.A, int(i.C), i.FuseNext
			if o := regs[i.B].RawObject(); o == nil {
				fr := &ag.frames[len(ag.frames)-1]
				if uint(j) < uint(fr.argc) {
					if n := fp.Nparams(); j < n {
						regs[a] = regs[j]
					} else {
						regs[a] = ag.stack[fr.extraBase+j-n]
					}
					if fuse {
						goto addLoaded
					}
					continue
				}
			} else if uint(j) < uint(o.Raw().BoxedElemCount()) {
				if e := o.Raw().Elem(j); !e.IsHole() {
					regs[a] = e
					if fuse {
						goto addLoaded
					}
					continue
				}
			}
		case bytecode.OpSetIndexInt:
			// The fast paths of OpSetIndex's case, in the same order, for the key b. The stores to
			// typed arrays of Int32, Uint32 and Float64 elements also do a fused store of the next
			// instruction.
			j, rhsReg, fuse := int(i.B), i.C, i.FuseNext
			if o := regs[i.A].RawObject(); o != nil {
				if o.Raw().IsPacked() {
					if o.Raw().HasWritableNums() {
						nums := o.Raw().Nums()
						if uint(j) < uint(len(nums)) {
							if v := regs[rhsReg]; v.IsNumber() {
								o.Raw().SetNum(j, v.Number())
								continue
							}
							break
						} else if j == len(nums) && j < cap(nums) && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() && uint(j) <= storage.MaxArrayIndex {
							if v := regs[rhsReg]; v.IsNumber() {
								switch {
								case o.Kind() == storage.KindArray && uint32(j) == o.Length() && o.Shape() == ag.active.realm.ArrayShape():
									if validateExec {
										ag.active.checkAppend(o)
									}
									o.Raw().ExtendNums(j + 1)
									o.Raw().SetNum(j, v.Number())
									o.Raw().SetLength(uint32(j + 1))
									continue
								case o.Kind() == storage.KindObject && o.Class() == storage.ClassObject &&
									o.Shape().Proto() == ag.active.realm.Intrinsic(storage.IntrinsicObjectPrototype):
									if validateExec {
										ag.active.checkObjectAppend(o)
									}
									o.Raw().ExtendNums(j + 1)
									o.Raw().SetNum(j, v.Number())
									continue
								}
							}
						}
					} else if ints := o.Raw().Ints(); uint(j) < uint(len(ints)) {
						if v := regs[rhsReg]; v.IsNumber() {
							if iv := int32(v.Number()); float64(iv) == v.Number() && (iv != 0 || math.Float64bits(v.Number()) == 0) {
								o.Raw().SetInt(j, iv)
								continue
							}
						}
					} else if j == len(ints) && j < cap(ints) && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() &&
						uint(j) <= storage.MaxArrayIndex && uint32(j) == o.Length() && o.Shape() == ag.active.realm.ArrayShape() {
						if v := regs[rhsReg]; v.IsNumber() {
							if iv := int32(v.Number()); float64(iv) == v.Number() && (iv != 0 || math.Float64bits(v.Number()) == 0) {
								if validateExec {
									ag.active.checkAppend(o)
								}
								o.Raw().ExtendInts(j + 1)
								o.Raw().SetInt(j, iv)
								o.Raw().SetLength(uint32(j + 1))
								continue
							}
						}
					}
					break
				}
				if n := o.Raw().BoxedElemCount(); uint(j) < uint(n) {
					if !o.Raw().ElemsShared() && (!o.Raw().Elem(j).IsHole() ||
						o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() && o.Kind() == storage.KindArray && o.Shape() == ag.active.realm.ArrayShape()) {
						if v := regs[rhsReg]; v.IsNumber() {
							storage.SetNumber(o.Raw().ElemRef(j), v.Number())
						} else {
							o.Raw().SetElem(j, v)
						}
						continue
					}
					break
				} else if j == n && j < o.Raw().BoxedElemRoom() && !o.Raw().ElemsShared() && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() &&
					o.Kind() == storage.KindArray && o.Shape() == ag.active.realm.ArrayShape() && uint32(j) < o.Length() {
					if validateExec {
						ag.active.checkObjectAppend(o)
					}
					o.Raw().ExtendElems(j + 1)
					if v := regs[rhsReg]; v.IsNumber() {
						storage.SetNumber(o.Raw().ElemRef(j), v.Number())
					} else {
						o.Raw().SetElem(j, v)
					}
					continue
				}
				if t, ok := o.Raw().Ext().(*storage.TypedArray); ok && t.IsNumberStore() {
					if typ := t.ElementType(); typ != element.Float16 {
						if x := regs[rhsReg]; x.IsNumber() && !t.IsLengthTracking() && uint(j) < uint(t.FixedLength()) && numconv.InInt64Range(x.Number()) {
							if s := typ.Size(); t.ByteOffset()+t.FixedLength()*s <= len(t.ArrayBuffer().Bytes()) {
								data := t.ArrayBuffer().Bytes()[t.ByteOffset() : t.ByteOffset()+t.FixedLength()*s]
								b, f := data[j*s:], x.Number()
								if typ == element.Float64 {
									bits := math.Float64bits(f)
									_ = b[7]
									b[0] = byte(bits)
									b[1] = byte(bits >> 8)
									b[2] = byte(bits >> 16)
									b[3] = byte(bits >> 24)
									b[4] = byte(bits >> 32)
									b[5] = byte(bits >> 40)
									b[6] = byte(bits >> 48)
									b[7] = byte(bits >> 56)
									if fuse {
										n := &code[pc]
										if storage.HasElem8(len(data), n.B) {
											if y := regs[n.C]; y.IsNumber() {
												bits2 := math.Float64bits(y.Number())
												b2 := data[uint(n.B)*8:]
												_ = b2[7]
												b2[0] = byte(bits2)
												b2[1] = byte(bits2 >> 8)
												b2[2] = byte(bits2 >> 16)
												b2[3] = byte(bits2 >> 24)
												b2[4] = byte(bits2 >> 32)
												b2[5] = byte(bits2 >> 40)
												b2[6] = byte(bits2 >> 48)
												b2[7] = byte(bits2 >> 56)
												pc++
											}
										}
									}
								} else if typ == element.Int32 || typ == element.Uint32 {
									u := uint64(int64(f))
									_ = b[3]
									b[0] = byte(u)
									b[1] = byte(u >> 8)
									b[2] = byte(u >> 16)
									b[3] = byte(u >> 24)
									if fuse {
										n := &code[pc]
										if storage.HasElem4(len(data), n.B) {
											if y := regs[n.C]; y.IsNumber() && numconv.InInt64Range(y.Number()) {
												u2 := uint64(int64(y.Number()))
												b2 := data[uint(n.B)*4:]
												_ = b2[3]
												b2[0] = byte(u2)
												b2[1] = byte(u2 >> 8)
												b2[2] = byte(u2 >> 16)
												b2[3] = byte(u2 >> 24)
												pc++
											}
										}
									}
								} else if typ == element.Int8 || typ == element.Uint8 {
									b[0] = byte(int64(f))
								} else if typ == element.Float32 {
									bits := math.Float32bits(float32(f))
									_ = b[3]
									b[0] = byte(bits)
									b[1] = byte(bits >> 8)
									b[2] = byte(bits >> 16)
									b[3] = byte(bits >> 24)
								} else if typ == element.Uint8Clamped {
									c := byte(0)
									if f >= 255 {
										c = 255
									} else if f > 0 {
										c = byte(f)
										if r := f - float64(c); r > 0.5 || r == 0.5 && c&1 != 0 {
											c++
										}
									}
									b[0] = c
								} else {
									u := uint64(int64(f))
									_ = b[1]
									b[0] = byte(u)
									b[1] = byte(u >> 8)
								}
								continue
							}
						}
					}
					break
				}
				if j == o.Raw().BoxedElemCount() && j < o.Raw().BoxedElemRoom() && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() {
					switch {
					case o.Kind() == storage.KindArray && uint32(j) == o.Length() && o.Shape() == ag.active.realm.ArrayShape():
						if validateExec {
							ag.active.checkAppend(o)
						}
						o.Raw().ExtendElems(j + 1)
						o.Raw().SetElem(j, regs[rhsReg])
						o.Raw().SetLength(uint32(j + 1))
						continue
					case o.Kind() == storage.KindObject && o.Class() == storage.ClassObject:
						if o.Shape().Proto() == ag.active.realm.Intrinsic(storage.IntrinsicObjectPrototype) {
							if validateExec {
								ag.active.checkObjectAppend(o)
							}
							o.Raw().ExtendElems(j + 1)
							o.Raw().SetElem(j, regs[rhsReg])
							continue
						}
					}
				}
			}
		case bytecode.OpLoopIf:
			// The ToBoolean of OpJumpIf. A pending interruption is handled by exec.
			v := regs[i.B]
			t, known := false, true
			if o := v.RawObject(); v.IsNumber() {
				t = v.Number() != 0 && v.Number() == v.Number()
			} else if o == nil {
				t = false
			} else if k := o.Kind(); k == storage.KindTrue {
				t = true
			} else if k <= storage.KindFalse {
				t = false
			} else if k >= storage.KindObject {
				t = true
			} else {
				known = false
			}
			if known {
				if !t {
					continue
				}
				if !ag.Interrupted() {
					pc = int(i.A)
					continue
				}
			}
		case bytecode.OpLoopLt:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				if !(x.Number() < y.Number()) {
					continue
				}
				if !ag.Interrupted() {
					pc = int(i.A)
					continue
				}
			}
		case bytecode.OpLoopLe:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				if !(x.Number() <= y.Number()) {
					continue
				}
				if !ag.Interrupted() {
					pc = int(i.A)
					continue
				}
			}
		case bytecode.OpLoopGt:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				if !(x.Number() > y.Number()) {
					continue
				}
				if !ag.Interrupted() {
					pc = int(i.A)
					continue
				}
			}
		case bytecode.OpLoopGe:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				if !(x.Number() >= y.Number()) {
					continue
				}
				if !ag.Interrupted() {
					pc = int(i.A)
					continue
				}
			}
		case bytecode.OpLoopLtK:
			if x := regs[i.B]; x.IsNumber() {
				if !(x.Number() < fp.Consts()[i.C].Number()) {
					continue
				}
				if !ag.Interrupted() {
					pc = int(i.A)
					continue
				}
			}
		case bytecode.OpLoopLeK:
			if x := regs[i.B]; x.IsNumber() {
				if !(x.Number() <= fp.Consts()[i.C].Number()) {
					continue
				}
				if !ag.Interrupted() {
					pc = int(i.A)
					continue
				}
			}
		case bytecode.OpLoopGtK:
			if x := regs[i.B]; x.IsNumber() {
				if !(x.Number() > fp.Consts()[i.C].Number()) {
					continue
				}
				if !ag.Interrupted() {
					pc = int(i.A)
					continue
				}
			}
		case bytecode.OpLoopGeK:
			if x := regs[i.B]; x.IsNumber() {
				if !(x.Number() >= fp.Consts()[i.C].Number()) {
					continue
				}
				if !ag.Interrupted() {
					pc = int(i.A)
					continue
				}
			}
		case bytecode.OpLoopSEqP:
			if regs[i.B].RawObject() != primObjects[i.C] {
				continue
			}
			if !ag.Interrupted() {
				pc = int(i.A)
				continue
			}
		case bytecode.OpLoopSNeP:
			if regs[i.B].RawObject() == primObjects[i.C] {
				continue
			}
			if !ag.Interrupted() {
				pc = int(i.A)
				continue
			}
		case bytecode.OpLoopNullish:
			// The kind of an object is read only when it can be an IsHTMLDDA object.
			if x := regs[i.B]; !x.IsNullish() && (i.C == 0 || !ag.madeHTMLDDA || !x.IsHTMLDDA()) {
				continue
			}
			if !ag.Interrupted() {
				pc = int(i.A)
				continue
			}
		case bytecode.OpLoopNotNullish:
			if x := regs[i.B]; x.IsNullish() || i.C != 0 && ag.madeHTMLDDA && x.IsHTMLDDA() {
				continue
			}
			if !ag.Interrupted() {
				pc = int(i.A)
				continue
			}
		case bytecode.OpGetPropAdd:
			// OpGetPropAdd + OpAdd/OpAddK/OpInc/OpDec + OpSetProp compound update fast path.
			// Reading all instruction operands up front while code is still in registers keeps
			// amd64 from spilling the code slice pointer at the dispatch loop head.
			a, b, keyIdx := i.A, i.B, i.C
			n := &code[pc]
			nA, nOp, nC := n.A, n.Op, n.C
			n2 := &code[pc+1]
			n2B := n2.B
			if o := regs[b].RawObject(); o != nil {
				s := o.Shape()
				c := &fp.Caches()[keyIdx]
				c2 := &fp.Caches()[n2B]
				if s == c.Shape() && c.Kind() == storage.CacheOwn && s == c2.Shape() && c2.Kind() == storage.CacheOwn && nOp == bytecode.OpAdd {
					if v := o.Raw().Slot(int(c.Slot())); v.IsNumber() {
						if y := regs[nC]; y.IsNumber() {
							if validateExec {
								ag.active.checkEntryRead(fp, pc-1, regs[b], o, fp.Keys()[keyIdx], c.Entry(s))
								ag.active.checkStoreHit(fp, pc+1, regs[b], fp.Keys()[n2B], o, c2.Slot())
							}
							res := v.Number() + y.Number()
							if nA != a {
								storage.SetNumber(&regs[a], v.Number())
							}
							storage.SetNumber(&regs[nA], res)
							ref := o.Raw().SlotRef(int(c2.Slot()))
							if c2.Slot() == c.Slot() {
								ref.UpdateNumber(res)
							} else {
								storage.SetNumber(ref, res)
							}
							pc += 2
							continue
						}
					}
				} else if e := c.Entry(s); e != nil && e.Kind() == storage.CacheOwn {
					if v := o.Raw().Slot(int(e.Slot())); v.IsNumber() {
						if e2 := c2.Entry(s); e2 != nil && e2.Kind() == storage.CacheOwn {
							var dy float64
							ok := true
							if nOp == bytecode.OpAdd {
								if y := regs[nC]; y.IsNumber() {
									dy = y.Number()
								} else {
									ok = false
								}
							} else if nOp == bytecode.OpAddK {
								dy = fp.Consts()[nC].Number()
							} else if nOp == bytecode.OpInc {
								dy = 1
							} else {
								dy = -1
							}
							if ok {
								if validateExec {
									ag.active.checkEntryRead(fp, pc-1, regs[b], o, fp.Keys()[keyIdx], e)
									ag.active.checkStoreHit(fp, pc+1, regs[b], fp.Keys()[n2B], o, e2.Slot())
								}
								res := v.Number() + dy
								if nA != a {
									storage.SetNumber(&regs[a], v.Number())
								}
								storage.SetNumber(&regs[nA], res)
								ref := o.Raw().SlotRef(int(e2.Slot()))
								if e2.Slot() == e.Slot() {
									ref.UpdateNumber(res)
								} else {
									storage.SetNumber(ref, res)
								}
								pc += 2
								continue
							}
						}
					}
				}
			}
		}
	slow:
		// The fast loop may have pushed or popped stack frames since the last slow dispatch.
		ag.sp = ag.frames[len(ag.frames)-1].top()
		return fp, pc, regs[:len(regs):len(regs)]

	addLoadedIfAdd:
		if code[pc].Op != bytecode.OpAdd {
			continue
		}
	addLoaded:
		// Each instruction that can fuse with an addition checks the hint in its own case,
		// so that its ordinary path branches directly back to dispatch.
		// Read both operands after the first write. The destination can also be the
		// accumulator, or alias a source, an iterator slot or an open upvalue.
		{
			n := &code[pc]
			if x, y := regs[n.B], regs[n.C]; x.IsNumber() && y.IsNumber() {
				if validateExec {
					ag.checkStep(fp, pc, slices.Clip(regs))
				}
				// The accumulator is one of the addends, so it already has the number tag.
				regs[n.A].UpdateNumber(x.Number() + y.Number())
				pc++
			}
		}
		continue

	loopStep:
		// A backward branch reads the registers after the step, including any aliased inputs.
		// Leave branches that need conversion or interruption handling at their original PC.
		n := &code[pc]
		var taken bool
		switch n.Op {
		case bytecode.OpJump:
			taken = true
		case bytecode.OpLoopIf:
			x := regs[n.B]
			if !x.IsNumber() {
				continue
			}
			taken = x.Number() != 0 && x.Number() == x.Number()
		case bytecode.OpLoopLt, bytecode.OpLoopLe, bytecode.OpLoopGt, bytecode.OpLoopGe,
			bytecode.OpLoopLtK, bytecode.OpLoopLeK, bytecode.OpLoopGtK, bytecode.OpLoopGeK:
			x := regs[n.B]
			if !x.IsNumber() {
				continue
			}
			var y float64
			if n.Op >= bytecode.OpLoopLtK {
				y = fp.Consts()[n.C].Number()
			} else {
				v := regs[n.C]
				if !v.IsNumber() {
					continue
				}
				y = v.Number()
			}
			switch n.Op {
			case bytecode.OpLoopLt, bytecode.OpLoopLtK:
				taken = x.Number() < y
			case bytecode.OpLoopLe, bytecode.OpLoopLeK:
				taken = x.Number() <= y
			case bytecode.OpLoopGt, bytecode.OpLoopGtK:
				taken = x.Number() > y
			case bytecode.OpLoopGe, bytecode.OpLoopGeK:
				taken = x.Number() >= y
			}
		default:
			continue
		}
		if validateExec {
			ag.checkStep(fp, pc, slices.Clip(regs))
		}
		pc++
		if taken {
			if ag.Interrupted() {
				goto slow
			}
			pc = int(n.A)
		}
	}
}

const (
	execTierDefault uint8 = iota
	execTierQuiet
	execTierSlow
)

// exec is the interpreter loop. See run.
func (ag *agent) exec(stop int) (result storage.Value, status execStatus) {
	defer func() {
		if r := recover(); r != nil {
			if r != any(errThrow) {
				panic(r)
			}
			if len(ag.frames) > stop {
				ag.sp = ag.frames[len(ag.frames)-1].top()
			}
			status = execPanic
		}
	}()

	fr := &ag.frames[len(ag.frames)-1]
	fp := fr.fp
	pc := fr.pc
	// The active context is that of the running frame wherever exec reads it. runFrame installs it.
	if validateExec {
		ag.enterChecks()
	}
	regs := fr.registers(ag.stack)

	for {
		switch ag.execTier {
		case execTierDefault:
			fp, pc, regs = ag.execFast(stop, fp, pc, regs)
		case execTierQuiet:
			if !fp.HeapRegs() {
				pc = ag.execQuiet(ag.active, fp, pc, regs)
			}
			if validateExec {
				ag.checkStep(fp, pc, slices.Clip(regs))
			}
			pc++
		default:
			if validateExec {
				ag.checkStep(fp, pc, slices.Clip(regs))
			}
			pc++
		}
		i := &fp.Code()[pc-1]

		// The state of a call in preparation, shared by every instruction that ends in a call.
		var (
			f              *storage.Object
			callThis       storage.Value
			firstArgReg    int
			argBase        int
			argc           int
			ret            int32
			isNew          bool
			newTarget      *storage.Object
			methodDeclined bool
		)

		// Slow property operations take their operands by value across reentry.
		var receiver, key, rhs storage.Value
		var setter, name *storage.Object
		var site *storage.PropCache

		// Every instruction that the fast paths above leave, in full.
		switch i.Op {
		case bytecode.OpLoadK:
			regs[i.A] = fp.Consts()[i.B]
		case bytecode.OpLoadInt:
			storage.SetNumber(&regs[i.A], float64(i.B))
		case bytecode.OpLoadUndef:
			regs[i.A] = storage.Undefined
		case bytecode.OpLoadNull:
			regs[i.A] = storage.Null
		case bytecode.OpLoadTrue:
			regs[i.A] = storage.True
		case bytecode.OpLoadFalse:
			regs[i.A] = storage.False
		case bytecode.OpLoadTDZ:
			regs[i.A] = tdz
		case bytecode.OpMove:
			regs[i.A] = regs[i.B]
		case bytecode.OpSeal:
			if o := regs[i.A].RawObject(); o != nil && (o.Kind() == storage.KindString || o.Kind() == storage.KindBigInt) && o.IsExclusive() {
				o.Share()
			}
		case bytecode.OpGetUpval:
			regs[i.A] = ag.frames[len(ag.frames)-1].cl.Fn().Upvals()[i.B].Get()
		case bytecode.OpSetUpval:
			ag.frames[len(ag.frames)-1].cl.Fn().Upvals()[i.B].Set(regs[i.A])
		case bytecode.OpGetUpvalChecked:
			v := ag.frames[len(ag.frames)-1].cl.Fn().Upvals()[i.B].Get()
			if v.RawObject() == tdzObject {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.active.throwTDZ(fp.Keys()[i.C])
			}
			regs[i.A] = v
		case bytecode.OpIncUpval, bytecode.OpDecUpval:
			fr := &ag.frames[len(ag.frames)-1]
			u := fr.cl.Fn().Upvals()[i.A]
			x := u.Get()
			fr.pc = pc
			if x.RawObject() == tdzObject {
				ag.active.throwTDZ(fp.Keys()[i.B])
			}
			d := int64(1)
			if i.Op == bytecode.OpDecUpval {
				d = -1
			}
			v := ag.active.step(x, d)
			regs = ag.reload(regs, ag.frameBase(), fp)
			// Coercion can move the stack and repoint the upvalue.
			u.Set(v)
		case bytecode.OpCheckTDZ:
			if regs[i.A].RawObject() == tdzObject {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.active.throwTDZ(fp.Keys()[i.B])
			}
		case bytecode.OpThrowConstAssign:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.ThrowTypeError("assignment to constant variable '" + wtf8.DisplayUTF8(fp.Keys()[i.A].RawString()) + "'")
		case bytecode.OpThrowError:
			ag.frames[len(ag.frames)-1].pc = pc
			// Error text is an interned constant.
			ag.active.throwError(thrownErrorKinds[i.A], wtf8.DisplayUTF8(fp.Consts()[i.B].RawObject().RawString()))

		case bytecode.OpGetGlobal, bytecode.OpGetGlobalOrUndef:
			goto readProperty
		case bytecode.OpSetGlobal, bytecode.OpPutGlobal:
			rhs = regs[i.A]
			goto writeProperty
		case bytecode.OpCopyPropToGlobal, bytecode.OpResolveGlobal:
			goto readProperty
		case bytecode.OpDeclareGlobalVar:
			ag.frames[len(ag.frames)-1].pc = pc
			var fn storage.Value
			if i.C >= 0 {
				fn = regs[i.C]
			}
			ag.active.declareGlobalVar(fp.Keys()[i.A], int(i.B), fn)
		case bytecode.OpDeclareGlobalLex:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.declareGlobalLex(fp.Keys()[i.A], i.B != 0)
		case bytecode.OpInitGlobalLex:
			ag.active.initGlobalLex(fp.Keys()[i.B], regs[i.A])
		case bytecode.OpCheckGlobalDecl:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.checkGlobalDecl(fp.Keys()[i.A], int(i.B))
		case bytecode.OpDeclareAnnexB:
			ag.frames[len(ag.frames)-1].pc = pc
			regs[i.A] = storage.Bool(ag.active.declareGlobalAnnexB(fp.Keys()[i.B], int(i.C)))

		case bytecode.OpCloseUpvals:
			ag.closeFrameUpvals(&ag.frames[len(ag.frames)-1], int(i.A))
		case bytecode.OpClosure:
			p := fp.Protos()[i.B]
			o, copies := storage.NewClosure(p)
			fn := o.Fn()
			o.Raw().SetShape(ag.active.realm.FunctionShape())
			if p.IsGenerator() || p.IsAsync() {
				o.Raw().SetShape(ag.active.FunctionShapeFor(ag.active.contextOf(p.Realm()).Intrinsic(p.ClosurePrototypeIntrinsic())))
			}
			cur := &ag.frames[len(ag.frames)-1]
			fnUpvals := fn.Upvals()
			for j, d := range p.Upvals {
				switch {
				case !d.Local:
					fnUpvals[j] = cur.cl.Fn().Upvals()[d.Index]
				case d.ByValue:
					u := &copies[0]
					copies = copies[1:]
					u.InitClosed(regs[d.Index])
					fnUpvals[j] = u
				default:
					fnUpvals[j] = ag.captureRegister(cur, int(d.Index))
				}
			}
			regs[i.A] = storage.RawObjectValue(o)

		case bytecode.OpLoadThis:
			regs[i.A] = ag.frames[len(ag.frames)-1].this
		case bytecode.OpLoadThisSloppy:
			t := ag.frames[len(ag.frames)-1].this
			if !t.IsObject() {
				if t.IsNullish() {
					t = storage.RawObjectValue(ag.active.realm.GlobalThis())
				} else {
					t = storage.RawObjectValue(ag.active.ToObject(t))
				}
			}
			regs[i.A] = t
		case bytecode.OpLoadCallee:
			regs[i.A] = storage.RawObjectValue(ag.frames[len(ag.frames)-1].cl)
		case bytecode.OpLoadNewTarget:
			if nt := ag.frames[len(ag.frames)-1].newTarget; nt != nil {
				regs[i.A] = storage.RawObjectValue(nt)
			} else {
				regs[i.A] = storage.Undefined
			}
		case bytecode.OpLoadHome:
			if h := ag.frames[len(ag.frames)-1].cl.Fn().Home(); h != nil {
				regs[i.A] = storage.RawObjectValue(h)
			} else {
				regs[i.A] = storage.Undefined
			}
		case bytecode.OpArguments:
			cur := &ag.frames[len(ag.frames)-1]
			regs[i.A] = storage.RawObjectValue(ag.active.newArguments(cur, i.B != 0))
		case bytecode.OpRestArgs:
			cur := &ag.frames[len(ag.frames)-1]
			var rest *storage.Object
			if int(i.B) < cur.argc {
				rest = ag.active.restArray(cur, int(i.B))
			} else {
				rest = ag.active.NewArray(nil)
			}
			regs[i.A] = storage.RawObjectValue(rest)
		case bytecode.OpGetArgsLength, bytecode.OpGetArgsIndex, bytecode.OpGetArgsIndexInt:
			receiver = regs[i.B]
			if receiver.IsUndefined() {
				// A prototype getter must see the arguments object shared by later reads.
				ag.frames[len(ag.frames)-1].pc = pc
				receiver = ag.active.forwardedArguments(i.B)
			}
			switch i.Op {
			case bytecode.OpGetArgsLength:
				name, site = ag.Key(storage.KeyLength), &fp.Caches()[i.C]
			case bytecode.OpGetArgsIndex:
				key = regs[i.C]
			}
			goto readProperty

		case bytecode.OpGetMethod:
			// The this value is in place before a getter runs.
			regs[i.A+1] = regs[i.B]
			fallthrough
		case bytecode.OpGetProp, bytecode.OpGetPropChain, bytecode.OpGetPropAdd:
			// Data properties in the cache take the fast path above. After an OpGetPropChain
			// that ends up here, the next instruction runs on its own.
			v := regs[i.B]
			c := &fp.Caches()[i.C]
			o := v.RawObject()
			if v.IsNumber() {
				// getNamed starts at Number.prototype for a number. Its own slot
				// stays valid for its shape, and the method receives v as this.
				o = ag.active.realm.Intrinsic(storage.IntrinsicNumberPrototype)
				if c.Kind() == storage.CacheOwn && c.Shape() == o.Shape() {
					if validateExec {
						ag.active.checkEntryRead(fp, pc-1, v, o, fp.Keys()[i.C], c.First())
					}
					regs[i.A] = o.Raw().Slot(int(c.Slot()))
					continue
				}
			}
			if o != nil {
				if e := c.Entry(o.Shape()); e != nil {
					if e.Kind() == storage.CacheGetter && e.Epoch() == ag.ProtoEpoch() {
						if validateExec {
							ag.active.checkGetterHit(fp, pc-1, v, fp.Keys()[i.C], e.Holder())
						}
						f, callThis, argc, ret = e.Holder(), v, 0, i.A
						goto callAbove
					}
					if e.Kind() == storage.CacheOwnGetter {
						if validateExec {
							ag.active.checkOwnGetterHit(fp, pc-1, v, fp.Keys()[i.C], o, e.Slot())
						}
						g := o.AccessorAt(e.Slot()).Getter()
						if g == nil {
							regs[i.A] = storage.Undefined
							continue
						}
						f, callThis, argc, ret = g, v, 0, i.A
						goto callAbove
					}
				}
			}
			receiver, name, site = v, fp.Keys()[i.C], c
			goto readProperty
		case bytecode.OpSetProp:
			v := regs[i.A]
			c := &fp.Caches()[i.B]
			if o := v.RawObject(); o != nil {
				if e := c.Entry(o.Shape()); e != nil {
					switch e.Kind() {
					case storage.CacheAdd:
						if o.HasProperties() && e.Epoch() == ag.ProtoEpoch() && !o.IsProto() {
							if validateExec {
								ag.active.checkAddHit(fp, pc-1, o, fp.Keys()[i.B], e.Next())
							}
							e.AddTo(o, regs[i.C])
							continue
						}
					case storage.CacheSetter:
						if e.Epoch() == ag.ProtoEpoch() {
							if validateExec {
								ag.active.checkSetterHit(fp, pc-1, v, fp.Keys()[i.B], e.Holder())
							}
							setter, receiver, rhs = e.Holder(), v, regs[i.C]
							goto writeProperty
						}
					}
				}
				// A store to the length of a plain array of a number that is a length no
				// greater than the current one runs no code, but a long truncation polls.
				// The kind turns most other receivers away with one load.
				if o.Kind() == storage.KindArray && o.Shape() == ag.active.realm.ArrayShape() && fp.Keys()[i.B] == ag.Key(storage.KeyLength) {
					// NaN fails the comparison.
					if k := regs[i.C]; k.IsNumber() && k.Number() >= 0 && k.Number() <= float64(o.Length()) && float64(uint32(k.Number())) == k.Number() {
						ag.frames[len(ag.frames)-1].pc = pc
						if ag.active.truncateArray(o, uint32(k.Number())) {
							continue
						}
					}
				}
			}
			receiver, name, rhs, site = v, fp.Keys()[i.B], regs[i.C], c
			goto writeProperty
		case bytecode.OpGetLength:
			v := regs[i.B]
			if v.IsString() {
				if validateExec {
					ag.active.checkLengthHit(fp, pc-1, v, float64(v.StringLength()))
				}
				storage.SetNumber(&regs[i.A], float64(v.StringLength()))
				continue
			}
			receiver, name, site = v, ag.Key(storage.KeyLength), &fp.Caches()[i.C]
			goto readProperty
		case bytecode.OpGetIndex:
			receiver, key = regs[i.B], regs[i.C]
			goto readProperty
		case bytecode.OpGetIndexInt:
			receiver = regs[i.B]
			goto readProperty
		case bytecode.OpSetIndex, bytecode.OpSetIndexInt:
			v, k := regs[i.A], storage.Value{}
			if i.Op == bytecode.OpSetIndex {
				k = regs[i.B]
			} else {
				k = storage.Number(float64(i.B))
			}
			if o := v.RawObject(); o != nil && k.IsNumber() {
				if j := int(k.Number()); j == o.ElemCount() && float64(j) == k.Number() && o.AllowsDirectElementChanges() {
					if o.Kind() == storage.KindArray && uint32(j) == o.Length() && o.Shape() == ag.active.realm.ArrayShape() && ag.active.ArrayProtoPlain() {
						// Appending to a plain array, as in the first switch.
						if validateExec {
							ag.active.checkAppend(o)
						}
						ag.frames[len(ag.frames)-1].pc = pc
						// The elements may not fit in boxed storage.
						if o.AppendElem(regs[i.C]) {
							o.Raw().SetLength(o.Length() + 1)
							continue
						}
					}
					if o.Kind() == storage.KindObject && o.Class() == storage.ClassObject && uint(j) <= storage.MaxArrayIndex && ag.active.NewObjectElementsPlain(o) {
						if validateExec {
							ag.active.checkObjectAppend(o)
						}
						ag.frames[len(ag.frames)-1].pc = pc
						if o.AppendElem(regs[i.C]) {
							continue
						}
					}
				}
			}
			receiver, key, rhs = v, k, regs[i.C]
			goto writeProperty
		case bytecode.OpSuperBase:
			ag.frames[len(ag.frames)-1].pc = pc
			regs[i.A] = ag.active.superBase(regs[i.B])
		case bytecode.OpGetSuper:
			ag.frames[len(ag.frames)-1].pc = pc + 1
			ext := fp.Code()[pc]
			pc++
			if ext.B == 0 {
				v, _ := ag.active.getSuper(ag.active.superBase(regs[ext.A]), regs[i.C], regs[i.B])
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = v
				continue
			}
			v, key := ag.active.getSuper(regs[ext.A], regs[i.C], regs[i.B])
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.C] = ag.active.KeyValue(key)
			regs[i.A] = v
		case bytecode.OpSetSuper:
			ag.frames[len(ag.frames)-1].pc = pc + 1
			superBase := regs[fp.Code()[pc].A]
			pc++
			ag.active.setSuper(superBase, regs[i.B], regs[i.C], regs[i.A], i.Strict())
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpDeleteProp:
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.deleteValue(regs[i.B], regs[i.C], i.Strict())
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
			if !fp.HeapRegs() {
				pc = ag.execQuiet(ag.active, fp, pc, regs)
			}
		case bytecode.OpIn:
			ag.frames[len(ag.frames)-1].pc = pc
			o := regs[i.B]
			if !o.IsObject() {
				ag.active.ThrowTypeError("cannot use 'in' operator to search for a key in a non-object")
			}
			var r bool
			if k := ag.active.QueryKey(regs[i.C]); k.Missing() {
				r = ag.active.queryMissing(o.RawObject(), k)
			} else {
				r = ag.active.HasProperty(o.RawObject(), storage.PropKey(k))
			}
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(r)
		case bytecode.OpInstanceof:
			site := &fp.Caches()[fp.Code()[pc].A]
			pc++
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.instanceOf(regs[i.B], regs[i.C], site)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(r)
		case bytecode.OpHasPrivate:
			ag.frames[len(ag.frames)-1].pc = pc
			o := regs[i.B]
			if !o.IsObject() {
				ag.active.ThrowTypeError("cannot use 'in' operator to search for a private field in a non-object")
			}
			_, ok := ag.active.privateStorage(o.RawObject()).Shape().Lookup(regs[i.C].RawObject())
			regs[i.A] = storage.Bool(ok)
		case bytecode.OpGetPrivate:
			v := regs[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			val, getter := ag.active.getPrivate(v, regs[i.C].RawObject())
			if getter != nil {
				f, callThis, argc, ret = getter, v, 0, i.A
				goto callAbove
			}
			regs[i.A] = val
		case bytecode.OpSetPrivate:
			v := regs[i.A]
			ag.frames[len(ag.frames)-1].pc = pc
			if setter := ag.active.setPrivate(v, regs[i.B].RawObject(), regs[i.C]); setter != nil {
				val := regs[i.C]
				argBase = ag.frames[len(ag.frames)-1].top()
				ag.ensureStack(argBase + 1)
				ag.stack[argBase] = val
				regs = ag.reload(regs, ag.frameBase(), fp)
				f, callThis, argc, ret, isNew, newTarget = setter, v, 1, int32(fp.Nregs()), false, nil
				goto call
			}
		case bytecode.OpToPropertyKey:
			v := regs[i.B]
			// The read and the write of a compound assignment convert an index alike.
			if !v.IsUndefined() && (v.RawObject().Kind() == storage.KindString || v.RawObject().Kind() == storage.KindSymbol) || v.IsNumber() && i.C >= 0 && float64(uint32(v.Number())) == v.Number() {
				regs[i.A] = v
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			if i.C >= 0 {
				if b := regs[i.C]; b.IsNullish() {
					ag.active.ThrowTypeError("cannot read properties of " + ag.DisplayString(b) + " (reading '" + ag.DisplayString(v) + "')")
				}
			}
			k := ag.active.KeyValue(ag.active.ToPropertyKey(v))
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = k

		case bytecode.OpAdd:
			x, y := regs[i.B], regs[i.C]
			if v, ok := ag.active.concatPrimitive(x, y, pc); ok {
				regs[i.A] = v
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			if x.IsBigInt() && y.IsBigInt() {
				regs[i.A] = ag.active.addSubBigInts(x, y, false, i.Accumulate())
				if i.Accumulate() && !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			v := ag.active.addValues(x, y)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpAppend:
			x, y := regs[i.A], regs[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			if !x.IsUndefined() && !y.IsUndefined() && x.RawObject().Kind() == storage.KindString && y.RawObject().Kind() == storage.KindString {
				if x.RawObject().IsExclusive() {
					// A string that grows in place stays in the register.
					if ag.active.appendInPlace(x, y) {
						continue
					}
				}
				regs[i.A] = ag.active.appendString(x, y)
				continue
			}
			v := ag.active.addValues(x, y)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpAppendK:
			x, y := regs[i.A], fp.Consts()[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			if !x.IsUndefined() && x.RawObject().Kind() == storage.KindString {
				if x.RawObject().IsExclusive() {
					// A string that grows in place stays in the register.
					if ag.active.appendInPlace(x, y) {
						continue
					}
				}
				regs[i.A] = ag.active.appendString(x, y)
				continue
			}
			v := ag.active.addValues(x, y)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpPrepend:
			x, y := regs[i.A], regs[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			if x.IsString() && y.IsString() {
				if x.RawObject().IsExclusive() && ag.active.prependInPlace(x, y) {
					continue
				}
				regs[i.A] = ag.active.prependString(x, y)
				continue
			}
			v := ag.active.addValues(y, x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpPrependK:
			x, y := regs[i.A], fp.Consts()[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			switch {
			case x.IsString():
				if i.C != 0 {
					regs[i.A] = ag.active.Concat(y, x)
					if !fp.HeapRegs() {
						pc = ag.execQuiet(ag.active, fp, pc, regs)
					}
					continue
				}
				if x.RawObject().IsExclusive() && ag.active.prependInPlace(x, y) {
					continue
				}
				regs[i.A] = ag.active.prependString(x, y)
				continue
			case x.IsNumber() && y.StringByteLength() == 0:
				regs[i.A] = ag.active.NumberToString(x.Number())
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			default:
				v := ag.active.addValues(y, x)
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = v
			}
		case bytecode.OpConcatK:
			x, suffix := regs[i.B], fp.Consts()[i.C]
			ag.frames[len(ag.frames)-1].pc = pc
			switch {
			case x.IsString():
				regs[i.A] = ag.active.Concat(x, suffix)
			case x.IsNumber() && suffix.StringByteLength() == 0:
				regs[i.A] = ag.active.NumberToString(x.Number())
			default:
				v := ag.active.addValues(x, suffix)
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = v
				continue
			}
			if !fp.HeapRegs() {
				pc = ag.execQuiet(ag.active, fp, pc, regs)
			}
		case bytecode.OpMod:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				regs[i.A] = storage.Number(math.Mod(x.Number(), y.Number()))
				continue
			} else if x.IsBigInt64() && y.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				if r, ok := storage.ArithBigInt64(bytecode.OpMod, x.BigInt64Value(), y.BigInt64Value()); ok {
					regs[i.A] = r
					if !fp.HeapRegs() {
						pc = ag.execQuiet(ag.active, fp, pc, regs)
					}
					continue
				}
			}
			goto arith
		case bytecode.OpSub:
			x, y := regs[i.B], regs[i.C]
			if x.IsBigInt() && y.IsBigInt() {
				ag.frames[len(ag.frames)-1].pc = pc
				regs[i.A] = ag.active.subBigInts(x, y)
				continue
			}
			if (x.IsNumber() || x.IsString()) && (y.IsNumber() || y.IsString()) {
				ag.frames[len(ag.frames)-1].pc = pc
				a := x.Number()
				if !x.IsNumber() {
					a = stringToNumberFast(ag.active, x)
				}
				b := y.Number()
				if !y.IsNumber() {
					b = stringToNumberFast(ag.active, y)
				}
				storage.SetNumber(&regs[i.A], a-b)
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			goto arith
		case bytecode.OpMul, bytecode.OpMulAdd, bytecode.OpMulSub:
			x, y := regs[i.B], regs[i.C]
			if x.IsBigInt() && y.IsBigInt() {
				if i.Op == bytecode.OpMulAdd && ag.active.tryMulAddBigInts(regs, fp.Code(), pc-1) {
					accumulate := fp.Code()[pc].Accumulate()
					pc++
					if accumulate && !fp.HeapRegs() {
						pc = ag.execQuiet(ag.active, fp, pc, regs)
					}
					continue
				}
				ag.frames[len(ag.frames)-1].pc = pc
				regs[i.A] = ag.active.mulBigInts(x, y)
				continue
			}
			goto arith
		case bytecode.OpBitOr:
			x, y := regs[i.B], regs[i.C]
			if (x.IsNumber() || x.IsString()) && (y.IsNumber() || y.IsString()) {
				ag.frames[len(ag.frames)-1].pc = pc
				a := x.Number()
				if !x.IsNumber() {
					a = stringToNumberFast(ag.active, x)
				}
				b := y.Number()
				if !y.IsNumber() {
					b = stringToNumberFast(ag.active, y)
				}
				storage.SetNumber(&regs[i.A], float64(numconv.ToInt32(a)|numconv.ToInt32(b)))
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			if x.IsBigInt64() && y.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				storage.SetBigInt64(&regs[i.A], x.BigInt64Value()|y.BigInt64Value())
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			goto arith
		case bytecode.OpDiv, bytecode.OpBitAnd, bytecode.OpBitXor, bytecode.OpShl, bytecode.OpShr:
			if x, y := regs[i.B], regs[i.C]; x.IsBigInt64() && y.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				if r, ok := storage.ArithBigInt64(i.Op, x.BigInt64Value(), y.BigInt64Value()); ok {
					regs[i.A] = r
					if !fp.HeapRegs() {
						pc = ag.execQuiet(ag.active, fp, pc, regs)
					}
					continue
				}
			}
			goto arith
		case bytecode.OpUShr:
			goto arith
		case bytecode.OpExp:
			x, y := regs[i.B], regs[i.C]
			if x.IsNumber() && y.IsNumber() {
				regs[i.A] = storage.Number(numconv.NumberPow(x.Number(), y.Number()))
				continue
			}
			goto arith
		case bytecode.OpAddK:
			x := regs[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.addValues(x, fp.Consts()[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpModK:
			if x := regs[i.B]; x.IsNumber() {
				regs[i.A] = storage.Number(math.Mod(x.Number(), fp.Consts()[i.C].Number()))
				continue
			}
			goto arithK
		case bytecode.OpSubK:
			if x := regs[i.B]; x.IsString() {
				ag.frames[len(ag.frames)-1].pc = pc
				storage.SetNumber(&regs[i.A], stringToNumberFast(ag.active, x)-fp.Consts()[i.C].Number())
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			goto arithK
		case bytecode.OpBitOrK:
			if x := regs[i.B]; x.IsString() {
				ag.frames[len(ag.frames)-1].pc = pc
				a := stringToNumberFast(ag.active, x)
				storage.SetNumber(&regs[i.A], float64(numconv.ToInt32(a)|i.C))
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			goto arithK
		case bytecode.OpMulK, bytecode.OpDivK, bytecode.OpBitAndK, bytecode.OpShlK, bytecode.OpShrK, bytecode.OpUShrK:
			goto arithK
		case bytecode.OpNeg:
			x := regs[i.B]
			if x.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				if xi := x.BigInt64Value(); xi != math.MinInt64 {
					storage.SetBigInt64(&regs[i.A], -xi)
					if !fp.HeapRegs() {
						pc = ag.execQuiet(ag.active, fp, pc, regs)
					}
					continue
				}
			}
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.negate(x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpPlus:
			x := regs[i.B]
			if x.IsNumber() {
				regs[i.A] = x
				continue
			}
			if x.IsString() {
				ag.frames[len(ag.frames)-1].pc = pc
				storage.SetNumber(&regs[i.A], stringToNumberFast(ag.active, x))
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			n := ag.active.ToNumber(x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Number(n)
		case bytecode.OpNot:
			regs[i.A] = storage.Bool(!storage.ToBoolean(regs[i.B]))
		case bytecode.OpBitNot:
			x := regs[i.B]
			if x.IsNumber() && numconv.InInt64Range(x.Number()) {
				regs[i.A] = storage.Number(float64(^int32(int64(x.Number()))))
				continue
			}
			if x.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				storage.SetBigInt64(&regs[i.A], ^x.BigInt64Value())
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.bitNot(x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpToNumeric:
			x := regs[i.B]
			if x.IsNumber() {
				regs[i.A] = x
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.ToNumeric(x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpPostInc, bytecode.OpPostDec, bytecode.OpPostIncGetIndex:
			// After an OpPostIncGetIndex, the next instruction runs on its own.
			x := regs[i.B]
			d := int64(1)
			if i.Op == bytecode.OpPostDec {
				d = -1
			}
			if x.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				if s, ok := storage.Add64(x.BigInt64Value(), d); ok {
					regs[i.A] = x
					storage.SetBigInt64(&regs[i.B], s)
					if !fp.HeapRegs() {
						pc = ag.execQuiet(ag.active, fp, pc, regs)
					}
					continue
				}
			}
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.ToNumeric(x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
			// Stepping a number or a BigInt runs no JavaScript.
			regs[i.B] = ag.active.step(v, d)
		case bytecode.OpToString:
			x := regs[i.B]
			if !x.IsUndefined() && x.RawObject().Kind() == storage.KindString {
				regs[i.A] = x
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			if i.C > 0 {
				ag.active.checkConcatLength(slices.Clip(regs)[i.A-i.C : i.A])
			}
			v := ag.active.ToStringValue(x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpToAddString:
			x := regs[i.B]
			if !x.IsUndefined() && x.RawObject().Kind() == storage.KindString {
				regs[i.A] = x
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			if i.C > 0 {
				ag.active.checkConcatLength(slices.Clip(regs)[i.A-i.C : i.A])
			}
			v := ag.active.addValues(storage.EmptyString(), x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpConcat:
			ag.frames[len(ag.frames)-1].pc = pc
			regs[i.A] = ag.active.ConcatStrings(slices.Clip(regs)[i.B : i.B+i.C])
			if !fp.HeapRegs() {
				pc = ag.execQuiet(ag.active, fp, pc, regs)
			}
		case bytecode.OpCheckConcat:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.checkConcatLength(slices.Clip(regs)[i.B : i.B+i.C])
			if !fp.HeapRegs() {
				pc = ag.execQuiet(ag.active, fp, pc, regs)
			}
		case bytecode.OpTypeof:
			regs[i.A] = ag.TypeofValue(regs[i.B])
		case bytecode.OpInc, bytecode.OpDec, bytecode.OpIncGetIndex:
			// After an OpIncGetIndex, the next instruction runs on its own.
			x := regs[i.B]
			d := int64(1)
			if i.Op == bytecode.OpDec {
				d = -1
			}
			if x.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				if s, ok := storage.Add64(x.BigInt64Value(), d); ok {
					storage.SetBigInt64(&regs[i.A], s)
					if !fp.HeapRegs() {
						pc = ag.execQuiet(ag.active, fp, pc, regs)
					}
					continue
				}
			}
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.step(x, d)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v

		case bytecode.OpLt:
			x, y := regs[i.B], regs[i.C]
			if x.IsBigInt64() && y.IsBigInt64() {
				regs[i.A] = storage.Bool(storage.CompareInt64s(x.BigInt64Value(), y.BigInt64Value()) == storage.CmpLess)
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.compare(x, y, true) == storage.CmpLess
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(r)
		case bytecode.OpLe:
			x, y := regs[i.B], regs[i.C]
			if x.IsBigInt64() && y.IsBigInt64() {
				regs[i.A] = storage.Bool(storage.CompareInt64s(x.BigInt64Value(), y.BigInt64Value()) != storage.CmpGreater)
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			c := ag.active.compare(y, x, false)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(c == storage.CmpGreater || c == storage.CmpEqual)
		case bytecode.OpGt:
			x, y := regs[i.B], regs[i.C]
			if x.IsBigInt64() && y.IsBigInt64() {
				regs[i.A] = storage.Bool(storage.CompareInt64s(x.BigInt64Value(), y.BigInt64Value()) == storage.CmpGreater)
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.compare(y, x, false) == storage.CmpLess
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(r)
		case bytecode.OpGe:
			x, y := regs[i.B], regs[i.C]
			if x.IsBigInt64() && y.IsBigInt64() {
				regs[i.A] = storage.Bool(storage.CompareInt64s(x.BigInt64Value(), y.BigInt64Value()) != storage.CmpLess)
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			c := ag.active.compare(x, y, true)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(c == storage.CmpGreater || c == storage.CmpEqual)
		case bytecode.OpEq, bytecode.OpNe:
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.looseEquals(regs[i.B], regs[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(r == (i.Op == bytecode.OpEq))
		case bytecode.OpStrictEq:
			regs[i.A] = storage.Bool(storage.IsStrictlyEqual(regs[i.B], regs[i.C]))
		case bytecode.OpStrictNe:
			regs[i.A] = storage.Bool(!storage.IsStrictlyEqual(regs[i.B], regs[i.C]))

		case bytecode.OpJump:
			if int(i.A) < pc && ag.Interrupted() {
				// A loop whose condition is not tested at its end jumps backwards with this
				// instruction.
				ag.frames[len(ag.frames)-1].pc = pc
				ag.Poll()
			}
			pc = int(i.A)
		case bytecode.OpJumpIf, bytecode.OpJumpIfNot:
			if storage.ToBoolean(regs[i.B]) == (i.Op == bytecode.OpJumpIf) {
				if int(i.A) < pc && ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpIfNullish:
			if x := regs[i.B]; x.IsNullish() || i.C != 0 && x.IsHTMLDDA() {
				if int(i.A) < pc && ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpIfNotNullish:
			if x := regs[i.B]; !x.IsNullish() && (i.C == 0 || !x.IsHTMLDDA()) {
				if int(i.A) < pc && ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpIfUndef:
			if regs[i.B].IsUndefined() {
				if int(i.A) < pc && ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpIfNotUndef:
			if !regs[i.B].IsUndefined() {
				if int(i.A) < pc && ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpNotLt:
			x, y := regs[i.B], regs[i.C]
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.compare(x, y, true) == storage.CmpLess
			regs = ag.reload(regs, ag.frameBase(), fp)
			if !r {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotLe:
			x, y := regs[i.B], regs[i.C]
			ag.frames[len(ag.frames)-1].pc = pc
			c := ag.active.compare(y, x, false)
			regs = ag.reload(regs, ag.frameBase(), fp)
			if !(c == storage.CmpGreater || c == storage.CmpEqual) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotGt:
			x, y := regs[i.B], regs[i.C]
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.compare(y, x, false) == storage.CmpLess
			regs = ag.reload(regs, ag.frameBase(), fp)
			if !r {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotGe:
			x, y := regs[i.B], regs[i.C]
			ag.frames[len(ag.frames)-1].pc = pc
			c := ag.active.compare(x, y, true)
			regs = ag.reload(regs, ag.frameBase(), fp)
			if !(c == storage.CmpGreater || c == storage.CmpEqual) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotEq, bytecode.OpJumpNotNe:
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.looseEquals(regs[i.B], regs[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
			if r != (i.Op == bytecode.OpJumpNotEq) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotSEq:
			if !storage.IsStrictlyEqual(regs[i.B], regs[i.C]) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotSNe:
			if storage.IsStrictlyEqual(regs[i.B], regs[i.C]) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotLtK:
			x := regs[i.B]
			if !x.IsNumber() {
				ag.frames[len(ag.frames)-1].pc = pc
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, ag.frameBase(), fp)
				if !x.IsNumber() {
					if ag.active.compareBigIntMixed(x, fp.Consts()[i.C]) != storage.CmpLess {
						pc = int(i.A)
					}
					continue
				}
			}
			if !(x.Number() < fp.Consts()[i.C].Number()) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotLeK:
			x := regs[i.B]
			if !x.IsNumber() {
				ag.frames[len(ag.frames)-1].pc = pc
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, ag.frameBase(), fp)
				if !x.IsNumber() {
					if c := ag.active.compareBigIntMixed(x, fp.Consts()[i.C]); c != storage.CmpLess && c != storage.CmpEqual {
						pc = int(i.A)
					}
					continue
				}
			}
			if !(x.Number() <= fp.Consts()[i.C].Number()) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotGtK:
			x := regs[i.B]
			if !x.IsNumber() {
				ag.frames[len(ag.frames)-1].pc = pc
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, ag.frameBase(), fp)
				if !x.IsNumber() {
					if ag.active.compareBigIntMixed(x, fp.Consts()[i.C]) != storage.CmpGreater {
						pc = int(i.A)
					}
					continue
				}
			}
			if !(x.Number() > fp.Consts()[i.C].Number()) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotGeK:
			x := regs[i.B]
			if !x.IsNumber() {
				ag.frames[len(ag.frames)-1].pc = pc
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, ag.frameBase(), fp)
				if !x.IsNumber() {
					if c := ag.active.compareBigIntMixed(x, fp.Consts()[i.C]); c != storage.CmpGreater && c != storage.CmpEqual {
						pc = int(i.A)
					}
					continue
				}
			}
			if !(x.Number() >= fp.Consts()[i.C].Number()) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotSEqK:
			if x := regs[i.B]; !x.IsNumber() || x.Number() != fp.Consts()[i.C].Number() {
				if int(i.A) < pc && ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpNotSNeK:
			if x := regs[i.B]; x.IsNumber() && x.Number() == fp.Consts()[i.C].Number() {
				if int(i.A) < pc && ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpNotSEqP:
			if regs[i.B].RawObject() != primObjects[i.C] {
				if int(i.A) < pc && ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpNotSNeP:
			if regs[i.B].RawObject() == primObjects[i.C] {
				if int(i.A) < pc && ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpIfInt:
			if x := regs[i.B]; x.IsNumber() && x.Number() == float64(i.C) {
				if int(i.A) < pc && ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopIf:
			if storage.ToBoolean(regs[i.B]) {
				if ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopLt, bytecode.OpLoopLe, bytecode.OpLoopGt, bytecode.OpLoopGe:
			x, y := regs[i.B], regs[i.C]
			if x.IsBigInt64() && y.IsBigInt64() {
				cmp := storage.CompareInt64s(x.BigInt64Value(), y.BigInt64Value())
				var r bool
				switch i.Op {
				case bytecode.OpLoopLt:
					r = cmp == storage.CmpLess
				case bytecode.OpLoopLe:
					r = cmp != storage.CmpGreater
				case bytecode.OpLoopGt:
					r = cmp == storage.CmpGreater
				case bytecode.OpLoopGe:
					r = cmp != storage.CmpLess
				}
				if r {
					if ag.Interrupted() {
						ag.frames[len(ag.frames)-1].pc = pc
						ag.Poll()
					}
					pc = int(i.A)
				}
				if !fp.HeapRegs() {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.loopHolds(i.Op, x, y)
			regs = ag.reload(regs, ag.frameBase(), fp)
			if r {
				if ag.Interrupted() {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopLtK, bytecode.OpLoopLeK, bytecode.OpLoopGtK, bytecode.OpLoopGeK:
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.loopHoldsK(i.Op, regs[i.B], fp.Consts()[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
			if r {
				if ag.Interrupted() {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopSEqP, bytecode.OpLoopSNeP, bytecode.OpLoopNullish, bytecode.OpLoopNotNullish:
			if ag.loopHoldsP(i.Op, regs[i.B], i.C) {
				if ag.Interrupted() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}

		case bytecode.OpCallUndef:
			regs[i.B+1] = storage.Undefined
			fallthrough
		case bytecode.OpCall:
			// Calls of ordinary functions that fit take the inline frame of the fast path above.
			b := int(i.B)
			f, callThis, firstArgReg, argc, ret, isNew, newTarget = regs[b].RawObject(), regs[b+1], b+2, int(i.C), i.A, false, nil
			// These kernels only need the caller's PC and can read the arguments in place.
			if f != nil && argc <= 1 && !ag.Interrupted() {
				switch {
				case argc == 1 && f == ag.active.realm.Intrinsic(storage.IntrinsicArrayPrototypePush):
					ag.frames[len(ag.frames)-1].pc = pc
					if v, ok := ArrayPushKernel(ag.active.Quiet(), callThis, regs[firstArgReg]); ok {
						regs[ret] = v
						continue
					}
					methodDeclined = true
				case argc == 0 && f == ag.active.realm.Intrinsic(storage.IntrinsicArrayPrototypePop):
					ag.frames[len(ag.frames)-1].pc = pc
					if v, ok := quiet.ArrayPopKernel(ag.active.Quiet(), callThis); ok {
						regs[ret] = v
						continue
					}
					methodDeclined = true
				}
			}
			goto callRegs
		case bytecode.OpCallCall:
			b := int(i.B)
			if !regs[b].IsUndefined() && regs[b].RawObject() == ag.active.realm.Intrinsic(storage.IntrinsicFunctionPrototypeCall) {
				f, callThis, firstArgReg, argc, ret, isNew, newTarget = regs[b+1].RawObject(), regs[b+2], b+3, int(i.C)-1, i.A, false, nil
				if argc < 0 {
					callThis, argc = storage.Undefined, 0
				}
			} else {
				f, callThis, firstArgReg, argc, ret, isNew, newTarget = regs[b].RawObject(), regs[b+1], b+2, int(i.C), i.A, false, nil
			}
			goto callRegs
		case bytecode.OpApplyFwd, bytecode.OpTailApplyFwd:
			argsReg := fp.Code()[pc].A
			pc++
			b := int(i.B)
			if !regs[argsReg].IsUndefined() || regs[b].IsUndefined() || regs[b].RawObject() != ag.active.realm.Intrinsic(storage.IntrinsicFunctionPrototypeApply) {
				// Once exposed, the arguments object's length and indexed properties can change.
				regs[b+2] = regs[i.C]
				regs[b+3] = ag.active.forwardedArguments(argsReg)
				f, callThis, firstArgReg, argc, ret, isNew, newTarget = regs[b].RawObject(), regs[b+1], b+2, 2, i.A, false, nil
				if i.Op == bytecode.OpTailApplyFwd {
					argBase = ag.frameBase() + firstArgReg
					goto tailCall
				}
				goto callRegs
			}
			if i.Op == bytecode.OpApplyFwd {
				// f.apply(this, arguments) for an ordinary function f written in JavaScript: the
				// arguments of the running function go above its registers, and it resumes after
				// the OpExtra that follows the instruction. It stays out of the fast paths above, so
				// that its tests do not add to the registers that the dispatch loop keeps live.
				if f := regs[b+1].RawObject(); !fp.HeapRegs() && f != nil && f.Fn() != nil && !ag.Interrupted() {
					if c := f.Fn().Code(); c != nil && c.InlineFrames() && c.Realm() == fp.Realm() {
						n := len(ag.frames)
						cur := &ag.frames[n-1]
						argc := cur.argc
						argBase := cur.base + fp.Nregs() + 1
						end := argBase + max(argc, c.Nregs()+1)
						// The frames have room for at most maxFrames.
						if (argc <= fp.Nparams() || cur.extraBase >= 0) && (argc <= c.Nparams() || !c.NeedsExtra()) && end+stackHeadroom <= len(ag.stack) && n < cap(ag.frames) {
							k := min(argc, fp.Nparams())
							for j := range k {
								ag.stack[argBase+j] = regs[j]
							}
							for j := k; j < argc; j++ {
								ag.stack[argBase+j] = ag.stack[cur.extraBase+j-k]
							}
							// The frame is pushed as in OpCall's case in the fast switch.
							this := regs[i.C]
							cur.pc = pc
							ag.stackHigh = max(ag.stackHigh, end)
							if from, to := c.FirstCleared(argc), c.Nclear(); from < to {
								clearFrameRegs(ag.stack[argBase:], from, to)
							}
							ag.frames = ag.frames[:n+1]
							ag.framesHigh = max(ag.framesHigh, n+1)
							fr := &ag.frames[n]
							fr.fp, fr.cl, fr.this = c, f, this
							// The callee belongs to the current realm, which is that of the running frame.
							fr.pc, fr.base, fr.ret, fr.plainReturn, fr.argc, fr.extraBase = 0, argBase, i.A, c.PlainReturn(), argc, -1
							ag.sp = argBase + c.Nregs() + 1
							fp, pc = c, 0
							regs = ag.stack[argBase:ag.sp]
							if r := c.ThisReg(); r >= 0 && (!c.ThisSloppy() || this.IsObject()) {
								regs[r] = this
								pc = 1
							}
							continue
						}
					}
				}
			}
			f, callThis = regs[b+1].RawObject(), regs[i.C]
			goto forward
		case bytecode.OpCallFwd, bytecode.OpTailCallFwd:
			b := int(i.B)
			f, callThis = regs[b].RawObject(), regs[b+1]
			goto forward
		case bytecode.OpCallEvalSpread:
			// A direct eval, or the spread call of the case below for any other function.
			pc++
			ag.frames[len(ag.frames)-1].pc = pc
			if v, ok := ag.active.callEval(slices.Clip(regs), i, int(fp.Code()[pc-1].A), -1); ok {
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = v
				continue
			}
			fallthrough
		case bytecode.OpCallSpread, bytecode.OpNewSpread, bytecode.OpSuperSpread:
			b := int(i.B)
			if i.Op == bytecode.OpSuperSpread && i.C != 0 {
				f, newTarget, ret = regs[b].RawObject(), regs[b+1].RawObject(), i.A
				cur := &ag.frames[len(ag.frames)-1]
				argc = cur.argc
				argBase = cur.top()
				ag.ensureStack(argBase + argc)
				regs = ag.reload(regs, cur.base, fp)
				n := min(argc, fp.Nparams())
				storage.Copy(&ag.Poller, ag.stack[argBase:], slices.Clip(regs)[:n])
				storage.Copy(&ag.Poller, ag.stack[argBase+n:], ag.extraArgs(cur))
				goto superCall
			}
			f, callThis, ret, isNew, newTarget = regs[b].RawObject(), regs[b+1], i.A, false, nil
			argBase = ag.frames[len(ag.frames)-1].top()
			argc = ag.placeSpreadArgs(ag.active, regs[b+2].RawObject(), argBase, pc)
			regs = ag.reload(regs, ag.frameBase(), fp)
			switch i.Op {
			case bytecode.OpNewSpread:
				goto construct
			case bytecode.OpSuperSpread:
				newTarget = regs[b+1].RawObject()
				goto superCall
			}
			goto call
		case bytecode.OpCallEval, bytecode.OpTailCallEval:
			b := int(i.B)
			pc++
			ag.frames[len(ag.frames)-1].pc = pc
			if v, ok := ag.active.callEval(slices.Clip(regs), i, int(fp.Code()[pc-1].A), int(i.C)); ok {
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = v
				continue
			}
			f, callThis, firstArgReg, argc, ret, isNew, newTarget = regs[b].RawObject(), regs[b+1], b+2, int(i.C), i.A, false, nil
			if i.Op == bytecode.OpTailCallEval {
				argBase = ag.frameBase() + firstArgReg
				goto tailCall
			}
			goto callRegs
		case bytecode.OpTailCallUndef:
			regs[i.B+1] = storage.Undefined
			fallthrough
		case bytecode.OpTailCall:
			b := int(i.B)
			f, callThis, argBase, argc, ret, isNew, newTarget = regs[b].RawObject(), regs[b+1], ag.frameBase()+b+2, int(i.C), i.A, false, nil
			goto tailCall
		case bytecode.OpTailCallEvalSpread:
			// A direct eval, or the spread call of the case below for any other function.
			pc++
			ag.frames[len(ag.frames)-1].pc = pc
			if v, ok := ag.active.callEval(slices.Clip(regs), i, int(fp.Code()[pc-1].A), -1); ok {
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = v
				continue
			}
			fallthrough
		case bytecode.OpTailCallSpread:
			b := int(i.B)
			f, callThis, ret, isNew, newTarget = regs[b].RawObject(), regs[b+1], i.A, false, nil
			argBase = ag.sp
			argc = ag.placeSpreadArgs(ag.active, regs[b+2].RawObject(), argBase, pc)
			goto tailCall
		case bytecode.OpNew:
		opNew:
			b := int(i.B)
			site := fp.Code()[pc].A
			pc++
			f, argc, ret = regs[b].RawObject(), int(i.C), i.A
			if f != nil && f.Fn() != nil && f.Fn().Code() != nil && f.Fn().IsConstructor() && !f.Fn().IsDerived() {
				// The common case: a plain constructor function, whose prototype property is cached.
				fnCode := f.Fn().Code()
				c := &fp.Caches()[site]
				var proto storage.Value
				if f.Shape() == c.Shape() && c.Kind() == storage.CacheOwn {
					if validateExec {
						ag.active.checkEntryRead(fp, pc-2, storage.RawObjectValue(f), f, ag.Key(storage.KeyPrototype), c.First())
					}
					proto = f.Raw().Slot(int(c.Slot()))
				} else {
					ag.frames[len(ag.frames)-1].pc = pc
					proto, _ = ag.active.getNamed(storage.RawObjectValue(f), ag.Key(storage.KeyPrototype), c)
					regs = ag.reload(regs, ag.frameBase(), fp)
				}
				if !proto.IsObject() {
					proto = storage.RawObjectValue(fnCode.Realm().Intrinsic(storage.IntrinsicObjectPrototype))
				}
				var shape *storage.Shape
				if proto.RawObject() == c.Holder() && c.Next() != nil && c.Next().Realm() == fnCode.Realm() {
					if validateExec {
						ag.active.checkInstanceShape(fp, pc-2, proto.RawObject(), fnCode.Realm(), c.Next())
					}
					shape = c.Next()
				} else {
					shape = ag.active.ShapeForRealm(proto.RawObject(), fnCode.Realm())
					if c.Kind() == storage.CacheOwn {
						c.SetInstanceShape(proto.RawObject(), shape)
					}
				}
				if fnCode.Caches() == nil {
					fnCode.Prepare()
				}
				if sc := fnCode.SimpleCtor(); sc != nil && !f.Fn().HasFields() && fnCode.Realm() == fp.Realm() && !ag.Interrupted() && len(ag.frames) < maxFrames {
					finalShape := sc.CachedOut()
					if sc.CachedRoot() != shape || sc.CachedEpoch() != ag.ProtoEpoch() {
						finalShape = storage.ResolveSimpleCtor(sc, shape, proto.RawObject(), ag.ProtoEpoch())
					}
					if finalShape != nil {
						inst := storage.NewSimpleInstance(finalShape, sc, regs[b+2:b+2+argc])
						if validateExec {
							ag.active.checkSimpleCtorInstance(fp, pc-2, fnCode, f, shape, proto.RawObject(), finalShape, inst)
						}
						regs[ret] = storage.RawObjectValue(inst)
						goto afterSimpleNew
					}
				}
				if fc := fnCode.ForwardCtor(); fc != nil && fnCode.Realm() == fp.Realm() && fp.Realm().Intrinsic(storage.IntrinsicFunctionPrototypeApply) != nil && !ag.Interrupted() && len(ag.frames)+1 < maxFrames {
					applyFn := fp.Realm().Intrinsic(storage.IntrinsicFunctionPrototypeApply)
					if target, finalShape := fc.Resolve(shape, proto.RawObject(), applyFn, ag.ProtoEpoch()); target != nil {
						tCode := target.Fn().Code()
						if finalShape != nil {
							inst := storage.NewSimpleInstance(finalShape, tCode.SimpleCtor(), regs[b+2:b+2+argc])
							if validateExec {
								ag.active.checkForwardCtor(fp, pc-2, fnCode, shape, proto.RawObject(), applyFn, target, finalShape, inst)
							}
							regs[ret] = storage.RawObjectValue(inst)
							goto afterSimpleNew
						}
						if !fp.HeapRegs() && tCode.InlineFrames() {
							n := len(ag.frames)
							outerBase := ag.frames[n-1].base + b + 2
							tBase := outerBase + max(argc, fnCode.Nregs()+1)
							if argc > fnCode.Nparams() && fnCode.LegacyCallerArguments() {
								outerBase += argc
								tBase = outerBase + fnCode.Nregs() + 1
							}
							if argc > tCode.Nparams() && tCode.NeedsExtra() {
								tBase += argc
							}
							end := tBase + tCode.Nregs() + 1
							if end+stackHeadroom <= len(ag.stack) && n+2 <= cap(ag.frames) {
								if validateExec {
									ag.active.checkForwardCtor(fp, pc-2, fnCode, shape, proto.RawObject(), applyFn, target, nil, nil)
								}
								callThis = storage.RawObjectValue(storage.NewInstance(shape))
								ag.frames[n-1].pc = pc
								ag.stackHigh = max(ag.stackHigh, end)
								argSrc := ag.frames[n-1].base + b + 2
								outerExtraBase := -1
								if outerBase != argSrc {
									outerExtraBase = argSrc + fnCode.Nparams()
									for j := range fnCode.Nparams() {
										ag.stack[outerBase+j] = ag.stack[argSrc+j]
									}
								}
								tExtraBase := -1
								if argc > tCode.Nparams() && tCode.NeedsExtra() {
									tArgStart := tBase - argc
									tExtraBase = tArgStart + tCode.Nparams()
									for j := range argc {
										ag.stack[tArgStart+j] = ag.stack[argSrc+j]
									}
									for j := range tCode.Nparams() {
										ag.stack[tBase+j] = ag.stack[tArgStart+j]
									}
								} else {
									for j := range min(argc, tCode.Nparams()) {
										ag.stack[tBase+j] = ag.stack[argSrc+j]
									}
								}
								if from, to := tCode.FirstCleared(argc), tCode.Nclear(); from < to {
									clearFrameRegs(ag.stack[tBase:], from, to)
								}
								ag.frames = ag.frames[:n+2]
								ag.framesHigh = max(ag.framesHigh, n+2)
								outerFr := &ag.frames[n]
								outerFr.fp, outerFr.cl, outerFr.this = fnCode, f, callThis
								outerFr.pc, outerFr.base, outerFr.ret, outerFr.isNew, outerFr.newTarget, outerFr.plainReturn, outerFr.argc, outerFr.extraBase = len(fnCode.Code())-1, outerBase, ret, true, f, fnCode.PlainReturn(), argc, outerExtraBase
								if fnCode.ThisReg() >= 0 {
									ag.stack[outerBase+int(fnCode.ThisReg())] = callThis
								}
								innerFr := &ag.frames[n+1]
								innerFr.fp, innerFr.cl, innerFr.this = tCode, target, callThis
								innerFr.pc, innerFr.base, innerFr.ret, innerFr.isNew, innerFr.newTarget, innerFr.plainReturn, innerFr.argc, innerFr.extraBase = 0, tBase, int32(fnCode.Nregs()), false, nil, tCode.PlainReturn(), argc, tExtraBase
								ag.sp = end
								fp, pc = tCode, 0
								regs = ag.stack[tBase:end]
								if r := tCode.ThisReg(); r >= 0 {
									regs[r] = callThis
									pc = 1
								}
								continue
							}
						}
					}
				}
				callThis = storage.RawObjectValue(storage.NewInstance(shape))
				if !fp.HeapRegs() && fnCode.InlineNew() && fnCode.Realm() == fp.Realm() && !ag.Interrupted() {
					n := len(ag.frames)
					base := ag.frames[n-1].base + b + 2
					if argc > fnCode.Nparams() && fnCode.NeedsExtra() {
						base += argc
					}
					end := base + fnCode.Nregs() + 1
					if end+stackHeadroom <= len(ag.stack) && n < cap(ag.frames) {
						ag.frames[n-1].pc = pc
						ag.stackHigh = max(ag.stackHigh, end)
						extraBase := -1
						if argc > fnCode.Nparams() && fnCode.NeedsExtra() {
							argBase := base - argc
							extraBase = argBase + fnCode.Nparams()
							for j := range fnCode.Nparams() {
								ag.stack[base+j] = ag.stack[argBase+j]
							}
						}
						if from, to := fnCode.FirstCleared(argc), fnCode.Nclear(); from < to {
							clearFrameRegs(ag.stack[base:], from, to)
						}
						ag.frames = ag.frames[:n+1]
						ag.framesHigh = max(ag.framesHigh, n+1)
						fr := &ag.frames[n]
						fr.fp, fr.cl, fr.this = fnCode, f, callThis
						fr.pc, fr.base, fr.ret, fr.isNew, fr.newTarget, fr.plainReturn, fr.argc, fr.extraBase = 0, base, ret, true, f, fnCode.PlainReturn(), argc, extraBase
						ag.sp = end
						fp, pc = fnCode, 0
						regs = ag.stack[base:end]
						if r := fnCode.ThisReg(); r >= 0 {
							regs[r] = callThis
							pc = 1
						}
						continue
					}
				}
				argBase = ag.placeCallArgs(b+2, argc)
				isNew, newTarget = true, f
				goto call
			} else if f != nil && f.Fn() != nil && f.Fn().Code() != nil && f.Fn().IsConstructor() && f.Fn().IsDerived() {
				fnCode := f.Fn().Code()
				if fnCode.Caches() == nil {
					fnCode.Prepare()
				}
				if !fp.HeapRegs() && fnCode.InlineNew() && fnCode.Realm() == fp.Realm() && !ag.Interrupted() {
					n := len(ag.frames)
					base := ag.frames[n-1].base + b + 2
					if argc > fnCode.Nparams() && fnCode.NeedsExtra() {
						base += argc
					}
					end := base + fnCode.Nregs() + 1
					if end+stackHeadroom <= len(ag.stack) && n < cap(ag.frames) {
						ag.frames[n-1].pc = pc
						ag.stackHigh = max(ag.stackHigh, end)
						extraBase := -1
						if argc > fnCode.Nparams() && fnCode.NeedsExtra() {
							argBase := base - argc
							extraBase = argBase + fnCode.Nparams()
							for j := range fnCode.Nparams() {
								ag.stack[base+j] = ag.stack[argBase+j]
							}
						}
						if from, to := fnCode.FirstCleared(argc), fnCode.Nclear(); from < to {
							clearFrameRegs(ag.stack[base:], from, to)
						}
						ag.frames = ag.frames[:n+1]
						ag.framesHigh = max(ag.framesHigh, n+1)
						fr := &ag.frames[n]
						fr.fp, fr.cl, fr.this = fnCode, f, storage.Undefined
						fr.pc, fr.base, fr.ret, fr.isNew, fr.newTarget, fr.plainReturn, fr.argc, fr.extraBase = 0, base, ret, false, f, false, argc, extraBase
						ag.sp = end
						fp, pc = fnCode, 0
						regs = ag.stack[base:end]
						continue
					}
				}
			}
			argBase = ag.placeCallArgs(b+2, argc)
			goto construct
		afterSimpleNew:
			for pc < len(fp.Code()) {
				next := &fp.Code()[pc]
				if next.Op == bytecode.OpReturn {
					n := len(ag.frames) - 1
					done := &ag.frames[n]
					if !done.plainReturn || n == stop || (len(ag.openUpvals) != 0 && ag.openUpvals[len(ag.openUpvals)-1].Index() >= done.base) {
						break
					}
					if validateExec {
						ag.checkStep(fp, pc, slices.Clip(regs))
						if len(done.scopes) != 0 || done.gen != nil || len(done.fp.Code()) >= storage.PollReturnCodeLen {
							panic("engine: plainReturn frame has active scopes, generator, or long code")
						}
					}
					r := regs[next.A]
					if done.isNew {
						if !r.IsObject() {
							r = done.this
						}
						done.isNew, done.newTarget = false, nil
					}
					callerRet := done.ret
					ag.frames = ag.frames[:n]
					fr := &ag.frames[n-1]
					fp, pc = fr.fp, fr.pc
					if fp.HeapRegs() {
						regs = fr.gen.regs
					} else {
						regs = ag.stack[fr.base : fr.base+fp.Nregs()+1]
					}
					ag.sp = fr.top()
					regs[callerRet] = r
					continue
				}
				if next.Op == bytecode.OpNew {
					if validateExec {
						ag.checkStep(fp, pc, slices.Clip(regs))
					}
					i = next
					pc++
					goto opNew
				}
				break
			}
			continue
		case bytecode.OpSuperCall:
			b := int(i.B)
			f, newTarget, argc, ret = regs[b].RawObject(), regs[b+1].RawObject(), int(i.C), i.A
			argBase = ag.placeCallArgs(b+2, argc)
			goto superCall

		case bytecode.OpReturn, bytecode.OpReturnUndef, bytecode.OpReturnDerived:
			// The fast switch above pops the frame the same way for the returns that need none
			// of the calls here.
			n := len(ag.frames) - 1
			if n != stop && ag.Interrupted() {
				ag.frames[n].pc = pc
				ag.Poll()
			}
			r := storage.Undefined
			if i.Op != bytecode.OpReturnUndef {
				r = regs[i.A]
			}
			done := &ag.frames[n]
			if i.Op == bytecode.OpReturnDerived {
				if !r.IsObject() {
					if !r.IsUndefined() {
						ag.active.throwReturnError(stop, n, pc, ErrorKindType, "derived constructors may only return object or undefined")
					}
					r = regs[i.B]
					if r.RawObject() == tdzObject {
						ag.active.throwReturnError(stop, n, pc, ErrorKindReference, "must call super constructor in derived class before accessing 'this' or returning from derived constructor")
					}
				}
			} else if done.isNew && !r.IsObject() {
				r = done.this
			}
			if g := done.gen; g != nil {
				g.completeAt(pc)
			} else if len(ag.openUpvals) > 0 {
				ag.closeUpvals(done.base)
			}
			ret = done.ret
			*done = frame{}
			ag.frames = ag.frames[:n]
			if n == stop {
				return r, execReturn
			}
			fr := &ag.frames[n-1]
			fp = fr.fp
			pc = fr.pc
			regs = fr.registers(ag.stack)
			ag.sp = fr.top()
			regs[ret] = r
			if fp.Realm() != ag.active.realmPart {
				goto enter
			}
		case bytecode.OpThrow:
			if ag.captureThrowSites {
				ag.thrownAt = throwSite{
					code: fp.Func,
					pc:   pc - 1,
				}
			}
			ag.thrown = regs[i.A]
			goto throw
		case bytecode.OpRethrow:
			v := regs[i.A]
			if i.B >= 0 && v.RawObject() == closeSignal {
				v = regs[i.B]
			}
			ag.restoreException(v)
			goto throw

		case bytecode.OpInitialYield:
			n := len(ag.frames) - 1
			cur := &ag.frames[n]
			g := cur.gen
			g.pc = pc
			g.scopes = cur.scopes
			g.state = genSuspendedStart
			o := ag.active.newGeneratorObject(g)
			ret = cur.ret
			*cur = frame{}
			ag.frames = ag.frames[:n]
			if n == stop {
				return storage.RawObjectValue(o), execReturn
			}
			fr := &ag.frames[n-1]
			fp = fr.fp
			pc = fr.pc
			regs = fr.registers(ag.stack)
			ag.sp = fr.top()
			regs[ret] = storage.RawObjectValue(o)
			if fp.Realm() != ag.active.realmPart {
				goto enter
			}
		case bytecode.OpYield, bytecode.OpAwait:
			n := len(ag.frames) - 1
			cur := &ag.frames[n]
			g := cur.gen
			v := regs[i.B]
			g.resumeReg = i.A
			g.pc = pc
			g.scopes = cur.scopes
			g.state = genSuspendedYield
			g.awaiting = i.Op == bytecode.OpAwait
			g.delegating = i.C != 0
			*cur = frame{}
			ag.frames = ag.frames[:n]
			// A generator only ever runs as the frame its loop was started for.
			return v, execYield
		case bytecode.OpGenFinally:
			if regs[i.A+1].RawObject() == closeSignal {
				g := ag.frames[len(ag.frames)-1].gen
				regs[i.A+1] = g.closeValue
				g.closeValue = storage.Undefined
				regs[i.A] = storage.Number(float64(i.B))
			} else {
				regs[i.A] = storage.Number(1)
			}
		case bytecode.OpGenResumeMode:
			g := ag.frames[len(ag.frames)-1].gen
			regs[i.A] = storage.Number(float64(g.mode))
			g.mode = ResumeNext
		case bytecode.OpYieldDelegateResult:
			ag.frames[len(ag.frames)-1].pc = pc
			r := regs[i.B]
			if !r.IsObject() {
				ag.active.ThrowTypeError("iterator result " + ag.DisplayString(r) + " is not an object")
			}
			done := storage.ToBoolean(ag.active.GetV(r, ag.Key(storage.KeyDone)))
			regs = ag.reload(regs, ag.frameBase(), fp)
			if !done {
				pc = int(i.C)
				continue
			}
			v := ag.active.GetV(r, ag.Key(storage.KeyValue))
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v

		case bytecode.OpNewObject:
			if i.FuseNext && !ag.Interrupted() {
				next := &fp.Code()[pc]
				if src := regs[next.B]; src.IsObject() {
					if clone, ok := ag.active.CloneOrdinaryObject(src.RawObject()); ok {
						regs[i.A] = storage.RawObjectValue(clone)
						pc++
						if !fp.HeapRegs() {
							pc = ag.execQuiet(ag.active, fp, pc, regs)
						}
						continue
					}
				}
			}
			if i.B != 0 {
				regs[i.A] = storage.RawObjectValue(ag.active.NewOrdinaryObjectWithTailRoom(int(i.C)))
				continue
			}
			regs[i.A] = storage.RawObjectValue(ag.active.NewEmptyObjectWithRoom(int(i.C)))
		case bytecode.OpNewObjectLit:
			n := int(fp.Code()[pc].A)
			base := int(i.C)
			pc++
			regs[i.A] = storage.RawObjectValue(storage.NewObjectLit(fp.ObjectLitShapes()[i.B], regs[base:base+n]))
		case bytecode.OpNewArray:
			regs[i.A] = storage.RawObjectValue(ag.active.NewEmptyArrayWithRoom(int(i.C)))
		case bytecode.OpNewArrayK:
			regs[i.A] = storage.RawObjectValue(ag.active.NewArrayOfConstants(fp.Consts()[i.B : i.B+i.C]))
		case bytecode.OpArrayPush:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.arrayAppend(regs[i.A].RawObject(), regs[i.B], storage.Undefined)
		case bytecode.OpArrayHole:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.arrayHole(regs[i.A].RawObject())
		case bytecode.OpArraySpread:
			ag.frames[len(ag.frames)-1].pc = pc
			o := regs[i.A].RawObject()
			limit := -1
			if i.C != 0 {
				limit = MaxCallArgs
			}
			ag.active.appendIterable(o, regs[i.B], limit)
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpSpreadArgs:
			ag.frames[len(ag.frames)-1].pc = pc
			o := ag.active.spreadArgs(regs[i.B])
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.RawObjectValue(o)
		case bytecode.OpRegExp:
			ag.frames[len(ag.frames)-1].pc = pc
			regs[i.A] = storage.RawObjectValue(ag.active.newRegExpLiteral(&fp.RegExps()[i.B]))
		case bytecode.OpRegExpArg:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.lendRegExpLiteral(slices.Clip(regs), i.A, i.C, &fp.RegExps()[i.B])
		case bytecode.OpRegExpMethod:
			ag.frames[len(ag.frames)-1].pc = pc
			site := &fp.RegExps()[i.B]
			key := fp.Keys()[i.C]
			compiled := site.State() != nil
			m, this, ok := ag.active.regExpLiteralMethodFast(site, key, &fp.Caches()[i.C])
			if !ok {
				this = ag.active.newRegExpLiteral(site)
				m = ag.active.GetV(storage.RawObjectValue(this), key)
			}
			if !compiled || !ok {
				regs = ag.reload(regs, ag.frameBase(), fp)
			}
			regs[i.A], regs[i.A+1] = m, storage.RawObjectValue(this)
		case bytecode.OpTemplate:
			regs[i.A] = storage.RawObjectValue(ag.active.templateObject(&fp.Templates()[i.B]))
		case bytecode.OpDefineField:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.defineField(regs[i.A].RawObject(), regs[i.B], regs[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpDefineFieldK:
			o := regs[i.A].RawObject()
			c := &fp.Caches()[i.B]
			if o.IsPlainFieldTarget() && o.Shape() == c.Shape() && c.Kind() == storage.CacheAdd {
				if validateExec {
					ag.active.checkDefineHit(fp, pc-1, o, fp.Keys()[i.B], c.Next())
				}
				c.AddTo(o, regs[i.C])
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.defineFieldK(o, fp.Keys()[i.B], regs[i.C], c)
		case bytecode.OpDefineMethod:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.defineMethod(regs[i.A].RawObject(), regs[i.B], regs[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpDefineAccessor:
			ag.frames[len(ag.frames)-1].pc = pc + 1
			x := fp.Code()[pc]
			pc++
			ag.active.defineAccessor(regs[i.A].RawObject(), regs[i.B], regs[i.C].RawObject(), x.B != 0, x.A != 0)
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpSetFuncName:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.setFuncName(regs[i.A], regs[i.B], int(i.C))
		case bytecode.OpSetHome:
			regs[i.A].RawObject().OwnFunction().SetHome(regs[i.B].RawObject())
		case bytecode.OpCopyProps:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.copyDataProperties(regs[i.A].RawObject(), regs[i.B], nil)
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpCopyPropsExcept:
			ag.frames[len(ag.frames)-1].pc = pc + 1
			n := int(fp.Code()[pc].A)
			pc++
			o := ag.active.NewOrdinaryObject()
			excluded := append([]storage.Value(nil), slices.Clip(regs)[i.C:int(i.C)+n]...)
			ag.active.copyDataProperties(o, regs[i.B], excluded)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.RawObjectValue(o)
		case bytecode.OpSetProto:
			if p := regs[i.B]; p.IsObject() {
				ag.active.SetProto(regs[i.A].RawObject(), p.RawObject())
			} else if p.IsNull() {
				ag.active.SetProto(regs[i.A].RawObject(), nil)
			}
		case bytecode.OpClass:
			ag.frames[len(ag.frames)-1].pc = pc
			parent := storage.Hole
			if i.C >= 0 {
				parent = regs[i.C]
			}
			proto := ag.active.setupClass(regs[i.B].RawObject(), parent)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.RawObjectValue(proto)
		case bytecode.OpPrivateName:
			name := storage.NewPrivateName(fp.Keys()[i.B].RawString())
			if i.C != 0 {
				name.FreezeLength()
			}
			regs[i.A] = storage.RawObjectValue(name)
		case bytecode.OpInitFields:
			if regs[i.A].RawObject().Fn().HasFields() {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.active.initFields(regs[i.A].RawObject(), regs[i.B])
				regs = ag.reload(regs, ag.frameBase(), fp)
			}
		case bytecode.OpAddField:
			ag.frames[len(ag.frames)-1].pc = pc + 1
			kind := int(fp.Code()[pc].A)
			pc++
			ag.active.addClassElement(regs[i.A].RawObject(), regs[i.B], regs[i.C], kind)
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpCheckThisUninit:
			if regs[i.A].RawObject() != tdzObject {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.active.ThrowReferenceError("super constructor may only be called once")
			}
		case bytecode.OpRequireCoercible:
			ag.frames[len(ag.frames)-1].pc = pc
			if regs[i.A].IsUndefined() {
				ag.active.ThrowTypeError("cannot destructure 'undefined' as it is undefined")
			}
			ag.active.ThrowTypeError("cannot destructure 'null' as it is null")

		case bytecode.OpForIn:
			ag.frames[len(ag.frames)-1].pc = pc
			it := ag.active.newForIn(regs[i.B])
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = it
			if !fp.HeapRegs() {
				pc = ag.execQuiet(ag.active, fp, pc, regs)
			}
		case bytecode.OpForInNext:
			ag.frames[len(ag.frames)-1].pc = pc
			k, ok := ag.active.forInNext(regs[i.B].RawObject())
			regs = ag.reload(regs, ag.frameBase(), fp)
			if !ok {
				pc = int(i.C)
				continue
			}
			regs[i.A] = k
			if !fp.HeapRegs() {
				pc = ag.execQuiet(ag.active, fp, pc, regs)
			}
		case bytecode.OpGetIterator:
			v := regs[i.B]
			if i.C == bytecode.IterSync && !v.IsUndefined() && v.RawObject().Kind() == storage.KindArray && ag.active.ArrayIterationPlain(v.RawObject()) {
				// A numeric iterator slot identifies an indexed array with the original next method.
				regs[i.A] = storage.Number(0)
				regs[i.A+1] = v
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			it, next := ag.active.getIterator(v, i.C == bytecode.IterAsync)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = it
			regs[i.A+1] = next
		case bytecode.OpIterNext:
			if idx := regs[i.B]; idx.IsUndefined() {
				regs[i.A] = storage.Undefined
				pc = int(i.C)
				continue
			} else if idx.IsNumber() {
				o := regs[i.B+1].RawObject()
				j := uint32(idx.Number())
				if j >= o.Length() {
					regs[i.B] = storage.Undefined
					regs[i.B+1] = storage.Undefined
					regs[i.A] = storage.Undefined
					pc = int(i.C)
					continue
				}
				if v, ok := storage.Element(o, int64(j)); ok {
					regs[i.B].UpdateNumber(idx.Number() + 1)
					regs[i.A] = v
					continue
				}
				ag.frames[len(ag.frames)-1].pc = pc
				// A getter that throws finishes the iterator.
				regs[i.B] = storage.Undefined
				regs[i.B+1] = storage.Undefined
				v := ag.active.plainArrayIteratorIndex(o, j)
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.B] = storage.Number(idx.Number() + 1)
				regs[i.B+1] = storage.RawObjectValue(o)
				regs[i.A] = v
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			{
				// An iterator whose step throws counts as finished, so that it is not closed.
				it := regs[i.B]
				regs[i.B] = storage.Undefined
				v, st := ag.active.iterNext(it, regs[i.B+1])
				regs = ag.reload(regs, ag.frameBase(), fp)
				switch st {
				case iterValue:
					regs[i.B] = it
					regs[i.A] = v
				case iterDone:
					regs[i.A] = storage.Undefined
					pc = int(i.C)
				default:
					goto throw
				}
			}
		case bytecode.OpIterElision:
			it, next := regs[i.A], regs[i.A+1]
			if it.IsUndefined() {
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			// A throw from next, done or an index getter finishes the iterator.
			regs[i.A] = storage.Undefined
			regs[i.A+1] = storage.Undefined
			if it.IsNumber() {
				o, j := next.RawObject(), uint32(it.Number())
				if j >= o.Length() {
					continue
				}
				if _, ok := storage.Element(o, int64(j)); ok {
					regs[i.A] = storage.Number(it.Number() + 1)
					regs[i.A+1] = next
					continue
				}
				ag.active.plainArrayIteratorIndex(o, j)
				it = storage.Number(it.Number() + 1)
			} else if !ag.active.IteratorStep(it, next) {
				it, next = storage.Undefined, storage.Undefined
			}
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = it
			regs[i.A+1] = next
		case bytecode.OpIterRest:
			ag.frames[len(ag.frames)-1].pc = pc
			if ag.Interrupted() {
				ag.Poll()
			}
			it, next := regs[i.B], regs[i.B+1]
			regs[i.B] = storage.Undefined
			regs[i.B+1] = storage.Undefined
			if it.IsNumber() {
				if a, ok := ag.active.NewArraySlice(next.RawObject(), uint32(it.Number())); ok {
					regs[i.A] = storage.RawObjectValue(a)
					continue
				}
			}
			a := ag.active.iteratorRest(it, next)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.RawObjectValue(a)
		case bytecode.OpIterNextPair:
			// The elements of the next value go to their registers without the value when nothing
			// can tell. When the step has run and something can tell, the pair becomes the value of
			// the following OpIterNext, which is skipped. Otherwise the instructions after this one
			// step the iterator, which is already cleared when the step found it finished.
			b := fp.Code()[pc].A
			pc++
			it, next := regs[i.B], regs[i.B+1]
			if it.IsUndefined() {
				continue
			}
			if it.IsNumber() {
				// A plain array iterated by index, whose element is itself a plain array of at
				// least two elements.
				o, j := next.RawObject(), uint32(it.Number())
				if j >= o.Length() || uint(j) >= uint(o.Raw().BoxedElemCount()) {
					continue
				}
				e := o.Raw().Elem(int(j)).RawObject()
				if e == nil || e.Shape() != ag.active.realm.ArrayShape() || e.Length() < 2 || !ag.PairDestructuringPlain(ag.active.realmPart) {
					continue
				}
				raw := e.Raw()
				var v0, v1 storage.Value
				if raw.BoxedElemCount() >= 2 {
					v0, v1 = raw.Elem(0), raw.Elem(1)
					if v0.IsHole() || v1.IsHole() {
						continue
					}
				} else if nums := raw.Nums(); len(nums) >= 2 {
					v0, v1 = storage.Number(nums[0]), storage.Number(nums[1])
				} else if ints := raw.Ints(); len(ints) >= 2 {
					v0, v1 = storage.Number(float64(ints[0])), storage.Number(float64(ints[1]))
				} else {
					continue
				}
				regs[i.B].UpdateNumber(it.Number() + 1)
				regs[i.A] = v0
				regs[b] = v1
				pc = int(i.C)
				continue
			}
			if next.IsUndefined() || next.RawObject().Fn() == nil || ag.Interrupted() {
				continue
			}
			var x, y storage.Value
			var st quiet.PairStep
			pairRealm := ag.active.realmPart
			if step := iteratorPairStepOf(next.RawObject().Fn(), ag.active.realmPart); step != nil {
				x, y, st = step(storage.IteratorState(it))
				if st == quiet.PairYielded {
					pairRealm = it.RawObject().Shape().Realm()
				}
			} else if next.RawObject() == ag.active.realm.Intrinsic(storage.IntrinsicArrayIteratorPrototypeNext) {
				// Reading an array entry can run JavaScript. A throwing step finishes the iterator.
				ag.frames[len(ag.frames)-1].pc = pc
				regs[i.B] = storage.Undefined
				x, y, st = ag.active.arrayIteratorPairStep(it, next)
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.B] = it
			} else {
				continue
			}
			switch st {
			case quiet.PairYielded:
				if !ag.PairDestructuringPlain(pairRealm) {
					// The outer iterator has stepped. Supply its pair to the ordinary binding.
					regs[fp.Code()[pc].A] = storage.RawObjectValue(pairRealm.NewArrayPair(x, y))
					pc++
					continue
				}
				regs[i.A] = x
				regs[b] = y
				pc = int(i.C)
			case quiet.PairDone:
				regs[i.B] = storage.Undefined
			}
			// A finished iterator is left for the step after this instruction.
		case bytecode.OpIterClose:
			it := regs[i.A]
			if it.RawObject() == nil {
				continue
			}
			regs[i.A] = storage.Undefined
			ag.frames[len(ag.frames)-1].pc = pc
			pending := i.B >= 0 && regs[i.B].RawObject() != closeSignal
			if it.IsNumber() {
				o := regs[i.A+1].RawObject()
				regs[i.A+1] = storage.Undefined
				ag.active.closePlainArrayIterator(o, uint32(it.Number()), pending)
			} else {
				ag.active.iteratorClose(it, pending)
			}
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpIterCall:
			ag.frames[len(ag.frames)-1].pc = pc
			{
				it := regs[i.B]
				m := ag.active.GetMethod(it, fp.Keys()[i.C])
				regs = ag.reload(regs, ag.frameBase(), fp)
				if m == nil {
					regs[i.A] = storage.Undefined
					regs[i.A+1] = storage.False
					continue
				}
				r := ag.active.Call(m, it, regs[i.A])
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = r
				regs[i.A+1] = storage.True
			}
		case bytecode.OpIterReturn:
			ag.frames[len(ag.frames)-1].pc = pc
			{
				it := regs[i.B]
				regs[i.B] = storage.Undefined
				r, ok := ag.active.iterReturn(it)
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = r
				regs[i.A+1] = storage.Bool(ok)
			}
		case bytecode.OpIterCheckResult:
			if !regs[i.A].IsObject() {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.active.throwNotIterResult(regs[i.A])
			}
		case bytecode.OpIterResultValue:
			ag.frames[len(ag.frames)-1].pc = pc
			{
				v, done := ag.active.iterResultValue(regs[i.B])
				regs = ag.reload(regs, ag.frameBase(), fp)
				if done {
					pc = int(i.C)
					continue
				}
				regs[i.A] = v
			}

		case bytecode.OpUsing:
			ag.frames[len(ag.frames)-1].pc = pc
			{
				dc := ag.active.addDisposableOp(regs[i.B], regs[i.A], DisposeHint(i.C))
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = dc
			}
		case bytecode.OpDisposeBegin:
			beginDisposeOp(regs[i.A], regs[i.B], regs[i.C])
		case bytecode.OpDisposeStep:
			ag.frames[len(ag.frames)-1].pc = pc
			{
				v, await := ag.active.disposeStepOp(regs[i.B])
				regs = ag.reload(regs, ag.frameBase(), fp)
				if !await {
					pc = int(i.C)
					continue
				}
				regs[i.A] = v
			}
		case bytecode.OpDisposeError:
			ag.active.disposeError(regs[i.A].RawObject().ExtState().(*DisposeCapability), regs[i.B])
		case bytecode.OpDisposeEnd:
			if v, thrown := endDisposeOp(regs[i.A]); thrown {
				regs[i.A] = storage.Undefined
				ag.restoreException(v)
				goto throw
			}
			regs[i.A] = storage.Undefined

		case bytecode.OpWith:
			ag.frames[len(ag.frames)-1].pc = pc
			o := ag.active.ToObject(regs[i.A])
			cur := &ag.frames[len(ag.frames)-1]
			cur.pushScope(o)
		case bytecode.OpPopScope:
			cur := &ag.frames[len(ag.frames)-1]
			cur.leaveScopes(len(cur.scopes) - 1)
		case bytecode.OpResolveName:
			ag.frames[len(ag.frames)-1].pc = pc
			o := ag.active.findScope(ag.frames[len(ag.frames)-1].cl, fp.Keys()[i.B], int(i.C))
			regs = ag.reload(regs, ag.frameBase(), fp)
			if o != nil {
				regs[i.A] = storage.RawObjectValue(o)
			} else {
				regs[i.A] = storage.Undefined
			}
		case bytecode.OpGetScoped:
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.getScoped(regs[i.B].RawObject(), fp.Keys()[i.C], i.Strict())
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpSetScoped:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.setScoped(regs[i.B].RawObject(), fp.Keys()[i.C], regs[i.A], i.Strict())
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpDeleteScoped:
			ag.frames[len(ag.frames)-1].pc = pc
			ok := ag.active.DeleteProp(regs[i.B].RawObject(), storage.NamedKey(fp.Keys()[i.C]))
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(ok)
		case bytecode.OpDeleteName:
			ag.frames[len(ag.frames)-1].pc = pc
			ok := ag.active.deleteName(fp.Keys()[i.B])
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(ok)
		case bytecode.OpCaptureScopes:
			regs[i.A].RawObject().OwnFunction().SetScopes(ag.openScopes(ag.frames[len(ag.frames)-1].cl))
		case bytecode.OpEvalScope:
			ag.active.pushEvalScope()
		case bytecode.OpScopeThis:
			regs[i.A] = scopeThis(regs[i.B])
		case bytecode.OpDeclareEvalVar:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.declareEvalVar(ag.frames[len(ag.frames)-1].cl, fp.Keys()[i.A], int(i.B), slices.Clip(regs), int(i.C))
		case bytecode.OpImport, bytecode.OpImportMeta:
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.importOp(slices.Clip(regs), i)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpAutoAccessor:
			ag.active.autoAccessorOp(slices.Clip(regs), i)
		case bytecode.OpDecorateBegin, bytecode.OpDecorateAdd, bytecode.OpDecorateClass, bytecode.OpDecorateElement, bytecode.OpDecorateApply, bytecode.OpDecorateFinish:
			if i.Op == bytecode.OpDecorateElement {
				// Past the OpExtra, which holds the Elem kind.
				pc++
			}
			ag.frames[len(ag.frames)-1].pc = pc
			if v, ok := ag.active.decorateOp(slices.Clip(regs), i, &fp.Code()[pc-1]); ok {
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = v
			} else {
				regs = ag.reload(regs, ag.frameBase(), fp)
			}

		default:
			panic("engine: unknown opcode")
		}
		continue

	arith:
		{
			ag.frames[len(ag.frames)-1].pc = pc
			op := i.Op
			if op == bytecode.OpMulAdd || op == bytecode.OpMulSub {
				op = bytecode.OpMul
			}
			v := ag.active.arith(op, regs[i.B], regs[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
			continue
		}

	arithK:
		{
			ag.frames[len(ag.frames)-1].pc = pc
			var rhs storage.Value
			if i.Op >= bytecode.OpBitOrK {
				rhs = storage.Number(float64(i.C))
			} else {
				rhs = fp.Consts()[i.C]
			}
			v := ag.active.arith(i.Op.RegOperand(), regs[i.B], rhs)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
			continue
		}

	readProperty:
		{
			fr := &ag.frames[len(ag.frames)-1]
			base, dst := fr.base, i.A
			fr.pc = pc
			var val storage.Value
			var getter *storage.Object
			switch i.Op {
			case bytecode.OpGetProp, bytecode.OpGetPropChain, bytecode.OpGetPropAdd, bytecode.OpGetMethod, bytecode.OpGetLength, bytecode.OpGetArgsLength:
				val, getter = ag.active.getNamedAtSite(receiver, name, site)
			case bytecode.OpGetIndex, bytecode.OpGetArgsIndex:
				val, getter = ag.active.getValue(receiver, key)
			case bytecode.OpGetIndexInt, bytecode.OpGetArgsIndexInt:
				val, getter = ag.active.getIndex(receiver, uint32(i.C))
			case bytecode.OpCopyPropToGlobal:
				// The following global store owns the cache and fills it only for writable bindings.
				val = ag.active.resolveGlobal(fp.Keys()[fp.Code()[i.C-1].B], nil)
			case bytecode.OpResolveGlobal:
				val = ag.active.resolveGlobal(fp.Keys()[i.B], &fp.Globals()[i.C])
			case bytecode.OpGetGlobal, bytecode.OpGetGlobalOrUndef:
				val = ag.active.getGlobal(fp.Keys()[i.B], &fp.Globals()[i.C], i.Op == bytecode.OpGetGlobalOrUndef, i.Strict())
			default:
				panic("engine: unexpected property read opcode: " + i.Op.String())
			}
			regs = ag.reload(regs, base, fp)
			if getter != nil {
				f, callThis, argc, ret = getter, receiver, 0, dst
				goto callAbove
			}
			regs[dst] = val
			continue
		}

	writeProperty:
		{
			fr := &ag.frames[len(ag.frames)-1]
			base := fr.base
			switch i.Op {
			case bytecode.OpSetProp:
				if setter == nil {
					fr.pc = pc
					var ok bool
					setter, ok = ag.active.setNamed(receiver, name, rhs, site)
					if !ok && i.Strict() {
						ag.active.throwReadOnly(receiver, storage.NamedKey(name))
					}
				}
			case bytecode.OpSetGlobal:
				fr.pc = pc
				ag.active.setGlobal(fp.Keys()[i.B], rhs, &fp.Globals()[i.C], i.Strict())
			case bytecode.OpPutGlobal:
				fr.pc = pc
				ag.active.putGlobal(fp.Keys()[i.B], rhs, &fp.Globals()[i.C], i.Strict())
			case bytecode.OpSetIndex, bytecode.OpSetIndexInt:
				fr.pc = pc
				setter = ag.active.setValue(receiver, key, rhs, i.Strict())
			default:
				panic("engine: unexpected property write opcode: " + i.Op.String())
			}
			if setter != nil {
				argBase = ag.frames[len(ag.frames)-1].top()
				ag.ensureStack(argBase + 1)
				ag.stack[argBase] = rhs
			}
			// Both the lookup and making room for a setter argument can move the stack.
			regs = ag.reload(regs, base, fp)
			if setter != nil {
				f, callThis, argc, ret, isNew, newTarget = setter, receiver, 1, int32(fp.Nregs()), false, nil
				goto call
			}
			continue
		}

	callAbove:
		// A call without arguments, such as a getter.
		argBase = ag.frames[len(ag.frames)-1].top()
		isNew, newTarget = false, nil
		goto call

	forward:
		// A call with the arguments of the running function.
		if (i.Op == bytecode.OpCallFwd || i.Op == bytecode.OpTailCallFwd) && (!regs[i.C].IsUndefined() || !ag.ArrayIterationUnmodified(ag.active.realmPart)) {
			ag.frames[len(ag.frames)-1].pc = pc
			args := ag.active.spreadArgs(ag.active.forwardedArguments(i.C))
			ret, isNew, newTarget = i.A, false, nil
			argBase = ag.frames[len(ag.frames)-1].top()
			argc = ag.placeSpreadArgs(ag.active, args, argBase, pc)
			regs = ag.reload(regs, ag.frameBase(), fp)
		} else {
			cur := &ag.frames[len(ag.frames)-1]
			argc, ret, isNew, newTarget = cur.argc, i.A, false, nil
			argBase = cur.top()
			ag.ensureStack(argBase + argc)
			regs = ag.reload(regs, cur.base, fp)
			n := min(argc, fp.Nparams())
			storage.Copy(&ag.Poller, ag.stack[argBase:], slices.Clip(regs)[:n])
			storage.Copy(&ag.Poller, ag.stack[argBase+n:], ag.extraArgs(cur))
		}
		if i.Op == bytecode.OpTailApplyFwd || i.Op == bytecode.OpTailCallFwd {
			goto tailCall
		}
		goto call

	callRegs:
		argBase = ag.placeCallArgs(firstArgReg, argc)

	call:
		// regs is current and the arguments are on the stack from argBase on.
		{
			if ag.Interrupted() {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.Poll()
				regs = ag.reload(regs, ag.frameBase(), fp)
			}
			if f == nil || f.Fn() == nil {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.active.throwNotCallable(fp, pc, slices.Clip(regs))
			}
			fn := f.Fn()
			if c := fn.Code(); c != nil && !c.IsGenerator() && !c.IsAsync() && (!fn.IsClassConstructor() || isNew || newTarget != nil) {
				if len(ag.frames) >= maxFrames {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.active.ThrowRangeError("maximum call stack size exceeded")
				}
				if site := c.ReturnedProperty(); site != nil && !isNew && newTarget == nil && c.Realm() == fp.Realm() && callThis.IsObject() {
					s := callThis.RawObject().Shape()
					e := site.Entry(s)
					if e == nil {
						if p := site.Overflow(); p != nil {
							e = p.Entry(s)
						}
					}
					if e != nil {
						if e.Kind() == storage.CacheOwn {
							if validateExec {
								ag.active.checkReturnedProperty(c, callThis, e)
							}
							regs[ret] = callThis.RawObject().Raw().Slot(int(e.Slot()))
							continue
						} else if e.Kind() == storage.CacheProto && e.Epoch() == ag.ProtoEpoch() {
							if validateExec {
								ag.active.checkReturnedProperty(c, callThis, e)
							}
							regs[ret] = *e.Ref()
							continue
						}
					}
				}
				if nw := c.SimpleNewWrapper(); nw != nil && !isNew && newTarget == nil && c.Realm() == fp.Realm() && !ag.Interrupted() && len(ag.frames)+1 < maxFrames {
					if gc := nw.Global(); gc.Holder() != nil && gc.Holder().Shape() == gc.Shape() {
						gv := *gc.Ref()
						if ctor := gv.RawObject(); ctor != nil && ctor.Fn() != nil && ctor.Fn().Code() != nil && ctor.Fn().IsConstructor() && !ctor.Fn().IsDerived() {
							fnCode := ctor.Fn().Code()
							site := nw.Site()
							if ctor.Shape() == site.Shape() && site.Kind() == storage.CacheOwn {
								proto := ctor.Raw().Slot(int(site.Slot()))
								if !proto.IsObject() {
									proto = storage.RawObjectValue(fnCode.Realm().Intrinsic(storage.IntrinsicObjectPrototype))
								}
								if proto.RawObject() == site.Holder() && site.Next() != nil && site.Next().Realm() == fnCode.Realm() {
									shape := site.Next()
									if fnCode.Caches() == nil {
										fnCode.Prepare()
									}
									if sc := fnCode.SimpleCtor(); sc != nil && !ctor.Fn().HasFields() && fnCode.Realm() == fp.Realm() {
										finalShape := sc.CachedOut()
										if sc.CachedRoot() != shape || sc.CachedEpoch() != ag.ProtoEpoch() {
											finalShape = storage.ResolveSimpleCtor(sc, shape, proto.RawObject(), ag.ProtoEpoch())
										}
										if finalShape != nil {
											var ctorArgs []storage.Value
											var argBuf [8]storage.Value
											if nw.IdentityParams() && argc >= len(nw.Params()) {
												ctorArgs = ag.stack[argBase : argBase+len(nw.Params())]
											} else {
												if len(nw.Params()) <= len(argBuf) {
													ctorArgs = argBuf[:len(nw.Params())]
												} else {
													ctorArgs = make([]storage.Value, len(nw.Params()))
												}
												for idx, pIdx := range nw.Params() {
													if int(pIdx) < argc {
														ctorArgs[idx] = ag.stack[argBase+int(pIdx)]
													} else {
														ctorArgs[idx] = storage.Undefined
													}
												}
											}
											inst := storage.NewSimpleInstance(finalShape, sc, ctorArgs)
											if validateExec {
												ag.active.checkSimpleNewWrapper(c, ctor, proto.RawObject(), fnCode, shape, finalShape, inst)
											}
											regs[ret] = storage.RawObjectValue(inst)
											continue
										}
									}
								}
							}
						}
					}
				}
				ag.frames[len(ag.frames)-1].pc = pc
				base := ag.pushFrame(f, callThis, argBase, argc, ret, isNew, newTarget)
				fp = c
				regs = ag.stack[base : base+c.Nregs()+1]
				pc = 0
				if r := c.ThisReg(); r >= 0 {
					// Do what the first instruction does, and start after it.
					if t := ag.frames[len(ag.frames)-1].this; !c.ThisSloppy() || t.IsObject() {
						regs[r] = t
						pc = 1
					}
				}
				if fp.Realm() != ag.active.realmPart {
					goto enter
				}
				continue
			}
			if info := fn.Info(); info != nil {
				// The instructions that construct with a native function call Construct.
				if validateExec && (isNew || newTarget != nil) {
					panic("engine: construction in a call of a native function")
				}
				if argc == 2 && f == ag.active.realm.Intrinsic(storage.IntrinsicFunctionPrototypeApply) && !callThis.IsUndefined() && callThis.RawObject() == ag.active.realm.Intrinsic(storage.IntrinsicStringPrototypeConcat) {
					arg0, arg1 := ag.stack[argBase], ag.stack[argBase+1]
					if arg0.IsString() && arg1.IsObject() && arg1.RawObject().ElemCount() <= MaxCallArgs {
						if v, ok := ag.active.ConcatASCIIStringsFromArray(arg0, arg1.RawObject()); ok {
							regs[ret] = v
							if !fp.HeapRegs() && (i.Op == bytecode.OpCall || i.Op == bytecode.OpCallUndef) {
								pc = ag.execQuiet(ag.active, fp, pc, regs)
							}
							continue
						}
					}
				}
				if info.Native().HasFast() {
					k := nativeFastOf(info.Native())
					canQuiet := !fp.HeapRegs() && (i.Op == bytecode.OpCall || i.Op == bytecode.OpCallUndef) &&
						info.Realm() == ag.active.realmPart && info.Extremum() == extremumNone &&
						f != ag.active.realm.Intrinsic(storage.IntrinsicArrayPrototypePush) &&
						f != ag.active.realm.Intrinsic(storage.IntrinsicArrayPrototypePop) &&
						k.contract.Frame == FrameUnobservable && (k.contract.Pace == PaceShort || k.contract.Pace == PacePolled)
					if argc == 1 && k.number1 != nil {
						if a := ag.stack[argBase]; a.IsNumber() {
							storage.SetNumber(&regs[ret], k.number1(a.Number()))
							if canQuiet {
								pc = ag.execQuiet(ag.active, fp, pc, regs)
							}
							continue
						}
					} else if argc == 2 && k.number2 != nil {
						if a, b := ag.stack[argBase], ag.stack[argBase+1]; a.IsNumber() && b.IsNumber() {
							storage.SetNumber(&regs[ret], k.number2(a.Number(), b.Number()))
							if canQuiet {
								pc = ag.execQuiet(ag.active, fp, pc, regs)
							}
							continue
						}
					}
					// Numeric kernels cannot observe the frame. Record the call for the other paths.
					ag.frames[len(ag.frames)-1].pc = pc
					if !methodDeclined && info.Realm() == ag.active.realmPart {
						discard := (i.Op == bytecode.OpCall || i.Op == bytecode.OpCallUndef || i.Op == bytecode.OpCallCall) && i.Discard()
						if v, ok := k.callMethod(info.Realm(), callThis, ag.stack[argBase:argBase+argc:argBase+argc], discard); ok {
							regs[ret] = v
							if canQuiet {
								pc = ag.execQuiet(ag.active, fp, pc, regs)
							}
							continue
						}
					}
				} else {
					ag.frames[len(ag.frames)-1].pc = pc
				}
				// A native function of the current realm and a proxy are called directly.
				if info.Realm() == ag.active.realmPart || info.Realm() == nil {
					ag.ensureStack(argBase + argc)
					saved := ag.sp
					ag.sp = argBase + argc
					r := ag.active.invokeNative(f, callThis, ag.stack[argBase:argBase+argc:argBase+argc], nil)
					ag.sp = saved
					regs = ag.reload(regs, ag.frameBase(), fp)
					regs[ret] = r
					continue
				}
			} else {
				ag.frames[len(ag.frames)-1].pc = pc
			}
			if fn.Bound() != nil && !isNew && newTarget == nil && len(fn.Bound().Args()) == 0 {
				f, callThis = ag.unbindPlain(f)
				goto call
			}
			if c := fn.Code(); c != nil && c.IsGenerator() && !c.IsAsync() && fn.Bound() == nil {
				// Run the generator up to its initial suspension as an ordinary frame.
				ag.active.pushGenerator(f, callThis, ag.stack[argBase:argBase+argc], ret)
				fr := &ag.frames[len(ag.frames)-1]
				fp = fr.fp
				regs = fr.gen.regs
				pc = 0
				if fp.Realm() != ag.active.realmPart {
					goto enter
				}
				continue
			}
			ag.ensureStack(argBase + argc)
			saved := ag.sp
			ag.sp = argBase + argc
			r := ag.active.callSlow(f, callThis, ag.stack[argBase:argBase+argc:argBase+argc], isNew, newTarget)
			ag.sp = saved
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[ret] = r
			continue
		}

	tailCall:
		// A call in tail position, whose arguments are on the stack from argBase on.
		{
			n := len(ag.frames) - 1
			cur := &ag.frames[n]
			cur.pc = pc
			if f == nil || f.Fn() == nil || cur.isNew || cur.newTarget != nil {
				regs = ag.reload(regs, ag.frameBase(), fp)
				goto call
			}
			// PrepareForTailCall (ECMA-262 15.10.3): retire the tail-calling frame before
			// entering the callee or running proxy trap lookups and CreateListFromArrayLike
			// during unbinding, while keeping the tail-calling frame's realm active until
			// unbinding switches to a built-in's realm or the callee pushes its own context.
			start := cur.base
			if cur.extraBase >= 0 {
				start = cur.extraBase - cur.fp.Nparams()
			}
			callerRet := cur.ret
			if len(ag.openUpvals) > 0 {
				ag.closeUpvals(start)
			}
			end := max(ag.sp, argBase+argc)
			if argBase != start {
				CopyWithin(ag.active, ag.stack, int64(start), int64(argBase), int64(argc))
			}
			*cur = frame{}
			ag.frames = ag.frames[:n]
			if validateExec {
				ag.checks.forget(n)
			}
			argBase = start
			ag.sp = start + argc
			if ag.sp < end {
				storage.Clear(&ag.Poller, ag.stack[ag.sp:end])
			}
			var ucx *ExecutionContext
			ucx, f, callThis, argBase, argc = ag.active.unbind(f, callThis, argBase, argc)
			if ucx != ag.active {
				ag.install(ucx)
			}
			if ag.active.replaceFrame(f, callThis, start, argBase, argc, callerRet) {
				fr := &ag.frames[len(ag.frames)-1]
				fp = fr.fp
				regs = ag.stack[fr.base : fr.base+fp.Nregs()+1]
				pc = 0
				if fp.Realm() != ag.active.realmPart {
					goto enter
				}
				continue
			}
			ag.ensureStack(argBase + argc)
			ag.sp = argBase + argc
			r := ag.active.callSlow(f, callThis, ag.stack[argBase:argBase+argc:argBase+argc], false, nil)
			if end := ag.sp; start < end {
				storage.Clear(&ag.Poller, ag.stack[start:end])
			}
			if n == stop {
				ag.sp = start
				return r, execReturn
			}
			fr := &ag.frames[n-1]
			fp = fr.fp
			pc = fr.pc
			regs = fr.registers(ag.stack)
			ag.sp = fr.top()
			regs[callerRet] = r
			if fp.Realm() != ag.active.realmPart {
				goto enter
			}
			continue
		}

	construct:
		// new f(...) for anything but a plain constructor function.
		{
			ag.frames[len(ag.frames)-1].pc = pc
			if f == nil || f.Fn() == nil || !ag.active.IsConstructor(f) {
				ag.active.throwNotConstructor(fp, pc, slices.Clip(regs))
			}
			ag.ensureStack(argBase + argc)
			saved := ag.sp
			ag.sp = argBase + argc
			r := ag.active.Construct(f, ag.stack[argBase:argBase+argc:argBase+argc], f)
			ag.sp = saved
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[ret] = storage.RawObjectValue(r)
			continue
		}

	superCall:
		// super(...): f is the super constructor and newTarget the new.target of the running one.
		{
			ag.frames[len(ag.frames)-1].pc = pc
			parent := f
			if parent == nil || parent.Fn() == nil || !ag.active.IsConstructor(parent) {
				ag.active.ThrowTypeError("super constructor is not a constructor")
			}
			if pfn := parent.Fn(); pfn.Code() != nil && pfn.Bound() == nil && pfn.Info() == nil &&
				!pfn.Code().IsGenerator() && !pfn.Code().IsAsync() && pfn.Code().Realm() == fp.Realm() &&
				!ag.Interrupted() && len(ag.frames) < maxFrames {
				pCode := pfn.Code()
				if pCode.Caches() == nil {
					pCode.Prepare()
				}
				var superThis storage.Value
				superIsNew := !pfn.IsDerived()
				if superIsNew {
					ag.ensureStack(argBase + argc)
					saved := ag.sp
					ag.sp = argBase + argc
					proto := ag.active.GetPrototypeFromConstructor(newTarget, storage.IntrinsicObjectPrototype)
					ag.sp = saved
					shape := ag.active.ShapeForRealm(proto, pCode.Realm())
					superThis = storage.RawObjectValue(storage.NewInstance(shape))
				}
				base := ag.pushFrame(parent, superThis, argBase, argc, ret, superIsNew, newTarget)
				fp = pCode
				pc = 0
				regs = ag.stack[base : base+fp.Nregs()+1]
				if superIsNew {
					if r := fp.ThisReg(); r >= 0 {
						regs[r] = superThis
						pc = 1
					}
				}
				continue
			}
			ag.ensureStack(argBase + argc)
			saved := ag.sp
			ag.sp = argBase + argc
			r := ag.active.Construct(parent, ag.stack[argBase:argBase+argc:argBase+argc], newTarget)
			ag.sp = saved
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[ret] = storage.RawObjectValue(r)
			continue
		}

	throw:
		ag.frames[len(ag.frames)-1].pc = pc
		if v, st := ag.unwind(stop); st != execCatch {
			return v, st
		}
		if ag.Interrupted() {
			ag.Poll()
		}
		{
			fr := &ag.frames[len(ag.frames)-1]
			fp = fr.fp
			pc = fr.pc
			regs = fr.registers(ag.stack)
			if fp.Realm() == ag.active.realmPart {
				continue
			}
		}

	enter:
		// The frame that runs from here on belongs to another realm than the active context.
		// The branch on ok is well predicted, so the loads through the context need not wait for it.
		if cx, ok := fp.Realm().Owner().(*ExecutionContext); ok {
			ag.install(cx)
		}
	}
}

// unbindPlain returns the target and the this value that a call of the bound function f
// passes its arguments to, following bound functions without bound arguments.
func (ag *agent) unbindPlain(f *storage.Object) (*storage.Object, storage.Value) {
	var this storage.Value
	for i, b := int64(0), f.Fn().Bound(); b != nil && len(b.Args()) == 0; i, b = i+1, f.Fn().Bound() {
		ag.PollAt(i)
		f, this = b.Target(), b.This()
	}
	return f, this
}

// unbind returns the function that a tail call of f ends up calling, with its this value and
// the stack index and count of its arguments, for the argc arguments at argBase on the stack.
// It unwraps bound functions, callable proxies (with or without an apply trap), and
// Function.prototype.call, Function.prototype.apply, and Reflect.apply from any realm.
func (cx *ExecutionContext) unbind(f *storage.Object, this storage.Value, argBase, argc int) (*ExecutionContext, *storage.Object, storage.Value, int, int) {
	hops := 0
	var steps int64
	for f != nil && f.Fn() != nil {
		if steps&15 == 15 {
			cx.PollStep()
			if steps&(poll.Interval-1) == poll.Interval-1 {
				cx.Poll()
			}
		}
		steps++
		if b := f.Fn().Bound(); b != nil {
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
				if f == nil || f.Fn() == nil {
					break
				}
				b = f.Fn().Bound()
				if b == nil {
					break
				}
				if steps&15 == 15 {
					cx.PollStep()
					if steps&(poll.Interval-1) == poll.Interval-1 {
						cx.Poll()
					}
				}
				steps++
			}
			if boundTotal > 0 {
				if argc > MaxCallArgs-boundTotal {
					cx.Run(func() {
						cx.ThrowRangeError("too many arguments")
					})
				}
				dst := max(argBase, cx.sp)
				cx.ensureStack(dst + argc + boundTotal)
				CopyWithin(cx, cx.stack, int64(dst+boundTotal), int64(argBase), int64(argc))
				pos := boundTotal
				for i, cur := int64(0), head; cur != f; i++ {
					cx.PollAt(i)
					cb := cur.Fn().Bound()
					if k := len(cb.Args()); k > 0 {
						pos -= k
						Copy(cx, cx.stack[dst+pos:], cb.Args())
					}
					cur = cb.Target()
				}
				argBase = dst
				argc += boundTotal
			}
			continue
		}
		if f.Class() == storage.ClassProxy {
			st := f.ExtState().(*storage.ProxyState)
			if st.Handler() == nil {
				cx.Run(func() {
					cx.throwRevoked("apply")
				})
			}
			if cx.Interrupted() {
				cx.Poll()
			}
			if hops >= maxDepth {
				cx.Run(func() {
					cx.ThrowRangeError("maximum call stack size exceeded")
				})
			}
			hops++
			target, handler := st.Target(), st.Handler()
			prevSP := cx.sp
			if argBase+argc > cx.sp {
				cx.ensureStack(argBase + argc)
				cx.sp = argBase + argc
			}
			var trap *storage.Object
			cx.Run(func() {
				trap = cx.proxyTrap(handler, storage.KeyApply)
			})
			cx.sp = prevSP
			if trap == nil {
				f = target
				continue
			}
			var argArray *storage.Object
			cx.Run(func() {
				argArray = cx.NewArray(append([]storage.Value(nil), cx.stack[argBase:argBase+argc]...))
			})
			argBase = cx.sp
			cx.ensureStack(argBase + 3)
			cx.stack[argBase] = storage.RawObjectValue(target)
			cx.stack[argBase+1] = this
			cx.stack[argBase+2] = storage.RawObjectValue(argArray)
			argc = 3
			f, this = trap, storage.RawObjectValue(handler)
			continue
		}
		info := f.Fn().Info()
		if info == nil || info.Realm() == nil {
			break
		}
		r := info.Realm()
		switch f {
		case r.Intrinsic(storage.IntrinsicFunctionPrototypeCall):
			if !this.IsCallable() {
				return cx, f, this, argBase, argc
			}
			if r != cx.realmPart {
				cx = cx.contextOf(r)
			}
			f, this = this.RawObject(), storage.Undefined
			if argc > 0 {
				this = cx.stack[argBase]
				argBase++
				argc--
			}
			continue
		case r.Intrinsic(storage.IntrinsicFunctionPrototypeApply):
			if !this.IsCallable() {
				return cx, f, this, argBase, argc
			}
			thisArg := storage.Undefined
			if argc > 0 {
				thisArg = cx.stack[argBase]
			}
			var a storage.Value
			hasList := false
			if argc > 1 {
				if a = cx.stack[argBase+1]; !a.IsNullish() {
					if !a.IsObject() {
						return cx, f, this, argBase, argc
					}
					if a.RawObject().Kind() == storage.KindArray && a.RawObject().Length() > MaxCallArgs {
						rcx := cx.contextOf(r)
						rcx.Run(func() {
							rcx.ThrowRangeError("too many arguments")
						})
					}
					hasList = true
				}
			}
			if r != cx.realmPart {
				cx = cx.contextOf(r)
			}
			f, this = this.RawObject(), thisArg
			argBase = cx.sp
			extra := tailCalleeRegs(f)
			if !hasList {
				argc = 0
			} else if a.RawObject().ElementsPlain() {
				argc = a.RawObject().ElemCount()
				cx.ensureStack(argBase + argc + extra)
				cx.CopyElementsTo(cx.stack[argBase:argBase+argc], a.RawObject())
			} else if ta, n, ok := cx.tailTypedArray(r, a); ok {
				argc = n
				cx.ensureStack(argBase + argc + extra)
				cx.CopyTypedArrayTo(cx.stack[argBase:argBase+argc], ta)
			} else {
				argc = cx.tailArrayLike(r, a, argBase, extra)
			}
			continue
		case r.Intrinsic(storage.IntrinsicReflectApply):
			if argc < 3 {
				return cx, f, this, argBase, argc
			}
			target := cx.stack[argBase]
			thisArg := cx.stack[argBase+1]
			a := cx.stack[argBase+2]
			if !target.IsCallable() || !a.IsObject() {
				return cx, f, this, argBase, argc
			}
			if a.RawObject().Kind() == storage.KindArray && a.RawObject().Length() > MaxCallArgs {
				rcx := cx.contextOf(r)
				rcx.Run(func() {
					rcx.ThrowRangeError("too many arguments")
				})
			}
			if r != cx.realmPart {
				cx = cx.contextOf(r)
			}
			f, this = target.RawObject(), thisArg
			argBase = cx.sp
			extra := tailCalleeRegs(f)
			if a.RawObject().ElementsPlain() {
				argc = a.RawObject().ElemCount()
				cx.ensureStack(argBase + argc + extra)
				cx.CopyElementsTo(cx.stack[argBase:argBase+argc], a.RawObject())
			} else if ta, n, ok := cx.tailTypedArray(r, a); ok {
				argc = n
				cx.ensureStack(argBase + argc + extra)
				cx.CopyTypedArrayTo(cx.stack[argBase:argBase+argc], ta)
			} else {
				argc = cx.tailArrayLike(r, a, argBase, extra)
			}
			continue
		}
		break
	}
	return cx, f, this, argBase, argc
}

// tailCalleeRegs returns the stack slots that replaceFrame needs above the arguments of f.
func tailCalleeRegs(f *storage.Object) int {
	if f == nil || f.Fn() == nil {
		return 0
	}
	c := f.Fn().Code()
	if c == nil || c.IsGenerator() || c.IsAsync() || f.Fn().IsClassConstructor() {
		return 0
	}
	c.Prepare()
	return c.Nregs() + 1
}

// tailTypedArray returns the TypedArray state and length of a in realm r when its elements can
// be copied directly during tail call unwrapping.
func (cx *ExecutionContext) tailTypedArray(r *storage.RealmPart, a storage.Value) (*storage.TypedArray, int, bool) {
	if a.RawObject().Class() != storage.ClassTypedArray {
		return nil, 0, false
	}
	rcx := cx.contextOf(r)
	lr := rcx.Lookup(a.RawObject(), rcx.Key(storage.KeyLength))
	if lr.Kind() != storage.LookupSlot {
		return nil, 0, false
	}
	_, getter, _ := rcx.space.ReadNamedSlot(a.RawObject(), lr.Holder(), lr.Prop(), nil)
	if getter != rcx.Intrinsic(storage.IntrinsicTypedArrayPrototypeLengthGetter) {
		return nil, 0, false
	}
	ta := a.RawObject().ExtState().(*storage.TypedArray)
	if ta.ElementType().IsBigInt() {
		return nil, 0, false
	}
	n, _ := ta.Length()
	if n > MaxCallArgs {
		rcx.Run(func() {
			rcx.ThrowRangeError("too many arguments")
		})
	}
	if rcx.Interrupted() {
		rcx.Poll()
	}
	return ta, n, true
}

// tailArrayLike implements CreateListFromArrayLike for an object v in the realm r during
// tail call unwrapping, writing the elements directly into the stack starting at dstBase.
// extra reserves stack space above the arguments for the callee's frame.
func (cx *ExecutionContext) tailArrayLike(r *storage.RealmPart, v storage.Value, dstBase, extra int) int {
	rcx := cx.contextOf(r)
	if prev := rcx.activate(); prev != rcx {
		defer prev.activate()
	}
	n := numconv.ToLength(rcx.ToNumber(rcx.GetV(v, rcx.Key(storage.KeyLength))))
	if n > MaxCallArgs {
		rcx.ThrowRangeError("too many arguments")
	}
	if n == 0 {
		return 0
	}
	total := int(n)
	prevSP := cx.sp
	defer func() {
		cx.sp = prevSP
	}()
	reserved := InitialArrayLikeCap(n)
	if ta, ok := v.RawObject().TypedArrayState(); ok {
		if taLen, ok := ta.Length(); ok && total <= taLen {
			reserved = total
		}
	}
	cx.ensureStack(dstBase + reserved + extra)
	cx.sp = dstBase + reserved
	for i := range total {
		rcx.PollStep()
		if i == reserved {
			reserved = min(reserved*2, total)
			cx.ensureStack(dstBase + reserved + extra)
			cx.sp = dstBase + reserved
		}
		val := rcx.Index(v, uint32(i))
		cx.stack[dstBase+i] = val
	}
	return total
}

// replaceFrame pushes a frame of f at start for the argc arguments at argBase on the stack,
// taking the place of a retired tail-calling frame whose result goes to ret. It reports false,
// changing nothing, when f is not an ordinary function written in JavaScript.
func (cx *ExecutionContext) replaceFrame(f *storage.Object, this storage.Value, start, argBase, argc int, ret int32) bool {
	if f == nil || f.Fn() == nil {
		return false
	}
	if c := f.Fn().Code(); c == nil || c.IsGenerator() || c.IsAsync() || f.Fn().IsClassConstructor() {
		return false
	}
	if cx.Interrupted() {
		cx.Poll()
	}
	end := max(cx.sp, argBase+argc)
	if argBase != start {
		CopyWithin(cx, cx.stack, int64(start), int64(argBase), int64(argc))
	}
	cx.pushFrame(f, this, start, argc, ret, false, nil)
	// Nothing above the new frame is in use any more.
	if cx.sp < end {
		Clear(cx, cx.stack[cx.sp:end])
	}
	return true
}

// frameBase returns the stack index of the registers of the running frame.
func (ag *agent) frameBase() int {
	return ag.frames[len(ag.frames)-1].base
}

// reload returns the registers of the running frame after a call that may have moved the stack.
func (ag *agent) reload(regs []storage.Value, base int, fp *storage.FuncProto) []storage.Value {
	if validateExec {
		ag.checkActive(fp)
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
func (cx *ExecutionContext) loopHolds(op bytecode.Opcode, x, y storage.Value) bool {
	switch op {
	case bytecode.OpLoopLt:
		return cx.compare(x, y, true) == storage.CmpLess
	case bytecode.OpLoopLe:
		c := cx.compare(y, x, false)
		return c == storage.CmpGreater || c == storage.CmpEqual
	case bytecode.OpLoopGt:
		return cx.compare(y, x, false) == storage.CmpLess
	default:
		c := cx.compare(x, y, true)
		return c == storage.CmpGreater || c == storage.CmpEqual
	}
}

// loopHoldsK reports whether the comparison of the loop jump op, one of [bytecode.OpLoopLtK]
// through [bytecode.OpLoopGeK], holds for x and the number k.
func (cx *ExecutionContext) loopHoldsK(op bytecode.Opcode, x, k storage.Value) bool {
	if !x.IsNumber() {
		x = cx.ToNumeric(cx.ToPrimitive(x, HintNumber))
		if !x.IsNumber() {
			c := cx.compareBigIntMixed(x, k)
			switch op {
			case bytecode.OpLoopLtK:
				return c == storage.CmpLess
			case bytecode.OpLoopLeK:
				return c == storage.CmpLess || c == storage.CmpEqual
			case bytecode.OpLoopGtK:
				return c == storage.CmpGreater
			default:
				return c == storage.CmpGreater || c == storage.CmpEqual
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
func (ag *agent) loopHoldsP(op bytecode.Opcode, x storage.Value, c int32) bool {
	switch op {
	case bytecode.OpLoopSEqP:
		return x.RawObject() == primObjects[c]
	case bytecode.OpLoopSNeP:
		return x.RawObject() != primObjects[c]
	case bytecode.OpLoopNullish:
		return x.IsNullish() || c != 0 && x.IsHTMLDDA()
	default:
		return !x.IsNullish() && (c == 0 || !x.IsHTMLDDA())
	}
}
