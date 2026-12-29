// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/runtime/quiet"
)

func TestDateParseKernelBailsOutOnParenthesizedZone(t *testing.T) {
	var space heap.Space
	r := heap.RealmPart{
		Space: &space,
	}
	q := quiet.ContextOf(&r)

	s := r.NewString("Thu Jan 01 1970 00:00:00 GMT+0000 (a)b\uFFFD)")
	if _, ok := quiet.DateParseKernel(q, heap.Undefined, s); ok {
		t.Error("DateParseKernel handled parenthesized time zone suffix instead of bailing out")
	}

	iso := r.NewString("1970-01-01T00:00:00.000Z")
	got, ok := quiet.DateParseKernel(q, heap.Undefined, iso)
	if !ok || !got.IsNumber() || got.Number() != 0 {
		t.Errorf("DateParseKernel(ISO) = (%v, %v), want (0, true)", got, ok)
	}
}
