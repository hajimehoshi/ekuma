// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"fmt"
	"runtime"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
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

func TestPackedIntsToPackedNumsGrowthAndInterrupt(t *testing.T) {
	cx := newTestContext(t)
	// Build a PackedInts src (len > 128) and a PackedNums dst (has 1.5), then repeatedly
	// append src into dst via both AppendNumericSpread and AppendElementsOf.
	v, err := runScript(cx, "setup", `
		const src = [];
		for (let i = 0; i < 200; i++) src.push(i);
		const dst1 = [1.5];
		for (let i = 0; i < 32; i++) dst1.push(i + 0.5);
		const dst2 = [1.5];
		for (let i = 0; i < 32; i++) dst2.push(i + 0.5);
		({src, dst1, dst2});
	`)
	if err != nil {
		t.Fatal(err)
	}
	src := cx.Get(v.Object(), storage.NamedKey(cx.Intern("src"))).Object()
	dst1 := cx.Get(v.Object(), storage.NamedKey(cx.Intern("dst1"))).Object()
	dst2 := cx.Get(v.Object(), storage.NamedKey(cx.Intern("dst2"))).Object()
	if !src.Raw().IsPackedInts() || len(src.Raw().Ints()) != 200 {
		t.Fatalf("src packed ints = (%t, %d), want (true, 200)", src.Raw().IsPackedInts(), len(src.Raw().Ints()))
	}
	if dst1.Raw().NumCount() == 0 || dst2.Raw().NumCount() == 0 {
		t.Fatal("expected PackedNums dst arrays")
	}

	var capChanges1, capChanges2 int
	prevCap1, prevCap2 := dst1.ElemRoom(), dst2.ElemRoom()
	for range 100 {
		if !cx.AppendNumericSpread(dst1, src) {
			t.Fatal("AppendNumericSpread returned false")
		}
		if c := dst1.ElemRoom(); c != prevCap1 {
			capChanges1++
			prevCap1 = c
		}
		if !cx.AppendElementsOf(dst2, int64(dst2.Length()), src) {
			t.Fatal("AppendElementsOf returned false")
		}
		if c := dst2.ElemRoom(); c != prevCap2 {
			capChanges2++
			prevCap2 = c
		}
	}
	// Geometric growth requires O(log n) reallocations instead of 100 exact-capacity reallocations.
	if capChanges1 > 30 {
		t.Errorf("AppendNumericSpread capChanges = %d, want <= 30 (geometric growth)", capChanges1)
	}
	if capChanges2 > 30 {
		t.Errorf("AppendElementsOf capChanges = %d, want <= 30 (geometric growth)", capChanges2)
	}
	wantLen := 33 + 100*200
	if int(dst1.Length()) != wantLen || int(dst2.Length()) != wantLen {
		t.Fatalf("lengths = (%d, %d), want %d", dst1.Length(), dst2.Length(), wantLen)
	}
	if nums := dst1.Raw().Nums(); nums[0] != 1.5 || nums[33] != 0 || nums[wantLen-1] != 199 {
		t.Fatalf("dst1 values mismatch: [0]=%v [33]=%v [last]=%v", nums[0], nums[33], nums[wantLen-1])
	}
	if nums := dst2.Raw().Nums(); nums[0] != 1.5 || nums[33] != 0 || nums[wantLen-1] != 199 {
		t.Fatalf("dst2 values mismatch: [0]=%v [33]=%v [last]=%v", nums[0], nums[33], nums[wantLen-1])
	}

	// Verify polling during large PackedInts -> PackedNums widening.
	largeV, err := runScript(cx, "large", `
		const big = [];
		for (let i = 0; i < 70000; i++) big.push(i);
		const numDst = [1.5];
		for (let i = 0; i < 32; i++) numDst.push(i + 0.5);
		({big, numDst});
	`)
	if err != nil {
		t.Fatal(err)
	}
	bigSrc := cx.Get(largeV.Object(), storage.NamedKey(cx.Intern("big"))).Object()
	numDst := cx.Get(largeV.Object(), storage.NamedKey(cx.Intern("numDst"))).Object()
	wantErr := errors.New("widen interrupt")
	cx.Interrupt(wantErr)
	var caught error
	func() {
		defer func() {
			if r := recover(); r != nil {
				if sig, ok := r.(*storage.InterruptSignal); ok {
					caught = sig.Cause
				} else {
					panic(r)
				}
			}
		}()
		cx.AppendElementsOf(numDst, int64(numDst.Length()), bigSrc)
	}()
	cx.ClearInterrupt()
	if !errors.Is(caught, wantErr) {
		t.Errorf("widening interruption: got %v, want %v", caught, wantErr)
	}
}

