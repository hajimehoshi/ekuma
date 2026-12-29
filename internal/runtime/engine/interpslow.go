// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"slices"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

// syncFuncEpoch prunes c's inline caches when the cross-realm prototype epoch has advanced.
func (ag *agent) syncFuncEpoch(c *heap.FuncProto) {
	if c.CrossRealmEpoch() != heap.SpaceCrossRealmProtoEpoch(&ag.space) {
		c.PruneInlineCaches()
	}
}

// trySimpleNewWrapper runs the SimpleNewWrapper shortcut for c when all cache guards hold.
func (ag *agent) trySimpleNewWrapper(cx *ExecutionContext, fp, c *heap.FuncProto, callArgs []heap.Value) (heap.Value, bool) {
	nw := c.SimpleNewWrapper()
	gc := nw.Global()
	if gc.Holder() == nil || heap.ObjectShape(gc.Holder()) != gc.Shape() {
		return heap.Value{}, false
	}
	gv := *gc.Ref()
	ctor := heap.ValueRawObject(gv)
	if ctor == nil || heap.ObjectFn(ctor) == nil || heap.ObjectFn(ctor).Code() == nil || !heap.ObjectFn(ctor).IsConstructor() || heap.ObjectFn(ctor).IsDerived() {
		return heap.Value{}, false
	}
	fnCode := heap.ObjectFn(ctor).Code()
	site := nw.Site().NewSiteAt(heap.ObjectShape(ctor), heap.SpaceProtoEpoch(&ag.space))
	if site == nil {
		return heap.Value{}, false
	}
	proto := heap.ObjectRaw(ctor).Slot(int(site.Slot()))
	if !proto.IsObject() {
		proto = heap.RawObjectValue(heap.RealmIntrinsic(fnCode.Realm(), heap.IntrinsicObjectPrototype))
	}
	if heap.ValueRawObject(proto) != site.InstanceProto() || site.InstanceShape() == nil || site.InstanceShape().Realm() != fnCode.Realm() {
		return heap.Value{}, false
	}
	shape := site.InstanceShape()
	if fnCode.Caches() == nil {
		fnCode.Prepare()
	}
	ag.syncFuncEpoch(fnCode)
	sc := fnCode.SimpleCtor()
	if sc == nil || heap.ObjectFn(ctor).HasFields() || fnCode.Realm() != fp.Realm() {
		return heap.Value{}, false
	}
	finalShape := sc.CachedOut()
	if sc.CachedRoot() != shape || sc.CachedEpoch() != heap.SpaceProtoEpoch(&ag.space) {
		finalShape = heap.ResolveSimpleCtor(sc, shape, heap.ValueRawObject(proto), heap.SpaceProtoEpoch(&ag.space))
		ag.syncFuncEpoch(fnCode)
		ag.syncFuncEpoch(c)
		ag.syncFuncEpoch(fp)
		if nw.Global().Holder() == nil || nw.Site().NewSiteAt(heap.ObjectShape(ctor), heap.SpaceProtoEpoch(&ag.space)) == nil {
			return heap.Value{}, false
		}
	}
	if finalShape == nil {
		return heap.Value{}, false
	}
	var ctorArgs []heap.Value
	var argBuf [8]heap.Value
	argc := len(callArgs)
	if nw.IdentityParams() && argc >= len(nw.Params()) {
		ctorArgs = callArgs[:len(nw.Params())]
	} else {
		if len(nw.Params()) <= len(argBuf) {
			ctorArgs = argBuf[:len(nw.Params())]
		} else {
			//ekuma:bounded-alloc simple-new wrapper bounded by MaxInlineObjectValues
			ctorArgs = make([]heap.Value, len(nw.Params()))
		}
		//ekuma:bounded-loop copies SimpleNewWrapper args bounded by MaxInlineObjectValues
		for idx, pIdx := range nw.Params() {
			if int(pIdx) < argc {
				ctorArgs[idx] = callArgs[int(pIdx)]
			} else {
				ctorArgs[idx] = heap.Undefined
			}
		}
	}
	inst := heap.NewSimpleInstance(finalShape, sc, ctorArgs)
	if validateExec {
		cx.checkSimpleNewWrapper(c, ctor, heap.ValueRawObject(proto), fnCode, shape, finalShape, inst)
	}
	return heap.RawObjectValue(inst), true
}

