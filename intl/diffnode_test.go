// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !js

package intl_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/hajimehoshi/ekuma"
	_ "github.com/hajimehoshi/ekuma/intl"
)

var (
	flagIntlDiffSeed  = flag.Int64("intl.diff.seed", 1, "PRNG seed for TestIntlDiffNode")
	flagIntlDiffCases = flag.Int("intl.diff.cases", 500, "number of randomized cases for TestIntlDiffNode")
	flagIntlDiffAPI   = flag.String("intl.diff.api", "", "comma-separated Intl API filter for TestIntlDiffNode")
)

var allDiffNodeAPIs = []string{
	"NumberFormat",
	"PluralRules",
	"DateTimeFormat",
	"ListFormat",
	"RelativeTimeFormat",
	"DurationFormat",
	"Segmenter",
	"Collator",
	"DisplayNames",
	"Locale",
}

// diffNodeCase is one randomized ECMA-402 Intl evaluation sent to both Ekuma and Node.js.
type diffNodeCase struct {
	ID      int    `json:"id"`
	API     string `json:"api"`
	Method  string `json:"method"`
	Locales any    `json:"locales"`
	Options any    `json:"options"`
	Args    []any  `json:"args,omitempty"`
}

// diffNodeResult is the normalized result of evaluating one diffNodeCase.
type diffNodeResult struct {
	ID        int             `json:"id"`
	OK        bool            `json:"ok"`
	Value     json.RawMessage `json:"value,omitempty"`
	ErrorName string          `json:"errorName,omitempty"`
	Message   string          `json:"message,omitempty"`
}

type nodeBatchOutput struct {
	Meta    nodeVersionMeta  `json:"meta"`
	Results []diffNodeResult `json:"results"`
}

type nodeVersionMeta struct {
	Node string `json:"node"`
	ICU  string `json:"icu"`
	CLDR string `json:"cldr"`
}

// Lossless JSON-tagged value constructors revived by the shared JS runner.
func jsUndef() map[string]any {
	return map[string]any{"$t": "undef"}
}

func jsSpecialNum(v string) map[string]any {
	return map[string]any{"$t": "num", "v": v}
}

func jsBigInt(v string) map[string]any {
	return map[string]any{"$t": "bigint", "v": v}
}

func jsUTF16(units ...uint16) map[string]any {
	return map[string]any{"$t": "u16", "v": units}
}

// diffNodeRunnerJS is shared by both Ekuma and Node.js. It decodes the batch of cases
// (preserving lone surrogates, -0, NaN, ±Infinity, BigInt, and undefined), evaluates each
// inside try/catch, and encodes outputs losslessly with sorted object keys.
const diffNodeRunnerJS = `
function reviveDiffValue(v) {
	if (v === null || typeof v !== "object") {
		return v;
	}
	if (Array.isArray(v)) {
		return v.map(reviveDiffValue);
	}
	if (Object.prototype.hasOwnProperty.call(v, "$t")) {
		switch (v.$t) {
		case "undef":
			return undefined;
		case "num":
			if (v.v === "-0") return -0;
			if (v.v === "NaN") return NaN;
			if (v.v === "Infinity") return Infinity;
			if (v.v === "-Infinity") return -Infinity;
			return Number(v.v);
		case "bigint":
			return BigInt(v.v);
		case "u16":
			return String.fromCharCode.apply(null, v.v);
		}
	}
	const out = {};
	const keys = Object.keys(v);
	for (let i = 0; i < keys.length; i++) {
		const k = keys[i];
		out[k] = reviveDiffValue(v[k]);
	}
	return out;
}

function hasLoneSurrogate(s) {
	for (let i = 0; i < s.length; i++) {
		const c = s.charCodeAt(i);
		if (c >= 0xD800 && c <= 0xDBFF) {
			if (i + 1 >= s.length) return true;
			const n = s.charCodeAt(i + 1);
			if (n < 0xDC00 || n > 0xDFFF) return true;
			i++;
		} else if (c >= 0xDC00 && c <= 0xDFFF) {
			return true;
		}
	}
	return false;
}

function encodeDiffValue(v) {
	if (v === undefined) {
		return { "$t": "undef" };
	}
	if (v === null) {
		return null;
	}
	const t = typeof v;
	if (t === "number") {
		if (Object.is(v, -0)) return { "$t": "num", "v": "-0" };
		if (Number.isNaN(v)) return { "$t": "num", "v": "NaN" };
		if (!Number.isFinite(v)) return { "$t": "num", "v": String(v) };
		return v;
	}
	if (t === "bigint") {
		return { "$t": "bigint", "v": v.toString() };
	}
	if (t === "string") {
		if (!hasLoneSurrogate(v)) {
			return v;
		}
		const units = new Array(v.length);
		for (let i = 0; i < v.length; i++) {
			units[i] = v.charCodeAt(i);
		}
		return { "$t": "u16", "v": units };
	}
	if (t === "boolean") {
		return v;
	}
	if (Array.isArray(v)) {
		return v.map(encodeDiffValue);
	}
	const keys = Object.keys(v).sort();
	const out = {};
	for (let i = 0; i < keys.length; i++) {
		const k = keys[i];
		out[k] = encodeDiffValue(v[k]);
	}
	return out;
}

function evalDiffCase(c) {
	const locales = reviveDiffValue(c.locales);
	const options = reviveDiffValue(c.options);
	const args = (c.args || []).map(reviveDiffValue);

	switch (c.api) {
	case "NumberFormat": {
		const nf = new Intl.NumberFormat(locales, options);
		switch (c.method) {
		case "format":
			return nf.format(args[0]);
		case "formatToParts":
			return nf.formatToParts(args[0]);
		case "formatRange":
			return nf.formatRange(args[0], args[1]);
		case "formatRangeToParts":
			return nf.formatRangeToParts(args[0], args[1]);
		case "resolvedOptions":
			return nf.resolvedOptions();
		}
		break;
	}
	case "PluralRules": {
		const pr = new Intl.PluralRules(locales, options);
		switch (c.method) {
		case "select":
			return pr.select(args[0]);
		case "selectRange":
			return pr.selectRange(args[0], args[1]);
		case "resolvedOptions":
			return pr.resolvedOptions();
		}
		break;
	}
	case "DateTimeFormat": {
		const dtf = new Intl.DateTimeFormat(locales, options);
		switch (c.method) {
		case "format":
			return dtf.format(args[0]);
		case "formatToParts":
			return dtf.formatToParts(args[0]);
		case "formatRange":
			return dtf.formatRange(args[0], args[1]);
		case "formatRangeToParts":
			return dtf.formatRangeToParts(args[0], args[1]);
		case "resolvedOptions":
			return dtf.resolvedOptions();
		}
		break;
	}
	case "ListFormat": {
		const lf = new Intl.ListFormat(locales, options);
		switch (c.method) {
		case "format":
			return lf.format(args[0]);
		case "formatToParts":
			return lf.formatToParts(args[0]);
		}
		break;
	}
	case "RelativeTimeFormat": {
		const rtf = new Intl.RelativeTimeFormat(locales, options);
		switch (c.method) {
		case "format":
			return rtf.format(args[0], args[1]);
		case "formatToParts":
			return rtf.formatToParts(args[0], args[1]);
		}
		break;
	}
	case "DurationFormat": {
		const df = new Intl.DurationFormat(locales, options);
		switch (c.method) {
		case "format":
			return df.format(args[0]);
		case "formatToParts":
			return df.formatToParts(args[0]);
		}
		break;
	}
	case "Segmenter": {
		const seg = new Intl.Segmenter(locales, options);
		if (c.method === "segment") {
			const out = [];
			for (const s of seg.segment(args[0])) {
				out.push({
					segment: s.segment,
					index: s.index,
					isWordLike: s.isWordLike,
				});
			}
			return out;
		}
		break;
	}
	case "Collator": {
		const col = new Intl.Collator(locales, options);
		if (c.method === "compare") {
			const d = col.compare(args[0], args[1]);
			return d < 0 ? -1 : d > 0 ? 1 : 0;
		}
		if (c.method === "resolvedOptions") {
			return col.resolvedOptions();
		}
		break;
	}
	case "DisplayNames": {
		const dn = new Intl.DisplayNames(locales, options);
		if (c.method === "of") {
			return dn.of(args[0]);
		}
		break;
	}
	case "Locale": {
		const loc = new Intl.Locale(locales, options);
		if (c.method === "inspect") {
			return {
				toString: loc.toString(),
				maximize: loc.maximize().toString(),
				minimize: loc.minimize().toString(),
				language: loc.language,
				script: loc.script,
				region: loc.region,
				baseName: loc.baseName,
				calendar: loc.calendar,
				collation: loc.collation,
				numberingSystem: loc.numberingSystem,
				hourCycle: loc.hourCycle,
				caseFirst: loc.caseFirst,
				numeric: loc.numeric,
			};
		}
		break;
	}
	}
	throw new Error("unknown diff case: " + c.api + "." + c.method);
}

function runDiffBatch(inputJSON) {
	const cases = JSON.parse(inputJSON);
	const results = new Array(cases.length);
	for (let i = 0; i < cases.length; i++) {
		const c = cases[i];
		try {
			const v = evalDiffCase(c);
			results[i] = {
				id: c.id,
				ok: true,
				value: encodeDiffValue(v),
			};
		} catch (e) {
			results[i] = {
				id: c.id,
				ok: false,
				errorName: e && e.name ? String(e.name) : typeof e,
				message: e && e.message !== undefined ? String(e.message) : String(e),
			};
		}
	}
	return JSON.stringify(results);
}
`

