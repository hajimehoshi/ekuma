// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package poll_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

type builderTestPoller struct {
	polls         int
	charged       int64
	pollOnCharge  int64
	panicOnPollAt int
	onEvent       func(kind string, bytes int)
}

func (p *builderTestPoller) Poll() {
	p.polls++
	if p.onEvent != nil {
		p.onEvent("poll", 0)
	}
	if p.panicOnPollAt > 0 && p.polls >= p.panicOnPollAt {
		panic(errTestStop)
	}
}

func (p *builderTestPoller) ChargeAlloc(bytes int) {
	p.charged += int64(bytes)
	if p.onEvent != nil {
		p.onEvent("charge", bytes)
	}
	if p.pollOnCharge > 0 && p.charged >= p.pollOnCharge {
		p.charged = 0
		p.Poll()
	}
}

var errTestStop = struct{}{}

func TestStringBuilderGrowCharging(t *testing.T) {
	t.Run("BelowWorkThresholdChargesAlloc", func(t *testing.T) {
		var p builderTestPoller
		var b poll.StringBuilder
		b.Grow(&p, poll.WorkThreshold-1)
		if p.polls != 0 || p.charged != poll.WorkThreshold-1 {
			t.Errorf("got polls=%d charged=%d, want 0/%d", p.polls, p.charged, poll.WorkThreshold-1)
		}
	})

	t.Run("BetweenWorkThresholdAndInterval", func(t *testing.T) {
		var p builderTestPoller
		var b poll.StringBuilder
		b.Grow(&p, poll.WorkThreshold)
		if p.polls != 0 || p.charged != poll.WorkThreshold {
			t.Errorf("got polls=%d charged=%d, want 0/%d", p.polls, p.charged, poll.WorkThreshold)
		}
	})

	t.Run("AboveIntervalPollsBeforeAlloc", func(t *testing.T) {
		var b poll.StringBuilder
		capAtPoll := -1
		p := builderTestPoller{
			panicOnPollAt: 1,
			onEvent: func(kind string, _ int) {
				if kind == "poll" {
					capAtPoll = b.Cap()
				}
			},
		}
		func() {
			defer func() {
				if r := recover(); r != errTestStop {
					t.Fatalf("unexpected panic: %v", r)
				}
			}()
			b.Grow(&p, poll.Interval+1)
		}()
		if capAtPoll != 0 {
			t.Errorf("Cap() at poll = %d, want 0 (must poll before allocating)", capAtPoll)
		}
		if b.Cap() != 0 {
			t.Errorf("Cap() after aborted Grow = %d, want 0", b.Cap())
		}
	})
}

func TestStringBuilderDoublingCharging(t *testing.T) {
	t.Run("AppendByteDoubling", func(t *testing.T) {
		var b poll.StringBuilder
		var p builderTestPoller
		p.pollOnCharge = poll.Interval
		p.panicOnPollAt = 1
		var maxCapBeforeStop int
		p.onEvent = func(_ string, _ int) {
			if b.Cap() > maxCapBeforeStop {
				maxCapBeforeStop = b.Cap()
			}
		}

		stopped := false
		func() {
			defer func() {
				if r := recover(); r == errTestStop {
					stopped = true
				} else if r != nil {
					panic(r)
				}
			}()
			for range poll.Interval * 2 {
				b.AppendByte(&p, 'a')
			}
		}()

		if !stopped {
			t.Error("expected AppendByte doubling loop to trigger poll before exceeding budget")
		}
		if b.Cap() > poll.Interval {
			t.Errorf("Cap() = %d exceeded Interval (%d) without stopping", b.Cap(), poll.Interval)
		}
		if maxCapBeforeStop > poll.Interval {
			t.Errorf("maxCapBeforeStop = %d exceeded Interval (%d)", maxCapBeforeStop, poll.Interval)
		}
	})

	t.Run("WriteStringLargePollsAndCharges", func(t *testing.T) {
		var b poll.StringBuilder
		var p builderTestPoller
		s := strings.Repeat("x", poll.Interval*3+17)
		b.WriteString(&p, s)
		if b.String() != s {
			t.Errorf("len(String()) = %d, want %d", len(b.String()), len(s))
		}
		if p.polls < 3 {
			t.Errorf("polls = %d, want >= 3", p.polls)
		}
	})

	t.Run("WriteRuneAndWriteAndNoop", func(t *testing.T) {
		var b poll.StringBuilder
		b.WriteRune(poll.Noop{}, 'a')
		b.WriteRune(poll.Bounded, 'あ')
		b.Write(nil, []byte("!"))
		if got, want := b.String(), "aあ!"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		b.Reset()
		if b.Len() != 0 {
			t.Errorf("Len() after Reset = %d, want 0", b.Len())
		}
	})
}

func TestStringBuilderPreGrownWorkCharging(t *testing.T) {
	const (
		chunkLen = 4 * poll.WorkThreshold
		reps     = poll.Interval/chunkLen + 2
	)
	chunkBytes := []byte(strings.Repeat("a", chunkLen))
	chunkStr := string(chunkBytes)

	for _, tc := range []struct {
		name  string
		write func(b *poll.StringBuilder, p poll.Poller)
	}{
		{
			name: "Write",
			write: func(b *poll.StringBuilder, p poll.Poller) {
				b.Write(p, chunkBytes)
			},
		},
		{
			name: "WriteString",
			write: func(b *poll.StringBuilder, p poll.Poller) {
				b.WriteString(p, chunkStr)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b poll.StringBuilder
			b.Grow(nil, reps*chunkLen)
			initCap := b.Cap()

			dp := &debtPoller{}
			for range reps {
				tc.write(&b, dp)
			}
			if b.Cap() != initCap {
				t.Errorf("Cap() grew from %d to %d; expected non-reallocating writes", initCap, b.Cap())
			}
			if dp.polls == 0 {
				t.Errorf("polls = 0 after %d non-reallocating %d-byte writes, want > 0", reps, chunkLen)
			}
		})
	}
}
