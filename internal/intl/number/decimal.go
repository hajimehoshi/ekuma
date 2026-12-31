// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package number implements the locale-independent and locale-dependent number formatting of
// ECMA-402: the Intl mathematical values, their rounding, and the parts that Intl.NumberFormat
// formats them into.
package number

import (
	"math"
	"math/big"
	"math/bits"
	"strconv"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	"github.com/hajimehoshi/ekuma/internal/xstrings"
)

// Decimal is an Intl mathematical value: a decimal number, negative zero, an infinity or
// not-a-number.
type Decimal struct {
	nan bool
	inf bool
	neg bool
	// digits are the decimal digits of the coefficient without leading or trailing zeros. They
	// are empty for zero.
	digits wtf8.BackedString
	// exp is the power of ten that the coefficient is multiplied by.
	exp int
}

// nan returns not-a-number.
func nan() Decimal {
	return Decimal{
		nan: true,
	}
}

// inf returns positive infinity, or negative infinity when neg is true.
func inf(neg bool) Decimal {
	return Decimal{
		inf: true,
		neg: neg,
	}
}

// IsNaN reports whether d is not-a-number.
func (d Decimal) IsNaN() bool {
	return d.nan
}

// IsInf reports whether d is an infinity.
func (d Decimal) IsInf() bool {
	return d.inf
}

// isZero reports whether d is zero or negative zero.
func (d Decimal) isZero() bool {
	return !d.nan && !d.inf && d.digits.Str == ""
}

// newDecimal returns the value of the digits in text, which may have leading and trailing zeros,
// times ten to the power of exp.
func newDecimal(poller poll.Poller, neg bool, text wtf8.BackedString, exp int) Decimal {
	s := trimLeftZeros(poller, text.Str)
	n := len(s)
	s = trimRightZeros(poller, s)
	exp += n - len(s)
	if s == "" {
		exp = 0
	}
	return Decimal{
		neg:    neg,
		digits: text.Sub(poller, s),
		exp:    exp,
	}
}

// FromFloat returns the Intl mathematical value of the Number f.
func FromFloat(f float64) Decimal {
	switch {
	case math.IsNaN(f):
		return nan()
	case math.IsInf(f, 0):
		return inf(f < 0)
	case f == 0:
		return Decimal{
			neg: math.Signbit(f),
		}
	}
	s := strconv.FormatFloat(math.Abs(f), 'e', -1, 64)
	mant, e, _ := strings.Cut(s, "e")
	exp, _ := strconv.Atoi(e)
	//ekuma:bounded-stdlib mant is from strconv.FormatFloat (<= 24 bytes)
	whole, frac, _ := strings.Cut(mant, ".")
	//ekuma:bounded-alloc float64 decimal significand (<= 17 digits)
	return newDecimal(poll.Bounded, f < 0, wtf8.NewBackedString(poll.Bounded, whole+frac, len(s)), exp-len(frac))
}

// FromInteger returns the decimal value of the base-10 integer string s, which may start
// with a minus sign, calling poller periodically for long inputs.
func FromInteger(poller poll.Poller, s string) Decimal {
	return FromIntegerBacked(poller, wtf8.OwnedBackedString(s))
}

// FromIntegerBacked is [FromInteger] for a string with an explicit backing buffer size.
func FromIntegerBacked(poller poll.Poller, s wtf8.BackedString) Decimal {
	neg := strings.HasPrefix(s.Str, "-")
	return newDecimal(poller, neg, s.Sub(poller, strings.TrimPrefix(s.Str, "-")), 0)
}

// scanStep is the number of bytes scanned between two calls of a poll function.
const scanStep = 1 << 16

func callPoll(poller poll.Poller) {
	if poller != nil {
		poller.Poll()
	}
}

