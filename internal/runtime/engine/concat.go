// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"slices"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// AffixString adds an ASCII prefix and suffix to s, throwing if the result is too long.
func (cx *ExecutionContext) AffixString(prefix, s, suffix wtf8.String) wtf8.String {
	maxLen := limits.StringLength()
	if len(prefix)+len(suffix) > maxLen || len(s) > maxLen-len(prefix)-len(suffix) {
		cx.ThrowRangeError("invalid string length")
	}
	n := len(prefix) + len(s) + len(suffix)
	if n <= poll.Interval {
		if n >= poll.WorkThreshold {
			poll.BeforeAllocBytes(cx, int64(n))
		}
		//ekuma:bounded-alloc guarded by n <= poll.Interval and pre-charged with BeforeAllocBytes
		return prefix + s + suffix
	}
	b := wtf8.LimitedBuilder{
		Limit: n,
	}
	b.Grow(cx, n)
	b.TryWriteString(cx, prefix)
	b.TryWriteString(cx, s)
	b.TryWriteString(cx, suffix)
	//ekuma:bounded-wtf8 canonical WTF-8 from LimitedBuilder.BackedString
	return wtf8.String(b.BackedString(cx).Str)
}

// [heap.ConcatCount] tracks repeated concatenations until a string is long enough
// to buffer. Appends use [heap.StringBuf]. Prepends start a right-aligned
// [heap.DequeBuf] with [heap.NewPrependBuf], and two-sided concatenations start
// with space at both ends. Both buffers keep the bytes in forward order.
//
// Only the latest result keeps the builder. Earlier strings may still share its
// bytes, so joining a surrogate pair in place requires an unshared boundary.

const minExclusiveCapacity = 64

