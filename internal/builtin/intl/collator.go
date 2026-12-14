// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/intl/collate"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/unorm"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// collatorData holds the internal slots of an Intl.Collator object.
type collatorData struct {
	locale            string
	usage             string
	sensitivity       string
	ignorePunctuation bool
	collation         string
	numeric           bool
	caseFirst         string

	c            *collate.Collator
	boundCompare *storage.Object
}

// compare implements CompareStrings.
func (cd *collatorData) compare(cx *engine.ExecutionContext, x, y wtf8.String) int {
	return cd.c.Compare(cx, x, y)
}

// sortCollationTypes returns the sort collations supported by l, with the default first.
func sortCollationTypes(l string) []string {
	t, ok := locale.Parse(nil, l)
	if !ok {
		return []string{""}
	}
	return append([]string{""}, locale.CollationsOf(nil, t)...)
}

// createCollator implements the steps of the Intl.Collator constructor after the prototype.
// When shared is true, the returned collatorData may be shared across calls and must not have
// per-instance state such as boundCompare populated.
func createCollator(cx *engine.ExecutionContext, locales, opts storage.Value, shared bool) *collatorData {
	requested := canonicalizeLocaleList(cx, locales)
	options := optionsObject(cx, opts)
	usage := getStringOption(cx, options, "usage", "sort", "sort", "search")
	bestFit := localeMatcher(cx, options)
	co, hasCo := typeOption(cx, options, "collation")
	var kn string
	hasKn := false
	if v := getOptionValue(cx, options, "numeric"); !v.IsUndefined() {
		kn, hasKn = "false", true
		if storage.ToBoolean(v) {
			kn = "true"
		}
	}
	kf, hasKf := getOption(cx, options, "caseFirst", "upper", "lower", "false")
	sensitivity := getStringOption(cx, options, "sensitivity", "variant", "base", "accent", "case", "variant")
	var ignorePunct, hasIgnorePunct bool
	if v := getOptionValue(cx, options, "ignorePunctuation"); !v.IsUndefined() {
		ignorePunct = storage.ToBoolean(v)
		hasIgnorePunct = true
	}
	defLocale := defaultLocale(cx)

	var cacheKey collatorCacheKey
	cacheable := len(requested) <= 1 && len(co) <= maxCachedCollationLen
	if cacheable {
		var req0 string
		if len(requested) == 1 {
			if len(requested[0]) > maxCachedLocaleLen {
				cacheable = false
			} else {
				req0 = requested[0]
			}
		}
		if cacheable {
			cacheKey = collatorCacheKey{
				defaultLocale:  defLocale,
				requested:      req0,
				usage:          usage,
				bestFit:        bestFit,
				co:             co,
				hasCo:          hasCo,
				kn:             kn,
				hasKn:          hasKn,
				kf:             kf,
				hasKf:          hasKf,
				sensitivity:    sensitivity,
				hasIgnorePunct: hasIgnorePunct,
				ignorePunct:    ignorePunct,
			}
			cache := getRealmLocaleCache(cx)
			if cached := cache.collators[cacheKey]; cached != nil {
				if shared {
					return cached
				}
				cp := *cached
				cp.boundCompare = nil
				return &cp
			}
		}
	}

	resolvedTyp := "standard"
	coValues := sortCollationTypes
	if usage == "search" {
		resolvedTyp = "search"
		coValues = func(string) []string { return []string{""} }
	} else {
		coRes := locale.ResolveLocale(cx, requested, defLocale, bestFit, []locale.ExtensionKey{
			{
				Key:       "co",
				Option:    co,
				HasOption: hasCo,
				Values:    coValues,
			},
		})
		if coRes.Values[0] != "" {
			resolvedTyp = coRes.Values[0]
		}
	}
	res := locale.ResolveLocale(cx, requested, defLocale, bestFit, []locale.ExtensionKey{
		{
			Key:       "co",
			Option:    co,
			HasOption: hasCo,
			Values:    coValues,
		},
		{
			Key:       "kf",
			Option:    kf,
			HasOption: hasKf,
			Values: func(l string) []string {
				d, _ := collate.Defaults(locale.DataLocale(l), resolvedTyp)
				vs := []string{d}
				for _, v := range []string{"false", "lower", "upper"} {
					if v != d {
						vs = append(vs, v)
					}
				}
				return vs
			},
		},
		{
			Key:       "kn",
			Option:    kn,
			HasOption: hasKn,
			Values: func(string) []string {
				return []string{"false", "true"}
			},
		},
	})
	cd := &collatorData{
		locale:      res.Locale,
		usage:       usage,
		sensitivity: sensitivity,
		collation:   res.Values[0],
		caseFirst:   res.Values[1],
		numeric:     res.Values[2] == "true",
	}
	if cd.collation == "" {
		cd.collation = "default"
	}
	dataLocale := res.DataLocale
	if hasIgnorePunct {
		cd.ignorePunctuation = ignorePunct
	} else {
		_, cd.ignorePunctuation = collate.Defaults(dataLocale, resolvedTyp)
	}

	o := collate.Options{
		CaseFirst:         cd.caseFirst,
		Numeric:           cd.numeric,
		IgnorePunctuation: cd.ignorePunctuation,
	}
	switch cd.sensitivity {
	case "base":
		o.Strength = 1
	case "accent":
		o.Strength = 2
	case "case":
		o.Strength = 1
		o.CaseLevel = true
	case "variant":
		o.Strength = 3
	}
	cd.c = collate.New(dataLocale, resolvedTyp, o)
	if cacheable {
		cache := getRealmLocaleCache(cx)
		if cache.collators == nil {
			cache.collators = make(map[collatorCacheKey]*collatorData)
		} else if len(cache.collators) >= maxCachedCollators {
			clear(cache.collators)
		}
		cached := *cd
		cached.boundCompare = nil
		cacheKey.requested = strings.Clone(cacheKey.requested)
		cacheKey.co = strings.Clone(cacheKey.co)
		cache.collators[cacheKey] = &cached
	}
	return cd
}

