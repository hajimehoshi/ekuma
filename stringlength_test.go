// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"testing"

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
