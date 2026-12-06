// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma"
	_ "github.com/hajimehoshi/ekuma/intl"
)

func runJSInvariant(t *testing.T, script string) {
	t.Helper()
	var vm ekuma.VM
	got := evalLocale(t, vm.InitialRealm(), script)
	if got != "ok" {
		t.Fatalf("JS invariant failed: %s", got)
	}
}

func TestJSIntlNumberFormatInvariants(t *testing.T) {
	runJSInvariant(t, `
		const locales = ["en-US", "fr-FR", "es-ES", "ar-EG", "de-DE", "ja-JP", "pl-PL", "ru-RU", "sl-SI", "sr-RS", "hi-IN"];
		const optionSets = [
			{ style: "decimal", notation: "standard" },
			{ style: "decimal", notation: "scientific" },
			{ style: "decimal", notation: "engineering" },
			{ style: "decimal", notation: "compact", compactDisplay: "short" },
			{ style: "decimal", notation: "compact", compactDisplay: "long" },
			{ style: "percent", notation: "standard" },
			{ style: "currency", currency: "USD", currencyDisplay: "symbol", notation: "standard" },
			{ style: "currency", currency: "USD", currencyDisplay: "name", notation: "scientific" },
			{ style: "unit", unit: "meter", unitDisplay: "short", notation: "standard" },
			{ style: "unit", unit: "meter", unitDisplay: "long", notation: "engineering" },
		];
		const values = [
			0, -0, 1, -1, 12.345, -1234.5, 1e-308, 5e-324,
			1e20, 1e21, 1e25, 1e26, 1e308, -1e308,
			10n ** 500n, -(10n ** 500n),
			Infinity, -Infinity, NaN,
		];
		const rangePairs = [
			[0, 0],
			[-0, 0],
			[-100, 100],
			[1, 1500],
			[1e20, 1e25],
			[-1e308, 1e308],
			[0, Infinity],
		];

		for (const loc of locales) {
			for (const opts of optionSets) {
				const nf = new Intl.NumberFormat(loc, opts);
				for (const v of values) {
					const s = nf.format(v);
					const joined = nf.formatToParts(v).map(p => p.value).join("");
					if (s !== joined) {
						throw new Error("NumberFormat mismatch for " + loc + " " + JSON.stringify(opts) + " " + String(v) + ": " + JSON.stringify(s) + " !== " + JSON.stringify(joined));
					}
				}
				for (const [x, y] of rangePairs) {
					const s = nf.formatRange(x, y);
					const joined = nf.formatRangeToParts(x, y).map(p => p.value).join("");
					if (s !== joined) {
						throw new Error("NumberFormat.formatRange mismatch for " + loc + " " + JSON.stringify(opts) + " (" + x + ", " + y + "): " + JSON.stringify(s) + " !== " + JSON.stringify(joined));
					}
				}
			}
		}
		"ok";
	`)
}

func TestJSIntlDateTimeFormatInvariants(t *testing.T) {
	runJSInvariant(t, `
		const locales = ["en-US", "fr-FR", "ar-EG", "ja-JP", "de-DE", "hi-IN"];
		const optionSets = [
			{ dateStyle: "full", timeStyle: "long", timeZone: "UTC" },
			{ dateStyle: "medium", timeStyle: "short", timeZone: "UTC" },
			{ year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", timeZone: "UTC" },
			{ era: "short", year: "numeric", month: "long", day: "numeric", timeZone: "UTC" },
		];
		const dates = [
			new Date(0),
			new Date(-1),
			new Date(Date.UTC(2024, 1, 29, 23, 59, 59)),
			new Date(Date.UTC(1999, 11, 31, 12, 0, 0)),
			new Date(Date.UTC(-100, 0, 1, 0, 0, 0)),
			new Date(8.64e15),
			new Date(-8.64e15),
		];
		const pairs = [
			[dates[0], dates[0]],
			[dates[0], new Date(3600 * 1000)],
			[dates[2], new Date(Date.UTC(2024, 2, 1, 0, 0, 0))],
			[dates[3], dates[2]],
			[dates[4], dates[2]],
		];

		for (const loc of locales) {
			for (const opts of optionSets) {
				const dtf = new Intl.DateTimeFormat(loc, opts);
				for (const d of dates) {
					const s = dtf.format(d);
					const joined = dtf.formatToParts(d).map(p => p.value).join("");
					if (s !== joined) {
						throw new Error("DateTimeFormat mismatch for " + loc + " " + d.toISOString() + ": " + JSON.stringify(s) + " !== " + JSON.stringify(joined));
					}
				}
				for (const [a, b] of pairs) {
					const s = dtf.formatRange(a, b);
					const joined = dtf.formatRangeToParts(a, b).map(p => p.value).join("");
					if (s !== joined) {
						throw new Error("DateTimeFormat.formatRange mismatch for " + loc + ": " + JSON.stringify(s) + " !== " + JSON.stringify(joined));
					}
				}
			}
		}
		"ok";
	`)
}

