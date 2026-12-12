// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"math/bits"
	"slices"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// The builder of a string that a concatenation made (see [storage.TailBuilder],
// [storage.HeadBuilder] and [storage.DequeBuilder]), or its concatenation count, tells how a
// concatenation onto it proceeds.
//
// A *storage.StringBuf whose contents are the string makes the string the tail of its builder: a
// concatenation onto it appends to the builder, and the result becomes the tail in its place.
// The strings made from one builder share its memory, and each keeps its contents, because a
// builder never changes bytes below its shared length (only an exclusive tail or head can rewrite
// its trailing surrogate in place). Only the tail refers to the builder, so that the
// earlier strings keep no more memory alive than they had when they were made.
//
// A *storage.ReversedBuilder whose contents are the str of a reversed string (see
// [storage.ObjReversed]) makes the string the head of its builder in the same way: a concatenation
// that prepends to it appends the prepended bytes in reverse order to the builder, and the result
// becomes the head in its place. Only a head refers to its builder.
//
// A *storage.DequeBuf whose contents are the string makes the string both ends of its builder: a
// concatenation that appends or prepends to it writes the other operand at that end of the
// builder, and the result becomes both ends in its place. Only the string at both ends refers to
// its builder. A concatenation makes such a builder when its result has at least
// [storage.MinBufferedLength] bytes and the two-sided count ([storage.ConcatCount.Both]) of an
// operand, or of the middle one of three, has reached [storage.BufferAfter].
//
// A storage.ConcatCount counts the concatenations in a row that made the string without a builder.

// Each count of a storage.ConcatCount must fit in its bits.
const _ uint = 1<<storage.PrependShift - 1 - uint(storage.BufferAfter)

const minExclusiveCapacity = 64

// Concat returns the concatenation of the strings a and b.
func (cx *ExecutionContext) Concat(a, b storage.Value) storage.Value {
	if sb := storage.TailBuilder(a.RawObject()); sb != nil {
		// An ASCII suffix cannot join a surrogate pair.
		if b.RawObject().Flags()&(storage.ObjASCIIKnown|storage.ObjASCII|storage.ObjReversed) == storage.ObjASCIIKnown|storage.ObjASCII {
			y := b.RawObject().RawString()
			if y == "" {
				return a
			}
			if len(y) > storage.MaxStringLength-len(a.RawObject().RawString()) {
				cx.ThrowRangeError("invalid string length")
			}
			sb.WriteString(string(y))
			return cx.extendTail(a.RawObject(), sb, true)
		}
		// A string of at most shortstrings.MaxBytes bytes holds them in b.RawBits(), and its object need not
		// know that they are ASCII.
		if data := b.RawBits(); shortstrings.IsASCII(data) {
			if n := b.StringByteLength(); n <= shortstrings.MaxBytes {
				if n == 0 {
					return a
				}
				if n > storage.MaxStringLength-len(a.RawObject().RawString()) {
					cx.ThrowRangeError("invalid string length")
					// ThrowRangeError does not return. Returning keeps b's bits out of what
					// Concat saves on entry.
					return storage.Undefined
				}
				bytes := shortstrings.Bytes(data)
				sb.Write(bytes[:n])
				return cx.extendTail(a.RawObject(), sb, true)
			}
		}
	}
	if b.RawObject().Flags()&storage.ObjReversed != 0 {
		if rb := storage.HeadBuilder(b.RawObject()); rb != nil {
			n, ok := cx.writeASCIIPrefix(rb, a, len(b.RawObject().RawString()))
			if ok {
				if n == 0 {
					return b
				}
				return cx.extendHead(b.RawObject(), rb, true)
			}
		}
	}
	aN := a.StringByteLength()
	if aN <= shortstrings.MaxBytes {
		if aN == 0 {
			return b
		}
		bN := b.StringByteLength()
		if bN == 0 {
			return a
		}
		if bN <= shortstrings.MaxBytes && aN+bN <= shortstrings.MaxBytes+2 &&
			(aN+bN <= shortstrings.MaxBytes || storage.ShortStringsJoinPair(a, aN, b, bN)) {
			if v, ok := cx.concatShort(a, aN, b, bN); ok {
				return v
			}
		}
	}
	return cx.concat(a, a.RawString(), b, b.RawString())
}

func (cx *ExecutionContext) concatShort(a storage.Value, aN int, b storage.Value, bN int) (storage.Value, bool) {
	x, y := a.ShortStringBits(), b.ShortStringBits()
	data, n, ok := shortstrings.Concat(x, aN, y, bN)
	if !ok {
		return storage.Value{}, false
	}
	return cx.realm.PackedShortString(data, n), true
}

