// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"math"
	"slices"
	"time"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/collection"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func stringToNumberFast(v storage.Value, poll func()) float64 {
	if n := len(v.RawObject().Text()); n > 0 && n <= shortstrings.MaxBytes {
		if f, ok := shortstrings.ParseShortFloat(v.ShortStringBits(), n); ok {
			return f
		}
	}
	return numconv.StringToNumber(v.Str(), poll)
}

// execQuiet continues an eligible frame after a non-reentering operation succeeds.
// It returns the PC of the first instruction it leaves to regular dispatch.
func (ag *agent) execQuiet(cx *ExecutionContext, fp *storage.FuncProto, pc int, regs []storage.Value) int {
	curFr := &ag.frames[len(ag.frames)-1]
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
		case bytecode.OpMove:
			regs[i.A] = regs[i.B]
		case bytecode.OpSeal:
			regs[i.A].Seal()
		case bytecode.OpNewObject:
			if i.FuseNext && !ag.Interrupted() {
				next := &code[pc]
				if src := regs[next.B]; src.IsObject() {
					if clone, ok := cx.CloneOrdinaryObject(src.RawObject()); ok {
						regs[i.A] = storage.RawObjectValue(clone)
						pc++
						continue
					}
				}
			}
			if i.B != 0 {
				regs[i.A] = storage.RawObjectValue(cx.NewOrdinaryObjectWithTailRoom(int(i.C)))
				continue
			}
			regs[i.A] = storage.RawObjectValue(cx.NewEmptyObjectWithRoom(int(i.C)))
		case bytecode.OpCopyProps:
			src := regs[i.B]
			if !src.IsObject() || !regs[i.A].RawObject().TakeDataProperties(src.RawObject()) {
				goto retry
			}
		case bytecode.OpGetGlobal, bytecode.OpGetGlobalStrict, bytecode.OpGetGlobalOrUndef, bytecode.OpGetGlobalOrUndefStrict:
			c := &fp.Globals()[i.C]
			if c.Holder() == nil || c.Holder().Shape() != c.Shape() {
				goto retry
			}
			if validateExec {
				cx.checkGlobalHit(fp, pc-1, fp.Keys()[i.B], c, false)
			}
			regs[i.A] = *c.Ref()
		case bytecode.OpSetGlobal, bytecode.OpSetGlobalStrict, bytecode.OpPutGlobal, bytecode.OpPutGlobalStrict:
			c := &fp.Globals()[i.C]
			if c.Holder() == nil || c.Holder().Shape() != c.Shape() {
				goto retry
			}
			if validateExec {
				cx.checkGlobalHit(fp, pc-1, fp.Keys()[i.B], c, true)
			}
			*c.Ref() = regs[i.A]
		case bytecode.OpGetUpval:
			regs[i.A] = curFr.cl.Fn().Upvals()[i.B].Get()
		case bytecode.OpSetUpval:
			curFr.cl.Fn().Upvals()[i.B].Set(regs[i.A])
		case bytecode.OpGetProp, bytecode.OpGetPropChain, bytecode.OpGetPropAdd, bytecode.OpGetMethod, bytecode.OpGetLength:
			v := regs[i.B]
			o := v.RawObject()
			if o == nil {
				goto retry
			}
			if i.Op == bytecode.OpGetLength {
				var n float64
				switch o.Kind() {
				case storage.KindArray:
					n = float64(o.Length())
				case storage.KindString:
					n = float64(v.StringLength())
				default:
					goto cachedRead
				}
				if validateExec {
					cx.checkLengthHit(fp, pc-1, v, n)
				}
				storage.SetNumber(&regs[i.A], n)
				continue
			}
		cachedRead:
			if o == storage.NumberObject {
				o = cx.realm.Intrinsic(storage.IntrinsicNumberPrototype)
			}
			e := fp.Caches()[i.C].EntryPoly(o.Shape())
			if e == nil {
				goto retry
			}
			var value storage.Value
			switch {
			case e.Kind() == storage.CacheOwn:
				value = e.OwnValue(o)
			case e.Kind() == storage.CacheProto && e.Epoch() == cx.ProtoEpoch():
				value = *e.Ref()
			default:
				goto retry
			}
			if validateExec {
				key := cx.Key(storage.KeyLength)
				if i.Op != bytecode.OpGetLength {
					key = fp.Keys()[i.C]
				}
				cx.checkEntryRead(fp, pc-1, v, o, key, e)
			}
			regs[i.A] = value
			if i.Op == bytecode.OpGetMethod {
				regs[i.A+1] = v
				n := &code[pc]
				if n.Op == bytecode.OpCall && n.B == i.A {
					f := value.RawObject()
					argc := int(n.C)
					if argc == 0 && f != nil && !ag.Interrupted() && f == cx.realm.Intrinsic(storage.IntrinsicDateNow) && !cx.realmPart.HasHostClock() {
						const maxTimeMillis = 8.64e15
						ms := time.Now().UnixMilli()
						if ms > maxTimeMillis {
							ms = maxTimeMillis
						} else if ms < -maxTimeMillis {
							ms = -maxTimeMillis
						}
						storage.SetNumber(&regs[n.A], float64(ms))
						pc++
						continue
					}
					if result, ok, _ := cx.quietCall(f, v, regs, int(n.B)+2, argc, pc+1, n.Discard()); ok {
						regs[n.A] = result
						pc++
						continue
					}
					// The method read is complete. The call is the next unchecked instruction.
					return pc
				}
			}
		case bytecode.OpGetIndex, bytecode.OpGetIndexInt:
			j := int64(i.C)
			if i.Op == bytecode.OpGetIndex {
				k := regs[i.C]
				if k.IsNumber() {
					idx := uint32(k.Number())
					if float64(idx) != k.Number() || idx > storage.MaxArrayIndex {
						goto retry
					}
					j = int64(idx)
				} else if k.IsString() {
					if idx, ok := k.KnownArrayIndex(); ok {
						j = int64(idx)
					} else if n := len(k.RawObject().Text()); n > 0 && n <= shortstrings.MaxBytes {
						data := k.ShortStringBits()
						if n != 1 && byte(data) == '0' {
							goto retry
						}
						idx, ok := shortstrings.ParseDecimal(data, n)
						if !ok {
							goto retry
						}
						j = int64(idx)
					} else {
						goto retry
					}
				} else {
					goto retry
				}
			}
			v := regs[i.B]
			if v.IsString() {
				if j < 0 || j >= int64(v.StringLength()) {
					goto retry
				}
				regs[i.A] = cx.UnitString(v.UnitAt(int(j)))
				continue
			}
			if !v.IsObject() {
				goto retry
			}
			if result, ok := storage.Element(v.RawObject(), j); ok {
				regs[i.A] = result
				if i.FuseNext && result.IsNumber() && code[pc].Op == bytecode.OpAdd {
					n := &code[pc]
					if x, y := regs[n.B], regs[n.C]; x.IsNumber() && y.IsNumber() {
						if validateExec {
							ag.checkStep(fp, pc, slices.Clip(regs))
						}
						storage.SetNumber(&regs[n.A], x.Number()+y.Number())
						pc++
					}
				}
				continue
			}
			goto retry
		case bytecode.OpSetIndex, bytecode.OpSetIndexStrict, bytecode.OpSetIndexInt, bytecode.OpSetIndexIntStrict:
			j := int64(i.B)
			if i.Op == bytecode.OpSetIndex || i.Op == bytecode.OpSetIndexStrict {
				k := regs[i.B]
				if !k.IsNumber() {
					goto retry
				}
				idx := uint32(k.Number())
				if float64(idx) != k.Number() || idx > storage.MaxArrayIndex {
					goto retry
				}
				j = int64(idx)
			}
			o := regs[i.A].RawObject()
			if o == nil || o.Kind() != storage.KindArray {
				goto retry
			}
			v := regs[i.C]
			// Changing the element storage can poll while copying existing elements.
			curFr.pc = pc
			if o.SetElement(j, v) {
				continue
			}
			if j == int64(o.Length()) {
				if _, ok := cx.AppendElement(o, v); ok {
					continue
				}
			}
			goto retry
		case bytecode.OpAdd:
			x, y := regs[i.B], regs[i.C]
			if x.IsNumber() && y.IsNumber() {
				if i.A == i.B {
					regs[i.A].UpdateNumber(x.Number() + y.Number())
				} else {
					storage.SetNumber(&regs[i.A], x.Number()+y.Number())
				}
				continue
			}
			if x.IsBigInt64() && y.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				if sum, ok := storage.Add64(x.BigInt64Value(), y.BigInt64Value()); ok {
					storage.SetBigInt64(&regs[i.A], sum)
					continue
				}
			}
			if x.IsBigInt() && y.IsBigInt() {
				curFr.pc = pc
				regs[i.A] = cx.addSubBigInts(x, y, false, i.Accumulate())
				continue
			}
			if result, ok := cx.concatPrimitive(x, y, pc); ok {
				regs[i.A] = result
				continue
			}
			goto retry
		case bytecode.OpPrependK:
			x, y := regs[i.A], fp.Consts()[i.B]
			if x.IsString() {
				curFr.pc = pc
				if i.C != 0 {
					regs[i.A] = cx.Concat(y, x)
				} else if x.RawObject().Flags()&storage.ObjExclusive == 0 || !cx.prependInPlace(x, y) {
					regs[i.A] = cx.Prepend(x, y)
				}
				continue
			}
			if x.IsNumber() && y.StringByteLength() == 0 {
				regs[i.A] = cx.NumberToString(x.Number())
				continue
			}
			goto retry
		case bytecode.OpConcatK:
			x, suffix := regs[i.B], fp.Consts()[i.C]
			if x.IsString() {
				if v, ok := cx.ExtendTailASCII(x.RawObject(), suffix, false); ok {
					regs[i.A] = v
					continue
				}
				curFr.pc = pc
				regs[i.A] = cx.Concat(x, suffix)
				continue
			}
			if x.IsNumber() && suffix.StringByteLength() == 0 {
				regs[i.A] = cx.NumberToString(x.Number())
				continue
			}
			goto retry
		case bytecode.OpMulAdd:
			x, y := regs[i.B], regs[i.C]
			if x.IsNumber() && y.IsNumber() {
				prod := float64(x.Number() * y.Number())
				n := &code[pc]
				if n.B == i.A {
					if z := regs[n.C]; z.IsNumber() {
						storage.SetNumber(&regs[i.A], prod)
						storage.SetNumber(&regs[n.A], prod+z.Number())
						pc++
						continue
					}
				} else if z := regs[n.B]; z.IsNumber() {
					storage.SetNumber(&regs[i.A], prod)
					storage.SetNumber(&regs[n.A], z.Number()+prod)
					pc++
					continue
				}
				storage.SetNumber(&regs[i.A], prod)
				continue
			}
			if x.IsBigInt() {
				if !cx.tryMulAddBigInts(regs, code, pc-1) {
					goto retry
				}
				pc++
				continue
			}
			fallthrough
		case bytecode.OpMulSub:
			if i.Op == bytecode.OpMulSub {
				x, y := regs[i.B], regs[i.C]
				if x.IsNumber() && y.IsNumber() {
					prod := float64(x.Number() * y.Number())
					n := &code[pc]
					if z := regs[n.B]; z.IsNumber() {
						storage.SetNumber(&regs[i.A], prod)
						storage.SetNumber(&regs[n.A], z.Number()-prod)
						pc++
						continue
					}
					storage.SetNumber(&regs[i.A], prod)
					continue
				}
				if x.IsBigInt64() && y.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
					if prod, ok := storage.ArithBigInt64(bytecode.OpMul, x.BigInt64Value(), y.BigInt64Value()); ok {
						n := &code[pc]
						if z := regs[n.B]; z.IsBigInt64() {
							if diff, ok := storage.Sub64(z.BigInt64Value(), prod.BigInt64Value()); ok {
								regs[i.A] = prod
								storage.SetBigInt64(&regs[n.A], diff)
								pc++
								continue
							}
						}
						regs[i.A] = prod
						continue
					}
				}
				goto retry
			}
			fallthrough
		case bytecode.OpAddK, bytecode.OpSubK, bytecode.OpMulK, bytecode.OpDivK, bytecode.OpModK,
			bytecode.OpSub, bytecode.OpMul, bytecode.OpDiv, bytecode.OpMod:
			x := regs[i.B]
			if !x.IsNumber() {
				if x.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
					switch i.Op {
					case bytecode.OpSub, bytecode.OpMul, bytecode.OpDiv, bytecode.OpMod:
						if v := regs[i.C]; v.IsBigInt64() {
							if r, ok := storage.ArithBigInt64(i.Op, x.BigInt64Value(), v.BigInt64Value()); ok {
								regs[i.A] = r
								continue
							}
						}
					}
				}
				if (i.Op == bytecode.OpSub || i.Op == bytecode.OpSubK) && x.IsString() {
					var y float64
					if i.Op == bytecode.OpSubK {
						y = fp.Consts()[i.C].Number()
					} else {
						v := regs[i.C]
						if v.IsNumber() {
							y = v.Number()
						} else if v.IsString() {
							curFr.pc = pc
							y = stringToNumberFast(v, cx.Poll)
						} else {
							goto retry
						}
					}
					curFr.pc = pc
					storage.SetNumber(&regs[i.A], stringToNumberFast(x, cx.Poll)-y)
					continue
				}
				goto retry
			}
			var y float64
			switch i.Op {
			case bytecode.OpAddK, bytecode.OpSubK, bytecode.OpMulK, bytecode.OpDivK, bytecode.OpModK:
				y = fp.Consts()[i.C].Number()
			default:
				v := regs[i.C]
				if !v.IsNumber() {
					if i.Op == bytecode.OpSub && v.IsString() {
						curFr.pc = pc
						storage.SetNumber(&regs[i.A], x.Number()-stringToNumberFast(v, cx.Poll))
						continue
					}
					goto retry
				}
				y = v.Number()
			}
			var result float64
			switch i.Op {
			case bytecode.OpAddK:
				result = x.Number() + y
			case bytecode.OpSub, bytecode.OpSubK:
				result = x.Number() - y
			case bytecode.OpMul, bytecode.OpMulAdd, bytecode.OpMulK:
				result = float64(x.Number() * y)
			case bytecode.OpDiv, bytecode.OpDivK:
				result = x.Number() / y
			default:
				if xi, yi := int32(x.Number()), int32(y); (xi > 0 || math.Float64bits(x.Number()) == 0) && yi > 0 && float64(xi) == x.Number() && float64(yi) == y {
					result = float64(xi % yi)
					break
				}
				result = math.Mod(x.Number(), y)
			}
			storage.SetNumber(&regs[i.A], result)
		case bytecode.OpNeg:
			x := regs[i.B]
			if x.IsNumber() {
				storage.SetNumber(&regs[i.A], -x.Number())
				continue
			}
			if x.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				if xi := x.BigInt64Value(); xi != math.MinInt64 {
					storage.SetBigInt64(&regs[i.A], -xi)
					continue
				}
			}
			goto retry
		case bytecode.OpBitNot:
			x := regs[i.B]
			if x.IsNumber() {
				if ai, ok := numconv.TruncInt64(x.Number()); ok {
					storage.SetNumber(&regs[i.A], float64(^int32(ai)))
					continue
				}
				goto retry
			}
			if x.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
				storage.SetBigInt64(&regs[i.A], ^x.BigInt64Value())
				continue
			}
			goto retry
		case bytecode.OpPlus:
			x := regs[i.B]
			if x.IsNumber() {
				regs[i.A] = x
				continue
			}
			if x.IsString() {
				curFr.pc = pc
				storage.SetNumber(&regs[i.A], stringToNumberFast(x, cx.Poll))
				continue
			}
			goto retry
		case bytecode.OpBitOrK:
			x := regs[i.B]
			if x.IsNumber() {
				if ai, ok := numconv.TruncInt64(x.Number()); ok {
					res := float64(int32(ai) | i.C)
					if i.A == i.B {
						regs[i.A].UpdateNumber(res)
					} else {
						storage.SetNumber(&regs[i.A], res)
					}
					continue
				}
				goto retry
			}
			if x.IsString() {
				if n := len(x.RawObject().Text()); n > 0 && n <= shortstrings.MaxBytes {
					if u, ok := shortstrings.ParseDecimal(x.ShortStringBits(), n); ok {
						storage.SetNumber(&regs[i.A], float64(int32(u)|i.C))
						continue
					}
				}
				curFr.pc = pc
				a := numconv.ToInt32(stringToNumberFast(x, cx.Poll))
				storage.SetNumber(&regs[i.A], float64(a|i.C))
				continue
			}
			goto retry
		case bytecode.OpBitAnd, bytecode.OpBitOr, bytecode.OpBitXor, bytecode.OpShl, bytecode.OpShr, bytecode.OpUShr,
			bytecode.OpBitAndK, bytecode.OpShlK, bytecode.OpShrK, bytecode.OpUShrK:
			x := regs[i.B]
			var ai int64
			if !x.IsNumber() {
				if x.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
					switch i.Op {
					case bytecode.OpBitAnd, bytecode.OpBitOr, bytecode.OpBitXor, bytecode.OpShl, bytecode.OpShr:
						if v := regs[i.C]; v.IsBigInt64() {
							if r, ok := storage.ArithBigInt64(i.Op, x.BigInt64Value(), v.BigInt64Value()); ok {
								regs[i.A] = r
								continue
							}
						}
					}
				}
				if i.Op == bytecode.OpBitOr && x.IsString() {
					var b int32
					v := regs[i.C]
					if v.IsNumber() {
						b = numconv.ToInt32(v.Number())
					} else if v.IsString() {
						curFr.pc = pc
						b = numconv.ToInt32(stringToNumberFast(v, cx.Poll))
					} else {
						goto retry
					}
					curFr.pc = pc
					a := numconv.ToInt32(stringToNumberFast(x, cx.Poll))
					storage.SetNumber(&regs[i.A], float64(a|b))
					continue
				}
				goto retry
			}
			var ok bool
			if ai, ok = numconv.TruncInt64(x.Number()); !ok {
				goto retry
			}
			var b int32
			switch i.Op {
			case bytecode.OpBitAndK, bytecode.OpShlK, bytecode.OpShrK, bytecode.OpUShrK:
				b = i.C
			default:
				v := regs[i.C]
				if !v.IsNumber() {
					if i.Op == bytecode.OpBitOr && v.IsString() {
						curFr.pc = pc
						b := numconv.ToInt32(stringToNumberFast(v, cx.Poll))
						storage.SetNumber(&regs[i.A], float64(int32(ai)|b))
						continue
					}
					goto retry
				}
				bi, ok := numconv.TruncInt64(v.Number())
				if !ok {
					goto retry
				}
				b = int32(bi)
			}
			a := int32(ai)
			var result float64
			switch i.Op {
			case bytecode.OpBitAnd, bytecode.OpBitAndK:
				result = float64(a & b)
			case bytecode.OpBitOr:
				result = float64(a | b)
			case bytecode.OpBitXor:
				result = float64(a ^ b)
			case bytecode.OpShl, bytecode.OpShlK:
				result = float64(a << (uint32(b) & 31))
			case bytecode.OpShr, bytecode.OpShrK:
				result = float64(a >> (uint32(b) & 31))
			case bytecode.OpUShr, bytecode.OpUShrK:
				result = float64(uint32(a) >> (uint32(b) & 31))
			}
			storage.SetNumber(&regs[i.A], result)
		case bytecode.OpInc, bytecode.OpDec, bytecode.OpPostInc, bytecode.OpPostDec:
			x := regs[i.B]
			if !x.IsNumber() {
				if x.IsBigInt64() && ag.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
					delta := int64(1)
					if i.Op == bytecode.OpDec || i.Op == bytecode.OpPostDec {
						delta = -1
					}
					if s, ok := storage.Add64(x.BigInt64Value(), delta); ok {
						if i.Op == bytecode.OpPostInc || i.Op == bytecode.OpPostDec {
							regs[i.A] = x
							storage.SetBigInt64(&regs[i.B], s)
						} else {
							storage.SetBigInt64(&regs[i.A], s)
						}
						if i.FuseNext {
							n := &code[pc]
							if bytecode.OpLoopLt <= n.Op && n.Op <= bytecode.OpLoopGeK {
								if validateExec {
									ag.checkStep(fp, pc, slices.Clip(regs))
								}
								i = n
								pc++
								goto loopCompare
							}
						}
						continue
					}
				}
				goto retry
			}
			delta := 1.0
			if i.Op == bytecode.OpDec || i.Op == bytecode.OpPostDec {
				delta = -1
			}
			if i.Op == bytecode.OpPostInc || i.Op == bytecode.OpPostDec {
				if i.A != i.B {
					storage.SetNumber(&regs[i.A], x.Number())
				}
				regs[i.B].UpdateNumber(x.Number() + delta)
			} else if i.A == i.B {
				regs[i.A].UpdateNumber(x.Number() + delta)
			} else {
				storage.SetNumber(&regs[i.A], x.Number()+delta)
			}
			if i.FuseNext {
				n := &code[pc]
				if bytecode.OpLoopLt <= n.Op && n.Op <= bytecode.OpLoopGeK {
					if validateExec {
						ag.checkStep(fp, pc, slices.Clip(regs))
					}
					i = n
					pc++
					goto loopCompare
				}
			}
		case bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe:
			x, y := regs[i.B], regs[i.C]
			if x.IsNumber() && y.IsNumber() {
				var r bool
				switch i.Op {
				case bytecode.OpLt:
					r = x.Number() < y.Number()
				case bytecode.OpLe:
					r = x.Number() <= y.Number()
				case bytecode.OpGt:
					r = x.Number() > y.Number()
				case bytecode.OpGe:
					r = x.Number() >= y.Number()
				}
				regs[i.A] = storage.Bool(r)
				continue
			}
			if x.IsBigInt64() && y.IsBigInt64() {
				cmp := storage.CompareInt64s(x.BigInt64Value(), y.BigInt64Value())
				var r bool
				switch i.Op {
				case bytecode.OpLt:
					r = cmp == storage.CmpLess
				case bytecode.OpLe:
					r = cmp != storage.CmpGreater
				case bytecode.OpGt:
					r = cmp == storage.CmpGreater
				case bytecode.OpGe:
					r = cmp != storage.CmpLess
				}
				regs[i.A] = storage.Bool(r)
				continue
			}
			goto retry
		case bytecode.OpJump:
			if int(i.A) < pc && ag.Interrupted() {
				goto retry
			}
			pc = int(i.A)
		case bytecode.OpJumpIf, bytecode.OpJumpIfNot, bytecode.OpLoopIf:
			if storage.ToBoolean(regs[i.B]) == (i.Op != bytecode.OpJumpIfNot) {
				if i.Op == bytecode.OpLoopIf && ag.Interrupted() {
					goto retry
				}
				pc = int(i.A)
			}
		case bytecode.OpLoopLt, bytecode.OpLoopLe, bytecode.OpLoopGt, bytecode.OpLoopGe,
			bytecode.OpLoopLtK, bytecode.OpLoopLeK, bytecode.OpLoopGtK, bytecode.OpLoopGeK:
			goto loopCompare
		case bytecode.OpCall, bytecode.OpCallUndef:
			b := int(i.B)
			argc := int(i.C)
			f := regs[b].RawObject()
			this := regs[b+1]
			if i.Op == bytecode.OpCallUndef {
				this = storage.Undefined
			}
			result, ok, _ := cx.quietCall(f, this, regs, b+2, argc, pc, i.Discard())
			if !ok {
				goto retry
			}
			if i.Op == bytecode.OpCallUndef {
				regs[b+1] = this
			}
			regs[i.A] = result
		case bytecode.OpDeleteProp, bytecode.OpDeletePropStrict:
			ov := regs[i.B]
			if !ov.IsObject() || ov.RawObject().Flags()&storage.ObjExotic != 0 {
				goto retry
			}
			o := ov.RawObject()
			k := regs[i.C]
			if k.IsNumber() {
				if idx := uint32(k.Number()); float64(idx) == k.Number() && idx <= storage.MaxArrayIndex && o.IsPlainIndexedDeleteTarget() {
					if o.HasElementAt(idx) {
						cx.DeleteElement(o, idx)
					}
					regs[i.A] = storage.True
					continue
				}
				goto retry
			}
			if !k.IsUndefined() && k.RawObject().Kind() == storage.KindString && k.RawObject().Flags()&storage.ObjInterned != 0 {
				if _, isIdx := k.RawObject().ArrayIndex(); !isIdx {
					if deleted, handled := ag.DeletePlainNamed(o, k.RawObject()); handled {
						if !deleted && i.Op == bytecode.OpDeletePropStrict {
							goto retry
						}
						regs[i.A] = storage.Bool(deleted)
						continue
					}
				}
			}
			goto retry
		case bytecode.OpToString, bytecode.OpToAddString:
			if x := regs[i.B]; !x.IsUndefined() && x.RawObject().Kind() == storage.KindString {
				regs[i.A] = x
				continue
			}
			goto retry
		case bytecode.OpConcat:
			curFr.pc = pc
			regs[i.A] = cx.ConcatStrings(slices.Clip(regs)[i.B : i.B+i.C])
		case bytecode.OpCheckConcat:
			var n int
			for _, p := range regs[i.B : i.B+i.C] {
				n += len(p.RawObject().Text())
				if n > storage.MaxStringLength {
					goto retry
				}
			}
		case bytecode.OpForInNext:
			it := regs[i.B].RawObject().ExtState().(*forIn)
			if it.obj != nil && it.index < it.indices && it.obj.HasElementAt(it.index) {
				idx := it.index
				it.index++
				regs[i.A] = cx.indexString(idx)
				continue
			}
			goto retry
		case bytecode.OpRequireCoercible:
			if regs[i.A].IsNullish() {
				goto retry
			}
		case bytecode.OpNewArrayK:
			regs[i.A] = storage.RawObjectValue(cx.NewArrayOfConstants(fp.Consts()[i.B : i.B+i.C]))
		case bytecode.OpGetIterator:
			if i.C == bytecode.IterSync {
				if v := regs[i.B]; !v.IsUndefined() && v.RawObject().Kind() == storage.KindArray && cx.ArrayIterationPlain(v.RawObject()) {
					regs[i.A] = storage.Number(0)
					regs[i.A+1] = v
					continue
				}
			}
			goto retry
		case bytecode.OpIterNext:
			it := regs[i.B]
			if it.IsUndefined() {
				regs[i.A] = storage.Undefined
				pc = int(i.C)
				continue
			}
			if it.IsNumber() {
				o := regs[i.B+1].RawObject()
				j := uint32(it.Number())
				if j >= o.Length() {
					regs[i.A] = storage.Undefined
					regs[i.B] = storage.Undefined
					regs[i.B+1] = storage.Undefined
					pc = int(i.C)
					continue
				}
				if e, ok := o.ElementAt(j); ok {
					regs[i.A] = e
					storage.SetNumber(&regs[i.B], float64(j+1))
					if i.FuseNext && e.IsNumber() {
						n := &code[pc]
						if x, y := regs[n.B], regs[n.C]; x.IsNumber() && y.IsNumber() {
							if validateExec {
								ag.checkStep(fp, pc, slices.Clip(regs))
							}
							storage.SetNumber(&regs[n.A], x.Number()+y.Number())
							pc++
						}
					}
					continue
				}
			}
			goto retry
		case bytecode.OpIterElision:
			it := regs[i.A]
			if it.IsUndefined() {
				continue
			}
			if it.IsNumber() {
				o := regs[i.A+1].RawObject()
				j := uint32(it.Number())
				if j >= o.Length() {
					regs[i.A] = storage.Undefined
					regs[i.A+1] = storage.Undefined
					continue
				}
				if _, ok := o.ElementAt(j); ok {
					storage.SetNumber(&regs[i.A], float64(j+1))
					continue
				}
			}
			goto retry
		case bytecode.OpIterRest:
			if ag.Interrupted() {
				goto retry
			}
			it := regs[i.B]
			if it.IsUndefined() {
				regs[i.B] = storage.Undefined
				regs[i.B+1] = storage.Undefined
				regs[i.A] = storage.RawObjectValue(cx.NewArray(nil))
				continue
			}
			if it.IsNumber() {
				o := regs[i.B+1].RawObject()
				j := uint32(it.Number())
				if o.Length() > j+storage.PollChunk {
					curFr.pc = pc
				}
				if a, ok := cx.NewArraySlice(o, j); ok {
					regs[i.B] = storage.Undefined
					regs[i.B+1] = storage.Undefined
					regs[i.A] = storage.RawObjectValue(a)
					continue
				}
			}
			goto retry
		case bytecode.OpIterClose:
			if !regs[i.A].IsUndefined() {
				goto retry
			}
		case bytecode.OpRegExpArg:
			site := &fp.RegExps()[i.B]
			if site.State() == nil {
				goto retry
			}
			cx.lendRegExpLiteral(slices.Clip(regs), i.A, i.C, site)
		case bytecode.OpRegExpMethod:
			site := &fp.RegExps()[i.B]
			if site.State() == nil {
				goto retry
			}
			m, o, ok := cx.regExpLiteralMethodFast(site, fp.Keys()[i.C], &fp.Caches()[i.C])
			if !ok {
				goto retry
			}
			regs[i.A], regs[i.A+1] = m, storage.RawObjectValue(o)
		default:
			goto retry
		}
		continue
	loopCompare:
		{
			x := regs[i.B]
			if !x.IsNumber() {
				if x.IsBigInt64() && i.Op < bytecode.OpLoopLtK {
					if v := regs[i.C]; v.IsBigInt64() {
						cmp := storage.CompareInt64s(x.BigInt64Value(), v.BigInt64Value())
						var taken bool
						switch i.Op {
						case bytecode.OpLoopLt:
							taken = cmp == storage.CmpLess
						case bytecode.OpLoopLe:
							taken = cmp != storage.CmpGreater
						case bytecode.OpLoopGt:
							taken = cmp == storage.CmpGreater
						case bytecode.OpLoopGe:
							taken = cmp != storage.CmpLess
						}
						if taken {
							if ag.Interrupted() {
								goto retry
							}
							pc = int(i.A)
						}
						continue
					}
				}
				goto retry
			}
			var y float64
			if i.Op >= bytecode.OpLoopLtK {
				y = fp.Consts()[i.C].Number()
			} else {
				v := regs[i.C]
				if !v.IsNumber() {
					goto retry
				}
				y = v.Number()
			}
			var taken bool
			switch i.Op {
			case bytecode.OpLoopLt, bytecode.OpLoopLtK:
				taken = x.Number() < y
			case bytecode.OpLoopLe, bytecode.OpLoopLeK:
				taken = x.Number() <= y
			case bytecode.OpLoopGt, bytecode.OpLoopGtK:
				taken = x.Number() > y
			case bytecode.OpLoopGe, bytecode.OpLoopGeK:
				taken = x.Number() >= y
			}
			if taken {
				if ag.Interrupted() {
					goto retry
				}
				pc = int(i.A)
			}
		}
		continue
	retry:
		if validateExec {
			ag.enterChecks()
		}
		return pc - 1
	}
}