// newCollator implements the Intl.Collator constructor.
func newCollator(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	nt := cx.GetNewTarget()
	proto := cx.GetPrototypeFromConstructor(nt, storage.IntrinsicIntlCollatorPrototype)
	cd := createCollator(cx, arg(args, 0), arg(args, 1), false)
	return storage.ObjectValue(cx.NewIntlObject(proto, cd))
}

// thisCollator implements RequireInternalSlot for an Intl.Collator.
func thisCollator(cx *engine.ExecutionContext, this storage.Value, name string) *collatorData {
	cd, ok := storage.IntlData(this).(*collatorData)
	if !ok {
		cx.ThrowTypeError("Intl.Collator.prototype." + name + " called on an object that is not an Intl.Collator")
	}
	return cd
}

// collatorCompare is the code of the collator compare functions. Their state is a *collatorData.
func collatorCompare(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	cd := cx.ActiveNativeState().(*collatorData)
	x := cx.ToString(arg(args, 0))
	y := cx.ToString(arg(args, 1))
	return storage.Number(float64(cd.compare(cx, x, y)))
}

var (
	nativeNewCollator             = engine.RegisterNative(newCollator)
	nativeSupportedLocalesOf      = engine.RegisterNative(supportedLocalesOf)
	nativeCollatorCompareGetter   = engine.RegisterNative(collatorCompareGetter)
	nativeCollatorResolvedOptions = engine.RegisterNative(collatorResolvedOptions)
)

// initCollator defines Intl.Collator.
func initCollator(cx *engine.ExecutionContext, ns *storage.Object) {
	ctor, proto := constructor(cx, ns, "Collator", 0, storage.IntrinsicIntlCollatorPrototype, nativeNewCollator)

	method(cx, ctor, "supportedLocalesOf", 1, nativeSupportedLocalesOf)
	getter(cx, proto, "compare", nativeCollatorCompareGetter)
	method(cx, proto, "resolvedOptions", 0, nativeCollatorResolvedOptions)
	cx.Define(proto, cx.WellKnownSymbol(storage.SymbolToStringTag), cx.SharedString("Intl.Collator"), storage.FlagConfigurable)
}