// Concat returns the concatenation of the strings a and b.
func (cx *ExecutionContext) Concat(a, b heap.Value) heap.Value {
	if sb := heap.TailBuilder(heap.ValueRawObject(a)); sb != nil {
		maxLen := limits.StringLength()
		// An ASCII suffix cannot join a surrogate pair.
		if heap.ObjectIsKnownASCII(heap.ValueRawObject(b)) {
			y := heap.ObjectRawString(heap.ValueRawObject(b))
			if y == "" {
				return a
			}
			aLen := len(heap.ObjectRawString(heap.ValueRawObject(a)))
			if aLen > maxLen || len(y) > maxLen-aLen {
				cx.ThrowRangeError("invalid string length")
			}
			oldCap := sb.Room()
			sb.WriteString(&cx.Poller, string(y))
			return heap.RealmExtendTailString(cx.realmPart, heap.ValueRawObject(a), sb, true, oldCap)
		}
		if data, n, ok := b.PackedShortString(); ok && shortstrings.IsASCII(data) {
			if n == 0 {
				return a
			}
			aLen := len(heap.ObjectRawString(heap.ValueRawObject(a)))
			if aLen > maxLen || n > maxLen-aLen {
				cx.ThrowRangeError("invalid string length")
				// ThrowRangeError does not return. Returning keeps b's bits out of what
				// Concat saves on entry.
				return heap.Undefined
			}
			bytes := shortstrings.Bytes(data)
			oldCap := sb.Room()
			sb.Write(&cx.Poller, bytes[:n])
			return heap.RealmExtendTailString(cx.realmPart, heap.ValueRawObject(a), sb, true, oldCap)
		}
	}
	if d := heap.DequeBuilder(heap.ValueRawObject(b)); d != nil {
		maxLen := limits.StringLength()
		if heap.ObjectIsKnownASCII(heap.ValueRawObject(a)) {
			x := heap.ObjectRawString(heap.ValueRawObject(a))
			if x == "" {
				return b
			}
			bLen := len(heap.ObjectRawString(heap.ValueRawObject(b)))
			if bLen > maxLen || len(x) > maxLen-bLen {
				cx.ThrowRangeError("invalid string length")
			}
			oldCap := d.BackingCap()
			d.Prepend(&cx.Poller, x)
			return heap.RealmExtendDequeString(cx.realmPart, heap.ValueRawObject(b), d, true, len(x), 0, oldCap)
		}
		if data, n, ok := a.PackedShortString(); ok && shortstrings.IsASCII(data) {
			if n == 0 {
				return b
			}
			bLen := len(heap.ObjectRawString(heap.ValueRawObject(b)))
			if bLen > maxLen || n > maxLen-bLen {
				cx.ThrowRangeError("invalid string length")
				return heap.Undefined
			}
			bytes := shortstrings.Bytes(data)
			oldCap := d.BackingCap()
			d.PrependBytes(&cx.Poller, bytes[:n])
			return heap.RealmExtendDequeASCII(cx.realmPart, heap.ValueRawObject(b), d, n, 0, oldCap)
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
			(aN+bN <= shortstrings.MaxBytes || heap.ShortStringsJoinPair(a, aN, b, bN)) {
			if v, ok := cx.concatShort(a, aN, b, bN); ok {
				return v
			}
		}
	}
	return cx.concat(a, a.String(), b, b.String())
}

func (cx *ExecutionContext) concatShort(a heap.Value, aN int, b heap.Value, bN int) (heap.Value, bool) {
	x, y := heap.ValueShortStringBits(a), heap.ValueShortStringBits(b)
	data, n, ok := shortstrings.Concat(x, aN, y, bN)
	if !ok {
		return heap.Value{}, false
	}
	if n > limits.StringLength() {
		cx.ThrowRangeError("invalid string length")
	}
	return heap.RealmPackedShortString(&cx.realm.realmPart, data, n), true
}

// concat returns the concatenation of a and b. x and y are the str of a and b when those are
// strings, and their string forms otherwise.
func (cx *ExecutionContext) concat(a heap.Value, x wtf8.String, b heap.Value, y wtf8.String) heap.Value {
	if x == "" && b.IsString() {
		return b
	}
	if y == "" && a.IsString() {
		return a
	}
	maxLen := limits.StringLength()
	if len(x) > maxLen || len(y) > maxLen-len(x) {
		if !wtf8.JoinsPair(x, y) || len(x)-2 > maxLen || len(y) > maxLen-(len(x)-2) {
			cx.ThrowRangeError("invalid string length")
		}
	}
	n := len(x) + len(y)
	var ca, cb heap.ConcatCount
	if a.IsString() {
		if sb := heap.TailBuilder(heap.ValueRawObject(a)); sb != nil {
			if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
				nsb := new(heap.StringBuf)
				nsb.Grow(&cx.Poller, n-2)
				nsb.WriteString(&cx.Poller, string(x))
				nsb.WriteJoinedPair(&cx.Poller, y)
				return heap.RealmNewTailString(cx.realmPart, nsb, false)
			}
			oldCap := sb.Room()
			sb.WriteString(&cx.Poller, string(y))
			return heap.RealmExtendTailString(cx.realmPart, heap.ValueRawObject(a), sb, heap.TextIsASCII(&cx.Poller, b, y), oldCap)
		}
		if d := heap.DequeBuilder(heap.ValueRawObject(a)); d != nil {
			if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
				nd := heap.NewDequeBuf(&cx.Poller, n-2)
				nd.Append(&cx.Poller, x)
				nd.AppendJoinedPair(&cx.Poller, y)
				return heap.RealmNewDequeString(cx.realmPart, nd, false)
			}
			oldCap := d.BackingCap()
			d.Append(&cx.Poller, y)
			return heap.RealmExtendDequeString(cx.realmPart, heap.ValueRawObject(a), d, heap.TextIsASCII(&cx.Poller, b, y), 0, len(y), oldCap)
		}
		ca = heap.ObjectExtConcatCount(heap.ValueRawObject(a))
	}
	if b.IsString() {
		if d := heap.DequeBuilder(heap.ValueRawObject(b)); d != nil {
			if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
				nd := heap.NewPrependBuf(&cx.Poller, n-2)
				nd.Prepend(&cx.Poller, y)
				nd.PrependJoinedPair(&cx.Poller, x)
				return heap.RealmNewDequeString(cx.realmPart, nd, false)
			}
			oldCap := d.BackingCap()
			d.Prepend(&cx.Poller, x)
			return heap.RealmExtendDequeString(cx.realmPart, heap.ValueRawObject(b), d, heap.TextIsASCII(&cx.Poller, a, x), len(x), 0, oldCap)
		}
		if heap.TailBuilder(heap.ValueRawObject(b)) != nil {
			cb = heap.BufferAfter
		} else {
			cb = heap.ObjectExtConcatCount(heap.ValueRawObject(b))
		}
	}
	if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
		if n-2 >= heap.MinBufferedLength {
			if ca.Appends() >= heap.BufferAfter {
				sb := new(heap.StringBuf)
				sb.Grow(&cx.Poller, n-2)
				sb.WriteString(&cx.Poller, string(x))
				sb.WriteJoinedPair(&cx.Poller, y)
				return heap.RealmNewTailString(cx.realmPart, sb, false)
			}
			if cb.Prepends() >= heap.BufferAfter {
				d := heap.NewPrependBuf(&cx.Poller, n-2)
				d.Prepend(&cx.Poller, y)
				d.PrependJoinedPair(&cx.Poller, x)
				return heap.RealmNewDequeString(cx.realmPart, d, false)
			}
		}
		if n > poll.Chunk {
			cx.Poll()
		}
		return cx.concatenated(wtf8.Concat(cx, x, y), heap.NextCount(ca, cb))
	}
	if n >= heap.MinBufferedLength {
		if ca.Appends() >= heap.BufferAfter {
			sb := new(heap.StringBuf)
			sb.Grow(&cx.Poller, n)
			sb.WriteString(&cx.Poller, string(x))
			sb.WriteString(&cx.Poller, string(y))
			return heap.RealmNewTailString(cx.realmPart, sb, heap.TextIsASCII(&cx.Poller, a, x) && heap.TextIsASCII(&cx.Poller, b, y))
		}
		if cb.Prepends() >= heap.BufferAfter {
			d := heap.NewPrependBuf(&cx.Poller, n)
			d.Prepend(&cx.Poller, y)
			d.Prepend(&cx.Poller, x)
			return heap.RealmNewDequeString(cx.realmPart, d, heap.TextIsASCII(&cx.Poller, a, x) && heap.TextIsASCII(&cx.Poller, b, y))
		}
		if ca.Both() >= heap.BufferAfter || cb.Both() >= heap.BufferAfter {
			d := heap.NewDequeBuf(&cx.Poller, n)
			d.Append(&cx.Poller, x)
			d.Append(&cx.Poller, y)
			return heap.RealmNewDequeString(cx.realmPart, d, heap.TextIsASCII(&cx.Poller, a, x) && heap.TextIsASCII(&cx.Poller, b, y))
		}
	}
	if n <= shortstrings.MaxBytes {
		var data [shortstrings.MaxBytes]byte
		copy(data[:], x)
		copy(data[len(x):], y)
		//ekuma:bounded-wtf8 canonical WTF-8 short concat buffer
		return heap.RealmShortString(cx.realmPart, wtf8.String(data[:n]))
	}
	if n <= heap.MaxStackConcatBytes {
		var buf [heap.MaxStackConcatBytes]byte
		copy(buf[copy(buf[:], x):], y)
		return cx.memoizedConcat(&buf, n, heap.NextCount(ca, cb))
	}
	if n > poll.Chunk {
		cx.Poll()
		var sb heap.StringBuf
		sb.Grow(&cx.Poller, n)
		sb.WriteString(&cx.Poller, string(x))
		sb.WriteString(&cx.Poller, string(y))
		//ekuma:bounded-wtf8 canonical WTF-8 short concat buffer
		return cx.concatenated(wtf8.String(sb.String()), heap.NextCount(ca, cb))
	}
	if n >= poll.WorkThreshold {
		poll.BeforeAllocBytes(cx, int64(n))
	}
	//ekuma:bounded-alloc pre-charged with BeforeAllocBytes
	return cx.concatenated(x+y, heap.NextCount(ca, cb))
}

