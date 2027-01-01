// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package wtf8 implements JavaScript string semantics on Go strings.
//
// A JavaScript string is a sequence of UTF-16 code units. This package keeps such a string
// in a [String] as WTF-8: UTF-8 in which a surrogate code point that is not part of a pair
// is encoded as a three-byte sequence. A high surrogate followed by a low surrogate is never
// stored as two three-byte sequences, so every JavaScript string has exactly one encoding.
package wtf8

import (
	"iter"
	"math/bits"
	"strings"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
)

// String is a JavaScript string in canonical WTF-8, of which valid UTF-8 is a subset.
type String string

// Chunk is a canonical WTF-8 [String] bounded to at most one polling chunk.
type Chunk String

// NewChunk wraps s as a bounded [Chunk].
// Callers must ensure len(s) does not exceed the polling chunk size.
func NewChunk(s String) Chunk {
	checkChunk(s)
	return Chunk(s)
}

// FromASCII converts an ASCII Go string to a canonical WTF-8 [String].
// Callers must ensure every byte of s is less than 0x80.
func FromASCII(s string) String {
	checkASCII(s)
	return String(s)
}

// BackedString pairs a string with the size of the buffer it can retain.
type BackedString struct {
	Str     string
	Backing int
}

// NewBackedString detaches small substrings and preserves the backing size of shared ones.
func NewBackedString(poller poll.Poller, s string, backing int) BackedString {
	if len(s) == 0 {
		return BackedString{}
	}
	if limits.ShouldDetach(len(s), backing) {
		s = Clone(poller, s)
		backing = len(s)
	}
	return BackedString{
		Str:     s,
		Backing: max(len(s), backing),
	}
}

// OwnedBackedString returns s as a detached BackedString whose backing size equals its length.
func OwnedBackedString(s string) BackedString {
	return BackedString{
		Str:     s,
		Backing: len(s),
	}
}

// FromBuilder returns b's contents as a BackedString, detaching when required by its capacity.
func FromBuilder(poller poll.Poller, b *strings.Builder) BackedString {
	return NewBackedString(poller, b.String(), b.Cap())
}

// FromStringBuilder returns b's contents as a BackedString, detaching when required by its capacity.
func FromStringBuilder(poller poll.Poller, b *poll.StringBuilder) BackedString {
	return NewBackedString(poller, b.String(), b.Cap())
}

// Slice returns the byte sub-slice b.Str[lo:hi], detaching it when required by its backing size.
func (b BackedString) Slice(poller poll.Poller, lo, hi int) BackedString {
	return NewBackedString(poller, b.Str[lo:hi], max(len(b.Str), b.Backing))
}

// Sub returns sub, a substring of b.Str, detaching it when required by b's backing size.
func (b BackedString) Sub(poller poll.Poller, sub string) BackedString {
	return NewBackedString(poller, sub, max(len(b.Str), b.Backing))
}

// IsDetached reports whether b does not retain a backing buffer larger than its length.
func (b BackedString) IsDetached() bool {
	return b.Backing <= len(b.Str)
}

// WriteBacked appends s to b in polled chunks.
func WriteBacked(poller poll.Poller, b *poll.StringBuilder, s BackedString) {
	b.WriteString(poller, s.Str)
}

func chargeStdBuilderGrowth(poller poll.Poller, b *strings.Builder, need int) {
	if need > b.Cap()-b.Len() {
		poll.BeforeAllocBytes(poller, int64(b.Cap())*2+int64(need))
	}
}

// WriteBackedString appends s to b in polled chunks.
func WriteBackedString(poller poll.Poller, b *strings.Builder, s BackedString) {
	if len(s.Str) <= poll.Interval {
		if len(s.Str) >= poll.WorkThreshold {
			poll.Work(poller, len(s.Str))
		}
		chargeStdBuilderGrowth(poller, b, len(s.Str))
		//ekuma:bounded-chunk guarded by len(s.Str) <= poll.Interval with work charging
		b.WriteString(s.Str)
		return
	}
	for lo, hi := range poll.Ranges(poller, len(s.Str), poll.Interval) {
		chargeStdBuilderGrowth(poller, b, hi-lo)
		b.WriteString(s.Str[lo:hi])
	}
}

// CloneMode returns a fresh copy of s, polling p periodically on large inputs when polling is enabled.
func CloneMode[P poll.Mode, S ~string](p P, s S) S {
	if len(s) == 0 {
		return ""
	}
	if !poll.Enabled[P]() {
		//ekuma:bounded-chunk strings.Clone for <= poll.Chunk bytes or poll.Noop, otherwise Grow after polling
		return S(strings.Clone(string(s)))
	}
	if len(s) <= poll.Chunk {
		if len(s) >= poll.WorkThreshold {
			poll.BeforeAllocBytes(p, int64(len(s)))
		}
		return S(strings.Clone(string(s)))
	}
	var b poll.StringBuilder
	b.Grow(p, len(s))
	b.WriteString(p, string(s))
	return S(b.String())
}

// Clone returns a fresh copy of s, polling poller periodically on large inputs.
func Clone[S ~string](poller poll.Poller, s S) S {
	if _, isNoop := poller.(poll.Noop); poller == nil || poller == poll.Bounded || isNoop {
		return CloneMode(poll.Noop{}, s)
	}
	if len(s) == 0 {
		return ""
	}
	if len(s) <= poll.Chunk {
		if len(s) >= poll.WorkThreshold {
			poll.BeforeAllocBytes(poller, int64(len(s)))
		}
		return S(strings.Clone(string(s)))
	}
	return CloneMode(poll.Active{Poller: poller}, s)
}

// CloneUnpolled returns a fresh copy of s without polling for interruptions.
func CloneUnpolled(s String) String {
	return CloneMode(poll.Noop{}, s)
}

const (
	surrogateMin     = 0xD800
	lowSurrogateMin  = 0xDC00
	surrogateMax     = 0xDFFF
	supplementaryMin = 0x10000

	// replacementChar stands in for a lone surrogate in well-formed text.
	replacementChar = 0xFFFD
)

// IsCanonical reports whether s is canonical WTF-8: valid UTF-8 for scalar values,
// three-byte encodings for lone surrogates, and no adjacent high and low surrogates.
func IsCanonical(s String) bool {
	return isCanonical(s)
}

func isCanonical[S ~string | ~[]byte](s S) bool {
	var prevHigh bool
	for i := 0; i < len(s); {
		b0 := s[i]
		if b0 < 0x80 {
			prevHigh = false
			i++
			for i+8 <= len(s) {
				w := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
					uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
				if w&highBits != 0 {
					break
				}
				i += 8
			}
			continue
		}
		switch {
		case b0 < 0xC2:
			return false
		case b0 <= 0xDF:
			if i+1 >= len(s) || s[i+1]&0xC0 != 0x80 {
				return false
			}
			prevHigh = false
			i += 2
		case b0 <= 0xEF:
			if i+2 >= len(s) {
				return false
			}
			b1, b2 := s[i+1], s[i+2]
			if b2&0xC0 != 0x80 {
				return false
			}
			switch b0 {
			case 0xE0:
				if b1 < 0xA0 || b1 > 0xBF {
					return false
				}
				prevHigh = false
			case 0xED:
				if b1&0xC0 != 0x80 {
					return false
				}
				if b1 < 0xA0 {
					prevHigh = false
				} else if b1 < 0xB0 {
					prevHigh = true
				} else {
					if prevHigh {
						return false
					}
					prevHigh = false
				}
			default:
				if b1&0xC0 != 0x80 {
					return false
				}
				prevHigh = false
			}
			i += 3
		case b0 <= 0xF4:
			if i+3 >= len(s) {
				return false
			}
			b1, b2, b3 := s[i+1], s[i+2], s[i+3]
			if b2&0xC0 != 0x80 || b3&0xC0 != 0x80 {
				return false
			}
			switch b0 {
			case 0xF0:
				if b1 < 0x90 || b1 > 0xBF {
					return false
				}
			case 0xF4:
				if b1 < 0x80 || b1 > 0x8F {
					return false
				}
			default:
				if b1&0xC0 != 0x80 {
					return false
				}
			}
			prevHigh = false
			i += 4
		default:
			return false
		}
	}
	return true
}

