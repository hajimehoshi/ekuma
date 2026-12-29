// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/unorm"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestReplacementCapacity(t *testing.T) {
	if got := builtin.ReplacementCapacity(5, 3, 0, 2); got != 0 {
		t.Errorf("capacity for a negative estimate = %d, want 0", got)
	}
	if got := builtin.ReplacementCapacity(limits.MaxStringLength-2, 1, 2, 2); got != limits.MaxStringLength {
		t.Errorf("capacity at the limit = %d, want %d", got, limits.MaxStringLength)
	}
	if got := builtin.ReplacementCapacity(limits.MaxStringLength-1, 1, 2, 2); got != 0 {
		t.Errorf("capacity above the limit = %d, want 0", got)
	}
}

func TestAppendStringPartSurrogateBoundary(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	const hi = "\xed\xa0\x80" // U+D800 (3 WTF-8 bytes)
	const lo = "\xed\xb8\x80" // U+DE00 (3 WTF-8 bytes)

	// Joining a high surrogate and low surrogate saves 2 WTF-8 bytes (3 + 3 -> 4),
	// so length MaxStringLength-1 + "" + lo must succeed at exactly MaxStringLength.
	callAppend := cx.NewFunction("callAppend", func(cx *engine.ExecutionContext, _ value.Value, args []value.Value) value.Value {
		p := []value.Value{cx.NewString(hi)}
		l := limits.MaxStringLength - 1
		p, l = builtin.AppendStringPart(cx, p, l, cx.NewString(""))
		_, l = builtin.AppendStringPart(cx, p, l, args[0])
		return value.Number(float64(l))
	})

	v, err := cx.HostCall(callAppend, value.Undefined, []value.Value{cx.NewString(lo)})
	if err != nil {
		t.Fatalf("AppendStringPart joining surrogate at MaxStringLength threw: %v", err)
	}
	if !v.IsNumber() || int(v.Number()) != limits.MaxStringLength {
		t.Errorf("joined length = %v, want %d", v, limits.MaxStringLength)
	}

	// One extra byte past MaxStringLength after joining must still throw RangeError.
	if _, err := cx.HostCall(callAppend, value.Undefined, []value.Value{cx.NewString(lo + "a")}); err == nil {
		t.Errorf("AppendStringPart(lo + \"a\") at MaxStringLength-1 did not throw RangeError")
	}

	// Non-joining 3-byte string at MaxStringLength-1 must throw RangeError.
	if _, err := cx.HostCall(callAppend, value.Undefined, []value.Value{cx.NewString(hi)}); err == nil {
		t.Errorf("AppendStringPart(hi) at MaxStringLength-1 did not throw RangeError")
	}
}

func TestReplaceSurrogateMergeAtMaxStringLength(t *testing.T) {
	if testing.Short() || limits.SmallAddressSpace {
		t.Skip("allocates strings at MaxStringLength (skipped in short or small address space mode)")
	}
	t.Cleanup(runtime.GC)

	const hi = "\xed\xa0\x80" // U+D800 (3 WTF-8 bytes)
	const lo = "\xed\xb0\x80" // U+DC00 (3 WTF-8 bytes)
	maxLen := limits.MaxStringLength

	runCase := func(t *testing.T, makeInput func() wtf8.String, expr string) {
		t.Helper()
		defer runtime.GC()
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		cx.Run(func() {
			cx.Set(cx.Global(), cx.KeyOfString("s"), cx.NewString(makeInput()))
		})
		script, err := cx.ParseScript(nil, "replace.js", wtf8.String(expr))
		if err != nil {
			t.Fatal(err)
		}
		v, _, err := script.ScriptEvaluation()
		if err != nil {
			t.Fatalf("%s threw: %v", expr, err)
		}
		if got := v.StringByteLength(); got != maxLen {
			t.Errorf("%s: byte length = %d, want %d", expr, got, maxLen)
		}
	}

	makeTrailingHigh := func() wtf8.String {
		var b strings.Builder
		b.Grow(maxLen - 1)
		chunk := strings.Repeat("a", 1<<20)
		for rem := maxLen - 5; rem > 0; {
			n := min(len(chunk), rem)
			b.WriteString(chunk[:n])
			rem -= n
		}
		b.WriteString(hi)
		b.WriteByte('X')
		return wtf8.String(b.String())
	}

	makeLeadingLowTail := func() wtf8.String {
		var b strings.Builder
		b.Grow(maxLen - 1)
		b.WriteByte('X')
		b.WriteString(lo)
		chunk := strings.Repeat("a", 1<<20)
		for rem := maxLen - 5; rem > 0; {
			n := min(len(chunk), rem)
			b.WriteString(chunk[:n])
			rem -= n
		}
		return wtf8.String(b.String())
	}

	t.Run("StringReplaceSegmentToReplacement", func(t *testing.T) {
		runCase(t, makeTrailingHigh, `s.replace("X", "\uDC00b")`)
	})
	t.Run("RegExpReplaceSegmentToReplacement", func(t *testing.T) {
		runCase(t, makeTrailingHigh, `s.replace(/X/, "\uDC00b")`)
	})
	t.Run("RegExpReplaceReplacementToTail", func(t *testing.T) {
		runCase(t, makeLeadingLowTail, `s.replace(/X/, "b\uD800")`)
	})
	t.Run("RegExpReplaceFunctionalToTail", func(t *testing.T) {
		runCase(t, makeLeadingLowTail, `s.replace(/X/g, () => "b\uD800")`)
	})
}

