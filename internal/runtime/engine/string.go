// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func (cx *ExecutionContext) checkStringLength(n int) {
	if n > limits.StringLength() {
		cx.ThrowRangeError("invalid string length")
	}
}

// NewString returns the string s as a value, throwing a RangeError if s exceeds the active string length limit.
func (cx *ExecutionContext) NewString(s wtf8.String) heap.Value {
	cx.checkStringLength(len(s))
	return cx.realmPart.NewString(s)
}

// ExistingString returns an already-allocated string s as a value without re-checking
// the dynamic string length limit.
func (cx *ExecutionContext) ExistingString(s wtf8.String) heap.Value {
	return cx.realmPart.NewString(s)
}

// NewStringWithBacking returns s as a string value with a backing buffer of backingLen bytes,
// throwing a RangeError if s exceeds the active string length limit.
func (cx *ExecutionContext) NewStringWithBacking(s wtf8.String, backingLen int) heap.Value {
	cx.checkStringLength(len(s))
	return cx.realmPart.NewStringWithBacking(s, backingLen)
}

// NewBackedString returns s as a string value, throwing a RangeError if s exceeds the active string length limit.
func (cx *ExecutionContext) NewBackedString(s wtf8.BackedString) heap.Value {
	cx.checkStringLength(len(s.Str))
	return cx.realmPart.NewBackedString(s)
}

// NewOwnedString returns the string s as an owned string value, throwing a RangeError if s exceeds the active string length limit.
func (cx *ExecutionContext) NewOwnedString(s wtf8.String) heap.Value {
	cx.checkStringLength(len(s))
	return cx.realmPart.NewOwnedString(s)
}

// NewBuilderString returns b's text as a string value, throwing a RangeError if it exceeds the active string length limit.
func (cx *ExecutionContext) NewBuilderString(b *wtf8.Builder) heap.Value {
	cx.checkStringLength(b.Len())
	return cx.realmPart.NewBuilderString(b)
}

// NewStdBuilderString returns b's canonical WTF-8 text as a string value,
// throwing a RangeError if it exceeds the active string length limit.
func (cx *ExecutionContext) NewStdBuilderString(b *strings.Builder, ascii bool) heap.Value {
	cx.checkStringLength(b.Len())
	return cx.realmPart.NewStdBuilderString(b, ascii)
}

// NewASCIIBuilderString returns b's ASCII text as a string value,
// throwing a RangeError if it exceeds the active string length limit.
func (cx *ExecutionContext) NewASCIIBuilderString(b *strings.Builder) heap.Value {
	cx.checkStringLength(b.Len())
	return cx.realmPart.NewASCIIBuilderString(b)
}

// NewChargedBuilderString returns b's canonical WTF-8 text as a string value,
// throwing a RangeError if it exceeds the active string length limit.
func (cx *ExecutionContext) NewChargedBuilderString(b *poll.StringBuilder, ascii bool) heap.Value {
	cx.checkStringLength(b.Len())
	return cx.realmPart.NewChargedBuilderString(b, ascii)
}

// NewChargedASCIIBuilderString returns b's ASCII text as a string value,
// throwing a RangeError if it exceeds the active string length limit.
func (cx *ExecutionContext) NewChargedASCIIBuilderString(b *poll.StringBuilder) heap.Value {
	cx.checkStringLength(b.Len())
	return cx.realmPart.NewChargedASCIIBuilderString(b)
}

// NewASCIIStringBytes returns the string value for the ASCII bytes b,
// throwing a RangeError if b exceeds the active string length limit.
func (cx *ExecutionContext) NewASCIIStringBytes(b []byte) heap.Value {
	cx.checkStringLength(len(b))
	return cx.realmPart.NewASCIIStringBytes(b)
}

// NewStringBytes returns the string value for the canonical WTF-8 bytes b,
// throwing a RangeError if b exceeds the active string length limit.
func (cx *ExecutionContext) NewStringBytes(b []byte) heap.Value {
	cx.checkStringLength(len(b))
	return cx.realmPart.NewStringBytes(b)
}

