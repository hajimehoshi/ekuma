// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package number

import (
	"strconv"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/cache"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

// localeData looks up the number data of a locale, inheriting it from its ancestors.
type localeData struct {
	// chain is the CLDR locale whose data applies, followed by its ancestors.
	chain []locale.CLDR
	// nu is the numbering system.
	nu string
}

func newLocaleData(l locale.CLDR, nu string) *localeData {
	var chain []locale.CLDR
	//ekuma:bounded-loop walks resolved CLDR locale parent chain (at most ~4 steps)
	for ok := true; ok; l, ok = locale.Parent(l) {
		chain = append(chain, l)
	}
	return &localeData{
		chain: chain,
		nu:    nu,
	}
}

// lookup returns the field key of the records in m for the locale.
func (d *localeData) lookup(m cldr.Map, key string) (string, bool) {
	//ekuma:bounded-loop walks resolved CLDR locale parent chain (at most ~4 steps)
	for _, l := range d.chain {
		r, ok := m.Lookup(string(l))
		if !ok {
			continue
		}
		switch v, st := cldr.Field(r, key); st {
		case cldr.FieldPresent:
			return v, true
		case cldr.FieldBlocked:
			return "", false
		}
	}
	return "", false
}

// number returns the number data field of the numbering system, falling back to that of
// "latn".
func (d *localeData) number(field string) string {
	//ekuma:bounded-alloc short BCP 47 numbering system and CLDR field key
	if v, ok := d.lookup(cldr.NumberData, d.nu+"."+field); ok {
		return v
	}
	v, _ := d.lookup(cldr.NumberData, "latn."+field)
	return v
}

// currencySymbol returns the number symbol of the field "d" or "g" for formatting the
// currency c. The locale's separator of the currency comes first, then its currency symbol of
// the field, then the plain symbol. It falls back to "latn" like [localeData.number].
func (d *localeData) currencySymbol(c, field string) string {
	//ekuma:bounded-alloc 3-byte ISO 4217 currency code
	key := c + "."
	if field == "g" {
		//ekuma:bounded-alloc 3-byte ISO 4217 currency code
		key = c + ","
	}
	if v, ok := d.lookup(cldr.CurrencyData, key); ok {
		return v
	}
	for _, nu := range []string{d.nu, "latn"} {
		//ekuma:bounded-alloc short BCP 47 numbering system and 1-byte field key
		if v, ok := d.lookup(cldr.NumberData, nu+".$"+field); ok {
			return v
		}
		//ekuma:bounded-alloc short BCP 47 numbering system and 1-byte field key
		if v, ok := d.lookup(cldr.NumberData, nu+"."+field); ok {
			return v
		}
	}
	return ""
}

// minimumGroupingDigits returns the minimum grouping digits of the locale.
func (d *localeData) minimumGroupingDigits() int {
	v, _ := d.lookup(cldr.NumberData, "g")
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 1
	}
	return n
}

// pluralLetters maps plural categories to the letters of the records of the locale data.
var pluralLetters = map[string]string{
	"zero":  "z",
	"one":   "o",
	"two":   "t",
	"few":   "f",
	"many":  "m",
	"other": "x",
}

// plural returns the field prefix followed by the letter of the plural category, falling
// back to "other".
func (d *localeData) plural(m cldr.Map, prefix, category string) (string, bool) {
	//ekuma:bounded-alloc short CLDR plural lookup key
	//ekuma:bounded-stdlib category is a CLDR plural category name (<= 5 bytes)
	if v, ok := d.lookup(m, prefix+pluralLetters[category]); ok {
		return v, true
	}
	//ekuma:bounded-alloc short CLDR plural lookup key
	return d.lookup(m, prefix+"x")
}

// compact holds the patterns of compact decimal notation of one kind.
type compact struct {
	d *localeData
	// kind is the prefix of the fields of the patterns, such as "latn.s".
	kind string
}

