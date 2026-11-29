// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"runtime"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// TestArrayWithLengthFilledFromEnd tests that filling an array created with its length from the
// end keeps every element in the storage of the elements, which needs no key for an index.
func TestArrayWithLengthFilledFromEnd(t *testing.T) {
	cx := newTestContext(t)
	if _, err := runScript(cx, "warm", `Array`); err != nil {
		t.Fatalf("runScript: %v", err)
	}
	before := engine.InternedCount(cx)
	if _, err := runScript(cx, "fill", `o = new Array(500); for (i = 499; i >= 0; i--) o[i] = i;`); err != nil {
		t.Fatalf("runScript: %v", err)
	}
	if got := engine.InternedCount(cx); got != before {
		t.Errorf("got %d interned strings, want %d", got, before)
	}
}

func TestPushCapacityAfterLongRuns(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "build", `
		function build(n, a = []) {
			while (a.length < n) a.push(a.length);
			return a;
		}
		build(256);
		build(256);
		// Leave a 64-element shifted prefix in the old backing storage.
		const shifted = new Array(128).fill(0);
		for (let i = 0; i < 64; i++) shifted.shift();
		shifted.length = 0;
		build(8, shifted);
	`)
	if err != nil {
		t.Fatal(err)
	}
	// Filling the first grown buffer can reserve space based on past runs.
	if got := engine.ElementStorage(v); got <= 8 || got > 64 {
		t.Errorf("capacity after long runs: got %d, want more than 8 and at most 64", got)
	}
	v, err = runScript(cx, "short", "build(8)")
	if err != nil {
		t.Fatal(err)
	}
	if got := engine.ElementStorage(v); got > 8 {
		t.Errorf("capacity after a short run: got %d, want at most 8", got)
	}
}

// TestPushCapacityOfInPlacePushes tests that the pushes that the interpreter runs in place leave the
// hints for the capacity of later arrays that the generic calls leave.
func TestPushCapacityOfInPlacePushes(t *testing.T) {
	var capacities []int
	for _, push := range []string{"a.push(a.length)", "Reflect.apply(Array.prototype.push, a, [a.length])"} {
		cx := newTestContext(t)
		v, err := runScript(cx, "build", `
			function build(n) {
				var a = [];
				while (a.length < n) `+push+`;
				return a;
			}
			build(40);
			build(40);
			build(8);
		`)
		if err != nil {
			t.Fatal(err)
		}
		capacities = append(capacities, engine.ElementStorage(v))
	}
	if capacities[0] != capacities[1] {
		t.Errorf("capacity after the pushes in place: got %d, want %d after the generic calls", capacities[0], capacities[1])
	}
}

func TestIndexedAppendAfterPrototypeMutation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change string
	}{
		{
			name:   "define inherited setter",
			change: `Object.defineProperty(Array.prototype, 1, {set: record});`,
		},
		{
			name: "insert proxy in prototype chain",
			change: `
				Object.setPrototypeOf(Array.prototype, new Proxy(Object.prototype, {
					set(target, key, value, receiver) {
						if (key !== "1") return Reflect.set(target, key, value, receiver);
						record.call(receiver, value);
						return true;
					}
				}));
			`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			v, err := runScript(cx, "append", `
				function literal(a, value) { a[1] = value; }
				function indexed(a, i, value) { a[i] = value; }
				function push(a, value) { return a.push(value); }
				function one() { const a = []; a.push(0); return a; }
				literal(one(), 9);
				indexed(one(), 1, 9);
				push(one(), 9);
				const a = one(), b = one(), c = one();
				let seen = 0;
				function record(value) {
					if (this === a || this === b || this === c) seen = 10 * seen + value;
				}
				`+tc.change+`
				literal(a, 2);
				indexed(b, 1, 3);
				seen === 23 && push(c, 4) === 2 && seen === 234 && c.length === 2 &&
					!Object.hasOwn(a, 1) && !Object.hasOwn(b, 1) && !Object.hasOwn(c, 1);
			`)
			if err != nil {
				t.Fatal(err)
			}
			if v.O != storage.TrueObject {
				t.Errorf("indexed appends returned %v, want true", v)
			}
		})
	}
}

func TestIndexedPrototypePromotion(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "boxed",
			src:  `({0: "boxed"});`,
		},
		{
			name: "packed",
			src:  `const a = []; for (let i = 0; i < 24; i++) a.push(i); a;`,
		},
		{
			name: "sparse",
			src:  `Object.defineProperty({}, 500, {value: 1});`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			v, err := runScript(cx, "prototype", tc.src)
			if err != nil {
				t.Fatal(err)
			}
			o := v.Object()
			if tc.name == "packed" && o.Raw().NumCount() == 0 {
				t.Fatal("prototype fixture has no packed elements")
			}
			space := o.Shape().Space
			if space.ProtoElemsDirty {
				t.Fatal("indexed object dirtied the prototype summary before promotion")
			}
			cx.NewObject(o)
			if !space.ProtoElemsDirty {
				t.Error("promoting an indexed object left the prototype summary clear")
			}
		})
	}
}