// ChunkEnd returns the smallest index at or after stop, clamped to [0, len(s)], that does not
// split a multi-byte UTF-8 or WTF-8 sequence in s.
func ChunkEnd[S ~string | ~[]byte](s S, stop int) int {
	if stop <= 0 {
		return 0
	}
	if stop >= len(s) {
		return len(s)
	}
	for stop < len(s) && s[stop]&0xC0 == 0x80 {
		stop++
	}
	return stop
}

// IsASCII reports whether every byte of s is below 0x80.
func IsASCII(s String) bool {
	//ekuma:bounded-loop low-level byte scan primitive; callers chunk large strings
	for len(s) >= 8 {
		if word(s)&highBits != 0 {
			return false
		}
		s = s[8:]
	}
	//ekuma:bounded-loop low-level byte scan primitive; callers chunk large strings
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// ASCIIString returns s as a string if it is ASCII and fits the optional byte limit.
func ASCIIString(p poll.Poller, s String, maxLen int) (string, bool) {
	if maxLen > 0 && len(s) > maxLen {
		return "", false
	}
	for chunk := range Chunks(p, s, poll.Interval) {
		if !IsASCII(chunk) {
			return "", false
		}
	}
	return string(s), true
}

// IndexByte returns the index of the first instance of c in s, or -1,
// calling poller periodically over long strings.
func IndexByte[S ~string](poller poll.Poller, s S, c byte) int {
	found := -1
	poll.ScanRanges(poller, len(s), pollChunk, func(i, end int) (int, bool) {
		//ekuma:bounded-chunk searches chunk bounded by pollChunk inside poll.ScanRanges
		if j := strings.IndexByte(string(s[i:end]), c); j >= 0 {
			found = i + j
			return j + 1, true
		}
		return 0, false
	})
	return found
}

// ToLowerASCII lowercases the ASCII letters of s, preserving all other bytes,
// and calls poller periodically over long strings.
func ToLowerASCII[S ~string](poller poll.Poller, s S) S {
	if poller != nil && len(s) <= pollChunk && len(s) >= poll.WorkThreshold {
		poll.Work(poller, len(s))
	}
	var b poll.StringBuilder
	var start int
	for i := range len(s) {
		if poller != nil && i > 0 && i&(pollChunk-1) == 0 {
			poller.Poll()
		}
		c := s[i]
		if c < 'A' || c > 'Z' {
			continue
		}
		if start == 0 {
			b.Grow(poller, min(len(s), pollChunk))
		}
		b.WriteString(poller, string(s[start:i]))
		b.AppendByte(poller, c+('a'-'A'))
		start = i + 1
	}
	if start == 0 {
		return s
	}
	b.WriteString(poller, string(s[start:]))
	return S(b.String())
}

// highBits has the high bit of each byte of a word set.
const highBits = 0x8080808080808080

// word returns the first eight bytes of s as a little-endian word.
func word(s String) uint64 {
	_ = s[7]
	return uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
		uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56
}

// IsHighSurrogate reports whether r is a high (leading) surrogate.
func IsHighSurrogate(r rune) bool {
	return r >= surrogateMin && r < lowSurrogateMin
}

// IsLowSurrogate reports whether r is a low (trailing) surrogate.
func IsLowSurrogate(r rune) bool {
	return r >= lowSurrogateMin && r <= surrogateMax
}

// decodeSurrogate returns the surrogate encoded as 0xED followed by b1 and b2.
func decodeSurrogate(b1, b2 byte) rune {
	return 0xD000 | rune(b1&0x3F)<<6 | rune(b2&0x3F)
}

// DecodeRune returns the first code point of s and its size in bytes.
// The code point is a surrogate when s starts with a lone surrogate.
func DecodeRune(s String) (rune, int) {
	if len(s) == 0 {
		return utf8.RuneError, 0
	}
	b := s[0]
	if b < 0x80 {
		return rune(b), 1
	}
	if b == 0xED && len(s) >= 3 && s[1] >= 0xA0 {
		return decodeSurrogate(s[1], s[2]), 3
	}
	return utf8.DecodeRuneInString(string(s))
}

// DecodeLastRune returns the last code point of s and its size in bytes.
func DecodeLastRune(s String) (rune, int) {
	n := len(s)
	if n == 0 {
		return utf8.RuneError, 0
	}
	if s[n-1] < 0x80 {
		return rune(s[n-1]), 1
	}
	if n >= 3 && s[n-3] == 0xED && s[n-2] >= 0xA0 {
		return decodeSurrogate(s[n-2], s[n-1]), 3
	}
	return utf8.DecodeLastRuneInString(string(s))
}

// AppendRune appends the encoding of r, which may be a surrogate, to b.
// The caller is responsible for not leaving a high surrogate directly before a low one.
func AppendRune(b []byte, r rune) []byte {
	if r >= surrogateMin && r <= surrogateMax {
		return append(b, 0xED, 0x80|byte(r>>6)&0x3F, 0x80|byte(r)&0x3F)
	}
	return utf8.AppendRune(b, r)
}

// LenMode returns the length of s in UTF-16 code units, polling p during long scans when enabled.
func LenMode[P poll.Mode](p P, s String) int {
	var n int
	if poll.Enabled[P]() {
		if len(s) <= pollChunk {
			if len(s) >= poll.WorkThreshold {
				poll.Work(p, len(s))
			}
			return lenChunk(s)
		}
		// lenChunk counts leading and continuation bytes independently, even across a cut.
		for len(s) > pollChunk {
			n += lenChunk(s[:pollChunk])
			s = s[pollChunk:]
			p.Poll()
		}
	}
	return n + lenChunk(s)
}

// Len returns the length of s in UTF-16 code units, checking for interruption during long scans.
func Len(poller poll.Poller, s String) int {
	if poller == nil {
		return LenMode(poll.Noop{}, s)
	}
	if len(s) <= pollChunk {
		if len(s) >= poll.WorkThreshold {
			poll.Work(poller, len(s))
		}
		return lenChunk(s)
	}
	return LenMode(poll.Active{Poller: poller}, s)
}

// LenUnpolled returns the UTF-16 length of s without polling.
func LenUnpolled(s String) int { return LenMode(poll.Noop{}, s) }

// lenChunk returns the length of s in UTF-16 code units.
func lenChunk(s String) int {
	// Every byte except a continuation byte starts a code point,
	// and a four-byte sequence is two code units.
	n := len(s)
	//ekuma:bounded-chunk measures UTF-16 length of a single chunk (<= pollChunk)
	for len(s) >= 8 {
		w := word(s)
		s = s[8:]
		if w&highBits == 0 {
			continue
		}
		// Bit 0 of a byte of continuations is set for a continuation byte (10xxxxxx), and bit 4
		// of a byte of leads is set for a byte of the form 1111xxxx.
		continuations := (w >> 7) &^ (w >> 6) & 0x0101010101010101
		leads := w & (w >> 1) & (w >> 2) & (w >> 3) & 0x1010101010101010
		n += bits.OnesCount64(leads) - bits.OnesCount64(continuations)
	}
	//ekuma:bounded-chunk measures UTF-16 length of a single chunk (<= pollChunk)
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b&0xC0 == 0x80 {
			n--
		}
		if b >= 0xF0 {
			n++
		}
	}
	return n
}

