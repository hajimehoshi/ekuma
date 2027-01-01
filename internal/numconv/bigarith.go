// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package numconv

import (
	"math"
	"math/big"
	"math/bits"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// MaxBigIntBits is the largest number of bits of the magnitude of a BigInt.
const MaxBigIntBits = 1 << 30

// BigIntDigitsTooLarge reports whether the integer of the valid digits s in the radix, which is
// from 2 to 36, has more than MaxBigIntBits bits. poller, which may be nil, is called between the
// steps of a long check and may stop it by panicking.
func BigIntDigitsTooLarge(poller poll.Poller, s string, radix int) bool {
	s = s[skipZeros(poller, s, 0):]
	if s == "" {
		return false
	}
	if bits.OnesCount(uint(radix)) == 1 {
		k := bits.TrailingZeros(uint(radix))
		return pow2BitLenExceeds(len(s), k, DigitValue(s[0]), MaxBigIntBits)
	}
	// n digits have more than (n-1) log2(radix) and at most n log2(radix) bits. The margin of
	// a bit covers the rounding of the logarithm.
	l := math.Log2(float64(radix))
	switch {
	case float64(len(s)-1)*l > MaxBigIntBits+1:
		return true
	case float64(len(s))*l < MaxBigIntBits-1:
		return false
	}
	i, _ := ParseBigInt(poller, s, radix)
	return i.BitLen() > MaxBigIntBits
}

// pow2BitLenExceeds reports whether a base-(2^k) integer of n digits with non-zero leading digit
// lead has more than maxBits bits, without overflowing 32-bit int.
func pow2BitLenExceeds(n, k, lead, maxBits int) bool {
	if n <= 0 {
		return false
	}
	hi := int64(n - 1)
	if hi > int64(maxBits)/int64(k) {
		return true
	}
	return hi*int64(k)+int64(bits.Len(uint(lead))) > int64(maxBits)
}

// arithLeafWords is the size in words up to which MulBigInt multiplies, and QuoRemBigInt divides
// by, an integer in one step of math/big.
var arithLeafWords = (1 << 20) / bits.UintSize

// MulBigInt returns x × y. poller, which may be nil, is called between the steps of a long
// multiplication and may stop it by panicking.
func MulBigInt(poller poll.Poller, x, y *big.Int) *big.Int {
	nx, ny := len(x.Bits()), len(y.Bits())
	if nx <= arithLeafWords && ny <= arithLeafWords {
		if bytes := (nx + ny) * (bits.UintSize / 8); bytes >= poll.WorkThreshold {
			poll.Work(poller, bytes)
		}
		//ekuma:bounded-stdlib both operands <= arithLeafWords
		return new(big.Int).Mul(x, y)
	}
	z := mulAbs(poller, absOf(x), absOf(y))
	if x.Sign()*y.Sign() < 0 {
		z.Neg(z)
	}
	return z
}

// QuoRemBigInt returns the quotient truncated toward zero and the remainder of x / y as
// [big.Int.QuoRem] does, for y that is not zero. poller, which may be nil, is called between
// the steps of a long division and may stop it by panicking.
func QuoRemBigInt(poller poll.Poller, x, y *big.Int) (*big.Int, *big.Int) {
	if nx := len(x.Bits()); nx <= 2*arithLeafWords {
		if bytes := nx * (bits.UintSize / 8); bytes >= poll.WorkThreshold {
			poll.Work(poller, bytes)
		}
		//ekuma:bounded-stdlib dividend <= 2*arithLeafWords, larger divisors give a zero quotient
		return new(big.Int).QuoRem(x, y, new(big.Int))
	}
	callPoll(poller)
	q, r := quoRemAbs(poller, absOf(x), absOf(y), nil)
	if x.Sign()*y.Sign() < 0 {
		q.Neg(q)
	}
	if x.Sign() < 0 {
		r.Neg(r)
	}
	return q, r
}

// PowBitLen returns an estimate of the bit length of a to the power of n, for |a| > 1 and
// n ≥ 0, saturated at [math.MaxInt64]. It is exact when a is a power of two and the result
// fits in int64. poller, which may be nil, is called between the steps of a long check and
// may stop it by panicking.
func PowBitLen(poller poll.Poller, a *big.Int, n int64) int64 {
	l := int64(a.BitLen())
	if int64(trailingZeroBits(poller, a)) == l-1 {
		hi, lo := bits.Mul64(uint64(l-1), uint64(n))
		if hi != 0 || lo >= math.MaxInt64 {
			return math.MaxInt64
		}
		return int64(lo) + 1
	}
	// For products below 2^50, float64(n) is exact and the total error in float64(n)*lg is
	// below 1, so floor(float64(n)*lg) is between exact-2 and exact.
	w := a.Bits()
	k := max(0, len(w)-3)
	var top float64
	//ekuma:bounded-loop reads at most the top 3 words (k := max(0, len(w)-3))
	for i := len(w) - 1; i >= k; i-- {
		top = top*(1<<bits.UintSize) + float64(w[i])
	}
	lg := math.Log2(top) + float64(k*bits.UintSize)
	if p := math.Floor(float64(n) * lg); p >= 1<<63 {
		return math.MaxInt64
	} else {
		return int64(p)
	}
}

// LshBigInt sets z to x << n and returns z. The result must fit in memory.
func LshBigInt(poller poll.Poller, z, x *big.Int, n uint) *big.Int {
	words := x.Bits()
	offset, shift := n/bits.UintSize, n%bits.UintSize
	if total := uint(len(words)) + offset; total <= poll.Interval {
		if bytes := int(total) * (bits.UintSize / 8); bytes >= poll.WorkThreshold {
			poll.Work(poller, bytes)
		}
		//ekuma:bounded-chunk input words plus whole shift words <= poll.Interval, at most one carry word
		return z.Lsh(x, n)
	}
	if len(words) == 0 {
		return z.SetInt64(0)
	}
	callPoll(poller)
	negative := x.Sign() < 0
	out := poll.MakeSlice[big.Word](poller, int(offset+uint(len(words))+1))
	var carry big.Word
	var pacer poll.Pacer
	for i, w := range words {
		pacer.Step(poller)
		out[offset+uint(i)] = w<<shift | carry
		carry = w >> (bits.UintSize - shift)
	}
	pacer.Flush(poller)
	out[len(out)-1] = carry
	SetBitsBigInt(poller, z, out)
	if negative {
		z.Neg(z)
	}
	return z
}

// RshBigInt sets z to x >> n and returns z.
func RshBigInt(poller poll.Poller, z, x *big.Int, n uint) *big.Int {
	words := x.Bits()
	if len(words) <= poll.Interval {
		if bytes := len(words) * (bits.UintSize / 8); bytes >= poll.WorkThreshold {
			poll.Work(poller, bytes)
		}
		//ekuma:bounded-chunk input <= poll.Interval words
		return z.Rsh(x, n)
	}
	callPoll(poller)
	negative := x.Sign() < 0
	if n >= uint(x.BitLen()) {
		if negative {
			return z.SetInt64(-1)
		}
		return z.SetInt64(0)
	}
	offset, shift := n/bits.UintSize, n%bits.UintSize
	var pacer poll.Pacer
	var carry uint
	// Rounding a negative result down adds one to its magnitude if any
	// discarded bit is set.
	if negative {
		discarded := words[offset] << (bits.UintSize - shift)
		for _, w := range words[:offset] {
			pacer.Step(poller)
			discarded |= w
		}
		if discarded != 0 {
			carry = 1
		}
	}
	words = words[offset:]
	out := poll.MakeSlice[big.Word](poller, len(words)+1)
	for i, w := range words {
		pacer.Step(poller)
		v := w >> shift
		if i+1 < len(words) {
			v |= words[i+1] << (bits.UintSize - shift)
		}
		var sum uint
		sum, carry = bits.Add(uint(v), 0, carry)
		out[i] = big.Word(sum)
	}
	pacer.Flush(poller)
	out[len(words)] = big.Word(carry)
	SetBitsBigInt(poller, z, out)
	if negative {
		z.Neg(z)
	}
	return z
}

// ExpBigInt sets r, which is not a, to a to the power of the non-negative n. poller, which may be
// nil, is called between the steps of a long exponentiation and may stop it by panicking.
func ExpBigInt(poller poll.Poller, r, a *big.Int, n int64) {
	if k := trailingZeroBits(poller, a); a.BitLen() == int(k)+1 {
		// A power of two is a shift.
		//ekuma:bounded-narrow caller checks ExpBigIntBits <= MaxBigIntBits (<= math.MaxInt32)
		LshBigInt(poller, r, bigOne, k*uint(n))
		if a.Sign() < 0 && n&1 != 0 {
			r.Neg(r)
		}
		return
	}
	cur := big.NewInt(1)
	for i := bits.Len64(uint64(n)) - 1; i >= 0; i-- {
		if poller != nil {
			poller.Poll()
		}
		cur = MulBigInt(poller, cur, cur)
		if n>>i&1 != 0 {
			cur = MulBigInt(poller, cur, a)
		}
	}
	neg := cur.Sign() < 0
	//ekuma:bounded-stdlib cur.Bits() is already normalized so nat.norm is O(1)
	r.SetBits(cur.Bits())
	if neg {
		r.Neg(r)
	}
}

// trailingZeroBits returns the number of consecutive least significant zero bits of x.
func trailingZeroBits(poller poll.Poller, x *big.Int) uint {
	words := x.Bits()
	var pacer poll.Pacer
	for i, w := range words {
		pacer.Step(poller)
		if w != 0 {
			pacer.Flush(poller)
			return uint(i)*bits.UintSize + uint(bits.TrailingZeros(uint(w)))
		}
	}
	pacer.Flush(poller)
	return 0
}

// cmpAbs compares |x| and |y|, polling for large operands.
func cmpAbs(poller poll.Poller, x, y *big.Int) int {
	xw, yw := x.Bits(), y.Bits()
	if len(xw) != len(yw) {
		if len(xw) < len(yw) {
			return -1
		}
		return 1
	}
	if len(xw) <= arithLeafWords {
		if bytes := len(xw) * (bits.UintSize / 8); bytes >= poll.WorkThreshold {
			poll.Work(poller, bytes)
		}
		//ekuma:bounded-stdlib both operands <= arithLeafWords
		return x.CmpAbs(y)
	}
	var pacer poll.Pacer
	for i, w := range slices.Backward(xw) {
		pacer.Step(poller)
		if w != yw[i] {
			pacer.Flush(poller)
			if w < yw[i] {
				return -1
			}
			return 1
		}
	}
	pacer.Flush(poller)
	return 0
}

// cmpBigInt compares x and y, polling for large operands.
func cmpBigInt(poller poll.Poller, x, y *big.Int) int {
	sx, sy := x.Sign(), y.Sign()
	if sx != sy {
		if sx < sy {
			return -1
		}
		return 1
	}
	if sx == 0 {
		return 0
	}
	c := cmpAbs(poller, x, y)
	if sx < 0 {
		return -c
	}
	return c
}

// setBigInt sets dst to src and returns dst, polling for large operands.
func setBigInt(poller poll.Poller, dst, src *big.Int) *big.Int {
	if dst == src {
		return dst
	}
	sw := src.Bits()
	if len(sw) <= arithLeafWords {
		if bytes := len(sw) * (bits.UintSize / 8); bytes >= poll.WorkThreshold {
			poll.Work(poller, bytes)
		}
		return dst.Set(src)
	}
	neg := src.Sign() < 0
	out := poll.MakeSlice[big.Word](poller, len(sw))
	poll.Copy(poller, out, sw)
	//ekuma:bounded-stdlib out is copied from normalized src.Bits() so nat.norm is O(1)
	dst.SetBits(out)
	if neg {
		dst.Neg(dst)
	}
	return dst
}

// addAbsWords returns xw + yw as a normalized little-endian word slice.
func addAbsWords(poller poll.Poller, xw, yw []big.Word) []big.Word {
	if len(xw) < len(yw) {
		xw, yw = yw, xw
	}
	out := poll.MakeSlice[big.Word](poller, len(xw)+1)
	var carry uint
	var pacer poll.Pacer
	for i := range len(xw) {
		pacer.Step(poller)
		var yv uint
		if i < len(yw) {
			yv = uint(yw[i])
		}
		var sum uint
		sum, carry = bits.Add(uint(xw[i]), yv, carry)
		out[i] = big.Word(sum)
	}
	pacer.Flush(poller)
	if carry != 0 {
		out[len(xw)] = big.Word(carry)
		return out
	}
	return out[:len(xw)]
}

// subAbsWords returns xw - yw as a normalized little-endian word slice, for xw >= yw.
func subAbsWords(poller poll.Poller, xw, yw []big.Word) []big.Word {
	out := poll.MakeSlice[big.Word](poller, len(xw))
	var borrow uint
	var n int
	var pacer poll.Pacer
	for i := range len(xw) {
		pacer.Step(poller)
		var yv uint
		if i < len(yw) {
			yv = uint(yw[i])
		}
		var diff uint
		diff, borrow = bits.Sub(uint(xw[i]), yv, borrow)
		out[i] = big.Word(diff)
		if diff != 0 {
			n = i + 1
		}
	}
	pacer.Flush(poller)
	return out[:n]
}

// addSigned sets z to x + sign(ySign)*|y| and returns z, polling for large operands.
func addSigned(poller poll.Poller, z, x, y *big.Int, ySign int) *big.Int {
	sx := x.Sign()
	if sx == 0 {
		setBigInt(poller, z, y)
		if ySign != y.Sign() {
			z.Neg(z)
		}
		return z
	}
	if ySign == 0 {
		return setBigInt(poller, z, x)
	}
	if sx == ySign {
		words := addAbsWords(poller, x.Bits(), y.Bits())
		//ekuma:bounded-stdlib addAbsWords returns a normalized word slice so nat.norm is O(1)
		z.SetBits(words)
		if sx < 0 {
			z.Neg(z)
		}
		return z
	}
	c := cmpAbs(poller, x, y)
	if c == 0 {
		return z.SetInt64(0)
	}
	if c > 0 {
		words := subAbsWords(poller, x.Bits(), y.Bits())
		//ekuma:bounded-stdlib subAbsWords returns a normalized word slice so nat.norm is O(1)
		z.SetBits(words)
		if sx < 0 {
			z.Neg(z)
		}
		return z
	}
	words := subAbsWords(poller, y.Bits(), x.Bits())
	//ekuma:bounded-stdlib subAbsWords returns a normalized word slice so nat.norm is O(1)
	z.SetBits(words)
	if ySign < 0 {
		z.Neg(z)
	}
	return z
}

// addBigInt sets z to x + y and returns z, polling for large operands.
func addBigInt(poller poll.Poller, z, x, y *big.Int) *big.Int {
	if n := max(len(x.Bits()), len(y.Bits())); n <= arithLeafWords {
		if bytes := n * (bits.UintSize / 8); bytes >= poll.WorkThreshold {
			poll.Work(poller, bytes)
		}
		return z.Add(x, y)
	}
	return addSigned(poller, z, x, y, y.Sign())
}

// subBigInt sets z to x - y and returns z, polling for large operands.
func subBigInt(poller poll.Poller, z, x, y *big.Int) *big.Int {
	if n := max(len(x.Bits()), len(y.Bits())); n <= arithLeafWords {
		if bytes := n * (bits.UintSize / 8); bytes >= poll.WorkThreshold {
			poll.Work(poller, bytes)
		}
		return z.Sub(x, y)
	}
	return addSigned(poller, z, x, y, -y.Sign())
}

// trimZeroWords strips trailing zero words from words, polling poller for long runs of zeros.
func trimZeroWords(poller poll.Poller, words []big.Word) []big.Word {
	i := len(words)
	var pacer poll.Pacer
	for i > 0 && words[i-1] == 0 {
		pacer.Step(poller)
		i--
	}
	pacer.Flush(poller)
	return words[:i]
}

// SetBitsBigInt sets z to the non-negative integer of words, trimming trailing zero words with polling.
func SetBitsBigInt(poller poll.Poller, z *big.Int, words []big.Word) *big.Int {
	//ekuma:bounded-stdlib trailing zero words trimmed by trimZeroWords so nat.norm is O(1)
	return z.SetBits(trimZeroWords(poller, words))
}

// absOf returns the absolute value of x, which shares the magnitude of x.
func absOf(x *big.Int) *big.Int {
	//ekuma:bounded-stdlib x.Bits() is already normalized so nat.norm is O(1)
	return new(big.Int).SetBits(x.Bits())
}

// lowWords returns the integer of the n lowest words of the non-negative x, which shares them.
func lowWords(poller poll.Poller, x *big.Int, n int) *big.Int {
	w := x.Bits()
	return SetBitsBigInt(poller, new(big.Int), w[:min(n, len(w))])
}

// highWords returns the integer of the words of the non-negative x above the n lowest ones,
// which shares them.
func highWords(x *big.Int, n int) *big.Int {
	w := x.Bits()
	//ekuma:bounded-stdlib suffix of normalized x.Bits() has non-zero top word so nat.norm is O(1)
	return new(big.Int).SetBits(w[min(n, len(w)):])
}

// mulAbs returns x × y for the non-negative x and y. The steps of math/big that it takes
// multiply integers of at most arithLeafWords words.
//
//ekuma:bounded-recursion divide-and-conquer Karatsuba halving operand length (O(log N) <= 32)
func mulAbs(poller poll.Poller, x, y *big.Int) *big.Int {
	nx, ny := len(x.Bits()), len(y.Bits())
	if nx < ny {
		x, y, nx, ny = y, x, ny, nx
	}
	if ny == 0 {
		return new(big.Int)
	}
	if nx <= arithLeafWords {
		//ekuma:bounded-stdlib larger operand <= arithLeafWords
		return new(big.Int).Mul(x, y)
	}
	if poller != nil {
		poller.Poll()
	}
	k := nx / 2
	x0, x1 := lowWords(poller, x, k), highWords(x, k)
	shift := uint(k * bits.UintSize)
	if ny <= k {
		// x1 y 2^shift + x0 y.
		z := mulAbs(poller, x1, y)
		LshBigInt(poller, z, z, shift)
		return addBigInt(poller, z, z, mulAbs(poller, x0, y))
	}
	// Karatsuba: z2 2^(2 shift) + (z1 - z2 - z0) 2^shift + z0.
	y0, y1 := lowWords(poller, y, k), highWords(y, k)
	z0 := mulAbs(poller, x0, y0)
	z2 := mulAbs(poller, x1, y1)
	z1 := mulAbs(poller, addBigInt(poller, new(big.Int), x0, x1), addBigInt(poller, new(big.Int), y0, y1))
	subBigInt(poller, z1, z1, z0)
	subBigInt(poller, z1, z1, z2)
	LshBigInt(poller, z2, z2, 2*shift)
	LshBigInt(poller, z1, z1, shift)
	addBigInt(poller, z2, z2, z1)
	return addBigInt(poller, z2, z2, z0)
}

var bigOne = big.NewInt(1)

// pow2 returns 2 to the power of n.
func pow2(poller poll.Poller, n uint) *big.Int {
	return LshBigInt(poller, new(big.Int), bigOne, n)
}

// reciprocal returns ⌊2^(2m) / y⌋ for the positive y of m bits.
func reciprocal(poller poll.Poller, y *big.Int) *big.Int {
	m := y.BitLen()
	r := approxReciprocal(poller, y)
	t := subBigInt(poller, new(big.Int), pow2(poller, 2*uint(m)), mulAbs(poller, y, r))
	for t.Sign() < 0 {
		callPoll(poller)
		subBigInt(poller, r, r, bigOne)
		addBigInt(poller, t, t, y)
	}
	for cmpBigInt(poller, t, y) >= 0 {
		callPoll(poller)
		addBigInt(poller, r, r, bigOne)
		subBigInt(poller, t, t, y)
	}
	return r
}

// approxReciprocal returns ⌊2^(2m) / y⌋ give or take a few units for the positive y of m bits.
//
//ekuma:bounded-recursion divide-and-conquer reciprocal halving precision (O(log N) <= 32)
func approxReciprocal(poller poll.Poller, y *big.Int) *big.Int {
	m := y.BitLen()
	if len(y.Bits()) <= arithLeafWords {
		//ekuma:bounded-stdlib divisor <= arithLeafWords and dividend <= 2*arithLeafWords+1 words
		return new(big.Int).Quo(pow2(poller, 2*uint(m)), y)
	}
	if poller != nil {
		poller.Poll()
	}
	// Let R = 2^(2m)/y. Inductively the recursive result is within 2 of the
	// exact reciprocal at h bits. Dropping the low bits of y costs less than
	// 4 more units there, since the top h bits are at least 2^(h-1).
	// Thus |r-R| < 6*2^(m-h) after scaling. The exact Newton step misses R
	// by (r-R)^2/R < 36/128 since 2h-m >= 7 for either parity of m.
	h := m/2 + 4
	r := approxReciprocal(poller, RshBigInt(poller, new(big.Int), y, uint(m-h)))
	LshBigInt(poller, r, r, uint(m-h))
	e := subBigInt(poller, new(big.Int), pow2(poller, 2*uint(m)), mulAbs(poller, y, r))
	// Since |e| < 6*2^(2m-h) and r < 3*2^m, truncating r and e changes
	// r*e/2^(2m) by less than 6/32 + 3/16. Even after rounding down
	// the correction, the total error stays below 2.
	sr, se := uint(h-5), uint(m-4)
	d := MulBigInt(poller, RshBigInt(poller, new(big.Int), r, sr), RshBigInt(poller, e, e, se))
	return addBigInt(poller, r, r, RshBigInt(poller, d, d, 2*uint(m)-sr-se))
}

// quoRemAbs returns the quotient and the remainder of x / y for the non-negative x and the
// positive y. recip is reciprocal(y), or nil for quoRemAbs to compute it when it needs it. It
// divides in the base 2^c by digits of c bits, so that a step of math/big
// divides an integer of about twice the size of y, or at most twice arithLeafWords words.
func quoRemAbs(poller poll.Poller, x, y, recip *big.Int) (*big.Int, *big.Int) {
	if cmpAbs(poller, x, y) < 0 {
		return new(big.Int), setBigInt(poller, new(big.Int), x)
	}
	// The digits are whole words, and a digit with a remainder below y is below y 2^c.
	nw := max(len(y.Bits())-1, arithLeafWords)
	m := y.BitLen()
	if len(y.Bits()) <= arithLeafWords {
		recip = nil
	} else if recip == nil {
		recip = reciprocal(poller, y)
	}
	xw := x.Bits()
	qw := poll.MakeSlice[big.Word](poller, len(xw))
	r := new(big.Int)
	c := uint(nw * bits.UintSize)
	for hi := len(xw); hi > 0; {
		if poller != nil {
			poller.Poll()
		}
		lo := max(hi-nw, 0)
		if hi-lo < nw {
			// The bottom digit is narrower.
			LshBigInt(poller, r, r, uint((hi-lo)*bits.UintSize))
		} else {
			LshBigInt(poller, r, r, c)
		}
		//ekuma:bounded-alloc loop calls poller.Poll() unconditionally every iteration
		addBigInt(poller, r, r, SetBitsBigInt(poller, new(big.Int), xw[lo:hi]))
		var q *big.Int
		if recip == nil {
			//ekuma:bounded-stdlib divisor <= arithLeafWords and dividend combines a smaller remainder and at most arithLeafWords words
			//ekuma:bounded-alloc loop calls poller.Poll() unconditionally every iteration
			q, r = new(big.Int).QuoRem(r, y, new(big.Int))
		} else {
			q, r = quoRemRecip(poller, r, y, recip, m)
		}
		poll.Copy(poller, qw[lo:hi], q.Bits())
		hi = lo
	}
	return SetBitsBigInt(poller, new(big.Int), qw), r
}

// quoRemRecip returns the quotient and the remainder of n / y for the non-negative n below
// 2^(2m), where m is the number of bits of y and recip is ⌊2^(2m) / y⌋.
func quoRemRecip(poller poll.Poller, n, y, recip *big.Int, m int) (*big.Int, *big.Int) {
	// The low m-1 bits of n change the estimate by less than a unit.
	q := mulAbs(poller, RshBigInt(poller, new(big.Int), n, uint(m-1)), recip)
	RshBigInt(poller, q, q, uint(m+1))
	r := subBigInt(poller, new(big.Int), n, mulAbs(poller, q, y))
	//ekuma:bounded-loop adjusts reciprocal quotient estimate whose error is at most 2 units
	for r.Sign() < 0 {
		subBigInt(poller, q, q, bigOne)
		addBigInt(poller, r, r, y)
	}
	//ekuma:bounded-loop adjusts reciprocal quotient estimate whose error is at most 2 units
	for cmpBigInt(poller, r, y) >= 0 {
		addBigInt(poller, q, q, bigOne)
		subBigInt(poller, r, r, y)
	}
	return q, r
}