func parseDiffNodeAPIs(filter string) ([]string, error) {
	if strings.TrimSpace(filter) == "" {
		return slices.Clone(allDiffNodeAPIs), nil
	}
	canonical := make(map[string]string, len(allDiffNodeAPIs))
	for _, api := range allDiffNodeAPIs {
		canonical[strings.ToLower(api)] = api
	}
	var out []string
	seen := make(map[string]bool)
	for raw := range strings.SplitSeq(filter, ",") {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		canon, ok := canonical[strings.ToLower(name)]
		if !ok {
			return nil, fmt.Errorf("unknown API %q in -intl.diff.api (valid: %s)", name, strings.Join(allDiffNodeAPIs, ", "))
		}
		if !seen[canon] {
			seen[canon] = true
			out = append(out, canon)
		}
	}
	if len(out) == 0 {
		return slices.Clone(allDiffNodeAPIs), nil
	}
	return out, nil
}

type diffGen struct {
	rng *rand.Rand
}

func newDiffGenForAPI(seed int64, api string) *diffGen {
	h := fnv.New64a()
	_, _ = h.Write([]byte(api))
	apiHash := h.Sum64()
	u := uint64(seed)
	return &diffGen{
		rng: rand.New(rand.NewPCG(u^apiHash, (u^0x9e3779b97f4a7c15)^(apiHash*0x517cc1b727220a95))),
	}
}

func pick[T any](r *rand.Rand, xs []T) T {
	return xs[r.IntN(len(xs))]
}

func (g *diffGen) chance(pct int) bool {
	return g.rng.IntN(100) < pct
}

var (
	validLocales = []string{
		"en-US",
		"en-GB",
		"fr-FR",
		"de-DE",
		"es-ES",
		"ja-JP",
		"zh-Hans-CN",
		"zh-Hant-TW",
		"ar-EG",
		"he-IL",
		"hi-IN",
		"pl-PL",
		"ru-RU",
		"sl-SI",
		"sr-RS",
		"sr-Latn-RS",
		"sv-SE",
		"el-GR",
		"th-TH",
		"ko-KR",
		"tr-TR",
		"fa-IR",
		"ha-Arab",
		"sl-rozaj",
		"de-CH-1996",
		"ca-ES-valencia",
		"ar-EG-u-nu-arab",
		"ja-JP-u-ca-japanese",
		"th-TH-u-ca-buddhist",
		"fa-IR-u-ca-persian-nu-arabext",
		"he-IL-u-ca-hebrew",
		"de-DE-u-co-phonebk",
		"en-US-u-hc-h23",
		"en-US-u-kf-upper-kn-true",
		"iw",
		"sh",
		"zh-guoyu",
		"art-lojban",
		"en-GB-oed",
		"sr-Cyrl-YU",
		"und",
	}

	invalidLocales = []string{
		"",
		"not_a_locale",
		"123",
		"en--US",
		"en-Latn-Latn",
		"a",
		"en-u-",
	}

	fallbackLocaleArrays = [][]string{
		{"tlh", "fr-FR"},
		{"en-GB", "de-DE"},
		{"xx-YY", "ja-JP"},
		{"ha-Arab", "de-DE"},
		{},
	}

	invalidLocaleArrays = [][]string{
		{"not_a_locale", "en-US"},
		{"en-US", ""},
	}
)

func (g *diffGen) localeArg(allowInvalid bool) any {
	roll := g.rng.IntN(100)
	if allowInvalid && roll < 8 {
		if g.chance(70) {
			return pick(g.rng, invalidLocales)
		}
		return pick(g.rng, invalidLocaleArrays)
	}
	if roll < 16 {
		return jsUndef()
	}
	if roll < 26 {
		return pick(g.rng, fallbackLocaleArrays)
	}
	return pick(g.rng, validLocales)
}

func (g *diffGen) singleLocaleTag(allowInvalid bool) any {
	if allowInvalid && g.chance(12) {
		return pick(g.rng, invalidLocales)
	}
	return pick(g.rng, validLocales)
}

func (g *diffGen) numberArg(allowBigInt, allowDecimalString bool) any {
	roll := g.rng.IntN(100)
	switch {
	case roll < 30:
		return pick(g.rng, []any{
			0, jsSpecialNum("-0"), 1, -1, 2, -2, 5, 10, 11, 21, 100, 1000, 1500,
			0.5, -0.25, 12.345, -1234.5, 1.005, 999999.99,
			-999.9, -999.5, -9.99, -9.5,
		})
	case roll < 50:
		return pick(g.rng, []any{
			jsSpecialNum("NaN"),
			jsSpecialNum("Infinity"),
			jsSpecialNum("-Infinity"),
			float64(9007199254740991),  // Number.MAX_SAFE_INTEGER
			float64(-9007199254740991), // -Number.MAX_SAFE_INTEGER
			5e-324,
			1e-308,
			1e20,
			1e25,
			1e308,
			-1e308,
		})
	case roll < 70 && allowBigInt:
		return pick(g.rng, []any{
			jsBigInt("0"),
			jsBigInt("1"),
			jsBigInt("-1"),
			jsBigInt("1000000"),
			jsBigInt("123456789012345678901234567890"),
			jsBigInt("-987654321098765432109876543210"),
		})
	case roll < 85 && allowDecimalString:
		return pick(g.rng, []any{
			"0", "-0", "123.45", "-0.001", "1e5", "1e-5", "Infinity", "-Infinity", "not-a-number",
			"1.00000000000000000001",
		})
	default:
		// Random finite float across moderate range.
		v := (g.rng.Float64()*2 - 1) * math.Pow(10, float64(g.rng.IntN(8)-2))
		return math.Round(v*1000) / 1000
	}
}

func (g *diffGen) poisonString() any {
	pool := []any{
		"",
		"hello, world!",
		"Hello? World! How are you?",
		"Τι κάνεις; Καλά είμαι. Εσύ?",
		"café",
		"cafe\u0301",
		"a\u0308\u0323",
		"Straße",
		"STRASSE",
		"item 2",
		"item 10",
		"item 100",
		"日本語のテスト。今日は良い天気です。",
		"中文分词测试。汉字排序。",
		"一二三四五六七八九十",
		"漢字と仮名",
		"ภาษาไทยทดสอบการตัดคำ",
		"ភាសាខ្មែរ",
		"မြန်မာဘာသာ",
		"👨‍👩‍👧‍👦🇯🇵🇺🇸👍🏽",
		"\u200Fمرحبا بالعالم\u200E",
		"\u061C123.45",
		"{0}",
		"{1}",
		"{{0}",
		"{",
		"}",
		"'",
		jsUTF16(0xD800),
		jsUTF16(0xDC00),
		jsUTF16('a', 0xD800, 'b'),
		jsUTF16(0xDC00, 0xD800),
		jsUTF16('x', 0xD83D, 0xDE00, 0xD800, 'y'),
	}
	return pick(g.rng, pool)
}

func (g *diffGen) genNumberFormat(id int) diffNodeCase {
	method := pick(g.rng, []string{"format", "formatToParts", "formatRange", "formatRangeToParts", "resolvedOptions"})
	locales := g.localeArg(true)
	opts := map[string]any{}

	if g.chance(12) {
		// Boundary / invalid option combinations.
		switch g.rng.IntN(5) {
		case 0:
			opts["style"] = "currency" // missing currency -> TypeError
		case 1:
			opts["style"] = "unit" // missing unit -> TypeError
		case 2:
			opts["style"] = "bogus" // RangeError
		case 3:
			opts["minimumFractionDigits"] = 5
			opts["maximumFractionDigits"] = 2 // RangeError
		case 4:
			opts["currency"] = "USD"
			opts["style"] = "currency"
			opts["currencyDisplay"] = "invalid" // RangeError
		}
	} else {
		style := pick(g.rng, []string{"decimal", "percent", "currency", "unit"})
		opts["style"] = style
		switch style {
		case "currency":
			opts["currency"] = pick(g.rng, []string{"USD", "EUR", "JPY", "GBP", "KWD"})
			opts["currencyDisplay"] = pick(g.rng, []string{"symbol", "narrowSymbol", "code", "name"})
			opts["currencySign"] = pick(g.rng, []string{"standard", "accounting"})
		case "unit":
			opts["unit"] = pick(g.rng, []string{"meter", "kilometer-per-hour", "celsius", "byte", "second"})
			opts["unitDisplay"] = pick(g.rng, []string{"long", "short", "narrow"})
		}
		if g.chance(50) {
			notation := pick(g.rng, []string{"standard", "scientific", "engineering", "compact"})
			opts["notation"] = notation
			if notation == "compact" && g.chance(60) {
				opts["compactDisplay"] = pick(g.rng, []string{"short", "long"})
			}
		}
		if g.chance(30) {
			opts["signDisplay"] = pick(g.rng, []string{"auto", "never", "always", "exceptZero", "negative"})
		}
		if g.chance(25) {
			opts["useGrouping"] = pick(g.rng, []any{"always", "auto", "min2", false})
		}
		if g.chance(25) {
			opts["roundingMode"] = pick(g.rng, []string{"ceil", "floor", "expand", "trunc", "halfCeil", "halfFloor", "halfExpand", "halfTrunc", "halfEven"})
		}
		if g.chance(25) {
			opts["trailingZeroDisplay"] = pick(g.rng, []string{"auto", "stripIfInteger"})
		}
		if g.chance(20) {
			opts["localeMatcher"] = pick(g.rng, []string{"lookup", "best fit"})
		}
		if g.chance(25) {
			minF := g.rng.IntN(3)
			maxF := minF + g.rng.IntN(4)
			opts["minimumFractionDigits"] = minF
			opts["maximumFractionDigits"] = maxF
		}
	}

	var args []any
	switch method {
	case "format", "formatToParts":
		args = []any{g.numberArg(true, true)}
	case "formatRange", "formatRangeToParts":
		args = []any{g.numberArg(true, true), g.numberArg(true, true)}
	}
	return diffNodeCase{ID: id, API: "NumberFormat", Method: method, Locales: locales, Options: opts, Args: args}
}

