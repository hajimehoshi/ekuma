// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// ConcatCount counts the concatenations in a row that made a string, each count up to
// [BufferAfter]: in its low bits those whose left operand was the result of the one before, from
// [prependShift] on those whose right operand was, and above those the two-sided steps
// ([ConcatCount.Both]).
type ConcatCount uint8

const (
	// BufferAfter is the number of concatenations in a row after which the next one makes its
	// result the tail, the head or both ends of a builder.
	BufferAfter ConcatCount = 3

	// MinBufferedLength is the smallest length in bytes of a string that is the tail, the head or
	// both ends of a builder.
	MinBufferedLength = 32

	// MaxStackConcatBytes bounds scratch space for multi-part concatenation.
	MaxStackConcatBytes = 64

	prependShift = 2
	bothShift    = 4
)

// Each count must fit in its part of ConcatCount.
const _ uint = 1<<prependShift - 1 - uint(BufferAfter)

// Appends returns the number of concatenations in a row each onto the result of the one before
// as its left operand.
func (c ConcatCount) Appends() ConcatCount {
	return c & (1<<prependShift - 1)
}

// Prepends returns the number of concatenations in a row each onto the result of the one before
// as its right operand.
func (c ConcatCount) Prepends() ConcatCount {
	return (c >> prependShift) & (1<<prependShift - 1)
}

// Both returns the number of two-sided concatenation steps in a row.
func (c ConcatCount) Both() ConcatCount {
	return (c >> bothShift) & (1<<prependShift - 1)
}

// StringBuf is a byte buffer shared by a chain of concatenated strings; bytes below sharedLen are immutable.
type StringBuf struct {
	buf       []byte
	sharedLen int
}

// markShared records that the first n bytes of b are referenced by a shared string and must not be
// overwritten in place.
func (b *StringBuf) markShared(n int) {
	if n > b.sharedLen {
		b.sharedLen = n
	}
}

// CanRewriteTail reports whether the last n bytes of b are not referenced by any shared string.
func (b *StringBuf) CanRewriteTail(n int) bool {
	return len(b.buf)-n >= b.sharedLen
}

// WriteJoinedPair replaces the trailing high surrogate in b with the combined supplementary code
// point formed with the leading low surrogate of y, and appends the rest of y.
func (b *StringBuf) WriteJoinedPair(p *Poller, y wtf8.String) {
	need := len(y) - 2
	if need > cap(b.buf)-len(b.buf) {
		if cap(b.buf) < maxDoubleCap {
			if p != nil && len(b.buf)+need > PollChunk {
				p.Poll()
			}
			b.growDouble(need)
		} else {
			b.Grow(p, need)
		}
	}
	b.buf = wtf8.AppendJoinedPair(b.buf, y)
}

func (b *StringBuf) Len() int {
	return len(b.buf)
}

func (b *StringBuf) Room() int {
	return cap(b.buf)
}

func (b *StringBuf) Extend(n int) []byte {
	b.buf = b.buf[:n]
	return b.buf
}

func (b *StringBuf) Grow(p *Poller, n int) {
	if cap(b.buf)-len(b.buf) >= n {
		return
	}
	if p != nil && len(b.buf)+n > PollChunk {
		p.Poll()
	}
	if len(b.buf) <= PollChunk {
		b.buf = slices.Grow(b.buf, n)
		return
	}
	newCap := max(cap(b.buf)+cap(b.buf)/2, len(b.buf)+n)
	if newCap > limits.MaxStringLength && len(b.buf)+n <= limits.MaxStringLength {
		newCap = limits.MaxStringLength
	}
	nb := make([]byte, len(b.buf), newCap)
	Copy(p, nb, b.buf)
	b.buf = nb
	b.sharedLen = 0
}

// maxDoubleCap is the capacity limit below which StringBuf doubles on growth.
const maxDoubleCap = 1 << 20

func (b *StringBuf) growDouble(need int) {
	newCap := max(cap(b.buf)*2, len(b.buf)+need)
	if newCap > limits.MaxStringLength && len(b.buf)+need <= limits.MaxStringLength {
		newCap = limits.MaxStringLength
	}
	nb := make([]byte, len(b.buf), newCap)
	copy(nb, b.buf)
	b.buf = nb
	b.sharedLen = 0
}

