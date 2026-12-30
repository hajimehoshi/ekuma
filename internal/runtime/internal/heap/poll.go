// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"sync/atomic"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// InterruptSignal is what an interruption unwinds Go frames with. No JavaScript code can catch it.
type InterruptSignal struct {
	// Cause is the cause of the interruption.
	Cause error
}

const (
	attentionInterrupt uint32 = 1 << iota
	attentionRaised
	attentionFailure
	attentionUnusable
	attentionWatchdog
)

const attentionStop = attentionRaised | attentionFailure | attentionUnusable

// Poller is what a long operation needs to stop at an interruption.
type Poller struct {
	attention attentionFlag

	// Token lets *Poller satisfy poll.Mode without adding size (non-trailing zero-size field).
	poll.Token

	// validateHook is a non-trailing zero-size field in !ekumavalidate builds.
	validateHook pollerValidateHook

	// allocDebt tracks cumulative allocation bytes since the last poll.
	// Owned exclusively by the single JS agent goroutine.
	allocDebt int

	// interruptCause is the cause of the pending interruption.
	interruptCause atomic.Pointer[error]

	// raised is the interruption that is unwinding to the outermost call from Go.
	raised atomic.Pointer[InterruptSignal]

	// watchdog holds test-only poll and allocation-gap watchdog state when enabled.
	watchdog *pollWatchdog
}

func (p *Poller) setAttention(mask uint32) {
	p.attention.Or(mask)
}

