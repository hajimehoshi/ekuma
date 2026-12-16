// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestJoinWouldOverflowFromLowSurrogate(t *testing.T) {
	r := storage.NewTestArrayRealm()

	t.Run("packed_short_string", func(t *testing.T) {
		arr := r.NewArray([]storage.Value{
			r.UnitString(0xD800),
			r.UnitString(0xDC00),
		})
		if r.JoinWouldOverflowFrom(arr, 2, 0, limits.MaxStringLength-5, "") {
			t.Errorf("JoinWouldOverflowFrom(written=MaxStringLength-5) = true, want false")
		}
		if !r.JoinWouldOverflowFrom(arr, 2, 0, limits.MaxStringLength-3, "") {
			t.Errorf("JoinWouldOverflowFrom(written=MaxStringLength-3) = false, want true")
		}
	})

	t.Run("reversed_string", func(t *testing.T) {
		var buf wtf8.Buffer
		buf.WriteRune(0xDC00)
		buf.WriteString("aaaaaaaaa")
		content := buf.String()

		var rb storage.ReversedBuilder
		rb.WriteReversed(nil, content)
		rev := r.NewHeadString(&rb, false)
		arr := r.NewArray([]storage.Value{rev})

		// A leading low surrogate can merge with a preceding high surrogate, saving 2 bytes.
		minBytes := int64(len(content) - 2)
		if r.JoinWouldOverflowFrom(arr, 1, 0, limits.MaxStringLength-minBytes, "") {
			t.Errorf("JoinWouldOverflowFrom(written=MaxStringLength-%d) = true, want false", minBytes)
		}
		if !rev.RawObject().IsReversed() {
			t.Errorf("JoinWouldOverflowFrom unreversed the string")
		}
		if !r.JoinWouldOverflowFrom(arr, 1, 0, limits.MaxStringLength-minBytes+1, "") {
			t.Errorf("JoinWouldOverflowFrom(written=MaxStringLength-%d) = false, want true", minBytes-1)
		}
	})
}

func TestJoinStringsDeclinesNonStringBeforeLaterSeparatorOverflow(t *testing.T) {
	r := storage.NewTestArrayRealm()
	sep := wtf8.String(strings.Repeat("a", 1<<20))
	n := limits.MaxStringLength/len(sep) + 3
	elems := make([]storage.Value, n)
	x := r.NewString("x")
	for i := range elems {
		elems[i] = x
	}
	elems[1] = storage.Number(1)
	arr := r.NewArray(elems)
	if _, res := r.JoinStrings(arr, int64(n), sep); res != storage.FastDeclined {
		t.Errorf("JoinStrings = %v, want FastDeclined", res)
	}
}