func skipDecimalDigits(poller poll.Poller, s string, i int) int {
	start := i
	var polled bool
	for {
		end := i + min(scanStep, len(s)-i)
		for i < end && '0' <= s[i] && s[i] <= '9' {
			i++
		}
		if i < end || i == len(s) {
			if !polled && i-start >= poll.WorkThreshold {
				poll.Work(poller, i-start)
			}
			return i
		}
		callPoll(poller)
		polled = true
	}
}

func skipRadixDigits(poller poll.Poller, s string, i, radix int) int {
	start := i
	var polled bool
	for {
		end := i + min(scanStep, len(s)-i)
		for i < end && numconv.DigitValue(s[i]) < radix {
			i++
		}
		if i < end || i == len(s) {
			if !polled && i-start >= poll.WorkThreshold {
				poll.Work(poller, i-start)
			}
			return i
		}
		callPoll(poller)
		polled = true
	}
}

func trimLeftZeros(poller poll.Poller, s string) string {
	var i int
	var polled bool
	for {
		end := i + min(scanStep, len(s)-i)
		for i < end && s[i] == '0' {
			i++
		}
		if i < end || i == len(s) {
			if !polled && i >= poll.WorkThreshold {
				poll.Work(poller, i)
			}
			return s[i:]
		}
		callPoll(poller)
		polled = true
	}
}

func trimRightZeros(poller poll.Poller, s string) string {
	i := len(s)
	var polled bool
	for {
		start := max(0, i-scanStep)
		//ekuma:bounded-loop inner loop scans at most scanStep bytes per poll in outer loop
		for i > start && s[i-1] == '0' {
			i--
		}
		if i > start || i == 0 {
			if !polled && len(s)-i >= poll.WorkThreshold {
				poll.Work(poller, len(s)-i)
			}
			return s[:i]
		}
		callPoll(poller)
		polled = true
	}
}

func trimWhiteSpace(poller poll.Poller, s wtf8.String, start, end bool) wtf8.String {
	return xstrings.TrimWhiteSpace(poller, s, start, end)
}

// Parse returns the Intl mathematical value of the String s as ToIntlMathematicalValue
// converts it: the exact value of a StringNumericLiteral, not-a-number for any other string,
// and an infinity or zero for a value that rounds to one as a Number. poller, which may be nil,
// is called now and then during a long string, and may stop it by panicking.
func Parse(poller poll.Poller, s string) Decimal {
	return ParseBacked(poller, wtf8.OwnedBackedString(s))
}

// ParseBacked is Parse for a string with an explicit backing buffer size.
func ParseBacked(poller poll.Poller, text wtf8.BackedString) Decimal {
	s := text.Str
	//ekuma:bounded-wtf8 valid UTF-8 input or ASCII decimal digits
	t := string(trimWhiteSpace(poller, wtf8.String(s), true, true))
	if t == "" {
		return Decimal{}
	}
	if len(t) > 2 && t[0] == '0' {
		radix := 0
		switch t[1] {
		case 'x', 'X':
			radix = 16
		case 'o', 'O':
			radix = 8
		case 'b', 'B':
			radix = 2
		}
		if radix != 0 {
			if skipRadixDigits(poller, t, 2, radix) != len(t) {
				return nan()
			}
			// A value of more bits than this is beyond the largest finite Number.
			const maxBits = 1100
			digits := trimLeftZeros(poller, t[2:])
			if len(digits)-1 > maxBits/bits.Len(uint(radix-1)) {
				return inf(false)
			}
			//ekuma:bounded-stdlib SetString bounded to maxBits = 1100 bits
			//ekuma:bounded-alloc digits bounded to maxBits = 1100 bits
			i, ok := new(big.Int).SetString("0"+digits, radix)
			if !ok {
				return nan()
			}
			return roundedToNumber(poller, FromInteger(poller, i.String()), s)
		}
	}
	neg := false
	u := t
	switch u[0] {
	case '+':
		u = u[1:]
	case '-':
		neg = true
		u = u[1:]
	}
	if u == "Infinity" {
		return inf(neg)
	}
	d, ok := parseDecimal(poller, text, u)
	if !ok {
		return nan()
	}
	d.neg = neg
	return roundedToNumber(poller, d, s)
}