// concat returns the concatenation of a and b. x and y are the str of a and b when those are
// strings, and their string forms otherwise.
func (cx *ExecutionContext) concat(a storage.Value, x wtf8.String, b storage.Value, y wtf8.String) storage.Value {
	if x == "" && b.IsString() {
		return b
	}
	if y == "" && a.IsString() {
		return a
	}
	n := len(x) + len(y)
	if n > storage.MaxStringLength {
		if n-2 > storage.MaxStringLength {
			cx.ThrowRangeError("invalid string length")
		}
		ar := a.IsString() && a.RawObject().Flags()&storage.ObjReversed != 0
		br := b.IsString() && b.RawObject().Flags()&storage.ObjReversed != 0
		if !storage.JoinsPair(x, ar, y, br) {
			cx.ThrowRangeError("invalid string length")
		}
	}
	if b.IsString() && b.RawObject().Flags()&storage.ObjReversed != 0 {
		return cx.concatReversed(a, x, b, y)
	}
	var ca, cb storage.ConcatCount
	if a.IsString() {
		// A tail is never reversed.
		if sb := storage.TailBuilder(a.RawObject()); sb != nil {
			if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
				nsb := new(storage.StringBuf)
				nsb.Grow(n - 2)
				nsb.WriteString(string(x))
				nsb.WriteJoinedPair(y)
				return cx.newTail(nsb, false)
			}
			sb.WriteString(string(y))
			return cx.extendTail(a.RawObject(), sb, storage.IsASCII(b, y))
		}
		if d := storage.DequeBuilder(a.RawObject()); d != nil {
			if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
				return cx.NewOwnedString(wtf8.Concat(x, y))
			}
			a.RawObject().SetExtState(nil)
			d.Append(y)
			return cx.NewDequeString(d, a.RawObject().IsASCII() && storage.IsASCII(b, y))
		}
		if a.RawObject().Flags()&storage.ObjReversed != 0 {
			return cx.concatReversed(a, x, b, y)
		}
		ca = a.RawObject().ExtConcatCount()
	}
	if b.IsString() {
		if d := storage.DequeBuilder(b.RawObject()); d != nil {
			if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
				return cx.NewOwnedString(wtf8.Concat(x, y))
			}
			b.RawObject().SetExtState(nil)
			d.Prepend(x)
			return cx.NewDequeString(d, storage.IsASCII(a, x) && b.RawObject().IsASCII())
		}
		if storage.TailBuilder(b.RawObject()) != nil {
			cb = storage.BufferAfter
		} else {
			cb = b.RawObject().ExtConcatCount()
		}
	}
	if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
		if n-2 >= storage.MinBufferedLength {
			if ca.Appends() >= storage.BufferAfter {
				sb := new(storage.StringBuf)
				sb.Grow(n - 2)
				sb.WriteString(string(x))
				sb.WriteJoinedPair(y)
				return cx.newTail(sb, false)
			}
			if cb.Prepends() >= storage.BufferAfter {
				rb := new(storage.ReversedBuilder)
				rb.Grow(n - 2)
				rb.WriteReversed(y)
				rb.WriteJoinedPair(x, false)
				return cx.newHead(rb, false)
			}
		}
		return cx.concatenated(wtf8.Concat(x, y), storage.NextCount(ca, cb))
	}
	if n >= storage.MinBufferedLength {
		if ca.Appends() >= storage.BufferAfter {
			sb := new(storage.StringBuf)
			sb.Grow(n)
			sb.WriteString(string(x))
			sb.WriteString(string(y))
			return cx.newTail(sb, storage.IsASCII(a, x) && storage.IsASCII(b, y))
		}
		if cb.Prepends() >= storage.BufferAfter {
			rb := new(storage.ReversedBuilder)
			rb.Grow(n)
			rb.WriteReversed(y)
			rb.WriteReversed(x)
			return cx.newHead(rb, storage.IsASCII(a, x) && storage.IsASCII(b, y))
		}
		if ca.Both() >= storage.BufferAfter || cb.Both() >= storage.BufferAfter {
			d := storage.NewDequeBuf(n)
			d.Append(x)
			d.Append(y)
			return cx.NewDequeString(d, storage.IsASCII(a, x) && storage.IsASCII(b, y))
		}
	}
	if n <= shortstrings.MaxBytes {
		var data [shortstrings.MaxBytes]byte
		copy(data[:], x)
		copy(data[len(x):], y)
		return cx.ShortString(wtf8.String(data[:n]))
	}
	if n <= storage.MaxStackConcatBytes {
		var buf [storage.MaxStackConcatBytes]byte
		copy(buf[copy(buf[:], x):], y)
		return cx.memoizedConcat(&buf, n, storage.NextCount(ca, cb))
	}
	return cx.concatenated(x+y, storage.NextCount(ca, cb))
}

