// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package json_test

import (
	"errors"
	"fmt"
	"math/big"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/json"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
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
		got, end, _, ok := json.ScanString(nil, tt.text, 0, &b)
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
			text: `true`,
			pos:  4,
			ok:   true,
		},
		{
			text: `false`,
			pos:  5,
			ok:   true,
		},
		{
			text: `null`,
			pos:  4,
			ok:   true,
		},
		{
			text: `"x\n\u0041"`,
			pos:  11,
			ok:   true,
		},
		{
			text: `{}`,
			pos:  0,
		},
		{
			text: `[]`,
			pos:  0,
		},
		{
			text: ` 1`,
			pos:  0,
		},
		{
			text: `1 2`,
			pos:  1,
		},
		{
			text: `truefalse`,
			pos:  4,
		},
		{
			text: `""`,
			pos:  2,
			ok:   true,
		},
		{
			text: `"unterminated`,
			pos:  13,
		},
		{
			text: ``,
			pos:  0,
		},
	}
	for _, tt := range tests {
		if pos, ok := json.Valid(nil, tt.text); pos != tt.pos || ok != tt.ok {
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
		f, end, ok := json.ScanNumber(poll.Func(func() { polls++ }), wtf8.String(s), 0)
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
		{text: `-`, pos: 1, ok: false},
		{text: `01`, pos: 1, ok: false},
		{text: `1.`, pos: 2, ok: false},
		{text: `1e`, pos: 2, ok: false},
		{text: `1e+`, pos: 3, ok: false},
		{text: `1.2.3`, pos: 3, ok: false},
	}
	for _, tt := range tests {
		if pos, ok := json.Valid(nil, tt.text); pos != tt.pos || ok != tt.ok {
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
		got, end, ok := json.ScanNumber(nil, tc.s, 0)
		if !ok || end != len(tc.s) || got != tc.want {
			t.Errorf("ScanNumber(%q) = (%v, %d, %v), want (%v, %d, true)", tc.s, got, end, ok, tc.want, len(tc.s))
		}
	}
}

func TestValidPolls(t *testing.T) {
	cases := []struct {
		name string
		text wtf8.String
	}{
		{name: "string", text: wtf8.String(`"` + strings.Repeat("a", 1<<17) + `"`)},
		{name: "escaped_string", text: wtf8.String(`"` + strings.Repeat(`\u0041`, 1<<15) + `"`)},
		{name: "number", text: wtf8.String(strings.Repeat("9", 1<<17))},
	}
	for _, tc := range cases {
		polls := 0
		if _, ok := json.Valid(poll.Func(func() { polls++ }), tc.text); !ok {
			t.Errorf("%s: Valid returned false", tc.name)
		}
		if polls == 0 {
			t.Errorf("%s: Valid did not call poll", tc.name)
		}
	}
}

func TestParsePolls(t *testing.T) {
	cases := []struct {
		name string
		text wtf8.String
	}{
		{"whitespace", wtf8.String(strings.Repeat(" ", 1<<17) + "0")},
		{"plain_string", wtf8.String(`"` + strings.Repeat("a", 1<<17) + `"`)},
		{"escaped_string", wtf8.String(`"` + strings.Repeat(`\u0041`, 1<<15) + `"`)},
		{"nesting", wtf8.String(strings.Repeat("[", 2048) + "0" + strings.Repeat("]", 2048))},
	}
	sentinel := errors.New("interrupted")
	for _, tc := range cases {
		cx, host := engine.NewExecutionContext(nil)
		host.Interrupt(sentinel)
		var p json.Parser
		interrupted := false
		func() {
			defer func() {
				if r := recover(); r != nil {
					if sig, ok := r.(*value.InterruptSignal); ok && sig.Cause == sentinel {
						interrupted = true
						return
					}
					panic(r)
				}
			}()
			p.Parse(cx, tc.text)
		}()
		if !interrupted {
			t.Errorf("%s: Parser.Parse did not poll", tc.name)
		}
	}
}

func BenchmarkValidNumbers(b *testing.B) {
	text := wtf8.String("[" + strings.Repeat("3.14159265358979323846,-1.234567890123456789e+100,0.00000000000000000000000001,", 200) + "0]")
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := json.Valid(nil, text); !ok {
			b.Fatal("expected valid JSON")
		}
	}
}

func BenchmarkScanNumberHighPrecFloat(b *testing.B) {
	s := wtf8.String("3.14159265358979323846e-100")
	b.ReportAllocs()
	for b.Loop() {
		if _, _, ok := json.ScanNumber(nil, s, 0); !ok {
			b.Fatal("expected valid number")
		}
	}
}

func BenchmarkStringifyIndent(b *testing.B) {
	cx, _ := engine.NewExecutionContext(nil)
	var p json.Parser
	nested := p.Parse(cx, wtf8.String(`{"a":[1,2,3,{"b":{"c":[4,5,6],"d":{"e":7,"f":"hello"}}},{"g":[8,9,10]}],"h":{"i":[1,2,3,4,5],"j":{"k":{"l":true}}}}`))
	for _, tc := range []struct {
		name  string
		space value.Value
	}{
		{name: "Spaces", space: value.Number(2)},
		{name: "SurrogateJoin", space: cx.NewString(wtf8Of(0xDC00, 0xD800))},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var s json.Stringifier
			b.ReportAllocs()
			for b.Loop() {
				_ = s.Stringify(cx, nested, value.Undefined, tc.space)
			}
		})
	}
}

