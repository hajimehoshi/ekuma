// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package json_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/json"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func assertParserClean(t *testing.T, p *json.Parser) {
	t.Helper()
	json.AssertParserClean(t, p)
}

func assertStringifierClean(t *testing.T, s *json.Stringifier) {
	t.Helper()
	json.AssertStringifierClean(t, s)
}

func mustThrow(t *testing.T, name string, fn func()) {
	t.Helper()
	panicked := false
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicked = true
			}
		}()
		fn()
	}()
	if !panicked {
		t.Fatalf("%s: expected throw/panic, got normal return", name)
	}
}

func TestParserScratchCleared(t *testing.T) {
	cx, host := engine.NewExecutionContext(nil)
	var p json.Parser

	sample := wtf8.String(`{"a":1,"b":[2,{"c":"hello","d":[3,4,{"e":"world"}]}],"f":true,"g":null}`)

	// Normal Parse.
	_ = p.Parse(cx, sample)
	valsCap, keysCap, _ := p.AllScratchCaps()
	if valsCap == 0 || keysCap == 0 {
		t.Fatalf("expected Parser scratch slices to grow: cap(vals)=%d cap(keys)=%d", valsCap, keysCap)
	}
	assertParserClean(t, &p)

	// Normal ParseWithRecord + Revive.
	v, rec := p.ParseWithRecord(cx, sample)
	_, _, recsCap := p.AllScratchCaps()
	if recsCap == 0 {
		t.Fatalf("expected Parser.recs to grow")
	}
	assertParserClean(t, &p)
	reviver := cx.NewFunction("reviver", func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		if len(args) >= 2 && args[0].IsString() && args[0].String() == "e" {
			return storage.Undefined
		}
		return args[1]
	}).Object()
	_ = json.Revive(cx, storage.Value{}, v, rec, reviver)
	assertParserClean(t, &p)

	// Throwing reviver after ParseWithRecord.
	v, rec = p.ParseWithRecord(cx, sample)
	assertParserClean(t, &p)
	throwingReviver := cx.NewFunction("throwReviver", func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		cx.ThrowTypeError("reviver boom")
		return storage.Undefined
	}).Object()
	mustThrow(t, "throwing reviver", func() {
		_ = json.Revive(cx, storage.Value{}, v, rec, throwingReviver)
	})
	assertParserClean(t, &p)

	// Syntax error unwinds in Parse and ParseWithRecord.
	badInputs := []struct {
		name string
		text wtf8.String
	}{
		{"mid_object_after_key", `{"a":1,"b":2,"c":`},
		{"mid_object_missing_colon", `{"a":1,"b" 2}`},
		{"mid_nested_after_close", `{"a":{"x":1,"y":2},"b":[1,2,{"z":3},`},
		{"mid_array", `[1,"two",{"k":"v"},`},
		{"trailing_garbage", `{"a":1,"b":2} trailing`},
	}
	for _, tc := range badInputs {
		mustThrow(t, "Parse/"+tc.name, func() {
			_ = p.Parse(cx, tc.text)
		})
		assertParserClean(t, &p)

		mustThrow(t, "ParseWithRecord/"+tc.name, func() {
			_, _ = p.ParseWithRecord(cx, tc.text)
		})
		assertParserClean(t, &p)
	}

	// Interrupt unwind mid-parse.
	sentinel := errors.New("stop")
	deep := wtf8.String(strings.Repeat(`{"k":`, 2048) + `1` + strings.Repeat(`}`, 2048))
	host.Interrupt(sentinel)
	mustThrow(t, "Parse/interrupt", func() {
		_ = p.Parse(cx, deep)
	})
	assertParserClean(t, &p)

	// Tiny parse after large retained capacity keeps capacity and leaves it zeroed.
	cx2, _ := engine.NewExecutionContext(nil)
	_ = p.Parse(cx2, "1")
	valsCap, keysCap, recsCap = p.AllScratchCaps()
	if valsCap == 0 || keysCap == 0 || recsCap == 0 {
		t.Fatalf("expected retained scratch capacity after tiny parse")
	}
	assertParserClean(t, &p)

	// Oversized input (> MaxRetainedValues) drops the backing arrays.
	var sb strings.Builder
	sb.WriteByte('[')
	for i := range json.MaxRetainedValues + 10 {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteByte('1')
	}
	sb.WriteByte(']')
	_ = p.Parse(cx2, wtf8.String(sb.String()))
	valsCap, _, _ = p.AllScratchCaps()
	if valsCap != 0 {
		t.Errorf("expected Parser.vals to be dropped above MaxRetainedValues, got cap=%d", valsCap)
	}
	assertParserClean(t, &p)
}

