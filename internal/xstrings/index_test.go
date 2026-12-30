// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package xstrings_test

import (
	"math/bits"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	"github.com/hajimehoshi/ekuma/internal/xstrings"
)

func TestIndex(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	random := func(n int, alphabet string) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = alphabet[r.IntN(len(alphabet))]
		}
		return string(b)
	}
	for range 2000 {
		// Periodic strings over small alphabets make many candidates fail late.
		unit := random(1+r.IntN(4), "ab")
		s := strings.Repeat(unit, r.IntN(400)) + random(r.IntN(8), "ab")
		s = s[:r.IntN(len(s)+1)]
		sub := strings.Repeat(unit, r.IntN(40)) + random(r.IntN(4), "ab")
		if r.IntN(4) == 0 && len(s) > 0 {
			i := r.IntN(len(s))
			sub = s[i:min(len(s), i+r.IntN(120))]
		}
		if sub == "" {
			continue
		}
		if got, want := xstrings.Index(nil, wtf8.String(s), wtf8.String(sub)), strings.Index(s, sub); got != want {
			t.Errorf("Index(%q, %q) = %d, want %d", s, sub, got, want)
		}
		if got, want := xstrings.LastIndex(nil, wtf8.String(s), wtf8.String(sub)), strings.LastIndex(s, sub); got != want {
			t.Errorf("LastIndex(%q, %q) = %d, want %d", s, sub, got, want)
		}
	}
}

// TestIndexCollisions searches for a needle that collides with every window of the haystack in
// the rolling hash of strings.Index, which then takes time quadratic in the lengths.
func TestIndexCollisions(t *testing.T) {
	var thueMorse strings.Builder
	for i := range 128 {
		if bits.OnesCount(uint(i))%2 == 0 {
			thueMorse.WriteByte('a')
		} else {
			thueMorse.WriteByte('c')
		}
	}
	sub := strings.Repeat("b", 1<<16-128) + thueMorse.String()
	s := strings.Repeat("b", 1<<23)
	polls := 0
	p := poll.Func(func() { polls++ })
	if got := xstrings.Index(p, wtf8.String(s), wtf8.String(sub)); got != -1 {
		t.Errorf("Index = %d, want -1", got)
	}
	if got := xstrings.LastIndex(p, wtf8.String(s), wtf8.String(sub)); got != -1 {
		t.Errorf("LastIndex = %d, want -1", got)
	}
	if polls == 0 {
		t.Errorf("no polls during the searches of a long string")
	}
}

func TestIndexAcrossChunks(t *testing.T) {
	const boundary = 1 << 20
	s := wtf8.String(strings.Repeat("a", boundary-1) + "xyz")
	if got := xstrings.Index(nil, s, "xyz"); got != boundary-1 {
		t.Errorf("Index across chunks = %d, want %d", got, boundary-1)
	}
}

func TestIndexPolls(t *testing.T) {
	s := strings.Repeat("é", 1<<22)
	for _, sub := range []string{"éz", "z" + strings.Repeat("é", 40)} {
		polls := 0
		p := poll.Func(func() { polls++ })
		xstrings.Index(p, wtf8.String(s), wtf8.String(sub))
		xstrings.LastIndex(p, wtf8.String(s), wtf8.String(sub))
		if polls == 0 {
			t.Errorf("no polls while searching for %q", sub[:min(len(sub), 8)])
		}
	}
	// Long needle (> poll.Interval) with matching prefix/suffix must poll during equality comparison.
	longNeedle := wtf8.String(strings.Repeat("a", poll.Interval*2) + "b")
	longHay := wtf8.String(strings.Repeat("a", poll.Interval*2+4) + "c")
	var eqPolls int
	p := poll.Func(func() { eqPolls++ })
	if got := xstrings.Index(p, longHay, longNeedle); got != -1 {
		t.Errorf("Index(longNeedle) = %d, want -1", got)
	}
	if eqPolls == 0 {
		t.Error("Index did not poll during long needle equality comparison")
	}
	eqPolls = 0
	longHayLast := wtf8.String(strings.Repeat("a", poll.Interval*2+4) + "caa")
	longNeedleLast := wtf8.String(strings.Repeat("a", poll.Interval*2) + "baa")
	if got := xstrings.LastIndex(p, longHayLast, longNeedleLast); got != -1 {
		t.Errorf("LastIndex(longNeedle) = %d, want -1", got)
	}
	if eqPolls == 0 {
		t.Error("LastIndex did not poll during long needle equality comparison")
	}
}

type workDebtPoller struct {
	debt  int
	polls int
}

func (p *workDebtPoller) Poll() {
	p.debt = 0
	p.polls++
}

func (p *workDebtPoller) ChargeAlloc(bytes int) {
	if bytes >= poll.Interval-p.debt {
		p.Poll()
		return
	}
	p.debt += bytes
}

