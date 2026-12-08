// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestValueObjectAndSymbol(t *testing.T) {
	sp := &storage.Space{}
	r := &storage.RealmPart{
		Space: sp,
	}
	r.Shapes.Object = sp.NewShape(nil, r, storage.OrdinaryRoot)
	r.Shapes.String = sp.NewShape(nil, r, storage.PrimitiveStringRoot)
	r.InitShortStrings()

	obj := storage.NewObject(r.Shapes.Object)
	objVal := storage.ObjectValue(obj)
	sym := sp.NewSymbol("s", true)
	symVal := storage.ObjectValue(sym)
	shortStr := r.NewString("abc")
	longStr := r.NewString("0123456789")

	if got := objVal.Object(); got != obj {
		t.Errorf("objVal.Object() = %p, want %p", got, obj)
	}
	if got := objVal.Symbol(); got != nil {
		t.Errorf("objVal.Symbol() = %p, want nil", got)
	}
	if got := symVal.Symbol(); got != sym {
		t.Errorf("symVal.Symbol() = %p, want %p", got, sym)
	}

	nonObjects := []struct {
		name string
		v    storage.Value
	}{
		{
			name: "undefined",
			v:    storage.Undefined,
		},
		{
			name: "null",
			v:    storage.Null,
		},
		{
			name: "bool",
			v:    storage.True,
		},
		{
			name: "number",
			v:    storage.Number(1),
		},
		{
			name: "bigint",
			v:    storage.BigIntFromInt64(1),
		},
		{
			name: "shortString",
			v:    shortStr,
		},
		{
			name: "longString",
			v:    longStr,
		},
		{
			name: "symbol",
			v:    symVal,
		},
	}
	for _, tc := range nonObjects {
		if got := tc.v.Object(); got != nil {
			t.Errorf("%s.Object() = %p, want nil", tc.name, got)
		}
	}

	if got := shortStr.MaterializeString().Str(); got != "abc" {
		t.Errorf("shortStr.MaterializeString().Str() = %q, want %q", got, "abc")
	}
	if got := longStr.MaterializeString(); got != longStr.RawObject() {
		t.Errorf("longStr.MaterializeString() = %p, want %p", got, longStr.RawObject())
	}
}
