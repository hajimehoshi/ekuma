// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"slices"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// trySimpleNewWrapper runs the SimpleNewWrapper shortcut for c when all cache guards hold.
func (ag *agent) trySimpleNewWrapper(cx *ExecutionContext, fp, c *storage.FuncProto, callArgs []storage.Value) (storage.Value, bool) {
	nw := c.SimpleNewWrapper()
	gc := nw.Global()
	if gc.Holder() == nil || gc.Holder().Shape() != gc.Shape() {
		return storage.Value{}, false
	}
	gv := *gc.Ref()
	ctor := gv.RawObject()
	if ctor == nil || ctor.Fn() == nil || ctor.Fn().Code() == nil || !ctor.Fn().IsConstructor() || ctor.Fn().IsDerived() {
		return storage.Value{}, false
	}
	fnCode := ctor.Fn().Code()
	site := nw.Site()
	if ctor.Shape() != site.Shape() || site.Kind() != storage.CacheOwn {
		return storage.Value{}, false
	}
	proto := ctor.Raw().Slot(int(site.Slot()))
	if !proto.IsObject() {
		proto = storage.RawObjectValue(fnCode.Realm().Intrinsic(storage.IntrinsicObjectPrototype))
	}
	if proto.RawObject() != site.Holder() || site.Next() == nil || site.Next().Realm() != fnCode.Realm() {
		return storage.Value{}, false
	}
	shape := site.Next()
	if fnCode.Caches() == nil {
		fnCode.Prepare()
	}
	sc := fnCode.SimpleCtor()
	if sc == nil || ctor.Fn().HasFields() || fnCode.Realm() != fp.Realm() {
		return storage.Value{}, false
	}
	finalShape := sc.CachedOut()
	if sc.CachedRoot() != shape || sc.CachedEpoch() != ag.ProtoEpoch() {
		finalShape = storage.ResolveSimpleCtor(sc, shape, proto.RawObject(), ag.ProtoEpoch())
	}
	if finalShape == nil {
		return storage.Value{}, false
	}
	var ctorArgs []storage.Value
	var argBuf [8]storage.Value
	argc := len(callArgs)
	if nw.IdentityParams() && argc >= len(nw.Params()) {
		ctorArgs = callArgs[:len(nw.Params())]
	} else {
		if len(nw.Params()) <= len(argBuf) {
			ctorArgs = argBuf[:len(nw.Params())]
		} else {
			ctorArgs = make([]storage.Value, len(nw.Params()))
		}
		for idx, pIdx := range nw.Params() {
			if int(pIdx) < argc {
				ctorArgs[idx] = callArgs[int(pIdx)]
			} else {
				ctorArgs[idx] = storage.Undefined
			}
		}
	}
	inst := storage.NewSimpleInstance(finalShape, sc, ctorArgs)
	if validateExec {
		cx.checkSimpleNewWrapper(c, ctor, proto.RawObject(), fnCode, shape, finalShape, inst)
	}
	return storage.RawObjectValue(inst), true
}

