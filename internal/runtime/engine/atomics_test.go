// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/runtime/quiet"
)

func TestNotifyDuringDiscard(t *testing.T) {
	notify := newTestContext(t)
	stopped := newTestContext(t)
	live := newTestContext(t)
	block := heap.NewSharedDataBlock(nil, 4, -1)
	wait := func(cx *engine.ExecutionContext) {
		b := cx.NewSharedArrayBufferObject(nil, block)
		a := cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)
		if _, ok := cx.Wait(heap.ObjectExtState(a).(*heap.TypedArray), 0, 0, math.Inf(1), true); !ok {
			t.Fatal("waitAsync did not register a waiter")
		}
	}
	wait(stopped)
	wait(live)
	b := heap.ObjectExtState(notify.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)
	if got := notify.NotifyWaiters(b, 0, 1); got != 1 {
		t.Errorf("delivered %d notifications, want 1", got)
	}
	stopped.Discard()

	if ran, err := live.RunJobs(); ran || err != nil {
		t.Errorf("committed notification was forwarded: %v, %v", ran, err)
	}
	if got := notify.NotifyWaiters(b, 0, 1); got != 1 {
		t.Errorf("remaining waiters = %d, want 1", got)
	}
	if _, err := live.RunJobs(); err != nil {
		t.Fatal(err)
	}
	stopped = newTestContext(t)
	wait(stopped)
	wait(live)
	done := make(chan struct{})
	go func() {
		defer close(done)
		stopped.Discard()
	}()
	got := notify.NotifyWaiters(b, 0, 1)
	<-done
	if got != 1 {
		t.Errorf("concurrent notify = %d, want 1", got)
	}

	// Either discard won and live was notified, or stopped consumed it.
	ran, err := live.RunJobs()
	if err != nil {
		t.Fatal(err)
	}
	if remaining := notify.NotifyWaiters(b, 0, 1); ran != (remaining == 0) {
		t.Errorf("ran = %v, remaining = %d", ran, remaining)
	}
	runtime.KeepAlive(live)
}

func TestNotifyWaitersInterruptBetweenBatches(t *testing.T) {
	notify := newTestContext(t)
	filler := newTestContext(t)

	rep := newTestContext(t)

	block := heap.NewSharedDataBlock(nil, 4, -1)
	waitAsync := func(cx *engine.ExecutionContext) {
		b := cx.NewSharedArrayBufferObject(nil, block)
		a := cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)
		if _, ok := cx.Wait(heap.ObjectExtState(a).(*heap.TypedArray), 0, 0, math.Inf(1), true); !ok {
			t.Fatal("waitAsync did not register a waiter")
		}
	}

	fillerBuf := filler.NewSharedArrayBufferObject(nil, block)
	fillerTA := heap.ObjectExtState(filler.NewTypedArrayObject(nil, element.Int32, fillerBuf, 0, 1)).(*heap.TypedArray)
	for range poll.Interval - 2 {
		if _, ok := filler.Wait(fillerTA, 0, 0, math.Inf(1), true); !ok {
			t.Fatal("filler waitAsync did not register a waiter")
		}
	}
	waitAsync(notify)

	waitAsync(rep)

	nb := heap.ObjectExtState(notify.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)
	cause := errors.New("test notify interrupt")
	notify.Interrupt(cause)
	var gotErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				gotErr = notify.RecoverInterrupt(r)
			}
		}()
		notify.NotifyWaiters(nb, 0, float64(poll.Interval+1))
	}()
	if !errors.Is(gotErr, cause) {
		t.Errorf("NotifyWaiters interrupt error = %v, want %v", gotErr, cause)
	}

	if got := filler.NotifyWaiters(nb, 0, 1); got != 1 {
		t.Errorf("remaining = %d, want 1", got)
	}
	runtime.KeepAlive(rep)
}