var nativeCollatorCompare = engine.RegisterNative(collatorCompare)

func collatorCompareGetter(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	cd := thisCollator(cx, this, "compare")
	if cd.boundCompare == nil {
		cd.boundCompare = cx.NewNativeWithState("", 2, nativeCollatorCompare, cd)
	}
	return storage.ObjectValue(cd.boundCompare)
}

func collatorResolvedOptions(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	cd := thisCollator(cx, this, "resolvedOptions")
	out := cx.NewObject(cx.Intrinsic(storage.IntrinsicObjectPrototype))
	set := func(name string, v storage.Value) {
		cx.CreateDataPropertyOrThrow(out, storage.NamedKey(cx.Intern(wtf8.String(name))), v)
	}
	set("locale", cx.NewString(wtf8.String(cd.locale)))
	set("usage", cx.NewString(wtf8.String(cd.usage)))
	set("sensitivity", cx.NewString(wtf8.String(cd.sensitivity)))
	set("ignorePunctuation", storage.Bool(cd.ignorePunctuation))
	set("collation", cx.NewString(wtf8.String(cd.collation)))
	set("numeric", storage.Bool(cd.numeric))
	set("caseFirst", cx.NewString(wtf8.String(cd.caseFirst)))
	return storage.ObjectValue(out)
}

// localeCompareState is the state of String.prototype.localeCompare.
type localeCompareState struct {
	// collator is for calls without locales and options, created for the default locale
	// stored in locale.
	collator *collatorData
	locale   string

	// lastCollator caches the most recent call with a string locale and undefined options.
	lastCollator      *collatorData
	lastDefaultLocale string
	lastLocale        wtf8.String
}

// defaultCollator returns the collator for calls without locales and options.
func (st *localeCompareState) defaultCollator(cx *engine.ExecutionContext) *collatorData {
	if l := defaultLocale(cx); st.collator == nil || st.locale != l {
		st.collator = createCollator(cx, storage.Undefined, storage.Undefined, true)
		st.locale = l
	}
	return st.collator
}

// stringLocaleCollator returns the collator for a string locale argument and undefined options.
func (st *localeCompareState) stringLocaleCollator(cx *engine.ExecutionContext, locales storage.Value) *collatorData {
	loc := locales.String()
	defLoc := defaultLocale(cx)
	if st.lastCollator != nil && st.lastDefaultLocale == defLoc && st.lastLocale == loc {
		return st.lastCollator
	}
	cd := createCollator(cx, locales, storage.Undefined, true)
	if len(loc) <= maxCachedLocaleLen {
		st.lastCollator = cd
		st.lastDefaultLocale = defLoc
		st.lastLocale = cloneCacheLocale(loc)
	}
	return cd
}

// localeCaseState is the state of String.prototype.toLocaleUpperCase and toLocaleLowerCase.
type localeCaseState struct {
	base          *storage.Object
	defaultLocale string
	hasLocale     bool
	locale        wtf8.String
	lang          string
	valid         bool
}

var nativeStringLocaleCompare = engine.RegisterNative(stringLocaleCompare)

// InitStringLocale installs the ECMA-402 String.prototype locale methods on proto.
func InitStringLocale(cx *engine.ExecutionContext, proto, baseUpper, baseLower *storage.Object) {
	f := cx.NewNativeWithState("localeCompare", 1, nativeStringLocaleCompare, &localeCompareState{})
	cx.Define(proto, cx.Intern("localeCompare"), storage.ObjectValue(f), storage.FlagsHidden)
	define := func(name string, fn storage.Native, base *storage.Object) {
		key := cx.Intern(wtf8.String(name))
		// The state holds the base method and a one-entry case-language cache.
		st := &localeCaseState{
			base: base,
		}
		wrapped := cx.NewNativeWithState(wtf8.String(name), 0, fn, st)
		cx.Define(proto, key, storage.ObjectValue(wrapped), storage.FlagsHidden)
	}
	define("toLocaleUpperCase", nativeStringToLocaleUpperCase, baseUpper)
	define("toLocaleLowerCase", nativeStringToLocaleLowerCase, baseLower)
}

