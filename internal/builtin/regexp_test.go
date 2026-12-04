// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func regExpEscapeFunc(tb testing.TB, cx *engine.ExecutionContext) (storage.Value, storage.Value) {
	tb.Helper()
	var ctor, escapeFn storage.Value
	cx.Run(func() {
		ctor = cx.Get(cx.Global, cx.KeyOfString("RegExp"))
		escapeFn = cx.Get(ctor.Object(), cx.KeyOfString("escape"))
	})
	return ctor, escapeFn
}

// referenceRegExpEscape implements ECMA-262 RegExp.escape directly for test comparison.
func referenceRegExpEscape(s wtf8.String) wtf8.String {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := wtf8.DecodeRune(s[i:])
		first := i == 0
		i += size
		switch {
		case first && (r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'):
			fmt.Fprintf(&b, "\\x%02x", r)
		case strings.ContainsRune("^$\\.*+?()[]{}|/", r):
			b.WriteByte('\\')
			b.WriteByte(byte(r))
		case r == '\t':
			b.WriteString("\\t")
		case r == '\n':
			b.WriteString("\\n")
		case r == '\v':
			b.WriteString("\\v")
		case r == '\f':
			b.WriteString("\\f")
		case r == '\r':
			b.WriteString("\\r")
		case strings.ContainsRune(",-=<>#&!%:;@~'`\"", r),
			r == ' ' || r == 0xA0 || r == 0x1680 || (r >= 0x2000 && r <= 0x200A) ||
				r == 0x2028 || r == 0x2029 || r == 0x202F || r == 0x205F || r == 0x3000 || r == 0xFEFF,
			r >= 0xD800 && r <= 0xDFFF:
			if r <= 0xFF {
				fmt.Fprintf(&b, "\\x%02x", r)
			} else {
				fmt.Fprintf(&b, "\\u%04x", r)
			}
		default:
			b.WriteRune(r)
		}
	}
	return wtf8.String(b.String())
}

