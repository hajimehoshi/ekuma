// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"fmt"
	"runtime"
	"testing"
	"time"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
)

func assertFastPathContractDiff(t *testing.T, name, src string, setup func(cx *engine.ExecutionContext) func()) {
	t.Helper()
	u, err := engine.ParseUnboundScript(nil, unicodeversion.Default(), name+".js", src)
	if err != nil {
		t.Fatalf("ParseUnboundScript(%s): %v", name, err)
	}

	run := func(tier uint8, bypass, unfused bool) string {
		cx := newDiffContextTier(t, tier)
		engine.SetBypassAllFastPaths(cx, bypass)
		if setup != nil {
			if cleanup := setup(cx); cleanup != nil {
				defer cleanup()
			}
		}
		var script *engine.Script
		if unfused {
			var bindErr error
			script, bindErr = engine.BindUnfusedScript(cx, u)
			if bindErr != nil {
				t.Fatalf("BindUnfusedScript(%s): %v", name, bindErr)
			}
		} else {
			script = cx.BindScript(u)
		}
		val, _, evalErr := script.ScriptEvaluation()
		return snapshotOutcomeWithStack(cx, val, evalErr)
	}

	gotFast := run(engine.ExecTierDefault, false, false)
	gotRef := run(engine.ExecTierSlow, true, true)
	if gotFast != gotRef {
		t.Errorf("%s: fast vs slow-unfused-bypass mismatch:\n  fast: %s\n  ref:  %s", name, gotFast, gotRef)
	}
}