func stringLocaleCompare(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if this.IsNullish() {
		cx.ThrowTypeError("String.prototype.localeCompare called on null or undefined")
	}
	s := cx.ToString(this)
	that := cx.ToString(arg(args, 0))
	locales, options := arg(args, 1), arg(args, 2)
	var cd *collatorData
	if options.IsUndefined() {
		if locales.IsUndefined() {
			cd = cx.ActiveNativeState().(*localeCompareState).defaultCollator(cx)
		} else if locales.IsString() {
			cd = cx.ActiveNativeState().(*localeCompareState).stringLocaleCollator(cx, locales)
		} else {
			cd = createCollator(cx, locales, options, true)
		}
	} else {
		cd = createCollator(cx, locales, options, true)
	}
	return storage.Number(float64(cd.compare(cx, s, that)))
}

// caseLocales are the languages that have language-sensitive case mappings.
var caseLocales = []string{"az", "el", "hy", "lt", "tr"}

var (
	nativeStringToLocaleUpperCase = engine.RegisterNative(stringLocaleCaseNative("toLocaleUpperCase", true))
	nativeStringToLocaleLowerCase = engine.RegisterNative(stringLocaleCaseNative("toLocaleLowerCase", false))
)

// stringLocaleCaseNative returns the method name of String.prototype, which maps a string to
// uppercase with upper and to lowercase otherwise.
//
//go:noinline
func stringLocaleCaseNative(name string, upper bool) engine.NativeFunc {
	return func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		if this.IsNullish() {
			cx.ThrowTypeError("String.prototype." + name + " called on null or undefined")
		}
		value := cx.ToStringValue(this)
		// TransformCase.
		locArg := arg(args, 0)
		var lang string
		if locArg.IsUndefined() || locArg.IsString() {
			st := cx.ActiveNativeState().(*localeCaseState)
			hasLoc := locArg.IsString()
			var loc wtf8.String
			if hasLoc {
				loc = locArg.String()
			}
			defLoc := defaultLocale(cx)
			if st.valid && st.defaultLocale == defLoc && st.hasLocale == hasLoc && st.locale == loc {
				lang = st.lang
			} else {
				requested := canonicalizeLocaleList(cx, locArg)
				var tag string
				if len(requested) > 0 {
					tag = requested[0]
				} else {
					tag = defLoc
				}
				if t, ok := locale.Parse(cx, tag); ok && slices.Contains(caseLocales, t.Language) {
					lang = t.Language
				}
				if len(loc) <= maxCachedLocaleLen {
					st.defaultLocale = defLoc
					st.hasLocale = hasLoc
					st.locale = cloneCacheLocale(loc)
					st.lang = lang
					st.valid = true
				}
			}
		} else {
			requested := canonicalizeLocaleList(cx, locArg)
			var tag string
			if len(requested) > 0 {
				tag = requested[0]
			} else {
				tag = defaultLocale(cx)
			}
			if t, ok := locale.Parse(cx, tag); ok && slices.Contains(caseLocales, t.Language) {
				lang = t.Language
			}
		}
		if lang == "" || !upper && (lang == "el" || lang == "hy") {
			if mapped, ok := cx.MapASCII(value, upper); ok {
				return mapped
			}
			return cx.Call(baseCaseMethod(cx), value)
		}
		s := value.String()
		// Apply the language-specific rules before the default case mapping.
		switch {
		case lang == "el" && upper:
			var ok bool
			s, ok = wtf8.MapWellFormedLimited(cx, s, maxStringLength, func(_ poll.Poller, s string, rem int) (string, bool) {
				mapped := greekUpper(cx, s, maxStringLength-rem)
				if len(mapped) > rem {
					return "", false
				}
				return mapped, true
			})
			if !ok {
				cx.ThrowRangeError("invalid string length")
			}
		case lang == "hy" && upper:
			s = mapAtStarters(cx, s, func(poller poll.Poller, s string) string {
				return replaceAll(poller, s, "և", "ԵՎ")
			})
		case lang == "lt" && upper:
			s = mapAtStarters(cx, s, lithuanianUndot)
		case lang == "lt":
			s = mapAtStarters(cx, s, lithuanianDots)
		case (lang == "tr" || lang == "az") && upper:
			s = mapAtStarters(cx, s, func(poller poll.Poller, s string) string {
				return replaceAll(poller, s, "i", "\u0130")
			})
		case lang == "tr" || lang == "az":
			s = mapAtStarters(cx, s, turkicLowerI)
		}
		checkStringLength(cx, len(s))
		return cx.Call(baseCaseMethod(cx), cx.NewString(s))
	}
}