// quietCall runs a fixed-arity native kernel on arguments already in place. declined reports
// that a method kernel of f ran and turned the call down.
func (cx *ExecutionContext) quietCall(f *storage.Object, this storage.Value, args []storage.Value, first, argc, pc int, discard bool) (result storage.Value, ok, declined bool) {
	if argc > 2 || f == nil || f.Fn() == nil || cx.Interrupted() {
		return storage.Value{}, false, false
	}
	info := f.Fn().Info()
	if info == nil {
		return storage.Value{}, false, false
	}
	if !info.Native().HasFast() {
		return cx.quietCallIntrinsic(f, this, args, first, argc)
	}
	if info.Realm() != cx.realmPart || info.Extremum() != ExtremumNone ||
		f == cx.realm.Intrinsic(storage.IntrinsicArrayPrototypePush) || f == cx.realm.Intrinsic(storage.IntrinsicArrayPrototypePop) {
		return storage.Value{}, false, false
	}
	k := nativeFastOf(info.Native())
	if k.contract.Frame != FrameUnobservable || (k.contract.Pace != PaceShort && k.contract.Pace != PacePolled) {
		return storage.Value{}, false, false
	}
	// A polled kernel needs the continuation PC of the call itself.
	cx.frames[len(cx.frames)-1].pc = pc
	switch argc {
	case 0:
		if k.method0 != nil {
			result, ok = k.method0(cx.QuietDiscard(discard), this)
			return result, ok, !ok
		}
	case 1:
		x := args[first]
		if k.number1 != nil && x.IsNumber() {
			return storage.Number(k.number1(x.Number())), true, false
		}
		if k.method1 != nil {
			result, ok = k.method1(cx.QuietDiscard(discard), this, x)
			return result, ok, !ok
		}
	case 2:
		x, y := args[first], args[first+1]
		if k.number2 != nil && x.IsNumber() && y.IsNumber() {
			return storage.Number(k.number2(x.Number(), y.Number())), true, false
		}
		if k.method2 != nil {
			result, ok = k.method2(cx.QuietDiscard(discard), this, x, y)
			return result, ok, !ok
		}
	}
	return storage.Value{}, false, false
}

