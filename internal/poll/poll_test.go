// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package poll_test

import (
	"math"
	"strings"
	"testing"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

func TestFuncPoll(t *testing.T) {
	t.Parallel()
	var nilFn poll.Func
	nilFn.Poll()

	var called int
	fn := poll.Func(func() {
		called++
	})
	fn.Poll()
	if called != 1 {
		t.Errorf("called = %d, want 1", called)
	}
}

func TestChunkFor(t *testing.T) {
	t.Parallel()
	if got := poll.ChunkFor[byte](); got != poll.Chunk {
		t.Errorf("ChunkFor[byte]() = %d, want %d", got, poll.Chunk)
	}
	if got := poll.ChunkFor[struct{}](); got != poll.Chunk {
		t.Errorf("ChunkFor[struct{}]() = %d, want %d", got, poll.Chunk)
	}
	if got := poll.ChunkFor[uint64](); got <= 0 || got > poll.Chunk {
		t.Errorf("ChunkFor[uint64]() = %d, want in (0, %d]", got, poll.Chunk)
	}
	if got := poll.ChunkFor[[8 << 20]byte](); got != 1 {
		t.Errorf("ChunkFor[[8<<20]byte]() = %d, want 1", got)
	}
}

func TestClear(t *testing.T) {
	t.Parallel()
	type block [64 << 10]byte
	chunk := poll.ChunkFor[block]()
	if chunk <= 0 {
		t.Fatalf("ChunkFor[block]() = %d, want > 0", chunk)
	}

	t.Run("nil poller", func(t *testing.T) {
		s := make([]int, 8)
		for i := range s {
			s[i] = i + 1
		}
		poll.Clear(nil, s)
		for i, v := range s {
			if v != 0 {
				t.Errorf("s[%d] = %d, want 0", i, v)
			}
		}
	})

	t.Run("chunked polling", func(t *testing.T) {
		s := make([]block, chunk*2+1)
		s[0][0] = 1
		s[chunk][0] = 2
		s[len(s)-1][0] = 3

		var polls int
		poll.Clear(poll.Func(func() {
			polls++
		}), s)

		if polls != 2 {
			t.Errorf("polls = %d, want 2", polls)
		}
		if s[0][0] != 0 || s[chunk][0] != 0 || s[len(s)-1][0] != 0 {
			t.Errorf("elements not cleared: %d, %d, %d", s[0][0], s[chunk][0], s[len(s)-1][0])
		}
	})
}

func TestPacerSteps(t *testing.T) {
	t.Parallel()
	var p poll.Pacer
	var polls int
	poller := poll.Func(func() {
		polls++
	})

	// Non-positive steps must be ignored.
	p.Steps(poller, 0)
	p.Steps(poller, -1)
	p.Steps(poller, math.MinInt)
	if polls != 0 {
		t.Errorf("polls after non-positive Steps = %d, want 0", polls)
	}

	// Just below Interval does not poll.
	p.Steps(poller, poll.Interval-1)
	if polls != 0 {
		t.Errorf("polls at Interval-1 = %d, want 0", polls)
	}

	// One more step triggers a poll and resets the counter.
	p.Step(poller)
	if polls != 1 {
		t.Errorf("polls at Interval = %d, want 1", polls)
	}

	// Huge step near MaxInt must not overflow and must trigger a poll.
	p.Steps(poller, poll.Interval/2)
	p.Steps(poller, math.MaxInt)
	if polls != 2 {
		t.Errorf("polls after MaxInt Steps = %d, want 2", polls)
	}

	// Nil poller is safe even when crossing Interval.
	p.Steps(nil, poll.Interval)
	if polls != 2 {
		t.Errorf("polls after nil poller = %d, want 2", polls)
	}
}

func TestPacerFlush(t *testing.T) {
	t.Parallel()
	dp := &debtPoller{}

	// Flushing an empty pacer charges nothing.
	var p poll.Pacer
	p.Flush(dp)
	if dp.polls != 0 || dp.debt != 0 {
		t.Errorf("empty Flush charged work: polls=%d debt=%d, want 0/0", dp.polls, dp.debt)
	}

	// Repeated sub-interval flushes accumulate until reaching poll.Interval.
	p.Steps(dp, poll.Interval/2)
	p.Flush(dp)
	if dp.polls != 0 || dp.debt != poll.Interval/2 {
		t.Errorf("after first Flush: polls=%d debt=%d, want 0/%d", dp.polls, dp.debt, poll.Interval/2)
	}

	// A second Flush without new steps does not double-charge.
	p.Flush(dp)
	if dp.polls != 0 || dp.debt != poll.Interval/2 {
		t.Errorf("after duplicate Flush: polls=%d debt=%d, want 0/%d", dp.polls, dp.debt, poll.Interval/2)
	}

	// Crossing poll.Interval via Flush triggers a poll.
	p.Steps(dp, poll.Interval/2)
	p.Flush(dp)
	if dp.polls != 1 || dp.debt != 0 {
		t.Errorf("after second Flush: polls=%d debt=%d, want 1/0", dp.polls, dp.debt)
	}

	// Flushing with a nil poller resets accumulated steps without charging later.
	p.Steps(dp, poll.Interval/2)
	p.Flush(nil)
	p.Flush(dp)
	if dp.polls != 1 || dp.debt != 0 {
		t.Errorf("after nil Flush: polls=%d debt=%d, want 1/0", dp.polls, dp.debt)
	}
}

func TestModeFlush(t *testing.T) {
	t.Parallel()
	dp := &debtPoller{}
	active := poll.Active{
		Poller: dp,
	}

	var p poll.Pacer
	poll.Flush(&p, active)
	if dp.polls != 0 || dp.debt != 0 {
		t.Errorf("empty Flush[Active] charged work: polls=%d debt=%d, want 0/0", dp.polls, dp.debt)
	}

	poll.Steps(&p, active, poll.Interval/2)
	poll.Flush(&p, active)
	if dp.polls != 0 || dp.debt != poll.Interval/2 {
		t.Errorf("after first Flush[Active]: polls=%d debt=%d, want 0/%d", dp.polls, dp.debt, poll.Interval/2)
	}

	poll.Steps(&p, active, poll.Interval/2)
	poll.Flush(&p, active)
	if dp.polls != 1 || dp.debt != 0 {
		t.Errorf("after second Flush[Active]: polls=%d debt=%d, want 1/0", dp.polls, dp.debt)
	}

	// Flush[Noop] resets accumulated steps without charging or polling.
	poll.Steps(&p, poll.Noop{}, poll.Interval/2)
	poll.Flush(&p, poll.Noop{})
	poll.Flush(&p, active)
	if dp.polls != 1 || dp.debt != 0 {
		t.Errorf("after Flush[Noop]: polls=%d debt=%d, want 1/0", dp.polls, dp.debt)
	}
}

func TestShrinkMap(t *testing.T) {
	const n = poll.Interval
	m := make(map[int]int, n)
	for i := range n {
		m[i] = i + 1
	}
	var polls int
	p := poll.Func(func() { polls++ })
	got := poll.ShrinkMap(p, m, 4*n+1, 64)
	if polls < 2 {
		t.Errorf("polls = %d, want checks before allocation and during copying", polls)
	}
	if len(got) != n || got[n-1] != n {
		t.Error("rebuilt map lost entries")
	}
}

type customMode struct {
	poll.Token
	polls int
}

func (c *customMode) Poll() {
	c.polls++
}

func TestMode(t *testing.T) {
	t.Parallel()
	if poll.Enabled[poll.Noop]() {
		t.Error("Enabled[Noop]() = true, want false")
	}
	if !poll.Enabled[poll.Active]() {
		t.Error("Enabled[Active]() = false, want true")
	}
	if !poll.Enabled[*customMode]() {
		t.Error("Enabled[*customMode]() = false, want true")
	}

	var noop poll.Noop
	noop.Poll()

	var nilActive poll.Active
	nilActive.Poll()

	var activeCalls int
	active := poll.Active{
		Poller: poll.Func(func() {
			activeCalls++
		}),
	}
	var pacer poll.Pacer
	for range poll.Interval {
		poll.Step(&pacer, active)
	}
	if activeCalls != 1 {
		t.Errorf("activeCalls = %d, want 1", activeCalls)
	}

	custom := &customMode{}
	var customPacer poll.Pacer
	for range poll.Interval {
		poll.Step(&customPacer, custom)
	}
	if custom.polls != 1 {
		t.Errorf("custom.polls = %d, want 1", custom.polls)
	}
}

type debtPoller struct {
	debt  int
	polls int
}

func (d *debtPoller) Poll() {
	d.debt = 0
	d.polls++
}

func (d *debtPoller) ChargeAlloc(bytes int) {
	if bytes <= 0 {
		return
	}
	if bytes >= poll.Interval-d.debt {
		d.Poll()
		return
	}
	d.debt += bytes
}

func TestBeforeAllocAndAllocCharger(t *testing.T) {
	t.Parallel()
	dp := &debtPoller{}

	// Sub-threshold calls accumulate until reaching poll.Interval.
	for range 4 {
		poll.BeforeAllocBytes(dp, poll.Interval/2)
	}
	if dp.polls != 2 {
		t.Errorf("polls after BeforeAllocBytes = %d, want 2", dp.polls)
	}

	// Single over-threshold call polls immediately.
	poll.BeforeAllocFor[uint64](dp, poll.AllocLimit[uint64]()+1)
	if dp.polls != 3 {
		t.Errorf("polls after over-limit BeforeAllocFor = %d, want 3", dp.polls)
	}

	// poll.Active forwards ChargeAlloc.
	active := poll.Active{
		Poller: dp,
	}
	poll.BeforeAllocBytes(active, poll.Interval/2)
	poll.BeforeAllocBytes(active, poll.Interval/2)
	if dp.polls != 4 {
		t.Errorf("polls through Active = %d, want 4", dp.polls)
	}
}

func TestSubChunkWorkCharging(t *testing.T) {
	t.Parallel()

	t.Run("Copy", func(t *testing.T) {
		dp := &debtPoller{}
		src := make([]byte, poll.Interval/2)
		dst := make([]byte, poll.Interval/2)
		poll.Copy(dp, dst, src)
		poll.Copy(dp, dst, src)
		if dp.polls != 1 {
			t.Errorf("polls after two half-interval Copy calls = %d, want 1", dp.polls)
		}
	})

	t.Run("CopyString", func(t *testing.T) {
		dp := &debtPoller{}
		src := string(make([]byte, poll.Interval/2))
		dst := make([]byte, poll.Interval/2)
		poll.CopyString(dp, dst, src)
		poll.CopyString(dp, dst, src)
		if dp.polls != 1 {
			t.Errorf("polls after two half-interval CopyString calls = %d, want 1", dp.polls)
		}
	})

	t.Run("Clear", func(t *testing.T) {
		dp := &debtPoller{}
		s := make([]byte, poll.Interval/2)
		poll.Clear(dp, s)
		poll.Clear(dp, s)
		if dp.polls != 1 {
			t.Errorf("polls after two half-interval Clear calls = %d, want 1", dp.polls)
		}
	})

	t.Run("Ranges", func(t *testing.T) {
		dp := &debtPoller{}
		for range 2 {
			for range poll.Ranges(dp, poll.Interval/2, poll.Interval) {
			}
		}
		if dp.polls != 1 {
			t.Errorf("polls after two half-interval Ranges calls = %d, want 1", dp.polls)
		}
	})

	t.Run("Ranges early exit", func(t *testing.T) {
		dp := &debtPoller{}
		for range 2 {
			for range poll.Ranges(dp, poll.Interval, poll.Interval/2) {
				break
			}
		}
		if dp.polls != 1 {
			t.Errorf("polls after two half-interval early-exit Ranges calls = %d, want 1", dp.polls)
		}

		dpMulti := &debtPoller{}
		for range 2 {
			for range poll.Ranges(dpMulti, 3*poll.Interval, poll.Interval/2) {
				break
			}
		}
		if dpMulti.polls != 1 {
			t.Errorf("polls after two multi-chunk early-exit Ranges calls = %d, want 1", dpMulti.polls)
		}

		dpSmall := &debtPoller{}
		for range 1024 {
			for range poll.Ranges(dpSmall, poll.Interval, 256) {
				break
			}
		}
		if dpSmall.polls != 0 || dpSmall.debt != 0 {
			t.Errorf("sub-threshold early-exit Ranges charged work: polls=%d debt=%d, want 0/0", dpSmall.polls, dpSmall.debt)
		}
	})

	t.Run("ScanRanges", func(t *testing.T) {
		// Early exit after a small amount of work on a 1 MiB chunk must not charge the full chunk.
		dpEarlySmall := &debtPoller{}
		for range 1024 {
			poll.ScanRanges(dpEarlySmall, poll.Chunk, poll.Chunk, func(start, end int) (int, bool) {
				return 5, true
			})
		}
		if dpEarlySmall.polls != 0 || dpEarlySmall.debt != 0 {
			t.Errorf("small early-exit ScanRanges charged work: polls=%d debt=%d, want 0/0", dpEarlySmall.polls, dpEarlySmall.debt)
		}

		// Early exit after half an interval charges proportionally so two calls trigger 1 poll.
		dpEarlyProp := &debtPoller{}
		for range 2 {
			poll.ScanRanges(dpEarlyProp, poll.Chunk, poll.Chunk, func(start, end int) (int, bool) {
				return poll.Interval / 2, true
			})
		}
		if dpEarlyProp.polls != 1 {
			t.Errorf("polls after two half-interval early-exit ScanRanges calls = %d, want 1", dpEarlyProp.polls)
		}

		// Complete chunk-0 exhaustion charges step.
		dpExhaust := &debtPoller{}
		for range 2 {
			poll.ScanRanges(dpExhaust, poll.Interval/2, poll.Interval, func(start, end int) (int, bool) {
				return 0, false
			})
		}
		if dpExhaust.polls != 1 {
			t.Errorf("polls after two half-interval exhausted ScanRanges calls = %d, want 1", dpExhaust.polls)
		}
	})

	t.Run("CompareString", func(t *testing.T) {
		half := strings.Repeat("a", poll.Interval/2)
		halfDiff := half[:len(half)-1] + "b"
		multi := strings.Repeat("a", 3*poll.Interval)
		multiChunk0Diff := multi[:poll.Interval/2] + "b" + multi[poll.Interval/2+1:]

		for _, tc := range []struct {
			name string
			a, b string
			want int
			reps int
		}{
			{
				name: "sub-interval equal",
				a:    half,
				b:    half,
				want: 0,
				reps: 2,
			},
			{
				name: "sub-interval mismatch",
				a:    half,
				b:    halfDiff,
				want: -1,
				reps: 2,
			},
			{
				name: "multi-chunk chunk-0 mismatch",
				a:    multi,
				b:    multiChunk0Diff,
				want: -1,
				reps: 1,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dp := &debtPoller{}
				for range tc.reps {
					if got := poll.CompareString(dp, tc.a, tc.b); got != tc.want {
						t.Errorf("CompareString = %d, want %d", got, tc.want)
					}
				}
				if dp.polls == 0 {
					t.Errorf("polls = 0, want > 0")
				}
			})
		}
	})

	t.Run("EqualString", func(t *testing.T) {
		half := strings.Repeat("a", poll.Interval/2)
		halfDiff := half[:len(half)-1] + "b"
		multi := strings.Repeat("a", 3*poll.Interval)
		multiChunk0Diff := multi[:poll.Interval/2] + "b" + multi[poll.Interval/2+1:]

		for _, tc := range []struct {
			name string
			a, b string
			want bool
			reps int
		}{
			{
				name: "sub-interval equal",
				a:    half,
				b:    half,
				want: true,
				reps: 2,
			},
			{
				name: "sub-interval mismatch",
				a:    half,
				b:    halfDiff,
				want: false,
				reps: 2,
			},
			{
				name: "multi-chunk chunk-0 mismatch",
				a:    multi,
				b:    multiChunk0Diff,
				want: false,
				reps: 1,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dp := &debtPoller{}
				for range tc.reps {
					if got := poll.EqualString(dp, tc.a, tc.b); got != tc.want {
						t.Errorf("EqualString = %t, want %t", got, tc.want)
					}
				}
				if dp.polls == 0 {
					t.Errorf("polls = 0, want > 0")
				}
			})
		}
	})

	t.Run("small slices skip work charging", func(t *testing.T) {
		dp := &debtPoller{}
		src := make([]byte, 256)
		dst := make([]byte, 256)
		for range 1024 {
			poll.Copy(dp, dst, src)
			poll.Clear(dp, dst)
			for range poll.Ranges(dp, 256, poll.Interval) {
			}
		}
		if dp.polls != 0 || dp.debt != 0 {
			t.Errorf("small operations charged work: polls=%d debt=%d, want 0/0", dp.polls, dp.debt)
		}
	})
}

