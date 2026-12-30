// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma"
	"github.com/hajimehoshi/ekuma/internal/limits"
)

func TestStringLengthLimitThrowsRangeError(t *testing.T) {
	var vm ekuma.VM

	prev := limits.SetStringLength(16)
	defer limits.SetStringLength(prev)

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "String.fromCharCode long ASCII",
			src:  `String.fromCharCode(65,65,65,65,65,65,65,65,65,65,65,65,65,65,65,65,65)`,
		},
		{
			name: "String.fromCharCode short multi-byte",
			src:  `String.fromCharCode(0x3042, 0x3042, 0x3042, 0x3042, 0x3042, 0x3042)`,
		},
		{
			name: "String.fromCodePoint long ASCII",
			src:  `String.fromCodePoint(65,65,65,65,65,65,65,65,65,65,65,65,65,65,65,65,65)`,
		},
		{
			name: "String.fromCodePoint short 4-byte",
			src:  `String.fromCodePoint(0x1f600, 0x1f600, 0x1f600, 0x1f600, 0x1f600)`,
		},
		{
			name: "JSON.stringify",
			src:  `JSON.stringify(["aaaaaa", "bbbbbb", "cccccc"])`,
		},
		{
			name: "Array.prototype.join",
			src:  `["aaaaaa", "bbbbbb", "cccccc"].join("-")`,
		},
		{
			name: "RegExp replace global",
			src:  `"aaaa".replace(/a/g, "bbbbbb")`,
		},
		{
			name: "RegExp replace string",
			src:  `"aaaa".replace("a", "bbbbbbbbbbbbbb")`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := `(function() {
				try {
					` + tc.src + `;
					return "no-throw";
				} catch (e) {
					return e instanceof RangeError ? "RangeError" : String(e);
				}
			})()`
			v, err := runScript(t.Context(), &vm, tc.name+".js", wrapped)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := v.String(); got != "RangeError" {
				t.Errorf("got %q, want %q", got, "RangeError")
			}
		})
	}

	// Verify the VM remains usable after RangeError throws under a shrunk limit.
	v, err := runScript(t.Context(), &vm, "recovery.js", `String.fromCharCode(65, 66, 67)`)
	if err != nil {
		t.Fatalf("VM unusable after RangeError: %v", err)
	}
	if got := v.String(); got != "ABC" {
		t.Errorf("got %q, want %q", got, "ABC")
	}
}