func TestNumericArrayOperationsKeepPackedStorage(t *testing.T) {
	const setup = `
		function numbers() {
			const a = [];
			for (let i = 0; i < 41; i++) a[i] = i;
			return a;
		}
	`
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{
			name: "spread after a numeric prefix",
			src:  `[-1, ...numbers(), ...[41, 42]]`,
			want: `a.length === 44 && a[0] === -1 && a[41] === 40 && a[43] === 42`,
		},
		{
			name: "spread into call arguments",
			src: `(() => {
				const a = numbers();
				function f(x) { a[0] = 100; return x + arguments[40]; }
				if (f(...a) !== 40) throw Error();
				return a;
			})()`,
			want: `a.length === 41 && a[0] === 100`,
		},
		{
			name: "multiple arguments to push across growth",
			src: `(() => {
				const a = [];
				for (let i = 0; i < 40; i += 2) a.push(i, i + 1);
				return a;
			})()`,
			want: `a.length === 40 && a[15] === 15 && a[16] === 16 && a[39] === 39`,
		},
		{
			name: "splice moves elements in both directions",
			src: `(() => {
				const a = numbers();
				const removed = a.splice(38, 1, -1, -2);
				if (removed.length !== 1 || removed[0] !== 38 || a.pop() !== 40) throw Error();
				removed[0] = 0;
				a.splice(38, 2);
				return a;
			})()`,
			want: `a.length === 39 && a[37] === 37 && a[38] === 39`,
		},
		{
			name: "splice returns a packed copy after a mixed insertion",
			src: `(() => {
				const a = numbers();
				const removed = a.splice(1, 2, "mixed");
				if (a.length !== 40 || a[1] !== "mixed" || a[2] !== 3) throw Error();
				return removed;
			})()`,
			want: `a.length === 2 && a[0] === 1 && a[1] === 2`,
		},
		{
			name: "destructuring rest copies a packed suffix",
			src: `(() => {
				const a = numbers();
				const [, ...rest] = a;
				rest[0] = -1;
				a[2] = -2;
				if (a[1] !== 1 || rest[1] !== 2) throw Error();
				return rest;
			})()`,
			want: `a.length === 40 && a[0] === -1 && a[39] === 40`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			v, err := runScript(cx, tc.name, setup+`var a = `+tc.src+`; if (!(`+tc.want+`)) throw Error(); a;`)
			if err != nil {
				t.Fatal(err)
			}
			if n := v.O.Raw().NumCount(); n != storage.ElementCount(v) || n == 0 {
				t.Errorf("got %d packed numbers in an array of %d elements", n, storage.ElementCount(v))
			}
		})
	}
}

// TestUnpackedSliceReleasesNumbers tests that a slice of a packed array keeps its old numbers
// unreachable once a store of another value boxes its elements.
func TestUnpackedSliceReleasesNumbers(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "slice", `
		var a = [];
		for (var i = 0; i < 100; i++) a.push(i);
		var b = a.slice();
		b;
	`)
	if err != nil {
		t.Fatal(err)
	}
	if v.O.Raw().NumCount() == 0 {
		t.Fatal("the slice of a packed array is not packed")
	}
	w := weak.Make(&v.O.Raw().Nums()[0])
	if _, err := runScript(cx, "unpack", `b[0] = "x";`); err != nil {
		t.Fatal(err)
	}
	if v.O.Raw().NumCount() != 0 {
		t.Fatal("the slice is still packed after a store of a string")
	}
	runtime.GC()
	if w.Value() != nil {
		t.Error("the unpacked slice keeps its old numbers reachable")
	}
	runtime.KeepAlive(v)
}