func TestAppendAllocPolling(t *testing.T) {
	t.Parallel()

	n := poll.AllocLimit[int32]() + 2

	t.Run("Append", func(t *testing.T) {
		dp := &debtPoller{}
		var s []int32
		for i := range n {
			s = poll.Append(dp, s, int32(i))
		}
		if len(s) != n {
			t.Errorf("len(s) = %d, want %d", len(s), n)
		}
		if dp.polls == 0 {
			t.Errorf("polls = 0, want > 0")
		}
	})

	t.Run("AppendCap", func(t *testing.T) {
		dp := &debtPoller{}
		var s []int32
		for i := range n {
			s = poll.AppendCap(dp, s, int32(i), n)
		}
		if len(s) != n {
			t.Errorf("len(s) = %d, want %d", len(s), n)
		}
		if cap(s) != n {
			t.Errorf("cap(s) = %d, want %d", cap(s), n)
		}
		if dp.polls == 0 {
			t.Errorf("polls = 0, want > 0")
		}
	})

	t.Run("AppendSlice", func(t *testing.T) {
		dp := &debtPoller{}
		var s []int32
		chunk := []int32{1, 2, 3, 4}
		for len(s) < n {
			s = poll.AppendSlice(dp, s, chunk...)
		}
		if len(s) < n {
			t.Errorf("len(s) = %d, want >= %d", len(s), n)
		}
		if dp.polls == 0 {
			t.Errorf("polls = 0, want > 0")
		}
	})

	t.Run("AppendString", func(t *testing.T) {
		dp := &debtPoller{}
		var s []byte
		const chunk = "abcd"
		want := poll.Interval + len(chunk)
		for len(s) < want {
			s = poll.AppendString(dp, s, chunk)
		}
		if len(s) < want {
			t.Errorf("len(s) = %d, want >= %d", len(s), want)
		}
		if dp.polls == 0 {
			t.Errorf("polls = 0, want > 0")
		}
	})
}

