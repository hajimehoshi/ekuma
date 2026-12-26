// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package poll

import (
	"strings"
	"unicode/utf8"
)

// StringBuilder wraps [strings.Builder] and charges allocation growth to a [Poller]
// before mutating the underlying buffer.
// The zero value is ready to use. A StringBuilder must not be copied after first use.
type StringBuilder struct {
	sb strings.Builder
}

func (b *StringBuilder) chargeGrowth(p Poller, need int) {
	if need <= b.sb.Cap()-b.sb.Len() {
		return
	}
	b.chargeGrowthSlow(p, need)
}

//go:noinline
func (b *StringBuilder) chargeGrowthSlow(p Poller, need int) {
	BeforeAllocBytes(p, int64(b.sb.Cap())*2+int64(need))
}

// Grow reserves room for n more bytes, charging the growth to p before allocating.
func (b *StringBuilder) Grow(p Poller, n int) {
	if n <= 0 {
		return
	}
	b.chargeGrowth(p, n)
	b.sb.Grow(n)
}

// AppendByte appends c to b, charging any reallocation to p.
func (b *StringBuilder) AppendByte(p Poller, c byte) {
	if b.sb.Cap() == b.sb.Len() {
		b.chargeGrowthSlow(p, 1)
	}
	_ = b.sb.WriteByte(c)
}

// WriteRune appends the UTF-8 encoding of r to b, charging any reallocation to p.
func (b *StringBuilder) WriteRune(p Poller, r rune) {
	n := utf8.UTFMax
	if uint32(r) < utf8.RuneSelf {
		n = 1
	}
	b.chargeGrowth(p, n)
	b.sb.WriteRune(r)
}

// Write appends data to b, charging allocation growth and polling over large inputs.
func (b *StringBuilder) Write(p Poller, data []byte) {
	if len(data) <= Interval {
		if len(data) >= WorkThreshold {
			Work(p, len(data))
		}
		b.chargeGrowth(p, len(data))
		b.sb.Write(data)
		return
	}
	b.writeSlow(p, data)
}

//go:noinline
func (b *StringBuilder) writeSlow(p Poller, data []byte) {
	for len(data) > Interval {
		b.chargeGrowth(p, Interval)
		b.sb.Write(data[:Interval])
		data = data[Interval:]
		if p != nil {
			p.Poll()
		}
	}
	b.chargeGrowth(p, len(data))
	b.sb.Write(data)
}

// WriteString appends s to b, charging allocation growth and polling over large inputs.
func (b *StringBuilder) WriteString(p Poller, s string) {
	if len(s) <= Interval {
		if len(s) >= WorkThreshold {
			Work(p, len(s))
		}
		b.chargeGrowth(p, len(s))
		b.sb.WriteString(s)
		return
	}
	b.writeStringSlow(p, s)
}

//go:noinline
func (b *StringBuilder) writeStringSlow(p Poller, s string) {
	for len(s) > Interval {
		b.chargeGrowth(p, Interval)
		b.sb.WriteString(s[:Interval])
		s = s[Interval:]
		if p != nil {
			p.Poll()
		}
	}
	b.chargeGrowth(p, len(s))
	b.sb.WriteString(s)
}

// Len returns the number of accumulated bytes.
func (b *StringBuilder) Len() int {
	return b.sb.Len()
}

// Cap returns the capacity of the underlying byte slice.
func (b *StringBuilder) Cap() int {
	return b.sb.Cap()
}

// Reset resets b to be empty.
func (b *StringBuilder) Reset() {
	b.sb.Reset()
}

// String returns the accumulated string.
func (b *StringBuilder) String() string {
	return b.sb.String()
}
