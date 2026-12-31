// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package locale_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

func TestFromHost(t *testing.T) {
	for _, tc := range []struct {
		host string
		want string
		ok   bool
	}{
		{
			host: "ja_JP.UTF-8",
			want: "ja-JP",
			ok:   true,
		},
		{
			host: "de_DE@euro",
			want: "de-DE",
			ok:   true,
		},
		{
			host: "sr_RS@latin",
			want: "sr-Latn-RS",
			ok:   true,
		},
		{
			host: "sr_RS.UTF-8@cyrillic",
			want: "sr-Cyrl-RS",
			ok:   true,
		},
		{
			host: "uz_UZ@cyrillic",
			want: "uz-Cyrl-UZ",
			ok:   true,
		},
		{
			host: "be_BY@latin",
			want: "be",
			ok:   true,
		},
		{
			// An explicit script subtag takes precedence over a conflicting POSIX modifier.
			host: "sr_Cyrl_RS@latin",
			want: "sr-Cyrl-RS",
			ok:   true,
		},
		{
			host: "ja-JP,en-US",
			want: "ja-JP",
			ok:   true,
		},
		{
			host: ", sr_RS.UTF-8@latin , en-US",
			want: "sr-Latn-RS",
			ok:   true,
		},
		{
			host: ":de_DE.UTF-8:en_US.UTF-8",
			want: "de-DE",
			ok:   true,
		},
		{
			// An alias, and a region without data of its own.
			host: "iw_AQ",
			want: "he",
			ok:   true,
		},
		{
			host: "C.UTF-8",
		},
		{
			host: "POSIX",
		},
		{
			host: "",
		},
		{
			// A language without data.
			host: "tlh",
		},
	} {
		got, ok := locale.FromHost(tc.host)
		if got != tc.want || ok != tc.ok {
			t.Errorf("FromHost(%q): got %q, %t; want %q, %t", tc.host, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCollationParent(t *testing.T) {
	for _, tc := range []struct {
		in   locale.CLDR
		want locale.CLDR
	}{
		{
			// A script that is not the likely one inherits from its language.
			in:   "zh-Hant",
			want: "zh",
		},
		{
			in:   "nb",
			want: "no",
		},
		{
			in:   "nn",
			want: "no",
		},
		{
			in:   "hi-Latn",
			want: "hi",
		},
		{
			in:   "yue",
			want: "zh-Hant",
		},
		{
			in:   "de-AT",
			want: "de",
		},
	} {
		if got, _ := locale.CollationParent(tc.in); got != tc.want {
			t.Errorf("CollationParent(%q): got %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBestFitVariantPrefix(t *testing.T) {
	m := locale.NewMatcher([]string{"en", "be-tarask"})
	got, _ := m.Match(nil, []string{"be-tarask-unifon"}, "en", true)
	if got != "be-tarask" {
		t.Errorf("matched %q, want be-tarask", got)
	}
}

func TestBestFitImplicitSubtags(t *testing.T) {
	m := locale.NewMatcher([]string{"zh-Hans", "zh-CN"})
	got, _ := m.Match(nil, []string{"zh"}, "en", true)
	if got != "zh-CN" {
		t.Errorf("matched %q, want zh-CN", got)
	}
}

func TestBestFitRegionAmongRelatedLanguages(t *testing.T) {
	m := locale.NewMatcher([]string{"no", "nb-SJ"})
	got, _ := m.Match(nil, []string{"da-SJ"}, "en", true)
	if got != "nb-SJ" {
		t.Errorf("matched %q, want nb-SJ", got)
	}
}

func TestBestFitLookupFallback(t *testing.T) {
	for _, tc := range []struct {
		name      string
		available []string
		requested []string
		want      string
	}{
		{
			name:      "script beyond the threshold",
			available: []string{"en", "ha"},
			requested: []string{"ha-Arab"},
			want:      "ha",
		},
		{
			name:      "undetermined language with an unknown script",
			available: []string{"en", "und"},
			requested: []string{"und-Zzzz"},
			want:      "und",
		},
		{
			name:      "later close match",
			available: []string{"en", "ha", "fr"},
			requested: []string{"ha-Arab", "fr"},
			want:      "fr",
		},
	} {
		m := locale.NewMatcher(tc.available)
		got, _ := m.Match(nil, tc.requested, "en", true)
		if got != tc.want {
			t.Errorf("%s: matched %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestMatchResidualWorkPolls(t *testing.T) {
	requested := make([]string, 200)
	for i := range requested {
		requested[i] = "zz-ZZ"
	}

	cases := []struct {
		name string
		run  func(p poll.Poller)
	}{
		{
			name: "SupportedLocales",
			run: func(p poll.Poller) {
				_ = locale.SupportedLocales(p, requested, false)
			},
		},
		{
			name: "Match",
			run: func(p poll.Poller) {
				m := locale.NewMatcher([]string{"en"})
				_, _ = m.Match(p, requested, "en", false)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p residualPoller
			tc.run(&p)
			if p.polls != 0 {
				t.Errorf("single 200-item %s polled %d times, want 0", tc.name, p.polls)
			}
			if p.debt == 0 {
				t.Errorf("single 200-item %s charged no residual work", tc.name)
			}
			for range 16 {
				tc.run(&p)
				if p.polls > 0 {
					break
				}
			}
			if p.polls == 0 {
				t.Errorf("repeated 200-item %s calls did not accumulate residual work to trigger Poll", tc.name)
			}
		})
	}
}

func TestSupportedLocalesAllocPolling(t *testing.T) {
	t.Parallel()

	n := poll.AllocLimit[string]() + 2
	requested := make([]string, n)
	for i := range requested {
		requested[i] = "en"
	}

	t.Run("Charged", func(t *testing.T) {
		var p canonicalAllocPoller
		got := locale.SupportedLocales(&p, requested, false)
		if len(got) != n {
			t.Errorf("len(got) = %d, want %d", len(got), n)
		}
		if p.polls == 0 {
			t.Errorf("polls = 0, want > 0 (charged=%d)", p.charged)
		}
		if p.charged == 0 {
			t.Error("charged = 0, want > 0")
		}
	})

	t.Run("Interrupt", func(t *testing.T) {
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
			_ = locale.SupportedLocales(&p, requested, false)
		}()
		if !stopped {
			t.Error("SupportedLocales did not interrupt under a 1-poll budget")
		}
	})
}

func TestAvailableLocalesClosure(t *testing.T) {
	for _, want := range []string{"bal", "bal-PK", "ku-IQ", "suz", "suz-NP"} {
		if !locale.IsAvailable(want) {
			t.Errorf("IsAvailable(%q) = false, want true", want)
		}
	}
	for i := range cldr.AvailableLocales.Len() {
		name := cldr.AvailableLocales.At(i)
		// Every non-empty prefix must be available.
		for p := name; ; {
			pos := strings.LastIndexByte(p, '-')
			if pos < 0 {
				break
			}
			if pos >= 2 && p[pos-2] == '-' {
				pos -= 2
			}
			p = p[:pos]
			if !locale.IsAvailable(p) {
				t.Errorf("prefix %q of available locale %q is not available", p, name)
			}
		}
		// Every lang-script-region must have lang-region available.
		tag, ok := locale.Parse(nil, name)
		if ok && tag.Script != "" && tag.Region != "" && len(tag.Variants) == 0 {
			short := tag.Language + "-" + tag.Region
			if !locale.IsAvailable(short) {
				t.Errorf("language-region %q of available locale %q is not available", short, name)
			}
		}
	}
}