// parseExponent parses an unsigned ASCII digit sequence s with sign neg into an int64
// exponent, clamping magnitudes above 10^16.
func parseExponent(poller poll.Poller, s string, neg bool) int64 {
	const (
		maxExpDigits = 16
		maxExp       = int64(1e16)
	)
	e := trimLeftZeros(poller, s)
	var exp int64
	if len(e) > maxExpDigits {
		exp = maxExp
	} else {
		for i := 0; i < len(e); i++ {
			exp = exp*10 + int64(e[i]-'0')
		}
	}
	if neg {
		return -exp
	}
	return exp
}

// decimalFromAdjusted returns the Decimal for non-empty normalized digits with exponent
// exp+adj, returning inf or zero when the magnitude is outside the range of finite Numbers.
func decimalFromAdjusted(digits wtf8.BackedString, exp, adj int64) Decimal {
	finalExp := exp + adj
	mag := int64(len(digits.Str)-1) + finalExp
	if mag > 400 {
		return inf(false)
	}
	if mag < -400 {
		return Decimal{}
	}
	return Decimal{
		digits: digits,
		//ekuma:bounded-narrow bounded decimal exponent range
		exp: int(finalExp),
	}
}

// parseDecimal parses s, a slice of text.Str, as StrUnsignedDecimalLiteral other than Infinity.
func parseDecimal(poller poll.Poller, text wtf8.BackedString, s string) (Decimal, bool) {
	i := skipDecimalDigits(poller, s, 0)
	whole := s[:i]
	var frac string
	if i < len(s) && s[i] == '.' {
		i++
		start := i
		i = skipDecimalDigits(poller, s, i)
		frac = s[start:i]
	}
	if whole == "" && frac == "" {
		return Decimal{}, false
	}
	var exp int64
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		expNeg := false
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			expNeg = s[i] == '-'
			i++
		}
		start := i
		i = skipDecimalDigits(poller, s, i)
		if i == start {
			return Decimal{}, false
		}
		exp = parseExponent(poller, s[start:i], expNeg)
	}
	if i != len(s) {
		return Decimal{}, false
	}
	w := trimLeftZeros(poller, whole)
	if w == "" {
		f := trimLeftZeros(poller, frac)
		if f == "" {
			return Decimal{}, true
		}
		digits := trimRightZeros(poller, f)
		adj := int64(len(f)-len(digits)) - int64(len(frac))
		return decimalFromAdjusted(text.Sub(poller, digits), exp, adj), true
	}
	f := trimRightZeros(poller, frac)
	if f == "" {
		digits := trimRightZeros(poller, w)
		adj := int64(len(w) - len(digits))
		return decimalFromAdjusted(text.Sub(poller, digits), exp, adj), true
	}
	// Check the magnitude before concatenating w and f so out-of-range inputs avoid allocating.
	mag := int64(len(w)-1) + exp
	if mag > 400 {
		return inf(false), true
	}
	if mag < -400 {
		return Decimal{}, true
	}
	if n := len(w) + len(f); n > poll.Chunk {
		if poller != nil {
			poller.Poll()
		}
		var b poll.StringBuilder
		b.Grow(poller, min(n, scanStep))
		b.WriteString(poller, w)
		b.WriteString(poller, f)
		return decimalFromAdjusted(wtf8.FromStringBuilder(poller, &b), exp, -int64(len(f))), true
	} else {
		poll.BeforeAllocBytes(poller, int64(n))
	}
	//ekuma:bounded-alloc len(w)+len(f) <= poll.Chunk and pre-charged with poll.BeforeAllocBytes
	return decimalFromAdjusted(wtf8.OwnedBackedString(w+f), exp, -int64(len(f))), true
}