// SharedString returns the string s as a shared string value,
// throwing a RangeError if s exceeds the active string length limit.
func (cx *ExecutionContext) SharedString(s wtf8.String) heap.Value {
	cx.checkStringLength(len(s))
	return cx.realmPart.SharedString(s)
}

// SliceString returns piece, a sub-slice of parent's text, as a string value,
// throwing a RangeError if piece exceeds the active string length limit.
func (cx *ExecutionContext) SliceString(parent heap.Value, piece wtf8.String) heap.Value {
	cx.checkStringLength(len(piece))
	return cx.realmPart.SliceString(parent, piece)
}

// SliceExistingString returns piece, a sub-slice of an already-allocated parent string,
// as a string value without re-checking the dynamic string length limit.
func (cx *ExecutionContext) SliceExistingString(parent heap.Value, piece wtf8.String) heap.Value {
	return cx.realmPart.SliceString(parent, piece)
}

// StringFromCodeUnits returns the string value whose code units are units,
// throwing a RangeError if the encoded string exceeds the active string length limit.
func (cx *ExecutionContext) StringFromCodeUnits(units []uint16) heap.Value {
	maxLen := limits.StringLength()
	// Every code unit takes at least one byte in WTF-8.
	if len(units) > maxLen {
		cx.ThrowRangeError("invalid string length")
	}
	if len(units) > shortstrings.MaxBytes {
		b := wtf8.LimitedBuilder{
			Limit: maxLen,
		}
		b.Grow(cx, min(len(units), poll.Chunk))
		for i, u := range units {
			cx.PollAt(int64(i))
			if !b.TryWriteUnit(cx, u) {
				cx.ThrowRangeError("invalid string length")
			}
		}
		cx.FinishPollAt(int64(len(units)))
		return cx.realmPart.NewBuilderString(&b.Builder)
	}
	var b shortstrings.Builder
	for _, u := range units {
		b.WriteUnit(u)
	}
	data, n, ok := b.Packed()
	if !ok {
		return cx.NewOwnedString(b.String())
	}
	if n > maxLen {
		cx.ThrowRangeError("invalid string length")
	}
	if n == 0 {
		return heap.EmptyString()
	}
	if n == 1 && byte(data) < 0x80 {
		return heap.Character(byte(data))
	}
	return heap.RealmPackedShortString(cx.realmPart, data, n)
}

// CodePointsToString returns the string value of points, code points that may be surrogates,
// throwing a RangeError if the encoded string exceeds the active string length limit.
func (cx *ExecutionContext) CodePointsToString(points []rune) heap.Value {
	maxLen := limits.StringLength()
	// Every code point takes at least one byte in WTF-8.
	if len(points) > maxLen {
		cx.ThrowRangeError("invalid string length")
	}
	if len(points) > shortstrings.MaxBytes {
		b := wtf8.LimitedBuilder{
			Limit: maxLen,
		}
		b.Grow(cx, min(len(points), poll.Chunk))
		for i, c := range points {
			cx.PollAt(int64(i))
			if !b.TryWriteRune(cx, c) {
				cx.ThrowRangeError("invalid string length")
			}
		}
		cx.FinishPollAt(int64(len(points)))
		return cx.realmPart.NewBuilderString(&b.Builder)
	}
	var b shortstrings.Builder
	for _, c := range points {
		b.WriteRune(c)
	}
	data, n, ok := b.Packed()
	if !ok {
		return cx.NewOwnedString(b.String())
	}
	if n > maxLen {
		cx.ThrowRangeError("invalid string length")
	}
	if n == 0 {
		return heap.EmptyString()
	}
	if n == 1 && byte(data) < 0x80 {
		return heap.Character(byte(data))
	}
	return heap.RealmPackedShortString(cx.realmPart, data, n)
}
