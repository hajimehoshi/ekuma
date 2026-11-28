// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"math"
	"math/bits"
	"slices"
	"sort"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/numconv"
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
	// has opened no dynamic scopes, and creates its own this if it constructs.
	plainReturn bool

	argc int

	// extraBase is the stack index of the arguments beyond the parameters, which stay below
	// the registers when the function needs them, and -1 otherwise.
	extraBase int

	newTarget *storage.Object

	// gen is the generator that the frame is an activation of.
	gen *generator

	// scopes are the dynamic scopes entered by with statements, innermost last.
	scopes []*storage.Object

	// Pad to 128 bytes on 64-bit builds so frame indexing compiles to a shift.
	_ [16 * (unsafe.Sizeof(uintptr(0)) / 8)]byte
}

const (
	_ = -uint((unsafe.Sizeof(uintptr(0)) / 8) * (unsafe.Sizeof(frame{}) ^ 128))
	_ = -uint(unsafe.Sizeof(bytecode.Instr{}) ^ 16)
	_ = -uint((unsafe.Sizeof(uintptr(0)) / 8) * (unsafe.Sizeof(storage.Value{}) ^ 16))
)

func execInstrAt(p *bytecode.Instr, n int) *bytecode.Instr {
	return (*bytecode.Instr)(unsafe.Add(unsafe.Pointer(p), n*int(unsafe.Sizeof(bytecode.Instr{}))))
}

func execInstrBefore(p, base *bytecode.Instr) bool {
	return uintptr(unsafe.Pointer(p)) < uintptr(unsafe.Pointer(base))
}

func execInstrOffset(base, p *bytecode.Instr) int {
	return int((uintptr(unsafe.Pointer(p)) - uintptr(unsafe.Pointer(base))) / unsafe.Sizeof(bytecode.Instr{}))
}

func execRegAt(base *storage.Value, reg int) *storage.Value {
	return (*storage.Value)(unsafe.Add(unsafe.Pointer(base), reg*int(unsafe.Sizeof(storage.Value{}))))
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
	bytecode.PrimNull:      storage.NullObject,
	bytecode.PrimFalse:     storage.FalseObject,
	bytecode.PrimTrue:      storage.TrueObject,
}

// maxFrames is the call depth at which a RangeError is thrown.
const maxFrames = 10000

var tdzObject = storage.NewMarker(nil)

// tdz is the content of a binding that is not initialized yet.
var tdz = storage.Value{O: tdzObject}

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
	ag.stackHigh = max(ag.stackHigh, n)
	if n+stackHeadroom <= len(ag.stack) {
		if validateExec {
			ag.moveStack()
		}
		return
	}
	s := make([]storage.Value, max(n+stackHeadroom, len(ag.stack)*2, initialStackSize))
	copy(s, ag.stack)
	if validateExec {
		ag.abandonStack()
	}
	ag.stack = s
	// The open upvalues point into the old stack.
	for _, u := range ag.openUpvals {
		u.P = &s[u.Index]
	}
}

// maxIdleStack is the number of stack slots that the stack keeps between calls into the engine.
const maxIdleStack = 1 << 16

// releaseStack moves the values in use to a smaller stack, of at least initialStackSize slots,
// when the stack is larger than maxIdleStack.
func (ag *agent) releaseStack() {
	if validateExec {
		ag.checkIdleStack()
	}
	if len(ag.stack) <= maxIdleStack || ag.sp+stackHeadroom > maxIdleStack {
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
		u.P = &s[u.Index]
	}
}

// clearStale clears the stack slots and frames above the ones in use, which the calls since the
// outermost call into the engine started may have left values in.
func (ag *agent) clearStale() {
	clear(ag.stack[ag.sp:min(ag.stackHigh+stackHeadroom, len(ag.stack))])
	ag.stackHigh = ag.sp
	n := len(ag.frames)
	clear(ag.frames[n:min(ag.framesHigh, cap(ag.frames))])
	ag.framesHigh = n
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
	// execFast builds the same frame inline. The OpApplyFwd case in exec does so when the
	// callee needs no surplus arguments.
	fp := f.Fn.Code
	fp.Prepare()
	extraBase := -1
	if argc > fp.Nparams && fp.NeedsExtra {
		// The surplus arguments stay where they are, and the registers start above them.
		extraBase = base + fp.Nparams
		newBase := base + argc
		ag.ensureStack(newBase + fp.Nregs + 1)
		// The parameters move above the surplus arguments, so the two places do not overlap.
		stack := ag.stack
		for i := range fp.Nparams {
			stack[newBase+i] = stack[base+i]
		}
		base = newBase
	} else {
		ag.ensureStack(base + fp.Nregs + 1)
	}
	if from, to := fp.FirstCleared(argc), fp.Nclear; from < to {
		clearFrameRegs(ag.stack[base:], from, to)
	}
	fr := ag.appendFrame()
	fr.fp, fr.cl, fr.this, fr.newTarget, fr.gen, fr.scopes = fp, f, this, newTarget, nil, nil
	fr.pc, fr.base, fr.ret, fr.isNew, fr.argc, fr.extraBase = 0, base, ret, isNew, argc, extraBase
	n := len(ag.frames) - 1
	fr.plainReturn = n > 0 && (isNew || newTarget == nil) && ag.frames[n-1].fp.Realm == fp.Realm
	ag.sp = base + fp.Nregs + 1
	return base
}