// CountCodePoints returns the number of code points in s.
func CountCodePoints(s String) int {
	// Every byte except a continuation byte starts a code point.
	n := len(s)
	//ekuma:bounded-loop low-level code point count primitive; callers chunk large strings
	for len(s) >= 8 {
		w := word(s)
		s = s[8:]
		if w&highBits == 0 {
			continue
		}
		// Bit 0 of a byte of continuations is set for a continuation byte (10xxxxxx).
		continuations := (w >> 7) &^ (w >> 6) & 0x0101010101010101
		n -= bits.OnesCount64(continuations)
	}
	//ekuma:bounded-loop low-level code point count primitive; callers chunk large strings
	for i := 0; i < len(s); i++ {
		if s[i]&0xC0 == 0x80 {
			n--
		}
	}
	return n
}

// Pos is a position in a string: the code unit [Pos.Unit] starts at the byte [Pos.Byte].
// Low is set when the code unit is the low surrogate of the four-byte sequence at [Pos.Byte].
type Pos struct {
	Unit int
	Byte int
	Low  bool
}

// Seek returns the position of the code unit unit of s, starting the search at from,
// which must be a position in s. unit is clamped to the range from 0 to the length of s.
func Seek(s String, from Pos, unit int) Pos {
	if unit <= 0 {
		return Pos{}
	}
	p := from
	if unit < p.Unit/2 {
		p = Pos{}
	}
	if p.Low {
		// Normalize to the start of the code point so that stepping is uniform.
		p.Low = false
		p.Unit--
	}
	//ekuma:bounded-loop low-level UTF-16 offset seek primitive; callers chunk large strings
	for p.Unit < unit && p.Byte < len(s) {
		b := s[p.Byte]
		switch {
		case b < 0x80:
			p.Byte++
			p.Unit++
		case b < 0xE0:
			p.Byte += 2
			p.Unit++
		case b < 0xF0:
			p.Byte += 3
			p.Unit++
		default:
			if p.Unit+1 == unit {
				p.Unit++
				p.Low = true
				return p
			}
			p.Byte += 4
			p.Unit += 2
		}
	}
	//ekuma:bounded-loop low-level UTF-16 offset seek primitive; callers chunk large strings
	for p.Unit > unit {
		p.Byte--
		for s[p.Byte]&0xC0 == 0x80 {
			p.Byte--
		}
		if s[p.Byte] >= 0xF0 {
			if p.Unit-1 == unit {
				p.Unit--
				p.Low = true
				return p
			}
			p.Unit -= 2
		} else {
			p.Unit--
		}
	}
	return p
}

// At returns the code unit at p, which must be a position before the end of s.
func At(s String, p Pos) uint16 {
	b := s[p.Byte]
	if b < 0x80 {
		return uint16(b)
	}
	r, _ := DecodeRune(s[p.Byte:])
	if r < supplementaryMin {
		return uint16(r)
	}
	r -= supplementaryMin
	if p.Low {
		return uint16(lowSurrogateMin + r&0x3FF)
	}
	return uint16(surrogateMin + r>>10)
}

// Chunks yields contiguous valid WTF-8 slices of s of up to maxBytes+3 bytes
// so multi-byte WTF-8 sequences are not split across chunk boundaries, calling
// p.Poll() between chunks when p is non-nil.
func Chunks(p poll.Poller, s String, maxBytes int) iter.Seq[String] {
	return func(yield func(String) bool) {
		if maxBytes < 4 {
			maxBytes = 4
		}
		origLen := len(s)
		first := true
		for len(s) > 0 {
			end := ChunkEnd(s, maxBytes)
			if end == 0 {
				end = len(s)
			}
			if !yield(s[:end]) {
				if first && end >= poll.WorkThreshold && p != nil {
					poll.Work(p, end)
				}
				return
			}
			s = s[end:]
			if len(s) > 0 && p != nil {
				p.Poll()
			} else if first && origLen >= poll.WorkThreshold && p != nil {
				poll.Work(p, origLen)
			}
			first = false
		}
	}
}

// Slice returns the code units of s from a up to b, and whether a fresh backing buffer was
// allocated. a must not be after b.
func Slice(poller poll.Poller, s String, a, b Pos) (String, bool) {
	if !a.Low && !b.Low {
		res := s[a.Byte:b.Byte]
		checkCanonical(res)
		return res, false
	}
	if a.Unit >= b.Unit {
		return "", false
	}
	start := a.Byte
	var outLen int
	if a.Low {
		outLen += 3
		start += 4
	}
	midLen := max(0, b.Byte-start)
	outLen += midLen
	if b.Low {
		outLen += 3
	}
	var sb poll.StringBuilder
	sb.Grow(poller, outLen)
	if a.Low {
		var surr [3]byte
		sb.Write(poll.Bounded, AppendRune(surr[:0], rune(At(s, a))))
	}
	if midLen > 0 {
		if midLen <= pollChunk {
			sb.WriteString(poll.Bounded, string(s[start:b.Byte]))
		} else {
			sb.WriteString(poller, string(s[start:b.Byte]))
		}
	}
	if b.Low {
		var surr [3]byte
		sb.Write(poll.Bounded, AppendRune(surr[:0], rune(At(s, Pos{Byte: b.Byte}))))
	}
	res := String(sb.String())
	checkCanonical(res)
	return res, true
}

// endsWithHigh reports whether s ends with a lone high surrogate.
func endsWithHigh[S ~string | ~[]byte](s S) bool {
	n := len(s)
	return n >= 3 && s[n-3] == 0xED && s[n-2] >= 0xA0 && s[n-2] < 0xB0
}

// startsWithLow reports whether s starts with a lone low surrogate.
func startsWithLow[S ~string | ~[]byte](s S) bool {
	return len(s) >= 3 && s[0] == 0xED && s[1] >= 0xB0
}

// JoinsPair reports whether concatenating a and b forms a surrogate pair at the boundary,
// in which case the plain concatenation of the bytes is not canonical.
func JoinsPair(a, b String) bool {
	return endsWithHigh(a) && startsWithLow(b)
}

func combine(hi, lo rune) rune {
	return supplementaryMin + (hi-surrogateMin)<<10 + (lo - lowSurrogateMin)
}