func TestStringConcatObjectOverflowNoBufferDoubling(t *testing.T) {
	if testing.Short() || limits.SmallAddressSpace {
		t.Skip("allocates strings at MaxStringLength (skipped in short or small address space mode)")
	}
	t.Cleanup(runtime.GC)

	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	cx.Run(func() {
		cx.Set(cx.Global(), cx.KeyOfString("maxStr"), cx.NewString(wtf8.String(strings.Repeat("a", limits.MaxStringLength))))
	})

	for _, receiver := range []string{`"0123456789abcdef"`, `"a"`} {
		script, err := cx.ParseScript(nil, "concat.js", wtf8.String(`
			(() => {
				try {
					`+receiver+`.concat({ toString() { return maxStr; } });
				} catch (e) {
					return e instanceof RangeError;
				}
				return false;
			})();
		`))
		if err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		v, _, err := script.ScriptEvaluation()
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatalf("receiver %s: %v", receiver, err)
		}
		if !value.ToBoolean(v) {
			t.Fatalf("receiver %s: expected RangeError", receiver)
		}
		if delta := after.TotalAlloc - before.TotalAlloc; delta > 16<<20 {
			t.Errorf("receiver %s: TotalAlloc delta = %d bytes, want <= %d", receiver, delta, 16<<20)
		}
	}
}

func sharesBacking(parent, child wtf8.String) bool {
	if len(parent) == 0 || len(child) == 0 {
		return false
	}
	pBase := uintptr(unsafe.Pointer(unsafe.StringData(string(parent))))
	cBase := uintptr(unsafe.Pointer(unsafe.StringData(string(child))))
	return cBase >= pBase && cBase+uintptr(len(child)) <= pBase+uintptr(len(parent))
}

