// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

const minWeakWatcherSweep = 16

// weakWatcherList tracks weak references to watchers with an inline first slot
// and hysteresis sweeping so dead weak pointers are reclaimed in amortized O(1) time.
// The zero value is ready to use.
type weakWatcherList[T any] struct {
	first          weak.Pointer[T]
	rest           []weak.Pointer[T]
	swept          int
	lastSweepEpoch uint32
}

func (l *weakWatcherList[T]) add(p poll.Poller, v *T) {
	if l.first == (weak.Pointer[T]{}) {
		l.first = weak.Make(v)
		return
	}
	threshold := 2 * max(l.swept, minWeakWatcherSweep)
	if len(l.rest) >= threshold || (len(l.rest) > 0 && len(l.rest) == cap(l.rest)) {
		if ep := heap.CurrentGCEpoch(); ep-l.lastSweepEpoch >= 2 {
			l.sweep(p, ep)
			if l.first == (weak.Pointer[T]{}) {
				l.first = weak.Make(v)
				return
			}
		} else if len(l.rest) >= threshold {
			l.swept = len(l.rest)/2 + minWeakWatcherSweep
		}
	}
	l.rest = poll.Append(p, l.rest, weak.Make(v))
}

func (l *weakWatcherList[T]) sweep(p poll.Poller, epoch uint32) {
	if l.first != (weak.Pointer[T]{}) && l.first.Value() == nil {
		l.first = weak.Pointer[T]{}
	}
	var pacer poll.Pacer
	var live int
	for _, wp := range l.rest {
		pacer.Step(p)
		if wp.Value() != nil {
			l.rest[live] = wp
			live++
		}
	}
	pacer.Flush(p)
	poll.Clear(p, l.rest[live:])
	l.rest = poll.ShrinkSlice(p, l.rest[:live], minWeakWatcherSweep)
	l.swept = live
	l.lastSweepEpoch = epoch
}

func (l *weakWatcherList[T]) drain(p poll.Poller, visit func(*T)) {
	first := l.first
	rest := l.rest
	l.first = weak.Pointer[T]{}
	l.rest = nil
	l.swept = 0
	l.lastSweepEpoch = 0
	if v := first.Value(); v != nil {
		visit(v)
	}
	var pacer poll.Pacer
	for _, wp := range rest {
		pacer.Step(p)
		if v := wp.Value(); v != nil {
			visit(v)
		}
	}
	pacer.Flush(p)
}
