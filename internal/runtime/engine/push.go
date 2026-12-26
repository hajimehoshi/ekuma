// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/runtime/quiet"
)

const (
	pushSampleMin      = 16
	maxPushSampleElems = min(heap.MaxPresizedElems, 1024)
)

// pushSizeHint tracks single-element pushes at one call site in a JavaScript closure.
type pushSizeHint struct {
	pc int
	// previous and current are the sampled sizes of successive runs at pc.
	// A push reaching heap.MinElems+1 starts a new run.
	previous uint16
	current  uint16
	// target is the smaller of the two completed samples when a run starts.
	target uint16
	// unpacked records that a push in the closure added a value other than a number to numbers
	// stored unboxed. Room reserved afterwards holds boxed values.
	unpacked bool
}

// PushElements appends vals to the array o and returns its new length and true.
// If o requires the generic Array.prototype.push algorithm, it leaves o unchanged
// and returns 0, false.
func PushElements(q quiet.Context, o *heap.Object, vals []heap.Value) (uint32, bool) {
	if len(vals) == 1 {
		return pushElement(q, o, vals[0])
	}
	return q.AppendElements(o, vals)
}

// ArrayPushKernel is the shortcut of Array.prototype.push for one argument.
func ArrayPushKernel(q quiet.Context, this, v heap.Value) (heap.Value, bool) {
	if !this.IsObject() {
		return heap.Undefined, false
	}
	n, ok := pushElement(q, heap.ValueRawObject(this), v)
	if !ok {
		return heap.Undefined, false
	}
	return heap.Number(float64(n)), true
}

func pushElement(q quiet.Context, o *heap.Object, v heap.Value) (uint32, bool) {
	unpacks := !v.IsNumber() && heap.ObjectHasPackedElements(o)
	oldRoom := heap.ObjectElemRoom(o)
	n, ok := q.AppendElement(o, v)
	if !ok {
		return n, false
	}
	if unpacks {
		observeUnpack(q)
	}
	// Earlier array lengths at this call site guide how much space to reserve.
	room := heap.ObjectElemRoom(o)
	if n > heap.MinElems && n <= maxPushSampleElems && (room != oldRoom || pushSample(n, room)) {
		observePush(q, o)
	}
	return n, true
}

// PushOverflows reports whether pushing vals onto the array o, whose length is n, needs boxed
// storage for more values than [heap.MaxValueSliceLen] allows.
func (cx *ExecutionContext) PushOverflows(o *heap.Object, n int64, vals []heap.Value) bool {
	total := n + int64(len(vals))
	if total > heap.MaxArrayIndex+1 || !heap.ObjectElemsResizable(o) || !heap.ObjectElemsOverflow(o, total, false) || !heap.ObjectInheritsNoIndex(o) {
		return false
	}
	if heap.ObjectElemsOverflow(o, total, true) {
		return true
	}
	// Packed elements take more numbers.
	for i, v := range vals {
		cx.PollAt(int64(i))
		if !v.IsNumber() {
			cx.FinishPollAt(int64(i + 1))
			return true
		}
	}
	cx.FinishPollAt(int64(len(vals)))
	return false
}

// pushSample tests lengths in the sampling range (MinElems, maxPushSampleElems].
func pushSample(n uint32, room int) bool {
	return n == heap.MinElems+1 || int64(n) == int64(room) || n >= pushSampleMin && int64(n) == int64(room>>1)
}

// observePush is [agent.observePush].
func observePush(q quiet.Context, o *heap.Object) {
	executionContextOf(q.Realm()).observePush(o)
}

// observeUnpack is [agent.observeUnpack].
func observeUnpack(q quiet.Context) {
	executionContextOf(q.Realm()).observeUnpack()
}

// observeUnpack records that a push in the calling frame's closure boxed the numbers an array
// stored unboxed.
func (ag *agent) observeUnpack() {
	if ag.frames.len() == 0 {
		return
	}
	fr := ag.frames.top()
	if h, _ := heap.ObjectExtState(fr.cl).(*pushSizeHint); h != nil {
		h.unpacked = true
	}
}

// observePush samples the array after a single-element push at the calling frame's pc.
func (ag *agent) observePush(o *heap.Object) {
	if ag.frames.len() == 0 {
		return
	}
	n := heap.ObjectElemCount(o)
	fr := ag.frames.top()
	state := heap.ObjectExtState(fr.cl)
	h, _ := state.(*pushSizeHint)
	if h == nil || h.pc != fr.pc {
		if n < pushSampleMin {
			return
		}
		if h == nil {
			if state != nil {
				return
			}
			h = new(pushSizeHint)
			heap.ObjectSetExtState(fr.cl, h)
		}
		*h = pushSizeHint{
			pc:       fr.pc,
			unpacked: h.unpacked,
		}
	}
	if n == heap.MinElems+1 {
		h.target, h.previous, h.current = min(h.previous, h.current), h.current, 0
	}
	if n >= pushSampleMin {
		// The final length can fall between samples. Limit the allowance
		// to space the array already acquired.
		h.current = uint16(min(2*n+1, heap.ObjectElemRoom(o), maxPushSampleElems))
	}
	if n == heap.ObjectElemRoom(o) {
		// Bound the cost of a short result following larger ones.
		if room := min(int(h.target), 8*n); room > n {
			if h.unpacked {
				heap.ObjectMoveElemsTo(o, room)
			} else {
				heap.ObjectPackElemsTo(o, room)
			}
		}
	}
}
