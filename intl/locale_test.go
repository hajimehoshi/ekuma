// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl_test

import (
	"context"
	"runtime"
	"testing"

	"github.com/hajimehoshi/ekuma"
)

func evalLocale(t *testing.T, r *ekuma.Realm, source string) string {
	t.Helper()
	s, err := r.ParseScript(t.Context(), "locale.js", source)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Evaluate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v.String()
}

func TestSetLocale(t *testing.T) {
	var vm ekuma.VM
	if err := vm.SetLocale("de-de"); err != nil {
		t.Fatal(err)
	}
	r := vm.InitialRealm()
	if got := evalLocale(t, r, `new Intl.NumberFormat().resolvedOptions().locale`); got != "de-DE" {
		t.Errorf("canonical locale: got %q, want de-DE", got)
	}
	if got := evalLocale(t, r, `(1234.5).toLocaleString()`); got != "1.234,5" {
		t.Errorf("default formatting: got %q, want 1.234,5", got)
	}
	if got := evalLocale(t, r, `new Intl.NumberFormat("en-US").format(1234.5)`); got != "1,234.5" {
		t.Errorf("explicit locale: got %q, want 1,234.5", got)
	}
	if got := evalLocale(t, r, `new Intl.NumberFormat("tlh").resolvedOptions().locale`); got != "de-DE" {
		t.Errorf("unmatched request: got %q, want de-DE", got)
	}
	if err := vm.SetLocale("not_a_locale"); err == nil {
		t.Error("SetLocale accepted a malformed locale")
	}
	if got := evalLocale(t, r, `new Intl.NumberFormat().resolvedOptions().locale`); got != "de-DE" {
		t.Errorf("locale after failed setter: got %q, want de-DE", got)
	}
}

func TestLocaleMatching(t *testing.T) {
	var vm ekuma.VM
	if err := vm.SetLocale("ja"); err != nil {
		t.Fatal(err)
	}
	r := vm.InitialRealm()
	for _, tc := range []struct {
		matcher string
		want    string
	}{
		{
			matcher: "undefined",
			want:    "fr-HT-u-nu-arab|ht-u-nu-arab",
		},
		{
			matcher: "'best fit'",
			want:    "fr-HT-u-nu-arab|ht-u-nu-arab",
		},
		{
			matcher: "'lookup'",
			want:    "ja|",
		},
	} {
		got := evalLocale(t, r, `{
			const options = {localeMatcher: `+tc.matcher+`};
			const requests = ["ht-Cyrl-u-nu-thai", "HT-u-nu-arab"];
			const locale = new Intl.NumberFormat(requests, options).resolvedOptions().locale;
			locale + "|" + Intl.NumberFormat.supportedLocalesOf(requests, options).join();
		}`)
		if got != tc.want {
			t.Errorf("localeMatcher %s: got %q, want %q", tc.matcher, got, tc.want)
		}
	}
}

func TestBestFitUndWithRegion(t *testing.T) {
	var vm ekuma.VM
	if err := vm.SetLocale("ja"); err != nil {
		t.Fatal(err)
	}
	got := evalLocale(t, vm.InitialRealm(), `
		const tag = new Intl.NumberFormat("und-US", {localeMatcher: "best fit"}).resolvedOptions().locale;
		new Intl.Locale(tag).language
	`)
	if got != "en" {
		t.Errorf("resolved language: got %q, want en", got)
	}
}

func TestBestFitAfterUnmatchedRequests(t *testing.T) {
	var vm ekuma.VM
	if err := vm.SetLocale("ja"); err != nil {
		t.Fatal(err)
	}
	got := evalLocale(t, vm.InitialRealm(), `
		const requests = Array.from({length: 12}, (_, i) => "qaa-x-" + i);
		requests.push("fr");
		new Intl.NumberFormat(requests, {localeMatcher: "best fit"}).resolvedOptions().locale
	`)
	if got != "fr" {
		t.Errorf("resolved locale: got %q, want fr", got)
	}
}

