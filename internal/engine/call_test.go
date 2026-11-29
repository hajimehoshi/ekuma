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
