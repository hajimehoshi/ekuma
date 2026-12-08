// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/storage"
)

// TestKindOrder checks that each comparison of kinds by their order selects the kinds it stands
// for, so that a new kind fails here until it is classified and placed.
func TestKindOrder(t *testing.T) {
	for k := range storage.KindCount {
		// untracked: weak tables do not track a value of k (isWeakPrimitive, k <= KindTrue).
		// falsy: ToBoolean of a value of k is false unless k is KindNumber (the ToBoolean
		// shortcuts of the interpreter, k <= KindFalse).
		// object: a value of k is an object (Value.IsObject, k >= KindFirstObject).
		// truthyObject: a value of k is an object whose ToBoolean is true (the ToBoolean
		// shortcuts of the interpreter, k >= KindObject).
		var untracked, falsy, object, truthyObject bool
		switch k {
		case storage.KindUndefined, storage.KindNumber, storage.KindNull, storage.KindFalse:
			untracked, falsy = true, true
		case storage.KindTrue:
			untracked = true
		case storage.KindString, storage.KindSymbol, storage.KindBigInt, storage.KindHole, storage.KindAccessor:
		case storage.KindHTMLDDA:
			object = true
		case storage.KindObject, storage.KindArray, storage.KindFunction:
			object, truthyObject = true, true
		default:
			t.Errorf("kind %d is not classified", k)
			continue
		}
		if got := k <= storage.KindTrue; got != untracked {
			t.Errorf("kind %d: k <= KindTrue is %t, want %t", k, got, untracked)
		}
		if got := k <= storage.KindFalse; got != falsy {
			t.Errorf("kind %d: k <= KindFalse is %t, want %t", k, got, falsy)
		}
		if got := k >= storage.KindFirstObject; got != object {
			t.Errorf("kind %d: k >= KindFirstObject is %t, want %t", k, got, object)
		}
		if got := k >= storage.KindObject; got != truthyObject {
			t.Errorf("kind %d: k >= KindObject is %t, want %t", k, got, truthyObject)
		}
	}
}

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
