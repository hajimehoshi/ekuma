// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/unorm"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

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
		st.lastLocale = cloneCacheLocale(cx, loc)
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
	cx.Define(proto, cx.InternUnpolled("localeCompare"), storage.ObjectValue(f), storage.FlagsHidden)
	define := func(name string, fn storage.Native, base *storage.Object) {
		key := cx.InternUnpolled(wtf8.String(name))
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
					st.locale = cloneCacheLocale(cx, loc)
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
		var changed bool
		// Apply the language-specific rules before the default case mapping.
		switch {
		case lang == "el" && upper:
			var ok bool
			s, ok = wtf8.MapWellFormedLimited(cx, s, maxStringLength, func(_ poll.Poller, s string, rem int) (string, bool) {
				mapped, ch := greekUpper(cx, s, maxStringLength-rem)
				if ch {
					changed = true
				}
				if len(mapped) > rem {
					return "", false
				}
				return mapped, true
			})
			if !ok {
				cx.ThrowRangeError("invalid string length")
			}
		case lang == "hy" && upper:
			s, changed = mapAtStarters(cx, s, func(poller poll.Poller, s string) string {
				return replaceAll(poller, s, "և", "ԵՎ")
			})
		case lang == "lt" && upper:
			s, changed = mapAtStarters(cx, s, lithuanianUndot)
		case lang == "lt":
			s, changed = mapAtStarters(cx, s, lithuanianDots)
		case (lang == "tr" || lang == "az") && upper:
			s, changed = mapAtStarters(cx, s, func(poller poll.Poller, s string) string {
				return replaceAll(poller, s, "i", "\u0130")
			})
		case lang == "tr" || lang == "az":
			s, changed = mapAtStarters(cx, s, turkicLowerI)
		}
		if !changed {
			return cx.Call(baseCaseMethod(cx), value)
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
// of a long string. f looks at no character beyond such a part, and calls poller now and then
// over a long part. It reports whether the output was newly allocated or differs from s.
func mapAtStarters(cx *engine.ExecutionContext, s wtf8.String, f func(poller poll.Poller, s string) string) (wtf8.String, bool) {
	var changed bool
	out, ok := wtf8.MapWellFormedLimited(cx, s, maxStringLength, func(poller poll.Poller, s string, rem int) (string, bool) {
		if len(s) <= caseChunk {
			part := f(poller, s)
			if len(part) > rem {
				return "", false
			}
			if len(part) != len(s) || part != s {
				changed = true
			}
			return part, true
		}
		changed = true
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
	return out, changed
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
// after the offset i, or len(s). poller is called now and then.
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
	nextPoll := caseChunk
	for i := 0; i < len(s); {
		if poller != nil && i >= nextPoll {
			poller.Poll()
			nextPoll = i + caseChunk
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