func TestAsyncWaitersShrinkAfterBurst(t *testing.T) {
	const burst = 300

	t.Run("AllNotified", func(t *testing.T) {
		cx := newTestContext(t)
		notifier := newTestContext(t)
		block := heap.NewSharedDataBlock(nil, 4, -1)
		b := cx.NewSharedArrayBufferObject(nil, block)
		ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)
		nb := heap.ObjectExtState(notifier.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)

		for range burst {
			if _, ok := cx.Wait(ta, 0, 0, 10_000, true); !ok {
				t.Fatal("waitAsync did not register a waiter")
			}
		}
		if got := notifier.NotifyWaiters(nb, 0, math.Inf(1)); got != burst {
			t.Errorf("NotifyWaiters = %d, want %d", got, burst)
		}
		if _, err := cx.RunJobs(); err != nil {
			t.Fatal(err)
		}

		allLen, allPeak, timedLen, timedCap, hasAllMap := engine.AsyncWaitersStats(cx)
		if allLen != 0 || allPeak != 0 || hasAllMap {
			t.Errorf("after draining all: allLen=%d allPeak=%d hasAllMap=%v, want 0, 0, false", allLen, allPeak, hasAllMap)
		}
		if timedLen != 0 || timedCap != 0 {
			t.Errorf("after draining all: timedLen=%d timedCap=%d, want 0, 0", timedLen, timedCap)
		}
	})

	t.Run("OneLongLivedRemains", func(t *testing.T) {
		now := time.Unix(1_000_000, 0)
		cx := newTestContext(t)
		cx.SetClock(func() time.Time { return now })
		notifier := newTestContext(t)
		block := heap.NewSharedDataBlock(nil, 4, -1)
		b := cx.NewSharedArrayBufferObject(nil, block)
		ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)
		nb := heap.ObjectExtState(notifier.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)

		// One long-timeout waiter plus a burst of short-timeout waiters.
		if _, ok := cx.Wait(ta, 0, 0, 60_000, true); !ok {
			t.Fatal("long waitAsync did not register a waiter")
		}
		for range burst {
			if _, ok := cx.Wait(ta, 0, 0, 10, true); !ok {
				t.Fatal("short waitAsync did not register a waiter")
			}
		}

		// Expire all short-timeout waiters while the long-lived waiter remains.
		now = now.Add(time.Second)
		if _, err := cx.RunJobs(); err != nil {
			t.Fatal(err)
		}

		allLen, allPeak, timedLen, timedCap, hasAllMap := engine.AsyncWaitersStats(cx)
		if allLen != 1 || !hasAllMap {
			t.Errorf("with one survivor: allLen=%d hasAllMap=%v, want 1, true", allLen, hasAllMap)
		}
		if allPeak >= 64 {
			t.Errorf("with one survivor: allPeak=%d, want < 64", allPeak)
		}
		if timedLen != 1 {
			t.Errorf("with one survivor: timedLen=%d, want 1", timedLen)
		}
		if timedCap >= 64 {
			t.Errorf("with one survivor: timedCap=%d, want < 64", timedCap)
		}

		// Notify the last waiter and verify full release.
		if got := notifier.NotifyWaiters(nb, 0, 1); got != 1 {
			t.Errorf("NotifyWaiters(last) = %d, want 1", got)
		}
		if _, err := cx.RunJobs(); err != nil {
			t.Fatal(err)
		}
		allLen, allPeak, timedLen, timedCap, hasAllMap = engine.AsyncWaitersStats(cx)
		if allLen != 0 || allPeak != 0 || hasAllMap || timedLen != 0 || timedCap != 0 {
			t.Errorf("after final notify: allLen=%d allPeak=%d hasAllMap=%v timedLen=%d timedCap=%d, want all zero/false",
				allLen, allPeak, hasAllMap, timedLen, timedCap)
		}
	})
}

func TestWaitAsyncOrphanAndNotifyRace(t *testing.T) {
	cx := newTestContext(t)
	notifier := newTestContext(t)

	const rounds = 32
	notifyCh := make(chan *heap.SharedDataBlock, rounds)
	var wg sync.WaitGroup
	wg.Go(func() {
		for blk := range notifyCh {
			nb := heap.ObjectExtState(notifier.NewSharedArrayBufferObject(nil, blk)).(*heap.ArrayBuffer)
			notifier.NotifyWaiters(nb, 0, 1)
		}
	})

	for i := range rounds {
		blk := heap.NewSharedDataBlock(nil, 4, -1)
		b := cx.NewSharedArrayBufferObject(nil, blk)
		ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)
		if _, ok := cx.Wait(ta, 0, 0, math.Inf(1), true); !ok {
			t.Fatal("waitAsync did not register an indefinite waiter")
		}
		if i%2 == 0 {
			notifyCh <- blk
		}
		if i%4 == 0 {
			runtime.GC()
			if _, err := cx.RunJobs(); err != nil {
				t.Fatal(err)
			}
		}
	}
	close(notifyCh)
	wg.Wait()

	deadline := time.Now().Add(10 * time.Second)
	for {
		runtime.GC()
		if _, err := cx.RunJobs(); err != nil {
			t.Fatal(err)
		}
		allLen, _, _, _, _ := engine.AsyncWaitersStats(cx)
		if allLen == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("asyncWaiters not drained after orphan/notify race: allLen = %d, want 0", allLen)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestIndefiniteWaitersShrinkWithinBlock(t *testing.T) {
	cx := newTestContext(t)
	block := heap.NewSharedDataBlock(nil, 4, -1)
	b := cx.NewSharedArrayBufferObject(nil, block)
	ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)
	for range 256 {
		if _, ok := cx.Wait(ta, 0, 0, math.Inf(1), true); !ok {
			t.Fatal("waitAsync did not register a waiter")
		}
	}
	if n := cx.NotifyWaiters(heap.ObjectExtState(b).(*heap.ArrayBuffer), 0, 255); n != 255 {
		t.Fatalf("notified %d waiters, want 255", n)
	}
	if _, err := cx.RunJobs(); err != nil {
		t.Fatal(err)
	}
	if peak := engine.IndefiniteWaiterPeak(cx, block); peak != 63 {
		t.Errorf("peak after partial drain = %d, want 63", peak)
	}
}

func TestReceiveNotificationsPollInterrupt(t *testing.T) {
	for interruptAt := 1; interruptAt <= 6; interruptAt++ {
		cx := newTestContext(t)
		block := heap.NewSharedDataBlock(nil, 4, -1)
		b := cx.NewSharedArrayBufferObject(nil, block)
		ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)
		ab := heap.ObjectExtState(b).(*heap.ArrayBuffer)

		const total = 300
		for i := range total {
			timeout := math.Inf(1)
			if i%2 == 0 {
				timeout = 60_000
			}
			if _, ok := cx.Wait(ta, 0, 0, timeout, true); !ok {
				t.Fatal("waitAsync did not register a waiter")
			}
		}
		if n := cx.NotifyWaiters(ab, 0, total); n != total {
			t.Fatalf("notified %d waiters, want %d", n, total)
		}

		p := &countdownPoller{remaining: interruptAt}
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(testPollInterrupt); ok {
						return
					}
					panic(r)
				}
			}()
			engine.ReceiveNotifications(cx, p)
		}()

		// Resume draining after interruption; all remaining notifications must be delivered.
		engine.ReceiveNotifications(cx, nil)
		if _, err := cx.RunJobs(); err != nil {
			t.Fatalf("interruptAt=%d: RunJobs: %v", interruptAt, err)
		}
		allLen, _, timedLen, _, _ := engine.AsyncWaitersStats(cx)
		if allLen != 0 || timedLen != 0 {
			t.Errorf("interruptAt=%d: AsyncWaitersStats all=%d timed=%d, want 0/0", interruptAt, allLen, timedLen)
		}
		if engine.HasPendingNotifications(cx) {
			t.Errorf("interruptAt=%d: HasPendingNotifications = true after resume, want false", interruptAt)
		}
	}
}

