// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"cmp"
	"math/bits"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

type genState uint8

const (
	genSuspendedStart genState = iota
	genSuspendedYield
	genRunning
	genCompleted
)

// ResumeMode is the way a suspended generator is continued.
type ResumeMode uint8

const (
	ResumeNext   ResumeMode = bytecode.ResumeNext
	ResumeThrow  ResumeMode = bytecode.ResumeThrow
	ResumeReturn ResumeMode = bytecode.ResumeReturn
)

// closeSignal is thrown through a suspended generator to make it return:
// only finally handlers intercept it. A JavaScript finally block saves the return value in its frame.
var closeSignal = heap.NewMarker(nil)

// generator is the suspended activation of a generator or async function.
// Its registers are not on the stack, so that closures can keep referring to them.
type generator struct {
	// object is the generator object, or the promise of an async function.
	object *heap.Object

	f    *heap.Object
	fp   *heap.FuncProto // The linked code carries the body's bound context across suspensions.
	this heap.Value
	argc int
	//ekuma:retention-policy suspended generator extra-argument slice; cleared once consumed, when dead at suspension, or in generator.complete
	extra []heap.Value

	state genState
	pc    int
	//ekuma:retention-policy suspended generator register file sized to fp.Nregs; cleared in generator.complete
	regs []heap.Value

	// scopes are the with scopes that are open at the suspension.
	scopes []*heap.Object

	// resumeReg receives the value passed to the resumption.
	resumeReg int32

	// mode is how the generator was resumed, for the code after a yield to look at.
	mode ResumeMode

	// awaiting is set when the suspension is an await and not a yield.
	awaiting bool

	// delegating is set when the code after the suspension handles every way of resuming itself.
	delegating bool

	closeValue heap.Value

	// openUpvals are the upvalues that point into regs, ordered by register index.
	openUpvals []*heap.Upvalue

	// async is the state of an async function or async generator.
	async *asyncState
}

// complete releases the activation and returns its pending return value.
func (g *generator) complete() heap.Value {
	if len(g.openUpvals) > 0 {
		g.closeUpvals(0)
	}
	if g.async != nil && g.async != asyncFunction && g.async.isEmpty() {
		g.async.queue.Reset()
	}
	v := g.closeValue
	*g = generator{
		state: genCompleted,
		async: g.async,
	}
	return v
}

// completeAt is complete for a return, and keeps the position after it.
func (g *generator) completeAt(pc int) {
	g.complete()
	g.pc = pc
}

// bodyContext returns the execution context of the generator's own realm.
func (g *generator) bodyContext() *ExecutionContext {
	return executionContextOf(g.fp.Realm())
}

func (g *generator) findUpval(poller poll.Poller, index int) *heap.Upvalue {
	var u *heap.Upvalue
	g.openUpvals, u = insertOpenUpval(poller, g.openUpvals, &g.regs[index], index)
	return u
}

func (g *generator) hasOpenUpval(index int) bool {
	_, ok := slices.BinarySearchFunc(g.openUpvals, index, func(u *heap.Upvalue, i int) int {
		return cmp.Compare(u.Index(), i)
	})
	return ok
}

// clearDeadTail clears registers in regs[from:] while preserving any register referenced by an
// open upvalue.
func (g *generator) clearDeadTail(ag *agent, regs []heap.Value, from int) {
	if from >= len(regs) {
		return
	}
	if len(g.openUpvals) == 0 || g.openUpvals[len(g.openUpvals)-1].Index() < from {
		poll.Clear(ag, regs[from:])
		return
	}
	i, _ := slices.BinarySearchFunc(g.openUpvals, from, func(u *heap.Upvalue, idx int) int {
		return cmp.Compare(u.Index(), idx)
	})
	pos := from
	var pacer poll.Pacer
	for ; i < len(g.openUpvals); i++ {
		pacer.Step(ag)
		idx := g.openUpvals[i].Index()
		if idx >= len(regs) {
			break
		}
		if pos < idx {
			poll.Clear(ag, regs[pos:idx])
		}
		pos = idx + 1
	}
	pacer.Flush(ag)
	if pos < len(regs) {
		poll.Clear(ag, regs[pos:])
	}
}