func TestBestFitPrefersRequestedLanguage(t *testing.T) {
	var vm ekuma.VM
	got := evalLocale(t, vm.InitialRealm(), `
		new Intl.NumberFormat(["co-u-nu-arab", "de-Latn-AT-u-nu-thai"]).resolvedOptions().locale
	`)
	if got != "de-AT-u-nu-thai" {
		t.Errorf("resolved locale: got %q, want de-AT-u-nu-thai", got)
	}
}

func TestSetLocaleChanges(t *testing.T) {
	var vm, other ekuma.VM
	if err := vm.SetLocale("en-US"); err != nil {
		t.Fatal(err)
	}
	if err := other.SetLocale("fr"); err != nil {
		t.Fatal(err)
	}
	realms := []*ekuma.Realm{vm.InitialRealm(), vm.NewRealm()}
	for _, r := range realms {
		evalLocale(t, r, `globalThis.oldFormat = new Intl.NumberFormat(); "ä".localeCompare("z")`)
	}
	if err := vm.SetLocale("sv"); err != nil {
		t.Fatal(err)
	}
	realms = append(realms, vm.NewRealm())
	for i, r := range realms {
		if got := evalLocale(t, r, `String("ä".localeCompare("z") > 0)`); got != "true" {
			t.Errorf("realm %d: cached collation: got %q, want true", i, got)
		}
		if got := evalLocale(t, r, `new Intl.NumberFormat().resolvedOptions().locale`); got != "sv" {
			t.Errorf("realm %d: new formatter: got %q, want sv", i, got)
		}
		if i < 2 {
			if got := evalLocale(t, r, `oldFormat.resolvedOptions().locale`); got != "en-US" {
				t.Errorf("realm %d: existing formatter: got %q, want en-US", i, got)
			}
		}
	}
	if got := evalLocale(t, other.InitialRealm(), `new Intl.NumberFormat().resolvedOptions().locale`); got != "fr" {
		t.Errorf("other VM: got %q, want fr", got)
	}
	if err := vm.SetLocale("tr"); err != nil {
		t.Fatal(err)
	}
	if got := evalLocale(t, realms[0], `"i".toLocaleUpperCase()`); got != "İ" {
		t.Errorf("locale-sensitive case: got %q, want İ", got)
	}
}

func TestSetLocaleHostFallback(t *testing.T) {
	var vm, host ekuma.VM
	want := evalLocale(t, host.InitialRealm(), `new Intl.NumberFormat().resolvedOptions().locale`)
	override := "ja"
	if want == override {
		override = "de"
	}
	for _, tag := range []string{"", "tlh"} {
		if err := vm.SetLocale(override); err != nil {
			t.Fatal(err)
		}
		if err := vm.SetLocale(tag); err != nil {
			t.Fatal(err)
		}
		if got := evalLocale(t, vm.InitialRealm(), `new Intl.NumberFormat().resolvedOptions().locale`); got != want {
			t.Errorf("SetLocale(%q): got %q, want host locale %q", tag, got, want)
		}
	}
}