// concatStringASCIIBytes returns the concatenation of the non-empty string a and the non-empty
// ASCII bytes y.
func (cx *ExecutionContext) concatStringASCIIBytes(a heap.Value, y []byte) heap.Value {
	aN := a.StringByteLength()
	maxLen := limits.StringLength()
	if aN > maxLen || len(y) > maxLen-aN {
		cx.ThrowRangeError("invalid string length")
	}
	n := aN + len(y)
	if sb := heap.TailBuilder(heap.ValueRawObject(a)); sb != nil {
		oldCap := sb.Room()
		sb.Write(&cx.Poller, y)
		return heap.RealmExtendTailString(cx.realmPart, heap.ValueRawObject(a), sb, true, oldCap)
	}
	if d := heap.DequeBuilder(heap.ValueRawObject(a)); d != nil {
		oldCap := d.BackingCap()
		d.AppendBytes(&cx.Poller, y)
		return heap.RealmExtendDequeASCII(cx.realmPart, heap.ValueRawObject(a), d, 0, len(y), oldCap)
	}
	ca := heap.ObjectExtConcatCount(heap.ValueRawObject(a))
	if n >= heap.MinBufferedLength && ca.Appends() >= heap.BufferAfter {
		sb := new(heap.StringBuf)
		sb.Grow(&cx.Poller, n)
		var ascii bool
		if aN <= shortstrings.MaxBytes {
			data := heap.ValueShortStringBits(a)
			ascii = shortstrings.IsASCII(data)
			ab := shortstrings.Bytes(data)
			sb.Write(&cx.Poller, ab[:aN])
		} else {
			ascii = heap.ObjectIsASCII(heap.ValueRawObject(a), &cx.Poller)
			sb.WriteString(&cx.Poller, string(heap.ObjectRawString(heap.ValueRawObject(a))))
		}
		sb.Write(&cx.Poller, y)
		return heap.RealmNewTailString(cx.realmPart, sb, ascii)
	}
	if n <= shortstrings.MaxBytes {
		var data [shortstrings.MaxBytes]byte
		ab := shortstrings.Bytes(heap.ValueShortStringBits(a))
		copy(data[:], ab[:aN])
		copy(data[aN:], y)
		//ekuma:bounded-wtf8 canonical WTF-8 short concat buffer
		return heap.RealmShortString(cx.realmPart, wtf8.String(data[:n]))
	}
	if n <= heap.MaxStackConcatBytes {
		var buf [heap.MaxStackConcatBytes]byte
		if aN <= shortstrings.MaxBytes {
			ab := shortstrings.Bytes(heap.ValueShortStringBits(a))
			copy(buf[:], ab[:aN])
		} else {
			copy(buf[:], heap.ObjectRawString(heap.ValueRawObject(a)))
		}
		copy(buf[aN:], y)
		return cx.memoizedConcat(&buf, n, heap.NextCount(ca, 0))
	}
	if n > poll.Chunk {
		cx.Poll()
		var sb heap.StringBuf
		sb.Grow(&cx.Poller, n)
		if aN <= shortstrings.MaxBytes {
			ab := shortstrings.Bytes(heap.ValueShortStringBits(a))
			sb.Write(&cx.Poller, ab[:aN])
		} else {
			sb.WriteString(&cx.Poller, string(heap.ObjectRawString(heap.ValueRawObject(a))))
		}
		sb.Write(&cx.Poller, y)
		//ekuma:bounded-wtf8 canonical WTF-8 short concat buffer
		return cx.concatenated(wtf8.String(sb.String()), heap.NextCount(ca, 0))
	}
	if n >= poll.WorkThreshold {
		poll.BeforeAllocBytes(cx, int64(n))
	}
	var sb strings.Builder
	//ekuma:bounded-stdlib exact checked output length after BeforeAllocBytes
	sb.Grow(n)
	if aN <= shortstrings.MaxBytes {
		ab := shortstrings.Bytes(heap.ValueShortStringBits(a))
		sb.Write(ab[:aN])
	} else {
		//ekuma:bounded-stdlib exact checked output length after BeforeAllocBytes
		sb.WriteString(string(heap.ObjectRawString(heap.ValueRawObject(a))))
	}
	sb.Write(y)
	return heap.RealmNewConcatenatedBuilderString(cx.realmPart, &sb, heap.NextCount(ca, 0))
}