func TestCompareStringAndEqualString(t *testing.T) {
	t.Parallel()

	prefix := strings.Repeat("a", poll.Interval*2+17)
	a := prefix + "b"
	b := prefix + "c"

	var polls int
	p := poll.Func(func() {
		polls++
	})
	if got := poll.CompareString(p, a, b); got >= 0 {
		t.Errorf("CompareString(a, b) = %d, want < 0", got)
	}
	if polls < 2 {
		t.Errorf("CompareString polls = %d, want >= 2", polls)
	}

	polls = 0
	if !poll.EqualString(p, a, a) {
		t.Error("EqualString(a, a) = false, want true")
	}
	if polls < 2 {
		t.Errorf("EqualString polls = %d, want >= 2", polls)
	}

	if poll.EqualString(p, a, b) {
		t.Error("EqualString(a, b) = true, want false")
	}

	// Verify cancellation via panic during long comparison.
	type stopSignal struct{}
	cancelPoller := poll.Func(func() {
		panic(stopSignal{})
	})
	for _, tc := range []struct {
		name string
		run  func()
	}{
		{
			name: "CompareString",
			run:  func() { _ = poll.CompareString(cancelPoller, a, b) },
		},
		{
			name: "EqualString",
			run:  func() { _ = poll.EqualString(cancelPoller, a, a) },
		},
	} {
		t.Run("Cancel_"+tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != (stopSignal{}) {
					t.Errorf("recover = %v, want stopSignal", r)
				}
			}()
			tc.run()
		})
	}
}

