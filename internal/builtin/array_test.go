// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func evalBuiltinScript(t *testing.T, cx *engine.ExecutionContext, name, src string) value.Value {
	t.Helper()
	s, err := cx.ParseScript(nil, name, wtf8.String(src))
	if err != nil {
		t.Fatalf("ParseScript(%s): %v", name, err)
	}
	v, _, err := s.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation(%s): %v", name, err)
	}
	return v
}

func TestArrayPacking(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	evalBuiltinScript(t, cx, "prelude.js", `
		function make(n, f) {
			const a = [];
			for (let i = 0; i < n; i++) a.push(f(i));
			return a;
		}
		const ints = make(200, (i) => i);
		const nums = make(200, (i) => i + 0.5);
		const typed = new Int32Array(200);

		// A generator of the integers below n, where the value at index is replaced.
		function* generate(n, index, value) {
			for (let i = 0; i < n; i++) yield i === index ? value : i;
		}
		function* halves(n) {
			for (let i = 0; i < n; i++) yield i + 0.5;
		}
		function* strings(n) {
			for (let i = 0; i < n; i++) yield "s" + i;
		}
		function mutated(a, f) {
			f(a);
			return a;
		}
		function sum() {
			let s = 0;
			for (let i = 0; i < arguments.length; i++) s += arguments[i];
			return s;
		}
		function tailApply(a) {
			"use strict";
			return sum.apply(null, a);
		}
		function tailReflectApply(a) {
			"use strict";
			return Reflect.apply(sum, null, a);
		}
		function applied(a) {
			sum.apply(null, a);
			Reflect.apply(sum, null, a);
			tailApply(a);
			tailReflectApply(a);
			Math.max.apply(null, a);
			Reflect.apply(Math.max, null, a);
			sum.bind(null, 1000).apply(null, a);
		}
	`)

	packedInts := arrayPacking{
		packed: true,
		ints:   true,
	}
	packedNums := arrayPacking{
		packed: true,
		nums:   true,
	}
	var boxedValues arrayPacking
	for _, tc := range []struct {
		src  string
		want arrayPacking
	}{
		{
			src:  `make(300, (i) => i).filter((v) => v % 2 === 0)`,
			want: packedInts,
		},
		{
			src:  `nums.filter((v) => v < 150)`,
			want: packedNums,
		},
		{
			src:  `[1, "a", true, null, undefined, {}].filter((_, i) => i % 2 === 1)`,
			want: boxedValues,
		},
		{
			src:  `ints.values().toArray()`,
			want: packedInts,
		},
		{
			src:  `nums.values().toArray()`,
			want: packedNums,
		},
		{
			src:  `[1, "a", 2].values().toArray()`,
			want: boxedValues,
		},
		{
			src:  `generate(128).toArray()`,
			want: packedInts,
		},
		{
			src:  `generate(1000).toArray()`,
			want: packedInts,
		},
		{
			src:  `generate(16).toArray()`,
			want: boxedValues,
		},
		{
			src:  `generate(17).toArray()`,
			want: packedNums,
		},
		{
			src:  `generate(200, 5, -0).toArray()`,
			want: packedNums,
		},
		{
			src:  `generate(200, 20, -0).toArray()`,
			want: packedNums,
		},
		{
			src:  `generate(200, 128, -0).toArray()`,
			want: packedNums,
		},
		{
			src:  `generate(200, 16, 16.5).toArray()`,
			want: packedNums,
		},
		{
			src:  `generate(200, 128, 128.5).toArray()`,
			want: packedNums,
		},
		{
			src:  `generate(200, 150, 150.5).toArray()`,
			want: packedNums,
		},
		{
			src:  `generate(200, 10, "x").toArray()`,
			want: boxedValues,
		},
		{
			src:  `generate(200, 150, "x").toArray()`,
			want: boxedValues,
		},
		{
			src:  `Array.from(generate(128))`,
			want: packedInts,
		},
		{
			src:  `Array.from(generate(1000))`,
			want: packedInts,
		},
		{
			src:  `Array.from(generate(16))`,
			want: boxedValues,
		},
		{
			src:  `Array.from(generate(200, 20, -0))`,
			want: packedNums,
		},
		{
			src:  `Array.from(generate(200, 10, "x"))`,
			want: boxedValues,
		},
		{
			src:  `halves(17).toArray()`,
			want: packedNums,
		},
		{
			src:  `halves(200).toArray()`,
			want: packedNums,
		},
		{
			src:  `strings(200).toArray()`,
			want: boxedValues,
		},
		{
			src:  `Array.from(halves(17))`,
			want: packedNums,
		},
		{
			src:  `Array.from(halves(200))`,
			want: packedNums,
		},
		{
			src:  `Array.from(strings(200))`,
			want: boxedValues,
		},
		{
			src:  `Array.from(ints)`,
			want: packedInts,
		},
		{
			src:  `Array.from(nums)`,
			want: packedNums,
		},
		{
			src:  `make(64, (i) => [i, i, i, i]).flat()`,
			want: packedInts,
		},
		{
			src:  `make(32, (i) => i === 0 ? [-0, 0.5] : [i + 0.25, i + 0.75]).flat()`,
			want: packedNums,
		},
		{
			src:  `[1, ["a", 2], [true, null, undefined], {}].flat()`,
			want: boxedValues,
		},
		{
			src:  `ints.reduceRight((chain, i) => [i, chain], []).flat(Infinity)`,
			want: packedInts,
		},
		{
			src:  `[ints, ints].flat()`,
			want: packedInts,
		},
		{
			src:  `[ints, nums].flat()`,
			want: packedNums,
		},
		{
			src:  `make(100, (i) => i).flatMap((v) => [v, v + 100])`,
			want: packedInts,
		},
		{
			src:  `make(20, (i) => i).flatMap((v) => v === 0 ? [-0, 0.5] : [v + 0.25, v + 0.75])`,
			want: packedNums,
		},
		{
			src:  `[1, 2, 3, 4].flatMap((v) => v === 1 ? "s" : [v, [v]])`,
			want: boxedValues,
		},
		{
			src:  `make(100, (i) => i).flatMap((v) => v * 2)`,
			want: packedNums,
		},
		{
			src:  `[0, 1].flatMap(() => ints)`,
			want: packedInts,
		},
		{
			src:  `mutated(ints.slice(), (a) => a.unshift(-2, -1))`,
			want: packedInts,
		},
		{
			src:  `mutated(ints.slice(), (a) => a.unshift(-0, 1.5))`,
			want: packedNums,
		},
		{
			src:  `mutated(nums.slice(), (a) => a.unshift(-0.5))`,
			want: packedNums,
		},
		{
			src:  `mutated(ints.slice(), (a) => a.unshift("x"))`,
			want: boxedValues,
		},
		{
			src:  `make(2, (i) => i).concat(ints)`,
			want: packedInts,
		},
		{
			src:  `["a", "b"].concat(ints)`,
			want: boxedValues,
		},
		{
			src:  `ints.concat(make(2, (i) => i))`,
			want: packedInts,
		},
		{
			src:  `ints.concat(999, 1000)`,
			want: packedInts,
		},
		{
			src:  `[1, 2].concat(nums)`,
			want: packedNums,
		},
		{
			src:  `[1, 2, ...ints]`,
			want: packedInts,
		},
		{
			src:  `[-0, ...ints]`,
			want: packedNums,
		},
		{
			src:  `mutated([], (a) => { a.push(1, 2); a.push(...ints); })`,
			want: packedInts,
		},
		{
			src:  `make(200, (i) => 199 - i).sort((x, y) => x - y)`,
			want: packedInts,
		},
		{
			src:  `make(200, (i) => 199.5 - i).sort((x, y) => x - y)`,
			want: packedNums,
		},
		{
			src:  `Array(...ints)`,
			want: packedInts,
		},
		{
			src:  `Array.of(...ints)`,
			want: packedInts,
		},
		{
			src:  `Array.of(...nums)`,
			want: packedNums,
		},
		{
			src:  `Array.of(...ints, "tail")`,
			want: boxedValues,
		},
		{
			src:  `Array.prototype.slice.call(typed)`,
			want: packedInts,
		},
		{
			src:  `Array.prototype.toReversed.call(typed)`,
			want: packedInts,
		},
		{
			src:  `Array.prototype.toSpliced.call(typed, 100, 2, 999, 998)`,
			want: packedInts,
		},
		{
			src:  `Array.prototype.with.call(typed, 100, 777)`,
			want: packedInts,
		},

		// Reads leave the storage of the array as it is.
		{
			src:  `mutated(ints.slice(), applied)`,
			want: packedInts,
		},
		{
			src:  `mutated(nums.slice(), applied)`,
			want: packedNums,
		},
		{
			src:  `mutated(ints.slice(), (a) => JSON.stringify(a))`,
			want: packedInts,
		},
		{
			src:  `mutated(nums.concat(-0, NaN, Infinity), (a) => JSON.stringify(a))`,
			want: packedNums,
		},
		{
			src:  `mutated(ints.slice(), (a) => { ["a"].concat(a); a.concat(1); a.join(); a.at(1); a.lastIndexOf(0); })`,
			want: packedInts,
		},
		{
			src:  `mutated(nums.slice(), (a) => { [1].concat(a); a.join(); a.lastIndexOf(NaN); })`,
			want: packedNums,
		},
	} {
		if got := arrayPackingOf(evalBuiltinScript(t, cx, "packing.js", tc.src).Object()); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.src, got, tc.want)
		}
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
		var raw arrayPacking
		cx.Run(func() {
			raw = arrayPackingOf(cx.Get(res, value.NamedKey(cx.Intern(wtf8.String(tc.name)))).Object())
		})
		if got, want := raw.IsPackedInts(), tc.ints; got != want || !raw.IsPacked() {
			t.Errorf("%s: PackedInts %t, PackedNums %t, want PackedInts %t", tc.name, got, raw.IsPackedNums(), want)
		}
	}

	// Pushes in a closure that added a value other than a number to unboxed numbers reserve
	// boxed room.
	var raw arrayPacking
	cx.Run(func() {
		raw = arrayPackingOf(cx.Get(res, value.NamedKey(cx.Intern(wtf8.String("pushAfterString")))).Object())
	})
	if raw.IsPacked() {
		t.Errorf("pushAfterString: PackedInts %t, PackedNums %t, want boxed", raw.IsPackedInts(), raw.IsPackedNums())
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
			setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(tc.setup))
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				b.Fatal(err)
			}
			s, err := cx.ParseScript(nil, "bench.js", wtf8.String(tc.src))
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
				setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(tc.setup))
				if err != nil {
					b.Fatal(err)
				}
				if _, _, err := setup.ScriptEvaluation(); err != nil {
					b.Fatal(err)
				}
			}
			s, err := cx.ParseScript(nil, "bench.js", wtf8.String(tc.src))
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

