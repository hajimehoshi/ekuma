// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"testing"
)

func TestLeafCalls(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "leaf", `
		function one() { return 1; }
		function second(a, b) { return b; }
		function sum(seed, n) {
			let result = seed;
			for (let i = 0; i < n; i++) {
				result += one();
				result = second(8, 2) + result;
			}
			return result;
		}
		function counter(x) {
			function inc() { x++; }
			function dec() { x--; }
			inc();
			inc();
			return () => { dec(); dec(); inc(); return x; };
		}
		function omitted() { second(1, 99); return second(2) === undefined; }
		[sum(0, 3), sum("", 2), omitted(), omitted(), counter(4)(), counter(4n)()].join("|");
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cx.ToString(v), "9|2211|true|true|5|5"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestReceiverlessInlineCallsSetThis(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "receiverless", `
		function strictThis() { "use strict"; return this; }
		function sloppyThis() { return this; }
		function check() { return strictThis() === undefined && sloppyThis() === globalThis; }
		check();
		check();
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got := cx.ToString(v); got != "true" {
		t.Errorf("got %q, want true", got)
	}
}

func TestSurplusArgumentsAcrossInlineCalls(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "surplus", `
		function read(a) {
			"use strict";
			a += arguments[1];
			return a + arguments[2];
		}
		function mapped(a) {
			a += 1;
			const args = arguments;
			const inspect = () => a;
			args[0] += read(1, 2, 3);
			return [args, inspect];
		}
		function observe(f) { return f.arguments[2]; }
		function legacy(a) { return a + observe(legacy); }
		function run(seed) {
			let total = seed;
			for (let i = 0; i < 3; i++) total += read(i, 4, 5);
			const [a, inspect] = mapped(10, 20, 30);
			const [other] = {mapped}.mapped(40, 50, 60);
			return [total, a[0], a[1], a[2], inspect(), legacy(2, 7, 8), other[2]].join("|");
		}
		run(0);
		run(1);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cx.ToString(v), "31|17|20|30|17|10|60"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestExtendedLeafCalls(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "extended_leaf", `
		function add(a, b) { return a + b; }
		function sub(a, b) { return a - b; }
		function mul(a, b) { return a * b; }
		function getVal(o) { return o.v; }
		function cmpLt(a, b) { return a.v < b.v; }
		function cmpGe(a, b) { return a.v >= b.v; }

		var STATE_A = 1;
		var STATE_B = 4;
		var STATE_NOT_B = ~STATE_B;
		var proto = { v: 99 };
		var obj1 = Object.create(proto);
		var obj2 = { v: 10 };
		var obj3 = { v: 20 };
		var getterObj = { get v() { return 77; } };

		function Box(list, state) {
			this.list = list;
			this.state = state;
		}
		Box.prototype.size = function() { return this.list.length; };
		Box.prototype.at = function(i) { return this.list[i]; };
		Box.prototype.reset = function() { this.state = STATE_A; };
		Box.prototype.mark = function() { this.state = this.state | STATE_B; };
		Box.prototype.unmark = function() { this.state = this.state & STATE_NOT_B; };

		var bInts = new Box([10, 20, 30], 0);
		var bNums = new Box([1.5, 2.5], 0);
		var bMixed = new Box(["a", , "c"], 0);

		let acc = 0;
		for (let i = 0; i < 4; i++) {
			acc += add(2, 3);
			acc += sub(10, 4);
			acc += mul(2, 3);
			acc += getVal(obj2);
			acc += bInts.size();
			acc += bInts.at(1);
			acc += bNums.at(0);
		}
		bInts.reset();
		const s1 = bInts.state;
		bInts.mark();
		const s2 = bInts.state;
		bInts.unmark();
		const s3 = bInts.state;
		STATE_B = 8;
		bInts.mark();
		const s4 = bInts.state;

		const frozen = Object.freeze({ state: 1 });
		Box.prototype.mark.call(frozen);

		[
			acc,
			add("a", "b"),
			getVal(obj1),
			getVal(getterObj),
			bMixed.at(0),
			bMixed.at(1) === undefined,
			cmpLt(obj2, obj3),
			cmpLt(obj3, obj2),
			cmpGe(obj2, obj2),
			cmpLt({ v: NaN }, obj2),
			s1, s2, s3, s4,
			frozen.state,
		].join("|");
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cx.ToString(v), "206|ab|99|77|a|true|true|false|true|false|1|5|1|9|1"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestForwardCtor(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "forward_ctor", `
		var Class = {
			create: function() {
				return function() {
					this.initialize.apply(this, arguments);
				};
			}
		};

		var Vec = Class.create();
		Vec.prototype = {
			x: 0, y: 0, z: 0,
			initialize: function(x, y, z) {
				this.x = (x ? x : 0);
				this.y = (y ? y : 0);
				this.z = (z ? z : 0);
			}
		};

		var Col = Class.create();
		Col.prototype = {
			r: 0, g: 0, b: 0,
			initialize: function(r, g, b) {
				if (!r) r = 0.5;
				if (!g) g = 0.5;
				if (!b) b = 0.5;
				this.r = r;
				this.g = g;
				this.b = b;
			}
		};

		var Holder = Class.create();
		Holder.prototype = {
			initialize: function(v) {
				this.inner = new Vec(v, v + 1, v + 2);
			}
		};

		// Also create >8 distinct classes sharing the same FuncProto to exercise cache eviction.
		var extras = [];
		for (var k = 0; k < 10; k++) {
			var C = Class.create();
			C.prototype = { initialize: function(a) { this.a = a; } };
			extras.push(C);
		}

		var out = [];
		for (var i = 0; i < 3; i++) {
			var v1 = new Vec(1, 0, 3);
			var c1 = new Col(0, 2, 0);
			var h1 = new Holder(4);
			out.push(v1.x + "," + v1.y + "," + v1.z);
			out.push(c1.r + "," + c1.g + "," + c1.b);
			out.push(h1.inner.x + "," + h1.inner.z);
		}
		var sum = 0;
		for (var k = 0; k < extras.length; k++) {
			sum += new extras[k](k + 1).a;
		}
		// Mutate prototype initialize and verify invalidation.
		Vec.prototype.initialize = function(x) { this.x = x * 10; };
		var v2 = new Vec(5);
		// Add setter on prototype and verify SimpleCtor falls back.
		var setterHit = 0;
		Object.defineProperty(Col.prototype, "r", {
			set: function(val) { setterHit += val; },
			get: function() { return setterHit; },
			configurable: true,
		});
		var c2 = new Col(7, 2, 3);

		[out[0], out[1], out[2], sum, v2.x, setterHit, c2.g].join("|");
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cx.ToString(v), "1,0,3|0.5,2,0.5|4,6|55|50|7|2"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFusedArithmeticAndBitwise(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "fused_arith", `
		// Compound member updates with OpInc/OpDec/OpAddK/OpAdd.
		function bumpObj(o, d) {
			o.x += 1;
			o.x -= 1;
			o.x += 5;
			o.x += d;
			return o.x;
		}
		var o1 = { x: 10 }, o2 = { y: 0, x: 20 };
		const rObj = [bumpObj(o1, 3), bumpObj(o2, 4), bumpObj(o1, 2)];

		// Compound index updates (PackedInts, PackedNums, overflow, boxed, constant index).
		function bumpArr(a, i, d) {
			a[i] += 1;
			a[i] -= 1;
			a[i] += 5;
			a[i] += d;
			a[0] += 1;
			return a[i];
		}
		var ai = [1, 10, 20];
		var af = [1.5, 2.5];
		var ao = [1, 0x7fffffff];
		const rArr = [bumpArr(ai, 1, 2), ai[0], bumpArr(af, 1, 0.5), af[0], bumpArr(ao, 1, 1)];

		// Bitwise fusions (Crypto am3 patterns + TypedArray + self-add).
		function bitOps(src, dst, n) {
			var acc = 0;
			var i = 0, j = 0;
			while (--n >= 0) {
				var lo = src[i] & 0x3fff;
				var hi = src[i++] >> 14;
				var m = ((lo & 0x3fff) << 14) + hi;
				dst[j++] = m & 0xfffffff;
				acc += m & 0xff;
				acc += (hi << 2);
				acc += (lo >> 1);
			}
			return acc;
		}
		var srcInt = [0x12345, 0x23456, 0x34567];
		var dstInt = [0, 0, 0];
		var rBit1 = bitOps(srcInt, dstInt, 3);
		var srcFloat = [0x12345 + 0.0, 0x23456 + 0.5, 0x34567 + 0.0];
		var dstFloat = [0.5, 0.5, 0.5];
		var rBit2 = bitOps(srcFloat, dstFloat, 3);
		var ta = new Int32Array([0x12345, 0x23456, 0x34567]);
		var dstTa = [0, 0, 0];
		var rBit3 = bitOps(ta, dstTa, 3);

		// Self-add after OpGetIndex on PackedNums.
		function selfAdd(a, i) {
			var x = a[i];
			return x + x;
		}
		const rSelf = selfAdd([1.25, 2.5], 1);

		// Modulo with +0 and -0.
		function modK(x) { return x % 5; }
		function modV(x, y) { return x % y; }
		const rNegZeroK = Object.is(modK(-0), -0);
		const rPosZeroK = Object.is(modK(0), 0);
		const rNegZeroV = Object.is(modV(-0, 5), -0);
		const rPosZeroV = Object.is(modV(0, 5), 0);

		// Upvalue loop bound fusion (OpInc + OpGetUpval + OpLoopLt/OpLoopLe).
		function makeLoop(limit) {
			return function() {
				var s = 0;
				for (var i = 1; i <= limit; i++) {
					s += i;
					if (i === 3) limit = 5;
				}
				for (var j = 0; j < limit; j++) {
					s += j;
				}
				return s;
			};
		}
		const rUpval = makeLoop(10)();

		[
			rObj.join(","),
			rArr.join(","),
			rBit1 === rBit2 && rBit2 === rBit3,
			dstInt.join(",") === dstFloat.join(",") && dstFloat.join(",") === dstTa.join(","),
			rSelf,
			rNegZeroK, rPosZeroK, rNegZeroV, rPosZeroV,
			rUpval,
		].join("|");
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cx.ToString(v), "18,29,25|17,2,8,2.5,2147483653|true|true|5|true|true|true|true|25"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRegExpDiscardAndFastPaths(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "regexp_discard", `
		function runExec(discard) {
			var re = /(a+)(b+)/g;
			var s = "xxaabbb yyab zz";
			var indices = [];
			var statics = [];
			for (var i = 0; i < 3; i++) {
				if (discard) {
					re.exec(s);
				} else {
					var _ = re.exec(s);
				}
				indices.push(re.lastIndex);
				statics.push([RegExp.$1, RegExp.$2, RegExp.lastMatch, RegExp.leftContext, RegExp.rightContext].join(":"));
			}
			return indices.join(",") + "/" + statics.join(";");
		}

		function runReplace(discard) {
			var re1 = /(foo)/g;
			var re2 = /BAR/gi;
			re1.lastIndex = 5;
			if (discard) {
				"xx foo yy foo".replace(re1, "[$1-$$-$&-$\x60-$']");
				"abc bar def BAR".replace(re2, "X");
				"hello world".replace("world", "js");
			} else {
				var a = "xx foo yy foo".replace(re1, "[$1-$$-$&-$\x60-$']");
				var b = "abc bar def BAR".replace(re2, "X");
				var c = "hello world".replace("world", "js");
			}
			return [re1.lastIndex, re2.lastIndex, RegExp.lastMatch, RegExp.leftContext, RegExp.rightContext].join(":");
		}

		function runMatchSplit(discard) {
			var reG = /([0-9]+)/g;
			reG.lastIndex = 3;
			var reS = /(,)/;
			if (discard) {
				"a12b34c".match(reG);
				"a,b,c".split(reS);
			} else {
				var m = "a12b34c".match(reG);
				var sp = "a,b,c".split(reS);
			}
			return [reG.lastIndex, RegExp.$1, RegExp.lastMatch, RegExp.input].join(":");
		}

		// Case-insensitive ASCII literal and 1-byte / 2-byte first-byte skip.
		const fold = [
			/hello/i.test("xxxHeLLoyyy"),
			/hello/i.exec("xxxHeLLoyyy").index,
			"aAbB".replace(/ab/gi, "X"),
			/[xy]123/.exec("zzzz y123")[0],
			/[xy]123/.test("zzzz w123"),
			"café HELLO".match(/hello/i)[0],
		].join(",");

		[
			runExec(true) === runExec(false),
			runReplace(true) === runReplace(false),
			runMatchSplit(true) === runMatchSplit(false),
			fold,
		].join("|");
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cx.ToString(v), "true|true|true|true,3,aXB,y123,false,HELLO"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestExtendedLeafCallsAndSimpleCtor(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "ext-leaf-ctor", `
		var MASK_HELD = 4;
		var STATE_SUSP = 2;
		var Dir = { NONE: 0, FWD: 1, BWD: 2 };

		function Item(state, dir, v1, v2) {
			this.state = state;
			this.dir = dir;
			this.v1 = v1;
			this.v2 = v2;
			this.satisfied = true;
		}
		Item.prototype.markUnsatisfied = function() { this.satisfied = false; };
		Item.prototype.isHeldOrSusp = function() {
			return (this.state & MASK_HELD) != 0 || (this.state == STATE_SUSP);
		};
		Item.prototype.isSatisfied = function() { return this.dir != Dir.NONE; };
		Item.prototype.select = function() {
			return (this.dir == Dir.FWD) ? this.v1 : this.v2;
		};

		// Warm up caches then exercise hot leaf paths and edge cases.
		const a = new Item(0, Dir.FWD, "L", "R");
		const b = new Item(MASK_HELD, Dir.BWD, "L2", "R2");
		const c = new Item(STATE_SUSP, Dir.NONE, "L3", "R3");
		for (let i = 0; i < 4; i++) {
			a.markUnsatisfied();
			a.isHeldOrSusp(); b.isHeldOrSusp(); c.isHeldOrSusp();
			a.isSatisfied(); b.isSatisfied(); c.isSatisfied();
			a.select(); b.select();
		}

		// Non-writable property must not be overwritten by LeafThisPropSetConst.
		const ro = new Item(0, Dir.FWD, "x", "y");
		Object.defineProperty(ro, "satisfied", { value: true, writable: false });
		ro.markUnsatisfied();

		// NaN / non-number fallback.
		const nanItem = new Item(NaN, NaN, "n1", "n2");
		const resLeaf = [
			a.satisfied, ro.satisfied,
			a.isHeldOrSusp(), b.isHeldOrSusp(), c.isHeldOrSusp(), nanItem.isHeldOrSusp(),
			a.isSatisfied(), c.isSatisfied(), nanItem.isSatisfied(),
			a.select(), b.select(), nanItem.select(),
		].join(",");

		// Global mutation invalidation.
		Dir.FWD = 99;
		const afterMut = [a.select(), b.select()].join(",");

		// SimpleCtor fast paths (direct params, falsy defaults, OpNew->OpReturn, chained OpNew).
		function Pair(a, b) { this.a = a; this.b = b; }
		function Vec(x, y, z) {
			this.x = (x ? x : 0);
			this.y = (y ? y : 0);
			this.z = (z ? z : 0);
		}
		function makeVec(x, y, z) { return new Vec(x, y, z); }
		function makeTree(x) { return new Pair(new Pair(x, x + 1), new Pair(x + 2, x + 3)); }

		let v0, v1, v2, tr;
		for (let i = 0; i < 4; i++) {
			v0 = makeVec(0, NaN, "");
			v1 = makeVec(1.5, -2.5, 3.5);
			v2 = makeVec(true);
			tr = makeTree(i);
		}
		const resCtor = [
			v0.x, v0.y, v0.z,
			v1.x, v1.y, v1.z,
			v2.x, v2.y, v2.z,
			tr.a.a, tr.a.b, tr.b.a, tr.b.b,
		].join(",");

		[resLeaf, afterMut, resCtor].join(" | ");
	`)
	if err != nil {
		t.Fatal(err)
	}
	want := "false,true,false,true,true,false,true,false,true,L,R2,n2 | R,R2 | 0,0,0,1.5,-2.5,3.5,true,0,0,3,4,5,6"
	if got := cx.ToString(v); string(got) != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
