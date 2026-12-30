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
	"github.com/hajimehoshi/ekuma/internal/datetime"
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
	gotQuiet := run(engine.ExecTierQuiet, false, false)
	gotRef := run(engine.ExecTierSlow, true, true)
	if gotFast != gotRef {
		t.Errorf("%s: fast vs slow-unfused-bypass mismatch:\n  fast: %s\n  ref:  %s", name, gotFast, gotRef)
	}
	if gotQuiet != gotRef {
		t.Errorf("%s: quiet vs slow-unfused-bypass mismatch:\n  quiet: %s\n  ref:   %s", name, gotQuiet, gotRef)
	}
}

func TestFastPathAdversarialMatrix(t *testing.T) {
	cases := []struct {
		name  string
		src   string
		setup func(cx *engine.ExecutionContext) func()
	}{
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

				// String limit checks across concat, compound +=, repeat, join, TypedArray.join,
				// Iterator.join, RegExp.replace, and JSON.stringify.
				const shrunkStringResults = [
					["+=", run(() => { sObj.s += "efghi"; return sObj.s; })],
					["repeat", run(() => "ab".repeat(5))],
					["array.join", run(() => ["aaa", "bbb", "ccc"].join("-"))],
					["typedarray.join", run(() => new Uint8Array([100, 100, 100]).join(","))],
					["iterator.join", run(() => ["aaa", "bbb", "ccc"].values().join("-"))],
					["regexp.replace", run(() => "a1b2c3".replace(/\d/g, "xxxx"))],
					["json.stringify", run(() => JSON.stringify(["aaa", "bbb", "ccc"]))],
				];
				for (const [, r] of shrunkStringResults) {
					out.push(r);
				}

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
				for (const [label, r] of shrunkStringResults) {
					if (r[0] !== "err" || r[1] !== "RangeError") {
						throw new Error(label + ": expected RangeError under shrunk string limit, got " + JSON.stringify(r));
					}
				}
				const restoredStringResults = [
					["+=", run(() => { sObj.s += "efghi"; return sObj.s; })],
					["repeat", run(() => "ab".repeat(6))],
					["array.join", run(() => ["aaa", "bbb", "ccc"].join("-"))],
					["typedarray.join", run(() => new Uint8Array([100, 100, 100]).join(","))],
					["iterator.join", run(() => ["aaa", "bbb", "ccc"].values().join("-"))],
					["regexp.replace", run(() => "a1b2c3".replace(/\d/g, "xxxx"))],
					["json.stringify", run(() => JSON.stringify(["aaa", "bbb", "ccc"]))],
				];
				for (const [label, r] of restoredStringResults) {
					if (r[0] !== "ok") {
						throw new Error(label + ": expected success after restoring limits, got " + JSON.stringify(r));
					}
					out.push(r);
				}
				out.push(run(() => new ArrayBuffer(24).byteLength));
				out.push(run(() => { mNum.set(16, 32); return mNum.size; }));
				out.push(run(() => { mStr.set("k16", 32); return mStr.size; }));
				out.push(run(() => { mBig.set(16n, 32); return mBig.size; }));
				return out;
			})()`,
		},
		{
			name: "DateEmptyZoneNameUnderShrunkLimit",
			setup: func(cx *engine.ExecutionContext) func() {
				prevStr := limits.StringLength()
				cx.SetDefaultTimeZone(datetime.LocationZone(time.FixedZone("", 0)))
				g := cx.GlobalObject().Object()
				cx.Define(g, cx.Intern("__setStrLimit"), cx.NewFunction("__setStrLimit", func(cx *engine.ExecutionContext, this heap.Value, args []heap.Value) heap.Value {
					limits.SetStringLength(int(args[0].Number()))
					return heap.Undefined
				}), heap.FlagsData)
				return func() {
					limits.SetStringLength(prevStr)
					cx.SetDefaultTimeZone(nil)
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
				const d = new Date(0);
				__setStrLimit(32);
				const r1 = run(() => d.toTimeString());
				const r2 = run(() => d.toString());
				const r3 = run(() => Date());
				__setStrLimit(8);
				const r4 = run(() => d.toTimeString());
				const r5 = run(() => d.toString());
				const r6 = run(() => Date());
				__setStrLimit(1024);
				if (r1[0] !== "ok" || r1[1] !== "00:00:00 GMT+0000") {
					throw new Error("toTimeString@32: " + JSON.stringify(r1));
				}
				for (const [label, r] of [["toString@32", r2], ["Date()@32", r3], ["toTimeString@8", r4], ["toString@8", r5], ["Date()@8", r6]]) {
					if (r[0] !== "err" || r[1] !== "RangeError") {
						throw new Error(label + ": expected RangeError, got " + JSON.stringify(r));
					}
				}
				out.push(r1, r2, r3, r4, r5, r6);
				return out;
			})()`,
		},
		{
			name: "ShrunkStringLengthBuiltinsAndKernels",
			setup: func(cx *engine.ExecutionContext) func() {
				prevStr := limits.StringLength()
				cx.SetDefaultTimeZone(datetime.LocationZone(time.UTC))
				g := cx.GlobalObject().Object()
				cx.Define(g, cx.Intern("__setStrLimit"), cx.NewFunction("__setStrLimit", func(cx *engine.ExecutionContext, this heap.Value, args []heap.Value) heap.Value {
					limits.SetStringLength(int(args[0].Number()))
					return heap.Undefined
				}), heap.FlagsData)
				cx.Define(g, cx.Intern("__restoreStrLimit"), cx.NewFunction("__restoreStrLimit", func(cx *engine.ExecutionContext, this heap.Value, args []heap.Value) heap.Value {
					limits.SetStringLength(prevStr)
					return heap.Undefined
				}), heap.FlagsData)
				return func() {
					limits.SetStringLength(prevStr)
					cx.SetDefaultTimeZone(nil)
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

				// Pre-create strings and warm caches before lowering limits.
				const d = new Date(0);
				const badDate = new Date(NaN);
				const preURI = "abcde%20f";
				const preURIFit = "%41%42%43%44";
				const preURIMalformed = "ab%ZZ";
				const preUnescape = "abcde%21";
				const preTag = Object.prototype.toString.call([]);
				out.push(preTag);

				// Warm Date and Number kernels.
				for (let i = 0; i < 4; i++) {
					d.toUTCString();
					d.toString();
					d.toISOString();
					badDate.toString();
					badDate.toUTCString();
					String.fromCharCode(65);
					(12345).toString();
					(12345).toString(2);
					(1.5).toFixed(4);
					(1.5).toPrecision(4);
					(1.5).toExponential(4);
				}

				// 1. Date fast-path (0-arg) vs slow-path (1-arg) under limits 8 and 16.
				const expectRange = [];
				const expectOK = [];
				for (const lim of [8, 16]) {
					__setStrLimit(lim);
					const rUTC0 = run(() => d.toUTCString());
					const rUTC1 = run(() => d.toUTCString(0));
					const rStr0 = run(() => d.toString());
					const rStr1 = run(() => d.toString(0));
					const rISO0 = run(() => d.toISOString());
					const rISO1 = run(() => d.toISOString(0));
					const rBadStr0 = run(() => badDate.toString());
					const rBadStr1 = run(() => badDate.toString(0));
					const rBadUTC0 = run(() => badDate.toUTCString());
					const rBadUTC1 = run(() => badDate.toUTCString(0));
					const rBadThis = run(() => Date.prototype.toISOString.call({}));
					const rBadISO = run(() => badDate.toISOString());
					out.push(rUTC0, rUTC1, rStr0, rStr1, rISO0, rISO1, rBadStr0, rBadStr1, rBadUTC0, rBadUTC1, rBadThis, rBadISO);
					expectRange.push(
						["toUTCString@" + lim, rUTC0], ["toUTCString(0)@" + lim, rUTC1],
						["toString@" + lim, rStr0], ["toString(0)@" + lim, rStr1],
						["toISOString@" + lim, rISO0], ["toISOString(0)@" + lim, rISO1],
						["badDate.toISOString@" + lim, rBadISO],
					);
					if (lim === 8) {
						expectRange.push(
							["badDate.toString@8", rBadStr0], ["badDate.toString(0)@8", rBadStr1],
							["badDate.toUTCString@8", rBadUTC0], ["badDate.toUTCString(0)@8", rBadUTC1],
						);
					} else {
						expectOK.push(
							["badDate.toString@16", rBadStr0, "Invalid Date"],
							["badDate.toString(0)@16", rBadStr1, "Invalid Date"],
							["badDate.toUTCString@16", rBadUTC0, "Invalid Date"],
							["badDate.toUTCString(0)@16", rBadUTC1, "Invalid Date"],
						);
					}
					if (rBadThis[0] !== "err" || rBadThis[1] !== "TypeError") {
						__restoreStrLimit();
						throw new Error("toISOString invalid this: " + JSON.stringify(rBadThis));
					}
				}

				// 2. String.fromCharCode 1-arg non-ASCII and multi-arg pure-ASCII with valueOf order.
				__setStrLimit(1);
				const rFCC1 = run(() => String.fromCharCode(0x41));
				const rFCC2 = run(() => String.fromCharCode(0x80));
				const rFCC3 = run(() => String.fromCharCode(0x3042));
				__setStrLimit(2);
				const rFCC4 = run(() => String.fromCharCode(0x80));
				const rFCC5 = run(() => String.fromCharCode(0x3042));
				__setStrLimit(4);
				const effects = [];
				const mkArg = (code, label) => ({
					valueOf() {
						effects.push(label);
						return code;
					},
				});
				const rFCC6 = run(() => String.fromCharCode(65, 66, 67, 68));
				const rFCC7 = run(() => String.fromCharCode(65, 66, 67, 68, 69));
				const rFCC8 = run(() => String.fromCharCode(mkArg(65, "a"), mkArg(66, "b"), mkArg(67, "c"), mkArg(68, "d"), mkArg(69, "e")));
				out.push(rFCC1, rFCC2, rFCC3, rFCC4, rFCC5, rFCC6, rFCC7, rFCC8, effects.join(","));
				expectOK.push(["fromCharCode(0x41)@1", rFCC1, "A"], ["fromCharCode(0x80)@2", rFCC4, "\u0080"], ["fromCharCode(4)@4", rFCC6, "ABCD"]);
				expectRange.push(
					["fromCharCode(0x80)@1", rFCC2], ["fromCharCode(0x3042)@1", rFCC3],
					["fromCharCode(0x3042)@2", rFCC5], ["fromCharCode(5)@4", rFCC7], ["fromCharCode(5 objs)@4", rFCC8],
				);

				// 3. decodeURI, decodeURIComponent, unescape overflow vs valid vs malformed.
				__setStrLimit(4);
				const rDec1 = run(() => decodeURI(preURI));
				const rDec2 = run(() => decodeURIComponent(preURI));
				const rUnesc1 = run(() => unescape(preUnescape));
				const rDecFit = run(() => decodeURI(preURIFit));
				const rDecCompFit = run(() => decodeURIComponent(preURIFit));
				const rUnescFit = run(() => unescape(preURIFit));
				const rMal1 = run(() => decodeURI(preURIMalformed));
				const rMal2 = run(() => decodeURIComponent(preURIMalformed));
				out.push(rDec1, rDec2, rUnesc1, rDecFit, rDecCompFit, rUnescFit, rMal1, rMal2);
				expectRange.push(["decodeURI overflow", rDec1], ["decodeURIComponent overflow", rDec2], ["unescape overflow", rUnesc1]);
				expectOK.push(["decodeURI fit", rDecFit, "ABCD"], ["decodeURIComponent fit", rDecCompFit, "ABCD"], ["unescape fit", rUnescFit, "ABCD"]);

				// 4. Cached ObjectTagString hit under shrunk limit.
				__setStrLimit(8);
				const rTag = run(() => Object.prototype.toString.call([]));
				out.push(rTag);
				expectRange.push(["ObjectTagString cache hit", rTag]);

				// 5. Inline BigInt64.prototype.toString(2) and Number.prototype formatting parity.
				__setStrLimit(8);
				const rBigOver = run(() => (1n << 30n).toString(2));
				const rBigOK = run(() => (1n << 4n).toString(2));
				const rNum10 = run(() => (123456789).toString());
				const rNum10Arg = run(() => (123456789).toString(10));
				const rNum2OK = run(() => (255).toString(2));
				const rNum2Over = run(() => (511).toString(2));
				const rFixed = run(() => (1.5).toFixed(10));
				const rPrec = run(() => (1.5).toPrecision(10));
				const rExp = run(() => (1.5).toExponential(10));
				const rFixedBig = run(() => (1e25).toFixed());
				__setStrLimit(2);
				const rNaNStr = run(() => (NaN).toString());
				const rNaNFixed = run(() => (NaN).toFixed());
				const rNaNPrec = run(() => (NaN).toPrecision(1));
				const rNaNExp = run(() => (NaN).toExponential());
				const rInfExp = run(() => (Infinity).toExponential(1));
				const rNum3 = run(() => (123).toString());
				const rNum2 = run(() => (12).toString());
				out.push(rBigOver, rBigOK, rNum10, rNum10Arg, rNum2OK, rNum2Over, rFixed, rPrec, rExp, rFixedBig);
				out.push(rNaNStr, rNaNFixed, rNaNPrec, rNaNExp, rInfExp, rNum3, rNum2);
				expectRange.push(
					["bigint64.toString(2)", rBigOver], ["num.toString()", rNum10], ["num.toString(10)", rNum10Arg],
					["num.toString(2)", rNum2Over], ["toFixed", rFixed], ["toPrecision", rPrec], ["toExponential", rExp],
					["NaN.toString", rNaNStr], ["NaN.toFixed", rNaNFixed], ["NaN.toPrecision", rNaNPrec],
					["NaN.toExponential", rNaNExp], ["Inf.toExponential", rInfExp], ["123.toString@2", rNum3],
				);
				expectOK.push(["bigint64 ok", rBigOK, "10000"], ["255.toString(2)", rNum2OK, "11111111"], ["12.toString@2", rNum2, "12"]);

				__restoreStrLimit();
				if (effects.join(",") !== "a,b,c,d,e") {
					throw new Error("fromCharCode valueOf order: " + effects.join(","));
				}
				for (const [label, r] of expectRange) {
					if (r[0] !== "err" || r[1] !== "RangeError") {
						throw new Error(label + ": expected RangeError, got " + JSON.stringify(r));
					}
				}
				for (const [label, r, want] of expectOK) {
					if (r[0] !== "ok" || r[1] !== want) {
						throw new Error(label + ": expected " + want + ", got " + JSON.stringify(r));
					}
				}
				for (const [label, r] of [["decodeURI malformed", rMal1], ["decodeURIComponent malformed", rMal2]]) {
					if (r[0] !== "err" || r[1] !== "URIError") {
						throw new Error(label + ": expected URIError, got " + JSON.stringify(r));
					}
				}
				out.push(run(() => Object.prototype.toString.call([])));
				return out;
			})()`,
		},
		{
			name: "ShrunkStringLengthTiersAndConversions",
			setup: func(cx *engine.ExecutionContext) func() {
				prevStr := limits.StringLength()
				g := cx.GlobalObject().Object()
				cx.Define(g, cx.Intern("__setStrLimit"), cx.NewFunction("__setStrLimit", func(cx *engine.ExecutionContext, this heap.Value, args []heap.Value) heap.Value {
					limits.SetStringLength(int(args[0].Number()))
					return heap.Undefined
				}), heap.FlagsData)
				cx.Define(g, cx.Intern("__restoreStrLimit"), cx.NewFunction("__restoreStrLimit", func(cx *engine.ExecutionContext, this heap.Value, args []heap.Value) heap.Value {
					limits.SetStringLength(prevStr)
					return heap.Undefined
				}), heap.FlagsData)
				return func() {
					limits.SetStringLength(prevStr)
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

				// Helper functions warmed across execFast, execQuiet, and execTierSlow.
				function strCall(x) { return String(x); }
				function emptyPlus(x) { return "" + x; }
				function plusEmpty(x) { return x + ""; }
				function tpl(x) { return ` + "`${x}`" + `; }
				function numToStr(x) { return x.toString(); }
				function appendK(s) { const alias = s; s += "efgh"; return [alias, s]; }
				function appendReg(s, r) { const alias = s; s += r; return [alias, s]; }
				function prependK(s) { const alias = s; s = "ef" + s; return [alias, s]; }
				function prependReg(s, l) { const alias = s; s = l + s; return [alias, s]; }
				function appendEmptyK(s) { s += ""; return s; }
				function prependEmptyK(s) { s = "" + s; return s; }

				// Pre-allocated strings before shrinking limits.
				const preShortOK = "abcdef";
				const preShortSurr = "ab\uD800c";
				const preLongOK = "abcdefghij";
				const preLongSurr = "abcdef\uD800gh";
				const preShortLower = "abcdef";
				const preShortUpper = "ABCDEF";
				const preShortMixed = "Abcdef";
				const preShortFit = "AbCd";
				const preShortSeven = "abcdefg";

				// Warm up all helper paths.
				for (let i = 0; i < 6; i++) {
					strCall(123456789);
					strCall(undefined);
					strCall(false);
					strCall(true);
					strCall(null);
					emptyPlus(123456789);
					plusEmpty(123456789);
					emptyPlus(5);
					plusEmpty(5);
					emptyPlus(42);
					plusEmpty(42);
					emptyPlus(500);
					plusEmpty(500);
					tpl(123456789);
					numToStr(123456789);
					appendK("abcd");
					appendReg("abcd", "efgh");
					prependK("abcd");
					prependReg("abcd", "ef");
					appendEmptyK("abcd");
					prependEmptyK("abcd");
				}

				const expectRange = [];
				const expectOK = [];

				// 1. Primitive-to-string conversions under limit 4.
				__setStrLimit(4);
				const rStrNum = run(() => strCall(123456789));
				const rStrUndef = run(() => strCall(undefined));
				const rStrFalse = run(() => strCall(false));
				const rStrTrue = run(() => strCall(true));
				const rStrNull = run(() => strCall(null));
				const rEmptyNum = run(() => emptyPlus(123456789));
				const rNumEmpty = run(() => plusEmpty(123456789));
				const rEmptyUndef = run(() => emptyPlus(undefined));
				const rTplNum = run(() => tpl(123456789));
				const rNumToStr = run(() => numToStr(123456789));
				const rObjPreStr = run(() => strCall({ toString() { return preLongOK; } }));
				const rObjNum = run(() => strCall({ toString() { return 123456789; } }));
				out.push(rStrNum, rStrUndef, rStrFalse, rStrTrue, rStrNull, rEmptyNum, rNumEmpty, rEmptyUndef, rTplNum, rNumToStr, rObjPreStr, rObjNum);
				expectRange.push(
					["String(123456789)@4", rStrNum],
					["String(undefined)@4", rStrUndef],
					["String(false)@4", rStrFalse],
					["''+123456789@4", rEmptyNum],
					["123456789+''@4", rNumEmpty],
					["''+undefined@4", rEmptyUndef],
					["tpl(123456789)@4", rTplNum],
					["(123456789).toString()@4", rNumToStr],
					["String(obj->num)@4", rObjNum],
				);
				expectOK.push(
					["String(true)@4", rStrTrue, "true"],
					["String(null)@4", rStrNull, "null"],
					["String(obj->preLong)@4", rObjPreStr, preLongOK],
				);

				// 2. Small integer OpConcatK / OpPrependK (n < 1000) under limits 0, 1, 2, 4.
				for (const lim of [0, 1, 2, 4]) {
					__setStrLimit(lim);
					for (const [val, want] of [[5, "5"], [42, "42"], [500, "500"]]) {
						const rL = run(() => emptyPlus(val));
						const rR = run(() => plusEmpty(val));
						out.push(rL, rR);
						if (want.length > lim) {
							expectRange.push(["''+" + val + "@" + lim, rL], [val + "+''@" + lim, rR]);
						} else {
							expectOK.push(["''+" + val + "@" + lim, rL, want], [val + "+''@" + lim, rR, want]);
						}
					}
				}

				// 3. Short-string OpAppend/OpAppendK/OpPrepend/OpPrependK under limit 6 (< shortstrings.MaxBytes == 8)
				//    plus empty-operand identity.
				__setStrLimit(6);
				const rAppKOver = run(() => appendK("abcd"));
				const rAppKFit = run(() => appendK("ab"));
				const rAppRegOver = run(() => appendReg("abcd", "efgh"));
				const rPrepKOver = run(() => prependK("abcde"));
				const rPrepKFit = run(() => prependK("abcd"));
				const rPrepRegOver = run(() => prependReg("abcde", "ef"));
				const rIdLongR = run(() => plusEmpty(preLongOK));
				const rIdLongL = run(() => emptyPlus(preLongOK));
				const rIdShortApp = run(() => appendEmptyK(preShortSeven));
				const rIdShortPrep = run(() => prependEmptyK(preShortSeven));
				out.push(rAppKOver, rAppKFit, rAppRegOver, rPrepKOver, rPrepKFit, rPrepRegOver, rIdLongR, rIdLongL, rIdShortApp, rIdShortPrep);
				expectRange.push(
					["appendK over@6", rAppKOver],
					["appendReg over@6", rAppRegOver],
					["prependK over@6", rPrepKOver],
					["prependReg over@6", rPrepRegOver],
				);
				expectOK.push(
					["preLong+''@6", rIdLongR, preLongOK],
					["''+preLong@6", rIdLongL, preLongOK],
					["short7+=''@6", rIdShortApp, preShortSeven],
					["''+short7@6", rIdShortPrep, preShortSeven],
				);

				// 4. Pre-allocated strings with toWellFormed and short ASCII toLowerCase/toUpperCase under limit 4.
				__setStrLimit(4);
				const rWFShortOK = run(() => preShortOK.toWellFormed());
				const rWFShortSurr = run(() => preShortSurr.toWellFormed());
				const rWFLongOK = run(() => preLongOK.toWellFormed());
				const rWFLongSurr = run(() => preLongSurr.toWellFormed());
				const rLowerId = run(() => preShortLower.toLowerCase());
				const rUpperId = run(() => preShortUpper.toUpperCase());
				const rLowerChg = run(() => preShortMixed.toLowerCase());
				const rUpperChg = run(() => preShortMixed.toUpperCase());
				const rLowerFit = run(() => preShortFit.toLowerCase());
				const rUpperFit = run(() => preShortFit.toUpperCase());
				out.push(rWFShortOK, rWFShortSurr, rWFLongOK, rWFLongSurr, rLowerId, rUpperId, rLowerChg, rUpperChg, rLowerFit, rUpperFit);
				expectOK.push(
					["shortOK.toWellFormed@4", rWFShortOK, preShortOK],
					["longOK.toWellFormed@4", rWFLongOK, preLongOK],
					["shortLower.toLowerCase@4", rLowerId, preShortLower],
					["shortUpper.toUpperCase@4", rUpperId, preShortUpper],
					["shortFit.toLowerCase@4", rLowerFit, "abcd"],
					["shortFit.toUpperCase@4", rUpperFit, "ABCD"],
				);
				expectRange.push(
					["shortSurr.toWellFormed@4", rWFShortSurr],
					["longSurr.toWellFormed@4", rWFLongSurr],
					["shortMixed.toLowerCase@4", rLowerChg],
					["shortMixed.toUpperCase@4", rUpperChg],
				);

				__restoreStrLimit();
				if (rAppKFit[0] !== "ok" || rAppKFit[1][1] !== "abefgh") {
					throw new Error("appendK fit@6: " + JSON.stringify(rAppKFit));
				}
				if (rPrepKFit[0] !== "ok" || rPrepKFit[1][1] !== "efabcd") {
					throw new Error("prependK fit@6: " + JSON.stringify(rPrepKFit));
				}
				for (const [label, r] of expectRange) {
					if (r[0] !== "err" || r[1] !== "RangeError") {
						throw new Error(label + ": expected RangeError, got " + JSON.stringify(r));
					}
				}
				for (const [label, r, want] of expectOK) {
					if (r[0] !== "ok" || r[1] !== want) {
						throw new Error(label + ": expected " + want + ", got " + JSON.stringify(r));
					}
				}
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

func TestFastPathStringConcatApplyAndEmptyParity(t *testing.T) {
	assertFastPathContractDiff(t, "StringConcatApplyAndEmptyParity", `
		const long20 = "a".repeat(20);
		const long300 = "b".repeat(300);
		let tail = "aaaaaaaa";
		for (let i = 0; i < 6; i++) {
			tail += "bb";
		}
		const nonASCII = "あ".repeat(10);

		shrinkLimit();

		const out = [];
		function checkThrow(fn, name) {
			try {
				fn();
				out.push(name + ":ok");
			} catch (e) {
				out.push(name + ":" + (e instanceof RangeError ? "RangeError" : String(e)));
			}
		}
		for (let i = 0; i < 4; i++) {
			checkThrow(() => String.prototype.concat.apply("12345678", ["12345678", "9"]), "short");
			checkThrow(() => String.prototype.concat.apply("aaaaaaaaaa", ["bbbbbbbbbb"]), "inline");
			checkThrow(() => String.prototype.concat.apply("aaaaaaaaaa", [long300]), "builder");
			checkThrow(() => String.prototype.concat.apply(tail, ["x"]), "tail");
			for (const s of [long20, long300, nonASCII]) {
				out.push(
					s.concat() === s,
					s.concat("") === s,
					s.concat("", "") === s,
					"".concat(s) === s,
					"".concat(s, "") === s,
					String.prototype.concat.apply(s, []) === s,
					String.prototype.concat.apply(s, [""]) === s,
					String.prototype.concat.apply(s, ["", ""]) === s,
					String.prototype.concat.apply("", [s]) === s,
					String.prototype.concat.apply("", [s, ""]) === s,
					(s + "") === s,
					("" + s) === s,
					(s + "" + "") === s,
					("" + s + "") === s,
					`+"`${s}`"+` === s,
				);
				checkThrow(() => s.concat("a"), "s.concat(a)");
				checkThrow(() => s.concat("", "a"), "s.concat('',a)");
				checkThrow(() => String.prototype.concat.apply(s, ["a"]), "apply(s,[a])");
				checkThrow(() => s + "" + "a", "s+''+a");
			}
		}
		out.join(",");
	`, func(cx *engine.ExecutionContext) func() {
		prev := limits.StringLength()
		fn := cx.NewFunction("shrinkLimit", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			limits.SetStringLength(16)
			return heap.Undefined
		})
		cx.Set(heap.ValueRawObject(cx.GlobalObject()), heap.NamedKey(cx.Intern("shrinkLimit")), fn)
		return func() {
			limits.SetStringLength(prev)
		}
	})
}