func (p *Poller) clearAttention(mask uint32) {
	p.attention.And(^mask)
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

func PollerNeedsAttention(p *Poller) bool { return p.loadAttentionRaw() != 0 }
func PollerHasStop(p *Poller) bool        { return p.loadAttentionRaw()&attentionStop != 0 }
func PollerHasInterrupt(p *Poller) bool   { return p.loadAttentionRaw()&attentionInterrupt != 0 }
func PollerInterrupted(p *Poller) bool    { return p.loadAttentionTick()&attentionInterrupt != 0 }

// PollerBackedgeInterrupted yields when required by the platform and reports whether an interruption is pending.
func PollerBackedgeInterrupted(p *Poller) bool {
	PollerPollYield(p)
	return p.loadAttentionRaw()&attentionInterrupt != 0
}

func PollerSetInterrupted(p *Poller, v bool) {
	if v {
		p.setAttention(attentionInterrupt)
	} else {
		p.clearAttention(attentionInterrupt)
	}
}

func PollerSetFailure(p *Poller, v bool) {
	if v {
		p.setAttention(attentionFailure)
	} else {
		p.clearAttention(attentionFailure)
	}
}

func PollerSetUnusable(p *Poller) {
	p.setAttention(attentionUnusable)
}

func PollerPendingInterruptCause(p *Poller) *error    { return p.interruptCause.Load() }
func PollerSetInterruptCause(p *Poller, cause *error) { p.interruptCause.Store(cause) }

func PollerClearRaised(p *Poller) {
	p.raised.Store(nil)
	p.clearAttention(attentionRaised)
}

// PollerOwnsInterrupt reports whether sig is the pending interruption raised by p.
func PollerOwnsInterrupt(p *Poller, sig *InterruptSignal) bool {
	return sig != nil && p.raised.Load() == sig
}

// PollerRecordPollIfTracking records a poll when watchdog tracking is enabled.
func PollerRecordPollIfTracking(p *Poller) {
	if p.watchdog != nil {
		p.recordPoll()
	}
}

// Poll resumes a raised interruption or raises a pending request.
func (p *Poller) Poll() {
	p.checkValidateHook()
	p.allocDebt = 0
	PollerPollYield(p)
	if p.loadAttentionRaw() != 0 {
		p.pollSlow()
	}
}

// ChargeAlloc adds bytes to p's cumulative allocation debt and polls when the budget is reached.
func (p *Poller) ChargeAlloc(bytes int) {
	if p == nil || bytes <= 0 {
		return
	}
	p.checkValidateHook()
	if bytes >= poll.Interval-p.allocDebt {
		p.pollOutOfLine()
		return
	}
	p.allocDebt += bytes
}

// ChargeWork adds n units of linear work to p's cumulative debt and polls when the budget is reached.
func (p *Poller) ChargeWork(n int) {
	p.ChargeAlloc(n)
}

//go:noinline
func (p *Poller) pollOutOfLine() {
	p.Poll()
}

// PollerResetAllocDebt resets p's cumulative allocation debt after a poll.
func PollerResetAllocDebt(p *Poller) {
	p.allocDebt = 0
}

// PollerChargeAlloc adds bytes to p's cumulative allocation debt and reports whether a poll is due.
func PollerChargeAlloc(p *Poller, bytes int) bool {
	if bytes <= 0 {
		return false
	}
	p.checkValidateHook()
	if bytes >= poll.Interval-p.allocDebt {
		return true
	}
	p.allocDebt += bytes
	return false
}

//go:noinline
func (p *Poller) pollSlow() {
	if p.watchdog != nil {
		p.recordPoll()
	}
	PollerResumeInterruption(p)
	if p.loadAttentionRaw()&attentionInterrupt != 0 {
		PollerRaise(p)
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
		p.setAttention(attentionInterrupt)
	}
}

// PollerStartPollWatchdog enables deterministic poll counting and optional between-poll allocation-gap
// tracking on p. If limit > 0, the poller sets its interrupt flag on reaching limit polls.
func PollerStartPollWatchdog(p *Poller, limit uint64, allocCounter PollAllocCounter) {
	var last uint64
	if allocCounter != nil {
		last = allocCounter.AllocsBytes()
	}
	p.watchdog = &pollWatchdog{
		lastAlloc:    last,
		pollLimit:    limit,
		allocCounter: allocCounter,
	}
	p.setAttention(attentionWatchdog)
}

// PollerStopPollWatchdog disables poll tracking on p, incorporates the final tail allocation gap,
// and returns the recorded poll count and maximum between-poll allocation gap in bytes.
func PollerStopPollWatchdog(p *Poller) (pollCount, maxAllocGap uint64) {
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
	p.clearAttention(attentionWatchdog)
	return pollCount, maxAllocGap
}

// PollerRaise panics with the pending interruption, if there is one.
func PollerRaise(p *Poller) {
	if c := p.interruptCause.Swap(nil); c != nil {
		sig := &InterruptSignal{
			Cause: *c,
		}
		p.raised.Store(sig)
		p.setAttention(attentionRaised)
		panic(sig)
	}
}

// PollerResumeInterruption propagates an interruption raised by an earlier poll.
func PollerResumeInterruption(p *Poller) {
	if sig := p.raised.Load(); sig != nil {
		panic(sig)
	}
}

// PollChunk is the number of bytes processed between interruption checks.
const PollChunk = poll.Chunk

// compareBudget is the number of bytes that comparisons with one value read between two checks
// for an interruption. A single comparison can read more.
const compareBudget = 1 << 22

// maxQuickCompare is the largest number of bytes whose comparison counts as one step.
const maxQuickCompare = compareBudget / poll.Interval

// PollerPollAtIndex is agent.PollAt with [Poller.Poll].
func PollerPollAtIndex(p *Poller, i int64) {
	if i&(poll.Interval-1) == poll.Interval-1 {
		p.pollOutOfLine()
	}
}

// fastProtoWalkLimit caps short prototype-chain walks before charging residual work.
const fastProtoWalkLimit = 32

// PollerFinishPollAt charges any residual sub-interval steps from a loop paced by
// [PollerPollAtIndex].
func PollerFinishPollAt(p *Poller, steps int64) {
	if rem := int(steps & (poll.Interval - 1)); rem > 0 {
		p.ChargeWork(rem)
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
		return len(ObjectRawString(v.o))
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
func appendSlice[T Value | int32 | float64](p *Poller, dst, src []T) []T {
	if len(src) <= poll.Interval-len(dst) {
		if len(src) > cap(dst)-len(dst) {
			if p != nil {
				poll.BeforeAllocFor[T](p, max(len(dst)+len(src), cap(dst)*2))
			}
		} else {
			p.ChargeWork(len(src))
		}
		return append(dst, src...)
	}
	return appendSliceSlow(p, dst, src)
}

func appendSliceSlow[T Value | int32 | float64](p *Poller, dst, src []T) []T {
	n := len(dst)
	if cap(dst)-n < len(src) {
		grown := poll.MakeSliceCap[T](p, n, min(denseSliceLimit(), max(n+len(src), cap(dst)+cap(dst)/4)))
		Copy(p, grown, dst)
		dst = grown
	} else {
		p.Poll()
	}
	dst = dst[:n+len(src)]
	Copy(p, dst[n:], src)
	return dst
}

// Copy is copy for slices that do not overlap, checking for an interruption while it
// copies many elements.
func Copy[T any](p *Poller, dst, src []T) int {
	if p == nil {
		return poll.Copy(poll.Bounded, dst, src)
	}
	return poll.Copy(p, dst, src)
}

// copySliceWithin copies src into an equally long dst, polling during large copies.
// Set backward when dst starts after src in the same slice.
func copySliceWithin[T Value | int32 | float64](p *Poller, dst, src []T, backward bool) {
	if len(src) < poll.Interval {
		p.ChargeWork(len(src))
		copy(dst, src)
	} else {
		copySliceWithinSlow(p, dst, src, backward)
	}
}

//go:noinline
func copySliceWithinSlow[T any](p *Poller, dst, src []T, backward bool) {
	chunk := poll.ChunkFor[T]()
	for len(src) > 0 {
		p.Poll()
		n := min(len(src), chunk)
		if backward {
			i := len(src) - n
			//ekuma:bounded-bulk overlapping copy in polled chunks
			copy(dst[i:], src[i:])
			dst, src = dst[:i], src[:i]
		} else {
			//ekuma:bounded-bulk overlapping copy in polled chunks
			copy(dst, src[:n])
			dst, src = dst[n:], src[n:]
		}
	}
}

// Clear is clear, checking for an interruption while it clears many elements.
func Clear[T any](p *Poller, s []T) {
	if p == nil {
		poll.Clear(poll.Bounded, s)
		return
	}
	poll.Clear(p, s)
}
