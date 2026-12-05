// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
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
				const removed = a.splice(1, 20, "mixed");
				if (a.length !== 22 || a[1] !== "mixed" || a[2] !== 21) throw Error();
				return removed;
			})()`,
			want: `a.length === 20 && a[0] === 1 && a[19] === 20`,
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

func TestArraySliceAndSpliceStorage(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "setup", `
		const intTemplate = [];
		for (let i = 0; i < 200; i++) intTemplate.push(i);
		function makeInts() {
			return intTemplate.slice();
		}
		const numTemplate = [];
		for (let i = 0; i < 200; i++) numTemplate.push(i === 2 ? -0 : i === 3 ? NaN : i + 0.5);
		function makeNums() {
			return numTemplate.slice();
		}
		const objs = [];
		for (let i = 0; i < 200; i++) objs.push({ i });
		function makeBoxed(n) {
			const a = [];
			for (let i = 0; i < n; i++) a.push(i % 2 === 0 ? "s" + i : objs[i]);
			return a;
		}
		function makeHoley(n) {
			const a = new Array(n);
			for (let i = 0; i < n; i++) {
				if (i % 5 !== 0) a[i] = i;
			}
			return a;
		}
		function eq(a, b) {
			if (a.length !== b.length) return false;
			for (let i = 0; i < a.length; i++) {
				if ((i in a) !== (i in b) || !Object.is(a[i], b[i])) return false;
			}
			return true;
		}
		const lengths = [0, 1, 16, 17, 100];
		const out = { slice: {}, splice: {}, checks: [] };

		for (const kind of ["ints", "nums", "boxed", "holey"]) {
			const make = kind === "ints" ? makeInts : kind === "nums" ? makeNums : kind === "boxed" ? makeBoxed : makeHoley;
			out.slice[kind] = {};
			out.splice[kind] = {};
			const src = make(200);
			for (const len of lengths) {
				const start = 1;
				const end = start + len;
				const sl = src.slice(start, end);
				const expected = new Array(len);
				for (let i = 0; i < len; i++) {
					if ((start + i) in src) expected[i] = src[start + i];
				}
				if (!eq(sl, expected)) out.checks.push("slice " + kind + " len=" + len);
				out.slice[kind]["n" + len] = sl;
				// Ensure returned slice does not alias source storage.
				if (len > 0) {
					const sl2 = src.slice(start, end);
					const orig = src[start];
					sl2[0] = "mutated";
					if (!Object.is(src[start], orig)) out.checks.push("slice alias " + kind + " len=" + len);
				}

				const spSrc = make(200);
				const rem = spSrc.splice(start, len);
				if (!eq(rem, expected)) out.checks.push("splice rem " + kind + " len=" + len);
				const wantAfter = new Array(200 - len);
				for (let i = 0; i < start; i++) {
					if (i in src) wantAfter[i] = src[i];
				}
				for (let i = end; i < 200; i++) {
					if (i in src) wantAfter[i - len] = src[i];
				}
				if (!eq(spSrc, wantAfter)) out.checks.push("splice after " + kind + " len=" + len);
				out.splice[kind]["n" + len] = rem;
				if (len > 0) {
					const spSrc2 = make(200);
					const rem2 = spSrc2.splice(start, len);
					const origAfter = spSrc2[0];
					rem2[0] = "mutated";
					if (!Object.is(spSrc2[0], origAfter)) out.checks.push("splice alias " + kind + " len=" + len);
				}
			}
		}

		// start > end returns empty array; custom @@species still runs even for empty slice.
		const ints = makeInts(200);
		const emptyRev = ints.slice(10, 5);
		if (emptyRev.length !== 0) out.checks.push("slice start>end");
		class SubArray extends Array {}
		const sub = new SubArray(1, 2, 3);
		if (!(sub.slice(2, 1) instanceof SubArray)) out.checks.push("slice species empty");

		out.srcInts = makeInts(200);
		out.srcNums = makeNums(200);
		out.srcBoxed = makeBoxed(200);
		out;
	`)
	if err != nil {
		t.Fatal(err)
	}
	out := v.Object()
	checks := cx.Get(out, storage.NamedKey(cx.Intern("checks"))).Object()
	if checks.Length() != 0 {
		var msgs []string
		for i := uint32(0); i < checks.Length(); i++ {
			el, _ := checks.ElementAt(i)
			msgs = append(msgs, string(el.Str()))
		}
		t.Fatalf("slice/splice checks failed: %v", msgs)
	}

	if !cx.Get(out, storage.NamedKey(cx.Intern("srcInts"))).Object().Raw().IsPackedInts() {
		t.Fatal("srcInts is not PackedInts")
	}
	if !cx.Get(out, storage.NamedKey(cx.Intern("srcNums"))).Object().Raw().IsPackedNums() {
		t.Fatal("srcNums is not PackedNums")
	}
	if cx.Get(out, storage.NamedKey(cx.Intern("srcBoxed"))).Object().Raw().IsPacked() {
		t.Fatal("srcBoxed should not be packed")
	}

	for _, op := range []string{"slice", "splice"} {
		opObj := cx.Get(out, storage.NamedKey(cx.Intern(wtf8.String(op)))).Object()
		for _, kind := range []string{"ints", "nums", "boxed", "holey"} {
			kindObj := cx.Get(opObj, storage.NamedKey(cx.Intern(wtf8.String(kind)))).Object()
			for _, n := range []int{0, 1, 16, 17, 100} {
				arr := cx.Get(kindObj, storage.NamedKey(cx.Intern(wtf8.String(fmt.Sprintf("n%d", n))))).Object()
				raw := arr.Raw()
				switch {
				case n <= storage.MaxInlineObjectValues:
					if raw.IsPacked() {
						t.Errorf("%s %s len=%d: got packed, want boxed inline", op, kind, n)
					}
				case kind == "ints":
					if !raw.IsPackedInts() {
						t.Errorf("%s %s len=%d: want PackedInts", op, kind, n)
					}
				case kind == "nums":
					if !raw.IsPackedNums() {
						t.Errorf("%s %s len=%d: want PackedNums", op, kind, n)
					}
				default:
					if raw.IsPacked() {
						t.Errorf("%s %s len=%d: want boxed", op, kind, n)
					}
				}
			}
		}
	}
}

func TestArraySplicePackedIntsTransitions(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "splice_ints", `
		const intTemplate = [];
		for (let i = 0; i < 200; i++) intTemplate.push(i);
		function makeInts() {
			return intTemplate.slice();
		}
		const checks = [];

		// 1. Pure deletion keeps PackedInts (including shrinking past oversized threshold).
		const delArr = makeInts();
		const del1 = delArr.splice(10, 1);
		if (del1.length !== 1 || del1[0] !== 10 || delArr.length !== 199 || delArr[10] !== 11) {
			checks.push("pure del 1");
		}
		const del16 = delArr.splice(10, 16);
		if (del16.length !== 16 || del16[0] !== 11 || del16[15] !== 26 || delArr[10] !== 27) {
			checks.push("pure del 16");
		}
		const del20 = delArr.splice(10, 20);
		if (del20.length !== 20 || del20[0] !== 27 || del20[19] !== 46 || delArr[10] !== 47) {
			checks.push("pure del 20");
		}
		const shrinkArr = makeInts();
		shrinkArr.splice(0, 180);
		if (shrinkArr.length !== 20 || shrinkArr[0] !== 180 || shrinkArr[19] !== 199) {
			checks.push("shrink");
		}

		// 2. int32 insertion and growth keep PackedInts.
		const insInt = makeInts();
		const insRem = insInt.splice(10, 1, 99);
		if (insRem.length !== 1 || insRem[0] !== 10 || insInt.length !== 200 || insInt[10] !== 99 || insInt[11] !== 11) {
			checks.push("ins int32 replace");
		}
		insInt.splice(10, 0, -2147483648, 0, 2147483647);
		if (insInt.length !== 203 || insInt[10] !== -2147483648 || !Object.is(insInt[11], 0) || insInt[12] !== 2147483647 || insInt[13] !== 99) {
			checks.push("ins int32 bounds");
		}
		const growInt = makeInts();
		const extra = makeInts();
		growInt.splice(50, 2, ...extra);
		if (growInt.length !== 398 || growInt[49] !== 49 || growInt[50] !== 0 || growInt[249] !== 199 || growInt[250] !== 52) {
			checks.push("grow int32");
		}

		// 3. -0 insertion widens PackedInts -> PackedNums and preserves -0.
		const negZero = makeInts();
		negZero.splice(10, 0, -0);
		if (negZero.length !== 201 || !Object.is(negZero[10], -0) || 1 / negZero[10] !== -Infinity || negZero[9] !== 9 || negZero[11] !== 10) {
			checks.push("negZero");
		}

		// 4. float64 and int32-overflow insertion widen PackedInts -> PackedNums.
		const floatIns = makeInts();
		floatIns.splice(10, 0, 1.5);
		if (floatIns.length !== 201 || floatIns[10] !== 1.5 || floatIns[11] !== 10) {
			checks.push("floatIns");
		}
		const overInt = makeInts();
		overInt.splice(10, 1, 2147483648);
		if (overInt.length !== 200 || overInt[10] !== 2147483648 || overInt[11] !== 11) {
			checks.push("overInt");
		}

		// 5. String insertion unpacks PackedInts directly to boxed.
		const strIns = makeInts();
		const strRem = strIns.splice(10, 1, "x", "y", "z");
		if (strRem.length !== 1 || strRem[0] !== 10 || strIns.length !== 202 || strIns[10] !== "x" || strIns[12] !== "z" || strIns[13] !== 11) {
			checks.push("strIns");
		}

		({
			checks,
			delArr, del1, del16, del20, shrinkArr,
			insInt, growInt,
			negZero, floatIns, overInt,
			strIns, strRem,
			holeTarget: makeInts(),
		});
	`)
	if err != nil {
		t.Fatal(err)
	}
	res := v.Object()
	checks := cx.Get(res, storage.NamedKey(cx.Intern("checks"))).Object()
	if checks.Length() != 0 {
		var msgs []string
		for i := uint32(0); i < checks.Length(); i++ {
			el, _ := checks.ElementAt(i)
			msgs = append(msgs, string(el.Str()))
		}
		t.Fatalf("splice transition checks failed: %v", msgs)
	}

	get := func(name string) *storage.Object {
		return cx.Get(res, storage.NamedKey(cx.Intern(wtf8.String(name)))).Object()
	}

	for _, name := range []string{"delArr", "del20", "shrinkArr", "insInt", "growInt"} {
		if !get(name).Raw().IsPackedInts() {
			t.Errorf("%s: expected PackedInts", name)
		}
	}
	for _, name := range []string{"del1", "del16", "strRem"} {
		if get(name).Raw().IsPacked() {
			t.Errorf("%s: expected boxed inline array", name)
		}
	}
	for _, name := range []string{"negZero", "floatIns", "overInt"} {
		if !get(name).Raw().IsPackedNums() {
			t.Errorf("%s: expected PackedNums", name)
		}
	}
	if get("strIns").Raw().IsPacked() {
		t.Error("strIns: expected boxed array")
	}

	// 6. Hole insertion via SpliceElements unpacks PackedInts to boxed and preserves the hole.
	holeTarget := get("holeTarget")
	if !holeTarget.Raw().IsPackedInts() {
		t.Fatal("holeTarget is not PackedInts")
	}
	rem, ok := cx.SpliceElements(holeTarget, int64(holeTarget.Length()), 10, 0, []storage.Value{storage.Hole})
	if !ok {
		t.Fatal("SpliceElements with Hole failed")
	}
	if rem.Length() != 0 || holeTarget.Length() != 201 {
		t.Fatalf("unexpected lengths: rem=%d target=%d", rem.Length(), holeTarget.Length())
	}
	if holeTarget.Raw().IsPacked() {
		t.Error("holeTarget should be unpacked after Hole insertion")
	}
	if holeTarget.HasElementAt(10) {
		t.Error("holeTarget[10] should be a hole")
	}
	if el, ok := holeTarget.ElementAt(11); !ok || el.Number() != 10 {
		t.Errorf("holeTarget[11] = (%v, %t), want (10, true)", el, ok)
	}
}

func TestArraySliceAndSpliceAllocs(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "alloc_setup", `
		const ints = [];
		for (let i = 0; i < 200; i++) ints.push(i);
		const nums = [0.5];
		for (let i = 1; i < 200; i++) nums.push(i + 0.5);
		const boxed = [];
		for (let i = 0; i < 200; i++) boxed.push("s" + i);
		({ ints, nums, boxed });
	`)
	if err != nil {
		t.Fatal(err)
	}
	setup := v.Object()
	ints := cx.Get(setup, storage.NamedKey(cx.Intern("ints"))).Object()
	nums := cx.Get(setup, storage.NamedKey(cx.Intern("nums"))).Object()
	boxed := cx.Get(setup, storage.NamedKey(cx.Intern("boxed"))).Object()
	if !ints.Raw().IsPackedInts() || !nums.Raw().IsPackedNums() || boxed.Raw().IsPacked() {
		t.Fatalf("unexpected initial storage: ints=%t nums=%t boxedPacked=%t",
			ints.Raw().IsPackedInts(), nums.Raw().IsPackedNums(), boxed.Raw().IsPacked())
	}

	// CopyElementRange: 1 alloc for lengths 0, 1, MaxInlineObjectValues across all representations.
	for _, tc := range []struct {
		name string
		arr  *storage.Object
	}{
		{"PackedInts", ints},
		{"PackedNums", nums},
		{"Boxed", boxed},
	} {
		for _, n := range []int64{0, 1, storage.MaxInlineObjectValues} {
			var sink *storage.Object
			allocs := testing.AllocsPerRun(50, func() {
				var ok bool
				sink, ok = cx.CopyElementRange(tc.arr, 10, 10+n)
				if !ok {
					t.Fatal("CopyElementRange returned false")
				}
			})
			if sink.Length() != uint32(n) {
				t.Fatalf("%s CopyElementRange len=%d: got %d", tc.name, n, sink.Length())
			}
			if allocs != 1 {
				t.Errorf("%s CopyElementRange len=%d: got %.1f allocs/op, want 1", tc.name, n, allocs)
			}
		}
	}

	// SpliceElements: 1 alloc for small removed arrays (0, 1, MaxInlineObjectValues),
	// and PackedInts stays un-widened on pure deletion and int32 replacement.
	const runs = 20
	for _, tc := range []struct {
		name       string
		makeScript string
		checkKeep  func(*storage.Object) bool
		item       storage.Value
	}{
		{
			name:       "PackedInts",
			makeScript: `(() => { const a = []; for (let i = 0; i < 200; i++) a.push(i); return a; })()`,
			checkKeep:  func(o *storage.Object) bool { return o.Raw().IsPackedInts() },
			item:       storage.Number(99),
		},
		{
			name:       "PackedNums",
			makeScript: `(() => { const a = [0.5]; for (let i = 1; i < 200; i++) a.push(i + 0.5); return a; })()`,
			checkKeep:  func(o *storage.Object) bool { return o.Raw().IsPackedNums() },
			item:       storage.Number(math.Copysign(0, -1)),
		},
		{
			name:       "Boxed",
			makeScript: `(() => { const a = []; for (let i = 0; i < 200; i++) a.push("s" + i); return a; })()`,
			checkKeep:  func(o *storage.Object) bool { return !o.Raw().IsPacked() },
			item:       storage.Undefined,
		},
	} {
		for _, del := range []int64{0, 1, storage.MaxInlineObjectValues} {
			// Pre-build runs+1 fresh arrays so AllocsPerRun measures only SpliceElements itself.
			pool := make([]*storage.Object, runs+1)
			for i := range pool {
				av, err := runScript(cx, "pool", tc.makeScript)
				if err != nil {
					t.Fatal(err)
				}
				pool[i] = av.Object()
			}
			idx := 0
			var sink *storage.Object
			allocs := testing.AllocsPerRun(runs, func() {
				o := pool[idx]
				idx++
				var ok bool
				sink, ok = cx.SpliceElements(o, int64(o.Length()), 10, del, nil)
				if !ok {
					t.Fatal("SpliceElements returned false")
				}
			})
			if sink.Length() != uint32(del) {
				t.Fatalf("%s SpliceElements del=%d: got removed len %d", tc.name, del, sink.Length())
			}
			if allocs != 1 {
				t.Errorf("%s SpliceElements del=%d: got %.1f allocs/op, want 1", tc.name, del, allocs)
			}
			if !tc.checkKeep(pool[runs]) {
				t.Errorf("%s SpliceElements del=%d: storage representation unexpectedly changed", tc.name, del)
			}
		}

		// In-place 1-for-1 replacement keeps length constant and allocates only the removed array.
		av, err := runScript(cx, "repl", tc.makeScript)
		if err != nil {
			t.Fatal(err)
		}
		target := av.Object()
		items := []storage.Value{tc.item}
		var sink *storage.Object
		allocs := testing.AllocsPerRun(50, func() {
			var ok bool
			sink, ok = cx.SpliceElements(target, int64(target.Length()), 10, 1, items)
			if !ok {
				t.Fatal("SpliceElements replace returned false")
			}
		})
		if sink.Length() != 1 {
			t.Fatalf("%s SpliceElements replace: got removed len %d", tc.name, sink.Length())
		}
		if allocs != 1 {
			t.Errorf("%s SpliceElements replace: got %.1f allocs/op, want 1", tc.name, allocs)
		}
		if !tc.checkKeep(target) {
			t.Errorf("%s SpliceElements replace: storage representation unexpectedly changed", tc.name)
		}
	}
}

func TestAppendNumericValuesPreservesPackedInts(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "packed-ints-append", `
		const kept = [];
		for (let i = 0; i < 200; i++) kept.push(i);
		const widenedFloat = [];
		for (let i = 0; i < 200; i++) widenedFloat.push(i);
		const widenedNegZero = [];
		for (let i = 0; i < 200; i++) widenedNegZero.push(i);
		const unpacked = [];
		for (let i = 0; i < 200; i++) unpacked.push(i);

		({ kept, widenedFloat, widenedNegZero, unpacked });
	`)
	if err != nil {
		t.Fatal(err)
	}
	get := func(name wtf8.String) storage.Value {
		return cx.Get(v.Object(), storage.NamedKey(cx.Intern(name)))
	}
	kept := get("kept").Object()
	widenedFloat := get("widenedFloat").Object()
	widenedNegZero := get("widenedNegZero").Object()
	unpacked := get("unpacked").Object()
	for name, o := range map[string]*storage.Object{
		"kept":           kept,
		"widenedFloat":   widenedFloat,
		"widenedNegZero": widenedNegZero,
		"unpacked":       unpacked,
	} {
		if !o.Raw().IsPackedInts() {
			t.Fatalf("%s: precondition failed, expected PackedInts", name)
		}
	}

	// Multi-arg push invokes AppendElements -> appendNumericValues.
	intVals := []storage.Value{
		storage.Number(200),
		storage.Number(201),
		storage.Number(202),
		storage.Number(-5),
		storage.Number(math.MaxInt32),
		storage.Number(math.MinInt32),
	}
	if n, ok := cx.AppendElements(kept, intVals); !ok || n != 206 {
		t.Fatalf("AppendElements(kept, intVals) = (%d, %t), want (206, true)", n, ok)
	}
	for i := range 40 {
		batch := []storage.Value{
			storage.Number(float64(i)),
			storage.Number(float64(i + 1)),
			storage.Number(float64(i + 2)),
			storage.Number(float64(i + 3)),
			storage.Number(float64(i + 4)),
		}
		if _, ok := cx.AppendElements(kept, batch); !ok {
			t.Fatalf("AppendElements(kept, batch %d) returned false", i)
		}
	}
	if !kept.Raw().IsPackedInts() {
		t.Errorf("kept: expected PackedInts after int32 appends, got PackedNums=%t", kept.Raw().IsPackedNums())
	}
	if kept.Length() != 200+6+40*5 {
		t.Errorf("kept.length = %d, want %d", kept.Length(), 200+6+40*5)
	}
	if got := kept.Raw().Int(int(kept.Length()) - 1); got != 43 {
		t.Errorf("kept[last] = %d, want 43", got)
	}

	if n, ok := cx.AppendElements(widenedFloat, []storage.Value{storage.Number(1), storage.Number(2.5), storage.Number(3)}); !ok || n != 203 {
		t.Fatalf("AppendElements(widenedFloat) = (%d, %t), want (203, true)", n, ok)
	}
	if !widenedFloat.Raw().IsPackedNums() || widenedFloat.Raw().IsPackedInts() {
		t.Errorf("widenedFloat: expected PackedNums, got PackedNums=%t PackedInts=%t",
			widenedFloat.Raw().IsPackedNums(), widenedFloat.Raw().IsPackedInts())
	}
	if got := widenedFloat.Raw().Nums()[201]; got != 2.5 {
		t.Errorf("widenedFloat[201] = %v, want 2.5", got)
	}

	negZero := math.Copysign(0, -1)
	if n, ok := cx.AppendElements(widenedNegZero, []storage.Value{storage.Number(1), storage.Number(negZero), storage.Number(3)}); !ok || n != 203 {
		t.Fatalf("AppendElements(widenedNegZero) = (%d, %t), want (203, true)", n, ok)
	}
	if !widenedNegZero.Raw().IsPackedNums() || widenedNegZero.Raw().IsPackedInts() {
		t.Errorf("widenedNegZero: expected PackedNums, got PackedNums=%t PackedInts=%t",
			widenedNegZero.Raw().IsPackedNums(), widenedNegZero.Raw().IsPackedInts())
	}
	if got := widenedNegZero.Raw().Nums()[201]; got != 0 || !math.Signbit(got) {
		t.Errorf("widenedNegZero[201] = %v (signbit=%t), want -0", got, math.Signbit(got))
	}

	if n, ok := cx.AppendElements(unpacked, []storage.Value{storage.Number(1), {O: cx.Intern("x")}, storage.Number(3)}); !ok || n != 203 {
		t.Fatalf("AppendElements(unpacked) = (%d, %t), want (203, true)", n, ok)
	}
	if unpacked.Raw().IsPacked() {
		t.Error("unpacked: expected boxed storage after appending string")
	}
	if got, ok := unpacked.ElementAt(201); !ok || got.Str() != "x" {
		t.Errorf("unpacked[201] = (%q, %t), want (\"x\", true)", got.Str(), ok)
	}
}

func TestIterNextPairPackedNumericArrays(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "iter-next-pair-packed", `
		// Literal numeric pairs (NewArrayOfConstants -> PackedNums).
		let litSum = 0;
		for (const [a, b] of [[1, 2], [3, 4], [5.5, 6.5]]) {
			litSum += a * 10 + b;
		}

		// Explicitly PackedInts and PackedNums pair elements.
		const intPair = [];
		for (let i = 0; i < 200; i++) intPair.push(i + 10);
		const numPair = [];
		for (let i = 0; i < 20; i++) numPair.push(i + 0.5);
		const negZeroPair = [];
		for (let i = 0; i < 20; i++) negZeroPair.push(i === 0 ? -0 : i);

		const pairs = [intPair, numPair, negZeroPair, [7, 8], ["k", "v"], [99]];
		const out = [];
		for (const [a, b] of pairs) {
			out.push([a, b]);
		}

		({
			intPair,
			numPair,
			litSum,
			out0a: out[0][0], out0b: out[0][1],
			out1a: out[1][0], out1b: out[1][1],
			out2NegZero: Object.is(out[2][0], -0), out2b: out[2][1],
			out3a: out[3][0], out3b: out[3][1],
			out4a: out[4][0], out4b: out[4][1],
			out5a: out[5][0], out5bUndef: out[5][1] === undefined,
		});
	`)
	if err != nil {
		t.Fatal(err)
	}
	get := func(name wtf8.String) storage.Value {
		return cx.Get(v.Object(), storage.NamedKey(cx.Intern(name)))
	}
	if !get("intPair").Object().Raw().IsPackedInts() {
		t.Fatal("intPair is not PackedInts")
	}
	if !get("numPair").Object().Raw().IsPackedNums() {
		t.Fatal("numPair is not PackedNums")
	}
	if got := get("litSum").N; got != 107.5 {
		t.Errorf("litSum = %v, want 107.5", got)
	}
	if get("out0a").N != 10 || get("out0b").N != 11 {
		t.Errorf("intPair destructuring = (%v, %v), want (10, 11)", get("out0a").N, get("out0b").N)
	}
	if get("out1a").N != 0.5 || get("out1b").N != 1.5 {
		t.Errorf("numPair destructuring = (%v, %v), want (0.5, 1.5)", get("out1a").N, get("out1b").N)
	}
	if !storage.ToBoolean(get("out2NegZero")) || get("out2b").N != 1 {
		t.Errorf("negZeroPair destructuring = (isNegZero=%v, %v), want (true, 1)", storage.ToBoolean(get("out2NegZero")), get("out2b").N)
	}
	if get("out3a").N != 7 || get("out3b").N != 8 {
		t.Errorf("literal pair destructuring = (%v, %v), want (7, 8)", get("out3a").N, get("out3b").N)
	}
	if get("out4a").Str() != "k" || get("out4b").Str() != "v" {
		t.Errorf("boxed pair destructuring = (%q, %q), want (k, v)", get("out4a").Str(), get("out4b").Str())
	}
	if get("out5a").N != 99 || !storage.ToBoolean(get("out5bUndef")) {
		t.Errorf("short pair destructuring = (%v, undef=%v), want (99, true)", get("out5a").N, storage.ToBoolean(get("out5bUndef")))
	}

	// Modified Array.prototype[Symbol.iterator] must bypass the fast path.
	cx2 := newTestContext(t)
	v2, err := runScript(cx2, "iter-next-pair-modified-proto", `
		const origIter = Array.prototype[Symbol.iterator];
		let customCalls = 0;
		const pairs = [[1, 2], [3, 4]];
		Array.prototype[Symbol.iterator] = function () {
			customCalls++;
			if (this === pairs) {
				return origIter.call(this);
			}
			let idx = 0;
			const self = this;
			return {
				next() {
					if (idx < self.length) {
						return { value: self[idx++] * 100, done: false };
					}
					return { value: undefined, done: true };
				}
			};
		};
		let sum = 0;
		for (const [a, b] of pairs) {
			sum += a + b;
		}
		({ sum, customCalls });
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got := cx2.Get(v2.Object(), storage.NamedKey(cx2.Intern("sum"))).N; got != 1000 {
		t.Errorf("modified Array.prototype sum = %v, want 1000", got)
	}
	if got := cx2.Get(v2.Object(), storage.NamedKey(cx2.Intern("customCalls"))).N; got != 3 {
		t.Errorf("modified Array.prototype customCalls = %v, want 3", got)
	}
}