func TestIndexSubChunkWorkCharging(t *testing.T) {
	hay := wtf8.String(strings.Repeat("a", 16<<10))
	var p workDebtPoller
	for range 8 {
		if got := xstrings.Index(&p, hay, "xyz"); got != -1 {
			t.Fatalf("Index = %d, want -1", got)
		}
	}
	if p.polls == 0 {
		t.Error("repeated sub-chunk Index calls did not trigger Poll")
	}

	p = workDebtPoller{}
	for range 8 {
		if got := xstrings.LastIndex(&p, hay, "xyz"); got != -1 {
			t.Fatalf("LastIndex = %d, want -1", got)
		}
	}
	if p.polls == 0 {
		t.Error("repeated sub-chunk LastIndex calls did not trigger Poll")
	}

	// Long needle (> shortSub) using indexByte/lastIndexByte must also charge sub-chunk work.
	longSub := wtf8.String("z" + strings.Repeat("b", 40))
	p = workDebtPoller{}
	for range 8 {
		if got := xstrings.Index(&p, hay, longSub); got != -1 {
			t.Fatalf("Index(longSub) = %d, want -1", got)
		}
	}
	if p.polls == 0 {
		t.Error("repeated sub-chunk Index(longSub) calls did not trigger Poll")
	}

	// Small strings below the work-charge threshold must not charge or poll.
	small := wtf8.String(strings.Repeat("a", 256))
	p = workDebtPoller{}
	for range 1024 {
		xstrings.Index(&p, small, "xyz")
		xstrings.LastIndex(&p, small, "xyz")
	}
	if p.polls != 0 || p.debt != 0 {
		t.Errorf("small string searches charged work: polls=%d debt=%d, want 0/0", p.polls, p.debt)
	}
}

func TestIndexChunk0EarlyMatchAndTwoWayCharging(t *testing.T) {
	const (
		total  = 3 * poll.Interval
		offset = 32 * 1024
		reps   = poll.Interval/offset + 2
	)
	base := strings.Repeat("a", total)
	shortSub := wtf8.String("xyz")
	longSub := wtf8.String("z" + strings.Repeat("b", 40))

	idxShort := wtf8.String(base[:offset] + string(shortSub) + base[offset+len(shortSub):])
	idxLong := wtf8.String(base[:offset] + string(longSub) + base[offset+len(longSub):])
	lastShortPos := total - offset - len(shortSub)
	lastShort := wtf8.String(base[:lastShortPos] + string(shortSub) + base[lastShortPos+len(shortSub):])
	lastLongPos := total - offset - len(longSub)
	lastLong := wtf8.String(base[:lastLongPos] + string(longSub) + base[lastLongPos+len(longSub):])

	readByte := func(s *wtf8.String, i int) uint16 {
		return uint16((*s)[i])
	}
	subText := wtf8.String(strings.Repeat("a", 8*1024))
	subPat := wtf8.String("xyz")
	multiTwoWayPos := 16 * 1024
	multiTwoWay := wtf8.String(base[:multiTwoWayPos] + "xyz" + base[multiTwoWayPos+3:])

	for _, tc := range []struct {
		name string
		reps int
		run  func(p poll.Poller)
	}{
		{
			name: "Index_chunk0_short",
			reps: reps,
			run: func(p poll.Poller) {
				if got := xstrings.Index(p, idxShort, shortSub); got != offset {
					t.Errorf("Index = %d, want %d", got, offset)
				}
			},
		},
		{
			name: "Index_chunk0_long",
			reps: reps,
			run: func(p poll.Poller) {
				if got := xstrings.Index(p, idxLong, longSub); got != offset {
					t.Errorf("Index = %d, want %d", got, offset)
				}
			},
		},
		{
			name: "LastIndex_chunk0_short",
			reps: reps,
			run: func(p poll.Poller) {
				if got := xstrings.LastIndex(p, lastShort, shortSub); got != lastShortPos {
					t.Errorf("LastIndex = %d, want %d", got, lastShortPos)
				}
			},
		},
		{
			name: "LastIndex_chunk0_long",
			reps: reps,
			run: func(p poll.Poller) {
				if got := xstrings.LastIndex(p, lastLong, longSub); got != lastLongPos {
					t.Errorf("LastIndex = %d, want %d", got, lastLongPos)
				}
			},
		},
		{
			name: "TwoWayIndex_subInterval_miss",
			reps: poll.Interval/len(subText) + 2,
			run: func(p poll.Poller) {
				if got := xstrings.TwoWayIndex(p, len(subText), len(subPat), subText, subPat, readByte); got != -1 {
					t.Errorf("TwoWayIndex = %d, want -1", got)
				}
			},
		},
		{
			name: "TwoWayIndex_chunk0_match",
			reps: poll.Interval/multiTwoWayPos + 2,
			run: func(p poll.Poller) {
				if got := xstrings.TwoWayIndex(p, len(multiTwoWay), len(subPat), multiTwoWay, subPat, readByte); got != multiTwoWayPos {
					t.Errorf("TwoWayIndex = %d, want %d", got, multiTwoWayPos)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p workDebtPoller
			for range tc.reps {
				tc.run(&p)
			}
			if p.polls == 0 {
				t.Errorf("%s: polls = 0 after %d calls, want > 0", tc.name, tc.reps)
			}
		})
	}
}
