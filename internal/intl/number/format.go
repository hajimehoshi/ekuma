// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package number

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/cache"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/intl/plural"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Options holds the resolved options of an Intl.NumberFormat.
type Options struct {
	// Locale is the CLDR locale whose data is used.
	Locale locale.CLDR
	// NumberingSystem is the numbering system, one with digits.
	NumberingSystem string
	// Style is "decimal", "percent", "currency" or "unit".
	Style string
	// Currency is the currency code in upper case for the style "currency".
	Currency string
	// CurrencyDisplay is "code", "symbol", "narrowSymbol" or "name".
	CurrencyDisplay string
	// CurrencySign is "standard" or "accounting".
	CurrencySign string
	// Unit is the unit identifier for the style "unit".
	Unit string
	// UnitDisplay is "short", "narrow" or "long".
	UnitDisplay string
	// Notation is "standard", "scientific", "engineering" or "compact".
	Notation string
	// CompactDisplay is "short" or "long".
	CompactDisplay string
	// UseGrouping is "always", "auto", "min2", or empty for no grouping.
	UseGrouping string
	// SignDisplay is "auto", "never", "always", "exceptZero" or "negative".
	SignDisplay string
	// UnicodeVersion selects the Unicode version when HasUnicodeVersion is true.
	UnicodeVersion    unicodeversion.Version
	HasUnicodeVersion bool
	Digits
}

// Part is a part of a formatted number.
type Part struct {
	Type  string
	Value wtf8.BackedString
}

// maxPartSlice bounds the length of a []Part slice against makeslice byte-size overflow.
// Part holds a string (2 words) and a wtf8.BackedString (3 words), totaling 5 words.
const maxPartSlice = math.MaxInt / (5 * (strconv.IntSize / 8))

// Formatter formats numbers as an Intl.NumberFormat does.
type Formatter struct {
	o   *Options
	d   *localeData
	ver unicodeversion.Version
	// pluralLocale is the CLDR locale for plural rules.
	pluralLocale locale.CLDR

	decimal, group, minus, plus, percent, approximately, exponential, infinity, nan string
	digits                                                                          []string
	minGrouping                                                                     int
	// standard is the pattern of the style for standard notation.
	standard *pattern
	// compact holds the compact patterns, when the notation is compact.
	compact *compact
	// currency is the currency string for the style "currency" with a currency display other
	// than "name".
	currency string
	// currencySpaceBefore and currencySpaceAfter cache CLDR "B" and "b" currency spacing.
	currencySpaceBefore, currencySpaceAfter string
	// compactPatterns caches parsed compact patterns (after applying standard affixes).
	compactPatterns map[string]*pattern
}

type formatterKey struct {
	locale          locale.CLDR
	numberingSystem string
	style           string
	currency        string
	currencyDisplay string
	currencySign    string
	notation        string
	compactDisplay  string
	useGrouping     string
	unicodeVersion  unicodeversion.Version
}

const maxNumberFormatterCache = 128

var numberFormatterCache = cache.TwoGen[formatterKey, Formatter]{
	Max: maxNumberFormatterCache,
}

func lookupNumberFormatterCache(k formatterKey) (Formatter, bool) {
	return numberFormatterCache.Get(k)
}

func storeNumberFormatterCache(k formatterKey, f Formatter) Formatter {
	return numberFormatterCache.Store(k, f)
}