func TestStringProducerOwnedBacking(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	tests := []struct {
		name      string
		expr      string
		wantShare bool
	}{
		{
			name:      "padStart ASCII",
			expr:      `'x'.padStart(2000, 'a')`,
			wantShare: true,
		},
		{
			name:      "padEnd ASCII",
			expr:      `'x'.padEnd(2000, 'a')`,
			wantShare: true,
		},
		{
			name:      "padEnd non-ASCII",
			expr:      `'é'.padEnd(1000, 'é')`,
			wantShare: true,
		},
		{
			name:      "toLowerCase ASCII",
			expr:      `('A'.repeat(2000)).toLowerCase()`,
			wantShare: true,
		},
		{
			name:      "toUpperCase ASCII",
			expr:      `('a'.repeat(2000)).toUpperCase()`,
			wantShare: true,
		},
		{
			name:      "join packed int32",
			expr:      `new Array(500).fill(0).join('')`,
			wantShare: true,
		},
		{
			name:      "join packed float64",
			expr:      `new Array(500).fill(1.5).join('')`,
			wantShare: true,
		},
		{
			name:      "join short strings",
			expr:      `new Array(500).fill('a').join(',')`,
			wantShare: true,
		},
		{
			name:      "join non-short ASCII strings",
			expr:      `['a'.repeat(500), 'b'.repeat(500)].join(',')`,
			wantShare: true,
		},
		{
			name:      "concat three strings",
			expr:      `'c' + 'a'.repeat(1000) + 'b'.repeat(999)`,
			wantShare: true,
		},
		{
			name:      "String.prototype.concat",
			expr:      `('a'.repeat(1000)).concat('b'.repeat(999), 'c')`,
			wantShare: true,
		},
		{
			name:      "string plus number",
			expr:      `'a'.repeat(1990) + 1234567890`,
			wantShare: true,
		},
		{
			name:      "number plus string",
			expr:      `1234567890 + 'a'.repeat(1990)`,
			wantShare: true,
		},
		{
			name:      "replace small string",
			expr:      `('a'.repeat(500) + 'fox' + 'b'.repeat(500)).replace('fox', 'cat')`,
			wantShare: true,
		},
		{
			name:      "replaceAll small string",
			expr:      `('a'.repeat(500) + 'fox' + 'b'.repeat(500)).replaceAll('fox', 'cat')`,
			wantShare: true,
		},
		{
			name:      "replace small regexp",
			expr:      `('é' + 'a'.repeat(500) + 'fox' + 'b'.repeat(500)).replace(/fox/g, 'cat')`,
			wantShare: true,
		},
		{
			name:      "decodeURIComponent",
			expr:      `decodeURIComponent('%41' + 'a'.repeat(1000))`,
			wantShare: true,
		},
		{
			name:      "encodeURIComponent",
			expr:      `encodeURIComponent(' ' + 'a'.repeat(1000))`,
			wantShare: true,
		},
		{
			name:      "escape",
			expr:      `escape(' ' + 'a'.repeat(1000))`,
			wantShare: true,
		},
		{
			name:      "unescape",
			expr:      `unescape('%41' + 'a'.repeat(1000))`,
			wantShare: true,
		},
		{
			name:      "replaceAll large builder detached",
			expr:      `('a'.repeat(4200) + 'Z'.repeat(9600)).replaceAll('Z'.repeat(9600), '')`,
			wantShare: false,
		},
		{
			name:      "replaceAll single-char large builder detached",
			expr:      `('a'.repeat(4200) + 'Z'.repeat(9600)).replaceAll('Z', '')`,
			wantShare: false,
		},
		{
			name:      "replaceAll callback large builder detached",
			expr:      `('a'.repeat(4200) + 'Z'.repeat(9600)).replaceAll('Z'.repeat(9600), () => '')`,
			wantShare: false,
		},
		{
			name:      "replace regexp non-ASCII large builder detached",
			expr:      `('é' + 'a'.repeat(4200) + 'Z'.repeat(9600)).replace(/Z+/g, '')`,
			wantShare: false,
		},
		{
			name:      "replace regexp callback large builder detached",
			expr:      `('é' + 'a'.repeat(4200) + 'Z'.repeat(9600)).replace(/Z+/g, () => '')`,
			wantShare: false,
		},
		{
			name:      "replace regexp callback trailing large builder detached",
			expr:      `('é' + 'a'.repeat(4200) + 'Z'.repeat(9600) + 'tail').replace(/Z+/g, () => '')`,
			wantShare: false,
		},
		{
			name:      "replace regexp ASCII kernel large builder detached",
			expr:      `('a'.repeat(4200) + 'Z'.repeat(9600)).replace(/Z+/g, '')`,
			wantShare: false,
		},
		{
			name:      "replace regexp ASCII kernel shrunk under 4K cloned as owned",
			expr:      `('a'.repeat(200) + 'Z'.repeat(3200)).replace(/Z/g, '')`,
			wantShare: true,
		},
		{
			name:      "replace regexp non-ASCII shrunk under 4K cloned as owned",
			expr:      `('é' + 'a'.repeat(200) + 'Z'.repeat(3200)).replace(/Z/g, '')`,
			wantShare: true,
		},
		{
			name:      "replaceAll non-ASCII shrunk under 4K cloned as owned",
			expr:      `('é' + 'a'.repeat(200) + 'Z'.repeat(3200)).replaceAll('Z', '')`,
			wantShare: true,
		},
		{
			name:      "encodeURI large builder detached",
			expr:      `encodeURI('a'.repeat(3600) + ' '.repeat(200))`,
			wantShare: false,
		},
		{
			name:      "encodeURIComponent large builder detached",
			expr:      `encodeURIComponent('a'.repeat(3600) + ' '.repeat(200))`,
			wantShare: false,
		},
		{
			name:      "escape large builder detached",
			expr:      `escape('a'.repeat(3600) + ' '.repeat(200))`,
			wantShare: false,
		},
		{
			name:      "padStart ASCII large builder detached",
			expr:      `'x'.padStart(4200, 'a')`,
			wantShare: false,
		},
		{
			name:      "padEnd ASCII large builder detached",
			expr:      `'x'.padEnd(4200, 'a')`,
			wantShare: false,
		},
		{
			name:      "toLowerCase ASCII large builder detached",
			expr:      `('A'.repeat(4200)).toLowerCase()`,
			wantShare: false,
		},
		{
			name:      "toUpperCase ASCII large builder detached",
			expr:      `('a'.repeat(4200)).toUpperCase()`,
			wantShare: false,
		},
		{
			name:      "join packed int32 shrunk under 4K cloned as owned",
			expr:      `new Array(4000).fill(0).join('')`,
			wantShare: true,
		},
		{
			name:      "join packed int32 threshold shrunk under 4K cloned as owned",
			expr:      `new Array(1024).fill(0).join('')`,
			wantShare: true,
		},
		{
			name:      "join packed int32 large builder detached",
			expr:      `new Array(2100).fill(10).join('')`,
			wantShare: false,
		},
		{
			name:      "join packed int32 threshold builder detached",
			expr:      `new Array(2049).fill(10).join('')`,
			wantShare: false,
		},
		{
			name:      "Int32Array join sub-4K owned",
			expr:      `new Int32Array(200).fill(0).join(',')`,
			wantShare: true,
		},
		{
			name:      "Int32Array join shrunk under 4K cloned as owned",
			expr:      `new Int32Array(1024).fill(0).join('')`,
			wantShare: true,
		},
		{
			name:      "Int32Array join large builder detached",
			expr:      `new Int32Array(2049).fill(10).join('')`,
			wantShare: false,
		},
		{
			name:      "String.prototype.bold sub-4K owned",
			expr:      `('a'.repeat(1000)).bold()`,
			wantShare: true,
		},
		{
			name:      "join packed float64 large builder detached",
			expr:      `new Array(1400).fill(1.5).join('')`,
			wantShare: false,
		},
		{
			name:      "join short strings large builder detached",
			expr:      `new Array(2100).fill('a').join(',')`,
			wantShare: false,
		},
		{
			name:      "join non-short ASCII strings large builder detached",
			expr:      `['a'.repeat(2100), 'b'.repeat(2100)].join(',')`,
			wantShare: false,
		},
		{
			name:      "concat three strings large builder detached",
			expr:      `'c' + 'a'.repeat(2100) + 'b'.repeat(2100)`,
			wantShare: false,
		},
		{
			name:      "String.prototype.concat large builder detached",
			expr:      `('a'.repeat(2100)).concat('b'.repeat(2100), 'c')`,
			wantShare: false,
		},
		{
			name:      "string plus number large builder detached",
			expr:      `'a'.repeat(4200) + 1234567890`,
			wantShare: false,
		},
		{
			name:      "number plus string large builder detached",
			expr:      `1234567890 + 'a'.repeat(4200)`,
			wantShare: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := `(() => { const s = ` + tt.expr + `; return [s, s.slice(10, 160)]; })()`
			script, err := cx.ParseScript(nil, tt.name+".js", wtf8.String(src))
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			v, _, err := script.ScriptEvaluation()
			if err != nil {
				t.Fatalf("ScriptEvaluation: %v", err)
			}
			var parent, child value.Value
			cx.Run(func() {
				arr := v.Object()
				parent = cx.Get(arr, value.IndexKey(0))
				child = cx.Get(arr, value.IndexKey(1))
			})
			if got := sharesBacking(parent.String(), child.String()); got != tt.wantShare {
				t.Errorf("sharesBacking = %v, want %v (parent len=%d, child len=%d)", got, tt.wantShare, len(parent.String()), len(child.String()))
			}
		})
	}
}