// roundedToNumber returns d, or the infinity or zero that d rounds to as a Number. s is the
// string that d was parsed from.
func roundedToNumber(poller poll.Poller, d Decimal, s string) Decimal {
	if d.digits.Str == "" {
		return d
	}
	// The magnitude decides the cases far from the range of Numbers without parsing s.
	switch mag := d.magnitude(); {
	case mag > 400:
		return inf(d.neg)
	case mag < -400:
		return Decimal{
			neg: d.neg,
		}
	}
	//ekuma:bounded-wtf8 validated ASCII numeric string
	f := numconv.StringToNumber(poller, wtf8.String(s))
	switch {
	case math.IsInf(f, 0):
		return inf(d.neg)
	case f == 0:
		return Decimal{
			neg: d.neg,
		}
	}
	return d
}

// magnitude returns the power of ten of the most significant digit of d, which is finite
// and not zero.
func (d Decimal) magnitude() int {
	return len(d.digits.Str) - 1 + d.exp
}

// abs returns the absolute value of d.
func (d Decimal) abs() Decimal {
	d.neg = false
	return d
}

// scale returns d times ten to the power of n, for d that is finite.
func (d Decimal) scale(n int) Decimal {
	if d.digits.Str != "" {
		d.exp += n
	}
	return d
}

// String returns d as a decimal string without an exponent, for d that is finite.
func (d Decimal) String() string {
	if d.neg {
		//ekuma:bounded-alloc Go fmt.Stringer helper used only for small decimals and tests
		return "-" + d.plain()
	}
	return d.plain()
}

// plain returns the absolute value of the finite d as a decimal string without an exponent.
func (d Decimal) plain() string {
	if d.digits.Str == "" {
		return "0"
	}
	if d.exp >= 0 {
		//ekuma:bounded-stdlib called only for small compact/plural decimals
		//ekuma:bounded-alloc called only for small compact/plural decimals
		return d.digits.Str + strings.Repeat("0", d.exp)
	}
	n := len(d.digits.Str) + d.exp
	if n > 0 {
		//ekuma:bounded-alloc called only for small compact/plural decimals
		return d.digits.Str[:n] + "." + d.digits.Str[n:]
	}
	//ekuma:bounded-stdlib called only for small compact/plural decimals
	//ekuma:bounded-alloc called only for small compact/plural decimals
	return "0." + strings.Repeat("0", -n) + d.digits.Str
}

// unsignedRoundingMode is an unsigned rounding mode of ECMA-402.
type unsignedRoundingMode int

const (
	roundZero unsignedRoundingMode = iota
	roundInfinity
	roundHalfZero
	roundHalfInfinity
	roundHalfEven
)

// unsignedRoundingModeOf implements GetUnsignedRoundingMode.
func unsignedRoundingModeOf(mode string, neg bool) unsignedRoundingMode {
	switch mode {
	case "ceil":
		if neg {
			return roundZero
		}
		return roundInfinity
	case "floor":
		if neg {
			return roundInfinity
		}
		return roundZero
	case "expand":
		return roundInfinity
	case "trunc":
		return roundZero
	case "halfCeil":
		if neg {
			return roundHalfZero
		}
		return roundHalfInfinity
	case "halfFloor":
		if neg {
			return roundHalfInfinity
		}
		return roundHalfZero
	case "halfTrunc":
		return roundHalfZero
	case "halfEven":
		return roundHalfEven
	}
	return roundHalfInfinity
}