// NewFormatter returns a formatter with the options o.
func NewFormatter(o *Options) *Formatter {
	ver := unicodeversion.Default()
	if o.HasUnicodeVersion {
		ver = o.UnicodeVersion
	}
	k := formatterKey{
		locale:          o.Locale,
		numberingSystem: o.NumberingSystem,
		style:           o.Style,
		currency:        o.Currency,
		currencyDisplay: o.CurrencyDisplay,
		currencySign:    o.CurrencySign,
		notation:        o.Notation,
		compactDisplay:  o.CompactDisplay,
		useGrouping:     o.UseGrouping,
		unicodeVersion:  ver,
	}
	if tmpl, ok := lookupNumberFormatterCache(k); ok {
		tmpl.o = o
		return &tmpl
	}
	k = formatterKey{
		//ekuma:bounded-stdlib clones bounded CLDR formatter cache keys on miss
		locale: locale.CLDR(strings.Clone(string(o.Locale))),
		//ekuma:bounded-stdlib clones bounded CLDR formatter cache keys on miss
		numberingSystem: strings.Clone(o.NumberingSystem),
		//ekuma:bounded-stdlib clones bounded CLDR formatter cache keys on miss
		style: strings.Clone(o.Style),
		//ekuma:bounded-stdlib clones bounded CLDR formatter cache keys on miss
		currency: strings.Clone(o.Currency),
		//ekuma:bounded-stdlib clones bounded CLDR formatter cache keys on miss
		currencyDisplay: strings.Clone(o.CurrencyDisplay),
		//ekuma:bounded-stdlib clones bounded CLDR formatter cache keys on miss
		currencySign: strings.Clone(o.CurrencySign),
		//ekuma:bounded-stdlib clones bounded CLDR formatter cache keys on miss
		notation: strings.Clone(o.Notation),
		//ekuma:bounded-stdlib clones bounded CLDR formatter cache keys on miss
		compactDisplay: strings.Clone(o.CompactDisplay),
		//ekuma:bounded-stdlib clones bounded CLDR formatter cache keys on miss
		useGrouping:    strings.Clone(o.UseGrouping),
		unicodeVersion: ver,
	}
	d := newLocaleData(k.locale, k.numberingSystem)
	f := Formatter{
		d:             d,
		ver:           ver,
		pluralLocale:  d.chain[0],
		decimal:       d.number("d"),
		group:         d.number("g"),
		minus:         d.number("-"),
		plus:          d.number("+"),
		percent:       d.number("p"),
		approximately: d.number("~"),
		exponential:   d.number("e"),
		infinity:      d.number("i"),
		nan:           d.number("n"),
	}
	if o.Style == "currency" {
		f.decimal = d.currencySymbol(o.Currency, "d")
		f.group = d.currencySymbol(o.Currency, "g")
	}
	f.digits = DigitsOf(o.NumberingSystem)
	switch o.UseGrouping {
	case "always":
		f.minGrouping = 1
	case "auto":
		f.minGrouping = d.minimumGroupingDigits()
		if o.Notation == "compact" {
			f.minGrouping = max(2, f.minGrouping)
		}
	case "min2":
		f.minGrouping = max(2, d.minimumGroupingDigits())
	}
	var p string
	switch {
	case o.Style == "percent":
		p = d.number("P")
	case o.Style == "currency" && o.CurrencyDisplay != "name":
		// The locale's own pattern of the currency replaces both standard and accounting
		// patterns.
		//ekuma:bounded-alloc 3-byte ISO 4217 currency code
		if cp, ok := d.lookup(cldr.CurrencyData, o.Currency+"p"); ok {
			p = cp
		} else if o.CurrencySign == "accounting" {
			p = d.number("A")
		} else {
			p = d.number("C")
		}
	default:
		p = d.number("D")
	}
	f.standard = parsePattern(p)
	if o.Style == "currency" {
		f.currencySpaceBefore = d.number("B")
		f.currencySpaceAfter = d.number("b")
		switch o.CurrencyDisplay {
		case "code":
			f.currency = k.currency
		case "symbol", "narrowSymbol":
			f.currency = k.currency
			//ekuma:bounded-alloc 3-byte ISO 4217 currency code
			if s, ok := d.lookup(cldr.CurrencyData, k.currency+"s"); ok {
				f.currency = s
			}
			if o.CurrencyDisplay == "narrowSymbol" {
				//ekuma:bounded-alloc 3-byte ISO 4217 currency code
				if s, ok := d.lookup(cldr.CurrencyData, k.currency+"n"); ok {
					f.currency = s
				}
			}
		}
	}
	if o.Notation == "compact" {
		kind := "s"
		switch {
		case o.Style == "currency" && o.CurrencyDisplay != "name":
			// CLDR has compact currency patterns only in the short form.
			kind = "c"
		case o.CompactDisplay == "long":
			kind = "l"
		}
		c := d.compactOf(kind)
		f.compact = &c
	}
	f = storeNumberFormatterCache(k, f)
	f.o = o
	return &f
}

type middleKey struct {
	sign          signType
	compactExp    int
	approximately bool
}

// formatted is a number formatted into the layers that a range collapses separately.
type formatted struct {
	// number are the parts of the number with its notation.
	number []Part
	// exponent are the parts of the exponent of scientific notation.
	exponent []Part
	// middle is the affix of the pattern: signs, currency, percent and compact symbols.
	middlePrefix, middleSuffix []Part
	// middleKey identifies the affix of the pattern regardless of plural forms.
	middleKey middleKey
	// compactMag and compactExp are the magnitude and divisor exponent of the compact
	// pattern, or -1.
	compactMag int
	compactExp int
	sign       signType
	// outer is the unit or the currency name around the number.
	outerPrefix, outerSuffix []Part
	hasOuter                 bool
	// tooLarge reports that formatting exceeded the configured byte or part limit.
	tooLarge bool
	// omitsNumber reports whether the pattern of the unit or the currency name has no
	// placeholder for the number, as the Arabic "سنة" for one year.
	omitsNumber bool
	// pluralString and pluralExponent select the plural form of the unit or currency name.
	pluralString   string
	pluralExponent int
	// compactString selects the plural form of the compact pattern.
	compactString string
}

// signOf returns the sign that the pattern shows for x, a rounded value.
func (f *Formatter) signOf(x Decimal) signType {
	negNonZero := x.neg && !x.nan && (x.inf || x.digits.Str != "")
	posNonZero := !x.neg && !x.nan && (x.inf || x.digits.Str != "")
	negZero := x.neg && x.isZero()
	switch f.o.SignDisplay {
	case "never":
		return signNone
	case "always":
		if x.neg && !x.nan {
			return signMinus
		}
		return signPlus
	case "exceptZero":
		switch {
		case posNonZero:
			return signPlus
		case negNonZero:
			return signMinus
		}
		return signNone
	case "negative":
		if negNonZero {
			return signMinus
		}
		return signNone
	}
	if negNonZero || negZero {
		return signMinus
	}
	return signNone
}

// computeExponent implements ComputeExponent for the finite x. It also returns the magnitude
// of the compact pattern, or -1, and when the exponent did not change after rounding, the
// already-formatted digits and rounded value.
func (f *Formatter) computeExponent(poller poll.Poller, x Decimal) (exp, pmag int, digits wtf8.BackedString, rounded Decimal, hasFormatted bool) {
	if f.o.Notation == "standard" || x.isZero() {
		return 0, -1, wtf8.BackedString{}, Decimal{}, false
	}
	mag := x.magnitude()
	exp, pmag = f.exponentForMagnitude(mag)
	digits, rounded = f.o.Digits.formatToString(poller, x.scale(-exp))
	if rounded.isZero() || rounded.magnitude() == mag-exp {
		return exp, pmag, digits, rounded, true
	}
	exp, pmag = f.exponentForMagnitude(mag + 1)
	return exp, pmag, wtf8.BackedString{}, Decimal{}, false
}