func TestStringLengthSubShortLimit(t *testing.T) {
	t.Run("limit 2", func(t *testing.T) {
		var vm ekuma.VM

		prev := limits.SetStringLength(2)
		defer limits.SetStringLength(prev)

		// Dense array for-in (execFast OpForInNext) yields "0".."99" and throws RangeError at 100.
		v, err := runScript(t.Context(), &vm, "forin-dense.js", `(function() {
			const a = new Array(105);
			for (let i = 0; i < 105; i++) a[i] = i;
			let count = 0;
			let last = "";
			try {
				for (const k in a) {
					count++;
					last = k;
				}
				return "no-throw";
			} catch (e) {
				if (!(e instanceof RangeError)) return "bad-err";
				return count === 100 && last === "99" ? "ok" : "bad-count";
			}
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("dense for-in: got %q, want %q", got, "ok")
		}

		// Object.keys (indexString) throws RangeError at index 100.
		v, err = runScript(t.Context(), &vm, "object-keys.js", `(function() {
			const a = new Array(105);
			for (let i = 0; i < 105; i++) a[i] = i;
			try {
				Object.keys(a);
				return "no-throw";
			} catch (e) {
				return e instanceof RangeError ? "ok" : "bad-err";
			}
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("Object.keys: got %q, want %q", got, "ok")
		}

		// Slow for-in via indexString throws RangeError at index 100.
		v, err = runScript(t.Context(), &vm, "forin-slow.js", `(function() {
			const obj = {};
			for (let i = 0; i < 105; i++) obj[i] = i;
			let count = 0;
			let last = "";
			try {
				for (const k in obj) {
					count++;
					last = k;
				}
				return "no-throw";
			} catch (e) {
				if (!(e instanceof RangeError)) return "bad-err";
				return count === 100 && last === "99" ? "ok" : "bad-count";
			}
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("slow for-in: got %q, want %q", got, "ok")
		}

		// Short-string trim enforces limits.StringLength().
		v, err = runScript(t.Context(), &vm, "trim-short.js", `(function() {
			if ("  ab  ".trim() !== "ab") return "bad-fit";
			try {
				"  abc  ".trim();
				return "no-throw";
			} catch (e) {
				return e instanceof RangeError ? "ok" : "bad-err";
			}
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("trim short string: got %q, want %q", got, "ok")
		}

		// 1-arg String.fromCharCode throws RangeError both cold and in a hot loop.
		v, err = runScript(t.Context(), &vm, "fromcharcode-1arg.js", `(function() {
			try {
				String.fromCharCode(0x3042);
				return "no-throw-cold";
			} catch (e) {
				if (!(e instanceof RangeError)) return "bad-err";
			}
			for (let i = 0; i < 100; i++) {
				try {
					String.fromCharCode(0x3042);
					return "no-throw-hot";
				} catch (e) {
					if (!(e instanceof RangeError)) return "bad-hot";
				}
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("1-arg String.fromCharCode: got %q, want %q", got, "ok")
		}

		// Existing-string read/slice/iteration operations on literals longer than the shrunk limit succeed.
		v, err = runScript(t.Context(), &vm, "existing-string-reads.js", `(function() {
			if ("あ"[0] !== "あ") return "index";
			if ("あ".charAt(0) !== "あ") return "charAt";
			if ("あ".at(0) !== "あ") return "at";
			if ("abcdef".slice(0, 4) !== "abcd") return "slice";
			const chars = Array.from("あ");
			if (chars.length !== 1 || chars[0] !== "あ") return "iter";
			const parts = "a,b,c".split(",");
			if (parts.length !== 3 || parts[0] !== "a" || parts[2] !== "c") return "split";
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("existing-string reads: got %q, want %q", got, "ok")
		}
	})

	t.Run("limit 3 execQuiet for-in catch", func(t *testing.T) {
		var vm ekuma.VM

		prev := limits.SetStringLength(3)
		defer limits.SetStringLength(prev)

		// Non-fast array (extra property forces *forIn in execQuiet) reaching index >= 1000
		// throws RangeError at the right PC inside try/catch and leaves the VM usable.
		v, err := runScript(t.Context(), &vm, "forin-quiet-catch.js", `(function() {
			const obj = {};
			for (let i = 0; i <= 1024; i++) obj[i] = i;
			let count = 0;
			let last = "";
			try {
				for (const k in obj) {
					count++;
					last = k;
				}
				return "no-throw";
			} catch (e) {
				if (!(e instanceof RangeError)) return "bad-err";
				return count === 1000 && last === "999" ? "ok" : "bad-count";
			}
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("execQuiet for-in catch (1000): got %q, want %q", got, "ok")
		}

		// Sparse object with index 1024 (newIndexString) throws RangeError cleanly inside try/catch.
		v, err = runScript(t.Context(), &vm, "forin-quiet-1024.js", `(function() {
			const obj = {};
			obj[0] = 1;
			obj[1024] = 2;
			let seen = 0;
			try {
				for (const k in obj) {
					seen++;
				}
				return "no-throw";
			} catch (e) {
				if (!(e instanceof RangeError)) return "bad-err";
				return seen === 1 ? "ok" : "bad-seen";
			}
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("execQuiet for-in catch (1024): got %q, want %q", got, "ok")
		}

		// Verify the VM remains usable after catching RangeError in execQuiet.
		v, err = runScript(t.Context(), &vm, "recovery-quiet.js", `String.fromCharCode(65, 66, 67)`)
		if err != nil {
			t.Fatalf("VM unusable after execQuiet RangeError: %v", err)
		}
		if got := v.String(); got != "ABC" {
			t.Errorf("recovery: got %q, want %q", got, "ABC")
		}
	})
}

func TestSymbolDiagnosticKeyNearStringLimit(t *testing.T) {
	var vm ekuma.VM

	prev := limits.SetStringLength(32)
	defer limits.SetStringLength(prev)

	v, err := runScript(t.Context(), &vm, "symbol-diagnostic-limit.js", `(function() {
		const sym = Symbol("a".repeat(28));
		const checks = [
			() => {
				const o = {};
				o[sym] = 1;
				o[sym]();
			},
			() => +sym,
			() => {
				const o = Object.preventExtensions({});
				Object.defineProperty(o, sym, { value: 1 });
			},
			() => {
				"use strict";
				const o = {};
				Object.defineProperty(o, sym, { value: 1, writable: false });
				o[sym] = 2;
			},
			() => {
				const target = {};
				Object.defineProperty(target, sym, { value: 1, writable: false, configurable: false });
				const p = new Proxy(target, { get() { return 2; } });
				return p[sym];
			},
		];
		for (let i = 0; i < checks.length; i++) {
			try {
				checks[i]();
				return "no-throw-" + i;
			} catch (e) {
				if (!(e instanceof TypeError)) {
					return "bad-err-" + i + ":" + e.name;
				}
			}
		}
		return "ok";
	})()`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := v.String(); got != "ok" {
		t.Errorf("symbol diagnostic near limit: got %q, want %q", got, "ok")
	}
}

func TestDynamicStringLengthConsistency(t *testing.T) {
	t.Run("PadZeroLimitStepOrder", func(t *testing.T) {
		var vm ekuma.VM

		prev := limits.SetStringLength(0)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "pad-zero-limit.js", `(function() {
			if ("".padStart(5, "") !== "") return "padStart-empty";
			if ("".padEnd(5, "") !== "") return "padEnd-empty";
			try {
				"".padStart(5, { toString() { throw new TypeError("boom"); } });
				return "padStart-no-throw";
			} catch (e) {
				if (!(e instanceof TypeError)) return "padStart-err:" + e.name;
			}
			try {
				"".padStart(5);
				return "padStart-default-no-throw";
			} catch (e) {
				if (!(e instanceof RangeError)) return "padStart-default-err:" + e.name;
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("pad zero limit: got %q, want %q", got, "ok")
		}
	})

	t.Run("PreAllocatedRegExpSplitAndCase", func(t *testing.T) {
		var vm ekuma.VM

		if _, err := runScript(t.Context(), &vm, "setup-preallocated.js", `
			var preLong = "abcdefghij";
			var preLongSurr = "abcdefgh\uD800j";
			var preNonASCII = "12345あ";
			var preNonASCIIChange = "abあ";
			var preNonASCIIExpand = "\u00DF\u00DF\u00DF";
		`); err != nil {
			t.Fatalf("setup failed: %v", err)
		}

		prev := limits.SetStringLength(4)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "preallocated-ops.js", `(function() {
			const re = new RegExp(preLong);
			const m = re.exec(preLong);
			if (!m || m[0] !== preLong) return "regexp-literal";

			const s1 = preLong.split("x");
			if (s1.length !== 1 || s1[0] !== preLong) return "split-str";
			const s2 = preLongSurr.split("x");
			if (s2.length !== 1 || s2[0] !== preLongSurr) return "split-surr";
			const s3 = preLong.split(/x/);
			if (s3.length !== 1 || s3[0] !== preLong) return "split-re";
			const s4 = preLong.split("d");
			if (s4.length !== 2 || s4[0] !== "abc" || s4[1] !== "efghij") return "split-match";

			if (preNonASCII.toUpperCase() !== preNonASCII) return "upper-unchanged";
			if (preNonASCII.toLowerCase() !== preNonASCII) return "lower-unchanged";

			try {
				preNonASCIIChange.toUpperCase();
				return "upper-change-no-throw";
			} catch (e) {
				if (!(e instanceof RangeError)) return "upper-change-err:" + e.name;
			}
			try {
				preNonASCIIExpand.toUpperCase();
				return "upper-expand-no-throw";
			} catch (e) {
				if (!(e instanceof RangeError)) return "upper-expand-err:" + e.name;
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("preallocated ops: got %q, want %q", got, "ok")
		}
	})
}

func TestUncachedSmallStringSlicePolling(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setup    string
		sliceLen int
	}{
		{
			name:     "ASCII",
			setup:    `const base = "a".repeat(200000);`,
			sliceLen: 60000,
		},
		{
			name:     "NonASCII",
			setup:    `const base = "あ".repeat(70000);`,
			sliceLen: 20000,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			var vm ekuma.VM
			if err := vm.Global().Set(ctx, "cancelNow", vm.FuncOf("cancelNow", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
				cancel()
				return nil, nil
			})); err != nil {
				t.Fatalf("Global().Set: %v", err)
			}

			var b strings.Builder
			b.WriteString(tc.setup)
			b.WriteString("\nconst arr = [];\n")
			fmt.Fprintf(&b, "for (let i = 0; i < 200; i++) arr.push(base.slice(i, i + %d));\n", tc.sliceLen)
			b.WriteString("cancelNow();\n")
			for i := range 200 {
				fmt.Fprintf(&b, "arr[%d][0];\n", i)
			}

			_, err := runScript(ctx, &vm, "uncached-slice-poll.js", b.String())
			if !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want context.Canceled", err)
			}
		})
	}
}

func TestBoundedValidateBoundaries(t *testing.T) {
	var vm ekuma.VM
	v, err := runScript(t.Context(), &vm, "bounded-boundaries.js", `(function() {
		const hangul = "가".repeat(16384);
		if (!hangul.isWellFormed()) return "hangul-wellformed";
		if (hangul.replace("x", "y") !== hangul) return "hangul-replace";

		const ascii64k = "a".repeat(65535) + "b";
		const m1 = /b/.exec(ascii64k);
		if (!m1 || m1.index !== 65535) return "regexp-64k-ascii";

		const hangul64k = "가".repeat(21845);
		const m2 = /x/.exec(hangul64k);
		if (m2 !== null) return "regexp-64k-hangul";
		if (hangul64k.replace(/x/, "y") !== hangul64k) return "replace-64k-hangul";

		const b64 = "AAAA".repeat(16384);
		const bytes = Uint8Array.fromBase64(b64);
		if (bytes.length !== 49152) return "fromBase64-64k";

		return "ok";
	})()`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := v.String(); got != "ok" {
		t.Errorf("bounded boundaries: got %q, want %q", got, "ok")
	}
}

func TestStringConcatApplyLengthLimitAndEmptyParity(t *testing.T) {
	t.Run("concat apply exceeds limit across size classes", func(t *testing.T) {
		var vm ekuma.VM

		// Pre-build strings larger than the shrunk limit before reducing limits.StringLength().
		if _, err := runScript(t.Context(), &vm, "setup.js", `
			var long300 = "a".repeat(300);
			var tail = "aaaaaaaa";
			for (let i = 0; i < 6; i++) {
				tail += "bb";
			}
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(16)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "concat-apply-limit.js", `(function() {
			function mustThrowRange(fn, label) {
				try {
					fn();
					return "no-throw:" + label;
				} catch (e) {
					return e instanceof RangeError ? "" : "bad-err:" + label + ":" + String(e);
				}
			}
			const cases = [
				["short", () => String.prototype.concat.apply("12345678", ["12345678", "9"])],
				["inline", () => String.prototype.concat.apply("aaaaaaaaaa", ["bbbbbbbbbb"])],
				["builder", () => String.prototype.concat.apply("aaaaaaaaaa", [long300])],
				["tail", () => String.prototype.concat.apply(tail, ["x"])],
			];
			for (const [label, fn] of cases) {
				// Exercise both cold (exec) and hot (execQuiet) paths.
				for (let i = 0; i < 8; i++) {
					const r = mustThrowRange(fn, label + "#" + i);
					if (r) return r;
				}
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("existing string longer than shrunk limit with empty operands", func(t *testing.T) {
		var vm ekuma.VM

		if _, err := runScript(t.Context(), &vm, "setup-empty.js", `
			var s20 = "a".repeat(20);
			var s300 = "b".repeat(300);
			var sNonASCII = "あ".repeat(10);
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(16)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "concat-empty-parity.js", `(function() {
			function check(s, name) {
				for (let i = 0; i < 8; i++) {
					if (s.concat() !== s) return name + ":concat()";
					if (s.concat("") !== s) return name + ":concat('')";
					if (s.concat("", "") !== s) return name + ":concat('','')";
					if ("".concat(s) !== s) return name + ":''.concat(s)";
					if ("".concat(s, "") !== s) return name + ":''.concat(s,'')";
					if (String.prototype.concat.apply(s, []) !== s) return name + ":apply([])";
					if (String.prototype.concat.apply(s, [""]) !== s) return name + ":apply([''])";
					if (String.prototype.concat.apply(s, ["", ""]) !== s) return name + ":apply(['',''])";
					if (String.prototype.concat.apply("", [s]) !== s) return name + ":apply('',[s])";
					if (String.prototype.concat.apply("", [s, ""]) !== s) return name + ":apply('',[s,''])";
					if (s + "" !== s) return name + ":s+''";
					if ("" + s !== s) return name + ":''+s";
					if (s + "" + "" !== s) return name + ":s+''+''";
					if ("" + s + "" !== s) return name + ":''+s+''";
					if (`+"`${s}`"+` !== s) return name + ":template";

					const mustThrow = [
						() => s.concat("a"),
						() => s.concat("", "a"),
						() => "".concat(s, "a"),
						() => String.prototype.concat.apply(s, ["a"]),
						() => String.prototype.concat.apply(s, ["", "a"]),
						() => s + "a",
						() => s + "" + "a",
						() => `+"`${s}a`"+`,
					];
					for (let j = 0; j < mustThrow.length; j++) {
						try {
							mustThrow[j]();
							return name + ":no-throw#" + j;
						} catch (e) {
							if (!(e instanceof RangeError)) return name + ":bad-err#" + j;
						}
					}
				}
				return "";
			}
			return check(s20, "s20") || check(s300, "s300") || check(sNonASCII, "sNonASCII") || "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})
}

func TestDateStringInvalidUTF8TimeZoneUnderTightLimit(t *testing.T) {
	var vm ekuma.VM
	// Eight consecutive invalid UTF-8 bytes collapse to one 3-byte U+FFFD on repair.
	vm.SetTimeZone(time.FixedZone("\xff\xff\xff\xff\xff\xff\xff\xff", 0))

	fullDate, err := runScript(t.Context(), &vm, "date-full.js", `new Date(0).toString()`)
	if err != nil {
		t.Fatalf("toString baseline: %v", err)
	}
	fullTime, err := runScript(t.Context(), &vm, "time-full.js", `new Date(0).toTimeString()`)
	if err != nil {
		t.Fatalf("toTimeString baseline: %v", err)
	}

	for _, tc := range []struct {
		name string
		expr string
		want string
	}{
		{
			name: "toString",
			expr: `new Date(0).toString()`,
			want: fullDate.String(),
		},
		{
			name: "toTimeString",
			expr: `new Date(0).toTimeString()`,
			want: fullTime.String(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Exact repaired byte length is strictly less than the unrepaired raw length.
			prev := limits.SetStringLength(len(tc.want))
			defer limits.SetStringLength(prev)

			v, err := runScript(t.Context(), &vm, tc.name+".js", tc.expr)
			if err != nil {
				t.Fatalf("%s failed at exact repaired length %d: %v", tc.name, len(tc.want), err)
			}
			if got := v.String(); got != tc.want {
				t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
			}

			limits.SetStringLength(len(tc.want) - 1)
			v, err = runScript(t.Context(), &vm, tc.name+"-overflow.js", `(() => {
				try {
					`+tc.expr+`;
					return "no-throw";
				} catch (e) {
					return e instanceof RangeError ? "RangeError" : String(e);
				}
			})()`)
			if err != nil {
				t.Fatalf("%s overflow: %v", tc.name, err)
			}
			if got := v.String(); got != "RangeError" {
				t.Errorf("%s at limit-1 = %q, want RangeError", tc.name, got)
			}
		})
	}
}

func TestDiagnosticDisplayUnderShrunkStringLength(t *testing.T) {
	var vm ekuma.VM
	if _, err := runScript(t.Context(), &vm, "setup-diag.js", `
		var longBad = "x".repeat(40);
		var longBadCal = "bad_cal_".repeat(6);
		var longBadVar = "abc_".repeat(10);
		var longNonASCII = "é".repeat(20);
	`); err != nil {
		t.Fatalf("setup: %v", err)
	}

	prev := limits.SetStringLength(16)
	defer limits.SetStringLength(prev)

	v, err := runScript(t.Context(), &vm, "diag-shrunk.js", `(() => {
		const cases = [
			["temporal-option", () => Temporal.PlainDate.from({ year: 2020, month: 1, day: 1 }, { overflow: longBad })],
			["temporal-unit", () => Temporal.PlainDate.from("2020-01-01").since("2020-01-02", { largestUnit: longBad })],
			["temporal-calendar", () => Temporal.PlainDate.from({ year: 2020, month: 1, day: 1, calendar: longBadCal })],
			["dtf-type-option", () => new Intl.DateTimeFormat("en", { calendar: longBad })],
			["nf-currency", () => new Intl.NumberFormat("en", { style: "currency", currency: longBad })],
			["nf-unit", () => new Intl.NumberFormat("en", { style: "unit", unit: longBad })],
			["locale-tag", () => new Intl.Locale(longBad)],
			["locale-subtag", () => new Intl.Locale("en", { language: longBad })],
			["locale-variants-nonascii", () => new Intl.Locale("en", { variants: longNonASCII })],
			["locale-variants-invalid", () => new Intl.Locale("en", { variants: longBadVar })],
			["locale-type-option", () => new Intl.Locale("en", { calendar: longBad })],
		];
		for (const [label, fn] of cases) {
			try {
				fn();
				return "no-throw:" + label;
			} catch (e) {
				if (!(e instanceof RangeError)) {
					return "bad-type:" + label + ":" + e.name;
				}
				if (e.message === "invalid string length") {
					return "masked:" + label;
				}
			}
		}
		return "ok";
	})()`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := v.String(); got != "ok" {
		t.Errorf("got %q, want %q", got, "ok")
	}
}

func TestExistingStringOperationsUnderShrunkStringLength(t *testing.T) {
	var vm ekuma.VM
	if _, err := runScript(t.Context(), &vm, "setup-existing.js", `
		var longPat = "a".repeat(30);
		var re = new RegExp(longPat, "g");
		var segStr = "hello world ".repeat(4);
		var largeSegStr = "hello world ".repeat(400);
		var repStr = "b".repeat(24);
	`); err != nil {
		t.Fatalf("setup: %v", err)
	}

	prev := limits.SetStringLength(16)
	defer limits.SetStringLength(prev)

	v, err := runScript(t.Context(), &vm, "existing-shrunk.js", `(() => {
		// F-19: RegExp constructor and compile from existing RegExp.
		const re2 = new RegExp(re);
		if (!re2.test(longPat)) return "regexp-clone-test";
		const re3 = new RegExp(re, "i");
		if (!re3.test(longPat)) return "regexp-clone-flags-test";
		const target = /x/;
		target.compile(re);
		if (!target.test(longPat)) return "regexp-compile-test";

		// F-20: Intl.Segmenter on existing small and large strings.
		const seg = new Intl.Segmenter("en", { granularity: "word" });
		const smallSegs = seg.segment(segStr);
		const firstSmall = smallSegs.containing(0);
		if (!firstSmall || firstSmall.segment !== "hello") return "segment-small-containing";
		const largeSegs = seg.segment(largeSegStr);
		const firstLarge = largeSegs.containing(0);
		if (!firstLarge || firstLarge.segment !== "hello") return "segment-large-containing";

		// F-21: String.prototype.repeat(1) on existing string longer than shrunk limit.
		if (repStr.repeat(1) !== repStr) return "repeat-1";
		if (repStr.repeat(0) !== "") return "repeat-0";
		try {
			repStr.repeat(2);
			return "repeat-2-no-throw";
		} catch (e) {
			if (!(e instanceof RangeError)) return "repeat-2-bad-err";
		}
		try {
			repStr.repeat(-1);
			return "repeat-neg-no-throw";
		} catch (e) {
			if (!(e instanceof RangeError)) return "repeat-neg-bad-err";
		}
		return "ok";
	})()`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := v.String(); got != "ok" {
		t.Errorf("got %q, want %q", got, "ok")
	}
}

func TestStringLengthHarmonization(t *testing.T) {
	t.Run("S-01 RegExp clone in matchAll and split", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "setup-s01.js", `
			var longPat = "a".repeat(24);
			var reG = new RegExp(longPat, "g");
			var reSplit = new RegExp(longPat);
			var subject = "x" + longPat + "y";
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(12)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s01.js", `(() => {
			const matches = [...subject.matchAll(reG)];
			if (matches.length !== 1 || matches[0][0] !== longPat) return "matchAll";
			const parts = reSplit[Symbol.split](subject);
			if (parts.length !== 2 || parts[0] !== "x" || parts[1] !== "y") return "split-fast";
			const reSlow = new RegExp(longPat);
			const slowParts = reSlow[Symbol.split](subject, {
				valueOf() {
					reSlow.exec = RegExp.prototype.exec;
					return 10;
				},
			});
			if (slowParts.length !== 2 || slowParts[0] !== "x" || slowParts[1] !== "y") return "split-slow";
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("S-02 Array and TypedArray join at limit 0", func(t *testing.T) {
		var vm ekuma.VM

		prev := limits.SetStringLength(0)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s02.js", `(() => {
			if ([].join() !== "") return "empty-array-default";
			if ([].join("") !== "") return "empty-array-empty";
			if ([""].join() !== "") return "single-empty-default";
			if (new Uint8Array(0).join() !== "") return "empty-ta-default";
			if (new Uint8Array(0).join("") !== "") return "empty-ta-empty";

			const badSep = { toString() { throw new TypeError("sep"); } };
			for (const [label, fn] of [
				["array-sep-err", () => [].join(badSep)],
				["ta-sep-err", () => new Uint8Array(0).join(badSep)],
				["array-elem-err", () => [{ toString() { throw new TypeError("elem"); } }, ""].join()],
			]) {
				try {
					fn();
					return label + ":no-throw";
				} catch (e) {
					if (!(e instanceof TypeError)) return label + ":" + e.name;
				}
			}

			for (const [label, fn] of [
				["array-two-default", () => ["", ""].join()],
				["ta-one-default", () => new Uint8Array([1]).join()],
			]) {
				try {
					fn();
					return label + ":no-throw";
				} catch (e) {
					if (!(e instanceof RangeError)) return label + ":" + e.name;
				}
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("S-03 RegExp named group substitution lookup", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "setup-s03.js", `
			var longName = "g".repeat(24);
			var tpl = "$<" + longName + ">";
			var customRe = {
				exec() {
					const m = ["a"];
					m.index = 0;
					m.groups = { [longName]: "ok" };
					return m;
				},
			};
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(12)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s03.js", `RegExp.prototype[Symbol.replace].call(customRe, "a", tpl)`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("S-04 Temporal time zone annotation without JS string allocation", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "setup-s04.js", `
			var zdtStr = "2020-01-01T00:00:00-03:00[America/Argentina/Buenos_Aires]";
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(16)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s04.js", `(() => {
			const zdt = Temporal.ZonedDateTime.from(zdtStr);
			if (zdt.year !== 2020) return "zdt-year";
			const hrs = Temporal.Duration.from({ days: 1 }).total({ unit: "hours", relativeTo: zdtStr });
			if (hrs !== 24) return "dur-total";
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("S-05 appendInPlace empty operand under shrunk limit", func(t *testing.T) {
		var vm ekuma.VM
		prev := limits.SetStringLength(limits.MaxStringLength)
		defer limits.SetStringLength(prev)

		if err := vm.Global().Set(t.Context(), "shrink", vm.FuncOf("shrink", func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			if len(args) > 0 {
				limits.SetStringLength(int(args[0].Float()))
			}
			return nil, nil
		})); err != nil {
			t.Fatalf("Set shrink: %v", err)
		}

		v, err := runScript(t.Context(), &vm, "s05.js", `(() => {
			let tail = "a";
			for (let i = 0; i < 30; i++) tail += "b";
			let deq = "a";
			for (let i = 0; i < 30; i++) deq = "b" + deq;

			shrink(16);
			tail += "";
			if (tail.length !== 31) return "tail-empty";
			deq += "";
			if (deq.length !== 31) return "deq-append-empty";
			deq = "" + deq;
			if (deq.length !== 31) return "deq-prepend-empty";

			for (const [label, fn] of [
				["tail-nonempty", () => { tail += "x"; }],
				["deq-nonempty", () => { deq += "x"; }],
			]) {
				try {
					fn();
					return label + ":no-throw";
				} catch (e) {
					if (!(e instanceof RangeError)) return label + ":" + e.name;
				}
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("S-06 Array join length 1 fast and slow paths aligned", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "setup-s06.js", `
			var longElem = "z".repeat(24);
			var dense = [longElem];
			var arrayLike = { 0: longElem, length: 1 };
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(12)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s06.js", `(() => {
			if (["short"].join() !== "short") return "short-dense";
			if (Array.prototype.join.call({ 0: "short", length: 1 }) !== "short") return "short-slow";
			for (const [label, fn] of [
				["dense", () => dense.join()],
				["array-like", () => Array.prototype.join.call(arrayLike)],
			]) {
				try {
					fn();
					return label + ":no-throw";
				} catch (e) {
					if (!(e instanceof RangeError)) return label + ":" + e.name;
				}
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("S-07 RegExp.prototype.source unchanged vs escaped", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "setup-s07.js", `
			var longPlain = "a".repeat(24);
			var rePlain = new RegExp(longPlain);
			var reSlash = new RegExp("a".repeat(15) + "/");
			var reEmpty = new RegExp("");
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(16)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s07.js", `(() => {
			if (rePlain.source !== longPlain) return "plain";
			try {
				reSlash.source;
				return "slash-no-throw";
			} catch (e) {
				if (!(e instanceof RangeError)) return "slash:" + e.name;
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}

		limits.SetStringLength(2)
		v, err = runScript(t.Context(), &vm, "s07-empty.js", `(() => {
			try {
				reEmpty.source;
				return "no-throw";
			} catch (e) {
				return e instanceof RangeError ? "ok" : e.name;
			}
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("empty source: got %q, want %q", got, "ok")
		}
	})

	t.Run("S-08 Intl.DisplayNames.prototype.of language fallback", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "setup-s08.js", `
			var dnNone = new Intl.DisplayNames("en", { type: "language", fallback: "none" });
			var dnCode = new Intl.DisplayNames("en", { type: "language", fallback: "code" });
			var longUnknown = "qaa-Latn-US-fonipa";
			var longUnknownUpper = "QAA-LATN-US-FONIPA";
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(10)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s08.js", `(() => {
			if (dnNone.of(longUnknown) !== undefined) return "none-unknown";
			if (dnNone.of(longUnknownUpper) !== undefined) return "none-upper";
			if (dnCode.of(longUnknown) !== longUnknown) return "code-unchanged";
			try {
				dnCode.of(longUnknownUpper);
				return "code-changed-no-throw";
			} catch (e) {
				if (!(e instanceof RangeError)) return "code-changed:" + e.name;
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("S-09 escape unchanged fast path", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "setup-s09.js", `
			var plain = "ABCabc012@*_+-./".repeat(2);
			var needsEsc = plain + " ";
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(16)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s09.js", `(() => {
			if (escape(plain) !== plain) return "unchanged";
			try {
				escape(needsEsc);
				return "escaped-no-throw";
			} catch (e) {
				if (!(e instanceof RangeError)) return "escaped:" + e.name;
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("S-10 String case mapping short and long ASCII", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "setup-s10.js", `
			var sLower = "abcd";
			var sUpper = "ABCD";
			var lLower = "abcdefghij";
			var lUpper = "ABCDEFGHIJ";
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(2)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s10.js", `(() => {
			if (sUpper.toUpperCase() !== sUpper) return "s-upper-same";
			if (sLower.toLowerCase() !== sLower) return "s-lower-same";
			if (lUpper.toUpperCase() !== lUpper) return "l-upper-same";
			if (lLower.toLowerCase() !== lLower) return "l-lower-same";
			for (const [label, fn] of [
				["s-toUpper", () => sLower.toUpperCase()],
				["s-toLower", () => sUpper.toLowerCase()],
				["l-toUpper", () => lLower.toUpperCase()],
				["l-toLower", () => lUpper.toLowerCase()],
			]) {
				try {
					fn();
					return label + ":no-throw";
				} catch (e) {
					if (!(e instanceof RangeError)) return label + ":" + e.name;
				}
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("S-11 Number, Boolean, and Symbol string getters vs constructors", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "setup-s11.js", `
			var longDesc = "d".repeat(20);
			var sym = Symbol(longDesc);
			var regSym = Symbol.for(longDesc);
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(3)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s11.js", `(() => {
			if (sym.description !== longDesc) return "sym-desc";
			if (Symbol.keyFor(regSym) !== longDesc) return "sym-keyFor";
			for (const [label, fn] of [
				["sym-toString", () => sym.toString()],
				["true-toString", () => true.toString()],
				["false-toString", () => false.toString()],
				["num-toString", () => (12345).toString()],
				["num-toLocaleString", () => (12345).toLocaleString()],
			]) {
				try {
					fn();
					return label + ":no-throw";
				} catch (e) {
					if (!(e instanceof RangeError)) return label + ":" + e.name;
				}
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("S-12 setFuncName and setupClass", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "setup-s12.js", `
			var longKey = "k".repeat(24);
			var longSym = Symbol(longKey);
			function makeClass() {
				return class VeryLongClassNameThatExceedsLimit {};
			}
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(12)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s12.js", `(() => {
			const obj = { [longKey]() {} };
			if (obj[longKey].name !== longKey) return "method-name";
			if (makeClass().name !== "VeryLongClassNameThatExceedsLimit") return "class-name";
			for (const [label, fn] of [
				["getter", () => ({ get [longKey]() {} })],
				["setter", () => ({ set [longKey](v) {} })],
				["symbol", () => ({ [longSym]() {} })],
			]) {
				try {
					fn();
					return label + ":no-throw";
				} catch (e) {
					if (!(e instanceof RangeError)) return label + ":" + e.name;
				}
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("got %q, want %q", got, "ok")
		}
	})

	t.Run("S-13 Error.prototype.toString and Intl canonicalLocale", func(t *testing.T) {
		var vm ekuma.VM
		if _, err := runScript(t.Context(), &vm, "setup-s13.js", `
			var longErrName = "E".repeat(20);
			var longErrMsg = "M".repeat(20);
			var errDefault = new Error();
			var longTag = "en-Latn-US-u-ca-gregory";
			var locObj = new Intl.Locale(longTag);
		`); err != nil {
			t.Fatalf("setup: %v", err)
		}

		prev := limits.SetStringLength(3)
		defer limits.SetStringLength(prev)

		v, err := runScript(t.Context(), &vm, "s13-err.js", `(() => {
			if (errDefault.toString() !== "Error") return "err-default";
			if (Error.prototype.toString.call({ name: longErrName, message: "" }) !== longErrName) return "err-name-only";
			if (Error.prototype.toString.call({ name: "", message: longErrMsg }) !== longErrMsg) return "err-msg-only";
			if (Error.prototype.toString.call({ name: "", message: undefined }) !== "") return "err-both-empty";
			for (const [label, fn] of [
				["err-synth-default", () => Error.prototype.toString.call({ name: undefined, message: "" })],
				["err-combined", () => Error.prototype.toString.call({ name: "E", message: "MM" })],
			]) {
				try {
					fn();
					return label + ":no-throw";
				} catch (e) {
					if (!(e instanceof RangeError)) return label + ":" + e.name;
				}
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("errorToString: got %q, want %q", got, "ok")
		}

		limits.SetStringLength(10)
		v, err = runScript(t.Context(), &vm, "s13-intl.js", `(() => {
			const fromObj = new Intl.NumberFormat(locObj).resolvedOptions().locale;
			const fromStr = new Intl.NumberFormat(longTag).resolvedOptions().locale;
			if (fromObj !== fromStr) return "nf-single-mismatch";
			const fromArrObj = new Intl.NumberFormat([locObj]).resolvedOptions().locale;
			const fromArrStr = new Intl.NumberFormat([longTag]).resolvedOptions().locale;
			if (fromArrObj !== fromArrStr) return "nf-arr-mismatch";
			for (const [label, fn] of [
				["canon-obj", () => Intl.getCanonicalLocales(locObj)],
				["canon-str", () => Intl.getCanonicalLocales(longTag)],
			]) {
				try {
					fn();
					return label + ":no-throw";
				} catch (e) {
					if (!(e instanceof RangeError)) return label + ":" + e.name;
				}
			}
			return "ok";
		})()`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := v.String(); got != "ok" {
			t.Errorf("canonicalLocale: got %q, want %q", got, "ok")
		}
	})
}
