// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"sync/atomic"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// InterruptSignal is what an interruption unwinds Go frames with. No JavaScript code can catch it.
type InterruptSignal struct {
	// Cause is the cause of the interruption.
	Cause error
}

// Poller is what a long operation needs to stop at an interruption.
type Poller struct {
	interruptFlag interruptFlag

	// interruptCause is the cause of the pending interruption.
	interruptCause atomic.Pointer[error]

	// raised is the interruption that is unwinding to the outermost call from Go.
	raised atomic.Pointer[InterruptSignal]

	// watchdog holds test-only poll and allocation-gap watchdog state when enabled.
	watchdog *pollWatchdog
}

// PollAllocCounter reads cumulative heap allocation bytes for the test poll watchdog.
type PollAllocCounter interface {
	AllocsBytes() uint64
}

type pollWatchdog struct {
	pollCount    uint64
	lastAlloc    uint64
	maxAllocGap  uint64
	pollLimit    uint64
	allocCounter PollAllocCounter
}

func (p *Poller) Interrupted() bool              { return p.interruptFlag.Load() }
func (p *Poller) SetInterrupted(v bool)          { p.interruptFlag.Store(v) }
func (p *Poller) PendingInterruptCause() *error  { return p.interruptCause.Load() }
func (p *Poller) SetInterruptCause(cause *error) { p.interruptCause.Store(cause) }
func (p *Poller) ClearRaised()                   { p.raised.Store(nil) }
func (p *Poller) HasRaised() bool                { return p.raised.Load() != nil }

// OwnsInterrupt reports whether sig is the pending interruption raised by p.
func (p *Poller) OwnsInterrupt(sig *InterruptSignal) bool {
	return sig != nil && p.raised.Load() == sig
}

// RecordPollIfTracking records a poll when watchdog tracking is enabled.
func (p *Poller) RecordPollIfTracking() {
	if p.watchdog != nil {
		p.recordPoll()
	}
}

// Poll panics again with an interruption that a host callback recovered, or with the pending
// interruption if one was requested. It leaves the flag set.
func (p *Poller) Poll() {
	p.RecordPollIfTracking()
	p.PollYield()
	p.ResumeInterruption()
	if p.interruptFlag.Load() {
		p.Raise()
	}
}

//go:noinline
func (p *Poller) recordPoll() {
	w := p.watchdog
	w.pollCount++
	if w.allocCounter != nil {
		cur := w.allocCounter.AllocsBytes()
		if cur > w.lastAlloc {
			if gap := cur - w.lastAlloc; gap > w.maxAllocGap {
				w.maxAllocGap = gap
			}
		}
		w.lastAlloc = cur
	}
	if w.pollLimit > 0 && w.pollCount >= w.pollLimit {
		p.interruptFlag.Store(true)
	}
}

// StartPollWatchdog enables deterministic poll counting and optional between-poll allocation-gap
// tracking on p. If limit > 0, the poller sets its interrupt flag on reaching limit polls.
func (p *Poller) StartPollWatchdog(limit uint64, allocCounter PollAllocCounter) {
	var last uint64
	if allocCounter != nil {
		last = allocCounter.AllocsBytes()
	}
	p.watchdog = &pollWatchdog{
		lastAlloc:    last,
		pollLimit:    limit,
		allocCounter: allocCounter,
	}
}

// StopPollWatchdog disables poll tracking on p, incorporates the final tail allocation gap,
// and returns the recorded poll count and maximum between-poll allocation gap in bytes.
func (p *Poller) StopPollWatchdog() (pollCount, maxAllocGap uint64) {
	w := p.watchdog
	if w == nil {
		return 0, 0
	}
	if w.allocCounter != nil {
		cur := w.allocCounter.AllocsBytes()
		if cur > w.lastAlloc {
			if gap := cur - w.lastAlloc; gap > w.maxAllocGap {
				w.maxAllocGap = gap
			}
		}
	}
	pollCount = w.pollCount
	maxAllocGap = w.maxAllocGap
	p.watchdog = nil
	return pollCount, maxAllocGap
}