func TestStringifierScratchCleared(t *testing.T) {
	cx, host := engine.NewExecutionContext(nil)
	var p json.Parser
	var s json.Stringifier

	// Normal stringify of nested objects and arrays.
	nested := p.Parse(cx, `{"a":1,"b":[2,{"c":"hello","d":{"e":3,"f":4}}],"g":"world"}`)
	_ = s.Stringify(cx, nested, storage.Undefined, storage.Undefined)
	stackCap, keysCap, getCap, toJSONCap := s.AllScratchCaps()
	if stackCap == 0 || keysCap == 0 || getCap == 0 || toJSONCap == 0 {
		t.Fatalf("expected Stringifier scratch slices to grow: stack=%d keys=%d get=%d toJSON=%d",
			stackCap, keysCap, getCap, toJSONCap)
	}
	assertStringifierClean(t, &s)

	// Shared-shape object with non-enumerable properties and symbol keys (exercises EnumerableOwnKeys compaction).
	mixed := cx.NewOrdinaryObject()
	cx.Define(mixed, cx.Intern("hidden1"), storage.Number(1), storage.FlagConfigurable)
	cx.Define(mixed, cx.NewSymbol("sym", true), storage.Number(2), storage.FlagsData)
	cx.Define(mixed, cx.Intern("vis1"), storage.Number(3), storage.FlagsData)
	cx.Define(mixed, cx.Intern("hidden2"), storage.Number(4), 0)
	cx.Define(mixed, cx.Intern("vis2"), storage.Number(5), storage.FlagsData)
	gotMixed := s.Stringify(cx, storage.ObjectValue(mixed), storage.Undefined, storage.Undefined).String()
	if gotMixed != `{"vis1":3,"vis2":5}` {
		t.Fatalf("mixed stringify = %q, want %q", gotMixed, `{"vis1":3,"vis2":5}`)
	}
	assertStringifierClean(t, &s)

	// Deep nesting (> StackSetThreshold) exercises stackSet clearing.
	deepObj := cx.NewOrdinaryObject()
	cur := deepObj
	for range json.StackSetThreshold + 20 {
		next := cx.NewOrdinaryObject()
		cx.Define(cur, cx.Intern("next"), storage.ObjectValue(next), storage.FlagsData)
		cur = next
	}
	_ = s.Stringify(cx, storage.ObjectValue(deepObj), storage.Undefined, storage.Undefined)
	assertStringifierClean(t, &s)

	// Re-entrant Stringify from toJSON.
	reentrant := cx.NewOrdinaryObject()
	cx.Define(reentrant, cx.Intern("toJSON"), cx.NewFunction("toJSON", func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		inner := s.Stringify(cx, nested, storage.Undefined, storage.Undefined)
		return inner
	}), storage.FlagsData)
	_ = s.Stringify(cx, storage.ObjectValue(reentrant), storage.Undefined, storage.Undefined)
	assertStringifierClean(t, &s)

	// Throwing getter inside a nested object.
	withGetter := cx.NewOrdinaryObject()
	cx.Define(withGetter, cx.Intern("ok1"), storage.Number(1), storage.FlagsData)
	cx.Define(withGetter, cx.Intern("ok2"), storage.Number(2), storage.FlagsData)
	var gd storage.PropDesc
	gd.SetGetter(cx.NewFunction("boom", func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		cx.ThrowTypeError("getter boom")
		return storage.Undefined
	}).Object())
	gd.SetEnumerable(true)
	gd.SetConfigurable(true)
	cx.DefinePropertyOrThrow(withGetter, storage.NamedKey(cx.Intern("bad")), gd)
	cx.Define(withGetter, cx.Intern("after"), storage.Number(3), storage.FlagsData)
	outerGetter := cx.NewOrdinaryObject()
	cx.Define(outerGetter, cx.Intern("child"), storage.ObjectValue(withGetter), storage.FlagsData)
	mustThrow(t, "throwing getter", func() {
		_ = s.Stringify(cx, storage.ObjectValue(outerGetter), storage.Undefined, storage.Undefined)
	})
	assertStringifierClean(t, &s)

	// Throwing toJSON method.
	withToJSON := cx.NewOrdinaryObject()
	cx.Define(withToJSON, cx.Intern("a"), storage.Number(1), storage.FlagsData)
	cx.Define(withToJSON, cx.Intern("toJSON"), cx.NewFunction("toJSON", func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		cx.ThrowTypeError("toJSON boom")
		return storage.Undefined
	}), storage.FlagsData)
	outerToJSON := cx.NewOrdinaryObject()
	cx.Define(outerToJSON, cx.Intern("x"), storage.ObjectValue(withToJSON), storage.FlagsData)
	mustThrow(t, "throwing toJSON", func() {
		_ = s.Stringify(cx, storage.ObjectValue(outerToJSON), storage.Undefined, storage.Undefined)
	})
	assertStringifierClean(t, &s)

	// Throwing toJSON getter.
	withToJSONGetter := cx.NewOrdinaryObject()
	var tgd storage.PropDesc
	tgd.SetGetter(cx.NewFunction("getToJSON", func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		cx.ThrowTypeError("toJSON getter boom")
		return storage.Undefined
	}).Object())
	tgd.SetEnumerable(true)
	tgd.SetConfigurable(true)
	cx.DefinePropertyOrThrow(withToJSONGetter, storage.NamedKey(cx.Intern("toJSON")), tgd)
	mustThrow(t, "throwing toJSON getter", func() {
		_ = s.Stringify(cx, storage.ObjectValue(withToJSONGetter), storage.Undefined, storage.Undefined)
	})
	assertStringifierClean(t, &s)

	// Shallow circular reference.
	cyc := cx.NewOrdinaryObject()
	cx.Define(cyc, cx.Intern("a"), storage.Number(1), storage.FlagsData)
	cx.Define(cyc, cx.Intern("self"), storage.ObjectValue(cyc), storage.FlagsData)
	mustThrow(t, "shallow circular", func() {
		_ = s.Stringify(cx, storage.ObjectValue(cyc), storage.Undefined, storage.Undefined)
	})
	assertStringifierClean(t, &s)

	// Deep circular reference (> stackSetThreshold).
	cx.Define(cur, cx.Intern("back"), storage.ObjectValue(deepObj), storage.FlagsData)
	mustThrow(t, "deep circular", func() {
		_ = s.Stringify(cx, storage.ObjectValue(deepObj), storage.Undefined, storage.Undefined)
	})
	assertStringifierClean(t, &s)

	// BigInt serialization error nested inside an object.
	withBigInt := cx.NewOrdinaryObject()
	cx.Define(withBigInt, cx.Intern("a"), storage.Number(1), storage.FlagsData)
	cx.Define(withBigInt, cx.Intern("big"), cx.NewBigIntInt64(42), storage.FlagsData)
	mustThrow(t, "bigint error", func() {
		_ = s.Stringify(cx, storage.ObjectValue(withBigInt), storage.Undefined, storage.Undefined)
	})
	assertStringifierClean(t, &s)

	// Throwing Proxy getOwnPropertyDescriptor mid-EnumerableOwnKeys after earlier keys were appended
	// directly into s.keys's retained backing array.
	if keysCap, _ := s.ScratchCaps(); keysCap < 3 {
		t.Fatalf("expected retained cap(s.keys) >= 3 before proxy test, got %d", keysCap)
	}
	target := cx.NewOrdinaryObject()
	cx.Define(target, cx.Intern("k1"), storage.Number(1), storage.FlagsData)
	cx.Define(target, cx.Intern("k2"), storage.Number(2), storage.FlagsData)
	cx.Define(target, cx.Intern("k3"), storage.Number(3), storage.FlagsData)
	handler := cx.NewOrdinaryObject()
	calls := 0
	cx.Define(handler, cx.Intern("getOwnPropertyDescriptor"), cx.NewFunction("gopd", func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		calls++
		if calls >= 2 {
			cx.ThrowTypeError("proxy trap boom")
		}
		desc := cx.NewOrdinaryObject()
		cx.Define(desc, cx.Intern("enumerable"), storage.True, storage.FlagsData)
		cx.Define(desc, cx.Intern("configurable"), storage.True, storage.FlagsData)
		cx.Define(desc, cx.Intern("value"), storage.Number(1), storage.FlagsData)
		return storage.ObjectValue(desc)
	}), storage.FlagsData)
	proxy := cx.ProxyCreate(storage.ObjectValue(target), storage.ObjectValue(handler))
	mustThrow(t, "throwing proxy EnumerableOwnKeys", func() {
		_ = s.Stringify(cx, storage.ObjectValue(proxy), storage.Undefined, storage.Undefined)
	})
	if keysCap, _ := s.ScratchCaps(); keysCap == 0 {
		t.Fatalf("expected s.keys capacity to remain retained after proxy throw")
	}
	assertStringifierClean(t, &s)

	// Tiny stringify after retained capacity keeps capacity and leaves it zeroed.
	got := s.Stringify(cx, storage.Number(1), storage.Undefined, storage.Undefined).String()
	if got != "1" {
		t.Fatalf("tiny stringify = %q, want %q", got, "1")
	}
	if keysCap, getCap := s.ScratchCaps(); keysCap == 0 || getCap == 0 {
		t.Fatalf("expected retained capacity after tiny stringify")
	}
	assertStringifierClean(t, &s)

	// Interrupt during private-shape EnumerableOwnKeys and oversized release (> maxRetainedScratch).
	priv := cx.NewOrdinaryObject()
	for i := range poll.Interval + 32 {
		cx.Define(priv, cx.Intern(wtf8.String(fmt.Sprintf("p%d", i))), storage.Number(float64(i)), storage.FlagsData)
	}
	// Delete a property to force a private shape.
	cx.DeleteProp(priv, storage.NamedKey(cx.Intern("p0")))
	_ = s.Stringify(cx, storage.ObjectValue(priv), storage.Undefined, storage.Undefined)
	if keysCap, getCap := s.ScratchCaps(); keysCap != 0 || getCap > json.MaxRetainedCaches {
		t.Errorf("expected keys dropped and getCaches bounded: keys=%d getCaches=%d", keysCap, getCap)
	}
	assertStringifierClean(t, &s)

	// Re-grow retained capacity below maxRetainedScratch, then interrupt mid-private EnumerableOwnKeys.
	_ = s.Stringify(cx, nested, storage.Undefined, storage.Undefined)
	if keysCap, _ := s.ScratchCaps(); keysCap == 0 {
		t.Fatalf("expected retained s.keys before interrupt test")
	}
	host.Interrupt(errors.New("stop stringify"))
	mustThrow(t, "interrupt during Stringify", func() {
		_ = s.Stringify(cx, storage.ObjectValue(priv), storage.Undefined, storage.Undefined)
	})
	assertStringifierClean(t, &s)
}

