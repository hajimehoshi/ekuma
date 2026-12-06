// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestArrayLiteralSpreadDenseAndEdgeCases(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	v := evalBuiltinScript(t, cx, "spread.js", `
		// Dense boxed string array.
		const strs = ["alpha", "beta", "gamma", "delta"];
		const copyStrs = [...strs];
		if (copyStrs.length !== 4 || copyStrs.join(",") !== "alpha,beta,gamma,delta") {
			throw new Error("dense string spread failed: " + copyStrs.join(","));
		}
		const wrappedStrs = ["head", ...strs, "tail"];
		if (wrappedStrs.length !== 6 || wrappedStrs.join(",") !== "head,alpha,beta,gamma,delta,tail") {
			throw new Error("wrapped string spread failed: " + wrappedStrs.join(","));
		}

		// Dense boxed object array.
		const o1 = { id: 1 }, o2 = { id: 2 }, o3 = { id: 3 };
		const objs = [o1, o2, o3];
		const copyObjs = [...objs];
		if (copyObjs.length !== 3 || copyObjs[0] !== o1 || copyObjs[1] !== o2 || copyObjs[2] !== o3) {
			throw new Error("dense object spread failed");
		}
		const wrappedObjs = ["first", ...objs, "last"];
		if (wrappedObjs.length !== 5 || wrappedObjs[0] !== "first" || wrappedObjs[2] !== o2 || wrappedObjs[4] !== "last") {
			throw new Error("wrapped object spread failed");
		}

		// Dense mixed array.
		const mixed = [1, "two", null, undefined, true, o1, 3.5];
		const copyMixed = [...mixed];
		if (copyMixed.length !== 7 || copyMixed[0] !== 1 || copyMixed[1] !== "two" ||
			copyMixed[2] !== null || copyMixed[3] !== undefined || copyMixed[4] !== true ||
			copyMixed[5] !== o1 || copyMixed[6] !== 3.5) {
			throw new Error("dense mixed spread failed");
		}

		// PackedInts and PackedNums spread into boxed prefix/suffix.
		const packedInts = [];
		for (let i = 0; i < 200; i++) packedInts.push(i);
		const packedNums = [];
		for (let i = 0; i < 200; i++) packedNums.push(i + 0.5);
		const boxedWithInts = ["head", ...packedInts, "tail"];
		if (boxedWithInts.length !== 202 || boxedWithInts[0] !== "head" || boxedWithInts[1] !== 0 || boxedWithInts[200] !== 199 || boxedWithInts[201] !== "tail") {
			throw new Error("boxed+packedInts spread failed");
		}
		const boxedWithNums = ["head", ...packedNums, "tail"];
		if (boxedWithNums.length !== 202 || boxedWithNums[0] !== "head" || boxedWithNums[1] !== 0.5 || boxedWithNums[200] !== 199.5 || boxedWithNums[201] !== "tail") {
			throw new Error("boxed+packedNums spread failed");
		}

		// Array literal with leading hole before spread.
		const leadingHole = [1, , ...strs];
		if (leadingHole.length !== 6 || (1 in leadingHole) || leadingHole[2] !== "alpha" || leadingHole[5] !== "delta") {
			throw new Error("leading hole spread failed");
		}

		// Holey source array (must observe undefined or inherited prototype element).
		const holey = [10, , 30];
		const spreadHoley = [...holey];
		if (spreadHoley.length !== 3 || !(1 in spreadHoley) || spreadHoley[1] !== undefined) {
			throw new Error("holey spread failed");
		}
		Array.prototype[1] = "inherited";
		try {
			const spreadInherited = ["a", ...holey, "b"];
			if (spreadInherited.length !== 5 || spreadInherited[2] !== "inherited") {
				throw new Error("holey inherited spread failed: " + spreadInherited.join(","));
			}
		} finally {
			delete Array.prototype[1];
		}

		// Own [Symbol.iterator] override on source array.
		const customOwn = ["x", "y"];
		customOwn[Symbol.iterator] = function* () { yield "custom1"; yield "custom2"; };
		const fromCustomOwn = [...customOwn];
		if (fromCustomOwn.join(",") !== "custom1,custom2") {
			throw new Error("own Symbol.iterator override failed: " + fromCustomOwn.join(","));
		}

		// Modified Array.prototype[Symbol.iterator].
		const origIter = Array.prototype[Symbol.iterator];
		Array.prototype[Symbol.iterator] = function* () {
			for (let i = this.length - 1; i >= 0; i--) yield this[i];
		};
		try {
			const rev = [...strs];
			if (rev.join(",") !== "delta,gamma,beta,alpha") {
				throw new Error("modified Array.prototype[Symbol.iterator] failed: " + rev.join(","));
			}
		} finally {
			Array.prototype[Symbol.iterator] = origIter;
		}

		"ok";
	`)
	if !v.IsString() || v.Str() != "ok" {
		t.Errorf("got %v, want ok", v)
	}
}

func TestTypedArrayPackedAndFromOptimizations(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	fixtures := evalBuiltinScript(t, cx, "ta_fixtures.js", `
		const packedInts = [];
		for (let i = 0; i < 200; i++) packedInts.push(i - 50);
		packedInts.push(-2147483648, 2147483647, 255, 256, -1, 0, 127, 128, -128, -129, 32767, -32768, 65535, 65536);

		const packedNums = [];
		for (let i = 0; i < 140; i++) packedNums.push(i + 0.5);
		packedNums.push(
			NaN, Infinity, -Infinity, -0, +0,
			-0.5, 0.5, 1.5, 2.5, 254.5, 255.5, 256.5, -1.5,
			1e20, -1e20, 4294967296 + 5, -4294967296 - 5,
			2147483647.9, -2147483648.9, 65504, 65520
		);
		({ packedInts, packedNums });
	`).Object()

	getFixture := func(name string) *storage.Object {
		t.Helper()
		var o *storage.Object
		cx.Run(func() {
			o = cx.Get(fixtures, storage.NamedKey(cx.Intern(wtf8.String(name)))).Object()
		})
		return o
	}
	if !getFixture("packedInts").Raw().IsPackedInts() {
		t.Fatal("packedInts fixture is not PackedInts")
	}
	if !getFixture("packedNums").Raw().IsPackedNums() {
		t.Fatal("packedNums fixture is not PackedNums")
	}

	v := evalBuiltinScript(t, cx, "ta_opt.js", `
		const ctors = [
			Int8Array, Uint8Array, Uint8ClampedArray,
			Int16Array, Uint16Array,
			Int32Array, Uint32Array,
			Float16Array, Float32Array, Float64Array,
		];

		function assertSameElements(a, b, label) {
			if (a.length !== b.length) {
				throw new Error(label + ": length " + a.length + " !== " + b.length);
			}
			for (let i = 0; i < a.length; i++) {
				if (!Object.is(a[i], b[i])) {
					throw new Error(label + " at " + i + ": " + a[i] + " !== " + b[i]);
				}
			}
		}

		// Compare fast paths (new Ctor(arr), Ctor.from(arr), ta.set(arr), ta.set(arr, offset))
		// against per-element assignment reference for both PackedInts and PackedNums.
		for (const Ctor of ctors) {
			for (const [label, src] of [["packedInts", packedInts], ["packedNums", packedNums]]) {
				const ref = new Ctor(src.length);
				for (let i = 0; i < src.length; i++) ref[i] = src[i];

				const fromCtor = new Ctor(src);
				assertSameElements(fromCtor, ref, Ctor.name + " ctor " + label);

				const fromStatic = Ctor.from(src);
				assertSameElements(fromStatic, ref, Ctor.name + ".from " + label);

				const fromSet = new Ctor(src.length);
				fromSet.set(src);
				assertSameElements(fromSet, ref, Ctor.name + ".set " + label);

				const fromSetOffset = new Ctor(src.length + 5);
				fromSetOffset.set(src, 3);
				assertSameElements(fromSetOffset.subarray(3, 3 + src.length), ref, Ctor.name + ".set offset " + label);
			}
		}

		// Boxed mixed arrays, including valueOf mutating the source array.
		{
			const arr = [10, 20, { valueOf() { arr[3] = 999; arr.length = 0; return 30; } }, 40];
			const ta = new Int32Array(arr);
			// Per ECMAScript InitializeTypedArrayFromList, IteratorToList collects all elements before ToNumber runs.
			if (ta.length !== 4 || ta[0] !== 10 || ta[1] !== 20 || ta[2] !== 30 || ta[3] !== 40) {
				throw new Error("new Int32Array(mutatingMixed) failed: " + Array.from(ta));
			}
		}
		{
			const arr = [10, 20, { valueOf() { arr[3] = 999; arr.length = 0; return 30; } }, 40];
			const ta = Int32Array.from(arr);
			if (ta.length !== 4 || ta[0] !== 10 || ta[1] !== 20 || ta[2] !== 30 || ta[3] !== 40) {
				throw new Error("Int32Array.from(mutatingMixed) failed: " + Array.from(ta));
			}
		}
		{
			const arr = [1, "2", true, null, undefined, "3.5"];
			const ta = new Float64Array(arr);
			if (ta.length !== 6 || ta[0] !== 1 || ta[1] !== 2 || ta[2] !== 1 || ta[3] !== 0 || !Number.isNaN(ta[4]) || ta[5] !== 3.5) {
				throw new Error("boxed mixed Float64Array failed: " + Array.from(ta));
			}
			const taSet = new Float64Array(arr.length);
			taSet.set(arr);
			assertSameElements(taSet, ta, "boxed mixed set");
		}

		// BigInt TypedArrays must not take the number fast path.
		{
			const bi = new BigInt64Array([1n, -2n, 3n]);
			if (bi.length !== 3 || bi[0] !== 1n || bi[1] !== -2n || bi[2] !== 3n) {
				throw new Error("BigInt64Array ctor failed");
			}
			const bu = BigUint64Array.from([1n, 2n, 3n]);
			if (bu.length !== 3 || bu[0] !== 1n || bu[2] !== 3n) {
				throw new Error("BigUint64Array.from failed");
			}
			let threw = false;
			try { new BigInt64Array([1, 2, 3]); } catch (e) { threw = e instanceof TypeError; }
			if (!threw) throw new Error("BigInt64Array([1,2,3]) should throw TypeError");
			threw = false;
			try { BigInt64Array.from([1, 2, 3]); } catch (e) { threw = e instanceof TypeError; }
			if (!threw) throw new Error("BigInt64Array.from([1,2,3]) should throw TypeError");
		}

		// TypedArray subclass: constructor can mutate source before copying.
		{
			let src = [1, 2, 3, 4];
			class SubInt32 extends Int32Array {
				constructor(len) {
					super(len);
					src[0] = 999;
				}
			}
			const sub = SubInt32.from(src);
			if (!(sub instanceof SubInt32) || sub[0] !== 1 || sub[3] !== 4) {
				throw new Error("SubInt32.from failed: " + Array.from(sub));
			}
			const subCtor = new SubInt32([5, 6, 7]);
			if (!(subCtor instanceof SubInt32) || subCtor.length !== 3 || subCtor[0] !== 5 || subCtor[2] !== 7) {
				throw new Error("new SubInt32 failed");
			}
		}

		// TypedArray.from with mapFn must still invoke mapFn.
		{
			const mapped = Int32Array.from([1, 2, 3], (x, i) => x * 10 + i);
			if (mapped[0] !== 10 || mapped[1] !== 21 || mapped[2] !== 32) {
				throw new Error("Int32Array.from with mapFn failed");
			}
		}

		// Holey array with inherited prototype value.
		{
			const holey = [1, , 3];
			Array.prototype[1] = 42;
			try {
				const a = new Int32Array(holey);
				const b = Int32Array.from(holey);
				if (a[1] !== 42 || b[1] !== 42) {
					throw new Error("holey TypedArray failed: " + a[1] + "," + b[1]);
				}
			} finally {
				delete Array.prototype[1];
			}
		}

		// Modified Array.prototype[Symbol.iterator].
		{
			const origIter = Array.prototype[Symbol.iterator];
			Array.prototype[Symbol.iterator] = function* () { yield 7; yield 8; };
			try {
				const a = new Int32Array([1, 2, 3]);
				const b = Int32Array.from([1, 2, 3]);
				if (a.length !== 2 || a[0] !== 7 || a[1] !== 8 || b.length !== 2 || b[0] !== 7 || b[1] !== 8) {
					throw new Error("modified Symbol.iterator TypedArray failed");
				}
			} finally {
				Array.prototype[Symbol.iterator] = origIter;
			}
		}

		"ok";
	`)
	if !v.IsString() || v.Str() != "ok" {
		t.Errorf("got %v, want ok", v)
	}
}

func TestMapAndObjectFromEntriesFastReads(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	v := evalBuiltinScript(t, cx, "entries.js", `
		// Plain [k, v] arrays (boxed and packed).
		{
			const pairs = [["a", 1], ["b", 2], [3, 4], [5, "five"]];
			const m = new Map(pairs);
			if (m.size !== 4 || m.get("a") !== 1 || m.get("b") !== 2 || m.get(3) !== 4 || m.get(5) !== "five") {
				throw new Error("new Map(pairs) failed");
			}
			const obj = Object.fromEntries(pairs);
			if (obj.a !== 1 || obj.b !== 2 || obj[3] !== 4 || obj[5] !== "five") {
				throw new Error("Object.fromEntries(pairs) failed");
			}
		}

		// Holey entries (and inherited prototype elements).
		{
			const holeyEntries = [[, "v0"], ["k1", ], [, ]];
			const m = new Map(holeyEntries);
			if (m.get(undefined) !== undefined || m.get("k1") !== undefined || m.size !== 2) {
				throw new Error("new Map(holeyEntries) failed");
			}
			Array.prototype[0] = "protoKey";
			Array.prototype[1] = "protoVal";
			try {
				const m2 = new Map([[, "v0"], ["k1", ]]);
				if (m2.get("protoKey") !== "v0" || m2.get("k1") !== "protoVal") {
					throw new Error("new Map(holey inherited) failed");
				}
				const o2 = Object.fromEntries([[, "v0"], ["k1", ]]);
				if (o2.protoKey !== "v0" || o2.k1 !== "protoVal") {
					throw new Error("Object.fromEntries(holey inherited) failed");
				}
			} finally {
				delete Array.prototype[0];
				delete Array.prototype[1];
			}
		}

		// Getter entries: index 0 getter mutating index 1 must be observed in order.
		{
			const log = [];
			const makeGetterEntry = (tag) => {
				const e = {};
				Object.defineProperty(e, "0", {
					get() {
						log.push(tag + ":0");
						e[1] = tag + ":mutated";
						return tag + ":key";
					}
				});
				e[1] = "initial";
				return e;
			};
			const m = new Map([makeGetterEntry("m")]);
			if (m.get("m:key") !== "m:mutated") {
				throw new Error("Map getter mutation failed: " + m.get("m:key"));
			}
			const o = Object.fromEntries([makeGetterEntry("o")]);
			if (o["o:key"] !== "o:mutated") {
				throw new Error("Object.fromEntries getter mutation failed: " + o["o:key"]);
			}
			if (log.join(",") !== "m:0,o:0") {
				throw new Error("getter order log mismatch: " + log.join(","));
			}
		}

		// Proxy entries: verify get traps fire for "0" then "1".
		{
			const traps = [];
			const makeProxy = (k, v) => new Proxy([k, v], {
				get(target, prop, receiver) {
					traps.push(String(prop));
					return Reflect.get(target, prop, receiver);
				}
			});
			const m = new Map([makeProxy("pk", "pv")]);
			const o = Object.fromEntries([makeProxy("ok", "ov")]);
			if (m.get("pk") !== "pv" || o.ok !== "ov" || traps.join(",") !== "0,1,0,1") {
				throw new Error("Proxy entry test failed: traps=" + traps.join(","));
			}
		}

		// Non-object entry throws TypeError.
		{
			let threwMap = false;
			try { new Map([42]); } catch (e) { threwMap = e instanceof TypeError; }
			let threwObj = false;
			try { Object.fromEntries(["not-an-object"]); } catch (e) { threwObj = e instanceof TypeError; }
			if (!threwMap || !threwObj) {
				throw new Error("non-object entry should throw TypeError");
			}
		}

		"ok";
	`)
	if !v.IsString() || v.Str() != "ok" {
		t.Errorf("got %v, want ok", v)
	}
}