// concatASCIIBytesString returns the concatenation of the non-empty ASCII bytes x and the
// non-empty string b.
func (cx *ExecutionContext) concatASCIIBytesString(x []byte, b heap.Value) heap.Value {
	bN := b.StringByteLength()
	maxLen := limits.StringLength()
	if bN > maxLen || len(x) > maxLen-bN {
		cx.ThrowRangeError("invalid string length")
	}
	n := len(x) + bN
	if d := heap.DequeBuilder(heap.ValueRawObject(b)); d != nil {
		oldCap := d.BackingCap()
		d.PrependBytes(&cx.Poller, x)
		return heap.RealmExtendDequeASCII(cx.realmPart, heap.ValueRawObject(b), d, len(x), 0, oldCap)
	}
	cb := heap.ObjectExtConcatCount(heap.ValueRawObject(b))
	if n >= heap.MinBufferedLength && cb.Prepends() >= heap.BufferAfter {
		d := heap.NewPrependBuf(&cx.Poller, n)
		var ascii bool
		if bN <= shortstrings.MaxBytes {
			data := heap.ValueShortStringBits(b)
			ascii = shortstrings.IsASCII(data)
			bb := shortstrings.Bytes(data)
			d.PrependBytes(&cx.Poller, bb[:bN])
		} else {
			ascii = heap.ObjectIsASCII(heap.ValueRawObject(b), &cx.Poller)
			d.Prepend(&cx.Poller, heap.ObjectRawString(heap.ValueRawObject(b)))
		}
		d.PrependBytes(&cx.Poller, x)
		return heap.RealmNewDequeString(cx.realmPart, d, ascii)
	}
	if n <= shortstrings.MaxBytes {
		var data [shortstrings.MaxBytes]byte
		copy(data[:], x)
		bb := shortstrings.Bytes(heap.ValueShortStringBits(b))
		copy(data[len(x):], bb[:bN])
		//ekuma:bounded-wtf8 canonical WTF-8 short concat buffer
		return heap.RealmShortString(cx.realmPart, wtf8.String(data[:n]))
	}
	if n <= heap.MaxStackConcatBytes {
		var buf [heap.MaxStackConcatBytes]byte
		copy(buf[:], x)
		if bN <= shortstrings.MaxBytes {
			bb := shortstrings.Bytes(heap.ValueShortStringBits(b))
			copy(buf[len(x):], bb[:bN])
		} else {
			copy(buf[len(x):], heap.ObjectRawString(heap.ValueRawObject(b)))
		}
		return cx.memoizedConcat(&buf, n, heap.NextCount(0, cb))
	}
	if n > poll.Chunk {
		cx.Poll()
		var sb heap.StringBuf
		sb.Grow(&cx.Poller, n)
		sb.Write(&cx.Poller, x)
		if bN <= shortstrings.MaxBytes {
			bb := shortstrings.Bytes(heap.ValueShortStringBits(b))
			sb.Write(&cx.Poller, bb[:bN])
		} else {
			sb.WriteString(&cx.Poller, string(heap.ObjectRawString(heap.ValueRawObject(b))))
		}
		//ekuma:bounded-wtf8 canonical WTF-8 short concat buffer
		return cx.concatenated(wtf8.String(sb.String()), heap.NextCount(0, cb))
	}
	if n >= poll.WorkThreshold {
		poll.BeforeAllocBytes(cx, int64(n))
	}
	var sb strings.Builder
	//ekuma:bounded-stdlib exact checked output length after BeforeAllocBytes
	sb.Grow(n)
	sb.Write(x)
	if bN <= shortstrings.MaxBytes {
		bb := shortstrings.Bytes(heap.ValueShortStringBits(b))
		sb.Write(bb[:bN])
	} else {
		//ekuma:bounded-stdlib exact checked output length after BeforeAllocBytes
		sb.WriteString(string(heap.ObjectRawString(heap.ValueRawObject(b))))
	}
	return heap.RealmNewConcatenatedBuilderString(cx.realmPart, &sb, heap.NextCount(0, cb))
}