func (b *StringBuf) WriteString(p *Poller, s string) {
	if len(s) <= PollChunk && cap(b.buf)-len(b.buf) >= len(s) {
		b.buf = append(b.buf, s...)
		return
	}
	if len(s) > cap(b.buf)-len(b.buf) {
		if cap(b.buf) < maxDoubleCap {
			if p != nil && len(b.buf)+len(s) > PollChunk {
				p.Poll()
			}
			b.growDouble(len(s))
		} else {
			b.Grow(p, len(s))
		}
	}
	oldLen := len(b.buf)
	b.buf = b.buf[:oldLen+len(s)]
	copyString(p, b.buf[oldLen:], s)
}

func (b *StringBuf) Write(poller *Poller, p []byte) {
	if len(p) <= PollChunk && cap(b.buf)-len(b.buf) >= len(p) {
		b.buf = append(b.buf, p...)
		return
	}
	if len(p) > cap(b.buf)-len(b.buf) {
		if cap(b.buf) < maxDoubleCap {
			if poller != nil && len(b.buf)+len(p) > PollChunk {
				poller.Poll()
			}
			b.growDouble(len(p))
		} else {
			b.Grow(poller, len(p))
		}
	}
	oldLen := len(b.buf)
	b.buf = b.buf[:oldLen+len(p)]
	Copy(poller, b.buf[oldLen:], p)
}

func (b *StringBuf) writeByte(c byte) error {
	if cap(b.buf) == len(b.buf) && cap(b.buf) < maxDoubleCap {
		b.growDouble(1)
	}
	b.buf = append(b.buf, c)
	return nil
}

func (b *StringBuf) String() string {
	return unsafe.String(unsafe.SliceData(b.buf), len(b.buf))
}

// ReversedBuilder holds the reversed contents of the reversed strings made from it.
type ReversedBuilder struct {
	sb     StringBuf
	poller *Poller
}

func (b *ReversedBuilder) Grow(p *Poller, n int) {
	if p != nil {
		b.poller = p
	}
	b.sb.Grow(p, n)
}
func (b *ReversedBuilder) WriteString(p *Poller, s string) {
	if p != nil {
		b.poller = p
	}
	b.sb.WriteString(p, s)
}
func (b *ReversedBuilder) Write(poller *Poller, p []byte) {
	if poller != nil {
		b.poller = poller
	}
	b.sb.Write(poller, p)
}
func (b *ReversedBuilder) WriteByte(c byte) error { return b.sb.writeByte(c) }
func (b *ReversedBuilder) String() string         { return b.sb.String() }
func (b *ReversedBuilder) WriteReversed(p *Poller, s wtf8.String) {
	if p != nil {
		b.poller = p
	}
	writeReversed(p, &b.sb, s)
}

// CanPrepend reports whether b has room for another n bytes without growing.
func (b *ReversedBuilder) CanPrepend(n int) bool {
	return n <= cap(b.sb.buf)-len(b.sb.buf)
}

// CanRewriteHead reports whether the last n reversed bytes of b (the logical head) are not
// referenced by any shared string.
func (b *ReversedBuilder) CanRewriteHead(n int) bool {
	return b.sb.CanRewriteTail(n)
}

// WriteJoinedPair replaces the trailing reversed low surrogate in b with the reversed supplementary
// code point formed with the high surrogate at the logical end of y, and writes the rest of y.
func (b *ReversedBuilder) WriteJoinedPair(p *Poller, y wtf8.String, reversed bool) {
	need := len(y) - 2
	if need > cap(b.sb.buf)-len(b.sb.buf) {
		if cap(b.sb.buf) < maxDoubleCap {
			if p != nil && len(b.sb.buf)+need > PollChunk {
				p.Poll()
			}
			b.sb.growDouble(need)
		} else {
			b.sb.Grow(p, need)
		}
	}
	n := len(b.sb.buf)
	lo := [3]byte{b.sb.buf[n-1], b.sb.buf[n-2], b.sb.buf[n-3]}
	var hi [3]byte
	if reversed {
		hi = [3]byte{y[2], y[1], y[0]}
	} else {
		hi = [3]byte{y[len(y)-3], y[len(y)-2], y[len(y)-1]}
	}
	var enc [4]byte
	wtf8.JoinPairBytes(&enc, hi, lo)
	b.sb.buf = append(b.sb.buf[:n-3], enc[3], enc[2], enc[1], enc[0])
	if reversed {
		b.sb.WriteString(p, string(y[3:]))
	} else {
		writeReversed(p, &b.sb, y[:len(y)-3])
	}
}