func BenchmarkStringifyRawJSON(b *testing.B) {
	cx, _ := engine.NewExecutionContext(nil)
	elems := make([]value.Value, 200)
	for i := range elems {
		elems[i] = json.RawJSON(cx, cx.NewString("12345"))
	}
	v := value.ObjectValue(cx.NewArray(elems))
	var s json.Stringifier
	b.ReportAllocs()
	for b.Loop() {
		_ = s.Stringify(cx, v, value.Undefined, value.Undefined)
	}
}

func BenchmarkStringifySparseArray(b *testing.B) {
	cx, _ := engine.NewExecutionContext(nil)
	arr := cx.NewArray(nil)
	cx.Set(arr, value.NamedKey(cx.Intern("length")), value.Number(200))
	for i := 0; i < 200; i += 10 {
		cx.CreateDataPropertyOrThrow(arr, value.IndexKey(uint32(i)), value.Number(float64(i)))
	}
	v := value.ObjectValue(arr)
	var s json.Stringifier
	b.ReportAllocs()
	for b.Loop() {
		_ = s.Stringify(cx, v, value.Undefined, value.Undefined)
	}
}

func TestStringifyArray(t *testing.T) {
	t.Run("PollsOnLongDenseArray", func(t *testing.T) {
		cx, host := engine.NewExecutionContext(nil)
		elems := make([]value.Value, 2048)
		for i := range elems {
			elems[i] = value.Number(float64(i))
		}
		arr := value.ObjectValue(cx.NewArray(elems))
		sentinel := errors.New("interrupted")
		host.Interrupt(sentinel)
		var s json.Stringifier
		interrupted := false
		func() {
			defer func() {
				if r := recover(); r != nil {
					if sig, ok := r.(*value.InterruptSignal); ok && sig.Cause == sentinel {
						interrupted = true
						return
					}
					panic(r)
				}
			}()
			_ = s.Stringify(cx, arr, value.Undefined, value.Undefined)
		}()
		if !interrupted {
			t.Errorf("Stringify did not poll on long dense array")
		}
	})

	t.Run("LongStringInDenseArrayPolls", func(t *testing.T) {
		cx, host := engine.NewExecutionContext(nil)
		longStr := cx.NewString(wtf8.String(strings.Repeat("a", (1<<20)+16)))
		arr := value.ObjectValue(cx.NewArray([]value.Value{longStr}))
		sentinel := errors.New("interrupted")
		host.Interrupt(sentinel)
		var s json.Stringifier
		interrupted := false
		func() {
			defer func() {
				if r := recover(); r != nil {
					if sig, ok := r.(*value.InterruptSignal); ok && sig.Cause == sentinel {
						interrupted = true
						return
					}
					panic(r)
				}
			}()
			_ = s.Stringify(cx, arr, value.Undefined, value.Undefined)
		}()
		if !interrupted {
			t.Errorf("Stringify did not poll when escaping long string in dense array")
		}
	})
}

func BenchmarkStringifyDenseArray(b *testing.B) {
	const n = 1000
	cx, _ := engine.NewExecutionContext(nil)

	ints := make([]value.Value, n)
	floats := make([]value.Value, n)
	shortStrs := make([]value.Value, n)
	longStrs := make([]value.Value, n)
	bools := make([]value.Value, n)
	mixed := make([]value.Value, n)
	for i := range n {
		ints[i] = value.Number(float64(i))
		floats[i] = value.Number(float64(i) + 0.25)
		shortStrs[i] = cx.NewString("item")
		longStrs[i] = cx.NewString("a somewhat longer plain string")
		bools[i] = value.Bool(i%2 == 0)
		switch i % 5 {
		case 0:
			mixed[i] = value.Number(float64(i))
		case 1:
			mixed[i] = cx.NewString("val")
		case 2:
			mixed[i] = value.Bool(i%2 == 0)
		case 3:
			mixed[i] = value.Null
		case 4:
			mixed[i] = value.Undefined
		}
	}

	cases := []struct {
		name string
		val  value.Value
	}{
		{"Ints", value.ObjectValue(cx.NewArray(ints))},
		{"Floats", value.ObjectValue(cx.NewArray(floats))},
		{"ShortStrings", value.ObjectValue(cx.NewArray(shortStrs))},
		{"LongStrings", value.ObjectValue(cx.NewArray(longStrs))},
		{"Bools", value.ObjectValue(cx.NewArray(bools))},
		{"MixedPrimitives", value.ObjectValue(cx.NewArray(mixed))},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			var s json.Stringifier
			b.ReportAllocs()
			for b.Loop() {
				_ = s.Stringify(cx, tc.val, value.Undefined, value.Undefined)
			}
		})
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

func TestParseValueStringBacking(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	var p json.Parser

	// Small owned source: unescaped string shares backing.
	smallOwned := cx.NewOwnedString(wtf8.String(`"` + strings.Repeat("a", 100) + `"`))
	gotSmall := p.ParseValue(cx, smallOwned)
	if !sharesBacking(smallOwned.String(), gotSmall.String()) {
		t.Error("ParseValue on small owned source did not share backing for unescaped string")
	}

	// Large source: unescaped 100-byte string detaches so it does not pin the source.
	large := cx.NewOwnedString(wtf8.String(`"` + strings.Repeat("a", 100) + `"` + strings.Repeat(" ", 5000)))
	gotLarge := p.ParseValue(cx, large)
	if sharesBacking(large.String(), gotLarge.String()) {
		t.Error("ParseValue on large source unexpectedly shared backing for 100-byte string")
	}

	// Escaped string from small owned source: freshly built, does not share source backing.
	escapedSrc := cx.NewOwnedString(wtf8.String(`"\u00e9` + strings.Repeat("x", 100) + `"`))
	gotEscaped := p.ParseValue(cx, escapedSrc)
	if sharesBacking(escapedSrc.String(), gotEscaped.String()) {
		t.Error("ParseValue on escaped string unexpectedly shared source backing")
	}
	if got, want := gotEscaped.StringLengthUnpolled(), 101; got != want {
		t.Errorf("ParseValue on escaped non-ASCII string length = %d, want %d", got, want)
	}
}

