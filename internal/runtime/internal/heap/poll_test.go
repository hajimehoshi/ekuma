// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func TestPollerAllocDebt(t *testing.T) {
	t.Parallel()

	t.Run("cumulative sub-threshold allocations trigger poll", func(t *testing.T) {
		var p heap.Poller
		heap.PollerStartPollWatchdog(&p, 0, nil)
		defer heap.PollerStopPollWatchdog(&p)

		// Each call allocates just over half of poll.Interval bytes,
		// so every second call crosses the cumulative debt threshold.
		halfValues := poll.AllocLimit[heap.Value]()/2 + 1
		for range 8 {
			_ = poll.MakeSlice[heap.Value](&p, halfValues)
		}
		polls, _ := heap.PollerStopPollWatchdog(&p)
		if polls != 4 {
			t.Errorf("polls = %d, want 4", polls)
		}
	})

	t.Run("explicit Poll resets allocDebt", func(t *testing.T) {
		var p heap.Poller
		heap.PollerStartPollWatchdog(&p, 0, nil)
		defer heap.PollerStopPollWatchdog(&p)

		// Charge 60 KiB, then Poll() resets debt to 0, then charge another 60 KiB.
		// Only the explicit Poll() should have fired.
		poll.BeforeAllocBytes(&p, 60<<10)
		p.Poll()
		poll.BeforeAllocBytes(&p, 60<<10)
		polls, _ := heap.PollerStopPollWatchdog(&p)
		if polls != 1 {
			t.Errorf("polls = %d, want 1", polls)
		}
	})

	t.Run("mixed helpers share allocDebt", func(t *testing.T) {
		var p heap.Poller
		heap.PollerStartPollWatchdog(&p, 0, nil)
		defer heap.PollerStopPollWatchdog(&p)

		// 30 KiB + 30 KiB + 10 KiB = 70 KiB >= 64 KiB => 1 poll.
		_ = poll.MakeSliceCap[byte](&p, 0, 30<<10)
		_ = poll.MakeMap[uint64, uint64](&p, (30<<10)/16)
		poll.BeforeAllocFor[uint64](&p, (10<<10)/8)
		polls, _ := heap.PollerStopPollWatchdog(&p)
		if polls != 1 {
			t.Errorf("polls = %d, want 1", polls)
		}
	})

	t.Run("ChargeWork shares debt with ChargeAlloc and handles nil", func(t *testing.T) {
		var nilPoller *heap.Poller
		nilPoller.ChargeWork(poll.Interval)
		nilPoller.ChargeAlloc(poll.Interval)

		var p heap.Poller
		heap.PollerStartPollWatchdog(&p, 0, nil)
		defer heap.PollerStopPollWatchdog(&p)

		p.ChargeWork(poll.Interval / 2)
		p.ChargeAlloc(poll.Interval / 2)
		polls, _ := heap.PollerStopPollWatchdog(&p)
		if polls != 1 {
			t.Errorf("polls = %d, want 1", polls)
		}
	})
}
