// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package numconv

import (
	"math"
	"math/bits"
)

// schubfachRop computes the round-to-odd of (cp * g) / 2^127 for cp < 2^60 and g = g1*2^64 + g0 < 2^126.
func schubfachRop(g1, g0, cp uint64) uint64 {
	x1, _ := bits.Mul64(g0, cp)
	y1, y0 := bits.Mul64(g1, cp)
	sum, carry := bits.Add64(y0, x1, 0)
	res := (y1 + carry) << 1
	if sum != 0 {
		res |= 1
	}
	return res
}

// schubfach computes the shortest decimal representation (d, e) of the finite positive float64 f
// such that d * 10^e rounds back to f under IEEE 754 round-to-nearest-even.
func schubfach(f float64) (d uint64, e int) {
	return schubfachBits(math.Float64bits(f))
}

// schubfachBits computes the shortest decimal representation (d, e) of the finite positive float64
// whose IEEE 754 bit pattern is u.
func schubfachBits(u uint64) (d uint64, e int) {
	mant := u & (1<<52 - 1)
	exp := int((u >> 52) & 0x7ff)

	var c uint64
	var q int
	if exp != 0 {
		c = mant | (1 << 52)
		q = exp - 1075
	} else {
		c = mant
		q = -1074
	}

	out := c & 1
	cb := c << 2
	cbr := cb + 2
	var cbl uint64
	var k int
	if mant != 0 || exp <= 1 {
		cbl = cb - 2
		k = (q * 315653) >> 20
	} else {
		cbl = cb - 1
		k = (q*315653 - 131008) >> 20
	}

	h := uint(q + ((-k * 1741647) >> 19) + 2)
	g := schubfachPow10[uint(k-schubfachKMin)]
	g1, g0 := g[0], g[1]

	vb := schubfachRop(g1, g0, cb<<h)
	vbl := schubfachRop(g1, g0, cbl<<h)
	vbr := schubfachRop(g1, g0, cbr<<h)

	s := vb >> 2
	if s >= 10 {
		sp := s / 10
		sp10 := sp * 10
		upin := vbl+out <= sp10<<2
		wpin := (sp10+10)<<2+out <= vbr
		if upin != wpin {
			if upin {
				d = sp
			} else {
				d = sp + 1
			}
			e = k + 1
			return stripTrailingZeros(d, e)
		}
	}

	t := s + 1
	uin := vbl+out <= s<<2
	win := t<<2+out <= vbr
	if uin != win {
		if uin {
			d = s
		} else {
			d = t
		}
	} else {
		cmp := int64(vb) - int64((s+t)<<1)
		if cmp < 0 || (cmp == 0 && s&1 == 0) {
			d = s
		} else {
			d = t
		}
	}
	e = k
	return stripTrailingZeros(d, e)
}

func stripTrailingZeros(d uint64, e int) (uint64, int) {
	if d%10 != 0 {
		return d, e
	}
	for d%100000000 == 0 {
		d /= 100000000
		e += 8
	}
	if d%10000 == 0 {
		d /= 10000
		e += 4
	}
	if d%100 == 0 {
		d /= 100
		e += 2
	}
	if d%10 == 0 {
		d /= 10
		e++
	}
	return d, e
}

// write4Digits writes the 4 decimal digits of v (0 <= v <= 9999) into buf[:4].
func write4Digits(buf []byte, v uint32) {
	_ = buf[3]
	v %= 10000
	hi := v / 100
	lo := v - hi*100
	buf[0], buf[1] = digitPairs[hi*2], digitPairs[hi*2+1]
	buf[2], buf[3] = digitPairs[lo*2], digitPairs[lo*2+1]
}

// formatDigitsU64 writes the decimal digits of d right-aligned into buf and returns the start index.
func formatDigitsU64(buf *[20]byte, d uint64) int {
	if d < 100 {
		if d < 10 {
			buf[19] = byte('0' + d)
			return 19
		}
		p := d * 2
		buf[18] = digitPairs[p]
		buf[19] = digitPairs[p+1]
		return 18
	}
	pos := 20
	if d >= 100000000 {
		q := d / 100000000
		rem := uint32(d - q*100000000)
		d = q
		hi := rem / 10000
		lo := rem - hi*10000
		write4Digits(buf[12:16], hi)
		write4Digits(buf[16:20], lo)
		pos = 12
		if d >= 100000000 {
			q = d / 100000000
			rem = uint32(d - q*100000000)
			d = q
			hi = rem / 10000
			lo = rem - hi*10000
			write4Digits(buf[4:8], hi)
			write4Digits(buf[8:12], lo)
			pos = 4
		}
	}
	v := uint32(d)
	if v >= 10000 {
		hi := v / 10000
		lo := v - hi*10000
		pos -= 4
		write4Digits(buf[pos:pos+4], lo)
		v = hi
	}
	if v >= 100 {
		hi := v / 100
		lo := v - hi*100
		pos -= 2
		b := buf[pos : pos+2]
		b[0], b[1] = digitPairs[lo*2], digitPairs[lo*2+1]
		v = hi
	}
	if v >= 10 {
		pos -= 2
		b := buf[pos : pos+2]
		b[0], b[1] = digitPairs[v*2], digitPairs[v*2+1]
	} else {
		pos--
		buf[pos] = byte('0' + v)
	}
	return pos
}

