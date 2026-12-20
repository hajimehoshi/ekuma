// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package datetime

import (
	"math"

	"github.com/hajimehoshi/ekuma/internal/numconv"
)

// ExactOffsetSec is a validated UTC offset in whole seconds.
// Valid values remain strictly below 24 hours after rounding to the nearest minute.
type ExactOffsetSec int

// ExactOffsetMs is a validated signed UTC offset in milliseconds.
// Valid values remain strictly within (-24h, +24h).
type ExactOffsetMs int64

// MinuteOffset is a validated UTC offset in whole minutes, truncated toward zero from exact offsets.
// Negative sub-minute offsets normalize to zero.
type MinuteOffset int

const (
	// maxExactOffsetSec is the exclusive upper bound on the magnitude of an ExactOffsetSec.
	// Offsets at or above 23:59:30 round to 24:00 or more.
	maxExactOffsetSec = 24*60*60 - 30

	// maxExactOffsetMs is the exclusive upper bound on the magnitude of an ExactOffsetMs.
	maxExactOffsetMs = msPerDay

	// maxMinuteOffset is the exclusive upper bound on the magnitude of a MinuteOffset.
	maxMinuteOffset = 24 * 60
)

// NewExactOffsetSec validates sec as a UTC offset in seconds.
func NewExactOffsetSec(sec int) (ExactOffsetSec, bool) {
	if sec <= -maxExactOffsetSec || sec >= maxExactOffsetSec {
		return 0, false
	}
	return ExactOffsetSec(sec), true
}

// Seconds returns the offset in seconds.
func (o ExactOffsetSec) Seconds() int {
	return int(o)
}

// Milliseconds returns the offset in milliseconds.
func (o ExactOffsetSec) Milliseconds() float64 {
	return float64(o) * msPerSecond
}

// ExactOffsetMs returns o as an exact offset in milliseconds.
func (o ExactOffsetSec) ExactOffsetMs() ExactOffsetMs {
	return ExactOffsetMs(int64(o) * msPerSecond)
}

// TruncateToMinutes truncates o toward zero to whole minutes.
func (o ExactOffsetSec) TruncateToMinutes() MinuteOffset {
	return MinuteOffset(int(o) / 60)
}

// NewExactOffsetMs validates ms as a signed UTC offset in milliseconds.
func NewExactOffsetMs(ms int64) (ExactOffsetMs, bool) {
	if ms <= -maxExactOffsetMs || ms >= maxExactOffsetMs {
		return 0, false
	}
	return ExactOffsetMs(ms), true
}

// ExactOffsetMsFromFloat validates ms as an exact integer UTC offset in milliseconds.
func ExactOffsetMsFromFloat(ms float64) (ExactOffsetMs, bool) {
	v, ok := numconv.ExactInt64(ms)
	if !ok {
		return 0, false
	}
	return NewExactOffsetMs(v)
}

// Int64 returns the signed offset in milliseconds.
func (o ExactOffsetMs) Int64() int64 {
	return int64(o)
}

// Milliseconds returns the signed offset in milliseconds as a float64.
func (o ExactOffsetMs) Milliseconds() float64 {
	return float64(o)
}

// IsNegative reports whether o is strictly negative, including negative sub-minute offsets.
func (o ExactOffsetMs) IsNegative() bool {
	return o < 0
}

// TruncateToSeconds truncates o toward zero to whole seconds and validates the result.
func (o ExactOffsetMs) TruncateToSeconds() (ExactOffsetSec, bool) {
	return NewExactOffsetSec(int(int32(o / msPerSecond)))
}

// TruncateToMinutes truncates o toward zero to whole minutes.
func (o ExactOffsetMs) TruncateToMinutes() MinuteOffset {
	return MinuteOffset(int32(o / msPerMinute))
}

// AppendGMT appends o formatted as +HHMM or -HHMM, preserving the minus sign for negative sub-minute offsets.
func (o ExactOffsetMs) AppendGMT(b []byte) []byte {
	return appendGMT(b, o.TruncateToMinutes().Minutes(), o < 0)
}

// NewMinuteOffset validates minutes as a UTC offset in whole minutes.
func NewMinuteOffset(minutes int) (MinuteOffset, bool) {
	if minutes <= -maxMinuteOffset || minutes >= maxMinuteOffset {
		return 0, false
	}
	return MinuteOffset(minutes), true
}

// MinuteOffsetFromSeconds truncates sec toward zero to whole minutes and validates the result.
func MinuteOffsetFromSeconds(sec int) (MinuteOffset, bool) {
	return NewMinuteOffset(sec / 60)
}

// MinuteOffsetFromMilliseconds truncates ms toward zero to whole minutes and validates the result.
func MinuteOffsetFromMilliseconds(ms float64) (MinuteOffset, bool) {
	if !isFinite(ms) {
		return 0, false
	}
	m := math.Trunc(ms / msPerMinute)
	if m <= -maxMinuteOffset || m >= maxMinuteOffset {
		return 0, false
	}
	return MinuteOffset(int(m)), true
}

// MinuteOffsetFromMillisecondsInt64 truncates ms toward zero to whole minutes and validates the result.
func MinuteOffsetFromMillisecondsInt64(ms int64) (MinuteOffset, bool) {
	m := ms / msPerMinute
	if m <= -maxMinuteOffset || m >= maxMinuteOffset {
		return 0, false
	}
	return MinuteOffset(int32(m)), true
}

// Minutes returns the offset in whole minutes.
func (o MinuteOffset) Minutes() int {
	return int(o)
}

// Seconds returns the offset in seconds.
func (o MinuteOffset) Seconds() int {
	return int(o) * 60
}

// ExactOffsetSec returns o as an exact offset in seconds.
func (o MinuteOffset) ExactOffsetSec() ExactOffsetSec {
	return ExactOffsetSec(int(o) * 60)
}

// ExactOffsetMs returns o as an exact offset in milliseconds.
func (o MinuteOffset) ExactOffsetMs() ExactOffsetMs {
	return ExactOffsetMs(int64(o) * msPerMinute)
}

// AppendGMT appends o formatted as +HHMM or -HHMM.
func (o MinuteOffset) AppendGMT(b []byte) []byte {
	return appendGMT(b, int(o), o < 0)
}

// appendGMTMilliseconds appends the signed HHMM offset for Date's TimeZoneString.
func appendGMTMilliseconds(b []byte, ms float64) []byte {
	if off, ok := ExactOffsetMsFromFloat(ms); ok {
		return off.AppendGMT(b)
	}
	if minutes, ok := MinuteOffsetFromMilliseconds(ms); ok {
		return appendGMT(b, minutes.Minutes(), ms < 0)
	}
	return appendGMT(b, 0, false)
}

func appendGMT(b []byte, m int, negative bool) []byte {
	if !negative {
		b = append(b, '+')
	} else {
		b = append(b, '-')
		m = -m
	}
	if m < 100*60 {
		b = append2(b, m/60)
		return append2(b, m%60)
	}
	b = pad(b, float64(m/60), 2)
	return append2(b, m%60)
}