func TestJSIntlListFormatInvariants(t *testing.T) {
	runJSInvariant(t, `
		const locales = ["es", "en", "he", "ar", "ja", "fr"];
		const types = ["conjunction", "disjunction", "unit"];
		const styles = ["long", "short", "narrow"];
		const lists = [
			[],
			[""],
			["{0}"],
			["{"],
			["{{0}"],
			["{0}", "{1}"],
			["{", "}", "'", "{{0}"],
			["\uD800", "\uDC00", "{0}\uD800", "'"],
			["a", "i", "o", "u", "{0}"],
		];

		for (const loc of locales) {
			for (const type of types) {
				for (const style of styles) {
					const lf = new Intl.ListFormat(loc, { type, style });
					for (const items of lists) {
						const s = lf.format(items);
						const parts = lf.formatToParts(items);
						const joined = parts.map(p => p.value).join("");
						if (s !== joined) {
							throw new Error("ListFormat mismatch for " + loc + "/" + type + "/" + style + ": " + JSON.stringify(s) + " !== " + JSON.stringify(joined));
						}
						const elems = parts.filter(p => p.type === "element").map(p => p.value);
						if (elems.length !== items.length) {
							throw new Error("ListFormat element count mismatch for " + loc + "/" + type + "/" + style + ": got " + elems.length + ", want " + items.length);
						}
						for (let i = 0; i < items.length; i++) {
							if (elems[i] !== items[i]) {
								throw new Error("ListFormat element[" + i + "] mutated for " + loc + "/" + type + "/" + style + ": got " + JSON.stringify(elems[i]) + ", want " + JSON.stringify(items[i]));
							}
						}
					}
				}
			}
		}
		"ok";
	`)
}

func TestJSIntlRelativeTimeAndDurationInvariants(t *testing.T) {
	runJSInvariant(t, `
		const locales = ["en-US", "fr-FR", "ar-EG", "ja-JP", "sr-RS", "pl-PL"];
		const rtStyles = ["long", "short", "narrow"];
		const rtNumerics = ["always", "auto"];
		const rtUnits = ["year", "month", "day", "hour", "second"];
		const rtValues = [0, -0, 1, -1, 2, -2, 1e20, -1e20, 1e25, -1e25];

		for (const loc of locales) {
			for (const style of rtStyles) {
				for (const numeric of rtNumerics) {
					const rtf = new Intl.RelativeTimeFormat(loc, { style, numeric });
					for (const unit of rtUnits) {
						for (const v of rtValues) {
							const s = rtf.format(v, unit);
							const joined = rtf.formatToParts(v, unit).map(p => p.value).join("");
							if (s !== joined) {
								throw new Error("RelativeTimeFormat mismatch for " + loc + "/" + style + "/" + numeric + "/" + unit + " " + v);
							}
						}
					}
				}
			}
		}

		const durStyles = ["long", "short", "narrow", "digital"];
		const durations = [
			{ seconds: 0 },
			{ years: 1, months: 2, days: 3, hours: 4, minutes: 5, seconds: 6, milliseconds: 789 },
			{ hours: -1, minutes: -5, seconds: -9, milliseconds: -50 },
			{ seconds: 1, milliseconds: 234, microseconds: 567, nanoseconds: 890 },
			{ years: 4294967295, seconds: 1 },
			{ seconds: 9007199254740991, milliseconds: 999, microseconds: 999, nanoseconds: 999 },
		];

		for (const loc of locales) {
			for (const style of durStyles) {
				const df = new Intl.DurationFormat(loc, { style });
				for (const d of durations) {
					const s = df.format(d);
					const joined = df.formatToParts(d).map(p => p.value).join("");
					if (s !== joined) {
						throw new Error("DurationFormat mismatch for " + loc + "/" + style + ": " + JSON.stringify(s) + " !== " + JSON.stringify(joined));
					}
				}
			}
		}
		"ok";
	`)
}

