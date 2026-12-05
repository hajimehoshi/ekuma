// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestUpvalHoistingRuntimeEdgeCases(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "upval_hoist_runtime", `
		const results = [];

		// 1. Direct mutation inside loop.
		(function() {
			var n = 5;
			var sum = 0;
			for (var i = 0; i < n; i++) {
				sum += i;
				if (i === 2) n = 3;
			}
			results.push(sum); // 0 + 1 + 2 = 3
		})();

		// 2. Getter side effect mutating mutable upvalue.
		(function() {
			var n = 5;
			var setter = function() { n = 2; };
			var obj = { get x() { setter(); return 10; } };
			var sum = 0;
			for (var i = 0; i < n; i++) {
				sum += obj.x;
			}
			results.push(sum); // 10 + 10 = 20
		})();

		// 3. Nested closure called inside loop mutating upvalue.
		(function() {
			var n = 5;
			function bump() { n = 2; }
			var sum = 0;
			for (var i = 0; i < n; i++) {
				sum += 1;
				bump();
			}
			results.push(sum); // 2
		})();

		// 4. ByValue upvalue in loop with calls and member access.
		(function() {
			const factor = 3;
			const arr = [1, 2, 3, 4];
			function id(x) { return x; }
			let sum = 0;
			for (let i = 0; i < arr.length; i++) {
				sum += id(arr[i]) * factor;
			}
			results.push(sum); // 30
		})();

		// 5. TDZ upvalue not read when loop runs 0 times.
		(function() {
			function run(m) {
				let s = 0;
				for (let i = 0; i < m; i++) {
					s += tdzVal;
				}
				return s;
			}
			results.push(run(0)); // 0, must not throw
			let threw = false;
			try {
				run(1);
			} catch (e) {
				threw = e instanceof ReferenceError;
			}
			results.push(threw); // true
			let tdzVal = 7;
			results.push(run(2)); // 14
		})();

		// 6. Exception thrown inside loop with hoisted upvalue.
		(function() {
			const limit = 5;
			let count = 0;
			try {
				for (let i = 0; i < limit; i++) {
					count++;
					if (i === 2) throw new Error("stop");
				}
			} catch (e) {
				results.push(count); // 3
			}
		})();

		// 7. Inner block shadowing hoisted upvalue name.
		(function() {
			const x = 4;
			let sum = 0;
			for (let i = 0; i < x; i++) {
				{
					let x = 10;
					sum += x;
				}
				sum += x;
			}
			results.push(sum); // 4 * 14 = 56
		})();

		// 8. OpInc + OpGetUpval + OpLoopLt/Le loop tail exit.
		(function() {
			var limit = 4;
			var obj = { get v() { return 1; } };
			var s1 = 0;
			for (var i = 0; i < limit; i++) {
				s1 += obj.v;
			}
			var s2 = 0;
			for (var j = 0; j <= limit; j++) {
				s2 += obj.v;
			}
			results.push(s1, i, s2, j); // 4, 4, 5, 5
		})();

		// 9. Mutable upvalue mutated via valueOf() in call-free/member-free loop.
		(function() {
			var n = 5;
			var box = { valueOf() { n = 2; return 10; } };
			function inner() {
				var sum = 0;
				for (var i = 0; i < n; i++) {
					sum += box;
				}
				return sum;
			}
			results.push(inner()); // 20
		})();

		// 10. Mutable upvalue mutated via destructuring getter in call-free/member-free loop.
		(function() {
			var n = 5;
			var obj = { get a() { n = 2; return 3; } };
			function inner() {
				var sum = 0;
				for (var i = 0; i < n; i++) {
					let { a } = obj;
					sum += a;
				}
				return sum;
			}
			results.push(inner()); // 6
		})();

		// 11. Mutable upvalue mutated via [Symbol.hasInstance] in call-free/member-free loop.
		(function() {
			var n = 5;
			var C = { [Symbol.hasInstance]() { n = 2; return true; } };
			var x = {};
			function inner() {
				var count = 0;
				for (var i = 0; i < n; i++) {
					if (x instanceof C) count++;
				}
				return count;
			}
			results.push(inner()); // 2
		})();

		results.join(",");
	`)
	if err != nil {
		t.Fatal(err)
	}
	want := "3,20,2,30,0,true,14,3,56,4,4,5,5,20,6,2"
	if got := string(cx.ToString(v)); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFusedSubMulSubAndAddGetIndex(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "fused_ops", `
		const out = [];

		// 1. Compound -= on PackedNums, PackedInts, boxed, and constant RHS.
		const pnums = new Array(20);
		for (let i = 0; i < 20; i++) pnums[i] = i + 0.5;
		for (let i = 0; i < 20; i++) {
			pnums[i] -= 0.5;
			pnums[i] -= i;
		}
		pnums[0] -= 1;
		out.push(pnums[0], pnums[19]); // -1, 0

		const pints = [];
		for (let i = 0; i < 150; i++) pints.push(i);
		pints[10] -= 3;
		pints[11] -= 4.5; // widens PackedInts -> PackedNums
		out.push(pints[10], pints[11]); // 7, 6.5

		const boxed = ["10", 20, 30];
		boxed[0] -= 3;
		boxed[1] -= 5;
		out.push(boxed[0], boxed[1]); // 7, 15

		// 2. OpMulSub (a - b * c) and OpMulSub + OpSetIndex.
		const dst = new Array(20);
		for (let i = 0; i < 20; i++) dst[i] = 0;
		function mulSubScalar(a, b, c) { return a - b * c; }
		for (let i = 0; i < 20; i++) {
			dst[i] = 100.5 - i * 2.5;
		}
		out.push(mulSubScalar(10, 2, 3), dst[0], dst[10]); // 4, 100.5, 75.5
		// BigInt64 OpMulSub.
		out.push((100n - 3n * 7n).toString()); // "79"
		// Non-number fallback.
		out.push(mulSubScalar("20", "3", "4")); // 8

		// 3. OpAdd + OpGetIndex.
		function sumOffset(arr, off) {
			let s = 0;
			for (let i = 0; i < 10; i++) {
				s += arr[i + off];
			}
			return s;
		}
		const a2 = new Array(20);
		for (let i = 0; i < 20; i++) a2[i] = i * 1.5;
		out.push(sumOffset(a2, 5)); // sum(5..14)*1.5 = 95*1.5 = 142.5
		// Out-of-bounds and non-integer fallback.
		out.push(a2[10 + 100] === undefined, a2[1 + 0.5] === undefined);

		out.join(",");
	`)
	if err != nil {
		t.Fatal(err)
	}
	want := "-1,0,7,6.5,7,15,4,100.5,75.5,79,8,142.5,true,true"
	if got := string(cx.ToString(v)); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLargeNumericArrayPresizedNoCompact(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "large_array_init", `
		const a = new Array(16900);
		for (let i = 0; i < 16900; i++) {
			a[i] = 0;
		}
		for (let i = 0; i < 16900; i++) {
			a[i] += 0.5;
		}
		a;
	`)
	if err != nil {
		t.Fatal(err)
	}
	o := v.Object()
	if !o.Raw().IsPackedNums() || o.Raw().IsPackedInts() {
		t.Fatalf("IsPackedNums=%t IsPackedInts=%t, want (true, false)", o.Raw().IsPackedNums(), o.Raw().IsPackedInts())
	}
	if o.Raw().NumCount() != 16900 {
		t.Fatalf("NumCount = %d, want 16900", o.Raw().NumCount())
	}
	if got := o.Raw().Nums()[16899]; got != 0.5 {
		t.Fatalf("a[16899] = %v, want 0.5", got)
	}
	_ = storage.MaxPresizedElems
}