func TestPruneOrphanWaitersPollInterrupt(t *testing.T) {
	for interruptAt := 1; interruptAt <= 6; interruptAt++ {
		cx := newTestContext(t)
		// Keep one live block with waiters so shrinking polls on indefiniteByBlock/all.
		liveBlock := heap.NewSharedDataBlock(nil, 4, -1)
		liveBuf := cx.NewSharedArrayBufferObject(nil, liveBlock)
		liveTA := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, liveBuf, 0, 1)).(*heap.TypedArray)
		if _, ok := cx.Wait(liveTA, 0, 0, math.Inf(1), true); !ok {
			t.Fatal("waitAsync did not register live waiter")
		}

		const deadBlocks = 128
		func() {
			for range deadBlocks {
				blk := heap.NewSharedDataBlock(nil, 4, -1)
				buf := cx.NewSharedArrayBufferObject(nil, blk)
				ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, buf, 0, 1)).(*heap.TypedArray)
				if _, ok := cx.Wait(ta, 0, 0, math.Inf(1), true); !ok {
					t.Fatal("waitAsync did not register orphan waiter")
				}
			}
		}()

		deadline := time.Now().Add(5 * time.Second)
		for {
			runtime.GC()
			p := &countdownPoller{remaining: interruptAt}
			func() {
				defer func() {
					if r := recover(); r != nil {
						if _, ok := r.(testPollInterrupt); ok {
							return
						}
						panic(r)
					}
				}()
				engine.PruneOrphanWaiters(cx, p)
			}()
			engine.PruneOrphanWaiters(cx, nil)
			allLen, _, _, _, _ := engine.AsyncWaitersStats(cx)
			if allLen == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("interruptAt=%d: orphan waiters not pruned after resume: allLen = %d, want 1", interruptAt, allLen)
			}
			time.Sleep(time.Millisecond)
		}
		runtime.KeepAlive(liveBlock)
		runtime.KeepAlive(liveBuf)
	}
}

func TestExpireWaitersPollsAndReusesTimedOutString(t *testing.T) {
	cx := newTestContext(t)
	now := time.Unix(1_700_000_000, 0)
	cx.SetClock(func() time.Time { return now })

	block := heap.NewSharedDataBlock(nil, 4, -1)
	b := cx.NewSharedArrayBufferObject(nil, block)
	ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)

	const total = 1024
	var resolved []*heap.Object
	record := cx.NewFunction("record", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
		if len(args) > 0 && args[0].IsString() {
			resolved = append(resolved, heap.ValueRawObject(args[0]))
		}
		return heap.Undefined
	})

	thenKey := cx.Key(heap.KeyThen)
	for range total {
		p, ok := cx.Wait(ta, 0, 0, 10, true)
		if !ok {
			t.Fatal("waitAsync did not register a waiter")
		}
		thenFn := cx.GetV(p, thenKey)
		cx.CallValue(thenFn, p, record)
	}

	// Advance clock past the deadline so expireWaiters enqueues all resolve jobs.
	now = now.Add(time.Second)
	poller := engine.PollerOf(cx)
	heap.PollerStartPollWatchdog(poller, 0, nil)
	ran, err := cx.RunJobs()
	polls, _ := heap.PollerStopPollWatchdog(poller)
	if err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	if !ran {
		t.Error("RunJobs reported ran = false, want true")
	}
	if polls == 0 {
		t.Error("polls = 0 during expireWaiters + RunJobs, want > 0")
	}
	if len(resolved) != total {
		t.Fatalf("resolved count = %d, want %d", len(resolved), total)
	}
	first := resolved[0]
	for i, o := range resolved[1:] {
		if o != first {
			t.Errorf("resolved[%d] = %p, want shared interned string %p", i+1, o, first)
			break
		}
	}
}