func (g *diffGen) genPluralRules(id int) diffNodeCase {
	method := pick(g.rng, []string{"select", "selectRange", "resolvedOptions"})
	locales := g.localeArg(true)
	opts := map[string]any{}

	if g.chance(12) {
		switch g.rng.IntN(3) {
		case 0:
			opts["type"] = "bogus"
		case 1:
			opts["notation"] = "bogus"
		case 2:
			opts["minimumSignificantDigits"] = 5
			opts["maximumSignificantDigits"] = 2
		}
	} else {
		if g.chance(50) {
			opts["type"] = pick(g.rng, []string{"cardinal", "ordinal"})
		}
		if g.chance(40) {
			notation := pick(g.rng, []string{"standard", "scientific", "engineering", "compact"})
			opts["notation"] = notation
			if notation == "compact" && g.chance(50) {
				opts["compactDisplay"] = pick(g.rng, []string{"short", "long"})
			}
		}
		if g.chance(30) {
			minF := g.rng.IntN(3)
			maxF := minF + g.rng.IntN(3)
			opts["minimumFractionDigits"] = minF
			opts["maximumFractionDigits"] = maxF
		} else if g.chance(15) {
			opts["maximumFractionDigits"] = 20
		}
		if g.chance(25) {
			opts["roundingMode"] = pick(g.rng, []string{"ceil", "floor", "expand", "trunc", "halfCeil", "halfFloor", "halfExpand", "halfTrunc", "halfEven"})
		}
		if g.chance(20) {
			opts["localeMatcher"] = pick(g.rng, []string{"lookup", "best fit"})
		}
	}

	var args []any
	switch method {
	case "select":
		args = []any{g.numberArg(true, true)}
	case "selectRange":
		if g.chance(15) {
			// Explicitly probe opposite-sign equal-magnitude and undefined endpoints.
			args = pick(g.rng, [][]any{
				{-1, 1},
				{jsSpecialNum("-0"), 0},
				{jsUndef(), 1},
				{1, jsUndef()},
			})
		} else {
			args = []any{g.numberArg(true, true), g.numberArg(true, true)}
		}
	}
	return diffNodeCase{ID: id, API: "PluralRules", Method: method, Locales: locales, Options: opts, Args: args}
}

func (g *diffGen) timestampArg() any {
	pool := []any{
		0,
		jsSpecialNum("-0"),
		-1,
		time.Date(2024, 2, 29, 23, 59, 59, 0, time.UTC).UnixMilli(),
		time.Date(2024, 6, 15, 14, 30, 0, 0, time.UTC).UnixMilli(),
		time.Date(2024, 1, 15, 8, 5, 3, 0, time.UTC).UnixMilli(),
		time.Date(2025, 1, 5, 0, 0, 0, 0, time.UTC).UnixMilli(),
		time.Date(2019, 4, 30, 12, 0, 0, 0, time.UTC).UnixMilli(),
		time.Date(2019, 5, 1, 12, 0, 0, 0, time.UTC).UnixMilli(),
		time.Date(1999, 12, 31, 23, 59, 59, 0, time.UTC).UnixMilli(),
		time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli(),
		time.Date(2500, 6, 15, 12, 0, 0, 0, time.UTC).UnixMilli(),
		float64(8640000000000000),  // max valid Date
		float64(-8640000000000000), // min valid Date
		float64(8640000000000001),  // out of range -> RangeError
		jsSpecialNum("NaN"),
		jsSpecialNum("Infinity"),
		jsSpecialNum("-Infinity"),
	}
	if g.chance(75) {
		return pick(g.rng, pool)
	}
	// Random timestamp between 1970 and 2050.
	return g.rng.Int64N(80 * 365 * 24 * 3600 * 1000)
}

func (g *diffGen) genDateTimeFormat(id int) diffNodeCase {
	method := pick(g.rng, []string{"format", "formatToParts", "formatRange", "formatRangeToParts", "resolvedOptions"})
	locales := g.localeArg(true)
	opts := map[string]any{}

	if g.chance(12) {
		switch g.rng.IntN(4) {
		case 0:
			opts["dateStyle"] = "full"
			opts["year"] = "numeric" // TypeError
		case 1:
			opts["timeZone"] = "Mars/Olympus_Mons" // RangeError
		case 2:
			opts["dateStyle"] = "bogus" // RangeError
		case 3:
			opts["hourCycle"] = "h99" // RangeError
		}
	} else {
		if g.chance(85) {
			opts["timeZone"] = pick(g.rng, []string{
				"UTC", "America/New_York", "Europe/London", "Asia/Tokyo",
				"Asia/Kolkata", "Pacific/Auckland", "+00:00", "+05:30", "-04:00",
			})
		}
		if g.chance(40) {
			if g.chance(70) {
				opts["dateStyle"] = pick(g.rng, []string{"full", "long", "medium", "short"})
			}
			if g.chance(70) {
				opts["timeStyle"] = pick(g.rng, []string{"full", "long", "medium", "short"})
			}
		} else {
			if g.chance(60) {
				opts["year"] = pick(g.rng, []string{"numeric", "2-digit"})
			}
			if g.chance(60) {
				opts["month"] = pick(g.rng, []string{"numeric", "2-digit", "long", "short", "narrow"})
			}
			if g.chance(60) {
				opts["day"] = pick(g.rng, []string{"numeric", "2-digit"})
			}
			if g.chance(30) {
				opts["weekday"] = pick(g.rng, []string{"long", "short", "narrow"})
			}
			if g.chance(40) {
				opts["hour"] = pick(g.rng, []string{"numeric", "2-digit"})
				opts["minute"] = pick(g.rng, []string{"numeric", "2-digit"})
				if g.chance(50) {
					opts["second"] = pick(g.rng, []string{"numeric", "2-digit"})
				}
			}
			if g.chance(25) {
				opts["timeZoneName"] = pick(g.rng, []string{"short", "long", "shortOffset", "longOffset", "shortGeneric", "longGeneric"})
			}
			if g.chance(20) {
				opts["era"] = pick(g.rng, []string{"long", "short", "narrow"})
			}
		}
		if g.chance(20) {
			opts["localeMatcher"] = pick(g.rng, []string{"lookup", "best fit"})
		}
	}

	var args []any
	switch method {
	case "format", "formatToParts":
		args = []any{g.timestampArg()}
	case "formatRange", "formatRangeToParts":
		args = []any{g.timestampArg(), g.timestampArg()}
	}
	return diffNodeCase{ID: id, API: "DateTimeFormat", Method: method, Locales: locales, Options: opts, Args: args}
}

func (g *diffGen) genListFormat(id int) diffNodeCase {
	method := pick(g.rng, []string{"format", "formatToParts"})
	locales := g.localeArg(true)
	opts := map[string]any{}

	if g.chance(12) {
		opts["type"] = "bogus"
	} else {
		opts["type"] = pick(g.rng, []string{"conjunction", "disjunction", "unit"})
		opts["style"] = pick(g.rng, []string{"long", "short", "narrow"})
		if g.chance(20) {
			opts["localeMatcher"] = pick(g.rng, []string{"lookup", "best fit"})
		}
	}

	n := g.rng.IntN(5)
	items := make([]any, n)
	for i := range items {
		if g.chance(40) {
			items[i] = g.poisonString()
		} else {
			items[i] = pick(g.rng, []string{"a", "i", "o", "u", "hi", "hia", "א", "ב", "apple", "banana", "cherry"})
		}
	}
	var listArg any = items
	if g.chance(8) {
		// Non-string element should throw TypeError.
		listArg = []any{"a", 42}
	}
	return diffNodeCase{ID: id, API: "ListFormat", Method: method, Locales: locales, Options: opts, Args: []any{listArg}}
}

func (g *diffGen) genRelativeTimeFormat(id int) diffNodeCase {
	method := pick(g.rng, []string{"format", "formatToParts"})
	locales := g.localeArg(true)
	opts := map[string]any{}

	if g.chance(12) {
		opts["numeric"] = "bogus"
	} else {
		opts["style"] = pick(g.rng, []string{"long", "short", "narrow"})
		opts["numeric"] = pick(g.rng, []string{"always", "auto"})
		if g.chance(20) {
			opts["localeMatcher"] = pick(g.rng, []string{"lookup", "best fit"})
		}
	}

	units := []string{"year", "years", "quarter", "month", "week", "day", "hour", "minute", "second", "seconds"}
	unit := pick(g.rng, units)
	if g.chance(10) {
		unit = "century" // RangeError
	}
	val := g.numberArg(false, false)
	return diffNodeCase{ID: id, API: "RelativeTimeFormat", Method: method, Locales: locales, Options: opts, Args: []any{val, unit}}
}