func concatZeros(poller poll.Poller, prefix wtf8.BackedString, zeros int) wtf8.BackedString {
	if zeros <= 0 {
		return prefix
	}
	if poller == nil || len(prefix.Str)+zeros <= scanStep {
		poll.BeforeAllocBytes(poller, int64(len(prefix.Str)+zeros))
		//ekuma:bounded-stdlib small fast path (<= scanStep) or Grow capped to scanStep
		//ekuma:bounded-alloc len(prefix.Str)+zeros <= scanStep (or unpolled) and pre-charged with poll.BeforeAllocBytes
		return wtf8.OwnedBackedString(prefix.Str + strings.Repeat("0", zeros))
	}
	const zeroChunk = "0000000000000000000000000000000000000000000000000000000000000000"
	var b poll.StringBuilder
	b.Grow(poller, min(len(prefix.Str)+zeros, scanStep))
	b.WriteString(poller, prefix.Str)
	var written int
	for zeros > 0 {
		if written >= scanStep {
			written = 0
			poller.Poll()
		}
		k := min(zeros, len(zeroChunk))
		b.WriteString(poller, zeroChunk[:k])
		zeros -= k
		written += k
	}
	return wtf8.FromStringBuilder(poller, &b)
}

func concatWithDot(poller poll.Poller, a, b string) wtf8.BackedString {
	if poller == nil || len(a)+1+len(b) <= scanStep {
		poll.BeforeAllocBytes(poller, int64(len(a)+1+len(b)))
		//ekuma:bounded-alloc len(a)+1+len(b) <= scanStep (or unpolled) and pre-charged with poll.BeforeAllocBytes
		return wtf8.OwnedBackedString(a + "." + b)
	}
	var sb poll.StringBuilder
	sb.Grow(poller, min(len(a)+1+len(b), scanStep))
	sb.WriteString(poller, a)
	sb.AppendByte(poller, '.')
	sb.WriteString(poller, b)
	return wtf8.FromStringBuilder(poller, &sb)
}

func concatLeadingZeros(poller poll.Poller, prefix string, zeros int, suffix wtf8.BackedString) wtf8.BackedString {
	if zeros <= 0 {
		if prefix == "" {
			return suffix
		}
		if poller == nil || len(prefix)+len(suffix.Str) <= scanStep {
			poll.BeforeAllocBytes(poller, int64(len(prefix)+len(suffix.Str)))
			//ekuma:bounded-alloc len(prefix)+len(suffix.Str) <= scanStep (or unpolled) and pre-charged with poll.BeforeAllocBytes
			return wtf8.OwnedBackedString(prefix + suffix.Str)
		}
		var sb poll.StringBuilder
		sb.Grow(poller, min(len(prefix)+len(suffix.Str), scanStep))
		sb.WriteString(poller, prefix)
		sb.WriteString(poller, suffix.Str)
		return wtf8.FromStringBuilder(poller, &sb)
	}
	if poller == nil || len(prefix)+zeros+len(suffix.Str) <= scanStep {
		poll.BeforeAllocBytes(poller, int64(len(prefix)+zeros+len(suffix.Str)))
		//ekuma:bounded-stdlib small fast path (<= scanStep) or Grow capped to scanStep
		//ekuma:bounded-alloc len(prefix)+zeros+len(suffix.Str) <= scanStep (or unpolled) and pre-charged with poll.BeforeAllocBytes
		return wtf8.OwnedBackedString(prefix + strings.Repeat("0", zeros) + suffix.Str)
	}
	const zeroChunk = "0000000000000000000000000000000000000000000000000000000000000000"
	var sb poll.StringBuilder
	sb.Grow(poller, min(len(prefix)+zeros+len(suffix.Str), scanStep))
	sb.WriteString(poller, prefix)
	var written int
	for zeros > 0 {
		if written >= scanStep {
			written = 0
			poller.Poll()
		}
		k := min(zeros, len(zeroChunk))
		sb.WriteString(poller, zeroChunk[:k])
		zeros -= k
		written += k
	}
	sb.WriteString(poller, suffix.Str)
	return wtf8.FromStringBuilder(poller, &sb)
}