// exponentForMagnitude implements ComputeExponentForMagnitude.
func (f *Formatter) exponentForMagnitude(mag int) (int, int) {
	switch f.o.Notation {
	case "scientific":
		return mag, -1
	case "engineering":
		e := mag / 3
		if mag < 0 && mag%3 != 0 {
			e--
		}
		return e * 3, -1
	case "compact":
		return f.compact.exponentForMagnitude(mag)
	}
	return 0, -1
}

// format formats x into its layers. approximately adds the approximately sign. joined makes
// the integer digits and their group separators one part, for a formatted string. maxBytes and
// maxParts bound the formatted output. poller, which may be nil, is called now and then during a
// long number.
func (f *Formatter) format(poller poll.Poller, x Decimal, approximately, joined bool, maxBytes, maxParts int) *formatted {
	r := &formatted{
		compactMag: -1,
		compactExp: -1,
	}
	if maxBytes <= 0 || maxParts <= 0 {
		r.tooLarge = true
		return r
	}
	rounded := x
	var digits wtf8.BackedString
	switch {
	case x.nan:
		r.number = []Part{{
			Type:  "nan",
			Value: wtf8.OwnedBackedString(f.nan),
		}}
		r.compactString = "0"
		// Not-a-number has the pattern of positive zero.
		rounded = Decimal{}
	case x.inf:
		r.number = []Part{{
			Type:  "infinity",
			Value: wtf8.OwnedBackedString(f.infinity),
		}}
		r.compactString = "0"
	default:
		if f.o.Style == "percent" {
			x = x.scale(2)
		}
		exp, pmag, fmtDigits, fmtRounded, hasFormatted := f.computeExponent(poller, x)
		if hasFormatted {
			digits, rounded = fmtDigits, fmtRounded
		} else {
			digits, rounded = f.o.Digits.formatToString(poller, x.scale(-exp))
		}
		r.compactString = digits.Str
		r.pluralString = digits.Str
		if f.o.Notation == "compact" {
			if !rounded.isZero() {
				r.pluralExponent = exp
			}
			r.compactMag = pmag
			if pmag >= 0 {
				r.compactExp = exp
			}
		}
		if f.o.Notation == "scientific" || f.o.Notation == "engineering" {
			r.exponent = f.exponentParts(exp)
			if f.hasOuter() && !rounded.isZero() {
				// The plural form is that of the number that the notation stands for.
				r.pluralString = shiftPointForPlural(poller, digits.Str, exp)
			}
		}
	}
	r.sign = f.signOf(rounded)
	var compactPattern string
	if r.compactMag >= 0 {
		var ok bool
		compactPattern, ok = f.compact.exactPattern(r.compactMag, rounded)
		if !ok {
			compactPattern, _ = f.compact.pattern(r.compactMag, f.pluralOf(poller, r.compactString, 0))
		}
	}
	if hasNumber := f.setMiddle(r, approximately, compactPattern); hasNumber && digits.Str != "" {
		var ok bool
		r.number, ok = f.digitParts(poller, digits, joined, maxBytes, maxParts)
		if !ok {
			r.tooLarge = true
			return r
		}
	}
	f.setOuter(poller, r, "")
	return r
}

// pluralOf returns the plural category of the formatted number s with the compact exponent
// e. An empty s, as for not-a-number and infinity, is of the category "other".
func (f *Formatter) pluralOf(poller poll.Poller, s string, e int) string {
	if s == "" {
		return "other"
	}
	if e > 0 {
		// The operands are those of the number that the compact notation stands for.
		s = shiftPointForPlural(poller, s, e)
	}
	return plural.Select(poller, f.pluralLocale, false, s, e)
}

// pluralShiftZeros caps trailing zeros appended when shifting a decimal string for CLDR plural
// rule selection. With at least 20 trailing zeros after a non-zero prefix, the integer part
// exceeds plural's 18-digit huge-number threshold and is divisible by every CLDR plural modulus
// (powers of 10 up to 1000000), preserving exact plural semantics in O(1) time and memory.
const pluralShiftZeros = "00000000000000000000"

// isZeroDecimal reports whether the ASCII decimal string s represents zero.
func isZeroDecimal(s string) bool {
	//ekuma:bounded-loop scans formatted scientific/compact decimal; exits within minIntDigits (<= 21) + maxFracDigits (<= 100) bytes
	for i := range len(s) {
		if c := s[i]; c != '0' && c != '.' {
			return false
		}
	}
	return true
}

func indexDot(poller poll.Poller, s string) int {
	for start, end := range poll.Ranges(poller, len(s), poll.Interval) {
		if idx := strings.IndexByte(s[start:end], '.'); idx >= 0 {
			return start + idx
		}
	}
	return -1
}

