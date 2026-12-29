// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"math"

	"github.com/hajimehoshi/ekuma/internal/datetime"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func DateNowKernel(q Context, this heap.Value) (heap.Value, bool) {
	// A host clock can reenter JavaScript and observe the native call frame.
	ms, ok := q.systemUTCEpochMilliseconds()
	return heap.Number(ms), ok
}

func DateParseKernel(q Context, this, text heap.Value) (heap.Value, bool) {
	if !text.IsString() || text.StringByteLength() > 256 {
		return heap.Undefined, false
	}
	s := text.String()
	// A parenthesized suffix can match a host-supplied time zone name of unbounded length,
	// which requires a real poller instead of poll.Bounded.
	if len(s) > 0 && s[len(s)-1] == ')' {
		return heap.Undefined, false
	}
	tz, ok := q.defaultTimeZone()
	if !ok {
		t, parsed := datetime.ParseUTCOnly(poll.Bounded, string(s))
		if !parsed {
			return heap.Undefined, false
		}
		return heap.Number(t), true
	}
	return heap.Number(datetime.Parse(poll.Bounded, string(s), tz)), true
}

func DateToISOStringKernel(q Context, this heap.Value) (heap.Value, bool) {
	t, ok := heap.ThisTimeValue(this)
	if !ok || math.IsNaN(t) {
		return heap.Undefined, false
	}
	var buf [32]byte
	b := datetime.AppendISOString(buf[:0], t)
	if len(b) > limits.StringLength() {
		return heap.Undefined, false
	}
	return q.newASCIIStringBytes(b), true
}

func DateToUTCStringKernel(q Context, this heap.Value) (heap.Value, bool) {
	t, ok := heap.ThisTimeValue(this)
	if !ok {
		return heap.Undefined, false
	}
	if math.IsNaN(t) {
		if len("Invalid Date") > limits.StringLength() {
			return heap.Undefined, false
		}
		return q.newString("Invalid Date"), true
	}
	var buf [40]byte
	b := datetime.AppendUTCString(buf[:0], t)
	if len(b) > limits.StringLength() {
		return heap.Undefined, false
	}
	return q.newASCIIStringBytes(b), true
}

func DateToStringKernel(q Context, this heap.Value) (heap.Value, bool) {
	if heap.SpaceHasDateTimeZoneNameHook(q.realm.Space) {
		return heap.Undefined, false
	}
	t, ok := heap.ThisTimeValue(this)
	if !ok {
		return heap.Undefined, false
	}
	if math.IsNaN(t) {
		if len("Invalid Date") > limits.StringLength() {
			return heap.Undefined, false
		}
		return q.newString("Invalid Date"), true
	}
	tz, ok := q.defaultTimeZone()
	if !ok {
		return heap.Undefined, false
	}
	offset, name := tz.Offset(t)
	// The short kernel cannot poll while copying a host-supplied name.
	if len(name) > 64 {
		return heap.Undefined, false
	}
	var buf [64]byte
	b := datetime.AppendString(buf[:0], t, offset, name)
	if len(b) > limits.StringLength() {
		return heap.Undefined, false
	}
	//ekuma:bounded-wtf8 ASCII check on date formatting buffer
	if wtf8.IsASCII(wtf8.String(b)) {
		return q.newASCIIStringBytes(b), true
	}
	s := wtf8.FromValidUTF8(poll.Bounded, string(b))
	if len(s) > limits.StringLength() {
		return heap.Undefined, false
	}
	return q.newString(s), true
}