// JoinPairBytes writes the 4-byte UTF-8 encoding of the supplementary code point formed by
// the 3-byte high surrogate hi and 3-byte low surrogate lo into dst, returning 4.
func JoinPairBytes(dst *[utf8.UTFMax]byte, hi, lo [3]byte) int {
	r := combine(decodeSurrogate(hi[1], hi[2]), decodeSurrogate(lo[1], lo[2]))
	return utf8.EncodeRune(dst[:], r)
}

// AppendJoinedPair replaces the trailing 3-byte high surrogate of dst with the supplementary
// code point formed with the leading 3-byte low surrogate of lo, and appends lo[3:],
// polling poller periodically on large inputs.
func AppendJoinedPair(poller poll.Poller, dst []byte, lo String) []byte {
	hi := decodeSurrogate(dst[len(dst)-2], dst[len(dst)-1])
	surrLo := decodeSurrogate(lo[1], lo[2])
	dst = utf8.AppendRune(dst[:len(dst)-3], combine(hi, surrLo))
	rest := lo[3:]
	if poller == nil || len(rest) <= pollChunk {
		if poller != nil && len(lo) >= poll.WorkThreshold {
			poll.Work(poller, len(lo))
		}
		if cap(dst)-len(dst) < len(rest) {
			poll.BeforeAllocBytes(poller, int64(max(len(dst)+len(rest), cap(dst)*2)))
		}
		return append(dst, rest...)
	}
	for len(rest) > 0 {
		n := min(len(rest), pollChunk)
		if cap(dst)-len(dst) < n {
			poll.BeforeAllocBytes(poller, int64(max(len(dst)+n, cap(dst)*2)))
		}
		dst = append(dst, rest[:n]...)
		rest = rest[n:]
		if len(rest) > 0 {
			poller.Poll()
		}
	}
	return dst
}

// Concat returns the concatenation of a and b, polling periodically on large inputs.
func Concat(poller poll.Poller, a, b String) String {
	checkCanonical(a)
	checkCanonical(b)
	if !JoinsPair(a, b) {
		if len(a) <= pollChunk && len(b) <= pollChunk-len(a) {
			if len(a)+len(b) >= poll.WorkThreshold {
				poll.BeforeAllocBytes(poller, int64(len(a)+len(b)))
			}
			//ekuma:bounded-alloc len(a)+len(b) <= pollChunk and pre-charged with poll.BeforeAllocBytes
			res := a + b
			checkCanonical(res)
			return res
		}
		buf := poll.MakeSlice[byte](poller, len(a)+len(b))
		off := poll.CopyString(poller, buf, a)
		poll.CopyString(poller, buf[off:], b)
		res := String(buf)
		checkCanonical(res)
		return res
	}
	hi := decodeSurrogate(a[len(a)-2], a[len(a)-1])
	lo := decodeSurrogate(b[1], b[2])
	prefix := a[:len(a)-3]
	suffix := b[3:]
	if len(prefix) <= pollChunk && len(suffix) <= pollChunk-len(prefix) {
		buf := poll.MakeSliceCap[byte](poller, 0, len(prefix)+4+len(suffix))
		buf = append(buf, prefix...)
		buf = utf8.AppendRune(buf, combine(hi, lo))
		//ekuma:bounded-alloc buf pre-allocated to exact len(prefix)+4+len(suffix) via poll.MakeSliceCap
		buf = append(buf, suffix...)
		res := String(buf)
		checkCanonical(res)
		return res
	}
	buf := poll.MakeSlice[byte](poller, len(prefix)+4+len(suffix))
	off := poll.CopyString(poller, buf, prefix)
	off += utf8.EncodeRune(buf[off:], combine(hi, lo))
	poll.CopyString(poller, buf[off:], suffix)
	res := String(buf)
	checkCanonical(res)
	return res
}

// Equal reports whether a and b have identical bytes, checking for interruption along a long
// common prefix.
func Equal[S ~string](poller poll.Poller, a, b S) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) <= pollChunk {
		if poller != nil && len(a) >= poll.WorkThreshold {
			poll.Work(poller, len(a))
		}
		return a == b
	}
	for len(a) > pollChunk && poller != nil {
		poller.Poll()
		if a[:pollChunk] != b[:pollChunk] {
			return false
		}
		a, b = a[pollChunk:], b[pollChunk:]
	}
	//ekuma:bounded-chunk tail after pollChunk loop is at most pollChunk bytes (or unpolled when poller == nil)
	return a == b
}

// Compare compares a and b by their UTF-16 code units and returns -1, 0 or 1,
// checking for interruption along a long common prefix.
func Compare(poller poll.Poller, a, b String) int {
	polled := false
	for min(len(a), len(b)) > pollChunk && poller != nil && a[:pollChunk] == b[:pollChunk] {
		a, b = a[pollChunk:], b[pollChunk:]
		poller.Poll()
		polled = true
	}
	res, scanned := compare(a, b)
	if !polled && poller != nil && scanned >= poll.WorkThreshold {
		poll.Work(poller, scanned)
	}
	return res
}

// compare compares a and b by their UTF-16 code units and returns -1, 0 or 1 along with
// the number of prefix bytes examined.
func compare(a, b String) (int, int) {
	n := min(len(a), len(b))
	// Skip the common prefix chunk by chunk first.
	const chunk = 32
	start := 0
	//ekuma:bounded-loop low-level string comparison primitive; ComparePoller chunks large strings
	for start+chunk <= n && a[start:start+chunk] == b[start:start+chunk] {
		start += chunk
	}
	//ekuma:bounded-loop low-level string comparison primitive; ComparePoller chunks large strings
	for i := start; i < n; i++ {
		x, y := a[i], b[i]
		if x == y {
			continue
		}
		// A supplementary code point is two surrogate code units, which sort among the lone
		// surrogates and below the code points from U+E000 on, although its bytes sort above theirs.
		if (x >= 0xF0 && y >= 0xED) || (y >= 0xF0 && x >= 0xED) {
			return compareUnits(a[i:], b[i:]), i + 1
		}
		if x < y {
			return -1, i + 1
		}
		return 1, i + 1
	}
	switch {
	case len(a) < len(b):
		return -1, n
	case len(a) > len(b):
		return 1, n
	}
	return 0, n
}

// compareUnits compares a and b code unit by code unit. Both must start at a code point.
func compareUnits(a, b String) int {
	var pa, pb Pos
	//ekuma:bounded-loop low-level string comparison primitive; ComparePoller chunks large strings
	for pa.Byte < len(a) && pb.Byte < len(b) {
		x, y := At(a, pa), At(b, pb)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
		pa = Seek(a, pa, pa.Unit+1)
		pb = Seek(b, pb, pb.Unit+1)
	}
	switch {
	case pa.Byte < len(a):
		return 1
	case pb.Byte < len(b):
		return -1
	}
	return 0
}

// IsWellFormed reports whether s contains no lone surrogate, calling poller periodically over long strings.
func IsWellFormed(poller poll.Poller, s String) bool {
	return loneSurrogateIndex(poller, s) == len(s)
}

const maxDisplayBytes = 1 << 10