func BenchmarkArrayFlatAndFlatMap(b *testing.B) {
	for _, tc := range []struct {
		name  string
		setup string
		src   string
	}{
		{
			name:  "FlatDepth1Ints1000",
			setup: `var arr = []; for (var i = 0; i < 250; i++) arr.push([i * 4, i * 4 + 1, i * 4 + 2, i * 4 + 3]);`,
			src:   `arr.flat()`,
		},
		{
			name:  "FlatDepth1Floats1000",
			setup: `var arr = []; for (var i = 0; i < 250; i++) arr.push([i + 0.1, i + 0.2, i + 0.3, i + 0.4]);`,
			src:   `arr.flat()`,
		},
		{
			name:  "FlatDepth1Mixed1000",
			setup: `var arr = []; for (var i = 0; i < 250; i++) arr.push([i, "s" + i, i + 1, "t" + i]);`,
			src:   `arr.flat()`,
		},
		{
			name:  "FlatNestedDepth2Ints1000",
			setup: `var arr = []; for (var i = 0; i < 125; i++) arr.push([[i * 8, i * 8 + 1, i * 8 + 2, i * 8 + 3], [i * 8 + 4, i * 8 + 5, i * 8 + 6, i * 8 + 7]]);`,
			src:   `arr.flat(2)`,
		},
		{
			name:  "FlatInfinityInts1000",
			setup: `var arr = []; for (var i = 0; i < 125; i++) arr.push([[i * 8, i * 8 + 1, i * 8 + 2, i * 8 + 3], [i * 8 + 4, i * 8 + 5, i * 8 + 6, i * 8 + 7]]);`,
			src:   `arr.flat(Infinity)`,
		},
		{
			name:  "FlatSparseInts400",
			setup: `var arr = new Array(1000); for (var i = 0; i < 1000; i += 10) arr[i] = [i, i + 1, i + 2, i + 3];`,
			src:   `arr.flat()`,
		},
		{
			name:  "FlatMapInts1000",
			setup: `var arr = []; for (var i = 0; i < 500; i++) arr.push(i);`,
			src:   `arr.flatMap(x => [x, x + 1])`,
		},
		{
			name:  "FlatMapFloats1000",
			setup: `var arr = []; for (var i = 0; i < 500; i++) arr.push(i + 0.5);`,
			src:   `arr.flatMap(x => [x, x + 0.25])`,
		},
		{
			name:  "FlatMapMixed1000",
			setup: `var arr = []; for (var i = 0; i < 500; i++) arr.push(i);`,
			src:   `arr.flatMap(x => [x, "s" + x])`,
		},
		{
			name:  "FlatMapScalar1000",
			setup: `var arr = []; for (var i = 0; i < 1000; i++) arr.push(i);`,
			src:   `arr.flatMap(x => x + 1)`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(tc.setup))
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				b.Fatal(err)
			}
			s, err := cx.ParseScript(nil, "bench.js", wtf8.String(tc.src))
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

func BenchmarkArrayStorageOptimizations(b *testing.B) {
	for _, tc := range []struct {
		name  string
		setup string
		src   string
	}{
		{
			name:  "UnshiftPackedInts200",
			setup: `var base = []; for (var i = 0; i < 200; i++) base.push(i);`,
			src:   `var a = base.slice(); a.unshift(1, 2, 3, 4);`,
		},
		{
			name:  "ConcatBoxedPlusPackedInts200",
			setup: `var src = []; for (var i = 0; i < 200; i++) src.push(i); var head = [1, 2, 3];`,
			src:   `head.concat(src)`,
		},
		{
			name:  "ConcatMixedPlusPackedInts200",
			setup: `var src = []; for (var i = 0; i < 200; i++) src.push(i); var head = ["a", "b"];`,
			src:   `head.concat(src)`,
		},
		{
			name:  "ConcatScalars",
			setup: `var src = []; for (var i = 0; i < 200; i++) src.push(i);`,
			src:   `src.concat(1, 2, 3, 4, 5, 6, 7, 8)`,
		},
		{
			name:  "JoinPackedInts1000",
			setup: `var arr = []; for (var i = 0; i < 1000; i++) arr.push(i);`,
			src:   `arr.join(",")`,
		},
		{
			name:  "JoinPackedNums1000",
			setup: `var arr = []; for (var i = 0; i < 1000; i++) arr.push(i + 0.5);`,
			src:   `arr.join(",")`,
		},
		{
			name:  "ArrayAtLoop",
			setup: `var arr = []; for (var i = 0; i < 200; i++) arr.push(i);`,
			src:   `var s = 0; for (var i = 0; i < 200; i++) s += arr.at(-1) + arr.at(i);`,
		},
		{
			name:  "ArrayLastIndexOfLoop",
			setup: `var arr = []; for (var i = 0; i < 200; i++) arr.push(i);`,
			src:   `var s = 0; for (var i = 0; i < 50; i++) s += arr.lastIndexOf(i);`,
		},
		{
			name:  "ArrayShiftDrain200",
			setup: `var base = []; for (var i = 0; i < 200; i++) base.push(i);`,
			src:   `var a = base.slice(); while (a.length > 0) a.shift();`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(tc.setup))
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				b.Fatal(err)
			}
			s, err := cx.ParseScript(nil, "bench.js", wtf8.String(tc.src))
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

func BenchmarkArrayBuiltinOptimizations(b *testing.B) {
	for _, tc := range []struct {
		name  string
		setup string
		src   string
	}{
		{
			name:  "SortPackedInts200",
			setup: `var base = []; for (var i = 0; i < 200; i++) base.push((i * 73) % 200);`,
			src:   `var a = base.slice(); a.sort(function(x, y) { return x - y; });`,
		},
		{
			name:  "SortPackedNums200",
			setup: `var base = []; for (var i = 0; i < 200; i++) base.push(((i * 73) % 200) + 0.5);`,
			src:   `var a = base.slice(); a.sort(function(x, y) { return x - y; });`,
		},
		{
			name:  "SortBoxedStrings100",
			setup: `var base = []; for (var i = 0; i < 100; i++) base.push("s" + ((i * 37) % 100));`,
			src:   `var a = base.slice(); a.sort();`,
		},
		{
			name:  "ArrayCtorSmall4",
			setup: ``,
			src:   `for (var i = 0; i < 100; i++) Array(1, 2, 3, 4);`,
		},
		{
			name:  "ArrayOfSmall4",
			setup: ``,
			src:   `for (var i = 0; i < 100; i++) Array.of(1, 2, 3, 4);`,
		},
		{
			name:  "ArrayOfInts200",
			setup: `var base = []; for (var i = 0; i < 200; i++) base.push(i);`,
			src:   `Array.of.apply(Array, base);`,
		},
		{
			name:  "SliceArgumentsSmall",
			setup: `function f() { return Array.prototype.slice.call(arguments); }`,
			src:   `for (var i = 0; i < 100; i++) f(1, 2, 3, 4);`,
		},
		{
			name:  "SliceTypedArray200",
			setup: `var ta = new Int32Array(200); for (var i = 0; i < 200; i++) ta[i] = i;`,
			src:   `Array.prototype.slice.call(ta);`,
		},
		{
			name:  "ToReversedTypedArray200",
			setup: `var ta = new Int32Array(200); for (var i = 0; i < 200; i++) ta[i] = i;`,
			src:   `Array.prototype.toReversed.call(ta);`,
		},
		{
			name:  "ToSplicedTypedArray200",
			setup: `var ta = new Int32Array(200); for (var i = 0; i < 200; i++) ta[i] = i;`,
			src:   `Array.prototype.toSpliced.call(ta, 100, 2, 999, 998);`,
		},
		{
			name:  "WithTypedArray200",
			setup: `var ta = new Int32Array(200); for (var i = 0; i < 200; i++) ta[i] = i;`,
			src:   `Array.prototype.with.call(ta, 100, 999);`,
		},
		{
			name:  "ObjectGroupBySmallGroups",
			setup: `var items = []; for (var i = 0; i < 150; i++) items.push(i);`,
			src:   `Object.groupBy(items, function(x) { return x % 50; });`,
		},
		{
			name:  "MapGroupBySmallGroups",
			setup: `var items = []; for (var i = 0; i < 150; i++) items.push(i);`,
			src:   `Map.groupBy(items, function(x) { return x % 50; });`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(tc.setup))
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				b.Fatal(err)
			}
			s, err := cx.ParseScript(nil, "bench.js", wtf8.String(tc.src))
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

func TestArrayToSortedValueScratchReuse(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	var wantPtr *value.Value
	cx.Run(func() {
		buf := cx.TakeValueScratch(16)
		wantPtr = &buf[:1][0]
		cx.PutValueScratch(buf)
	})

	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "sparse",
			src: `(() => {
				const a = [3, , 1];
				const s = a.toSorted((x, y) => x - y);
				return s.length + ":" + s[0] + "," + s[1] + "," + (2 in s) + "," + (s[2] === undefined);
			})()`,
			want: "3:1,3,true,true",
		},
		{
			name: "array-like",
			src: `(() => {
				const a = { length: 3, 0: 3, 1: undefined, 2: 1 };
				const s = Array.prototype.toSorted.call(a, (x, y) => x - y);
				return s.length + ":" + s[0] + "," + s[1] + "," + (2 in s) + "," + (s[2] === undefined);
			})()`,
			want: "3:1,3,true,true",
		},
		{
			name: "dense",
			src: `(() => {
				const a = [{ id: 3 }, { id: 1 }, { id: 2 }];
				const s = a.toSorted((x, y) => x.id - y.id);
				return s.map(o => o.id).join(",");
			})()`,
			want: "1,2,3",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := evalBuiltinScript(t, cx, "tosorted_scratch_"+tc.name+".js", tc.src)
			if !v.IsString() || string(v.String()) != tc.want {
				t.Errorf("got %v, want %q", v, tc.want)
			}
			cx.Run(func() {
				reused := cx.TakeValueScratch(16)
				defer cx.PutValueScratch(reused)
				if &reused[:1][0] != wantPtr {
					t.Error("value scratch slice was not reused")
				}
				for i, elem := range reused[:cap(reused)] {
					if !elem.IsUndefined() {
						t.Errorf("scratch slot %d was not cleared: %v", i, elem)
					}
				}
			})
		})
	}
}

type arrayPacking struct {
	packed, ints, nums bool
}

func (a arrayPacking) IsPacked() bool     { return a.packed }
func (a arrayPacking) IsPackedInts() bool { return a.ints }
func (a arrayPacking) IsPackedNums() bool { return a.nums }

func arrayPackingOf(o *value.Object) arrayPacking {
	p, pi, pn := engine.ArrayPacking(o)
	return arrayPacking{packed: p, ints: pi, nums: pn}
}