func TestSharedTailConstantArrayMutations(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "shared-tail", `
		function makeLit() {
			return [10, 20, 30];
		}
		const wm = new WeakMap();
		function checkFresh(label) {
			const fresh = makeLit();
			if (fresh.length !== 3 || fresh[0] !== 10 || fresh[1] !== 20 || fresh[2] !== 30 || "extra" in fresh || wm.has(fresh)) {
				throw new Error("template corrupted after " + label);
			}
		}

		// Populate template on first call, then mutate separate instances in every way.
		checkFresh("init");

		{ const a = makeLit(); a[0] = 99; if (a[0] !== 99) throw Error("index"); checkFresh("index"); }
		{ const a = makeLit(); a.push(40); if (a.length !== 4 || a[3] !== 40) throw Error("push"); checkFresh("push"); }
		{ const a = makeLit(); if (a.pop() !== 30 || a.length !== 2) throw Error("pop"); checkFresh("pop"); }
		{ const a = makeLit(); if (a.shift() !== 10 || a.length !== 2 || a[0] !== 20) throw Error("shift"); checkFresh("shift"); }
		{ const a = makeLit(); a.unshift(5); if (a.length !== 4 || a[0] !== 5 || a[1] !== 10) throw Error("unshift"); checkFresh("unshift"); }
		{ const a = makeLit(); a.unshift(); if (a.length !== 3 || a[0] !== 10) throw Error("unshift0"); checkFresh("unshift0"); }
		{ const a = makeLit(); a.splice(1, 1, 21, 22); if (a.join(",") !== "10,21,22,30") throw Error("splice"); checkFresh("splice"); }
		{ const a = makeLit(); a.length = 1; if (a.length !== 1 || a[1] !== undefined) throw Error("trunc"); checkFresh("trunc"); }
		{ const a = makeLit(); a.length = 5; if (a.length !== 5 || (3 in a)) throw Error("grow"); checkFresh("grow"); }
		{ const a = makeLit(); delete a[1]; if ((1 in a) || a[0] !== 10 || a[2] !== 30) throw Error("delete"); checkFresh("delete"); }
		{ const a = makeLit(); a.extra = 7; if (a.extra !== 7 || a[0] !== 10) throw Error("named"); checkFresh("named"); }
		{ const a = makeLit(); wm.set(a, 123); if (wm.get(a) !== 123) throw Error("weakmap"); checkFresh("weakmap"); }
		{ const a = makeLit(); Object.freeze(a); if (!Object.isFrozen(a) || a[2] !== 30) throw Error("freeze"); checkFresh("freeze"); }
		{ const a = makeLit(); a.push(...[40, 50]); if (a.join(",") !== "10,20,30,40,50") throw Error("append"); checkFresh("append"); }
		"ok";
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got := cx.ToString(v); got != "ok" {
		t.Errorf("got %q, want ok", got)
	}
}

func TestArrayAndArithmeticFusions(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "fusions", `
		// Left-nested addition chains with side effects, strings, and aliasing.
		function addChainSideEffect() {
			let x = 1;
			const r1 = x + (x = 10, 2) + 3 + x; // 1 + 2 + 3 + 10 = 16
			let a = 2;
			a = a + 3 + 4 + 5; // 14
			const s = 1 + 2 + "x" + 4 + 5; // "3x45"
			let order = "";
			const mk = (tag, v) => ({ valueOf() { order += tag; return v; } });
			const r2 = mk("a", 1) + mk("b", 2) + mk("c", 3) + mk("d", 4);
			return [r1, a, s, r2, order].join("|");
		}

		// Post-increment masked store: w[j++] = x & mask.
		function maskedStore(w, j, x) {
			"use strict";
			w[j++] = x & 0xff;
			return j;
		}
		function testMaskedStore() {
			const packedF = [0.5, 1.5, 2.5];
			const packedI = new Array(200).fill(0);
			const boxed = [{}, "a", true];
			const lit = () => [1, 2, 3];
			const j1 = maskedStore(packedF, 1, 0x123);
			const j2 = maskedStore(packedI, 10, 0x2ab);
			const j3 = maskedStore(boxed, 1, 0x3cd);
			const l = lit();
			const j4 = maskedStore(l, 0, 0x4ef);
			const fresh = lit();
			const frozen = Object.freeze([1, 2, 3]);
			let threw = false;
			try { maskedStore(frozen, 0, 5); } catch (e) { threw = e instanceof TypeError; }
			return [j1, packedF[1], j2, packedI[10], j3, boxed[1], j4, l[0], fresh[0], threw].join(",");
		}

		// 3-term stencil fusion: last + x[++i] + x[++j] + x[++k].
		function stencil(x, i, j, k, last) {
			let sum = last + x[++i] + x[++j] + x[++k];
			return [sum, i, j, k].join(":");
		}
		function testStencil() {
			const f = [1.5, 2.5, 3.5, 4.5, 5.5, 6.5];
			const r1 = stencil(f, 0, 1, 2, 10); // 10 + 2.5 + 3.5 + 4.5 = 20.5
			const r2 = stencil(f, 0, 1, 5, 10); // out of bounds on k=6 -> NaN
			const r3 = stencil(f, 0, 1, 2, "s"); // string concat: "s2.53.54.5"
			// Same index variable reused must not mis-fuse.
			let idx = 0;
			const same = 10 + f[++idx] + f[++idx] + f[++idx]; // 10 + 2.5 + 3.5 + 4.5 = 20.5, idx=3
			return [r1, r2, r3, same, idx].join("|");
		}

		// OpMul / OpMulAdd + OpSetIndex fusion.
		function mulStore(a, i, x, y, z) {
			"use strict";
			a[i] = x * y;
			a[i + 1] = x * y + z;
		}
		function testMulStore() {
			const f = [0.5, 0.5, 0.5];
			mulStore(f, 0, 2.5, 4, 1.25);
			const frozen = Object.freeze([0.5, 0.5]);
			let threw = false;
			try { mulStore(frozen, 0, 2, 3, 4); } catch (e) { threw = e instanceof TypeError; }
			return [f[0], f[1], threw].join(",");
		}

		[addChainSideEffect(), testMaskedStore(), testStencil(), testMulStore()].join(" || ");
	`)
	if err != nil {
		t.Fatal(err)
	}
	want := "16|14|3x45|10|abcd || 2,35,11,171,2,205,1,239,1,true || 20.5:1:2:3|NaN:1:2:6|s2.53.54.5:1:2:3|20.5|3 || 10,11.25,true"
	if got := cx.ToString(v); string(got) != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
