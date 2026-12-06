// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"math"
	"testing"
)

func TestArrayBuilderPromotionStates(t *testing.T) {
	r := newTestRealmPart()
	r.Shapes.Array = r.Space.NewShape(nil, r, OrdinaryRoot)

	t.Run("room0_ints_promote_to_nums_then_ints", func(t *testing.T) {
		b := r.NewArrayBuilder(0)
		for i := range 200 {
			b.Append(Number(float64(i)))
			if i == packElemsThreshold && b.kind != itemsNums {
				t.Fatalf("at %d: kind = %d, want itemsNums", i, b.kind)
			}
			if i == packedIntThreshold && b.kind != itemsInts {
				t.Fatalf("at %d: kind = %d, want itemsInts", i, b.kind)
			}
		}
		a := b.Array(200)
		if !a.isPackedInts() {
			t.Fatalf("final array is not PackedInts")
		}
	})

	t.Run("room8_exact_128_ints_compact_on_Array", func(t *testing.T) {
		b := r.NewArrayBuilder(8)
		for i := range packedIntThreshold {
			b.Append(Number(float64(i)))
		}
		a := b.Array(packedIntThreshold)
		if !a.isPackedInts() {
			t.Fatalf("exact 128 ints array is not PackedInts")
		}
	})

	t.Run("room100_150_ints_compact_on_Array", func(t *testing.T) {
		b := r.NewArrayBuilder(100)
		for i := range 150 {
			b.Append(Number(float64(i)))
		}
		a := b.Array(150)
		if !a.isPackedInts() {
			t.Fatalf("room=100, n=150 ints array is not PackedInts")
		}
	})

	t.Run("room8_non_number_marks_noPromote", func(t *testing.T) {
		b := r.NewArrayBuilder(8)
		for i := range 10 {
			b.Append(Number(float64(i)))
		}
		b.Append(Undefined)
		for i := 11; i < 40; i++ {
			b.Append(Number(float64(i)))
		}
		if b.kind != itemsBoxed || !b.noPromote {
			t.Fatalf("kind=%d noPromote=%t, want itemsBoxed/true", b.kind, b.noPromote)
		}
		a := b.Array(40)
		if a.isPacked() {
			t.Fatalf("mixed array is unexpectedly packed")
		}
	})

	t.Run("room8_neg_zero_marks_noPromote_in_nums", func(t *testing.T) {
		b := r.NewArrayBuilder(8)
		for i := range 200 {
			if i == 20 {
				b.Append(Number(math.Copysign(0, -1)))
			} else {
				b.Append(Number(float64(i)))
			}
		}
		if b.kind != itemsNums || !b.noPromote {
			t.Fatalf("kind=%d noPromote=%t, want itemsNums/true", b.kind, b.noPromote)
		}
		a := b.Array(200)
		if !a.isPackedNums() {
			t.Fatalf("array with -0 is not PackedNums")
		}
		v, ok := Element(a, 20)
		if !ok || math.Float64bits(v.N) != math.Float64bits(math.Copysign(0, -1)) {
			t.Fatalf("Element(20) = %v (ok=%t), want -0", v.N, ok)
		}
	})

	t.Run("ArrayWithRoom_after_promotion", func(t *testing.T) {
		b := r.NewArrayBuilder(8)
		for i := range 200 {
			b.Append(Number(float64(i)))
		}
		a := b.ArrayWithRoom(300)
		if a.length != 300 || a.ElemCount() != 200 {
			t.Fatalf("length=%d elemCount=%d, want 300/200", a.length, a.ElemCount())
		}
	})
}