func (g *diffGen) genDurationFormat(id int) diffNodeCase {
	method := pick(g.rng, []string{"format", "formatToParts"})
	locales := g.localeArg(true)
	opts := map[string]any{}

	if g.chance(12) {
		opts["style"] = "bogus"
	} else {
		opts["style"] = pick(g.rng, []string{"long", "short", "narrow", "digital"})
		if g.chance(30) {
			opts["hours"] = pick(g.rng, []string{"numeric", "2-digit", "short", "long"})
		}
		if g.chance(30) {
			opts["fractionalDigits"] = g.rng.IntN(4)
		}
		if g.chance(20) {
			opts["localeMatcher"] = pick(g.rng, []string{"lookup", "best fit"})
		}
	}

	durations := []any{
		map[string]any{"seconds": 0},
		map[string]any{"years": 1, "months": 2, "days": 3, "hours": 4, "minutes": 5, "seconds": 6},
		map[string]any{"hours": 1, "minutes": 2, "seconds": 3, "milliseconds": 450},
		map[string]any{"hours": -1, "minutes": -5, "seconds": -9, "milliseconds": -50},
		map[string]any{"seconds": 1, "milliseconds": 234, "microseconds": 567, "nanoseconds": 890},
		map[string]any{"days": 0, "hours": 0, "minutes": 0, "seconds": jsSpecialNum("-0")},
		map[string]any{"hours": 1, "minutes": -1}, // mixed sign -> RangeError
		map[string]any{"seconds": 1.5},            // fractional -> RangeError
		map[string]any{},                          // empty -> TypeError
		map[string]any{"years": 1e20},             // out of range -> RangeError
	}
	return diffNodeCase{ID: id, API: "DurationFormat", Method: method, Locales: locales, Options: opts, Args: []any{pick(g.rng, durations)}}
}

func (g *diffGen) genSegmenter(id int) diffNodeCase {
	locales := g.localeArg(true)
	opts := map[string]any{}

	if g.chance(10) {
		opts["granularity"] = "paragraph" // RangeError
	} else {
		opts["granularity"] = pick(g.rng, []string{"grapheme", "word", "sentence"})
		if g.chance(20) {
			opts["localeMatcher"] = pick(g.rng, []string{"lookup", "best fit"})
		}
	}
	return diffNodeCase{ID: id, API: "Segmenter", Method: "segment", Locales: locales, Options: opts, Args: []any{g.poisonString()}}
}

func (g *diffGen) genCollator(id int) diffNodeCase {
	method := pick(g.rng, []string{"compare", "resolvedOptions"})
	locales := g.localeArg(true)
	if g.chance(25) {
		locales = pick(g.rng, []string{
			"th",
			"th-u-co-emoji",
			"da",
			"da-u-co-emoji",
			"da-u-co-eor",
			"de-DE-u-co-phonebk",
		})
	}
	opts := map[string]any{}

	if g.chance(10) {
		opts["sensitivity"] = "bogus" // RangeError
	} else {
		if g.chance(50) {
			opts["usage"] = pick(g.rng, []string{"sort", "search"})
		}
		if g.chance(35) {
			opts["collation"] = pick(g.rng, []string{"default", "emoji", "eor", "phonebk", "pinyin", "standard", "search"})
		}
		if g.chance(50) {
			opts["sensitivity"] = pick(g.rng, []string{"base", "accent", "case", "variant"})
		}
		if g.chance(30) {
			opts["ignorePunctuation"] = g.chance(50)
		}
		if g.chance(30) {
			opts["numeric"] = g.chance(50)
		}
		if g.chance(30) {
			opts["caseFirst"] = pick(g.rng, []string{"upper", "lower", "false"})
		}
		if g.chance(20) {
			opts["localeMatcher"] = pick(g.rng, []string{"lookup", "best fit"})
		}
	}
	var args []any
	if method == "compare" {
		args = []any{g.poisonString(), g.poisonString()}
	}
	return diffNodeCase{ID: id, API: "Collator", Method: method, Locales: locales, Options: opts, Args: args}
}

func (g *diffGen) genDisplayNames(id int) diffNodeCase {
	locales := g.localeArg(true)
	opts := map[string]any{}

	if g.chance(12) {
		// Missing type or invalid type.
		if g.chance(50) {
			opts["style"] = "long" // missing type -> TypeError
		} else {
			opts["type"] = "bogus" // RangeError
		}
		return diffNodeCase{ID: id, API: "DisplayNames", Method: "of", Locales: locales, Options: opts, Args: []any{"en"}}
	}

	typ := pick(g.rng, []string{"language", "region", "script", "currency", "calendar", "dateTimeField"})
	opts["type"] = typ
	opts["style"] = pick(g.rng, []string{"long", "short", "narrow"})
	opts["fallback"] = pick(g.rng, []string{"code", "none"})
	if typ == "language" && g.chance(50) {
		opts["languageDisplay"] = pick(g.rng, []string{"dialect", "standard"})
	}
	if g.chance(20) {
		opts["localeMatcher"] = pick(g.rng, []string{"lookup", "best fit"})
	}

	var code any
	switch typ {
	case "language":
		code = pick(g.rng, []string{"en", "en-US", "fr-CA", "zh-Hans", "zh-Hans-CN", "sl-rozaj", "de-CH-1996", "und", "zz", "not_valid"})
	case "region":
		code = pick(g.rng, []string{"US", "JP", "GB", "DE", "001", "419", "ZZ", "XQ", "1234"})
	case "script":
		code = pick(g.rng, []string{"Latn", "Cyrl", "Hans", "Hant", "Arab", "Jpan", "Zzzz", "Qaaa", "Bad"})
	case "currency":
		code = pick(g.rng, []string{"USD", "EUR", "JPY", "GBP", "XAU", "XXX", "ZZZ", "12"})
	case "calendar":
		code = pick(g.rng, []string{"gregory", "japanese", "buddhist", "hebrew", "iso8601", "persian", "not_valid"})
	case "dateTimeField":
		code = pick(g.rng, []string{"era", "year", "quarter", "month", "weekOfYear", "weekday", "day", "hour", "minute", "second", "timeZoneName", "bogus"})
	}
	return diffNodeCase{ID: id, API: "DisplayNames", Method: "of", Locales: locales, Options: opts, Args: []any{code}}
}

func (g *diffGen) genLocale(id int) diffNodeCase {
	tag := g.singleLocaleTag(true)
	opts := map[string]any{}

	if g.chance(12) {
		switch g.rng.IntN(3) {
		case 0:
			opts["hourCycle"] = "h99"
		case 1:
			opts["caseFirst"] = "bogus"
		case 2:
			opts["region"] = "12345"
		}
	} else {
		if g.chance(30) {
			opts["calendar"] = pick(g.rng, []string{"gregory", "japanese", "iso8601", "hebrew"})
		}
		if g.chance(30) {
			opts["numberingSystem"] = pick(g.rng, []string{"latn", "arab", "arabext", "deva"})
		}
		if g.chance(30) {
			opts["hourCycle"] = pick(g.rng, []string{"h11", "h12", "h23", "h24"})
		}
		if g.chance(30) {
			opts["caseFirst"] = pick(g.rng, []string{"upper", "lower", "false"})
		}
		if g.chance(30) {
			opts["numeric"] = g.chance(50)
		}
		if g.chance(25) {
			opts["collation"] = pick(g.rng, []string{"phonebk", "pinyin", "emoji", "default"})
		}
		if g.chance(20) {
			opts["region"] = pick(g.rng, []string{"US", "GB", "JP", "DE"})
		}
	}
	if len(opts) == 0 && g.chance(50) {
		return diffNodeCase{ID: id, API: "Locale", Method: "inspect", Locales: tag, Options: jsUndef()}
	}
	return diffNodeCase{ID: id, API: "Locale", Method: "inspect", Locales: tag, Options: opts}
}

func generateDiffNodeCases(seed int64, count int, apis []string) []diffNodeCase {
	gens := make(map[string]*diffGen, len(apis))
	for _, api := range apis {
		gens[api] = newDiffGenForAPI(seed, api)
	}
	cases := make([]diffNodeCase, 0, count)
	for i := range count {
		api := apis[i%len(apis)]
		g := gens[api]
		var c diffNodeCase
		switch api {
		case "NumberFormat":
			c = g.genNumberFormat(i)
		case "PluralRules":
			c = g.genPluralRules(i)
		case "DateTimeFormat":
			c = g.genDateTimeFormat(i)
		case "ListFormat":
			c = g.genListFormat(i)
		case "RelativeTimeFormat":
			c = g.genRelativeTimeFormat(i)
		case "DurationFormat":
			c = g.genDurationFormat(i)
		case "Segmenter":
			c = g.genSegmenter(i)
		case "Collator":
			c = g.genCollator(i)
		case "DisplayNames":
			c = g.genDisplayNames(i)
		case "Locale":
			c = g.genLocale(i)
		default:
			panic("unhandled API: " + api)
		}
		cases = append(cases, c)
	}
	return cases
}

func jsonValuesEqual(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var va, vb any
	if err := json.Unmarshal(a, &va); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &vb); err != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

func diffResultsMatch(ekumaRes, nodeRes diffNodeResult) bool {
	if ekumaRes.OK != nodeRes.OK {
		return false
	}
	if !ekumaRes.OK {
		return ekumaRes.ErrorName == nodeRes.ErrorName
	}
	return jsonValuesEqual(ekumaRes.Value, nodeRes.Value)
}

// Helper utilities for the narrow documented allowlist predicates below.
func caseLocaleStrings(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, elem := range x {
			if s, ok := elem.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func caseOptionsMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func argString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		if x["$t"] == "u16" {
			if raw, ok := x["v"].([]uint16); ok {
				return string(utf16.Decode(raw))
			}
		}
	}
	return ""
}

func argFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	case map[string]any:
		if x["$t"] == "num" {
			switch x["v"] {
			case "-0":
				return math.Copysign(0, -1), true
			case "NaN":
				return math.NaN(), true
			case "Infinity":
				return math.Inf(1), true
			case "-Infinity":
				return math.Inf(-1), true
			}
		}
	}
	return 0, false
}