// suspend clears dead registers and extra arguments for the suspension at suspendPC and records
// the resumption PC and optional resume register.
func (g *generator) suspend(ag *agent, fp *heap.FuncProto, regs []heap.Value, suspendPC, nextPC, resumeReg, liveCeiling int) {
	in := fp.Code()[suspendPC]
	if in.Flags&bytecode.FlagClearExtra != 0 {
		g.extra = nil
	} else if g.extra != nil && len(fp.EvalScopes) > 0 {
		var pacer poll.Pacer
		for i := range fp.EvalScopes {
			pacer.Step(ag)
			if es := &fp.EvalScopes[i]; es.LazyArguments {
				// A function with lazy arguments has no rest or forwarded-arguments
				// ops, so once its arguments binding is no longer TDZ, extra is dead.
				if reg := int(es.LazyArgsReg); reg >= 0 && reg < len(regs) && heap.ValueRawObject(regs[reg]) != tdzObject {
					g.extra = nil
				}
				break
			}
		}
		pacer.Flush(ag)
	}
	nregs := fp.Nregs()
	if nregs < len(regs) {
		regs[nregs] = heap.Undefined
	}
	if mask := fp.SuspendLiveMask(suspendPC); mask != nil {
		limit := min(liveCeiling, nregs)
		g.clearDeadTail(ag, regs, limit)
		var pacer poll.Pacer
		for w := range mask {
			pacer.Step(ag)
			base := w * 64
			if base >= limit {
				break
			}
			dead := ^mask[w]
			if rem := limit - base; rem < 64 {
				dead &= (uint64(1) << uint(rem)) - 1
			}
			for dead != 0 {
				pacer.Step(ag)
				r := base + bits.TrailingZeros64(dead)
				dead &= dead - 1
				if len(g.openUpvals) > 0 && g.hasOpenUpval(r) {
					continue
				}
				regs[r] = heap.Undefined
			}
		}
		pacer.Flush(ag)
	} else {
		g.clearDeadTail(ag, regs, liveCeiling)
	}
	if len(g.openUpvals) > 0 {
		g.openUpvals = poll.ShrinkSlice(ag, g.openUpvals, 64)
	}
	g.pc = nextPC
	if resumeReg >= 0 {
		g.resumeReg = int32(resumeReg)
	}
	if validateExec {
		ag.checkSuspend(g, fp, regs, suspendPC, nextPC, resumeReg)
	}
}

// closeUpvals detaches the upvalues that refer to the registers from index from on.
func (g *generator) closeUpvals(from int) {
	n := len(g.openUpvals)
	//ekuma:bounded-loop detaches generator open upvalues during completion or unwind; cannot interrupt mid-unwind
	for n > 0 && g.openUpvals[n-1].Index() >= from {
		n--
		g.openUpvals[n].Close()
	}
	if n == 0 {
		g.openUpvals = nil
		return
	}
	//ekuma:bounded-bulk unwind/close cleanup of a generator's open upvalues; cannot interrupt mid-close
	clear(g.openUpvals[n:])
	g.openUpvals = g.openUpvals[:n]
}

// newGenerator creates the activation of the generator or async function f without an object.
func newGenerator(cx *ExecutionContext, f *heap.Object, this heap.Value, args []heap.Value) *generator {
	fp := heap.ObjectFn(f).Code()
	fp.Prepare()
	// An async arrow function resolves this lexically via upvalues and never reads g.this.
	if fp.IsArrow {
		this = heap.Undefined
	}
	g := &generator{
		f:    f,
		fp:   fp,
		this: this,
		argc: len(args),
		regs: poll.MakeSlice[heap.Value](cx, fp.Nregs()+1),
	}
	Copy(cx, g.regs[:fp.Nparams()], args)
	if validateExec {
		poisonFrameRegs(g.regs, fp)
	}
	if len(args) > fp.Nparams() && fp.NeedsExtra() {
		g.extra = cloneValues(cx, args[fp.Nparams():])
	}
	return g
}

// pushGenerator creates the activation of a generator or async generator for a call of f and
// pushes its frame, so that the caller can run it up to its initial suspension, which creates
// the generator object.
func (cx *ExecutionContext) pushGenerator(f *heap.Object, this heap.Value, args []heap.Value, ret int32) {
	if cx.frames.len() >= maxFrames {
		cx.ThrowRangeError("maximum call stack size exceeded")
	}
	g := newGenerator(cx, f, this, args)
	if g.fp.IsAsync() {
		g.async = &asyncState{}
	}
	cx.pushGenFrame(g, ret)
}

// newGeneratorObject creates the generator object of g, whose parameters are instantiated.
func (cx *ExecutionContext) newGeneratorObject(g *generator) *heap.Object {
	r := g.fp.Realm()
	rcx := g.bodyContext()
	proto := rcx.Intrinsic(heap.IntrinsicGeneratorPrototype)
	if g.async != nil {
		proto = rcx.Intrinsic(heap.IntrinsicAsyncGeneratorPrototype)
	}
	if p := cx.GetV(heap.RawObjectValue(g.f), cx.Key(heap.KeyPrototype)); p.IsObject() {
		proto = heap.ValueRawObject(p)
	}
	o := heap.NewObjectWithState(heap.SpaceShapeForRealm(cx.space, proto, r), heap.ClassGenerator, g)
	g.object = o
	return o
}

