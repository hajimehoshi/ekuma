// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin

import (
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// joinSeparatorsOverflow reports whether the n-1 separators of a join alone exceed
// the active string length limit even if every element is empty.
func joinSeparatorsOverflow(n int64, sep wtf8.String) bool {
	if n <= 1 || len(sep) == 0 {
		return false
	}
	limit := limits.StringLength()
	if len(sep) > limit {
		return true
	}
	step := len(sep)
	if wtf8.JoinsPair(sep, sep) {
		step -= 2
	}
	return n-2 > (int64(limit)-int64(len(sep)))/int64(step)
}

// joinLenCounter tracks the WTF-8 byte length of a joined string without buffering its bytes,
// so a join whose separators alone overflow throws RangeError at the index where buffering would.
type joinLenCounter struct {
	limit    int64
	length   int64
	endsHigh bool
}

func (c *joinLenCounter) addString(s wtf8.String) bool {
	if len(s) == 0 {
		return true
	}
	add := int64(len(s))
	if c.endsHigh && wtf8.JoinsPair("\xed\xa0\x80", s) {
		add -= 2
	}
	if add > c.limit-c.length {
		return false
	}
	c.length += add
	c.endsHigh = wtf8.JoinsPair(s, "\xed\xb0\x80")
	return true
}

func (c *joinLenCounter) addRepeated(s wtf8.String, count int64) bool {
	if count <= 0 || len(s) == 0 {
		return true
	}
	first := int64(len(s))
	if c.endsHigh && wtf8.JoinsPair("\xed\xa0\x80", s) {
		first -= 2
	}
	step := int64(len(s))
	if wtf8.JoinsPair(s, s) {
		step -= 2
	}
	room := c.limit - c.length
	if first > room || (count > 1 && count-1 > (room-first)/step) {
		return false
	}
	c.length += first + (count-1)*step
	c.endsHigh = wtf8.JoinsPair(s, "\xed\xb0\x80")
	return true
}

// JoinBuilder accumulates joined JavaScript strings up to the string length limit.
// When the separators alone overflow the limit, it counts surrogate-pair-aware length
// without buffering so RangeError is thrown at the exact overflowing index.
type JoinBuilder struct {
	b        wtf8.LimitedBuilder
	counter  joinLenCounter
	sep      wtf8.String
	overflow bool
}

// NewJoinBuilder returns a JoinBuilder for joining n elements separated by sep.
func NewJoinBuilder(n int64, sep wtf8.String) JoinBuilder {
	limit := limits.StringLength()
	return JoinBuilder{
		b: wtf8.LimitedBuilder{
			Limit: limit,
		},
		counter: joinLenCounter{
			limit: int64(limit),
		},
		sep:      sep,
		overflow: joinSeparatorsOverflow(n, sep),
	}
}

// Overflow reports whether jb is in count-only overflow mode.
func (jb *JoinBuilder) Overflow() bool {
	return jb.overflow
}

// Len returns the current buffered byte length.
func (jb *JoinBuilder) Len() int {
	return jb.b.Len()
}

// syncLimit updates jb's active length limit and throws RangeError if accumulated output already exceeds it.
func (jb *JoinBuilder) syncLimit(cx *engine.ExecutionContext) {
	limit := limits.StringLength()
	jb.b.Limit = limit
	jb.counter.limit = int64(limit)
	if jb.overflow {
		if jb.counter.length > jb.counter.limit {
			cx.ThrowRangeError("invalid string length")
		}
		return
	}
	if jb.b.Len() > jb.b.Limit {
		cx.ThrowRangeError("invalid string length")
	}
}

// WriteSeparator appends one separator, throwing RangeError on overflow.
func (jb *JoinBuilder) WriteSeparator(cx *engine.ExecutionContext) {
	jb.WriteString(cx, jb.sep)
}

// WriteRepeatedSeparator appends count separators, throwing RangeError on overflow.
func (jb *JoinBuilder) WriteRepeatedSeparator(cx *engine.ExecutionContext, count int64) {
	if count <= 0 || len(jb.sep) == 0 {
		return
	}
	jb.syncLimit(cx)
	if jb.overflow {
		if !jb.counter.addRepeated(jb.sep, count) {
			cx.ThrowRangeError("invalid string length")
		}
		return
	}
	if count > int64(jb.b.Limit) || !jb.b.TryWriteRepeated(cx, jb.sep, limits.NarrowInt(count)) {
		cx.ThrowRangeError("invalid string length")
	}
}

// SkipHoles advances past a run of holes in o starting at i up to n, writing the intervening
// separators. It returns the last skipped hole index and true when any holes were skipped.
func (jb *JoinBuilder) SkipHoles(cx *engine.ExecutionContext, o *value.Object, i, n int64) (int64, bool) {
	if j := cx.Quiet().SkipHoles(o, i, n); j > i {
		jb.WriteRepeatedSeparator(cx, j-1-i)
		return j - 1, true
	}
	return i, false
}

// WriteString appends s, throwing RangeError on overflow.
func (jb *JoinBuilder) WriteString(cx *engine.ExecutionContext, s wtf8.String) {
	jb.syncLimit(cx)
	if jb.overflow {
		if !jb.counter.addString(s) {
			cx.ThrowRangeError("invalid string length")
		}
		return
	}
	if !jb.b.TryWriteString(cx, s) {
		cx.ThrowRangeError("invalid string length")
	}
}

// WriteValue converts v with ToString and appends it, throwing RangeError on overflow.
func (jb *JoinBuilder) WriteValue(cx *engine.ExecutionContext, v value.Value) {
	if jb.overflow {
		s := cx.ToString(v)
		jb.syncLimit(cx)
		if !jb.counter.addString(s) {
			cx.ThrowRangeError("invalid string length")
		}
		return
	}
	if v.IsString() || v.IsNumber() {
		jb.syncLimit(cx)
		if !tryWriteString(cx, &jb.b, v) {
			cx.ThrowRangeError("invalid string length")
		}
		return
	}
	s := cx.ToString(v)
	jb.syncLimit(cx)
	if !jb.b.TryWriteString(cx, s) {
		cx.ThrowRangeError("invalid string length")
	}
}

// Finish returns the joined string, or throws RangeError if jb is in overflow mode.
func (jb *JoinBuilder) Finish(cx *engine.ExecutionContext) value.Value {
	if jb.overflow {
		cx.ThrowRangeError("invalid string length")
	}
	return finishLimitedBuilder(cx, &jb.b)
}

// tryWriteString writes ToString(v) to b, reporting false if it would exceed b.Limit.
func tryWriteString(cx *engine.ExecutionContext, b *wtf8.LimitedBuilder, v value.Value) bool {
	if v.IsString() {
		if data, n, ok := v.PackedShortString(); ok {
			buf := shortstrings.Bytes(data)
			return b.TryWriteStringBytes(cx, buf[:n])
		}
		return b.TryWriteString(cx, v.String())
	}
	if v.IsNumber() {
		var buf [32]byte
		return b.TryWriteStringBytes(cx, numconv.AppendNumber(buf[:0], v.Number()))
	}
	return b.TryWriteString(cx, cx.ToString(v))
}
