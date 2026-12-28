// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package segment_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/segment"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
)

func TestBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name string
		g    segment.Granularity
		in   string
		want []string
	}{
		{
			name: "combining mark and CRLF",
			g:    segment.Grapheme,
			in:   "é\r\nx",
			want: []string{"é", "\r\n", "x"},
		},
		{
			name: "emoji ZWJ sequence and flags",
			g:    segment.Grapheme,
			in:   "\U0001F469‍\U0001F4BB\U0001F1EF\U0001F1F5\U0001F1FA",
			want: []string{"\U0001F469‍\U0001F4BB", "\U0001F1EF\U0001F1F5", "\U0001F1FA"},
		},
		{
			name: "Indic conjunct",
			g:    segment.Grapheme,
			in:   "क्ष",
			want: []string{"क्ष"},
		},
		{
			name: "words",
			g:    segment.Word,
			in:   "can't stop 3.14, e.g.",
			want: []string{"can't", " ", "stop", " ", "3.14", ",", " ", "e.g", "."},
		},
		{
			name: "katakana and ideographs",
			g:    segment.Word,
			in:   "カタカナ漢字",
			want: []string{"カタカナ", "漢字"},
		},
		{
			// NFKC expands ㌙ to two dictionary words, グラム and トン.
			name: "dictionary boundary inside a compatibility character",
			g:    segment.Word,
			in:   "猫㌙寿司",
			want: []string{"猫", "㌙", "寿司"},
		},
		{
			name: "unknown Thai and supplementary Han words",
			g:    segment.Word,
			in:   "ฅฅฅกิน𠀀𠀁",
			want: []string{"ฅฅฅ", "กิน", "𠀀", "𠀁"},
		},
		{
			name: "sentences",
			g:    segment.Sentence,
			in:   "Mr. Smith left. (He did!) ok",
			want: []string{"Mr. ", "Smith left. ", "(He did!) ", "ok"},
		},
	} {
		rs := []rune(tc.in)
		var got []string
		bs := segment.Boundaries(nil, unicodeversion.Default(), tc.g, rs, "")
		for i := 1; i < len(bs); i++ {
			got = append(got, string(rs[bs[i-1].Index():bs[i].Index()]))
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestIsWordLike(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{
			in:   "word",
			want: true,
		},
		{
			in:   "42",
			want: true,
		},
		{
			in:   "漢",
			want: true,
		},
		{
			// Khitan letters have Word_Break=Other.
			in:   "\U00018b00",
			want: true,
		},
		{
			in:   "__",
			want: true,
		},
		{
			in:   "א'\u0300",
			want: false,
		},
		{
			// The Khitan filler is both Ideographic and Word_Break=Extend.
			in:   "\U00016fe4",
			want: true,
		},
		{
			in:   "a\u200d😀",
			want: false,
		},
		{
			in:   " ",
			want: false,
		},
		{
			in:   "!",
			want: false,
		},
	} {
		bs := segment.Boundaries(nil, unicodeversion.Default(), segment.Word, []rune(tc.in), "")
		if len(bs) != 2 {
			t.Errorf("got %d segments for %q, want 1", len(bs)-1, tc.in)
			continue
		}
		if got := bs[1].IsWordLike(); got != tc.want {
			t.Errorf("word status for %q: got %t, want %t", tc.in, got, tc.want)
		}
	}
}

// TestBoundariesLongRuns checks inputs whose rules look over long runs of code points.
func TestBoundariesLongRuns(t *testing.T) {
	const n = 1 << 20
	ri := []rune(strings.Repeat("\U0001F1E6", n))
	pairs := make([]int32, 0, n/2+1)
	for i := 0; i <= n; i += 2 {
		pairs = append(pairs, int32(i))
	}
	for _, tc := range []struct {
		name string
		g    segment.Granularity
		in   []rune
		want []int32
	}{
		{
			name: "regional indicators as graphemes",
			g:    segment.Grapheme,
			in:   ri,
			want: pairs,
		},
		{
			name: "regional indicators as words",
			g:    segment.Word,
			in:   ri,
			want: pairs,
		},
		{
			name: "spaces before an upper-case letter",
			g:    segment.Sentence,
			in:   []rune("a." + strings.Repeat(" ", n) + "A"),
			want: []int32{0, n + 2, n + 3},
		},
		{
			name: "spaces and digits before a lower-case letter",
			g:    segment.Sentence,
			in:   []rune("a." + strings.Repeat(" ", n) + strings.Repeat("1", n) + "a"),
			want: []int32{0, 2*n + 3},
		},
	} {
		if got := segment.Boundaries(nil, unicodeversion.Default(), tc.g, tc.in, ""); !slices.EqualFunc(got, tc.want, func(b segment.Boundary, i int32) bool {
			return b.Index() == i
		}) {
			t.Errorf("%s: got %d boundaries, want %d", tc.name, len(got), len(tc.want))
		}
	}
}

// TestBoundariesPoll checks that the poll function can stop a long input.
func TestBoundariesPoll(t *testing.T) {
	check := func(t *testing.T, g segment.Granularity, input string) {
		t.Helper()
		type stop struct{}
		defer func() {
			if _, ok := recover().(stop); !ok {
				t.Errorf("Boundaries did not stop")
			}
		}()
		segment.Boundaries(poll.Func(func() { panic(stop{}) }), unicodeversion.Default(), g, []rune(input), "")
	}
	t.Run("sentence", func(t *testing.T) {
		check(t, segment.Sentence, strings.Repeat(" ", 1<<20))
	})
	t.Run("word dictionary", func(t *testing.T) {
		// The input is short enough that only dictionary matching needs to poll.
		check(t, segment.Word, strings.Repeat("研究生命起源", 1800))
	})
	t.Run("word ignorable lookahead", func(t *testing.T) {
		// Shorter than pollSteps so only prev/next ignorable scans trigger polling.
		check(t, segment.Word, "a"+strings.Repeat("\u0301", 7000)+"'"+strings.Repeat("\u0301", 7000)+"b")
	})
	t.Run("sentence ignorable lookahead", func(t *testing.T) {
		// Shorter than pollSteps so only sentenceBreak lookahead scans trigger polling.
		check(t, segment.Sentence, "A."+strings.Repeat("\u0301", 6000)+"B."+strings.Repeat("\u0301", 6000)+"C."+strings.Repeat("\u0301", 3000)+"D")
	})
	t.Run("large single word", func(t *testing.T) {
		s := strings.Repeat("a", 1<<18)
		check(t, segment.Word, s)
		rs := []rune(s)
		var polls int
		bs := segment.Boundaries(poll.Func(func() {
			polls++
		}), unicodeversion.Default(), segment.Word, rs, "en")
		if len(bs) != 2 || bs[0].Index() != 0 || bs[1].Index() != int32(len(rs)) {
			t.Errorf("Boundaries(large single word) = %v, want [0 %d]", bs, len(rs))
		}
		if polls < 16 {
			t.Errorf("Boundaries(large single word) polled %d times, want >= 16", polls)
		}
	})
}

func TestVersionDifferences(t *testing.T) {
	split := func(ver unicodeversion.Version, g segment.Granularity, s string) []string {
		rs := []rune(s)
		bs := segment.Boundaries(nil, ver, g, rs, "")
		var out []string
		for i := 1; i < len(bs); i++ {
			out = append(out, string(rs[bs[i-1].Index():bs[i].Index()]))
		}
		return out
	}

	// UAX #29 18.0.0 revised GB9c to InCB=Linker InCB=Extend* × InCB=Consonant
	// (no longer requiring a preceding InCB=Consonant).
	for _, tc := range []struct {
		name   string
		in     string
		want17 []string
		want18 []string
	}{
		{
			name:   "leading linker + consonant",
			in:     "\u094d\u0915",
			want17: []string{"\u094d", "\u0915"},
			want18: []string{"\u094d\u0915"},
		},
		{
			name:   "leading linker + extend + consonant",
			in:     "\u094d\u093c\u0915",
			want17: []string{"\u094d\u093c", "\u0915"},
			want18: []string{"\u094d\u093c\u0915"},
		},
		{
			name:   "non-consonant + linker + consonant",
			in:     "a\u094d\u0915",
			want17: []string{"a\u094d", "\u0915"},
			want18: []string{"a\u094d\u0915"},
		},
		{
			name:   "full conjunct unchanged across versions",
			in:     "क्ष",
			want17: []string{"क्ष"},
			want18: []string{"क्ष"},
		},
		{
			// U+05C8 gained Grapheme_Cluster_Break=Extend in Unicode 18.0.0.
			name:   "Unicode 18.0.0 Extend mark",
			in:     "a\u05c8",
			want17: []string{"a", "\u05c8"},
			want18: []string{"a\u05c8"},
		},
	} {
		if got := split(unicodeversion.V17_0_0, segment.Grapheme, tc.in); !slices.Equal(got, tc.want17) {
			t.Errorf("%s (17.0.0): got %+q, want %+q", tc.name, got, tc.want17)
		}
		if got := split(unicodeversion.V18_0_0, segment.Grapheme, tc.in); !slices.Equal(got, tc.want18) {
			t.Errorf("%s (18.0.0): got %+q, want %+q", tc.name, got, tc.want18)
		}
	}

	// SafeBreak reflects per-version Grapheme_Cluster_Break properties.
	if !segment.SafeBreak(unicodeversion.V17_0_0, segment.Grapheme, 'a', 0x05c8) {
		t.Error("SafeBreak(17.0.0, Grapheme, 'a', U+05C8) = false, want true")
	}
	if segment.SafeBreak(unicodeversion.V18_0_0, segment.Grapheme, 'a', 0x05c8) {
		t.Error("SafeBreak(18.0.0, Grapheme, 'a', U+05C8) = true, want false")
	}
}

type residualPoller struct {
	debt  int
	polls int
}

func (p *residualPoller) Poll() {
	p.polls++
}

func (p *residualPoller) ChargeAlloc(n int) {
	p.debt += n
	if p.debt >= poll.Interval {
		p.debt %= poll.Interval
		p.Poll()
	}
}

func TestBoundariesResidualWorkPolls(t *testing.T) {
	t.Run("Word", func(t *testing.T) {
		rs := []rune("a" + strings.Repeat("\u0301", 512))
		var p residualPoller
		segment.Boundaries(&p, unicodeversion.Default(), segment.Word, rs, "en")
		if p.polls != 0 {
			t.Errorf("single sub-interval Boundaries polled %d times, want 0", p.polls)
		}
		if p.debt == 0 {
			t.Error("single sub-interval Boundaries charged no residual work")
		}
		for range poll.Interval/512 + 1 {
			segment.Boundaries(&p, unicodeversion.Default(), segment.Word, rs, "en")
			if p.polls > 0 {
				break
			}
		}
		if p.polls == 0 {
			t.Error("repeated sub-interval Boundaries calls did not accumulate residual work to trigger Poll")
		}
	})

	t.Run("Grapheme", func(t *testing.T) {
		rs := []rune(strings.Repeat("a", 1024))
		var p residualPoller
		segment.Boundaries(&p, unicodeversion.Default(), segment.Grapheme, rs, "en")
		if p.polls != 0 {
			t.Errorf("single sub-interval Grapheme Boundaries polled %d times, want 0", p.polls)
		}
		if p.debt == 0 {
			t.Error("single sub-interval Grapheme Boundaries charged no residual work")
		}
		for range poll.Interval/1024 + 1 {
			segment.Boundaries(&p, unicodeversion.Default(), segment.Grapheme, rs, "en")
			if p.polls > 0 {
				break
			}
		}
		if p.polls == 0 {
			t.Error("repeated sub-interval Grapheme Boundaries calls did not accumulate residual work to trigger Poll")
		}
	})
}

func TestBoundariesSliceAllocPolling(t *testing.T) {
	t.Parallel()

	nBounds := poll.AllocLimit[segment.Boundary]() + 2

	cases := []struct {
		name   string
		g      segment.Granularity
		locale string
		run    func(p poll.Poller) []segment.Boundary
	}{
		{
			name:   "psGrowth",
			g:      segment.Word,
			locale: "en",
			run: func(p poll.Poller) []segment.Boundary {
				return segment.Boundaries(p, unicodeversion.Default(), segment.Word, []rune(strings.Repeat("a", (1<<17)+1)), "en")
			},
		},
		{
			name:   "bsGrowth",
			g:      segment.Grapheme,
			locale: "en",
			run: func(p poll.Poller) []segment.Boundary {
				return segment.Boundaries(p, unicodeversion.Default(), segment.Grapheme, []rune(strings.Repeat("a", nBounds)), "en")
			},
		},
		{
			name:   "southeastAsianOutGrowth",
			g:      segment.Word,
			locale: "th",
			run: func(p poll.Poller) []segment.Boundary {
				return segment.Boundaries(p, unicodeversion.Default(), segment.Word, []rune(strings.Repeat("กิน", nBounds)), "th")
			},
		},
		{
			name:   "asciiLarge",
			g:      segment.Word,
			locale: "en",
			run: func(p poll.Poller) []segment.Boundary {
				return segment.BoundariesASCII(p, unicodeversion.Default(), segment.Word, strings.Repeat("a", (1<<17)+1), "en")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/Charged", func(t *testing.T) {
			var p cjAllocPoller
			bs := tc.run(&p)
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
				tc.run(&p)
			}()
			if !stopped {
				t.Errorf("%s did not interrupt under a 1-poll budget", tc.name)
			}
		})
	}
}

func TestBoundariesASCIIParity(t *testing.T) {
	t.Parallel()
	ver := unicodeversion.Default()
	for _, tc := range []struct {
		name   string
		g      segment.Granularity
		locale string
		in     string
	}{
		{
			name:   "grapheme CRLF",
			g:      segment.Grapheme,
			locale: "en",
			in:     "ab\r\ncd",
		},
		{
			name:   "word punctuation",
			g:      segment.Word,
			locale: "en",
			in:     "can't stop 3.14, e.g. " + strings.Repeat("foo ", 20),
		},
		{
			name:   "greek sentence semicolon",
			g:      segment.Sentence,
			locale: "el",
			in:     "Hello; World! Ok.",
		},
	} {
		want := segment.Boundaries(nil, ver, tc.g, []rune(tc.in), tc.locale)
		got := segment.BoundariesASCII(nil, ver, tc.g, tc.in, tc.locale)
		if !slices.Equal(got, want) {
			t.Errorf("%s: BoundariesASCII = %v, want %v", tc.name, got, want)
		}
	}
}
