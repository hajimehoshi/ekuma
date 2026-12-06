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

func evalBuiltinScript(t *testing.T, cx *engine.ExecutionContext, name, src string) storage.Value {
	t.Helper()
	s, err := cx.ParseScript(name, wtf8.String(src), nil)
	if err != nil {
		t.Fatalf("ParseScript(%s): %v", name, err)
	}
	v, _, err := s.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation(%s): %v", name, err)
	}
	return v
}

func TestArrayIterationRepresentations(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	fixtures := evalBuiltinScript(t, cx, "fixtures.js", `
		const packedInts = [];
		for (let i = 0; i < 200; i++) packedInts.push(i);
		const packedNums = [];
		for (let i = 0; i < 200; i++) packedNums.push(i + 0.5);
		const boxed = [];
		for (let i = 0; i < 20; i++) boxed.push(i % 2 === 0 ? "v" + i : i);
		const sparse = new Array(6);
		sparse[1] = 10;
		sparse[4] = 40;
		({ packedInts, packedNums, boxed, sparse });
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
	if getFixture("boxed").Raw().IsPacked() {
		t.Fatal("boxed fixture is unexpectedly packed")
	}
	if getFixture("sparse").Raw().IsPacked() {
		t.Fatal("sparse fixture is unexpectedly packed")
	}

	got := evalBuiltinScript(t, cx, "iter.js", `
		function checkDense(arr, expectSum, matchPred, matchCount, someTarget, everyFailAt) {
			const ctx = { mul: 1 };
			let forEachSum = 0;
			let forEachCount = 0;
			arr.forEach(function (v, i, self) {
				if (self !== arr || this !== ctx) throw new Error("bad receiver/thisArg in forEach");
				if (arr[i] !== v) throw new Error("index mismatch in forEach at " + i);
				forEachSum += v * this.mul;
				forEachCount++;
			}, ctx);
			if (forEachCount !== arr.length || forEachSum !== expectSum) {
				throw new Error("forEach mismatch: count=" + forEachCount + " sum=" + forEachSum);
			}

			const mapped = arr.map(function (v, i, self) {
				if (self !== arr || this !== ctx) throw new Error("bad receiver/thisArg in map");
				return v + i;
			}, ctx);
			if (mapped.length !== arr.length || mapped[0] !== arr[0] || mapped[arr.length - 1] !== arr[arr.length - 1] + (arr.length - 1)) {
				throw new Error("map mismatch");
			}

			const filtered = arr.filter(function (v, i, self) {
				if (self !== arr || this !== ctx) throw new Error("bad receiver/thisArg in filter");
				return matchPred(v, i);
			}, ctx);
			if (filtered.length !== matchCount) {
				throw new Error("filter count mismatch: got " + filtered.length + " want " + matchCount);
			}

			let someCalls = 0;
			const found = arr.some(function (v, i, self) {
				if (self !== arr || this !== ctx) throw new Error("bad receiver/thisArg in some");
				someCalls++;
				return v === someTarget;
			}, ctx);
			if (!found || someCalls !== arr.indexOf(someTarget) + 1) {
				throw new Error("some mismatch: found=" + found + " calls=" + someCalls);
			}
			if (arr.some(() => false)) {
				throw new Error("some false mismatch");
			}

			let everyCalls = 0;
			const allMatch = arr.every(function (v, i, self) {
				if (self !== arr || this !== ctx) throw new Error("bad receiver/thisArg in every");
				everyCalls++;
				return i < everyFailAt;
			}, ctx);
			if (allMatch || everyCalls !== everyFailAt + 1) {
				throw new Error("every mismatch: allMatch=" + allMatch + " calls=" + everyCalls);
			}
			if (!arr.every(() => true)) {
				throw new Error("every true mismatch");
			}
		}

		// PackedInts: 0..199, sum = 19900
		checkDense(packedInts, 19900, (v) => v % 2 === 0, 100, 137, 50);

		// PackedNums: 0.5..199.5, sum = 20000
		checkDense(packedNums, 20000, (v) => v >= 100, 100, 137.5, 40);

		// Boxed: mixed strings and numbers
		{
			const seen = [];
			boxed.forEach((v, i) => seen.push(i + ":" + v));
			if (seen.length !== 20 || seen[0] !== "0:v0" || seen[1] !== "1:1" || seen[19] !== "19:19") {
				throw new Error("boxed forEach mismatch");
			}
			const mapped = boxed.map((v, i) => typeof v === "string" ? v.toUpperCase() : v * 2);
			if (mapped[0] !== "V0" || mapped[1] !== 2 || mapped[18] !== "V18" || mapped[19] !== 38) {
				throw new Error("boxed map mismatch");
			}
			const numsOnly = boxed.filter((v) => typeof v === "number");
			if (numsOnly.length !== 10 || numsOnly[0] !== 1 || numsOnly[9] !== 19) {
				throw new Error("boxed filter mismatch");
			}
			if (!boxed.some((v) => v === "v14") || boxed.some((v) => v === "missing")) {
				throw new Error("boxed some mismatch");
			}
			if (!boxed.every((v) => v !== null) || boxed.every((v) => typeof v === "string")) {
				throw new Error("boxed every mismatch");
			}
		}

		// Sparse without inherited holes: only indices 1 and 4 are visited.
		{
			const visited = [];
			sparse.forEach((v, i) => visited.push(i + "=" + v));
			if (visited.join(",") !== "1=10,4=40") {
				throw new Error("sparse forEach: " + visited.join(","));
			}
			const mapped = sparse.map((v) => v + 1);
			if (mapped.length !== 6 || (0 in mapped) || mapped[1] !== 11 || (2 in mapped) || mapped[4] !== 41 || (5 in mapped)) {
				throw new Error("sparse map holes not preserved");
			}
			const filtered = sparse.filter((v) => v > 0);
			if (filtered.length !== 2 || filtered[0] !== 10 || filtered[1] !== 40) {
				throw new Error("sparse filter mismatch");
			}
			if (!sparse.some((v, i) => i === 4 && v === 40) || sparse.some((v) => v === undefined)) {
				throw new Error("sparse some mismatch");
			}
			if (!sparse.every((v) => typeof v === "number")) {
				throw new Error("sparse every mismatch");
			}
		}

		// Sparse with holes inheriting from Array.prototype.
		Array.prototype[2] = 200;
		Object.defineProperty(Array.prototype, 5, {
			configurable: true,
			get() { return 500; },
		});
		try {
			const visited = [];
			sparse.forEach((v, i) => visited.push(i + "=" + v));
			if (visited.join(",") !== "1=10,2=200,4=40,5=500") {
				throw new Error("inherited sparse forEach: " + visited.join(","));
			}
			const mapped = sparse.map((v) => v * 2);
			if (mapped.length !== 6 || (0 in mapped) || mapped[1] !== 20 || mapped[2] !== 400 || (3 in mapped) || mapped[4] !== 80 || mapped[5] !== 1000) {
				throw new Error("inherited sparse map mismatch");
			}
			const filtered = sparse.filter((v) => v >= 100);
			if (filtered.length !== 2 || filtered[0] !== 200 || filtered[1] !== 500) {
				throw new Error("inherited sparse filter mismatch: " + filtered.join(","));
			}
			if (!sparse.some((v) => v === 200)) {
				throw new Error("inherited sparse some mismatch");
			}
			if (sparse.every((v) => v < 500)) {
				throw new Error("inherited sparse every mismatch");
			}
		} finally {
			delete Array.prototype[2];
			delete Array.prototype[5];
		}

		"ok";
	`)
	if got.Str() != "ok" {
		t.Fatalf("got %q, want ok", got.Str())
	}
}

func TestArrayFilterFastPathAndSpecies(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	res := evalBuiltinScript(t, cx, "filter.js", `
		// 1. Plain arrays: empty, packed int result, packed float result, boxed result.
		const srcInts = [];
		for (let i = 0; i < 300; i++) srcInts.push(i);
		const emptyRes = srcInts.filter(() => false);
		if (!Array.isArray(emptyRes) || emptyRes.length !== 0) {
			throw new Error("empty filter result");
		}
		const intRes = srcInts.filter((v) => v % 2 === 0);
		if (intRes.length !== 150 || intRes[0] !== 0 || intRes[149] !== 298) {
			throw new Error("int filter result mismatch");
		}
		const srcNums = [];
		for (let i = 0; i < 200; i++) srcNums.push(i + 0.25);
		const numRes = srcNums.filter((v) => v < 150);
		if (numRes.length !== 150 || numRes[0] !== 0.25 || numRes[149] !== 149.25) {
			throw new Error("num filter result mismatch");
		}
		const mixedRes = [1, "a", true, null, undefined, { x: 1 }].filter((_, i) => i % 2 === 1);
		if (mixedRes.length !== 3 || mixedRes[0] !== "a" || mixedRes[1] !== null || mixedRes[2].x !== 1) {
			throw new Error("mixed filter result mismatch");
		}

		// 2. Subclass of Array.
		class SubArray extends Array {}
		const sub = new SubArray(1, 2, 3, 4);
		const subRes = sub.filter((x) => x % 2 === 0);
		if (!(subRes instanceof SubArray) || subRes.length !== 2 || subRes[0] !== 2 || subRes[1] !== 4) {
			throw new Error("SubArray filter mismatch");
		}

		// 3. Custom Symbol.species.
		const speciesCalls = [];
		class SpeciesArray extends Array {
			static get [Symbol.species]() {
				return function CustomCtor(len) {
					speciesCalls.push(len);
					return { tag: "custom", initialLen: len };
				};
			}
		}
		const sp = new SpeciesArray(10, 20, 30);
		const spRes = sp.filter((x) => x >= 20);
		if (speciesCalls.join(",") !== "0" || spRes.tag !== "custom" || spRes[0] !== 20 || spRes[1] !== 30 || (2 in spRes)) {
			throw new Error("custom species filter mismatch");
		}

		// Symbol.species returning null falls back to plain Array.
		class NullSpeciesArray extends Array {
			static get [Symbol.species]() { return null; }
		}
		const nullSpRes = new NullSpeciesArray(1, 2, 3).filter((x) => x > 1);
		if (Object.getPrototypeOf(nullSpRes) !== Array.prototype || nullSpRes instanceof NullSpeciesArray || nullSpRes.join(",") !== "2,3") {
			throw new Error("null species filter mismatch");
		}

		// Non-constructor species throws TypeError.
		class BadSpeciesArray extends Array {
			static get [Symbol.species]() { return {}; }
		}
		let threwTypeError = false;
		try {
			new BadSpeciesArray(1).filter(() => true);
		} catch (e) {
			threwTypeError = e instanceof TypeError;
		}
		if (!threwTypeError) {
			throw new Error("expected TypeError for non-constructor species");
		}

		// Non-Array receiver uses ArraySpeciesCreate -> plain Array.
		const arrayLikeRes = Array.prototype.filter.call({ length: 4, 0: "a", 2: "c", 3: "d" }, (v) => v !== "c");
		if (!Array.isArray(arrayLikeRes) || arrayLikeRes.join(",") !== "a,d") {
			throw new Error("array-like filter mismatch");
		}

		// Receiver with own constructor property bypasses plain fast path.
		const ownCtorArr = [1, 2, 3];
		ownCtorArr.constructor = { [Symbol.species]: function () { return { ownCtor: true }; } };
		const ownCtorRes = ownCtorArr.filter((x) => x > 1);
		if (!ownCtorRes.ownCtor || ownCtorRes[0] !== 2 || ownCtorRes[1] !== 3) {
			throw new Error("own constructor filter mismatch");
		}

		// 4. Callbacks mutating the receiver during iteration.
		{
			// Push, overwrite upcoming element, delete upcoming element, shrink length.
			const a = [1, 2, 3, 4, 5, 6];
			const out = a.filter((v, i, arr) => {
				if (i === 0) {
					arr.push(999);        // past captured length, must not be visited
					arr[1] = 20;          // updated before visited
					delete arr[2];        // becomes hole, must be skipped
				}
				if (i === 3) {
					arr.length = 4;       // truncates indices 4 and 5
				}
				return true;
			});
			if (out.join(",") !== "1,20,4") {
				throw new Error("receiver mutation filter mismatch: " + out.join(","));
			}
		}
		{
			// Mutating PackedInts receiver into boxed and adding own constructor mid-iteration.
			const a = [];
			for (let i = 0; i < 160; i++) a.push(i);
			const out = a.filter((v, i, arr) => {
				if (i === 5) {
					arr[10] = "boxed";
					arr.constructor = {
						[Symbol.species]() { throw new Error("species must not be re-evaluated"); },
					};
				}
				return i === 5 || i === 10 || i === 159;
			});
			if (!Array.isArray(out) || out.length !== 3 || out[0] !== 5 || out[1] !== "boxed" || out[2] !== 159) {
				throw new Error("mid-iteration repr/ctor mutation mismatch: " + out.join(","));
			}
		}

		// 5. Callbacks mutating Array.prototype during iteration.
		{
			let protoSetterCalls = 0;
			const a = [10, , 30, 40]; // index 1 is a hole
			let out;
			try {
				out = a.filter((v, i) => {
					if (i === 0) {
						// Define a setter at index 0 on Array.prototype: CreateDataPropertyOrThrow
						// on the result array must NOT invoke it, and adding index 1 on Array.prototype
						// makes the hole at a[1] visible when iteration reaches index 1.
						Object.defineProperty(Array.prototype, 0, {
							configurable: true,
							set() { protoSetterCalls++; },
							get() { return -1; },
						});
						Array.prototype[1] = 20;
					}
					return true;
				});
			} finally {
				delete Array.prototype[0];
				delete Array.prototype[1];
			}
			if (protoSetterCalls !== 0) {
				throw new Error("Array.prototype setter was called " + protoSetterCalls + " times");
			}
			if (out.join(",") !== "10,20,30,40") {
				throw new Error("Array.prototype mutation filter mismatch: " + out.join(","));
			}
		}

		// Mutating Array.prototype.constructor and Array[Symbol.species] mid-iteration must not affect result.
		{
			const origCtor = Array.prototype.constructor;
			const origSpecies = Object.getOwnPropertyDescriptor(Array, Symbol.species);
			let out;
			try {
				out = [1, 2, 3].filter((v, i) => {
					if (i === 0) {
						Array.prototype.constructor = function () { throw new Error("should not call mutated ctor"); };
						Object.defineProperty(Array, Symbol.species, {
							configurable: true,
							get() { throw new Error("should not read mutated species"); },
						});
					}
					return v >= 2;
				});
			} finally {
				Array.prototype.constructor = origCtor;
				Object.defineProperty(Array, Symbol.species, origSpecies);
			}
			if (!Array.isArray(out) || out.join(",") !== "2,3") {
				throw new Error("mid-iteration Array.prototype.constructor mutation mismatch");
			}
		}

		({ intRes, numRes, mixedRes });
	`).Object()

	getRes := func(name string) *storage.Object {
		t.Helper()
		var o *storage.Object
		cx.Run(func() {
			o = cx.Get(res, storage.NamedKey(cx.Intern(wtf8.String(name)))).Object()
		})
		return o
	}
	if !getRes("intRes").Raw().IsPackedInts() {
		t.Errorf("intRes is not PackedInts (PackedNums=%t)", getRes("intRes").Raw().IsPackedNums())
	}
	if !getRes("numRes").Raw().IsPackedNums() {
		t.Errorf("numRes is not PackedNums (PackedInts=%t)", getRes("numRes").Raw().IsPackedInts())
	}
	if getRes("mixedRes").Raw().IsPacked() {
		t.Errorf("mixedRes is unexpectedly packed")
	}
}

func TestArrayPackedResults(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	res := evalBuiltinScript(t, cx, "packed.js", `
		const ints = [];
		for (let i = 0; i < 200; i++) ints[i] = i;
		const prefix = new Array(200);
		prefix[0] = 1;
		prefix[1] = 2;
		prefix[2] = 3;
		function byPush(n, d) {
			const a = [];
			for (let i = 0; i < n; i++) a.push(i + d);
			return a;
		}
		// Later calls reserve room from the lengths that these calls reach.
		byPush(200, 0);
		byPush(200, 0);
		function byPushThen(n, last) {
			const a = [];
			for (let i = 0; i < n - 1; i++) a.push(i);
			a.push(last);
			return a;
		}
		// These calls add a string to unboxed numbers.
		byPushThen(30, "s");
		byPushThen(30, "s");
		({
			pushAfterString: byPushThen(30, 29),
			fillInts: new Array(1000).fill(0),
			fillShort: new Array(100).fill(0),
			fillNums: new Array(1000).fill(0.5),
			fillPrefix: prefix.fill(4, 3),
			mapInts: ints.map((v) => v + 1),
			mapNums: ints.map((v) => v + 0.5),
			pushInts: byPush(200, 0),
			pushNums: byPush(200, 0.5),
		});
	`).Object()

	for _, tc := range []struct {
		name string
		ints bool
	}{
		{
			name: "fillInts",
			ints: true,
		},
		{
			name: "fillShort",
			ints: false,
		},
		{
			name: "fillNums",
			ints: false,
		},
		{
			name: "fillPrefix",
			ints: true,
		},
		{
			name: "mapInts",
			ints: true,
		},
		{
			name: "mapNums",
			ints: false,
		},
		{
			name: "pushInts",
			ints: true,
		},
		{
			name: "pushNums",
			ints: false,
		},
	} {
		var raw storage.Raw
		cx.Run(func() {
			raw = cx.Get(res, storage.NamedKey(cx.Intern(wtf8.String(tc.name)))).Object().Raw()
		})
		if got, want := raw.IsPackedInts(), tc.ints; got != want || !raw.IsPacked() {
			t.Errorf("%s: PackedInts %t, PackedNums %t, want PackedInts %t", tc.name, got, raw.IsPackedNums(), want)
		}
	}

	// Pushes in a closure that added a value other than a number to unboxed numbers reserve
	// boxed room.
	var raw storage.Raw
	cx.Run(func() {
		raw = cx.Get(res, storage.NamedKey(cx.Intern(wtf8.String("pushAfterString")))).Object().Raw()
	})
	if raw.IsPacked() {
		t.Errorf("pushAfterString: PackedInts %t, PackedNums %t, want boxed", raw.IsPackedInts(), raw.IsPackedNums())
	}
}

func TestArrayToSortedAndIteratorToArray(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	res := evalBuiltinScript(t, cx, "tosorted_iter.js", `
		const dense = [3, 1, 2];
		const sorted = dense.toSorted((a, b) => a - b);
		if (dense.join(",") !== "3,1,2" || sorted.join(",") !== "1,2,3") {
			throw new Error("dense toSorted failed");
		}

		const withUndef = [undefined, 3, undefined, 1, 2, undefined];
		const sortedUndef = withUndef.toSorted((a, b) => a - b);
		if (sortedUndef.length !== 6 || sortedUndef[0] !== 1 || sortedUndef[1] !== 2 || sortedUndef[2] !== 3 ||
			sortedUndef[3] !== undefined || sortedUndef[4] !== undefined || sortedUndef[5] !== undefined ||
			!(3 in sortedUndef) || !(5 in sortedUndef)) {
			throw new Error("withUndef toSorted failed");
		}

		const allUndef = [undefined, undefined];
		const sortedAllUndef = allUndef.toSorted();
		if (sortedAllUndef.length !== 2 || sortedAllUndef[0] !== undefined || sortedAllUndef[1] !== undefined) {
			throw new Error("allUndef toSorted failed");
		}

		if ([].toSorted().length !== 0) {
			throw new Error("empty toSorted failed");
		}

		const mutated = [3, 1, 2];
		const sortedMutated = mutated.toSorted((a, b) => {
			mutated[0] = 99;
			return a - b;
		});
		if (sortedMutated.join(",") !== "1,2,3" || mutated[0] !== 99) {
			throw new Error("mutated source toSorted failed");
		}

		const sparse = [3, , 1];
		const sortedSparse = sparse.toSorted((a, b) => a - b);
		if (sortedSparse.length !== 3 || sortedSparse[0] !== 1 || sortedSparse[1] !== 3 ||
			sortedSparse[2] !== undefined || !(2 in sortedSparse)) {
			throw new Error("sparse toSorted failed");
		}

		const arrayLike = { length: 3, 0: 3, 1: undefined, 2: 1 };
		const sortedLike = Array.prototype.toSorted.call(arrayLike, (a, b) => a - b);
		if (sortedLike.length !== 3 || sortedLike[0] !== 1 || sortedLike[1] !== 3 || sortedLike[2] !== undefined) {
			throw new Error("arrayLike toSorted failed");
		}

		const emptyIter = [].values().toArray();
		if (emptyIter.length !== 0) {
			throw new Error("empty iterator.toArray failed");
		}

		const srcInts = [];
		for (let i = 0; i < 200; i++) srcInts.push(i);
		const iterInts = srcInts.values().toArray();
		if (iterInts.length !== 200 || iterInts[0] !== 0 || iterInts[199] !== 199) {
			throw new Error("iterInts failed");
		}

		const srcNums = [];
		for (let i = 0; i < 200; i++) srcNums.push(i + 0.5);
		const iterNums = srcNums.values().toArray();
		if (iterNums.length !== 200 || iterNums[0] !== 0.5 || iterNums[199] !== 199.5) {
			throw new Error("iterNums failed");
		}

		const iterMixed = [1, "a", 2].values().toArray();
		if (iterMixed.length !== 3 || iterMixed[0] !== 1 || iterMixed[1] !== "a" || iterMixed[2] !== 2) {
			throw new Error("iterMixed failed");
		}

		({ iterInts, iterNums, iterMixed });
	`).Object()

	checkRaw := func(name string) storage.Raw {
		var raw storage.Raw
		cx.Run(func() {
			raw = cx.Get(res, storage.NamedKey(cx.Intern(wtf8.String(name)))).Object().Raw()
		})
		return raw
	}
	if raw := checkRaw("iterInts"); !raw.IsPackedInts() {
		t.Errorf("iterInts: PackedInts %t, PackedNums %t, want PackedInts", raw.IsPackedInts(), raw.IsPackedNums())
	}
	if raw := checkRaw("iterNums"); !raw.IsPackedNums() {
		t.Errorf("iterNums: PackedInts %t, PackedNums %t, want PackedNums", raw.IsPackedInts(), raw.IsPackedNums())
	}
	if raw := checkRaw("iterMixed"); raw.IsPacked() {
		t.Errorf("iterMixed: PackedInts %t, PackedNums %t, want boxed", raw.IsPackedInts(), raw.IsPackedNums())
	}
}

func TestArrayBuilderPromotion(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	res := evalBuiltinScript(t, cx, "array_builder_promotion.js", `
		function* genInts(n) {
			for (let i = 0; i < n; i++) yield i;
		}
		function* genFloats(n) {
			for (let i = 0; i < n; i++) yield i + 0.5;
		}
		function* genNegZero(n, negIdx) {
			for (let i = 0; i < n; i++) yield i === negIdx ? -0 : i;
		}
		function* genFloatAt(n, floatIdx) {
			for (let i = 0; i < n; i++) yield i === floatIdx ? i + 0.5 : i;
		}
		function* genStrings(n) {
			for (let i = 0; i < n; i++) yield "s" + i;
		}
		function* genMixedAt(n, strIdx) {
			for (let i = 0; i < n; i++) yield i === strIdx ? "x" : i;
		}

		const toArrayInts128 = genInts(128).toArray();
		const toArrayInts1000 = genInts(1000).toArray();
		const toArrayInts16 = genInts(16).toArray();
		const toArrayInts17 = genInts(17).toArray();
		const toArrayFloats17 = genFloats(17).toArray();
		const toArrayFloats200 = genFloats(200).toArray();
		const toArrayNegZeroEarly = genNegZero(200, 5).toArray();
		const toArrayNegZeroMid = genNegZero(200, 20).toArray();
		const toArrayNegZeroAt128 = genNegZero(200, 128).toArray();
		const toArrayFloatAt16 = genFloatAt(200, 16).toArray();
		const toArrayFloatAt128 = genFloatAt(200, 128).toArray();
		const toArrayFloatAt150 = genFloatAt(200, 150).toArray();
		const toArrayStrings200 = genStrings(200).toArray();
		const toArrayMixedAt10 = genMixedAt(200, 10).toArray();
		const toArrayMixedAt150 = genMixedAt(200, 150).toArray();

		const fromGenInts128 = Array.from(genInts(128));
		const fromGenInts1000 = Array.from(genInts(1000));
		const fromGenInts16 = Array.from(genInts(16));
		const fromGenFloats17 = Array.from(genFloats(17));
		const fromGenFloats200 = Array.from(genFloats(200));
		const fromGenNegZero = Array.from(genNegZero(200, 20));
		const fromGenStrings200 = Array.from(genStrings(200));
		const fromGenMixedAt10 = Array.from(genMixedAt(200, 10));

		if (toArrayInts128.length !== 128 || toArrayInts128[0] !== 0 || toArrayInts128[127] !== 127) {
			throw new Error("toArrayInts128 values mismatch");
		}
		if (toArrayInts1000.length !== 1000 || toArrayInts1000[999] !== 999) {
			throw new Error("toArrayInts1000 values mismatch");
		}
		if (!Object.is(toArrayNegZeroEarly[5], -0) || !Object.is(toArrayNegZeroMid[20], -0) ||
			!Object.is(toArrayNegZeroAt128[128], -0) || !Object.is(fromGenNegZero[20], -0)) {
			throw new Error("-0 not preserved");
		}
		if (toArrayFloatAt16[16] !== 16.5 || toArrayFloatAt128[128] !== 128.5 || toArrayFloatAt150[150] !== 150.5) {
			throw new Error("float values mismatch");
		}
		if (toArrayMixedAt10[10] !== "x" || toArrayMixedAt150[150] !== "x" || fromGenMixedAt10[10] !== "x") {
			throw new Error("mixed values mismatch");
		}
		if (fromGenInts128.length !== 128 || fromGenInts1000.length !== 1000 || fromGenInts1000[999] !== 999) {
			throw new Error("fromGenInts values mismatch");
		}

		({
			toArrayInts128,
			toArrayInts1000,
			toArrayInts16,
			toArrayInts17,
			toArrayFloats17,
			toArrayFloats200,
			toArrayNegZeroEarly,
			toArrayNegZeroMid,
			toArrayNegZeroAt128,
			toArrayFloatAt16,
			toArrayFloatAt128,
			toArrayFloatAt150,
			toArrayStrings200,
			toArrayMixedAt10,
			toArrayMixedAt150,
			fromGenInts128,
			fromGenInts1000,
			fromGenInts16,
			fromGenFloats17,
			fromGenFloats200,
			fromGenNegZero,
			fromGenStrings200,
			fromGenMixedAt10,
		});
	`).Object()

	const (
		wantBoxed = iota
		wantNums
		wantInts
	)
	for _, tc := range []struct {
		name string
		want int
	}{
		{"toArrayInts128", wantInts},
		{"toArrayInts1000", wantInts},
		{"toArrayInts16", wantBoxed},
		{"toArrayInts17", wantNums},
		{"toArrayFloats17", wantNums},
		{"toArrayFloats200", wantNums},
		{"toArrayNegZeroEarly", wantNums},
		{"toArrayNegZeroMid", wantNums},
		{"toArrayNegZeroAt128", wantNums},
		{"toArrayFloatAt16", wantNums},
		{"toArrayFloatAt128", wantNums},
		{"toArrayFloatAt150", wantNums},
		{"toArrayStrings200", wantBoxed},
		{"toArrayMixedAt10", wantBoxed},
		{"toArrayMixedAt150", wantBoxed},
		{"fromGenInts128", wantInts},
		{"fromGenInts1000", wantInts},
		{"fromGenInts16", wantBoxed},
		{"fromGenFloats17", wantNums},
		{"fromGenFloats200", wantNums},
		{"fromGenNegZero", wantNums},
		{"fromGenStrings200", wantBoxed},
		{"fromGenMixedAt10", wantBoxed},
	} {
		var raw storage.Raw
		cx.Run(func() {
			raw = cx.Get(res, storage.NamedKey(cx.Intern(wtf8.String(tc.name)))).Object().Raw()
		})
		switch tc.want {
		case wantInts:
			if !raw.IsPackedInts() {
				t.Errorf("%s: PackedInts=%t PackedNums=%t, want PackedInts", tc.name, raw.IsPackedInts(), raw.IsPackedNums())
			}
		case wantNums:
			if !raw.IsPackedNums() {
				t.Errorf("%s: PackedInts=%t PackedNums=%t, want PackedNums", tc.name, raw.IsPackedInts(), raw.IsPackedNums())
			}
		case wantBoxed:
			if raw.IsPacked() {
				t.Errorf("%s: PackedInts=%t PackedNums=%t, want boxed", tc.name, raw.IsPackedInts(), raw.IsPackedNums())
			}
		}
	}
}

func BenchmarkArrayBuilderPromotion(b *testing.B) {
	for _, tc := range []struct {
		name  string
		setup string
		src   string
	}{
		{
			name:  "IteratorToArrayInts1000",
			setup: `function* gen() { for (var i = 0; i < 1000; i++) yield i; }`,
			src:   `gen().toArray()`,
		},
		{
			name:  "IteratorToArrayFloats1000",
			setup: `function* gen() { for (var i = 0; i < 1000; i++) yield i + 0.5; }`,
			src:   `gen().toArray()`,
		},
		{
			name:  "IteratorToArrayStrings1000",
			setup: `var strs = []; for (var i = 0; i < 1000; i++) strs.push("s" + i); function* gen() { for (var i = 0; i < 1000; i++) yield strs[i]; }`,
			src:   `gen().toArray()`,
		},
		{
			name:  "ArrayFromGeneratorInts1000",
			setup: `function* gen() { for (var i = 0; i < 1000; i++) yield i; }`,
			src:   `Array.from(gen())`,
		},
		{
			name:  "ArrayFromGeneratorFloats1000",
			setup: `function* gen() { for (var i = 0; i < 1000; i++) yield i + 0.5; }`,
			src:   `Array.from(gen())`,
		},
		{
			name:  "ArrayFromGeneratorStrings1000",
			setup: `var strs = []; for (var i = 0; i < 1000; i++) strs.push("s" + i); function* gen() { for (var i = 0; i < 1000; i++) yield strs[i]; }`,
			src:   `Array.from(gen())`,
		},
		{
			name:  "ArrayFromGeneratorObjects1000",
			setup: `var objs = []; for (var i = 0; i < 1000; i++) objs.push({ a: i }); function* gen() { for (var i = 0; i < 1000; i++) yield objs[i]; }`,
			src:   `Array.from(gen())`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript("setup.js", wtf8.String(tc.setup), nil)
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				b.Fatal(err)
			}
			s, err := cx.ParseScript("bench.js", wtf8.String(tc.src), nil)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if _, _, err := s.ScriptEvaluation(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkArrayAndObjectOptimizations(b *testing.B) {
	for _, tc := range []struct {
		name  string
		setup string
		src   string
	}{
		{
			name:  "ArraySortDense",
			setup: `var base = []; for (var i = 0; i < 256; i++) base.push((i * 73) % 256);`,
			src:   `base.slice().sort((a, b) => a - b)`,
		},
		{
			name:  "ArrayToSortedDense",
			setup: `var base = []; for (var i = 0; i < 256; i++) base.push((i * 73) % 256);`,
			src:   `base.toSorted((a, b) => a - b)`,
		},
		{
			name:  "ArrayToSortedDenseWithUndefined",
			setup: `var base = []; for (var i = 0; i < 256; i++) base.push(i % 8 === 0 ? undefined : (i * 73) % 256);`,
			src:   `base.toSorted((a, b) => a - b)`,
		},
		{
			name:  "IteratorToArrayInts",
			setup: `var base = []; for (var i = 0; i < 256; i++) base.push(i);`,
			src:   `base.values().toArray()`,
		},
		{
			name:  "IteratorToArrayMixed",
			setup: `var base = []; for (var i = 0; i < 256; i++) base.push(i % 2 === 0 ? i : "s" + i);`,
			src:   `base.values().toArray()`,
		},
		{
			name: "ObjectDefineProperties",
			setup: `var props = {};
				for (var i = 0; i < 32; i++) props["p" + i] = { value: i, enumerable: true, configurable: true, writable: true };`,
			src: `Object.defineProperties({}, props)`,
		},
		{
			name: "ObjectGetOwnPropertyNames",
			setup: `var obj = {};
				for (var i = 0; i < 64; i++) obj["p" + i] = i;`,
			src: `Object.getOwnPropertyNames(obj)`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			if tc.setup != "" {
				setup, err := cx.ParseScript("setup.js", wtf8.String(tc.setup), nil)
				if err != nil {
					b.Fatal(err)
				}
				if _, _, err := setup.ScriptEvaluation(); err != nil {
					b.Fatal(err)
				}
			}
			s, err := cx.ParseScript("bench.js", wtf8.String(tc.src), nil)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if _, _, err := s.ScriptEvaluation(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