func TestStringifyObjectValueBeforeKey(t *testing.T) {
	t.Run("oversized_key_omitted_or_value_throws_first", func(t *testing.T) {
		if testing.Short() || limits.SmallAddressSpace {
			t.Skip("allocates a large key near MaxStringLength/6 (skipped in short or small address space mode)")
		}
		t.Cleanup(runtime.GC)

		cx, _ := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		var s json.Stringifier
		keyText := wtf8.String(strings.Repeat("\x00", limits.MaxStringLength/6+1))
		key := cx.Intern(keyText)

		// Omitted values (undefined, symbol, callable) must skip quoting key.
		omittedVals := []struct {
			name string
			val  value.Value
		}{
			{
				name: "undefined",
				val:  value.Undefined,
			},
			{
				name: "symbol",
				val:  value.ObjectValue(cx.NewSymbol("s", true)),
			},
			{
				name: "function",
				val: cx.NewFunction("f", func(*engine.ExecutionContext, value.Value, []value.Value) value.Value {
					return value.Undefined
				}),
			},
		}
		for _, tc := range omittedVals {
			o := cx.NewOrdinaryObject()
			cx.Define(o, key, tc.val, value.FlagsData)
			got := s.Stringify(cx, value.ObjectValue(o), value.Undefined, value.Undefined)
			if string(got.String()) != "{}" {
				t.Errorf("%s: got %q, want \"{}\"", tc.name, got.String())
			}
		}

		stringifyErrName := func(o *value.Object) string {
			t.Helper()
			fn := cx.NewFunction("run", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
				return s.Stringify(cx, value.ObjectValue(o), value.Undefined, value.Undefined)
			})
			cx.Run(func() {
				cx.Set(cx.Global(), cx.KeyOfString("runStringify"), fn)
			})
			sc, err := cx.ParseScript(nil, "catch.js", wtf8.String(`
				(() => {
					try {
						runStringify();
						return "";
					} catch (e) {
						return e.name;
					}
				})();
			`))
			if err != nil {
				t.Fatal(err)
			}
			v, _, err := sc.ScriptEvaluation()
			if err != nil {
				t.Fatalf("ScriptEvaluation: %v", err)
			}
			return string(v.String())
		}

		// BigInt value must throw TypeError before key quoting throws RangeError.
		oBig := cx.NewOrdinaryObject()
		cx.Define(oBig, key, cx.NewBigInt(big.NewInt(1)), value.FlagsData)
		if name := stringifyErrName(oBig); name != "TypeError" {
			t.Errorf("BigInt error name = %q, want \"TypeError\"", name)
		}

		// Throwing toJSON must throw its own error before key quoting throws RangeError.
		oToJSON := cx.NewOrdinaryObject()
		inner := cx.NewOrdinaryObject()
		cx.Define(inner, cx.Intern("toJSON"), cx.NewFunction("toJSON", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
			cx.ThrowTypeError("boom")
			return value.Undefined
		}), value.FlagsData)
		cx.Define(oToJSON, key, value.ObjectValue(inner), value.FlagsData)
		if name := stringifyErrName(oToJSON); name != "TypeError" {
			t.Errorf("toJSON error name = %q, want \"TypeError\"", name)
		}

		// A serializable value with the oversized key still throws RangeError.
		oNum := cx.NewOrdinaryObject()
		cx.Define(oNum, key, value.Number(1), value.FlagsData)
		if name := stringifyErrName(oNum); name != "RangeError" {
			t.Errorf("oversized key error name = %q, want \"RangeError\"", name)
		}
	})
}

func TestStringifyIndentLimit(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	var p json.Parser
	v := p.Parse(cx, `[{"a":[0]}]`)
	gap := wtf8.String(strings.Repeat("\uFFFF", 10))
	space := cx.NewString(gap)
	var s json.Stringifier
	want := s.Stringify(cx, v, value.Undefined, space).String()
	if got := json.StringifyLimit(cx, v, space, len(want)).String(); got != want {
		t.Errorf("at limit: got %q, want %q", got, want)
	}
	// The inner array's closing indentation starts after its only value.
	for _, limit := range []int{len(gap), strings.Index(string(want), "0") + 1 + len(gap)} {
		fn := cx.NewFunction("stringify", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
			return json.StringifyLimit(cx, v, space, limit)
		})
		_, err := cx.HostCall(fn, value.Undefined, nil)
		if e, ok := errors.AsType[*value.Error](err); !ok || !e.Value.IsObject() || cx.ProtoOf(e.Value.Object()) != cx.Intrinsic(value.IntrinsicRangeErrorPrototype) {
			t.Errorf("limit %d: got %v, want RangeError", limit, err)
		}
	}
}

