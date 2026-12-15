// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"math"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestNotifyDuringDiscard(t *testing.T) {
	notify := newTestContext(t)
	stopped := newTestContext(t)
	live := newTestContext(t)
	block := storage.NewSharedDataBlock(4, -1)
	wait := func(cx *engine.ExecutionContext) {
		b := cx.NewSharedArrayBufferObject(nil, block)
		a := cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)
		if _, ok := cx.Wait(a.ExtState().(*storage.TypedArray), 0, 0, math.Inf(1), true); !ok {
			t.Fatal("waitAsync did not register a waiter")
		}
	}
	wait(stopped)
	wait(stopped)
	wait(live)
	b := notify.NewSharedArrayBufferObject(nil, block).ExtState().(*storage.ArrayBuffer)
	// Discard after removal but before posting. Only one replacement is available.
	deliver := engine.BeginNotify(notify, b, 2)
	stopped.Discard()
	if got := deliver(); got != 1 {
		t.Errorf("delivered %d notifications, want 1", got)
	}
	if ran, err := live.RunJobs(); !ran || err != nil {
		t.Errorf("replacement waiter: RunJobs = %v, %v, want true, nil", ran, err)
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
	if ran, err := live.RunJobs(); !ran || err != nil {
		t.Errorf("live waiter: RunJobs = %v, %v, want true, nil", ran, err)
	}
}

func TestNotifyWaitersInterruptForwardsRemaining(t *testing.T) {
	notify := newTestContext(t)
	filler := newTestContext(t)
	liveSync := newTestContext(t)
	liveAsync := newTestContext(t)
	stopped := newTestContext(t)
	rep1 := newTestContext(t)
	rep2 := newTestContext(t)

	block := storage.NewSharedDataBlock(4, -1)
	waitAsync := func(cx *engine.ExecutionContext) {
		b := cx.NewSharedArrayBufferObject(nil, block)
		a := cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)
		if _, ok := cx.Wait(a.ExtState().(*storage.TypedArray), 0, 0, math.Inf(1), true); !ok {
			t.Fatal("waitAsync did not register a waiter")
		}
	}

	// Queue poll.Interval-1 filler waiters so PollAt triggers on index poll.Interval-1.
	fillerBuf := filler.NewSharedArrayBufferObject(nil, block)
	fillerTA := filler.NewTypedArrayObject(nil, element.Int32, fillerBuf, 0, 1).ExtState().(*storage.TypedArray)
	for range poll.Interval - 1 {
		if _, ok := filler.Wait(fillerTA, 0, 0, math.Inf(1), true); !ok {
			t.Fatal("filler waitAsync did not register a waiter")
		}
	}

	// Register a synchronous waiter right at the interrupt index.
	syncResCh := make(chan string, 1)
	go func() {
		b := liveSync.NewSharedArrayBufferObject(nil, block)
		ta := liveSync.NewTypedArrayObject(nil, element.Int32, b, 0, 1).ExtState().(*storage.TypedArray)
		v, _ := liveSync.Wait(ta, 0, 0, math.Inf(1), false)
		syncResCh <- string(v.String())
	}()
	engine.WaitForSyncSuspend(liveSync)

	// Queue remaining waiters in the popped batch (liveAsync, self, stopped) plus two
	// replacements that stay in block to absorb the forwarded self and stopped notifications.
	waitAsync(liveAsync)
	waitAsync(notify)
	waitAsync(stopped)
	waitAsync(rep1)
	waitAsync(rep2)

	nb := notify.NewSharedArrayBufferObject(nil, block).ExtState().(*storage.ArrayBuffer)
	deliver := engine.BeginNotify(notify, nb, float64(poll.Interval+3))
	stopped.Discard()

	cause := errors.New("test notify interrupt")
	notify.Interrupt(cause)
	var gotErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				gotErr = notify.RecoverInterrupt(r)
			}
		}()
		deliver()
	}()
	if !errors.Is(gotErr, cause) {
		t.Errorf("notifyWaiters interrupt error = %v, want %v", gotErr, cause)
	}

	select {
	case got := <-syncResCh:
		if got != "ok" {
			t.Errorf("liveSync Wait = %q, want %q", got, "ok")
		}
	case <-time.After(5 * time.Second):
		t.Error("liveSync Wait was not woken after notifyWaiters interrupt")
	}

	if ran, err := liveAsync.RunJobs(); !ran || err != nil {
		t.Errorf("liveAsync: RunJobs = %v, %v, want true, nil", ran, err)
	}
	if ran, err := rep1.RunJobs(); !ran || err != nil {
		t.Errorf("replacement for self waiter: RunJobs = %v, %v, want true, nil", ran, err)
	}
	if ran, err := rep2.RunJobs(); !ran || err != nil {
		t.Errorf("replacement for stopped waiter: RunJobs = %v, %v, want true, nil", ran, err)
	}
}

func TestAsyncWaitersShrinkAfterBurst(t *testing.T) {
	const burst = 300

	t.Run("AllNotified", func(t *testing.T) {
		cx := newTestContext(t)
		notifier := newTestContext(t)
		block := storage.NewSharedDataBlock(4, -1)
		b := cx.NewSharedArrayBufferObject(nil, block)
		ta := cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1).ExtState().(*storage.TypedArray)
		nb := notifier.NewSharedArrayBufferObject(nil, block).ExtState().(*storage.ArrayBuffer)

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
		block := storage.NewSharedDataBlock(4, -1)
		b := cx.NewSharedArrayBufferObject(nil, block)
		ta := cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1).ExtState().(*storage.TypedArray)
		nb := notifier.NewSharedArrayBufferObject(nil, block).ExtState().(*storage.ArrayBuffer)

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
	notifyCh := make(chan *storage.SharedDataBlock, rounds)
	var wg sync.WaitGroup
	wg.Go(func() {
		for blk := range notifyCh {
			nb := notifier.NewSharedArrayBufferObject(nil, blk).ExtState().(*storage.ArrayBuffer)
			notifier.NotifyWaiters(nb, 0, 1)
		}
	})

	for i := range rounds {
		blk := storage.NewSharedDataBlock(4, -1)
		b := cx.NewSharedArrayBufferObject(nil, blk)
		ta := cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1).ExtState().(*storage.TypedArray)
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