// pattern returns the pattern for the magnitude mag and the plural category.
func (c compact) pattern(mag int, category string) (string, bool) {
	//ekuma:bounded-alloc short CLDR compact pattern key
	return c.d.plural(cldr.NumberData, c.kind+strconv.Itoa(mag)+".", category)
}

// exactPattern returns the pattern for the absolute value of the rounded compact number.
func (c compact) exactPattern(mag int, rounded Decimal) (string, bool) {
	var count string
	switch {
	case rounded.isZero():
		count = "0"
	case rounded.digits.Str == "1" && rounded.exp == 0:
		count = "1"
	default:
		return "", false
	}
	//ekuma:bounded-alloc short CLDR compact exact-pattern key
	return c.d.lookup(cldr.NumberData, c.kind+strconv.Itoa(mag)+"."+count)
}

// maxCompactMagnitude is the largest magnitude that CLDR has compact patterns for.
const maxCompactMagnitude = 19

// exponentForMagnitude implements ComputeExponentForMagnitude for compact notation. It also
// returns the magnitude of the pattern to use, or -1 when no pattern applies.
func (c compact) exponentForMagnitude(mag int) (exponent, patternMag int) {
	//ekuma:bounded-loop scans magnitudes from min(mag, 19) down to 3 (<= 17 iterations)
	for k := min(mag, maxCompactMagnitude); k >= 3; k-- {
		p, ok := c.pattern(k, "other")
		if !ok {
			continue
		}
		//ekuma:bounded-stdlib counts zeros in short CLDR compact pattern
		zeros := strings.Count(positiveSubpattern(p), "0")
		if zeros == 0 || isOnlyZeros(p) {
			return 0, -1
		}
		return k - (zeros - 1), k
	}
	return 0, -1
}

// isOnlyZeros reports whether the positive subpattern of the pattern p has nothing but
// zeros, which means that numbers are not compacted.
func isOnlyZeros(p string) bool {
	//ekuma:bounded-stdlib checks short CLDR compact pattern
	return strings.Trim(positiveSubpattern(p), "0") == ""
}

// positiveSubpattern returns the positive subpattern of the pattern p.
func positiveSubpattern(p string) string {
	quoted := false
	//ekuma:bounded-loop scans fixed CLDR number pattern string
	for i := range len(p) {
		switch p[i] {
		case '\'':
			quoted = !quoted
		case ';':
			if !quoted {
				return p[:i]
			}
		}
	}
	return p
}

type defaultCompactKey struct {
	locale locale.CLDR
	long   bool
}

const maxDefaultCompactCache = 256

var defaultCompactCache = cache.TwoGen[defaultCompactKey, *compact]{
	Max: maxDefaultCompactCache,
}

func lookupDefaultCompact(k defaultCompactKey) (*compact, bool) {
	return defaultCompactCache.Get(k)
}

func storeDefaultCompact(k defaultCompactKey, c *compact) *compact {
	return defaultCompactCache.Store(k, c)
}

// defaultCompactFor returns the cached compact patterns of the CLDR locale's default
// numbering system.
func defaultCompactFor(dataLocale locale.CLDR, long bool) *compact {
	k := defaultCompactKey{
		locale: dataLocale,
		long:   long,
	}
	if c, ok := lookupDefaultCompact(k); ok {
		return c
	}
	//ekuma:bounded-stdlib clones bounded CLDR locale cache key on miss
	k.locale = locale.CLDR(strings.Clone(string(dataLocale)))
	d := newLocaleData(k.locale, locale.NumberingSystemOf(k.locale))
	kind := "s"
	if long {
		kind = "l"
	}
	built := d.compactOf(kind)
	return storeDefaultCompact(k, &built)
}

// PluralFormatter formats finite decimals for plural rule selection without rebuilding locale
// or compact data on each call.
type PluralFormatter struct {
	o       Options
	compact *compact
}