func (cx *ExecutionContext) quietCallIntrinsic(f *storage.Object, this storage.Value, args []storage.Value, first, argc int) (result storage.Value, ok, declined bool) {
	switch argc {
	case 0:
		if f == cx.realm.Intrinsic(storage.IntrinsicDateNow) && !cx.realmPart.HasHostClock() {
			const maxTimeMillis = 8.64e15
			ms := time.Now().UnixMilli()
			if ms > maxTimeMillis {
				ms = maxTimeMillis
			} else if ms < -maxTimeMillis {
				ms = -maxTimeMillis
			}
			return storage.Number(float64(ms)), true, false
		}
	case 1:
		if this.IsObject() {
			if this.RawObject().Class() == storage.ClassMap {
				if t, ok := this.RawObject().ExtState().(*collection.Table); ok {
					switch f {
					case cx.realm.Intrinsic(storage.IntrinsicMapPrototypeGet):
						v, _ := t.Get(args[first])
						return v, true, false
					case cx.realm.Intrinsic(storage.IntrinsicMapPrototypeHas):
						return storage.Bool(t.Has(args[first])), true, false
					case cx.realm.Intrinsic(storage.IntrinsicMapPrototypeDelete):
						return storage.Bool(t.Delete(args[first])), true, false
					}
				}
			} else if this.RawObject().Class() == storage.ClassWeakMap {
				if t, ok := this.RawObject().ExtState().(*storage.WeakTable); ok {
					k := args[first]
					switch f {
					case cx.realm.Intrinsic(storage.IntrinsicWeakMapPrototypeGet):
						if !k.IsObject() && !cx.realmPart.CanBeHeldWeakly(k) {
							return storage.Undefined, true, false
						}
						v, _ := t.Get(k)
						return v, true, false
					case cx.realm.Intrinsic(storage.IntrinsicWeakMapPrototypeHas):
						if !k.IsObject() && !cx.realmPart.CanBeHeldWeakly(k) {
							return storage.False, true, false
						}
						return storage.Bool(t.Has(k)), true, false
					case cx.realm.Intrinsic(storage.IntrinsicWeakMapPrototypeDelete):
						if !k.IsObject() && !cx.realmPart.CanBeHeldWeakly(k) {
							return storage.False, true, false
						}
						return storage.Bool(t.Delete(k)), true, false
					}
				}
			}
		}
	case 2:
		if f == cx.realm.Intrinsic(storage.IntrinsicFunctionPrototypeApply) && !this.IsUndefined() && this.RawObject() == cx.realm.Intrinsic(storage.IntrinsicStringPrototypeConcat) {
			arg0, arg1 := args[first], args[first+1]
			if arg0.IsString() && arg1.IsObject() && arg1.RawObject().ElemCount() <= MaxCallArgs {
				if v, ok := cx.ConcatASCIIStringsFromArray(arg0, arg1.RawObject()); ok {
					return v, true, false
				}
			}
			return storage.Value{}, false, false
		}
		if this.IsObject() {
			if this.RawObject().Class() == storage.ClassMap && f == cx.realm.Intrinsic(storage.IntrinsicMapPrototypeSet) {
				if t, ok := this.RawObject().ExtState().(*collection.Table); ok {
					t.Set(args[first], args[first+1])
					return this, true, false
				}
			} else if this.RawObject().Class() == storage.ClassWeakMap && f == cx.realm.Intrinsic(storage.IntrinsicWeakMapPrototypeSet) {
				if t, ok := this.RawObject().ExtState().(*storage.WeakTable); ok {
					k := args[first]
					if k.IsObject() || cx.realmPart.CanBeHeldWeakly(k) {
						t.Set(k, args[first+1])
						return this, true, false
					}
				}
			}
		}
	}
	return storage.Value{}, false, false
}

// concatPrimitive concatenates two strings or formats a number next to an empty string.
func (cx *ExecutionContext) concatPrimitive(x, y storage.Value, pc int) (storage.Value, bool) {
	if x.IsString() {
		if y.IsString() {
			if v, ok := cx.ExtendTailASCII(x.RawObject(), y, false); ok {
				return v, true
			}
			// A concatenation that exceeds the string length limit throws at this instruction.
			cx.frames[len(cx.frames)-1].pc = pc
			return cx.Concat(x, y), true
		}
		if y.IsNumber() && x.StringByteLength() == 0 {
			return cx.NumberToString(y.Number()), true
		}
	}
	if x.IsNumber() && y.IsString() && y.StringByteLength() == 0 {
		return cx.NumberToString(x.Number()), true
	}
	return storage.Value{}, false
}
