// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package poll_test

import (
	"runtime"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

func TestShiftQueueFIFOAndIdleRelease(t *testing.T) {
	t.Parallel()

	var q poll.ShiftQueue[int]
	if !q.IsEmpty() || q.Len() != 0 {
		t.Errorf("zero queue: empty=%v len=%d", q.IsEmpty(), q.Len())
	}
	if _, ok := q.Pop(nil, 16); ok {
		t.Error("Pop on empty queue = true, want false")
	}

	// Small queue keeps idle buffer when drained (cap <= maxIdle).
	for i := range 8 {
		q.Push(nil, i)
	}
	if got := *q.Front(); got != 0 {
		t.Errorf("Front = %d, want 0", got)
	}
	for i := range 8 {
		v, ok := q.Pop(nil, 16)
		if !ok || v != i {
			t.Fatalf("Pop(%d) = (%d, %v), want (%d, true)", i, v, ok, i)
		}
	}
	if !q.IsEmpty() {
		t.Error("queue not empty after draining")
	}
	if q.BackingCap() == 0 || q.BackingCap() > 16 {
		t.Errorf("BackingCap after small drain = %d, want in (0, 16]", q.BackingCap())
	}

	// Oversized queue releases backing buffer when drained.
	for i := range 128 {
		q.Push(nil, i)
	}
	for i := range 128 {
		v, ok := q.Pop(nil, 16)
		if !ok || v != i {
			t.Fatalf("Pop(%d) = (%d, %v), want (%d, true)", i, v, ok, i)
		}
	}
	if q.BackingCap() != 0 {
		t.Errorf("BackingCap after oversized drain = %d, want 0", q.BackingCap())
	}
}

func TestShiftQueueCompactAndShrink(t *testing.T) {
	t.Parallel()

	var q poll.ShiftQueue[int]
	const maxIdle = 16

	// Push 256 elements, pop 240 leaving 16 (< cap/4): triggers shrink reallocation.
	for i := range 256 {
		q.Push(nil, i)
	}
	for i := range 240 {
		v, ok := q.Pop(nil, maxIdle)
		if !ok || v != i {
			t.Fatalf("Pop(%d) = (%d, %v), want (%d, true)", i, v, ok, i)
		}
	}
	if q.Len() != 16 {
		t.Errorf("Len = %d, want 16", q.Len())
	}
	if q.BackingCap() >= 256 {
		t.Errorf("BackingCap after sparse drain = %d, want < 256", q.BackingCap())
	}
	for i := 240; i < 256; i++ {
		v, ok := q.Pop(nil, maxIdle)
		if !ok || v != i {
			t.Fatalf("Pop(%d) = (%d, %v), want (%d, true)", i, v, ok, i)
		}
	}
}

func TestShiftQueueZeroesPoppedForGC(t *testing.T) {
	type payload struct {
		data [64]byte
	}
	var q poll.ShiftQueue[*payload]
	first := &payload{}
	wp := weak.Make(first)
	q.Push(nil, first)
	q.Push(nil, &payload{})
	first = nil

	v, ok := q.Pop(nil, 16)
	if !ok || v == nil {
		t.Fatal("Pop = nil, want non-nil")
	}
	v = nil

	for range 10 {
		runtime.GC()
		if wp.Value() == nil {
			break
		}
	}
	if wp.Value() != nil {
		t.Error("popped element was not cleared for GC")
	}
}
