// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestQueryOfMissingKeyNotInterned(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query string
	}{
		{
			name:  "get",
			query: `o[k]`,
		},
		{
			name:  "in",
			query: `k in o`,
		},
		{
			name:  "Object.hasOwn",
			query: `Object.hasOwn(o, k)`,
		},
		{
			name:  "hasOwnProperty",
			query: `o.hasOwnProperty(k)`,
		},
		{
			name:  "Reflect.has",
			query: `Reflect.has(o, k)`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			if _, err := runScript(cx, "warm", `o = {}; var k = "warm"; `+tc.query); err != nil {
				t.Fatalf("runScript: %v", err)
			}
			before := engine.InternedCount(cx)
			if _, err := runScript(cx, "query", `
				o = {};
				for (let i = 0; i < 10000; i++) {
					const k = "k" + i;
					`+tc.query+`;
				}
			`); err != nil {
				t.Fatalf("runScript: %v", err)
			}
			if got := engine.InternedCount(cx); got != before {
				t.Errorf("got %d interned strings, want %d", got, before)
			}
		})
	}
}

func TestShortQueryKeyAndHasOwnPropertyPlainAllocs(t *testing.T) {
	cx := newTestContext(t)
	plainObj := cx.NewPlainObject().Object()
	miss := cx.NewString("z9x8q7")
	if !miss.IsShortString() {
		t.Fatal("expected short string")
	}

	if has, ok := cx.HasOwnPropertyPlain(plainObj, miss); has || !ok {
		t.Fatalf("HasOwnPropertyPlain(plainObj, miss) = (%t, %t), want (false, true)", has, ok)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		has, ok := cx.HasOwnPropertyPlain(plainObj, miss)
		if has || !ok {
			t.Fatal("unexpected result")
		}
	}); allocs != 0 {
		t.Errorf("HasOwnPropertyPlain(plainObj, short miss) allocs = %v, want 0", allocs)
	}

	// Pending builtin global on the global object is still found without allocating.
	pending := cx.NewString("Math")
	if has, ok := cx.HasOwnPropertyPlain(cx.Global(), pending); !has || !ok {
		t.Fatalf("HasOwnPropertyPlain(Global, Math) = (%t, %t), want (true, true)", has, ok)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		has, ok := cx.HasOwnPropertyPlain(cx.Global(), pending)
		if !has || !ok {
			t.Fatal("unexpected result")
		}
	}); allocs != 0 {
		t.Errorf("HasOwnPropertyPlain(Global, pending Math) allocs = %v, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		has, ok := cx.HasOwnPropertyPlain(cx.Global(), miss)
		if has || !ok {
			t.Fatal("unexpected result")
		}
	}); allocs != 0 {
		t.Errorf("HasOwnPropertyPlain(Global, short miss) allocs = %v, want 0", allocs)
	}

	// ShortQueryKey hits (index and interned) allocate nothing.
	idxKey := cx.NewString("12345")
	if allocs := testing.AllocsPerRun(100, func() {
		k := cx.ShortQueryKey(idxKey)
		if k.Key() != nil || k.Idx() != 12345 {
			t.Fatalf("ShortQueryKey(12345) = %+v", k)
		}
	}); allocs != 0 {
		t.Errorf("ShortQueryKey(index) allocs = %v, want 0", allocs)
	}

	internedShort := cx.ShortString("length")
	if allocs := testing.AllocsPerRun(100, func() {
		k := cx.ShortQueryKey(internedShort)
		if k.Missing() || k.Key() != cx.Key(storage.KeyLength) {
			t.Fatalf("ShortQueryKey(length) = %+v", k)
		}
	}); allocs != 0 {
		t.Errorf("ShortQueryKey(interned) allocs = %v, want 0", allocs)
	}

	// ShortQueryKey miss allocates only a single combined shortText object (no duplicate ShortText).
	if allocs := testing.AllocsPerRun(100, func() {
		k := cx.ShortQueryKey(miss)
		if !k.Missing() || k.Key().Str() != "z9x8q7" {
			t.Fatalf("ShortQueryKey(miss) = %+v", k)
		}
	}); allocs > 1 {
		t.Errorf("ShortQueryKey(miss) allocs = %v, want <= 1", allocs)
	}
}

func BenchmarkShortQueryKeyMiss(b *testing.B) {
	cx, _ := engine.NewExecutionContext(nil)
	miss := cx.NewString("z9x8q7")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = cx.ShortQueryKey(miss)
	}
}

func BenchmarkHasOwnPropertyPlainShortMiss(b *testing.B) {
	cx, _ := engine.NewExecutionContext(nil)
	plainObj := cx.NewPlainObject().Object()
	miss := cx.NewString("z9x8q7")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = cx.HasOwnPropertyPlain(plainObj, miss)
	}
}