// ShortStringsJoinPair reports whether the unreversed strings form a surrogate pair at their join.
func ShortStringsJoinPair(a Value, aN int, b Value, bN int) bool {
	if aN < 3 || bN < 3 {
		return false
	}
	tail := math.Float64bits(a.n) >> (8 * (aN - 3))
	return tail&0xf0ff == 0xa0ed && math.Float64bits(b.n)&0xf0ff == 0xb0ed
}

// NextCount returns the [ConcatCount] of the result of a concatenation without a builder whose
// left and right operands have the counts ca and cb.
func NextCount(ca, cb ConcatCount) ConcatCount {
	both := max(ca.Both(), cb.Both())
	if ca.Both() > 0 || cb.Both() > 0 || ca.Prepends() > ca.Appends() || cb.Appends() > cb.Prepends() {
		both = min(both+1, BufferAfter)
	}
	return min(ca.Appends()+1, BufferAfter) | min(cb.Prepends()+1, BufferAfter)<<prependShift | both<<bothShift
}

// NextWrapCount returns the [ConcatCount] of a three-part wrap (pre + mid + suf).
func NextWrapCount(ca, cm, cb ConcatCount) ConcatCount {
	both := min(max(ca.Both(), cm.Both(), cb.Both())+1, BufferAfter)
	return min(ca.Appends()+1, BufferAfter) | min(cb.Prepends()+1, BufferAfter)<<prependShift | both<<bothShift
}

// TailBuilder returns the builder whose tail the string o is, or nil.
func TailBuilder(o *Object) *StringBuf {
	if ValidateExec && o.kind != KindString {
		panic("storage: TailBuilder on non-string")
	}
	if p := o.stringBuilder(); p != nil && o.flags&objReversed == 0 {
		if sb := (*StringBuf)(p); len(sb.buf) == len(o.RawString()) {
			return sb
		}
	}
	return nil
}

// HeadBuilder returns the builder whose head the string o is, or nil.
func HeadBuilder(o *Object) *ReversedBuilder {
	if ValidateExec && o.kind != KindString {
		panic("storage: HeadBuilder on non-string")
	}
	if p := o.stringBuilder(); p != nil && o.flags&objReversed != 0 {
		if rb := (*ReversedBuilder)(p); len(rb.sb.buf) == len(o.RawString()) {
			return rb
		}
	}
	return nil
}

// MarkExclusive marks o as a new builder tail or head owned by one variable's register.
func (o *Object) MarkExclusive() {
	if ValidateExec && (o.kind != KindString && o.kind != KindBigInt || o.isShortPlaceholder()) {
		panic("storage: MarkExclusive on non-string/BigInt or short-string placeholder")
	}
	o.flags |= objExclusive
}

// Share clears [objExclusive] of o, which must be a string or BigInt.
func (o *Object) Share() {
	if ValidateExec && (o.kind != KindString && o.kind != KindBigInt || o.isShortPlaceholder()) {
		panic("storage: Share on non-string/BigInt or short-string placeholder")
	}
	o.flags &^= objExclusive
}

// Seal makes an exclusive string or BigInt safe to share.
func (v Value) Seal() {
	if o := v.o; o != nil && (o.kind == KindString || o.kind == KindBigInt) && o.flags&objExclusive != 0 {
		o.Share()
	}
}

// ExtendExclusive makes the string o, which is marked [objExclusive] and was the tail of sb, hold
// the contents of sb after strings were appended to them. ascii reports whether the appended
// strings are ASCII.
func (o *Object) ExtendExclusive(poller poll.Poller, sb *StringBuf, ascii bool) {
	if ValidateExec && (o.flags&(objExclusive|objInterned|objReversed|objASCIIKnown) != objExclusive|objASCIIKnown || o.length != 0 || o.stringBuilder() != unsafe.Pointer(sb)) {
		panic("storage: ExtendExclusive of a string that is not an exclusive tail")
	}
	if sb.Room() >= minDetachParentBytes {
		o.flags &^= objOwnedText
	}
	o.extendExclusive(poller, wtf8.String(sb.String()), ascii)
}