func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func containsDictionaryWordScript(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) ||
			unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) ||
			unicode.Is(unicode.Thai, r) ||
			unicode.Is(unicode.Khmer, r) ||
			unicode.Is(unicode.Myanmar, r) {
			return true
		}
	}
	return false
}

func hasLanguagePrefix(locales []string, lang string) bool {
	for _, loc := range locales {
		l := strings.ToLower(loc)
		if l == lang || strings.HasPrefix(l, lang+"-") {
			return true
		}
	}
	return false
}

// resolvedOptionsDiffsOnly returns true if both results are JSON objects whose keys/values
// are identical except for keys approved by allowDiff(key, ekumaVal, nodeVal).
func resolvedOptionsDiffsOnly(ekumaRes, nodeRes diffNodeResult, allowDiff func(key string, ev, nv any, eHas, nHas bool) bool) bool {
	var em, nm map[string]any
	if err := json.Unmarshal(ekumaRes.Value, &em); err != nil {
		return false
	}
	if err := json.Unmarshal(nodeRes.Value, &nm); err != nil {
		return false
	}
	seen := make(map[string]bool, len(em)+len(nm))
	diffCount := 0
	for k := range em {
		seen[k] = true
	}
	for k := range nm {
		seen[k] = true
	}
	for k := range seen {
		ev, eHas := em[k]
		nv, nHas := nm[k]
		if eHas && nHas && reflect.DeepEqual(ev, nv) {
			continue
		}
		if !allowDiff(k, ev, nv, eHas, nHas) {
			return false
		}
		diffCount++
	}
	return diffCount > 0
}

func isMoreSpecificLocaleTag(ekumaLoc, nodeLoc string) bool {
	if strings.HasPrefix(ekumaLoc, nodeLoc+"-") {
		return true
	}
	return false
}

// formatRangeToPartsLiteralMergeOnly reports whether two formatRangeToParts arrays produce
// the exact same concatenated string and non-literal parts, differing only in ICU merging
// adjacent endpoint literals (e.g. bidi marks or accounting ')') into the shared separator.
func formatRangeToPartsLiteralMergeOnly(ekumaRes, nodeRes diffNodeResult) bool {
	type part struct {
		Type   string `json:"type"`
		Value  string `json:"value"`
		Source string `json:"source"`
	}
	var ep, np []part
	if err := json.Unmarshal(ekumaRes.Value, &ep); err != nil {
		return false
	}
	if err := json.Unmarshal(nodeRes.Value, &np); err != nil {
		return false
	}
	var eb, nb strings.Builder
	var eNonLit, nNonLit []part
	for _, p := range ep {
		eb.WriteString(p.Value)
		if p.Type != "literal" {
			eNonLit = append(eNonLit, p)
		}
	}
	for _, p := range np {
		nb.WriteString(p.Value)
		if p.Type != "literal" {
			nNonLit = append(nNonLit, p)
		}
	}
	return eb.String() == nb.String() && reflect.DeepEqual(eNonLit, nNonLit)
}

// v8CompactPercentUnitTypeBug reports whether Node emitted type:"unit" where Ekuma emitted
// type:"percentSign" on compact percent formatToParts.
func v8CompactPercentUnitTypeBug(ekumaRes, nodeRes diffNodeResult) bool {
	type part struct {
		Type  string `json:"type"`
		Value string `json:"value"`
	}
	var ep, np []part
	if err := json.Unmarshal(ekumaRes.Value, &ep); err != nil {
		return false
	}
	if err := json.Unmarshal(nodeRes.Value, &np); err != nil {
		return false
	}
	if len(ep) != len(np) {
		return false
	}
	diff := false
	for i := range ep {
		if ep[i] == np[i] {
			continue
		}
		if ep[i].Value == np[i].Value && ep[i].Type == "percentSign" && np[i].Type == "unit" {
			diff = true
			continue
		}
		return false
	}
	return diff
}

func cldrMajorVersion(v string) (int, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	major, _, _ := strings.Cut(v, ".")
	n, err := strconv.Atoi(major)
	if err != nil {
		return 0, false
	}
	return n, true
}

func isNodeCLDROlderThan49(meta nodeVersionMeta) bool {
	major, ok := cldrMajorVersion(meta.CLDR)
	return ok && major < 49
}

func isNamedTimeZoneStyle(v any) bool {
	switch v {
	case "short", "long", "shortGeneric", "longGeneric":
		return true
	default:
		return false
	}
}

// isMetazoneOffsetDiff reports whether two DateTimeFormat outputs differ solely in a
// time zone name vs localized GMT offset (e.g. Ekuma's root metazone GMT / Greenwich Mean
// Time or extreme-date metazone name vs ICU's offset fallback).
func isMetazoneOffsetDiff(method string, ekumaRes, nodeRes diffNodeResult, allowEnglishRangeSpace bool) bool {
	normSpace := func(s string) string {
		if allowEnglishRangeSpace {
			return strings.ReplaceAll(s, " – ", "\u2009–\u2009")
		}
		return s
	}
	hasOffsetCue := func(s string) bool {
		return strings.Contains(s, "GMT") || strings.Contains(s, "UTC") ||
			strings.ContainsAny(s, "+-−±")
	}
	switch method {
	case "formatToParts", "formatRangeToParts":
		type part struct {
			Type   string `json:"type"`
			Value  string `json:"value"`
			Source string `json:"source"`
		}
		var ep, np []part
		if err := json.Unmarshal(ekumaRes.Value, &ep); err != nil {
			return false
		}
		if err := json.Unmarshal(nodeRes.Value, &np); err != nil {
			return false
		}
		if len(ep) != len(np) {
			return false
		}
		tzDiff := false
		for i := range ep {
			if ep[i] == np[i] {
				continue
			}
			if allowEnglishRangeSpace && ep[i].Type == "literal" && np[i].Type == "literal" &&
				ep[i].Source == "shared" && np[i].Source == "shared" &&
				normSpace(ep[i].Value) == np[i].Value {
				continue
			}
			if ep[i].Type == "timeZoneName" && np[i].Type == "timeZoneName" && ep[i].Source == np[i].Source &&
				(hasOffsetCue(ep[i].Value) || hasOffsetCue(np[i].Value)) {
				tzDiff = true
				continue
			}
			return false
		}
		return tzDiff
	case "format", "formatRange":
		var es, ns string
		if err := json.Unmarshal(ekumaRes.Value, &es); err != nil {
			return false
		}
		if err := json.Unmarshal(nodeRes.Value, &ns); err != nil {
			return false
		}
		es = normSpace(es)
		if es == ns {
			return false
		}
		// Find common prefix and suffix in runes; the differing span must be a zone
		// token where one side is an offset form (GMT/UTC/+/-/−/±).
		er, nr := []rune(es), []rune(ns)
		prefix := 0
		for prefix < len(er) && prefix < len(nr) && er[prefix] == nr[prefix] {
			prefix++
		}
		eEnd, nEnd := len(er), len(nr)
		for eEnd > prefix && nEnd > prefix && er[eEnd-1] == nr[nEnd-1] {
			eEnd--
			nEnd--
		}
		eDiff := string(er[prefix:eEnd])
		nDiff := string(nr[prefix:nEnd])
		return hasOffsetCue(eDiff) || hasOffsetCue(nDiff)
	default:
		return false
	}
}

func formatRangeEnglishSpaceOnly(method string, ekumaRes, nodeRes diffNodeResult) bool {
	switch method {
	case "formatRange":
		var es, ns string
		if err := json.Unmarshal(ekumaRes.Value, &es); err != nil {
			return false
		}
		if err := json.Unmarshal(nodeRes.Value, &ns); err != nil {
			return false
		}
		return es != ns && strings.ReplaceAll(es, " – ", "\u2009–\u2009") == ns
	case "formatRangeToParts":
		type part struct {
			Type   string `json:"type"`
			Value  string `json:"value"`
			Source string `json:"source"`
		}
		var ep, np []part
		if err := json.Unmarshal(ekumaRes.Value, &ep); err != nil {
			return false
		}
		if err := json.Unmarshal(nodeRes.Value, &np); err != nil {
			return false
		}
		if len(ep) != len(np) {
			return false
		}
		diff := false
		for i := range ep {
			if ep[i] == np[i] {
				continue
			}
			if ep[i].Type == "literal" && np[i].Type == "literal" &&
				ep[i].Source == "shared" && np[i].Source == "shared" &&
				strings.ReplaceAll(ep[i].Value, " – ", "\u2009–\u2009") == np[i].Value {
				diff = true
				continue
			}
			return false
		}
		return diff
	default:
		return false
	}
}