// concatStringASCIIBytes returns the concatenation of the non-empty string a and the non-empty
// ASCII bytes y.
func (cx *ExecutionContext) concatStringASCIIBytes(a storage.Value, y []byte) storage.Value {
	aN := a.StringByteLength()
	if len(y) > storage.MaxStringLength-aN {
		cx.ThrowRangeError("invalid string length")
	}
	n := aN + len(y)
	// A tail is never reversed.
	if sb := storage.TailBuilder(a.RawObject()); sb != nil {
		sb.Write(y)
		return cx.extendTail(a.RawObject(), sb, true)
	}
	if a.RawObject().Flags()&storage.ObjReversed != 0 {
		// Only a prepend keeps the result reversed.
		a.RawObject().Unreverse()
	}
	ca := a.RawObject().ExtConcatCount()
	if n >= storage.MinBufferedLength && ca.Appends() >= storage.BufferAfter {
		sb := new(storage.StringBuf)
		sb.Grow(n)
		var ascii bool
		if aN <= shortstrings.MaxBytes {
			data := a.ShortStringBits()
			ascii = shortstrings.IsASCII(data)
			ab := shortstrings.Bytes(data)
			sb.Write(ab[:aN])
		} else {
			ascii = a.RawObject().IsASCII()
			sb.WriteString(string(a.RawObject().RawString()))
		}
		sb.Write(y)
		return cx.newTail(sb, ascii)
	}
	if n <= shortstrings.MaxBytes {
		var data [shortstrings.MaxBytes]byte
		ab := shortstrings.Bytes(a.ShortStringBits())
		copy(data[:], ab[:aN])
		copy(data[aN:], y)
		return cx.ShortString(wtf8.String(data[:n]))
	}
	if n <= storage.MaxStackConcatBytes {
		var buf [storage.MaxStackConcatBytes]byte
		if aN <= shortstrings.MaxBytes {
			ab := shortstrings.Bytes(a.ShortStringBits())
			copy(buf[:], ab[:aN])
		} else {
			copy(buf[:], a.RawObject().RawString())
		}
		copy(buf[aN:], y)
		return cx.memoizedConcat(&buf, n, storage.NextCount(ca, 0))
	}
	var sb strings.Builder
	sb.Grow(n)
	if aN <= shortstrings.MaxBytes {
		ab := shortstrings.Bytes(a.ShortStringBits())
		sb.Write(ab[:aN])
	} else {
		sb.WriteString(string(a.RawObject().RawString()))
	}
	sb.Write(y)
	return cx.NewConcatenatedBuilderString(&sb, storage.NextCount(ca, 0))
}

// concatASCIIBytesString returns the concatenation of the non-empty ASCII bytes x and the
// non-empty string b.
func (cx *ExecutionContext) concatASCIIBytesString(x []byte, b storage.Value) storage.Value {
	bN := b.StringByteLength()
	if len(x) > storage.MaxStringLength-bN {
		cx.ThrowRangeError("invalid string length")
	}
	n := len(x) + bN
	if b.RawObject().Flags()&storage.ObjReversed != 0 {
		rb := storage.HeadBuilder(b.RawObject())
		if rb == nil {
			rb = new(storage.ReversedBuilder)
			rb.Grow(n)
			rb.WriteString(string(b.RawObject().RawString()))
		}
		writeReversedASCIIBytes(rb, x)
		return cx.extendHead(b.RawObject(), rb, true)
	}
	cb := b.RawObject().ExtConcatCount()
	if n >= storage.MinBufferedLength && cb.Prepends() >= storage.BufferAfter {
		rb := new(storage.ReversedBuilder)
		rb.Grow(n)
		var ascii bool
		if bN <= shortstrings.MaxBytes {
			data := b.ShortStringBits()
			ascii = shortstrings.IsASCII(data)
			if ascii {
				bb := shortstrings.Bytes(data)
				writeReversedASCIIBytes(rb, bb[:bN])
			} else {
				rb.WriteReversed(b.RawString())
			}
		} else {
			ascii = b.RawObject().IsASCII()
			rb.WriteReversed(b.RawObject().RawString())
		}
		writeReversedASCIIBytes(rb, x)
		return cx.newHead(rb, ascii)
	}
	if n <= shortstrings.MaxBytes {
		var data [shortstrings.MaxBytes]byte
		copy(data[:], x)
		bb := shortstrings.Bytes(b.ShortStringBits())
		copy(data[len(x):], bb[:bN])
		return cx.ShortString(wtf8.String(data[:n]))
	}
	if n <= storage.MaxStackConcatBytes {
		var buf [storage.MaxStackConcatBytes]byte
		copy(buf[:], x)
		if bN <= shortstrings.MaxBytes {
			bb := shortstrings.Bytes(b.ShortStringBits())
			copy(buf[len(x):], bb[:bN])
		} else {
			copy(buf[len(x):], b.RawObject().RawString())
		}
		return cx.memoizedConcat(&buf, n, storage.NextCount(0, cb))
	}
	var sb strings.Builder
	sb.Grow(n)
	sb.Write(x)
	if bN <= shortstrings.MaxBytes {
		bb := shortstrings.Bytes(b.ShortStringBits())
		sb.Write(bb[:bN])
	} else {
		sb.WriteString(string(b.RawObject().RawString()))
	}
	return cx.NewConcatenatedBuilderString(&sb, storage.NextCount(0, cb))
}