// shiftPointForPlural returns a decimal string with the same CLDR plural operands as s
// multiplied by 10**e, capping trailing zeros to avoid unbounded allocation on huge exponents.
func shiftPointForPlural(poller poll.Poller, s string, e int) string {
	if e == 0 || isZeroDecimal(s) {
		return s
	}
	i, frac := s, ""
	if dot := indexDot(poller, s); dot >= 0 {
		i, frac = s[:dot], s[dot+1:]
	}
	var b poll.StringBuilder
	if e > 0 {
		n := min(e, len(frac))
		zeros := min(e-n, len(pluralShiftZeros))
		rest := frac[n:]
		total := len(i) + n + zeros
		if rest != "" {
			total += 1 + len(rest)
		}
		b.Grow(poller, min(total, poll.Interval))
		b.WriteString(poller, i)
		b.WriteString(poller, frac[:n])
		b.WriteString(poller, pluralShiftZeros[:zeros])
		if rest != "" {
			b.AppendByte(poller, '.')
			b.WriteString(poller, rest)
		}
		return b.String()
	}
	n := min(-e, len(i))
	intPart := i[:len(i)-n]
	if intPart == "" {
		intPart = "0"
	}
	zeros := -e - n
	total := len(intPart) + 1 + zeros + n + len(frac)
	b.Grow(poller, min(total, poll.Interval))
	b.WriteString(poller, intPart)
	b.AppendByte(poller, '.')
	//ekuma:bounded-loop adds at most -e <= 402 zeros (mag >= -400, engineering exponent rounded down)
	for range zeros {
		b.AppendByte(poller, '0')
	}
	b.WriteString(poller, i[len(i)-n:])
	b.WriteString(poller, frac)
	return b.String()
}

// setMiddle sets the pattern affixes and reports whether the pattern has a number placeholder.
func (f *Formatter) setMiddle(r *formatted, approximately bool, compactPattern string) bool {
	p := f.standard
	useCompact := compactPattern != "" && !isOnlyZeros(compactPattern)
	if useCompact {
		//ekuma:bounded-stdlib compactPattern is a CLDR compact number pattern
		if cached, ok := f.compactPatterns[compactPattern]; ok {
			p = cached
		} else {
			p = parsePattern(compactPattern)
			switch {
			case f.o.Style == "currency" && f.o.CurrencyDisplay != "name" && !p.positive.has(tokenCurrency):
				p = f.withStandardAffix(p, tokenCurrency)
			case f.o.Style == "percent" && !p.positive.has(tokenPercent):
				p = f.withStandardAffix(p, tokenPercent)
			}
			if f.compactPatterns == nil {
				f.compactPatterns = map[string]*pattern{}
			}
			//ekuma:bounded-stdlib compactPattern is a CLDR compact number pattern
			f.compactPatterns[compactPattern] = p
		}
	}
	r.middlePrefix = f.affixParts(p.affix(true, r.sign, approximately), useCompact)
	r.middleSuffix = f.affixParts(p.affix(false, r.sign, approximately), useCompact)
	r.middleKey = middleKey{
		sign:          r.sign,
		compactExp:    r.compactExp,
		approximately: approximately,
	}
	return p.hasNumber
}

// withStandardAffix adds the tokens of the kind of the standard pattern, with its literals,
// to the compact pattern cp.
func (f *Formatter) withStandardAffix(cp *pattern, kind tokenKind) *pattern {
	out := *cp
	if f.standard.positive.has(kind) {
		out.positive = withAffixOf(out.positive, f.standard.positive, kind)
		if out.hasNegative {
			out.negative = withAffixOf(out.negative, f.standard.positive, kind)
		}
	}
	return &out
}

// withAffixOf returns the subpattern s with the tokens of the kind and the literals of the
// subpattern std appended to its prefix and its suffix.
func withAffixOf(s, std subpattern, kind tokenKind) subpattern {
	//ekuma:bounded-loop copies tokens from fixed CLDR number pattern prefix/suffix
	for _, t := range std.prefix {
		if t.kind == kind || t.kind == tokenLiteral {
			s.prefix = append(s.prefix[:len(s.prefix):len(s.prefix)], t)
		}
	}
	//ekuma:bounded-loop copies tokens from fixed CLDR number pattern prefix/suffix
	for _, t := range std.suffix {
		if t.kind == kind || t.kind == tokenLiteral {
			s.suffix = append(s.suffix[:len(s.suffix):len(s.suffix)], t)
		}
	}
	return s
}

// affixParts converts the tokens of an affix to parts. In a compact pattern, literal text is
// the compact symbol.
func (f *Formatter) affixParts(tokens []token, compactPattern bool) []Part {
	var parts []Part
	//ekuma:bounded-loop converts tokens of a fixed CLDR number pattern affix
	for _, t := range tokens {
		switch t.kind {
		case tokenLiteral:
			if compactPattern {
				parts = appendAffixParts(parts, "compact", t.text, func(r rune) bool {
					return f.isSpace(r) || f.isBidiControl(r)
				})
			} else {
				parts = append(parts, Part{
					Type:  "literal",
					Value: wtf8.OwnedBackedString(t.text),
				})
			}
		case tokenMinus:
			parts = appendAffixParts(parts, "minusSign", f.minus, f.isBidiControl)
		case tokenPlus:
			parts = appendAffixParts(parts, "plusSign", f.plus, f.isBidiControl)
		case tokenApproximately:
			parts = append(parts, Part{
				Type:  "approximatelySign",
				Value: wtf8.OwnedBackedString(f.approximately),
			})
		case tokenPercent:
			if f.o.Style == "percent" {
				parts = appendAffixParts(parts, "percentSign", f.percent, f.isBidiControl)
			}
		case tokenPermille:
		case tokenCurrency:
			if f.o.Style == "currency" {
				parts = appendAffixParts(parts, "currency", f.currency, f.isBidiControl)
			}
		}
	}
	return parts
}

func (f *Formatter) isSpace(r rune) bool {
	return regexp.HasProperty(f.ver, "White_Space", r)
}

func (f *Formatter) isBidiControl(r rune) bool {
	return regexp.HasProperty(f.ver, "Bidi_Control", r)
}