func TestNotifyWaitersBatchAllocAndInterrupt(t *testing.T) {
	// Exceed both stackBatchSize (64) and heapBatchSize (1024) so NotifyWaiters allocates
	// its reusable batch slice and polls across batches.
	const total = 1200

	t.Run("InterruptKeepsLockValid", func(t *testing.T) {
		notify := newTestContext(t)
		filler := newTestContext(t)
		block := heap.NewSharedDataBlock(nil, 4, -1)
		fillerBuf := filler.NewSharedArrayBufferObject(nil, block)
		fillerTA := heap.ObjectExtState(filler.NewTypedArrayObject(nil, element.Int32, fillerBuf, 0, 1)).(*heap.TypedArray)
		for range total {
			if _, ok := filler.Wait(fillerTA, 0, 0, math.Inf(1), true); !ok {
				t.Fatal("waitAsync did not register a waiter")
			}
		}

		nb := heap.ObjectExtState(notify.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)
		cause := errors.New("notify batch interrupt")
		notify.Interrupt(cause)
		var gotErr error
		func() {
			defer func() {
				if r := recover(); r != nil {
					gotErr = notify.RecoverInterrupt(r)
				}
			}()
			notify.NotifyWaiters(nb, 0, math.Inf(1))
		}()
		if !errors.Is(gotErr, cause) {
			t.Errorf("NotifyWaiters interrupt error = %v, want %v", gotErr, cause)
		}

		// The lock must be released and remaining waiters intact.
		rem := filler.NotifyWaiters(nb, 0, math.Inf(1))
		if rem <= 0 || rem >= total {
			t.Errorf("remaining waiters = %d, want in (0, %d)", rem, total)
		}
	})

	t.Run("WatchdogPolls", func(t *testing.T) {
		notifier, host := engine.NewExecutionContext(nil)
		filler := newTestContext(t)
		block := heap.NewSharedDataBlock(nil, 4, -1)
		fillerBuf := filler.NewSharedArrayBufferObject(nil, block)
		fillerTA := heap.ObjectExtState(filler.NewTypedArrayObject(nil, element.Int32, fillerBuf, 0, 1)).(*heap.TypedArray)
		for range total {
			if _, ok := filler.Wait(fillerTA, 0, 0, math.Inf(1), true); !ok {
				t.Fatal("waitAsync did not register a waiter")
			}
		}
		nb := heap.ObjectExtState(notifier.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)
		var delivered int
		polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
			delivered = notifier.NotifyWaiters(nb, 0, math.Inf(1))
		})
		runtime.KeepAlive(filler)
		if delivered != total {
			t.Errorf("delivered = %d, want %d", delivered, total)
		}
		if polls == 0 {
			t.Error("polls = 0, want > 0")
		}
	})
}

func TestNotifyWaitersConcurrentAtomicity(t *testing.T) {
	// More than stackBatchSize (64) waiters per notifier so each NotifyWaiters spans multiple
	// batches; concurrent calls must serialize and preserve strict FIFO notification order.
	const (
		perNotifier = 100
		total       = 2 * perNotifier
		rounds      = 8
	)

	for round := range rounds {
		waiterCx := newTestContext(t)
		n1 := newTestContext(t)
		n2 := newTestContext(t)
		block := heap.NewSharedDataBlock(nil, 4, -1)

		wb := waiterCx.NewSharedArrayBufferObject(nil, block)
		wta := heap.ObjectExtState(waiterCx.NewTypedArrayObject(nil, element.Int32, wb, 0, 1)).(*heap.TypedArray)
		b1 := heap.ObjectExtState(n1.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)
		b2 := heap.ObjectExtState(n2.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)

		order := make([]int, 0, total)
		thenKey := waiterCx.Key(heap.KeyThen)
		for i := range total {
			p, ok := waiterCx.Wait(wta, 0, 0, math.Inf(1), true)
			if !ok {
				t.Fatalf("round %d: waitAsync %d did not register", round, i)
			}
			idx := i
			onFulfilled := waiterCx.NewFunction("record", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				order = append(order, idx)
				return heap.Undefined
			})
			thenFn := waiterCx.GetV(p, thenKey)
			waiterCx.CallValue(thenFn, p, onFulfilled)
		}

		start := make(chan struct{})
		var got1, got2 int
		var wg sync.WaitGroup
		wg.Go(func() {
			<-start
			got1 = n1.NotifyWaiters(b1, 0, perNotifier)
		})
		wg.Go(func() {
			<-start
			got2 = n2.NotifyWaiters(b2, 0, perNotifier)
		})
		close(start)
		wg.Wait()

		if got1 != perNotifier || got2 != perNotifier {
			t.Errorf("round %d: notified = (%d, %d), want (%d, %d)", round, got1, got2, perNotifier, perNotifier)
		}
		if _, err := waiterCx.RunJobs(); err != nil {
			t.Fatalf("round %d: RunJobs: %v", round, err)
		}
		if len(order) != total {
			t.Fatalf("round %d: resolved count = %d, want %d", round, len(order), total)
		}
		for i, got := range order {
			if got != i {
				t.Errorf("round %d: non-FIFO notification at position %d: got waiter %d, want %d", round, i, got, i)
				break
			}
		}
	}
}

type pollCallbackCounter struct {
	calls atomic.Int32
	on    func(call int32)
}

func (c *pollCallbackCounter) AllocsBytes() uint64 {
	n := c.calls.Add(1)
	if c.on != nil {
		c.on(n)
	}
	return 0
}

