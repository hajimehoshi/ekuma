// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package poll_test

import (
	"math"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

func TestPacerStepsOverflowAndNonPositive(t *testing.T) {
	var polls int
	poller := poll.Func(func() { polls++ })

	var p poll.Pacer
	p.Steps(poller, 0)
	p.Steps(poller, -1)
	p.Steps(poller, math.MinInt)
	if polls != 0 {
		t.Errorf("non-positive Steps polled %d times, want 0", polls)
	}

	// Advance near the interval, then add math.MaxInt without overflowing int.
	p.Steps(poller, poll.Interval-1)
	if polls != 0 {
		t.Errorf("after Interval-1 steps: polls = %d, want 0", polls)
	}
	p.Steps(poller, math.MaxInt)
	if polls != 1 {
		t.Errorf("after math.MaxInt steps: polls = %d, want 1", polls)
	}

	// Pacer must have reset to 0 after polling.
	p.Steps(poller, poll.Interval-1)
	if polls != 1 {
		t.Errorf("after reset + Interval-1: polls = %d, want 1", polls)
	}
	p.Steps(poller, 1)
	if polls != 2 {
		t.Errorf("after reset + Interval: polls = %d, want 2", polls)
	}
}

func TestChunkEndNoOverflow(t *testing.T) {
	const n = math.MaxInt
	if got := poll.ChunkEnd(n-3, poll.Chunk, n); got != n {
		t.Errorf("ChunkEnd(%d, %d, %d) = %d, want %d", n-3, poll.Chunk, n, got, n)
	}
	if got := poll.ChunkEnd(0, poll.Chunk, n); got != poll.Chunk {
		t.Errorf("ChunkEnd(0, %d, %d) = %d, want %d", poll.Chunk, n, got, poll.Chunk)
	}
	if got := poll.ChunkEnd(n-poll.Chunk, poll.Chunk, n); got != n {
		t.Errorf("ChunkEnd(%d, %d, %d) = %d, want %d", n-poll.Chunk, poll.Chunk, n, got, n)
	}
}