// appendAffixParts appends s as a part of type typ with its leading and trailing
// literal characters in separate parts.
func appendAffixParts(parts []Part, typ, s string, isLiteral func(rune) bool) []Part {
	//ekuma:bounded-stdlib s is a CLDR number affix string
	trimmed := strings.TrimLeftFunc(s, isLiteral)
	lead := s[:len(s)-len(trimmed)]
	//ekuma:bounded-stdlib trimmed is a CLDR number affix string
	core := strings.TrimRightFunc(trimmed, isLiteral)
	trail := trimmed[len(core):]
	for _, p := range []Part{{
		Type:  "literal",
		Value: wtf8.OwnedBackedString(lead),
	}, {
		Type:  typ,
		Value: wtf8.OwnedBackedString(core),
	}, {
		Type:  "literal",
		Value: wtf8.OwnedBackedString(trail),
	}} {
		if p.Value.Str != "" {
			parts = append(parts, p)
		}
	}
	return parts
}

// hasOuter reports whether f formats an outer unit or currency name that depends on pluralString.
func (f *Formatter) hasOuter() bool {
	return f.o.Style == "unit" || f.o.Style == "currency" && f.o.CurrencyDisplay == "name"
}

// setOuter sets the unit or the currency name around the number of r. A non-empty category
// overrides the plural category.
func (f *Formatter) setOuter(poller poll.Poller, r *formatted, category string) {
	if !f.hasOuter() {
		return
	}
	if category == "" {
		category = f.pluralOf(poller, r.pluralString, r.pluralExponent)
	}
	r.hasOuter = true
	if f.o.Style == "unit" {
		p := f.unitPattern(category)
		//ekuma:bounded-stdlib p is a CLDR number pattern
		before, after, ok := strings.Cut(p, "{0}")
		r.omitsNumber = !ok
		isUnitLiteral := func(r rune) bool {
			return f.isSpace(r) || f.isBidiControl(r)
		}
		r.outerPrefix = appendAffixParts(nil, "unit", before, isUnitLiteral)
		r.outerSuffix = appendAffixParts(nil, "unit", after, isUnitLiteral)
		return
	}
	//ekuma:bounded-alloc short BCP 47 numbering system
	p, ok := f.d.plural(cldr.NumberData, f.d.nu+".U", category)
	if !ok {
		p, ok = f.d.plural(cldr.NumberData, "latn.U", category)
	}
	if !ok {
		p = "{0} {1}"
	}
	name, ok := f.d.plural(cldr.CurrencyData, f.o.Currency, category)
	if !ok {
		//ekuma:bounded-alloc 3-byte ISO 4217 currency code
		if name, ok = f.d.lookup(cldr.CurrencyData, f.o.Currency+"d"); !ok {
			name = f.o.Currency
		}
	}
	//ekuma:bounded-stdlib p is a CLDR number pattern
	before, after, ok := strings.Cut(p, "{0}")
	r.omitsNumber = !ok
	r.outerPrefix = currencyNameParts(before, name)
	r.outerSuffix = currencyNameParts(after, name)
}

// currencyNameParts returns the parts of the text s of a currency unit pattern, where "{1}"
// stands for the currency name.
func currencyNameParts(s, name string) []Part {
	var parts []Part
	//ekuma:bounded-stdlib s is a CLDR currency name pattern
	before, after, ok := strings.Cut(s, "{1}")
	if before != "" {
		parts = append(parts, Part{
			Type:  "literal",
			Value: wtf8.OwnedBackedString(before),
		})
	}
	if ok {
		parts = append(parts, Part{
			Type:  "currency",
			Value: wtf8.OwnedBackedString(name),
		})
		if after != "" {
			parts = append(parts, Part{
				Type:  "literal",
				Value: wtf8.OwnedBackedString(after),
			})
		}
	}
	return parts
}

// unitPattern returns the pattern of the unit of f for the plural category, with "{0}" for
// the number.
func (f *Formatter) unitPattern(category string) string {
	w := "s"
	switch f.o.UnitDisplay {
	case "long":
		w = "l"
	case "narrow":
		w = "n"
	}
	u := f.o.Unit
	//ekuma:bounded-alloc fixed ECMA-402 sanctioned unit identifier
	if p, ok := f.d.plural(cldr.UnitData, w+u+".", category); ok {
		return p
	}
	//ekuma:bounded-stdlib u is a sanctioned ECMA-402 unit identifier (<= 64 bytes)
	num, den, ok := strings.Cut(u, "-per-")
	if !ok {
		//ekuma:bounded-alloc fixed ECMA-402 sanctioned unit identifier
		return "{0} " + u
	}
	//ekuma:bounded-alloc fixed ECMA-402 sanctioned unit identifier
	p, ok := f.d.plural(cldr.UnitData, w+num+".", category)
	if !ok {
		//ekuma:bounded-alloc fixed ECMA-402 sanctioned unit identifier
		p = "{0} " + num
	}
	//ekuma:bounded-alloc fixed ECMA-402 sanctioned unit identifier
	if per, ok := f.d.lookup(cldr.UnitData, w+den+".p"); ok {
		//ekuma:bounded-stdlib per and p are CLDR unit patterns
		return strings.Replace(per, "{0}", p, 1)
	}
	compound, ok := f.d.lookup(cldr.UnitData, w+"/")
	if !ok {
		compound = "{0}/{1}"
	}
	//ekuma:bounded-alloc fixed ECMA-402 sanctioned unit identifier
	name, ok := f.d.plural(cldr.UnitData, w+den+".", "one")
	if !ok {
		name = den
	}
	//ekuma:bounded-stdlib trims short CLDR unit pattern
	name = strings.TrimSpace(strings.Replace(name, "{0}", "", 1))
	//ekuma:bounded-stdlib compound, p, and name are CLDR unit patterns
	return strings.Replace(strings.Replace(compound, "{0}", p, 1), "{1}", name, 1)
}