func TestNotifyWaitersUnlistRaceAcrossBatchPoll(t *testing.T) {
	t.Run("AsyncExpireDuringBatchPoll", func(t *testing.T) {
		const (
			targetIdx = 65
			notifyCnt = 68
			total     = 70
		)
		waiterCx := newTestContext(t)
		notifier, host := engine.NewExecutionContext(nil)
		block := heap.NewSharedDataBlock(nil, 4, -1)

		baseTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		var nowUnixNano atomic.Int64
		nowUnixNano.Store(baseTime.UnixNano())
		waiterCx.SetClock(func() time.Time {
			return time.Unix(0, nowUnixNano.Load()).UTC()
		})

		wb := waiterCx.NewSharedArrayBufferObject(nil, block)
		wta := heap.ObjectExtState(waiterCx.NewTypedArrayObject(nil, element.Int32, wb, 0, 1)).(*heap.TypedArray)
		nb := heap.ObjectExtState(notifier.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)

		results := make([]string, total)
		var mu sync.Mutex
		thenKey := waiterCx.Key(heap.KeyThen)
		for i := range total {
			timeout := math.Inf(1)
			if i == targetIdx {
				timeout = 10
			}
			p, ok := waiterCx.Wait(wta, 0, 0, timeout, true)
			if !ok {
				t.Fatalf("waitAsync %d did not register", i)
			}
			idx := i
			onFulfilled := waiterCx.NewFunction("record", func(cx *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
				mu.Lock()
				defer mu.Unlock()
				results[idx] = string(cx.ToString(args[0]))
				return heap.Undefined
			})
			thenFn := waiterCx.GetV(p, thenKey)
			waiterCx.CallValue(thenFn, p, onFulfilled)
		}

		expireStarted := make(chan struct{})
		expireDone := make(chan error, 1)
		counter := &pollCallbackCounter{
			on: func(call int32) {
				// Call 1 is PollerStartPollWatchdog; call 2 is the first cx.Poll() between batch 1 (0..63) and batch 2 (64..67).
				if call != 2 {
					return
				}
				nowUnixNano.Store(baseTime.Add(time.Second).UnixNano())
				go func() {
					close(expireStarted)
					_, err := waiterCx.RunJobs()
					expireDone <- err
				}()
				<-expireStarted
				time.Sleep(15 * time.Millisecond)
			},
		}

		var delivered int
		host.RunWithPollWatchdog(0, nil, counter, func() {
			delivered = notifier.NotifyWaiters(nb, 0, notifyCnt)
		})
		if err := <-expireDone; err != nil {
			t.Fatalf("concurrent RunJobs: %v", err)
		}
		if _, err := waiterCx.RunJobs(); err != nil {
			t.Fatalf("final RunJobs: %v", err)
		}

		if delivered != notifyCnt {
			t.Errorf("delivered = %d, want %d", delivered, notifyCnt)
		}
		mu.Lock()
		for i := range notifyCnt {
			if results[i] != "ok" {
				t.Errorf("waiter %d result = %q, want %q", i, results[i], "ok")
			}
		}
		for i := notifyCnt; i < total; i++ {
			if results[i] != "" {
				t.Errorf("waiter %d unexpectedly resolved with %q", i, results[i])
			}
		}
		mu.Unlock()
		if rem := notifier.NotifyWaiters(nb, 0, math.Inf(1)); rem != total-notifyCnt {
			t.Errorf("remaining waiters = %d, want %d", rem, total-notifyCnt)
		}
		runtime.KeepAlive(waiterCx)
	})

	t.Run("SyncTimeoutDuringBatchPoll", func(t *testing.T) {
		const (
			beforeSync = 65
			afterSync  = 4
			notifyCnt  = 68
		)
		fillerCx := newTestContext(t)
		syncCx := newTestContext(t)
		syncCx.SetAgentCanSuspend(true)
		notifier, host := engine.NewExecutionContext(nil)
		block := heap.NewSharedDataBlock(nil, 4, -1)

		baseTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		var nowUnixNano atomic.Int64
		nowUnixNano.Store(baseTime.UnixNano())
		syncCx.SetClock(func() time.Time {
			return time.Unix(0, nowUnixNano.Load()).UTC()
		})

		fb := fillerCx.NewSharedArrayBufferObject(nil, block)
		fta := heap.ObjectExtState(fillerCx.NewTypedArrayObject(nil, element.Int32, fb, 0, 1)).(*heap.TypedArray)
		sb := syncCx.NewSharedArrayBufferObject(nil, block)
		sta := heap.ObjectExtState(syncCx.NewTypedArrayObject(nil, element.Int32, sb, 0, 1)).(*heap.TypedArray)
		nb := heap.ObjectExtState(notifier.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)

		for i := range beforeSync {
			if _, ok := fillerCx.Wait(fta, 0, 0, math.Inf(1), true); !ok {
				t.Fatalf("waitAsync %d did not register", i)
			}
		}

		syncResult := make(chan string, 1)
		go func() {
			v, _ := syncCx.Wait(sta, 0, 0, 1, false)
			syncResult <- string(syncCx.ToString(v))
		}()
		engine.WaitForSyncSuspend(syncCx)

		for i := range afterSync {
			if _, ok := fillerCx.Wait(fta, 0, 0, math.Inf(1), true); !ok {
				t.Fatalf("trailing waitAsync %d did not register", i)
			}
		}

		counter := &pollCallbackCounter{
			on: func(call int32) {
				// Pause at the batch 1 -> batch 2 poll boundary long enough for syncCx's timer to expire.
				if call == 2 {
					nowUnixNano.Store(baseTime.Add(time.Second).UnixNano())
					time.Sleep(15 * time.Millisecond)
				}
			},
		}

		var delivered int
		host.RunWithPollWatchdog(0, nil, counter, func() {
			delivered = notifier.NotifyWaiters(nb, 0, notifyCnt)
		})
		if delivered != notifyCnt {
			t.Errorf("delivered = %d, want %d", delivered, notifyCnt)
		}
		if got := <-syncResult; got != "ok" {
			t.Errorf("sync waiter result = %q, want %q", got, "ok")
		}
		wantRem := beforeSync + 1 + afterSync - notifyCnt
		if rem := notifier.NotifyWaiters(nb, 0, math.Inf(1)); rem != wantRem {
			t.Errorf("remaining waiters = %d, want %d", rem, wantRem)
		}
		runtime.KeepAlive(fillerCx)
	})
}