func BenchmarkStringPadAndCase(b *testing.B) {
	for _, tc := range []struct {
		name  string
		setup string
		src   string
	}{
		{
			name: "PadStartZeroLiteral",
			src:  `"42".padStart(16, "0")`,
		},
		{
			name:  "PadStartShortFill",
			setup: `var s = String.fromCharCode(52, 50); var fill = String.fromCharCode(48, 49);`,
			src:   `s.padStart(16, fill)`,
		},
		{
			name:  "PadStartShortFillRemainder",
			setup: `var s = String.fromCharCode(52, 50); var fill = String.fromCharCode(48, 49, 50);`,
			src:   `s.padStart(16, fill)`,
		},
		{
			name: "ToUpperCaseNonASCIILiteral",
			src:  `"é".toUpperCase()`,
		},
		{
			name:  "ToUpperCaseNonASCIIShort",
			setup: `var s = String.fromCharCode(0xe9);`,
			src:   `s.toUpperCase()`,
		},
		{
			name:  "ToLowerCaseNonASCIIShort",
			setup: `var s = String.fromCharCode(0xc9);`,
			src:   `s.toLowerCase()`,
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
			fnScript, err := cx.ParseScript(nil, "bench.js", wtf8.String(`(function() { return `+tc.src+`; })`))
			if err != nil {
				b.Fatal(err)
			}
			fnVal, _, err := fnScript.ScriptEvaluation()
			if err != nil {
				b.Fatal(err)
			}
			fnObj := fnVal.Object()
			b.ReportAllocs()
			for b.Loop() {
				_ = cx.Call(fnObj, value.Undefined)
			}
		})
	}
}