// DigitsOf returns the digits from zero to nine of the numbering system nu, or nil for "latn"
// and the numbering systems that have no digits.
func DigitsOf(nu string) []string {
	ds, ok := cldr.NumberingSystemDigits.Lookup(nu)
	if !ok || nu == "latn" {
		return nil
	}
	var digits []string
	//ekuma:bounded-loop extracts 10 digits of a CLDR numbering system
	for _, r := range ds {
		digits = append(digits, string(r))
	}
	return digits
}

// Transliterate replaces the ASCII digits of s with digits from [DigitsOf], calling poller
// periodically for long strings.
func Transliterate(poller poll.Poller, digits []string, s string) string {
	return transliterateBacked(poller, digits, s).Str
}

func transliterateBacked(poller poll.Poller, digits []string, s string) wtf8.BackedString {
	if digits == nil {
		return wtf8.OwnedBackedString(s)
	}
	var b poll.StringBuilder
	b.Grow(poller, min(len(s)*len(digits[0]), scanStep))
	var pacer poll.Pacer
	for i := range len(s) {
		pacer.Step(poller)
		if c := s[i]; '0' <= c && c <= '9' {
			b.WriteString(poller, digits[c-'0'])
		} else {
			b.AppendByte(poller, c)
		}
	}
	pacer.Flush(poller)
	return wtf8.FromStringBuilder(poller, &b)
}

func (f *Formatter) writeTransliterated(poller poll.Poller, b *poll.StringBuilder, s string) {
	if f.digits == nil {
		b.WriteString(poller, s)
		return
	}
	//ekuma:bounded-loop transliterates a single CLDR digit group (<= 4 digits); outer group loop polls
	for i := range len(s) {
		if c := s[i]; '0' <= c && c <= '9' {
			b.WriteString(poller, f.digits[c-'0'])
		} else {
			b.AppendByte(poller, c)
		}
	}
}

// digitParts returns the parts of the formatted string of ASCII digits and a full stop. joined
// makes the integer digits and their group separators one part. maxBytes and maxParts bound the
// output size and part count. poller, which may be nil, is called now and then during a long number.
func (f *Formatter) digitParts(poller poll.Poller, text wtf8.BackedString, joined bool, maxBytes, maxParts int) ([]Part, bool) {
	var intDigits, frac string
	var hasFrac bool
	//ekuma:bounded-wtf8 formatted decimal string contains only ASCII digits and '.'
	if dot := wtf8.IndexByte(poller, wtf8.String(text.Str), '.'); dot >= 0 {
		intDigits, frac, hasFrac = text.Str[:dot], text.Str[dot+1:], true
	} else {
		intDigits = text.Str
	}
	var parts []Part
	// Both single values and range endpoints expose these slices independently.
	appendDigits := func(typ, digits string) {
		var val wtf8.BackedString
		if f.digits == nil {
			val = text.Sub(poller, digits)
		} else {
			val = transliterateBacked(poller, f.digits, digits)
		}
		part := Part{
			Type:  typ,
			Value: val,
		}
		if typ == "fraction" {
			parts = append(parts, Part{
				Type:  "decimal",
				Value: wtf8.OwnedBackedString(f.decimal),
			}, part)
		} else {
			parts = append(parts, part)
		}
	}
	p := f.standard
	n := len(intDigits)
	digitBytes := 1
	if f.digits != nil {
		digitBytes = len(f.digits[0])
	}
	var fracBytes int64
	if hasFrac {
		fracBytes = int64(len(f.decimal)) + int64(len(frac))*int64(digitBytes)
	}
	if f.o.UseGrouping != "" && p.primary > 0 && n-p.primary >= f.minGrouping {
		sec := p.secondary
		if sec <= 0 {
			sec = p.primary
		}
		rem := n - p.primary
		first := rem % sec
		if first == 0 {
			first = sec
		}
		numGroups := 1 + (rem+sec-1)/sec
		totalIntBytes := int64(n)*int64(digitBytes) + int64(numGroups-1)*int64(len(f.group))
		if totalIntBytes+fracBytes > int64(maxBytes) {
			return nil, false
		}
		if joined {
			if totalIntBytes > int64(math.MaxInt) {
				return nil, false
			}
			var b poll.StringBuilder
			//ekuma:bounded-narrow bounded digit/fraction counts (<= MaxStringLength)
			b.Grow(poller, min(int(totalIntBytes), scanStep))
			pos := 0
			size := first
			var pacer poll.Pacer
			for g := range numGroups {
				pacer.Step(poller)
				if g == numGroups-1 {
					size = p.primary
				}
				f.writeTransliterated(poller, &b, intDigits[pos:pos+size])
				pos += size
				if g < numGroups-1 {
					b.WriteString(poller, f.group)
				}
				size = sec
			}
			pacer.Flush(poller)
			parts = append(parts, Part{
				Type:  "integer",
				Value: wtf8.FromStringBuilder(poller, &b),
			})
		} else {
			needParts := 2*int64(numGroups) - 1
			if hasFrac {
				needParts += 2
			}
			if needParts > int64(maxParts) {
				return nil, false
			}
			if needParts > int64(maxPartSlice) {
				return nil, false
			}
			//ekuma:bounded-narrow bounded digit/fraction counts (<= MaxStringLength)
			parts = poll.MakeSliceCap[Part](poller, 0, int(needParts))
			pos := 0
			size := first
			var pacer poll.Pacer
			for g := range numGroups {
				pacer.Step(poller)
				if g == numGroups-1 {
					size = p.primary
				}
				appendDigits("integer", intDigits[pos:pos+size])
				pos += size
				if g < numGroups-1 {
					parts = append(parts, Part{
						Type:  "group",
						Value: wtf8.OwnedBackedString(f.group),
					})
				}
				size = sec
			}
			pacer.Flush(poller)
		}
	} else {
		totalIntBytes := int64(n) * int64(digitBytes)
		if totalIntBytes+fracBytes > int64(maxBytes) {
			return nil, false
		}
		if f.digits == nil && n >= poll.WorkThreshold {
			poll.Work(poller, n)
		}
		appendDigits("integer", intDigits)
	}
	if hasFrac {
		appendDigits("fraction", frac)
	}
	return parts, true
}