// ExtendExclusiveJoined updates the exclusive tail o after a surrogate pair was joined in place in sb.
func (o *Object) ExtendExclusiveJoined(poller poll.Poller, sb *StringBuf, oldLen int, appended wtf8.String) {
	if ValidateExec && (o.flags&(objExclusive|objInterned|objReversed|objASCIIKnown) != objExclusive|objASCIIKnown || o.length != 0 || o.stringBuilder() != unsafe.Pointer(sb)) {
		panic("storage: ExtendExclusiveJoined of a string that is not an exclusive tail")
	}
	if sb.Room() >= minDetachParentBytes {
		o.flags &^= objOwnedText
	}
	o.setRawString(wtf8.String(sb.String()))
	o.flags &^= objASCII
	if m := o.meta(); m != nil {
		if m.length != 0 {
			m.length += int32(wtf8.Len(poller, appended))
		}
		if int(m.cursor.byte) >= oldLen-3 {
			m.cursor = stringPos{}
		}
	}
}

// ExtendHeadExclusive updates the exclusive string o to the current contents of rb.
func (o *Object) ExtendHeadExclusive(poller poll.Poller, rb *ReversedBuilder, ascii bool) {
	if ValidateExec && (o.flags&(objExclusive|objInterned|objReversed|objASCIIKnown) != objExclusive|objReversed|objASCIIKnown || o.length != 0 || o.stringBuilder() != unsafe.Pointer(rb)) {
		panic("storage: ExtendHeadExclusive of a string that is not an exclusive head")
	}
	if rb.sb.Room() >= minDetachParentBytes {
		o.flags &^= objOwnedText
	}
	o.extendExclusive(poller, wtf8.String(rb.sb.String()), ascii)
}

// ExtendHeadExclusiveJoined updates the exclusive reversed head o after a surrogate pair was joined in place in rb.
func (o *Object) ExtendHeadExclusiveJoined(rb *ReversedBuilder, prependedUnits int) {
	if ValidateExec && (o.flags&(objExclusive|objInterned|objReversed|objASCIIKnown) != objExclusive|objReversed|objASCIIKnown || o.length != 0 || o.stringBuilder() != unsafe.Pointer(rb)) {
		panic("storage: ExtendHeadExclusiveJoined of a string that is not an exclusive head")
	}
	if rb.sb.Room() >= minDetachParentBytes {
		o.flags &^= objOwnedText
	}
	o.setRawString(wtf8.String(rb.sb.String()))
	o.flags &^= objASCII
	if m := o.meta(); m != nil && m.length != 0 {
		m.length += int32(prependedUnits)
	}
}

func (o *Object) extendExclusive(poller poll.Poller, s wtf8.String, ascii bool) {
	n := len(o.RawString())
	o.setRawString(s)
	if o.flags&objASCII != 0 {
		if !ascii {
			o.flags &^= objASCII
		}
		return
	}
	// Growth changes the length. A tail's UTF-16 positions stay valid, and a
	// reversed head caches only the length.
	if m := o.meta(); m != nil && m.length != 0 {
		m.length += int32(wtf8.Len(poller, s[n:]))
	}
}

// Unreverse makes the reversed string o hold its contents in order, polling poller on large strings.
func (o *Object) Unreverse(poller poll.Poller) {
	if ValidateExec && (o.kind != KindString || o.isShortPlaceholder()) {
		panic("storage: Unreverse on non-string or short-string placeholder")
	}
	raw := o.RawString()
	if poller == nil || len(raw) <= PollChunk {
		o.setRawString(o.readReversedString())
	} else {
		poller.Poll()
		buf := make([]byte, len(raw))
		for off := 0; off < len(raw); off += PollChunk {
			if off > 0 {
				poller.Poll()
			}
			n := min(PollChunk, len(raw)-off)
			reverseBytes(buf[off:off+n], raw[len(raw)-off-n:len(raw)-off])
		}
		o.setRawString(wtf8.String(unsafe.String(unsafe.SliceData(buf), len(buf))))
	}
	o.flags &^= objReversed
	o.ClearBuilder()
}

// readReversedString returns the contents of the reversed string o in order without mutating o.
func (o *Object) readReversedString() wtf8.String {
	raw := o.RawString()
	buf := make([]byte, len(raw))
	reverseBytes(buf, raw)
	return wtf8.String(unsafe.String(unsafe.SliceData(buf), len(buf)))
}

// sameStrings reports whether the strings a and b have the same contents.
func sameStrings(a, b *Object) bool {
	// A reversed string has as many bytes as its contents.
	if len(a.RawString()) != len(b.RawString()) {
		return false
	}
	if a.flags&b.flags&objReversed != 0 {
		return a.RawString() == b.RawString()
	}
	return a.String() == b.String()
}

