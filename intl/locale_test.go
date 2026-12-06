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
				sci.selectRange(1e300, 1e301),
				sci.selectRange(1e300, 1e300),
				sci.selectRange(-1e300, 1e300),
				sci.selectRange(1e25, Infinity),
				sci.selectRange(Infinity, Infinity),
				eng.selectRange(1e21, 1e24),
				eng.selectRange(1e21, 1e22),
				eng.selectRange(1e24, 1e24),
				eng.selectRange(-1e24, 1e24),
				eng.selectRange(1e300, 1e303),
				eng.selectRange(1e300, 1e300),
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

func TestIntlECMA402Regressions(t *testing.T) {
	t.Run("ComputeExponentNegativeDirectionalRounding", func(t *testing.T) {
		var vm ekuma.VM
		got := evalLocale(t, vm.InitialRealm(), `
			const nf = (notation, roundingMode, x) =>
				new Intl.NumberFormat("en", { notation, roundingMode, maximumFractionDigits: 0 }).format(x);
			const pr = (locale, notation, roundingMode, x) =>
				new Intl.PluralRules(locale, { notation, roundingMode, maximumFractionDigits: 0 }).select(x);
			JSON.stringify({
				compact: [
					nf("compact", "ceil", -999.9),
					nf("compact", "floor", -999.9),
					nf("compact", "halfCeil", -999.5),
					nf("compact", "halfFloor", -999.5),
				],
				scientific: [
					nf("scientific", "ceil", -9.99),
					nf("scientific", "floor", -9.99),
					nf("scientific", "halfCeil", -9.5),
					nf("scientific", "halfFloor", -9.5),
				],
				engineering: [
					nf("engineering", "ceil", -999.9),
					nf("engineering", "floor", -999.9),
					nf("engineering", "halfCeil", -999.5),
					nf("engineering", "halfFloor", -999.5),
				],
				plural: [
					pr("fr", "compact", "ceil", -999999.9),
					pr("fr", "compact", "floor", -999999.9),
					pr("fr", "compact", "halfCeil", -999500),
					pr("fr", "compact", "halfFloor", -999500),
					pr("en", "scientific", "ceil", -0.99),
					pr("en", "scientific", "floor", -0.99),
					pr("en", "scientific", "halfCeil", -0.95),
					pr("en", "scientific", "halfFloor", -0.95),
					pr("en", "engineering", "ceil", -0.9999),
					pr("en", "engineering", "floor", -0.9999),
					pr("en", "engineering", "halfCeil", -0.9995),
					pr("en", "engineering", "halfFloor", -0.9995),
				],
			});
		`)
		want := `{"compact":["-999","-1K","-999","-1K"],"scientific":["-9E0","-1E1","-9E0","-1E1"],"engineering":["-999E0","-1E3","-999E0","-1E3"],"plural":["other","many","other","many","other","one","other","one","other","one","other","one"]}`
		if got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})

	t.Run("PluralRulesToNumber", func(t *testing.T) {
		var vm ekuma.VM
		got := evalLocale(t, vm.InitialRealm(), `
			const pr = new Intl.PluralRules("en", { maximumFractionDigits: 20 });
			const errOf = (fn) => {
				try {
					fn();
					return "no-error";
				} catch (e) {
					return e.name;
				}
			};
			JSON.stringify({
				selectBigInt: errOf(() => pr.select(1n)),
				selectRangeBigIntStart: errOf(() => pr.selectRange(1n, 2)),
				selectRangeBigIntEnd: errOf(() => pr.selectRange(1, 2n)),
				selectRangeBigIntBoth: errOf(() => pr.selectRange(1n, 2n)),
				selectHighPrec: pr.select("1.00000000000000000001"),
				selectRangeHighPrec: pr.selectRange("1.00000000000000000001", "1.00000000000000000002"),
			});
		`)
		want := `{"selectBigInt":"TypeError","selectRangeBigIntStart":"TypeError","selectRangeBigIntEnd":"TypeError","selectRangeBigIntBoth":"TypeError","selectHighPrec":"one","selectRangeHighPrec":"one"}`
		if got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})

	t.Run("CollatorTailoringDefaults", func(t *testing.T) {
		var vm ekuma.VM
		got := evalLocale(t, vm.InitialRealm(), `
			const sign = (n) => n < 0 ? -1 : n > 0 ? 1 : 0;
			const inspect = (locale, opts) => {
				const c = new Intl.Collator(locale, opts);
				const r = c.resolvedOptions();
				return {
					locale: r.locale,
					usage: r.usage,
					collation: r.collation,
					caseFirst: r.caseFirst,
					ignorePunctuation: r.ignorePunctuation,
					punctCmp: sign(c.compare("a-b", "ab")),
					caseCmp: sign(c.compare("a", "A")),
				};
			};
			const readOrder = [];
			const optsProxy = new Proxy({}, {
				get(_, prop) {
					readOrder.push(String(prop));
					return undefined;
				},
			});
			new Intl.Collator("da-u-co-emoji", optsProxy);
			JSON.stringify({
				thDefault: inspect("th"),
				thEmojiTag: inspect("th-u-co-emoji"),
				thEmojiOpt: inspect("th", { collation: "emoji" }),
				thSearch: inspect("th-u-co-emoji", { usage: "search" }),
				daDefault: inspect("da"),
				daEmojiTag: inspect("da-u-co-emoji"),
				daEorTag: inspect("da-u-co-eor"),
				daEmojiOpt: inspect("da", { collation: "emoji" }),
				daSearch: inspect("da-u-co-emoji", { usage: "search" }),
				canonicalOrder: new Intl.Collator("da-u-kn-true-kf-upper-co-emoji").resolvedOptions().locale,
				readOrder,
			});
		`)
		want := `{"thDefault":{"locale":"th","usage":"sort","collation":"default","caseFirst":"false","ignorePunctuation":true,"punctCmp":0,"caseCmp":-1},"thEmojiTag":{"locale":"th-u-co-emoji","usage":"sort","collation":"emoji","caseFirst":"false","ignorePunctuation":false,"punctCmp":-1,"caseCmp":-1},"thEmojiOpt":{"locale":"th","usage":"sort","collation":"emoji","caseFirst":"false","ignorePunctuation":false,"punctCmp":-1,"caseCmp":-1},"thSearch":{"locale":"th","usage":"search","collation":"default","caseFirst":"false","ignorePunctuation":false,"punctCmp":-1,"caseCmp":-1},"daDefault":{"locale":"da","usage":"sort","collation":"default","caseFirst":"upper","ignorePunctuation":false,"punctCmp":-1,"caseCmp":1},"daEmojiTag":{"locale":"da-u-co-emoji","usage":"sort","collation":"emoji","caseFirst":"false","ignorePunctuation":false,"punctCmp":-1,"caseCmp":-1},"daEorTag":{"locale":"da-u-co-eor","usage":"sort","collation":"eor","caseFirst":"false","ignorePunctuation":false,"punctCmp":-1,"caseCmp":-1},"daEmojiOpt":{"locale":"da","usage":"sort","collation":"emoji","caseFirst":"false","ignorePunctuation":false,"punctCmp":-1,"caseCmp":-1},"daSearch":{"locale":"da","usage":"search","collation":"default","caseFirst":"false","ignorePunctuation":false,"punctCmp":-1,"caseCmp":-1},"canonicalOrder":"da-u-co-emoji-kf-upper-kn","readOrder":["usage","localeMatcher","collation","numeric","caseFirst","sensitivity","ignorePunctuation"]}`
		if got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})

	t.Run("ZeroOffsetTimeZoneNames", func(t *testing.T) {
		var vm ekuma.VM
		got := evalLocale(t, vm.InitialRealm(), `
			const styles = ["short", "long", "shortOffset", "longOffset", "shortGeneric", "longGeneric"];
			const fmt = (loc, tz) => {
				const out = {};
				for (const s of styles) {
					out[s] = new Intl.DateTimeFormat(loc, { timeZone: tz, timeZoneName: s }).format(0);
				}
				return out;
			};
			JSON.stringify({
				enPlus: fmt("en-US", "+00:00"),
				enMinus: fmt("en-US", "-00:00"),
				jaPlus: fmt("ja-JP", "+00:00"),
				jaMinus: fmt("ja-JP", "-00:00"),
				enOffset: fmt("en-US", "+05:30"),
			});
		`)
		want := `{"enPlus":{"short":"1/1/1970, GMT","long":"1/1/1970, Greenwich Mean Time","shortOffset":"1/1/1970, GMT+0","longOffset":"1/1/1970, GMT+00:00","shortGeneric":"1/1/1970, GMT","longGeneric":"1/1/1970, Greenwich Mean Time"},"enMinus":{"short":"1/1/1970, GMT","long":"1/1/1970, Greenwich Mean Time","shortOffset":"1/1/1970, GMT+0","longOffset":"1/1/1970, GMT+00:00","shortGeneric":"1/1/1970, GMT","longGeneric":"1/1/1970, Greenwich Mean Time"},"jaPlus":{"short":"1970/1/1 GMT+0","long":"1970/1/1 グリニッジ標準時","shortOffset":"1970/1/1 GMT+0","longOffset":"1970/1/1 GMT+00:00","shortGeneric":"1970/1/1 GMT+0","longGeneric":"1970/1/1 グリニッジ標準時"},"jaMinus":{"short":"1970/1/1 GMT+0","long":"1970/1/1 グリニッジ標準時","shortOffset":"1970/1/1 GMT+0","longOffset":"1970/1/1 GMT+00:00","shortGeneric":"1970/1/1 GMT+0","longGeneric":"1970/1/1 グリニッジ標準時"},"enOffset":{"short":"1/1/1970, GMT+5:30","long":"1/1/1970, GMT+05:30","shortOffset":"1/1/1970, GMT+5:30","longOffset":"1/1/1970, GMT+05:30","shortGeneric":"1/1/1970, GMT+5:30","longGeneric":"1/1/1970, GMT+05:30"}}`
		if got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})

	t.Run("JapanesePreMeijiYear", func(t *testing.T) {
		var vm ekuma.VM
		got := evalLocale(t, vm.InitialRealm(), `
			const dtf = new Intl.DateTimeFormat("ja-JP-u-ca-japanese", { timeZone: "UTC", dateStyle: "long" });
			const yearPart = (d) => dtf.formatToParts(d).find((p) => p.type === "year").value;
			const ce1 = new Date("0001-06-15T00:00:00Z");
			const bce1 = new Date("0000-06-15T00:00:00Z");
			const reiwa1 = new Date("2019-06-15T00:00:00Z");
			JSON.stringify({
				ce1: dtf.format(ce1),
				ce1Year: yearPart(ce1),
				bce1: dtf.format(bce1),
				bce1Year: yearPart(bce1),
				reiwa1: dtf.format(reiwa1),
				reiwa1Year: yearPart(reiwa1),
			});
		`)
		want := `{"ce1":"西暦1年6月15日","ce1Year":"1","bce1":"紀元前1年6月15日","bce1Year":"1","reiwa1":"令和元年6月15日","reiwa1Year":"元"}`
		if got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})

	t.Run("NumberFormatCompactAutoGroupingAndUnitBidiParts", func(t *testing.T) {
		var vm ekuma.VM
		got := evalLocale(t, vm.InitialRealm(), `
			const compactAuto = new Intl.NumberFormat("en-US", {
				notation: "compact",
				style: "unit",
				unit: "byte",
				unitDisplay: "narrow",
				useGrouping: "auto",
			}).format(-9007199254740991);
			const faParts = new Intl.NumberFormat("fa-IR-u-nu-arabext", {
				style: "unit",
				unit: "kilometer-per-hour",
				unitDisplay: "narrow",
				signDisplay: "exceptZero",
			}).formatToParts(0.004);
			const heParts = new Intl.NumberFormat("he-IL", {
				style: "unit",
				unit: "byte",
				unitDisplay: "narrow",
				signDisplay: "always",
			}).formatToParts(-0.001);
			const arKwdParts = new Intl.NumberFormat("ar-EG-u-nu-arab", {
				style: "currency",
				currency: "KWD",
				currencyDisplay: "symbol",
				notation: "compact",
				signDisplay: "never",
			}).formatToParts(-1234.5);
			JSON.stringify({
				compactAuto,
				faTail: faParts.slice(-2),
				heHead: heParts.slice(0, 2),
				arKwdTail: arKwdParts.slice(-2),
			});
		`)
		want := "{\"compactAuto\":\"-9007TB\",\"faTail\":[{\"type\":\"literal\",\"value\":\"\u200e \"},{\"type\":\"unit\",\"value\":\"km/h\"}],\"heHead\":[{\"type\":\"unit\",\"value\":\"B\"},{\"type\":\"literal\",\"value\":\"\u200f\u200e\"}],\"arKwdTail\":[{\"type\":\"currency\",\"value\":\"د.ك.\"},{\"type\":\"literal\",\"value\":\"\u200f\"}]}"
		if got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})
}