func TestReplaceAllEmptySurrogateMergePrecheck(t *testing.T) {
	if testing.Short() || limits.SmallAddressSpace {
		t.Skip("allocates strings near MaxStringLength (skipped in short or small address space mode)")
	}
	t.Cleanup(runtime.GC)

	const hi = "\xed\xa0\x80" // U+D800 (3 WTF-8 bytes)
	const lo = "\xed\xb0\x80" // U+DC00 (3 WTF-8 bytes)
	n := (limits.MaxStringLength - 3) / 4

	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	cx.Run(func() {
		cx.Set(cx.Global(), cx.KeyOfString("s"), cx.NewString(wtf8.String(strings.Repeat(hi, n))))
		cx.Set(cx.Global(), cx.KeyOfString("rep"), cx.NewString(wtf8.String(lo)))
	})
	script, err := cx.ParseScript(nil, "replaceall_surrogate.js", wtf8.String(`s.replaceAll("", rep)`))
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("replaceAll threw: %v", err)
	}
	if got, want := v.StringByteLength(), 3+4*n; got != want {
		t.Errorf("byte length = %d, want %d", got, want)
	}
}

func TestStringReplaceAllFunctionalOrderBeforeOverflow(t *testing.T) {
	if testing.Short() || limits.SmallAddressSpace {
		t.Skip("allocates strings near MaxStringLength/2 (skipped in short or small address space mode)")
	}
	t.Cleanup(runtime.GC)

	half := wtf8.String(strings.Repeat("a", limits.MaxStringLength/2+2))
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	cx.Run(func() {
		cx.Set(cx.Global(), cx.KeyOfString("half"), cx.NewString(half))
	})
	res := evalTestScript(t, cx, "replaceall_order.js", `
		const s = "x" + half + "x";
		let calls = 0;
		let errName = "";
		try {
			s.replaceAll("x", () => {
				calls++;
				if (calls === 1) return half;
				throw new TypeError("boom");
			});
		} catch (e) {
			errName = e.name;
		}
		calls + ":" + errName;
	`)
	if got, want := string(res.String()), "2:TypeError"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMapInChunksLimitedExactBudgetBeforeSuffix(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	// First chunk fills exact limit before a large boundary-free \u0344 suffix; the inner
	// normalizer must never be called with rem <= 0 or on the suffix.
	prefix := strings.Repeat("a", (1<<16)-1)
	suffix := "b" + strings.Repeat("\u0344", 1<<17)
	var calls int
	_, ok := builtin.MapInChunksLimitedForTest(cx, prefix+suffix, len(prefix), func(poller poll.Poller, s string, start, end, rem int) (string, bool) {
		calls++
		if rem <= 0 {
			t.Errorf("fLimited invoked with rem = %d", rem)
		}
		return unorm.StringLimited(poller, unicodeversion.Default(), unorm.NFD, s[start:end], rem)
	})
	if ok {
		t.Errorf("mapInChunksLimited succeeded past exact limit")
	}
	if calls != 1 {
		t.Errorf("fLimited called %d times, want 1", calls)
	}

	// Exact limit with no remaining suffix (including when the last chunk reaches len(s) inside
	// the loop) must still succeed.
	exact := strings.Repeat("a", (1<<16)+100)
	got, ok := builtin.MapInChunksLimitedForTest(cx, exact, len(exact), func(poller poll.Poller, s string, start, end, rem int) (string, bool) {
		if rem <= 0 {
			t.Errorf("fLimited invoked with rem = %d", rem)
		}
		return unorm.StringLimited(poller, unicodeversion.Default(), unorm.NFD, s[start:end], rem)
	})
	if !ok {
		t.Errorf("mapInChunksLimited failed at exact limit")
	}
	if got != exact {
		t.Errorf("mapInChunksLimited output length = %d, want %d", len(got), len(exact))
	}
}

func TestCompareNFC(t *testing.T) {
	pad := "é" + strings.Repeat("x", 4090)
	marks := strings.Repeat("\u0344\u0323", 2000)
	hi := "\xed\xa0\x80"
	nfc := func(s wtf8.String) wtf8.String {
		return wtf8.MapWellFormed(nil, s, func(p poll.Poller, part string) string {
			return unorm.String(p, unicodeversion.Default(), unorm.NFC, part)
		})
	}
	for i, pair := range [][2]string{
		{"a\u0301", "ab"},
		{pad + "a\u0301b", pad + "áb"},
		{pad + "😀\u0308", pad + "\ue000"},
		{pad + hi + "\ue000", pad + "𐀀"},
		{pad + hi + "a\u0301", pad + hi + "á"},
		{"a" + marks + "b", "ạ" + marks[2:] + "c"},
		{"a" + marks, unorm.String(nil, unicodeversion.Default(), unorm.NFC, "a"+marks)},
		{marks, marks + "\u0300"},
		{"\u1100\u1161\u11a8" + marks, "각" + marks},
	} {
		a, b := wtf8.String(pair[0]), wtf8.String(pair[1])
		want := wtf8.Compare(nil, nfc(a), nfc(b))
		if got := builtin.CompareNFC(nil, a, b); got != want {
			t.Errorf("pair %d: got %d, want %d", i, got, want)
		}
	}
}

func TestUint8ArraySharedBufferToBase64ToHexOverflowBeforeCopy(t *testing.T) {
	if testing.Short() || limits.SmallAddressSpace {
		t.Skip("allocates SharedArrayBuffer > MaxStringLength/2 (skipped in short or small address space mode)")
	}
	t.Cleanup(runtime.GC)

	// Base64 expands by 4/3 (overflows at > 3/4 MaxStringLength) and hex expands by 2x
	// (overflows at > 1/2 MaxStringLength). Use 3/4 MaxStringLength + 3 so both overflow.
	bufLen := (limits.MaxStringLength/4)*3 + 3

	var polls int
	cx, _ := engine.NewExecutionContext(poll.Func(func() {
		polls++
	}))
	builtin.Install(cx)
	setup, err := cx.ParseScript(nil, "setup.js", wtf8.String("const ta = new Uint8Array(new SharedArrayBuffer("+strconv.Itoa(bufLen)+"));"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := setup.ScriptEvaluation(); err != nil {
		t.Fatalf("setup failed: %v", err)
	}

	for _, method := range []string{"toBase64", "toHex"} {
		t.Run(method, func(t *testing.T) {
			script, err := cx.ParseScript(nil, method+".js", wtf8.String(`
				(() => {
					try {
						ta.`+method+`();
					} catch (e) {
						return e instanceof RangeError;
					}
					return false;
				})();
			`))
			if err != nil {
				t.Fatal(err)
			}
			polls = 0
			v, _, err := script.ScriptEvaluation()
			if err != nil {
				t.Fatalf("%s failed: %v", method, err)
			}
			if !value.ToBoolean(v) {
				t.Errorf("%s: expected RangeError", method)
			}
			// If elementsOf copied the SharedArrayBuffer before checking MaxStringLength,
			// it would poll hundreds of times across poll.Chunk copies.
			if polls != 0 {
				t.Errorf("%s: polls = %d, want 0 (must reject before copying SharedArrayBuffer)", method, polls)
			}
		})
	}
}

func TestStringFromCharCodeAndCodePointAllocPoll(t *testing.T) {
	n := poll.Interval + 64
	cases := []struct {
		name  string
		setup string
		code  string
	}{
		{
			name:  "FromCharCodeASCII",
			setup: fmt.Sprintf(`const args = new Array(%d).fill(65);`, n),
			code:  `String.fromCharCode.apply(null, args).length;`,
		},
		{
			name:  "FromCharCodeNonASCII",
			setup: fmt.Sprintf(`const args = new Array(%d).fill(65); args[10] = 0x3042;`, n),
			code:  `String.fromCharCode.apply(null, args).length;`,
		},
		{
			name:  "FromCodePoint",
			setup: fmt.Sprintf(`const args = new Array(%d).fill(0x1F600);`, n),
			code:  `String.fromCodePoint.apply(null, args).length;`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/Watchdog", func(t *testing.T) {
			cx, host := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(tc.setup))
			if err != nil {
				t.Fatalf("ParseScript(setup): %v", err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				t.Fatalf("setup: %v", err)
			}
			script, err := cx.ParseScript(nil, tc.name+".js", wtf8.String(tc.code))
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
				_, _, err = script.ScriptEvaluation()
			})
			if err != nil {
				t.Errorf("eval error: %v", err)
			}
			if polls == 0 {
				t.Error("polls = 0, want > 0")
			}
		})

		t.Run(tc.name+"/Interrupt", func(t *testing.T) {
			cx, host := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(tc.setup))
			if err != nil {
				t.Fatalf("ParseScript(setup): %v", err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				t.Fatalf("setup: %v", err)
			}
			script, err := cx.ParseScript(nil, tc.name+".js", wtf8.String(tc.code))
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			cause := errors.New("string alloc poll budget")
			polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
				_, _, err = script.ScriptEvaluation()
			})
			if !errors.Is(err, cause) {
				t.Errorf("eval error = %v (polls=%d), want %v", err, polls, cause)
			}
		})
	}
}