// roundTo returns the non-negative finite x rounded to a multiple of inc times ten to the
// power of mag with the mode m, as the decimal digits of the coefficient of that multiple
// without leading zeros. inc is from 1 to 5000.
func roundTo(poller poll.Poller, x Decimal, mag int, inc int64, m unsignedRoundingMode) wtf8.BackedString {
	if x.digits.Str == "" {
		return wtf8.OwnedBackedString("0")
	}
	// x / 10^mag = n + f with the digits n of an integer and the digits f of a fraction below 1
	// without trailing zeros. lead is the number of the zeros between the point and f.
	var n wtf8.BackedString
	var f string
	var lead int
	switch e := x.exp - mag; {
	case e >= 0:
		n = concatZeros(poller, x.digits, e)
	case len(x.digits.Str)+e > 0:
		k := len(x.digits.Str) + e
		n, f = x.digits.Slice(poller, 0, k), x.digits.Str[k:]
	default:
		n, f = wtf8.OwnedBackedString("0"), x.digits.Str
		lead = -(len(x.digits.Str) + e)
	}
	var out wtf8.BackedString
	var rem int64
	if inc == 1 {
		out = n
	} else {
		out, rem = divSmall(poller, n.Str, inc)
	}
	if rem == 0 && f == "" {
		return out
	}
	up := false
	switch m {
	case roundZero:
	case roundInfinity:
		up = true
	default:
		// c is the sign of 2 × (rem + f) - inc, where f is below 1.
		var c int
		switch k := inc - 2*rem; {
		case f == "":
			c = -cmpInt(k, 0)
		case k <= 0:
			c = 1
		case k >= 2:
			c = -1
		case lead > 0 || f < "5":
			c = -1
		case f == "5":
			c = 0
		default:
			c = 1
		}
		switch {
		case c > 0:
			up = true
		case c == 0:
			switch m {
			case roundHalfInfinity:
				up = true
			case roundHalfEven:
				up = (out.Str[len(out.Str)-1]-'0')%2 == 1
			}
		}
	}
	if up {
		return wtf8.OwnedBackedString(addOne(poller, out.Str))
	}
	return out
}

func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// divSmall returns the quotient and the remainder of the non-negative integer of the decimal
// digits n divided by d, which is from 1 to 5000. The quotient has no leading zeros.
func divSmall(poller poll.Poller, n string, d int64) (wtf8.BackedString, int64) {
	if d == 1 {
		return wtf8.OwnedBackedString(n), 0
	}
	var q poll.StringBuilder
	q.Grow(poller, min(len(n), scanStep))
	var r int64
	var pacer poll.Pacer
	for i := 0; i < len(n); i++ {
		pacer.Step(poller)
		r = r*10 + int64(n[i]-'0')
		if q.Len() > 0 || r >= d {
			q.AppendByte(poller, byte('0'+r/d))
		}
		r %= d
	}
	pacer.Flush(poller)
	if q.Len() == 0 {
		return wtf8.OwnedBackedString("0"), r
	}
	return wtf8.FromStringBuilder(poller, &q), r
}

// mulSmall returns the decimal digits of the non-negative integer of the decimal digits n
// without leading zeros times m, which is from 1 to 5000.
func mulSmall(poller poll.Poller, n string, m int64) string {
	if m == 1 || n == "0" {
		return n
	}
	out := poll.MakeSlice[byte](poller, len(n)+4)
	var carry int64
	var pacer poll.Pacer
	for i := len(n) - 1; i >= 0; i-- {
		pacer.Step(poller)
		p := int64(n[i]-'0')*m + carry
		out[i+4] = byte('0' + p%10)
		carry = p / 10
	}
	pacer.Flush(poller)
	i := 4
	for carry > 0 {
		i--
		out[i] = byte('0' + carry%10)
		carry /= 10
	}
	poll.BeforeAllocBytes(poller, int64(len(out)-i))
	return string(out[i:])
}

// addOne returns the decimal digits of the non-negative integer of the decimal digits n plus
// one.
func addOne(poller poll.Poller, n string) string {
	b := poll.MakeSlice[byte](poller, len(n)+1)
	b[0] = '1'
	poll.CopyString(poller, b[1:], n)
	var pacer poll.Pacer
	for i := len(b) - 1; i >= 1; i-- {
		pacer.Step(poller)
		if b[i] != '9' {
			b[i]++
			pacer.Flush(poller)
			poll.BeforeAllocBytes(poller, int64(len(n)))
			return string(b[1:])
		}
		b[i] = '0'
	}
	pacer.Flush(poller)
	poll.BeforeAllocBytes(poller, int64(len(b)))
	return string(b)
}