func writeReversedASCIIBytes(rb *storage.ReversedBuilder, p []byte) {
	for _, v := range slices.Backward(p) {
		_ = rb.WriteByte(v)
	}
}

// concatReversed is [ExecutionContext.concat] for operands one or both of which are reversed strings.
func (cx *ExecutionContext) concatReversed(a storage.Value, x wtf8.String, b storage.Value, y wtf8.String) storage.Value {
	ar := a.IsString() && a.RawObject().Flags()&storage.ObjReversed != 0
	br := b.IsString() && b.RawObject().Flags()&storage.ObjReversed != 0
	asciiX := storage.IsASCII(a, x)
	if !br {
		// Only a prepend keeps the result reversed.
		if ar {
			x = a.String()
		}
		return cx.concat(a, x, b, y)
	}
	if !asciiX && !b.RawObject().IsASCII() && storage.JoinsPair(x, ar, y, true) {
		rb := new(storage.ReversedBuilder)
		rb.Grow(len(x) + len(y) - 2)
		rb.WriteString(string(y))
		rb.WriteJoinedPair(x, ar)
		return cx.newHead(rb, false)
	}
	rb := storage.HeadBuilder(b.RawObject())
	if rb == nil {
		rb = new(storage.ReversedBuilder)
		rb.Grow(len(x) + len(y))
		rb.WriteString(string(y))
	}
	if ar {
		rb.WriteString(string(x))
	} else {
		rb.WriteReversed(x)
	}
	return cx.extendHead(b.RawObject(), rb, asciiX)
}