// DisplayUTF8 returns s clipped for diagnostic messages as valid UTF-8,
// replacing lone surrogates and invalid UTF-8 sequences with U+FFFD.
func DisplayUTF8[S ~string](s S) string {
	var truncated bool
	if len(s) > maxDisplayBytes {
		i := maxDisplayBytes - len("...")
		for k := 0; k < 3 && i > 0 && !utf8.RuneStart(s[i]); k++ {
			i--
		}
		s = s[:i]
		truncated = true
	}
	raw := string(s)
	//ekuma:bounded-stdlib clipped to maxDisplayBytes for diagnostic display
	if utf8.ValidString(raw) {
		if truncated {
			//ekuma:bounded-alloc clipped to maxDisplayBytes for diagnostic display
			return raw + "..."
		}
		return raw
	}
	var out string
	if isCanonical(raw) {
		//ekuma:bounded-wtf8 clipped to maxDisplayBytes and verified canonical above
		out = ToValidUTF8(poll.Bounded, String(raw))
	} else {
		//ekuma:bounded-alloc clipped to maxDisplayBytes for diagnostic display
		buf := make([]byte, 0, len(raw))
		var invalid bool
		//ekuma:bounded-loop clipped to maxDisplayBytes for diagnostic display
		for i := 0; i < len(raw); {
			if raw[i] < utf8.RuneSelf {
				buf = append(buf, raw[i])
				i++
				invalid = false
				continue
			}
			if raw[i] == 0xED && i+2 < len(raw) && raw[i+1] >= 0xA0 && raw[i+1] <= 0xBF && raw[i+2]&0xC0 == 0x80 {
				buf = append(buf, "\uFFFD"...)
				i += 3
				invalid = false
				continue
			}
			r, size := utf8.DecodeRuneInString(raw[i:])
			if r == utf8.RuneError && size == 1 {
				if !invalid {
					buf = append(buf, "\uFFFD"...)
					invalid = true
				}
				i++
				continue
			}
			//ekuma:bounded-alloc clipped to maxDisplayBytes for diagnostic display
			buf = append(buf, raw[i:i+size]...)
			i += size
			invalid = false
		}
		out = string(buf)
	}
	if truncated {
		//ekuma:bounded-alloc clipped to maxDisplayBytes for diagnostic display
		return out + "..."
	}
	return out
}

// ToWellFormed returns s with every lone surrogate replaced by U+FFFD and reports whether any
// replacement occurred, calling poller periodically over long strings.
func ToWellFormed(poller poll.Poller, s String) (String, bool) {
	if poller != nil && len(s) > poll.Interval {
		poller.Poll()
	}
	i := loneSurrogateIndex(poller, s)
	if i == len(s) {
		return s, false
	}
	return replaceSurrogates(poller, s, i), true
}

// ToValidUTF8 returns s with every lone surrogate replaced by U+FFFD, calling poller periodically over long strings.
func ToValidUTF8(poller poll.Poller, s String) string {
	out, _ := ToWellFormed(poller, s)
	return string(out)
}

// ToClonedValidUTF8 returns a detached copy of s with every lone surrogate replaced by U+FFFD.
func ToClonedValidUTF8(poller poll.Poller, s String) string {
	if poller != nil && len(s) > poll.Interval {
		poller.Poll()
	}
	i := loneSurrogateIndex(poller, s)
	if i == len(s) {
		return string(Clone(poller, s))
	}
	return string(replaceSurrogates(poller, s, i))
}

func replaceSurrogates(poller poll.Poller, s String, i int) String {
	// Both a lone surrogate and its replacement occupy three bytes.
	poll.BeforeAllocBytes(poller, int64(len(s)))
	var sb Builder
	sb.grow(len(s))
	if poller != nil && len(s) > poll.Interval {
		poller.Poll()
	}
	var pace poll.Pacer
	for {
		for span := range Chunks(poller, s[:i], poll.Interval) {
			sb.WriteString(span)
		}
		if i == len(s) {
			pace.Flush(poller)
			return sb.String()
		}
		sb.WriteRune(replacementChar)
		pace.Steps(poller, i+3)
		s = s[i+3:]
		i = loneSurrogateIndex(poller, s)
	}
}

// fromValidUTF8Backed returns s as a valid UTF-8 BackedString, replacing invalid UTF-8 with U+FFFD,
// and reports whether any bytes were replaced.
func fromValidUTF8Backed(poller poll.Poller, s string) (BackedString, bool) {
	//ekuma:bounded-stdlib converts bounded or context-free Go string to WTF-8
	if IsASCII(String(s)) || utf8.ValidString(s) {
		return OwnedBackedString(s), false
	}
	var b poll.StringBuilder
	b.Grow(poller, min(len(s), limits.MinDetachBackingBytes))
	var invalid bool
	start := 0
	//ekuma:bounded-loop converts bounded or context-free Go string to WTF-8
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			i++
			invalid = false
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteString(poller, s[start:i])
			if !invalid {
				b.WriteString(poller, "\uFFFD")
			}
			invalid = true
			i++
			start = i
			continue
		}
		i += size
		invalid = false
	}
	b.WriteString(poller, s[start:])
	return FromStringBuilder(poller, &b), true
}

const pollChunkSize = 64 * 1024

func repairValidUTF8Backed(poller poll.Poller, s string) (BackedString, bool) {
	if _, isNoop := poller.(poll.Noop); poller == nil || poller == poll.Bounded || isNoop {
		return fromValidUTF8Backed(poll.Noop{}, s)
	}
	if len(s) <= pollChunkSize {
		if len(s) >= poll.WorkThreshold {
			poll.Work(poller, len(s))
		}
		return fromValidUTF8Backed(poller, s)
	}
	i := 0
	for i < len(s) {
		if i > 0 {
			poller.Poll()
		}
		end := i + min(pollChunkSize, len(s)-i)
		if end < len(s) {
			// Avoid splitting a valid multi-byte UTF-8 sequence across a chunk boundary.
			for k := 0; k < 3 && end > i && !utf8.RuneStart(s[end]); k++ {
				end--
			}
		}
		chunk := s[i:end]
		if !IsASCII(String(chunk)) && !utf8.ValidString(chunk) {
			break
		}
		i = end
	}
	if i == len(s) {
		return OwnedBackedString(s), false
	}

	var b poll.StringBuilder
	b.Grow(poller, min(len(s), pollChunkSize))
	b.WriteString(poller, s[:i])
	var pace poll.Pacer
	var invalid bool
	for i < len(s) {
		chunkStart := i
		start := i
		end := i + min(pollChunkSize, len(s)-i)
		//ekuma:bounded-loop converts bounded or context-free Go string to WTF-8
		for i < end {
			if s[i] < utf8.RuneSelf {
				i++
				invalid = false
				continue
			}
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 {
				b.WriteString(poller, s[start:i])
				if !invalid {
					b.WriteString(poller, "\uFFFD")
				}
				invalid = true
				i++
				start = i
				continue
			}
			i += size
			invalid = false
		}
		b.WriteString(poller, s[start:i])
		pace.Steps(poller, i-chunkStart)
	}
	pace.Flush(poller)
	return FromStringBuilder(poller, &b), true
}

// FromValidUTF8Backed returns s as a valid UTF-8 BackedString, replacing invalid UTF-8 with U+FFFD
// and calling poller periodically on large inputs.
func FromValidUTF8Backed(poller poll.Poller, s string) BackedString {
	bs, _ := repairValidUTF8Backed(poller, s)
	return bs
}