// pushForwardCtorFrames pushes the outer forwarding constructor frame and inner target frame inline.
func (ag *agent) pushForwardCtorFrames(cx *ExecutionContext, fp, fnCode, tCode *heap.FuncProto, f, target *heap.Object, shape *heap.Shape, proto, applyFn *heap.Object, pc, b, argc int, ret int32) (*heap.FuncProto, int, []heap.Value, bool) {
	if validateExec {
		ag.checkFramePC(pc)
	}
	n := ag.frames.len()
	callerFr := ag.frames.at(n - 1)
	outerBase := callerFr.base + b + 2
	tBase := outerBase + max(argc, fnCode.Nregs()+1)
	if argc > fnCode.Nparams() && fnCode.LegacyCallerArguments() {
		outerBase += argc
		tBase = outerBase + fnCode.Nregs() + 1
	}
	if argc > tCode.Nparams() && tCode.NeedsExtra() {
		tBase += argc
	}
	end := tBase + tCode.Nregs() + 1
	if end+stackHeadroom > len(ag.stack) || !ag.frames.hasSlot(n+1) {
		return nil, 0, nil, false
	}
	if validateExec {
		cx.checkForwardCtor(fp, pc-2, fnCode, shape, proto, applyFn, target, nil, nil)
	}
	callThis := heap.RawObjectValue(heap.NewInstance(shape))
	ag.stackHigh = max(ag.stackHigh, end)
	argSrc := callerFr.base + b + 2
	outerExtraBase := -1
	if outerBase != argSrc {
		outerExtraBase = argSrc + fnCode.Nparams()
		//ekuma:bounded-loop copies frame parameters during inline forwarding constructor setup; cannot interrupt mid-setup
		for j := range fnCode.Nparams() {
			ag.stack[outerBase+j] = ag.stack[argSrc+j]
		}
	}
	tExtraBase := -1
	if argc > tCode.Nparams() && tCode.NeedsExtra() {
		tArgStart := tBase - argc
		tExtraBase = tArgStart + tCode.Nparams()
		//ekuma:bounded-loop copies frame parameters during inline forwarding constructor setup; cannot interrupt mid-setup
		for j := range argc {
			ag.stack[tArgStart+j] = ag.stack[argSrc+j]
		}
		//ekuma:bounded-loop copies frame parameters during inline forwarding constructor setup; cannot interrupt mid-setup
		for j := range tCode.Nparams() {
			ag.stack[tBase+j] = ag.stack[tArgStart+j]
		}
	} else {
		//ekuma:bounded-loop copies frame parameters during inline forwarding constructor setup; cannot interrupt mid-setup
		for j := range min(argc, tCode.Nparams()) {
			ag.stack[tBase+j] = ag.stack[argSrc+j]
		}
	}
	if from, to := tCode.FirstCleared(argc), tCode.Nclear(); from < to {
		clearFrameRegs(ag.stack[tBase:], from, to)
	}
	if validateExec {
		poisonFrameRegs(ag.stack[tBase:], tCode)
	}
	outerFr := ag.frames.pushFast()
	outerFr.fp, outerFr.cl, outerFr.this = fnCode, f, callThis
	// Resume right after OpApplyFwd (code[3]) + OpExtra (code[4]) so stack traces point at the apply call.
	outerFr.pc, outerFr.base, outerFr.ret, outerFr.isNew, outerFr.newTarget, outerFr.plainReturn, outerFr.fuseReturn, outerFr.argc, outerFr.extraBase = 5, outerBase, ret, true, f, fnCode.PlainReturn(), false, argc, outerExtraBase
	if fnCode.ThisReg() >= 0 {
		ag.stack[outerBase+int(fnCode.ThisReg())] = callThis
	}
	innerFr := ag.frames.pushFast()
	innerFr.fp, innerFr.cl, innerFr.this = tCode, target, callThis
	innerFr.pc, innerFr.base, innerFr.ret, innerFr.isNew, innerFr.newTarget, innerFr.plainReturn, innerFr.fuseReturn, innerFr.argc, innerFr.extraBase = 0, tBase, int32(fnCode.Nregs()), false, nil, tCode.PlainReturn(), false, argc, tExtraBase
	ag.sp = end
	nextPC := 0
	regs := ag.stack[tBase:end]
	if r := tCode.ThisReg(); r >= 0 {
		regs[r] = callThis
		nextPC = 1
	}
	return tCode, nextPC, regs, true
}