// ConcatStrings returns the concatenation of the strings parts.
func (cx *ExecutionContext) ConcatStrings(parts []storage.Value) storage.Value {
	if len(parts) >= 2 && storage.TailBuilder(parts[0].RawObject()) == nil {
		var buf [storage.MaxStackConcatBytes]byte
		var written, nonEmpty int
		last := -1
		fast := true
		for idx, p := range parts {
			o := p.RawObject()
			nbytes := len(o.RawString())
			if nbytes == 0 {
				continue
			}
			if o.Flags()&storage.ObjReversed != 0 || written+nbytes > len(buf) {
				fast = false
				break
			}
			if nbytes == 1 {
				buf[written] = byte(p.ShortStringBits())
				written++
			} else if nbytes <= shortstrings.MaxBytes {
				data := p.ShortStringBits()
				if nbytes >= 3 && !shortstrings.IsASCII(data) {
					fast = false
					break
				}
				b := shortstrings.Bytes(data)
				copy(buf[written:], b[:nbytes])
				written += nbytes
			} else {
				if !o.IsASCII() {
					fast = false
					break
				}
				copy(buf[written:], o.RawString())
				written += nbytes
			}
			nonEmpty++
			last = idx
		}
		if fast {
			switch nonEmpty {
			case 0:
				return storage.EmptyString()
			case 1:
				return parts[last]
			}
			if written <= shortstrings.MaxBytes {
				return cx.ShortString(wtf8.String(buf[:written]))
			}
			ca := parts[0].RawObject().ExtConcatCount()
			cb := parts[len(parts)-1].RawObject().ExtConcatCount()
			if written < storage.MinBufferedLength || ca.Appends() < storage.BufferAfter && cb.Prepends() < storage.BufferAfter {
				var count storage.ConcatCount
				if len(parts) == 3 && nonEmpty == 3 {
					count = storage.NextWrapCount(ca, parts[1].RawObject().ExtConcatCount(), cb)
				} else {
					count = storage.NextCount(ca, cb)
				}
				return cx.memoizedConcat(&buf, written, count)
			}
		}
	}
	var n, nonEmpty, previousBytes int
	var needsUnpacking bool
	var flags uint8
	last := -1
	for i, p := range parts {
		nbytes := len(p.RawObject().RawString())
		needsUnpacking = needsUnpacking || nbytes <= shortstrings.MaxBytes && p.RawObject().Flags()&storage.ObjInterned == 0
		if nbytes == 0 {
			continue
		}
		// A lone surrogate occupies three bytes in WTF-8.
		if previousBytes >= 3 && nbytes >= 3 && storage.JoinsPair(
			parts[last].RawString(), parts[last].RawObject().Flags()&storage.ObjReversed != 0,
			p.RawString(), p.RawObject().Flags()&storage.ObjReversed != 0,
		) {
			acc := parts[0]
			for _, p := range parts[1:] {
				acc = cx.Concat(acc, p)
			}
			return acc
		}
		n += nbytes
		if n > storage.MaxStringLength {
			cx.ThrowRangeError("invalid string length")
		}
		flags |= p.RawObject().Flags()
		last = i
		previousBytes = nbytes
		nonEmpty++
	}
	switch nonEmpty {
	case 0:
		return storage.EmptyString()
	case 1:
		return parts[last]
	}
	if flags&storage.ObjReversed != 0 {
		return cx.concatReversedStrings(parts)
	}

	first := parts[0].RawObject()
	if sb := storage.TailBuilder(first); sb != nil {
		ascii := true
		for _, p := range parts[1:] {
			s := p.RawString()
			sb.WriteString(string(s))
			ascii = ascii && storage.IsASCII(p, s)
		}
		return cx.extendTail(first, sb, ascii)
	}
	if len(parts) == 3 {
		mid := parts[1].RawObject()
		if d := storage.DequeBuilder(mid); d != nil {
			pre := parts[0].RawString()
			suf := parts[2].RawString()
			mid.SetExtState(nil)
			d.Wrap(pre, suf)
			return cx.NewDequeString(d, storage.IsASCII(parts[0], pre) && mid.IsASCII() && storage.IsASCII(parts[2], suf))
		}
	}
	ca := first.ExtConcatCount()
	cb := parts[len(parts)-1].RawObject().ExtConcatCount()
	var count storage.ConcatCount
	if len(parts) == 3 && nonEmpty == 3 {
		mid := parts[1].RawObject()
		cm := mid.ExtConcatCount()
		if n >= storage.MinBufferedLength && cm.Both() >= storage.BufferAfter {
			d := storage.NewDequeBuf(n)
			pre := parts[0].RawString()
			m := parts[1].RawString()
			suf := parts[2].RawString()
			d.Append(pre)
			d.Append(m)
			d.Append(suf)
			return cx.NewDequeString(d, storage.IsASCII(parts[0], pre) && storage.IsASCII(parts[1], m) && storage.IsASCII(parts[2], suf))
		}
		count = storage.NextWrapCount(ca, cm, cb)
	} else {
		count = storage.NextCount(ca, cb)
	}
	if n < storage.MinBufferedLength || ca.Appends() < storage.BufferAfter && cb.Prepends() < storage.BufferAfter {
		if n <= storage.MaxStackConcatBytes {
			return cx.concatSmall(parts, n, count, needsUnpacking)
		}
		var sb strings.Builder
		sb.Grow(n)
		if needsUnpacking {
			for _, p := range parts {
				if p.IsShortString() {
					p.WriteShortString(&sb)
				} else {
					sb.WriteString(string(p.RawObject().RawString()))
				}
			}
		} else {
			for _, p := range parts {
				sb.WriteString(string(p.RawObject().RawString()))
			}
		}
		return cx.NewConcatenatedBuilderString(&sb, count)
	}
	return cx.newBuffered(parts, n, ca.Appends() >= storage.BufferAfter)
}

// CheckConcatLength throws a RangeError if concatenating parts exceeds [storage.MaxStringLength].
func (cx *ExecutionContext) CheckConcatLength(parts []storage.Value) {
	var n int
	for _, p := range parts {
		n += len(p.RawObject().RawString())
		if n > storage.MaxStringLength {
			cx.checkConcatLengthSlow(parts)
			return
		}
	}
}

func (cx *ExecutionContext) checkConcatLengthSlow(parts []storage.Value) {
	var n, previousBytes int
	last := -1
	for i, p := range parts {
		nbytes := len(p.RawObject().RawString())
		if nbytes == 0 {
			continue
		}
		// Joining a trailing high surrogate with a leading low surrogate shrinks the
		// WTF-8 byte length by 2 bytes (3 + 3 -> 4).
		if previousBytes >= 3 && nbytes >= 3 && wtf8.JoinsPair(parts[last].String(), p.String()) {
			n -= 2
		}
		n += nbytes
		if n > storage.MaxStringLength {
			cx.ThrowRangeError("invalid string length")
		}
		last = i
		previousBytes = nbytes
	}
}