// Raise panics with the pending interruption, if there is one.
func (p *Poller) Raise() {
	if c := p.interruptCause.Swap(nil); c != nil {
		sig := &InterruptSignal{
			Cause: *c,
		}
		p.raised.Store(sig)
		panic(sig)
	}
}

// ResumeInterruption panics again with an interruption that a host callback recovered before
// the interruption reached the outermost call from Go.
func (p *Poller) ResumeInterruption() {
	if sig := p.raised.Load(); sig != nil {
		panic(sig)
	}
}

// PollChunk is the number of elements that a bulk copy moves between two checks for an
// interruption.
const PollChunk = 1 << 20

// compareBudget is the number of bytes that comparisons with one value read between two checks
// for an interruption. A single comparison can read more.
const compareBudget = 1 << 22

// maxQuickCompare is the largest number of bytes whose comparison counts as one step.
const maxQuickCompare = compareBudget / poll.Interval

// PollAtIndex is agent.PollAt with [Poller.Poll].
func (p *Poller) PollAtIndex(i int64) {
	if i&(poll.Interval-1) == poll.Interval-1 {
		p.Poll()
	}
}

// comparedBytes returns the largest number of bytes that a comparison of v with another value by
// [IsStrictlyEqual] reads, or 0 when that is a small constant.
func comparedBytes(v Value) int {
	if v.o == nil {
		return 0
	}
	switch v.o.kind {
	case KindString:
		// Only strings of the same length are compared.
		return len(v.o.RawString())
	case KindBigInt:
		if v.o != bigInt64Object {
			return v.o.heapBigInt().BitLen() / 8
		}
	}
	return 0
}

// appendSlice returns append(dst, src...), checking for an interruption while it copies many
// elements. src must not overlap the storage of dst past its length. When the call stops, dst is
// unchanged except there.
func appendSlice[T any](p *Poller, dst, src []T) []T {
	if len(dst) <= PollChunk && len(src) <= PollChunk-len(dst) {
		return append(dst, src...)
	}
	p.Poll()
	n := len(dst)
	if cap(dst)-n < len(src) {
		grown := make([]T, n, min(denseSliceLimit(), max(n+len(src), cap(dst)+cap(dst)/4)))
		Copy(p, grown, dst)
		dst = grown
	}
	dst = dst[:n+len(src)]
	Copy(p, dst[n:], src)
	return dst
}

// Copy is copy for slices that do not overlap, checking for an interruption while it
// copies many elements.
func Copy[T any](p *Poller, dst, src []T) int {
	n := min(len(dst), len(src))
	chunk := poll.ChunkFor[T]()
	for len(src) > chunk && len(dst) > chunk {
		copy(dst, src[:chunk])
		dst, src = dst[chunk:], src[chunk:]
		p.Poll()
	}
	copy(dst, src)
	return n
}

// copySliceWithin copies count elements within s from from to to, handling overlap and
// checking for an interruption while it copies many elements.
func copySliceWithin[T any](p *Poller, s []T, to, from, count int) {
	if count >= poll.Interval {
		p.Poll()
	}
	chunk := poll.ChunkFor[T]()
	if count <= chunk {
		copy(s[to:to+count], s[from:from+count])
		return
	}
	if from < to && to < from+count {
		for rem := count; rem > 0; {
			if rem < count {
				p.Poll()
			}
			step := min(rem, chunk)
			off := rem - step
			copy(s[to+off:to+rem], s[from+off:from+rem])
			rem = off
		}
		return
	}
	for off := 0; off < count; {
		if off > 0 {
			p.Poll()
		}
		end := off + min(chunk, count-off)
		copy(s[to+off:to+end], s[from+off:from+end])
		off = end
	}
}

// Clear is clear, checking for an interruption while it clears many elements.
func Clear[T any](p *Poller, s []T) {
	chunk := poll.ChunkFor[T]()
	for i := 0; i < len(s); {
		if i > 0 {
			p.Poll()
		}
		end := i + min(chunk, len(s)-i)
		clear(s[i:end])
		i = end
	}
}
