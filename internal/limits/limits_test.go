// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package limits_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/limits"
)

func TestShrinkableBufferLength(t *testing.T) {
	if got := limits.BufferLength(); got != limits.MaxBufferLength {
		t.Errorf("initial BufferLength() = %d, want %d", got, limits.MaxBufferLength)
	}
	prev := limits.SetBufferLength(64)
	defer limits.SetBufferLength(prev)
	if prev != limits.MaxBufferLength {
		t.Errorf("SetBufferLength(64) prev = %d, want %d", prev, limits.MaxBufferLength)
	}
	if got := limits.BufferLength(); got != 64 {
		t.Errorf("BufferLength() = %d, want 64", got)
	}
	limits.SetBufferLength(-5)
	if got := limits.BufferLength(); got != 0 {
		t.Errorf("BufferLength() after negative = %d, want 0", got)
	}
	limits.SetBufferLength(limits.MaxBufferLength + 100)
	if got := limits.BufferLength(); got != limits.MaxBufferLength {
		t.Errorf("BufferLength() after overflow = %d, want %d", got, limits.MaxBufferLength)
	}
}

func TestShrinkableStringLength(t *testing.T) {
	if got := limits.StringLength(); got != limits.MaxStringLength {
		t.Errorf("initial StringLength() = %d, want %d", got, limits.MaxStringLength)
	}
	prev := limits.SetStringLength(128)
	defer limits.SetStringLength(prev)
	if prev != limits.MaxStringLength {
		t.Errorf("SetStringLength(128) prev = %d, want %d", prev, limits.MaxStringLength)
	}
	if got := limits.StringLength(); got != 128 {
		t.Errorf("StringLength() = %d, want 128", got)
	}
	limits.SetStringLength(-1)
	if got := limits.StringLength(); got != 0 {
		t.Errorf("StringLength() after negative = %d, want 0", got)
	}
	limits.SetStringLength(limits.MaxStringLength + 100)
	if got := limits.StringLength(); got != limits.MaxStringLength {
		t.Errorf("StringLength() after overflow = %d, want %d", got, limits.MaxStringLength)
	}
}

func TestShouldDetach(t *testing.T) {
	const minBacking = limits.MinDetachBackingBytes
	cases := []struct {
		name       string
		subLen     int
		backingLen int
		want       bool
	}{
		{
			name:       "small backing never detaches",
			subLen:     100,
			backingLen: minBacking - 1,
			want:       false,
		},
		{
			name:       "full buffer never detaches",
			subLen:     minBacking,
			backingLen: minBacking,
			want:       false,
		},
		{
			name:       "sub at threshold detaches from larger backing",
			subLen:     minBacking,
			backingLen: minBacking + 1,
			want:       true,
		},
		{
			name:       "sub above threshold and above quarter stays shared",
			subLen:     minBacking + 1,
			backingLen: 2 * minBacking,
			want:       false,
		},
		{
			name:       "sub above threshold at quarter detaches",
			subLen:     minBacking + 1,
			backingLen: 4 * (minBacking + 1),
			want:       true,
		},
	}
	for _, tc := range cases {
		if got := limits.ShouldDetach(tc.subLen, tc.backingLen); got != tc.want {
			t.Errorf("%s: ShouldDetach(%d, %d) = %v, want %v", tc.name, tc.subLen, tc.backingLen, got, tc.want)
		}
	}
}