// sameStringsUnpolled reports whether the strings a and b have the same contents without
// mutating or polling reversed strings.
func sameStringsUnpolled(a, b *Object) bool {
	rawA, rawB := a.RawString(), b.RawString()
	if len(rawA) != len(rawB) {
		return false
	}
	if (a.flags^b.flags)&objReversed == 0 {
		return rawA == rawB
	}
	n := len(rawA)
	for i := range n {
		if rawA[i] != rawB[n-1-i] {
			return false
		}
	}
	return true
}

// JoinsPair reports whether the contents of two strings form a surrogate pair where they meet,
// so that their bytes do not simply concatenate. x and y are the [Value.RawString] of the strings,
// and xr and yr report whether they are reversed.
func JoinsPair(x wtf8.String, xr bool, y wtf8.String, yr bool) bool {
	if len(x) < 3 || len(y) < 3 {
		return false
	}
	end := [3]byte{x[len(x)-3], x[len(x)-2], x[len(x)-1]}
	if xr {
		end = [3]byte{x[2], x[1], x[0]}
	}
	start := [3]byte{y[0], y[1], y[2]}
	if yr {
		start = [3]byte{y[len(y)-1], y[len(y)-2], y[len(y)-3]}
	}
	return wtf8.JoinsPair(wtf8.String(end[:]), wtf8.String(start[:]))
}

// writeReversed appends the bytes of s to sb in reverse order, polling p periodically.
func writeReversed(p *Poller, sb *StringBuf, s wtf8.String) {
	var buf [256]byte
	var done int
	for len(s) > 0 {
		n := min(len(s), len(buf))
		reverseBytes(buf[:n], s[len(s)-n:])
		sb.Write(p, buf[:n])
		s = s[:len(s)-n]
		done += n
		if done >= PollChunk {
			done = 0
			if p != nil {
				p.Poll()
			}
		}
	}
}

func copyString[S ~string](p *Poller, dst []byte, src S) {
	for len(src) > PollChunk && len(dst) > PollChunk {
		copy(dst, src[:PollChunk])
		dst, src = dst[PollChunk:], src[PollChunk:]
		if p != nil {
			p.Poll()
		}
	}
	copy(dst, src)
}

// reverseBytes sets dst to the bytes of src in reverse order. dst and src have the same length.
func reverseBytes(dst []byte, src wtf8.String) {
	n := len(src)
	i := 0
	for ; i+8 <= n; i += 8 {
		w := src[n-i-8 : n-i]
		binary.BigEndian.PutUint64(dst[i:], uint64(w[0])|uint64(w[1])<<8|uint64(w[2])<<16|uint64(w[3])<<24|
			uint64(w[4])<<32|uint64(w[5])<<40|uint64(w[6])<<48|uint64(w[7])<<56)
	}
	for ; i < n; i++ {
		dst[i] = src[n-1-i]
	}
}

func flatASCIIString(v Value) bool {
	if !v.IsString() || v.o.flags&objReversed != 0 {
		return false
	}
	if v.StringByteLength() <= shortstrings.MaxBytes {
		return shortstrings.IsASCII(math.Float64bits(v.n))
	}
	return v.o.flags&(objASCIIKnown|objASCII) == objASCIIKnown|objASCII
}

// NewConcatenatedString returns the string s, which is longer than a short string, with the
// concatenation count count.
func (r *RealmPart) NewConcatenatedString(s wtf8.String, count ConcatCount) Value {
	return r.newConcatenatedString(s, count, len(s) < minDetachParentBytes)
}

// NewConcatenatedBuilderString returns the contents of sb, which must be longer than a short
// string, with the concatenation count count.
func (r *RealmPart) NewConcatenatedBuilderString(sb *strings.Builder, count ConcatCount) Value {
	raw := sb.String()
	c := sb.Cap()
	if c > maxBuilderSlack && len(raw) <= c/4 {
		raw = strings.Clone(raw)
		c = len(raw)
	}
	return r.newConcatenatedString(wtf8.String(raw), count, c < minDetachParentBytes)
}

func (r *RealmPart) newConcatenatedString(s wtf8.String, count ConcatCount, owned bool) Value {
	var flags uint8
	if owned {
		flags = objOwnedText
	}
	return Value{
		o: newText(&textObject{
			kind:       KindString,
			flags:      flags,
			pinned:     uint8(count),
			shape:      sharedStringShape,
			text:       s,
			objectTail: &zeroTail,
		}),
	}
}

func asciiFlags(ascii bool) uint8 {
	if ascii {
		return objASCIIKnown | objASCII
	}
	return objASCIIKnown
}