// concatSmall joins parts with total byte length n, at most storage.MaxStackConcatBytes.
// No part is reversed and no boundary forms a surrogate pair.
func (cx *ExecutionContext) concatSmall(parts []storage.Value, n int, count storage.ConcatCount, needsUnpacking bool) storage.Value {
	if n <= shortstrings.MaxBytes {
		// Every part is a short string, whose value holds its bytes packed.
		var data uint64
		var shift int
		for _, p := range parts {
			data |= p.ShortStringBits() << shift
			shift += 8 * len(p.RawObject().RawString())
		}
		return cx.realm.PackedShortString(data, n)
	}
	var buf [storage.MaxStackConcatBytes]byte
	var written int
	if needsUnpacking {
		for _, p := range parts {
			if nbytes := len(p.RawObject().RawString()); nbytes <= shortstrings.MaxBytes {
				b := shortstrings.Bytes(p.ShortStringBits())
				written += copy(buf[written:], b[:nbytes])
			} else {
				written += copy(buf[written:], p.RawObject().RawString())
			}
		}
	} else {
		for _, p := range parts {
			written += copy(buf[written:], p.RawObject().RawString())
		}
	}
	return cx.memoizedConcat(&buf, n, count)
}

// concatReversedStrings is [ExecutionContext.ConcatStrings] for parts one or more of which are reversed
// strings.
func (cx *ExecutionContext) concatReversedStrings(parts []storage.Value) storage.Value {
	for _, p := range parts[:len(parts)-1] {
		if p.RawObject().Flags()&storage.ObjReversed != 0 {
			p.RawObject().Unreverse()
		}
	}
	// Every part before the last one is in order now, so a reversed last part is not also one of
	// them, and they can be prepended to it.
	if end := parts[len(parts)-1].RawObject(); end.Flags()&storage.ObjReversed != 0 {
		if rb := storage.HeadBuilder(end); rb != nil {
			if v, ok := cx.prependStrings(parts[:len(parts)-1], end, rb); ok {
				return v
			}
		}
		end.Unreverse()
	}
	return cx.ConcatStrings(parts)
}

// newBuffered returns the concatenation of the strings parts, none of which is reversed, as the
// tail of a new builder if tail is set, and as the head of a new builder otherwise. n is the
// length of the concatenation in bytes.
func (cx *ExecutionContext) newBuffered(parts []storage.Value, n int, tail bool) storage.Value {
	ascii := true
	if tail {
		sb := new(storage.StringBuf)
		sb.Grow(n)
		for _, p := range parts {
			s := p.RawString()
			sb.WriteString(string(s))
			ascii = ascii && storage.IsASCII(p, s)
		}
		return cx.newTail(sb, ascii)
	}
	rb := new(storage.ReversedBuilder)
	rb.Grow(n)
	for _, p := range slices.Backward(parts) {
		s := p.RawString()
		rb.WriteReversed(s)
		ascii = ascii && storage.IsASCII(p, s)
	}
	return cx.newHead(rb, ascii)
}

// prependStrings returns the concatenation of the strings parts, none of which is reversed, and
// the string b, which is the head of rb. It reports false when two of the strings form a
// surrogate pair where they meet.
func (cx *ExecutionContext) prependStrings(parts []storage.Value, b *storage.Object, rb *storage.ReversedBuilder) (storage.Value, bool) {
	n := len(b.RawString())
	ascii := true
	next, nextReversed, nextASCII := b.RawString(), true, b.IsASCII()
	for _, part := range slices.Backward(parts) {
		p := part.RawString()
		if p == "" {
			continue
		}
		pASCII := storage.IsASCII(part, p)
		if !pASCII && !nextASCII && storage.JoinsPair(p, false, next, nextReversed) {
			return storage.Value{}, false
		}
		n += len(p)
		if n > storage.MaxStringLength {
			cx.ThrowRangeError("invalid string length")
		}
		ascii = ascii && pASCII
		next, nextReversed, nextASCII = p, false, pASCII
	}
	if n == len(b.RawString()) {
		return storage.RawObjectValue(b), true
	}
	for _, part := range slices.Backward(parts) {
		rb.WriteReversed(part.RawString())
	}
	return cx.extendHead(b, rb, ascii), true
}

