// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package collate_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/collate"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestSort(t *testing.T) {
	tertiary := collate.Options{
		Strength: 3,
	}
	for _, tc := range []struct {
		name   string
		locale locale.CLDR
		typ    string
		opts   collate.Options
		in     string
		want   string
	}{
		{
			name:   "root",
			locale: "und",
			typ:    "standard",
			opts:   tertiary,
			in:     "b B a A á ä ab",
			want:   "a A á ä ab b B",
		},
		{
			name:   "contraction of a tailoring",
			locale: "cs",
			typ:    "standard",
			opts:   tertiary,
			in:     "i h ch c č",
			want:   "c č h ch i",
		},
		{
			name:   "expansion of a tailoring",
			locale: "de",
			typ:    "phonebk",
			opts:   tertiary,
			in:     "Af Ab Ä",
			want:   "Ab Ä Af",
		},
		{
			name:   "search",
			locale: "de",
			typ:    "search",
			opts:   tertiary,
			in:     "Ä AE",
			want:   "AE Ä",
		},
		{
			name:   "primary after z",
			locale: "sv",
			typ:    "standard",
			opts:   tertiary,
			in:     "ö z ä a o",
			want:   "a o z ä ö",
		},
		{
			name:   "reordering",
			locale: "ru",
			typ:    "standard",
			opts:   tertiary,
			in:     "b б a а",
			want:   "а б a b",
		},
		{
			name:   "default type with an inherited tailoring",
			locale: "zh-Hant",
			typ:    "standard",
			opts:   tertiary,
			in:     "国 中 人 a",
			want:   "人 中 国 a",
		},
		{
			name:   "pinyin",
			locale: "zh",
			typ:    "standard",
			opts:   tertiary,
			in:     "中 人 北 国",
			want:   "北 国 人 中",
		},
		{
			name:   "case first of a tailoring",
			locale: "da",
			typ:    "standard",
			opts: collate.Options{
				Strength:  3,
				CaseFirst: "upper",
			},
			in:   "a A b B",
			want: "A a B b",
		},
		{
			name:   "numeric",
			locale: "und",
			typ:    "standard",
			opts: collate.Options{
				Strength: 3,
				Numeric:  true,
			},
			in:   "a10 a2 a01 a1x",
			want: "a01 a1x a2 a10",
		},
		{
			name:   "prefix",
			locale: "ja",
			typ:    "standard",
			opts:   tertiary,
			in:     "カー カア",
			want:   "カー カア",
		},
	} {
		c := collate.New(tc.locale, tc.typ, tc.opts)
		got := strings.Fields(tc.in)
		slices.SortStableFunc(got, func(a, b string) int {
			return c.ComparePolled(wtf8.String(a), wtf8.String(b), nil)
		})
		if s := strings.Join(got, " "); s != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, s, tc.want)
		}
	}
}

func TestCompare(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts collate.Options
		a, b wtf8.String
		want int
	}{
		{
			name: "canonical equivalence",
			opts: collate.Options{
				Strength: 3,
			},
			a:    "ạ̈",
			b:    "ạ̈",
			want: 0,
		},
		{
			name: "base",
			opts: collate.Options{
				Strength: 1,
			},
			a:    "á",
			b:    "A",
			want: 0,
		},
		{
			name: "accent",
			opts: collate.Options{
				Strength: 2,
			},
			a:    "á",
			b:    "a",
			want: 1,
		},
		{
			name: "case level",
			opts: collate.Options{
				Strength:  1,
				CaseLevel: true,
			},
			a:    "a",
			b:    "á",
			want: 0,
		},
		{
			name: "case level with cases",
			opts: collate.Options{
				Strength:  1,
				CaseLevel: true,
			},
			a:    "a",
			b:    "A",
			want: -1,
		},
		{
			name: "punctuation ignored",
			opts: collate.Options{
				Strength:          3,
				IgnorePunctuation: true,
			},
			a:    "a-b",
			b:    "ab",
			want: 0,
		},
		{
			name: "punctuation",
			opts: collate.Options{
				Strength: 3,
			},
			a:    "a-b",
			b:    "ab",
			want: -1,
		},
	} {
		c := collate.New("und", "standard", tc.opts)
		if got := c.ComparePolled(tc.a, tc.b, nil); got != tc.want {
			t.Errorf("%s: Compare(%q, %q): got %d, want %d", tc.name, tc.a, tc.b, got, tc.want)
		}
	}
}