func TestDynamicStringLimitReductionCallbacks(t *testing.T) {
	prev := limits.SetStringLength(limits.MaxStringLength)
	defer limits.SetStringLength(prev)

	newContext := func(t *testing.T) *engine.ExecutionContext {
		t.Helper()
		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		cx.Run(func() {
			cx.Set(cx.Global(), cx.KeyOfString("shrinkLimit"), cx.NewFunction("shrinkLimit", func(cx *engine.ExecutionContext, _ value.Value, args []value.Value) value.Value {
				if len(args) > 0 && args[0].IsNumber() {
					limits.SetStringLength(int(args[0].Number()))
				}
				return value.Undefined
			}))
		})
		return cx
	}

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "ArrayJoin",
			src:  `["abcdef", { toString() { shrinkLimit(4); return ""; } }].join("")`,
		},
		{
			name: "TypedArrayToLocaleString",
			src: `(() => {
				const orig = Number.prototype.toLocaleString;
				let n = 0;
				Number.prototype.toLocaleString = function() {
					n++;
					if (n === 1) return "abcdef";
					shrinkLimit(4);
					return "";
				};
				try {
					return new Uint8Array([1, 2]).toLocaleString();
				} finally {
					Number.prototype.toLocaleString = orig;
				}
			})()`,
		},
		{
			name: "IteratorJoinOnDone",
			src: `(() => {
				let step = 0;
				const it = {
					next() {
						step++;
						if (step === 1) return { value: "abcdef", done: false };
						shrinkLimit(4);
						return { value: undefined, done: true };
					},
				};
				return Iterator.prototype.join.call(it, "");
			})()`,
		},
		{
			name: "IteratorJoinOnToString",
			src: `(() => {
				let closed = false;
				let step = 0;
				const it = {
					next() {
						step++;
						if (step === 1) return { value: "abcdef", done: false };
						if (step === 2) return { value: { toString() { shrinkLimit(4); return ""; } }, done: false };
						return { value: undefined, done: true };
					},
					return() {
						closed = true;
						return { done: true };
					},
				};
				try {
					Iterator.prototype.join.call(it, "");
				} catch (e) {
					if (!closed) throw new Error("iterator not closed");
					throw e;
				}
			})()`,
		},
		{
			name: "StringReplaceFunctional",
			src:  `"abcdef".replace("f", () => { shrinkLimit(4); return ""; })`,
		},
		{
			name: "StringReplaceAllFunctional",
			src:  `"abcdefX".replaceAll("X", () => { shrinkLimit(4); return ""; })`,
		},
		{
			name: "RegExpReplaceFunctional",
			src:  `"abcdef".replace(/f/g, () => { shrinkLimit(4); return ""; })`,
		},
		{
			name: "RegExpReplaceNamedGroupGetter",
			src: `(() => {
				const rx = {
					exec() {
						if (this.done) return null;
						this.done = true;
						const res = ["x"];
						res.index = 6;
						res.groups = {
							get g() {
								shrinkLimit(4);
								return "";
							},
						};
						return res;
					},
				};
				return RegExp.prototype[Symbol.replace].call(rx, "abcdefx", "$<g>");
			})()`,
		},
		{
			name: "StringHTMLAttr",
			src:  `"ab".link({ toString() { shrinkLimit(4); return "cd"; } })`,
		},
		{
			name: "StringConcatBuilder",
			src: `(() => {
				const args = [];
				for (let i = 0; i < 16; i++) args.push("a");
				args.push({ toString() { shrinkLimit(4); return ""; } });
				return "a".concat(...args);
			})()`,
		},
		{
			name: "StringRawBuilder",
			src: `(() => {
				const raw = [];
				const subs = [];
				for (let i = 0; i < 17; i++) raw.push("a");
				for (let i = 0; i < 15; i++) subs.push("");
				subs.push({ toString() { shrinkLimit(4); return ""; } });
				return String.raw({ raw }, ...subs);
			})()`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			limits.SetStringLength(limits.MaxStringLength)
			defer limits.SetStringLength(limits.MaxStringLength)
			cx := newContext(t)
			script, err := cx.ParseScript(nil, tc.name+".js", wtf8.String(`(() => { try { `+tc.src+`; return "no error"; } catch (e) { return e instanceof RangeError ? "ok" : e.name + ": " + e.message; } })()`))
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			v, _, err := script.ScriptEvaluation()
			if err != nil {
				t.Fatalf("ScriptEvaluation: %v", err)
			}
			if !v.IsString() || v.String() != "ok" {
				t.Errorf("%s = %s, want RangeError", tc.name, value.DisplayString(v))
			}
		})
	}
}

