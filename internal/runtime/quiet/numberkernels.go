// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"math"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func numberToStringWithinLimit(q Context, n float64) (heap.Value, bool) {
	v := q.NumberToString(n)
	if v.StringByteLength() > limits.StringLength() {
		return heap.Value{}, false
	}
	return v, true
}

func NumberToStringKernel0(q Context, this heap.Value) (heap.Value, bool) {
	if !this.IsNumber() {
		return heap.Value{}, false
	}
	return numberToStringWithinLimit(q, this.Number())
}

func NumberToStringKernel1(q Context, this, arg heap.Value) (heap.Value, bool) {
	if arg.IsUndefined() {
		return NumberToStringKernel0(q, this)
	}
	if !this.IsNumber() || !arg.IsNumber() {
		return heap.Value{}, false
	}
	radix := numconv.ToIntegerOrInfinity(arg.Number())
	if radix < 2 || radix > 36 {
		return heap.Value{}, false
	}
	if radix == 10 {
		return numberToStringWithinLimit(q, this.Number())
	}
	s := numconv.NumberToRadixString(this.Number(), int(radix))
	if len(s) > limits.StringLength() {
		return heap.Value{}, false
	}
	q.ChargeAlloc(len(s))
	return q.newString(s), true
}

func NumberToFixedKernel0(q Context, this heap.Value) (heap.Value, bool) {
	if !this.IsNumber() {
		return heap.Value{}, false
	}
	return numberToFixed(q, this.Number(), 0)
}

func NumberToFixedKernel1(q Context, this, arg heap.Value) (heap.Value, bool) {
	if !this.IsNumber() {
		return heap.Value{}, false
	}
	var digits int
	if arg.IsNumber() {
		n := arg.Number()
		// Conversion to int truncates toward zero. NaN uses the default precision.
		if -1 < n && n < 101 {
			digits = int(n)
		} else if n == n {
			return heap.Value{}, false
		}
	} else if !arg.IsUndefined() {
		return heap.Value{}, false
	}
	return numberToFixed(q, this.Number(), digits)
}

func numberToFixed(q Context, n float64, digits int) (heap.Value, bool) {
	if math.IsNaN(n) || math.Abs(n) >= 1e21 {
		return numberToStringWithinLimit(q, n)
	}
	var buf [numconv.NumberFormatBufSize]byte
	b := numconv.AppendFixed(buf[:0], n, digits)
	if len(b) > limits.StringLength() {
		return heap.Value{}, false
	}
	return q.newASCIIStringBytes(b), true
}

func NumberToPrecisionKernel1(q Context, this, arg heap.Value) (heap.Value, bool) {
	if arg.IsUndefined() {
		return NumberToStringKernel0(q, this)
	}
	if !this.IsNumber() || !arg.IsNumber() {
		return heap.Value{}, false
	}
	n := this.Number()
	if !(math.Abs(n) <= math.MaxFloat64) {
		return numberToStringWithinLimit(q, n)
	}
	if p := arg.Number(); 1 <= p && p < 101 {
		var buf [numconv.NumberFormatBufSize]byte
		b := numconv.AppendPrecision(buf[:0], n, int(p))
		if len(b) > limits.StringLength() {
			return heap.Value{}, false
		}
		return q.newASCIIStringBytes(b), true
	}
	return heap.Value{}, false
}

func NumberToExponentialKernel0(q Context, this heap.Value) (heap.Value, bool) {
	if !this.IsNumber() {
		return heap.Value{}, false
	}
	n := this.Number()
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return numberToStringWithinLimit(q, n)
	}
	var buf [numconv.NumberFormatBufSize]byte
	b := numconv.AppendExponentialAuto(buf[:0], n)
	if len(b) > limits.StringLength() {
		return heap.Value{}, false
	}
	return q.newASCIIStringBytes(b), true
}

func NumberToExponentialKernel1(q Context, this, arg heap.Value) (heap.Value, bool) {
	if arg.IsUndefined() {
		return NumberToExponentialKernel0(q, this)
	}
	if !this.IsNumber() || !arg.IsNumber() {
		return heap.Value{}, false
	}
	n := this.Number()
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return numberToStringWithinLimit(q, n)
	}
	digits := numconv.ToIntegerOrInfinity(arg.Number())
	if digits < 0 || digits > 100 {
		return heap.Value{}, false
	}
	var buf [numconv.NumberFormatBufSize]byte
	b := numconv.AppendExponential(buf[:0], n, int(digits))
	if len(b) > limits.StringLength() {
		return heap.Value{}, false
	}
	return q.newASCIIStringBytes(b), true
}