func stripPunctAndSpace(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// formatRangePunctuationOrSpaceOnly reports whether two DateTimeFormat formatRange or
// formatRangeToParts outputs share the exact same formatted date/time components and
// differ only in interval-pattern punctuation or spacing (e.g. Serbian trailing '.' in
// "19–24." vs "19–24", or separator literal boundaries).
func formatRangePunctuationOrSpaceOnly(method string, ekumaRes, nodeRes diffNodeResult) bool {
	switch method {
	case "formatRange":
		var es, ns string
		if err := json.Unmarshal(ekumaRes.Value, &es); err != nil {
			return false
		}
		if err := json.Unmarshal(nodeRes.Value, &ns); err != nil {
			return false
		}
		se, sn := stripPunctAndSpace(es), stripPunctAndSpace(ns)
		return es != ns && se != "" && se == sn
	case "formatRangeToParts":
		type part struct {
			Type   string `json:"type"`
			Value  string `json:"value"`
			Source string `json:"source"`
		}
		var ep, np []part
		if err := json.Unmarshal(ekumaRes.Value, &ep); err != nil {
			return false
		}
		if err := json.Unmarshal(nodeRes.Value, &np); err != nil {
			return false
		}
		var eNonLit, nNonLit []part
		for _, p := range ep {
			if p.Type != "literal" {
				eNonLit = append(eNonLit, p)
			} else if stripPunctAndSpace(p.Value) != "" {
				// Non-punctuation literal text (e.g. "at", "del", "ב") must match too.
				eNonLit = append(eNonLit, part{Type: "litword", Value: stripPunctAndSpace(p.Value), Source: p.Source})
			}
		}
		for _, p := range np {
			if p.Type != "literal" {
				nNonLit = append(nNonLit, p)
			} else if stripPunctAndSpace(p.Value) != "" {
				nNonLit = append(nNonLit, part{Type: "litword", Value: stripPunctAndSpace(p.Value), Source: p.Source})
			}
		}
		return len(eNonLit) > 0 && reflect.DeepEqual(eNonLit, nNonLit)
	default:
		return false
	}
}

func hasExtremeTimestamp(args []any) bool {
	for _, a := range args {
		if f, ok := argFloat(a); ok && (f < 0 || f >= 8640000000000000) {
			return true
		}
	}
	return false
}

// classifyDocumentedDiff returns a short named reason if a mismatch between Ekuma and Node/V8
// matches one of the documented intentional differences in README.md or
// internal/builtin/intl/pluralrules.go, or a narrow known Node/ICU version-drift or
// implementation-defined AvailableLocales difference. Returns "" for unexpected mismatches.
func classifyDocumentedDiff(c diffNodeCase, ekumaRes, nodeRes diffNodeResult, meta nodeVersionMeta) string {
	// Only classify normal-value differences (both engines succeeded) for documented rules.
	if !ekumaRes.OK || !nodeRes.OK {
		return ""
	}
	locales := caseLocaleStrings(c.Locales)
	opts := caseOptionsMap(c.Options)
	nodeOlderThanCLDR49 := isNodeCLDROlderThan49(meta)

	// Rule 7 (README.md): Best-fit locale matching keeps the lookup match of a request whose
	// script is too far from every available locale, such as ha for ha-Arab, where ICU selects
	// the default locale.
	if c.API != "Locale" && opts["localeMatcher"] != "lookup" {
		for _, loc := range locales {
			if strings.EqualFold(loc, "ha-Arab") {
				return "best-fit-script-distance (README.md)"
			}
		}
	}

	// Implementation-defined AvailableLocales: Ekuma includes CLDR root "und", whereas V8/ICU
	// omits "und" and falls back to the default locale (en-US).
	if c.API != "Locale" && len(locales) == 1 && strings.EqualFold(locales[0], "und") {
		return "available-locales-und-root (Ekuma CLDR root vs V8 default)"
	}

	switch c.API {
	case "NumberFormat":
		// Implementation-defined AvailableLocales granularity (e.g. ca-ES-valencia vs ca-ES).
		if c.Method == "resolvedOptions" {
			if resolvedOptionsDiffsOnly(ekumaRes, nodeRes, func(k string, ev, nv any, eHas, nHas bool) bool {
				es, eOK := ev.(string)
				ns, nOK := nv.(string)
				return k == "locale" && eHas && nHas && eOK && nOK && isMoreSpecificLocaleTag(es, ns)
			}) {
				return "available-locales-granularity (NumberFormat.resolvedOptions)"
			}
		}
		// V8/ICU loses precision on huge BigInt (> 2^53) when selecting unit plural category
		// (e.g. Russian 123...890 -> Ekuma "many" vs V8 "few").
		if (c.Method == "format" || c.Method == "formatToParts") && opts["style"] == "unit" && len(c.Args) == 1 {
			if m, ok := c.Args[0].(map[string]any); ok && m["$t"] == "bigint" {
				if s, _ := m["v"].(string); len(strings.TrimPrefix(s, "-")) > 15 {
					return "v8-bigint-unit-plural-precision"
				}
			}
		}
		// ICU collapses percentSign into a shared unit part on compact percent ranges and
		// attributes Arabic U+061C ALM differently (see intl/testdata/diff-known.txt).
		if (c.Method == "formatRange" || c.Method == "formatRangeToParts") &&
			opts["style"] == "percent" && opts["notation"] == "compact" {
			return "icu-compact-percent-range-collapse"
		}
		// V8/ICU emits type:"unit" instead of type:"percentSign" on compact percent formatToParts.
		if c.Method == "formatToParts" && opts["style"] == "percent" && opts["notation"] == "compact" &&
			v8CompactPercentUnitTypeBug(ekumaRes, nodeRes) {
			return "v8-compact-percent-unit-part-type"
		}
		// ICU merges adjacent endpoint literals (bidi controls, accounting ')') into the
		// shared range separator part even though the formatted text is identical
		// (see intl/testdata/diff-known.txt).
		if c.Method == "formatRangeToParts" && formatRangeToPartsLiteralMergeOnly(ekumaRes, nodeRes) {
			return "icu-formatRangeToParts-separator-literal-merge (diff-known.txt)"
		}
		// CLDR 49 vs Node CLDR < 49: Persian (fa) currency accounting pattern moved currency
		// symbol after the number.
		if nodeOlderThanCLDR49 && opts["style"] == "currency" && opts["currencySign"] == "accounting" && hasLanguagePrefix(locales, "fa") {
			return "cldr49-drift-fa-currency-accounting"
		}

	case "PluralRules":
		// Rule 1 (internal/builtin/intl/pluralrules.go): selectRange on opposite-sign
		// equal-magnitude inputs (e.g. -1 vs 1, -0 vs 0) follows ECMA-402 ResolvePluralRange
		// step 8 (unsigned [[FormattedString]]).
		if c.Method == "selectRange" && len(c.Args) == 2 {
			a, okA := argFloat(c.Args[0])
			b, okB := argFloat(c.Args[1])
			if okA && okB && !math.IsNaN(a) && !math.IsNaN(b) && !math.IsInf(a, 0) && !math.IsInf(b, 0) {
				if math.Abs(a) == math.Abs(b) && math.Signbit(a) != math.Signbit(b) {
					return "pluralrules-selectRange-unsigned-identity (pluralrules.go)"
				}
			}
		}
		// V8 includes "jbo" (canonical form of "art-lojban") in PluralRules AvailableLocales
		// even though CLDR has no main locale for jbo; Ekuma falls back to default locale.
		if hasLanguagePrefix(locales, "art-lojban") || hasLanguagePrefix(locales, "jbo") {
			return "available-locales-jbo-pluralrules"
		}
		// Implementation-defined AvailableLocales granularity in PluralRules (V8 strips to
		// language-only tags like "pl", "fr", "sr"), plus V8 omitting
		// minimumFractionDigits/maximumFractionDigits (0, 0) on compact PluralRules.
		if c.Method == "resolvedOptions" {
			if resolvedOptionsDiffsOnly(ekumaRes, nodeRes, func(k string, ev, nv any, eHas, nHas bool) bool {
				if k == "locale" && eHas && nHas {
					es, eOK := ev.(string)
					ns, nOK := nv.(string)
					return eOK && nOK && isMoreSpecificLocaleTag(es, ns)
				}
				if (k == "minimumFractionDigits" || k == "maximumFractionDigits") &&
					opts["notation"] == "compact" && eHas && !nHas && ev == float64(0) {
					return true
				}
				return false
			}) {
				return "pluralrules-resolvedOptions-locale-or-v8-compact-digits"
			}
		}

	case "RelativeTimeFormat":
		// Ekuma follows ECMA-402 PartitionRelativeTimePattern step 10 (ToString(value) lookup
		// for numeric: "auto"), whereas ICU rounds non-integer/subnormal values (e.g. 5e-324,
		// 1e-308, 1.005) before checking named relative time strings ("now", "next week").
		if opts["numeric"] == "auto" && len(c.Args) >= 1 {
			if f, ok := argFloat(c.Args[0]); ok && !math.IsNaN(f) && !math.IsInf(f, 0) && f != math.Trunc(f) {
				return "icu-relativetime-auto-rounds-noninteger"
			}
		}

	case "Collator":
		// Rule 2 (README.md): In root collation, Ekuma sorts Han by code point and ICU sorts
		// by radical and stroke.
		if len(c.Args) == 2 {
			s0, s1 := argString(c.Args[0]), argString(c.Args[1])
			if containsHan(s0) && containsHan(s1) &&
				!hasLanguagePrefix(locales, "zh") &&
				!hasLanguagePrefix(locales, "ja") &&
				!hasLanguagePrefix(locales, "ko") {
				return "collator-root-han-order (README.md)"
			}
		}
		if c.Method == "resolvedOptions" {
			if resolvedOptionsDiffsOnly(ekumaRes, nodeRes, func(k string, ev, nv any, eHas, nHas bool) bool {
				es, eOK := ev.(string)
				ns, nOK := nv.(string)
				if !eHas || !nHas || !eOK || !nOK {
					return false
				}
				switch k {
				case "locale":
					eBase, eExt, _ := strings.Cut(es, "-u-")
					nBase, nExt, _ := strings.Cut(ns, "-u-")
					baseOK := eBase == nBase || isMoreSpecificLocaleTag(eBase, nBase)
					if !baseOK {
						return false
					}
					if eExt == nExt {
						return true
					}
					// V8 leaks options.collation into resolvedOptions().locale (e.g. "th" + {collation:"eor"} -> "th-u-co-eor")
					// and retains -u-co-* in locale even when usage:"search" discards collation.
					if optCo, _ := opts["collation"].(string); optCo != "" && strings.Contains(nExt, "co-"+optCo) && !strings.Contains(eExt, "co-"+optCo) {
						return true
					}
					if opts["usage"] == "search" && strings.Contains(nExt, "co-") && !strings.Contains(eExt, "co-") {
						return true
					}
				case "collation":
					// V8 resolves default collation on zh to its concrete default ("pinyin" / "stroke").
					if ev == "default" && hasLanguagePrefix(locales, "zh") && (nv == "pinyin" || nv == "stroke") {
						return true
					}
				}
				return false
			}) {
				return "collator-resolvedOptions-locale-or-v8-collation-option"
			}
		}

	case "Segmenter":
		// Rule 3 (README.md): Dictionary word boundaries for CJK/Thai/Khmer/Burmese across
		// locales, and Greek sentence breaks at '?'.
		if len(c.Args) == 1 {
			s := argString(c.Args[0])
			gran, _ := opts["granularity"].(string)
			if gran == "word" && containsDictionaryWordScript(s) {
				return "segmenter-dictionary-word-boundaries (README.md)"
			}
			if gran == "sentence" && hasLanguagePrefix(locales, "el") && strings.Contains(s, "?") {
				return "segmenter-greek-sentence-question-mark (README.md)"
			}
		}

	case "DisplayNames":
		// Rule 4 (README.md): DisplayNames uses a regular CLDR variant's canonical subtag when
		// the display locale has no translation, and canonical language code (or undefined with
		// fallback: "none") for untranslated subtags.
		if len(c.Args) == 1 {
			code := argString(c.Args[0])
			typ, _ := opts["type"].(string)
			if typ == "language" && (strings.Contains(code, "-rozaj") || strings.Contains(code, "-1996") || code == "zz" || code == "und") {
				return "displaynames-canonical-subtag-fallback (README.md)"
			}
			if typ == "region" && code == "XQ" {
				return "displaynames-canonical-subtag-fallback (README.md)"
			}
			if typ == "script" && code == "Qaaa" {
				return "displaynames-canonical-subtag-fallback (README.md)"
			}
			if typ == "currency" && code == "ZZZ" {
				return "displaynames-canonical-subtag-fallback (README.md)"
			}
			// CLDR 49 vs Node CLDR < 49: Thai iso8601 calendar display name updated.
			if nodeOlderThanCLDR49 && typ == "calendar" && code == "iso8601" && hasLanguagePrefix(locales, "th") {
				return "cldr49-drift-th-calendar-iso8601"
			}
		}

	case "DurationFormat":
		// Rule 5 (README.md): DurationFormat separates digital-style fields per CLDR duration
		// patterns (e.g. Serbian 'sr' / legacy alias 'sh' using '.' where ICU uses ':').
		if opts["style"] == "digital" && (hasLanguagePrefix(locales, "sr") || hasLanguagePrefix(locales, "sh")) {
			return "durationformat-digital-separator (README.md)"
		}
		// CLDR 49 vs Node CLDR < 49: Hebrew (he) unit-long end list pattern changed from
		// "{0} ו{1}" to "{0}, {1}".
		if nodeOlderThanCLDR49 && opts["style"] == "long" && hasLanguagePrefix(locales, "he") {
			return "cldr49-drift-he-unit-long-list"
		}

	case "DateTimeFormat":
		// Rule 6 (README.md): Root metazone name resolution (e.g. London winter GMT) and
		// formatRange interval pattern selection from resolved single-date patterns.
		hasNamedTZ := isNamedTimeZoneStyle(opts["timeZoneName"]) || opts["timeStyle"] == "long" || opts["timeStyle"] == "full"
		if tz, _ := opts["timeZone"].(string); tz == "Europe/London" &&
			hasNamedTZ &&
			isMetazoneOffsetDiff(c.Method, ekumaRes, nodeRes, c.Method == "formatRange" || c.Method == "formatRangeToParts") {
			return "datetimeformat-root-metazone (README.md)"
		}
		if c.Method == "formatRange" || c.Method == "formatRangeToParts" {
			if formatRangeEnglishSpaceOnly(c.Method, ekumaRes, nodeRes) {
				return "datetimeformat-formatRange-en-space (README.md)"
			}
			if c.Method == "formatRangeToParts" && formatRangeToPartsLiteralMergeOnly(ekumaRes, nodeRes) {
				return "datetimeformat-formatRangeToParts-literal-merge"
			}
			if hasNamedTZ && hasExtremeTimestamp(c.Args) && isMetazoneOffsetDiff(c.Method, ekumaRes, nodeRes, true) {
				return "datetimeformat-formatRange-extreme-date-metazone"
			}
			if formatRangePunctuationOrSpaceOnly(c.Method, ekumaRes, nodeRes) {
				return "datetimeformat-formatRange-punctuation-or-space (README.md)"
			}
		}
		// Ekuma returns modern canonical IANA time zone names (Asia/Kolkata), whereas ICU
		// returns legacy CLDR zone IDs (Asia/Calcutta); see intl/testdata/diff-known.txt.
		if c.Method == "resolvedOptions" {
			if resolvedOptionsDiffsOnly(ekumaRes, nodeRes, func(k string, ev, nv any, eHas, nHas bool) bool {
				return k == "timeZone" && eHas && nHas && ev == "Asia/Kolkata" && nv == "Asia/Calcutta"
			}) {
				return "iana-canonical-timezone-vs-icu-legacy (diff-known.txt)"
			}
		}
		// CLDR 49 vs Node CLDR < 49: Serbian Latin (sr-Latn) weekday+day+month separator
		// changed from ", " to " ".
		if nodeOlderThanCLDR49 && hasLanguagePrefix(locales, "sr") && opts["weekday"] != nil {
			return "cldr49-drift-sr-weekday-separator"
		}
	}

	return ""
}

func runEkumaDiffBatch(t *testing.T, inputJSON []byte) []diffNodeResult {
	t.Helper()
	var vm ekuma.VM
	if err := vm.SetLocale("en-US"); err != nil {
		t.Fatal(err)
	}
	vm.SetTimeZone(time.UTC)
	if err := vm.Global().Set(t.Context(), "__diffInputJSON", vm.ValueOf(string(inputJSON))); err != nil {
		t.Fatal(err)
	}
	raw := evalLocale(t, vm.InitialRealm(), diffNodeRunnerJS+"\nrunDiffBatch(__diffInputJSON);")
	var results []diffNodeResult
	if err := json.Unmarshal([]byte(raw), &results); err != nil {
		t.Fatalf("failed to unmarshal Ekuma diff batch results: %v", err)
	}
	return results
}

func runNodeDiffBatch(t *testing.T, nodeBin string, inputJSON []byte) nodeBatchOutput {
	t.Helper()
	nodeScript := diffNodeRunnerJS + `
const fs = require("fs");
const input = fs.readFileSync(0, "utf8");
const results = JSON.parse(runDiffBatch(input));
process.stdout.write(JSON.stringify({
	meta: {
		node: process.version || "",
		icu: (process.versions && process.versions.icu) || "",
		cldr: (process.versions && process.versions.cldr) || "",
	},
	results,
}));
`
	cmd := exec.CommandContext(t.Context(), nodeBin, "-e", nodeScript)
	cmd.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=en_US.UTF-8")
	cmd.Stdin = bytes.NewReader(inputJSON)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node (%s) failed: %v\nstderr:\n%s", nodeBin, err, stderr.String())
	}
	var out nodeBatchOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("failed to unmarshal Node diff batch results: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}
	return out
}

func formatDiffResult(r diffNodeResult) string {
	if r.OK {
		return "OK " + string(r.Value)
	}
	return fmt.Sprintf("ERR %s (%s)", r.ErrorName, r.Message)
}

func TestIntlDiffNode(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping TestIntlDiffNode in -short mode")
	}
	envDiff := strings.TrimSpace(os.Getenv("EKUMA_NODE_DIFF"))
	envNode := strings.TrimSpace(os.Getenv("EKUMA_NODE"))
	if (envDiff == "" || envDiff == "0") && envNode == "" {
		t.Skip("set EKUMA_NODE_DIFF=1 or EKUMA_NODE=/path/to/node to run differential Intl fuzzing against Node.js")
	}

	var nodeBin string
	if envNode != "" {
		var err error
		nodeBin, err = exec.LookPath(envNode)
		if err != nil {
			t.Fatalf("EKUMA_NODE=%q is not executable: %v", envNode, err)
		}
	} else {
		var err error
		nodeBin, err = exec.LookPath("node")
		if err != nil {
			t.Fatalf("EKUMA_NODE_DIFF is set, but node was not found in PATH (set EKUMA_NODE to override): %v", err)
		}
	}

	if *flagIntlDiffCases <= 0 {
		t.Fatalf("-intl.diff.cases must be > 0, got %d", *flagIntlDiffCases)
	}
	apis, err := parseDiffNodeAPIs(*flagIntlDiffAPI)
	if err != nil {
		t.Fatal(err)
	}

	cases := generateDiffNodeCases(*flagIntlDiffSeed, *flagIntlDiffCases, apis)
	inputJSON, err := json.Marshal(cases)
	if err != nil {
		t.Fatalf("marshal cases: %v", err)
	}

	ekumaResults := runEkumaDiffBatch(t, inputJSON)
	nodeOut := runNodeDiffBatch(t, nodeBin, inputJSON)

	if len(ekumaResults) != len(cases) {
		t.Fatalf("Ekuma returned %d results for %d cases", len(ekumaResults), len(cases))
	}
	if len(nodeOut.Results) != len(cases) {
		t.Fatalf("Node returned %d results for %d cases", len(nodeOut.Results), len(cases))
	}

	var matched, allowlisted, mismatched int
	allowCounts := map[string]int{}
	const maxLoggedMismatches = 25

	for i, c := range cases {
		er := ekumaResults[i]
		nr := nodeOut.Results[i]
		if diffResultsMatch(er, nr) {
			matched++
			continue
		}
		if reason := classifyDocumentedDiff(c, er, nr, nodeOut.Meta); reason != "" {
			allowlisted++
			allowCounts[reason]++
			continue
		}
		mismatched++
		if mismatched <= maxLoggedMismatches {
			caseJSON, _ := json.Marshal(c)
			repro := fmt.Sprintf("EKUMA_NODE_DIFF=1 go test -count=1 -v -run '^TestIntlDiffNode$' ./intl -intl.diff.seed=%d -intl.diff.cases=%d -intl.diff.api=%s",
				*flagIntlDiffSeed, *flagIntlDiffCases, c.API)
			t.Errorf("mismatch #%d (case %d, %s.%s):\n  repro: %s\n  node:  %s (ICU %s, CLDR %s) vs Ekuma (CLDR 49 / ICU 79.1)\n  input: %s\n  ekuma: %s\n  node:  %s",
				mismatched, c.ID, c.API, c.Method, repro,
				nodeOut.Meta.Node, nodeOut.Meta.ICU, nodeOut.Meta.CLDR,
				string(caseJSON), formatDiffResult(er), formatDiffResult(nr))
		}
	}

	if mismatched > maxLoggedMismatches {
		t.Errorf("... and %d more mismatches omitted", mismatched-maxLoggedMismatches)
	}

	t.Logf("TestIntlDiffNode summary: node=%s icu=%s cldr=%s (Ekuma CLDR 49 / ICU 79.1) seed=%d total=%d matched=%d allowlisted=%d mismatched=%d",
		nodeOut.Meta.Node, nodeOut.Meta.ICU, nodeOut.Meta.CLDR,
		*flagIntlDiffSeed, len(cases), matched, allowlisted, mismatched)

	if len(allowCounts) > 0 {
		reasons := make([]string, 0, len(allowCounts))
		for r := range allowCounts {
			reasons = append(reasons, r)
		}
		slices.Sort(reasons)
		for _, r := range reasons {
			t.Logf("  allowlisted [%d]: %s", allowCounts[r], r)
		}
	}
}