// FromValidUTF8BackedString repairs invalid UTF-8 in b while preserving b's backing size when b is
// already valid UTF-8.
func FromValidUTF8BackedString(poller poll.Poller, b BackedString) BackedString {
	bs, changed := repairValidUTF8Backed(poller, b.Str)
	if !changed {
		return NewBackedString(poller, b.Str, b.Backing)
	}
	return bs
}

// FromValidUTF8 returns s as a JavaScript string, replacing invalid UTF-8 with U+FFFD
// and calling poller periodically on large inputs.
func FromValidUTF8(poller poll.Poller, s string) String {
	return String(FromValidUTF8Backed(poller, s).Str)
}

// Buffer is a reusable buffer for building a string from code units, code points and strings.
// [Buffer.String] returns a copy of the contents that keeps no spare capacity. For a string built
// only once, [Builder] avoids that copy unless the result is much shorter than the grown buffer.
// The zero value is an empty buffer.
type Buffer struct {
	buf []byte
}

// Grow reserves room for n more bytes.
func (b *Buffer) Grow(poller poll.Poller, n int) {
	if cap(b.buf)-len(b.buf) < n {
		b.growSlow(poller, n)
	}
}

//go:noinline
func (b *Buffer) growSlow(poller poll.Poller, n int) {
	buf := poll.MakeSliceCap[byte](poller, len(b.buf), 2*cap(b.buf)+n)
	poll.Copy(poller, buf, b.buf)
	b.buf = buf
}

// Len returns the number of bytes written so far.
func (b *Buffer) Len() int {
	return len(b.buf)
}

// Reset empties the buffer.
func (b *Buffer) Reset() {
	b.buf = b.buf[:0]
}

// Release empties the buffer for reuse, discarding its backing slice when its capacity
// exceeds maxCap so oversized allocations are not retained across calls.
func (b *Buffer) Release(maxCap int) {
	if cap(b.buf) > maxCap {
		b.buf = nil
		return
	}
	b.buf = b.buf[:0]
}

func (b *Buffer) endsWithHigh() (rune, bool) {
	if endsWithHigh(b.buf) {
		return decodeSurrogate(b.buf[len(b.buf)-2], b.buf[len(b.buf)-1]), true
	}
	return 0, false
}

// completePair replaces the lone high surrogate hi that ends the buffer with the pair of hi and lo.
func (b *Buffer) completePair(hi, lo rune) {
	r := combine(hi, lo)
	b.buf = append(b.buf[:len(b.buf)-3],
		0xF0|byte(r>>18), 0x80|byte(r>>12)&0x3F, 0x80|byte(r>>6)&0x3F, 0x80|byte(r)&0x3F)
}

// AppendByte appends the ASCII character c.
func (b *Buffer) AppendByte(poller poll.Poller, c byte) {
	if len(b.buf) == cap(b.buf) {
		b.growSlow(poller, 1)
	}
	b.buf = append(b.buf, c)
}

// WriteRune appends the code point r, which may be a surrogate.
func (b *Buffer) WriteRune(poller poll.Poller, r rune) {
	if IsLowSurrogate(r) {
		if hi, ok := b.endsWithHigh(); ok {
			if cap(b.buf)-len(b.buf) < 1 {
				b.growSlow(poller, 1)
			}
			b.completePair(hi, r)
			return
		}
	}
	if cap(b.buf)-len(b.buf) < utf8.UTFMax {
		b.growSlow(poller, utf8.UTFMax)
	}
	b.buf = AppendRune(b.buf, r)
}

// WriteUnit appends the code unit u.
func (b *Buffer) WriteUnit(poller poll.Poller, u uint16) {
	if u < 0x80 {
		if len(b.buf) == cap(b.buf) {
			b.growSlow(poller, 1)
		}
		b.buf = append(b.buf, byte(u))
		return
	}
	b.WriteRune(poller, rune(u))
}

// WriteString appends the JavaScript string s.
func (b *Buffer) WriteString(poller poll.Poller, s String) {
	checkCanonical(s)
	if startsWithLow(s) {
		if hi, ok := b.endsWithHigh(); ok {
			if cap(b.buf)-len(b.buf) < 1 {
				b.growSlow(poller, 1)
			}
			lo := decodeSurrogate(s[1], s[2])
			b.completePair(hi, lo)
			s = s[3:]
		}
	}
	if len(s) == 0 {
		return
	}
	if len(s) > poll.Chunk && poller != nil && poller != poll.Bounded {
		for len(s) > poll.Chunk {
			if cap(b.buf)-len(b.buf) < poll.Chunk {
				b.growSlow(poller, poll.Chunk)
			}
			b.buf = append(b.buf, s[:poll.Chunk]...)
			s = s[poll.Chunk:]
			poller.Poll()
		}
		if cap(b.buf)-len(b.buf) < len(s) {
			b.growSlow(poller, len(s))
		}
	} else if cap(b.buf)-len(b.buf) < len(s) {
		b.growSlow(poller, len(s))
	} else if poller != nil && poller != poll.Bounded && len(s) >= poll.WorkThreshold {
		poll.Work(poller, len(s))
	}
	b.buf = append(b.buf, s...)
}

// WriteStringBytes appends a JavaScript string encoded in WTF-8.
func (b *Buffer) WriteStringBytes(poller poll.Poller, s []byte) {
	checkCanonicalBytes(s)
	if startsWithLow(s) {
		if hi, ok := b.endsWithHigh(); ok {
			if cap(b.buf)-len(b.buf) < 1 {
				b.growSlow(poller, 1)
			}
			lo := decodeSurrogate(s[1], s[2])
			b.completePair(hi, lo)
			s = s[3:]
		}
	}
	if len(s) == 0 {
		return
	}
	if len(s) > poll.Chunk && poller != nil && poller != poll.Bounded {
		for len(s) > poll.Chunk {
			if cap(b.buf)-len(b.buf) < poll.Chunk {
				b.growSlow(poller, poll.Chunk)
			}
			b.buf = append(b.buf, s[:poll.Chunk]...)
			s = s[poll.Chunk:]
			poller.Poll()
		}
		if cap(b.buf)-len(b.buf) < len(s) {
			b.growSlow(poller, len(s))
		}
	} else if cap(b.buf)-len(b.buf) < len(s) {
		b.growSlow(poller, len(s))
	} else if poller != nil && poller != poll.Bounded && len(s) >= poll.WorkThreshold {
		poll.Work(poller, len(s))
	}
	b.buf = append(b.buf, s...)
}

// String returns the built string.
func (b *Buffer) String(poller poll.Poller) String {
	checkCanonicalBytes(b.buf)
	if len(b.buf) == 0 {
		return ""
	}
	if poller == nil || poller == poll.Bounded || len(b.buf) <= poll.Chunk {
		if len(b.buf) >= poll.WorkThreshold {
			poll.BeforeAllocBytes(poller, int64(len(b.buf)))
		}
		return String(b.buf)
	}
	var sb poll.StringBuilder
	sb.Grow(poller, len(b.buf))
	sb.Write(poller, b.buf)
	return String(sb.String())
}

// LimitedBuffer wraps [Buffer] with a hard WTF-8 byte limit so callers cannot allocate past
// the limit or confuse UTF-16 code unit counts with WTF-8 byte lengths.
type LimitedBuffer struct {
	Buffer
	Limit int
}

