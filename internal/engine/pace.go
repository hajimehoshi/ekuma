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

// CopyWithin copies count elements within s from from to to, handling overlap and
// checking for an interruption while it copies many elements.
func CopyWithin[T any](cx *ExecutionContext, s []T, to, from, count int64) {
	if count >= poll.Interval {
		cx.Poll()
	}
	if count <= storage.PollChunk {
		copy(s[to:to+count], s[from:from+count])
		return
	}
	if from < to && to < from+count {
		for rem := count; rem > 0; {
			if rem < count {
				cx.Poll()
			}
			chunk := min(rem, int64(storage.PollChunk))
			off := rem - chunk
			copy(s[to+off:to+rem], s[from+off:from+rem])
			rem = off
		}
		return
	}
	for off := int64(0); off < count; off += storage.PollChunk {
		if off > 0 {
			cx.Poll()
		}
		end := min(off+storage.PollChunk, count)
		copy(s[to+off:to+end], s[from+off:from+end])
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