func TestStringifyDeepObjectArrayReplacer(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	const (
		depth       = 200
		numReplacer = 2000
	)
	nextKey := cx.Intern("next")
	cur := cx.NewOrdinaryObject()
	for range depth {
		outer := cx.NewOrdinaryObject()
		cx.Define(outer, nextKey, value.ObjectValue(cur), value.FlagsData)
		cur = outer
	}

	props := make([]value.Value, numReplacer)
	props[0] = cx.NewString("next")
	for i := 1; i < numReplacer; i++ {
		props[i] = cx.NewString(wtf8.String("k" + strconv.Itoa(i)))
	}
	replacer := value.ObjectValue(cx.NewArray(props))

	var s json.Stringifier
	got := s.Stringify(cx, value.ObjectValue(cur), replacer, value.Undefined).String()
	want := wtf8.String(strings.Repeat(`{"next":`, depth) + `{}` + strings.Repeat(`}`, depth))
	if got != want {
		t.Errorf("got len=%d, want len=%d", len(got), len(want))
	}
	keysCap, getCachesCap := s.ScratchCaps()
	if keysCap != 0 {
		t.Errorf("keysCap = %d, want 0 (w.props must not be copied into w.keys)", keysCap)
	}
	if getCachesCap > 2*numReplacer {
		t.Errorf("getCachesCap = %d, want <= %d (must not scale with depth * len(replacer))", getCachesCap, 2*numReplacer)
	}
}

func TestStringifyProxyArrayReplacerLimit(t *testing.T) {
	prev := value.SetMaxValueSliceLen(128)
	defer value.SetMaxValueSliceLen(prev)

	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	script, err := cx.ParseScript(nil, "proxy_replacer_limit.js", `
		const replacer = new Proxy([], {
			get(target, prop) {
				if (prop === "length") return 1000;
				return "k" + String(prop);
			}
		});
		let threw = false;
		try {
			JSON.stringify({ k0: 1 }, replacer);
		} catch (e) {
			threw = e instanceof RangeError;
		}
		threw;
	`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	if !v.IsBool() || !value.ToBoolean(v) {
		t.Errorf("Proxy Array replacer past limit: got %v, want RangeError", v)
	}
}

func TestParseDeepNestingWithoutReviver(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	depth := limits.MaxJSONDepth + 1
	cases := []struct {
		name string
		src  wtf8.String
	}{
		{
			name: "array",
			src:  wtf8.String(strings.Repeat("[", depth) + "0" + strings.Repeat("]", depth)),
		},
		{
			name: "object",
			src:  wtf8.String(strings.Repeat(`{"a":`, depth) + "0" + strings.Repeat("}", depth)),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p json.Parser
			fn := cx.NewFunction("parse", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
				return p.Parse(cx, tc.src)
			})
			_, err := cx.HostCall(fn, value.Undefined, nil)
			if e, ok := errors.AsType[*value.Error](err); !ok || !e.Value.IsObject() || cx.ProtoOf(e.Value.Object()) != cx.Intrinsic(value.IntrinsicRangeErrorPrototype) {
				t.Errorf("Parse(%s, depth=%d) = %v, want RangeError", tc.name, depth, err)
			}
		})
	}
}

func TestParseReviverDuplicateKeys(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	const dupCount = 100001
	var b strings.Builder
	b.Grow(dupCount*6 + 16)
	b.WriteByte('{')
	for i := 1; i <= dupCount; i++ {
		if i > 1 {
			b.WriteByte(',')
		}
		b.WriteString(`"a":`)
		b.WriteString(strconv.Itoa(i))
	}
	b.WriteByte('}')
	srcVal := cx.NewString(wtf8.String(b.String()))

	var (
		p            json.Parser
		keysLen      int
		entriesLen   int
		indexLen     int
		gotVal       float64
		gotSource    wtf8.String
		reviverCalls int
	)
	reviver := cx.NewFunction("reviver", func(cx *engine.ExecutionContext, _ value.Value, args []value.Value) value.Value {
		if len(args) >= 3 && args[0].String() == "a" {
			reviverCalls++
			gotVal = args[1].Number()
			srcProp := cx.Get(args[2].Object(), cx.KeyOfString("source"))
			if srcProp.IsString() {
				gotSource = srcProp.String()
			}
		}
		return args[1]
	})
	fn := cx.NewFunction("run", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
		v, rec := p.ParseValueWithRecord(cx, srcVal)
		keysLen, entriesLen, indexLen = rec.ObjectRecordStats()
		return json.Revive(cx, srcVal, v, rec, reviver.Object())
	})
	if _, err := cx.HostCall(fn, value.Undefined, nil); err != nil {
		t.Fatalf("HostCall: %v", err)
	}
	if keysLen != 0 || entriesLen != 0 || indexLen != 1 {
		t.Errorf("ObjectRecordStats = (keys=%d, entries=%d, index=%d), want (0, 0, 1)", keysLen, entriesLen, indexLen)
	}
	if reviverCalls != 1 {
		t.Errorf("reviver calls for 'a' = %d, want 1", reviverCalls)
	}
	if gotVal != float64(dupCount) {
		t.Errorf("reviver value for 'a' = %v, want %d", gotVal, dupCount)
	}
	if wantSource := wtf8.String(strconv.Itoa(dupCount)); gotSource != wantSource {
		t.Errorf("reviver context.source for 'a' = %q, want %q", gotSource, wantSource)
	}
}

