// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestBuiltinGlobalLookupGuardsLongNames(t *testing.T) {
	r := heap.NewTestArrayRealm()
	heap.RealmEnableLazyGlobals(r, true)

	maxLen := heap.MaxBuiltinGlobalNameLenForTest()
	if maxLen < len("FinalizationRegistry") {
		t.Errorf("maxBuiltinGlobalNameLen = %d, want >= %d", maxLen, len("FinalizationRegistry"))
	}

	// Longest standard global name must still be recognized as pending and canonical.
	longest := r.Intern("FinalizationRegistry")
	if _, _, ok := heap.RealmPendingBuiltinGlobal(r, longest); !ok {
		t.Error("FinalizationRegistry not recognized as pending built-in global")
	}
	if !heap.RealmIsCanonicalBuiltinGlobal(r, longest) {
		t.Error("FinalizationRegistry not recognized as canonical built-in global")
	}
	heap.RealmClearCanonicalGlobal(r, longest)
	if heap.RealmIsCanonicalBuiltinGlobal(r, longest) {
		t.Error("FinalizationRegistry remained canonical after RealmClearCanonicalGlobal")
	}

	// Names exceeding maxBuiltinGlobalNameLen must short-circuit as non-builtin.
	longKey := heap.ValueRawObject(heap.RealmNewString(r, nil, wtf8.String(strings.Repeat("a", maxLen+1))))
	if _, _, ok := heap.RealmPendingBuiltinGlobal(r, longKey); ok {
		t.Error("overlong key unexpectedly matched pending built-in global")
	}
	if heap.RealmIsCanonicalBuiltinGlobal(r, longKey) {
		t.Error("overlong key unexpectedly matched canonical built-in global")
	}
	heap.RealmClearCanonicalGlobal(r, longKey)
}