func TestNumericSegmentLeadingZeros(t *testing.T) {
	c := collate.New("en", "standard", collate.Options{
		Strength: 3,
		Numeric:  true,
	})
	segment := wtf8.String(strings.Repeat("9", 254))
	if got := c.ComparePolled("0"+segment+"001", segment+"1", nil); got != 0 {
		t.Errorf("leading zeros in successive numeric segments: got %d, want 0", got)
	}
}

func TestBackwardSecondary(t *testing.T) {
	// French of Canada compares the accents from the end of the strings.
	for _, tc := range []struct {
		locale locale.CLDR
		want   int
	}{
		{
			locale: "fr",
			want:   -1,
		},
		{
			locale: "fr-CA",
			want:   1,
		},
	} {
		c := collate.New(tc.locale, "standard", collate.Options{
			Strength: 3,
		})
		if got := c.ComparePolled("coté", "côte", nil); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.locale, got, tc.want)
		}
	}
}

func TestDefaults(t *testing.T) {
	for _, tc := range []struct {
		locale            locale.CLDR
		caseFirst         string
		ignorePunctuation bool
	}{
		{
			locale:    "en",
			caseFirst: "false",
		},
		{
			locale:    "da",
			caseFirst: "upper",
		},
		{
			locale:            "th",
			caseFirst:         "false",
			ignorePunctuation: true,
		},
	} {
		cf, ip := collate.Defaults(tc.locale, "standard")
		if cf != tc.caseFirst || ip != tc.ignorePunctuation {
			t.Errorf("Defaults(%q): got %q, %t; want %q, %t", tc.locale, cf, ip, tc.caseFirst, tc.ignorePunctuation)
		}
	}
}

func TestDiscontiguousContractions(t *testing.T) {
	c := collate.New("und", "standard", collate.Options{
		Strength: 3,
	})
	// U+0438 + U+0306 is a root contraction; U+0323 (ccc=220) does not block U+0306 (ccc=230).
	if got := c.ComparePolled("и\u0323\u0306", "й\u0323", nil); got != 0 {
		t.Errorf("discontiguous root contraction: got %d, want 0", got)
	}
	// U+0300 (ccc=230) blocks U+0306 (ccc=230) from contracting with U+0438.
	if got := c.ComparePolled("и\u0300\u0306", "й\u0300", nil); got == 0 {
		t.Errorf("blocked combining mark unexpectedly contracted")
	}
	// Repeated discontiguous contractions in a longer string must not corrupt subsequent runes.
	a := wtf8.String(strings.Repeat("и\u0323\u0306", 20) + "a")
	b := wtf8.String(strings.Repeat("й\u0323", 20) + "b")
	if got := c.ComparePolled(a, b, nil); got != -1 {
		t.Errorf("repeated discontiguous contractions: got %d, want -1", got)
	}
}