// baseCaseMethod returns the method of the base that the active case mapping method replaces.
func baseCaseMethod(cx *engine.ExecutionContext) *storage.Object {
	return cx.ActiveNativeState().(*localeCaseState).base
}

// caseChunk is the number of bytes of a string that a language-sensitive case mapping maps
// between two checks for an interruption.
const caseChunk = 1 << 16

// mapAtStarters applies f to the runs of s without lone surrogates, in parts that end before a
// character of the canonical combining class 0, checking for an interruption between the parts
// of a long string. f looks at no character beyond such a part, and calls poll now and then
// over a long part.
func mapAtStarters(cx *engine.ExecutionContext, s wtf8.String, f func(poller poll.Poller, s string) string) wtf8.String {
	out, ok := wtf8.MapWellFormedLimited(cx, s, maxStringLength, func(poller poll.Poller, s string, rem int) (string, bool) {
		if len(s) <= caseChunk {
			part := f(poller, s)
			if len(part) > rem {
				return "", false
			}
			return part, true
		}
		var b strings.Builder
		b.Grow(min(len(s), caseChunk, rem))
		for len(s) > caseChunk {
			i := lastStarter(s[:caseChunk])
			if i <= 0 {
				i = nextStarter(cx, s, caseChunk)
			}
			part := f(cx, s[:i])
			if len(part) > rem-b.Len() {
				return "", false
			}
			b.WriteString(part)
			s = s[i:]
			cx.Poll()
		}
		part := f(cx, s)
		if len(part) > rem-b.Len() {
			return "", false
		}
		b.WriteString(part)
		return b.String(), true
	})
	if !ok {
		cx.ThrowRangeError("invalid string length")
	}
	return out
}

// lastStarter returns the offset of the last whole character of the combining class 0 in s
// other than its first, or -1. s may end inside a character.
func lastStarter(s string) int {
	for i := len(s) - 1; i > 0; i-- {
		if !utf8.RuneStart(s[i]) || !utf8.FullRuneInString(s[i:]) {
			continue
		}
		if r, _ := utf8.DecodeRuneInString(s[i:]); unorm.CombiningClass(r) == 0 {
			return i
		}
	}
	return -1
}

