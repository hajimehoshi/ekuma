// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestCachedKeyWithStringMeta(t *testing.T) {
	r := storage.NewTestArrayRealm()
	// >32-byte non-ASCII string so StringLength populates *stringMeta.
	raw := wtf8.String(strings.Repeat("あ", 16))
	interned := r.Intern(raw)

	v := r.NewString(raw)
	o := v.RawObject()
	if got := o.StringLength(); got != 16 {
		t.Fatalf("StringLength = %d, want 16", got)
	}
	if _, ok := o.CachedKey(); ok {
		t.Error("CachedKey reported cached before QueryStringKey")
	}

	qk := r.QueryStringKey(o)
	if qk.Key() != interned {
		t.Errorf("QueryStringKey returned %p, want interned key %p", qk.Key(), interned)
	}
	got, ok := o.CachedKey()
	if !ok {
		t.Error("CachedKey missed after QueryStringKey on string with stringMeta")
	}
	if got != interned {
		t.Errorf("CachedKey = %p, want %p", got, interned)
	}
}