func TestRegExpEscape(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	ctor, escapeFn := regExpEscapeFunc(t, cx)

	callEscape := func(s wtf8.String) storage.Value {
		t.Helper()
		var arg storage.Value
		cx.Run(func() {
			arg = cx.NewString(s)
		})
		got, err := cx.HostCall(escapeFn, ctor, []storage.Value{arg})
		if err != nil {
			t.Fatalf("RegExp.escape(%q) failed: %v", s, err)
		}
		return got
	}

	t.Run("Exhaustive0x0000To0x00FF", func(t *testing.T) {
		for cp := rune(0); cp <= 0x00FF; cp++ {
			single := wtf8.String(string(cp))
			if got, want := callEscape(single).Str(), referenceRegExpEscape(single); got != want {
				t.Errorf("RegExp.escape(U+%04X) = %q, want %q", cp, got, want)
			}
			prefixed := wtf8.String("_" + string(cp))
			if got, want := callEscape(prefixed).Str(), referenceRegExpEscape(prefixed); got != want {
				t.Errorf("RegExp.escape(\"_\" + U+%04X) = %q, want %q", cp, got, want)
			}
		}
	})

	cases := []struct {
		name string
		in   wtf8.String
		want wtf8.String
	}{
		{
			name: "empty",
			in:   "",
			want: "",
		},
		{
			name: "unchanged_underscore_identifier",
			in:   "_identifier_123",
			want: "_identifier_123",
		},
		{
			name: "unchanged_non_ascii_start_with_alnum",
			in:   "日本語abc123_XYZ",
			want: "日本語abc123_XYZ",
		},
		{
			name: "leading_digit",
			in:   "0abc",
			want: `\x30abc`,
		},
		{
			name: "leading_upper",
			in:   "Z_9",
			want: `\x5a_9`,
		},
		{
			name: "leading_lower",
			in:   "a123",
			want: `\x61123`,
		},
		{
			name: "leading_underscore",
			in:   "_a123",
			want: "_a123",
		},
		{
			name: "syntax_characters_and_slash",
			in:   `^$\.*+?()[]{}|/`,
			want: `\^\$\\\.\*\+\?\(\)\[\]\{\}\|\/`,
		},
		{
			name: "other_punctuators",
			in:   ",-=<>#&!%:;@~'`\"",
			want: `\x2c\x2d\x3d\x3c\x3e\x23\x26\x21\x25\x3a\x3b\x40\x7e\x27\x60\x22`,
		},
		{
			name: "control_characters",
			in:   "\x00\x07\b\t\n\v\f\r\x1f\x7f",
			want: "\x00\x07\b\\t\\n\\v\\f\\r\x1f\x7f",
		},
		{
			name: "non_ascii_whitespace_and_line_terminators",
			in:   "\u0085\u00a0\u1680\u2000\u200a\u2028\u2029\u202f\u205f\u3000\ufeff",
			want: "\u0085\\xa0\\u1680\\u2000\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000\\ufeff",
		},
		{
			name: "lone_surrogates",
			in:   wtf8.String("\xed\xa0\x80_\xed\xaf\xbf_\xed\xb0\x80_\xed\xbf\xbf"),
			want: `\ud800_\udbff_\udc00_\udfff`,
		},
		{
			name: "lone_low_then_high_surrogate",
			in:   wtf8.String("\xed\xb0\x80\xed\xa0\x80"),
			want: `\udc00\ud800`,
		},
		{
			name: "astral_emoji_surrogate_pairs_unchanged",
			in:   "😀𝄞𠮷_abc123",
			want: "😀𝄞𠮷_abc123",
		},
		{
			name: "mixed_emoji_and_lone_surrogates",
			in:   wtf8.String("😀\xed\xa0\x80 \xed\xb0\x80𝄞"),
			want: `😀\ud800\x20\udc00𝄞`,
		},
		{
			name: "regex_heavy_url",
			in:   "https://example.com/path?a=1&b=[2]",
			want: `\x68ttps\x3a\/\/example\.com\/path\?a\x3d1\x26b\x3d\[2\]`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := callEscape(tc.in)
			if got.Str() != tc.want {
				t.Errorf("RegExp.escape(%q) = %q, want %q", tc.in, got.Str(), tc.want)
			}
			if ref := referenceRegExpEscape(tc.in); got.Str() != ref {
				t.Errorf("RegExp.escape(%q) = %q, reference = %q", tc.in, got.Str(), ref)
			}
		})
	}

	t.Run("UnchangedReturnsOriginalValue", func(t *testing.T) {
		escapeObj := escapeFn.Object()
		for _, in := range []wtf8.String{"", "_", "_abc", "_identifier_123", "日本語abc123", "😀_abc123"} {
			var arg storage.Value
			cx.Run(func() {
				arg = cx.NewString(in)
			})
			got, err := cx.HostCall(escapeFn, ctor, []storage.Value{arg})
			if err != nil {
				t.Fatalf("RegExp.escape(%q) failed: %v", in, err)
			}
			if got.O != arg.O || !storage.SameValue(got, arg) {
				t.Errorf("RegExp.escape(%q) did not return the original storage.Value", in)
			}
			allocs := testing.AllocsPerRun(50, func() {
				cx.Run(func() {
					_ = cx.Call(escapeObj, ctor, arg)
				})
			})
			if allocs != 0 {
				t.Errorf("RegExp.escape(%q) allocated %.0f times, want 0", in, allocs)
			}
		}
	})

	t.Run("NonStringThrowsTypeError", func(t *testing.T) {
		s, err := cx.ParseScript("regexp_escape_nonstring.js", wtf8.String(`
			for (const bad of [undefined, null, 123, true, {}, /a/, Symbol()]) {
				let ok = false;
				try {
					RegExp.escape(bad);
				} catch (e) {
					ok = e instanceof TypeError;
				}
				if (!ok) {
					throw new Error("expected TypeError");
				}
			}
			true;
		`))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.ScriptEvaluation(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRegExpEscapeInterrupt(t *testing.T) {
	cases := []struct {
		name string
		in   wtf8.String
	}{
		{
			name: "all_unescaped",
			in:   wtf8.String(strings.Repeat("_", 4<<16)),
		},
		{
			name: "heavily_escaped",
			in:   wtf8.String(strings.Repeat(".*", 2<<16)),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)

			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			var wrapFn storage.Value
			var shortDone bool
			cx.Run(func() {
				wrapFn = cx.NewFunction("wrap", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
					cx.Interrupt(ctx.Err())
					if _, changed := builtin.RegExpEscape(cx, "_short"); changed {
						t.Error("short unchanged input reported changed")
					}
					shortDone = true
					_, _ = builtin.RegExpEscape(cx, tc.in)
					t.Error("RegExp.escape finished without polling for interruption")
					return storage.Undefined
				})
			})

			_, err := cx.HostCall(wrapFn, storage.Undefined, nil)
			if !shortDone {
				t.Fatalf("short RegExp.escape was interrupted before polling loop: %v", err)
			}
			if _, ok := errors.AsType[*engine.InterruptedError](err); !ok {
				t.Fatalf("got err = %v, want *engine.InterruptedError", err)
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got cause = %v, want context.Canceled", err)
			}
		})
	}
}

func BenchmarkRegExpEscape(b *testing.B) {
	cases := []struct {
		name string
		in   wtf8.String
	}{
		{
			name: "UnchangedASCII",
			in:   "_hello_world_123",
		},
		{
			name: "LeadingAlphanumeric",
			in:   "abc123_def",
		},
		{
			name: "RegexHeavy",
			in:   "https://example.com/path?a=1&b=[2]",
		},
		{
			name: "Unicode",
			in:   wtf8.String("日本語\u00a0hello\u2028world\xed\xa0\x80😀\u3000\xed\xb0\x80"),
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			ctor, escapeFn := regExpEscapeFunc(b, cx)
			escapeObj := escapeFn.Object()

			var inputVal storage.Value
			cx.Run(func() {
				inputVal = cx.NewString(tc.in)
			})

			b.ReportAllocs()
			cx.Run(func() {
				for b.Loop() {
					_ = cx.Call(escapeObj, ctor, inputVal)
				}
			})
		})
	}
}