// ConcatStrings returns the concatenation of the strings parts.
func (cx *ExecutionContext) ConcatStrings(parts []heap.Value) heap.Value {
	maxLen := limits.StringLength()
	if len(parts) >= 2 && heap.TailBuilder(heap.ValueRawObject(parts[0])) == nil && heap.DequeBuilder(heap.ValueRawObject(parts[len(parts)-1])) == nil {
		var buf [heap.MaxStackConcatBytes]byte
		bufCap := min(len(buf), maxLen)
		var written, nonEmpty int
		last := -1
		fast := true
		//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64) or stringPartsOnStack (16)
		for idx, p := range parts {
			o := heap.ValueRawObject(p)
			nbytes := len(heap.ObjectRawString(o))
			if nbytes == 0 {
				continue
			}
			if written+nbytes > bufCap {
				fast = false
				break
			}
			if nbytes == 1 {
				buf[written] = byte(heap.ValueShortStringBits(p))
				written++
			} else if nbytes <= shortstrings.MaxBytes {
				data := heap.ValueShortStringBits(p)
				if nbytes >= 3 && !shortstrings.IsASCII(data) {
					fast = false
					break
				}
				b := shortstrings.Bytes(data)
				copy(buf[written:], b[:nbytes])
				written += nbytes
			} else {
				if !heap.ObjectIsASCII(o, &cx.Poller) {
					fast = false
					break
				}
				copy(buf[written:], heap.ObjectRawString(o))
				written += nbytes
			}
			nonEmpty++
			last = idx
		}
		if fast {
			switch nonEmpty {
			case 0:
				return heap.EmptyString()
			case 1:
				return parts[last]
			}
			if written <= shortstrings.MaxBytes {
				//ekuma:bounded-wtf8 canonical WTF-8 short concat buffer
				return heap.RealmShortString(cx.realmPart, wtf8.String(buf[:written]))
			}
			ca := heap.ObjectExtConcatCount(heap.ValueRawObject(parts[0]))
			cb := heap.ObjectExtConcatCount(heap.ValueRawObject(parts[len(parts)-1]))
			if written < heap.MinBufferedLength || ca.Appends() < heap.BufferAfter && cb.Prepends() < heap.BufferAfter {
				var count heap.ConcatCount
				if len(parts) == 3 && nonEmpty == 3 {
					count = heap.NextWrapCount(ca, heap.ObjectExtConcatCount(heap.ValueRawObject(parts[1])), cb)
				} else {
					count = heap.NextCount(ca, cb)
				}
				return cx.memoizedConcat(&buf, written, count)
			}
		}
	}
	var n, nonEmpty, previousBytes int
	var needsUnpacking bool
	last := -1
	//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64) or stringPartsOnStack (16)
	for i, p := range parts {
		nbytes := len(heap.ObjectRawString(heap.ValueRawObject(p)))
		needsUnpacking = needsUnpacking || nbytes <= shortstrings.MaxBytes && !heap.ObjectIsInterned(heap.ValueRawObject(p))
		if nbytes == 0 {
			continue
		}
		// A lone surrogate occupies three bytes in WTF-8.
		if previousBytes >= 3 && nbytes >= 3 && wtf8.JoinsPair(parts[last].String(), p.String()) {
			b := wtf8.LimitedBuilder{Limit: maxLen}
			//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64) or stringPartsOnStack (16)
			for _, part := range parts {
				if data, sn, ok := part.PackedShortString(); ok {
					sbuf := shortstrings.Bytes(data)
					if !b.TryWriteStringBytes(cx, sbuf[:sn]) {
						cx.ThrowRangeError("invalid string length")
					}
				} else if !b.TryWriteString(cx, part.String()) {
					cx.ThrowRangeError("invalid string length")
				}
			}
			return cx.realmPart.NewBuilderString(&b.Builder)
		}
		if nonEmpty > 0 && (n > maxLen || nbytes > maxLen-n) {
			cx.ThrowRangeError("invalid string length")
		}
		n += nbytes
		last = i
		previousBytes = nbytes
		nonEmpty++
	}
	switch nonEmpty {
	case 0:
		return heap.EmptyString()
	case 1:
		return parts[last]
	}

	first := heap.ValueRawObject(parts[0])
	if sb := heap.TailBuilder(first); sb != nil {
		oldCap := sb.Room()
		ascii := true
		//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64) or stringPartsOnStack (16)
		for _, p := range parts[1:] {
			s := p.String()
			sb.WriteString(&cx.Poller, string(s))
			ascii = ascii && heap.TextIsASCII(&cx.Poller, p, s)
		}
		return heap.RealmExtendTailString(cx.realmPart, first, sb, ascii, oldCap)
	}
	if len(parts) == 3 {
		mid := heap.ValueRawObject(parts[1])
		if d := heap.DequeBuilder(mid); d != nil {
			oldCap := d.BackingCap()
			pre := parts[0].String()
			suf := parts[2].String()
			d.Wrap(&cx.Poller, pre, suf)
			return heap.RealmExtendDequeString(cx.realmPart, mid, d, heap.TextIsASCII(&cx.Poller, parts[0], pre) && heap.TextIsASCII(&cx.Poller, parts[2], suf), len(pre), len(suf), oldCap)
		}
	}
	if end := heap.ValueRawObject(parts[len(parts)-1]); end != nil {
		if d := heap.DequeBuilder(end); d != nil {
			oldCap := d.BackingCap()
			oldLen := d.Len()
			ascii := true
			//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64) or stringPartsOnStack (16)
			for _, p := range slices.Backward(parts[:len(parts)-1]) {
				s := p.String()
				d.Prepend(&cx.Poller, s)
				ascii = ascii && heap.TextIsASCII(&cx.Poller, p, s)
			}
			return heap.RealmExtendDequeString(cx.realmPart, end, d, ascii, d.Len()-oldLen, 0, oldCap)
		}
	}
	ca := heap.ObjectExtConcatCount(first)
	cb := heap.ObjectExtConcatCount(heap.ValueRawObject(parts[len(parts)-1]))
	var count heap.ConcatCount
	if len(parts) == 3 && nonEmpty == 3 {
		mid := heap.ValueRawObject(parts[1])
		cm := heap.ObjectExtConcatCount(mid)
		if n >= heap.MinBufferedLength && cm.Both() >= heap.BufferAfter {
			d := heap.NewDequeBuf(&cx.Poller, n)
			pre := parts[0].String()
			m := parts[1].String()
			suf := parts[2].String()
			d.Append(&cx.Poller, pre)
			d.Append(&cx.Poller, m)
			d.Append(&cx.Poller, suf)
			return heap.RealmNewDequeString(cx.realmPart, d, heap.TextIsASCII(&cx.Poller, parts[0], pre) && heap.TextIsASCII(&cx.Poller, parts[1], m) && heap.TextIsASCII(&cx.Poller, parts[2], suf))
		}
		count = heap.NextWrapCount(ca, cm, cb)
	} else {
		count = heap.NextCount(ca, cb)
	}
	if n < heap.MinBufferedLength || ca.Appends() < heap.BufferAfter && cb.Prepends() < heap.BufferAfter {
		if n <= heap.MaxStackConcatBytes {
			return cx.concatSmall(parts, n, count, needsUnpacking)
		}
		if n > poll.Chunk {
			cx.Poll()
			var sb heap.StringBuf
			sb.Grow(&cx.Poller, n)
			//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64) or stringPartsOnStack (16)
			for _, p := range parts {
				sb.WriteString(&cx.Poller, string(p.String()))
			}
			//ekuma:bounded-wtf8 canonical WTF-8 short concat buffer
			return cx.concatenated(wtf8.String(sb.String()), count)
		}
		if n >= poll.WorkThreshold {
			poll.BeforeAllocBytes(cx, int64(n))
		}
		var sb strings.Builder
		//ekuma:bounded-stdlib exact checked output length after polled size sum
		sb.Grow(n)
		if needsUnpacking {
			//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64) or stringPartsOnStack (16)
			for _, p := range parts {
				if heap.ValueIsShortString(p) {
					heap.ValueWriteShortString(p, &sb)
				} else {
					//ekuma:bounded-stdlib exact checked output length after polled size sum
					sb.WriteString(string(heap.ObjectRawString(heap.ValueRawObject(p))))
				}
			}
		} else {
			//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64) or stringPartsOnStack (16)
			for _, p := range parts {
				//ekuma:bounded-stdlib exact checked output length after polled size sum
				sb.WriteString(string(heap.ObjectRawString(heap.ValueRawObject(p))))
			}
		}
		return heap.RealmNewConcatenatedBuilderString(cx.realmPart, &sb, count)
	}
	return cx.newBuffered(parts, n, ca.Appends() >= heap.BufferAfter)
}

