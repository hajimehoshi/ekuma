// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"runtime"
	"slices"
	"sync"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
)

func TestCleanupChannelPushTakeClose(t *testing.T) {
	t.Parallel()

	ch := engine.NewTestCleanupChannel[int]()
	wake := ch.WakeChan()
	if ch.IsPending() {
		t.Error("IsPending on empty channel = true, want false")
	}

	ch.Push(1)
	ch.Push(2)
	if !ch.IsPending() {
		t.Error("IsPending after Push = false, want true")
	}
	select {
	case <-wake:
	default:
		t.Error("Push did not wake mailbox")
	}

	got := ch.Take()
	if !slices.Equal(got, []int{1, 2}) {
		t.Errorf("Take = %v, want [1 2]", got)
	}
	if ch.IsPending() {
		t.Error("IsPending after Take = true, want false")
	}

	ch.Close()
	ch.Push(3)
	if ch.IsPending() {
		t.Error("IsPending after Push on closed channel = true, want false")
	}
	if got := ch.Take(); len(got) != 0 {
		t.Errorf("Take after Close = %v, want empty", got)
	}
}

func TestCleanupChannelConcurrentPushAndTake(t *testing.T) {
	t.Parallel()

	ch := engine.NewTestCleanupChannel[int]()
	const producers = 4
	const perProducer = 100

	var wg sync.WaitGroup
	for p := range producers {
		wg.Add(1)
		go func(base int) {
			defer wg.Done()
			for i := range perProducer {
				ch.Push(base*perProducer + i)
			}
		}(p)
	}
	wg.Wait()

	got := ch.Take()
	if len(got) != producers*perProducer {
		t.Errorf("Take len = %d, want %d", len(got), producers*perProducer)
	}
}

func TestWeakWatcherListHysteresisSweepAndDrain(t *testing.T) {
	// Exceed Go's 16-byte tiny allocator threshold so watchers occupy distinct allocations.
	type watcher struct {
		id int
		_  [24]byte
	}

	var list engine.TestWeakWatcherList[watcher]
	first := &watcher{
		id: 1,
	}
	list.Add(nil, first)

	// Add 100 watchers that stay alive temporarily to grow backing capacity, then drop 98.
	kept := []*watcher{
		{
			id: 2,
		},
		{
			id: 3,
		},
	}
	list.Add(nil, kept[0])
	list.Add(nil, kept[1])
	for i := range 98 {
		w := &watcher{
			id: 100 + i,
		}
		list.Add(nil, w)
	}

	runtime.GC()
	runtime.GC()

	// Hysteresis sweep should reclaim dead watchers and shrink backing capacity
	// well before reaching the previous high-water capacity.
	for i := range 40 {
		w := &watcher{
			id: 1000 + i,
		}
		list.Add(nil, w)
	}
	runtime.GC()
	runtime.GC()
	list.Add(nil, &watcher{
		id: 2000,
	})

	restLen, restCap := list.RestLenCap()
	if restLen > 50 {
		t.Errorf("restLen after hysteresis sweep = %d, want <= 50", restLen)
	}
	if restCap > 64 {
		t.Errorf("restCap after shrink = %d, want <= 64", restCap)
	}

	var seen []int
	list.Drain(nil, func(w *watcher) {
		seen = append(seen, w.id)
	})
	for _, want := range []int{1, 2, 3} {
		if !slices.Contains(seen, want) {
			t.Errorf("Drain missed live watcher %d (seen %v)", want, seen)
		}
	}
	if n, c := list.RestLenCap(); n != 0 || c != 0 {
		t.Errorf("after Drain: len=%d cap=%d, want 0, 0", n, c)
	}
	runtime.KeepAlive(first)
	runtime.KeepAlive(kept)
}

func TestWeakWatcherListAddAllocCharging(t *testing.T) {
	t.Parallel()

	type watcher struct {
		id int
	}

	var polls int
	p := poll.Func(func() {
		polls++
	})

	var list engine.TestWeakWatcherList[watcher]
	n := poll.AllocLimit[weak.Pointer[watcher]]() + 2
	kept := make([]*watcher, n)
	for i := range n {
		kept[i] = &watcher{
			id: i,
		}
		list.Add(p, kept[i])
	}
	if polls == 0 {
		t.Errorf("polls = 0 after adding %d live watchers (> AllocLimit), want > 0", n)
	}
	runtime.KeepAlive(kept)
}