func TestBoundedWithinLimit(t *testing.T) {
	t.Parallel()

	poll.Work(poll.Bounded, poll.Interval)
	poll.BeforeAllocBytes(poll.Bounded, poll.Interval)
	poll.BeforeAllocFor[uint64](poll.Bounded, poll.AllocLimit[uint64]())

	var p poll.Pacer
	p.Steps(poll.Bounded, poll.Interval-1)
	p.Flush(poll.Bounded)

	for range poll.Ranges(poll.Bounded, poll.Interval-1, poll.Interval) {
	}

	type block [64 << 10]byte
	chunk := poll.ChunkFor[block]()
	src := make([]block, chunk)
	dst := make([]block, chunk)
	if got := poll.Copy(poll.Bounded, dst, src); got != chunk {
		t.Errorf("Copy(Bounded) = %d, want %d", got, chunk)
	}
	poll.Clear(poll.Bounded, dst)

	str := strings.Repeat("a", poll.Interval)
	strDst := make([]byte, len(str))
	if got := poll.CopyString(poll.Bounded, strDst, str); got != len(str) {
		t.Errorf("CopyString(Bounded) = %d, want %d", got, len(str))
	}
	if got := poll.CompareString(poll.Bounded, str, str); got != 0 {
		t.Errorf("CompareString(Bounded) = %d, want 0", got)
	}
	if !poll.EqualString(poll.Bounded, str, str) {
		t.Error("EqualString(Bounded) = false, want true")
	}
}