func TestWaitAsyncChargesAllocationsAndInterrupts(t *testing.T) {
	// Derive an architecture-independent upper bound from poll.AllocLimit[uintptr]():
	// each async waiter charges multiple pointer-sized structs (waiter, promiseObject, maps),
	// so this bound comfortably triggers allocation polling on both 32-bit and 64-bit targets.
	maxIters := 2 * poll.AllocLimit[uintptr]()

	for _, tc := range []struct {
		name    string
		timeout float64
	}{
		{
			name:    "finite",
			timeout: 60_000,
		},
		{
			name:    "infinity",
			timeout: math.Inf(1),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, host := engine.NewExecutionContext(nil)
			notifier := newTestContext(t)
			block := heap.NewSharedDataBlock(nil, 4, -1)
			b := cx.NewSharedArrayBufferObject(nil, block)
			ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)
			nb := heap.ObjectExtState(notifier.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)

			sentinel := errors.New("waitAsync poll budget reached")
			var registered int
			var interrupted bool
			polls, _ := host.RunWithPollWatchdog(1, sentinel, nil, func() {
				defer func() {
					if r := recover(); r != nil {
						if sig, ok := r.(*heap.InterruptSignal); ok && errors.Is(sig.Cause, sentinel) {
							interrupted = true
							return
						}
						panic(r)
					}
				}()
				for range maxIters {
					if _, ok := cx.Wait(ta, 0, 0, tc.timeout, true); !ok {
						t.Fatalf("waitAsync %d did not register a waiter", registered)
					}
					registered++
				}
			})
			if !interrupted {
				t.Errorf("waitAsync loop (%d iters) did not interrupt under poll watchdog (polls=%d)", maxIters, polls)
			}
			if polls == 0 {
				t.Errorf("polls = 0, want >= 1")
			}

			allLen, _, timedLen, _, _ := engine.AsyncWaitersStats(cx)
			if allLen != registered {
				t.Errorf("AsyncWaitersStats allLen = %d, want %d", allLen, registered)
			}
			wantTimed := 0
			if !math.IsInf(tc.timeout, 1) {
				wantTimed = registered
			}
			if timedLen != wantTimed {
				t.Errorf("AsyncWaitersStats timedLen = %d, want %d", timedLen, wantTimed)
			}
			// Verify no untracked waiter was leaked into the SharedDataBlock waiter list.
			if notified := notifier.NotifyWaiters(nb, 0, math.Inf(1)); notified != registered {
				t.Errorf("NotifyWaiters = %d, want %d (registered)", notified, registered)
			}
		})
	}
}

func TestNotifyWaitersLargeQueueFIFOAndBoundedDeadScan(t *testing.T) {
	const (
		deadCount = 2500
		liveCount = 200
	)
	block := heap.NewSharedDataBlock(nil, 4, -1)

	// Register deadCount async waiters on a separate agent and let that agent be collected
	// so the head of the SharedDataBlock waiter list is populated with dead weak entries.
	var deadRefs []weak.Pointer[heap.Object]
	func() {
		droppedCx, _ := engine.NewExecutionContext(nil)
		db := droppedCx.NewSharedArrayBufferObject(nil, block)
		dta := heap.ObjectExtState(droppedCx.NewTypedArrayObject(nil, element.Int32, db, 0, 1)).(*heap.TypedArray)
		for i := range deadCount {
			v, ok := droppedCx.Wait(dta, 0, 0, math.Inf(1), true)
			if !ok {
				t.Fatalf("dead waitAsync %d did not register", i)
			}
			if i == 0 || i == deadCount-1 {
				deadRefs = append(deadRefs, weak.Make(v.Object()))
			}
		}
	}()

	// Register liveCount waiters behind the dead ones and record their resolution order.
	liveCx := newTestContext(t)
	lb := liveCx.NewSharedArrayBufferObject(nil, block)
	lta := heap.ObjectExtState(liveCx.NewTypedArrayObject(nil, element.Int32, lb, 0, 1)).(*heap.TypedArray)

	var order []int
	thenKey := liveCx.Key(heap.KeyThen)
	for i := range liveCount {
		p, ok := liveCx.Wait(lta, 0, 0, math.Inf(1), true)
		if !ok {
			t.Fatalf("live waitAsync %d did not register", i)
		}
		idx := i
		onFulfilled := liveCx.NewFunction("record", func(cx *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 && string(cx.ToString(args[0])) == "ok" {
				order = append(order, idx)
			}
			return heap.Undefined
		})
		thenFn := liveCx.GetV(p, thenKey)
		liveCx.CallValue(thenFn, p, onFulfilled)
	}

	deadline := time.Now().Add(10 * time.Second)
	for slices.ContainsFunc(deadRefs, func(w weak.Pointer[heap.Object]) bool {
		return w.Value() != nil
	}) {
		if time.Now().After(deadline) {
			t.Fatal("dropped agent waiters were not collected")
		}
		runtime.GC()
	}

	notifier, host := engine.NewExecutionContext(nil)
	nb := heap.ObjectExtState(notifier.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)

	var delivered int
	polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
		delivered = notifier.NotifyWaiters(nb, 0, math.Inf(1))
	})
	if delivered != liveCount {
		t.Errorf("delivered = %d, want %d", delivered, liveCount)
	}
	if polls == 0 {
		t.Errorf("polls = 0, want >= 1 across dead-waiter scan batches")
	}
	if _, err := liveCx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	if len(order) != liveCount {
		t.Fatalf("resolved count = %d, want %d", len(order), liveCount)
	}
	for i, got := range order {
		if got != i {
			t.Errorf("order[%d] = %d, want %d (FIFO)", i, got, i)
			break
		}
	}
	runtime.KeepAlive(liveCx)
}