// NewTailString returns the contents of sb as its current tail.
func (r *RealmPart) NewTailString(sb *StringBuf, ascii bool) Value {
	return r.newTailString(wtf8.String(sb.String()), asciiFlags(ascii), sb)
}

func (r *RealmPart) newTailString(s wtf8.String, flags uint8, sb *StringBuf) Value {
	if sb.Room() < minDetachParentBytes {
		flags |= objOwnedText
	}
	return Value{
		o: newText(&textObject{
			kind:       KindString,
			flags:      flags,
			shape:      sharedStringShape,
			text:       s,
			builder:    unsafe.Pointer(sb),
			objectTail: &zeroTail,
		}),
	}
}

// ExtendTailASCII appends the unreversed ASCII string b to the ASCII builder tail a and returns
// the result: a itself when b is empty or when exclusive is set and a is marked [objExclusive],
// and a new tail otherwise. It reports false when it cannot append that way.
func (r *RealmPart) ExtendTailASCII(a *Object, b Value, exclusive bool) (Value, bool) {
	if a.flags&(objASCIIKnown|objASCII|objReversed) != objASCIIKnown|objASCII {
		return Value{}, false
	}
	sb := TailBuilder(a)
	if sb == nil {
		return Value{}, false
	}
	bo := b.o
	if bo == nil || bo.kind != KindString || bo.flags&objReversed != 0 {
		return Value{}, false
	}
	bLen := len(bo.RawString())
	if bLen == 0 {
		return Value{o: a}, true
	}
	old := len(sb.buf)
	if bLen > limits.MaxStringLength-old {
		return Value{}, false
	}
	switch {
	case bLen == 1:
		data := math.Float64bits(b.n)
		if data >= 0x80 {
			return Value{}, false
		}
		sb.writeByte(byte(data))
	case bLen <= shortstrings.MaxBytes:
		data := math.Float64bits(b.n)
		if !shortstrings.IsASCII(data) {
			return Value{}, false
		}
		if old+8 <= cap(sb.buf) {
			dst := sb.buf[:old+bLen]
			binary.LittleEndian.PutUint64(dst[old:old+8], data)
			sb.buf = dst
		} else {
			bytes := shortstrings.Bytes(data)
			sb.Write(&r.Space.Poller, bytes[:bLen])
		}
	default:
		if bo.flags&(objASCIIKnown|objASCII) != objASCIIKnown|objASCII {
			return Value{}, false
		}
		sb.WriteString(&r.Space.Poller, string(bo.RawString()))
	}
	if exclusive && a.flags&objExclusive != 0 {
		if sb.Room() >= minDetachParentBytes {
			a.flags &^= objOwnedText
		}
		a.setRawString(wtf8.String(sb.String()))
		return Value{o: a}, true
	}
	a.ClearBuilder()
	sb.markShared(old)
	return r.NewTailString(sb, true), true
}

// ConcatASCIIStringsFromArray joins first and the elements of the plain dense array arr when all
// parts are unreversed ASCII strings, and reports whether it did.
func (r *RealmPart) ConcatASCIIStringsFromArray(first Value, arr *Object) (Value, bool) {
	if arr.kind != KindArray || arr.flags&(objSparse|objExotic) != 0 || arr.isPacked() || int64(arr.length) != int64(len(arr.elems)) {
		return Value{}, false
	}
	return r.concatASCIIParts(first, true, arr.elems)
}