// concatenated returns s, the result of a concatenation without a builder, whose
// [storage.ConcatCount] is count.
func (cx *ExecutionContext) concatenated(s wtf8.String, count storage.ConcatCount) storage.Value {
	if len(s) <= shortstrings.MaxBytes {
		return cx.NewString(s)
	}
	return cx.NewConcatenatedString(s, count)
}

// newTail returns the contents of sb as a string that is the tail of sb.
// ascii reports whether the contents are ASCII.
func (cx *ExecutionContext) newTail(sb *storage.StringBuf, ascii bool) storage.Value {
	flags := storage.ObjASCIIKnown
	if ascii {
		flags |= storage.ObjASCII
	}
	return cx.NewTailString(wtf8.String(sb.String()), flags, sb)
}

// extendTail returns the contents of sb as the string that becomes its tail in place of the
// string a, after strings were appended to the contents of a. ascii reports whether the
// appended strings are ASCII.
func (cx *ExecutionContext) extendTail(a *storage.Object, sb *storage.StringBuf, ascii bool) storage.Value {
	a.ClearBuilder()
	s := wtf8.String(sb.String())
	flags := storage.ObjASCIIKnown
	if ascii && a.IsASCII() {
		flags |= storage.ObjASCII
	}
	return cx.ExtendTailString(a, s, flags, sb)
}

// newHead returns the reversed string whose str is the contents of rb, as the head of rb.
// ascii reports whether the contents are ASCII.
func (cx *ExecutionContext) newHead(rb *storage.ReversedBuilder, ascii bool) storage.Value {
	flags := storage.ObjASCIIKnown | storage.ObjReversed
	if ascii {
		flags |= storage.ObjASCII
	}
	return cx.NewBufferedString(wtf8.String(rb.String()), flags, rb)
}

// extendHead returns the reversed string whose str is the contents of rb, as the head of rb, after
// strings were prepended to the reversed string b by writing them to rb. ascii reports whether
// the prepended strings are ASCII.
func (cx *ExecutionContext) extendHead(b *storage.Object, rb *storage.ReversedBuilder, ascii bool) storage.Value {
	b.ClearBuilder()
	s := wtf8.String(rb.String())
	flags := storage.ObjASCIIKnown | storage.ObjReversed
	if ascii && b.IsASCII() {
		flags |= storage.ObjASCII
	}
	return cx.ExtendHeadString(b, s, flags, rb)
}

// Append returns the concatenation of the strings a and b for an append to a variable that
// holds a and receives the result. A result that is a new tail is marked [storage.ObjExclusive].
func (cx *ExecutionContext) Append(a, b storage.Value) storage.Value {
	if a.RawObject().ExtConcatCount().Appends() >= storage.BufferAfter {
		aLen, bLen := a.StringByteLength(), b.StringByteLength()
		if bLen > 0 && bLen <= storage.MaxStringLength-aLen &&
			b.RawObject().Flags()&storage.ObjReversed == 0 && a.IsASCII() && b.IsASCII() {
			sb := new(storage.StringBuf)
			sb.Grow(max(minExclusiveCapacity, aLen+bLen))
			sb.WriteString(string(a.RawObject().RawString()))
			sb.WriteString(string(b.String()))
			v := cx.newTail(sb, true)
			v.RawObject().MarkExclusive()
			return v
		}
	}
	v := cx.Concat(a, b)
	if v.RawObject() != a.RawObject() && v.RawObject() != b.RawObject() && storage.TailBuilder(v.RawObject()) != nil {
		v.RawObject().MarkExclusive()
	}
	return v
}

// appendInPlace appends the string b to the string a, which is marked [storage.ObjExclusive],
// and reports whether it did. It does not when a is no longer the tail of its builder, when b is
// reversed, or when the strings form a surrogate pair where they meet.
func (cx *ExecutionContext) appendInPlace(a, b storage.Value) bool {
	sb := storage.TailBuilder(a.RawObject())
	if sb == nil {
		return false
	}
	x := a.RawObject().RawString()
	// An ASCII suffix cannot join a surrogate pair.
	if b.RawObject().Flags()&(storage.ObjASCIIKnown|storage.ObjASCII|storage.ObjReversed) == storage.ObjASCIIKnown|storage.ObjASCII {
		y := b.RawObject().RawString()
		if len(y) > storage.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		sb.WriteString(string(y))
		a.RawObject().ExtendExclusive(sb, true)
		return true
	}
	// A string of at most shortstrings.MaxBytes bytes holds them in b.RawBits().
	if data := b.RawBits(); shortstrings.IsASCII(data) {
		if n := b.StringByteLength(); n <= shortstrings.MaxBytes {
			if n > storage.MaxStringLength-len(x) {
				cx.ThrowRangeError("invalid string length")
				return false
			}
			bytes := shortstrings.Bytes(data)
			sb.Write(bytes[:n])
			a.RawObject().ExtendExclusive(sb, true)
			return true
		}
	}
	if b.RawObject().Flags()&storage.ObjReversed != 0 {
		return false
	}
	y := b.RawString()
	if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
		if a.RawObject() == b.RawObject() || !sb.CanRewriteTail(3) {
			return false
		}
		if len(y)-2 > storage.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		sb.WriteJoinedPair(y)
		a.RawObject().ExtendExclusiveJoined(sb, len(x), y)
		return true
	}
	if len(y) > storage.MaxStringLength-len(x) {
		cx.ThrowRangeError("invalid string length")
		return false
	}
	sb.WriteString(string(y))
	a.RawObject().ExtendExclusive(sb, storage.IsASCII(b, y))
	return true
}

