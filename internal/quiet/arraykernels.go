// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func ArrayIsArrayKernel(q Context, this, v storage.Value) (storage.Value, bool) {
	is, ok := q.isArrayPlain(v)
	return storage.Bool(is), ok
}

func ArrayPopKernel(q Context, this storage.Value) (storage.Value, bool) {
	if !this.IsObject() {
		return storage.Undefined, false
	}
	return this.Object().RemoveLastElementInPlace()
}

func ArrayShiftKernel(q Context, this storage.Value) (storage.Value, bool) {
	if !this.IsObject() {
		return storage.Undefined, false
	}
	return this.Object().RemoveFirstElementInPlace()
}

func ArrayAtKernel(q Context, this, index storage.Value) (storage.Value, bool) {
	o := this.Object()
	if o == nil || o.Kind() != storage.KindArray {
		return storage.Undefined, false
	}
	var i float64
	if !index.IsUndefined() {
		if !index.IsNumber() {
			return storage.Undefined, false
		}
		i = numconv.ToIntegerOrInfinity(index.Number())
	}
	n := float64(o.Length())
	if i < 0 {
		i += n
	}
	if i < 0 || i >= n {
		return storage.Undefined, true
	}
	return storage.Element(o, int64(i))
}

func ArrayIndexOfKernel(q Context, this, target storage.Value) (storage.Value, bool) {
	found, ok := q.searchArray(this, target, false)
	return storage.Number(float64(found)), ok
}

func ArrayLastIndexOfKernel(q Context, this, target storage.Value) (storage.Value, bool) {
	found, ok := q.searchArrayBackward(this, target)
	return storage.Number(float64(found)), ok
}

func ArrayIncludesKernel(q Context, this, target storage.Value) (storage.Value, bool) {
	found, ok := q.searchArray(this, target, true)
	return storage.Bool(found >= 0), ok
}

func ArraySliceKernel0(q Context, this storage.Value) (storage.Value, bool) {
	return ArraySliceKernel2(q, this, storage.Undefined, storage.Undefined)
}

func ArraySliceKernel1(q Context, this, start storage.Value) (storage.Value, bool) {
	return ArraySliceKernel2(q, this, start, storage.Undefined)
}

func ArraySliceKernel2(q Context, this, start, end storage.Value) (storage.Value, bool) {
	o := this.Object()
	if o == nil || o.Kind() != storage.KindArray {
		return storage.Undefined, false
	}
	n := int64(o.Length())
	var i int64
	if !start.IsUndefined() {
		if !start.IsNumber() {
			return storage.Undefined, false
		}
		i = numconv.ClampRelativeIndex(numconv.ToIntegerOrInfinity(start.Number()), n)
	}
	j := n
	if !end.IsUndefined() {
		if !end.IsNumber() {
			return storage.Undefined, false
		}
		j = numconv.ClampRelativeIndex(numconv.ToIntegerOrInfinity(end.Number()), n)
	}
	if j-i > poll.Interval {
		return storage.Undefined, false
	}
	a, ok := q.CopyElementRange(o, i, j)
	return storage.ObjectValue(a), ok
}

func ArrayReverseKernel(q Context, this storage.Value) (storage.Value, bool) {
	o := this.Object()
	if o == nil || o.Kind() != storage.KindArray {
		return storage.Undefined, false
	}
	if !q.ReverseElements(o) {
		return storage.Undefined, false
	}
	return this, true
}

func ArrayFillKernel0(q Context, this storage.Value) (storage.Value, bool) {
	return ArrayFillKernel1(q, this, storage.Undefined)
}

func ArrayFillKernel1(q Context, this, v storage.Value) (storage.Value, bool) {
	o := this.Object()
	if o == nil || o.Kind() != storage.KindArray {
		return storage.Undefined, false
	}
	n := int64(o.Length())
	if ok, _ := q.FillElements(o, n, 0, n, v); !ok {
		return storage.Undefined, false
	}
	return this, true
}

func ArrayFillKernel2(q Context, this, v, start storage.Value) (storage.Value, bool) {
	o := this.Object()
	if o == nil || o.Kind() != storage.KindArray {
		return storage.Undefined, false
	}
	n := int64(o.Length())
	var s int64
	if !start.IsUndefined() {
		if !start.IsNumber() {
			return storage.Undefined, false
		}
		s = numconv.ClampRelativeIndex(numconv.ToIntegerOrInfinity(start.Number()), n)
	}
	if ok, _ := q.FillElements(o, n, s, n, v); !ok {
		return storage.Undefined, false
	}
	return this, true
}