func TestJSIntlSegmenterInvariants(t *testing.T) {
	runJSInvariant(t, `
		const locales = ["en", "ja", "zh", "th", "el", "ar"];
		const granularities = ["grapheme", "word", "sentence"];
		const strings = [
			"",
			"Hello, world! 123 foo.bar baz's.",
			"   \t\r\n  ",
			"ascii prefix 日本語 suffix",
			"e\u0301\u0302 a\u0300b",
			"😀👨‍👩‍👧‍👦👍🏻",
			"\uD800",
			"\uDC00",
			"a\uD800b\uDC00\uD800",
			"a😀\uD800b\uDC00c",
			"ภาษาไทยทดสอบการตัดคำ",
			"東京都渋谷区でテストします。",
			"Γειά σου; Κόσμε! 123·456",
			"مرحبا بالعالم! ١٢٣",
		];

		for (const loc of locales) {
			for (const granularity of granularities) {
				const seg = new Intl.Segmenter(loc, { granularity });
				for (const s of strings) {
					const segments = seg.segment(s);
					const arr = [...segments];
					const reconstructed = arr.map(x => x.segment).join("");
					if (reconstructed !== s) {
						throw new Error("Segmenter reconstruction mismatch for " + loc + "/" + granularity + ": got " + JSON.stringify(reconstructed) + ", want " + JSON.stringify(s));
					}
					let expectedIdx = 0;
					for (let i = 0; i < arr.length; i++) {
						const item = arr[i];
						if (item.index !== expectedIdx) {
							throw new Error("Segmenter index mismatch for " + loc + "/" + granularity + " at " + i + ": got " + item.index + ", want " + expectedIdx);
						}
						if (item.segment.length === 0) {
							throw new Error("Segmenter empty segment for " + loc + "/" + granularity);
						}
						if (item.index < 0 || item.index >= s.length) {
							throw new Error("Segmenter index out of range: " + item.index);
						}
						if (item.input !== s) {
							throw new Error("Segmenter item.input mismatch");
						}
						expectedIdx += item.segment.length;
					}
					if (expectedIdx !== s.length) {
						throw new Error("Segmenter coverage mismatch: " + expectedIdx + " !== " + s.length);
					}
					if (segments.containing(-1) !== undefined || segments.containing(s.length) !== undefined) {
						throw new Error("Segmenter containing out-of-bounds did not return undefined");
					}
					for (let i = 0; i < arr.length; i++) {
						const item = arr[i];
						for (let u = item.index; u < item.index + item.segment.length; u++) {
							const c = segments.containing(u);
							if (!c || c.segment !== item.segment || c.index !== item.index || c.input !== s || c.isWordLike !== item.isWordLike) {
								throw new Error("Segmenter containing(" + u + ") mismatch for " + loc + "/" + granularity + ": got " + JSON.stringify(c) + ", want " + JSON.stringify(item));
							}
						}
					}
				}
			}
		}
		"ok";
	`)
}