// rawResult is the result of ToRawPrecision or ToRawFixed.
type rawResult struct {
	formattedString   wtf8.BackedString
	roundedNumber     Decimal
	integerDigits     int
	roundingMagnitude int
}

// toRawPrecision implements ToRawPrecision for the non-negative finite x.
func toRawPrecision(poller poll.Poller, x Decimal, minP, maxP int, m unsignedRoundingMode) rawResult {
	p := maxP
	var coefficient wtf8.BackedString
	var e int
	var final Decimal
	if x.digits.Str == "" {
		//ekuma:bounded-stdlib bounded by MaximumSignificantDigits (<= 21)
		coefficient = wtf8.OwnedBackedString(strings.Repeat("0", p))
	} else {
		e = x.magnitude()
		coefficient = roundTo(poller, x, e-p+1, 1, m)
		if len(coefficient.Str) > p {
			// The value rounded up to the next power of ten.
			e++
			coefficient = coefficient.Slice(poller, 0, p)
		}
		final = newDecimal(poller, false, coefficient, e-p+1)
	}
	var s wtf8.BackedString
	var intDigits int
	switch {
	case e >= p-1:
		s = concatZeros(poller, coefficient, e-p+1)
		intDigits = e + 1
	case e >= 0:
		s = concatWithDot(poller, coefficient.Str[:e+1], coefficient.Str[e+1:])
		intDigits = e + 1
	default:
		s = concatLeadingZeros(poller, "0.", -(e + 1), coefficient)
		intDigits = 1
	}
	if e < p-1 && maxP > minP {
		trimmed := s.Str
		cut := maxP - minP
		//ekuma:bounded-loop trims at most maxP - minP trailing zeros (<= 20 significant digits)
		for cut > 0 && trimmed[len(trimmed)-1] == '0' {
			trimmed = trimmed[:len(trimmed)-1]
			cut--
		}
		trimmed = strings.TrimSuffix(trimmed, ".")
		s = s.Sub(poller, trimmed)
	}
	return rawResult{
		formattedString:   s,
		roundedNumber:     final,
		integerDigits:     intDigits,
		roundingMagnitude: e - p + 1,
	}
}

// toRawFixed implements ToRawFixed for the non-negative finite x.
func toRawFixed(poller poll.Poller, x Decimal, minF, maxF, inc int, m unsignedRoundingMode) rawResult {
	f := maxF
	coefficient := roundTo(poller, x, -f, int64(inc), m)
	if inc != 1 {
		coefficient = wtf8.OwnedBackedString(mulSmall(poller, coefficient.Str, int64(inc)))
	}
	final := newDecimal(poller, false, coefficient, -f)
	s := coefficient
	var intDigits int
	if f != 0 {
		k := len(s.Str)
		if k <= f {
			s = concatLeadingZeros(poller, "", f+1-k, s)
			k = f + 1
		}
		a, b := s.Str[:k-f], s.Str[k-f:]
		s = concatWithDot(poller, a, b)
		intDigits = len(a)
	} else {
		intDigits = len(s.Str)
	}
	trimmed := s.Str
	cut := maxF - minF
	//ekuma:bounded-loop trims at most maxF - minF trailing zeros (<= 100 fraction digits)
	for cut > 0 && trimmed[len(trimmed)-1] == '0' {
		trimmed = trimmed[:len(trimmed)-1]
		cut--
	}
	trimmed = strings.TrimSuffix(trimmed, ".")
	return rawResult{
		formattedString:   s.Sub(poller, trimmed),
		roundedNumber:     final,
		integerDigits:     intDigits,
		roundingMagnitude: -f,
	}
}