func BenchmarkAppendPackedIntsToPackedNums(b *testing.B) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	v, err := runScript(cx, "setup", `
		const src = [];
		for (let i = 0; i < 200; i++) src.push(i);
		const tpl = [1.5];
		for (let i = 0; i < 32; i++) tpl.push(i + 0.5);
		({src, tpl});
	`)
	if err != nil {
		b.Fatal(err)
	}
	src := cx.Get(v.Object(), storage.NamedKey(cx.Intern("src"))).Object()
	tpl := cx.Get(v.Object(), storage.NamedKey(cx.Intern("tpl"))).Object()
	if !src.Raw().IsPackedInts() {
		b.Fatal("src is not PackedInts")
	}
	if !tpl.Raw().IsPackedNums() {
		b.Fatal("tpl is not PackedNums")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		dst, ok := cx.CopyElementRange(tpl, 0, int64(tpl.Length()))
		if !ok || !dst.Raw().IsPackedNums() {
			b.Fatal("dst is not PackedNums")
		}
		for range 50 {
			if !cx.AppendElementsOf(dst, int64(dst.Length()), src) {
				b.Fatal("AppendElementsOf failed")
			}
		}
	}
}

func TestArrayCopyWithinDenseAndEdgeCases(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "copyWithin", `
		function eq(a, b) {
			if (a.length !== b.length) return false;
			for (let i = 0; i < a.length; i++) {
				if ((i in a) !== (i in b) || !Object.is(a[i], b[i])) return false;
			}
			return true;
		}
		const checks = [];

		// 1. PackedInts (> 128 elements): forward overlap, backward overlap, disjoint, noop
		const ints1 = [];
		for (let i = 0; i < 200; i++) ints1.push(i);
		ints1.copyWithin(0, 50, 150);
		checks.push(ints1[0] === 50 && ints1[99] === 149 && ints1[100] === 100);

		const ints2 = [];
		for (let i = 0; i < 200; i++) ints2.push(i);
		ints2.copyWithin(50, 0, 100);
		checks.push(ints2[0] === 0 && ints2[50] === 0 && ints2[149] === 99 && ints2[150] === 150);

		const ints3 = [];
		for (let i = 0; i < 200; i++) ints3.push(i);
		ints3.copyWithin(120, 10, 40);
		checks.push(ints3[120] === 10 && ints3[149] === 39 && ints3[150] === 150);

		// 2. PackedNums (floats, NaN, -0)
		const nums = [1.5, -0, NaN, 4.5, 5.5, 6.5, 7.5, 8.5, 9.5, 10.5, 11.5, 12.5, 13.5, 14.5, 15.5, 16.5, 17.5, 18.5];
		nums.copyWithin(2, 0, 4);
		checks.push(Object.is(nums[2], 1.5) && Object.is(nums[3], -0) && Number.isNaN(nums[4]) && nums[5] === 4.5);

		// 3. Boxed dense array with prototype getter at an index (must NOT invoke prototype getter)
		let protoGetterCalled = 0;
		const proto = Object.create(Array.prototype);
		Object.defineProperty(proto, 1, {
			get() { protoGetterCalled++; return "proto"; },
			set() { protoGetterCalled++; }
		});
		const dense = ["a", "b", "c", "d", "e"];
		Object.setPrototypeOf(dense, proto);
		dense.copyWithin(1, 3, 5);
		checks.push(protoGetterCalled === 0 && eq(dense, ["a", "d", "e", "d", "e"]));

		// 4. Array with hole in copied range must fall back and invoke prototype getter & setter
		const holey = ["a", , "c", "d"];
		Object.setPrototypeOf(holey, proto);
		holey.copyWithin(0, 1, 3);
		checks.push(protoGetterCalled === 2 && holey[0] === "proto" && !(1 in Object.getOwnPropertyDescriptors(holey)));

		// 5. Accessor on own element must fall back
		let ownGets = 0;
		const acc = [1, 2, 3];
		Object.defineProperty(acc, 0, {
			get() { ownGets++; return 99; },
			configurable: true,
		});
		acc.copyWithin(1, 0, 2);
		checks.push(ownGets === 1 && acc[1] === 99 && acc[2] === 2);

		// 6. Argument valueOf mutating length before copy
		const mutated = [10, 20, 30, 40];
		mutated.copyWithin({ valueOf() { mutated.length = 1; return 0; } }, 2);
		checks.push(mutated.length === 1 && !(0 in mutated));

		checks.map((ok, i) => ok ? "" : "check " + i).filter(Boolean).join(",");
	`)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(v.Str()); s != "" {
		t.Fatalf("copyWithin checks failed: %s", s)
	}
}

func BenchmarkArrayCopyWithinDense(b *testing.B) {
	for _, tc := range []struct {
		name  string
		setup string
	}{
		{
			name:  "PackedInts",
			setup: `const a = []; for (let i = 0; i < 10000; i++) a.push(i);`,
		},
		{
			name:  "PackedNums",
			setup: `const a = [1.5]; for (let i = 1; i < 10000; i++) a.push(i + 0.5);`,
		},
		{
			name:  "Boxed",
			setup: `const a = []; for (let i = 0; i < 10000; i++) a.push("x");`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			if _, err := runScript(cx, "setup", tc.setup+`
				function run(n) {
					for (let i = 0; i < n; i++) {
						a.copyWithin(100, 0, 5000);
					}
					return a[100];
				}
			`); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			if _, err := runScript(cx, "run", fmt.Sprintf("run(%d)", b.N)); err != nil {
				b.Fatal(err)
			}
		})
	}
}
