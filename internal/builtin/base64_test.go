// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestNewOwnedArrayBufferObject(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	proto := cx.Intrinsic(value.IntrinsicArrayBufferPrototype)

	nilObj := cx.NewOwnedArrayBufferObject(proto, nil)
	nilAB := value.ArrayBufferData(value.ObjectValue(nilObj))
	if nilAB == nil || nilAB.IsDetached() || nilAB.ByteLength() != 0 || nilAB.Bytes() == nil {
		t.Fatalf("nil data: got detached=%v len=%d bytesNil=%v", nilAB.IsDetached(), nilAB.ByteLength(), nilAB.Bytes() == nil)
	}

	raw := []byte{1, 2, 3, 4}
	ownedObj := cx.NewOwnedArrayBufferObject(proto, raw)
	ownedAB := value.ArrayBufferData(value.ObjectValue(ownedObj))
	if ownedAB == nil || ownedAB.IsDetached() || ownedAB.ByteLength() != len(raw) {
		t.Fatalf("owned data: got detached=%v len=%d", ownedAB.IsDetached(), ownedAB.ByteLength())
	}
	if &ownedAB.Bytes()[0] != &raw[0] {
		t.Errorf("NewOwnedArrayBufferObject copied backing slice instead of adopting it")
	}
}

func BenchmarkUint8ArrayBase64(b *testing.B) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "ToBase64/OmittedOptions",
			src:  `u8.toBase64()`,
		},
		{
			name: "ToBase64/EmptyOptions",
			src:  `u8.toBase64(emptyOpts)`,
		},
		{
			name: "FromBase64/OmittedOptions",
			src:  `Uint8Array.fromBase64(encoded)`,
		},
		{
			name: "FromBase64/EmptyOptions",
			src:  `Uint8Array.fromBase64(encoded, emptyOpts)`,
		},
		{
			name: "SetFromBase64/OmittedOptions",
			src:  `dst.setFromBase64(encoded)`,
		},
		{
			name: "SetFromBase64/EmptyOptions",
			src:  `dst.setFromBase64(encoded, emptyOpts)`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(`
				var u8 = new Uint8Array([72, 101, 108, 108, 111, 44, 32, 87, 111, 114, 108, 100, 33, 0, 1, 2]);
				var encoded = u8.toBase64();
				var dst = new Uint8Array(u8.length);
				var emptyOpts = {};
			`))
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				b.Fatal(err)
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

func BenchmarkUint8ArrayHex(b *testing.B) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "ToHex",
			src:  `u8.toHex()`,
		},
		{
			name: "FromHex",
			src:  `Uint8Array.fromHex(encoded)`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(`
				var u8 = new Uint8Array([72, 101, 108, 108, 111, 44, 32, 87, 111, 114, 108, 100, 33, 0, 1, 2]);
				var encoded = u8.toHex();
			`))
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				b.Fatal(err)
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