// checkConcatLength throws a RangeError if concatenating parts exceeds the active string length limit.
func (cx *ExecutionContext) checkConcatLength(parts []heap.Value) {
	maxLen := limits.StringLength()
	var n, nonEmpty int
	//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64)
	for _, p := range parts {
		nbytes := len(heap.ObjectRawString(heap.ValueRawObject(p)))
		if nbytes == 0 {
			continue
		}
		if nonEmpty > 0 && (n > maxLen || nbytes > maxLen-n) {
			cx.checkConcatLengthSlow(parts)
			return
		}
		n += nbytes
		nonEmpty++
	}
}

func (cx *ExecutionContext) checkConcatLengthSlow(parts []heap.Value) {
	maxLen := limits.StringLength()
	var n, nonEmpty, previousBytes int
	last := -1
	//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64)
	for i, p := range parts {
		nbytes := len(heap.ObjectRawString(heap.ValueRawObject(p)))
		if nbytes == 0 {
			continue
		}
		// Joining a trailing high surrogate with a leading low surrogate shrinks the
		// WTF-8 byte length by 2 bytes (3 + 3 -> 4).
		if previousBytes >= 3 && nbytes >= 3 && wtf8.JoinsPair(parts[last].String(), p.String()) {
			n -= 2
		}
		if nonEmpty > 0 && (n > maxLen || nbytes > maxLen-n) {
			cx.ThrowRangeError("invalid string length")
		}
		n += nbytes
		last = i
		previousBytes = nbytes
		nonEmpty++
	}
}

// concatSmall joins parts with total byte length n, at most heap.MaxStackConcatBytes.
// No part is reversed and no boundary forms a surrogate pair.
func (cx *ExecutionContext) concatSmall(parts []heap.Value, n int, count heap.ConcatCount, needsUnpacking bool) heap.Value {
	if n <= shortstrings.MaxBytes {
		// Every part is a short string, whose value holds its bytes packed.
		var data uint64
		var shift int
		//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64) and total length <= MaxStackConcatBytes
		for _, p := range parts {
			data |= heap.ValueShortStringBits(p) << shift
			shift += 8 * len(heap.ObjectRawString(heap.ValueRawObject(p)))
		}
		return heap.RealmPackedShortString(&cx.realm.realmPart, data, n)
	}
	var buf [heap.MaxStackConcatBytes]byte
	var written int
	if needsUnpacking {
		//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64) and total length <= MaxStackConcatBytes
		for _, p := range parts {
			if nbytes := len(heap.ObjectRawString(heap.ValueRawObject(p))); nbytes <= shortstrings.MaxBytes {
				b := shortstrings.Bytes(heap.ValueShortStringBits(p))
				written += copy(buf[written:], b[:nbytes])
			} else {
				written += copy(buf[written:], heap.ObjectRawString(heap.ValueRawObject(p)))
			}
		}
	} else {
		//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64) and total length <= MaxStackConcatBytes
		for _, p := range parts {
			written += copy(buf[written:], heap.ObjectRawString(heap.ValueRawObject(p)))
		}
	}
	return cx.memoizedConcat(&buf, n, count)
}