// pushGenFrame pushes the frame that continues g at g.pc.
func (ag *agent) pushGenFrame(g *generator, ret int32) {
	if validateExec {
		// The body can move the stack before its frame ends.
		ag.moveStack()
	}
	base := ag.sp
	fr := ag.appendFrame()
	fr.fp = g.fp
	fr.cl = g.f
	fr.pc = g.pc
	fr.base = base
	fr.this = g.this
	fr.ret = ret
	fr.isNew = false
	fr.fuseReturn = false
	fr.argc = g.argc
	fr.extraBase = -1
	fr.newTarget = nil
	fr.attachGenerator(g)
	g.state = genRunning
}

// callCoroutine calls the generator, async function or async generator f from Go.
func (cx *ExecutionContext) callCoroutine(f *heap.Object, this heap.Value, args []heap.Value) heap.Value {
	c := heap.ObjectFn(f).Code()
	if c.IsAsync() && !c.IsGenerator() {
		return cx.callAsync(f, this, args)
	}
	sp := cx.sp
	cx.pushGenerator(f, this, args, 0)
	r := cx.run(cx.frames.len()-1, c.Realm())
	cx.sp = sp
	return r
}

// resume continues the suspended generator g. It returns the yielded or returned value
// and whether g completed. An exception that leaves g is thrown.
func (g *generator) resume(caller *ExecutionContext, mode ResumeMode, v heap.Value) (heap.Value, bool) {
	switch g.state {
	case genRunning:
		caller.ThrowTypeError("generator is already running")
	case genCompleted:
		switch mode {
		case ResumeThrow:
			caller.Throw(v)
		case ResumeReturn:
			return v, true
		}
		return heap.Undefined, true
	case genSuspendedStart:
		switch mode {
		case ResumeThrow:
			g.complete()
			caller.Throw(v)
		case ResumeReturn:
			g.complete()
			return v, true
		}
	}
	// The limits are checked while g can still be resumed later.
	if caller.frames.len() >= maxFrames || caller.depth >= limits.MaxEngineDepth {
		caller.ThrowRangeError("maximum call stack size exceeded")
	}
	sp := caller.sp
	started := g.state == genSuspendedYield
	g.mode = mode
	caller.pushGenFrame(g, 0)
	stop := caller.frames.len() - 1
	if started {
		if mode == ResumeNext || g.delegating {
			g.regs[g.resumeReg] = v
		}
		caller.thrown = heap.Undefined
	}
	if started && mode != ResumeNext && !g.delegating {
		// The code after an await or a plain yield does not look at the mode: deliver
		// a throw or a return as an exception at the suspension.
		switch mode {
		case ResumeThrow:
			if caller.captureThrowSites {
				caller.thrownAt = throwSite{
					code: g.fp.Func,
					pc:   g.pc - 1,
				}
			}
			caller.thrown = v
		case ResumeReturn:
			g.closeValue = v
			caller.thrown = heap.RawObjectValue(closeSignal)
		}
		g.mode = ResumeNext
		r, status := caller.unwind(stop)
		if status != execCatch {
			caller.sp = sp
			if status == execReturn {
				return r, true
			}
			panic(errThrow)
		}
	}
	r, ok := caller.runFrame(stop, g.fp.Realm())
	caller.sp = sp
	if !ok {
		caller.dropNatives(stop)
		panic(errThrow)
	}
	return r, g.state == genCompleted
}

// isSyncGenerator reports whether v is a generator object that is not an async generator.
func isSyncGenerator(v heap.Value) bool {
	if !v.IsObject() {
		return false
	}
	g, _ := heap.ObjectExtState(heap.ValueRawObject(v)).(*generator)
	return g != nil && g.async == nil
}

// ResumeGenerator continues the generator gen with the value v and returns the iterator result.
// It reports false, without running anything, when gen is not a generator.
func (cx *ExecutionContext) ResumeGenerator(gen heap.Value, mode ResumeMode, v heap.Value) (heap.Value, bool) {
	var g *generator
	if gen.IsObject() {
		g, _ = heap.ObjectExtState(heap.ValueRawObject(gen)).(*generator)
	}
	if g == nil || g.async != nil {
		return heap.Undefined, false
	}
	r, done := g.resume(cx, mode, v)
	if !done {
		if g.delegating {
			// yield* passes the result object of the inner iterator through.
			return r, true
		}
		// Yield creates its result before returning to the resuming method's realm.
		return g.bodyContext().CreateIterResultObject(r, false), true
	}
	return cx.CreateIterResultObject(r, true), true
}
