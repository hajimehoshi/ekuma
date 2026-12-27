// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package locale_test

import (
	"fmt"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/poll"
)

type canonicalAllocPoller struct {
	debt    int
	polls   int
	charged int
	onPoll  func()
}

func (p *canonicalAllocPoller) Poll() {
	p.polls++
	p.debt = 0
	if p.onPoll != nil {
		p.onPoll()
	}
}

func (p *canonicalAllocPoller) ChargeAlloc(bytes int) {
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

func TestCanonicalizeSliceAllocPolling(t *testing.T) {
	t.Parallel()

	nKeywords := poll.AllocLimit[locale.Keyword]() + 2
	nStrings := poll.AllocLimit[string]() + 2

	keywords := make([]locale.Keyword, nKeywords)
	for i := range keywords {
		keywords[i] = locale.Keyword{
			Key:   fmt.Sprintf("k%d", i),
			Value: "val",
		}
	}

	tfields := make([]locale.Keyword, nKeywords)
	for i := range tfields {
		tfields[i] = locale.Keyword{
			Key:   fmt.Sprintf("t%d", i),
			Value: "val",
		}
	}

	// "hepburn" and "heploc" form the CLDR compound alias und-hepburn-heploc -> und-alalc97.
	// Placing nStrings-1 copies of "hepburn" with one "heploc" grows replaceCompoundAlias's
	// variants slice past poll.Interval and matches in O(n) steps, also exercising applyAlias.
	variants := make([]string, nStrings)
	for i := range nStrings - 1 {
		variants[i] = "hepburn"
	}
	variants[nStrings-1] = "heploc"

	cases := []struct {
		name  string
		tag   locale.Tag
		check func(t *testing.T, got locale.Tag)
	}{
		{
			name: "Keywords",
			tag: locale.Tag{
				LanguageID: locale.LanguageID{
					Language: "en",
				},
				HasUnicode: true,
				Keywords:   keywords,
			},
			check: func(t *testing.T, got locale.Tag) {
				if len(got.Keywords) != nKeywords {
					t.Errorf("len(Keywords) = %d, want %d", len(got.Keywords), nKeywords)
				}
			},
		},
		{
			name: "TFields",
			tag: locale.Tag{
				LanguageID: locale.LanguageID{
					Language: "en",
				},
				TFields: tfields,
			},
			check: func(t *testing.T, got locale.Tag) {
				if len(got.TFields) != nKeywords {
					t.Errorf("len(TFields) = %d, want %d", len(got.TFields), nKeywords)
				}
			},
		},
		{
			name: "CompoundAliasVariants",
			tag: locale.Tag{
				LanguageID: locale.LanguageID{
					Language: "und",
					Variants: variants,
				},
			},
			check: func(t *testing.T, got locale.Tag) {
				if len(got.LanguageID.Variants) == 0 {
					t.Error("expected canonicalized variants, got empty")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/Charged", func(t *testing.T) {
			var p canonicalAllocPoller
			got := tc.tag.Canonicalize(&p)
			tc.check(t, got)
			if p.polls == 0 {
				t.Errorf("polls = 0, want > 0 (charged=%d)", p.charged)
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
				p := canonicalAllocPoller{
					onPoll: func() {
						panic(stop{})
					},
				}
				tc.tag.Canonicalize(&p)
			}()
			if !stopped {
				t.Errorf("Canonicalize(%s) did not interrupt under a 1-poll budget", tc.name)
			}
		})
	}
}
