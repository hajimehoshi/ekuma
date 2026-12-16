// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"math"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/quiet"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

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
					if c.Kind() == storage.CacheOwn && fp.Realm().CanCacheObject(proto.RawObject()) && fp.Realm().CanCacheShape(shape) {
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
			pc++
			ag.active.addClassElementOp(slices.Clip(regs), i, &fp.Code()[pc-1])
			regs = ag.reload(regs, ag.frameBase(), fp)
		case bytecode.OpCheckThisUninit:
			if regs[i.A].RawObject() != tdzObject {
				ag.frames[len(ag.frames)-1].pc = pc
				ag.active.ThrowReferenceError("super constructor may only be called once")
			}
		case bytecode.OpRequireCoercible:
			if regs[i.A].IsNullish() {
				ag.frames[len(ag.frames)-1].pc = pc
				if regs[i.A].IsUndefined() {
					ag.active.ThrowTypeError("cannot destructure 'undefined' as it is undefined")
				}
				ag.active.ThrowTypeError("cannot destructure 'null' as it is null")
			}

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
			switch i.Op {
			case bytecode.OpBitOrK, bytecode.OpBitAndK, bytecode.OpShlK, bytecode.OpShrK, bytecode.OpUShrK:
				rhs = storage.Number(float64(i.C))
			default:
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