// FormatNumber writes the ECMAScript Number::toString (radix 10) representation of n into dst
// starting at index 0, without writing past the returned length.
func FormatNumber(dst *[32]byte, n float64) int {
	u := math.Float64bits(n)
	if (u>>52)&0x7ff == 0x7ff {
		if u&(1<<52-1) != 0 {
			copy(dst[:3], "NaN")
			return 3
		}
		if u>>63 != 0 {
			copy(dst[:9], "-Infinity")
			return 9
		}
		copy(dst[:8], "Infinity")
		return 8
	}
	if u&^(uint64(1)<<63) == 0 {
		dst[0] = '0'
		return 1
	}
	out := 0
	if u>>63 != 0 {
		dst[0] = '-'
		out = 1
		u &^= 1 << 63
	}
	d, e := schubfachBits(u)
	if d < 100 && e == -1 {
		if d < 10 {
			dst[out] = '0'
			dst[out+1] = '.'
			dst[out+2] = byte('0' + d)
		} else {
			p := d * 2
			dst[out] = digitPairs[p]
			dst[out+1] = '.'
			dst[out+2] = digitPairs[p+1]
		}
		return out + 3
	}
	var buf [20]byte
	start := formatDigitsU64(&buf, d)
	digits := buf[start:]
	k := 20 - start
	pos := e + k
	switch {
	case 0 < pos && pos < k:
		if pos == 1 {
			dst[out] = digits[0]
		} else {
			copy(dst[out:], digits[:pos])
		}
		dst[out+pos] = '.'
		if k-pos == 1 {
			dst[out+pos+1] = digits[pos]
		} else {
			copy(dst[out+pos+1:], digits[pos:])
		}
		return out + k + 1
	case k <= pos && pos <= 21:
		copy(dst[out:], digits)
		if pos > k {
			copy(dst[out+k:], "000000000000000000000"[:pos-k])
		}
		return out + pos
	case -6 < pos && pos <= 0:
		lead := 2 - pos
		copy(dst[out:], "0.0000000"[:lead])
		copy(dst[out+lead:], digits)
		return out + lead + k
	default:
		dst[out] = digits[0]
		out++
		if k > 1 {
			dst[out] = '.'
			copy(dst[out+1:], digits[1:])
			out += k
		}
		exp := pos - 1
		dst[out] = 'e'
		if exp < 0 {
			dst[out+1] = '-'
			exp = -exp
		} else {
			dst[out+1] = '+'
		}
		out += 2
		if exp >= 100 {
			dst[out] = byte('0' + exp/100)
			exp %= 100
			dst[out+1] = digitPairs[exp*2]
			dst[out+2] = digitPairs[exp*2+1]
			return out + 3
		}
		if exp >= 10 {
			dst[out] = digitPairs[exp*2]
			dst[out+1] = digitPairs[exp*2+1]
			return out + 2
		}
		dst[out] = byte('0' + exp)
		return out + 1
	}
}

// appendUintFast appends the base-10 representation of u to b.
func appendUintFast(b []byte, u uint64) []byte {
	if u < 10 {
		return append(b, byte('0'+u))
	}
	if u < 100 {
		return append(b, digitPairs[u*2], digitPairs[u*2+1])
	}
	var buf [20]byte
	start := formatDigitsU64(&buf, u)
	return append(b, buf[start:]...)
}

// appendSchubfach appends the ECMAScript Number::toString representation of finite nonzero n.
func appendSchubfach(dst []byte, n float64) []byte {
	var buf [32]byte
	return append(dst, buf[:FormatNumber(&buf, n)]...)
}

// appendSchubfachExp appends the ECMAScript 0-arg toExponential representation of finite n.
func appendSchubfachExp(dst []byte, n float64) []byte {
	if n == 0 {
		return append(dst, "0e+0"...)
	}
	if n < 0 {
		dst = append(dst, '-')
		n = -n
	}
	d, e := schubfach(n)
	var buf [20]byte
	start := formatDigitsU64(&buf, d)
	digits := buf[start:]
	k := len(digits)
	exp := e + k - 1
	dst = append(dst, digits[0])
	if k > 1 {
		dst = append(dst, '.')
		dst = append(dst, digits[1:]...)
	}
	if exp < 0 {
		dst = append(dst, 'e', '-')
		exp = -exp
	} else {
		dst = append(dst, 'e', '+')
	}
	return appendUintFast(dst, uint64(exp))
}