// exponentParts returns the parts of the exponent e of scientific notation.
func (f *Formatter) exponentParts(e int) []Part {
	parts := []Part{{
		Type:  "exponentSeparator",
		Value: wtf8.OwnedBackedString(f.exponential),
	}}
	if e < 0 {
		parts = appendAffixParts(parts, "exponentMinusSign", f.minus, f.isBidiControl)
		e = -e
	}
	return append(parts, Part{
		Type:  "exponentInteger",
		Value: wtf8.OwnedBackedString(Transliterate(poll.Bounded, f.digits, strconv.Itoa(e))),
	})
}

// surroundParts returns body with the given affixes. The result may share body.
func surroundParts(poller poll.Poller, prefix, body, suffix []Part) []Part {
	if len(prefix) == 0 && len(suffix) == 0 {
		return body
	}
	out := poll.MakeSlice[Part](poller, len(prefix)+len(body)+len(suffix))
	n := poll.Copy(poller, out, prefix)
	n += poll.Copy(poller, out[n:], body)
	poll.Copy(poller, out[n:], suffix)
	return out
}

// wrapMiddle returns body with the affix of the pattern, inserting the currency spacing.
func (f *Formatter) wrapMiddle(poller poll.Poller, prefix, body, suffix []Part) []Part {
	before, after := f.currencySpacing(prefix, body, suffix)
	prefix = poll.AppendSlice(poller, prefix[:len(prefix):len(prefix)], before...)
	return surroundParts(poller, prefix, body, poll.AppendSlice(poller, after, suffix...))
}

// currencySpacing returns the spacing to insert between the affixes of the pattern and body,
// when a currency of the affixes is next to a digit.
func (f *Formatter) currencySpacing(prefix, body, suffix []Part) (before, after []Part) {
	if len(body) == 0 {
		return nil, nil
	}
	if len(prefix) > 0 && prefix[len(prefix)-1].Type == "currency" {
		r, _ := utf8.DecodeLastRuneInString(prefix[len(prefix)-1].Value.Str)
		d, _ := utf8.DecodeRuneInString(body[0].Value.Str)
		if !f.isSymbolOrSeparator(r) && f.isDigit(d) {
			before = []Part{{
				Type:  "literal",
				Value: wtf8.OwnedBackedString(f.currencySpaceBefore),
			}}
		}
	}
	if len(suffix) > 0 && suffix[0].Type == "currency" {
		r, _ := utf8.DecodeRuneInString(suffix[0].Value.Str)
		d, _ := utf8.DecodeLastRuneInString(body[len(body)-1].Value.Str)
		if !f.isSymbolOrSeparator(r) && f.isDigit(d) {
			after = []Part{{
				Type:  "literal",
				Value: wtf8.OwnedBackedString(f.currencySpaceAfter),
			}}
		}
	}
	return before, after
}

func (f *Formatter) isDigit(r rune) bool {
	return regexp.HasCategory(f.ver, "Nd", r)
}

func (f *Formatter) isSymbolOrSeparator(r rune) bool {
	return regexp.HasCategory(f.ver, "S", r) || regexp.HasCategory(f.ver, "Z", r)
}

// parts returns all the parts of r.
func (f *Formatter) parts(poller poll.Poller, r *formatted) []Part {
	if r.omitsNumber {
		// The unit word expresses the magnitude and takes any sign on the number.
		return mergeLiterals(poller, f.wrapMiddle(poller, r.middlePrefix, r.outerPrefix, r.middleSuffix))
	}
	body := surroundParts(poller, nil, r.number, r.exponent)
	body = f.wrapMiddle(poller, r.middlePrefix, body, r.middleSuffix)
	return mergeLiterals(poller, surroundParts(poller, r.outerPrefix, body, r.outerSuffix))
}

// mergeLiterals merges adjacent literal parts.
func mergeLiterals(poller poll.Poller, parts []Part) []Part {
	out := poll.MakeSliceCap[Part](poller, 0, len(parts))
	var pacer poll.Pacer
	for _, p := range parts {
		pacer.Step(poller)
		if p.Value.Str == "" {
			continue
		}
		if n := len(out); n > 0 && p.Type == "literal" && out[n-1].Type == "literal" {
			//ekuma:bounded-alloc merges adjacent short CLDR pattern literals
			out[n-1].Value = wtf8.OwnedBackedString(out[n-1].Value.Str + p.Value.Str)
			continue
		}
		out = append(out, p)
	}
	pacer.Flush(poller)
	return out
}