func runeLen(r rune) int {
	switch {
	case uint32(r) < 0x80:
		return 1
	case uint32(r) < 0x800:
		return 2
	case uint32(r) < 0x10000:
		return 3
	case uint32(r) <= utf8.MaxRune:
		return 4
	default:
		return 3
	}
}

// Grow reserves room for up to n more bytes without exceeding b.Limit.
func (b *LimitedBuffer) Grow(poller poll.Poller, n int) {
	if n <= 0 {
		return
	}
	room := b.Limit - len(b.buf)
	if room <= 0 {
		return
	}
	if n > room {
		n = room
	}
	if cap(b.buf)-len(b.buf) < n {
		newCap := b.Limit
		if cap(b.buf) <= (b.Limit-n)/2 {
			newCap = 2*cap(b.buf) + n
		}
		buf := poll.MakeSliceCap[byte](poller, len(b.buf), newCap)
		poll.Copy(poller, buf, b.buf)
		b.buf = buf
	}
}

// TryWriteString appends s to b when the resulting WTF-8 byte length does not exceed b.Limit.
func (b *LimitedBuffer) TryWriteString(poller poll.Poller, s String) bool {
	add := len(s)
	if startsWithLow(s) && endsWithHigh(b.buf) {
		add -= 2
	}
	if add > b.Limit-len(b.buf) {
		return false
	}
	b.WriteString(poller, s)
	return true
}

// TryWriteStringBytes appends the WTF-8 bytes p to b when the resulting WTF-8 byte length does
// not exceed b.Limit.
func (b *LimitedBuffer) TryWriteStringBytes(poller poll.Poller, p []byte) bool {
	add := len(p)
	if startsWithLow(p) && endsWithHigh(b.buf) {
		add -= 2
	}
	if add > b.Limit-len(b.buf) {
		return false
	}
	b.WriteStringBytes(poller, p)
	return true
}

// TryWriteRepeated appends count copies of s to b when the resulting WTF-8 byte length does
// not exceed b.Limit, calling poller periodically on large repetitions when poller is non-nil.
func (b *LimitedBuffer) TryWriteRepeated(poller poll.Poller, s String, count int) bool {
	if count <= 0 || len(s) == 0 {
		return true
	}
	first := int64(len(s))
	if startsWithLow(s) && endsWithHigh(b.buf) {
		first -= 2
	}
	step := int64(len(s))
	joins := JoinsPair(s, s)
	if joins {
		step -= 2
	}
	room := int64(b.Limit - len(b.buf))
	if first > room || (count > 1 && int64(count-1) > (room-first)/step) {
		return false
	}
	if joins || len(s) > pollChunk {
		var written int
		for range count {
			if written >= pollChunk && poller != nil {
				poller.Poll()
				written = 0
			}
			for rest := s; len(rest) > 0; {
				if written >= pollChunk && poller != nil {
					poller.Poll()
					written = 0
				}
				end := ChunkEnd(rest, pollChunk)
				b.WriteString(poller, rest[:end])
				written += end
				rest = rest[end:]
			}
		}
		return true
	}
	b.WriteString(poller, s)
	n := (count - 1) * len(s)
	if n == 0 {
		return true
	}
	b.Grow(poller, min(n, pollChunk))
	start := len(b.buf)
	b.buf = append(b.buf, s...)
	maxChunk := max((pollChunk/len(s))*len(s), len(s))
	for w := len(s); w < n; w = len(b.buf) - start {
		if poller != nil && w >= pollChunk {
			poller.Poll()
		}
		chunk := min(w, n-w, maxChunk)
		if cap(b.buf)-len(b.buf) < chunk {
			b.Grow(poller, chunk)
		}
		b.buf = append(b.buf, b.buf[start:start+chunk]...)
	}
	return true
}

// Builder builds a string from code points and strings. A Builder cannot be reset for reuse
// as a [Buffer] can. The zero value is an empty builder. A Builder must not be copied after
// its first use.
type Builder struct {
	sb strings.Builder

	// high is the lone high surrogate that ends the contents when hasHigh is set. It is not in
	// sb yet, so that a low surrogate written next can combine with it.
	high    rune
	hasHigh bool
}

// grow reserves room for n more bytes.
func (b *Builder) grow(n int) {
	//ekuma:bounded-stdlib internal builder growth; LimitedBuilder caps growth to Limit
	b.sb.Grow(n)
}

// Cap returns the capacity of the builder's underlying byte slice.
func (b *Builder) Cap() int {
	return b.sb.Cap()
}

// Len returns the number of bytes written so far.
func (b *Builder) Len() int {
	if b.hasHigh {
		return b.sb.Len() + 3
	}
	return b.sb.Len()
}

func (b *Builder) flushHigh() {
	if b.hasHigh {
		var buf [utf8.UTFMax]byte
		b.sb.Write(AppendRune(buf[:0], b.high))
		b.hasHigh = false
	}
}

// WriteByte appends the ASCII byte c.
func (b *Builder) WriteByte(c byte) error {
	b.flushHigh()
	return b.sb.WriteByte(c)
}

// WriteRune appends the code point r, which may be a surrogate.
func (b *Builder) WriteRune(r rune) {
	b.writeRune(r)
}

// WriteUnit appends the UTF-16 code unit u, combining a high surrogate followed by a low one.
func (b *Builder) WriteUnit(u uint16) {
	b.writeRune(rune(u))
}

// writeRune appends the code point r, which may be a surrogate.
func (b *Builder) writeRune(r rune) {
	if b.hasHigh && IsLowSurrogate(r) {
		b.hasHigh = false
		b.sb.WriteRune(combine(b.high, r))
		return
	}
	b.flushHigh()
	if IsHighSurrogate(r) {
		b.high, b.hasHigh = r, true
		return
	}
	var buf [utf8.UTFMax]byte
	b.sb.Write(AppendRune(buf[:0], r))
}

// WriteString appends the JavaScript string s.
func (b *Builder) WriteString(s String) {
	checkCanonical(s)
	if s == "" {
		return
	}
	if b.hasHigh {
		if startsWithLow(s) {
			lo := decodeSurrogate(s[1], s[2])
			b.hasHigh = false
			b.sb.WriteRune(combine(b.high, lo))
			s = s[3:]
		} else {
			b.flushHigh()
		}
	}
	if endsWithHigh(s) {
		n := len(s)
		//ekuma:bounded-stdlib internal builder write; LimitedBuilder caps growth to Limit and callers chunk large inputs
		b.sb.WriteString(string(s[:n-3]))
		b.high = decodeSurrogate(s[n-2], s[n-1])
		b.hasHigh = true
		return
	}
	//ekuma:bounded-stdlib internal builder write; LimitedBuilder caps growth to Limit and callers chunk large inputs
	b.sb.WriteString(string(s))
}

// maxBuilderSlack is the largest builder capacity that [Builder.OwnString] keeps behind a
// short result without copying it into a right-sized string.
const maxBuilderSlack = 64

// OwnString returns the built string and the capacity in bytes of its backing allocation.
func (b *Builder) OwnString(p poll.Poller) (String, int) {
	if b.hasHigh {
		b.flushHigh()
	}
	s := b.sb.String()
	if p != nil && len(s) <= poll.Interval {
		if n := max(len(s), b.sb.Cap()); n >= poll.WorkThreshold {
			poll.BeforeAllocBytes(p, int64(min(n, poll.Interval)))
		}
	}
	if b.sb.Cap() > maxBuilderSlack && len(s) <= b.sb.Cap()/4 {
		res := String(Clone(p, s))
		checkCanonical(res)
		return res, len(res)
	}
	res := String(s)
	checkCanonical(res)
	return res, b.sb.Cap()
}

