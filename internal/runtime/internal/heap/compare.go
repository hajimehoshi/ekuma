// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"cmp"
	"math"
	"math/big"
	"math/bits"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// IsStrictlyEqual implements IsStrictlyEqual.
func IsStrictlyEqual(p poll.Poller, a, b Value) bool {
	if p == nil {
		return isStrictlyEqual(poll.Noop{}, a, b)
	}
	return isStrictlyEqual(poll.Active{Poller: p}, a, b)
}

// IsStrictlyEqualUnpolled implements IsStrictlyEqual without mutating or polling strings.
func IsStrictlyEqualUnpolled(a, b Value) bool {
	return isStrictlyEqual(poll.Noop{}, a, b)
}

func isStrictlyEqual[P poll.Mode](p P, a, b Value) bool {
	if a.o == numberObject || b.o == numberObject {
		return a.o == b.o && a.n == b.n
	}
	if ValueIsShortString(a) || ValueIsShortString(b) {
		return a.IsString() && b.IsString() && len(ObjectRawString(a.o)) == len(ObjectRawString(b.o)) && math.Float64bits(a.n) == math.Float64bits(b.n)
	}
	if a.o == b.o {
		return a.o != bigInt64Object || math.Float64bits(a.n) == math.Float64bits(b.n)
	}
	if a.o == nil || b.o == nil || a.o.kind != b.o.kind {
		return false
	}
	switch a.o.kind {
	case KindString:
		return sameStringsMode(p, a.o, b.o)
	case KindBigInt:
		// A BigInt that fits in an int64 never equals one that does not.
		return a.o != bigInt64Object && b.o != bigInt64Object && compareBigInts(p, a.o.heapBigInt(), b.o.heapBigInt()) == 0
	}
	return false
}

// SameValueZero implements SameValueZero.
func SameValueZero(p poll.Poller, a, b Value) bool {
	if a.o == numberObject && b.o == numberObject {
		return a.n == b.n || (a.n != a.n && b.n != b.n)
	}
	return IsStrictlyEqual(p, a, b)
}

// ComparisonBudget paces comparisons and hashing of variable-sized keys.
type ComparisonBudget struct {
	bytes int
}

// Charge counts up to one interval of work on a key.
func (b *ComparisonBudget) Charge(poller poll.Poller, n int) {
	if n <= maxQuickCompare || poller == nil {
		return
	}
	b.bytes += min(n, poll.Interval)
	if b.bytes >= poll.Interval {
		b.bytes -= poll.Interval
		poller.Poll()
	}
}

// Flush charges accumulated sub-interval work to poller and resets the budget.
func (b *ComparisonBudget) Flush(poller poll.Poller) {
	bytes := b.bytes
	b.bytes = 0
	if bytes > 0 {
		poll.Work(poller, bytes)
	}
}

// SameValueZero compares two values, checking for interruption during long comparisons.
func (b *ComparisonBudget) SameValueZero(poller poll.Poller, a, other Value) bool {
	if a.o == other.o || a.o == nil || other.o == nil || a.o.kind != other.o.kind {
		return SameValueZero(poller, a, other)
	}
	n := comparedBytes(a)
	if n <= maxQuickCompare || poller == nil {
		return SameValueZero(poller, a, other)
	}
	if a.IsString() {
		if n != other.StringByteLength() {
			return false
		}
		x, y := a.String(), other.String()
		for len(x) > poll.Interval {
			poller.Poll()
			if x[:poll.Interval] != y[:poll.Interval] {
				return false
			}
			x, y = x[poll.Interval:], y[poll.Interval:]
		}
		b.Charge(poller, len(x))
		//ekuma:bounded-chunk tail after poll.Interval loop is at most poll.Interval bytes
		return x == y
	}
	if other.o == bigInt64Object {
		return false
	}
	x, y := a.o.heapBigInt(), other.o.heapBigInt()
	if x.Sign() != y.Sign() || x.BitLen() != y.BitLen() {
		return false
	}
	xs, ys := x.Bits(), y.Bits()
	const words = poll.Interval / (bits.UintSize / 8)
	for len(xs) > words {
		poller.Poll()
		if !slices.Equal(xs[:words], ys[:words]) {
			return false
		}
		xs, ys = xs[words:], ys[words:]
	}
	b.Charge(poller, len(xs)*(bits.UintSize/8))
	//ekuma:bounded-chunk compares at most poll.Interval bytes per call to slices.Equal
	return slices.Equal(xs, ys)
}