func TestMapASCIICaseDynamicStringLimit(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	setup, err := cx.ParseScript(nil, "setup.js", `
		var lower32 = "a".repeat(32);
		var upper32 = "A".repeat(32);
		var lower300 = "a".repeat(300);
		var upper300 = "A".repeat(300);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := setup.ScriptEvaluation(); err != nil {
		t.Fatal(err)
	}

	prev := limits.SetStringLength(4)
	defer limits.SetStringLength(prev)

	check, err := cx.ParseScript(nil, "check.js", `(() => {
		if (lower32.toLowerCase() !== lower32) return "lower32 unchanged failed";
		if (upper32.toUpperCase() !== upper32) return "upper32 unchanged failed";
		if (lower300.toLowerCase() !== lower300) return "lower300 unchanged failed";
		if (upper300.toUpperCase() !== upper300) return "upper300 unchanged failed";

		for (const [name, fn] of [
			["lower32.toUpperCase", () => lower32.toUpperCase()],
			["upper32.toLowerCase", () => upper32.toLowerCase()],
			["lower300.toUpperCase", () => lower300.toUpperCase()],
			["upper300.toLowerCase", () => upper300.toLowerCase()],
		]) {
			let threw = false;
			try {
				fn();
			} catch (e) {
				if (!(e instanceof RangeError)) return name + " threw " + e.name;
				threw = true;
			}
			if (!threw) return name + " did not throw";
		}
		return "ok";
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := check.ScriptEvaluation()
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsString() || v.String() != "ok" {
		t.Errorf("got %s, want ok", value.DisplayString(v))
	}
}
