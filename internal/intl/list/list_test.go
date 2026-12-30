// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package list_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/list"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestListFormatElementPreservation(t *testing.T) {
	locales := []locale.CLDR{"en-US", "es-ES", "he-IL", "ja-JP", "ar-EG", "ur-PK", "de-DE"}
	types := []string{"conjunction", "disjunction", "unit"}
	styles := []string{"long", "short", "narrow"}
	inputs := [][]wtf8.String{
		{},
		{""},
		{"a"},
		{"a", "b"},
		{"a", "i", "hi", "hia", "o", "ho", "8", "11", "שלום", "abc"},
	}

	for _, l := range locales {
		for _, typ := range types {
			for _, style := range styles {
				fm := list.NewFormatter(unicodeversion.Default(), l, typ, style)
				for _, in := range inputs {
					parts := fm.Format(nil, in)
					var elems []wtf8.String
					for _, p := range parts {
						if p.Type != "element" && p.Type != "literal" {
							t.Errorf("%s/%s/%s: unexpected part type %q", l, typ, style, p.Type)
						}
						if p.Type == "element" {
							elems = append(elems, p.Value)
						}
					}
					if !slices.Equal(elems, in) {
						t.Errorf("%s/%s/%s (%q): elements=%q, want %q", l, typ, style, in, elems, in)
					}
				}
			}
		}
	}
}

func TestListFormatHebrewLoneSurrogate(t *testing.T) {
	fm := list.NewFormatter(unicodeversion.Default(), "he", "conjunction", "long")
	loneHigh := wtf8.FromUTF16([]uint16{0xD800})
	parts := fm.Format(nil, []wtf8.String{"א", loneHigh})
	want := []list.Part{
		{
			Type:  "element",
			Value: "א",
			Index: 0,
		},
		{
			Type:  "literal",
			Value: " ו-",
			Index: -1,
		},
		{
			Type:  "element",
			Value: loneHigh,
			Index: 1,
		},
	}
	if !slices.Equal(parts, want) {
		t.Errorf("got %+v, want %+v", parts, want)
	}
}

func TestFormatPollsDuringListGrowth(t *testing.T) {
	fm := list.NewFormatter(unicodeversion.Default(), "en", "conjunction", "long")
	var polled bool
	fm.Format(poll.Func(func() { polled = true }), make([]wtf8.String, 10000))
	if !polled {
		t.Error("formatting 10000 elements did not poll")
	}
}

func TestFormatLimited(t *testing.T) {
	fm := list.NewFormatter(unicodeversion.Default(), "en-US", "conjunction", "long")
	in := []wtf8.String{"a", "b", "c", "d"}
	// "a, b, c, and d" produces 7 parts.
	if parts, ok := fm.FormatLimited(nil, in, 7); !ok || len(parts) != 7 {
		t.Errorf("FormatLimited(maxParts=7) = (%d parts, %v), want (7, true)", len(parts), ok)
	}
	if parts, ok := fm.FormatLimited(nil, in, 6); ok || parts != nil {
		t.Errorf("FormatLimited(maxParts=6) = (%d parts, %v), want (nil, false)", len(parts), ok)
	}

	// Negative maxParts rejects every input, including empty.
	for _, listIn := range [][]wtf8.String{
		{},
		{"a"},
		{"a", "b"},
		{"a", "b", "c", "d"},
	} {
		if parts, ok := fm.FormatLimited(nil, listIn, -1); ok || parts != nil {
			t.Errorf("FormatLimited(len=%d, maxParts=-1) = (%d parts, %v), want (nil, false)", len(listIn), len(parts), ok)
		}
	}

	// Zero maxParts accepts only an empty list and rejects non-empty lists in O(1).
	if parts, ok := fm.FormatLimited(nil, nil, 0); !ok || len(parts) != 0 {
		t.Errorf("FormatLimited(empty, maxParts=0) = (%d parts, %v), want (0, true)", len(parts), ok)
	}
	for _, listIn := range [][]wtf8.String{
		{"a"},
		{"a", "b"},
		{"a", "b", "c", "d"},
	} {
		if parts, ok := fm.FormatLimited(nil, listIn, 0); ok || parts != nil {
			t.Errorf("FormatLimited(len=%d, maxParts=0) = (%d parts, %v), want (nil, false)", len(listIn), len(parts), ok)
		}
	}
}

