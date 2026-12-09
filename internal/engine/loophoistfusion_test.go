// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestLargeNumericArrayPresizedNoCompact(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "large_array_init", `
		const a = new Array(16900);
		for (let i = 0; i < 16900; i++) {
			a[i] = 0;
		}
		for (let i = 0; i < 16900; i++) {
			a[i] += 0.5;
		}
		a;
	`)
	if err != nil {
		t.Fatal(err)
	}
	o := v.Object()
	if !o.Raw().IsPackedNums() || o.Raw().IsPackedInts() {
		t.Fatalf("IsPackedNums=%t IsPackedInts=%t, want (true, false)", o.Raw().IsPackedNums(), o.Raw().IsPackedInts())
	}
	if o.Raw().NumCount() != 16900 {
		t.Fatalf("NumCount = %d, want 16900", o.Raw().NumCount())
	}
	if got := o.Raw().Nums()[16899]; got != 0.5 {
		t.Fatalf("a[16899] = %v, want 0.5", got)
	}
	_ = storage.MaxPresizedElems
}