func clearFrameRegs(regs []storage.Value, first, end int) {
	for j := first; j < end; j++ {
		regs[j] = storage.Value{}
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
	copy(ag.stack[base:], slices.Clip(fr.gen.regs)[firstReg:firstReg+argc])
	return base
}

// placeSpreadArgs copies the arguments in o onto the stack.
func (ag *agent) placeSpreadArgs(o *storage.Object, base, pc int) int {
	ag.frames[len(ag.frames)-1].pc = pc
	argc := o.ElemCount()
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
	return stack[fr.base:][:fr.fp.Nregs+1]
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
	return ag.stack[fr.extraBase : fr.extraBase+fr.argc-fr.fp.Nparams]
}

// findUpval returns the upvalue for the stack slot index.
func (ag *agent) findUpval(index int) *storage.Upvalue {
	i := len(ag.openUpvals)
	const tail = 4
	if i > 2*tail && ag.openUpvals[i-tail].Index > index {
		// Every slot in the tail is above index.
		i = sort.Search(i-tail, func(j int) bool {
			return ag.openUpvals[j].Index > index
		})
	} else {
		for i > 0 && ag.openUpvals[i-1].Index > index {
			i--
		}
	}
	if i > 0 && ag.openUpvals[i-1].Index == index {
		return ag.openUpvals[i-1]
	}
	u := &storage.Upvalue{
		P:     &ag.stack[index],
		Index: index,
	}
	ag.openUpvals = append(ag.openUpvals, nil)
	copy(ag.openUpvals[i+1:], ag.openUpvals[i:])
	ag.openUpvals[i] = u
	return u
}

// closeUpvals detaches the upvalues that refer to the stack from index from on.
func (ag *agent) closeUpvals(from int) {
	n := len(ag.openUpvals)
	for n > 0 && ag.openUpvals[n-1].Index >= from {
		u := ag.openUpvals[n-1]
		u.Val = *u.P
		u.P = &u.Val
		ag.openUpvals[n-1] = nil
		n--
	}
	ag.openUpvals = ag.openUpvals[:n]
}

// unwind finds the handler for the pending exception, dropping the frames that have none.
// It returns execCatch at a handler, or the completion that left the frame at stop.
func (ag *agent) unwind(stop int) (storage.Value, execStatus) {
	for {
		n := len(ag.frames) - 1
		fr := &ag.frames[n]
		pc := int32(fr.pc - 1)
		closing := ag.thrown.O == closeSignal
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
	return fr.base + fr.fp.Nregs + 1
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
				r = cx.frames[len(cx.frames)-1].fp.Realm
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
		r = cx.frames[n-1].fp.Realm
	}
	cx.frames[n].pc = pc
	cx.recordThrow(executionContextOf(r).NewError(kind, msg))
	// The constructor has returned. Unwind from before its handlers.
	cx.frames[n].pc = 0
	panic(errThrow)
}

// restArray returns the arguments of fr starting at index start as a fresh array.
func (cx *ExecutionContext) restArray(fr *frame, start int) *storage.Object {
	n := min(fr.argc, fr.fp.Nparams)
	extra := cx.extraArgs(fr)
	if start >= n {
		return cx.NewArrayCopy(extra[start-n:])
	}
	args := make([]storage.Value, 0, fr.argc-start)
	args = append(args, cx.frameRegs(fr)[start:n]...)
	args = append(args, extra...)
	return cx.NewArray(args)
}

// execFast runs until it hits an instruction that needs exec, returning fp, the PC pointer
// after the pending instruction, and regsBase.
//
//go:noinline
func (ag *agent) execFast(stop int, fp *storage.FuncProto, ip, codeBase *bytecode.Instr, regsBase *storage.Value) (*storage.FuncProto, *bytecode.Instr, *storage.Value) {
	for {
		if validateExec {
			ag.checkStep(fp, execInstrOffset(codeBase, ip), unsafe.Slice(regsBase, fp.Nregs+1))
		}
		i := ip
		ip = execInstrAt(ip, 1)
		switch i.Op {
		case bytecode.OpLoadK:
			*execRegAt(regsBase, int(i.A)) = fp.Consts[i.B]
			continue
		case bytecode.OpLoadInt:
			storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(i.B))
			continue
		case bytecode.OpLoadUndef:
			*execRegAt(regsBase, int(i.A)) = storage.Value{}
			continue
		case bytecode.OpLoadNull:
			*execRegAt(regsBase, int(i.A)) = storage.Null
			continue
		case bytecode.OpLoadTrue:
			*execRegAt(regsBase, int(i.A)) = storage.True
			continue
		case bytecode.OpLoadFalse:
			*execRegAt(regsBase, int(i.A)) = storage.False
			continue
		case bytecode.OpLoadTDZ:
			*execRegAt(regsBase, int(i.A)) = tdz
			continue
		case bytecode.OpMove:
			*execRegAt(regsBase, int(i.A)) = *execRegAt(regsBase, int(i.B))
			continue
		case bytecode.OpSeal:
			if o := execRegAt(regsBase, int(i.A)).O; o != nil && (o.Kind == storage.KindString || o.Kind == storage.KindBigInt) && o.Flags()&storage.ObjExclusive != 0 {
				o.Share()
			}
			continue
		case bytecode.OpRequireCoercible:
			if !execRegAt(regsBase, int(i.A)).IsNullish() {
				continue
			}
		case bytecode.OpGetGlobal, bytecode.OpGetGlobalStrict, bytecode.OpGetGlobalOrUndef, bytecode.OpGetGlobalOrUndefStrict:
			c := &fp.Globals[i.C]
			if h := c.Holder; h != nil && h.Shape() == c.Shape {
				if validateExec {
					ag.active.checkGlobalHit(fp, execInstrOffset(codeBase, i), fp.Keys[i.B], c, false)
				}
				*execRegAt(regsBase, int(i.A)) = *c.Ref
				continue
			}
		case bytecode.OpSetGlobal, bytecode.OpSetGlobalStrict, bytecode.OpPutGlobal, bytecode.OpPutGlobalStrict:
			// Only setGlobal fills the cache of an assignment. A cached binding also resolves
			// the reference of OpPutGlobal.
			c := &fp.Globals[i.C]
			if h := c.Holder; h != nil && h.Shape() == c.Shape {
				if validateExec {
					ag.active.checkGlobalHit(fp, execInstrOffset(codeBase, i), fp.Keys[i.B], c, true)
				}
				*c.Ref = *execRegAt(regsBase, int(i.A))
				continue
			}
		case bytecode.OpGetUpval:
			*execRegAt(regsBase, int(i.A)) = *ag.frames[len(ag.frames)-1].cl.Fn.Upvals[i.B].P
			continue
		case bytecode.OpSetUpval:
			*ag.frames[len(ag.frames)-1].cl.Fn.Upvals[i.B].P = *execRegAt(regsBase, int(i.A))
			continue
		case bytecode.OpIncUpval:
			if p := ag.frames[len(ag.frames)-1].cl.Fn.Upvals[i.A].P; p.O == storage.NumberObject {
				storage.SetNumber(p, p.N+1)
				continue
			}
		case bytecode.OpDecUpval:
			if p := ag.frames[len(ag.frames)-1].cl.Fn.Upvals[i.A].P; p.O == storage.NumberObject {
				storage.SetNumber(p, p.N-1)
				continue
			}
		case bytecode.OpCopyPropToGlobal:
			cidx := execInstrAt(codeBase, int(i.C)-1)
			g := &fp.Globals[cidx.C]
			if h := g.Holder; h == nil || h.Shape() != g.Shape {
				break
			}
			if validateExec {
				ag.active.checkGlobalHit(fp, int(i.C-1), fp.Keys[cidx.B], g, true)
			}
			*execRegAt(regsBase, int(i.A)) = storage.Value{}
			n := ip
			c := &fp.Caches[n.C]
			o := execRegAt(regsBase, int(i.B)).O
			if o == nil || c.Shape != o.Shape() {
				continue
			}
			if c.Kind == storage.CacheOwnGetter || c.Kind == storage.CacheGetter {
				// The binding is resolved. Dispatch the read with its own call site.
				ip = execInstrAt(n, 1)
				break
			}
			var v storage.Value
			switch c.Kind {
			case storage.CacheOwn:
				v = o.Raw().Slot(int(c.Slot))
			case storage.CacheProto:
				if c.Epoch != ag.ProtoEpoch {
					continue
				}
				v = *c.Ref
			default:
				continue
			}
			if validateExec {
				ag.active.checkEntryRead(fp, execInstrOffset(codeBase, n), *execRegAt(regsBase, int(i.B)), o, fp.Keys[n.C], &c.CacheEntry)
			}
			*execRegAt(regsBase, int(i.A)+1) = v
			*g.Ref = v
			ip = execInstrAt(codeBase, int(i.C))
			continue
		case bytecode.OpResolveGlobal:
			c := &fp.Globals[i.C]
			if h := c.Holder; h == nil || h.Shape() != c.Shape {
				break
			}
			if validateExec {
				ag.active.checkGlobalExists(fp, execInstrOffset(codeBase, i), fp.Keys[i.B], c)
			}
			*execRegAt(regsBase, int(i.A)) = storage.Value{}
			// A named read may supply the value of the assignment.
			if n := ip; n.Op == bytecode.OpGetProp {
				c := &fp.Caches[n.C]
				if o := execRegAt(regsBase, int(n.B)).O; o != nil && c.Kind == storage.CacheOwn && c.Shape == o.Shape() {
					if validateExec {
						ag.active.checkEntryRead(fp, execInstrOffset(codeBase, n), *execRegAt(regsBase, int(n.B)), o, fp.Keys[n.C], &c.CacheEntry)
					}
					*execRegAt(regsBase, int(n.A)) = o.Raw().Slot(int(c.Slot))
					ip = execInstrAt(n, 1)
				}
			}
			continue
		case bytecode.OpGetProp:
			// The destination and the cache are read first, so that the instruction need not stay
			// in registers across the tests of the cache.
			if a, b, keyIdx, c, o := i.A, i.B, i.C, &fp.Caches[i.C], execRegAt(regsBase, int(i.B)).O; o != nil {
			getProp:
				{
					e := &c.CacheEntry
					if o.Shape() != e.Shape {
						e = &c.Second
						if o.Shape() != e.Shape {
							goto getPropMiss
						}
					}
					if e.Kind != storage.CacheOwn {
						if e.Kind != storage.CacheProto || e.Epoch != ag.ProtoEpoch {
							goto getPropMiss
						}
						if validateExec {
							ag.active.checkEntryRead(fp, execInstrOffset(codeBase, i), *execRegAt(regsBase, int(b)), o, fp.Keys[keyIdx], e)
						}
						*execRegAt(regsBase, int(a)) = *e.Ref
						continue
					}
					if validateExec {
						ag.active.checkEntryRead(fp, execInstrOffset(codeBase, i), *execRegAt(regsBase, int(b)), o, fp.Keys[keyIdx], e)
					}
					*execRegAt(regsBase, int(a)) = o.Raw().Slot(int(e.Slot))
					continue
				}
			getPropMiss:
				// A number reads through the caches as Number.prototype, whose shape they hold.
				if o == storage.NumberObject {
					o = ag.active.realm.Intrinsics[storage.IntrinsicNumberPrototype]
					goto getProp
				}
			}
		case bytecode.OpGetPropChain:
			if a, b, keyIdx, c, o := i.A, i.B, i.C, &fp.Caches[i.C], execRegAt(regsBase, int(i.B)).O; o != nil {
			getPropChain:
				{
					e := &c.CacheEntry
					if o.Shape() != e.Shape {
						e = &c.Second
						if o.Shape() != e.Shape {
							goto getPropChainMiss
						}
					}
					var w storage.Value
					if e.Kind != storage.CacheOwn {
						if e.Kind != storage.CacheProto || e.Epoch != ag.ProtoEpoch {
							goto getPropChainMiss
						}
						w = *e.Ref
					} else {
						w = o.Raw().Slot(int(e.Slot))
					}
					if validateExec {
						ag.active.checkEntryRead(fp, execInstrOffset(codeBase, i), *execRegAt(regsBase, int(b)), o, fp.Keys[keyIdx], e)
					}
					*execRegAt(regsBase, int(a)) = w
					// Consume the next named read of w if its cache supplies a data property.
					// The next instruction reads a number on its own.
					if o := w.O; o != nil {
						n := ip
						c := &fp.Caches[n.C]
						e := &c.CacheEntry
						if o.Shape() != e.Shape {
							e = &c.Second
							if o.Shape() != e.Shape {
								continue
							}
						}
						if e.Kind != storage.CacheOwn {
							if e.Kind != storage.CacheProto || e.Epoch != ag.ProtoEpoch {
								continue
							}
							if validateExec {
								ag.active.checkEntryRead(fp, execInstrOffset(codeBase, n), w, o, fp.Keys[n.C], e)
							}
							*execRegAt(regsBase, int(n.A)) = *e.Ref
						} else {
							if validateExec {
								ag.active.checkEntryRead(fp, execInstrOffset(codeBase, n), w, o, fp.Keys[n.C], e)
							}
							*execRegAt(regsBase, int(n.A)) = o.Raw().Slot(int(e.Slot))
						}
						ip = execInstrAt(n, 1)
					}
					continue
				}
			getPropChainMiss:
				if o == storage.NumberObject {
					o = ag.active.realm.Intrinsics[storage.IntrinsicNumberPrototype]
					goto getPropChain
				}
			}
		case bytecode.OpSetProp, bytecode.OpSetPropStrict:
			if a, keyIdx, rhsReg, o := i.A, i.B, i.C, execRegAt(regsBase, int(i.A)).O; o != nil {
				c := &fp.Caches[keyIdx]
				e := &c.CacheEntry
				if o.Shape() != e.Shape {
					e = &c.Second
					if o.Shape() != e.Shape {
						if o.Kind == storage.KindArray && o.Flags() == 0 && fp.Keys[keyIdx] == ag.Key(storage.KeyLength) {
							if v := *execRegAt(regsBase, int(rhsReg)); v.O == storage.NumberObject {
								if n := uint32(v.N); float64(n) == v.N && n <= o.Length() {
									if o.Pinned&storage.PackedNums != 0 {
										count := o.Raw().NumCount()
										if uint(n) >= uint(count) {
											o.Raw().SetLength(n)
											continue
										}
										if o.Ext == nil && count-int(n) < storage.PollChunk &&
											!storage.ElemsStorageOversized(int(n), o.Raw().NumRoom()) {
											o.Raw().ExtendNums(int(n))
											o.Raw().SetLength(n)
											continue
										}
									} else if room := o.Raw().ElemRoom(); room != 0 {
										count := o.Raw().ElemCount()
										if uint(n) >= uint(count) {
											o.Raw().SetLength(n)
											continue
										}
										if int(n) == count-1 && o.Ext == nil && !o.Raw().ElemsShared() &&
											!storage.ElemsStorageOversized(int(n), room) {
											if e := o.Raw().Elem(int(n)); e.O != storage.NumberObject && e.O != storage.HoleObject {
												o.Raw().SetElem(int(n), storage.Value{})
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
				if e.Kind == storage.CacheOwn {
					if validateExec {
						ag.active.checkStoreHit(fp, execInstrOffset(codeBase, i), *execRegAt(regsBase, int(a)), fp.Keys[keyIdx], o, e.Slot)
					}
					o.Raw().SetSlot(int(e.Slot), *execRegAt(regsBase, int(rhsReg)))
					continue
				}
				if e.Kind == storage.CacheAdd && o.HasProperties() && e.Epoch == ag.ProtoEpoch && o.Flags()&storage.ObjIsProto == 0 {
					if n := o.Raw().SlotCount(); n < o.Raw().SlotRoom() {
						if validateExec {
							ag.active.checkAddHit(fp, execInstrOffset(codeBase, i), o, fp.Keys[keyIdx], e.Next)
						}
						o.Raw().SetShape(e.Next)
						o.Raw().ExtendSlots(n + 1)
						o.Raw().SetSlot(n, *execRegAt(regsBase, int(rhsReg)))
						continue
					}
				}
			}
		case bytecode.OpGetArgsLength:
			// The argument count, while the arguments object is not materialized. Once it is,
			// the length of the object, as in OpGetLength.
			if a := execRegAt(regsBase, int(i.A)); execRegAt(regsBase, int(i.B)).O == nil {
				storage.SetNumber(a, float64(ag.frames[len(ag.frames)-1].argc))
				continue
			}
			fallthrough
		case bytecode.OpGetLength:
			a, keyIdx, v := i.A, i.C, *execRegAt(regsBase, int(i.B))
			if o := v.O; o != nil && o.Kind == storage.KindArray {
				if validateExec {
					ag.active.checkLengthHit(fp, execInstrOffset(codeBase, i), v, float64(o.Length()))
				}
				storage.SetNumber(execRegAt(regsBase, int(a)), float64(o.Length()))
				continue
			}
			// The destination and the cache are read first, so that the instruction need not
			// stay in registers across the tests, as in OpGetProp.
			if c, o := &fp.Caches[keyIdx], v.O; o != nil {
				if o.Kind == storage.KindString {
					// The packed payload of a short string can establish ASCII without consulting
					// the sentinel's flags, which do not describe any particular string.
					length := len(o.Text())
					if o.Flags()&(storage.ObjASCIIKnown|storage.ObjASCII) == storage.ObjASCIIKnown|storage.ObjASCII ||
						length <= shortstrings.MaxBytes && shortstrings.IsASCII(math.Float64bits(v.N)) {
						if validateExec {
							ag.active.checkLengthHit(fp, execInstrOffset(codeBase, i), v, float64(length))
						}
						storage.SetNumber(execRegAt(regsBase, int(a)), float64(length))
						continue
					}
				}
				// The length of a fixed-length typed array in the bounds of its buffer, when the
				// cache says that the length is the original getter, as in getNamed. The data of a
				// shared or detached buffer is empty, so only an empty view of one passes the
				// bounds check.
				if t, ok := o.Ext.(*storage.TypedArray); ok && !t.Tracking && t.Offset+t.FixedLength*t.Type.Size() <= len(t.Data.Data) {
					if o.Shape() == c.Shape && c.Kind == storage.CacheGetter && c.Epoch == ag.ProtoEpoch && c.Holder == ag.active.realm.Intrinsics[storage.IntrinsicTypedArrayPrototypeLengthGetter] {
						if validateExec {
							ag.active.checkTypedArrayLengthHit(fp, execInstrOffset(codeBase, i), v, float64(t.FixedLength))
						}
						storage.SetNumber(execRegAt(regsBase, int(a)), float64(t.FixedLength))
						continue
					}
				}
				// A length data property that the cache locates, as in OpGetProp.
				e := &c.CacheEntry
				if o.Shape() != e.Shape {
					e = &c.Second
				}
				if o.Shape() == e.Shape {
					if e.Kind == storage.CacheOwn {
						if validateExec {
							ag.active.checkEntryRead(fp, execInstrOffset(codeBase, i), v, o, ag.Key(storage.KeyLength), e)
						}
						*execRegAt(regsBase, int(a)) = o.Raw().Slot(int(e.Slot))
						continue
					}
					if e.Kind == storage.CacheProto && e.Epoch == ag.ProtoEpoch {
						if validateExec {
							ag.active.checkEntryRead(fp, execInstrOffset(codeBase, i), v, o, ag.Key(storage.KeyLength), e)
						}
						*execRegAt(regsBase, int(a)) = *e.Ref
						continue
					}
				}
			}
		case bytecode.OpGetIndex:
			a, v, k := i.A, *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C))
			if o := v.O; o != nil && k.O == storage.NumberObject {
				j := int(k.N)
				if float64(j) != k.N {
					break
				}
				if o.Pinned&storage.PackedNums != 0 {
					if nums := o.Raw().Nums(); uint(j) < uint(len(nums)) {
						storage.SetNumber(execRegAt(regsBase, int(a)), nums[j])
						continue
					}
					break
				}
				if uint(j) < uint(o.Raw().ElemCount()) {
					if e := o.Raw().Elem(j); e.O != storage.HoleObject {
						*execRegAt(regsBase, int(a)) = e
						continue
					}
				}
				// A unit of a string known to be ASCII, as in asciiUnitAt. An index in its range is an
				// own property that nothing shadows.
				if o.Kind == storage.KindString && o.Flags()&(storage.ObjASCIIKnown|storage.ObjASCII) == storage.ObjASCIIKnown|storage.ObjASCII {
					if uint(j) < uint(len(o.Text())) {
						if o.Flags()&storage.ObjReversed != 0 {
							j = len(o.Text()) - 1 - j
						}
						*execRegAt(regsBase, int(a)) = ag.Strings.Ascii[o.Text()[j]]
						continue
					}
				}
				// The elements of a typed array of numbers other than Float16 whose bytes are all in
				// the data of its buffer, as in TypedArrayGet. The checks and the destination come
				// before the data is loaded: a path to the switch below, or a use of i, that needs
				// a register the load took makes the compiler store loop values at the head of the
				// loop on amd64.
				if t, ok := o.Ext.(*storage.TypedArray); ok && t.Type < element.BigInt64 && t.Type != element.Float16 {
					if !t.Tracking && uint(j) < uint(t.FixedLength) {
						if r, s := execRegAt(regsBase, int(a)), t.Type.Size(); t.Offset+t.FixedLength*s <= len(t.Data.Data) {
							b := t.Data.Data[t.Offset+j*s:]
							var x float64
							switch t.Type {
							case element.Int8:
								x = float64(int8(b[0]))
							case element.Uint8, element.Uint8Clamped:
								x = float64(b[0])
							case element.Int16:
								x = float64(int16(execReadLE16(b)))
							case element.Uint16:
								x = float64(execReadLE16(b))
							case element.Int32:
								x = float64(int32(execReadLE32(b)))
							case element.Uint32:
								x = float64(execReadLE32(b))
							case element.Float32:
								x = float64(math.Float32frombits(execReadLE32(b)))
							default:
								x = math.Float64frombits(execReadLE64(b))
							}
							storage.SetNumber(r, x)
							continue
						}
					}
				}
			}
		case bytecode.OpGetIndexInt:
			if a, j, o := i.A, int(i.C), execRegAt(regsBase, int(i.B)).O; o != nil {
				if o.Pinned&storage.PackedNums != 0 {
					if nums := o.Raw().Nums(); uint(j) < uint(len(nums)) {
						storage.SetNumber(execRegAt(regsBase, int(a)), nums[j])
						continue
					}
					break
				}
				if uint(j) < uint(o.Raw().ElemCount()) {
					if e := o.Raw().Elem(j); e.O != storage.HoleObject {
						*execRegAt(regsBase, int(a)) = e
						continue
					}
				}
				// The same as OpGetIndex for typed arrays.
				if t, ok := o.Ext.(*storage.TypedArray); ok && t.Type < element.BigInt64 && t.Type != element.Float16 && !t.Tracking && uint(j) < uint(t.FixedLength) {
					if r, s := execRegAt(regsBase, int(a)), t.Type.Size(); t.Offset+t.FixedLength*s <= len(t.Data.Data) {
						b := t.Data.Data[t.Offset+j*s:]
						var x float64
						switch t.Type {
						case element.Int8:
							x = float64(int8(b[0]))
						case element.Uint8, element.Uint8Clamped:
							x = float64(b[0])
						case element.Int16:
							x = float64(int16(execReadLE16(b)))
						case element.Uint16:
							x = float64(execReadLE16(b))
						case element.Int32:
							x = float64(int32(execReadLE32(b)))
						case element.Uint32:
							x = float64(execReadLE32(b))
						case element.Float32:
							x = float64(math.Float32frombits(execReadLE32(b)))
						default:
							x = math.Float64frombits(execReadLE64(b))
						}
						storage.SetNumber(r, x)
						continue
					}
				}
				// The same as OpGetIndex for a string.
				if o.Kind == storage.KindString && o.Flags()&(storage.ObjASCIIKnown|storage.ObjASCII) == storage.ObjASCIIKnown|storage.ObjASCII && uint(j) < uint(len(o.Text())) {
					if o.Flags()&storage.ObjReversed != 0 {
						j = len(o.Text()) - 1 - j
					}
					*execRegAt(regsBase, int(a)) = ag.Strings.Ascii[o.Text()[j]]
					continue
				}
			}
		case bytecode.OpSetIndex, bytecode.OpSetIndexStrict:
			// OpSetIndexInt's case at the end of this switch has the same fast paths for the key in
			// the instruction; a change to one belongs in the other.
			v, k, rhsReg := *execRegAt(regsBase, int(i.A)), *execRegAt(regsBase, int(i.B)), i.C
			if o := v.O; o != nil && k.O == storage.NumberObject {
				j := int(k.N)
				if float64(j) != k.N {
					break
				}
				if o.Pinned&storage.PackedNums != 0 {
					if count := o.Raw().NumCount(); uint(j) < uint(count) {
						if x := *execRegAt(regsBase, int(rhsReg)); x.O == storage.NumberObject {
							o.Raw().SetNum(j, x.N)
							continue
						}
						break
					} else if j == count && j < o.Raw().NumRoom() && o.Flags() == 0 && !ag.ProtoElemsDirty &&
						uint(j) <= storage.MaxArrayIndex && uint32(j) == o.Length() && o.Shape() == ag.active.realm.Shapes.Array {
						if x := *execRegAt(regsBase, int(rhsReg)); x.O == storage.NumberObject {
							if validateExec {
								ag.active.checkAppend(o)
							}
							o.Raw().ExtendNums(j + 1)
							o.Raw().SetNum(j, x.N)
							o.Raw().SetLength(uint32(j + 1))
							continue
						}
					}
					break
				}
				if uint(j) < uint(o.Raw().ElemCount()) {
					if o.Raw().Elem(j).O != storage.HoleObject && !o.Raw().ElemsShared() {
						o.Raw().SetElem(j, *execRegAt(regsBase, int(rhsReg)))
						continue
					}
					// A store into a hole or into shared elements takes the switch below.
					break
				}
				// The stores of a number into a typed array of numbers other than Float16, as in
				// typedArraySet, with every check before the data is loaded as in OpGetIndex. A
				// number beyond the range of int64, NaN included, goes to the switch below, so that
				// an integer element takes the low bytes of int64(f).
				if t, ok := o.Ext.(*storage.TypedArray); ok && t.NumberStore && t.Type != element.Float16 {
					if x := *execRegAt(regsBase, int(rhsReg)); x.O == storage.NumberObject && !t.Tracking && uint(j) < uint(t.FixedLength) && numconv.InInt64Range(x.N) {
						if s := t.Type.Size(); t.Offset+t.FixedLength*s <= len(t.Data.Data) {
							b, f := t.Data.Data[t.Offset+j*s:], x.N
							// The most common types are tested first.
							if u := uint64(int64(f)); t.Type == element.Int32 || t.Type == element.Uint32 {
								execWriteLE32(b, uint32(u))
							} else if t.Type == element.Float64 {
								execWriteLE64(b, math.Float64bits(f))
							} else if t.Type == element.Int8 || t.Type == element.Uint8 {
								b[0] = byte(u)
							} else if t.Type == element.Float32 {
								execWriteLE32(b, math.Float32bits(float32(f)))
							} else if t.Type == element.Uint8Clamped {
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
								execWriteLE16(b, uint16(u))
							}
							continue
						}
					}
					// The append below does not apply to a typed array.
					break
				}
				// A dense append in place requires an extensible receiver with no indexed
				// properties stored in its shape or inherited from its prototypes.
				if j == o.Raw().ElemCount() && j < o.Raw().ElemRoom() && o.Flags() == 0 && !ag.ProtoElemsDirty {
					switch {
					case o.Kind == storage.KindArray && uint32(j) == o.Length() && o.Shape() == ag.active.realm.Shapes.Array:
						if validateExec {
							ag.active.checkAppend(o)
						}
						o.Raw().ExtendElems(j + 1)
						o.Raw().SetElem(j, *execRegAt(regsBase, int(rhsReg)))
						o.Raw().SetLength(uint32(j + 1))
						continue
					case o.Kind == storage.KindObject && o.Class == storage.ClassObject && uint(j) < math.MaxUint32:
						// %Object.prototype% is an ordinary object with an immutable nil prototype.
						if o.Shape().Proto == ag.active.realm.Intrinsics[storage.IntrinsicObjectPrototype] {
							if validateExec {
								ag.active.checkObjectAppend(o)
							}
							o.Raw().ExtendElems(j + 1)
							o.Raw().SetElem(j, *execRegAt(regsBase, int(rhsReg)))
							continue
						}
					}
				}
			}
		case bytecode.OpAdd:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), x.N+y.N)
				continue
			} else if x.O == storage.BigInt64Object && y.O == storage.BigInt64Object && ag.MaxBigIntResultBits >= 64 {
				if result, ok := storage.Add64(int64(math.Float64bits(x.N)), int64(math.Float64bits(y.N))); ok {
					storage.SetBigInt64(execRegAt(regsBase, int(i.A)), result)
					continue
				}
			}
		case bytecode.OpConcatK:
			x := *execRegAt(regsBase, int(i.B))
			if x.O == storage.NumberObject && fp.Consts[i.C].O == ag.active.realm.Strings.Empty.O {
				if n := uint64(x.N); n < 1000 && float64(n) == x.N {
					r := ag.active.realm
					if n < 10 {
						*execRegAt(regsBase, int(i.A)) = r.Strings.Ascii['0'+byte(n)]
						continue
					}
					tens := n / 10
					data := (n%10+'0')<<8 | (tens%10 + '0')
					length := 2
					if tens >= 10 {
						data = data<<8 | (tens/10 + '0')
						length = 3
					}
					*execRegAt(regsBase, int(i.A)) = storage.Value{
						N: math.Float64frombits(data),
						O: &r.Shapes.ShortStrings[length],
					}
					continue
				}
			}
		case bytecode.OpAppend, bytecode.OpAppendK, bytecode.OpPrepend, bytecode.OpPrependK:
			x := *execRegAt(regsBase, int(i.A))
			if x.O == nil || x.O.Kind != storage.KindString {
				break
			}
			xLen := len(x.O.Text())
			if xLen > shortstrings.MaxBytes {
				break
			}
			var y storage.Value
			if i.Op == bytecode.OpAppendK || i.Op == bytecode.OpPrependK {
				y = fp.Consts[i.B]
			} else {
				y = *execRegAt(regsBase, int(i.B))
			}
			if y.O == nil || y.O.Kind != storage.KindString {
				break
			}
			yLen := len(y.O.Text())
			length := xLen + yLen
			if length > shortstrings.MaxBytes {
				break
			}
			if yLen == 0 {
				continue
			}
			if xLen == 0 {
				*execRegAt(regsBase, int(i.A)) = y
				continue
			}
			a, b := math.Float64bits(x.N), math.Float64bits(y.N)
			if !shortstrings.IsASCII(a | b) {
				break
			}
			// Joining ASCII strings preserves their packed bytes.
			data := a | b<<(8*xLen)
			if i.Op == bytecode.OpPrepend || i.Op == bytecode.OpPrependK {
				data = b | a<<(8*yLen)
			}
			*execRegAt(regsBase, int(i.A)) = storage.Value{
				N: math.Float64frombits(data),
				O: &ag.active.realm.Shapes.ShortStrings[length],
			}
			continue
		case bytecode.OpSub:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), x.N-y.N)
				continue
			} else if x.O == storage.BigInt64Object && y.O == storage.BigInt64Object {
				if result, ok := storage.Sub64(int64(math.Float64bits(x.N)), int64(math.Float64bits(y.N))); ok {
					storage.SetBigInt64(execRegAt(regsBase, int(i.A)), result)
					continue
				}
			}
		case bytecode.OpMul:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(x.N*y.N))
				continue
			} else if x.O == storage.BigInt64Object && y.O == storage.BigInt64Object {
				a, b := int64(math.Float64bits(x.N)), int64(math.Float64bits(y.N))
				hi, lo := bits.Mul64(uint64(a), uint64(b))
				// Correct the high word for the sign of each operand.
				hi -= uint64(a>>63)&uint64(b) + uint64(b>>63)&uint64(a)
				if product := int64(lo); hi == uint64(product>>63) {
					storage.SetBigInt64(execRegAt(regsBase, int(i.A)), product)
					continue
				}
			}
		case bytecode.OpMulAdd:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(x.N*y.N))
				continue
			} else if x.O == storage.BigInt64Object && y.O == storage.BigInt64Object && ag.MaxBigIntResultBits >= 64 {
				a, b := int64(math.Float64bits(x.N)), int64(math.Float64bits(y.N))
				hi, lo := bits.Mul64(uint64(a), uint64(b))
				hi -= uint64(a>>63)&uint64(b) + uint64(b>>63)&uint64(a)
				if product := int64(lo); hi == uint64(product>>63) {
					next := ip
					addend := next.C
					if addend == i.A {
						addend = next.B
					}
					if z := *execRegAt(regsBase, int(addend)); z.O == storage.BigInt64Object {
						if sum, ok := storage.Add64(product, int64(math.Float64bits(z.N))); ok {
							storage.SetBigInt64(execRegAt(regsBase, int(next.A)), sum)
							ip = execInstrAt(next, 1)
							continue
						}
					}
					// The add needs slow dispatch. Publish the product before handing it off.
					storage.SetBigInt64(execRegAt(regsBase, int(i.A)), product)
					if validateExec {
						ag.checkStep(fp, execInstrOffset(codeBase, next), unsafe.Slice(regsBase, fp.Nregs+1))
					}
					ip = execInstrAt(next, 1)
				}
			}
		case bytecode.OpDiv:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), x.N/y.N)
				continue
			}
		case bytecode.OpMod:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				if xi, yi := int32(x.N), int32(y.N); xi > 0 && yi > 0 && float64(xi) == x.N && float64(yi) == y.N {
					storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(xi%yi))
					continue
				}
			}
		case bytecode.OpBitAnd:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject && numconv.InInt64Range(x.N) && numconv.InInt64Range(y.N) {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(int32(int64(x.N))&int32(int64(y.N))))
				continue
			}
		case bytecode.OpBitOr:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject && numconv.InInt64Range(x.N) && numconv.InInt64Range(y.N) {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(int32(int64(x.N))|int32(int64(y.N))))
				continue
			}
		case bytecode.OpBitXor:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject && numconv.InInt64Range(x.N) && numconv.InInt64Range(y.N) {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(int32(int64(x.N))^int32(int64(y.N))))
				continue
			}
		case bytecode.OpShl:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject && numconv.InInt64Range(x.N) && numconv.InInt64Range(y.N) {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(int32(int64(x.N))<<(uint32(int64(y.N))&31)))
				continue
			}
		case bytecode.OpShr:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject && numconv.InInt64Range(x.N) && numconv.InInt64Range(y.N) {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(int32(int64(x.N))>>(uint32(int64(y.N))&31)))
				continue
			}
		case bytecode.OpUShr:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject && numconv.InInt64Range(x.N) && numconv.InInt64Range(y.N) {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(uint32(int64(x.N))>>(uint32(int64(y.N))&31)))
				continue
			}
		case bytecode.OpAddK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), x.N+fp.Consts[i.C].N)
				continue
			}
		case bytecode.OpSubK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), x.N-fp.Consts[i.C].N)
				continue
			}
		case bytecode.OpMulK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(x.N*fp.Consts[i.C].N))
				continue
			}
		case bytecode.OpDivK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), x.N/fp.Consts[i.C].N)
				continue
			}
		case bytecode.OpModK:
			if x, y := *execRegAt(regsBase, int(i.B)), fp.Consts[i.C]; x.O == storage.NumberObject {
				if xi, yi := int32(x.N), int32(y.N); xi > 0 && yi > 0 && float64(xi) == x.N && float64(yi) == y.N {
					storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(xi%yi))
					continue
				}
			}
		case bytecode.OpBitAndK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject && numconv.InInt64Range(x.N) {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(int32(int64(x.N))&int32(fp.Consts[i.C].N)))
				continue
			}
		case bytecode.OpBitOrK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject && numconv.InInt64Range(x.N) {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(int32(int64(x.N))|int32(fp.Consts[i.C].N)))
				continue
			}
		case bytecode.OpShlK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject && numconv.InInt64Range(x.N) {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(int32(int64(x.N))<<(uint32(fp.Consts[i.C].N)&31)))
				continue
			}
		case bytecode.OpShrK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject && numconv.InInt64Range(x.N) {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(int32(int64(x.N))>>(uint32(fp.Consts[i.C].N)&31)))
				continue
			}
		case bytecode.OpUShrK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject && numconv.InInt64Range(x.N) {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(uint32(int64(x.N))>>(uint32(fp.Consts[i.C].N)&31)))
				continue
			}
		case bytecode.OpNeg:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), -x.N)
				continue
			}
		case bytecode.OpInc:
			if x := execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				k := x.N + 1
				if i.A == i.B {
					x.N = k
				} else {
					storage.SetNumber(execRegAt(regsBase, int(i.A)), k)
				}
				continue
			}
		case bytecode.OpDec:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), x.N-1)
				continue
			}
		case bytecode.OpPostInc:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				storage.SetNumber(execRegAt(regsBase, int(i.A)), x.N)
				storage.SetNumber(execRegAt(regsBase, int(i.B)), x.N+1)
				continue
			}
		case bytecode.OpPostDec:
			if x := execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				k := x.N
				storage.SetNumber(execRegAt(regsBase, int(i.A)), k)
				x.N = k - 1
				continue
			}
		case bytecode.OpIncGetIndex:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				k := x.N + 1
				storage.SetNumber(execRegAt(regsBase, int(i.A)), k)
				// The next instruction is an OpGetIndex with the key k. It runs here only when it
				// reads an element, as in its own fast path, and runs on its own otherwise.
				n := ip
				if o := execRegAt(regsBase, int(n.B)).O; o != nil {
					if j := int(k); float64(j) == k {
						if o.Pinned&storage.PackedNums != 0 {
							if nums := o.Raw().Nums(); uint(j) < uint(len(nums)) {
								storage.SetNumber(execRegAt(regsBase, int(n.A)), nums[j])
								ip = execInstrAt(n, 1)
							}
						} else if uint(j) < uint(o.Raw().ElemCount()) {
							if e := o.Raw().Elem(j); e.O != storage.HoleObject {
								*execRegAt(regsBase, int(n.A)) = e
								ip = execInstrAt(n, 1)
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
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				if k, j := x.N, int(x.N); float64(j) == k {
					storage.SetNumber(execRegAt(regsBase, int(i.A)), k)
					storage.SetNumber(execRegAt(regsBase, int(i.B)), k+1)
					// As in OpIncGetIndex.
					n := ip
					if o := execRegAt(regsBase, int(n.B)).O; o != nil {
						if o.Pinned&storage.PackedNums != 0 {
							if nums := o.Raw().Nums(); uint(j) < uint(len(nums)) {
								storage.SetNumber(execRegAt(regsBase, int(n.A)), nums[j])
								ip = execInstrAt(n, 1)
							}
						} else if uint(j) < uint(o.Raw().ElemCount()) {
							if e := o.Raw().Elem(j); e.O != storage.HoleObject {
								*execRegAt(regsBase, int(n.A)) = e
								ip = execInstrAt(n, 1)
							}
						}
					}
					continue
				}
			}
		case bytecode.OpLt:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				*execRegAt(regsBase, int(i.A)) = storage.Bool(x.N < y.N)
				continue
			}
		case bytecode.OpLe:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				*execRegAt(regsBase, int(i.A)) = storage.Bool(x.N <= y.N)
				continue
			}
		case bytecode.OpGt:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				*execRegAt(regsBase, int(i.A)) = storage.Bool(x.N > y.N)
				continue
			}
		case bytecode.OpGe:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				*execRegAt(regsBase, int(i.A)) = storage.Bool(x.N >= y.N)
				continue
			}
		case bytecode.OpEq, bytecode.OpNe:
			// IsLooselyEqual, for the operands it can tell without a call, as in looseEquals:
			// two numbers, one value twice, an undefined or null operand, two objects, and two
			// interned strings, which differ in content when they are different objects.
			x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C))
			eq, known := false, true
			if x.O == storage.NumberObject && y.O == storage.NumberObject {
				eq = x.N == y.N
			} else if x.O == y.O && math.Float64bits(x.N) == math.Float64bits(y.N) {
				eq = true
			} else if xn, yn := x.IsNullish(), y.IsNullish(); xn || yn {
				eq = xn && yn || x.IsHTMLDDA() || y.IsHTMLDDA()
			} else if x.O.Kind >= storage.KindFirstObject && y.O.Kind >= storage.KindFirstObject {
				eq = x.O == y.O
			} else if x.O == y.O || x.O.Flags()&y.O.Flags()&storage.ObjInterned == 0 {
				known = false
			}
			if known {
				*execRegAt(regsBase, int(i.A)) = storage.Bool(eq == (i.Op == bytecode.OpEq))
				continue
			}
		case bytecode.OpNot:
			// ToBoolean, for the kinds it can tell without a call, as in OpJumpIf.
			if v := *execRegAt(regsBase, int(i.B)); v.O == storage.NumberObject {
				*execRegAt(regsBase, int(i.A)) = storage.Bool(v.N == 0 || v.N != v.N)
				continue
			} else if o := v.O; o == nil || o.Kind <= storage.KindFalse {
				*execRegAt(regsBase, int(i.A)) = storage.Bool(true)
				continue
			} else if o.Kind == storage.KindTrue || o.Kind >= storage.KindObject {
				// storage.KindHTMLDDA is below storage.KindObject and takes the slow path.
				*execRegAt(regsBase, int(i.A)) = storage.Bool(false)
				continue
			}
		case bytecode.OpJump:
			target := execInstrAt(codeBase, int(i.A))
			if !execInstrBefore(target, ip) || !ag.InterruptFlag.Load() {
				ip = target
				continue
			}
		case bytecode.OpJumpIf, bytecode.OpJumpIfNot:
			// ToBoolean, for the kinds it can tell without a call.
			v := *execRegAt(regsBase, int(i.B))
			t, known := false, true
			if o := v.O; o == storage.NumberObject {
				t = v.N != 0 && v.N == v.N
			} else if o == nil {
				t = false
			} else if k := o.Kind; k == storage.KindTrue {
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
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			}
		case bytecode.OpJumpIfNullish:
			if x := *execRegAt(regsBase, int(i.B)); x.IsNullish() || i.C != 0 && x.IsHTMLDDA() {
				ip = execInstrAt(codeBase, int(i.A))
			}
			continue
		case bytecode.OpJumpIfNotNullish:
			if x := *execRegAt(regsBase, int(i.B)); !x.IsNullish() && (i.C == 0 || !x.IsHTMLDDA()) {
				ip = execInstrAt(codeBase, int(i.A))
			}
			continue
		case bytecode.OpJumpIfUndef:
			if execRegAt(regsBase, int(i.B)).O == nil {
				ip = execInstrAt(codeBase, int(i.A))
			}
			continue
		case bytecode.OpJumpIfNotUndef:
			if execRegAt(regsBase, int(i.B)).O != nil {
				ip = execInstrAt(codeBase, int(i.A))
			}
			continue
		case bytecode.OpJumpNotLt:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				if !(x.N < y.N) {
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			}
		case bytecode.OpJumpNotLe:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				if !(x.N <= y.N) {
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			}
		case bytecode.OpJumpNotGt:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				if !(x.N > y.N) {
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			}
		case bytecode.OpJumpNotGe:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				if !(x.N >= y.N) {
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			}
		case bytecode.OpJumpNotEq, bytecode.OpJumpNotNe:
			// The same cases as OpEq.
			x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C))
			eq, known := false, true
			if x.O == storage.NumberObject && y.O == storage.NumberObject {
				eq = x.N == y.N
			} else if x.O == y.O && math.Float64bits(x.N) == math.Float64bits(y.N) {
				eq = true
			} else if xn, yn := x.IsNullish(), y.IsNullish(); xn || yn {
				eq = xn && yn || x.IsHTMLDDA() || y.IsHTMLDDA()
			} else if x.O.Kind >= storage.KindFirstObject && y.O.Kind >= storage.KindFirstObject {
				eq = x.O == y.O
			} else if x.O == y.O || x.O.Flags()&y.O.Flags()&storage.ObjInterned == 0 {
				known = false
			}
			if known {
				if eq != (i.Op == bytecode.OpJumpNotEq) {
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			}
		case bytecode.OpJumpNotSEq:
			// The cases of IsStrictlyEqual that need no call: two numbers, one value twice, and two
			// interned strings, which differ in content when they are different objects.
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				if x.N != y.N {
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			} else if x.O == y.O && math.Float64bits(x.N) == math.Float64bits(y.N) {
				continue
			} else if x.O != y.O && x.O != nil && y.O != nil && x.O.Flags()&y.O.Flags()&storage.ObjInterned != 0 {
				ip = execInstrAt(codeBase, int(i.A))
				continue
			}
		case bytecode.OpJumpNotSNe:
			// The same cases as OpJumpNotSEq.
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				if x.N == y.N {
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			} else if x.O == y.O && math.Float64bits(x.N) == math.Float64bits(y.N) {
				ip = execInstrAt(codeBase, int(i.A))
				continue
			} else if x.O != y.O && x.O != nil && y.O != nil && x.O.Flags()&y.O.Flags()&storage.ObjInterned != 0 {
				continue
			}
		case bytecode.OpStrictEq, bytecode.OpStrictNe:
			// The same cases as OpJumpNotSEq.
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				*execRegAt(regsBase, int(i.A)) = storage.Bool((x.N == y.N) == (i.Op == bytecode.OpStrictEq))
				continue
			} else if x.O == y.O && math.Float64bits(x.N) == math.Float64bits(y.N) {
				*execRegAt(regsBase, int(i.A)) = storage.Bool(i.Op == bytecode.OpStrictEq)
				continue
			} else if x.O != y.O && x.O != nil && y.O != nil && x.O.Flags()&y.O.Flags()&storage.ObjInterned != 0 {
				*execRegAt(regsBase, int(i.A)) = storage.Bool(i.Op != bytecode.OpStrictEq)
				continue
			}
		case bytecode.OpJumpNotLtK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				if !(x.N < fp.Consts[i.C].N) {
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			}
		case bytecode.OpJumpNotLeK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				if !(x.N <= fp.Consts[i.C].N) {
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			}
		case bytecode.OpJumpNotGtK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				if !(x.N > fp.Consts[i.C].N) {
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			}
		case bytecode.OpJumpNotGeK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				if !(x.N >= fp.Consts[i.C].N) {
					ip = execInstrAt(codeBase, int(i.A))
				}
				continue
			}
		case bytecode.OpJumpNotSEqK:
			if x := *execRegAt(regsBase, int(i.B)); x.O != storage.NumberObject || x.N != fp.Consts[i.C].N {
				ip = execInstrAt(codeBase, int(i.A))
			}
			continue
		case bytecode.OpJumpNotSNeK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject && x.N == fp.Consts[i.C].N {
				ip = execInstrAt(codeBase, int(i.A))
			}
			continue
		case bytecode.OpJumpNotSEqP:
			if execRegAt(regsBase, int(i.B)).O != primObjects[i.C] {
				ip = execInstrAt(codeBase, int(i.A))
			}
			continue
		case bytecode.OpJumpNotSNeP:
			if execRegAt(regsBase, int(i.B)).O == primObjects[i.C] {
				ip = execInstrAt(codeBase, int(i.A))
			}
			continue
		case bytecode.OpJumpIfInt:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject && x.N == float64(i.C) {
				ip = execInstrAt(codeBase, int(i.A))
			}
			continue
		case bytecode.OpInstanceof:
			// An ordinary function whose prototype property the cache holds, with the
			// @@hasInstance of %Function.prototype%: OrdinaryHasInstance walks the prototype
			// chain of b, unless a proxy is on it.
			if co := execRegAt(regsBase, int(i.C)).O; co != nil && !ag.InterruptFlag.Load() {
				c := &fp.Caches[ip.A]
				if co.Shape() == c.Shape && c.Kind == storage.CacheOwn && c.Epoch == ag.ProtoEpoch && co.Class == storage.ClassFunction && co.Fn != nil && co.Fn.Bound == nil {
					if p := co.Raw().Slot(int(c.Slot)).O; p != nil && p.Kind >= storage.KindFirstObject {
						r, known := false, true
						if o := execRegAt(regsBase, int(i.B)).O; o != nil && o.Kind >= storage.KindFirstObject {
							for h := o; ; {
								if h.Class == storage.ClassProxy {
									known = false
									break
								}
								if h = h.Shape().Proto; h == nil {
									break
								}
								if h == p {
									r = true
									break
								}
							}
						}
						if known {
							if validateExec {
								ag.active.checkInstanceofHit(fp, execInstrOffset(codeBase, i), *execRegAt(regsBase, int(i.B)), co, c.Slot, r)
							}
							*execRegAt(regsBase, int(i.A)) = storage.Bool(r)
							ip = execInstrAt(ip, 1)
							continue
						}
					}
				}
			}
		case bytecode.OpArrayPush:
			if o := execRegAt(regsBase, int(i.A)).O; o.Pinned&storage.PackedNums != 0 {
				if v := *execRegAt(regsBase, int(i.B)); v.O == storage.NumberObject {
					if n := o.Raw().NumCount(); n < o.Raw().NumRoom() {
						o.Raw().ExtendNums(n + 1)
						o.Raw().SetNum(n, v.N)
						o.Raw().SetLength(uint32(n + 1))
						continue
					}
				}
			} else if n := o.Raw().ElemCount(); n < o.Raw().ElemRoom() {
				o.Raw().ExtendElems(n + 1)
				o.Raw().SetElem(n, *execRegAt(regsBase, int(i.B)))
				o.Raw().SetLength(uint32(n + 1))
				continue
			}
		case bytecode.OpDefineFieldK:
			o := execRegAt(regsBase, int(i.A)).O
			if c := &fp.Caches[i.B]; o.Shape() == c.Shape && c.Kind == storage.CacheAdd {
				if n := o.Raw().SlotCount(); n < o.Raw().SlotRoom() {
					if validateExec {
						ag.active.checkDefineHit(fp, execInstrOffset(codeBase, i), o, fp.Keys[i.B], c.Next)
					}
					o.Raw().SetShape(c.Next)
					o.Raw().ExtendSlots(n + 1)
					o.Raw().SetSlot(n, *execRegAt(regsBase, int(i.C)))
					continue
				}
			}
		case bytecode.OpCallUndef:
			// Resolve receiverless JavaScript calls before handling the other call forms.
			if !fp.HeapRegs && !ag.InterruptFlag.Load() {
				first, argc := int(i.B)+2, int(i.C)
				if f := execRegAt(regsBase, int(i.B)).O; f != nil && f.Fn != nil {
					if c := f.Fn.Code; c != nil && c.InlineFrames && c.Realm == fp.Realm {
						n := len(ag.frames)
						argBase := ag.frames[n-1].base + first
						base, extraBase := argBase, -1
						if argc > c.Nparams && c.NeedsExtra {
							// The callee's registers start above the arguments it needs to keep.
							base, extraBase = argBase+argc, argBase+c.Nparams
						}
						end := base + c.Nregs + 1
						// The frames have room for at most maxFrames.
						if end+stackHeadroom <= len(ag.stack) && n < cap(ag.frames) {
							// Validation steps through the callee's instructions.
							if !validateExec {
								switch c.LeafKind {
								case storage.LeafReturnConst, storage.LeafReturnParam:
									v := c.LeafValue
									if c.LeafKind == storage.LeafReturnParam && int(c.LeafIndex) < argc {
										v = *execRegAt(regsBase, first+int(c.LeafIndex))
									}
									*execRegAt(regsBase, int(i.A)) = v
									continue
								case storage.LeafStepUpval:
									if p := f.Fn.Upvals[c.LeafIndex].P; p.O == storage.NumberObject {
										storage.SetNumber(p, p.N+c.LeafStep)
										*execRegAt(regsBase, int(i.A)) = storage.Undefined
										continue
									}
								}
							}
							// Keep the surplus arguments below the frame's register window.
							ag.frames[n-1].pc = execInstrOffset(codeBase, ip)
							ag.stackHigh = max(ag.stackHigh, end)
							if extraBase >= 0 {
								for j := range c.Nparams {
									ag.stack[base+j] = ag.stack[argBase+j]
								}
							}
							if from, to := c.FirstCleared(argc), c.Nclear; from < to {
								clearFrameRegs(ag.stack[base:], from, to)
							}
							ag.frames = ag.frames[:n+1]
							ag.framesHigh = max(ag.framesHigh, n+1)
							fr := &ag.frames[n]
							fr.fp, fr.cl, fr.this = c, f, storage.Undefined
							fr.pc, fr.base, fr.ret, fr.plainReturn, fr.argc, fr.extraBase = 0, base, i.A, true, argc, extraBase
							fp = c
							codeBase = unsafe.SliceData(c.Code)
							ip = codeBase
							regsBase = &ag.stack[base]
							if r := c.ThisReg; r >= 0 && !c.ThisSloppy {
								*execRegAt(regsBase, int(r)) = storage.Undefined
								ip = execInstrAt(codeBase, 1)
							}
							continue
						}
					}
				}
			}
			fallthrough
		case bytecode.OpGetMethod, bytecode.OpCall, bytecode.OpCallCall:
			if i.Op == bytecode.OpGetMethod {
				// A data property read through the cache, as in OpGetProp's case. An immediately
				// following OpCall on the same register runs here too.
				// The this value goes in place first, as the case in exec does too, so that it
				// does not stay in registers across the tests of the cache.
				a := i.A
				v := *execRegAt(regsBase, int(i.B))
				*execRegAt(regsBase, int(a)+1) = v
				o := v.O
				if o == nil {
					break
				}
				c := &fp.Caches[i.C]
			getMethod:
				e := &c.CacheEntry
				if o.Shape() != e.Shape {
					e = &c.Second
					if o.Shape() != e.Shape {
						// A number reads through the cache as Number.prototype, as in OpGetProp.
						if o != storage.NumberObject {
							break
						}
						o = ag.active.realm.Intrinsics[storage.IntrinsicNumberPrototype]
						goto getMethod
					}
				}
				var m storage.Value
				if e.Kind != storage.CacheOwn {
					if e.Kind != storage.CacheProto || e.Epoch != ag.ProtoEpoch {
						if o != storage.NumberObject {
							break
						}
						o = ag.active.realm.Intrinsics[storage.IntrinsicNumberPrototype]
						goto getMethod
					}
					m = *e.Ref
				} else {
					m = o.Raw().Slot(int(e.Slot))
				}
				if validateExec {
					ag.active.checkEntryRead(fp, execInstrOffset(codeBase, i), v, o, fp.Keys[i.C], e)
				}
				n := ip
				*execRegAt(regsBase, int(a)) = m
				if n.Op != bytecode.OpCall || n.B != a {
					continue
				}
				i = n
				ip = execInstrAt(n, 1)
			}
			if ag.InterruptFlag.Load() {
				break
			}
			// f is the callee and first the register of its first argument. The this value is in
			// the register before first, and is read only once the frame is certain, so that it
			// takes no registers while the frame is checked.
			b := int(i.B)
			f, first, argc := execRegAt(regsBase, b).O, b+2, int(i.C)
			if i.Op == bytecode.OpCallCall {
				if f != ag.active.realm.Intrinsics[storage.IntrinsicFunctionPrototypeCall] {
					f = nil
				} else {
					f, first, argc = execRegAt(regsBase, b+1).O, b+3, max(argc-1, 0)
				}
			}
			if !fp.HeapRegs && f != nil && f.Fn != nil {
				if c := f.Fn.Code; c != nil && c.InlineFrames && c.Realm == fp.Realm {
					n := len(ag.frames)
					argBase := ag.frames[n-1].base + first
					// The caller's registers already cover all the arguments.
					end := argBase + c.Nregs + 1
					// The frames have room for at most maxFrames.
					if (argc <= c.Nparams || !c.NeedsExtra) && end+stackHeadroom <= len(ag.stack) && n < cap(ag.frames) {
						var this storage.Value
						if i.Op != bytecode.OpCallUndef && (i.Op != bytecode.OpCallCall || i.C > 0) {
							this = *execRegAt(regsBase, first-1)
						}
						if site := c.ReturnedProperty; site != nil && this.IsObject() {
							if e := site.Entry(this.O.Shape()); e != nil && e.Kind == storage.CacheOwn {
								if validateExec {
									ag.active.checkReturnedProperty(c, this, e)
								}
								*execRegAt(regsBase, int(i.A)) = this.O.Raw().Slot(int(e.Slot))
								continue
							}
						}
						// Reuse the available stack and frame storage for a prepared call. This builds
						// the same frame as pushFrame and the OpApplyFwd case in exec.
						ag.frames[n-1].pc = execInstrOffset(codeBase, ip)
						ag.stackHigh = max(ag.stackHigh, end)
						if from, to := c.FirstCleared(argc), c.Nclear; from < to {
							clearFrameRegs(ag.stack[argBase:], from, to)
						}
						ag.frames = ag.frames[:n+1]
						ag.framesHigh = max(ag.framesHigh, n+1)
						fr := &ag.frames[n]
						fr.fp, fr.cl, fr.this = c, f, this
						// The callee belongs to the current realm, which is that of the running frame.
						fr.pc, fr.base, fr.ret, fr.plainReturn, fr.argc, fr.extraBase = 0, argBase, i.A, true, argc, -1
						fp = c
						codeBase = unsafe.SliceData(c.Code)
						ip = codeBase
						regsBase = &ag.stack[argBase]
						if r := c.ThisReg; r >= 0 && (!c.ThisSloppy || this.O != nil && this.O.Kind >= storage.KindFirstObject) {
							// Do what the first instruction does, and start after it.
							*execRegAt(regsBase, int(r)) = this
							ip = execInstrAt(codeBase, 1)
						}
						continue
					}
				} else if c == nil {
					switch argc {
					case 2:
						// Go's min and max of floats handle NaN and signed zero as Math.min and Math.max do.
						if info := f.Fn.Info; info != nil && info.Extremum != ExtremumNone {
							if x, y := *execRegAt(regsBase, first), *execRegAt(regsBase, first+1); x.O == storage.NumberObject && y.O == storage.NumberObject {
								if info.Extremum == ExtremumMin {
									storage.SetNumber(execRegAt(regsBase, int(i.A)), min(x.N, y.N))
								} else {
									storage.SetNumber(execRegAt(regsBase, int(i.A)), max(x.N, y.N))
								}
								continue
							}
						}
					case 0, 1:
						if i.Op == bytecode.OpCallUndef || (i.Op == bytecode.OpCallCall && i.C == 0) {
							break
						}
						r := ag.active.realm
						o := execRegAt(regsBase, first-1).O
						if o == nil || o.Kind != storage.KindArray || o.Flags() != 0 || o.Shape() != r.Shapes.Array {
							break
						}
						n := int(o.Length())
						if argc == 1 && f == r.Intrinsics[storage.IntrinsicArrayPrototypePush] {
							if uint64(n) > storage.MaxArrayIndex || o.Raw().ElemsShared() {
								break
							}
							if ag.ProtoElemsDirty {
								// The summary may describe an indexed prototype in a different chain.
								a := r.Intrinsics[storage.IntrinsicArrayPrototype]
								p := a.Shape().Proto
								if p != r.Intrinsics[storage.IntrinsicObjectPrototype] || p.Shape().Proto != nil ||
									a.Raw().ElemCount() != 0 || p.Raw().ElemCount() != 0 || a.Raw().NumCount() != 0 || p.Raw().NumCount() != 0 ||
									(a.Flags()|p.Flags())&storage.ObjSparse != 0 {
									break
								}
							}
							v := *execRegAt(regsBase, first)
							if o.Pinned&storage.PackedNums != 0 {
								room := o.Raw().NumRoom()
								if v.O != storage.NumberObject || n != o.Raw().NumCount() || n >= room {
									break
								}
								if n+1 <= storage.MaxPresizedElems && pushSample(uint32(n+1), room) {
									break
								}
								if validateExec {
									ag.active.checkAppend(o)
								}
								o.Raw().ExtendNums(n + 1)
								o.Raw().SetNum(n, v.N)
							} else {
								room := o.Raw().ElemRoom()
								if n != o.Raw().ElemCount() || n >= room {
									break
								}
								if n+1 > storage.MinElems && n+1 <= storage.MaxPresizedElems && pushSample(uint32(n+1), room) {
									break
								}
								if validateExec {
									ag.active.checkAppend(o)
								}
								o.Raw().ExtendElems(n + 1)
								o.Raw().SetElem(n, v)
							}
							o.Raw().SetLength(uint32(n + 1))
							storage.SetNumber(execRegAt(regsBase, int(i.A)), float64(n+1))
							continue
						}
						if argc == 0 && f == r.Intrinsics[storage.IntrinsicArrayPrototypePop] {
							if n == 0 {
								*execRegAt(regsBase, int(i.A)) = storage.Undefined
								continue
							}
							if o.Ext != nil {
								break
							}
							if o.Pinned&storage.PackedNums != 0 {
								nums := o.Raw().Nums()
								if n != len(nums) || storage.ElemsStorageOversized(n-1, cap(nums)) {
									break
								}
								storage.SetNumber(execRegAt(regsBase, int(i.A)), nums[n-1])
								o.Raw().ExtendNums(n - 1)
							} else {
								if n != o.Raw().ElemCount() || o.Raw().ElemsShared() || storage.ElemsStorageOversized(n-1, o.Raw().ElemRoom()) {
									break
								}
								v := o.Raw().Elem(n - 1)
								if v.O == storage.HoleObject {
									break
								}
								if v.O != storage.NumberObject {
									o.Raw().SetElem(n-1, storage.Value{})
								}
								o.Raw().ExtendElems(n - 1)
								*execRegAt(regsBase, int(i.A)) = v
							}
							o.Raw().SetLength(uint32(n - 1))
							continue
						}
					}
				}
			}
		case bytecode.OpReturn, bytecode.OpReturnUndef:
			// The frame is popped as in the OpReturn case in exec, which handles generators,
			// upvalues to close, the return out of the loop and a change of realm; a change to
			// the popping belongs in both. The open upvalues are sorted by stack index, so
			// none refers to the registers of the frame when the last one lies below them.
			// The value is read before the tests, so that the instruction need not stay in
			// registers across them.
			r := storage.Value{}
			if i.Op == bytecode.OpReturn {
				r = *execRegAt(regsBase, int(i.A))
			}
			n := len(ag.frames) - 1
			if done := &ag.frames[n]; done.plainReturn && n != stop && (len(ag.openUpvals) == 0 || ag.openUpvals[len(ag.openUpvals)-1].Index < done.base) {
				if done.isNew {
					if r.O == nil || r.O.Kind < storage.KindFirstObject {
						r = done.this
					}
					// Unused frames keep no construction state.
					done.isNew, done.newTarget = false, nil
				}
				ret := done.ret
				ag.frames = ag.frames[:n]
				fr := &ag.frames[n-1]
				fp = fr.fp
				codeBase = unsafe.SliceData(fp.Code)
				ip = execInstrAt(codeBase, fr.pc)
				if fp.HeapRegs {
					regsBase = &fr.gen.regs[0]
				} else {
					regsBase = &ag.stack[fr.base]
				}
				*execRegAt(regsBase, int(ret)) = r
				continue
			}
		case bytecode.OpGetIterator:
			v := *execRegAt(regsBase, int(i.B))
			r := ag.active.realm
			if o := v.O; i.C == bytecode.IterSync && o != nil && o.Kind == storage.KindArray && o.Shape() == r.Shapes.Array && o.Flags() == 0 {
				if c := &r.ArrayIter; c.Epoch == ag.ProtoEpoch {
					iter, next := c.IterRef, c.NextRef
					if iter != nil && iter.O == r.Intrinsics[storage.IntrinsicArrayPrototypeValues] &&
						next.O == r.Intrinsics[storage.IntrinsicArrayIteratorPrototypeNext] {
						if validateExec {
							r.CheckPlainArrayIteration(o)
						}
						storage.SetNumber(execRegAt(regsBase, int(i.A)), 0)
						*execRegAt(regsBase, int(i.A)+1) = v
						continue
					}
				}
			}
		case bytecode.OpIterNext:
			if idx := *execRegAt(regsBase, int(i.B)); idx.O == nil {
				*execRegAt(regsBase, int(i.A)) = storage.Undefined
				ip = execInstrAt(codeBase, int(i.C))
				continue
			} else if idx.O == storage.NumberObject {
				o := execRegAt(regsBase, int(i.B)+1).O
				j := uint32(idx.N)
				if j >= o.Length() {
					// Closing an exhausted iterator does nothing.
					*execRegAt(regsBase, int(i.B)) = storage.Undefined
					*execRegAt(regsBase, int(i.B)+1) = storage.Undefined
					*execRegAt(regsBase, int(i.A)) = storage.Undefined
					ip = execInstrAt(codeBase, int(i.C))
					continue
				}
				if o.Pinned&storage.PackedNums != 0 {
					if nums := o.Raw().Nums(); uint(j) < uint(len(nums)) {
						execRegAt(regsBase, int(i.B)).N = idx.N + 1
						storage.SetNumber(execRegAt(regsBase, int(i.A)), nums[j])
						continue
					}
				} else if uint(j) < uint(o.Raw().ElemCount()) {
					if e := o.Raw().Elem(int(j)); e.O != storage.HoleObject {
						execRegAt(regsBase, int(i.B)).N = idx.N + 1
						*execRegAt(regsBase, int(i.A)) = e
						continue
					}
				}
			}
		case bytecode.OpIterElision:
			if idx := *execRegAt(regsBase, int(i.A)); idx.O == nil {
				continue
			} else if idx.O == storage.NumberObject {
				o := execRegAt(regsBase, int(i.A)+1).O
				j := uint32(idx.N)
				if j >= o.Length() {
					*execRegAt(regsBase, int(i.A)) = storage.Undefined
					*execRegAt(regsBase, int(i.A)+1) = storage.Undefined
					continue
				}
				var has bool
				if o.Pinned&storage.PackedNums != 0 {
					has = uint(j) < uint(o.Raw().NumCount())
				} else {
					has = uint(j) < uint(o.Raw().ElemCount()) && o.Raw().Elem(int(j)).O != storage.HoleObject
				}
				if has {
					storage.SetNumber(execRegAt(regsBase, int(i.A)), idx.N+1)
					continue
				}
			}
		case bytecode.OpIterClose:
			if it := execRegAt(regsBase, int(i.A)).O; it == nil {
				continue
			} else if it == storage.NumberObject {
				if c := &ag.active.realm.ArrayIter; c.Epoch == ag.ProtoEpoch && c.NoReturn {
					if validateExec {
						ag.active.CheckNoIteratorReturn()
					}
					*execRegAt(regsBase, int(i.A)) = storage.Undefined
					*execRegAt(regsBase, int(i.A)+1) = storage.Undefined
					continue
				}
			}
		case bytecode.OpGetArgsIndex:
			// An argument, while the arguments object is not materialized, where the call left
			// it: in a parameter register, or among the surplus arguments below the registers.
			// Once it is, an element that the object stores, as in OpGetIndex. The destination
			// is read before the tests and the argument after them, as in OpGetIndex.
			if a, b, k := execRegAt(regsBase, int(i.A)), i.B, *execRegAt(regsBase, int(i.C)); k.O == storage.NumberObject {
				if o := execRegAt(regsBase, int(b)).O; o == nil {
					fr := &ag.frames[len(ag.frames)-1]
					if j := int(k.N); float64(j) == k.N && uint(j) < uint(fr.argc) {
						if n := fp.Nparams; j < n {
							*a = *execRegAt(regsBase, j)
						} else {
							*a = ag.stack[fr.extraBase+j-n]
						}
						continue
					}
				} else if j := int(k.N); float64(j) == k.N && uint(j) < uint(o.Raw().ElemCount()) {
					if e := o.Raw().Elem(j); e.O != storage.HoleObject {
						*a = e
						continue
					}
				}
			}
		case bytecode.OpGetArgsIndexInt:
			// The fast paths of OpGetArgsIndex's case for the index c.
			if a, j, o := execRegAt(regsBase, int(i.A)), int(i.C), execRegAt(regsBase, int(i.B)).O; o == nil {
				fr := &ag.frames[len(ag.frames)-1]
				if uint(j) < uint(fr.argc) {
					if n := fp.Nparams; j < n {
						*a = *execRegAt(regsBase, j)
					} else {
						*a = ag.stack[fr.extraBase+j-n]
					}
					continue
				}
			} else if uint(j) < uint(o.Raw().ElemCount()) {
				if e := o.Raw().Elem(j); e.O != storage.HoleObject {
					*a = e
					continue
				}
			}
		case bytecode.OpSetIndexInt, bytecode.OpSetIndexIntStrict:
			// The fast paths of OpSetIndex's case, in the same order, for the key b.
			if o, j, rhsReg := execRegAt(regsBase, int(i.A)).O, int(i.B), i.C; o != nil {
				if o.Pinned&storage.PackedNums != 0 {
					if count := o.Raw().NumCount(); uint(j) < uint(count) {
						if v := *execRegAt(regsBase, int(rhsReg)); v.O == storage.NumberObject {
							o.Raw().SetNum(j, v.N)
							continue
						}
						break
					} else if j == count && j < o.Raw().NumRoom() && o.Flags() == 0 && !ag.ProtoElemsDirty &&
						uint(j) <= storage.MaxArrayIndex && uint32(j) == o.Length() && o.Shape() == ag.active.realm.Shapes.Array {
						if v := *execRegAt(regsBase, int(rhsReg)); v.O == storage.NumberObject {
							if validateExec {
								ag.active.checkAppend(o)
							}
							o.Raw().ExtendNums(j + 1)
							o.Raw().SetNum(j, v.N)
							o.Raw().SetLength(uint32(j + 1))
							continue
						}
					}
					break
				}
				if uint(j) < uint(o.Raw().ElemCount()) {
					if o.Raw().Elem(j).O != storage.HoleObject && !o.Raw().ElemsShared() {
						o.Raw().SetElem(j, *execRegAt(regsBase, int(rhsReg)))
						continue
					}
					break
				}
				if t, ok := o.Ext.(*storage.TypedArray); ok && t.NumberStore && t.Type != element.Float16 {
					if x := *execRegAt(regsBase, int(rhsReg)); x.O == storage.NumberObject && !t.Tracking && uint(j) < uint(t.FixedLength) && numconv.InInt64Range(x.N) {
						if s := t.Type.Size(); t.Offset+t.FixedLength*s <= len(t.Data.Data) {
							b, f := t.Data.Data[t.Offset+j*s:], x.N
							// The most common types are tested first.
							if u := uint64(int64(f)); t.Type == element.Int32 || t.Type == element.Uint32 {
								execWriteLE32(b, uint32(u))
							} else if t.Type == element.Float64 {
								execWriteLE64(b, math.Float64bits(f))
							} else if t.Type == element.Int8 || t.Type == element.Uint8 {
								b[0] = byte(u)
							} else if t.Type == element.Float32 {
								execWriteLE32(b, math.Float32bits(float32(f)))
							} else if t.Type == element.Uint8Clamped {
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
								execWriteLE16(b, uint16(u))
							}
							continue
						}
					}
					break
				}
				if j == o.Raw().ElemCount() && j < o.Raw().ElemRoom() && o.Flags() == 0 && !ag.ProtoElemsDirty {
					switch {
					case o.Kind == storage.KindArray && uint32(j) == o.Length() && o.Shape() == ag.active.realm.Shapes.Array:
						if validateExec {
							ag.active.checkAppend(o)
						}
						o.Raw().ExtendElems(j + 1)
						o.Raw().SetElem(j, *execRegAt(regsBase, int(rhsReg)))
						o.Raw().SetLength(uint32(j + 1))
						continue
					case o.Kind == storage.KindObject && o.Class == storage.ClassObject:
						if o.Shape().Proto == ag.active.realm.Intrinsics[storage.IntrinsicObjectPrototype] {
							if validateExec {
								ag.active.checkObjectAppend(o)
							}
							o.Raw().ExtendElems(j + 1)
							o.Raw().SetElem(j, *execRegAt(regsBase, int(rhsReg)))
							continue
						}
					}
				}
			}
		case bytecode.OpLoopIf:
			// The ToBoolean of OpJumpIf. A pending interruption is handled by exec.
			v := *execRegAt(regsBase, int(i.B))
			t, known := false, true
			if o := v.O; o == storage.NumberObject {
				t = v.N != 0 && v.N == v.N
			} else if o == nil {
				t = false
			} else if k := o.Kind; k == storage.KindTrue {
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
				if !ag.InterruptFlag.Load() {
					ip = execInstrAt(codeBase, int(i.A))
					continue
				}
			}
		case bytecode.OpLoopLt:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				if !(x.N < y.N) {
					continue
				}
				if !ag.InterruptFlag.Load() {
					ip = execInstrAt(codeBase, int(i.A))
					continue
				}
			}
		case bytecode.OpLoopLe:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				if !(x.N <= y.N) {
					continue
				}
				if !ag.InterruptFlag.Load() {
					ip = execInstrAt(codeBase, int(i.A))
					continue
				}
			}
		case bytecode.OpLoopGt:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				if !(x.N > y.N) {
					continue
				}
				if !ag.InterruptFlag.Load() {
					ip = execInstrAt(codeBase, int(i.A))
					continue
				}
			}
		case bytecode.OpLoopGe:
			if x, y := *execRegAt(regsBase, int(i.B)), *execRegAt(regsBase, int(i.C)); x.O == storage.NumberObject && y.O == storage.NumberObject {
				if !(x.N >= y.N) {
					continue
				}
				if !ag.InterruptFlag.Load() {
					ip = execInstrAt(codeBase, int(i.A))
					continue
				}
			}
		case bytecode.OpLoopLtK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				if !(x.N < fp.Consts[i.C].N) {
					continue
				}
				if !ag.InterruptFlag.Load() {
					ip = execInstrAt(codeBase, int(i.A))
					continue
				}
			}
		case bytecode.OpLoopLeK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				if !(x.N <= fp.Consts[i.C].N) {
					continue
				}
				if !ag.InterruptFlag.Load() {
					ip = execInstrAt(codeBase, int(i.A))
					continue
				}
			}
		case bytecode.OpLoopGtK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				if !(x.N > fp.Consts[i.C].N) {
					continue
				}
				if !ag.InterruptFlag.Load() {
					ip = execInstrAt(codeBase, int(i.A))
					continue
				}
			}
		case bytecode.OpLoopGeK:
			if x := *execRegAt(regsBase, int(i.B)); x.O == storage.NumberObject {
				if !(x.N >= fp.Consts[i.C].N) {
					continue
				}
				if !ag.InterruptFlag.Load() {
					ip = execInstrAt(codeBase, int(i.A))
					continue
				}
			}
		case bytecode.OpLoopSEqP:
			if execRegAt(regsBase, int(i.B)).O != primObjects[i.C] {
				continue
			}
			if !ag.InterruptFlag.Load() {
				ip = execInstrAt(codeBase, int(i.A))
				continue
			}
		case bytecode.OpLoopSNeP:
			if execRegAt(regsBase, int(i.B)).O == primObjects[i.C] {
				continue
			}
			if !ag.InterruptFlag.Load() {
				ip = execInstrAt(codeBase, int(i.A))
				continue
			}
		case bytecode.OpLoopNullish:
			// The kind of an object is read only when it can be an IsHTMLDDA object.
			if x := *execRegAt(regsBase, int(i.B)); !x.IsNullish() && (i.C == 0 || !ag.madeHTMLDDA || !x.IsHTMLDDA()) {
				continue
			}
			if !ag.InterruptFlag.Load() {
				ip = execInstrAt(codeBase, int(i.A))
				continue
			}
		case bytecode.OpLoopNotNullish:
			if x := *execRegAt(regsBase, int(i.B)); x.IsNullish() || i.C != 0 && ag.madeHTMLDDA && x.IsHTMLDDA() {
				continue
			}
			if !ag.InterruptFlag.Load() {
				ip = execInstrAt(codeBase, int(i.A))
				continue
			}
		}
		// The fast loop may have pushed or popped stack frames since the last slow dispatch.
		ag.sp = ag.frames[len(ag.frames)-1].top()
		return fp, ip, regsBase
	}
}

