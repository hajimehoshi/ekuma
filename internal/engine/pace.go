// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// PollAt calls [agent.Poll] when i ends a run of [poll.Interval] indices, so that a loop over
// consecutive indices checks for an interruption regularly.
func (ag *agent) PollAt(i int64) {
	if i&(poll.Interval-1) == poll.Interval-1 {
		ag.Poll()
	}
}

// PollStep calls [agent.Poll] when an interruption may be pending. It is for every step of a loop
// whose steps can be long, such as looking up a property in a long prototype chain.
func (ag *agent) PollStep() {
	if ag.Interrupted() {
		ag.Poll()
	}
}

// Copy is copy for slices that do not overlap, checking for an interruption while it
// copies many elements.
func Copy[T any](cx *ExecutionContext, dst, src []T) int {
	return storage.Copy(&cx.Poller, dst, src)
}

// The large exec loop has a smaller inlining budget. Keep the slow calls
// outside these two helpers so the tail call can move short argument lists inline.
func tryCopyArgs(dst, src []storage.Value) bool {
	if len(src) >= poll.Interval {
		return false
	}
	copy(dst, src)
	return true
}

func tryClearArgs(s []storage.Value) bool {
	if len(s) >= poll.Interval {
		return false
	}
	clear(s)
	return true
}

// CopyWithin copies src into an equally long dst, polling during large copies.
// Set backward when dst starts after src in the same slice.
func CopyWithin[T storage.Value | int32 | float64](cx *ExecutionContext, dst, src []T, backward bool) {
	if len(src) < poll.Interval {
		copy(dst, src)
	} else {
		copyWithinSlow(cx, dst, src, backward)
	}
}

//go:noinline
func copyWithinSlow[T any](cx *ExecutionContext, dst, src []T, backward bool) {
	chunk := poll.ChunkFor[T]()
	for len(src) > 0 {
		cx.Poll()
		n := min(len(src), chunk)
		if backward {
			i := len(src) - n
			copy(dst[i:], src[i:])
			dst, src = dst[:i], src[:i]
		} else {
			copy(dst, src[:n])
			dst, src = dst[n:], src[n:]
		}
	}
}

// Clear is clear, checking for an interruption while it clears many elements.
func Clear[T any](cx *ExecutionContext, s []T) {
	storage.Clear(&cx.Poller, s)
}

// MakeValues allocates a []storage.Value of length n, throwing a RangeError when n exceeds
// storage.MaxValueSliceLen.
func MakeValues(cx *ExecutionContext, n int64) []storage.Value {
	if n >= poll.Interval {
		cx.Poll()
	}
	vals, ok := storage.MakeValues(n)
	if !ok {
		cx.ThrowRangeError("invalid array length")
	}
	return vals
}

// MakeValuesCap allocates a zero-length []storage.Value with capacity n, throwing a RangeError
// when n exceeds storage.MaxValueSliceLen.
func MakeValuesCap(cx *ExecutionContext, n int64) []storage.Value {
	if n >= poll.Interval {
		cx.Poll()
	}
	vals, ok := storage.MakeValuesCap(n)
	if !ok {
		cx.ThrowRangeError("invalid array length")
	}
	return vals
}

// MakeValuesInitialCap allocates a zero-length []storage.Value with a bounded initial capacity
// for incremental filling, avoiding upfront allocations larger than InitialArrayLikeCap.
func MakeValuesInitialCap(n int64) []storage.Value {
	capHint := InitialArrayLikeCap(min(n, storage.MaxValueSliceLen()))
	if capHint == 0 {
		return nil
	}
	vals, _ := storage.MakeValuesCap(int64(capHint))
	return vals
}

// GrowList gives a full list room for another item or throws if it has reached limit.
func GrowList[S any](cx *ExecutionContext, list []S, limit int64) []S {
	n := int64(len(list))
	if n >= limit {
		cx.ThrowRangeError("invalid array length")
	}
	grown := make([]S, len(list), min(limit, max(8, n+n/2)))
	Copy(cx, grown, list)
	return grown
}

// KnownASCII reports whether the string value v is already known to be pure ASCII without
// scanning its bytes.
func KnownASCII(v storage.Value) bool {
	if v.RawObject().IsKnownASCII() {
		return true
	}
	return v.IsShortString() && v.IsASCII()
}