func TestMakeMapInitHintCap(t *testing.T) {
	t.Parallel()

	if got := poll.MapInitHint[uint64, uint64](0); got != 0 {
		t.Errorf("MapInitHint(0) = %d, want 0", got)
	}
	if got := poll.MapInitHint[uint64, uint64](-5); got != 0 {
		t.Errorf("MapInitHint(-5) = %d, want 0", got)
	}

	// Below AllocLimit, hint is preserved and exact debt is charged without polling.
	type entry struct {
		key   uint64
		value uint64
	}
	small := poll.AllocLimit[entry]() / 2
	if got := poll.MapInitHint[uint64, uint64](small); got != small {
		t.Errorf("MapInitHint(%d) = %d, want %d", small, got, small)
	}
	dp := &debtPoller{}
	_ = poll.MakeMap[uint64, uint64](dp, small)
	if dp.polls != 0 || dp.debt != small*int(unsafe.Sizeof(entry{})) {
		t.Errorf("small MakeMap: polls=%d debt=%d, want 0/%d", dp.polls, dp.debt, small*int(unsafe.Sizeof(entry{})))
	}

	// Large hint is capped so initial allocation stays within MaxMapInitBytes while still
	// exceeding AllocLimit and polling before allocation.
	const huge = 1 << 24
	hint := poll.MapInitHint[uint64, uint64](huge)
	wantCap := poll.MaxMapInitBytes / int(unsafe.Sizeof(entry{}))
	if hint != wantCap {
		t.Errorf("MapInitHint(%d) = %d, want %d", huge, hint, wantCap)
	}
	if hint <= poll.AllocLimit[entry]() {
		t.Errorf("capped hint %d <= AllocLimit %d", hint, poll.AllocLimit[entry]())
	}
	dpHuge := &debtPoller{}
	m := poll.MakeMap[uint64, uint64](dpHuge, huge)
	if dpHuge.polls != 1 {
		t.Errorf("huge MakeMap polls = %d, want 1", dpHuge.polls)
	}
	m[1] = 2
	if m[1] != 2 {
		t.Errorf("m[1] = %d, want 2", m[1])
	}

	// Tiny entry types use at least pointer-sized accounting so hint stays bounded on 32-bit and 64-bit.
	tinyHint := poll.MapInitHint[uint8, struct{}](huge)
	wantTinyCap := poll.MaxMapInitBytes / int(unsafe.Sizeof(uintptr(0)))
	if tinyHint != wantTinyCap {
		t.Errorf("MapInitHint[uint8, struct{}](%d) = %d, want %d", huge, tinyHint, wantTinyCap)
	}

	// Oversized entry types clamp hint to 1.
	type hugeEntry [poll.MaxMapInitBytes + 64]byte
	if got := poll.MapInitHint[uint64, hugeEntry](100); got != 1 {
		t.Errorf("MapInitHint[uint64, hugeEntry](100) = %d, want 1", got)
	}
}