func TestBase64HexInterrupt(t *testing.T) {
	cause := errors.New("decode-stop")
	for _, tc := range []struct {
		name string
		src  string
		in   wtf8.String
	}{
		{
			name: "fromBase64_whitespace",
			src:  `(function(s) { return Uint8Array.fromBase64(s); })`,
			in:   wtf8.String(strings.Repeat(" ", 1<<20)),
		},
		{
			name: "fromBase64_trailing_whitespace",
			src:  `(function(s) { return Uint8Array.fromBase64(s); })`,
			in:   wtf8.String("AA==" + strings.Repeat(" ", 1<<20)),
		},
		{
			name: "fromHex_non_ascii",
			src:  `(function(s) { return Uint8Array.fromHex(s); })`,
			in:   wtf8.String(strings.Repeat("あ", 1<<18)),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			s, err := cx.ParseScript(nil, "test.js", wtf8.String(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			fn, _, err := s.ScriptEvaluation()
			if err != nil {
				t.Fatal(err)
			}
			arg := cx.NewString(tc.in)
			cx.Interrupt(cause)
			_, err = cx.HostCall(fn, value.Undefined, []value.Value{arg})
			if !errors.Is(err, cause) {
				t.Errorf("%s: err = %v, want %v", tc.name, err, cause)
			}
		})
	}
}

func TestBase64HexEarlyFailureBoundedCap(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	bigInvalidB64 := wtf8.String("!" + strings.Repeat("a", 1<<20))
	if got := builtin.FromBase64CapForTest(cx, bigInvalidB64); got > builtin.MaxInitialDecodeCap {
		t.Errorf("fromBase64 invalid cap = %d, want <= %d", got, builtin.MaxInitialDecodeCap)
	}
	bigWhitespaceB64 := wtf8.String(strings.Repeat(" ", 1<<20))
	if got := builtin.FromBase64CapForTest(cx, bigWhitespaceB64); got > builtin.MaxInitialDecodeCap {
		t.Errorf("fromBase64 whitespace cap = %d, want <= %d", got, builtin.MaxInitialDecodeCap)
	}
	bigInvalidHex := cx.NewString(wtf8.String("zz" + strings.Repeat("a", 1<<20)))
	if got := builtin.FromHexCapForTest(cx, bigInvalidHex); got > builtin.MaxInitialDecodeCap {
		t.Errorf("fromHex invalid cap = %d, want <= %d", got, builtin.MaxInitialDecodeCap)
	}
}

func TestBase64HexBufferLengthLimit(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	t.Run("SyntaxErrorPrecedenceAndRangeError", func(t *testing.T) {
		prev := limits.SetBufferLength(4)
		defer limits.SetBufferLength(prev)

		cases := []struct {
			name string
			src  string
			want string
		}{
			{
				name: "fromBase64_fits",
				src:  `Uint8Array.fromBase64("AAAA").length === 3 ? "ok" : "wrong"`,
				want: "ok",
			},
			{
				name: "fromBase64_overflow",
				src:  `Uint8Array.fromBase64("AAAAAAAA")`,
				want: "RangeError",
			},
			{
				name: "fromBase64_overflow_then_invalid_char",
				src:  `Uint8Array.fromBase64("AAAAAAAA!!!!")`,
				want: "SyntaxError",
			},
			{
				name: "fromBase64_overflow_then_strict_padding_bits",
				src:  `Uint8Array.fromBase64("AAAAAAAAAB==", { lastChunkHandling: "strict" })`,
				want: "SyntaxError",
			},
			{
				name: "fromHex_fits",
				src:  `Uint8Array.fromHex("00112233").length === 4 ? "ok" : "wrong"`,
				want: "ok",
			},
			{
				name: "fromHex_overflow",
				src:  `Uint8Array.fromHex("0011223344")`,
				want: "RangeError",
			},
			{
				name: "fromHex_overflow_then_invalid_char",
				src:  `Uint8Array.fromHex("0011223344zz")`,
				want: "SyntaxError",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				script, err := cx.ParseScript(nil, tc.name+".js", wtf8.String(`(() => { try { return `+tc.src+`; } catch (e) { return e.name; } })()`))
				if err != nil {
					t.Fatalf("ParseScript: %v", err)
				}
				v, _, err := script.ScriptEvaluation()
				if err != nil {
					t.Fatalf("ScriptEvaluation: %v", err)
				}
				if !v.IsString() || string(v.String()) != tc.want {
					t.Errorf("%s = %s, want %s", tc.name, value.DisplayString(v), tc.want)
				}
			})
		}
	})

	t.Run("BoundedAllocationUnderSmallLimit", func(t *testing.T) {
		bigB64 := wtf8.String(strings.Repeat("AAAA", 1<<14))
		bigHex := cx.NewString(wtf8.String(strings.Repeat("ab", 1<<14)))
		prev := limits.SetBufferLength(16)
		defer limits.SetBufferLength(prev)

		if got := builtin.FromBase64CapForTest(cx, bigB64); got > 16 {
			t.Errorf("fromBase64 cap under BufferLength(16) = %d, want <= 16", got)
		}
		if got := builtin.FromHexCapForTest(cx, bigHex); got > 16 {
			t.Errorf("fromHex cap under BufferLength(16) = %d, want <= 16", got)
		}
	})
}