func TestFastPathAdversarialMatrix(t *testing.T) {
	cases := []struct {
		name  string
		src   string
		setup func(cx *engine.ExecutionContext) func()
	}{
		{
			name: "HoleyBoxedArrays",
			src: `(() => {
				const out = [];
				function step(a, i, d) {
					const r0 = a[i];
					a[i] += d;
					a[1] += d;
					const lenBefore = a.length;
					a.length = 6;
					a.length = 4;
					const keys = [];
					for (const k in a) keys.push(k);
					return [
						r0,
						a[i],
						a[1],
						lenBefore,
						a.length,
						keys,
						a.join("-"),
						a.slice(0, 4),
						a.indexOf(3),
						a.includes(undefined),
						a.concat([9]),
						a.map(x => (x === undefined ? -1 : x + 1)),
					];
				}
				for (let iter = 0; iter < 5; iter++) {
					const a = [1, , 3, , 5];
					const b = [{ v: iter }, , "x", , 5];
					out.push(step(a, iter % 4, 2));
					out.push(step(b, 2, "!"));
				}
				return out;
			})()`,
		},
		{
			name: "PrototypeBackedElements",
			src: `(() => {
				const out = [];
				const log = [];
				Object.defineProperty(Object.prototype, 1, {
					value: 42,
					writable: true,
					enumerable: true,
					configurable: true,
				});
				Object.defineProperty(Object.prototype, 3, {
					get() {
						log.push("proto3");
						return 7;
					},
					enumerable: true,
					configurable: true,
				});
				try {
					function exercise(a) {
						const read1 = a[1];
						const read3 = a[3];
						a[1] += 10;
						a[3] += 2;
						const keys = [];
						for (const k in a) keys.push(k);
						return [
							read1,
							read3,
							a[1],
							a[3],
							a.length,
							keys,
							a.join(","),
							a.slice(0, 5),
							a.indexOf(42),
							a.includes(7),
						];
					}
					for (let iter = 0; iter < 4; iter++) {
						const arr = [1, , 3, , 5];
						out.push(exercise(arr));
					}
					const sparse = { 0: 10, 2: 30, length: 5 };
					out.push(
						Array.prototype.join.call(sparse, "|"),
						Array.prototype.slice.call(sparse, 0, 5),
						Array.prototype.indexOf.call(sparse, 42),
						Array.prototype.includes.call(sparse, 7),
					);
				} finally {
					delete Object.prototype[1];
					delete Object.prototype[3];
				}
				return [out, log];
			})()`,
		},
		{
			name: "CyclicProxyPrototypeChains",
			src: `(() => {
				const out = [];
				function run(fn) {
					try {
						return ["ok", fn()];
					} catch (e) {
						return ["err", e.name];
					}
				}
				function Ctor() {}
				const target = { a: 1 };
				let selfProxy;
				selfProxy = new Proxy(target, {
					getPrototypeOf() {
						return selfProxy;
					},
				});

				let p1, p2;
				p1 = new Proxy({ x: 1 }, { getPrototypeOf() { return p2; } });
				p2 = new Proxy({ y: 2 }, { getPrototypeOf() { return p1; } });

				function checkInst(v, c) { return v instanceof c; }
				function readMissing(o) { return o.missing; }
				function addMissing(o) { o.missing += 1; return o.missing; }
				function forInWalk(o) {
					const ks = [];
					for (const k in o) ks.push(k);
					return ks;
				}
				function readLen(o) { return o.length; }

				// Warm up normal objects before introducing cyclic Proxy chains.
				for (let i = 0; i < 4; i++) {
					out.push(checkInst(new Ctor(), Ctor));
					out.push(readMissing({ a: 1 }));
					out.push(forInWalk({ a: 1, b: 2 }));
					out.push(readLen([1, 2, 3]));
				}

				out.push(run(() => checkInst(selfProxy, Ctor)));
				out.push(run(() => checkInst(p1, Ctor)));
				out.push(run(() => readMissing(selfProxy)));
				out.push(run(() => addMissing(selfProxy)));
				out.push(run(() => forInWalk(selfProxy)));
				out.push(run(() => readLen(selfProxy)));
				out.push(run(() => readMissing(p1)));
				return out;
			})()`,
		},
		{
			name: "PostWarmupMutations",
			src: `(() => {
				const out = [];
				const log = [];

				function Box(v) {
					this.v = v;
				}
				Box.prototype.kind = "initial";

				function makeAndCheck(C, v) {
					const inst = new C(v);
					return [inst.v, inst.kind, inst instanceof C];
				}
				function readWriteAdd(o, d) {
					const before = o.x;
					o.x += d;
					const mid = o.x;
					o.x = mid + 1;
					return [before, mid, o.x];
				}
				function idxAdd(a, d) {
					const before = a[1];
					a[1] += d;
					return [before, a[1], a.length];
				}
				function reRun(s) {
					const r = /([a-z]+)(\d+)/g;
					return [s.match(r), s.replace(r, "$2-$1"), r.test(s)];
				}

				const obj = { x: 1 };
				const arr = [10, 20, 30];
				const firstInst = new Box(1);

				for (let iter = 0; iter < 8; iter++) {
					if (iter === 4) {
						// Mutate constructor prototype mid-loop.
						Box.prototype = { kind: "replaced" };
						// Transition data slot to getter/setter mid-loop.
						let backing = obj.x;
						Object.defineProperty(obj, "x", {
							get() {
								log.push("getX");
								return backing;
							},
							set(v) {
								log.push("setX:" + v);
								backing = v * 2;
							},
							enumerable: true,
							configurable: true,
						});
						// Transition packed array element to getter/setter mid-loop.
						let elem = arr[1];
						Object.defineProperty(arr, 1, {
							get() {
								log.push("get1");
								return elem;
							},
							set(v) {
								log.push("set1:" + v);
								elem = v + 100;
							},
							enumerable: true,
							configurable: true,
						});
					}
					out.push(makeAndCheck(Box, iter));
					out.push(firstInst instanceof Box);
					out.push(readWriteAdd(obj, 3));
					out.push(idxAdd(arr, 5));
					out.push(reRun("a1 b22 c333"));
				}

				// Mutate TypedArray species and RegExp.prototype after warmup.
				const ta = new Int32Array([1, 2, 3, 4, 5]);
				out.push(Array.from(ta.slice(1, 4)));
				ta.constructor = {
					[Symbol.species](n) {
						log.push("taSpecies:" + n);
						return new Float64Array(n);
					},
				};
				out.push(Array.from(ta.slice(1, 4)));

				return [out, log];
			})()`,
		},
		{
			name: "DynamicLimitReductions",
			setup: func(cx *engine.ExecutionContext) func() {
				prevStr := limits.StringLength()
				prevBuf := limits.BufferLength()
				prevSlice := heap.SetMaxValueSliceLen(0)
				heap.SetMaxValueSliceLen(prevSlice)

				g := cx.GlobalObject().Object()
				cx.Define(g, cx.Intern("__shrinkLimits"), cx.NewFunction("__shrinkLimits", func(cx *engine.ExecutionContext, this heap.Value, args []heap.Value) heap.Value {
					if len(args) >= 1 && args[0].IsNumber() {
						limits.SetStringLength(int(args[0].Number()))
					}
					if len(args) >= 2 && args[1].IsNumber() {
						limits.SetBufferLength(int64(args[1].Number()))
					}
					if len(args) >= 3 && args[2].IsNumber() {
						heap.SetMaxValueSliceLen(int64(args[2].Number()))
					}
					return heap.Undefined
				}), heap.FlagsData)
				cx.Define(g, cx.Intern("__restoreLimits"), cx.NewFunction("__restoreLimits", func(cx *engine.ExecutionContext, this heap.Value, args []heap.Value) heap.Value {
					limits.SetStringLength(prevStr)
					limits.SetBufferLength(prevBuf)
					heap.SetMaxValueSliceLen(prevSlice)
					return heap.Undefined
				}), heap.FlagsData)

				return func() {
					limits.SetStringLength(prevStr)
					limits.SetBufferLength(prevBuf)
					heap.SetMaxValueSliceLen(prevSlice)
				}
			},
			src: `(() => {
				const out = [];
				function run(fn) {
					try {
						return ["ok", fn()];
					} catch (e) {
						return ["err", e.name];
					}
				}

				// Warm up string, buffer, and Map/Set tables past indexed storage promotion.
				const sObj = { s: "abcd" };
				const mNum = new Map();
				const mStr = new Map();
				const mBig = new Map();
				const setNum = new Set();
				for (let i = 0; i < 16; i++) {
					mNum.set(i, i * 2);
					mStr.set("k" + i, i);
					mBig.set(BigInt(i), i);
					setNum.add(i);
				}
				out.push(
					"ab".repeat(6),
					["aa", "bb", "cc"].join("-"),
					"a1b2c3".replace(/\d/g, "xx"),
					new Uint8Array(16).slice(0, 8).length,
				);

				// Dynamically lower limits mid-execution.
				__shrinkLimits(8, 12, 16);

				// String limit checks across concat, compound +=, repeat, join, RegExp.replace.
				out.push(run(() => { sObj.s += "efghi"; return sObj.s; }));
				out.push(run(() => "ab".repeat(5)));
				out.push(run(() => ["aaa", "bbb", "ccc"].join("-")));
				out.push(run(() => "a1b2c3".replace(/\d/g, "xxxx")));

				// Buffer limit checks across ArrayBuffer and TypedArray fast paths.
				out.push(run(() => new ArrayBuffer(16).byteLength));
				out.push(run(() => new Int32Array(4).length));
				out.push(run(() => new Uint8Array(8).slice(0, 8).length));

				// Dynamic Table MaxEntries checks (number, short string, inline BigInt64).
				out.push(run(() => { mNum.set(0, 999); return mNum.get(0); }));
				out.push(run(() => { mNum.set(16, 16); return mNum.size; }));
				out.push(run(() => { mStr.set("k0", 999); return mStr.get("k0"); }));
				out.push(run(() => { mStr.set("k16", 16); return mStr.size; }));
				out.push(run(() => { mBig.set(0n, 999); return mBig.get(0n); }));
				out.push(run(() => { mBig.set(16n, 16); return mBig.size; }));
				out.push(run(() => { setNum.add(0); return setNum.size; }));
				out.push(run(() => { setNum.add(16); return setNum.size; }));

				// Restore limits and confirm operations succeed again.
				__restoreLimits();
				out.push(run(() => "ab".repeat(6)));
				out.push(run(() => new ArrayBuffer(24).byteLength));
				out.push(run(() => { mNum.set(16, 32); return mNum.size; }));
				out.push(run(() => { mStr.set("k16", 32); return mStr.size; }));
				out.push(run(() => { mBig.set(16n, 32); return mBig.size; }));
				return out;
			})()`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertFastPathContractDiff(t, tc.name, tc.src, tc.setup)
		})
	}
}