func TestJSIntlCollatorInvariants(t *testing.T) {
	runJSInvariant(t, `
		const locales = ["en", "sv", "es", "de", "ja", "ar"];
		const optionSets = [
			{},
			{ numeric: true },
			{ sensitivity: "base" },
			{ ignorePunctuation: true },
			{ caseFirst: "upper" },
		];
		const items = [
			"", "a", "A", "b", "2", "10", "a2", "a10", "a-b", "ab",
			"e\u0301", "\u00e9", "ch", "ll", "ö", "日本", "😀",
			"\uD800", "\uDC00", "\uD800a", "a\uD800", "\uDC00\uD800",
		];

		for (const loc of locales) {
			for (const opts of optionSets) {
				const coll = new Intl.Collator(loc, opts);
				const n = items.length;
				const mat = Array.from({ length: n }, (_, i) =>
					Array.from({ length: n }, (_, j) => Math.sign(coll.compare(items[i], items[j])))
				);
				for (let i = 0; i < n; i++) {
					if (mat[i][i] !== 0) {
						throw new Error("Collator reflexivity failed for " + loc + " " + JSON.stringify(opts) + " idx=" + i);
					}
					for (let j = i + 1; j < n; j++) {
						if (mat[i][j] !== -mat[j][i]) {
							throw new Error("Collator antisymmetry failed for " + loc + " " + JSON.stringify(opts) + " (" + i + "," + j + ")");
						}
					}
				}
				for (let i = 0; i < n; i++) {
					for (let j = 0; j < n; j++) {
						const ij = mat[i][j];
						if (ij > 0) continue;
						for (let k = 0; k < n; k++) {
							const jk = mat[j][k];
							if (jk > 0) continue;
							const ik = mat[i][k];
							if (ij === 0 && jk === 0) {
								if (ik !== 0) {
									throw new Error("Collator equivalence transitivity failed for " + loc + " " + JSON.stringify(opts) + " (" + i + "," + j + "," + k + ")");
								}
							} else if (ik >= 0) {
								throw new Error("Collator strict transitivity failed for " + loc + " " + JSON.stringify(opts) + " (" + i + "," + j + "," + k + ")");
							}
						}
					}
				}
			}
		}
		"ok";
	`)
}

func TestJSIntlPluralRulesInvariants(t *testing.T) {
	runJSInvariant(t, `
		const locales = ["en", "fr", "ar", "pl", "ru", "sl", "sr", "ja"];
		const types = ["cardinal", "ordinal"];
		const notations = [
			{ notation: "standard" },
			{ notation: "scientific" },
			{ notation: "engineering" },
			{ notation: "compact", compactDisplay: "short" },
			{ notation: "compact", compactDisplay: "long" },
		];
		const values = [0, -0, 1, -1, 1.5, 2, 5, 11, 21, 1000, 1000000, 1e20, 1e25, 1e308, -1e308, Infinity, -Infinity, NaN];
		const rangePairs = [
			[0, 1],
			[1, 2],
			[1, 1000],
			[1000, 1000000],
			[1e20, 1e25],
			[1e100, 1e308],
		];

		for (const loc of locales) {
			for (const type of types) {
				for (const nopts of notations) {
					const pr = new Intl.PluralRules(loc, { type, ...nopts });
					const cats = new Set(pr.resolvedOptions().pluralCategories);
					if (!cats.has("other")) {
						throw new Error("PluralRules categories missing 'other' for " + loc + "/" + type);
					}
					for (const v of values) {
						const got = pr.select(v);
						if (!cats.has(got) && got !== "other") {
							throw new Error("PluralRules.select(" + v + ") = " + got + " not in categories for " + loc + "/" + type + "/" + nopts.notation);
						}
					}
					for (const [x, y] of rangePairs) {
						const got = pr.selectRange(x, y);
						if (!cats.has(got) && got !== "other") {
							throw new Error("PluralRules.selectRange(" + x + ", " + y + ") = " + got + " not in categories for " + loc + "/" + type + "/" + nopts.notation);
						}
					}
				}
			}
		}

		// Scaling consistency checks across notations.
		if (new Intl.PluralRules("fr", { notation: "compact", compactDisplay: "long" }).select(1000000) !== "many") {
			throw new Error("fr compact long 1000000 should be many");
		}
		if (new Intl.PluralRules("en", { notation: "scientific" }).select(1000) !== "other") {
			throw new Error("en scientific 1000 should be other");
		}
		if (new Intl.PluralRules("en", { notation: "engineering" }).select(1000) !== "other") {
			throw new Error("en engineering 1000 should be other");
		}
		if (new Intl.PluralRules("en", { notation: "standard" }).select(1) !== "one") {
			throw new Error("en standard 1 should be one");
		}
		"ok";
	`)
}