func TestFormatTo(t *testing.T) {
	locales := []locale.CLDR{"en-US", "es-ES", "he-IL", "ja-JP", "ar-EG", "ur-PK", "de-DE"}
	types := []string{"conjunction", "disjunction", "unit"}
	styles := []string{"long", "short", "narrow"}
	inputs := [][]wtf8.String{
		{},
		{""},
		{"a"},
		{"a", "b"},
		{"a", "i", "hi", "hia", "o", "ho", "8", "11", "שלום", "abc"},
	}

	for _, l := range locales {
		for _, typ := range types {
			for _, style := range styles {
				fm := list.NewFormatter(unicodeversion.Default(), l, typ, style)
				for _, in := range inputs {
					parts := fm.Format(nil, in)
					var want wtf8.Builder
					for _, p := range parts {
						want.WriteString(p.Value)
					}
					dst := wtf8.LimitedBuilder{Limit: 1 << 20}
					if err := fm.FormatTo(nil, &dst, in, 100); err != nil {
						t.Errorf("%s/%s/%s (%q): FormatTo error = %v", l, typ, style, in, err)
						continue
					}
					if got := dst.String(); got != want.String() {
						t.Errorf("%s/%s/%s (%q): FormatTo = %q, want %q", l, typ, style, in, got, want.String())
					}
				}
			}
		}
	}

	fm := list.NewFormatter(unicodeversion.Default(), "en-US", "conjunction", "long")
	in := []wtf8.String{"a", "b", "c", "d"}
	// "a, b, c, and d" produces 7 parts and 14 bytes.
	dst := wtf8.LimitedBuilder{Limit: 14}
	if err := fm.FormatTo(nil, &dst, in, 7); err != nil {
		t.Errorf("FormatTo exact limits error = %v", err)
	}
	dst = wtf8.LimitedBuilder{Limit: 14}
	if err := fm.FormatTo(nil, &dst, in, 6); !errors.Is(err, list.ErrTooManyParts) {
		t.Errorf("FormatTo(maxParts=6) error = %v, want %v", err, list.ErrTooManyParts)
	}
	dst = wtf8.LimitedBuilder{Limit: 13}
	if err := fm.FormatTo(nil, &dst, in, 7); !errors.Is(err, list.ErrOutputTooLong) {
		t.Errorf("FormatTo(Limit=13) error = %v, want %v", err, list.ErrOutputTooLong)
	}
	if dst.Cap() != 0 {
		t.Errorf("FormatTo(Limit=13) allocated dst.Cap() = %d, want 0", dst.Cap())
	}

	// Merging a trailing high surrogate with a leading low surrogate shrinks the WTF-8 byte count
	// by 2 bytes; the pre-check must not falsely reject an output that fits after merging.
	narrow := list.NewFormatter(unicodeversion.Default(), "ja-JP", "unit", "narrow")
	pair := []wtf8.String{
		wtf8.FromUTF16([]uint16{0xD83D}),
		wtf8.FromUTF16([]uint16{0xDE00}),
	}
	dst = wtf8.LimitedBuilder{Limit: 4}
	if err := narrow.FormatTo(nil, &dst, pair, 2); err != nil {
		t.Errorf("FormatTo surrogate merge at exact limit error = %v", err)
	}
	if got, want := dst.String(), wtf8.String("\U0001F600"); got != want {
		t.Errorf("FormatTo surrogate merge = %q, want %q", got, want)
	}

	var polled bool
	large := make([]wtf8.String, 10000)
	dst = wtf8.LimitedBuilder{Limit: 1 << 20}
	if err := fm.FormatTo(poll.Func(func() { polled = true }), &dst, large, 1<<20); err != nil {
		t.Errorf("FormatTo large list error = %v", err)
	}
	if !polled {
		t.Error("FormatTo on 10000 elements did not poll")
	}
}