// newBuffered returns the concatenation of the strings parts as the tail of a new StringBuf if
// tail is set, and as a right-aligned DequeBuf otherwise. n is the length in bytes.
func (cx *ExecutionContext) newBuffered(parts []heap.Value, n int, tail bool) heap.Value {
	ascii := true
	if tail {
		sb := new(heap.StringBuf)
		sb.Grow(&cx.Poller, n)
		//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64)
		for _, p := range parts {
			s := p.String()
			sb.WriteString(&cx.Poller, string(s))
			ascii = ascii && heap.TextIsASCII(&cx.Poller, p, s)
		}
		return heap.RealmNewTailString(cx.realmPart, sb, ascii)
	}
	d := heap.NewPrependBuf(&cx.Poller, n)
	//ekuma:bounded-loop len(parts) bounded by maxConcatParts (64)
	for _, p := range slices.Backward(parts) {
		s := p.String()
		d.Prepend(&cx.Poller, s)
		ascii = ascii && heap.TextIsASCII(&cx.Poller, p, s)
	}
	return heap.RealmNewDequeString(cx.realmPart, d, ascii)
}

// concatenated returns s, the result of a concatenation without a builder, whose
// [heap.ConcatCount] is count.
func (cx *ExecutionContext) concatenated(s wtf8.String, count heap.ConcatCount) heap.Value {
	if len(s) <= shortstrings.MaxBytes {
		return cx.NewString(s)
	}
	return heap.RealmNewConcatenatedString(cx.realmPart, s, count)
}

// appendString returns the concatenation of the strings a and b for an append to a variable that
// holds a and receives the result. A result that is a new builder string is exclusively owned.
func (cx *ExecutionContext) appendString(a, b heap.Value) heap.Value {
	if heap.ObjectExtConcatCount(heap.ValueRawObject(a)).Appends() >= heap.BufferAfter {
		maxLen := limits.StringLength()
		aLen, bLen := a.StringByteLength(), b.StringByteLength()
		if bLen > 0 && aLen <= maxLen && bLen <= maxLen-aLen && a.IsASCII(cx) && b.IsASCII(cx) {
			sb := new(heap.StringBuf)
			sb.Grow(&cx.Poller, max(minExclusiveCapacity, aLen+bLen))
			sb.WriteString(&cx.Poller, string(heap.ObjectRawString(heap.ValueRawObject(a))))
			sb.WriteString(&cx.Poller, string(b.String()))
			v := heap.RealmNewTailString(cx.realmPart, sb, true)
			heap.ObjectMarkExclusive(heap.ValueRawObject(v))
			return v
		}
	}
	v := cx.Concat(a, b)
	if heap.ValueRawObject(v) != heap.ValueRawObject(a) && heap.ValueRawObject(v) != heap.ValueRawObject(b) &&
		(heap.TailBuilder(heap.ValueRawObject(v)) != nil || heap.DequeBuilder(heap.ValueRawObject(v)) != nil) {
		heap.ObjectMarkExclusive(heap.ValueRawObject(v))
	}
	return v
}

// appendInPlace appends the string b to the string a, which is exclusively owned,
// and reports whether it did.
func (cx *ExecutionContext) appendInPlace(a, b heap.Value) bool {
	maxLen := limits.StringLength()
	if sb := heap.TailBuilder(heap.ValueRawObject(a)); sb != nil {
		x := heap.ObjectRawString(heap.ValueRawObject(a))
		if heap.ObjectIsKnownASCII(heap.ValueRawObject(b)) {
			y := heap.ObjectRawString(heap.ValueRawObject(b))
			if len(y) == 0 {
				return true
			}
			if len(x) > maxLen || len(y) > maxLen-len(x) {
				cx.ThrowRangeError("invalid string length")
				return false
			}
			sb.WriteString(&cx.Poller, string(y))
			heap.ObjectExtendExclusive(heap.ValueRawObject(a), cx, sb, true)
			return true
		}
		if data, n, ok := b.PackedShortString(); ok && shortstrings.IsASCII(data) {
			if n == 0 {
				return true
			}
			if len(x) > maxLen || n > maxLen-len(x) {
				cx.ThrowRangeError("invalid string length")
				return false
			}
			bytes := shortstrings.Bytes(data)
			sb.Write(&cx.Poller, bytes[:n])
			heap.ObjectExtendExclusive(heap.ValueRawObject(a), cx, sb, true)
			return true
		}
		y := b.String()
		if len(y) == 0 {
			return true
		}
		if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
			if heap.ValueRawObject(a) == heap.ValueRawObject(b) || !sb.CanRewriteTail(3) {
				return false
			}
			if len(x)-2 > maxLen || len(y) > maxLen-(len(x)-2) {
				cx.ThrowRangeError("invalid string length")
				return false
			}
			sb.WriteJoinedPair(&cx.Poller, y)
			heap.ObjectExtendExclusiveJoined(heap.ValueRawObject(a), cx, sb, len(x), y)
			return true
		}
		if len(x) > maxLen || len(y) > maxLen-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		sb.WriteString(&cx.Poller, string(y))
		heap.ObjectExtendExclusive(heap.ValueRawObject(a), cx, sb, heap.TextIsASCII(&cx.Poller, b, y))
		return true
	}
	d := heap.DequeBuilder(heap.ValueRawObject(a))
	if d == nil {
		return false
	}
	x := heap.ObjectRawString(heap.ValueRawObject(a))
	if heap.ObjectIsKnownASCII(heap.ValueRawObject(b)) {
		y := heap.ObjectRawString(heap.ValueRawObject(b))
		if len(y) == 0 {
			return true
		}
		if len(x) > maxLen || len(y) > maxLen-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		d.Append(&cx.Poller, y)
		heap.ObjectExtendDequeExclusive(heap.ValueRawObject(a), cx, d, true, y, false)
		return true
	}
	if data, n, ok := b.PackedShortString(); ok && shortstrings.IsASCII(data) {
		if n == 0 {
			return true
		}
		if len(x) > maxLen || n > maxLen-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		bytes := shortstrings.Bytes(data)
		d.AppendBytes(&cx.Poller, bytes[:n])
		heap.ObjectExtendDequeExclusiveASCII(heap.ValueRawObject(a), cx, d, n, false)
		return true
	}
	y := b.String()
	if len(y) == 0 {
		return true
	}
	if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(x, y) {
		if heap.ValueRawObject(a) == heap.ValueRawObject(b) || !d.CanRewriteBack(3) {
			return false
		}
		if len(x)-2 > maxLen || len(y) > maxLen-(len(x)-2) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		d.AppendJoinedPair(&cx.Poller, y)
		heap.ObjectExtendDequeExclusiveJoined(heap.ValueRawObject(a), cx, d, len(x), b.StringLength(cx), false)
		return true
	}
	if len(x) > maxLen || len(y) > maxLen-len(x) {
		cx.ThrowRangeError("invalid string length")
		return false
	}
	d.Append(&cx.Poller, y)
	heap.ObjectExtendDequeExclusive(heap.ValueRawObject(a), cx, d, heap.TextIsASCII(&cx.Poller, b, y), y, false)
	return true
}

