// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package poll_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

func TestPeakMapBasicAndShrink(t *testing.T) {
	t.Parallel()

	var m poll.PeakMap[int, int]
	if m.Allocated() || m.Len() != 0 || m.Peak() != 0 {
		t.Errorf("zero PeakMap: allocated=%v len=%d peak=%d", m.Allocated(), m.Len(), m.Peak())
	}
	if m.ShrinkIfNeeded(nil, 64) {
		t.Error("ShrinkIfNeeded on zero map = true, want false")
	}

	// Below minCap floor: does not reallocate while non-empty, releases when empty.
	for i := range 32 {
		m.Set(i, i*10)
	}
	if m.Len() != 32 || m.Peak() != 32 {
		t.Errorf("after 32 inserts: len=%d peak=%d, want 32, 32", m.Len(), m.Peak())
	}
	for i := range 30 {
		m.Delete(i)
	}
	if m.ShrinkIfNeeded(nil, 64) {
		t.Error("ShrinkIfNeeded below minCap floor = true, want false")
	}
	if m.Peak() != 32 {
		t.Errorf("Peak below floor = %d, want 32", m.Peak())
	}
	m.Delete(30)
	m.Delete(31)
	if !m.ShrinkIfNeeded(nil, 64) {
		t.Error("ShrinkIfNeeded on empty map = false, want true")
	}
	if m.Allocated() || m.Peak() != 0 {
		t.Errorf("after empty shrink: allocated=%v peak=%d, want false, 0", m.Allocated(), m.Peak())
	}

	// At minCap floor (peak == 64): does not reallocate while non-empty.
	for i := range 64 {
		m.Set(i, i+1)
	}
	for i := range 48 {
		m.Delete(i)
	}
	if m.ShrinkIfNeeded(nil, 64) {
		t.Error("ShrinkIfNeeded at peak == minCap = true, want false")
	}
	m.Reset()

	// Above minCap floor (peak == 68): shrinks once len <= (peak-1)/4 (16).
	for i := range 68 {
		m.Set(i, i+1)
	}
	for i := range 51 {
		m.Delete(i)
	}
	// 17 remaining > (68-1)/4 (16): should not shrink yet.
	if m.ShrinkIfNeeded(nil, 64) {
		t.Error("ShrinkIfNeeded at 17/68 = true, want false")
	}
	m.Delete(51)
	// 16 remaining <= (68-1)/4 (16): should shrink.
	if !m.ShrinkIfNeeded(nil, 64) {
		t.Error("ShrinkIfNeeded at 16/68 = false, want true")
	}
	if m.Len() != 16 || m.Peak() != 16 {
		t.Errorf("after shrink: len=%d peak=%d, want 16, 16", m.Len(), m.Peak())
	}
	for i := 52; i < 68; i++ {
		v, ok := m.Get(i)
		if !ok || v != i+1 {
			t.Errorf("Get(%d) = (%d, %v), want (%d, true)", i, v, ok, i+1)
		}
	}
}

func TestPeakMapShrinkPolls(t *testing.T) {
	t.Parallel()

	var m poll.PeakMap[int, int]
	const keep = poll.Interval
	const total = keep*4 + 1
	for i := range total {
		m.Set(i, i)
	}
	for i := keep; i < total; i++ {
		m.Delete(i)
	}
	var polls int
	p := poll.Func(func() {
		polls++
	})
	if !m.ShrinkIfNeeded(p, 64) {
		t.Fatal("ShrinkIfNeeded = false, want true")
	}
	if polls < 2 {
		t.Errorf("polls = %d, want >= 2 (allocation + copy)", polls)
	}
	if m.Len() != keep || m.Peak() != keep {
		t.Errorf("len=%d peak=%d, want %d, %d", m.Len(), m.Peak(), keep, keep)
	}
}

func TestPeakMapAllAndReset(t *testing.T) {
	t.Parallel()

	var m poll.PeakMap[int, int]
	for i := range 128 {
		m.Set(i, i)
	}
	for i := 16; i < 128; i++ {
		m.Delete(i)
	}
	if !m.ShrinkIfNeeded(nil, 64) {
		t.Error("ShrinkIfNeeded = false, want true")
	}
	if m.Len() != 16 || m.Peak() != 16 {
		t.Errorf("after shrink: len=%d peak=%d, want 16, 16", m.Len(), m.Peak())
	}
	var count int
	for k, v := range m.All() {
		if k != v {
			t.Errorf("entry (%d, %d) mismatch", k, v)
		}
		count++
	}
	if count != 16 {
		t.Errorf("All yielded %d entries, want 16", count)
	}
	m.Reset()
	if m.Allocated() || m.Len() != 0 || m.Peak() != 0 {
		t.Errorf("after Reset: allocated=%v len=%d peak=%d", m.Allocated(), m.Len(), m.Peak())
	}
}