// exec is the interpreter loop. See run.
func (ag *agent) exec(stop int) (result storage.Value, status execStatus) {
	defer func() {
		if r := recover(); r != nil {
			if r != any(errThrow) {
				panic(r)
			}
			ag.sp = ag.frames[len(ag.frames)-1].top()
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
		codeBase := unsafe.SliceData(fp.Code)
		var regsBase *storage.Value
		var ip *bytecode.Instr
		fp, ip, regsBase = ag.execFast(stop, fp, execInstrAt(codeBase, pc), codeBase, &regs[0])
		codeBase = unsafe.SliceData(fp.Code)
		pc = execInstrOffset(codeBase, ip)
		regs = unsafe.Slice(regsBase, fp.Nregs+1)
		i := execInstrAt(ip, -1)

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
		case bytecode.OpGetUpvalChecked:
			v := *ag.frames[len(ag.frames)-1].cl.Fn.Upvals[i.B].P
			if v.O == tdzObject {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.active.throwTDZ(fp.Keys[i.C])
			}
			regs[i.A] = v
		case bytecode.OpIncUpval, bytecode.OpDecUpval:
			fr := &ag.frames[len(ag.frames)-1]
			u := fr.cl.Fn.Upvals[i.A]
			x := *u.P
			fr.pc = pc
			if x.O == tdzObject {
				ag.active.throwTDZ(fp.Keys[i.B])
			}
			d := int64(1)
			if i.Op == bytecode.OpDecUpval {
				d = -1
			}
			v := ag.active.step(x, d)
			regs = ag.reload(regs, ag.frameBase(), fp)
			// Coercion can move the stack and repoint the upvalue.
			*u.P = v
		case bytecode.OpCheckTDZ:
			if regs[i.A].O == tdzObject {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.active.throwTDZ(fp.Keys[i.B])
			}
		case bytecode.OpThrowConstAssign:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.ThrowTypeError("assignment to constant variable '" + wtf8.ToValidUTF8(fp.Keys[i.A].Text()) + "'")
		case bytecode.OpThrowError:
			ag.frames[len(ag.frames)-1].pc = pc
			// Error text is an interned constant.
			ag.active.throwError(thrownErrorKinds[i.A], wtf8.ToValidUTF8(fp.Consts[i.B].O.Text()))

		case bytecode.OpGetGlobal, bytecode.OpGetGlobalStrict, bytecode.OpGetGlobalOrUndef, bytecode.OpGetGlobalOrUndefStrict:
			goto readProperty
		case bytecode.OpSetGlobal, bytecode.OpSetGlobalStrict, bytecode.OpPutGlobal, bytecode.OpPutGlobalStrict:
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
			ag.active.declareGlobalVar(fp.Keys[i.A], int(i.B), fn)
		case bytecode.OpDeclareGlobalLex:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.declareGlobalLex(fp.Keys[i.A], i.B != 0)
		case bytecode.OpInitGlobalLex:
			ag.active.initGlobalLex(fp.Keys[i.B], regs[i.A])
		case bytecode.OpCheckGlobalDecl:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.checkGlobalDecl(fp.Keys[i.A], int(i.B))
		case bytecode.OpDeclareAnnexB:
			ag.frames[len(ag.frames)-1].pc = pc
			regs[i.A] = storage.Bool(ag.active.declareGlobalAnnexB(fp.Keys[i.B], int(i.C)))

		case bytecode.OpCloseUpvals:
			ag.closeFrameUpvals(&ag.frames[len(ag.frames)-1], int(i.A))
		case bytecode.OpClosure:
			p := fp.Protos[i.B]
			o, copies := storage.NewClosure(p)
			fn := o.Fn
			o.Kind = storage.KindFunction
			o.Class = storage.ClassFunction
			o.Raw().SetFlags(storage.ObjExotic)
			o.Raw().SetShape(ag.active.realm.Shapes.Function)
			if p.IsGenerator || p.IsAsync {
				o.Raw().SetShape(ag.active.FunctionShapeFor(p.ClosurePrototype()))
			}
			cur := &ag.frames[len(ag.frames)-1]
			for j, d := range p.Upvals {
				switch {
				case !d.Local:
					fn.Upvals[j] = cur.cl.Fn.Upvals[d.Index]
				case d.ByValue:
					u := &copies[0]
					copies = copies[1:]
					u.Val = regs[d.Index]
					u.P = &u.Val
					fn.Upvals[j] = u
				default:
					fn.Upvals[j] = ag.captureRegister(cur, int(d.Index))
				}
			}
			regs[i.A] = storage.Value{O: o}

		case bytecode.OpLoadThis:
			regs[i.A] = ag.frames[len(ag.frames)-1].this
		case bytecode.OpLoadThisSloppy:
			t := ag.frames[len(ag.frames)-1].this
			if t.O == nil || t.O.Kind < storage.KindFirstObject {
				if t.IsNullish() {
					t = storage.Value{O: ag.active.realm.GlobalThis}
				} else {
					t = storage.Value{O: ag.active.ToObject(t)}
				}
			}
			regs[i.A] = t
		case bytecode.OpLoadCallee:
			regs[i.A] = storage.Value{O: ag.frames[len(ag.frames)-1].cl}
		case bytecode.OpLoadNewTarget:
			if nt := ag.frames[len(ag.frames)-1].newTarget; nt != nil {
				regs[i.A] = storage.Value{O: nt}
			} else {
				regs[i.A] = storage.Undefined
			}
		case bytecode.OpLoadHome:
			if h := ag.frames[len(ag.frames)-1].cl.Fn.Home; h != nil {
				regs[i.A] = storage.Value{O: h}
			} else {
				regs[i.A] = storage.Undefined
			}
		case bytecode.OpArguments:
			cur := &ag.frames[len(ag.frames)-1]
			regs[i.A] = storage.Value{O: ag.active.newArguments(cur, i.B != 0)}
		case bytecode.OpRestArgs:
			cur := &ag.frames[len(ag.frames)-1]
			var rest *storage.Object
			if int(i.B) < cur.argc {
				rest = ag.active.restArray(cur, int(i.B))
			} else {
				rest = ag.active.NewArray(nil)
			}
			regs[i.A] = storage.Value{O: rest}
		case bytecode.OpGetArgsLength, bytecode.OpGetArgsIndex, bytecode.OpGetArgsIndexInt:
			receiver = regs[i.B]
			if receiver.IsUndefined() {
				// A prototype getter must see the arguments object shared by later reads.
				ag.frames[len(ag.frames)-1].pc = pc
				receiver = ag.active.forwardedArguments(i.B)
			}
			switch i.Op {
			case bytecode.OpGetArgsLength:
				name, site = ag.Key(storage.KeyLength), &fp.Caches[i.C]
			case bytecode.OpGetArgsIndex:
				key = regs[i.C]
			}
			goto readProperty

		case bytecode.OpGetMethod:
			// The this value is in place before a getter runs.
			regs[i.A+1] = regs[i.B]
			fallthrough
		case bytecode.OpGetProp, bytecode.OpGetPropChain:
			// Data properties in the cache take the fast path above. After an OpGetPropChain
			// that ends up here, the next instruction runs on its own.
			v := regs[i.B]
			c := &fp.Caches[i.C]
			o := v.O
			if o == storage.NumberObject {
				// getNamed starts at Number.prototype for a number. Its own slot
				// stays valid for its shape, and the method receives v as this.
				o = ag.active.realm.Intrinsics[storage.IntrinsicNumberPrototype]
				if c.Kind == storage.CacheOwn && c.Shape == o.Shape() {
					if validateExec {
						ag.active.checkEntryRead(fp, pc-1, v, o, fp.Keys[i.C], &c.CacheEntry)
					}
					regs[i.A] = o.Raw().Slot(int(c.Slot))
					continue
				}
			}
			if o != nil {
				if e := c.Entry(o.Shape()); e != nil {
					if e.Kind == storage.CacheGetter && e.Epoch == ag.ProtoEpoch {
						if validateExec {
							ag.active.checkGetterHit(fp, pc-1, v, fp.Keys[i.C], e.Holder)
						}
						f, callThis, argc, ret = e.Holder, v, 0, i.A
						goto callAbove
					}
					if e.Kind == storage.CacheOwnGetter {
						if validateExec {
							ag.active.checkOwnGetterHit(fp, pc-1, v, fp.Keys[i.C], o, e.Slot)
						}
						g := o.AccessorAt(e.Slot).Getter
						if g == nil {
							regs[i.A] = storage.Undefined
							continue
						}
						f, callThis, argc, ret = g, v, 0, i.A
						goto callAbove
					}
				}
			}
			receiver, name, site = v, fp.Keys[i.C], c
			goto readProperty
		case bytecode.OpSetProp, bytecode.OpSetPropStrict:
			v := regs[i.A]
			c := &fp.Caches[i.B]
			if o := v.O; o != nil {
				if e := c.Entry(o.Shape()); e != nil {
					switch e.Kind {
					case storage.CacheAdd:
						if o.HasProperties() && e.Epoch == ag.ProtoEpoch && o.Flags()&storage.ObjIsProto == 0 {
							if validateExec {
								ag.active.checkAddHit(fp, pc-1, o, fp.Keys[i.B], e.Next)
							}
							o.Raw().SetShape(e.Next)
							o.AppendSlot(regs[i.C])
							continue
						}
					case storage.CacheSetter:
						if e.Epoch == ag.ProtoEpoch {
							if validateExec {
								ag.active.checkSetterHit(fp, pc-1, v, fp.Keys[i.B], e.Holder)
							}
							setter, receiver, rhs = e.Holder, v, regs[i.C]
							goto writeProperty
						}
					}
				}
				// A store to the length of a plain array of a number that is a length no
				// greater than the current one runs no code, but a long truncation polls.
				// The kind turns most other receivers away with one load.
				if o.Kind == storage.KindArray && o.Shape() == ag.active.realm.Shapes.Array && fp.Keys[i.B] == ag.Key(storage.KeyLength) {
					// NaN fails the comparison.
					if k := regs[i.C]; k.O == storage.NumberObject && k.N >= 0 && k.N <= float64(o.Length()) && float64(uint32(k.N)) == k.N {
						ag.frames[len(ag.frames)-1].pc = pc
						if ag.active.truncateArray(o, uint32(k.N)) {
							continue
						}
					}
				}
			}
			receiver, name, rhs, site = v, fp.Keys[i.B], regs[i.C], c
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
			receiver, name, site = v, ag.Key(storage.KeyLength), &fp.Caches[i.C]
			goto readProperty
		case bytecode.OpGetIndex:
			receiver, key = regs[i.B], regs[i.C]
			goto readProperty
		case bytecode.OpGetIndexInt:
			receiver = regs[i.B]
			goto readProperty
		case bytecode.OpSetIndex, bytecode.OpSetIndexStrict, bytecode.OpSetIndexInt, bytecode.OpSetIndexIntStrict:
			// OpSetIndexInt and OpSetIndexIntStrict follow OpSetIndex and OpSetIndexStrict.
			v, k := regs[i.A], storage.Value{}
			if i.Op < bytecode.OpSetIndexInt {
				k = regs[i.B]
			} else {
				k = storage.Number(float64(i.B))
			}
			if o := v.O; o != nil && k.O == storage.NumberObject {
				if j := int(k.N); j == o.ElemCount() && o.Kind == storage.KindArray && uint32(j) == o.Length() && o.Flags() == 0 && float64(j) == k.N && o.Shape() == ag.active.realm.Shapes.Array && ag.active.ArrayProtoPlain() {
					// Appending to a plain array, as in the first switch.
					if validateExec {
						ag.active.checkAppend(o)
					}
					ag.frames[len(ag.frames)-1].pc = pc
					o.AppendElem(regs[i.C])
					o.Raw().SetLength(o.Length() + 1)
					continue
				}
			}
			receiver, key, rhs = v, k, regs[i.C]
			goto writeProperty
		case bytecode.OpSuperBase:
			ag.frames[len(ag.frames)-1].pc = pc
			regs[i.A] = ag.active.superBase(regs[i.B])
		case bytecode.OpGetSuper:
			ag.frames[len(ag.frames)-1].pc = pc + 1
			ext := fp.Code[pc]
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
		case bytecode.OpSetSuper, bytecode.OpSetSuperStrict:
			ag.frames[len(ag.frames)-1].pc = pc + 1
			superBase := regs[fp.Code[pc].A]
			pc++
			ag.active.setSuper(superBase, regs[i.B], regs[i.C], regs[i.A], i.Op == bytecode.OpSetSuperStrict)
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpDeleteProp, bytecode.OpDeletePropStrict:
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.deleteValue(regs[i.B], regs[i.C], i.Op == bytecode.OpDeletePropStrict)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpIn:
			ag.frames[len(ag.frames)-1].pc = pc
			o := regs[i.B]
			if !o.IsObject() {
				ag.active.ThrowTypeError("cannot use 'in' operator to search for a key in a non-object")
			}
			var r bool
			if k := ag.active.QueryKey(regs[i.C]); k.Missing() {
				r = ag.active.queryMissing(o.O, k)
			} else {
				r = ag.active.HasProperty(o.O, storage.PropKey(k))
			}
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(r)
		case bytecode.OpInstanceof:
			site := &fp.Caches[fp.Code[pc].A]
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
			_, ok := ag.active.privateStorage(o.O).Shape().Lookup(regs[i.C].O)
			regs[i.A] = storage.Bool(ok)
		case bytecode.OpGetPrivate:
			v := regs[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			val, getter := ag.active.getPrivate(v, regs[i.C].O)
			if getter != nil {
				f, callThis, argc, ret = getter, v, 0, i.A
				goto callAbove
			}
			regs[i.A] = val
		case bytecode.OpSetPrivate:
			v := regs[i.A]
			ag.frames[len(ag.frames)-1].pc = pc
			if setter := ag.active.setPrivate(v, regs[i.B].O, regs[i.C]); setter != nil {
				val := regs[i.C]
				argBase = ag.frames[len(ag.frames)-1].top()
				ag.ensureStack(argBase + 1)
				ag.stack[argBase] = val
				regs = ag.reload(regs, ag.frameBase(), fp)
				f, callThis, argc, ret, isNew, newTarget = setter, v, 1, int32(fp.Nregs), false, nil
				goto call
			}
		case bytecode.OpToPropertyKey:
			v := regs[i.B]
			// The read and the write of a compound assignment convert an index alike.
			if v.O != nil && (v.O.Kind == storage.KindString || v.O.Kind == storage.KindSymbol) || v.O == storage.NumberObject && i.C >= 0 && float64(uint32(v.N)) == v.N {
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
				if !fp.HeapRegs {
					pc = ag.execQuiet(ag.active, fp, pc, regs)
				}
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			if x.IsBigInt() && y.IsBigInt() {
				regs[i.A] = ag.active.addSubBigInts(x, y, false, i.Accumulate)
				if i.Accumulate && !fp.HeapRegs {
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
			if x.O != nil && y.O != nil && x.O.Kind == storage.KindString && y.O.Kind == storage.KindString {
				if x.O.Flags()&storage.ObjExclusive != 0 {
					// A string that grows in place stays in the register.
					if ag.active.appendInPlace(x, y) {
						continue
					}
				}
				regs[i.A] = ag.active.Append(x, y)
				continue
			}
			v := ag.active.addValues(x, y)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpAppendK:
			x, y := regs[i.A], fp.Consts[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			if x.O != nil && x.O.Kind == storage.KindString {
				if x.O.Flags()&storage.ObjExclusive != 0 {
					// A string that grows in place stays in the register.
					if ag.active.appendInPlace(x, y) {
						continue
					}
				}
				regs[i.A] = ag.active.Append(x, y)
				continue
			}
			v := ag.active.addValues(x, y)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpPrepend:
			x, y := regs[i.A], regs[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			if x.IsString() && y.IsString() {
				if x.O.Flags()&storage.ObjExclusive != 0 && ag.active.prependInPlace(x, y) {
					continue
				}
				regs[i.A] = ag.active.Prepend(x, y)
				continue
			}
			v := ag.active.addValues(y, x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpPrependK:
			x, y := regs[i.A], fp.Consts[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			if x.IsString() {
				if i.C != 0 {
					regs[i.A] = ag.active.Concat(y, x)
					continue
				}
				if x.O.Flags()&storage.ObjExclusive != 0 && ag.active.prependInPlace(x, y) {
					continue
				}
				regs[i.A] = ag.active.Prepend(x, y)
				continue
			}
			v := ag.active.addValues(y, x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpConcatK:
			x, suffix := regs[i.B], fp.Consts[i.C]
			ag.frames[len(ag.frames)-1].pc = pc
			switch {
			case x.IsString():
				regs[i.A] = ag.active.Concat(x, suffix)
			case x.IsNumber() && suffix.StringByteLength() == 0:
				regs[i.A] = ag.active.NumberToString(x.N)
			default:
				v := ag.active.addValues(x, suffix)
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = v
				continue
			}
			if !fp.HeapRegs {
				pc = ag.execQuiet(ag.active, fp, pc, regs)
			}
		case bytecode.OpMod:
			if x, y := regs[i.B], regs[i.C]; x.O == storage.NumberObject && y.O == storage.NumberObject {
				regs[i.A] = storage.Number(math.Mod(x.N, y.N))
				continue
			}
			goto arith
		case bytecode.OpSub:
			x, y := regs[i.B], regs[i.C]
			if x.IsBigInt() && y.IsBigInt() {
				ag.frames[len(ag.frames)-1].pc = pc
				regs[i.A] = ag.active.subBigInts(x, y)
				continue
			}
			goto arith
		case bytecode.OpMul, bytecode.OpMulAdd:
			x, y := regs[i.B], regs[i.C]
			if x.IsBigInt() && y.IsBigInt() {
				if i.Op == bytecode.OpMulAdd && ag.active.tryMulAddBigInts(regs, fp.Code, pc-1) {
					accumulate := fp.Code[pc].Accumulate
					pc++
					if accumulate && !fp.HeapRegs {
						pc = ag.execQuiet(ag.active, fp, pc, regs)
					}
					continue
				}
				ag.frames[len(ag.frames)-1].pc = pc
				regs[i.A] = ag.active.mulBigInts(x, y)
				continue
			}
			goto arith
		case bytecode.OpDiv, bytecode.OpBitOr, bytecode.OpBitAnd, bytecode.OpBitXor, bytecode.OpShl, bytecode.OpShr, bytecode.OpUShr:
			goto arith
		case bytecode.OpExp:
			x, y := regs[i.B], regs[i.C]
			if x.O == storage.NumberObject && y.O == storage.NumberObject {
				regs[i.A] = storage.Number(numconv.NumberPow(x.N, y.N))
				continue
			}
			goto arith
		case bytecode.OpAddK:
			x := regs[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.addValues(x, fp.Consts[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpModK:
			if x := regs[i.B]; x.O == storage.NumberObject {
				regs[i.A] = storage.Number(math.Mod(x.N, fp.Consts[i.C].N))
				continue
			}
			goto arithK
		case bytecode.OpSubK, bytecode.OpMulK, bytecode.OpDivK, bytecode.OpBitOrK, bytecode.OpBitAndK, bytecode.OpShlK, bytecode.OpShrK, bytecode.OpUShrK:
			goto arithK
		case bytecode.OpNeg:
			x := regs[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.negate(x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpPlus:
			x := regs[i.B]
			if x.O == storage.NumberObject {
				regs[i.A] = x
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
			if x.O == storage.NumberObject && numconv.InInt64Range(x.N) {
				regs[i.A] = storage.Number(float64(^int32(int64(x.N))))
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.bitNot(x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpToNumeric:
			x := regs[i.B]
			if x.O == storage.NumberObject {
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
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.ToNumeric(x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
			d := int64(1)
			if i.Op == bytecode.OpPostDec {
				d = -1
			}
			// Stepping a number or a BigInt runs no JavaScript.
			regs[i.B] = ag.active.step(v, d)
		case bytecode.OpToString:
			x := regs[i.B]
			if x.O != nil && x.O.Kind == storage.KindString {
				regs[i.A] = x
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.ToStringValue(x)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpConcat:
			ag.frames[len(ag.frames)-1].pc = pc
			regs[i.A] = ag.active.ConcatStrings(slices.Clip(regs)[i.B : i.B+i.C])
		case bytecode.OpTypeof:
			regs[i.A] = ag.TypeofValue(regs[i.B])
		case bytecode.OpInc, bytecode.OpDec, bytecode.OpIncGetIndex:
			// After an OpIncGetIndex, the next instruction runs on its own.
			x := regs[i.B]
			ag.frames[len(ag.frames)-1].pc = pc
			d := int64(1)
			if i.Op == bytecode.OpDec {
				d = -1
			}
			v := ag.active.step(x, d)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v

		case bytecode.OpLt:
			x, y := regs[i.B], regs[i.C]
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.compare(x, y, true) == storage.CmpLess
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(r)
		case bytecode.OpLe:
			x, y := regs[i.B], regs[i.C]
			ag.frames[len(ag.frames)-1].pc = pc
			c := ag.active.compare(y, x, false)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(c == storage.CmpGreater || c == storage.CmpEqual)
		case bytecode.OpGt:
			x, y := regs[i.B], regs[i.C]
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.compare(y, x, false) == storage.CmpLess
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(r)
		case bytecode.OpGe:
			x, y := regs[i.B], regs[i.C]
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
			if int(i.A) < pc && ag.InterruptFlag.Load() {
				// A loop whose condition is not tested at its end jumps backwards with this
				// instruction.
				ag.frames[len(ag.frames)-1].pc = pc
				ag.Poll()
			}
			pc = int(i.A)
		case bytecode.OpJumpIf, bytecode.OpJumpIfNot:
			if storage.ToBoolean(regs[i.B]) == (i.Op == bytecode.OpJumpIf) {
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
			if x.O != storage.NumberObject {
				ag.frames[len(ag.frames)-1].pc = pc
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, ag.frameBase(), fp)
				if x.O != storage.NumberObject {
					if ag.active.compareBigIntMixed(x, fp.Consts[i.C]) != storage.CmpLess {
						pc = int(i.A)
					}
					continue
				}
			}
			if !(x.N < fp.Consts[i.C].N) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotLeK:
			x := regs[i.B]
			if x.O != storage.NumberObject {
				ag.frames[len(ag.frames)-1].pc = pc
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, ag.frameBase(), fp)
				if x.O != storage.NumberObject {
					if c := ag.active.compareBigIntMixed(x, fp.Consts[i.C]); c != storage.CmpLess && c != storage.CmpEqual {
						pc = int(i.A)
					}
					continue
				}
			}
			if !(x.N <= fp.Consts[i.C].N) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotGtK:
			x := regs[i.B]
			if x.O != storage.NumberObject {
				ag.frames[len(ag.frames)-1].pc = pc
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, ag.frameBase(), fp)
				if x.O != storage.NumberObject {
					if ag.active.compareBigIntMixed(x, fp.Consts[i.C]) != storage.CmpGreater {
						pc = int(i.A)
					}
					continue
				}
			}
			if !(x.N > fp.Consts[i.C].N) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotGeK:
			x := regs[i.B]
			if x.O != storage.NumberObject {
				ag.frames[len(ag.frames)-1].pc = pc
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, ag.frameBase(), fp)
				if x.O != storage.NumberObject {
					if c := ag.active.compareBigIntMixed(x, fp.Consts[i.C]); c != storage.CmpGreater && c != storage.CmpEqual {
						pc = int(i.A)
					}
					continue
				}
			}
			if !(x.N >= fp.Consts[i.C].N) {
				pc = int(i.A)
			}
		case bytecode.OpLoopIf:
			if storage.ToBoolean(regs[i.B]) {
				if ag.InterruptFlag.Load() {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopLt, bytecode.OpLoopLe, bytecode.OpLoopGt, bytecode.OpLoopGe:
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.loopHolds(i.Op, regs[i.B], regs[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
			if r {
				if ag.InterruptFlag.Load() {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopLtK, bytecode.OpLoopLeK, bytecode.OpLoopGtK, bytecode.OpLoopGeK:
			ag.frames[len(ag.frames)-1].pc = pc
			r := ag.active.loopHoldsK(i.Op, regs[i.B], fp.Consts[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
			if r {
				if ag.InterruptFlag.Load() {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopSEqP, bytecode.OpLoopSNeP, bytecode.OpLoopNullish, bytecode.OpLoopNotNullish:
			if ag.loopHoldsP(i.Op, regs[i.B], i.C) {
				if ag.InterruptFlag.Load() {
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
			f, callThis, firstArgReg, argc, ret, isNew, newTarget = regs[b].O, regs[b+1], b+2, int(i.C), i.A, false, nil
			// These kernels only need the caller's PC and can read the arguments in place.
			if f != nil && argc <= 1 && !ag.InterruptFlag.Load() {
				switch {
				case argc == 1 && f == ag.active.realm.Intrinsics[storage.IntrinsicArrayPrototypePush]:
					ag.frames[len(ag.frames)-1].pc = pc
					if v, ok := ArrayPushKernel(ag.active.Quiet(), callThis, regs[firstArgReg]); ok {
						regs[ret] = v
						continue
					}
					methodDeclined = true
				case argc == 0 && f == ag.active.realm.Intrinsics[storage.IntrinsicArrayPrototypePop]:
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
			if regs[b].O == ag.active.realm.Intrinsics[storage.IntrinsicFunctionPrototypeCall] {
				f, callThis, firstArgReg, argc, ret, isNew, newTarget = regs[b+1].O, regs[b+2], b+3, int(i.C)-1, i.A, false, nil
				if argc < 0 {
					callThis, argc = storage.Undefined, 0
				}
			} else {
				f, callThis, firstArgReg, argc, ret, isNew, newTarget = regs[b].O, regs[b+1], b+2, int(i.C), i.A, false, nil
			}
			goto callRegs
		case bytecode.OpApplyFwd, bytecode.OpTailApplyFwd:
			argsReg := fp.Code[pc].A
			pc++
			b := int(i.B)
			if !regs[argsReg].IsUndefined() || regs[b].O != ag.active.realm.Intrinsics[storage.IntrinsicFunctionPrototypeApply] {
				// Once exposed, the arguments object's length and indexed properties can change.
				regs[b+2] = regs[i.C]
				regs[b+3] = ag.active.forwardedArguments(argsReg)
				f, callThis, firstArgReg, argc, ret, isNew, newTarget = regs[b].O, regs[b+1], b+2, 2, i.A, false, nil
				if i.Op == bytecode.OpTailApplyFwd {
					argBase = ag.frameBase() + firstArgReg
					goto tailCall
				}
				goto callRegs
			}
			if i.Op == bytecode.OpApplyFwd {
				// f.apply(this, arguments) for an ordinary function f written in JavaScript: the
				// arguments of the running function go above its registers, and it resumes after
				// the OpExtra that follows the instruction. This is not a fast path above, as the
				// registers its tests take there made the loop store the values it carries
				// before every instruction where registers are few, as on amd64.
				if f := regs[b+1].O; !fp.HeapRegs && f != nil && f.Fn != nil && !ag.InterruptFlag.Load() {
					if c := f.Fn.Code; c != nil && c.InlineFrames && c.Realm == fp.Realm {
						n := len(ag.frames)
						cur := &ag.frames[n-1]
						argc := cur.argc
						argBase := cur.base + fp.Nregs + 1
						end := argBase + max(argc, c.Nregs+1)
						// The frames have room for at most maxFrames.
						if (argc <= fp.Nparams || cur.extraBase >= 0) && (argc <= c.Nparams || !c.NeedsExtra) && end+stackHeadroom <= len(ag.stack) && n < cap(ag.frames) {
							k := min(argc, fp.Nparams)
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
							if from, to := c.FirstCleared(argc), c.Nclear; from < to {
								clearFrameRegs(ag.stack[argBase:], from, to)
							}
							ag.frames = ag.frames[:n+1]
							ag.framesHigh = max(ag.framesHigh, n+1)
							fr := &ag.frames[n]
							fr.fp, fr.cl, fr.this = c, f, this
							// The callee belongs to the current realm, which is that of the running frame.
							fr.pc, fr.base, fr.ret, fr.plainReturn, fr.argc, fr.extraBase = 0, argBase, i.A, true, argc, -1
							ag.sp = argBase + c.Nregs + 1
							fp, pc = c, 0
							regs = ag.stack[argBase:ag.sp]
							if r := c.ThisReg; r >= 0 && (!c.ThisSloppy || this.O != nil && this.O.Kind >= storage.KindFirstObject) {
								regs[r] = this
								pc = 1
							}
							continue
						}
					}
				}
			}
			f, callThis = regs[b+1].O, regs[i.C]
			goto forward
		case bytecode.OpCallFwd, bytecode.OpTailCallFwd:
			b := int(i.B)
			f, callThis = regs[b].O, regs[b+1]
			goto forward
		case bytecode.OpCallEvalSpread:
			// A direct eval, or the spread call of the case below for any other function.
			pc++
			ag.frames[len(ag.frames)-1].pc = pc
			if v, ok := ag.active.callEval(slices.Clip(regs), i, int(fp.Code[pc-1].A), -1); ok {
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = v
				continue
			}
			fallthrough
		case bytecode.OpCallSpread, bytecode.OpNewSpread, bytecode.OpSuperSpread:
			b := int(i.B)
			f, callThis, ret, isNew, newTarget = regs[b].O, regs[b+1], i.A, false, nil
			argBase = ag.frames[len(ag.frames)-1].top()
			argc = ag.placeSpreadArgs(regs[b+2].O, argBase, pc)
			regs = ag.reload(regs, ag.frameBase(), fp)
			switch i.Op {
			case bytecode.OpNewSpread:
				goto construct
			case bytecode.OpSuperSpread:
				newTarget = regs[b+1].O
				goto superCall
			}
			goto call
		case bytecode.OpCallEval, bytecode.OpTailCallEval:
			b := int(i.B)
			pc++
			ag.frames[len(ag.frames)-1].pc = pc
			if v, ok := ag.active.callEval(slices.Clip(regs), i, int(fp.Code[pc-1].A), int(i.C)); ok {
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = v
				continue
			}
			f, callThis, firstArgReg, argc, ret, isNew, newTarget = regs[b].O, regs[b+1], b+2, int(i.C), i.A, false, nil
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
			f, callThis, argBase, argc, ret, isNew, newTarget = regs[b].O, regs[b+1], ag.frameBase()+b+2, int(i.C), i.A, false, nil
			goto tailCall
		case bytecode.OpTailCallEvalSpread:
			// A direct eval, or the spread call of the case below for any other function.
			pc++
			ag.frames[len(ag.frames)-1].pc = pc
			if v, ok := ag.active.callEval(slices.Clip(regs), i, int(fp.Code[pc-1].A), -1); ok {
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.A] = v
				continue
			}
			fallthrough
		case bytecode.OpTailCallSpread:
			b := int(i.B)
			f, callThis, ret, isNew, newTarget = regs[b].O, regs[b+1], i.A, false, nil
			argBase = ag.sp
			argc = ag.placeSpreadArgs(regs[b+2].O, argBase, pc)
			goto tailCall
		case bytecode.OpNew:
			b := int(i.B)
			site := fp.Code[pc].A
			pc++
			f, argc, ret = regs[b].O, int(i.C), i.A
			argBase = ag.placeCallArgs(b+2, argc)
			if f != nil && f.Fn != nil && f.Fn.Code != nil && f.Fn.Constructor && !f.Fn.Derived {
				// The common case: a plain constructor function, whose prototype property is cached.
				c := &fp.Caches[site]
				var proto storage.Value
				if f.Shape() == c.Shape && c.Kind == storage.CacheOwn {
					if validateExec {
						ag.active.checkEntryRead(fp, pc-2, storage.Value{O: f}, f, ag.Key(storage.KeyPrototype), &c.CacheEntry)
					}
					proto = f.Raw().Slot(int(c.Slot))
				} else {
					ag.frames[len(ag.frames)-1].pc = pc
					proto, _ = ag.active.getNamed(storage.Value{O: f}, ag.Key(storage.KeyPrototype), c)
					regs = ag.reload(regs, ag.frameBase(), fp)
				}
				if proto.O == nil || proto.O.Kind < storage.KindFirstObject {
					proto = storage.Value{O: f.Fn.Code.Realm.Intrinsics[storage.IntrinsicObjectPrototype]}
				}
				var shape *storage.Shape
				if proto.O == c.Holder && c.Next != nil && c.Next.Realm == f.Fn.Code.Realm {
					if validateExec {
						ag.active.checkInstanceShape(fp, pc-2, proto.O, f.Fn.Code.Realm, c.Next)
					}
					shape = c.Next
				} else {
					shape = ag.active.ShapeForRealm(proto.O, f.Fn.Code.Realm)
					if c.Kind == storage.CacheOwn {
						c.Holder, c.Next = proto.O, shape
					}
				}
				callThis = storage.Value{O: storage.NewInstance(shape)}
				isNew, newTarget = true, f
				goto call
			}
			goto construct
		case bytecode.OpSuperCall:
			b := int(i.B)
			f, newTarget, argc, ret = regs[b].O, regs[b+1].O, int(i.C), i.A
			argBase = ag.placeCallArgs(b+2, argc)
			goto superCall

		case bytecode.OpReturn, bytecode.OpReturnUndef, bytecode.OpReturnDerived:
			// The fast switch above pops the frame the same way for the returns that need none
			// of the calls here.
			r := storage.Undefined
			if i.Op != bytecode.OpReturnUndef {
				r = regs[i.A]
			}
			n := len(ag.frames) - 1
			done := &ag.frames[n]
			if i.Op == bytecode.OpReturnDerived {
				if !r.IsObject() {
					if !r.IsUndefined() {
						ag.active.throwReturnError(stop, n, pc, ErrorKindType, "derived constructors may only return object or undefined")
					}
					r = regs[i.B]
					if r.O == tdzObject {
						ag.active.throwReturnError(stop, n, pc, ErrorKindReference, "must call super constructor in derived class before accessing 'this' or returning from derived constructor")
					}
				}
			} else if done.isNew && (r.O == nil || r.O.Kind < storage.KindFirstObject) {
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
			if fp.Realm != ag.active.realmPart {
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
			if i.B >= 0 && v.O == closeSignal {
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
				return storage.Value{O: o}, execReturn
			}
			fr := &ag.frames[n-1]
			fp = fr.fp
			pc = fr.pc
			regs = fr.registers(ag.stack)
			ag.sp = fr.top()
			regs[ret] = storage.Value{O: o}
			if fp.Realm != ag.active.realmPart {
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
			if regs[i.A+1].O == closeSignal {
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
			o, slots := storage.NewObjectWithStorage(int(i.C))
			o.Kind = storage.KindObject
			o.Raw().SetShape(ag.active.realm.Shapes.Object)
			o.InitSlots(slots[:0])
			regs[i.A] = storage.Value{O: o}
		case bytecode.OpNewArray:
			o, elems := storage.NewTailObjectWithStorage(int(i.C))
			o.Kind = storage.KindArray
			o.Class = storage.ClassArray
			o.Raw().SetShape(ag.active.realm.Shapes.Array)
			o.InitElems(elems[:0])
			regs[i.A] = storage.Value{O: o}
		case bytecode.OpNewArrayK:
			regs[i.A] = storage.Value{O: ag.active.NewArrayOfConstants(fp.Consts[i.B : i.B+i.C])}
		case bytecode.OpArrayPush:
			ag.frames[len(ag.frames)-1].pc = pc
			o := regs[i.A].O
			o.PushElement(regs[i.B])
		case bytecode.OpArrayHole:
			ag.frames[len(ag.frames)-1].pc = pc
			o := regs[i.A].O
			o.PushElement(storage.Hole)
		case bytecode.OpArraySpread:
			ag.frames[len(ag.frames)-1].pc = pc
			o := regs[i.A].O
			ag.active.appendIterable(o, regs[i.B])
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpSpreadArgs:
			ag.frames[len(ag.frames)-1].pc = pc
			o := ag.active.spreadArgs(regs[i.B])
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Value{O: o}
		case bytecode.OpRegExp:
			ag.frames[len(ag.frames)-1].pc = pc
			regs[i.A] = storage.Value{O: ag.active.newRegExpLiteral(&fp.RegExps[i.B])}
		case bytecode.OpRegExpArg:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.lendRegExpLiteral(slices.Clip(regs), i.A, i.C, &fp.RegExps[i.B])
		case bytecode.OpRegExpMethod:
			ag.frames[len(ag.frames)-1].pc = pc
			site := &fp.RegExps[i.B]
			key := fp.Keys[i.C]
			compiled := site.State != nil
			m, this, ok := ag.active.regExpLiteralMethodFast(site, key, &fp.Caches[i.C])
			if !ok {
				this = ag.active.newRegExpLiteral(site)
				m = ag.active.GetV(storage.Value{O: this}, key)
			}
			if !compiled || !ok {
				regs = ag.reload(regs, ag.frameBase(), fp)
			}
			regs[i.A], regs[i.A+1] = m, storage.Value{O: this}
		case bytecode.OpTemplate:
			regs[i.A] = storage.Value{O: ag.active.templateObject(&fp.Templates[i.B])}
		case bytecode.OpDefineField:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.defineField(regs[i.A].O, regs[i.B], regs[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpDefineFieldK:
			o := regs[i.A].O
			c := &fp.Caches[i.B]
			if o.Shape() == c.Shape && c.Kind == storage.CacheAdd {
				if validateExec {
					ag.active.checkDefineHit(fp, pc-1, o, fp.Keys[i.B], c.Next)
				}
				o.Raw().SetShape(c.Next)
				o.AppendSlot(regs[i.C])
				continue
			}
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.defineFieldK(o, fp.Keys[i.B], regs[i.C], c)
		case bytecode.OpDefineMethod:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.defineMethod(regs[i.A].O, regs[i.B], regs[i.C])
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpDefineGetter, bytecode.OpDefineSetter:
			ag.frames[len(ag.frames)-1].pc = pc + 1
			enumerable := fp.Code[pc].A != 0
			pc++
			ag.active.defineAccessor(regs[i.A].O, regs[i.B], regs[i.C].O, i.Op == bytecode.OpDefineSetter, enumerable)
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpSetFuncName:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.setFuncName(regs[i.A], regs[i.B], int(i.C))
		case bytecode.OpSetHome:
			regs[i.A].O.OwnFunction().Home = regs[i.B].O
		case bytecode.OpCopyProps:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.copyDataProperties(regs[i.A].O, regs[i.B], nil)
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpCopyPropsExcept:
			ag.frames[len(ag.frames)-1].pc = pc + 1
			n := int(fp.Code[pc].A)
			pc++
			o := ag.active.NewOrdinaryObject()
			excluded := append([]storage.Value(nil), slices.Clip(regs)[i.C:int(i.C)+n]...)
			ag.active.copyDataProperties(o, regs[i.B], excluded)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Value{O: o}
		case bytecode.OpSetProto:
			if p := regs[i.B]; p.IsObject() {
				ag.active.SetProto(regs[i.A].O, p.O)
			} else if p.IsNull() {
				ag.active.SetProto(regs[i.A].O, nil)
			}
		case bytecode.OpClass:
			ag.frames[len(ag.frames)-1].pc = pc
			parent := storage.Hole
			if i.C >= 0 {
				parent = regs[i.C]
			}
			proto := ag.active.setupClass(regs[i.B].O, parent)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Value{O: proto}
		case bytecode.OpPrivateName:
			name := storage.NewPrivateName(fp.Keys[i.B].Text())
			if i.C != 0 {
				name.FreezeLength()
			}
			regs[i.A] = storage.Value{O: name}
		case bytecode.OpInitFields:
			if regs[i.A].O.Fn.Fields != nil {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.active.initFields(regs[i.A].O, regs[i.B])
				regs = ag.reload(regs, ag.frameBase(), fp)
			}
		case bytecode.OpAddField:
			ag.frames[len(ag.frames)-1].pc = pc + 1
			kind := int(fp.Code[pc].A)
			pc++
			ag.active.addClassElement(regs[i.A].O, regs[i.B], regs[i.C], kind)
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpCheckThisUninit:
			if regs[i.A].O != tdzObject {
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
		case bytecode.OpForInNext:
			ag.frames[len(ag.frames)-1].pc = pc
			k, ok := ag.active.forInNext(regs[i.B].O)
			regs = ag.reload(regs, ag.frameBase(), fp)
			if !ok {
				pc = int(i.C)
				continue
			}
			regs[i.A] = k
		case bytecode.OpGetIterator:
			v := regs[i.B]
			if i.C == bytecode.IterSync && v.O != nil && v.O.Kind == storage.KindArray && ag.active.ArrayIterationPlain(v.O) {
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
			if idx := regs[i.B]; idx.O == storage.NumberObject {
				o := regs[i.B+1].O
				j := uint32(idx.N)
				ag.frames[len(ag.frames)-1].pc = pc
				// A getter that throws finishes the iterator.
				regs[i.B] = storage.Undefined
				regs[i.B+1] = storage.Undefined
				v := ag.active.plainArrayIteratorIndex(o, j)
				regs = ag.reload(regs, ag.frameBase(), fp)
				regs[i.B] = storage.Number(idx.N + 1)
				regs[i.B+1] = storage.Value{O: o}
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
			ag.frames[len(ag.frames)-1].pc = pc
			it, next := regs[i.A], regs[i.A+1]
			// A throw from next, done or an index getter finishes the iterator.
			regs[i.A] = storage.Undefined
			regs[i.A+1] = storage.Undefined
			if it.O == storage.NumberObject {
				ag.active.plainArrayIteratorIndex(next.O, uint32(it.N))
				it = storage.Number(it.N + 1)
			} else if !ag.active.IteratorStep(it, next) {
				it, next = storage.Undefined, storage.Undefined
			}
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = it
			regs[i.A+1] = next
		case bytecode.OpIterRest:
			ag.frames[len(ag.frames)-1].pc = pc
			if ag.InterruptFlag.Load() {
				ag.Poll()
			}
			it, next := regs[i.B], regs[i.B+1]
			regs[i.B] = storage.Undefined
			regs[i.B+1] = storage.Undefined
			a := ag.active.iteratorRest(it, next)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Value{O: a}
		case bytecode.OpIterNextPair:
			// The elements of the next value go to their registers without the value when nothing
			// can tell. When the step has run and something can tell, the pair becomes the value of
			// the following OpIterNext, which is skipped. Otherwise the instructions after this one
			// step the iterator, which is already cleared when the step found it finished.
			b := fp.Code[pc].A
			pc++
			it, next := regs[i.B], regs[i.B+1]
			if it.O == nil {
				continue
			}
			if it.O == storage.NumberObject {
				// A plain array iterated by index, whose element is itself a plain array of at
				// least two elements.
				o, j := next.O, uint32(it.N)
				if j >= o.Length() || uint(j) >= uint(o.Raw().ElemCount()) {
					continue
				}
				e := o.Raw().Elem(int(j)).O
				if e == nil || e.Shape() != ag.active.realm.Shapes.Array || e.Length() < 2 || e.Raw().ElemCount() < 2 || e.Raw().Elem(0).IsHole() || e.Raw().Elem(1).IsHole() || !ag.PairDestructuringPlain(ag.active.realmPart) {
					continue
				}
				regs[i.B].N = it.N + 1
				regs[i.A] = e.Raw().Elem(0)
				regs[b] = e.Raw().Elem(1)
				pc = int(i.C)
				continue
			}
			if next.O == nil || next.O.Fn == nil || ag.InterruptFlag.Load() {
				continue
			}
			var x, y storage.Value
			var st quiet.PairStep
			pairRealm := ag.active.realmPart
			if step := iteratorPairStepOf(next.O.Fn, ag.active.realmPart); step != nil {
				x, y, st = step(storage.IteratorState(it))
				if st == quiet.PairYielded {
					pairRealm = it.O.Shape().Realm
				}
			} else if next.O == ag.active.realm.Intrinsics[storage.IntrinsicArrayIteratorPrototypeNext] {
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
					regs[fp.Code[pc].A] = storage.Value{O: pairRealm.NewArrayPair(x, y)}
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
			regs[i.A] = storage.Undefined
			ag.frames[len(ag.frames)-1].pc = pc
			pending := i.B >= 0 && regs[i.B].O != closeSignal
			if it.O == storage.NumberObject {
				o := regs[i.A+1].O
				regs[i.A+1] = storage.Undefined
				ag.active.closePlainArrayIterator(o, uint32(it.N), pending)
			} else {
				ag.active.iteratorClose(it, pending)
			}
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpIterCall:
			ag.frames[len(ag.frames)-1].pc = pc
			{
				it := regs[i.B]
				m := ag.active.GetMethod(it, fp.Keys[i.C])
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
			ag.active.disposeError(regs[i.A].O.Ext.(*DisposeCapability), regs[i.B])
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
			cur.scopes = append(cur.scopes, o)
			cur.plainReturn = false
		case bytecode.OpPopScope:
			cur := &ag.frames[len(ag.frames)-1]
			cur.leaveScopes(len(cur.scopes) - 1)
		case bytecode.OpResolveName:
			ag.frames[len(ag.frames)-1].pc = pc
			o := ag.active.findScope(ag.frames[len(ag.frames)-1].cl, fp.Keys[i.B], int(i.C))
			regs = ag.reload(regs, ag.frameBase(), fp)
			if o != nil {
				regs[i.A] = storage.Value{O: o}
			} else {
				regs[i.A] = storage.Undefined
			}
		case bytecode.OpGetScoped, bytecode.OpGetScopedStrict:
			ag.frames[len(ag.frames)-1].pc = pc
			v := ag.active.getScoped(regs[i.B].O, fp.Keys[i.C], i.Op == bytecode.OpGetScopedStrict)
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		case bytecode.OpSetScoped, bytecode.OpSetScopedStrict:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.setScoped(regs[i.B].O, fp.Keys[i.C], regs[i.A], i.Op == bytecode.OpSetScopedStrict)
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpDeleteScoped:
			ag.frames[len(ag.frames)-1].pc = pc
			ok := ag.active.DeleteProp(regs[i.B].O, storage.PropKey{Key: fp.Keys[i.C]})
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(ok)
		case bytecode.OpDeleteName:
			ag.frames[len(ag.frames)-1].pc = pc
			ok := ag.active.deleteName(fp.Keys[i.B])
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = storage.Bool(ok)
		case bytecode.OpCaptureScopes:
			regs[i.A].O.OwnFunction().Scopes = ag.openScopes(ag.frames[len(ag.frames)-1].cl)
		case bytecode.OpEvalScope:
			ag.active.pushEvalScope()
		case bytecode.OpScopeThis:
			regs[i.A] = scopeThis(regs[i.B])
		case bytecode.OpDeclareEvalVar:
			ag.frames[len(ag.frames)-1].pc = pc
			ag.active.declareEvalVar(ag.frames[len(ag.frames)-1].cl, fp.Keys[i.A], int(i.B), slices.Clip(regs), int(i.C))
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
			if v, ok := ag.active.decorateOp(slices.Clip(regs), i, &fp.Code[pc-1]); ok {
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
			if op == bytecode.OpMulAdd {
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
			v := ag.active.arith(i.Op.RegOperand(), regs[i.B], fp.Consts[i.C])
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
			case bytecode.OpGetProp, bytecode.OpGetPropChain, bytecode.OpGetMethod, bytecode.OpGetLength, bytecode.OpGetArgsLength:
				val, getter = ag.active.getNamedAtSite(receiver, name, site)
			case bytecode.OpGetIndex, bytecode.OpGetArgsIndex:
				val, getter = ag.active.getValue(receiver, key)
			case bytecode.OpGetIndexInt, bytecode.OpGetArgsIndexInt:
				val, getter = ag.active.getIndex(receiver, uint32(i.C))
			case bytecode.OpCopyPropToGlobal:
				// The following global store owns the cache and fills it only for writable bindings.
				val = ag.active.resolveGlobal(fp.Keys[fp.Code[i.C-1].B], nil)
			case bytecode.OpResolveGlobal:
				val = ag.active.resolveGlobal(fp.Keys[i.B], &fp.Globals[i.C])
			case bytecode.OpGetGlobal, bytecode.OpGetGlobalStrict, bytecode.OpGetGlobalOrUndef, bytecode.OpGetGlobalOrUndefStrict:
				orUndef := i.Op == bytecode.OpGetGlobalOrUndef || i.Op == bytecode.OpGetGlobalOrUndefStrict
				strict := i.Op == bytecode.OpGetGlobalStrict || i.Op == bytecode.OpGetGlobalOrUndefStrict
				val = ag.active.getGlobal(fp.Keys[i.B], &fp.Globals[i.C], orUndef, strict)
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
			case bytecode.OpSetProp, bytecode.OpSetPropStrict:
				if setter == nil {
					fr.pc = pc
					var ok bool
					setter, ok = ag.active.setNamed(receiver, name, rhs, site)
					if !ok && i.Op == bytecode.OpSetPropStrict {
						ag.active.throwReadOnly(receiver, storage.PropKey{Key: name})
					}
				}
			case bytecode.OpSetGlobal, bytecode.OpSetGlobalStrict:
				fr.pc = pc
				ag.active.setGlobal(fp.Keys[i.B], rhs, &fp.Globals[i.C], i.Op == bytecode.OpSetGlobalStrict)
			case bytecode.OpPutGlobal, bytecode.OpPutGlobalStrict:
				fr.pc = pc
				ag.active.putGlobal(fp.Keys[i.B], rhs, &fp.Globals[i.C], i.Op == bytecode.OpPutGlobalStrict)
			case bytecode.OpSetIndex, bytecode.OpSetIndexStrict, bytecode.OpSetIndexInt, bytecode.OpSetIndexIntStrict:
				fr.pc = pc
				setter = ag.active.setValue(receiver, key, rhs, i.Op == bytecode.OpSetIndexStrict || i.Op == bytecode.OpSetIndexIntStrict)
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
				f, callThis, argc, ret, isNew, newTarget = setter, receiver, 1, int32(fp.Nregs), false, nil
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
			argc = ag.placeSpreadArgs(args, argBase, pc)
			regs = ag.reload(regs, ag.frameBase(), fp)
		} else {
			cur := &ag.frames[len(ag.frames)-1]
			argc, ret, isNew, newTarget = cur.argc, i.A, false, nil
			argBase = cur.top()
			ag.ensureStack(argBase + argc)
			regs = ag.reload(regs, cur.base, fp)
			n := min(argc, fp.Nparams)
			copy(ag.stack[argBase:], slices.Clip(regs)[:n])
			copy(ag.stack[argBase+n:], ag.extraArgs(cur))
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
			if ag.InterruptFlag.Load() {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.Poll()
				regs = ag.reload(regs, ag.frameBase(), fp)
			}
			if f == nil || f.Fn == nil {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.active.throwNotCallable(fp, pc, slices.Clip(regs))
			}
			fn := f.Fn
			if c := fn.Code; c != nil && !c.IsGenerator && !c.IsAsync && (!fn.ClassConstructor || isNew || newTarget != nil) {
				if len(ag.frames) >= maxFrames {
					ag.frames[len(ag.frames)-1].pc = pc
					ag.active.ThrowRangeError("maximum call stack size exceeded")
				}
				if site := c.ReturnedProperty; site != nil && !isNew && newTarget == nil && c.Realm == fp.Realm && callThis.IsObject() {
					if e := site.Entry(callThis.O.Shape()); e != nil && e.Kind == storage.CacheOwn {
						if validateExec {
							ag.active.checkReturnedProperty(c, callThis, e)
						}
						regs[ret] = callThis.O.Raw().Slot(int(e.Slot))
						continue
					}
				}
				ag.frames[len(ag.frames)-1].pc = pc
				base := ag.pushFrame(f, callThis, argBase, argc, ret, isNew, newTarget)
				fp = c
				regs = ag.stack[base : base+c.Nregs+1]
				pc = 0
				if r := c.ThisReg; r >= 0 {
					// Do what the first instruction does, and start after it.
					if t := ag.frames[len(ag.frames)-1].this; !c.ThisSloppy || t.O != nil && t.O.Kind >= storage.KindFirstObject {
						regs[r] = t
						pc = 1
					}
				}
				if fp.Realm != ag.active.realmPart {
					goto enter
				}
				continue
			}
			if info := fn.Info; info != nil {
				// The instructions that construct with a native function call Construct.
				if validateExec && (isNew || newTarget != nil) {
					panic("engine: construction in a call of a native function")
				}
				if info.Native.HasFast() {
					if !fp.HeapRegs && !methodDeclined && (i.Op == bytecode.OpCall || i.Op == bytecode.OpCallUndef) {
						v, ok, declined := ag.active.quietCall(f, callThis, ag.stack, argBase, argc, pc)
						if ok {
							regs[ret] = v
							pc = ag.execQuiet(ag.active, fp, pc, regs)
							continue
						}
						// The method kernel below is the same one.
						methodDeclined = declined
					}
					k := nativeFastOf(info.Native)
					if argc == 1 && k.number1 != nil {
						if a := ag.stack[argBase]; a.O == storage.NumberObject {
							x := k.number1(a.N)
							storage.SetNumber(&regs[ret], x)
							continue
						}
					} else if argc == 2 && k.number2 != nil {
						if a, b := ag.stack[argBase], ag.stack[argBase+1]; a.O == storage.NumberObject && b.O == storage.NumberObject {
							x := k.number2(a.N, b.N)
							storage.SetNumber(&regs[ret], x)
							continue
						}
					}
					// Numeric kernels cannot observe the frame. Record the call for the other paths.
					ag.frames[len(ag.frames)-1].pc = pc
					if !methodDeclined && info.Realm == ag.active.realmPart {
						if v, ok := k.callMethod(info.Realm, callThis, ag.stack[argBase:argBase+argc:argBase+argc]); ok {
							regs[ret] = v
							continue
						}
					}
				} else {
					ag.frames[len(ag.frames)-1].pc = pc
				}
				// A native function of the current realm and a proxy are called directly.
				if info.Realm == ag.active.realmPart || info.Realm == nil {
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
			if fn.Bound != nil && !isNew && newTarget == nil && len(fn.Bound.Args) == 0 {
				f, callThis = ag.unbindPlain(f)
				goto call
			}
			if c := fn.Code; c != nil && c.IsGenerator && !c.IsAsync && fn.Bound == nil {
				// Run the generator up to its initial suspension as an ordinary frame.
				ag.pushGenerator(f, callThis, ag.stack[argBase:argBase+argc], ret)
				fr := &ag.frames[len(ag.frames)-1]
				fp = fr.fp
				regs = fr.gen.regs
				pc = 0
				if fp.Realm != ag.active.realmPart {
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
		ag.frames[len(ag.frames)-1].pc = pc
		if f, callThis, argBase, argc = ag.active.unbind(f, callThis, argBase, argc); !ag.active.replaceFrame(f, callThis, argBase, argc) {
			regs = ag.reload(regs, ag.frameBase(), fp)
			goto call
		}
		{
			fr := &ag.frames[len(ag.frames)-1]
			fp = fr.fp
			regs = ag.stack[fr.base : fr.base+fp.Nregs+1]
			pc = 0
			if fp.Realm != ag.active.realmPart {
				goto enter
			}
			continue
		}

	construct:
		// new f(...) for anything but a plain constructor function.
		{
			ag.frames[len(ag.frames)-1].pc = pc
			if f == nil || f.Fn == nil || !ag.active.IsConstructor(f) {
				ag.active.throwNotConstructor(fp, pc, slices.Clip(regs))
			}
			ag.ensureStack(argBase + argc)
			saved := ag.sp
			ag.sp = argBase + argc
			r := ag.active.Construct(f, ag.stack[argBase:argBase+argc:argBase+argc], f)
			ag.sp = saved
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[ret] = storage.Value{O: r}
			continue
		}

	superCall:
		// super(...): f is the super constructor and newTarget the new.target of the running one.
		{
			ag.frames[len(ag.frames)-1].pc = pc
			parent := f
			if parent == nil || parent.Fn == nil || !ag.active.IsConstructor(parent) {
				ag.active.ThrowTypeError("super constructor is not a constructor")
			}
			ag.ensureStack(argBase + argc)
			saved := ag.sp
			ag.sp = argBase + argc
			r := ag.active.Construct(parent, ag.stack[argBase:argBase+argc:argBase+argc], newTarget)
			ag.sp = saved
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[ret] = storage.Value{O: r}
			continue
		}

	throw:
		ag.frames[len(ag.frames)-1].pc = pc
		if v, st := ag.unwind(stop); st != execCatch {
			return v, st
		}
		{
			fr := &ag.frames[len(ag.frames)-1]
			fp = fr.fp
			pc = fr.pc
			regs = fr.registers(ag.stack)
			if fp.Realm == ag.active.realmPart {
				continue
			}
		}

	enter:
		// The frame that runs from here on belongs to another realm than the active context.
		// The branch on ok predicts well, where a selection would delay the loads through the context.
		if cx, ok := fp.Realm.Owner.(*ExecutionContext); ok {
			ag.install(cx)
		}
	}
}

// unbindPlain returns the target and the this value that a call of the bound function f
// passes its arguments to, following bound functions without bound arguments.
func (ag *agent) unbindPlain(f *storage.Object) (*storage.Object, storage.Value) {
	var this storage.Value
	for b := f.Fn.Bound; b != nil && len(b.Args) == 0; b = f.Fn.Bound {
		f, this = b.Target, b.This
	}
	return f, this
}

// unbind returns the function that a tail call of f ends up calling, with its this value and
// the stack index and count of its arguments, for the argc arguments at argBase on the stack.
// A bound function stands for its target, with the bound arguments inserted before the others,
// Function.prototype.call of the running realm for its callable this value, and
// Function.prototype.apply of the running realm for its callable this value when its argument
// list can be made without running JavaScript.
func (cx *ExecutionContext) unbind(f *storage.Object, this storage.Value, argBase, argc int) (*storage.Object, storage.Value, int, int) {
	for f != nil && f.Fn != nil {
		if b := f.Fn.Bound; b != nil {
			if k := len(b.Args); k > 0 {
				cx.ensureStack(argBase + argc + k)
				copy(cx.stack[argBase+k:], cx.stack[argBase:argBase+argc])
				copy(cx.stack[argBase:], b.Args)
				argc += k
			}
			f, this = b.Target, b.This
			continue
		}
		if this.O == nil || this.O.Fn == nil {
			break
		}
		// Function.prototype.call and apply end in a tail call of their this value.
		switch f {
		case cx.Intrinsic(storage.IntrinsicFunctionPrototypeCall):
			f, this = this.O, storage.Undefined
			if argc > 0 {
				this = cx.stack[argBase]
				argBase++
				argc--
			}
			continue
		case cx.Intrinsic(storage.IntrinsicFunctionPrototypeApply):
			var list []storage.Value
			if argc > 1 {
				if a := cx.stack[argBase+1]; !a.IsNullish() {
					var ok bool
					if list, ok = a.O.PlainElems(); !ok {
						return f, this, argBase, argc
					}
				}
			}
			f, this = this.O, storage.Undefined
			if argc > 0 {
				this = cx.stack[argBase]
			}
			// The list goes above the arguments, which may be in the registers of the running frame.
			argBase = max(cx.sp, argBase+argc)
			argc = len(list)
			cx.ensureStack(argBase + argc)
			copy(cx.stack[argBase:], list)
			continue
		}
		break
	}
	return f, this, argBase, argc
}

// replaceFrame replaces the running frame with a frame of f for the argc arguments at argBase on
// the stack, which returns to the caller of the running frame. It reports false, changing nothing,
// when f is not an ordinary function written in JavaScript or the running frame constructs an object.
func (cx *ExecutionContext) replaceFrame(f *storage.Object, this storage.Value, argBase, argc int) bool {
	n := len(cx.frames) - 1
	cur := &cx.frames[n]
	if f == nil || f.Fn == nil || cur.isNew || cur.newTarget != nil {
		return false
	}
	if c := f.Fn.Code; c == nil || c.IsGenerator || c.IsAsync || f.Fn.ClassConstructor {
		return false
	}
	if cx.InterruptFlag.Load() {
		cx.Poll()
	}
	// The arguments go where the running frame's were.
	start := cur.base
	if cur.extraBase >= 0 {
		start = cur.extraBase - cur.fp.Nparams
	}
	if len(cx.openUpvals) > 0 {
		cx.closeUpvals(start)
	}
	end := max(cx.sp, argBase+argc)
	copy(cx.stack[start:], cx.stack[argBase:argBase+argc])
	ret := cur.ret
	*cur = frame{}
	cx.frames = cx.frames[:n]
	cx.pushFrame(f, this, start, argc, ret, false, nil)
	// Nothing above the new frame is in use any more.
	if cx.sp < end {
		clear(cx.stack[cx.sp:end])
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
	if fp.HeapRegs {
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
	if x.O != storage.NumberObject {
		x = cx.ToNumeric(cx.ToPrimitive(x, HintNumber))
		if x.O != storage.NumberObject {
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
		return x.N < k.N
	case bytecode.OpLoopLeK:
		return x.N <= k.N
	case bytecode.OpLoopGtK:
		return x.N > k.N
	default:
		return x.N >= k.N
	}
}

// loopHoldsP reports whether the comparison of the loop jump op, one of [bytecode.OpLoopSEqP]
// through [bytecode.OpLoopNotNullish], holds for x and the operand c.
func (ag *agent) loopHoldsP(op bytecode.Opcode, x storage.Value, c int32) bool {
	switch op {
	case bytecode.OpLoopSEqP:
		return x.O == primObjects[c]
	case bytecode.OpLoopSNeP:
		return x.O != primObjects[c]
	case bytecode.OpLoopNullish:
		return x.IsNullish() || c != 0 && x.IsHTMLDDA()
	default:
		return !x.IsNullish() && (c == 0 || !x.IsHTMLDDA())
	}
}