func (r *RealmPart) concatASCIIParts(first Value, hasFirst bool, elems []Value) (Value, bool) {
	var buf [256]byte
	written := 0
	appendPart := func(v Value) (int, bool) {
		o := v.o
		if o == nil || o.kind != KindString || o.flags&objReversed != 0 {
			return -1, false
		}
		m := len(o.RawString())
		if m == 0 {
			return 0, true
		}
		if m <= shortstrings.MaxBytes {
			data := math.Float64bits(v.n)
			if !shortstrings.IsASCII(data) {
				return -1, false
			}
			if written+m > len(buf) {
				return m, false
			}
			if m == 1 {
				buf[written] = byte(data)
			} else if written+8 <= len(buf) {
				binary.LittleEndian.PutUint64(buf[written:], data)
			} else {
				b := shortstrings.Bytes(data)
				copy(buf[written:], b[:m])
			}
			written += m
			return m, true
		}
		if o.flags&(objASCIIKnown|objASCII) != objASCIIKnown|objASCII {
			return -1, false
		}
		if written+m > len(buf) {
			return m, false
		}
		copy(buf[written:], o.RawString())
		written += m
		return m, true
	}

	overflowIdx := -1
	if hasFirst {
		m, ok := appendPart(first)
		if !ok {
			if m < 0 {
				return Value{}, false
			}
			overflowIdx = -2
		}
	}
	if overflowIdx == -1 {
		for i, e := range elems {
			r.PollAtIndex(int64(i))
			m, ok := appendPart(e)
			if !ok {
				if m < 0 {
					return Value{}, false
				}
				overflowIdx = i
				break
			}
		}
	}
	if overflowIdx == -1 {
		return r.NewASCIIStringBytes(buf[:written]), true
	}
	// Overflowed 256-byte stack buffer: validate remaining parts and build into exact-sized slice.
	total := int64(written)
	startIdx := overflowIdx
	if overflowIdx == -2 {
		total += int64(len(first.o.RawString()))
		startIdx = 0
	}
	for i, e := range elems[startIdx:] {
		r.PollAtIndex(int64(i))
		if !flatASCIIString(e) {
			return Value{}, false
		}
		total += int64(len(e.o.RawString()))
		if total > limits.MaxStringLength {
			return Value{}, false
		}
	}
	out := make([]byte, total)
	pos := copy(out, buf[:written])
	if overflowIdx == -2 {
		pos += poll.CopyString(&r.Poller, out[pos:], first.o.RawString())
	}
	for i, e := range elems[startIdx:] {
		r.PollAtIndex(int64(i))
		m := len(e.o.RawString())
		if m == 0 {
			continue
		}
		if m <= shortstrings.MaxBytes {
			b := shortstrings.Bytes(math.Float64bits(e.n))
			pos += copy(out[pos:], b[:m])
		} else {
			pos += poll.CopyString(&r.Poller, out[pos:], e.o.RawString())
		}
	}
	return r.newLongASCIIString(wtf8.String(unsafe.String(&out[0], len(out)))), true
}

// NewHeadString returns the contents of rb as its current head.
func (r *RealmPart) NewHeadString(rb *ReversedBuilder, ascii bool) Value {
	return r.newBufferedString(wtf8.String(rb.String()), asciiFlags(ascii)|objReversed, rb, nil)
}

// ExtendTailString replaces prev as the tail of sb. ascii describes the appended text.
func (r *RealmPart) ExtendTailString(prev *Object, sb *StringBuf, ascii bool) Value {
	prev.ClearBuilder()
	return r.extendTailString(prev, wtf8.String(sb.String()), asciiFlags(ascii && prev.IsASCII()), sb)
}

func (r *RealmPart) extendTailString(prev *Object, s wtf8.String, flags uint8, sb *StringBuf) Value {
	sb.markShared(len(prev.RawString()))
	if flags&objASCII == 0 {
		if m := prev.meta(); m != nil {
			meta := objectMeta{
				cursor: m.cursor,
			}
			if m.length != 0 {
				meta.length = m.length + int32(wtf8.Len(&r.Poller, s[len(prev.RawString()):]))
			}
			return r.newBufferedString(s, flags, sb, &meta)
		}
	}
	return r.newTailString(s, flags, sb)
}

// ExtendHeadString replaces prev as the head of rb. ascii describes the prepended text.
func (r *RealmPart) ExtendHeadString(prev *Object, rb *ReversedBuilder, ascii bool) Value {
	prev.ClearBuilder()
	return r.extendHeadString(prev, wtf8.String(rb.String()), asciiFlags(ascii && prev.IsASCII())|objReversed, rb)
}

func (r *RealmPart) extendHeadString(prev *Object, s wtf8.String, flags uint8, rb *ReversedBuilder) Value {
	rb.sb.markShared(len(prev.RawString()))
	if flags&objASCII == 0 {
		if m := prev.meta(); m != nil && m.length != 0 {
			meta := objectMeta{
				length: m.length + int32(wtf8.Len(&r.Poller, s[len(prev.RawString()):])),
			}
			return r.newBufferedString(s, flags, rb, &meta)
		}
	}
	return r.newBufferedString(s, flags, rb, nil)
}