func TestWaitAsyncUnreachableDeadlineTreatedAsInfinite(t *testing.T) {
	t.Run("BeyondMaxSystemTime", func(t *testing.T) {
		cx := newTestContext(t)
		cx.SetClock(func() time.Time {
			return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		})

		var blockWeak weak.Pointer[heap.SharedDataBlock]
		func() {
			block := heap.NewSharedDataBlock(nil, 4, -1)
			blockWeak = weak.Make(block)
			b := cx.NewSharedArrayBufferObject(nil, block)
			ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)
			// 1e16 ms is <= quiet.MaxClockSpanMillis (1.728e16), but 2026 + 1e16 ms > MaxSystemTime.
			if _, ok := cx.Wait(ta, 0, 0, 1e16, true); !ok {
				t.Fatal("waitAsync did not register a waiter")
			}
		}()

		_, _, timedLen, _, _ := engine.AsyncWaitersStats(cx)
		if timedLen != 0 {
			t.Errorf("timed waiters = %d, want 0 for unreachable deadline", timedLen)
		}

		// Once the unreachable SharedDataBlock is collected, AwaitJobs must return promptly
		// instead of hanging forever on an unreachable timed deadline.
		deadline := time.Now().Add(5 * time.Second)
		for blockWeak.Value() != nil {
			if time.Now().After(deadline) {
				t.Fatal("SharedDataBlock was not collected")
			}
			runtime.GC()
		}

		done := make(chan error, 1)
		go func() {
			_, err := cx.AwaitJobs()
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("AwaitJobs returned error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("AwaitJobs hung on unreachable finite waitAsync deadline")
		}
		allLen, _, timedLen, _, _ := engine.AsyncWaitersStats(cx)
		if allLen != 0 || timedLen != 0 {
			t.Errorf("asyncWaiters after AwaitJobs: all=%d timed=%d, want 0/0", allLen, timedLen)
		}
	})

	t.Run("ExactMaxSystemTimeBoundary", func(t *testing.T) {
		cx := newTestContext(t)
		var nowSec atomic.Int64
		start := quiet.MaxSystemTime().Add(-time.Second)
		nowSec.Store(start.Unix())
		cx.SetClock(func() time.Time {
			return time.Unix(nowSec.Load(), 0).UTC()
		})
		block := heap.NewSharedDataBlock(nil, 4, -1)
		b := cx.NewSharedArrayBufferObject(nil, block)
		ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)

		// 1001 ms pushes past MaxSystemTime: must not enter timed heap.
		if _, ok := cx.Wait(ta, 0, 0, 1001, true); !ok {
			t.Fatal("waitAsync(1001) did not register")
		}
		if _, _, timedLen, _, _ := engine.AsyncWaitersStats(cx); timedLen != 0 {
			t.Errorf("timed waiters after 1001ms = %d, want 0", timedLen)
		}

		// 1000 ms lands exactly on MaxSystemTime: must enter timed heap and expire at MaxSystemTime.
		if _, ok := cx.Wait(ta, 0, 0, 1000, true); !ok {
			t.Fatal("waitAsync(1000) did not register")
		}
		if _, _, timedLen, _, _ := engine.AsyncWaitersStats(cx); timedLen != 1 {
			t.Errorf("timed waiters after 1000ms = %d, want 1", timedLen)
		}
		nowSec.Store(quiet.MaxSystemTime().Unix())
		if _, err := cx.RunJobs(); err != nil {
			t.Fatalf("RunJobs: %v", err)
		}
		if _, _, timedLen, _, _ := engine.AsyncWaitersStats(cx); timedLen != 0 {
			t.Errorf("timed waiters after reaching MaxSystemTime = %d, want 0", timedLen)
		}
		runtime.KeepAlive(block)
	})
}

func TestSweepBlockUnderLockContention(t *testing.T) {
	block := heap.NewSharedDataBlock(nil, 4*512, -1)
	for range 2 {
		func() {
			cx, _ := engine.NewExecutionContext(nil)
			b := cx.NewSharedArrayBufferObject(nil, block)
			ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 512)).(*heap.TypedArray)
			for i := range 512 {
				if _, ok := cx.Wait(ta, i, 0, math.Inf(1), true); !ok {
					t.Fatalf("waitAsync %d did not register", i)
				}
			}
		}()
	}

	// Contend on block.Lock() while GC triggers sweepAgentBlocks.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				block.Lock()
				time.Sleep(50 * time.Microsecond)
				block.Unlock()
			}
		}
	})

	deadline := time.Now().Add(10 * time.Second)
	reclaimed := false
	for !reclaimed {
		if time.Now().After(deadline) {
			break
		}
		runtime.GC()
		time.Sleep(time.Millisecond)
		if engine.SharedDataBlockWaiterListLen(block) == 0 {
			reclaimed = true
		}
	}
	close(stop)
	wg.Wait()
	if !reclaimed {
		t.Errorf("waiter lists not reclaimed under lock contention: len = %d, want 0", engine.SharedDataBlockWaiterListLen(block))
	}
}