func TestFastPathUsesJSFrameStack(t *testing.T) {
	depth := limits.MaxEngineDepth + 100

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "OpAddProp_GetterSetter",
			src: fmt.Sprintf(`(() => {
				const depth = %d;
				const step = 1;
				let remGet = depth;
				const og = {
					get x() {
						if (remGet > 0) {
							remGet--;
							og.x += step;
						}
						return 1;
					},
					set x(v) {},
				};
				og.x += step;

				let remSet = depth;
				let lastSet = 0;
				const os = {
					get x() { return 1; },
					set x(v) {
						lastSet = v;
						if (remSet > 0) {
							remSet--;
							os.x += step;
						}
					},
				};
				os.x += step;
				return [remGet, remSet, lastSet];
			})()`, depth),
		},
		{
			name: "OpAddIndexInt_GetterSetter",
			src: fmt.Sprintf(`(() => {
				const depth = %d;
				const step = 1;
				let remGet = depth;
				const og = {};
				Object.defineProperty(og, 0, {
					get() {
						if (remGet > 0) {
							remGet--;
							og[0] += step;
						}
						return 1;
					},
					set(v) {},
				});
				og[0] += step;

				let remSet = depth;
				let lastSet = 0;
				const os = {};
				Object.defineProperty(os, 0, {
					get() { return 1; },
					set(v) {
						lastSet = v;
						if (remSet > 0) {
							remSet--;
							os[0] += step;
						}
					},
				});
				os[0] += step;
				return [remGet, remSet, lastSet];
			})()`, depth),
		},
		{
			name: "OpAddIndex_GetterSetter",
			src: fmt.Sprintf(`(() => {
				const depth = %d;
				const step = 1;
				const k = "prop";
				let remGet = depth;
				const og = {
					get prop() {
						if (remGet > 0) {
							remGet--;
							og[k] += step;
						}
						return 1;
					},
					set prop(v) {},
				};
				og[k] += step;

				let remSet = depth;
				let lastSet = 0;
				const os = {
					get prop() { return 1; },
					set prop(v) {
						lastSet = v;
						if (remSet > 0) {
							remSet--;
							os[k] += step;
						}
					},
				};
				os[k] += step;
				return [remGet, remSet, lastSet];
			})()`, depth),
		},
		{
			name: "OpCall1_Recursive",
			src: fmt.Sprintf(`(() => {
				const depth = %d;
				function rec(n) {
					if (n <= 0) return 0;
					return rec(n - 1) + 1;
				}
				const holder = {
					get fn() { return rec; },
				};
				function viaGetter(n) {
					if (n <= 0) return 0;
					const f = holder.fn;
					return f(n - 1) + 1;
				}
				return [rec(depth), viaGetter(depth)];
			})()`, depth),
		},
		{
			name: "OpInstanceof_DeepChainAndJSRecursion",
			src: fmt.Sprintf(`(() => {
				const depth = %d;
				function Base() {}
				let cur = new Base();
				for (let i = 0; i < depth; i++) {
					cur = Object.create(cur);
				}
				function check(x, c) {
					return x instanceof c;
				}
				// Warm up IC on shallow object, then check deep prototype chain.
				const warm = check(new Base(), Base);
				const deepHit = check(cur, Base);

				// Proxy-bearing and getter-prototype instanceof inside deep JS recursion.
				const proxyTarget = new Base();
				const proxyObj = new Proxy(proxyTarget, {
					getPrototypeOf(t) { return Reflect.getPrototypeOf(t); },
				});
				function GetterCtor() {}
				const gProto = {};
				Object.defineProperty(GetterCtor, "prototype", {
					get() { return gProto; },
					configurable: true,
				});
				const gInst = Object.create(gProto);

				function recurse(n) {
					if (n <= 0) {
						return (proxyObj instanceof Base) && (gInst instanceof GetterCtor) ? 1 : 0;
					}
					const ok = (proxyObj instanceof Base) && (gInst instanceof GetterCtor);
					return recurse(n - 1) + (ok ? 1 : 0);
				}
				return [warm, deepHit, recurse(depth)];
			})()`, depth),
		},
		{
			name: "ProxyReentrantParity",
			src: fmt.Sprintf(`(() => {
				const depth = %d;
				const step = 1;
				function run(fn) {
					try {
						return ["ok", fn()];
					} catch (e) {
						return ["err", e.name];
					}
				}

				const out = [];
				// Proxy get trap recursing through OpAddProp.
				out.push(run(() => {
					let rem = depth;
					let p;
					p = new Proxy({ x: 1 }, {
						get(t, k, r) {
							if (k === "x" && rem > 0) {
								rem--;
								p.x += step;
							}
							return Reflect.get(t, k, r);
						},
					});
					p.x += step;
					return rem;
				}));

				// Proxy get trap recursing through OpAddIndexInt.
				out.push(run(() => {
					let rem = depth;
					let p;
					p = new Proxy([1], {
						get(t, k, r) {
							if (k === "0" && rem > 0) {
								rem--;
								p[0] += step;
							}
							return Reflect.get(t, k, r);
						},
					});
					p[0] += step;
					return rem;
				}));

				// Proxy apply trap recursing through OpCall1.
				out.push(run(() => {
					let p;
					p = new Proxy(function(n) { return n; }, {
						apply(t, thisArg, args) {
							const n = args[0];
							if (n <= 0) return 0;
							return p(n - 1) + 1;
						},
					});
					return p(depth);
				}));

				// Proxy getPrototypeOf trap recursing through OpInstanceof.
				out.push(run(() => {
					function C() {}
					let rem = depth;
					let p;
					p = new Proxy({}, {
						getPrototypeOf() {
							if (rem > 0) {
								rem--;
								return (p instanceof C) ? C.prototype : null;
							}
							return C.prototype;
						},
					});
					return p instanceof C;
				}));

				return out;
			})()`, depth),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertFastPathContractDiff(t, tc.name, tc.src, nil)
		})
	}
}