func TestReverse(t *testing.T) {
	t.Parallel()

	t.Run("small", func(t *testing.T) {
		s := []int{1, 2, 3, 4, 5}
		poll.Reverse(nil, s)
		want := []int{5, 4, 3, 2, 1}
		for i := range want {
			if s[i] != want[i] {
				t.Errorf("s[%d] = %d, want %d", i, s[i], want[i])
			}
		}
	})

	t.Run("medium charges work", func(t *testing.T) {
		n := poll.WorkThreshold + 17
		s := make([]int, n)
		for i := range s {
			s[i] = i
		}
		dp := &debtPoller{}
		poll.Reverse(dp, s)
		if dp.debt != n {
			t.Errorf("debt = %d, want %d", dp.debt, n)
		}
		if s[0] != n-1 || s[n-1] != 0 {
			t.Errorf("endpoints = (%d, %d), want (%d, 0)", s[0], s[n-1], n-1)
		}
	})

	t.Run("large polls periodically", func(t *testing.T) {
		n := poll.Interval*4 + 3
		s := make([]int, n)
		for i := range s {
			s[i] = i
		}
		var polls int
		poll.Reverse(poll.Func(func() { polls++ }), s)
		if polls == 0 {
			t.Error("Reverse on large slice did not poll")
		}
		if s[0] != n-1 || s[n/2] != n/2 || s[n-1] != 0 {
			t.Errorf("reversed sample = (%d, %d, %d), want (%d, %d, 0)", s[0], s[n/2], s[n-1], n-1, n/2)
		}
	})
}