// nextStarter returns the offset of the first character of the combining class 0 in s at or
// after the offset i, or len(s). poll is called now and then.
func nextStarter(poller poll.Poller, s string, i int) int {
	for k := 0; i < len(s); k++ {
		if k%pollRunes == 0 {
			poller.Poll()
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if utf8.RuneStart(s[i]) && unorm.CombiningClass(r) == 0 {
			return i
		}
		i += size
	}
	return len(s)
}

// pollRunes is the number of characters that a language-sensitive case mapping maps between
// two calls of its poll function.
const pollRunes = 1 << 14

// replaceAll replaces all non-overlapping occurrences of old with repl in s, polling periodically.
func replaceAll(poller poll.Poller, s, old, repl string) string {
	var b strings.Builder
	var start int
	for i := 0; i < len(s); {
		if poller != nil && i > 0 && i&(caseChunk-1) == 0 {
			poller.Poll()
		}
		if strings.HasPrefix(s[i:], old) {
			if b.Cap() == 0 {
				b.Grow(min(len(s), caseChunk))
			}
			b.WriteString(s[start:i])
			b.WriteString(repl)
			i += len(old)
			start = i
			continue
		}
		i++
	}
	if start == 0 {
		return s
	}
	b.WriteString(s[start:])
	return b.String()
}

// lithuanianDots applies the Lithuanian rules of SpecialCasing.txt for lowercasing that add a
// dot above to i and j, leaving the rest to the default lowercasing.
func lithuanianDots(poller poll.Poller, s string) string {
	var b strings.Builder
	b.Grow(min(len(s), caseChunk))
	k := 0
	for i, r := range s {
		if k++; k%pollRunes == 0 {
			poller.Poll()
		}
		switch r {
		case 'I', 'J', '\u012E':
			b.WriteRune(unicode.ToLower(r))
			if moreAbove(poller, s[i+utf8.RuneLen(r):]) {
				b.WriteRune('\u0307')
			}
		case '\u00CC':
			b.WriteString("i\u0307\u0300")
		case '\u00CD':
			b.WriteString("i\u0307\u0301")
		case '\u0128':
			b.WriteString("i\u0307\u0303")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// lithuanianUndot applies the Lithuanian rule of SpecialCasing.txt for uppercasing that
// removes a dot above after a soft-dotted character, leaving the rest to the default
// uppercasing.
func lithuanianUndot(poller poll.Poller, s string) string {
	var b strings.Builder
	b.Grow(min(len(s), caseChunk))
	afterSoftDotted := false
	k := 0
	for _, r := range s {
		if k++; k%pollRunes == 0 {
			poller.Poll()
		}
		c := unorm.CombiningClass(r)
		if r == '\u0307' && afterSoftDotted {
			afterSoftDotted = false
			continue
		}
		switch c {
		case 0:
			afterSoftDotted = unicode.Is(unicode.Soft_Dotted, r)
		case 230:
			afterSoftDotted = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// turkicLowerI applies the Turkish and Azerbaijani rules of SpecialCasing.txt for
// lowercasing the dotted and dotless i, leaving the rest to the default lowercasing.
func turkicLowerI(poller poll.Poller, s string) string {
	var b strings.Builder
	b.Grow(min(len(s), caseChunk))
	afterI := false
	k := 0
	for i, r := range s {
		if k++; k%pollRunes == 0 {
			poller.Poll()
		}
		c := unorm.CombiningClass(r)
		switch {
		case r == '\u0130':
			b.WriteByte('i')
		case r == 'I' && !beforeDot(poller, s[i+1:]):
			b.WriteRune('\u0131')
		case r == '\u0307' && afterI:
			// The dot above of an I is removed.
		default:
			b.WriteRune(r)
		}
		switch c {
		case 0:
			afterI = r == 'I'
		case 230:
			afterI = false
		}
	}
	return b.String()
}

// moreAbove reports whether s starts with combining marks that include one of the combining
// class Above (230).
func moreAbove(poller poll.Poller, s string) bool {
	var k int
	for _, r := range s {
		if k++; poller != nil && k%pollRunes == 0 {
			poller.Poll()
		}
		switch unorm.CombiningClass(r) {
		case 0:
			return false
		case 230:
			return true
		}
	}
	return false
}

// beforeDot reports whether s starts with combining marks that include U+0307 COMBINING DOT
// ABOVE before any other of the combining class Above (230).
func beforeDot(poller poll.Poller, s string) bool {
	var k int
	for _, r := range s {
		if k++; poller != nil && k%pollRunes == 0 {
			poller.Poll()
		}
		if r == '\u0307' {
			return true
		}
		switch unorm.CombiningClass(r) {
		case 0, 230:
			return false
		}
	}
	return false
}

// joinLocaleStrings implements the toLocaleString methods of arrays for the first n elements of
// the object o.
func joinLocaleStrings(cx *engine.ExecutionContext, o *storage.Object, n int64, args []storage.Value) storage.Value {
	if !cx.EnterLocaleJoin(o) {
		return cx.NewString("")
	}
	defer cx.LeaveLocaleJoin()
	locales, options := arg(args, 0), arg(args, 1)
	method := cx.Key(storage.KeyToLocaleString)
	overflow := n-1 > int64(storage.MaxStringLength)
	b := wtf8.LimitedBuilder{Limit: storage.MaxStringLength}
	var length int64
	for i := int64(0); i < n; {
		if i > 0 {
			cx.Poll()
		}
		i = joinLocaleRun(cx, &b, &length, o, i, min(n, i+poll.Interval), n, method, locales, options, overflow)
	}
	if overflow {
		cx.ThrowRangeError("invalid string length")
	}
	return cx.NewBuilderString(&b.Builder)
}

// joinLocaleRun writes the locale strings of elements of o from i up to end, or further when
// holes follow, to b, and returns the index after the last one it wrote. When overflow is true,
// lengths are counted in length without writing to b, throwing RangeError when length exceeds MaxStringLength.
func joinLocaleRun(cx *engine.ExecutionContext, b *wtf8.LimitedBuilder, length *int64, o *storage.Object, i, end, n int64, method *storage.Object, locales, options storage.Value, overflow bool) int64 {
	lastPollBytes := b.Len()
	for ; i < end; i++ {
		if b.Len()-lastPollBytes >= poll.Interval {
			cx.Poll()
			lastPollBytes = b.Len()
		}
		if i > 0 {
			if overflow {
				if *length >= int64(storage.MaxStringLength) {
					cx.ThrowRangeError("invalid string length")
				}
				*length++
			} else if !b.TryWriteString(cx, ",") {
				cx.ThrowRangeError("invalid string length")
			}
		}
		e, ok := storage.Element(o, i)
		if !ok {
			if j := cx.Quiet().SkipHoles(o, i, n); j > i {
				// The indices from i to j-1 read as undefined.
				if count := j - 1 - i; count > 0 {
					if overflow {
						if count > int64(storage.MaxStringLength)-*length {
							cx.ThrowRangeError("invalid string length")
						}
						*length += count
					} else if count > int64(b.Limit) || !b.TryWriteRepeated(cx, ",", int(count)) {
						cx.ThrowRangeError("invalid string length")
					}
				}
				i = j - 1
				e = storage.Undefined
			} else {
				cx.Poll()
				var key storage.PropKey
				if i <= storage.MaxArrayIndex {
					key = storage.IndexKey(uint32(i))
				} else {
					key = cx.ToPropertyKey(storage.Number(float64(i)))
				}
				e = cx.Get(o, key)
			}
		}
		if !e.IsNullish() {
			s := cx.ToString(cx.CallValue(cx.GetV(e, method), e, locales, options))
			if overflow {
				if int64(len(s)) > int64(storage.MaxStringLength)-*length {
					cx.ThrowRangeError("invalid string length")
				}
				*length += int64(len(s))
			} else if !b.TryWriteString(cx, s) {
				cx.ThrowRangeError("invalid string length")
			}
		}
	}
	return i
}

var nativeArrayToLocaleString = engine.RegisterNative(arrayToLocaleString)

// ArrayToLocaleString implements ECMA-402 Array.prototype.toLocaleString.
var ArrayToLocaleString = nativeArrayToLocaleString

func arrayToLocaleString(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := cx.ToObject(this)
	return joinLocaleStrings(cx, o, cx.LengthOfArrayLike(o), args)
}

var nativeTypedArrayToLocaleString = engine.RegisterNative(typedArrayToLocaleString)

// TypedArrayToLocaleString implements the ECMA-402 typed array locale method.
var TypedArrayToLocaleString = nativeTypedArrayToLocaleString

func typedArrayToLocaleString(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	// ValidateTypedArray.
	t := storage.TypedArrayData(this)
	if t == nil {
		cx.ThrowTypeError("%TypedArray%.prototype.toLocaleString: this is not a typed array")
	}
	n, ok := t.Length()
	if !ok {
		cx.ThrowTypeError("%TypedArray%.prototype.toLocaleString: the typed array is detached or out of bounds")
	}
	return joinLocaleStrings(cx, this.Object(), int64(n), args)
}