func waitWeakNil[T any](t *testing.T, wp weak.Pointer[T], label string) {
	t.Helper()
	for range 30 {
		runtime.GC()
		if wp.Value() == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Errorf("%s: weak pointer was not cleared after GC", label)
}

func TestFastPathCrossRealmICRetention(t *testing.T) {
	ops := []struct {
		name      string
		parentSrc string
	}{
		{
			name:      "Baseline",
			parentSrc: `(() => function exercise() { return 0; })()`,
		},
		{
			name: "OpGetProp",
			parentSrc: `(() => {
				function getProp(o) { return o.x; }
				return function exercise(childObj, childAcc) {
					let acc = 0;
					for (let i = 0; i < 6; i++) {
						acc += getProp(childObj);
						acc += getProp(childAcc);
					}
					return acc;
				};
			})()`,
		},
		{
			name: "OpSetProp",
			parentSrc: `(() => {
				function setProp(o, v) { o.x = v; return o.x; }
				return function exercise(childObj, childAcc) {
					let acc = 0;
					for (let i = 0; i < 6; i++) {
						acc += setProp(childObj, i);
						acc += setProp(childAcc, i);
					}
					return acc;
				};
			})()`,
		},
		{
			name: "OpAddProp",
			parentSrc: `(() => {
				function addProp(o, d) { o.x += d; return o.x; }
				return function exercise(childObj, childAcc) {
					let acc = 0;
					for (let i = 0; i < 6; i++) {
						acc += addProp(childObj, 1);
						acc += addProp(childAcc, 1);
					}
					return acc;
				};
			})()`,
		},
		{
			name: "OpNew",
			parentSrc: `(() => {
				function makeNew(C, v) { return new C(v); }
				return function exercise(childObj, childAcc, childCtor, childArr, childProto) {
					function LocalCtor(v) { this.v = v; }
					LocalCtor.prototype = childProto;
					let acc = 0;
					for (let i = 0; i < 6; i++) {
						acc += makeNew(childCtor, i).v;
						acc += makeNew(LocalCtor, i).v;
					}
					return acc;
				};
			})()`,
		},
		{
			name: "OpInstanceof",
			parentSrc: `(() => {
				function checkInst(x, C) { return x instanceof C; }
				return function exercise(childObj, childAcc, childCtor, childArr, childProto) {
					function LocalCtor() {}
					LocalCtor.prototype = childProto;
					const inst1 = new childCtor(1);
					const inst2 = new LocalCtor();
					let acc = 0;
					for (let i = 0; i < 6; i++) {
						if (checkInst(inst1, childCtor)) acc++;
						if (checkInst(inst2, LocalCtor)) acc++;
						if (checkInst(1, childCtor)) acc++;
						if (checkInst(1, LocalCtor)) acc++;
					}
					return acc;
				};
			})()`,
		},
		{
			name: "OpGetLength",
			parentSrc: `(() => {
				function getLen(a) { return a.length; }
				return function exercise(childObj, childAcc, childCtor, childArr) {
					let acc = 0;
					for (let i = 0; i < 6; i++) {
						acc += getLen(childArr);
						acc += getLen(childObj);
					}
					return acc;
				};
			})()`,
		},
		{
			name: "OpForIn",
			parentSrc: `(() => {
				function forInSum(o) {
					let s = "";
					for (const k in o) s += k;
					return s;
				}
				return function exercise(childObj, childAcc, childCtor, childArr) {
					let acc = 0;
					for (let i = 0; i < 6; i++) {
						acc += forInSum(childObj).length;
						acc += forInSum(childArr).length;
					}
					return acc;
				};
			})()`,
		},
	}

	for _, tc := range ops {
		t.Run(tc.name, func(t *testing.T) {
			parentCX := newDiffContextTier(t, engine.ExecTierDefault)
			engine.SetBypassAllFastPaths(parentCX, false)

			warmupVal, err := runScript(parentCX, tc.name+"_parent.js", tc.parentSrc)
			if err != nil {
				t.Fatalf("parent setup script failed: %v", err)
			}

			var (
				weakChildCX    weak.Pointer[engine.ExecutionContext]
				weakChildGlob  weak.Pointer[heap.Object]
				weakChildProto weak.Pointer[heap.Object]
			)

			func() {
				childCX := parentCX.CreateRealm(builtin.Install)
				weakChildCX = weak.Make(childCX)
				weakChildGlob = weak.Make(childCX.Global())
				weakChildProto = weak.Make(childCX.Intrinsic(heap.IntrinsicObjectPrototype))

				childArgsVal, err := runScript(childCX, tc.name+"_child.js", `(() => {
					const childProto = { inherited: 1 };
					const childObj = Object.create(childProto);
					childObj.x = 10;
					childObj.length = 3;

					let backing = 5;
					const childAcc = {
						get x() { return backing; },
						set x(v) { backing = v; },
					};

					function ChildCtor(v) {
						this.v = v;
					}
					ChildCtor.prototype.tag = "child";

					const childArr = [1, 2, 3, 4];
					return [childObj, childAcc, ChildCtor, childArr, childProto];
				})()`)
				if err != nil {
					t.Fatalf("child setup script failed: %v", err)
				}

				args := make([]heap.Value, 5)
				childCX.Run(func() {
					arrObj := childArgsVal.Object()
					for i := range args {
						args[i] = childCX.Get(arrObj, heap.IndexKey(uint32(i)))
					}
				})

				var callErr error
				parentCX.Run(func() {
					_, ok := parentCX.Completion(func() {
						parentCX.Call(warmupVal.Object(), heap.Undefined, args...)
					})
					if !ok {
						callErr = fmt.Errorf("parent exercise threw")
					}
				})
				if callErr != nil {
					t.Fatalf("parent exercise failed: %v", callErr)
				}
			}()

			// Run a trivial script so parentCX enters and exits normally, clearing the
			// agent's idle value stack of any argument slots from the direct Call above.
			if _, err := runScript(parentCX, "clear_stack.js", "0"); err != nil {
				t.Fatalf("clear stack script failed: %v", err)
			}

			waitWeakNil(t, weakChildCX, "child realm ExecutionContext")
			waitWeakNil(t, weakChildGlob, "child realm global object")
			waitWeakNil(t, weakChildProto, "child realm Object.prototype")

			runtime.KeepAlive(parentCX)
			runtime.KeepAlive(warmupVal)
		})
	}
}

func TestFastPathPollParity(t *testing.T) {
	scale := func(full, short int) int {
		if testing.Short() {
			return short
		}
		return full
	}

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "Calls_OpCall1AndMethods",
			src: fmt.Sprintf(`(() => {
				const fn = JSON.stringify;
				const arr = new Array(16384);
				for (let i = 0; i < arr.length; i++) arr[i] = i;
				const box = { run(x) { return fn(x).length; } };
				let total = 0;
				for (let i = 0; i < %d; i++) {
					total += fn(arr).length;
					total += box.run(arr);
				}
				return total;
			})()`, scale(16, 10)),
		},
		{
			name: "Instanceof_DeepChain",
			src: fmt.Sprintf(`(() => {
				function Base() {}
				let o = new Base();
				for (let i = 0; i < 64; i++) o = Object.create(o);
				let hits = 0;
				for (let i = 0; i < %d; i++) {
					if (o instanceof Base) hits++;
				}
				return hits;
			})()`, scale(8000, 6000)),
		},
		{
			name: "LengthStores_BoxedAndPacked",
			src: fmt.Sprintf(`(() => {
				let total = 0;
				const boxed = new Array(256);
				const packed = new Array(256);
				for (let iter = 0; iter < %d; iter++) {
					for (let i = 0; i < 256; i++) {
						boxed[i] = i %% 2 === 0 ? i : "s";
						packed[i] = i;
					}
					boxed.length = 0;
					packed.length = 0;
					total += boxed.length + packed.length;
				}
				return total;
			})()`, scale(120, 80)),
		},
		{
			name: "RegExp_Kernels",
			src: fmt.Sprintf(`(() => {
				const s = "alpha123 beta456 gamma789 delta000 ".repeat(64);
				const re = /([a-z]+)(\d+)/g;
				let count = 0;
				for (let i = 0; i < %d; i++) {
					re.lastIndex = 0;
					if (re.test(s)) count++;
					const m = s.match(re);
					if (m) count += m.length;
					count += s.replace(re, "$2:$1").length;
				}
				return count;
			})()`, scale(600, 400)),
		},
		{
			name: "String_Kernels",
			src: fmt.Sprintf(`(() => {
				const s = "the-quick-brown-fox-jumps-over-the-lazy-dog-".repeat(64);
				let acc = 0;
				for (let i = 0; i < %d; i++) {
					acc += s.indexOf("lazy");
					acc += s.includes("brown") ? 1 : 0;
					acc += s.split("-").length;
					acc += s.replace("fox", "cat").length;
				}
				return acc;
			})()`, scale(600, 400)),
		},
		{
			name: "Array_Kernels",
			src: fmt.Sprintf(`(() => {
				const n = 70000;
				const arr = new Array(n);
				for (let i = 0; i < n; i++) arr[i] = i;
				let acc = 0;
				for (let i = 0; i < %d; i++) {
					acc += arr.indexOf(n - 1);
					acc += arr.includes(n - 2) ? 1 : 0;
					acc += arr.slice(0, 8192).length;
					acc += arr.slice(0, 2048).join(",").length;
				}
				return acc;
			})()`, scale(6, 4)),
		},
	}

	measure := func(t *testing.T, name string, u *engine.UnboundScript, bypass bool) (uint64, string) {
		t.Helper()
		cx, host := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		var script *engine.Script
		if bypass {
			engine.SetExecTier(cx, engine.ExecTierSlow)
			engine.SetBypassAllFastPaths(cx, true)
			var err error
			script, err = engine.BindUnfusedScript(cx, u)
			if err != nil {
				t.Fatalf("BindUnfusedScript(%s): %v", name, err)
			}
		} else {
			engine.SetExecTier(cx, engine.ExecTierDefault)
			engine.SetBypassAllFastPaths(cx, false)
			script = cx.BindScript(u)
		}
		var (
			val     heap.Value
			evalErr error
		)
		polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
			val, _, evalErr = script.ScriptEvaluation()
		})
		return polls, snapshotOutcomeWithStack(cx, val, evalErr)
	}

	// Fast paths may fuse multiple bytecode steps or avoid redundant intermediate polls,
	// so allow up to a 16x reduction vs slow-unfused while rejecting silent poll drops.
	const maxPollRatio = 16

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, err := engine.ParseUnboundScript(nil, unicodeversion.Default(), tc.name+".js", tc.src)
			if err != nil {
				t.Fatalf("ParseUnboundScript(%s): %v", tc.name, err)
			}
			fastPolls, fastOutcome := measure(t, tc.name, u, false)
			bypassPolls, bypassOutcome := measure(t, tc.name, u, true)
			if fastOutcome != bypassOutcome {
				t.Errorf("outcome mismatch:\n  fast:   %s\n  bypass: %s", fastOutcome, bypassOutcome)
			}
			t.Logf("polls: fast=%d bypass=%d", fastPolls, bypassPolls)
			if bypassPolls < 4 {
				t.Errorf("bypassPolls = %d, want >= 4 so the workload exercises polling", bypassPolls)
				return
			}
			if fastPolls == 0 {
				t.Errorf("fast path dropped polling to 0 while bypassPolls = %d", bypassPolls)
				return
			}
			if fastPolls*maxPollRatio < bypassPolls {
				t.Errorf("fastPolls = %d is more than %dx below bypassPolls = %d", fastPolls, maxPollRatio, bypassPolls)
			}
		})
	}
}