// NewPluralFormatter returns a [PluralFormatter] for the given CLDR locale, notation, and digits.
func NewPluralFormatter(dataLocale locale.CLDR, notation string, compactLong bool, digits Digits) PluralFormatter {
	pf := PluralFormatter{
		o: Options{
			Notation: notation,
			Digits:   digits,
		},
	}
	if notation == "compact" {
		pf.compact = defaultCompactFor(dataLocale, compactLong)
	}
	return pf
}

// PluralIdentity identifies the uncapped formatted value of a finite decimal for
// ResolvePluralRange equality checks without materializing large trailing-zero strings.
type PluralIdentity struct {
	mantissa string
	exp      int
}

// Equal reports whether id and other represent the same formatted decimal value,
// polling poller along long mantissa strings.
func (id PluralIdentity) Equal(poller poll.Poller, other PluralIdentity) bool {
	return id.exp == other.exp && poll.EqualString(poller, id.mantissa, other.mantissa)
}

// formatWithIdentity formats the finite decimal x, returning the decimal string for plural
// rule selection, the compact exponent (0 for other notations), and an uncapped identity for
// equality comparison in ResolvePluralRange.
func (pf *PluralFormatter) formatWithIdentity(x Decimal) (string, int, PluralIdentity) {
	return pf.FormatWithIdentity(poll.Bounded, x)
}

// FormatWithIdentity is [PluralFormatter.formatWithIdentity] with periodic cancellation
// checks via poller.
func (pf *PluralFormatter) FormatWithIdentity(poller poll.Poller, x Decimal) (string, int, PluralIdentity) {
	if pf.o.Notation == "" || pf.o.Notation == "standard" {
		s, _ := pf.o.Digits.FormatToString(poller, x)
		return s, 0, PluralIdentity{mantissa: s}
	}
	f := Formatter{
		o:       &pf.o,
		compact: pf.compact,
	}
	exp, _, digits, rounded, hasFormatted := f.computeExponent(poller, x)
	s := digits.Str
	if !hasFormatted {
		s, rounded = pf.o.Digits.FormatToString(poller, x.scale(-exp))
	}
	if rounded.isZero() {
		return s, 0, PluralIdentity{mantissa: s}
	}
	id := PluralIdentity{
		mantissa: s,
		exp:      exp,
	}
	if exp != 0 {
		s = shiftPointForPlural(poller, s, exp)
	}
	if pf.o.Notation == "compact" {
		return s, exp, id
	}
	return s, 0, id
}

// format formats the finite decimal x, returning the decimal string for plural rule selection
// and the compact exponent (0 for other notations).
func (pf *PluralFormatter) format(x Decimal) (string, int) {
	s, exp, _ := pf.formatWithIdentity(x)
	return s, exp
}

// FormatForPlural formats the finite decimal x according to notation and digits, returning the
// decimal string for plural rule selection and the compact exponent (0 for other notations).
func FormatForPlural(dataLocale locale.CLDR, notation string, compactLong bool, digits Digits, x Decimal) (string, int) {
	pf := NewPluralFormatter(dataLocale, notation, compactLong, digits)
	return pf.format(x)
}

// compactOf returns the compact patterns of the kind "s", "l" or "c" for the numbering
// system, falling back to those of "latn".
func (d *localeData) compactOf(kind string) compact {
	c := compact{
		d: d,
		//ekuma:bounded-alloc short BCP 47 numbering system and 1-byte compact kind
		kind: d.nu + "." + kind,
	}
	if _, ok := c.pattern(3, "other"); !ok {
		//ekuma:bounded-alloc 1-byte compact kind
		c.kind = "latn." + kind
	}
	return c
}

// CurrencyDigits implements CurrencyDigits for the well-formed currency code c in upper
// case.
func CurrencyDigits(c string) int {
	v, ok := cldr.CurrencyFractions.Lookup(c)
	if !ok {
		v, _ = cldr.CurrencyFractions.Lookup("DEFAULT")
	}
	//ekuma:bounded-stdlib v is a CLDR currency digits entry
	d, _, _ := strings.Cut(v, " ")
	n, err := strconv.Atoi(d)
	if err != nil {
		return 2
	}
	return n
}