// Format implements PartitionNumberPattern. poller, which may be nil, is called now and then
// during a long number, and may stop the formatting by panicking.
func (f *Formatter) Format(poller poll.Poller, x Decimal) []Part {
	parts, _ := f.FormatLimited(poller, x, math.MaxInt, math.MaxInt)
	return parts
}

// FormatLimited is [Formatter.Format] bounded to at most maxBytes total bytes and maxParts parts.
// It reports false when either bound is exceeded.
func (f *Formatter) FormatLimited(poller poll.Poller, x Decimal, maxBytes, maxParts int) ([]Part, bool) {
	if maxBytes <= 0 || maxParts <= 0 {
		return nil, false
	}
	maxParts = min(maxParts, maxPartSlice)
	r := f.format(poller, x, false, false, maxBytes, maxParts)
	if r.tooLarge {
		return nil, false
	}
	ps := f.parts(poller, r)
	if len(ps) > maxParts {
		return nil, false
	}
	var total int64
	var pacer poll.Pacer
	for _, p := range ps {
		pacer.Step(poller)
		total += int64(len(p.Value.Str))
		if total > int64(maxBytes) {
			pacer.Flush(poller)
			return nil, false
		}
	}
	pacer.Flush(poller)
	return ps, true
}

// FormatWithOptions formats x with options o while reusing f's resolved locale data,
// symbols, digits, and standard decimal pattern when o shares f's Locale and
// NumberingSystem with standard notation and "decimal" or "unit" style.
func (f *Formatter) FormatWithOptions(poller poll.Poller, o *Options, x Decimal) []Part {
	//ekuma:bounded-stdlib Locale and NumberingSystem are canonical CLDR identifiers
	if o.Locale != f.o.Locale || o.NumberingSystem != f.o.NumberingSystem ||
		o.Notation != "standard" || f.o.Notation != "standard" ||
		(o.Style != "decimal" && o.Style != "unit") ||
		(f.o.Style != "decimal" && f.o.Style != "unit") {
		return NewFormatter(o).Format(poller, x)
	}
	nf := *f
	nf.o = o
	switch o.UseGrouping {
	case "":
		nf.minGrouping = 0
	case "always":
		nf.minGrouping = 1
	case "auto":
		if f.o.UseGrouping != "auto" {
			nf.minGrouping = f.d.minimumGroupingDigits()
		}
	case "min2":
		if f.o.UseGrouping != "min2" {
			nf.minGrouping = max(2, f.d.minimumGroupingDigits())
		}
	}
	return nf.Format(poller, x)
}

// ExceedsLimitsForIntegerDigits reports whether formatting a non-zero integer with at least
// minDigits decimal digits is guaranteed to exceed maxBytes or maxParts.
func (f *Formatter) ExceedsLimitsForIntegerDigits(minDigits, maxBytes, maxParts int, joined bool) bool {
	if maxBytes <= 0 || maxParts <= 0 {
		return true
	}
	n := minDigits
	switch f.o.Notation {
	case "scientific", "engineering":
		return false
	case "compact":
		n -= maxCompactMagnitude
	}
	if n <= 0 {
		return false
	}
	digitBytes := 1
	if f.digits != nil {
		digitBytes = len(f.digits[0])
	}
	totalIntBytes := int64(n) * int64(digitBytes)
	p := f.standard
	if f.o.UseGrouping != "" && p.primary > 0 && n-p.primary >= f.minGrouping {
		sec := p.secondary
		if sec <= 0 {
			sec = p.primary
		}
		rem := n - p.primary
		numGroups := 1 + (rem+sec-1)/sec
		totalIntBytes += int64(numGroups-1) * int64(len(f.group))
		if !joined {
			needParts := 2*int64(numGroups) - 1
			if needParts > int64(maxParts) || needParts > int64(maxPartSlice) {
				return true
			}
		}
	}
	return totalIntBytes > int64(maxBytes)
}

// FormatToStringLimited formats x as a string bounded to at most maxBytes bytes.
// It reports false when the formatted string would exceed maxBytes.
func (f *Formatter) FormatToStringLimited(poller poll.Poller, x Decimal, maxBytes int) (string, bool) {
	s, ok := f.FormatToStringBacked(poller, x, maxBytes)
	return s.Str, ok
}

// FormatToStringBacked is [Formatter.FormatToStringLimited] returning a BackedString with the
// output's backing size.
func (f *Formatter) FormatToStringBacked(poller poll.Poller, x Decimal, maxBytes int) (wtf8.BackedString, bool) {
	if maxBytes <= 0 {
		return wtf8.BackedString{}, false
	}
	r := f.format(poller, x, false, true, maxBytes, math.MaxInt)
	if r.tooLarge {
		return wtf8.BackedString{}, false
	}
	return stringLimitedBacked(poller, f.parts(poller, r), maxBytes)
}

// partsString returns the concatenation of the values of parts, calling poller periodically over
// long part slices.
func partsString(poller poll.Poller, parts []Part) string {
	s, _ := stringLimitedBacked(poller, parts, math.MaxInt)
	return s.Str
}

func stringLimitedBacked(poller poll.Poller, parts []Part, maxBytes int) (wtf8.BackedString, bool) {
	if maxBytes < 0 {
		return wtf8.BackedString{}, false
	}
	var b poll.StringBuilder
	var pacer poll.Pacer
	for _, p := range parts {
		pacer.Step(poller)
		if len(p.Value.Str) > maxBytes-b.Len() {
			pacer.Flush(poller)
			return wtf8.BackedString{}, false
		}
		b.WriteString(poller, p.Value.Str)
	}
	pacer.Flush(poller)
	return wtf8.FromStringBuilder(poller, &b), true
}
