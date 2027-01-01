// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package number_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/number"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

type decimalAllocPoller struct {
	debt    int
	polls   int
	charged int
	onPoll  func()
}

func (p *decimalAllocPoller) Poll() {
	p.polls++
	p.debt = 0
	if p.onPoll != nil {
		p.onPoll()
	}
}

func (p *decimalAllocPoller) ChargeAlloc(bytes int) {
	if bytes <= 0 {
		return
	}
	p.charged += bytes
	if bytes >= poll.Interval-p.debt {
		p.Poll()
		return
	}
	p.debt += bytes
}

func TestDecimalDigitBufferAllocPolling(t *testing.T) {
	t.Parallel()

	n := poll.AllocLimit[byte]() + 2

	t.Run("ParseDecimalConcat", func(t *testing.T) {
		input := "1." + strings.Repeat("3", n)
		var p decimalAllocPoller
		d := number.Parse(&p, input)
		if d.IsNaN() || d.IsInf() {
			t.Fatalf("Parse returned %v, want finite decimal", d)
		}
		if p.polls == 0 {
			t.Errorf("polls = 0, want > 0 (charged=%d)", p.charged)
		}

		type stop struct{}
		var stopped bool
		func() {
			defer func() {
				if _, ok := recover().(stop); ok {
					stopped = true
				}
			}()
			ip := decimalAllocPoller{
				onPoll: func() {
					panic(stop{})
				},
			}
			number.Parse(&ip, input)
		}()
		if !stopped {
			t.Error("Parse did not interrupt under a 1-poll budget")
		}
	})

	t.Run("DivSmallAddOneMulSmall", func(t *testing.T) {
		// "1" followed by n '9's divided by 2 yields n '9's with remainder 1.
		// Rounding mode "ceil" then triggers addOne carry-out across all n '9's,
		// and mulSmall multiplies the result back by 2.
		x := number.FromInteger(nil, "1"+strings.Repeat("9", n))
		digits := number.Digits{
			MinimumIntegerDigits:  1,
			MinimumFractionDigits: 0,
			MaximumFractionDigits: 0,
			RoundingType:          number.FractionDigits,
			RoundingIncrement:     2,
			RoundingMode:          "ceil",
		}
		var p decimalAllocPoller
		got, _ := digits.FormatToString(&p, x)
		want := "2" + strings.Repeat("0", n)
		if got != want {
			t.Errorf("FormatToString len=%d prefix=%.16q, want len=%d prefix=%.16q", len(got), got, len(want), want)
		}
		if p.polls == 0 {
			t.Errorf("polls = 0, want > 0 (charged=%d)", p.charged)
		}

		type stop struct{}
		var stopped bool
		func() {
			defer func() {
				if _, ok := recover().(stop); ok {
					stopped = true
				}
			}()
			ip := decimalAllocPoller{
				onPoll: func() {
					panic(stop{})
				},
			}
			digits.FormatToString(&ip, x)
		}()
		if !stopped {
			t.Error("FormatToString did not interrupt under a 1-poll budget")
		}
	})
}

func TestPartsEqualMismatchAccountsWork(t *testing.T) {
	t.Parallel()

	n := poll.WorkThreshold + 32
	prefix := strings.Repeat("a", n-1)
	a := []number.Part{{
		Type:  "integer",
		Value: wtf8.OwnedBackedString(prefix + "x"),
	}}
	b := []number.Part{{
		Type:  "integer",
		Value: wtf8.OwnedBackedString(prefix + "y"),
	}}
	var p decimalAllocPoller
	if number.PartsEqualForTest(&p, a, b) {
		t.Fatal("PartsEqualForTest returned true for mismatching parts")
	}
	if p.charged < n {
		t.Errorf("charged = %d, want >= %d", p.charged, n)
	}
}