// BackedString returns the built string as a BackedString, detaching when required by its capacity.
func (b *Builder) BackedString(p poll.Poller) BackedString {
	s, c := b.OwnString(p)
	return NewBackedString(p, string(s), c)
}

// String returns the built string without modifying b.
func (b *Builder) String() String {
	if b.hasHigh {
		var buf [utf8.UTFMax]byte
		//ekuma:bounded-alloc non-mutating snapshot appends at most 3-byte lone high surrogate; large callers use OwnString
		res := String(b.sb.String() + string(AppendRune(buf[:0], b.high)))
		checkCanonical(res)
		return res
	}
	res := String(b.sb.String())
	checkCanonical(res)
	return res
}

// LimitedBuilder wraps [Builder] with a hard WTF-8 byte limit so callers cannot allocate past
// the limit or confuse UTF-16 code unit counts with WTF-8 byte lengths.
type LimitedBuilder struct {
	Builder
	Limit    int
	unpolled int
}

func (b *LimitedBuilder) chargeGrowth(poller poll.Poller, need int) {
	if need <= b.Cap()-b.Len() {
		return
	}
	b.chargeGrowthSlow(poller, need)
}

//go:noinline
func (b *LimitedBuilder) chargeGrowthSlow(poller poll.Poller, need int) {
	poll.BeforeAllocBytes(poller, int64(b.Cap())*2+int64(need))
}

// Grow reserves room for up to n more bytes, clamped to the remaining space in b.Limit.
func (b *LimitedBuilder) Grow(poller poll.Poller, n int) {
	if n <= 0 {
		return
	}
	if room := b.Limit - b.Len(); n > room {
		n = room
	}
	if n > 0 {
		b.chargeGrowth(poller, n)
		b.Builder.grow(n)
	}
}

// TryWriteString appends s if the result fits in b.Limit.
func (b *LimitedBuilder) TryWriteString(poller poll.Poller, s String) bool {
	if !fitsString(b, s) {
		return false
	}
	if len(s) < poll.Interval-b.unpolled {
		b.chargeGrowth(poller, len(s))
		b.unpolled += len(s)
		b.WriteString(s)
		return true
	}
	writeString(poller, b, s)
	return true
}

// TryWriteStringBytes appends the WTF-8 bytes p if the result fits in b.Limit.
func (b *LimitedBuilder) TryWriteStringBytes(poller poll.Poller, p []byte) bool {
	if !fitsString(b, p) {
		return false
	}
	writeString(poller, b, p)
	return true
}

// TryWriteByte appends the ASCII byte c if the result fits in b.Limit.
func (b *LimitedBuilder) TryWriteByte(poller poll.Poller, c byte) bool {
	if b.Len() >= b.Limit {
		return false
	}
	b.chargeGrowth(poller, 1)
	b.WriteByte(c)
	b.unpolled++
	if b.unpolled >= poll.Interval {
		b.unpolled = 0
		if poller != nil {
			poller.Poll()
		}
	}
	return true
}

func fitsString[S ~string | ~[]byte](b *LimitedBuilder, s S) bool {
	add := len(s)
	if b.hasHigh && startsWithLow(s) {
		add -= 2
	}
	return add <= b.Limit-b.Len()
}

func writeString[S ~string | ~[]byte](poller poll.Poller, b *LimitedBuilder, s S) {
	for len(s) >= poll.Interval-b.unpolled {
		end := ChunkEnd(s, poll.Interval-b.unpolled)
		b.chargeGrowth(poller, end)
		b.WriteString(String(s[:end]))
		s = s[end:]
		b.unpolled = 0
		if poller != nil {
			poller.Poll()
		}
	}
	b.chargeGrowth(poller, len(s))
	b.unpolled += len(s)
	b.WriteString(String(s))
}

// TryWriteRepeated appends count copies of s to b when the resulting WTF-8 byte length does
// not exceed b.Limit.
func (b *LimitedBuilder) TryWriteRepeated(poller poll.Poller, s String, count int) bool {
	if count <= 0 || len(s) == 0 {
		return true
	}
	first := int64(len(s))
	if b.hasHigh && startsWithLow(s) {
		first -= 2
	}
	step := int64(len(s))
	joins := JoinsPair(s, s)
	if joins {
		step -= 2
	}
	room := int64(b.Limit - b.Len())
	if first > room || (count > 1 && int64(count-1) > (room-first)/step) {
		return false
	}
	if joins || len(s) > pollChunk {
		for range count {
			writeString(poller, b, s)
		}
		return true
	}
	writeString(poller, b, s)
	rem := count - 1
	if rem == 0 {
		return true
	}
	copiesPerChunk := min(rem, max(1, pollChunk/len(s)))
	chunk := s
	if copiesPerChunk > 1 {
		//ekuma:bounded-chunk builds repeated chunk bounded by pollChunk
		chunk = String(strings.Repeat(string(s), copiesPerChunk))
	}
	for rem >= copiesPerChunk {
		writeString(poller, b, chunk)
		rem -= copiesPerChunk
	}
	if rem > 0 {
		writeString(poller, b, chunk[:rem*len(s)])
	}
	return true
}

// TryWriteRune appends the code point r to b when the resulting WTF-8 byte length does not
// exceed b.Limit.
func (b *LimitedBuilder) TryWriteRune(poller poll.Poller, r rune) bool {
	add := runeLen(r)
	if b.hasHigh && IsLowSurrogate(r) {
		add = 1
	}
	if add > b.Limit-b.Len() {
		return false
	}
	b.chargeGrowth(poller, add)
	b.writeRune(r)
	b.unpolled += add
	if b.unpolled >= poll.Interval {
		b.unpolled = 0
		if poller != nil {
			poller.Poll()
		}
	}
	return true
}

// TryWriteUnit appends the UTF-16 code unit u to b when the resulting WTF-8 byte length does
// not exceed b.Limit.
func (b *LimitedBuilder) TryWriteUnit(poller poll.Poller, u uint16) bool {
	return b.TryWriteRune(poller, rune(u))
}

// FromUTF16 returns the string with the code units u.
func FromUTF16(u []uint16) String {
	var b Buffer
	b.Grow(poll.Noop{}, len(u))
	//ekuma:bounded-loop low-level UTF-16 conversion primitive; callers chunk large slices
	for _, c := range u {
		b.WriteUnit(poll.Noop{}, c)
	}
	return b.String(poll.Noop{})
}

// AppendUTF16 appends the code units of s to u.
func AppendUTF16(u []uint16, s String) []uint16 {
	//ekuma:bounded-loop low-level UTF-16 conversion primitive; callers chunk large slices
	for i := 0; i < len(s); {
		if b := s[i]; b < 0x80 {
			u = append(u, uint16(b))
			i++
			continue
		}
		r, size := DecodeRune(s[i:])
		i += size
		if r < supplementaryMin {
			u = append(u, uint16(r))
			continue
		}
		r -= supplementaryMin
		u = append(u, uint16(surrogateMin+r>>10), uint16(lowSurrogateMin+r&0x3FF))
	}
	return u
}
