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