// SameValue implements SameValue.
func SameValue(p poll.Poller, a, b Value) bool {
	if a.o == numberObject && b.o == numberObject {
		if a.n != a.n {
			return b.n != b.n
		}
		return a.n == b.n && math.Signbit(a.n) == math.Signbit(b.n)
	}
	return IsStrictlyEqual(p, a, b)
}

type CmpResult uint8

const (
	CmpLess CmpResult = iota
	CmpEqual
	CmpGreater
	CmpUndefined
)

// Reverse returns the result of comparing b with a, given that of comparing a with b.
func (c CmpResult) Reverse() CmpResult {
	switch c {
	case CmpLess:
		return CmpGreater
	case CmpGreater:
		return CmpLess
	}
	return c
}

func CompareNumbers(x, y float64) CmpResult {
	switch {
	case x < y:
		return CmpLess
	case x > y:
		return CmpGreater
	case x == y:
		return CmpEqual
	}
	return CmpUndefined
}

// CompareInt64Number compares the integer x with the number f.
func CompareInt64Number(x int64, f float64) CmpResult {
	switch {
	case f != f:
		return CmpUndefined
	case f >= 1<<63:
		return CmpLess
	case f < -1<<63:
		return CmpGreater
	}
	// t lies in the range of int64 and converts exactly.
	t := math.Trunc(f)
	if c := CompareInt64s(x, int64(t)); c != CmpEqual {
		return c
	}
	return CompareNumbers(t, f)
}

func CompareInt64s(x, y int64) CmpResult {
	switch {
	case x < y:
		return CmpLess
	case x > y:
		return CmpGreater
	}
	return CmpEqual
}

// CompareStrings orders a and b by UTF-16 code units and returns -1, 0, or 1.
// Both values must be strings.
func CompareStrings(poller poll.Poller, a, b Value) int {
	aN, bN := a.StringByteLength(), b.StringByteLength()
	if aN <= shortstrings.MaxBytes && bN <= shortstrings.MaxBytes {
		return shortstrings.Compare(math.Float64bits(a.n), aN, math.Float64bits(b.n), bN)
	}
	return wtf8.Compare(poller, a.String(), b.String())
}

// CompareBigInts returns the sign of x minus y.
func CompareBigInts(p poll.Poller, x, y *big.Int) int {
	if p == nil {
		return compareBigInts(poll.Noop{}, x, y)
	}
	return compareBigInts(poll.Active{Poller: p}, x, y)
}

func compareBigInts[P poll.Mode](p P, x, y *big.Int) int {
	a, b := x.Bits(), y.Bits()
	if !poll.Enabled[P]() || len(a) != len(b) || x.Sign() != y.Sign() {
		//ekuma:bounded-stdlib unpolled mode or O(1) sign/length mismatch
		return x.Cmp(y)
	}
	const wordBytes = bits.UintSize / 8
	const words = poll.Interval / wordBytes
	if len(a) <= words {
		if bytes := len(a) * wordBytes; bytes >= poll.WorkThreshold {
			poll.Work(p, bytes)
		}
		//ekuma:bounded-chunk operands <= poll.Interval bytes
		return x.Cmp(y)
	}
	var scanned int
	for i, v := range slices.Backward(a) {
		scanned++
		if v != b[i] {
			if bytes := scanned * wordBytes; bytes >= poll.WorkThreshold {
				poll.Work(p, bytes)
			}
			return x.Sign() * cmp.Compare(v, b[i])
		}
		if scanned >= words && i > 0 {
			p.Poll()
			scanned = 0
		}
	}
	if bytes := scanned * wordBytes; bytes >= poll.WorkThreshold {
		poll.Work(p, bytes)
	}
	return 0
}