func TestGenerateDiffNodeCasesPerAPIReproducible(t *testing.T) {
	const seed int64 = 42
	const total = 500
	unfiltered := generateDiffNodeCases(seed, total, allDiffNodeAPIs)

	for _, api := range []string{"DateTimeFormat", "Collator", "NumberFormat"} {
		var fromUnfiltered []diffNodeCase
		for _, c := range unfiltered {
			if c.API == api {
				c.ID = 0
				fromUnfiltered = append(fromUnfiltered, c)
			}
		}
		if len(fromUnfiltered) == 0 {
			t.Fatalf("no %s cases in unfiltered run", api)
		}
		filtered := generateDiffNodeCases(seed, len(fromUnfiltered), []string{api})
		for i := range filtered {
			filtered[i].ID = 0
		}
		if !reflect.DeepEqual(fromUnfiltered, filtered) {
			t.Fatalf("filtered -intl.diff.api=%s cases diverged from unfiltered run", api)
		}
	}
}

func TestClassifyDocumentedDiffTightAllowlists(t *testing.T) {
	meta48 := nodeVersionMeta{Node: "v26.8.1", ICU: "78.3", CLDR: "48.0"}
	meta49 := nodeVersionMeta{Node: "v27.0.0", ICU: "79.1", CLDR: "49.0"}
	metaEmpty := nodeVersionMeta{}

	okJSON := func(v any) diffNodeResult {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return diffNodeResult{OK: true, Value: b}
	}

	// 1. cldr49-drift-* rules must be gated on Node CLDR < 49.
	cldrDriftCases := []struct {
		name string
		c    diffNodeCase
		e, n diffNodeResult
	}{
		{
			name: "fa-currency-accounting",
			c: diffNodeCase{
				API: "NumberFormat", Method: "format", Locales: "fa-IR",
				Options: map[string]any{"style": "currency", "currency": "USD", "currencySign": "accounting"},
				Args:    []any{-10},
			},
			e: okJSON("($10)"),
			n: okJSON("$(10)"),
		},
		{
			name: "th-calendar-iso8601",
			c: diffNodeCase{
				API: "DisplayNames", Method: "of", Locales: "th-TH",
				Options: map[string]any{"type": "calendar"},
				Args:    []any{"iso8601"},
			},
			e: okJSON("new"),
			n: okJSON("old"),
		},
		{
			name: "he-unit-long-list",
			c: diffNodeCase{
				API: "DurationFormat", Method: "format", Locales: "he-IL",
				Options: map[string]any{"style": "long"},
			},
			e: okJSON("a, b"),
			n: okJSON("a וb"),
		},
		{
			name: "sr-weekday-separator",
			c: diffNodeCase{
				API: "DateTimeFormat", Method: "format", Locales: "sr-Latn-RS",
				Options: map[string]any{"weekday": "short", "day": "numeric", "month": "short"},
			},
			e: okJSON("pon 1. jan"),
			n: okJSON("pon, 1. jan"),
		},
	}
	for _, tc := range cldrDriftCases {
		if got := classifyDocumentedDiff(tc.c, tc.e, tc.n, meta48); got == "" {
			t.Errorf("%s: expected allowlist match for CLDR 48.0, got empty", tc.name)
		}
		if got := classifyDocumentedDiff(tc.c, tc.e, tc.n, meta49); got != "" {
			t.Errorf("%s: expected no allowlist match for CLDR 49.0, got %q", tc.name, got)
		}
		if got := classifyDocumentedDiff(tc.c, tc.e, tc.n, metaEmpty); got != "" {
			t.Errorf("%s: expected no allowlist match for unknown CLDR, got %q", tc.name, got)
		}
	}

	// 2. Collator root Han ordering requires Han in BOTH strings.
	collHanBoth := diffNodeCase{
		API: "Collator", Method: "compare", Locales: "en-US", Options: map[string]any{},
		Args: []any{"一二", "漢字"},
	}
	if got := classifyDocumentedDiff(collHanBoth, okJSON(-1), okJSON(1), meta48); got == "" {
		t.Errorf("Collator Han vs Han: expected allowlist match")
	}
	collHanASCII := diffNodeCase{
		API: "Collator", Method: "compare", Locales: "en-US", Options: map[string]any{},
		Args: []any{"漢字", "hello"},
	}
	if got := classifyDocumentedDiff(collHanASCII, okJSON(-1), okJSON(1), meta48); got != "" {
		t.Errorf("Collator Han vs ASCII: expected no allowlist match, got %q", got)
	}

	// 3. DateTimeFormat Europe/London root metazone must not mask shortOffset/longOffset or date-field bugs.
	londonShort := diffNodeCase{
		API: "DateTimeFormat", Method: "format", Locales: "de-DE",
		Options: map[string]any{"timeZone": "Europe/London", "timeZoneName": "short"},
	}
	if got := classifyDocumentedDiff(londonShort, okJSON("15.01.2024, GMT"), okJSON("15.01.2024, GMT+0"), meta48); got == "" {
		t.Errorf("Europe/London short zone diff: expected allowlist match")
	}
	if got := classifyDocumentedDiff(londonShort, okJSON("15.01.2024, GMT"), okJSON("16.01.2024, GMT"), meta48); got != "" {
		t.Errorf("Europe/London date-field bug: expected no allowlist match, got %q", got)
	}
	londonShortOffset := diffNodeCase{
		API: "DateTimeFormat", Method: "format", Locales: "de-DE",
		Options: map[string]any{"timeZone": "Europe/London", "timeZoneName": "shortOffset"},
	}
	if got := classifyDocumentedDiff(londonShortOffset, okJSON("15.01.2024, GMT+0"), okJSON("15.01.2024, GMT+1"), meta48); got != "" {
		t.Errorf("Europe/London shortOffset: expected no allowlist match, got %q", got)
	}

	// 4. DateTimeFormat.formatRange must allow narrow spacing/punctuation diffs but reject real bugs.
	frCase := diffNodeCase{
		API: "DateTimeFormat", Method: "formatRange", Locales: "en-US",
		Options: map[string]any{"day": "numeric"},
		Args:    []any{float64(-2208988800000), float64(-8640000000000000)},
	}
	if got := classifyDocumentedDiff(frCase, okJSON("12/31/1899 AD – 4/19/271822 BC"), okJSON("12/31/1899 AD\u2009–\u20094/19/271822 BC"), meta48); got == "" {
		t.Errorf("formatRange en space diff: expected allowlist match")
	}
	if got := classifyDocumentedDiff(frCase, okJSON("31 – 19"), okJSON("12/31/1899 AD\u2009–\u20094/19/271822 BC"), meta48); got != "" {
		t.Errorf("formatRange missing era/year/month bug: expected no allowlist match, got %q", got)
	}
	if got := classifyDocumentedDiff(frCase, okJSON("1/5/2025 – 4/4/2026"), okJSON("1/6/2025 – 4/4/2026"), meta48); got != "" {
		t.Errorf("formatRange wrong day bug: expected no allowlist match, got %q", got)
	}
}
