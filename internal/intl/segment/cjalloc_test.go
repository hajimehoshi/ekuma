// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package segment_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/segment"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
)

type cjAllocPoller struct {
	debt    int
	polls   int
	charged int
	onPoll  func()
}

func (p *cjAllocPoller) Poll() {
	p.polls++
	p.debt = 0
	if p.onPoll != nil {
		p.onPoll()
	}
}

func (p *cjAllocPoller) ChargeAlloc(bytes int) {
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

func TestCJNormalizeAndBreaksAllocPolling(t *testing.T) {
	t.Parallel()

	// Size inputs from poll.AllocLimit so both 64-bit and 32-bit targets cross poll.Interval.
	nRunes := poll.AllocLimit[rune]() + 2
	nBounds := poll.AllocLimit[segment.Boundary]() + 2

	cases := []struct {
		name  string
		input []rune
	}{
		{
			// Halfwidth katakana fails NFKC quick check and exercises normalizeCJ.
			name:  "normalizeCJ",
			input: []rune(strings.Repeat("\uff76", nRunes)),
		},
		{
			// Repeated CJ words exercise appendCJBreaks output growth.
			name:  "appendCJBreaks",
			input: []rune(strings.Repeat("東京", nBounds)),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/Charged", func(t *testing.T) {
			var p cjAllocPoller
			bs := segment.Boundaries(&p, unicodeversion.Default(), segment.Word, tc.input, "ja")
			if len(bs) < 2 {
				t.Fatalf("len(bs) = %d, want >= 2", len(bs))
			}
			if p.polls == 0 {
				t.Errorf("polls = 0, want > 0 (charged=%d)", p.charged)
			}
			if p.charged == 0 {
				t.Error("charged = 0, want > 0")
			}
		})

		t.Run(tc.name+"/Interrupt", func(t *testing.T) {
			type stop struct{}
			var stopped bool
			func() {
				defer func() {
					if _, ok := recover().(stop); ok {
						stopped = true
					}
				}()
				p := cjAllocPoller{
					onPoll: func() {
						panic(stop{})
					},
				}
				segment.Boundaries(&p, unicodeversion.Default(), segment.Word, tc.input, "ja")
			}()
			if !stopped {
				t.Errorf("Boundaries(%s) did not interrupt under a 1-poll budget", tc.name)
			}
		})
	}
}