func TestCommonPrefixCompare(t *testing.T) {
	c := collate.New("und", "standard", collate.Options{
		Strength: 3,
	})
	prefix := strings.Repeat("x", 1024)
	for _, tc := range []struct {
		name string
		a, b string
		want int
	}{
		{
			name: "ascii_diff",
			a:    prefix + "a",
			b:    prefix + "b",
			want: -1,
		},
		{
			name: "combining_mark_equal",
			a:    prefix + "e\u0301",
			b:    prefix + "\u00e9",
			want: 0,
		},
		{
			name: "combining_mark_after_shared_base",
			a:    prefix + "e\u0301",
			b:    prefix + "e",
			want: 1,
		},
		{
			name: "root_contraction_after_ascii",
			a:    prefix + "l\u00b7",
			b:    prefix + "l\u00b7",
			want: 0,
		},
	} {
		if got := c.ComparePolled(wtf8.String(tc.a), wtf8.String(tc.b), nil); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}

func BenchmarkCompare(b *testing.B) {
	var words []wtf8.String
	for w := range strings.FieldsSeq("The quick brown fox jumps over the lazy dog Ångström façade naïve coöperate résumé Zürich") {
		words = append(words, wtf8.String(w))
	}
	for _, l := range []locale.CLDR{"und", "de", "zh"} {
		b.Run(string(l), func(b *testing.B) {
			c := collate.New(l, "standard", collate.Options{
				Strength: 3,
			})
			for b.Loop() {
				s := slices.Clone(words)
				slices.SortFunc(s, func(a, b wtf8.String) int {
					return c.ComparePolled(a, b, nil)
				})
			}
		})
	}
}

func BenchmarkCompareContractions(b *testing.B) {
	c := collate.New("und", "standard", collate.Options{
		Strength: 3,
	})
	// Root contractions: Cyrillic "и" + U+0306 (combining breve) = "й" in NFD.
	// Inserting U+0323 (ccc=220 < ccc=230) produces discontiguous root contractions.
	b.Run("RootContiguous", func(b *testing.B) {
		x := wtf8.String(strings.Repeat("и\u0306", 64) + "a")
		y := wtf8.String(strings.Repeat("и\u0306", 64) + "b")
		b.ReportAllocs()
		for b.Loop() {
			_ = c.ComparePolled(x, y, nil)
		}
	})
	b.Run("RootDiscontiguous", func(b *testing.B) {
		x := wtf8.String(strings.Repeat("и\u0323\u0306", 64) + "a")
		y := wtf8.String(strings.Repeat("и\u0323\u0306", 64) + "b")
		b.ReportAllocs()
		for b.Loop() {
			_ = c.ComparePolled(x, y, nil)
		}
	})
}

func TestTailoringCaseLevelRespectsStrength(t *testing.T) {
	// cu/standard sets [caseLevel on]; primary and secondary strengths without CaseLevel must
	// ignore case differences.
	for _, strength := range []int{1, 2} {
		c := collate.New("cu", "standard", collate.Options{Strength: strength})
		if got := c.ComparePolled("a", "A", nil); got != 0 {
			t.Errorf("cu/standard strength %d: Compare(\"a\", \"A\") = %d, want 0", strength, got)
		}
	}
	c := collate.New("cu", "standard", collate.Options{Strength: 3})
	if got := c.ComparePolled("a", "A", nil); got == 0 {
		t.Errorf("cu/standard strength 3: Compare(\"a\", \"A\") = 0, want nonzero")
	}
}

func TestDiscontiguousContractionPoll(t *testing.T) {
	c := collate.New("und", "standard", collate.Options{
		Strength: 3,
	})
	// U+0F71 (ccc=129) + U+0F72 (ccc=130) is a root contraction (same as U+0F73 in NFD).
	// A second U+0F71 (ccc=129) does not block U+0F72 (ccc=130 > 129).
	if got := c.ComparePolled("\u0F71\u0F71\u0F72", "\u0F73\u0F71", nil); got != 0 {
		t.Errorf("discontiguous Tibetan contraction: got %d, want 0", got)
	}

	type stopSignal struct{}
	for _, tc := range []struct {
		name string
		a    wtf8.String
	}{
		{
			name: "repeated_0F71",
			a:    wtf8.String(strings.Repeat("\u0F71", 300_000)),
		},
		{
			name: "repeated_0F71_0F72",
			a:    wtf8.String(strings.Repeat("\u0F71", 100_000) + strings.Repeat("\u0F72", 100_000)),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var polls int
			var stopped bool
			func() {
				defer func() {
					if r := recover(); r != nil {
						if _, ok := r.(stopSignal); ok {
							stopped = true
							return
						}
						panic(r)
					}
				}()
				c.ComparePolled(tc.a, "a", func() {
					polls++
					if polls >= 50 {
						panic(stopSignal{})
					}
				})
			}()
			if !stopped {
				t.Errorf("%s: ComparePolled did not stop on poll (polls=%d)", tc.name, polls)
			}
		})
	}
}

func TestCompareZeroWeightAndLargePoll(t *testing.T) {
	c := collate.New("und", "standard", collate.Options{
		Strength:          3,
		IgnorePunctuation: true,
	})
	spaces := strings.Repeat(" ", 1<<18)
	a := wtf8.String(spaces + "a")
	b := wtf8.String(spaces + "b")

	var polls int
	if got := c.ComparePolled(a, b, func() { polls++ }); got >= 0 {
		t.Errorf("ComparePolled(spaces+a, spaces+b) = %d, want < 0", got)
	}
	if polls == 0 {
		t.Errorf("ComparePolled(spaces+a, spaces+b) did not poll")
	}

	// Verify zero-weight skipping in compareLevel polls when comparing two strings with
	// millions of ignored spaces and a single non-ignored difference.
	type stopSignal struct{}
	var stopped bool
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stopSignal); ok {
					stopped = true
					return
				}
				panic(r)
			}
		}()
		c.ComparePolled(wtf8.String("a"+spaces), wtf8.String("b"+spaces), func() {
			panic(stopSignal{})
		})
	}()
	if !stopped {
		t.Errorf("ComparePolled on large strings did not stop on poll")
	}
}