// prependString returns b + a for a variable that held a, with a new deque marked exclusive.
func (cx *ExecutionContext) prependString(a, b heap.Value) heap.Value {
	if heap.ObjectExtConcatCount(heap.ValueRawObject(a)).Prepends() >= heap.BufferAfter {
		maxLen := limits.StringLength()
		aLen, bLen := a.StringByteLength(), b.StringByteLength()
		if bLen > 0 && aLen <= maxLen && bLen <= maxLen-aLen && a.IsASCII(cx) && b.IsASCII(cx) {
			d := heap.NewPrependBuf(&cx.Poller, max(minExclusiveCapacity, aLen+bLen))
			d.Prepend(&cx.Poller, heap.ObjectRawString(heap.ValueRawObject(a)))
			d.Prepend(&cx.Poller, b.String())
			v := heap.RealmNewDequeString(cx.realmPart, d, true)
			heap.ObjectMarkExclusive(heap.ValueRawObject(v))
			return v
		}
	}
	v := cx.Concat(b, a)
	if heap.ValueRawObject(v) != heap.ValueRawObject(a) && heap.ValueRawObject(v) != heap.ValueRawObject(b) && heap.DequeBuilder(heap.ValueRawObject(v)) != nil {
		heap.ObjectMarkExclusive(heap.ValueRawObject(v))
	}
	return v
}

// prependInPlace prepends b to the exclusive string a when its deque can hold the result.
func (cx *ExecutionContext) prependInPlace(a, b heap.Value) bool {
	d := heap.DequeBuilder(heap.ValueRawObject(a))
	if d == nil {
		return false
	}
	maxLen := limits.StringLength()
	x := heap.ObjectRawString(heap.ValueRawObject(a))
	if heap.ObjectIsKnownASCII(heap.ValueRawObject(b)) {
		y := heap.ObjectRawString(heap.ValueRawObject(b))
		if len(y) == 0 {
			return true
		}
		if len(x) > maxLen || len(y) > maxLen-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		d.Prepend(&cx.Poller, y)
		heap.ObjectExtendDequeExclusive(heap.ValueRawObject(a), cx, d, true, y, true)
		return true
	}
	if data, n, ok := b.PackedShortString(); ok && shortstrings.IsASCII(data) {
		if n == 0 {
			return true
		}
		if len(x) > maxLen || n > maxLen-len(x) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		bytes := shortstrings.Bytes(data)
		d.PrependBytes(&cx.Poller, bytes[:n])
		heap.ObjectExtendDequeExclusiveASCII(heap.ValueRawObject(a), cx, d, n, true)
		return true
	}
	y := b.String()
	if len(y) == 0 {
		return true
	}
	if len(y) >= 3 && len(x) >= 3 && wtf8.JoinsPair(y, x) {
		if heap.ValueRawObject(a) == heap.ValueRawObject(b) || !d.CanRewriteFront(3) {
			return false
		}
		if len(x)-2 > maxLen || len(y) > maxLen-(len(x)-2) {
			cx.ThrowRangeError("invalid string length")
			return false
		}
		d.PrependJoinedPair(&cx.Poller, y)
		heap.ObjectExtendDequeExclusiveJoined(heap.ValueRawObject(a), cx, d, len(x), b.StringLength(cx), true)
		return true
	}
	if len(x) > maxLen || len(y) > maxLen-len(x) {
		cx.ThrowRangeError("invalid string length")
		return false
	}
	d.Prepend(&cx.Poller, y)
	heap.ObjectExtendDequeExclusive(heap.ValueRawObject(a), cx, d, heap.TextIsASCII(&cx.Poller, b, y), y, true)
	return true
}