func (r *RealmPart) newBufferedString(s wtf8.String, flags uint8, builder any, meta *objectMeta) Value {
	var b unsafe.Pointer
	switch x := builder.(type) {
	case *StringBuf:
		b = unsafe.Pointer(x)
	case *ReversedBuilder:
		b = unsafe.Pointer(x)
	}
	if ValidateExec {
		if _, ok := builder.(*ReversedBuilder); ok != (flags&objReversed != 0) {
			panic("storage: newBufferedString with a builder of the other direction")
		}
	}
	if meta == nil {
		return Value{
			o: newText(&textObject{
				kind:       KindString,
				flags:      flags,
				shape:      sharedStringShape,
				text:       s,
				builder:    b,
				objectTail: &zeroTail,
			}),
		}
	}
	// The metadata belongs only to this string, so both have the same lifetime.
	p := &struct {
		object textTailObject
		meta   objectMeta
	}{
		object: textTailObject{
			kind:    KindString,
			flags:   flags,
			shape:   sharedStringShape,
			text:    s,
			builder: b,
		},
		meta: *meta,
	}
	p.object.tail.ext = &p.meta
	return Value{o: p.object.init()}
}

// dequeBuf is a double-ended byte buffer shared by a chain of two-sided concatenated strings.
type dequeBuf struct {
	buf   []byte
	start int
	end   int
}

// NewDequeBuf returns a double-ended buffer sized for initialLen bytes centered with slack,
// polling p before allocating large buffers.
func NewDequeBuf(p *Poller, initialLen int) *dequeBuf {
	slack := max(initialLen/4, 64)
	c := min(max(64, initialLen+slack), limits.MaxStringLength)
	if p != nil && c > PollChunk {
		p.Poll()
	}
	start := (c - initialLen) / 2
	return &dequeBuf{
		buf:   make([]byte, c),
		start: start,
		end:   start,
	}
}

func (d *dequeBuf) stringValue() wtf8.String {
	if d.end == d.start {
		return ""
	}
	return wtf8.String(unsafe.String(&d.buf[d.start], d.end-d.start))
}

func (d *dequeBuf) grow(p *Poller, pre, suf int) {
	live := d.end - d.start
	total := pre + live + suf
	newCap := max(len(d.buf)+len(d.buf)/2, total+total/2, 64)
	if newCap > limits.MaxStringLength {
		newCap = max(total, limits.MaxStringLength)
	}
	if p != nil && newCap > PollChunk {
		p.Poll()
	}
	nb := make([]byte, newCap)
	newStart := (newCap - total) / 2
	Copy(p, nb[newStart+pre:], d.buf[d.start:d.end])
	d.buf = nb
	d.start = newStart + pre
	d.end = d.start + live
}

func (d *dequeBuf) Prepend(p *Poller, s wtf8.String) {
	if len(s) == 0 {
		return
	}
	if len(s) > d.start {
		d.grow(p, len(s), 0)
	}
	d.start -= len(s)
	copyString(p, d.buf[d.start:], s)
}

func (d *dequeBuf) Append(p *Poller, s wtf8.String) {
	if len(s) == 0 {
		return
	}
	if d.end+len(s) > len(d.buf) {
		d.grow(p, 0, len(s))
	}
	copyString(p, d.buf[d.end:], s)
	d.end += len(s)
}

func (d *dequeBuf) Wrap(p *Poller, pre, suf wtf8.String) {
	if len(pre) > d.start || d.end+len(suf) > len(d.buf) {
		d.grow(p, len(pre), len(suf))
	}
	if len(pre) > 0 {
		d.start -= len(pre)
		copyString(p, d.buf[d.start:], pre)
	}
	if len(suf) > 0 {
		copyString(p, d.buf[d.end:], suf)
		d.end += len(suf)
	}
}

// DequeBuilder returns the double-ended builder whose current contents are the string o, or nil.
func DequeBuilder(o *Object) *dequeBuf {
	if o.ext == nil {
		return nil
	}
	d, ok := o.ExtState().(*dequeBuf)
	if !ok || d == nil || d.end-d.start != len(o.RawString()) {
		return nil
	}
	return d
}

// NewDequeString returns a string backed by d.
func (r *RealmPart) NewDequeString(d *dequeBuf, ascii bool) Value {
	flags := uint8(objASCIIKnown)
	if ascii {
		flags |= objASCII
	}
	if cap(d.buf) < minDetachParentBytes {
		flags |= objOwnedText
	}
	p := &textTailObject{
		kind:  KindString,
		flags: flags,
		shape: sharedStringShape,
		text:  d.stringValue(),
	}
	p.tail.ext = d
	return Value{o: p.init()}
}
