// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"math"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/runtime/quiet"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const (
	execTierDefault uint8 = iota
	execTierQuiet
	execTierSlow
)

type tierAction uint8

const (
	tierRunSlow tierAction = iota
	tierEnterFast
)

// retCompoundAdd is a sentinel frame.ret value for a getter call started by OpAddProp,
// OpAddIndexInt, or OpAddIndex. Returning into it completes the addition and property store
// for the caller instruction at pc - 1.
const retCompoundAdd int32 = -1

// exec is the interpreter loop. See run.
func (ag *agent) exec(stop int) (result heap.Value, status execStatus) {
	defer func() {
		if validateExec {
			ag.clearQuietCheck()
		}
		if r := recover(); r != nil {
			if r != any(errThrow) {
				panic(r)
			}
			if ag.frames.len() > stop {
				ag.sp = ag.frames.top().top()
			}
			status = execPanic
		}
	}()

	fr := ag.frames.top()
	fp := fr.fp
	pc := fr.pc
	// The active context is that of the running frame wherever exec reads it. runFrame installs it.
	if validateExec {
		ag.enterChecks()
	}
	regs := fr.registers(ag.stack)
	enterQuiet := false

	for {
		fp.SyncSpaceEpoch(&ag.space)
		if enterQuiet {
			enterQuiet = false
			if ag.execTier != execTierSlow {
				var action tierAction
				pc, action = ag.execQuiet(ag.active, fp, pc, regs)
				fp.SyncSpaceEpoch(&ag.space)
				if action == tierEnterFast {
					fp, pc, regs = ag.execFast(stop, fp, pc, regs)
				} else if validateExec {
					ag.checkStep(fp, pc, slices.Clip(regs))
				}
			} else if validateExec {
				ag.checkStep(fp, pc, slices.Clip(regs))
			}
		} else {
			switch ag.execTier {
			case execTierDefault:
				fp, pc, regs = ag.execFast(stop, fp, pc, regs)
			case execTierQuiet:
				pc, _ = ag.execQuiet(ag.active, fp, pc, regs)
				fp.SyncSpaceEpoch(&ag.space)
				if validateExec {
					ag.checkStep(fp, pc, slices.Clip(regs))
				}
			default:
				if validateExec {
					ag.checkStep(fp, pc, slices.Clip(regs))
				}
			}
		}
		i := &fp.Code()[pc]
		pc++
		curFr := ag.frames.top()
		curFr.pc = pc

		// The state of a call in preparation, shared by every instruction that ends in a call.
		var (
			f              *heap.Object
			callThis       heap.Value
			firstArgReg    int
			argBase        int
			argc           int
			ret            int32
			isNew          bool
			newTarget      *heap.Object
			methodDeclined bool
		)

		// Slow property operations take their operands by value across reentry.
		var receiver, key, rhs, compoundOld heap.Value
		var setter, name *heap.Object
		var site *heap.PropCache

		// Every instruction that the fast paths above leave, in full.
		switch i.Op {
		case bytecode.OpLoadK:
			regs[i.A] = fp.Consts()[i.B]
		case bytecode.OpLoadInt:
			heap.SetNumber(&regs[i.A], float64(i.B))
		case bytecode.OpLoadUndef:
			regs[i.A] = heap.Undefined
		case bytecode.OpLoadNull:
			regs[i.A] = heap.Null
		case bytecode.OpLoadTrue:
			regs[i.A] = heap.True
		case bytecode.OpLoadFalse:
			regs[i.A] = heap.False
		case bytecode.OpLoadTDZ:
			regs[i.A] = tdz
		case bytecode.OpMove:
			regs[i.A] = regs[i.B]
		case bytecode.OpSeal:
			if o := heap.ValueRawObject(regs[i.A]); o != nil && (heap.ObjectKind(o) == heap.KindString || heap.ObjectKind(o) == heap.KindBigInt) && heap.ObjectIsExclusive(o) {
				heap.ObjectShare(o)
			}
		case bytecode.OpGetUpval:
			regs[i.A] = heap.ObjectFn(curFr.cl).Upvals()[i.B].Get()
		case bytecode.OpSetUpval:
			heap.ObjectFn(curFr.cl).Upvals()[i.B].Set(regs[i.A])
		case bytecode.OpGetUpvalChecked:
			v := heap.ObjectFn(curFr.cl).Upvals()[i.B].Get()
			if heap.ValueRawObject(v) == tdzObject {
				ag.active.throwTDZ(fp.Keys()[i.C])
			}
			regs[i.A] = v
		case bytecode.OpIncUpval, bytecode.OpDecUpval:
			u := heap.ObjectFn(curFr.cl).Upvals()[i.A]
			x := u.Get()
			if heap.ValueRawObject(x) == tdzObject {
				ag.active.throwTDZ(fp.Keys()[i.B])
			}
			d := int64(1)
			if i.Op == bytecode.OpDecUpval {
				d = -1
			}
			v := ag.active.step(x, d)
			regs = ag.reload(regs, curFr.base, fp)
			// Coercion can move the stack and repoint the upvalue.
			u.Set(v)
		case bytecode.OpCheckTDZ:
			if heap.ValueRawObject(regs[i.A]) == tdzObject {
				ag.active.throwTDZ(fp.Keys()[i.B])
			}
		case bytecode.OpThrowConstAssign:
			ag.active.ThrowTypeError("assignment to constant variable '" + wtf8.DisplayUTF8(heap.ObjectRawString(fp.Keys()[i.A])) + "'")
		case bytecode.OpThrowError:
			// Error text is an interned constant.
			ag.active.throwError(thrownErrorKinds[i.A], wtf8.DisplayUTF8(heap.ObjectRawString(heap.ValueRawObject(fp.Consts()[i.B]))))

		case bytecode.OpGetGlobal, bytecode.OpGetGlobalOrUndef:
			goto readProperty
		case bytecode.OpSetGlobal, bytecode.OpPutGlobal:
			rhs = regs[i.A]
			goto writeProperty
		case bytecode.OpCopyPropToGlobal, bytecode.OpResolveGlobal:
			goto readProperty
		case bytecode.OpDeclareGlobalVar:
			var fn heap.Value
			if i.C >= 0 {
				fn = regs[i.C]
			}
			ag.active.declareGlobalVar(fp.Keys()[i.A], int(i.B), fn)
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpDeclareGlobalLex:
			ag.active.declareGlobalLex(fp.Keys()[i.A], i.B != 0)
		case bytecode.OpInitGlobalLex:
			ag.active.initGlobalLex(fp.Keys()[i.B], regs[i.A])
		case bytecode.OpCheckGlobalDecl:
			ag.active.checkGlobalDecl(fp.Keys()[i.A], int(i.B))
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpDeclareAnnexB:
			ok := ag.active.declareGlobalAnnexB(fp.Keys()[i.B], int(i.C))
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.Bool(ok)

		case bytecode.OpCloseUpvals:
			ag.closeFrameUpvals(curFr, int(i.A))
		case bytecode.OpClosure:
			p := fp.Protos()[i.B]
			o, copies := heap.NewClosure(p)
			fn := heap.ObjectFn(o)
			heap.ObjectRaw(o).SetShape(heap.RealmFunctionShape(&ag.active.realm.realmPart))
			if p.IsGenerator() || p.IsAsync() {
				heap.ObjectRaw(o).SetShape(heap.RealmFunctionShapeFor(ag.active.realmPart, ag.active.contextOf(p.Realm()).Intrinsic(p.ClosurePrototypeIntrinsic())))
			}
			if !p.IsDefaultConstructor() && scriptOrModuleOf(p) == ag.active.realm.referrer {
				if ref := ag.active.activeScriptOrModule(); ref != nil && ref != ag.active.realm.referrer {
					fn = heap.ObjectOwnFunction(o)
					fn.SetScript(ref, ref.realmPart())
				}
			}
			fnUpvals := fn.Upvals()
			const batchCaptureThreshold = 16
			if len(p.Upvals) <= batchCaptureThreshold {
				//ekuma:bounded-loop bounded by batchCaptureThreshold (16)
				for j, d := range p.Upvals {
					switch {
					case !d.Local:
						fnUpvals[j] = heap.ObjectFn(curFr.cl).Upvals()[d.Index]
					case d.ByValue:
						u := &copies[0]
						copies = copies[1:]
						u.InitClosed(regs[d.Index])
						fnUpvals[j] = u
					default:
						fnUpvals[j] = ag.captureRegister(curFr, int(d.Index))
					}
				}
			} else {
				ag.fillClosureUpvals(curFr, regs, p.Upvals, fnUpvals, copies)
			}
			regs[i.A] = heap.RawObjectValue(o)

		case bytecode.OpLoadThis:
			regs[i.A] = curFr.this
		case bytecode.OpLoadThisSloppy:
			t := curFr.this
			if !t.IsObject() {
				if t.IsNullish() {
					t = heap.RawObjectValue(heap.RealmGlobalThis(&ag.active.realm.realmPart))
				} else {
					t = heap.RawObjectValue(ag.active.ToObject(t))
				}
			}
			regs[i.A] = t
		case bytecode.OpLoadCallee:
			regs[i.A] = heap.RawObjectValue(curFr.cl)
		case bytecode.OpLoadNewTarget:
			if nt := curFr.newTarget; nt != nil {
				regs[i.A] = heap.RawObjectValue(nt)
			} else {
				regs[i.A] = heap.Undefined
			}
		case bytecode.OpLoadHome:
			h := heap.ObjectFn(curFr.cl).Home()
			checkHomeObject(h)
			if h != nil {
				regs[i.A] = heap.RawObjectValue(h)
			} else {
				regs[i.A] = heap.Undefined
			}
		case bytecode.OpArguments:
			regs[i.A] = heap.RawObjectValue(ag.active.newArguments(curFr, i.B != 0))
			if i.Flags&bytecode.FlagClearExtra != 0 && curFr.gen != nil {
				curFr.gen.extra = nil
			}
		case bytecode.OpRestArgs:
			var rest *heap.Object
			if int(i.B) < curFr.argc {
				rest = ag.active.restArray(curFr, int(i.B))
			} else {
				rest = ag.active.NewArray(nil)
			}
			if curFr.gen != nil {
				curFr.gen.extra = nil
			}
			regs[i.A] = heap.RawObjectValue(rest)
		case bytecode.OpGetArgsLength, bytecode.OpGetArgsIndex, bytecode.OpGetArgsIndexInt:
			receiver = regs[i.B]
			if receiver.IsUndefined() {
				if i.Op == bytecode.OpGetArgsLength {
					heap.SetNumber(&regs[i.A], float64(curFr.argc))
					continue
				}
				// A prototype getter must see the arguments object shared by later reads.
				receiver = ag.active.forwardedArguments(i.B)
				fp.SyncSpaceEpoch(&ag.space)
			}
			switch i.Op {
			case bytecode.OpGetArgsLength:
				name, site = ag.Key(heap.KeyLength), &fp.Caches()[i.C]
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
			o := heap.ValueRawObject(v)
			if v.IsNumber() {
				// getNamed starts at Number.prototype for a number. Its own slot
				// stays valid for its shape, and the method receives v as this.
				o = heap.RealmIntrinsic(&ag.active.realm.realmPart, heap.IntrinsicNumberPrototype)
				if e := c.EntryAt(heap.ObjectShape(o), heap.SpaceProtoEpoch(&ag.space)); e != nil && (e.Kind() == heap.CacheOwn || e.Kind() == heap.CacheOwnNum) {
					if validateExec {
						ag.active.checkEntryRead(fp, pc-1, v, o, fp.Keys()[i.C], e)
					}
					regs[i.A] = heap.ObjectSlot(o, int(e.Slot()))
					continue
				}
			}
			if o != nil {
				if e := c.EntryAt(heap.ObjectShape(o), heap.SpaceProtoEpoch(&ag.space)); e != nil {
					if e.Kind() == heap.CacheGetter {
						if validateExec {
							ag.active.checkGetterHit(fp, pc-1, v, fp.Keys()[i.C], e.Getter())
						}
						f, callThis, argc, ret = e.Getter(), v, 0, i.A
						goto callAbove
					}
					if e.Kind() == heap.CacheOwnGetter {
						if validateExec {
							ag.active.checkOwnGetterHit(fp, pc-1, v, fp.Keys()[i.C], o, e.Slot())
						}
						g := heap.ObjectAccessorAt(o, e.Slot()).Getter()
						if g == nil {
							regs[i.A] = heap.Undefined
							continue
						}
						f, callThis, argc, ret = g, v, 0, i.A
						goto callAbove
					}
				}
			}
			receiver, name, site = v, fp.Keys()[i.C], c
			goto readProperty
		case bytecode.OpSetProp, bytecode.OpSetLength:
			v := regs[i.A]
			c := &fp.Caches()[i.B]
			if o := heap.ValueRawObject(v); o != nil {
				if e := c.EntryAt(heap.ObjectShape(o), heap.SpaceProtoEpoch(&ag.space)); e != nil {
					switch e.Kind() {
					case heap.CacheAdd:
						if heap.ObjectHasProperties(o) && !heap.ObjectIsProto(o) {
							if validateExec {
								ag.active.checkAddHit(fp, pc-1, o, fp.Keys()[i.B], e.AddedShape())
							}
							e.AddTo(o, regs[i.C])
							continue
						}
					case heap.CacheSetter:
						if validateExec {
							ag.active.checkSetterHit(fp, pc-1, v, fp.Keys()[i.B], e.Setter())
						}
						setter, receiver, rhs = e.Setter(), v, regs[i.C]
						goto writeProperty
					}
				}
				// A store to the length of a plain array of a number that is a length no
				// greater than the current one runs no code, but a long truncation polls.
				// The kind turns most other receivers away with one load.
				if heap.ObjectKind(o) == heap.KindArray && heap.ObjectShape(o) == heap.RealmArrayShape(&ag.active.realm.realmPart) && fp.Keys()[i.B] == ag.Key(heap.KeyLength) {
					// NaN fails the comparison.
					if k := regs[i.C]; k.IsNumber() && k.Number() >= 0 && k.Number() <= float64(heap.ObjectLength(o)) && float64(uint32(k.Number())) == k.Number() {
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
				n := float64(heap.RealmStringLength(ag.active.realmPart, v))
				if validateExec {
					ag.active.checkLengthHit(fp, pc-1, v, n)
				}
				heap.SetNumber(&regs[i.A], n)
				enterQuiet = true
				continue
			}
			receiver, name, site = v, ag.Key(heap.KeyLength), &fp.Caches()[i.C]
			goto readProperty
		case bytecode.OpGetIndex:
			receiver, key = regs[i.B], regs[i.C]
			goto readProperty
		case bytecode.OpGetIndexInt:
			receiver = regs[i.B]
			goto readProperty
		case bytecode.OpSetIndex, bytecode.OpSetIndexInt:
			v, k := regs[i.A], heap.Value{}
			if i.Op == bytecode.OpSetIndex {
				k = regs[i.B]
			} else {
				k = heap.Number(float64(i.B))
			}
			if o := heap.ValueRawObject(v); o != nil && k.IsNumber() {
				if j := int(k.Number()); j == heap.ObjectElemCount(o) && float64(j) == k.Number() && heap.ObjectAllowsDirectElementChanges(o) {
					if heap.ObjectKind(o) == heap.KindArray && uint32(j) == heap.ObjectLength(o) && heap.ObjectShape(o) == heap.RealmArrayShape(&ag.active.realm.realmPart) && heap.RealmArrayProtoPlain(ag.active.realmPart) {
						// Appending to a plain array, as in the first switch.
						if validateExec {
							ag.active.checkAppend(o)
						}
						// The elements may not fit in boxed heap.
						if heap.ObjectAppendElem(o, regs[i.C]) {
							heap.ObjectRaw(o).SetLength(heap.ObjectLength(o) + 1)
							continue
						}
					}
					if heap.ObjectKind(o) == heap.KindObject && heap.ObjectClass(o) == heap.ClassObject && uint(j) <= heap.MaxArrayIndex && heap.RealmNewObjectElementsPlain(ag.active.realmPart, o) {
						if validateExec {
							ag.active.checkObjectAppend(o)
						}
						if heap.ObjectAppendElem(o, regs[i.C]) {
							continue
						}
					}
				}
			}
			receiver, key, rhs = v, k, regs[i.C]
			goto writeProperty
		case bytecode.OpCall1:
			argBase = curFr.top()
			if !ag.hasStack(argBase + 1) {
				ag.growStack(argBase + 1)
			}
			if argBase+1 > ag.stackHigh {
				ag.stackHigh = argBase + 1
			}
			regs = ag.reload(regs, curFr.base, fp)
			ag.stack[argBase] = regs[i.C]
			f, callThis, argc, ret, isNew, newTarget = heap.ValueRawObject(regs[i.B]), heap.Value{}, 1, i.A, false, nil
			goto call
		case bytecode.OpCallGlobal1:
			cacheIdx := fp.Code()[pc].A
			pc++
			curFr.pc = pc
			val := ag.active.getGlobal(fp.Keys()[i.B], &fp.Globals()[cacheIdx], false, i.Strict())
			argBase = curFr.top()
			if !ag.hasStack(argBase + 1) {
				ag.growStack(argBase + 1)
			}
			if argBase+1 > ag.stackHigh {
				ag.stackHigh = argBase + 1
			}
			regs = ag.reload(regs, curFr.base, fp)
			ag.stack[argBase] = regs[i.C]
			f, callThis, argc, ret, isNew, newTarget = heap.ValueRawObject(val), heap.Value{}, 1, i.A, false, nil
			goto call
		case bytecode.OpAddProp:
			base := curFr.base
			v, name := regs[i.A], fp.Keys()[i.B]
			old, getter := ag.active.getNamed(v, name, nil)
			regs = ag.reload(regs, base, fp)
			if getter != nil {
				f, callThis, argc, ret = getter, v, 0, retCompoundAdd
				goto callAbove
			}
			compoundOld = old
			goto finishCompoundAdd
		case bytecode.OpAddIndexInt:
			base := curFr.base
			v := regs[i.A]
			old, getter := ag.active.getIndex(v, uint32(i.B))
			regs = ag.reload(regs, base, fp)
			if getter != nil {
				f, callThis, argc, ret = getter, v, 0, retCompoundAdd
				goto callAbove
			}
			compoundOld = old
			goto finishCompoundAdd
		case bytecode.OpAddIndex:
			base := curFr.base
			v, k := regs[i.A], regs[i.B]
			old, getter := ag.active.getValue(v, k)
			regs = ag.reload(regs, base, fp)
			if getter != nil {
				f, callThis, argc, ret = getter, v, 0, retCompoundAdd
				goto callAbove
			}
			compoundOld = old
			goto finishCompoundAdd
		case bytecode.OpSuperBase:
			v := ag.active.superBase(regs[i.B])
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpGetSuper:
			ext := fp.Code()[pc]
			pc++
			curFr.pc = pc
			if ext.B == 0 {
				base := ag.active.superBase(regs[ext.A])
				regs = ag.reload(regs, curFr.base, fp)
				v, _ := ag.active.getSuper(base, regs[i.C], regs[i.B])
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.A] = v
				continue
			}
			v, key := ag.active.getSuper(regs[ext.A], regs[i.C], regs[i.B])
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.C] = ag.active.KeyValue(key)
			regs[i.A] = v
		case bytecode.OpSetSuper:
			superBase := regs[fp.Code()[pc].A]
			pc++
			curFr.pc = pc
			ag.active.setSuper(superBase, regs[i.B], regs[i.C], regs[i.A], i.Strict())
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpDeleteProp:
			v := ag.active.deleteValue(regs[i.B], regs[i.C], i.Strict())
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
			enterQuiet = true
		case bytecode.OpIn:
			o := regs[i.B]
			if !o.IsObject() {
				ag.active.ThrowTypeError("cannot use 'in' operator to search for a key in a non-object")
			}
			var r bool
			if k := ag.active.QueryKey(regs[i.C]); k.Missing() {
				r = ag.active.queryMissing(heap.ValueRawObject(o), k)
			} else {
				r = ag.active.HasProperty(heap.ValueRawObject(o), heap.PropKey(k))
			}
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.Bool(r)
		case bytecode.OpInstanceof:
			site := &fp.Caches()[fp.Code()[pc].A]
			pc++
			curFr.pc = pc
			r := ag.active.instanceOf(regs[i.B], regs[i.C], site)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.Bool(r)
		case bytecode.OpInstanceofGlobal:
			extra := fp.Code()[pc]
			pc++
			curFr.pc = pc
			rhs := ag.active.getGlobal(fp.Keys()[i.C], &fp.Globals()[extra.B], false, i.Strict())
			regs = ag.reload(regs, curFr.base, fp)
			fp.SyncSpaceEpoch(&ag.space)
			r := ag.active.instanceOf(regs[i.B], rhs, &fp.Caches()[extra.A])
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.Bool(r)
		case bytecode.OpHasPrivate:
			o := regs[i.B]
			if !o.IsObject() {
				ag.active.ThrowTypeError("cannot use 'in' operator to search for a private field in a non-object")
			}
			regs[i.A] = heap.Bool(ag.active.hasPrivate(heap.ValueRawObject(o), heap.ValueRawObject(regs[i.C])))
		case bytecode.OpGetPrivate:
			v := regs[i.B]
			val, getter := ag.active.lookupPrivate(v, heap.ValueRawObject(regs[i.C]))
			if getter != nil {
				f, callThis, argc, ret = getter, v, 0, i.A
				goto callAbove
			}
			regs[i.A] = val
		case bytecode.OpSetPrivate:
			v := regs[i.A]
			if setter := ag.active.setPrivate(v, heap.ValueRawObject(regs[i.B]), regs[i.C]); setter != nil {
				val := regs[i.C]
				argBase = curFr.top()
				if !ag.hasStack(argBase + 1) {
					ag.growStack(argBase + 1)
				}
				ag.stack[argBase] = val
				regs = ag.reload(regs, curFr.base, fp)
				f, callThis, argc, ret, isNew, newTarget = setter, v, 1, int32(fp.Nregs()), false, nil
				goto call
			}
		case bytecode.OpToPropertyKey:
			v := regs[i.B]
			// The read and the write of a compound assignment convert an index alike.
			if !v.IsUndefined() && (heap.ObjectKind(heap.ValueRawObject(v)) == heap.KindString || heap.ObjectKind(heap.ValueRawObject(v)) == heap.KindSymbol) || v.IsNumber() && i.C >= 0 && float64(uint32(v.Number())) == v.Number() {
				regs[i.A] = v
				continue
			}
			if i.C >= 0 {
				if b := regs[i.C]; b.IsNullish() {
					ag.active.ThrowTypeError("cannot read properties of " + ag.DisplayString(b) + " (reading '" + ag.DisplayString(v) + "')")
				}
			}
			k := ag.active.KeyValue(ag.active.ToPropertyKey(v))
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = k

		case bytecode.OpAdd:
			x, y := regs[i.B], regs[i.C]
			if v, ok := ag.active.concatPrimitive(x, y, pc); ok {
				regs[i.A] = v
				enterQuiet = true
				continue
			}
			if x.IsBigInt() && y.IsBigInt() {
				regs[i.A] = ag.active.addSubBigInts(x, y, false, i.Accumulate())
				if i.Accumulate() {
					enterQuiet = true
				}
				continue
			}
			v := ag.active.addValues(x, y)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpAppend:
			x, y := regs[i.A], regs[i.B]
			if !x.IsUndefined() && !y.IsUndefined() && heap.ObjectKind(heap.ValueRawObject(x)) == heap.KindString && heap.ObjectKind(heap.ValueRawObject(y)) == heap.KindString {
				if heap.ObjectIsExclusive(heap.ValueRawObject(x)) {
					// A string that grows in place stays in the register.
					if ag.active.appendInPlace(x, y) {
						continue
					}
				}
				regs[i.A] = ag.active.appendString(x, y)
				continue
			}
			v := ag.active.addValues(x, y)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpAppendK:
			x, y := regs[i.A], fp.Consts()[i.B]
			if !x.IsUndefined() && heap.ObjectKind(heap.ValueRawObject(x)) == heap.KindString {
				if heap.ObjectIsExclusive(heap.ValueRawObject(x)) {
					// A string that grows in place stays in the register.
					if ag.active.appendInPlace(x, y) {
						continue
					}
				}
				regs[i.A] = ag.active.appendString(x, y)
				continue
			}
			v := ag.active.addValues(x, y)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpPrepend:
			x, y := regs[i.A], regs[i.B]
			if x.IsString() && y.IsString() {
				if heap.ObjectIsExclusive(heap.ValueRawObject(x)) && ag.active.prependInPlace(x, y) {
					continue
				}
				regs[i.A] = ag.active.prependString(x, y)
				continue
			}
			v := ag.active.addValues(y, x)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpPrependK:
			x, y := regs[i.A], fp.Consts()[i.B]
			switch {
			case x.IsString():
				if i.C != 0 {
					regs[i.A] = ag.active.Concat(y, x)
					enterQuiet = true
					continue
				}
				if heap.ObjectIsExclusive(heap.ValueRawObject(x)) && ag.active.prependInPlace(x, y) {
					continue
				}
				regs[i.A] = ag.active.prependString(x, y)
				continue
			case x.IsNumber() && y.StringByteLength() == 0:
				v := ag.active.toStringValue(x)
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.A] = v
				enterQuiet = true
				continue
			default:
				v := ag.active.addValues(y, x)
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.A] = v
			}
		case bytecode.OpConcatK:
			x, suffix := regs[i.B], fp.Consts()[i.C]
			switch {
			case x.IsString():
				regs[i.A] = ag.active.Concat(x, suffix)
			case x.IsNumber() && suffix.StringByteLength() == 0:
				v := ag.active.toStringValue(x)
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.A] = v
			default:
				v := ag.active.addValues(x, suffix)
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.A] = v
				continue
			}
			enterQuiet = true
		case bytecode.OpMod:
			if x, y := regs[i.B], regs[i.C]; x.IsNumber() && y.IsNumber() {
				regs[i.A] = heap.Number(math.Mod(x.Number(), y.Number()))
				continue
			} else if heap.ValueIsBigInt64(x) && heap.ValueIsBigInt64(y) && heap.SpaceMaxBigIntResultBits(&ag.space) >= heap.MaxBigInt64Bits {
				if r, ok := heap.ArithBigInt64(heap.BigIntMod, heap.ValueBigInt64Value(x), heap.ValueBigInt64Value(y)); ok {
					regs[i.A] = r
					enterQuiet = true
					continue
				}
			}
			goto arith
		case bytecode.OpSub:
			x, y := regs[i.B], regs[i.C]
			if x.IsBigInt() && y.IsBigInt() {
				regs[i.A] = ag.active.subBigInts(x, y)
				continue
			}
			if (x.IsNumber() || x.IsString()) && (y.IsNumber() || y.IsString()) {
				a := x.Number()
				if !x.IsNumber() {
					a = stringToNumberFast(ag.active, x)
				}
				b := y.Number()
				if !y.IsNumber() {
					b = stringToNumberFast(ag.active, y)
				}
				heap.SetNumber(&regs[i.A], a-b)
				enterQuiet = true
				continue
			}
			goto arith
		case bytecode.OpMul:
			x, y := regs[i.B], regs[i.C]
			if x.IsBigInt() && y.IsBigInt() {
				regs[i.A] = ag.active.mulBigInts(x, y)
				continue
			}
			goto arith
		case bytecode.OpMulAddAcc:
			if regs[i.B].IsBigInt() && regs[i.C].IsBigInt() && regs[i.A].IsBigInt() {
				if ag.active.tryMulAddBigInts(regs, i.A, i.B, i.C, i.A, pc, i.Accumulate()) {
					if i.Accumulate() {
						enterQuiet = true
					}
					continue
				}
			}
			lhs := regs[i.A]
			prod := ag.active.arith(bytecode.OpMul, regs[i.B], regs[i.C])
			regs = ag.reload(regs, curFr.base, fp)
			res := ag.active.addValues(lhs, prod)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = res
		case bytecode.OpMulAdd:
			ex := fp.Code()[pc]
			pc++
			if regs[i.B].IsBigInt() && regs[i.C].IsBigInt() && regs[ex.A].IsBigInt() {
				if ag.active.tryMulAddBigInts(regs, i.A, i.B, i.C, ex.A, pc, false) {
					continue
				}
			}
			if ex.B == 0 {
				lhs := regs[ex.A]
				prod := ag.active.arith(bytecode.OpMul, regs[i.B], regs[i.C])
				regs = ag.reload(regs, curFr.base, fp)
				res := ag.active.addValues(lhs, prod)
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.A] = res
			} else {
				prod := ag.active.arith(bytecode.OpMul, regs[i.B], regs[i.C])
				regs = ag.reload(regs, curFr.base, fp)
				res := ag.active.addValues(prod, regs[ex.A])
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.A] = res
			}
		case bytecode.OpMulSubAcc:
			lhs := regs[i.A]
			prod := ag.active.arith(bytecode.OpMul, regs[i.B], regs[i.C])
			regs = ag.reload(regs, curFr.base, fp)
			res := ag.active.arith(bytecode.OpSub, lhs, prod)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = res
		case bytecode.OpMulSub:
			ex := fp.Code()[pc]
			pc++
			lhs := regs[ex.A]
			prod := ag.active.arith(bytecode.OpMul, regs[i.B], regs[i.C])
			regs = ag.reload(regs, curFr.base, fp)
			res := ag.active.arith(bytecode.OpSub, lhs, prod)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = res
		case bytecode.OpBitAndShlAdd:
			ex := fp.Code()[pc]
			pc++
			if ex.B == 0 {
				lhs := regs[i.A]
				bit := ag.active.arith(bytecode.OpBitAnd, regs[i.B], heap.Number(float64(i.C)))
				regs = ag.reload(regs, curFr.base, fp)
				shl := ag.active.arith(bytecode.OpShl, bit, heap.Number(float64(ex.A)))
				regs = ag.reload(regs, curFr.base, fp)
				res := ag.active.addValues(lhs, shl)
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.A] = res
			} else {
				bit := ag.active.arith(bytecode.OpBitAnd, regs[i.B], heap.Number(float64(i.C)))
				regs = ag.reload(regs, curFr.base, fp)
				shl := ag.active.arith(bytecode.OpShl, bit, heap.Number(float64(ex.A)))
				regs = ag.reload(regs, curFr.base, fp)
				res := ag.active.addValues(shl, regs[i.A])
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.A] = res
			}
		case bytecode.OpBitOr:
			x, y := regs[i.B], regs[i.C]
			if (x.IsNumber() || x.IsString()) && (y.IsNumber() || y.IsString()) {
				a := x.Number()
				if !x.IsNumber() {
					a = stringToNumberFast(ag.active, x)
				}
				b := y.Number()
				if !y.IsNumber() {
					b = stringToNumberFast(ag.active, y)
				}
				heap.SetNumber(&regs[i.A], float64(numconv.ToInt32(a)|numconv.ToInt32(b)))
				enterQuiet = true
				continue
			}
			if heap.ValueIsBigInt64(x) && heap.ValueIsBigInt64(y) && heap.SpaceMaxBigIntResultBits(&ag.space) >= heap.MaxBigInt64Bits {
				heap.SetBigInt64(&regs[i.A], heap.ValueBigInt64Value(x)|heap.ValueBigInt64Value(y))
				enterQuiet = true
				continue
			}
			goto arith
		case bytecode.OpDiv, bytecode.OpBitAnd, bytecode.OpBitXor, bytecode.OpShl, bytecode.OpShr:
			if x, y := regs[i.B], regs[i.C]; heap.ValueIsBigInt64(x) && heap.ValueIsBigInt64(y) && heap.SpaceMaxBigIntResultBits(&ag.space) >= heap.MaxBigInt64Bits {
				if bop, ok := bigIntOp(i.Op); ok {
					if r, ok := heap.ArithBigInt64(bop, heap.ValueBigInt64Value(x), heap.ValueBigInt64Value(y)); ok {
						regs[i.A] = r
						enterQuiet = true
						continue
					}
				}
			}
			goto arith
		case bytecode.OpUShr:
			goto arith
		case bytecode.OpExp:
			x, y := regs[i.B], regs[i.C]
			if x.IsNumber() && y.IsNumber() {
				regs[i.A] = heap.Number(numconv.NumberPow(x.Number(), y.Number()))
				continue
			}
			goto arith
		case bytecode.OpAddK:
			x := regs[i.B]
			v := ag.active.addValues(x, fp.Consts()[i.C])
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpModK:
			if x := regs[i.B]; x.IsNumber() {
				regs[i.A] = heap.Number(math.Mod(x.Number(), fp.Consts()[i.C].Number()))
				continue
			}
			goto arithK
		case bytecode.OpSubK:
			if x := regs[i.B]; x.IsString() {
				heap.SetNumber(&regs[i.A], stringToNumberFast(ag.active, x)-fp.Consts()[i.C].Number())
				enterQuiet = true
				continue
			}
			goto arithK
		case bytecode.OpBitOrK:
			if x := regs[i.B]; x.IsString() {
				a := stringToNumberFast(ag.active, x)
				heap.SetNumber(&regs[i.A], float64(numconv.ToInt32(a)|i.C))
				enterQuiet = true
				continue
			}
			goto arithK
		case bytecode.OpMulK, bytecode.OpDivK, bytecode.OpBitAndK, bytecode.OpShlK, bytecode.OpShrK, bytecode.OpUShrK:
			goto arithK
		case bytecode.OpNeg:
			x := regs[i.B]
			if heap.ValueIsBigInt64(x) && heap.SpaceMaxBigIntResultBits(&ag.space) >= heap.MaxBigInt64Bits {
				if xi := heap.ValueBigInt64Value(x); xi != math.MinInt64 {
					heap.SetBigInt64(&regs[i.A], -xi)
					enterQuiet = true
					continue
				}
			}
			v := ag.active.negate(x)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpPlus:
			x := regs[i.B]
			if x.IsNumber() {
				regs[i.A] = x
				continue
			}
			if x.IsString() {
				heap.SetNumber(&regs[i.A], stringToNumberFast(ag.active, x))
				enterQuiet = true
				continue
			}
			n := ag.active.ToNumber(x)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.Number(n)
		case bytecode.OpNot:
			regs[i.A] = heap.Bool(!heap.ToBoolean(regs[i.B]))
		case bytecode.OpBitNot:
			x := regs[i.B]
			if x.IsNumber() && numconv.InInt64Range(x.Number()) {
				regs[i.A] = heap.Number(float64(^int32(int64(x.Number()))))
				continue
			}
			if heap.ValueIsBigInt64(x) && heap.SpaceMaxBigIntResultBits(&ag.space) >= heap.MaxBigInt64Bits {
				heap.SetBigInt64(&regs[i.A], ^heap.ValueBigInt64Value(x))
				enterQuiet = true
				continue
			}
			v := ag.active.bitNot(x)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpToNumeric:
			x := regs[i.B]
			if x.IsNumber() {
				regs[i.A] = x
				continue
			}
			v := ag.active.ToNumeric(x)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpPostInc, bytecode.OpPostDec:
			x := regs[i.B]
			d := int64(1)
			if i.Op == bytecode.OpPostDec {
				d = -1
			}
			if heap.ValueIsBigInt64(x) && heap.SpaceMaxBigIntResultBits(&ag.space) >= heap.MaxBigInt64Bits {
				if s, ok := heap.Add64(heap.ValueBigInt64Value(x), d); ok {
					regs[i.A] = x
					heap.SetBigInt64(&regs[i.B], s)
					enterQuiet = true
					continue
				}
			}
			v := ag.active.ToNumeric(x)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
			stepped := ag.active.step(v, d)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.B] = stepped
		case bytecode.OpPostIncGetIndex:
			obj := regs[i.B]
			v := ag.active.ToNumeric(regs[i.C])
			regs = ag.reload(regs, curFr.base, fp)
			stepped := ag.active.step(v, 1)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.C] = stepped
			receiver, key = obj, v
			goto readProperty
		case bytecode.OpToString:
			x := regs[i.B]
			if !x.IsUndefined() && heap.ObjectKind(heap.ValueRawObject(x)) == heap.KindString {
				regs[i.A] = x
				enterQuiet = true
				continue
			}
			if i.C > 0 {
				ag.active.checkConcatLength(slices.Clip(regs)[i.A-i.C : i.A])
			}
			v := ag.active.ToStringValue(x)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpToAddString:
			x := regs[i.B]
			if !x.IsUndefined() && heap.ObjectKind(heap.ValueRawObject(x)) == heap.KindString {
				regs[i.A] = x
				enterQuiet = true
				continue
			}
			if i.C > 0 {
				ag.active.checkConcatLength(slices.Clip(regs)[i.A-i.C : i.A])
			}
			v := ag.active.addValues(heap.EmptyString(), x)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpConcat:
			regs[i.A] = ag.active.ConcatStrings(slices.Clip(regs)[i.B : i.B+i.C])
			enterQuiet = true
		case bytecode.OpCheckConcat:
			ag.active.checkConcatLength(slices.Clip(regs)[i.B : i.B+i.C])
			enterQuiet = true
		case bytecode.OpTypeof:
			regs[i.A] = heap.SpaceTypeofValue(&ag.space, regs[i.B])
		case bytecode.OpInc, bytecode.OpDec:
			x := regs[i.B]
			d := int64(1)
			if i.Op == bytecode.OpDec {
				d = -1
			}
			if heap.ValueIsBigInt64(x) && heap.SpaceMaxBigIntResultBits(&ag.space) >= heap.MaxBigInt64Bits {
				if s, ok := heap.Add64(heap.ValueBigInt64Value(x), d); ok {
					heap.SetBigInt64(&regs[i.A], s)
					enterQuiet = true
					continue
				}
			}
			v := ag.active.step(x, d)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
		case bytecode.OpIncGetIndex:
			obj := regs[i.B]
			v := ag.active.step(regs[i.C], 1)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.C] = v
			receiver, key = obj, v
			goto readProperty
		case bytecode.OpIncGetIndexAdd:
			lhs, obj := regs[i.A], regs[i.B]
			k := ag.active.step(regs[i.C], 1)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.C] = k
			elem, getter := ag.active.getValue(obj, k)
			if getter != nil {
				elem = ag.active.Call(getter, obj)
			}
			regs = ag.reload(regs, curFr.base, fp)
			res := ag.active.addValues(lhs, elem)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = res

		case bytecode.OpLt:
			x, y := regs[i.B], regs[i.C]
			if heap.ValueIsBigInt64(x) && heap.ValueIsBigInt64(y) {
				regs[i.A] = heap.Bool(heap.CompareInt64s(heap.ValueBigInt64Value(x), heap.ValueBigInt64Value(y)) == heap.CmpLess)
				enterQuiet = true
				continue
			}
			r := ag.active.compare(x, y, true) == heap.CmpLess
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.Bool(r)
		case bytecode.OpLe:
			x, y := regs[i.B], regs[i.C]
			if heap.ValueIsBigInt64(x) && heap.ValueIsBigInt64(y) {
				regs[i.A] = heap.Bool(heap.CompareInt64s(heap.ValueBigInt64Value(x), heap.ValueBigInt64Value(y)) != heap.CmpGreater)
				enterQuiet = true
				continue
			}
			c := ag.active.compare(y, x, false)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.Bool(c == heap.CmpGreater || c == heap.CmpEqual)
		case bytecode.OpGt:
			x, y := regs[i.B], regs[i.C]
			if heap.ValueIsBigInt64(x) && heap.ValueIsBigInt64(y) {
				regs[i.A] = heap.Bool(heap.CompareInt64s(heap.ValueBigInt64Value(x), heap.ValueBigInt64Value(y)) == heap.CmpGreater)
				enterQuiet = true
				continue
			}
			r := ag.active.compare(y, x, false) == heap.CmpLess
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.Bool(r)
		case bytecode.OpGe:
			x, y := regs[i.B], regs[i.C]
			if heap.ValueIsBigInt64(x) && heap.ValueIsBigInt64(y) {
				regs[i.A] = heap.Bool(heap.CompareInt64s(heap.ValueBigInt64Value(x), heap.ValueBigInt64Value(y)) != heap.CmpLess)
				enterQuiet = true
				continue
			}
			c := ag.active.compare(x, y, true)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.Bool(c == heap.CmpGreater || c == heap.CmpEqual)
		case bytecode.OpEq, bytecode.OpNe:
			r := ag.active.looseEquals(regs[i.B], regs[i.C])
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.Bool(r == (i.Op == bytecode.OpEq))
		case bytecode.OpStrictEq:
			regs[i.A] = heap.Bool(heap.IsStrictlyEqual(ag, regs[i.B], regs[i.C]))
		case bytecode.OpStrictNe:
			regs[i.A] = heap.Bool(!heap.IsStrictlyEqual(ag, regs[i.B], regs[i.C]))

		case bytecode.OpJump:
			if int(i.A) == pc {
				// Long straight-line blocks emit OpJump to pc as a poll checkpoint.
				if heap.PollerBackedgeInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
			} else if int(i.A) < pc && heap.PollerInterrupted(&ag.space.Poller) {
				// A loop whose condition is not tested at its end jumps backwards with this
				// instruction.
				ag.Poll()
			}
			pc = int(i.A)
		case bytecode.OpJumpIf, bytecode.OpJumpIfNot:
			if heap.ToBoolean(regs[i.B]) == (i.Op == bytecode.OpJumpIf) {
				if int(i.A) < pc && heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpIfNullish:
			if x := regs[i.B]; x.IsNullish() || i.C != 0 && heap.ValueIsHTMLDDA(x) {
				if int(i.A) < pc && heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpIfNotNullish:
			if x := regs[i.B]; !x.IsNullish() && (i.C == 0 || !heap.ValueIsHTMLDDA(x)) {
				if int(i.A) < pc && heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpIfUndef:
			if regs[i.B].IsUndefined() {
				if int(i.A) < pc && heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpIfNotUndef:
			if !regs[i.B].IsUndefined() {
				if int(i.A) < pc && heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpNotLt:
			x, y := regs[i.B], regs[i.C]
			r := ag.active.compare(x, y, true) == heap.CmpLess
			regs = ag.reload(regs, curFr.base, fp)
			if !r {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotLe:
			x, y := regs[i.B], regs[i.C]
			c := ag.active.compare(y, x, false)
			regs = ag.reload(regs, curFr.base, fp)
			if !(c == heap.CmpGreater || c == heap.CmpEqual) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotGt:
			x, y := regs[i.B], regs[i.C]
			r := ag.active.compare(y, x, false) == heap.CmpLess
			regs = ag.reload(regs, curFr.base, fp)
			if !r {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotGe:
			x, y := regs[i.B], regs[i.C]
			c := ag.active.compare(x, y, true)
			regs = ag.reload(regs, curFr.base, fp)
			if !(c == heap.CmpGreater || c == heap.CmpEqual) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotEq, bytecode.OpJumpNotNe:
			r := ag.active.looseEquals(regs[i.B], regs[i.C])
			regs = ag.reload(regs, curFr.base, fp)
			if r != (i.Op == bytecode.OpJumpNotEq) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotSEq:
			if !heap.IsStrictlyEqual(ag, regs[i.B], regs[i.C]) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotSNe:
			if heap.IsStrictlyEqual(ag, regs[i.B], regs[i.C]) {
				pc = int(i.A)
			}
		case bytecode.OpJumpNotLtK:
			x := regs[i.B]
			if !x.IsNumber() {
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, curFr.base, fp)
				if !x.IsNumber() {
					if ag.active.compareBigIntMixed(x, fp.Consts()[i.C]) != heap.CmpLess {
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
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, curFr.base, fp)
				if !x.IsNumber() {
					if c := ag.active.compareBigIntMixed(x, fp.Consts()[i.C]); c != heap.CmpLess && c != heap.CmpEqual {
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
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, curFr.base, fp)
				if !x.IsNumber() {
					if ag.active.compareBigIntMixed(x, fp.Consts()[i.C]) != heap.CmpGreater {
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
				x = ag.active.ToNumeric(ag.active.ToPrimitive(x, HintNumber))
				regs = ag.reload(regs, curFr.base, fp)
				if !x.IsNumber() {
					if c := ag.active.compareBigIntMixed(x, fp.Consts()[i.C]); c != heap.CmpGreater && c != heap.CmpEqual {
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
				if int(i.A) < pc && heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpNotSNeK:
			if x := regs[i.B]; x.IsNumber() && x.Number() == fp.Consts()[i.C].Number() {
				if int(i.A) < pc && heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpNotSEqP:
			if heap.ValueRawObject(regs[i.B]) != primObjects[i.C] {
				if int(i.A) < pc && heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpNotSNeP:
			if heap.ValueRawObject(regs[i.B]) == primObjects[i.C] {
				if int(i.A) < pc && heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpJumpIfInt:
			if x := regs[i.B]; x.IsNumber() && x.Number() == float64(i.C) {
				if int(i.A) < pc && heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopIf:
			if heap.ToBoolean(regs[i.B]) {
				if heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopLt, bytecode.OpLoopLe, bytecode.OpLoopGt, bytecode.OpLoopGe:
			x, y := regs[i.B], regs[i.C]
			if heap.ValueIsBigInt64(x) && heap.ValueIsBigInt64(y) {
				cmp := heap.CompareInt64s(heap.ValueBigInt64Value(x), heap.ValueBigInt64Value(y))
				var r bool
				switch i.Op {
				case bytecode.OpLoopLt:
					r = cmp == heap.CmpLess
				case bytecode.OpLoopLe:
					r = cmp != heap.CmpGreater
				case bytecode.OpLoopGt:
					r = cmp == heap.CmpGreater
				case bytecode.OpLoopGe:
					r = cmp != heap.CmpLess
				}
				if r {
					if heap.PollerInterrupted(&ag.space.Poller) {
						ag.Poll()
					}
					pc = int(i.A)
				}
				enterQuiet = true
				continue
			}
			r := ag.active.loopHolds(i.Op, x, y)
			regs = ag.reload(regs, curFr.base, fp)
			if r {
				if heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopLtK, bytecode.OpLoopLeK, bytecode.OpLoopGtK, bytecode.OpLoopGeK:
			r := ag.active.loopHoldsK(i.Op, regs[i.B], fp.Consts()[i.C])
			regs = ag.reload(regs, curFr.base, fp)
			if r {
				if heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopSEqP, bytecode.OpLoopSNeP, bytecode.OpLoopNullish, bytecode.OpLoopNotNullish:
			if ag.loopHoldsP(i.Op, regs[i.B], i.C) {
				if heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
				pc = int(i.A)
			}

		case bytecode.OpCallUndef:
			regs[i.B+1] = heap.Undefined
			fallthrough
		case bytecode.OpCall:
			// Calls of ordinary functions that fit take the inline frame of the fast path above.
			b := int(i.B)
			f, callThis, firstArgReg, argc, ret, isNew, newTarget = heap.ValueRawObject(regs[b]), regs[b+1], b+2, int(i.C), i.A, false, nil
			// These kernels only need the caller's PC and can read the arguments in place.
			if f != nil && argc <= 1 && !ag.disableQuietKernels && !heap.PollerInterrupted(&ag.space.Poller) {
				switch {
				case argc == 1 && f == heap.RealmIntrinsic(&ag.active.realm.realmPart, heap.IntrinsicArrayPrototypePush):
					if v, ok := ArrayPushKernel(ag.active.Quiet(), callThis, regs[firstArgReg]); ok {
						regs[ret] = v
						continue
					}
					methodDeclined = true
				case argc == 0 && f == heap.RealmIntrinsic(&ag.active.realm.realmPart, heap.IntrinsicArrayPrototypePop):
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
			if !regs[b].IsUndefined() && heap.ValueRawObject(regs[b]) == heap.RealmIntrinsic(&ag.active.realm.realmPart, heap.IntrinsicFunctionPrototypeCall) {
				f, callThis, firstArgReg, argc, ret, isNew, newTarget = heap.ValueRawObject(regs[b+1]), regs[b+2], b+3, int(i.C)-1, i.A, false, nil
				if argc < 0 {
					callThis, argc = heap.Undefined, 0
				}
			} else {
				f, callThis, firstArgReg, argc, ret, isNew, newTarget = heap.ValueRawObject(regs[b]), regs[b+1], b+2, int(i.C), i.A, false, nil
			}
			goto callRegs
		case bytecode.OpApplyFwd, bytecode.OpTailApplyFwd:
			argsReg := fp.Code()[pc].A
			pc++
			curFr.pc = pc
			b := int(i.B)
			if !regs[argsReg].IsUndefined() || regs[b].IsUndefined() || heap.ValueRawObject(regs[b]) != heap.RealmIntrinsic(&ag.active.realm.realmPart, heap.IntrinsicFunctionPrototypeApply) {
				// Once exposed, the arguments object's length and indexed properties can change.
				regs[b+2] = regs[i.C]
				regs[b+3] = ag.active.forwardedArguments(argsReg)
				f, callThis, firstArgReg, argc, ret, isNew, newTarget = heap.ValueRawObject(regs[b]), regs[b+1], b+2, 2, i.A, false, nil
				if i.Op == bytecode.OpTailApplyFwd {
					argBase = curFr.base + firstArgReg
					goto tailCall
				}
				goto callRegs
			}
			if i.Op == bytecode.OpApplyFwd {
				// f.apply(this, arguments) for an ordinary function f written in JavaScript: the
				// arguments of the running function go above its registers, and it resumes after
				// the OpExtra that follows the instruction. It stays out of the fast paths above, so
				// that its tests do not add to the registers that the dispatch loop keeps live.
				if f := heap.ValueRawObject(regs[b+1]); !fp.HeapRegs() && f != nil && heap.ObjectFn(f) != nil && !heap.PollerInterrupted(&ag.space.Poller) {
					if c := heap.ObjectFn(f).Code(); c != nil && c.InlineFrames() && c.Realm() == fp.Realm() {
						n := ag.frames.len()
						argc := curFr.argc
						need := min(argc, c.Nparams())
						argBase := curFr.base + fp.Nregs() + 1
						end := argBase + c.Nregs() + 1
						// The frames have room for at most maxFrames.
						if need <= poll.Interval && (need <= fp.Nparams() || curFr.extraBase >= 0) && (argc <= c.Nparams() || !c.NeedsExtra()) && end+stackHeadroom <= len(ag.stack) && ag.frames.hasSlot(n) {
							k := min(need, fp.Nparams())
							//ekuma:bounded-loop bytecode dispatch loop polling on backedges and calls; inner loops copy frame args or unwind <= maxFrames
							for j := range k {
								ag.stack[argBase+j] = regs[j]
							}
							//ekuma:bounded-loop bytecode dispatch loop polling on backedges and calls; inner loops copy frame args or unwind <= maxFrames
							for j := k; j < need; j++ {
								ag.stack[argBase+j] = ag.stack[curFr.extraBase+j-k]
							}
							// The frame is pushed as in OpCall's case in the fast switch.
							this := regs[i.C]
							ag.stackHigh = max(ag.stackHigh, end)
							if from, to := c.FirstCleared(need), c.Nclear(); from < to {
								clearFrameRegs(ag.stack[argBase:], from, to)
							}
							if validateExec {
								poisonFrameRegs(ag.stack[argBase:], c)
							}
							fr := ag.frames.pushFast()
							fr.fp, fr.cl, fr.this = c, f, this
							// The callee belongs to the current realm, which is that of the running frame.
							fr.pc, fr.base, fr.ret, fr.plainReturn, fr.fuseReturn, fr.argc, fr.extraBase = 0, argBase, i.A, c.PlainReturn(), false, argc, -1
							ag.sp = end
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
			f, callThis = heap.ValueRawObject(regs[b+1]), regs[i.C]
			goto forward
		case bytecode.OpCallFwd, bytecode.OpTailCallFwd:
			b := int(i.B)
			f, callThis = heap.ValueRawObject(regs[b]), regs[b+1]
			goto forward
		case bytecode.OpCallEvalSpread:
			// A direct eval, or the spread call of the case below for any other function.
			pc++
			curFr.pc = pc
			v, ok := ag.active.callEval(slices.Clip(regs), i, int(fp.Code()[pc-1].A), -1)
			regs = ag.reload(regs, curFr.base, fp)
			if ok {
				regs[i.A] = v
				continue
			}
			fallthrough
		case bytecode.OpCallSpread, bytecode.OpNewSpread, bytecode.OpSuperSpread:
			b := int(i.B)
			if i.Op == bytecode.OpSuperSpread && i.C != 0 {
				f, newTarget, ret = heap.ValueRawObject(regs[b]), heap.ValueRawObject(regs[b+1]), i.A
				argc = curFr.argc
				argBase = curFr.top()
				if !ag.hasStack(argBase + argc) {
					ag.growStack(argBase + argc)
				}
				regs = ag.reload(regs, curFr.base, fp)
				n := min(argc, fp.Nparams())
				heap.Copy(&ag.Poller, ag.stack[argBase:], slices.Clip(regs)[:n])
				heap.Copy(&ag.Poller, ag.stack[argBase+n:], ag.extraArgs(curFr))
				goto superCall
			}
			f, callThis, ret, isNew, newTarget = heap.ValueRawObject(regs[b]), regs[b+1], i.A, false, nil
			argBase = curFr.top()
			argc = ag.placeSpreadArgs(ag.active, heap.ValueRawObject(regs[b+2]), argBase, pc)
			regs = ag.reload(regs, curFr.base, fp)
			switch i.Op {
			case bytecode.OpNewSpread:
				goto construct
			case bytecode.OpSuperSpread:
				newTarget = heap.ValueRawObject(regs[b+1])
				goto superCall
			}
			goto call
		case bytecode.OpCallEval, bytecode.OpTailCallEval:
			b := int(i.B)
			pc++
			curFr.pc = pc
			v, ok := ag.active.callEval(slices.Clip(regs), i, int(fp.Code()[pc-1].A), int(i.C))
			regs = ag.reload(regs, curFr.base, fp)
			if ok {
				regs[i.A] = v
				continue
			}
			f, callThis, firstArgReg, argc, ret, isNew, newTarget = heap.ValueRawObject(regs[b]), regs[b+1], b+2, int(i.C), i.A, false, nil
			if i.Op == bytecode.OpTailCallEval {
				argBase = curFr.base + firstArgReg
				goto tailCall
			}
			goto callRegs
		case bytecode.OpTailCallUndef:
			regs[i.B+1] = heap.Undefined
			fallthrough
		case bytecode.OpTailCall:
			b := int(i.B)
			f, callThis, argBase, argc, ret, isNew, newTarget = heap.ValueRawObject(regs[b]), regs[b+1], curFr.base+b+2, int(i.C), i.A, false, nil
			goto tailCall
		case bytecode.OpTailCallEvalSpread:
			// A direct eval, or the spread call of the case below for any other function.
			pc++
			curFr.pc = pc
			v, ok := ag.active.callEval(slices.Clip(regs), i, int(fp.Code()[pc-1].A), -1)
			regs = ag.reload(regs, curFr.base, fp)
			if ok {
				regs[i.A] = v
				continue
			}
			fallthrough
		case bytecode.OpTailCallSpread:
			b := int(i.B)
			f, callThis, ret, isNew, newTarget = heap.ValueRawObject(regs[b]), regs[b+1], i.A, false, nil
			argBase = ag.sp
			argc = ag.placeSpreadArgs(ag.active, heap.ValueRawObject(regs[b+2]), argBase, pc)
			goto tailCall
		case bytecode.OpNew:
		opNew:
			b := int(i.B)
			site := fp.Code()[pc].A
			pc++
			curFr = ag.frames.top()
			curFr.pc = pc
			f, argc, ret = heap.ValueRawObject(regs[b]), int(i.C), i.A
			c := &fp.Caches()[site]
			if f != nil {
				if e, e2 := c.SimpleCtorAt(f, heap.SpaceProtoEpoch(&ag.space)); e != nil &&
					!heap.PollerInterrupted(&ag.space.Poller) && ag.frames.len() < maxFrames &&
					heap.ObjectFn(f).Code().CrossRealmEpoch() == heap.SpaceCrossRealmProtoEpoch(&ag.space) &&
					heap.ValueRawObject(heap.ObjectRaw(f).Slot(int(e.Slot()))) == e.InstanceProto() {
					finalShape := e2.FinalShape()
					var inst *heap.Object
					switch arity := e2.DirectArity(); {
					case arity == 2 && argc >= 2:
						inst = heap.NewSimpleInstance2(finalShape, regs[b+2], regs[b+3])
					case arity == 1 && argc >= 1:
						inst = heap.NewSimpleInstance1(finalShape, regs[b+2])
					case arity == 3 && argc >= 3:
						inst = heap.NewSimpleInstance3(finalShape, regs[b+2], regs[b+3], regs[b+4])
					case arity == 4 && argc >= 4:
						inst = heap.NewSimpleInstance4(finalShape, regs[b+2], regs[b+3], regs[b+4], regs[b+5])
					default:
						inst = heap.NewSimpleInstance(finalShape, heap.ObjectFn(f).Code().SimpleCtor(), regs[b+2:b+2+argc])
					}
					if validateExec {
						ag.active.checkSimpleCtorInstance(fp, pc-2, heap.ObjectFn(f).Code(), f, e.InstanceShape(), e.InstanceProto(), finalShape, inst)
					}
					regs[ret] = heap.RawObjectValue(inst)
					goto afterSimpleNew
				}
			}
			if c.HasSimpleCtor() {
				heap.RealmClearSimpleCtor(fp.Realm(), c)
			}
			if f != nil && heap.ObjectFn(f) != nil && heap.ObjectFn(f).Code() != nil && heap.ObjectFn(f).IsConstructor() && !heap.ObjectFn(f).IsDerived() {
				// The common case: a plain constructor function, whose prototype property is cached.
				fnCode := heap.ObjectFn(f).Code()
				e := c.NewSiteAt(heap.ObjectShape(f), heap.SpaceProtoEpoch(&ag.space))
				var proto heap.Value
				if e != nil {
					if validateExec {
						ag.active.checkEntryRead(fp, pc-2, heap.RawObjectValue(f), f, ag.Key(heap.KeyPrototype), e)
					}
					proto = heap.ObjectRaw(f).Slot(int(e.Slot()))
				} else {
					proto, _ = ag.active.getNamed(heap.RawObjectValue(f), ag.Key(heap.KeyPrototype), nil)
					regs = ag.reload(regs, curFr.base, fp)
					heap.RealmCacheNewPrototype(fp.Realm(), c, f)
				}
				if !proto.IsObject() {
					proto = heap.RawObjectValue(heap.RealmIntrinsic(fnCode.Realm(), heap.IntrinsicObjectPrototype))
				}
				var shape *heap.Shape
				if e != nil && heap.ValueRawObject(proto) == e.InstanceProto() && e.InstanceShape() != nil && e.InstanceShape().Realm() == fnCode.Realm() {
					if validateExec {
						ag.active.checkInstanceShape(fp, pc-2, heap.ValueRawObject(proto), fnCode.Realm(), e.InstanceShape())
					}
					shape = e.InstanceShape()
				} else {
					shape = heap.SpaceShapeForRealm(ag.active.space, heap.ValueRawObject(proto), fnCode.Realm())
					heap.RealmCacheInstanceShape(fp.Realm(), c, heap.ValueRawObject(proto), shape)
				}
				if !fnCode.IsPrepared() {
					fnCode.Prepare()
				}
				if sc := fnCode.SimpleCtor(); sc != nil && !heap.ObjectFn(f).HasFields() && fnCode.Realm() == fp.Realm() && !heap.PollerInterrupted(&ag.space.Poller) && ag.frames.len() < maxFrames {
					finalShape := sc.CachedOut()
					if sc.CachedRoot() != shape || sc.CachedEpoch() != heap.SpaceProtoEpoch(&ag.space) {
						finalShape = fnCode.ResolveSimpleCtor(shape, heap.ValueRawObject(proto), heap.SpaceProtoEpoch(&ag.space))
						fp.SyncSpaceEpoch(&ag.space)
					}
					if finalShape != nil {
						if e := c.NewSiteAt(heap.ObjectShape(f), heap.SpaceProtoEpoch(&ag.space)); e != nil && heap.ValueRawObject(proto) == e.InstanceProto() {
							heap.RealmCacheSimpleCtor(fp.Realm(), c, f, finalShape, heap.SpaceProtoEpoch(&ag.space), sc.DirectArity(finalShape))
						}
						inst := heap.NewSimpleInstance(finalShape, sc, regs[b+2:b+2+argc])
						if validateExec {
							ag.active.checkSimpleCtorInstance(fp, pc-2, fnCode, f, shape, heap.ValueRawObject(proto), finalShape, inst)
						}
						regs[ret] = heap.RawObjectValue(inst)
						goto afterSimpleNew
					}
				}
				if fc := fnCode.ForwardCtor(); fc != nil && fnCode.Realm() == fp.Realm() && heap.RealmIntrinsic(fp.Realm(), heap.IntrinsicFunctionPrototypeApply) != nil && !heap.PollerInterrupted(&ag.space.Poller) && ag.frames.len()+1 < maxFrames {
					applyFn := heap.RealmIntrinsic(fp.Realm(), heap.IntrinsicFunctionPrototypeApply)
					target, finalShape := fc.Resolve(shape, heap.ValueRawObject(proto), applyFn, heap.SpaceProtoEpoch(&ag.space))
					fp.SyncSpaceEpoch(&ag.space)
					if target != nil {
						tCode := heap.ObjectFn(target).Code()
						if finalShape != nil {
							inst := heap.NewSimpleInstance(finalShape, tCode.SimpleCtor(), regs[b+2:b+2+argc])
							if validateExec {
								ag.active.checkForwardCtor(fp, pc-2, fnCode, shape, heap.ValueRawObject(proto), applyFn, target, finalShape, inst)
							}
							regs[ret] = heap.RawObjectValue(inst)
							goto afterSimpleNew
						}
						if !fp.HeapRegs() && tCode.InlineFrames() {
							if nfp, npc, nregs, ok := ag.pushForwardCtorFrames(ag.active, fp, fnCode, tCode, f, target, shape, heap.ValueRawObject(proto), applyFn, pc, b, argc, ret); ok {
								fp, pc, regs = nfp, npc, nregs
								continue
							}
						}
					}
				}
				callThis = heap.RawObjectValue(heap.NewInstance(shape))
				if !fp.HeapRegs() && fnCode.InlineNew() && fnCode.Realm() == fp.Realm() && !heap.PollerInterrupted(&ag.space.Poller) {
					if nfp, npc, nregs, ok := ag.pushInlineNewFrame(fnCode, f, callThis, pc, b, argc, ret, true); ok {
						fp, pc, regs = nfp, npc, nregs
						continue
					}
				}
				argBase = ag.placeCallArgs(b+2, argc, pc)
				isNew, newTarget = true, f
				goto call
			}
			if c.HasEntries() {
				heap.RealmClearPropCache(fp.Realm(), c)
			}
			if f != nil && heap.ObjectFn(f) != nil && heap.ObjectFn(f).Code() != nil && heap.ObjectFn(f).IsConstructor() && heap.ObjectFn(f).IsDerived() {
				fnCode := heap.ObjectFn(f).Code()
				if !fnCode.IsPrepared() {
					fnCode.Prepare()
				}
				if !fp.HeapRegs() && fnCode.InlineNew() && fnCode.Realm() == fp.Realm() && !heap.PollerInterrupted(&ag.space.Poller) {
					if nfp, npc, nregs, ok := ag.pushInlineNewFrame(fnCode, f, heap.Undefined, pc, b, argc, ret, false); ok {
						fp, pc, regs = nfp, npc, nregs
						continue
					}
				}
			}
			argBase = ag.placeCallArgs(b+2, argc, pc)
			goto construct
		afterSimpleNew:
			//ekuma:bounded-loop bytecode dispatch loop polling on backedges and calls; inner loops copy frame args or unwind <= maxFrames
			for pc < len(fp.Code()) {
				next := &fp.Code()[pc]
				if next.Op == bytecode.OpReturn {
					n := ag.frames.len() - 1
					done := ag.frames.at(n)
					if !done.plainReturn || n == stop || (len(ag.openUpvals) != 0 && ag.openUpvals[len(ag.openUpvals)-1].Index() >= done.base) {
						break
					}
					fr := ag.frames.at(n - 1)
					if fr.fp.CrossRealmEpoch() != heap.SpaceCrossRealmProtoEpoch(&ag.space) {
						break
					}
					if validateExec {
						ag.checkStep(fp, pc, slices.Clip(regs))
						if len(done.scopes) != 0 || done.gen != nil || len(done.fp.Code()) >= heap.PollReturnCodeLen {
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
					ag.frames.pop()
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
				if next.Op == bytecode.OpGetGlobal && !next.FuseNext() && !next.FuseCompound() {
					gc := &fp.Globals()[next.C]
					if h := gc.Holder(); h != nil && heap.ObjectShape(h) == gc.Shape() {
						if validateExec {
							ag.checkStep(fp, pc, slices.Clip(regs))
							ag.active.checkGlobalHit(fp, pc, fp.Keys()[next.B], gc, false)
						}
						regs[next.A] = *gc.Ref()
						pc++
						continue
					}
				}
				if next.Op == bytecode.OpMove {
					if validateExec {
						ag.checkStep(fp, pc, slices.Clip(regs))
					}
					regs[next.A] = regs[next.B]
					pc++
					continue
				}
				break
			}
			continue
		case bytecode.OpSuperCall:
			b := int(i.B)
			f, newTarget, argc, ret = heap.ValueRawObject(regs[b]), heap.ValueRawObject(regs[b+1]), int(i.C), i.A
			argBase = ag.placeCallArgs(b+2, argc, pc)
			goto superCall

		case bytecode.OpReturn, bytecode.OpReturnUndef, bytecode.OpReturnDerived:
			// The fast switch above pops the frame the same way for the returns that need none
			// of the calls here.
			n := ag.frames.len() - 1
			done := ag.frames.at(n)
			if n != stop {
				if len(done.fp.Code()) >= heap.PollReturnCodeLen {
					if heap.PollerBackedgeInterrupted(&ag.space.Poller) {
						ag.Poll()
					}
				} else if heap.PollerInterrupted(&ag.space.Poller) {
					ag.Poll()
				}
			}
			r := heap.Undefined
			if i.Op != bytecode.OpReturnUndef {
				r = regs[i.A]
			}
			if i.Op == bytecode.OpReturnDerived {
				if !r.IsObject() {
					if !r.IsUndefined() {
						ag.active.throwReturnError(stop, n, pc, ErrorKindType, "derived constructors may only return object or undefined")
					}
					r = regs[i.B]
					if heap.ValueRawObject(r) == tdzObject {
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
			ag.frames.pop()
			if n == stop {
				return r, execReturn
			}
			fp, pc, regs = ag.popFrameToCaller(n, ret, r)
			if ret < 0 {
				compoundOld = r
				goto finishCompoundAdd
			}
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
			if i.B >= 0 && heap.ValueRawObject(v) == closeSignal {
				if curFr.gen != nil {
					curFr.gen.closeValue = heap.Undefined
				}
				v = regs[i.B]
			}
			ag.restoreException(v)
			goto throw

		case bytecode.OpInitialYield:
			n := ag.frames.len() - 1
			g := curFr.gen
			g.scopes = curFr.scopes
			g.state = genSuspendedStart
			g.suspend(ag, fp, regs, pc-1, pc, -1, fp.Nregs())
			o := ag.active.newGeneratorObject(g)
			ret = curFr.ret
			*curFr = frame{}
			ag.frames.pop()
			if n == stop {
				return heap.RawObjectValue(o), execReturn
			}
			fp, pc, regs = ag.popFrameToCaller(n, ret, heap.RawObjectValue(o))
			if ret < 0 {
				compoundOld = heap.RawObjectValue(o)
				goto finishCompoundAdd
			}
			if fp.Realm() != ag.active.realmPart {
				goto enter
			}
		case bytecode.OpYield, bytecode.OpAwait:
			g := curFr.gen
			v := regs[i.B]
			g.scopes = curFr.scopes
			g.state = genSuspendedYield
			g.awaiting = i.Op == bytecode.OpAwait
			g.delegating = i.Flags&bytecode.FlagYieldDelegate != 0
			g.suspend(ag, fp, regs, pc-1, pc, int(i.A), int(i.C))
			*curFr = frame{}
			ag.frames.pop()
			// A generator only ever runs as the frame its loop was started for.
			return v, execYield
		case bytecode.OpGenFinally:
			if heap.ValueRawObject(regs[i.A+1]) == closeSignal {
				g := curFr.gen
				regs[i.A+1] = g.closeValue
				g.closeValue = heap.Undefined
				regs[i.A] = heap.Number(float64(i.B))
			} else {
				regs[i.A] = heap.Number(1)
			}
		case bytecode.OpGenResumeMode:
			g := curFr.gen
			regs[i.A] = heap.Number(float64(g.mode))
			g.mode = ResumeNext
		case bytecode.OpYieldDelegateResult:
			r := regs[i.B]
			if !r.IsObject() {
				ag.active.ThrowTypeError("iterator result " + ag.DisplayString(r) + " is not an object")
			}
			done := heap.ToBoolean(ag.active.GetV(r, ag.Key(heap.KeyDone)))
			regs = ag.reload(regs, curFr.base, fp)
			if !done {
				pc = int(i.C)
				continue
			}
			v := ag.active.GetV(r, ag.Key(heap.KeyValue))
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v

		case bytecode.OpNewObject:
			if i.FuseNext() && !heap.PollerInterrupted(&ag.space.Poller) {
				next := &fp.Code()[pc]
				if src := regs[next.B]; src.IsObject() {
					if clone, ok := heap.RealmCloneOrdinaryObject(ag.active.realmPart, heap.ValueRawObject(src)); ok {
						regs[i.A] = heap.RawObjectValue(clone)
						pc++
						enterQuiet = true
						continue
					}
				}
			}
			if i.B != 0 {
				regs[i.A] = heap.RawObjectValue(heap.RealmNewOrdinaryObjectWithTailRoom(ag.active.realmPart, int(i.C)))
				continue
			}
			regs[i.A] = heap.RawObjectValue(heap.RealmNewEmptyObjectWithRoom(ag.active.realmPart, int(i.C)))
		case bytecode.OpNewObjectLit:
			n := int(fp.Code()[pc].A)
			base := int(i.C)
			pc++
			curFr.pc = pc
			regs[i.A] = heap.RawObjectValue(heap.NewObjectLit(fp.ObjectLitShapes()[i.B], regs[base:base+n]))
		case bytecode.OpNewArray:
			regs[i.A] = heap.RawObjectValue(ag.active.NewEmptyArrayWithRoom(int(i.C)))
		case bytecode.OpNewArrayK:
			regs[i.A] = heap.RawObjectValue(heap.RealmNewArrayOfConstants(ag.active.realmPart, fp.Consts()[i.B:i.B+i.C]))
		case bytecode.OpArrayPush:
			ag.active.arrayAppend(heap.ValueRawObject(regs[i.A]), regs[i.B], heap.Undefined, nil)
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpArrayHole:
			ag.active.arrayHole(heap.ValueRawObject(regs[i.A]))
		case bytecode.OpArraySpread:
			o := heap.ValueRawObject(regs[i.A])
			limit := -1
			if i.C != 0 {
				limit = MaxCallArgs
			}
			ag.active.appendIterable(o, regs[i.B], limit)
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpSpreadArgs:
			o := ag.active.spreadArgs(regs[i.B])
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.RawObjectValue(o)
		case bytecode.OpRegExp:
			regs[i.A] = heap.RawObjectValue(ag.active.newRegExpLiteral(&fp.RegExps()[i.B]))
		case bytecode.OpRegExpArg:
			ag.active.lendRegExpLiteral(slices.Clip(regs), i.A, i.C, &fp.RegExps()[i.B])
		case bytecode.OpRegExpMethod:
			site := &fp.RegExps()[i.B]
			key := fp.Keys()[i.C]
			compiled := site.State() != nil
			m, this, ok := ag.active.regExpLiteralMethodFast(site, key, &fp.Caches()[i.C])
			if !ok {
				this = ag.active.newRegExpLiteral(site)
				m = ag.active.GetV(heap.RawObjectValue(this), key)
				regs = ag.reload(regs, curFr.base, fp)
			} else if !compiled {
				regs = ag.reload(regs, curFr.base, fp)
			}
			regs[i.A], regs[i.A+1] = m, heap.RawObjectValue(this)
		case bytecode.OpTemplate:
			regs[i.A] = heap.RawObjectValue(ag.active.templateObject(&fp.Templates()[i.B]))
		case bytecode.OpDefineField:
			ag.active.defineField(heap.ValueRawObject(regs[i.A]), regs[i.B], regs[i.C])
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpDefineFieldK:
			o := heap.ValueRawObject(regs[i.A])
			c := &fp.Caches()[i.B]
			if heap.ObjectIsPlainFieldTarget(o) {
				if e := c.EntryAt(heap.ObjectShape(o), heap.SpaceProtoEpoch(&ag.space)); e != nil && e.Kind() == heap.CacheAdd {
					if validateExec {
						ag.active.checkDefineHit(fp, pc-1, o, fp.Keys()[i.B], e.AddedShape())
					}
					e.AddTo(o, regs[i.C])
					continue
				}
			}
			ag.active.defineFieldK(o, fp.Keys()[i.B], regs[i.C], c)
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpDefineMethod:
			ag.active.defineMethod(heap.ValueRawObject(regs[i.A]), regs[i.B], regs[i.C])
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpDefineAccessor:
			x := fp.Code()[pc]
			pc++
			curFr.pc = pc
			ag.active.defineAccessor(heap.ValueRawObject(regs[i.A]), regs[i.B], heap.ValueRawObject(regs[i.C]), x.B != 0, x.A != 0)
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpSetFuncName:
			ag.active.setFuncName(regs[i.A], regs[i.B], int(i.C))
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpSetHome:
			heap.ObjectOwnFunction(heap.ValueRawObject(regs[i.A])).SetHome(heap.ValueRawObject(regs[i.B]))
		case bytecode.OpCopyProps:
			ag.active.copyDataProperties(heap.ValueRawObject(regs[i.A]), regs[i.B], nil)
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpCopyPropsExcept:
			n := int(fp.Code()[pc].A)
			pc++
			curFr.pc = pc
			o := ag.active.NewOrdinaryObject()
			excluded := cloneValues(ag.active, slices.Clip(regs)[i.C:int(i.C)+n])
			ag.active.copyDataProperties(o, regs[i.B], excluded)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.RawObjectValue(o)
		case bytecode.OpSetProto:
			if p := regs[i.B]; p.IsObject() {
				heap.SpaceSetProto(ag.active.space, heap.ValueRawObject(regs[i.A]), heap.ValueRawObject(p))
			} else if p.IsNull() {
				heap.SpaceSetProto(ag.active.space, heap.ValueRawObject(regs[i.A]), nil)
			}
		case bytecode.OpClass, bytecode.OpPrivateName, bytecode.OpInitFields, bytecode.OpAddField,
			bytecode.OpAutoAccessor, bytecode.OpImport, bytecode.OpImportMeta,
			bytecode.OpDecorateBegin, bytecode.OpDecorateAdd, bytecode.OpDecorateClass,
			bytecode.OpDecorateElement, bytecode.OpDecorateApply, bytecode.OpDecorateFinish:
			pc, regs = ag.execClassDecorateImportOp(ag.active, fp, i, pc, regs)
		case bytecode.OpCheckThisUninit:
			if heap.ValueRawObject(regs[i.A]) != tdzObject {
				ag.active.ThrowReferenceError("super constructor may only be called once")
			}
		case bytecode.OpRequireCoercible:
			if regs[i.A].IsNullish() {
				if regs[i.A].IsUndefined() {
					ag.active.ThrowTypeError("cannot destructure 'undefined' as it is undefined")
				}
				ag.active.ThrowTypeError("cannot destructure 'null' as it is null")
			}

		case bytecode.OpForIn:
			v := regs[i.B]
			if o := heap.ValueRawObject(v); o != nil && heap.ObjectKind(o) == heap.KindArray && heap.ObjectShape(o) == heap.RealmArrayShape(ag.active.realmPart) && heap.ObjectAllowsDirectElementChanges(o) && heap.ObjectIsPlainForInTarget(o) && heap.SpaceArrayForInPlain(&ag.space, ag.active.realmPart) {
				if limit := uint32(heap.ObjectElemCount(o)); limit <= 0x3ffffff {
					regs[i.A] = heap.Number(float64(uint64(limit) << 26))
					regs[i.A+1] = v
					continue
				}
			}
			it := ag.active.newForIn(v)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = it
			regs[i.A+1] = heap.Undefined
			enterQuiet = true
		case bytecode.OpForInNext:
			if idx := regs[i.B]; idx.IsUndefined() {
				pc = int(i.C)
				continue
			} else if idx.IsNumber() {
				o := heap.ValueRawObject(regs[i.B+1])
				state := uint64(idx.Number())
				j := uint32(state & 0x3ffffff)
				limit := uint32(state >> 26)
				if heap.ObjectShape(o) == heap.RealmArrayShape(ag.active.realmPart) && heap.ObjectAllowsDirectElementChanges(o) && heap.SpaceArrayForInPlain(&ag.space, ag.active.realmPart) {
					end := min(limit, uint32(heap.ObjectElemCount(o)))
					if j >= end {
						regs[i.B] = heap.Undefined
						regs[i.B+1] = heap.Undefined
						pc = int(i.C)
						continue
					}
					if heap.ObjectHasElementAt(o, j) {
						k := ag.active.indexString(j)
						heap.ValueUpdateNumber(&regs[i.B], float64(uint64(limit)<<26|uint64(j+1)))
						regs[i.A] = k
						continue
					}
				}
				it := ag.active.materializeForInArray(o, j, limit)
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.B] = it
				regs[i.B+1] = heap.Undefined
			}
			k, ok := ag.active.forInNext(heap.ValueRawObject(regs[i.B]))
			regs = ag.reload(regs, curFr.base, fp)
			if !ok {
				pc = int(i.C)
				continue
			}
			regs[i.A] = k
			enterQuiet = true
		case bytecode.OpGetIterator:
			v := regs[i.B]
			if i.C == bytecode.IterSync && !v.IsUndefined() && heap.ObjectKind(heap.ValueRawObject(v)) == heap.KindArray && heap.RealmArrayIterationPlain(ag.active.realmPart, heap.ValueRawObject(v)) {
				// A numeric iterator slot identifies an indexed array with the original next method.
				regs[i.A] = heap.Number(0)
				regs[i.A+1] = v
				continue
			}
			it, next := ag.active.getIterator(v, i.C == bytecode.IterAsync)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = it
			regs[i.A+1] = next
		case bytecode.OpIterNext:
			if idx := regs[i.B]; idx.IsUndefined() {
				if int(i.C) == pc {
					regs[i.A] = heap.Undefined
				}
				pc = int(i.C)
				continue
			} else if idx.IsNumber() {
				o := heap.ValueRawObject(regs[i.B+1])
				j := uint32(idx.Number())
				if j >= heap.ObjectLength(o) {
					regs[i.B] = heap.Undefined
					regs[i.B+1] = heap.Undefined
					if int(i.C) == pc {
						regs[i.A] = heap.Undefined
					}
					pc = int(i.C)
					continue
				}
				if v, ok := heap.Element(o, int64(j)); ok {
					heap.ValueUpdateNumber(&regs[i.B], idx.Number()+1)
					regs[i.A] = v
					continue
				}
				// A getter that throws finishes the iterator.
				regs[i.B] = heap.Undefined
				regs[i.B+1] = heap.Undefined
				v := ag.active.plainArrayIteratorIndex(o, j)
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.B] = heap.Number(idx.Number() + 1)
				regs[i.B+1] = heap.RawObjectValue(o)
				regs[i.A] = v
				continue
			}
			{
				// An iterator whose step throws counts as finished, so that it is not closed.
				it, next := regs[i.B], regs[i.B+1]
				regs[i.B] = heap.Undefined
				regs[i.B+1] = heap.Undefined
				v, st := ag.active.iterNext(it, next)
				regs = ag.reload(regs, curFr.base, fp)
				switch st {
				case iterValue:
					regs[i.B] = it
					regs[i.B+1] = next
					regs[i.A] = v
				case iterDone:
					if int(i.C) == pc {
						regs[i.A] = heap.Undefined
					}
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
			// A throw from next, done or an index getter finishes the iterator.
			regs[i.A] = heap.Undefined
			regs[i.A+1] = heap.Undefined
			if it.IsNumber() {
				o, j := heap.ValueRawObject(next), uint32(it.Number())
				if j >= heap.ObjectLength(o) {
					continue
				}
				if _, ok := heap.Element(o, int64(j)); ok {
					regs[i.A] = heap.Number(it.Number() + 1)
					regs[i.A+1] = next
					continue
				}
				ag.active.plainArrayIteratorIndex(o, j)
				it = heap.Number(it.Number() + 1)
			} else if !ag.active.IteratorStep(it, next) {
				it, next = heap.Undefined, heap.Undefined
			}
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = it
			regs[i.A+1] = next
		case bytecode.OpIterRest:
			if heap.PollerInterrupted(&ag.space.Poller) {
				ag.Poll()
			}
			it, next := regs[i.B], regs[i.B+1]
			regs[i.B] = heap.Undefined
			regs[i.B+1] = heap.Undefined
			if it.IsNumber() {
				if a, ok := heap.RealmNewArraySlice(ag.active.realmPart, heap.ValueRawObject(next), uint32(it.Number())); ok {
					regs[i.A] = heap.RawObjectValue(a)
					continue
				}
			}
			a := ag.active.iteratorRest(it, next)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = heap.RawObjectValue(a)
		case bytecode.OpIterNextPair:
			// The elements of the next value go to their registers without the value when nothing
			// can tell. When the step has run and something can tell, the pair becomes the value of
			// the following OpIterNext, which is skipped. Otherwise the instructions after this one
			// step the iterator, which is already cleared when the step found it finished.
			b := fp.Code()[pc].A
			pc++
			curFr.pc = pc
			it, next := regs[i.B], regs[i.B+1]
			if it.IsUndefined() {
				continue
			}
			if it.IsNumber() {
				// A plain array iterated by index, whose element is itself a plain array of at
				// least two elements.
				o, j := heap.ValueRawObject(next), uint32(it.Number())
				if j >= heap.ObjectLength(o) || uint(j) >= uint(heap.ObjectRaw(o).BoxedElemCount()) {
					continue
				}
				e := heap.ValueRawObject(heap.ObjectRaw(o).Elem(int(j)))
				if e == nil || heap.ObjectShape(e) != heap.RealmArrayShape(&ag.active.realm.realmPart) || heap.ObjectLength(e) < 2 || !heap.SpacePairDestructuringPlain(&ag.space, ag.active.realmPart) {
					continue
				}
				raw := heap.ObjectRaw(e)
				var v0, v1 heap.Value
				if raw.BoxedElemCount() >= 2 {
					v0, v1 = raw.Elem(0), raw.Elem(1)
					if v0.IsHole() || v1.IsHole() {
						continue
					}
				} else if nums := raw.Nums(); len(nums) >= 2 {
					v0, v1 = heap.Number(nums[0]), heap.Number(nums[1])
				} else if ints := raw.Ints(); len(ints) >= 2 {
					v0, v1 = heap.Number(float64(ints[0])), heap.Number(float64(ints[1]))
				} else {
					continue
				}
				heap.ValueUpdateNumber(&regs[i.B], it.Number()+1)
				regs[i.A] = v0
				regs[b] = v1
				pc = int(i.C)
				continue
			}
			if next.IsUndefined() || heap.ObjectFn(heap.ValueRawObject(next)) == nil || heap.PollerInterrupted(&ag.space.Poller) {
				continue
			}
			var x, y heap.Value
			var st quiet.PairStep
			pairRealm := ag.active.realmPart
			if !ag.disableQuietKernels {
				if step := iteratorPairStepOf(heap.ObjectFn(heap.ValueRawObject(next)), ag.active.realmPart); step != nil {
					x, y, st = step(heap.IteratorState(it))
					if st == quiet.PairYielded {
						pairRealm = heap.ObjectShape(heap.ValueRawObject(it)).Realm()
					}
					goto pairStepDone
				}
			}
			if heap.ValueRawObject(next) == heap.RealmIntrinsic(&ag.active.realm.realmPart, heap.IntrinsicArrayIteratorPrototypeNext) {
				// Reading an array entry can run JavaScript. A throwing step finishes the iterator.
				regs[i.B] = heap.Undefined
				regs[i.B+1] = heap.Undefined
				x, y, st = ag.active.arrayIteratorPairStep(it, next)
				regs = ag.reload(regs, curFr.base, fp)
				if st != quiet.PairDone {
					regs[i.B] = it
					regs[i.B+1] = next
				}
			} else {
				continue
			}
		pairStepDone:
			switch st {
			case quiet.PairYielded:
				if !heap.SpacePairDestructuringPlain(&ag.space, pairRealm) {
					// The outer iterator has stepped. Supply its pair to the ordinary binding.
					regs[fp.Code()[pc].A] = heap.RawObjectValue(pairRealm.NewArrayPair(x, y))
					pc++
					continue
				}
				regs[i.A] = x
				regs[b] = y
				pc = int(i.C)
			case quiet.PairDone:
				regs[i.B] = heap.Undefined
				regs[i.B+1] = heap.Undefined
			}
			// A finished iterator is left for the step after this instruction.
		case bytecode.OpIterClose:
			it := regs[i.A]
			if heap.ValueRawObject(it) == nil {
				continue
			}
			regs[i.A] = heap.Undefined
			next := regs[i.A+1]
			regs[i.A+1] = heap.Undefined
			pending := i.B >= 0 && heap.ValueRawObject(regs[i.B]) != closeSignal
			if it.IsNumber() {
				ag.active.closePlainArrayIterator(heap.ValueRawObject(next), uint32(it.Number()), pending)
			} else {
				ag.active.iteratorClose(it, pending)
			}
			regs = ag.reload(regs, curFr.base, fp)
		case bytecode.OpIterCall:
			{
				it := regs[i.B]
				m := ag.active.GetMethod(it, fp.Keys()[i.C])
				regs = ag.reload(regs, curFr.base, fp)
				if m == nil {
					regs[i.A] = heap.Undefined
					regs[i.A+1] = heap.False
					continue
				}
				r := ag.active.Call(m, it, regs[i.A])
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.A] = r
				regs[i.A+1] = heap.True
			}
		case bytecode.OpIterReturn:
			{
				it := regs[i.B]
				regs[i.B] = heap.Undefined
				regs[i.B+1] = heap.Undefined
				r, ok := ag.active.iterReturn(it)
				regs = ag.reload(regs, curFr.base, fp)
				regs[i.A] = r
				regs[i.A+1] = heap.Bool(ok)
			}
		case bytecode.OpIterCheckResult:
			if !regs[i.A].IsObject() {
				ag.active.throwNotIterResult(regs[i.A])
			}
		case bytecode.OpIterResultValue:
			{
				v, done := ag.active.iterResultValue(regs[i.B])
				regs = ag.reload(regs, curFr.base, fp)
				if done {
					pc = int(i.C)
					continue
				}
				regs[i.A] = v
			}

		case bytecode.OpUsing, bytecode.OpDisposeBegin, bytecode.OpDisposeStep, bytecode.OpDisposeError, bytecode.OpDisposeEnd:
			var threw bool
			pc, regs, threw = ag.execDisposeOp(ag.active, fp, i, pc, regs)
			if threw {
				goto throw
			}

		case bytecode.OpWith, bytecode.OpPopScope, bytecode.OpResolveName, bytecode.OpGetScoped,
			bytecode.OpSetScoped, bytecode.OpDeleteScoped, bytecode.OpDeleteName,
			bytecode.OpCaptureScopes, bytecode.OpEvalScope, bytecode.OpEvalEnv, bytecode.OpScopeThis, bytecode.OpDeclareEvalVar:
			regs = ag.execDynamicScopeOp(ag.active, fp, i, pc, regs)

		default:
			panic("engine: unknown opcode")
		}
		continue

	arith:
		{
			v := ag.active.arith(i.Op, regs[i.B], regs[i.C])
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
			continue
		}

	arithK:
		{
			var rhs heap.Value
			switch i.Op {
			case bytecode.OpBitOrK, bytecode.OpBitAndK, bytecode.OpShlK, bytecode.OpShrK, bytecode.OpUShrK:
				rhs = heap.Number(float64(i.C))
			default:
				rhs = fp.Consts()[i.C]
			}
			v := ag.active.arith(i.Op.RegOperand(), regs[i.B], rhs)
			regs = ag.reload(regs, curFr.base, fp)
			regs[i.A] = v
			continue
		}

	readProperty:
		{
			base, dst := curFr.base, i.A
			var val heap.Value
			var getter *heap.Object
			switch i.Op {
			case bytecode.OpGetProp, bytecode.OpGetPropChain, bytecode.OpGetPropAdd, bytecode.OpGetMethod, bytecode.OpGetLength, bytecode.OpGetArgsLength:
				val, getter = ag.active.getNamedAtSite(receiver, name, site)
			case bytecode.OpGetIndex, bytecode.OpGetArgsIndex, bytecode.OpIncGetIndex, bytecode.OpPostIncGetIndex:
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
			base := curFr.base
			switch i.Op {
			case bytecode.OpSetProp, bytecode.OpSetLength:
				if setter == nil {
					var ok bool
					setter, ok = ag.active.setNamed(receiver, name, rhs, site)
					if !ok && i.Strict() {
						ag.active.throwReadOnly(receiver, heap.NamedKey(name))
					}
				}
			case bytecode.OpSetGlobal:
				ag.active.setGlobal(fp.Keys()[i.B], rhs, &fp.Globals()[i.C], i.Strict())
			case bytecode.OpPutGlobal:
				ag.active.putGlobal(fp.Keys()[i.B], rhs, &fp.Globals()[i.C], i.Strict())
			case bytecode.OpSetIndex, bytecode.OpSetIndexInt:
				setter = ag.active.setValue(receiver, key, rhs, i.Strict())
			default:
				panic("engine: unexpected property write opcode: " + i.Op.String())
			}
			if setter != nil {
				argBase = curFr.top()
				if !ag.hasStack(argBase + 1) {
					ag.growStack(argBase + 1)
				}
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
		argBase = curFr.top()
		isNew, newTarget = false, nil
		goto call

	forward:
		// A call with the arguments of the running function.
		if validateExec {
			ag.checkFramePC(pc)
		}
		if (i.Op == bytecode.OpCallFwd || i.Op == bytecode.OpTailCallFwd) && (!regs[i.C].IsUndefined() || !heap.SpaceArrayIterationUnmodified(&ag.space, ag.active.realmPart)) {
			args := ag.active.spreadArgs(ag.active.forwardedArguments(i.C))
			ret, isNew, newTarget = i.A, false, nil
			argBase = curFr.top()
			argc = ag.placeSpreadArgs(ag.active, args, argBase, pc)
			regs = ag.reload(regs, curFr.base, fp)
		} else {
			argc, ret, isNew, newTarget = curFr.argc, i.A, false, nil
			argBase = curFr.top()
			if !ag.hasStack(argBase + argc) {
				ag.growStack(argBase + argc)
			}
			regs = ag.reload(regs, curFr.base, fp)
			n := min(argc, fp.Nparams())
			heap.Copy(&ag.Poller, ag.stack[argBase:], slices.Clip(regs)[:n])
			heap.Copy(&ag.Poller, ag.stack[argBase+n:], ag.extraArgs(curFr))
		}
		if i.Op == bytecode.OpTailApplyFwd || i.Op == bytecode.OpTailCallFwd {
			goto tailCall
		}
		goto call

	callRegs:
		argBase = ag.placeCallArgs(firstArgReg, argc, pc)

	call:
		// regs is current and the arguments are on the stack from argBase on.
		{
			if validateExec {
				ag.checkFramePC(pc)
			}
			if heap.PollerInterrupted(&ag.space.Poller) {
				ag.Poll()
				regs = ag.reload(regs, curFr.base, fp)
			}
			if f == nil || heap.ObjectFn(f) == nil {
				ag.active.throwNotCallable(fp, pc, slices.Clip(regs))
			}
			fn := heap.ObjectFn(f)
			if c := fn.Code(); c != nil && !c.IsGenerator() && !c.IsAsync() && (!fn.IsClassConstructor() || isNew || newTarget != nil) {
				if ag.frames.len() >= maxFrames {
					ag.active.ThrowRangeError("maximum call stack size exceeded")
				}
				if site := c.ReturnedProperty(); site != nil && !isNew && newTarget == nil && c.Realm() == fp.Realm() && callThis.IsObject() {
					s := heap.ObjectShape(heap.ValueRawObject(callThis))
					if e := site.EntryPolyAt(s, heap.SpaceProtoEpoch(&ag.space)); e != nil {
						if e.Kind() == heap.CacheOwn || e.Kind() == heap.CacheOwnNum {
							if validateExec {
								ag.active.checkReturnedProperty(c, callThis, e)
							}
							v := heap.ObjectSlot(heap.ValueRawObject(callThis), int(e.Slot()))
							if ret < 0 {
								compoundOld = v
								goto finishCompoundAdd
							}
							regs[ret] = v
							continue
						} else if e.Kind() == heap.CacheProto {
							if validateExec {
								ag.active.checkReturnedProperty(c, callThis, e)
							}
							v := *e.Ref()
							if ret < 0 {
								compoundOld = v
								goto finishCompoundAdd
							}
							regs[ret] = v
							continue
						}
					}
				}
				if c.SimpleNewWrapper() != nil && !isNew && newTarget == nil && c.Realm() == fp.Realm() && !heap.PollerInterrupted(&ag.space.Poller) && ag.frames.len()+1 < maxFrames {
					if v, ok := ag.trySimpleNewWrapper(ag.active, fp, c, ag.stack[argBase:argBase+argc]); ok {
						if ret < 0 {
							compoundOld = v
							goto finishCompoundAdd
						}
						regs[ret] = v
						continue
					}
				}
				base := ag.pushFrame(f, callThis, argBase, argc, ret, isNew, newTarget)
				fp = c
				regs = ag.stack[base : base+c.Nregs()+1]
				pc = 0
				if r := c.ThisReg(); r >= 0 {
					// Do what the first instruction does, and start after it.
					if t := ag.frames.top().this; !c.ThisSloppy() || t.IsObject() {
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
				if !ag.disableQuietKernels && argc == 2 && f == heap.RealmIntrinsic(&ag.active.realm.realmPart, heap.IntrinsicFunctionPrototypeApply) && !callThis.IsUndefined() && heap.ValueRawObject(callThis) == heap.RealmIntrinsic(&ag.active.realm.realmPart, heap.IntrinsicStringPrototypeConcat) {
					arg0, arg1 := ag.stack[argBase], ag.stack[argBase+1]
					if arg0.IsString() && arg1.IsObject() && heap.ObjectElemCount(heap.ValueRawObject(arg1)) <= MaxCallArgs {
						if v, ok := heap.RealmConcatASCIIStringsFromArray(ag.active.realmPart, arg0, heap.ValueRawObject(arg1)); ok {
							regs[ret] = v
							if i.Op == bytecode.OpCall || i.Op == bytecode.OpCallUndef {
								enterQuiet = true
							}
							continue
						}
					}
				}
				if !ag.disableQuietKernels && info.Native().HasFast() {
					k := nativeFastOf(info.Native())
					canQuiet := (i.Op == bytecode.OpCall || i.Op == bytecode.OpCallUndef || i.Op == bytecode.OpCall1 || i.Op == bytecode.OpCallGlobal1) &&
						info.Realm() == ag.active.realmPart && info.Extremum() == extremumNone &&
						f != heap.RealmIntrinsic(&ag.active.realm.realmPart, heap.IntrinsicArrayPrototypePush) &&
						f != heap.RealmIntrinsic(&ag.active.realm.realmPart, heap.IntrinsicArrayPrototypePop) &&
						k.contract.Frame == FrameUnobservable && (k.contract.Pace == PaceShort || k.contract.Pace == PacePolled)
					if argc == 1 && k.number1 != nil {
						if a := ag.stack[argBase]; a.IsNumber() {
							heap.SetNumber(&regs[ret], k.number1(a.Number()))
							if canQuiet {
								enterQuiet = true
							}
							continue
						}
					} else if argc == 2 && k.number2 != nil {
						if a, b := ag.stack[argBase], ag.stack[argBase+1]; a.IsNumber() && b.IsNumber() {
							heap.SetNumber(&regs[ret], k.number2(a.Number(), b.Number()))
							if canQuiet {
								enterQuiet = true
							}
							continue
						}
					}
					// Numeric kernels cannot observe the frame. Record the call for the other paths.
					if !methodDeclined && info.Realm() == ag.active.realmPart {
						discard := (i.Op == bytecode.OpCall || i.Op == bytecode.OpCallUndef || i.Op == bytecode.OpCallCall || i.Op == bytecode.OpCall1 || i.Op == bytecode.OpCallGlobal1) && i.UnusedResult()
						if v, ok := k.callMethod(info.Realm(), callThis, ag.stack[argBase:argBase+argc:argBase+argc], discard); ok {
							if ret < 0 {
								compoundOld = v
								goto finishCompoundAdd
							}
							regs[ret] = v
							if canQuiet {
								enterQuiet = true
							}
							continue
						}
					}
				} else {
				}
				if r := info.Realm(); r == ag.active.realmPart {
					switch f {
					case heap.RealmIntrinsic(r, heap.IntrinsicFunctionPrototypeCall):
						if callThis.IsCallable() {
							ag.PollStep()
							f = heap.ValueRawObject(callThis)
							if argc > 0 {
								callThis = ag.stack[argBase]
								argBase++
								argc--
							} else {
								callThis = heap.Undefined
							}
							goto call
						}
					case heap.RealmIntrinsic(r, heap.IntrinsicFunctionPrototypeApply):
						if callThis.IsCallable() {
							thisArg := heap.Undefined
							if argc > 0 {
								thisArg = ag.stack[argBase]
							}
							var a heap.Value
							hasList := false
							if argc > 1 {
								if a = ag.stack[argBase+1]; !a.IsNullish() {
									if !a.IsObject() {
										break
									}
									hasList = true
								}
							}
							ag.PollStep()
							f, callThis = heap.ValueRawObject(callThis), thisArg
							argBase = curFr.top()
							if !hasList {
								argc = 0
							} else {
								argc = ag.active.unpackApplyArgs(r, a, argBase, 0)
								regs = ag.reload(regs, curFr.base, fp)
							}
							goto call
						}
					}
				}
				// A native function of the current realm and a proxy are called directly.
				if info.Realm() == ag.active.realmPart || info.Realm() == nil {
					if !ag.hasStack(argBase + argc) {
						ag.growStack(argBase + argc)
					}
					saved := ag.sp
					ag.sp = argBase + argc
					r := ag.active.invokeNative(f, callThis, ag.stack[argBase:argBase+argc:argBase+argc], nil)
					if argBase >= saved && argc == 1 {
						ag.stack[argBase] = heap.Value{}
					}
					ag.sp = saved
					regs = ag.reload(regs, curFr.base, fp)
					if ret < 0 {
						compoundOld = r
						goto finishCompoundAdd
					}
					regs[ret] = r
					continue
				}
			} else {
			}
			if fn.Bound() != nil && !isNew && newTarget == nil && len(fn.Bound().Args()) == 0 {
				f, callThis = ag.unbindPlain(f)
				goto call
			}
			if c := fn.Code(); c != nil && c.IsGenerator() && !c.IsAsync() && fn.Bound() == nil {
				// Run the generator up to its initial suspension as an ordinary frame.
				ag.active.pushGenerator(f, callThis, ag.stack[argBase:argBase+argc], ret)
				fr := ag.frames.top()
				fp = fr.fp
				regs = fr.gen.regs
				pc = 0
				if fp.Realm() != ag.active.realmPart {
					goto enter
				}
				continue
			}
			if !ag.hasStack(argBase + argc) {
				ag.growStack(argBase + argc)
			}
			saved := ag.sp
			ag.sp = argBase + argc
			r := ag.active.callSlow(f, callThis, ag.stack[argBase:argBase+argc:argBase+argc], isNew, newTarget)
			if argBase >= saved && argc == 1 {
				ag.stack[argBase] = heap.Value{}
			}
			ag.sp = saved
			regs = ag.reload(regs, curFr.base, fp)
			if ret < 0 {
				compoundOld = r
				goto finishCompoundAdd
			}
			regs[ret] = r
			continue
		}

	finishCompoundAdd:
		// Complete OpAddProp, OpAddIndexInt, or OpAddIndex after reading its property value.
		if fp.Realm() != ag.active.realmPart {
			if cx, ok := heap.RealmOwner(fp.Realm()).(*ExecutionContext); ok {
				ag.install(cx)
			}
		}
		{
			curFr = ag.frames.top()
			base := curFr.base
			ci := &fp.Code()[pc-1]
			v := regs[ci.A]
			res := ag.active.addValues(compoundOld, regs[ci.C])
			regs = ag.reload(regs, base, fp)
			fp.SyncSpaceEpoch(&ag.space)
			switch ci.Op {
			case bytecode.OpAddProp:
				name := fp.Keys()[ci.B]
				var ok bool
				setter, ok = ag.active.setNamed(v, name, res, &fp.Caches()[ci.B])
				if !ok && ci.Strict() {
					ag.active.throwReadOnly(v, heap.NamedKey(name))
				}
			case bytecode.OpAddIndexInt:
				setter = ag.active.setValue(v, heap.Number(float64(ci.B)), res, ci.Strict())
			case bytecode.OpAddIndex:
				setter = ag.active.setValue(v, regs[ci.B], res, ci.Strict())
			default:
				panic("engine: unexpected compound add opcode: " + ci.Op.String())
			}
			if setter != nil {
				argBase = curFr.top()
				if !ag.hasStack(argBase + 1) {
					ag.growStack(argBase + 1)
				}
				ag.stack[argBase] = res
			}
			regs = ag.reload(regs, base, fp)
			if setter != nil {
				f, callThis, argc, ret, isNew, newTarget = setter, v, 1, int32(fp.Nregs()), false, nil
				goto call
			}
			continue
		}

	tailCall:
		// A call in tail position, whose arguments are on the stack from argBase on.
		{
			if validateExec {
				ag.checkFramePC(pc)
			}
			n := ag.frames.len() - 1
			cur := curFr
			if f == nil || heap.ObjectFn(f) == nil || cur.isNew || cur.newTarget != nil {
				regs = ag.reload(regs, curFr.base, fp)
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
				dst, src := ag.stack[start:start+argc], ag.stack[argBase:argBase+argc]
				if !tryCopyArgs(dst, src) {
					copyWithinSlow(ag.active, dst, src, start > argBase)
				}
			}
			*cur = frame{}
			ag.frames.pop()
			if validateExec {
				ag.checks.forget(n)
			}
			argBase = start
			ag.sp = start + argc
			if ag.sp < end {
				if slots := ag.stack[ag.sp:end]; !tryClearArgs(slots) {
					poll.Clear(&ag.Poller, slots)
				}
			}
			var ucx *ExecutionContext
			ucx, f, callThis, argBase, argc = ag.active.unbind(f, callThis, argBase, argc)
			if ucx != ag.active {
				ag.install(ucx)
			}
			if ag.active.replaceFrame(f, callThis, start, argBase, argc, callerRet) {
				fr := ag.frames.top()
				fp = fr.fp
				regs = ag.stack[fr.base : fr.base+fp.Nregs()+1]
				pc = 0
				if fp.Realm() != ag.active.realmPart {
					goto enter
				}
				continue
			}
			if !ag.hasStack(argBase + argc) {
				ag.growStack(argBase + argc)
			}
			ag.sp = argBase + argc
			r := ag.active.callSlow(f, callThis, ag.stack[argBase:argBase+argc:argBase+argc], false, nil)
			if end := ag.sp; start < end {
				if slots := ag.stack[start:end]; !tryClearArgs(slots) {
					poll.Clear(&ag.Poller, slots)
				}
			}
			if n == stop {
				ag.sp = start
				return r, execReturn
			}
			fr := ag.frames.at(n - 1)
			fp = fr.fp
			pc = fr.pc
			regs = fr.registers(ag.stack)
			ag.sp = fr.top()
			if callerRet < 0 {
				compoundOld = r
				goto finishCompoundAdd
			}
			regs[callerRet] = r
			if fp.Realm() != ag.active.realmPart {
				goto enter
			}
			continue
		}

	construct:
		// new f(...) for anything but a plain constructor function.
		{
			if validateExec {
				ag.checkFramePC(pc)
			}
			if f == nil || heap.ObjectFn(f) == nil || !ag.active.IsConstructor(f) {
				ag.active.throwNotConstructor(fp, pc, slices.Clip(regs))
			}
			if !ag.hasStack(argBase + argc) {
				ag.growStack(argBase + argc)
			}
			saved := ag.sp
			ag.sp = argBase + argc
			r := ag.active.Construct(f, ag.stack[argBase:argBase+argc:argBase+argc], f)
			ag.sp = saved
			regs = ag.reload(regs, curFr.base, fp)
			regs[ret] = heap.RawObjectValue(r)
			continue
		}

	superCall:
		// super(...): f is the super constructor and newTarget the new.target of the running one.
		{
			if validateExec {
				ag.checkFramePC(pc)
			}
			parent := f
			if parent == nil || heap.ObjectFn(parent) == nil || !ag.active.IsConstructor(parent) {
				ag.active.ThrowTypeError("super constructor is not a constructor")
			}
			if pfn := heap.ObjectFn(parent); pfn.Code() != nil && pfn.Bound() == nil && pfn.Info() == nil &&
				!pfn.Code().IsGenerator() && !pfn.Code().IsAsync() && pfn.Code().Realm() == fp.Realm() &&
				!heap.PollerInterrupted(&ag.space.Poller) && ag.frames.len() < maxFrames {
				pCode := pfn.Code()
				if !pCode.IsPrepared() {
					pCode.Prepare()
				}
				var superThis heap.Value
				superIsNew := !pfn.IsDerived()
				if superIsNew {
					if !ag.hasStack(argBase + argc) {
						ag.growStack(argBase + argc)
					}
					saved := ag.sp
					ag.sp = argBase + argc
					proto := ag.active.GetPrototypeFromConstructor(newTarget, heap.IntrinsicObjectPrototype)
					ag.sp = saved
					shape := heap.SpaceShapeForRealm(ag.active.space, proto, pCode.Realm())
					superThis = heap.RawObjectValue(heap.NewInstance(shape))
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
			if !ag.hasStack(argBase + argc) {
				ag.growStack(argBase + argc)
			}
			saved := ag.sp
			ag.sp = argBase + argc
			r := ag.active.Construct(parent, ag.stack[argBase:argBase+argc:argBase+argc], newTarget)
			ag.sp = saved
			regs = ag.reload(regs, curFr.base, fp)
			regs[ret] = heap.RawObjectValue(r)
			continue
		}

	throw:
		if v, st := ag.unwind(stop); st != execCatch {
			return v, st
		}
		if heap.PollerInterrupted(&ag.space.Poller) {
			ag.Poll()
		}
		{
			fr := ag.frames.top()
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
		if cx, ok := heap.RealmOwner(fp.Realm()).(*ExecutionContext); ok {
			ag.install(cx)
		}
	}
}
