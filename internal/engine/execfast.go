// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"math"
	"math/bits"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// execFast returns the PC after the pending instruction and the state of its frame.
//
//go:noinline
func (ag *agent) execFast(stop int, fp *storage.FuncProto, pc int, regs []storage.Value) (*storage.FuncProto, int, []storage.Value) {
outer:
	for {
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
					if i.FuseNext() {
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
					if i.FuseNext() {
						goto loopStep
					}
					continue
				}
			case bytecode.OpDecUpval:
				if p := ag.frames[len(ag.frames)-1].cl.Fn().Upvals()[i.A].Ref(); p.IsNumber() {
					p.UpdateNumber(p.Number() - 1)
					if i.FuseNext() {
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
				if a, c, fuse, o := i.A, &fp.Caches()[i.C], i.FuseNext(), regs[i.B].RawObject(); o != nil {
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
				if a, fuse := &regs[i.A], i.FuseNext(); regs[i.B].IsUndefined() {
					storage.SetNumber(a, float64(ag.frames[len(ag.frames)-1].argc))
					if fuse {
						goto addLoaded
					}
					continue
				}
				fallthrough
			case bytecode.OpGetLength:
				// Delay loading &fp.Caches()[i.C] until the receiver is neither a dense array nor an
				// ASCII string, avoiding cache bounds checks and cache-line loads on the common cases.
				a, b, cIdx, fuse := i.A, i.B, i.C, i.FuseNext()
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
					c := &fp.Caches()[cIdx]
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
				a, fuse, fuse3, v, k := i.A, i.FuseNext(), i.FuseCompound(), regs[i.B], regs[i.C]
				if o := v.RawObject(); o != nil && k.IsNumber() {
					j := int(k.Number())
					if float64(j) != k.Number() {
						break
					}
					if o.Raw().IsPacked() {
						if o.Raw().IsPackedNums() {
							if uint(j) < uint(o.Raw().NumCount()) {
								if !fuse3 || o.Raw().ElemsShared() {
									val := o.Raw().Num(j)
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
								x := o.Raw().Num(j)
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
						} else if uint(j) < uint(o.Raw().NumCount()) {
							iv := o.Raw().Int(j)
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
				a, j, fuse, fuse3 := i.A, int(i.C), i.FuseNext(), i.FuseCompound()
				if o := regs[i.B].RawObject(); o != nil {
					if o.Raw().IsPacked() {
						if o.Raw().IsPackedNums() {
							if uint(j) < uint(o.Raw().NumCount()) {
								if !fuse3 || o.Raw().ElemsShared() {
									storage.SetNumber(&regs[a], o.Raw().Num(j))
									if fuse && !fuse3 {
										goto addLoaded
									}
									continue
								}
								n := &code[pc]
								x := o.Raw().Num(j)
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
						} else if uint(j) < uint(o.Raw().NumCount()) {
							storage.SetNumber(&regs[a], float64(o.Raw().Int(j)))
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
							n := o.Raw().NumCount()
							if uint(j) < uint(n) {
								if x := regs[rhsReg]; x.IsNumber() {
									o.Raw().SetNum(j, x.Number())
									continue
								}
								break
							} else if j == n && j < o.Raw().NumRoom() && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() && uint(j) <= storage.MaxArrayIndex {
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
						} else if o.Raw().IsPackedInts() {
							n := o.Raw().NumCount()
							if uint(j) < uint(n) {
								if x := regs[rhsReg]; x.IsNumber() {
									if iv := int32(x.Number()); float64(iv) == x.Number() && (iv != 0 || math.Float64bits(x.Number()) == 0) {
										o.Raw().SetInt(j, iv)
										continue
									}
								}
							} else if j == n && j < o.Raw().NumRoom() && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() &&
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
					// typedArraySet, with every check before the data is loaded as in OpGetIndex.
					// Float64 and Float32 handle all numbers directly; integer types require int64
					// range so they can take the low bytes of int64(f).
					if t, ok := o.Raw().Ext().(*storage.TypedArray); ok && t.IsNumberStore() && t.ElementType() != element.Float16 {
						if x := regs[rhsReg]; x.IsNumber() && !t.IsLengthTracking() && uint(j) < uint(t.FixedLength()) {
							typ := t.ElementType()
							if s := typ.Size(); t.ByteOffset()+t.FixedLength()*s <= len(t.ArrayBuffer().Bytes()) {
								b, f := t.ArrayBuffer().Bytes()[t.ByteOffset()+j*s:], x.Number()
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
									continue
								} else if typ == element.Float32 {
									bits := math.Float32bits(float32(f))
									_ = b[3]
									b[0] = byte(bits)
									b[1] = byte(bits >> 8)
									b[2] = byte(bits >> 16)
									b[3] = byte(bits >> 24)
									continue
								} else if numconv.InInt64Range(f) {
									u := uint64(int64(f))
									if typ == element.Int32 || typ == element.Uint32 {
										_ = b[3]
										b[0] = byte(u)
										b[1] = byte(u >> 8)
										b[2] = byte(u >> 16)
										b[3] = byte(u >> 24)
									} else if typ == element.Int8 || typ == element.Uint8 {
										b[0] = byte(u)
									} else if typ == element.Uint8Clamped {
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
					if i.FuseNext() {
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
					if !ao.IsDeque() {
						if !isPrepend {
							if sb := ao.Raw().TailBuf(); sb != nil {
								old := sb.Len()
								if old == len(ao.RawString()) && old+n <= sb.Room() && old+n <= limits.MaxStringLength {
									if n <= shortstrings.MaxBytes {
										if data := y.ShortStringBits(); shortstrings.IsASCII(data) {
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
									} else if bo.IsKnownASCII() && n <= 16 {
										ys := bo.RawString()
										p := sb.Extend(old + n)[old : old+n]
										for k := range p {
											p[k] = ys[k]
										}
										ao.Raw().SetBufText(sb)
										continue
									}
								}
							}
						}
					} else if d := ao.Raw().DequeBuf(); d != nil {
						old := d.Len()
						if old == len(ao.RawString()) && old+n <= limits.MaxStringLength {
							var off int
							if isPrepend {
								if n > d.Start() {
									break
								}
								off = d.Start() - n
							} else {
								if d.End()+n > d.Cap() {
									break
								}
								off = d.End()
							}
							if n <= shortstrings.MaxBytes {
								if data := y.ShortStringBits(); shortstrings.IsASCII(data) {
									// Align a packed prepend with the start of the existing text.
									// Both directions can then use the same word store.
									var p []byte
									if isPrepend && d.Start() >= 8 {
										data <<= uint(8 * (8 - n))
										p = d.Buf()[d.Start()-8 : d.Start()]
									} else if !isPrepend && off+8 <= d.Cap() {
										p = d.Buf()[off : off+8]
									} else {
										p = d.Buf()[off : off+n]
									}
									if len(p) == 8 {
										p[0] = byte(data)
										p[1] = byte(data >> 8)
										p[2] = byte(data >> 16)
										p[3] = byte(data >> 24)
										p[4] = byte(data >> 32)
										p[5] = byte(data >> 40)
										p[6] = byte(data >> 48)
										p[7] = byte(data >> 56)
									} else {
										for k := range p {
											p[k] = byte(data)
											data >>= 8
										}
									}
									if isPrepend {
										d.SetStart(off)
									} else {
										d.SetEnd(off + n)
									}
									ao.Raw().SetDequeText(d)
									continue
								}
							} else if bo.IsKnownASCII() && n <= 16 {
								ys := bo.RawString()
								p := d.Buf()[off : off+n]
								for k := range p {
									p[k] = ys[k]
								}
								if isPrepend {
									d.SetStart(off)
								} else {
									d.SetEnd(off + n)
								}
								ao.Raw().SetDequeText(d)
								continue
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
				data := a | b<<(8*uint(xLen))
				if i.Op == bytecode.OpPrepend || i.Op == bytecode.OpPrependK {
					data = b | a<<(8*uint(yLen))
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
				a, b, fuse := i.A, i.B, i.FuseNext()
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
				a, b, fuse, fuse3 := i.A, i.B, i.FuseNext(), i.FuseCompound()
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
									if n2.FuseNext() {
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
				a, b, fuse3 := i.A, i.B, i.FuseCompound()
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
					if i.FuseNext() {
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
					if i.FuseNext() {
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
					if i.FuseNext() {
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
				a, b, mask, fuse := i.A, i.B, i.C, i.FuseNext()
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
							if n.FuseNext() {
								n2 := &code[pc+1]
								other := n2.B
								if other == nA {
									other = n2.C
								}
								if y := &regs[other]; y.IsNumber() {
									if n.Flags&bytecode.FlagDiscard == 0 {
										storage.SetNumber(&regs[nA], shl)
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
					if i.FuseNext() {
						goto addLoaded
					}
					continue
				}
			case bytecode.OpShrK:
				a, b, fuse, fuse3 := i.A, i.B, i.FuseNext(), i.FuseCompound()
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
				a, b, fuse, fuse3 := i.A, i.B, i.FuseNext(), i.FuseCompound()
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
				a, b, fuse := i.A, i.B, i.FuseNext()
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
					if !i.FuseCompound() {
						if a != b {
							storage.SetNumber(&regs[a], k)
						}
						if i.FuseNext() {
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
					if !i.FuseNext() {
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
				fuse3, unroll := i.FuseCompound(), i.Flags&bytecode.FlagUnrollIncGetIndex != 0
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
						fuse3 := i.FuseCompound()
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
				} else if o.Kind() == storage.KindString {
					regs[i.A] = storage.Bool(len(o.RawString()) == 0)
					continue
				}
			case bytecode.OpBitNot:
				if x := regs[i.B]; x.IsNumber() && numconv.InInt64Range(x.Number()) {
					storage.SetNumber(&regs[i.A], float64(^int32(int64(x.Number()))))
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
				} else if k == storage.KindString {
					t = len(o.RawString()) != 0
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
								if i.FuseCompound() {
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
							if n := o.Raw().NumCount(); n < o.Raw().NumRoom() && uint32(n+1) != 0 {
								o.Raw().ExtendNums(n + 1)
								o.Raw().SetNum(n, v.Number())
								o.Raw().SetLength(uint32(n + 1))
								continue
							}
						}
					} else if o.Raw().IsPackedInts() {
						if v := regs[i.B]; v.IsNumber() {
							if iv := int32(v.Number()); float64(iv) == v.Number() && (iv != 0 || math.Float64bits(v.Number()) == 0) {
								if n := o.Raw().NumCount(); n < o.Raw().NumRoom() && uint32(n+1) != 0 {
									o.Raw().ExtendInts(n + 1)
									o.Raw().SetInt(n, iv)
									o.Raw().SetLength(uint32(n + 1))
									continue
								}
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
				op, a, b, cArg, fuse := i.Op, i.A, i.B, i.C, i.FuseNext()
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
					op, a, b, cArg, fuse = bytecode.OpCall, n.A, n.B, n.C, n.FuseNext()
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
							if leaf := c.Leaf(); leaf != nil {
								lk := leaf.Kind()
								if lk <= storage.LeafReturnParam {
									if validateExec {
										ag.active.checkLeafBasic(c, f)
									}
									v := leaf.Value()
									if lk == storage.LeafReturnParam && int(leaf.Index()) < argc {
										v = regs[first+int(leaf.Index())]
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
										if p := f.Fn().Upvals()[leaf.Index()].Ref(); p.IsNumber() {
											if validateExec {
												ag.active.checkLeafBasic(c, f)
											}
											p.UpdateNumber(p.Number() + leaf.Step())
											regs[a] = storage.Undefined
											continue
										}
									case storage.LeafBinaryNum:
										if int(leaf.Index()) < argc && int(leaf.Index2()) < argc {
											if x, y := regs[first+int(leaf.Index())], regs[first+int(leaf.Index2())]; x.IsNumber() && y.IsNumber() {
												if validateExec {
													ag.active.checkLeafBasic(c, f)
												}
												var res float64
												switch leaf.Op() {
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
										if int(leaf.Index()) < argc {
											if pv := regs[first+int(leaf.Index())]; pv.IsObject() {
												po := pv.RawObject()
												if e := leaf.Cache().Entry(po.Shape()); e != nil {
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
										if gc := leaf.Global(); gc.Holder() != nil && gc.Holder().Shape() == gc.Shape() && !ag.Interrupted() {
											gv := *gc.Ref()
											if co := gv.RawObject(); co != nil {
												lc := leaf.Cache()
												if co.Shape() == lc.Shape() && lc.Kind() == storage.CacheOwn && lc.Epoch() == ag.ProtoEpoch() && co.Class() == storage.ClassFunction && co.Fn() != nil && co.Fn().Bound() == nil {
													if p := co.Raw().Slot(int(lc.Slot())); p.IsObject() {
														r, known := false, true
														if int(leaf.Index()) < argc {
															if o := regs[first+int(leaf.Index())]; o.IsObject() {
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
																if int(leaf.Index()) < argc {
																	arg = regs[first+int(leaf.Index())]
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
												if e := leaf.Cache().Entry(to.Shape()); e != nil && e.Kind() == storage.CacheOwn {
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
												if int(leaf.Index()) < argc {
													if e := leaf.Cache().Entry(to.Shape()); e != nil && e.Kind() == storage.CacheOwn {
														if ao := to.Raw().Slot(int(e.Slot())).RawObject(); ao != nil && ao.Kind() == storage.KindArray {
															if kv := regs[first+int(leaf.Index())]; kv.IsNumber() {
																if j := int(kv.Number()); float64(j) == kv.Number() {
																	if ao.Raw().IsPacked() {
																		var num float64
																		ok := false
																		if ao.Raw().IsPackedNums() {
																			if nums := ao.Raw().Nums(); uint(j) < uint(len(nums)) {
																				num, ok = nums[j], true
																			}
																		} else if ints := ao.Raw().Ints(); uint(j) < uint(len(ints)) {
																			num, ok = float64(ints[j]), true
																		}
																		if ok {
																			if validateExec {
																				ag.active.checkLeafThisPropIndex(c, f, tv, to, e)
																			}
																			storage.SetNumber(&regs[a], num)
																			if fuse {
																				goto addLoaded
																			}
																			continue
																		}
																	} else if uint(j) < uint(ao.Raw().BoxedElemCount()) {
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
												}
											case storage.LeafThisPropSetGlobal:
												gc := leaf.Global()
												if h := gc.Holder(); h != nil && h.Shape() == gc.Shape() {
													if e := leaf.Cache().Entry(to.Shape()); e != nil && e.Kind() == storage.CacheOwn {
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
												if e := leaf.Cache().Entry(s); e != nil && e.Kind() == storage.CacheOwn {
													if x := to.Raw().Slot(int(e.Slot())); x.IsNumber() && numconv.InInt64Range(x.Number()) {
														if gc := leaf.Global(); gc.Holder() != nil && gc.Holder().Shape() == gc.Shape() {
															if y := *gc.Ref(); y.IsNumber() && numconv.InInt64Range(y.Number()) {
																if e2 := leaf.Cache2().Entry(s); e2 != nil && e2.Kind() == storage.CacheOwn {
																	if validateExec {
																		ag.active.checkLeafThisPropBitGlobal(c, f, tv, to, e, e2)
																	}
																	xi, yi := int32(int64(x.Number())), int32(int64(y.Number()))
																	var res int32
																	switch leaf.Op() {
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
												if e := leaf.Cache().Entry(to.Shape()); e != nil && e.Kind() == storage.CacheOwn {
													if validateExec {
														ag.active.checkLeafThisPropSetConst(c, f, tv, to, e)
													}
													to.Raw().SetSlot(int(e.Slot()), leaf.Value())
													regs[a] = storage.Undefined
													continue
												}
											case storage.LeafThisPropBitOrEqGlobal:
												if e := leaf.Cache().Entry(to.Shape()); e != nil && e.Kind() == storage.CacheOwn {
													if x := to.Raw().Slot(int(e.Slot())); x.IsNumber() && numconv.InInt64Range(x.Number()) {
														if gc1 := leaf.Global(); gc1.Holder() != nil && gc1.Holder().Shape() == gc1.Shape() {
															if y1 := *gc1.Ref(); y1.IsNumber() && numconv.InInt64Range(y1.Number()) {
																if gc2 := leaf.Global2(); gc2.Holder() != nil && gc2.Holder().Shape() == gc2.Shape() {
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
												if e1 := leaf.Cache().Entry(to.Shape()); e1 != nil && e1.Kind() == storage.CacheOwn {
													if v1 := to.Raw().Slot(int(e1.Slot())); v1.IsNumber() {
														if gc := leaf.Global(); gc.Holder() != nil && gc.Holder().Shape() == gc.Shape() {
															if gv := *gc.Ref(); gv.IsObject() {
																goObj := gv.RawObject()
																if e2 := leaf.Cache2().Entry(goObj.Shape()); e2 != nil && e2.Kind() == storage.CacheOwn {
																	if v2 := goObj.Raw().Slot(int(e2.Slot())); v2.IsNumber() {
																		if validateExec {
																			ag.active.checkLeafThisPropCmpGlobalProp(c, f, tv, to, e1, gv, goObj, e2)
																		}
																		cond := v1.Number() == v2.Number()
																		if leaf.Op() == bytecode.OpNe || leaf.Op() == bytecode.OpStrictNe {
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
												if e1 := leaf.Cache().Entry(to.Shape()); e1 != nil && e1.Kind() == storage.CacheOwn {
													if v1 := to.Raw().Slot(int(e1.Slot())); v1.IsNumber() {
														if gc := leaf.Global(); gc.Holder() != nil && gc.Holder().Shape() == gc.Shape() {
															if gv := *gc.Ref(); gv.IsObject() {
																goObj := gv.RawObject()
																if e2 := leaf.Cache2().Entry(goObj.Shape()); e2 != nil && e2.Kind() == storage.CacheOwn {
																	if v2 := goObj.Raw().Slot(int(e2.Slot())); v2.IsNumber() {
																		ec := leaf.Cache4()
																		if v1.Number() == v2.Number() {
																			ec = leaf.Cache3()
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
							if validateExec {
								poisonFrameRegs(ag.stack[base:], c)
							}
							ag.frames = ag.frames[:n+1]
							ag.framesHigh = max(ag.framesHigh, n+1)
							fr := &ag.frames[n]
							fr.fp, fr.cl, fr.this = c, f, this
							// The callee belongs to the current realm, which is that of the running frame.
							fr.pc, fr.base, fr.ret, fr.plainReturn, fr.argc, fr.extraBase = 0, base, a, c.PlainReturn(), argc, extraBase
							fp, pc = c, 0
							regs = ag.stack[base:end]
							if r := c.ThisReg(); r >= 0 && (!c.ThisSloppy() || this.IsObject()) {
								// Do what the first instruction does, and start after it.
								regs[r] = this
								pc = 1
							}
							continue outer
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
									if n+1 > storage.MinElems && n+1 <= maxPushSampleElems && pushSample(uint32(n+1), room) {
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
									if n+1 > storage.MinElems && n+1 <= maxPushSampleElems && pushSample(uint32(n+1), room) {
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
									if n != len(nums) || storage.ElemsStorageOversized(n-1, o.Raw().NumRoom()) {
										break
									}
									storage.SetNumber(&regs[a], nums[n-1])
									o.Raw().ExtendNums(n - 1)
								} else if o.Raw().IsPackedInts() {
									ints := o.Raw().Ints()
									if n != len(ints) || storage.ElemsStorageOversized(n-1, o.Raw().NumRoom()) {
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
					fp, pc = fr.fp, fr.pc
					if fp.HeapRegs() {
						regs = fr.gen.regs
					} else {
						regs = ag.stack[fr.base : fr.base+fp.Nregs()+1]
					}
					regs[ret] = r
					if r.IsNumber() && pc > 0 {
						cCode := fp.Code()
						if caller := &cCode[pc-1]; caller.Op == bytecode.OpCallUndef && caller.FuseNext() {
							n := &cCode[pc]
							other := n.B
							if other == caller.A {
								other = n.C
							}
							if y := &regs[other]; y.IsNumber() {
								if validateExec {
									ag.checkStep(fp, pc, slices.Clip(regs))
								}
								y.UpdateNumber(y.Number() + r.Number())
								pc++
							}
						}
					}
					continue outer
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
				a, b, c, fuse := i.A, i.B, i.C, i.FuseNext()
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
				if a, fuse, k := &regs[i.A], i.FuseNext(), regs[i.C]; k.IsNumber() {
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
				a, j, fuse := i.A, int(i.C), i.FuseNext()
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
				j, rhsReg, fuse := int(i.B), i.C, i.FuseNext()
				if o := regs[i.A].RawObject(); o != nil {
					if o.Raw().IsPacked() {
						if o.Raw().HasWritableNums() {
							n := o.Raw().NumCount()
							if uint(j) < uint(n) {
								if v := regs[rhsReg]; v.IsNumber() {
									o.Raw().SetNum(j, v.Number())
									continue
								}
								break
							} else if j == n && j < o.Raw().NumRoom() && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() && uint(j) <= storage.MaxArrayIndex {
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
						} else if o.Raw().IsPackedInts() {
							n := o.Raw().NumCount()
							if uint(j) < uint(n) {
								if v := regs[rhsReg]; v.IsNumber() {
									if iv := int32(v.Number()); float64(iv) == v.Number() && (iv != 0 || math.Float64bits(v.Number()) == 0) {
										o.Raw().SetInt(j, iv)
										continue
									}
								}
							} else if j == n && j < o.Raw().NumRoom() && o.AllowsDirectElementChanges() && !ag.ProtoElemsDirty() &&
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
							if x := regs[rhsReg]; x.IsNumber() && !t.IsLengthTracking() && uint(j) < uint(t.FixedLength()) {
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
										continue
									} else if typ == element.Float32 {
										bits := math.Float32bits(float32(f))
										_ = b[3]
										b[0] = byte(bits)
										b[1] = byte(bits >> 8)
										b[2] = byte(bits >> 16)
										b[3] = byte(bits >> 24)
										continue
									} else if numconv.InInt64Range(f) {
										if typ == element.Int32 || typ == element.Uint32 {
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
				} else if k == storage.KindString {
					t = len(o.RawString()) != 0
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
			return fp, pc - 1, regs[:len(regs):len(regs)]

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
				switch n.Op {
				case bytecode.OpLoopLtK, bytecode.OpLoopLeK, bytecode.OpLoopGtK, bytecode.OpLoopGeK:
					y = fp.Consts()[n.C].Number()
				default:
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
}