// pushInlineNewFrame pushes a constructor frame inline when stack and frame capacity allow.
func (ag *agent) pushInlineNewFrame(fnCode *heap.FuncProto, f *heap.Object, callThis heap.Value, pc, b, argc int, ret int32, isNew bool) (*heap.FuncProto, int, []heap.Value, bool) {
	if validateExec {
		ag.checkFramePC(pc)
	}
	n := ag.frames.len()
	base := ag.frames.at(n-1).base + b + 2
	if argc > fnCode.Nparams() && fnCode.NeedsExtra() {
		base += argc
	}
	end := base + fnCode.Nregs() + 1
	if end+stackHeadroom > len(ag.stack) || !ag.frames.hasSlot(n) {
		return nil, 0, nil, false
	}
	ag.stackHigh = max(ag.stackHigh, end)
	extraBase := -1
	if argc > fnCode.Nparams() && fnCode.NeedsExtra() {
		argBase := base - argc
		extraBase = argBase + fnCode.Nparams()
		//ekuma:bounded-loop copies frame parameters during inline constructor setup; cannot interrupt mid-setup
		for j := range fnCode.Nparams() {
			ag.stack[base+j] = ag.stack[argBase+j]
		}
	}
	if from, to := fnCode.FirstCleared(argc), fnCode.Nclear(); from < to {
		clearFrameRegs(ag.stack[base:], from, to)
	}
	if validateExec {
		poisonFrameRegs(ag.stack[base:], fnCode)
	}
	fr := ag.frames.pushFast()
	fr.fp, fr.cl, fr.this = fnCode, f, callThis
	plainReturn := isNew && fnCode.PlainReturn()
	fr.pc, fr.base, fr.ret, fr.isNew, fr.newTarget, fr.plainReturn, fr.fuseReturn, fr.argc, fr.extraBase = 0, base, ret, isNew, f, plainReturn, false, argc, extraBase
	ag.sp = end
	nextPC := 0
	regs := ag.stack[base:end]
	if isNew {
		if r := fnCode.ThisReg(); r >= 0 {
			regs[r] = callThis
			nextPC = 1
		}
	}
	return fnCode, nextPC, regs, true
}

// popFrameToCaller restores the caller frame at index n-1 and stores r into ret when ret >= 0.
func (ag *agent) popFrameToCaller(n int, ret int32, r heap.Value) (*heap.FuncProto, int, []heap.Value) {
	fr := ag.frames.at(n - 1)
	fp := fr.fp
	pc := fr.pc
	regs := fr.registers(ag.stack)
	ag.sp = fr.top()
	if ret >= 0 {
		regs[ret] = r
	}
	return fp, pc, regs
}

// execDisposeOp executes OpUsing and OpDispose* instructions.
func (ag *agent) execDisposeOp(cx *ExecutionContext, fp *heap.FuncProto, i *bytecode.Instr, pc int, regs []heap.Value) (int, []heap.Value, bool) {
	if validateExec {
		ag.checkFramePC(pc)
	}
	switch i.Op {
	case bytecode.OpUsing:
		dc := cx.addDisposableOp(regs[i.B], regs[i.A], DisposeHint(i.C))
		regs = ag.reload(regs, ag.frameBase(), fp)
		regs[i.A] = dc
	case bytecode.OpDisposeBegin:
		beginDisposeOp(regs[i.A], regs[i.B], regs[i.C])
	case bytecode.OpDisposeStep:
		d := regs[i.B]
		regs[i.A] = heap.Undefined
		v, await := cx.disposeStepOp(d)
		regs = ag.reload(regs, ag.frameBase(), fp)
		if !await {
			return int(i.C), regs, false
		}
		regs[i.A] = v
	case bytecode.OpDisposeError:
		cx.disposeError(heap.ObjectExtState(heap.ValueRawObject(regs[i.A])).(*DisposeCapability), regs[i.B])
	case bytecode.OpDisposeEnd:
		if v, thrown := endDisposeOp(regs[i.A]); thrown {
			regs[i.A] = heap.Undefined
			ag.restoreException(v)
			return pc, regs, true
		}
		regs[i.A] = heap.Undefined
	}
	return pc, regs, false
}