func TestUnhandledRejectionPreservedAcrossWaitAsyncDeadline(t *testing.T) {
	cx := newTestContext(t)
	var nowMs atomic.Int64
	nowMs.Store(1_000_000)
	cx.SetClock(func() time.Time {
		return time.UnixMilli(nowMs.Load()).UTC()
	})

	var reported []string
	install := cx.NewFunction("installTracker", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		cx.SetHostUnhandledRejection(func(cx *engine.ExecutionContext, _ heap.Value, reason heap.Value) {
			reported = append(reported, string(cx.ToString(reason)))
		})
		return heap.Undefined
	})
	advance := cx.NewFunction("advanceClock", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		nowMs.Store(1_000_200)
		return heap.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.HostString("installTracker", engine.PanicOnOverflow), install); err != nil {
		t.Fatal(err)
	}
	if err := cx.HostSet(cx.GlobalObject(), cx.HostString("advanceClock", engine.PanicOnOverflow), advance); err != nil {
		t.Fatal(err)
	}

	// Advance past the waitAsync deadline within the same outermost execution so
	// expireWaiters runs during this turn's runJobs, installs the rejection callback,
	// and reports the pending rejection before the call returns.
	if _, err := runScript(cx, "same-turn.js", `
		const sab = new SharedArrayBuffer(4);
		const ia = new Int32Array(sab);
		Atomics.waitAsync(ia, 0, 0, 100).value.then(() => {
			installTracker();
		});
		Promise.reject("boom");
		advanceClock();
	`); err != nil {
		t.Fatalf("same-turn: %v", err)
	}
	if len(reported) != 1 || reported[0] != "boom" {
		t.Errorf("reported unhandled rejections = %v, want [boom]", reported)
	}
}

func TestUnhandledRejectionNotLeakedAcrossTurnsWithWaitAsyncDeadline(t *testing.T) {
	cx := newTestContext(t)
	var nowMs atomic.Int64
	nowMs.Store(1_000_000)
	cx.SetClock(func() time.Time {
		return time.UnixMilli(nowMs.Load()).UTC()
	})

	var rejectedWeak weak.Pointer[heap.Object]
	capture := cx.NewFunction("capture", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
		rejectedWeak = weak.Make(heap.ValueRawObject(args[0]))
		return heap.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.HostString("capture", engine.PanicOnOverflow), capture); err != nil {
		t.Fatal(err)
	}

	// Turn 1: leave an unexpired timed waitAsync waiter pending and create an
	// unhandled rejection without a host callback installed.
	if _, err := runScript(cx, "turn1.js", `
		const sab = new SharedArrayBuffer(4);
		const ia = new Int32Array(sab);
		globalThis.pendingWait = Atomics.waitAsync(ia, 0, 0, 1000).value;
		capture(Promise.reject("stale"));
	`); err != nil {
		t.Fatalf("turn1: %v", err)
	}

	// Exiting Turn 1 must reset the rejection tracker so the rejected promise is
	// not retained while the timed waitAsync remains unexpired.
	for range 8 {
		runtime.GC()
		if rejectedWeak.Value() == nil {
			break
		}
	}
	if rejectedWeak.Value() != nil {
		t.Error("unhandled rejected promise was retained across turns while waitAsync deadline was unexpired")
	}

	// Installing SetHostUnhandledRejection in a later turn must not retroactively
	// deliver the discarded rejection from Turn 1.
	var reported []string
	cx.SetHostUnhandledRejection(func(cx *engine.ExecutionContext, _ heap.Value, reason heap.Value) {
		reported = append(reported, string(cx.ToString(reason)))
	})
	nowMs.Store(1_002_000)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	if len(reported) != 0 {
		t.Errorf("retroactively reported unhandled rejections = %v, want []", reported)
	}
	runtime.KeepAlive(cx)
}

func TestSyncWaitBeyondMaxSystemTimeNoSpin(t *testing.T) {
	cx := newTestContext(t)
	var clockCalls atomic.Int64
	start := quiet.MaxSystemTime().Add(-5 * time.Millisecond)
	cx.SetClock(func() time.Time {
		clockCalls.Add(1)
		return start
	})

	block := heap.NewSharedDataBlock(nil, 4, -1)
	b := cx.NewSharedArrayBufferObject(nil, block)
	ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)

	notifier := newTestContext(t)
	nb := notifier.NewSharedArrayBufferObject(nil, block)

	type waitRes struct {
		val string
		ok  bool
	}
	done := make(chan waitRes, 1)
	go func() {
		v, async := cx.Wait(ta, 0, 0, 10, false)
		done <- waitRes{
			val: string(v.String()),
			ok:  !async,
		}
	}()

	// Wait until the waiter is registered, then allow enough time that a 1 ms
	// minClockPoll spin loop would have polled the clock many times.
	deadline := time.Now().Add(2 * time.Second)
	for engine.SharedDataBlockWaiterListLen(block) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("synchronous waiter did not register")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)

	if n := notifier.NotifyWaiters(heap.ObjectExtState(nb).(*heap.ArrayBuffer), 0, 1); n != 1 {
		t.Errorf("NotifyWaiters = %d, want 1", n)
	}
	res := <-done
	if !res.ok || res.val != "ok" {
		t.Errorf("Wait result = (%q, %t), want (\"ok\", true)", res.val, res.ok)
	}
	if calls := clockCalls.Load(); calls != 1 {
		t.Errorf("clock calls during Wait beyond MaxSystemTime = %d, want 1 (no spin)", calls)
	}
	runtime.KeepAlive(block)
}