func makeLargeJSONObject(n int) wtf8.String {
	var sb strings.Builder
	sb.Grow(n * 12)
	sb.WriteByte('{')
	for i := range n {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `"k%d":%d`, i, i)
	}
	sb.WriteByte('}')
	return wtf8.String(sb.String())
}

func BenchmarkParseTinyAfterLarge(b *testing.B) {
	cx, _ := engine.NewExecutionContext(nil)
	const largeSize = json.MaxRetainedValues / 2

	b.Run("Fresh", func(b *testing.B) {
		var p json.Parser
		b.ReportAllocs()
		for b.Loop() {
			_ = p.Parse(cx, "1")
		}
	})

	b.Run("AfterLarge", func(b *testing.B) {
		var p json.Parser
		_, _ = p.ParseWithRecord(cx, makeLargeJSONObject(largeSize))
		valsCap, keysCap, recsCap := p.AllScratchCaps()
		if valsCap < largeSize || valsCap > json.MaxRetainedValues {
			b.Fatalf("unexpected cap(p.vals) = %d", valsCap)
		}
		if keysCap < largeSize || keysCap > json.MaxRetainedKeys {
			b.Fatalf("unexpected cap(p.keys) = %d", keysCap)
		}
		if recsCap < largeSize || recsCap > json.MaxRetainedPtrs {
			b.Fatalf("unexpected cap(p.recs) = %d", recsCap)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			_ = p.Parse(cx, "1")
		}
	})
}