// Prepend returns b + a for a variable that held a, with a new head marked exclusive.
func (cx *ExecutionContext) Prepend(a, b storage.Value) storage.Value {
	if a.RawObject().ExtConcatCount().Prepends() >= storage.BufferAfter {
		aLen, bLen := a.StringByteLength(), b.StringByteLength()
		if bLen > 0 && bLen <= storage.MaxStringLength-aLen &&
			b.RawObject().Flags()&storage.ObjReversed == 0 && a.IsASCII() && b.IsASCII() {
			rb := new(storage.ReversedBuilder)
			rb.Grow(max(minExclusiveCapacity, aLen+bLen))
			rb.WriteReversed(a.RawObject().RawString())
			rb.WriteReversed(b.String())
			v := cx.newHead(rb, true)
			v.RawObject().MarkExclusive()
			return v
		}
	}
	v := cx.Concat(b, a)
	if v.RawObject() != a.RawObject() && v.RawObject() != b.RawObject() && storage.HeadBuilder(v.RawObject()) != nil {
		v.RawObject().MarkExclusive()
	}
	return v
}

// prependInPlace prepends b to the exclusive string a when its head can hold the result.
func (cx *ExecutionContext) prependInPlace(a, b storage.Value) bool {
	rb := storage.HeadBuilder(a.RawObject())
	if rb == nil {
		return false
	}
	x := a.RawObject().RawString()
	n, ok := cx.writeASCIIPrefix(rb, b, len(x))
	if ok {
		if n != 0 {
			a.RawObject().ExtendHeadExclusive(rb, true)
		}
		return true
	}
	y := b.RawString()
	reversed := b.RawObject().Flags()&storage.ObjReversed != 0
	if !a.RawObject().IsASCII() && storage.JoinsPair(y, reversed, x, true) {
		if a.RawObject() == b.RawObject() || !rb.CanRewriteHead(3) {
			return false
		}
		if len(y)-2 > storage.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		rb.WriteJoinedPair(y, reversed)
		a.RawObject().ExtendHeadExclusiveJoined(rb, b.StringLength())
		return true
	}
	if len(y) > storage.MaxStringLength-len(x) {
		cx.ThrowRangeError("invalid string length")
	}
	ascii := storage.IsASCII(b, y)
	if reversed {
		rb.WriteString(string(y))
	} else {
		rb.WriteReversed(y)
	}
	a.RawObject().ExtendHeadExclusive(rb, ascii)
	return true
}

// writeASCIIPrefix writes an unreversed ASCII prefix to the reversed builder and reports
// the number of bytes written. It returns false for other prefixes.
func (cx *ExecutionContext) writeASCIIPrefix(rb *storage.ReversedBuilder, prefix storage.Value, oldLen int) (int, bool) {
	n := prefix.StringByteLength()
	if n <= shortstrings.MaxBytes {
		data := prefix.ShortStringBits()
		if !shortstrings.IsASCII(data) {
			return 0, false
		}
		if n == 0 {
			return 0, true
		}
		if n > storage.MaxStringLength-oldLen {
			cx.ThrowRangeError("invalid string length")
		}
		bytes := shortstrings.Bytes(bits.ReverseBytes64(data))
		rb.Write(bytes[shortstrings.MaxBytes-n:])
		return n, true
	}
	if prefix.RawObject().Flags()&(storage.ObjASCIIKnown|storage.ObjASCII|storage.ObjReversed) != storage.ObjASCIIKnown|storage.ObjASCII {
		return 0, false
	}
	if n > storage.MaxStringLength-oldLen {
		cx.ThrowRangeError("invalid string length")
	}
	rb.WriteReversed(prefix.RawObject().RawString())
	return n, true
}