// execDynamicScopeOp executes dynamic with/eval scope instructions.
func (ag *agent) execDynamicScopeOp(cx *ExecutionContext, fp *heap.FuncProto, i *bytecode.Instr, pc int, regs []heap.Value) []heap.Value {
	if validateExec {
		ag.checkFramePC(pc)
	}
	switch i.Op {
	case bytecode.OpWith:
		o := cx.ToObject(regs[i.A])
		cur := ag.frames.top()
		cur.pushScope(o)
	case bytecode.OpPopScope:
		cur := ag.frames.top()
		cur.leaveScopes(len(cur.scopes) - 1)
	case bytecode.OpResolveName:
		o := cx.findScope(ag.frames.top().cl, fp.Keys()[i.B], int(i.C))
		regs = ag.reload(regs, ag.frameBase(), fp)
		if o != nil {
			regs[i.A] = heap.RawObjectValue(o)
		} else {
			regs[i.A] = heap.Undefined
		}
	case bytecode.OpGetScoped:
		v := cx.getScoped(heap.ValueRawObject(regs[i.B]), fp.Keys()[i.C], i.Strict())
		regs = ag.reload(regs, ag.frameBase(), fp)
		regs[i.A] = v
	case bytecode.OpSetScoped:
		cx.setScoped(heap.ValueRawObject(regs[i.B]), fp.Keys()[i.C], regs[i.A], i.Strict())
		regs = ag.reload(regs, ag.frameBase(), fp)
	case bytecode.OpDeleteScoped:
		ok := cx.DeleteProp(heap.ValueRawObject(regs[i.B]), heap.NamedKey(fp.Keys()[i.C]))
		regs = ag.reload(regs, ag.frameBase(), fp)
		regs[i.A] = heap.Bool(ok)
	case bytecode.OpDeleteName:
		ok := cx.deleteName(fp.Keys()[i.B])
		regs = ag.reload(regs, ag.frameBase(), fp)
		regs[i.A] = heap.Bool(ok)
	case bytecode.OpCaptureScopes:
		heap.ObjectOwnFunction(heap.ValueRawObject(regs[i.A])).SetScopes(ag.openScopes(ag.frames.top().cl))
	case bytecode.OpEvalScope:
		cx.pushEvalScope()
	case bytecode.OpEvalEnv:
		ag.execEvalEnv(cx, fp, i, regs)
	case bytecode.OpScopeThis:
		regs[i.A] = scopeThis(regs[i.B])
	case bytecode.OpDeclareEvalVar:
		cx.declareEvalVar(ag.frames.top().cl, fp.Keys()[i.A], int(i.B), slices.Clip(regs), int(i.C))
		regs = ag.reload(regs, ag.frameBase(), fp)
	}
	return regs
}

// execClassDecorateImportOp executes class, decorator, and module import instructions.
func (ag *agent) execClassDecorateImportOp(cx *ExecutionContext, fp *heap.FuncProto, i *bytecode.Instr, pc int, regs []heap.Value) (int, []heap.Value) {
	if validateExec {
		ag.checkFramePC(pc)
	}
	switch i.Op {
	case bytecode.OpClass:
		parent := heap.Hole
		if i.C >= 0 {
			parent = regs[i.C]
		}
		proto := cx.setupClass(heap.ValueRawObject(regs[i.B]), parent)
		regs = ag.reload(regs, ag.frameBase(), fp)
		regs[i.A] = heap.RawObjectValue(proto)
	case bytecode.OpPrivateName:
		name := heap.NewPrivateName(heap.ObjectRawString(fp.Keys()[i.B]))
		if i.C != 0 {
			heap.ObjectFreezeLength(name)
		}
		regs[i.A] = heap.RawObjectValue(name)
	case bytecode.OpInitFields:
		if heap.ObjectFn(heap.ValueRawObject(regs[i.A])).HasFields() {
			cx.initFields(heap.ValueRawObject(regs[i.A]), regs[i.B])
			regs = ag.reload(regs, ag.frameBase(), fp)
		}
	case bytecode.OpAddField:
		pc++
		ag.frames.top().pc = pc
		cx.addClassElementOp(slices.Clip(regs), i, &fp.Code()[pc-1])
		regs = ag.reload(regs, ag.frameBase(), fp)
	case bytecode.OpAutoAccessor:
		cx.autoAccessorOp(slices.Clip(regs), i)
		regs = ag.reload(regs, ag.frameBase(), fp)
	case bytecode.OpImport, bytecode.OpImportMeta:
		v := cx.importOp(slices.Clip(regs), i)
		regs = ag.reload(regs, ag.frameBase(), fp)
		regs[i.A] = v
	case bytecode.OpDecorateBegin, bytecode.OpDecorateAdd, bytecode.OpDecorateClass, bytecode.OpDecorateElement, bytecode.OpDecorateApply, bytecode.OpDecorateFinish:
		if i.Op == bytecode.OpDecorateElement {
			// Past the OpExtra, which holds the Elem kind.
			pc++
			ag.frames.top().pc = pc
		}
		if v, ok := cx.decorateOp(slices.Clip(regs), i, &fp.Code()[pc-1]); ok {
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		} else {
			regs = ag.reload(regs, ag.frameBase(), fp)
		}
	}
	return pc, regs
}