func BenchmarkStringifyTinyAfterLarge(b *testing.B) {
	cx, _ := engine.NewExecutionContext(nil)
	const largeSize = json.MaxRetainedCaches / 2

	b.Run("Fresh", func(b *testing.B) {
		var s json.Stringifier
		b.ReportAllocs()
		for b.Loop() {
			_ = s.Stringify(cx, storage.Number(1), storage.Undefined, storage.Undefined)
		}
	})

	b.Run("AfterLarge", func(b *testing.B) {
		var p json.Parser
		deep := p.Parse(cx, wtf8.String(strings.Repeat(`{"a":`, 512)+`1`+strings.Repeat(`}`, 512)))
		largeObj := p.Parse(cx, makeLargeJSONObject(largeSize))
		var s json.Stringifier
		_ = s.Stringify(cx, deep, storage.Undefined, storage.Undefined)
		_ = s.Stringify(cx, largeObj, storage.Undefined, storage.Undefined)
		stackCap, keysCap, getCap, toJSONCap := s.AllScratchCaps()
		if stackCap < 512 || stackCap > json.MaxRetainedPtrs {
			b.Fatalf("unexpected cap(s.stack) = %d", stackCap)
		}
		if toJSONCap < 512 || toJSONCap > json.MaxRetainedCaches {
			b.Fatalf("unexpected cap(s.toJSONCaches) = %d", toJSONCap)
		}
		if keysCap < largeSize || keysCap > json.MaxRetainedKeys {
			b.Fatalf("unexpected cap(s.keys) = %d", keysCap)
		}
		if getCap < largeSize || getCap > json.MaxRetainedCaches {
			b.Fatalf("unexpected cap(s.getCaches) = %d", getCap)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			_ = s.Stringify(cx, storage.Number(1), storage.Undefined, storage.Undefined)
		}
	})
}

func TestStringifierReleasesLargeStackSetOnNormalCompletion(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	var p json.Parser
	const depth = 300
	deep := p.Parse(cx, wtf8.String(strings.Repeat(`[`, depth)+`1`+strings.Repeat(`]`, depth)))
	var s json.Stringifier
	_ = s.Stringify(cx, deep, storage.Undefined, storage.Undefined)
	assertStringifierClean(t, &s)
	if s.HasStackSet() {
		t.Errorf("Stringifier retained bloated stackSet after normal %d-deep stringify", depth)
	}
}
