// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package json_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/json"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// wtf8Of returns the WTF-8 string with the code units u.
func wtf8Of(u ...uint16) wtf8.String {
	return wtf8.FromUTF16(u)
}

func TestScanString(t *testing.T) {
	pair := wtf8Of(0xD83D, 0xDE00)
	tests := []struct {
		name string
		text wtf8.String
		want wtf8.String
	}{
		{
			name: "escaped pair",
			text: `"😀"`,
			want: pair,
		},
		{
			name: "escaped high and raw low",
			text: `"\uD83D` + wtf8Of(0xDE00) + `"`,
			want: pair,
		},
		{
			name: "raw high and escaped low",
			text: `"` + wtf8Of(0xD83D) + `\uDE00"`,
			want: pair,
		},
		{
			name: "lone surrogates",
			text: `"` + wtf8Of(0xDE00) + `x\uD83D"`,
			want: wtf8Of(0xDE00, 'x', 0xD83D),
		},
	}
	var b wtf8.Buffer
	for _, tt := range tests {
		got, end, ok := json.ScanString(tt.text, 0, &b)
		if !ok || end != len(tt.text) || got != tt.want {
			t.Errorf("%s: got %q, %d, %v, want %q, %d, true", tt.name, got, end, ok, tt.want, len(tt.text))
		}
	}
}

func TestAppendQuote(t *testing.T) {
	s := wtf8Of(0xDE00, 0xD83D, 0xDE00, 0x1F, '"', 0xD83D)
	if got, want := wtf8.String(json.AppendQuote(nil, s)), `"\ude00`+wtf8Of(0xD83D, 0xDE00)+`\u001f\"\ud83d"`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestValid(t *testing.T) {
	tests := []struct {
		text wtf8.String
		pos  int
		ok   bool
	}{
		{
			text: ` [1, {"a": [true, null], "b": {}}, [], "x"] `,
			pos:  44,
			ok:   true,
		},
		{
			text: `[1, 2}`,
			pos:  5,
		},
		{
			text: `{"a": 1,}`,
			pos:  8,
		},
		{
			text: `[[]`,
			pos:  3,
		},
		{
			text: `[] []`,
			pos:  3,
		},
	}
	for _, tt := range tests {
		if pos, ok := json.Valid(tt.text, nil); pos != tt.pos || ok != tt.ok {
			t.Errorf("Valid(%q): got %d, %v, want %d, %v", tt.text, pos, ok, tt.pos, tt.ok)
		}
	}
}

func TestScanNumberPolls(t *testing.T) {
	for _, s := range []string{
		strings.Repeat("1", 1<<20),
		"0." + strings.Repeat("1", 1<<20),
		"1e" + strings.Repeat("0", 1<<20) + "1",
	} {
		polls := 0
		f, end, ok := json.ScanNumber(wtf8.String(s), 0, func() { polls++ })
		if !ok || end != len(s) || f == 0 {
			t.Errorf("ScanNumber(%.8q...) = %v, %d, %v", s, f, end, ok)
		}
		if polls == 0 {
			t.Errorf("ScanNumber(%.8q...): no polls", s)
		}
	}
}

func TestValidNumbers(t *testing.T) {
	tests := []struct {
		text wtf8.String
		pos  int
		ok   bool
	}{
		{text: `0`, pos: 1, ok: true},
		{text: `-0`, pos: 2, ok: true},
		{text: `12345678901234567890`, pos: 20, ok: true},
		{text: `-3.14159265358979323846e-10`, pos: 27, ok: true},
		{text: `[0, -1, 1.5, 2e+3, 3E-4]`, pos: 24, ok: true},
		{text: `-`, pos: 1, ok: false},
		{text: `01`, pos: 1, ok: false},
		{text: `1.`, pos: 2, ok: false},
		{text: `1e`, pos: 2, ok: false},
		{text: `1e+`, pos: 3, ok: false},
		{text: `1.2.3`, pos: 3, ok: false},
	}
	for _, tt := range tests {
		if pos, ok := json.Valid(tt.text, nil); pos != tt.pos || ok != tt.ok {
			t.Errorf("Valid(%q): got %d, %v, want %d, %v", tt.text, pos, ok, tt.pos, tt.ok)
		}
	}
}

func TestScanNumberHighPrecision(t *testing.T) {
	for _, tc := range []struct {
		s    wtf8.String
		want float64
	}{
		{"3.14159265358979323846", 3.141592653589793},
		{"-1.7976931348623157e+308", -1.7976931348623157e+308},
		{"5e-324", 5e-324},
		{"0.0000000000000000000000001234567890123456789", 1.2345678901234568e-25},
	} {
		got, end, ok := json.ScanNumber(tc.s, 0, nil)
		if !ok || end != len(tc.s) || got != tc.want {
			t.Errorf("ScanNumber(%q) = (%v, %d, %v), want (%v, %d, true)", tc.s, got, end, ok, tc.want, len(tc.s))
		}
	}
}

func BenchmarkValidNumbers(b *testing.B) {
	text := wtf8.String("[" + strings.Repeat("3.14159265358979323846,-1.234567890123456789e+100,0.00000000000000000000000001,", 200) + "0]")
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := json.Valid(text, nil); !ok {
			b.Fatal("expected valid JSON")
		}
	}
}

func BenchmarkScanNumberHighPrecFloat(b *testing.B) {
	s := wtf8.String("3.14159265358979323846e-100")
	b.ReportAllocs()
	for b.Loop() {
		if _, _, ok := json.ScanNumber(s, 0, nil); !ok {
			b.Fatal("expected valid number")
		}
	}
}