func TestLocaleRGOverrideWorldFallback(t *testing.T) {
	var vm ekuma.VM
	got := evalLocale(t, vm.InitialRealm(), `
		[
			new Intl.Locale("th-TH-u-rg-uszzzz").getCalendars().join(","),
			new Intl.Locale("en-US-u-rg-ugzzzz").getWeekInfo().firstDay + ":" + new Intl.Locale("en-US-u-rg-ugzzzz").getWeekInfo().weekend.join(","),
			new Intl.Locale("en-US-u-rg-aqzzzz").getWeekInfo().firstDay + ":" + new Intl.Locale("en-US-u-rg-aqzzzz").getWeekInfo().weekend.join(","),
			new Intl.Locale("en-US-u-rg-aqzzzz").getHourCycles().join(","),
			new Intl.PluralRules("en", { notation: "scientific", maximumFractionDigits: 0 }).select(0.9),
			new Intl.PluralRules("en", { notation: "scientific", maximumFractionDigits: 0 }).selectRange(0.9, 1.0),
			new Intl.PluralRules("en", { notation: "compact", minimumFractionDigits: 4 }).select(1000),
		].join("|")
	`)
	if want := "gregory|1:7|1:6,7|h23|other|other|other"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLocaleSubdivisionAndLikelySubtags(t *testing.T) {
	var vm ekuma.VM
	got := evalLocale(t, vm.InitialRealm(), `
		[
			// #27: reject invalid subdivision suffixes; canonicalize UN M.49 and legacy region aliases.
			new Intl.Locale("en-GB-u-rg-usd-abc").getWeekInfo().firstDay,
			new Intl.Locale("en-GB-u-rg-us12345").getWeekInfo().firstDay,
			new Intl.Locale("en-u-sd-jp13456").getCalendars().join(","),
			new Intl.Locale("en-GB-u-rg-840zzzz").getWeekInfo().firstDay,
			new Intl.Locale("en-u-sd-764zzzz").getCalendars().join(","),
			new Intl.Locale("en-US-u-rg-ukzzzz").getWeekInfo().firstDay,
			new Intl.Locale("en-US-u-rg-cn71").toString(),
			// #28: Zzzz / ZZ placeholders in maximize and minimize (getTextInfo keeps Zzzz as unknown).
			new Intl.Locale("und-Zzzz-ZZ").maximize().toString(),
			new Intl.Locale("en-Zzzz").maximize().toString(),
			new Intl.Locale("en-ZZ").maximize().toString(),
			new Intl.Locale("ja-Zzzz").minimize().toString(),
			String(new Intl.Locale("ar-Zzzz").getTextInfo().direction),
			String(new Intl.Locale("en-Zzzz").getTextInfo().direction),
			new Intl.Locale("xyz-Zzzz-ZZ").maximize().toString(),
		].join("|")
	`)
	if want := "1|1|gregory|7|buddhist,gregory|1|en-US-u-rg-twzzzz|en-Latn-US|en-Latn-US|en-Latn-US|ja|undefined|undefined|xyz-Zzzz-ZZ"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDurationFormatTwoDigitHours(t *testing.T) {
	var vm ekuma.VM
	got := evalLocale(t, vm.InitialRealm(), `
		[
			// #25: TwoDigitHours locales only promote hours to "2-digit" when style is "numeric".
			new Intl.DurationFormat("lt").format({ hours: 1, minutes: 2, seconds: 3 }),
			new Intl.DurationFormat("lt", { style: "long" }).resolvedOptions().hours,
			new Intl.DurationFormat("lt", { hours: "long", minutes: "long" }).resolvedOptions().hours,
			new Intl.DurationFormat("lt", { style: "digital" }).resolvedOptions().hours,
			new Intl.DurationFormat("be", { style: "long" }).resolvedOptions().hours,
			new Intl.DurationFormat("af", { style: "long" }).resolvedOptions().hours,
			new Intl.DurationFormat("mn", { style: "long" }).resolvedOptions().hours,
		].join("|")
	`)
	if want := "1 val. 2 min. 3 sek.|long|long|2-digit|long|long|long"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPluralRulesSelectRangeLargeExponent(t *testing.T) {
	var vm ekuma.VM
	r := vm.InitialRealm()
	got := evalLocale(t, r, `
		const cases = [];
		for (const locale of ["fr", "es"]) {
			const sci = new Intl.PluralRules(locale, { notation: "scientific" });
			const eng = new Intl.PluralRules(locale, { notation: "engineering" });
			const std = new Intl.PluralRules(locale);
			cases.push(
				sci.selectRange(1e6, 1e7),
				sci.selectRange(1e20, 1e21),
				sci.selectRange(1e25, 1e26),
				sci.selectRange(1e25, 1e25),
				sci.selectRange(-1e25, 1e25),
				sci.selectRange(10n ** 500n, 10n ** 501n),
				sci.selectRange(10n ** 500n, 10n ** 500n),
				sci.selectRange(-(10n ** 500n), 10n ** 500n),
				sci.selectRange(1e25, Infinity),
				sci.selectRange(Infinity, Infinity),
				eng.selectRange(1e21, 1e24),
				eng.selectRange(1e21, 1e22),
				eng.selectRange(1e24, 1e24),
				eng.selectRange(-1e24, 1e24),
				eng.selectRange(10n ** 501n, 10n ** 504n),
				eng.selectRange(10n ** 501n, 10n ** 501n),
				std.selectRange(-1, 1),
				std.selectRange(-0, 0),
			);
		}
		cases.join("|")
	`)
	wantFr := "other|other|other|many|many|other|many|many|other|other|other|other|many|many|other|many|one|one"
	wantEs := "other|other|other|many|many|other|many|many|other|other|other|other|many|many|other|many|one|other"
	if want := wantFr + "|" + wantEs; got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}

	// Verify O(1) allocations for large exponents in selectRange.
	s, err := r.ParseScript(t.Context(), "plural_alloc.js", `
		globalThis.__sciFR = new Intl.PluralRules("fr", { notation: "scientific" });
		globalThis.__engFR = new Intl.PluralRules("fr", { notation: "engineering" });
	`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Evaluate(context.Background()); err != nil {
		t.Fatal(err)
	}
	const runs = 500
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{name: "scientific", src: `{ let r; for (let i = 0; i < 500; i++) r = __sciFR.selectRange(1e300, 1e301); r }`, want: "other"},
		{name: "engineering", src: `{ let r; for (let i = 0; i < 500; i++) r = __engFR.selectRange(1e300, 1e303); r }`, want: "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script, err := r.ParseScript(t.Context(), tc.name+".js", tc.src)
			if err != nil {
				t.Fatal(err)
			}
			// Warm up once before measuring.
			v, err := script.Evaluate(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got := v.String(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			v, err = script.Evaluate(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got := v.String(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			runtime.ReadMemStats(&after)
			bytesPerOp := (after.TotalAlloc - before.TotalAlloc) / runs
			if bytesPerOp > 4096 {
				t.Errorf("allocated %d bytes/op, want <= 4096", bytesPerOp)
			}
		})
	}
}

func TestPluralRulesZeroRounded(t *testing.T) {
	var vm ekuma.VM
	r := vm.InitialRealm()
	got := evalLocale(t, r, `
		const out = [];
		const cases = [
			{
				notation: "scientific",
				vals: [0, -0, 10, 100, 0.1, -0.1],
				ranges: [[0, 10], [10, 100], [0.1, 10], [-10, 10]],
			},
			{
				notation: "engineering",
				vals: [0, -0, 1000, 1e6, 0.001, -0.001],
				ranges: [[0, 1000], [1000, 1e6], [0.001, 1000], [-1000, 1000]],
			},
			{
				notation: "compact",
				vals: [0, -0, 1000, 1e6, 0.1, -1000],
				ranges: [[0, 1000], [1000, 1e6], [0.1, 1000], [-1000, 1000]],
			},
		];
		for (const { notation, vals, ranges } of cases) {
			const ruInt = new Intl.PluralRules("ru", {
				notation,
				roundingIncrement: 5,
				roundingMode: "trunc",
				minimumFractionDigits: 0,
				maximumFractionDigits: 0,
			});
			for (const v of vals) {
				out.push(ruInt.select(v));
			}

			const ruFrac = new Intl.PluralRules("ru", {
				notation,
				roundingIncrement: 500,
				roundingMode: "trunc",
				minimumFractionDigits: 2,
				maximumFractionDigits: 2,
			});
			for (const v of vals) {
				out.push(ruFrac.select(v));
			}

			// In Latvian (lv), 0 is "zero" and SelectRange("zero", "zero") is "other",
			// so equal formatted zeros must return "zero" via ResolvePluralRange step 8.
			const lvInt = new Intl.PluralRules("lv", {
				notation,
				roundingIncrement: 5,
				roundingMode: "trunc",
				minimumFractionDigits: 0,
				maximumFractionDigits: 0,
			});
			for (const [a, b] of ranges) {
				out.push(lvInt.selectRange(a, b));
			}
		}
		out.join("|")
	`)
	wantOne := "many|many|many|many|many|many|" +
		"other|other|other|other|other|other|" +
		"zero|zero|zero|zero"
	want := wantOne + "|" + wantOne + "|" + wantOne
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