func TestParseReviverInterrupt(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	const count = 20000
	var b strings.Builder
	b.WriteByte('{')
	for i := range count {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"a":1`)
	}
	b.WriteByte('}')
	srcVal := cx.NewString(wtf8.String(b.String()))

	cause := errors.New("json-parse-reviver-stop")
	cx.Interrupt(cause)
	var p json.Parser
	fn := cx.NewFunction("parse", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
		v, _ := p.ParseValueWithRecord(cx, srcVal)
		return v
	})
	_, err := cx.HostCall(fn, value.Undefined, nil)
	if !errors.Is(err, cause) {
		t.Errorf("ParseValueWithRecord error = %v, want %v", err, cause)
	}
}

func TestParseEmptyContainerMaxDepth(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	isRangeError := func(err error) bool {
		e, ok := errors.AsType[*value.Error](err)
		return ok && e.Value.IsObject() && cx.ProtoOf(e.Value.Object()) == cx.Intrinsic(value.IntrinsicRangeErrorPrototype)
	}

	makeNested := func(depth int, array bool, inner string) wtf8.String {
		if array {
			return wtf8.String(strings.Repeat("[", depth) + inner + strings.Repeat("]", depth))
		}
		return wtf8.String(strings.Repeat(`{"a":`, depth-1) + "{" + inner + "}" + strings.Repeat("}", depth-1))
	}

	cases := []struct {
		name  string
		array bool
		inner string
	}{
		{
			name:  "empty array",
			array: true,
			inner: "",
		},
		{
			name:  "non-empty array",
			array: true,
			inner: "0",
		},
		{
			name:  "empty object",
			array: false,
			inner: "",
		},
		{
			name:  "non-empty object",
			array: false,
			inner: `"a":1`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p json.Parser
			atLimit := makeNested(limits.MaxJSONDepth, tc.array, tc.inner)
			fnOK := cx.NewFunction("parseOK", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
				return p.Parse(cx, atLimit)
			})
			if _, err := cx.HostCall(fnOK, value.Undefined, nil); err != nil {
				t.Errorf("Parse at MaxJSONDepth (%d): unexpected error %v", limits.MaxJSONDepth, err)
			}

			overLimit := makeNested(limits.MaxJSONDepth+1, tc.array, tc.inner)
			fnFail := cx.NewFunction("parseFail", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
				return p.Parse(cx, overLimit)
			})
			if _, err := cx.HostCall(fnFail, value.Undefined, nil); !isRangeError(err) {
				t.Errorf("Parse at MaxJSONDepth+1 (%d): got %v, want RangeError", limits.MaxJSONDepth+1, err)
			}
		})
	}
}

func TestReentrantJSONDepthLimit(t *testing.T) {
	half := limits.MaxJSONDepth/2 + 10
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "stringify toJSON reentrancy",
			src: fmt.Sprintf(`
				function makeChain(n, leaf) {
					let o = leaf;
					for (let i = 0; i < n; i++) o = { a: o };
					return o;
				}
				const inner = makeChain(%d, {});
				const outer = makeChain(%d, { toJSON() { return JSON.stringify(inner); } });
				let threw = false;
				try {
					JSON.stringify(outer);
				} catch (e) {
					threw = e instanceof RangeError;
				}
				threw;
			`, half, half),
		},
		{
			name: "stringify getter reentrancy",
			src: fmt.Sprintf(`
				function makeChain(n, leaf) {
					let o = leaf;
					for (let i = 0; i < n; i++) o = { a: o };
					return o;
				}
				const inner = makeChain(%d, {});
				const leaf = {};
				Object.defineProperty(leaf, "x", {
					enumerable: true,
					get() { return JSON.stringify(inner); },
				});
				const outer = makeChain(%d, leaf);
				let threw = false;
				try {
					JSON.stringify(outer);
				} catch (e) {
					threw = e instanceof RangeError;
				}
				threw;
			`, half, half),
		},
		{
			name: "parse reviver reentrancy",
			src: fmt.Sprintf(`
				const text = "[".repeat(%d) + "1" + "]".repeat(%d);
				let entered = false;
				let threw = false;
				try {
					JSON.parse(text, function(k, v) {
						if (v === 1 && !entered) {
							entered = true;
							JSON.parse(text, function(k2, v2) { return v2; });
						}
						return v;
					});
				} catch (e) {
					threw = e instanceof RangeError;
				}
				threw;
			`, half, half),
		},
		{
			name: "mutual stringify and parse reviver reentrancy",
			src: fmt.Sprintf(`
				function makeChain(n, leaf) {
					let o = leaf;
					for (let i = 0; i < n; i++) o = { a: o };
					return o;
				}
				const text = "[".repeat(%d) + "1" + "]".repeat(%d);
				const outer = makeChain(%d, {
					toJSON() {
						return JSON.parse(text, function(k, v) { return v; });
					}
				});
				let threw = false;
				try {
					JSON.stringify(outer);
				} catch (e) {
					threw = e instanceof RangeError;
				}
				threw;
			`, half, half, half),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			script, err := cx.ParseScript(nil, tc.name+".js", wtf8.String(tc.src))
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			v, _, err := script.ScriptEvaluation()
			if err != nil {
				t.Fatalf("ScriptEvaluation: %v", err)
			}
			if !v.IsBool() || !value.ToBoolean(v) {
				t.Errorf("%s: got %v, want true (RangeError caught)", tc.name, v)
			}
			if got := cx.JSONDepth(); got != 0 {
				t.Errorf("%s: JSONDepth after unwind = %d, want 0", tc.name, got)
			}
		})
	}
}

func TestParseDetachesUnescapedStringFromLargeSource(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	var p json.Parser
	small := strings.Repeat("s", 500)
	src := wtf8.String(`{"a":"` + small + `","pad":"` + strings.Repeat("p", 8192) + `"}`)
	v := p.Parse(cx, src)
	aVal := cx.GetV(v, cx.Intern("a"))
	got := string(aVal.String())
	if got != small {
		t.Fatalf("parsed a len = %d, want %d", len(got), len(small))
	}
	srcBase := uintptr(unsafe.Pointer(unsafe.StringData(string(src))))
	gotBase := uintptr(unsafe.Pointer(unsafe.StringData(got)))
	if gotBase >= srcBase && gotBase+uintptr(len(got)) <= srcBase+uintptr(len(src)) {
		t.Error("Parser.Parse unescaped string retained large JSON source backing buffer")
	}
}

func TestStringifyArrayLengthLimit(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	isRangeError := func(err error) bool {
		e, ok := errors.AsType[*value.Error](err)
		return ok && e.Value.IsObject() && cx.ProtoOf(e.Value.Object()) == cx.Intrinsic(value.IntrinsicRangeErrorPrototype)
	}

	evalProxy := func(length int64) (proxy value.Value, getCount func() int) {
		sc, err := cx.ParseScript(nil, "proxy.js", wtf8.String(fmt.Sprintf(`
			(() => {
				let count = 0;
				const proxy = new Proxy([], {
					get(target, prop) {
						if (prop === "length") return %d;
						if (prop === "toJSON") return undefined;
						count++;
						return 0;
					},
				});
				return { proxy, getCount() { return count; } };
			})();
		`, length)))
		if err != nil {
			t.Fatalf("ParseScript: %v", err)
		}
		res, _, err := sc.ScriptEvaluation()
		if err != nil {
			t.Fatalf("ScriptEvaluation: %v", err)
		}
		proxy = cx.GetV(res, cx.Intern("proxy"))
		getCountFn := cx.GetV(res, cx.Intern("getCount"))
		return proxy, func() int {
			v, err := cx.HostCall(getCountFn, value.Undefined, nil)
			if err != nil {
				t.Fatalf("getCount: %v", err)
			}
			return int(v.Number())
		}
	}

	// Compact output: 2*n + 1 == avail succeeds; 2*n + 1 > avail fails without element get traps.
	proxy3, gets3 := evalProxy(3)
	got := json.StringifyLimit(cx, proxy3, value.Undefined, 7).String()
	if want := wtf8.String("[0,0,0]"); got != want {
		t.Errorf("exact compact limit: got %q, want %q", got, want)
	}
	if n := gets3(); n != 3 {
		t.Errorf("exact compact limit: element gets = %d, want 3", n)
	}

	proxy3Fail, gets3Fail := evalProxy(3)
	fn := cx.NewFunction("stringify", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
		return json.StringifyLimit(cx, proxy3Fail, value.Undefined, 6)
	})
	if _, err := cx.HostCall(fn, value.Undefined, nil); !isRangeError(err) {
		t.Errorf("compact over limit: got %v, want RangeError", err)
	}
	if n := gets3Fail(); n != 0 {
		t.Errorf("compact over limit: element gets = %d, want 0", n)
	}

	// Empty array at exact limit (len(w.buf) == w.limit - 2) succeeds, including when nested.
	empty := value.ObjectValue(cx.NewArray(nil))
	if got := json.StringifyLimit(cx, empty, value.Undefined, 2).String(); got != "[]" {
		t.Errorf("empty array at limit 2: got %q, want \"[]\"", got)
	}
	nestedEmpty := value.ObjectValue(cx.NewArray([]value.Value{empty}))
	if got := json.StringifyLimit(cx, nestedEmpty, value.Undefined, 4).String(); got != "[[]]" {
		t.Errorf("nested empty array at limit 4: got %q, want \"[[]]\"", got)
	}

	// Indented output: exact limit succeeds; one byte short fails without element get traps.
	space := cx.NewString("  ")
	proxy2, gets2 := evalProxy(2)
	wantIndented := wtf8.String("[\n  0,\n  0\n]")
	if got := json.StringifyLimit(cx, proxy2, space, len(wantIndented)).String(); got != wantIndented {
		t.Errorf("exact indented limit: got %q, want %q", got, wantIndented)
	}
	if n := gets2(); n != 2 {
		t.Errorf("exact indented limit: element gets = %d, want 2", n)
	}

	proxy2Fail, gets2Fail := evalProxy(2)
	fnIndented := cx.NewFunction("stringify", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
		return json.StringifyLimit(cx, proxy2Fail, space, len(wantIndented)-1)
	})
	if _, err := cx.HostCall(fnIndented, value.Undefined, nil); !isRangeError(err) {
		t.Errorf("indented over limit: got %v, want RangeError", err)
	}
	if n := gets2Fail(); n != 0 {
		t.Errorf("indented over limit: element gets = %d, want 0", n)
	}

	// Surrogate-joining gap at nesting depth 2: exact limit succeeds; one byte short of the inner
	// array's output (excluding the outer closing "\n]") fails fast without element get traps.
	joinSpace := cx.NewString(wtf8Of(0xDC00, 0xD800))
	innerOK, _ := evalProxy(1)
	outerOK := value.ObjectValue(cx.NewArray([]value.Value{innerOK}))
	var s json.Stringifier
	wantJoin := s.Stringify(cx, outerOK, value.Undefined, joinSpace).String()
	if got := json.StringifyLimit(cx, outerOK, joinSpace, len(wantJoin)).String(); got != wantJoin {
		t.Errorf("exact surrogate-join limit: got %q, want %q", got, wantJoin)
	}
	innerFail, getsInnerFail := evalProxy(1)
	outerFail := value.ObjectValue(cx.NewArray([]value.Value{innerFail}))
	fnJoin := cx.NewFunction("stringify", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
		return json.StringifyLimit(cx, outerFail, joinSpace, len(wantJoin)-3)
	})
	if _, err := cx.HostCall(fnJoin, value.Undefined, nil); !isRangeError(err) {
		t.Errorf("surrogate-join over limit: got %v, want RangeError", err)
	}
	if n := getsInnerFail(); n != 0 {
		t.Errorf("surrogate-join over limit: element gets = %d, want 0", n)
	}
}

func TestParseSubChunkWhitespacePolls(t *testing.T) {
	sentinel := errors.New("interrupted")

	t.Run("SingleParseManySubChunkGaps", func(t *testing.T) {
		// Each whitespace gap is half of scanStep (64 KiB) and there are far fewer than 1024
		// elements, so polling must be driven by cumulative scanned bytes.
		gap := strings.Repeat(" ", poll.Interval/2)
		text := wtf8.String("[" + strings.Repeat("0,"+gap, 8) + "0]")
		cx, host := engine.NewExecutionContext(nil)
		host.Interrupt(sentinel)
		var p json.Parser
		interrupted := false
		func() {
			defer func() {
				if r := recover(); r != nil {
					if sig, ok := r.(*value.InterruptSignal); ok && sig.Cause == sentinel {
						interrupted = true
						return
					}
					panic(r)
				}
			}()
			p.Parse(cx, text)
		}()
		if !interrupted {
			t.Errorf("Parser.Parse with cumulative sub-chunk whitespace gaps did not poll")
		}
	})

	t.Run("RepeatedSubChunkWhitespaceFlushesWork", func(t *testing.T) {
		// Each parse scans a quarter of poll.Interval; flushing residual scanned bytes on exit
		// must trigger an interrupt within a few parses.
		text := wtf8.String(strings.Repeat(" ", poll.Interval/4) + "0")
		cx, host := engine.NewExecutionContext(nil)
		host.Interrupt(sentinel)
		var p json.Parser
		interrupted := false
		for range 8 {
			func() {
				defer func() {
					if r := recover(); r != nil {
						if sig, ok := r.(*value.InterruptSignal); ok && sig.Cause == sentinel {
							interrupted = true
							return
						}
						panic(r)
					}
				}()
				p.Parse(cx, text)
			}()
			if interrupted {
				break
			}
		}
		if !interrupted {
			t.Errorf("repeated sub-chunk whitespace parses did not flush cumulative work")
		}
	})
}

func TestParseNearChunkTokensPoll(t *testing.T) {
	sentinel := errors.New("interrupted")
	runInterrupted := func(fn func()) (interrupted bool) {
		defer func() {
			if r := recover(); r != nil {
				if sig, ok := r.(*value.InterruptSignal); ok && sig.Cause == sentinel {
					interrupted = true
					return
				}
				return
			}
		}()
		fn()
		return false
	}

	t.Run("NearChunkStringsInArray", func(t *testing.T) {
		// 65,534-byte string token (total 65,536 bytes with quotes) does not poll inside scanString;
		// lastPollPos must not reset, so an array of several such strings polls promptly.
		item := `"` + strings.Repeat("a", poll.Interval-2) + `"`
		text := wtf8.String("[" + strings.Repeat(item+",", 4) + item + "]")
		cx, host := engine.NewExecutionContext(nil)
		host.Interrupt(sentinel)
		var p json.Parser
		if !runInterrupted(func() { p.Parse(cx, text) }) {
			t.Errorf("Parser.Parse on near-chunk strings did not poll")
		}
	})

	t.Run("NearChunkInvalidNumber", func(t *testing.T) {
		// Invalid number with 65,535 digits followed by '.' fails in scanNumber without polling
		// inside skipDigits; fail() must flush the unpolled bytes and trigger the interrupt.
		text := wtf8.String(strings.Repeat("1", poll.Interval-1) + ".")
		cx, host := engine.NewExecutionContext(nil)
		host.Interrupt(sentinel)
		var p json.Parser
		if !runInterrupted(func() { p.Parse(cx, text) }) {
			t.Errorf("Parser.Parse on near-chunk invalid number did not poll")
		}
	})
}

func TestRawJSONMultiRunNumberPolls(t *testing.T) {
	sentinel := errors.New("interrupted")
	runInterrupted := func(fn func()) (interrupted bool) {
		defer func() {
			if r := recover(); r != nil {
				if sig, ok := r.(*value.InterruptSignal); ok && sig.Cause == sentinel {
					interrupted = true
					return
				}
				panic(r)
			}
		}()
		fn()
		return false
	}

	t.Run("SingleCallThreeSubChunkRuns", func(t *testing.T) {
		// Three digit runs each just under scanStep (~192 KiB total) must poll within one call.
		run := strings.Repeat("0", poll.Interval-16)
		text := wtf8.String("1" + run + ".1" + run + "e1" + run)
		cx, host := engine.NewExecutionContext(nil)
		s := cx.NewString(text)
		host.Interrupt(sentinel)
		if !runInterrupted(func() { json.RawJSON(cx, s) }) {
			t.Errorf("RawJSON on multi-run number did not poll")
		}
	})

	t.Run("RepeatedSubChunkNumbersFlushWork", func(t *testing.T) {
		text := wtf8.String("1" + strings.Repeat("0", poll.Interval/4))
		cx, host := engine.NewExecutionContext(nil)
		s := cx.NewString(text)
		host.Interrupt(sentinel)
		interrupted := false
		for range 8 {
			if runInterrupted(func() { json.RawJSON(cx, s) }) {
				interrupted = true
				break
			}
		}
		if !interrupted {
			t.Errorf("repeated RawJSON sub-chunk numbers did not flush cumulative work")
		}
	})
}

func TestDynamicStringLimitJSONParse(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	setup, err := cx.ParseScript(nil, "setup.js", `
		var unescapedVal = '{"a":"abcdef"}';
		var escapedVal = '{"a":"abc\\u0064ef"}';
		var unescapedKey = '{"abcdef":1}';
		var escapedKey = '{"abc\\u0064ef":1}';
		var malformedAfterLimit = '{"a":"abcdef\\q"}';
		var fitsEscaped = '{"a":"abc\\u0064"}';
		var reviverSourceOverflow = '"abcd"';
	`)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := setup.ScriptEvaluation(); err != nil {
		t.Fatal(err)
	}

	prev := limits.SetStringLength(4)
	defer limits.SetStringLength(prev)

	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "unescaped_value_overflow",
			src:  `JSON.parse(unescapedVal)`,
			want: "RangeError",
		},
		{
			name: "escaped_value_overflow",
			src:  `JSON.parse(escapedVal)`,
			want: "RangeError",
		},
		{
			name: "unescaped_key_overflow",
			src:  `JSON.parse(unescapedKey)`,
			want: "RangeError",
		},
		{
			name: "escaped_key_overflow",
			src:  `JSON.parse(escapedKey)`,
			want: "RangeError",
		},
		{
			name: "malformed_escape_precedence",
			src:  `JSON.parse(malformedAfterLimit)`,
			want: "SyntaxError",
		},
		{
			name: "escaped_within_limit",
			src:  `JSON.parse(fitsEscaped).a`,
			want: "abcd",
		},
		{
			name: "reviver_source_overflow",
			src:  `JSON.parse(reviverSourceOverflow, (k, v) => v)`,
			want: "RangeError",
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
}

func TestDynamicStringLimitJSONStringify(t *testing.T) {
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
			name: "toJSON_shrinks_below_existing_len",
			src: `JSON.stringify({
				pad: "0123456789abcdef",
				x: { toJSON() { shrinkLimit(8); return 1; } },
			})`,
		},
		{
			name: "toJSON_shrinks_below_cap_then_subsequent_write_overflows",
			src: `JSON.stringify({
				a: "0123456789",
				b: { toJSON() { shrinkLimit(24); return 1; } },
				c: "abcdefghij",
			})`,
		},
		{
			name: "replacer_shrinks_below_existing_len",
			src: `JSON.stringify({ a: "0123456789", b: 1 }, (k, v) => {
				if (k === "b") shrinkLimit(8);
				return v;
			})`,
		},
		{
			name: "replacer_shrinks_on_last_property_before_closing_brace",
			src: `JSON.stringify({ a: "0123456789" }, (k, v) => {
				if (k === "a") shrinkLimit(16);
				return v;
			})`,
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

func TestStringifyDeepSurrogateJoiningIndent(t *testing.T) {
	t.Parallel()
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	script, err := cx.ParseScript(nil, "deep-surrogate-indent.js", wtf8.String(`
		(() => {
			let cur = 1;
			for (let i = 0; i < 1500; i++) {
				cur = [cur];
			}
			const space = "\uDC00" + "a".repeat(8) + "\uD800";
			const out = JSON.stringify(cur, null, space);
			return typeof out === "string" && out.length > 1500;
		})()
	`))
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	if value.DisplayString(v) != "true" {
		t.Errorf("got %s, want true", value.DisplayString(v))
	}
}

func TestStringifyIndentAllocPolling(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("indent-alloc-interrupted")

	runInterrupted := func(fn func()) (interrupted bool) {
		defer func() {
			if r := recover(); r != nil {
				if sig, ok := r.(*value.InterruptSignal); ok && sig.Cause == sentinel {
					interrupted = true
					return
				}
				panic(r)
			}
		}()
		fn()
		return false
	}

	t.Run("IndentGrowthChargesDebt", func(t *testing.T) {
		t.Parallel()
		cx, host := engine.NewExecutionContext(nil)
		var s json.Stringifier

		// Pre-warm s.out above the nested output size while keeping s.indent empty so
		// neither w.buf growth nor w.pollOutput() triggers before the leaf is reached.
		warmup := cx.NewString(wtf8.String(strings.Repeat("a", 100<<10)))
		_ = s.Stringify(cx, warmup, value.Undefined, value.Undefined)

		leafReached := false
		leaf := cx.NewOrdinaryObject()
		cx.Define(leaf, cx.Intern("toJSON"), cx.NewFunction("toJSON", func(*engine.ExecutionContext, value.Value, []value.Value) value.Value {
			leafReached = true
			return value.Number(0)
		}), value.FlagsData)

		cur := value.ObjectValue(leaf)
		for range 40 {
			cur = value.ObjectValue(cx.NewArray([]value.Value{cur}))
		}

		space := cx.NewString(wtf8.String(strings.Repeat("\u3042", 10)))
		cx.Poll()
		cx.ChargeAlloc(poll.Interval - 64)
		host.Interrupt(sentinel)

		if !runInterrupted(func() {
			_ = s.Stringify(cx, cur, value.Undefined, space)
		}) {
			t.Errorf("Stringify did not interrupt during indentation buffer growth")
		}
		if leafReached {
			t.Errorf("Stringify reached leaf toJSON before indentation growth triggered poll")
		}
	})

	t.Run("DeepNestedNonJoiningSpaceInterrupts", func(t *testing.T) {
		t.Parallel()
		spaces := []struct {
			name string
			gap  wtf8.String
		}{
			{
				name: "ascii_10",
				gap:  wtf8.String(strings.Repeat(" ", 10)),
			},
			{
				name: "bmp_10",
				gap:  wtf8.String(strings.Repeat("\u3042", 10)),
			},
		}
		for _, tc := range spaces {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				cx, host := engine.NewExecutionContext(nil)
				cur := value.Number(0)
				for range 3500 {
					cur = value.ObjectValue(cx.NewArray([]value.Value{cur}))
				}
				space := cx.NewString(tc.gap)
				host.Interrupt(sentinel)
				var s json.Stringifier
				if !runInterrupted(func() {
					_ = s.Stringify(cx, cur, value.Undefined, space)
				}) {
					t.Errorf("Stringify with %s space did not interrupt", tc.name)
				}
			})
		}
	})
}