func TestFormatPartsTo(t *testing.T) {
	locales := []locale.CLDR{"en-US", "es-ES", "he-IL", "ja-JP", "ar-EG", "ur-PK", "de-DE"}
	types := []string{"conjunction", "disjunction", "unit"}
	styles := []string{"long", "short", "narrow"}
	inputs := [][]wtf8.String{
		{},
		{""},
		{"a"},
		{"a", "b"},
		{"a", "i", "hi", "hia", "o", "ho", "8", "11", "שלום", "abc"},
	}

	for _, l := range locales {
		for _, typ := range types {
			for _, style := range styles {
				fm := list.NewFormatter(unicodeversion.Default(), l, typ, style)
				for _, in := range inputs {
					want := fm.Format(nil, in)
					var got []list.Part
					err := fm.FormatPartsTo(nil, in, 100, func(index int, lit wtf8.String) {
						if index >= 0 {
							got = append(got, list.Part{
								Type:  "element",
								Value: in[index],
								Index: index,
							})
						} else {
							got = append(got, list.Part{
								Type:  "literal",
								Value: lit,
								Index: -1,
							})
						}
					})
					if err != nil {
						t.Errorf("%s/%s/%s (%q): FormatPartsTo error = %v", l, typ, style, in, err)
						continue
					}
					if !slices.Equal(got, want) {
						t.Errorf("%s/%s/%s (%q): FormatPartsTo = %+v, want %+v", l, typ, style, in, got, want)
					}
				}
			}
		}
	}

	fm := list.NewFormatter(unicodeversion.Default(), "en-US", "conjunction", "long")
	in := []wtf8.String{"a", "b", "c", "d"}
	if err := fm.FormatPartsTo(nil, in, 7, func(int, wtf8.String) {}); err != nil {
		t.Errorf("FormatPartsTo(maxParts=7) error = %v", err)
	}
	if err := fm.FormatPartsTo(nil, in, 6, func(int, wtf8.String) {}); !errors.Is(err, list.ErrTooManyParts) {
		t.Errorf("FormatPartsTo(maxParts=6) error = %v, want %v", err, list.ErrTooManyParts)
	}

	var polled bool
	large := make([]wtf8.String, 10000)
	if err := fm.FormatPartsTo(poll.Func(func() { polled = true }), large, 1<<20, func(int, wtf8.String) {}); err != nil {
		t.Errorf("FormatPartsTo large list error = %v", err)
	}
	if !polled {
		t.Error("FormatPartsTo on 10000 elements did not poll")
	}
}

func BenchmarkListFormat(b *testing.B) {
	b.Run("English", func(b *testing.B) {
		fm := list.NewFormatter(unicodeversion.Default(), "en-US", "conjunction", "long")
		in := []wtf8.String{"apples", "bananas", "cherries", "dates", "elderberries"}
		b.ReportAllocs()
		for b.Loop() {
			_ = fm.Format(nil, in)
		}
	})
	b.Run("SpanishLongElement", func(b *testing.B) {
		fm := list.NewFormatter(unicodeversion.Default(), "es-ES", "conjunction", "long")
		longItem := wtf8.String("I" + strings.Repeat("abcdefghij", 100))
		in := []wtf8.String{"uno", "dos", longItem}
		b.ReportAllocs()
		for b.Loop() {
			_ = fm.Format(nil, in)
		}
	})
	b.Run("LargeList", func(b *testing.B) {
		fm := list.NewFormatter(unicodeversion.Default(), "en-US", "conjunction", "long")
		in := make([]wtf8.String, 100)
		for i := range in {
			in[i] = "item"
		}
		b.ReportAllocs()
		for b.Loop() {
			_ = fm.Format(nil, in)
		}
	})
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

func TestFormatResidualWorkPolls(t *testing.T) {
	fm := list.NewFormatter(unicodeversion.Default(), "en", "conjunction", "long")
	items := make([]wtf8.String, 500)
	for i := range items {
		items[i] = "a"
	}

	cases := []struct {
		name string
		run  func(p poll.Poller)
	}{
		{
			name: "Format",
			run: func(p poll.Poller) {
				_ = fm.Format(p, items)
			},
		},
		{
			name: "FormatTo",
			run: func(p poll.Poller) {
				var dst wtf8.LimitedBuilder
				dst.Limit = 1 << 20
				if err := fm.FormatTo(p, &dst, items, 2000); err != nil {
					t.Errorf("FormatTo: %v", err)
				}
			},
		},
		{
			name: "FormatPartsTo",
			run: func(p poll.Poller) {
				if err := fm.FormatPartsTo(p, items, 2000, func(int, wtf8.String) {}); err != nil {
					t.Errorf("FormatPartsTo: %v", err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p residualPoller
			tc.run(&p)
			if p.polls != 0 {
				t.Errorf("single 500-item %s polled %d times, want 0", tc.name, p.polls)
			}
			if p.debt == 0 {
				t.Errorf("single 500-item %s charged no residual work", tc.name)
			}
			for range 32 {
				tc.run(&p)
				if p.polls > 0 {
					break
				}
			}
			if p.polls == 0 {
				t.Errorf("repeated 500-item %s calls did not accumulate residual work to trigger Poll", tc.name)
			}
		})
	}
}
