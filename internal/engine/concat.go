// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"math/bits"
	"slices"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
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
// [storage.Object.IsReversed]) makes the string the head of its builder in the same way: a concatenation
// that prepends to it appends the prepended bytes in reverse order to the builder, and the result
// becomes the head in its place. Only a head refers to its builder.
//
// A deque buffer whose contents are the string makes the string both ends of its builder: a
// concatenation that appends or prepends to it writes the other operand at that end of the
// builder, and the result becomes both ends in its place. Only the string at both ends refers to
// its builder. A concatenation makes such a builder when its result has at least
// [storage.MinBufferedLength] bytes and the two-sided count ([storage.ConcatCount.Both]) of an
// operand, or of the middle one of three, has reached [storage.BufferAfter].
//
// A storage.ConcatCount counts the concatenations in a row that made the string without a builder.

const minExclusiveCapacity = 64

// Concat returns the concatenation of the strings a and b.
func (cx *ExecutionContext) Concat(a, b storage.Value) storage.Value {
	if sb := storage.TailBuilder(a.RawObject()); sb != nil {
		// An ASCII suffix cannot join a surrogate pair.
		if b.RawObject().IsKnownForwardASCII() {
			y := b.RawObject().RawString()
			if y == "" {
				return a
			}
			if len(y) > limits.MaxStringLength-len(a.RawObject().RawString()) {
				cx.ThrowRangeError("invalid string length")
			}
			sb.WriteString(&cx.Poller, string(y))
			return cx.ExtendTailString(a.RawObject(), sb, true)
		}
		if data, n, ok := b.PackedShortString(); ok && shortstrings.IsASCII(data) {
			if n == 0 {
				return a
			}
			if n > limits.MaxStringLength-len(a.RawObject().RawString()) {
				cx.ThrowRangeError("invalid string length")
				// ThrowRangeError does not return. Returning keeps b's bits out of what
				// Concat saves on entry.
				return storage.Undefined
			}
			bytes := shortstrings.Bytes(data)
			sb.Write(&cx.Poller, bytes[:n])
			return cx.ExtendTailString(a.RawObject(), sb, true)
		}
	}
	if b.RawObject().IsReversed() {
		if rb := storage.HeadBuilder(b.RawObject()); rb != nil {
			n, ok := cx.writeASCIIPrefix(rb, a, len(b.RawObject().RawString()))
			if ok {
				if n == 0 {
					return b
				}
				return cx.ExtendHeadString(b.RawObject(), rb, true)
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
	if len(y) > limits.MaxStringLength-len(x) {
		ar := a.IsString() && a.RawObject().IsReversed()
		br := b.IsString() && b.RawObject().IsReversed()
		if !storage.JoinsPair(x, ar, y, br) || len(y)-2 > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
		}
	}
	n := len(x) + len(y)
	if b.IsString() && b.RawObject().IsReversed() {
		return cx.concatReversed(a, x, b, y)
	}
	var ca, cb storage.ConcatCount
	if a.IsString() {
		// A tail is never reversed.
		if sb := storage.TailBuilder(a.RawObject()); sb != nil {
			if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
				nsb := new(storage.StringBuf)
				nsb.Grow(&cx.Poller, n-2)
				nsb.WriteString(&cx.Poller, string(x))
				nsb.WriteJoinedPair(&cx.Poller, y)
				return cx.NewTailString(nsb, false)
			}
			sb.WriteString(&cx.Poller, string(y))
			return cx.ExtendTailString(a.RawObject(), sb, storage.IsASCII(b, y))
		}
		if d := storage.DequeBuilder(a.RawObject()); d != nil {
			if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
				if n > poll.Chunk {
					cx.Poll()
				}
				return cx.NewOwnedString(wtf8.Concat(cx, x, y))
			}
			a.RawObject().SetExtState(nil)
			d.Append(&cx.Poller, y)
			return cx.NewDequeString(d, a.RawObject().IsASCII() && storage.IsASCII(b, y))
		}
		if a.RawObject().IsReversed() {
			return cx.concatReversed(a, x, b, y)
		}
		ca = a.RawObject().ExtConcatCount()
	}
	if b.IsString() {
		if d := storage.DequeBuilder(b.RawObject()); d != nil {
			if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
				if n > poll.Chunk {
					cx.Poll()
				}
				return cx.NewOwnedString(wtf8.Concat(cx, x, y))
			}
			b.RawObject().SetExtState(nil)
			d.Prepend(&cx.Poller, x)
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
				sb.Grow(&cx.Poller, n-2)
				sb.WriteString(&cx.Poller, string(x))
				sb.WriteJoinedPair(&cx.Poller, y)
				return cx.NewTailString(sb, false)
			}
			if cb.Prepends() >= storage.BufferAfter {
				rb := new(storage.ReversedBuilder)
				rb.Grow(&cx.Poller, n-2)
				rb.WriteReversed(&cx.Poller, y)
				rb.WriteJoinedPair(&cx.Poller, x, false)
				return cx.NewHeadString(rb, false)
			}
		}
		if n > poll.Chunk {
			cx.Poll()
		}
		return cx.concatenated(wtf8.Concat(cx, x, y), storage.NextCount(ca, cb))
	}
	if n >= storage.MinBufferedLength {
		if ca.Appends() >= storage.BufferAfter {
			sb := new(storage.StringBuf)
			sb.Grow(&cx.Poller, n)
			sb.WriteString(&cx.Poller, string(x))
			sb.WriteString(&cx.Poller, string(y))
			return cx.NewTailString(sb, storage.IsASCII(a, x) && storage.IsASCII(b, y))
		}
		if cb.Prepends() >= storage.BufferAfter {
			rb := new(storage.ReversedBuilder)
			rb.Grow(&cx.Poller, n)
			rb.WriteReversed(&cx.Poller, y)
			rb.WriteReversed(&cx.Poller, x)
			return cx.NewHeadString(rb, storage.IsASCII(a, x) && storage.IsASCII(b, y))
		}
		if ca.Both() >= storage.BufferAfter || cb.Both() >= storage.BufferAfter {
			d := storage.NewDequeBuf(&cx.Poller, n)
			d.Append(&cx.Poller, x)
			d.Append(&cx.Poller, y)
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
	if n > poll.Chunk {
		cx.Poll()
		var sb storage.StringBuf
		sb.Grow(&cx.Poller, n)
		sb.WriteString(&cx.Poller, string(x))
		sb.WriteString(&cx.Poller, string(y))
		return cx.concatenated(wtf8.String(sb.String()), storage.NextCount(ca, cb))
	}
	return cx.concatenated(x+y, storage.NextCount(ca, cb))
}

// concatStringASCIIBytes returns the concatenation of the non-empty string a and the non-empty
// ASCII bytes y.
func (cx *ExecutionContext) concatStringASCIIBytes(a storage.Value, y []byte) storage.Value {
	aN := a.StringByteLength()
	if len(y) > limits.MaxStringLength-aN {
		cx.ThrowRangeError("invalid string length")
	}
	n := aN + len(y)
	// A tail is never reversed.
	if sb := storage.TailBuilder(a.RawObject()); sb != nil {
		sb.Write(&cx.Poller, y)
		return cx.ExtendTailString(a.RawObject(), sb, true)
	}
	if a.RawObject().IsReversed() {
		// Only a prepend keeps the result reversed.
		a.RawObject().Unreverse(&cx.Poller)
	}
	ca := a.RawObject().ExtConcatCount()
	if n >= storage.MinBufferedLength && ca.Appends() >= storage.BufferAfter {
		sb := new(storage.StringBuf)
		sb.Grow(&cx.Poller, n)
		var ascii bool
		if aN <= shortstrings.MaxBytes {
			data := a.ShortStringBits()
			ascii = shortstrings.IsASCII(data)
			ab := shortstrings.Bytes(data)
			sb.Write(&cx.Poller, ab[:aN])
		} else {
			ascii = a.RawObject().IsASCII()
			sb.WriteString(&cx.Poller, string(a.RawObject().RawString()))
		}
		sb.Write(&cx.Poller, y)
		return cx.NewTailString(sb, ascii)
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
	if n > poll.Chunk {
		cx.Poll()
		var sb storage.StringBuf
		sb.Grow(&cx.Poller, n)
		if aN <= shortstrings.MaxBytes {
			ab := shortstrings.Bytes(a.ShortStringBits())
			sb.Write(&cx.Poller, ab[:aN])
		} else {
			sb.WriteString(&cx.Poller, string(a.RawObject().RawString()))
		}
		sb.Write(&cx.Poller, y)
		return cx.concatenated(wtf8.String(sb.String()), storage.NextCount(ca, 0))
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
	if len(x) > limits.MaxStringLength-bN {
		cx.ThrowRangeError("invalid string length")
	}
	n := len(x) + bN
	if b.RawObject().IsReversed() {
		rb := storage.HeadBuilder(b.RawObject())
		if rb == nil {
			rb = new(storage.ReversedBuilder)
			rb.Grow(&cx.Poller, n)
			rb.WriteString(&cx.Poller, string(b.RawObject().RawString()))
		}
		writeReversedASCIIBytes(rb, x)
		return cx.ExtendHeadString(b.RawObject(), rb, true)
	}
	cb := b.RawObject().ExtConcatCount()
	if n >= storage.MinBufferedLength && cb.Prepends() >= storage.BufferAfter {
		rb := new(storage.ReversedBuilder)
		rb.Grow(&cx.Poller, n)
		var ascii bool
		if bN <= shortstrings.MaxBytes {
			data := b.ShortStringBits()
			ascii = shortstrings.IsASCII(data)
			if ascii {
				bb := shortstrings.Bytes(data)
				writeReversedASCIIBytes(rb, bb[:bN])
			} else {
				rb.WriteReversed(&cx.Poller, b.RawString())
			}
		} else {
			ascii = b.RawObject().IsASCII()
			rb.WriteReversed(&cx.Poller, b.RawObject().RawString())
		}
		writeReversedASCIIBytes(rb, x)
		return cx.NewHeadString(rb, ascii)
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
	if n > poll.Chunk {
		cx.Poll()
		var sb storage.StringBuf
		sb.Grow(&cx.Poller, n)
		sb.Write(&cx.Poller, x)
		if bN <= shortstrings.MaxBytes {
			bb := shortstrings.Bytes(b.ShortStringBits())
			sb.Write(&cx.Poller, bb[:bN])
		} else {
			sb.WriteString(&cx.Poller, string(b.RawObject().RawString()))
		}
		return cx.concatenated(wtf8.String(sb.String()), storage.NextCount(0, cb))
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
	ar := a.IsString() && a.RawObject().IsReversed()
	br := b.IsString() && b.RawObject().IsReversed()
	asciiX := storage.IsASCII(a, x)
	if !br {
		// Only a prepend keeps the result reversed.
		if ar {
			a.RawObject().Unreverse(&cx.Poller)
			x = a.RawObject().RawString()
		}
		return cx.concat(a, x, b, y)
	}
	if !asciiX && !b.RawObject().IsASCII() && storage.JoinsPair(x, ar, y, true) {
		rb := new(storage.ReversedBuilder)
		rb.Grow(&cx.Poller, len(x)+len(y)-2)
		rb.WriteString(&cx.Poller, string(y))
		rb.WriteJoinedPair(&cx.Poller, x, ar)
		return cx.NewHeadString(rb, false)
	}
	rb := storage.HeadBuilder(b.RawObject())
	if rb == nil {
		rb = new(storage.ReversedBuilder)
		rb.Grow(&cx.Poller, len(x)+len(y))
		rb.WriteString(&cx.Poller, string(y))
	}
	if ar {
		rb.WriteString(&cx.Poller, string(x))
	} else {
		rb.WriteReversed(&cx.Poller, x)
	}
	return cx.ExtendHeadString(b.RawObject(), rb, asciiX)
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
			if o.IsReversed() || written+nbytes > len(buf) {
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
	var reversed bool
	last := -1
	for i, p := range parts {
		nbytes := len(p.RawObject().RawString())
		needsUnpacking = needsUnpacking || nbytes <= shortstrings.MaxBytes && !p.RawObject().IsInterned()
		if nbytes == 0 {
			continue
		}
		// A lone surrogate occupies three bytes in WTF-8.
		if previousBytes >= 3 && nbytes >= 3 && storage.JoinsPair(
			parts[last].RawString(), parts[last].RawObject().IsReversed(),
			p.RawString(), p.RawObject().IsReversed(),
		) {
			acc := parts[0]
			for _, p := range parts[1:] {
				acc = cx.Concat(acc, p)
			}
			return acc
		}
		if nbytes > limits.MaxStringLength-n {
			cx.ThrowRangeError("invalid string length")
		}
		n += nbytes
		reversed = reversed || p.RawObject().IsReversed()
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
	if reversed {
		return cx.concatReversedStrings(parts)
	}

	first := parts[0].RawObject()
	if sb := storage.TailBuilder(first); sb != nil {
		ascii := true
		for _, p := range parts[1:] {
			s := p.RawString()
			sb.WriteString(&cx.Poller, string(s))
			ascii = ascii && storage.IsASCII(p, s)
		}
		return cx.ExtendTailString(first, sb, ascii)
	}
	if len(parts) == 3 {
		mid := parts[1].RawObject()
		if d := storage.DequeBuilder(mid); d != nil {
			pre := parts[0].RawString()
			suf := parts[2].RawString()
			mid.SetExtState(nil)
			d.Wrap(&cx.Poller, pre, suf)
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
			d := storage.NewDequeBuf(&cx.Poller, n)
			pre := parts[0].RawString()
			m := parts[1].RawString()
			suf := parts[2].RawString()
			d.Append(&cx.Poller, pre)
			d.Append(&cx.Poller, m)
			d.Append(&cx.Poller, suf)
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
		if n > poll.Chunk {
			cx.Poll()
			var sb storage.StringBuf
			sb.Grow(&cx.Poller, n)
			for _, p := range parts {
				sb.WriteString(&cx.Poller, string(p.RawString()))
			}
			return cx.concatenated(wtf8.String(sb.String()), count)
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

// checkConcatLength throws a RangeError if concatenating parts exceeds [limits.MaxStringLength].
func (cx *ExecutionContext) checkConcatLength(parts []storage.Value) {
	var n int
	for _, p := range parts {
		nbytes := len(p.RawObject().RawString())
		if nbytes > limits.MaxStringLength-n {
			cx.checkConcatLengthSlow(parts)
			return
		}
		n += nbytes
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
		if previousBytes >= 3 && nbytes >= 3 && storage.JoinsPair(
			parts[last].RawString(), parts[last].RawObject().IsReversed(),
			p.RawString(), p.RawObject().IsReversed(),
		) {
			n -= 2
		}
		if nbytes > limits.MaxStringLength-n {
			cx.ThrowRangeError("invalid string length")
		}
		n += nbytes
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
		if p.RawObject().IsReversed() {
			p.RawObject().Unreverse(&cx.Poller)
		}
	}
	// Every part before the last one is in order now, so a reversed last part is not also one of
	// them, and they can be prepended to it.
	if end := parts[len(parts)-1].RawObject(); end.IsReversed() {
		if rb := storage.HeadBuilder(end); rb != nil {
			if v, ok := cx.prependStrings(parts[:len(parts)-1], end, rb); ok {
				return v
			}
		}
		end.Unreverse(&cx.Poller)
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
		sb.Grow(&cx.Poller, n)
		for _, p := range parts {
			s := p.RawString()
			sb.WriteString(&cx.Poller, string(s))
			ascii = ascii && storage.IsASCII(p, s)
		}
		return cx.NewTailString(sb, ascii)
	}
	rb := new(storage.ReversedBuilder)
	rb.Grow(&cx.Poller, n)
	for _, p := range slices.Backward(parts) {
		s := p.RawString()
		rb.WriteReversed(&cx.Poller, s)
		ascii = ascii && storage.IsASCII(p, s)
	}
	return cx.NewHeadString(rb, ascii)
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
		if len(p) > limits.MaxStringLength-n {
			cx.ThrowRangeError("invalid string length")
		}
		n += len(p)
		ascii = ascii && pASCII
		next, nextReversed, nextASCII = p, false, pASCII
	}
	if n == len(b.RawString()) {
		return storage.RawObjectValue(b), true
	}
	for _, part := range slices.Backward(parts) {
		rb.WriteReversed(&cx.Poller, part.RawString())
	}
	return cx.ExtendHeadString(b, rb, ascii), true
}

// concatenated returns s, the result of a concatenation without a builder, whose
// [storage.ConcatCount] is count.
func (cx *ExecutionContext) concatenated(s wtf8.String, count storage.ConcatCount) storage.Value {
	if len(s) <= shortstrings.MaxBytes {
		return cx.NewString(s)
	}
	return cx.NewConcatenatedString(s, count)
}

// appendString returns the concatenation of the strings a and b for an append to a variable that
// holds a and receives the result. A result that is a new tail is exclusively owned.
func (cx *ExecutionContext) appendString(a, b storage.Value) storage.Value {
	if a.RawObject().ExtConcatCount().Appends() >= storage.BufferAfter {
		aLen, bLen := a.StringByteLength(), b.StringByteLength()
		if bLen > 0 && bLen <= limits.MaxStringLength-aLen &&
			!b.RawObject().IsReversed() && a.IsASCII() && b.IsASCII() {
			sb := new(storage.StringBuf)
			sb.Grow(&cx.Poller, max(minExclusiveCapacity, aLen+bLen))
			sb.WriteString(&cx.Poller, string(a.RawObject().RawString()))
			sb.WriteString(&cx.Poller, string(b.RawString()))
			v := cx.NewTailString(sb, true)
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

// appendInPlace appends the string b to the string a, which is exclusively owned,
// and reports whether it did. It does not when a is no longer the tail of its builder, when b is
// reversed, or when the strings form a surrogate pair where they meet.
func (cx *ExecutionContext) appendInPlace(a, b storage.Value) bool {
	sb := storage.TailBuilder(a.RawObject())
	if sb == nil {
		return false
	}
	x := a.RawObject().RawString()
	// An ASCII suffix cannot join a surrogate pair.
	if b.RawObject().IsKnownForwardASCII() {
		y := b.RawObject().RawString()
		if len(y) > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		sb.WriteString(&cx.Poller, string(y))
		a.RawObject().ExtendExclusive(cx, sb, true)
		return true
	}
	if data, n, ok := b.PackedShortString(); ok && shortstrings.IsASCII(data) {
		if n > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		bytes := shortstrings.Bytes(data)
		sb.Write(&cx.Poller, bytes[:n])
		a.RawObject().ExtendExclusive(cx, sb, true)
		return true
	}
	if b.RawObject().IsReversed() {
		return false
	}
	y := b.RawString()
	if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
		if a.RawObject() == b.RawObject() || !sb.CanRewriteTail(3) {
			return false
		}
		if len(y)-2 > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		sb.WriteJoinedPair(&cx.Poller, y)
		a.RawObject().ExtendExclusiveJoined(cx, sb, len(x), y)
		return true
	}
	if len(y) > limits.MaxStringLength-len(x) {
		cx.ThrowRangeError("invalid string length")
		return false
	}
	sb.WriteString(&cx.Poller, string(y))
	a.RawObject().ExtendExclusive(cx, sb, storage.IsASCII(b, y))
	return true
}

// prependString returns b + a for a variable that held a, with a new head marked exclusive.
func (cx *ExecutionContext) prependString(a, b storage.Value) storage.Value {
	if a.RawObject().ExtConcatCount().Prepends() >= storage.BufferAfter {
		aLen, bLen := a.StringByteLength(), b.StringByteLength()
		if bLen > 0 && bLen <= limits.MaxStringLength-aLen &&
			!b.RawObject().IsReversed() && a.IsASCII() && b.IsASCII() {
			rb := new(storage.ReversedBuilder)
			rb.Grow(&cx.Poller, max(minExclusiveCapacity, aLen+bLen))
			rb.WriteReversed(&cx.Poller, a.RawObject().RawString())
			rb.WriteReversed(&cx.Poller, b.RawString())
			v := cx.NewHeadString(rb, true)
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
			a.RawObject().ExtendHeadExclusive(cx, rb, true)
		}
		return true
	}
	y := b.RawString()
	reversed := b.RawObject().IsReversed()
	if !a.RawObject().IsASCII() && storage.JoinsPair(y, reversed, x, true) {
		if a.RawObject() == b.RawObject() || !rb.CanRewriteHead(3) {
			return false
		}
		if len(y)-2 > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		rb.WriteJoinedPair(&cx.Poller, y, reversed)
		a.RawObject().ExtendHeadExclusiveJoined(rb, b.StringLength())
		return true
	}
	if len(y) > limits.MaxStringLength-len(x) {
		cx.ThrowRangeError("invalid string length")
	}
	ascii := storage.IsASCII(b, y)
	if reversed {
		rb.WriteString(&cx.Poller, string(y))
	} else {
		rb.WriteReversed(&cx.Poller, y)
	}
	a.RawObject().ExtendHeadExclusive(cx, rb, ascii)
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
		if n > limits.MaxStringLength-oldLen {
			cx.ThrowRangeError("invalid string length")
		}
		bytes := shortstrings.Bytes(bits.ReverseBytes64(data))
		rb.Write(&cx.Poller, bytes[shortstrings.MaxBytes-n:])
		return n, true
	}
	if !prefix.RawObject().IsKnownForwardASCII() {
		return 0, false
	}
	if n > limits.MaxStringLength-oldLen {
		cx.ThrowRangeError("invalid string length")
	}
	rb.WriteReversed(&cx.Poller, prefix.RawObject().RawString())
	return n, true
}