// pushForwardCtorFrames pushes the outer forwarding constructor frame and inner target frame inline.
func (ag *agent) pushForwardCtorFrames(cx *ExecutionContext, fp, fnCode, tCode *storage.FuncProto, f, target *storage.Object, shape *storage.Shape, proto, applyFn *storage.Object, pc, b, argc int, ret int32) (*storage.FuncProto, int, []storage.Value, bool) {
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
	if end+stackHeadroom > len(ag.stack) || n+2 > cap(ag.frames) {
		return nil, 0, nil, false
	}
	if validateExec {
		cx.checkForwardCtor(fp, pc-2, fnCode, shape, proto, applyFn, target, nil, nil)
	}
	callThis := storage.RawObjectValue(storage.NewInstance(shape))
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
	if validateExec {
		poisonFrameRegs(ag.stack[tBase:], tCode)
	}
	ag.frames = ag.frames[:n+2]
	ag.framesHigh = max(ag.framesHigh, n+2)
	outerFr := &ag.frames[n]
	outerFr.fp, outerFr.cl, outerFr.this = fnCode, f, callThis
	// Resume right after OpApplyFwd (code[3]) + OpExtra (code[4]) so stack traces point at the apply call.
	outerFr.pc, outerFr.base, outerFr.ret, outerFr.isNew, outerFr.newTarget, outerFr.plainReturn, outerFr.argc, outerFr.extraBase = 5, outerBase, ret, true, f, fnCode.PlainReturn(), argc, outerExtraBase
	if fnCode.ThisReg() >= 0 {
		ag.stack[outerBase+int(fnCode.ThisReg())] = callThis
	}
	innerFr := &ag.frames[n+1]
	innerFr.fp, innerFr.cl, innerFr.this = tCode, target, callThis
	innerFr.pc, innerFr.base, innerFr.ret, innerFr.isNew, innerFr.newTarget, innerFr.plainReturn, innerFr.argc, innerFr.extraBase = 0, tBase, int32(fnCode.Nregs()), false, nil, tCode.PlainReturn(), argc, tExtraBase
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
func (ag *agent) pushInlineNewFrame(fnCode *storage.FuncProto, f *storage.Object, callThis storage.Value, pc, b, argc int, ret int32, isNew bool) (*storage.FuncProto, int, []storage.Value, bool) {
	n := len(ag.frames)
	base := ag.frames[n-1].base + b + 2
	if argc > fnCode.Nparams() && fnCode.NeedsExtra() {
		base += argc
	}
	end := base + fnCode.Nregs() + 1
	if end+stackHeadroom > len(ag.stack) || n >= cap(ag.frames) {
		return nil, 0, nil, false
	}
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
	if validateExec {
		poisonFrameRegs(ag.stack[base:], fnCode)
	}
	ag.frames = ag.frames[:n+1]
	ag.framesHigh = max(ag.framesHigh, n+1)
	fr := &ag.frames[n]
	fr.fp, fr.cl, fr.this = fnCode, f, callThis
	plainReturn := isNew && fnCode.PlainReturn()
	fr.pc, fr.base, fr.ret, fr.isNew, fr.newTarget, fr.plainReturn, fr.argc, fr.extraBase = 0, base, ret, isNew, f, plainReturn, argc, extraBase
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

// popFrameToCaller restores the caller frame at index n-1 and stores r into ret.
func (ag *agent) popFrameToCaller(n int, ret int32, r storage.Value) (*storage.FuncProto, int, []storage.Value) {
	fr := &ag.frames[n-1]
	fp := fr.fp
	pc := fr.pc
	regs := fr.registers(ag.stack)
	ag.sp = fr.top()
	regs[ret] = r
	return fp, pc, regs
}

// execDisposeOp executes OpUsing and OpDispose* instructions.
func (ag *agent) execDisposeOp(cx *ExecutionContext, fp *storage.FuncProto, i *bytecode.Instr, pc int, regs []storage.Value) (int, []storage.Value, bool) {
	switch i.Op {
	case bytecode.OpUsing:
		ag.frames[len(ag.frames)-1].pc = pc
		dc := cx.addDisposableOp(regs[i.B], regs[i.A], DisposeHint(i.C))
		regs = ag.reload(regs, ag.frameBase(), fp)
		regs[i.A] = dc
	case bytecode.OpDisposeBegin:
		beginDisposeOp(regs[i.A], regs[i.B], regs[i.C])
	case bytecode.OpDisposeStep:
		ag.frames[len(ag.frames)-1].pc = pc
		v, await := cx.disposeStepOp(regs[i.B])
		regs = ag.reload(regs, ag.frameBase(), fp)
		if !await {
			return int(i.C), regs, false
		}
		regs[i.A] = v
	case bytecode.OpDisposeError:
		ag.frames[len(ag.frames)-1].pc = pc
		cx.disposeError(regs[i.A].RawObject().ExtState().(*DisposeCapability), regs[i.B])
	case bytecode.OpDisposeEnd:
		if v, thrown := endDisposeOp(regs[i.A]); thrown {
			regs[i.A] = storage.Undefined
			ag.restoreException(v)
			return pc, regs, true
		}
		regs[i.A] = storage.Undefined
	}
	return pc, regs, false
}

// execDynamicScopeOp executes dynamic with/eval scope instructions.
func (ag *agent) execDynamicScopeOp(cx *ExecutionContext, fp *storage.FuncProto, i *bytecode.Instr, pc int, regs []storage.Value) []storage.Value {
	switch i.Op {
	case bytecode.OpWith:
		ag.frames[len(ag.frames)-1].pc = pc
		o := cx.ToObject(regs[i.A])
		cur := &ag.frames[len(ag.frames)-1]
		cur.pushScope(o)
	case bytecode.OpPopScope:
		cur := &ag.frames[len(ag.frames)-1]
		cur.leaveScopes(len(cur.scopes) - 1)
	case bytecode.OpResolveName:
		ag.frames[len(ag.frames)-1].pc = pc
		o := cx.findScope(ag.frames[len(ag.frames)-1].cl, fp.Keys()[i.B], int(i.C))
		regs = ag.reload(regs, ag.frameBase(), fp)
		if o != nil {
			regs[i.A] = storage.RawObjectValue(o)
		} else {
			regs[i.A] = storage.Undefined
		}
	case bytecode.OpGetScoped:
		ag.frames[len(ag.frames)-1].pc = pc
		v := cx.getScoped(regs[i.B].RawObject(), fp.Keys()[i.C], i.Strict())
		regs = ag.reload(regs, ag.frameBase(), fp)
		regs[i.A] = v
	case bytecode.OpSetScoped:
		ag.frames[len(ag.frames)-1].pc = pc
		cx.setScoped(regs[i.B].RawObject(), fp.Keys()[i.C], regs[i.A], i.Strict())
		regs = ag.reload(regs, ag.frameBase(), fp)
	case bytecode.OpDeleteScoped:
		ag.frames[len(ag.frames)-1].pc = pc
		ok := cx.DeleteProp(regs[i.B].RawObject(), storage.NamedKey(fp.Keys()[i.C]))
		regs = ag.reload(regs, ag.frameBase(), fp)
		regs[i.A] = storage.Bool(ok)
	case bytecode.OpDeleteName:
		ag.frames[len(ag.frames)-1].pc = pc
		ok := cx.deleteName(fp.Keys()[i.B])
		regs = ag.reload(regs, ag.frameBase(), fp)
		regs[i.A] = storage.Bool(ok)
	case bytecode.OpCaptureScopes:
		regs[i.A].RawObject().OwnFunction().SetScopes(ag.openScopes(ag.frames[len(ag.frames)-1].cl))
	case bytecode.OpEvalScope:
		cx.pushEvalScope()
	case bytecode.OpScopeThis:
		regs[i.A] = scopeThis(regs[i.B])
	case bytecode.OpDeclareEvalVar:
		ag.frames[len(ag.frames)-1].pc = pc
		cx.declareEvalVar(ag.frames[len(ag.frames)-1].cl, fp.Keys()[i.A], int(i.B), slices.Clip(regs), int(i.C))
	}
	return regs
}

// execClassDecorateImportOp executes class, decorator, and module import instructions.
func (ag *agent) execClassDecorateImportOp(cx *ExecutionContext, fp *storage.FuncProto, i *bytecode.Instr, pc int, regs []storage.Value) (int, []storage.Value) {
	switch i.Op {
	case bytecode.OpClass:
		ag.frames[len(ag.frames)-1].pc = pc
		parent := storage.Hole
		if i.C >= 0 {
			parent = regs[i.C]
		}
		proto := cx.setupClass(regs[i.B].RawObject(), parent)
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
			cx.initFields(regs[i.A].RawObject(), regs[i.B])
			regs = ag.reload(regs, ag.frameBase(), fp)
		}
	case bytecode.OpAddField:
		ag.frames[len(ag.frames)-1].pc = pc + 1
		pc++
		cx.addClassElementOp(slices.Clip(regs), i, &fp.Code()[pc-1])
		regs = ag.reload(regs, ag.frameBase(), fp)
	case bytecode.OpAutoAccessor:
		ag.frames[len(ag.frames)-1].pc = pc
		cx.autoAccessorOp(slices.Clip(regs), i)
	case bytecode.OpImport, bytecode.OpImportMeta:
		ag.frames[len(ag.frames)-1].pc = pc
		v := cx.importOp(slices.Clip(regs), i)
		regs = ag.reload(regs, ag.frameBase(), fp)
		regs[i.A] = v
	case bytecode.OpDecorateBegin, bytecode.OpDecorateAdd, bytecode.OpDecorateClass, bytecode.OpDecorateElement, bytecode.OpDecorateApply, bytecode.OpDecorateFinish:
		if i.Op == bytecode.OpDecorateElement {
			// Past the OpExtra, which holds the Elem kind.
			pc++
		}
		ag.frames[len(ag.frames)-1].pc = pc
		if v, ok := cx.decorateOp(slices.Clip(regs), i, &fp.Code()[pc-1]); ok {
			regs = ag.reload(regs, ag.frameBase(), fp)
			regs[i.A] = v
		} else {
			regs = ag.reload(regs, ag.frameBase(), fp)
		}
	}
	return pc, regs
}
