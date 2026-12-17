// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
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
		if b.RawObject().IsKnownASCII() {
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
	if d := storage.DequeBuilder(b.RawObject()); d != nil {
		if a.RawObject().IsKnownASCII() {
			x := a.RawObject().RawString()
			if x == "" {
				return b
			}
			if len(x) > limits.MaxStringLength-len(b.RawObject().RawString()) {
				cx.ThrowRangeError("invalid string length")
			}
			d.Prepend(&cx.Poller, x)
			return cx.ExtendDequeString(b.RawObject(), d, true, x, "")
		}
		if data, n, ok := a.PackedShortString(); ok && shortstrings.IsASCII(data) {
			if n == 0 {
				return b
			}
			if n > limits.MaxStringLength-len(b.RawObject().RawString()) {
				cx.ThrowRangeError("invalid string length")
				return storage.Undefined
			}
			bytes := shortstrings.Bytes(data)
			d.PrependBytes(&cx.Poller, bytes[:n])
			return cx.ExtendDequeASCII(b.RawObject(), d, n, 0)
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
		if !wtf8.JoinsPair(x, y) || len(y)-2 > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
		}
	}
	n := len(x) + len(y)
	var ca, cb storage.ConcatCount
	if a.IsString() {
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
				nd := storage.NewDequeBuf(&cx.Poller, n-2)
				nd.Append(&cx.Poller, x)
				nd.AppendJoinedPair(&cx.Poller, y)
				return cx.NewDequeString(nd, false)
			}
			d.Append(&cx.Poller, y)
			return cx.ExtendDequeString(a.RawObject(), d, storage.IsASCII(b, y), "", y)
		}
		ca = a.RawObject().ExtConcatCount()
	}
	if b.IsString() {
		if d := storage.DequeBuilder(b.RawObject()); d != nil {
			if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
				nd := storage.NewPrependBuf(&cx.Poller, n-2)
				nd.Prepend(&cx.Poller, y)
				nd.PrependJoinedPair(&cx.Poller, x)
				return cx.NewDequeString(nd, false)
			}
			d.Prepend(&cx.Poller, x)
			return cx.ExtendDequeString(b.RawObject(), d, storage.IsASCII(a, x), x, "")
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
				d := storage.NewPrependBuf(&cx.Poller, n-2)
				d.Prepend(&cx.Poller, y)
				d.PrependJoinedPair(&cx.Poller, x)
				return cx.NewDequeString(d, false)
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
			d := storage.NewPrependBuf(&cx.Poller, n)
			d.Prepend(&cx.Poller, y)
			d.Prepend(&cx.Poller, x)
			return cx.NewDequeString(d, storage.IsASCII(a, x) && storage.IsASCII(b, y))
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
	if sb := storage.TailBuilder(a.RawObject()); sb != nil {
		sb.Write(&cx.Poller, y)
		return cx.ExtendTailString(a.RawObject(), sb, true)
	}
	if d := storage.DequeBuilder(a.RawObject()); d != nil {
		d.AppendBytes(&cx.Poller, y)
		return cx.ExtendDequeASCII(a.RawObject(), d, 0, len(y))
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
	if d := storage.DequeBuilder(b.RawObject()); d != nil {
		d.PrependBytes(&cx.Poller, x)
		return cx.ExtendDequeASCII(b.RawObject(), d, len(x), 0)
	}
	cb := b.RawObject().ExtConcatCount()
	if n >= storage.MinBufferedLength && cb.Prepends() >= storage.BufferAfter {
		d := storage.NewPrependBuf(&cx.Poller, n)
		var ascii bool
		if bN <= shortstrings.MaxBytes {
			data := b.ShortStringBits()
			ascii = shortstrings.IsASCII(data)
			bb := shortstrings.Bytes(data)
			d.PrependBytes(&cx.Poller, bb[:bN])
		} else {
			ascii = b.RawObject().IsASCII()
			d.Prepend(&cx.Poller, b.RawObject().RawString())
		}
		d.PrependBytes(&cx.Poller, x)
		return cx.NewDequeString(d, ascii)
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

// ConcatStrings returns the concatenation of the strings parts.
func (cx *ExecutionContext) ConcatStrings(parts []storage.Value) storage.Value {
	if len(parts) >= 2 && storage.TailBuilder(parts[0].RawObject()) == nil && storage.DequeBuilder(parts[len(parts)-1].RawObject()) == nil {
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
			if written+nbytes > len(buf) {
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
	last := -1
	for i, p := range parts {
		nbytes := len(p.RawObject().RawString())
		needsUnpacking = needsUnpacking || nbytes <= shortstrings.MaxBytes && !p.RawObject().IsInterned()
		if nbytes == 0 {
			continue
		}
		// A lone surrogate occupies three bytes in WTF-8.
		if previousBytes >= 3 && nbytes >= 3 && wtf8.JoinsPair(parts[last].RawString(), p.RawString()) {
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
			d.Wrap(&cx.Poller, pre, suf)
			return cx.ExtendDequeString(mid, d, storage.IsASCII(parts[0], pre) && storage.IsASCII(parts[2], suf), pre, suf)
		}
	}
	if end := parts[len(parts)-1].RawObject(); end != nil {
		if d := storage.DequeBuilder(end); d != nil {
			oldLen := d.Len()
			ascii := true
			for _, p := range slices.Backward(parts[:len(parts)-1]) {
				s := p.RawString()
				d.Prepend(&cx.Poller, s)
				ascii = ascii && storage.IsASCII(p, s)
			}
			prepended := wtf8.String(d.Buf()[d.Start() : d.End()-oldLen])
			return cx.ExtendDequeString(end, d, ascii, prepended, "")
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
		if previousBytes >= 3 && nbytes >= 3 && wtf8.JoinsPair(parts[last].RawString(), p.RawString()) {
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

// newBuffered returns the concatenation of the strings parts as the tail of a new StringBuf if
// tail is set, and as a right-aligned DequeBuf otherwise. n is the length in bytes.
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
	d := storage.NewPrependBuf(&cx.Poller, n)
	for _, p := range slices.Backward(parts) {
		s := p.RawString()
		d.Prepend(&cx.Poller, s)
		ascii = ascii && storage.IsASCII(p, s)
	}
	return cx.NewDequeString(d, ascii)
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
// holds a and receives the result. A result that is a new builder string is exclusively owned.
func (cx *ExecutionContext) appendString(a, b storage.Value) storage.Value {
	if a.RawObject().ExtConcatCount().Appends() >= storage.BufferAfter {
		aLen, bLen := a.StringByteLength(), b.StringByteLength()
		if bLen > 0 && bLen <= limits.MaxStringLength-aLen && a.IsASCII() && b.IsASCII() {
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
	if v.RawObject() != a.RawObject() && v.RawObject() != b.RawObject() &&
		(storage.TailBuilder(v.RawObject()) != nil || storage.DequeBuilder(v.RawObject()) != nil) {
		v.RawObject().MarkExclusive()
	}
	return v
}

// appendInPlace appends the string b to the string a, which is exclusively owned,
// and reports whether it did.
func (cx *ExecutionContext) appendInPlace(a, b storage.Value) bool {
	if sb := storage.TailBuilder(a.RawObject()); sb != nil {
		x := a.RawObject().RawString()
		if b.RawObject().IsKnownASCII() {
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
	d := storage.DequeBuilder(a.RawObject())
	if d == nil {
		return false
	}
	x := a.RawObject().RawString()
	if b.RawObject().IsKnownASCII() {
		y := b.RawObject().RawString()
		if len(y) > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		d.Append(&cx.Poller, y)
		a.RawObject().ExtendDequeExclusive(cx, d, true, y, false)
		return true
	}
	if data, n, ok := b.PackedShortString(); ok && shortstrings.IsASCII(data) {
		if n > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		bytes := shortstrings.Bytes(data)
		d.AppendBytes(&cx.Poller, bytes[:n])
		a.RawObject().ExtendDequeExclusiveASCII(d, n, false)
		return true
	}
	y := b.RawString()
	if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
		if a.RawObject() == b.RawObject() || !d.CanRewriteBack(3) {
			return false
		}
		if len(y)-2 > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		d.AppendJoinedPair(&cx.Poller, y)
		a.RawObject().ExtendDequeExclusiveJoined(d, len(x), b.StringLength(), false)
		return true
	}
	if len(y) > limits.MaxStringLength-len(x) {
		cx.ThrowRangeError("invalid string length")
		return false
	}
	d.Append(&cx.Poller, y)
	a.RawObject().ExtendDequeExclusive(cx, d, storage.IsASCII(b, y), y, false)
	return true
}

// prependString returns b + a for a variable that held a, with a new deque marked exclusive.
func (cx *ExecutionContext) prependString(a, b storage.Value) storage.Value {
	if a.RawObject().ExtConcatCount().Prepends() >= storage.BufferAfter {
		aLen, bLen := a.StringByteLength(), b.StringByteLength()
		if bLen > 0 && bLen <= limits.MaxStringLength-aLen && a.IsASCII() && b.IsASCII() {
			d := storage.NewPrependBuf(&cx.Poller, max(minExclusiveCapacity, aLen+bLen))
			d.Prepend(&cx.Poller, a.RawObject().RawString())
			d.Prepend(&cx.Poller, b.RawString())
			v := cx.NewDequeString(d, true)
			v.RawObject().MarkExclusive()
			return v
		}
	}
	v := cx.Concat(b, a)
	if v.RawObject() != a.RawObject() && v.RawObject() != b.RawObject() && storage.DequeBuilder(v.RawObject()) != nil {
		v.RawObject().MarkExclusive()
	}
	return v
}

// prependInPlace prepends b to the exclusive string a when its deque can hold the result.
func (cx *ExecutionContext) prependInPlace(a, b storage.Value) bool {
	d := storage.DequeBuilder(a.RawObject())
	if d == nil {
		return false
	}
	x := a.RawObject().RawString()
	if b.RawObject().IsKnownASCII() {
		y := b.RawObject().RawString()
		if len(y) == 0 {
			return true
		}
		if len(y) > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		d.Prepend(&cx.Poller, y)
		a.RawObject().ExtendDequeExclusive(cx, d, true, y, true)
		return true
	}
	if data, n, ok := b.PackedShortString(); ok && shortstrings.IsASCII(data) {
		if n == 0 {
			return true
		}
		if n > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		bytes := shortstrings.Bytes(data)
		d.PrependBytes(&cx.Poller, bytes[:n])
		a.RawObject().ExtendDequeExclusiveASCII(d, n, true)
		return true
	}
	y := b.RawString()
	if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(y, x) {
		if a.RawObject() == b.RawObject() || !d.CanRewriteFront(3) {
			return false
		}
		if len(y)-2 > limits.MaxStringLength-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		d.PrependJoinedPair(&cx.Poller, y)
		a.RawObject().ExtendDequeExclusiveJoined(d, len(x), b.StringLength(), true)
		return true
	}
	if len(y) > limits.MaxStringLength-len(x) {
		cx.ThrowRangeError("invalid string length")
		return false
	}
	d.Prepend(&cx.Poller, y)
	a.RawObject().ExtendDequeExclusive(cx, d, storage.IsASCII(b, y), y, true)
	return true
}
