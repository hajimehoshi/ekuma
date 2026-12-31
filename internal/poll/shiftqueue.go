// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package poll

// ShiftQueue is a head-shifting FIFO queue that zeroes popped elements
// and compacts or releases oversized backing storage.
// The zero value is ready to use.
type ShiftQueue[T any] struct {
	buf  []T
	head int
}

// Len returns the number of queued elements.
func (q *ShiftQueue[T]) Len() int {
	return len(q.buf) - q.head
}

// IsEmpty reports whether q has no queued elements.
func (q *ShiftQueue[T]) IsEmpty() bool {
	return q.head >= len(q.buf)
}

// BackingCap returns the total backing capacity retained by q.
func (q *ShiftQueue[T]) BackingCap() int {
	return cap(q.buf)
}

// Front returns a pointer to the oldest queued element.
// The queue must not be empty.
func (q *ShiftQueue[T]) Front() *T {
	return &q.buf[q.head]
}

// At returns a pointer to the i-th queued element from the front.
func (q *ShiftQueue[T]) At(i int) *T {
	return &q.buf[q.head+i]
}

func (q *ShiftQueue[T]) nextCap() int {
	c := cap(q.buf)
	if c == 0 {
		return 1
	}
	if c <= AllocLimit[T]() {
		return c * 2
	}
	return c + max(1, c/4)
}

// BeforePush charges p if the next Push will grow the backing slice.
func (q *ShiftQueue[T]) BeforePush(p Poller) {
	if len(q.buf) == cap(q.buf) {
		BeforeAllocFor[T](p, q.nextCap())
	}
}

// ReservePush ensures room for one more element, charging and polling p before growing.
func (q *ShiftQueue[T]) ReservePush(p Poller) {
	if len(q.buf) == cap(q.buf) {
		dst := MakeSliceCap[T](p, len(q.buf), q.nextCap())
		Copy(p, dst, q.buf)
		q.buf = dst
	}
}

// Push appends v to the back of q, charging p before the backing slice grows.
func (q *ShiftQueue[T]) Push(p Poller, v T) {
	if len(q.buf) == cap(q.buf) {
		if cap(q.buf) > AllocLimit[T]() {
			dst := MakeSliceCap[T](p, len(q.buf), q.nextCap())
			Copy(p, dst, q.buf)
			q.buf = dst
		} else {
			q.BeforePush(p)
		}
	}
	q.buf = append(q.buf, v)
}

// Reset discards all queued elements and releases the backing buffer.
func (q *ShiftQueue[T]) Reset() {
	q.buf = nil
	q.head = 0
}

// Pop removes and returns the oldest element from q, polling p during compaction.
// When q drains, backing buffers larger than maxIdle are released.
func (q *ShiftQueue[T]) Pop(p Poller, maxIdle int) (T, bool) {
	if q.head >= len(q.buf) {
		var zero T
		return zero, false
	}
	v := q.buf[q.head]
	var zero T
	q.buf[q.head] = zero
	q.head++
	if maxIdle < 0 {
		maxIdle = 0
	}
	if q.head == len(q.buf) {
		if cap(q.buf) > maxIdle {
			q.buf = nil
		} else {
			q.buf = q.buf[:0]
		}
		q.head = 0
	} else if q.head > 0 && q.head >= maxIdle && q.head*2 >= len(q.buf) {
		n := len(q.buf) - q.head
		if n < cap(q.buf)/4 {
			dst := MakeSliceCap[T](p, n, 2*n)
			Copy(p, dst, q.buf[q.head:])
			q.buf = dst
			q.head = 0
		} else {
			Copy(p, q.buf[:n], q.buf[q.head:])
			old := q.buf[n:]
			q.buf = q.buf[:n]
			q.head = 0
			Clear(p, old)
		}
	}
	return v, true
}
