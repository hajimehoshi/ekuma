// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp_test

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func mustCompile(t *testing.T, pattern, flags wtf8.String) *regexp.Regexp {
	t.Helper()
	f, err := regexp.ParseFlags(flags)
	if err != nil {
		t.Fatalf("ParseFlags(%q): %v", flags, err)
	}
	re, err := regexp.Compile(nil, unicodeversion.Default(), pattern, f)
	if err != nil {
		t.Fatalf("Compile(%q, %q): %v", pattern, flags, err)
	}
	return re
}

func mustMatch(t testing.TB, re *regexp.Regexp, poller poll.Poller, m *regexp.Matcher, s wtf8.String, start int) []int {
	t.Helper()
	got, err := re.Match(poller, m, s, start)
	if err != nil {
		t.Fatalf("Match: unexpected error %v", err)
	}
	return got
}

func mustFind(t testing.TB, re *regexp.Regexp, poller poll.Poller, m *regexp.Matcher, s wtf8.String, start int) []int {
	t.Helper()
	got, err := re.Find(poller, m, s, start)
	if err != nil {
		t.Fatalf("Find: unexpected error %v", err)
	}
	return got
}

// units builds a WTF-8 string from UTF-16 code units, so that tests can use lone surrogates.
func units(u ...uint16) wtf8.String {
	return wtf8.FromUTF16(u)
}

func TestMatch(t *testing.T) {
	tests := []struct {
		pattern wtf8.String
		flags   wtf8.String
		input   wtf8.String
		start   int
		want    []int
	}{
		// Literals, classes and the prefix and first-character scans.
		{pattern: "abc", input: "xxabcx", want: []int{2, 5}},
		{pattern: "a[bc]+d", input: "abcbd", want: []int{0, 5}},
		{pattern: "[^a-z]", input: "abC", want: []int{2, 3}},
		{pattern: "x", input: "abc", want: nil},
		{pattern: "(a){0}b", input: "b", want: []int{0, 1, -1, -1}},
		{pattern: "^abc", input: "xabc", want: nil},
		{pattern: "^abc", input: "abcd", want: []int{0, 3}},
		// The rarest byte of a literal is in many places where the literal is not.
		{
			pattern: wtf8.String(strings.Repeat("a", 40) + "z"),
			input:   wtf8.String(strings.Repeat("z", 1000) + strings.Repeat("a", 40) + "z"),
			want:    []int{1000, 1041},
		},
		// Greedy and lazy quantifiers, and giving back characters.
		{pattern: "a.*c", input: "abcbc", want: []int{0, 5}},
		{pattern: "a.*?c", input: "abcbc", want: []int{0, 3}},
		{pattern: "a{2,3}", input: "aaaa", want: []int{0, 3}},
		{pattern: "(a|ab)(c|bcd)(d*)", input: "abcd", want: []int{0, 4, 0, 1, 1, 4, 4, 4}},
		// Captures are reset on each iteration of a quantifier.
		{pattern: "(z)((a+)?(b+)?(c))*", input: "zaacbbbcac", want: []int{0, 10, 0, 1, 8, 10, 8, 9, -1, -1, 9, 10}},
		// Loops whose iterations cannot match the empty string: a group that each iteration sets
		// again, also through a backreference to itself, and a group inside one, which each
		// iteration clears.
		{pattern: `(a\1)+`, input: "aaa", want: []int{0, 3, 2, 3}},
		{pattern: `(?<=(a\1)+)b`, input: "aab", want: []int{2, 3, 0, 1}},
		{pattern: `((a)|b)+`, input: "ab", want: []int{0, 2, 1, 2, -1, -1}},
		// An iteration that matches the empty string ends the loop.
		{pattern: "(a*)*b", input: "b", want: []int{0, 1, -1, -1}},
		{pattern: "(?:a|())*?b", input: "ab", want: []int{0, 2, -1, -1}},
		// Backreferences, also before their group and case-insensitive.
		{pattern: `(a+)b\1`, input: "aabaa", want: []int{0, 5, 0, 2}},
		{pattern: `\1(a)`, input: "a", want: []int{0, 1, 0, 1}},
		{pattern: `(a)\1`, flags: "i", input: "aA", want: []int{0, 2, 0, 1}},
		{
			pattern: `(.)\1`,
			flags:   "iu",
			input:   "\U00016ea0\U00016ebb",
			want:    []int{0, 4, 0, 2},
		},
		{pattern: `(?<x>.)\k<x>`, input: "abb", want: []int{1, 3, 1, 2}},
		{pattern: `(?:(?<x>a)|(?<x>b))\k<x>`, input: "bb", want: []int{0, 2, -1, -1, 0, 1}},
		// Lookarounds, and captures in them.
		{
			pattern: `(?!^a)a`,
			input:   "aa",
			want:    []int{1, 2},
		},
		{pattern: `a(?=(b))`, input: "ab", want: []int{0, 1, 1, 2}},
		{pattern: `a(?!b)`, input: "abac", want: []int{2, 3}},
		{pattern: `(?<=\$)\d+`, input: "a1 $23", want: []int{4, 6}},
		{pattern: `(?<!a)b`, input: "abcb", want: []int{3, 4}},
		{pattern: `(?<=(\d)(\d))x`, input: "12x", want: []int{2, 3, 0, 1, 1, 2}},
		{pattern: `(?<=\1(a))b`, input: "aab", want: []int{2, 3, 1, 2}},
		// Assertions.
		{pattern: `^b`, flags: "m", input: "a\nb", want: []int{2, 3}},
		{pattern: `a$`, input: "a\nb", want: nil},
		{pattern: `\bfoo\b`, input: "a foo.", want: []int{2, 5}},
		{pattern: `\Bo`, input: "foo", want: []int{1, 2}},
		// Sticky and the start index.
		{pattern: "a", flags: "y", input: "ba", want: nil},
		{pattern: "a", flags: "y", input: "ba", start: 1, want: []int{1, 2}},
		{pattern: "a", input: "aba", start: 1, want: []int{2, 3}},
		// Case folding: the u flag uses simple case folding, the other modes the upper case mapping.
		{pattern: "ſ", flags: "i", input: "s", want: nil},
		{pattern: "ſ", flags: "iu", input: "S", want: []int{0, 1}},
		{pattern: `\w`, flags: "iu", input: "K", want: []int{0, 1}},
		{pattern: `\w`, flags: "i", input: "K", want: nil},
		{pattern: "[a-z]+", flags: "i", input: "xABCx", want: []int{0, 5}},
		{pattern: "ᾀ", flags: "i", input: "ᾈ", want: nil},
		// Modifiers.
		{pattern: "a(?i:b)c", input: "aBc", want: []int{0, 3}},
		{pattern: "a(?i:b)c", input: "aBC", want: nil},
		{pattern: "(?-i:a)b", flags: "i", input: "aB", want: []int{0, 2}},
		{pattern: "(?s:.)", input: "\n", want: []int{0, 1}},
		// Annex B syntax.
		{pattern: `\c`, input: `\c`, want: []int{0, 2}},
		{pattern: `a{`, input: "a{", want: []int{0, 2}},
		{pattern: `\8`, input: "8", want: []int{0, 1}},
		{pattern: `\101`, input: "A", want: []int{0, 1}},
		{pattern: `[\c_]`, input: "\x1f", want: []int{0, 1}},
		{pattern: `(?=a)*`, input: "b", want: []int{0, 0}},
		// Unicode property escapes and the v flag.
		{pattern: `\p{Lu}+`, flags: "u", input: "aBÇd", want: []int{1, 3}},
		{pattern: `\p{Script=Greek}`, flags: "u", input: "aβ", want: []int{1, 2}},
		{pattern: `[\p{L}--[a-z]]`, flags: "v", input: "abC", want: []int{2, 3}},
		{pattern: `[[a-z]&&[^aeiou]]+`, flags: "v", input: "aebcd", want: []int{2, 5}},
		{pattern: `[\q{abc|d}x]`, flags: "v", input: "zabc", want: []int{1, 4}},
		{pattern: `^\p{RGI_Emoji}$`, flags: "v", input: "\U0001F468‍\U0001F469‍\U0001F467", want: []int{0, 8}},
	}
	var m regexp.Matcher
	for _, tc := range tests {
		re := mustCompile(t, tc.pattern, tc.flags)
		got := mustMatch(t, re, nil, &m, tc.input, tc.start)
		if !slices.Equal(got, tc.want) {
			t.Errorf("/%s/%s on %q from %d: got %v, want %v", tc.pattern, tc.flags, tc.input, tc.start, got, tc.want)
		}
	}
}

// TestUTF16 checks the code unit semantics over WTF-8 subjects.
func TestUTF16(t *testing.T) {
	const pair = "\U0001F600" // the code units D83D DE00
	tests := []struct {
		pattern wtf8.String
		flags   wtf8.String
		input   wtf8.String
		start   int
		want    []int
	}{
		// Without the u flag, a supplementary character is two characters.
		{pattern: "^.$", input: pair, want: nil},
		{pattern: "^..$", input: pair, want: []int{0, 2}},
		{pattern: "^.$", flags: "u", input: pair, want: []int{0, 2}},
		// A match can start and end in the middle of a surrogate pair.
		{pattern: `\uDE00`, input: "a" + pair, want: []int{2, 3}},
		{pattern: `\uD83D`, input: pair + "b", want: []int{0, 1}},
		{pattern: `.`, input: pair, start: 1, want: []int{1, 2}},
		{pattern: `\uDE00`, flags: "u", input: pair, want: nil},
		// With the u flag, a start in the middle of a pair moves to its start.
		{pattern: `.`, flags: "u", input: pair, start: 1, want: []int{0, 2}},
		// Lone surrogates are characters of their own in both modes.
		{pattern: `\uD83D`, flags: "u", input: units(0x61, 0xD83D), want: []int{1, 2}},
		{pattern: `^[😀]$`, input: pair, want: nil},
		{pattern: `^[😀]+$`, input: pair, want: []int{0, 2}},
		{pattern: `^[😀]$`, flags: "u", input: pair, want: []int{0, 2}},
		// A class repetition over a long subject of characters of every length.
		{pattern: `[^x]+`, flags: "u", input: "x" + wtf8.String(strings.Repeat("aé日"+pair, 4)) + "x", want: []int{1, 21}},
		// Literal runs of the pattern that hold surrogates.
		{pattern: pair, input: "x" + pair, want: []int{1, 3}},
		{pattern: pair + "+", input: units(0xD83D, 0xDE00, 0xDE00), want: []int{0, 3}},
		// Backreferences to a capture that ends in the middle of a pair.
		{pattern: `(.)\1`, input: units(0xD83D, 0xD83D, 0xDE00), want: []int{0, 2, 0, 1}},
		// Lookbehind steps over a pair by code units or by code point.
		{pattern: `(?<=\uDE00)x`, input: pair + "x", want: []int{2, 3}},
		{pattern: `(?<=^.)x`, flags: "u", input: pair + "x", want: []int{2, 3}},
		{pattern: `(?<=^.)x`, input: pair + "x", want: nil},
		// Captures before the end of the match, counted back from it, also from and to the middle of
		// a pair.
		{pattern: `(?<=(é))a`, input: "éa", want: []int{1, 2, 0, 1}},
		{pattern: `(?<=(\uD83D))\uDE00`, input: "a" + pair, want: []int{2, 3, 1, 2}},
		{pattern: `(\uDE00)b`, input: pair + "b", want: []int{1, 3, 1, 2}},
		// Indices after non-ASCII characters.
		{pattern: `b`, input: "éあ" + pair + "b", want: []int{4, 5}},
		{pattern: `é+`, flags: "i", input: "xÉé", want: []int{1, 3}},
	}
	var m regexp.Matcher
	for _, tc := range tests {
		re := mustCompile(t, tc.pattern, tc.flags)
		got := mustMatch(t, re, nil, &m, tc.input, tc.start)
		if !slices.Equal(got, tc.want) {
			t.Errorf("/%q/%s on %q from %d: got %v, want %v", tc.pattern, tc.flags, tc.input, tc.start, got, tc.want)
		}
	}
}

func TestSyntaxErrors(t *testing.T) {
	tests := []struct {
		pattern wtf8.String
		flags   wtf8.String
	}{
		{pattern: "a**"},
		{pattern: "(?<n>a)(?<n>b)"},
		{pattern: "(?<n>a)|(?<n>b)", flags: "x"},
		{pattern: "[b-a]"},
		{pattern: "a{2,1}"},
		{pattern: "a{2147483648,2147483647}"},
		{pattern: `\k<n>(?<m>a)`},
		{pattern: `{1}`},
		{pattern: `\c`, flags: "u"},
		{pattern: `a{`, flags: "u"},
		{pattern: `\p{Foo}`, flags: "u"},
		{pattern: `(?<=a)*`},
		{pattern: `[^\p{RGI_Emoji}]`, flags: "v"},
		{pattern: `[a&&&b]`, flags: "v"},
		{pattern: `(?ii:a)`},
		{pattern: `(?-:a)`},
		{pattern: `(`},
		{pattern: `\`},
		{pattern: wtf8.String(strings.Repeat("(?:", 100000) + "a" + strings.Repeat(")", 100000))},
		{pattern: wtf8.String(strings.Repeat("[", 100000) + "a" + strings.Repeat("]", 100000)), flags: "v"},
	}
	for _, tc := range tests {
		f, err := regexp.ParseFlags(tc.flags)
		if err == nil {
			_, err = regexp.Compile(nil, unicodeversion.Default(), tc.pattern, f)
		}
		if !errors.Is(err, regexp.ErrSyntax) {
			t.Errorf("/%.40s/%s: got %v, want a syntax error", tc.pattern, tc.flags, err)
		}
	}
}

// TestManyDuplicateNames checks patterns with many groups of one name.
func TestManyDuplicateNames(t *testing.T) {
	var b strings.Builder
	for i := range 1 << 16 {
		if i > 0 {
			b.WriteByte('|')
		}
		fmt.Fprintf(&b, "(?<g>a%d)", i)
	}
	alts := wtf8.String(b.String())
	vErr := regexp.Validate(nil, unicodeversion.Default(), alts, "")
	_, cErr := regexp.Compile(nil, unicodeversion.Default(), alts, 0)
	if vErr != nil {
		t.Errorf("Validate(groups in different alternatives): got %v, want nil", vErr)
	}
	if !sameError(vErr, cErr) {
		t.Errorf("groups in different alternatives: Validate=%v, Compile=%v", vErr, cErr)
	}
	dup := "(?:" + alts + ")(?<g>b)"
	vErr = regexp.Validate(nil, unicodeversion.Default(), dup, "")
	_, cErr = regexp.Compile(nil, unicodeversion.Default(), dup, 0)
	if !errors.Is(vErr, regexp.ErrSyntax) {
		t.Errorf("Validate(group after alternatives): got %v, want a syntax error", vErr)
	}
	if !sameError(vErr, cErr) {
		t.Errorf("group after alternatives: Validate=%v, Compile=%v", vErr, cErr)
	}
}

// TestManyAlternatives checks a pattern of many alternatives that start with different
// characters.
func TestManyAlternatives(t *testing.T) {
	var b strings.Builder
	for i := range 1 << 17 {
		if i > 0 {
			b.WriteByte('|')
		}
		fmt.Fprintf(&b, "%c%d", 0x4E00+2*(i%10000), i)
	}
	re := mustCompile(t, wtf8.String(b.String()), "")
	var m regexp.Matcher
	if got := mustFind(t, re, nil, &m, "x\u4E022y", 0); got != nil {
		t.Errorf("got %v, want no match", got)
	}
	if got := mustFind(t, re, nil, &m, "x\u4E021", 0); !slices.Equal(got, []int{1, 3}) {
		t.Errorf("got %v, want [1 3]", got)
	}
}

// TestManyClassStrings checks a class of the v flag with many strings.
func TestManyClassStrings(t *testing.T) {
	var b strings.Builder
	b.WriteByte('[')
	for i := range 100000 {
		fmt.Fprintf(&b, "\\q{x%d}", i)
	}
	b.WriteString("a]")
	re := mustCompile(t, wtf8.String(b.String()), "v")
	var m regexp.Matcher
	if got := mustFind(t, re, nil, &m, "-x99999-", 0); !slices.Equal(got, []int{1, 7}) {
		t.Errorf("got %v, want [1 7]", got)
	}
}

// FuzzValidate checks that Validate reports the error that Compile reports.
func FuzzValidate(f *testing.F) {
	for _, p := range []string{
		// Valid in some modes.
		"", "abc", "a|b|", `^a$\b\B`, ".", "a*?b+c?d{2}e{2,}f{2,3}?", "a{", "{", "}", "]",
		"(a)(?:b)(?=c)(?!d)(?<=e)(?<!f)", "(?=a)*", "(?i:a)(?-i:b)(?im-s:c)",
		`(?<n>a)\k<n>`, `(?<n>a)|(?<n>b)\k<n>`, `(a)\1`, `\2(a)`, `\k`, `\k<a>`, `(?<a>a)`,
		`[a-z\d\W-]`, `[^\s]`, `[\b\-]`, `[\w-a]`, `\c`, `[\c1]`, `[\c]`, `\0\01\8`, `\x41A`,
		`\u{1F600}`, `😀`, "😀[😀-😁]", string(units(0xD83D, '[', 0xDE00, ']')),
		`\p{L}`, `\P{Script=Greek}`, `\p{Script_Extensions=Latin}`, `\p{RGI_Emoji}`, `\w\W\d\D\s\S`,
		`[\p{RGI_Emoji}--\q{x}]`, `[[a-z]&&[aeiou]]`, `[\q{abc|d|}]`, `[^[a-z]--b]`, `[\P{L}a]`,
		// Invalid in every mode.
		"a**", "*", "(", ")", `\`, "[", "a{2,1}", "a{2147483648,2147483647}", "[b-a]",
		"(?<n>a)(?<n>b)", `\k<m>(?<n>a)`, "(?<1>a)", "(?<a", "(?<=a)*", "(?ii:a)", "(?-:a)", "(?x)",
		strings.Repeat("(?:", 100000) + "a" + strings.Repeat(")", 100000),
		strings.Repeat("[", 100000) + "a" + strings.Repeat("]", 100000),
		// Invalid with the u or v flag.
		`\u{110000}`, `\x`, `\p{Foo}`, `\p{Script=Foo}`, `\P{RGI_Emoji}`,
		`[^\q{ab}]`, `[^\p{RGI_Emoji}]`, `[a&&&b]`, `[a-z&&b]`, `[a--b&&c]`, `[\q{a]`, `[(]`,
		`[a!!b]`, `[\q{a|b]`,
	} {
		f.Add(p)
	}
	flagSets := []wtf8.String{"", "i", "m", "s", "u", "iu", "v", "iv", "uv"}
	f.Fuzz(func(t *testing.T, pattern string) {
		p := wtf8.FromValidUTF8(nil, pattern)
		for _, flags := range flagSets {
			got := regexp.Validate(nil, unicodeversion.Default(), p, flags)
			fl, want := regexp.ParseFlags(flags)
			if want == nil {
				_, want = regexp.Compile(nil, unicodeversion.Default(), p, fl)
			}
			if !sameError(got, want) {
				t.Errorf("Validate(%.40q, %q): got %v, want %v", pattern, flags, got, want)
			}
		}
	})
}

// sameError reports whether a and b are both nil or both equal values of *regexp.Error.
func sameError(a, b error) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	var ea, eb *regexp.Error
	return errors.As(a, &ea) && errors.As(b, &eb) && *ea == *eb
}

type countPoller struct {
	n int
}

type stop struct{}

func (p *countPoller) Poll() {
	p.n++
	panic(stop{})
}

// TestCompilePoll checks that the compilation and the validation of a long pattern can be
// stopped.
func TestCompilePoll(t *testing.T) {
	for _, tc := range []struct {
		pattern wtf8.String
		flags   regexp.Flags
	}{
		{wtf8.String(strings.Repeat("a", 1<<20)), 0},
		{wtf8.String(strings.Repeat("(?:a|b)", 1<<17)), 0},
		{wtf8.String(strings.Repeat("|", 1<<20)), 0},
		{wtf8.String("[" + strings.Repeat("a", 1<<20) + "]"), 0},
		{wtf8.String("[" + strings.Repeat(`\p{RGI_Emoji}`, 200) + "]"), regexp.FlagUnicodeSets},
		{wtf8.String(`[\p{RGI_Emoji}` + strings.Repeat(`--\q{x}`, 50) + "]"), regexp.FlagUnicodeSets},
		{wtf8.String(`[\p{RGI_Emoji}` + strings.Repeat(`&&\p{RGI_Emoji}`, 50) + "]"), regexp.FlagUnicodeSets},
		{wtf8.String(`[\q{` + strings.Repeat("a|", 1<<18) + `a}]`), regexp.FlagUnicodeSets},
	} {
		p := &countPoller{}
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(stop); !ok {
						panic(r)
					}
				}
			}()
			regexp.Compile(p, unicodeversion.Default(), tc.pattern, tc.flags)
		}()
		if p.n != 1 {
			t.Errorf("/%.24s.../: Poll was called %d times, want 1", tc.pattern, p.n)
		}
	}
	p := &countPoller{}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stop); !ok {
					panic(r)
				}
			}
		}()
		regexp.Validate(p, unicodeversion.Default(), wtf8.String(strings.Repeat("a", 1<<20)), "")
	}()
	if p.n != 1 {
		t.Errorf("Validate: Poll was called %d times, want 1", p.n)
	}
}

// TestStringsNodeSortPoll checks that sorting equal-length v-mode class strings polls
// during long shared-prefix comparisons and across many shorter comparisons, rather than
// waiting for later node generation.
func TestStringsNodeSortPoll(t *testing.T) {
	makeShared := func(prefixLen int, suffixes []rune) [][]rune {
		strs := make([][]rune, len(suffixes))
		for i, suf := range suffixes {
			s := make([]rune, prefixLen+1)
			for j := range prefixLen {
				s[j] = 'a'
			}
			s[prefixLen] = suf
			strs[i] = s
		}
		return strs
	}
	isSorted := func(strs [][]rune) bool {
		for i := 1; i < len(strs); i++ {
			a, b := strs[i-1], strs[i]
			if len(a) < len(b) {
				return false
			}
			if len(a) == len(b) && a[len(a)-1] > b[len(b)-1] {
				return false
			}
		}
		return true
	}

	t.Run("SingleLongComparison", func(t *testing.T) {
		// Two unsorted equal-length strings whose shared prefix exceeds PollSteps.
		strs := makeShared(regexp.PollSteps+1, []rune{'b', 'a'})
		p := &countPoller{}
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(stop); !ok {
						panic(r)
					}
				}
			}()
			regexp.SortStringsNodeForTest(p, strs)
		}()
		if p.n != 1 {
			t.Errorf("Poll was called %d times, want 1", p.n)
		}
		if isSorted(strs) {
			t.Error("strings were fully sorted before Poll fired; expected poll during comparison")
		}
	})

	t.Run("ManyShorterComparisons", func(t *testing.T) {
		// 64 reverse-ordered strings of length 2048: few comparisons, but total runes
		// compared during sorting far exceed PollSteps.
		const count = 64
		suffixes := make([]rune, count)
		for i := range count {
			suffixes[i] = rune('a' + count - 1 - i)
		}
		strs := makeShared(2047, suffixes)
		p := &countPoller{}
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(stop); !ok {
						panic(r)
					}
				}
			}()
			regexp.SortStringsNodeForTest(p, strs)
		}()
		if p.n != 1 {
			t.Errorf("Poll was called %d times, want 1", p.n)
		}
		if isSorted(strs) {
			t.Error("strings were fully sorted before Poll fired; expected poll during sorting")
		}
	})

	t.Run("OrderingAndAlternatives", func(t *testing.T) {
		re := mustCompile(t, `^[\q{|a|b|ab|aa|abc|aba}]`, "v")
		for _, tc := range []struct {
			input string
			want  string
		}{
			{input: "abcd", want: "abc"},
			{input: "abad", want: "aba"},
			{input: "abd", want: "ab"},
			{input: "aad", want: "aa"},
			{input: "ad", want: "a"},
			{input: "bd", want: "b"},
			{input: "z", want: ""},
		} {
			var m regexp.Matcher
			caps, err := re.Match(nil, &m, wtf8.String(tc.input), 0)
			if err != nil {
				t.Fatalf("Match(%q): %v", tc.input, err)
			}
			if caps == nil {
				t.Errorf("Match(%q) = nil, want match", tc.input)
				continue
			}
			if got := tc.input[caps[0]:caps[1]]; got != tc.want {
				t.Errorf("Match(%q) captured %q, want %q", tc.input, got, tc.want)
			}
		}
	})
}

// TestPoll checks that a catastrophic pattern can be stopped.
func TestPoll(t *testing.T) {
	re := mustCompile(t, "^(a+)+$", "")
	var input wtf8.String = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaab"
	p := &countPoller{}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stop); !ok {
					panic(r)
				}
			}
		}()
		var m regexp.Matcher
		_, _ = re.Match(p, &m, input, 0)
	}()
	if p.n != 1 {
		t.Errorf("Poll was called %d times, want 1", p.n)
	}
}

// stopAtPoller stops a match at the poll after n polls.
type stopAtPoller struct {
	n int
}

func (p *stopAtPoller) Poll() {
	if p.n--; p.n < 0 {
		panic(stop{})
	}
}

// TestMatchAfterStop checks the captures of a match after a match with captures that the poller
// stopped.
func TestMatchAfterStop(t *testing.T) {
	var m regexp.Matcher
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stop); !ok {
					panic(r)
				}
			}
		}()
		// The first attempt of a Matcher polls before it sets any capture.
		_, _ = mustCompile(t, "^(a)(?:b+)+$", "").Match(&stopAtPoller{n: 1}, &m, "abbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbc", 0)
		t.Fatal("the match was not stopped")
	}()
	if got, want := mustMatch(t, mustCompile(t, "(x)?a", ""), nil, &m, "a", 0), []int{0, 1, -1, -1}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

type tickPoller struct {
	n int
}

func (p *tickPoller) Poll() {
	p.n++
}

// TestPollLongScans checks that matches that take few steps but read many characters poll.
func TestPollLongScans(t *testing.T) {
	x := strings.Repeat("x", 1000)
	for _, tc := range []struct {
		name    string
		pattern string
		flags   string
		input   string
	}{
		{
			name:    "literal prefix",
			pattern: "abc",
			input:   strings.Repeat(x+"abc", 300),
		},
		{
			name:    "adjacent literals",
			pattern: "a",
			input:   strings.Repeat("a", 60000),
		},
		{
			name:    "required literal without an attempt",
			pattern: "[xy]" + x + "a",
			input:   strings.Repeat("y"+x+"z"+x+"a", 300),
		},
		{
			name:    "first characters",
			pattern: "[abc]",
			input:   strings.Repeat(x+"b", 250),
		},
		{
			name:    "first characters of a long rest",
			pattern: "[abc]",
			input:   strings.Repeat(x, 1200),
		},
		{
			name:    "greedy loop",
			pattern: "[w-y]+",
			input:   strings.Repeat(x+"!", 250),
		},
		{
			name:    "one greedy loop",
			pattern: "[w-y]+",
			input:   strings.Repeat(x, 1200),
		},
		{
			name:    "failing count",
			pattern: "[xy]{1000}[zy]",
			input:   x + x,
		},
		{
			name:    "large count",
			pattern: "[xy]{300000}",
			input:   strings.Repeat(x, 300),
		},
		{
			name:    "backreference",
			pattern: `(?=([xy]{50}))\1\1[zy]`,
			input:   x + x,
		},
		{
			name:    "case-insensitive backreference",
			pattern: `(?=([xy]{50}))\1\1[zy]`,
			flags:   "i",
			input:   x + x,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			re := mustCompile(t, wtf8.String(tc.pattern), wtf8.String(tc.flags))
			s := wtf8.String(tc.input)
			var m regexp.Matcher
			var p tickPoller
			// The first attempt of a Matcher polls.
			mustMatch(t, mustCompile(t, ".", ""), &p, &m, "x", 0)
			p.n = 0
			for pos := 0; ; {
				match := mustMatch(t, re, &p, &m, s, pos)
				if match == nil {
					break
				}
				pos = match[1]
			}
			if p.n < 3 {
				t.Errorf("got %d polls, want at least 3", p.n)
			}
		})
	}
}

// TestPollASCIIBacktrackAccounting checks that ASCII and non-ASCII backtracking matches share the
// same step budget and preserve backtrack steps across repeated Match calls.
func TestPollASCIIBacktrackAccounting(t *testing.T) {
	re := mustCompile(t, `^(?:a|a)+$`, "")
	// The trailing non-ASCII character forces the non-ASCII path without changing the instructions
	// executed before failing at 'x'.
	asciiInput := wtf8.String(strings.Repeat("a", 10) + "x")
	nonASCIIInput := wtf8.String(strings.Repeat("a", 10) + "x\u00e9")

	runRepeated := func(input wtf8.String) int {
		var m regexp.Matcher
		var p tickPoller
		for range 20 {
			if got := mustMatch(t, re, &p, &m, input, 0); got != nil {
				t.Fatalf("Match(%q) = %v, want nil", input, got)
			}
		}
		return p.n
	}

	asciiPolls := runRepeated(asciiInput)
	nonASCIIPolls := runRepeated(nonASCIIInput)
	if asciiPolls == 0 {
		t.Errorf("ASCII repeated backtracking polled 0 times, want > 0")
	}
	if asciiPolls != nonASCIIPolls {
		t.Errorf("repeated backtracking polls: ASCII = %d, non-ASCII = %d", asciiPolls, nonASCIIPolls)
	}
}

func TestPollASCIIFoldRun(t *testing.T) {
	// Each attempt fails at the last letter of the folded literal, before
	// a single run can exhaust the polling budget.
	const length = 4096
	re := mustCompile(t, wtf8.String("^(?:"+strings.Repeat("a", length)+"z|b[cC]z)"), "i")
	input := wtf8.String(strings.Repeat("A", length+1))
	var m regexp.Matcher
	var p tickPoller
	for range 64 {
		if got := mustMatch(t, re, &p, &m, input, 0); got != nil {
			t.Errorf("Match = %v, want nil", got)
		}
	}
	if p.n < 16 {
		t.Errorf("got %d polls for 64 folded runs of 4096 characters, want at least 16", p.n)
	}
}

// TestPollStarLongAccounting checks that starLong does not double-subtract already-polled steps
// or leave the step budget negative for subsequent instructions and matches.
func TestPollStarLongAccounting(t *testing.T) {
	const scanChunk = 1 << 18
	warmup := mustCompile(t, `^a`, "")

	// Lookaheads keep the match end at 0 so non-ASCII result index conversion does not add
	// unrelated unit-counting polls.
	tests := []struct {
		name      string
		pattern   wtf8.String
		inputLen  int
		wantPolls int
	}{
		{
			name:      "unbounded greedy",
			pattern:   `^(?=a*)`,
			inputLen:  scanChunk + 100,
			wantPolls: 1,
		},
		{
			name:      "starCounted large bound",
			pattern:   `^(?=a{270000})`,
			inputLen:  270000,
			wantPolls: 16,
		},
		{
			name:      "bounded star inside starLong",
			pattern:   `^(?=a{0,50000})`,
			inputLen:  scanChunk + 100,
			wantPolls: 1,
		},
	}

	for _, tc := range tests {
		re := mustCompile(t, tc.pattern, "")
		for _, mode := range []struct {
			name   string
			suffix string
		}{
			{
				name:   "ASCII",
				suffix: "",
			},
			{
				name:   "non-ASCII",
				suffix: "\u00e9",
			},
		} {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				input := wtf8.String(strings.Repeat("a", tc.inputLen) + mode.suffix)
				var m regexp.Matcher
				var p tickPoller
				mustMatch(t, warmup, &p, &m, "a", 0)
				p.n = 0
				m.SetASCII(input, mode.suffix == "")

				got := mustMatch(t, re, &p, &m, input, 0)
				if got == nil {
					t.Fatalf("Match failed, want match")
				}
				if p.n != tc.wantPolls {
					t.Errorf("starLong match polled %d times, want %d", p.n, tc.wantPolls)
				}

				before := p.n
				for range 100 {
					if mustMatch(t, warmup, &p, &m, "a", 0) == nil {
						t.Fatalf("follow-up Match failed")
					}
				}
				if p.n != before {
					t.Errorf("follow-up cheap matches triggered %d spurious polls", p.n-before)
				}
			})
		}
	}
}

// TestLongScans checks the matches of loops over many characters.
func TestLongScans(t *testing.T) {
	const n = 600000
	for _, c := range []string{"x", "\u00e9", "\U0001f600"} {
		for _, tc := range []struct {
			pattern string
			input   string
			want    string
		}{
			{
				pattern: "C+",
				input:   "!" + strings.Repeat(c, n) + "!",
				want:    strings.Repeat(c, n),
			},
			{
				// The loop gives back most of its characters.
				pattern: "^[C!]+!",
				input:   c + "!" + strings.Repeat(c, n),
				want:    c + "!",
			},
			{
				pattern: "^[C!]{2,500000}!",
				input:   strings.Repeat(c, 2) + "!" + strings.Repeat(c, n),
				want:    strings.Repeat(c, 2) + "!",
			},
			{
				pattern: "[C]{500000}",
				input:   strings.Repeat(c, n),
				want:    strings.Repeat(c, 500000),
			},
			{
				pattern: "^[C]{500000,}?!",
				input:   strings.Repeat(c, n) + "!",
				want:    strings.Repeat(c, n) + "!",
			},
			{
				pattern: "[!]",
				input:   strings.Repeat(c, n) + "!",
				want:    "!",
			},
		} {
			re := mustCompile(t, wtf8.String(strings.ReplaceAll(tc.pattern, "C", c)), "u")
			var m regexp.Matcher
			if mustMatch(t, re, nil, &m, wtf8.String(tc.input), 0) == nil {
				t.Errorf("/%s/ with %s: no match", tc.pattern, c)
				continue
			}
			start, end := m.Span(0)
			if got := tc.input[start.Byte:end.Byte]; got != tc.want {
				t.Errorf("/%s/ with %s: matched %d bytes at %d, want %d bytes", tc.pattern, c, len(got), start.Byte, len(tc.want))
			}
		}
	}
}

// FuzzRequiredLiteral compares matching with the same pattern in an alternation, where no
// literal is required.
func FuzzRequiredLiteral(f *testing.F) {
	atoms := []string{"a", "b", "ab", "abc", "x", "xyz", "1", ".", `\d`, `\w`, `\s`, "[ab]", "[^a]", "(a)", "(ab|b)", "(?:a|bc)", "a*", "b+", "a?", ".*", ".*?", ".{2}", `\d{1,3}`, "b{2,}", "(a|)", "^", "$", `\b`, "(?=b)", "(?!a)", "(?<=a)", "(?<!b)", `\1`, "é", "😀", `\uD83D`, `\uDE00`, "(?:ab){1,2}", "a{0,2}", "(x)?", "(?:)", "[a-c]{2,}", "日本", "(?<n>b)", `\k<n>`, "(?i:b)", `[\q{ab|c}]`}
	inputs := []string{"", "a", "abc", "aabbcc", "xabcabcx", "ababab", "aaa bbb ccc abc", "x1 xyz 12 xyz9", "é日本ab😀abc", "\x01ab\x02c\x01\x02", "ccab\nabcc", "xxabab日本abc", "ABCabcAbC xYz"}
	seed := uint32(1)
	rnd := func(n int) int {
		seed = seed*1103515245 + 12345
		return int(seed>>8) % n
	}
	for range 300 {
		var p strings.Builder
		for range 1 + rnd(5) {
			p.WriteString(atoms[rnd(len(atoms))])
			if rnd(8) == 0 {
				p.WriteString("|")
			}
		}
		f.Add(p.String(), inputs[rnd(len(inputs))])
	}
	// Literals at the greatest distance from the start of a match.
	f.Add(".{2}xyz", "a\nbxyz")
	f.Add(`\d{1,3}(?:a|bc)x`, "1234bcx")
	f.Add(`(?<=b)(?:a|日本)x`, "b日本x")
	flagSets := []wtf8.String{"", "g", "i", "m", "s", "u", "y", "iu", "uy", "v", "iv"}
	f.Fuzz(func(t *testing.T, pattern, input string) {
		p := wtf8.FromValidUTF8(nil, pattern)
		// \x01 and \x02 stand for lone surrogates.
		var us []uint16
		for _, r := range input {
			switch r {
			case 1:
				us = append(us, 0xD83D)
			case 2:
				us = append(us, 0xDE00)
			default:
				if r >= 0x10000 {
					r -= 0x10000
					us = append(us, uint16(0xD800+r>>10), uint16(0xDC00+r&0x3FF))
				} else {
					us = append(us, uint16(r))
				}
			}
		}
		s := wtf8.FromUTF16(us)
		// The matches from every start can take far longer than the fuzzer allows for one input, as
		// with a long subject that a pattern backtracks over from each start. poller stops them.
		poller := &stopAtPoller{n: 1 << 10}
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stop); !ok {
					panic(r)
				}
				t.Skip("too slow")
			}
		}()
		var m regexp.Matcher
		for _, flags := range flagSets {
			fl, err := regexp.ParseFlags(flags)
			if err != nil {
				t.Fatal(err)
			}
			re, err := regexp.Compile(nil, unicodeversion.Default(), p, fl)
			if err != nil {
				continue
			}
			ref, err := regexp.Compile(nil, unicodeversion.Default(), "(?:"+p+`)|[^\s\S]`, fl)
			if err != nil {
				continue
			}
			for start := 0; start <= len(us); start++ {
				got := slices.Clone(mustMatch(t, re, poller, &m, s, start))
				want := mustMatch(t, ref, poller, &m, s, start)
				if !slices.Equal(got, want) {
					t.Errorf("Match /%s/%s on %q from %d: got %v, want %v", pattern, flags, input, start, got, want)
				}
				got = slices.Clone(mustFind(t, re, poller, &m, s, start))
				want = mustFind(t, ref, poller, &m, s, start)
				if !slices.Equal(got, want) {
					t.Errorf("Find /%s/%s on %q from %d: got %v, want %v", pattern, flags, input, start, got, want)
				}
			}
		}
	})
}

func TestEmptyRepeatLargeMin(t *testing.T) {
	var m regexp.Matcher
	for _, tc := range []struct {
		pattern wtf8.String
		flags   wtf8.String
		input   wtf8.String
		want    []int
	}{
		{`(?:){2147483647}`, "", "", []int{0, 0}},
		{`(?:){2147483647}`, "", "abc", []int{0, 0}},
		{`(?:){2147483647}?`, "", "", []int{0, 0}},
		{`(?:){2147483647,}?`, "", "abc", []int{0, 0}},
		{`(a?){2147483647}`, "", "", []int{0, 0, 0, 0}},
		{`(?:|a){2147483647}`, "", "", []int{0, 0}},
		{`(a??){2147483647}`, "", "", []int{0, 0, 0, 0}},
		{`(a??){2147483647}b`, "", "", nil},
		{`(?:(?:){2147483647}){2147483647}`, "", "", []int{0, 0}},
		{`(?<=(?:){2147483647})a`, "", "a", []int{0, 1}},
		{`(?:){2147483647}`, "u", "α", []int{0, 0}},
		// Subtle ECMA-262 RepeatMatcher edge cases with backtracking choices.
		{`(|a){2}b`, "", "ab", []int{0, 2, 0, 1}},
		{`(|a){2}b`, "", "aab", []int{0, 3, 1, 2}},
		{`^(a?){2}\1$`, "", "aa", []int{0, 2, 0, 1}},
		{`(?:(?=(a))|){2}\1a`, "", "a", []int{0, 1, -1, -1}},
		{`(|a){2147483647}b`, "", "ab", []int{0, 2, 0, 1}},
		{`(|a){2147483647}b`, "", "aab", []int{0, 3, 1, 2}},
	} {
		re := mustCompile(t, tc.pattern, tc.flags)
		got := mustMatch(t, re, nil, &m, tc.input, 0)
		if !slices.Equal(got, tc.want) {
			t.Errorf("/%s/%s on %q: got %v, want %v", tc.pattern, tc.flags, tc.input, got, tc.want)
		}
	}

	// Failing huge-min pattern with no non-O_1 outcome reaching iRepEnd must abort
	// immediately without replaying O(min) iterations.
	re := mustCompile(t, `^(?:|a){2147483647}b$`, "")
	p := &countPoller{}
	if got, err := re.Match(p, &m, "xb", 0); err != nil || got != nil {
		t.Errorf("failing huge-min repeat on %q: got (%v, %v), want (nil, nil)", "xb", got, err)
	}
	if p.n != 0 {
		t.Errorf("failing huge-min repeat on %q: Poll called %d times, want 0", "xb", p.n)
	}

	// When a non-O_1 outcome does reach iRepEnd before failing later, fRepSkip replay
	// must stay O(1) stack and poll.
	p = &countPoller{}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stop); !ok {
					panic(r)
				}
			}
		}()
		_, _ = re.Match(p, &m, "axb", 0)
	}()
	if p.n != 1 {
		t.Errorf("failing huge-min repeat on %q: Poll called %d times, want 1", "axb", p.n)
	}
}

func TestResultsNonASCIIOrderAndPoll(t *testing.T) {
	var m regexp.Matcher
	// Nested, out-of-order (lookbehind), duplicate, and middle-of-surrogate-pair captures.
	re := mustCompile(t, `((?:(?<=(α))(.)))`, "")
	got := mustMatch(t, re, nil, &m, "α😀", 0)
	// "α" is 1 unit (0..1), "😀" without /u is 2 units; '.' matches high surrogate (1..2).
	want := []int{1, 2, 1, 2, 0, 1, 1, 2}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// Many nested captures on a long non-ASCII subject must run in linear scan time.
	// The depth stays within the nesting limit on GOARCH=wasm.
	const depth = 300
	nested := mustCompile(t, wtf8.String(strings.Repeat("(", depth)+".+"+strings.Repeat(")", depth)), "")
	subj := wtf8.String("α" + strings.Repeat("a", 50000))
	got = mustMatch(t, nested, nil, &m, subj, 0)
	if len(got) != 2*(depth+1) || got[0] != 0 || got[1] != 50001 || got[2*depth] != 0 || got[2*depth+1] != 50001 {
		t.Fatalf("nested non-ASCII match unexpected: len=%d first=%v last=%v", len(got), got[:2], got[len(got)-2:])
	}
}

func TestIndexFoldASCIIFallback(t *testing.T) {
	tests := []struct {
		name    string
		pattern wtf8.String
		input   wtf8.String
		want    []int
	}{
		{
			name:    "adversarial_nomatch",
			pattern: wtf8.String(strings.Repeat("q", 50000) + "a"),
			input:   wtf8.String(strings.Repeat("q", 100000)),
			want:    nil,
		},
		{
			name:    "key0_match_mixed_case",
			pattern: wtf8.String(strings.Repeat("q", 1000) + "a"),
			input:   wtf8.String(strings.Repeat("q", 500) + strings.Repeat("Q", 1000) + "A"),
			want:    []int{500, 1501},
		},
		{
			name:    "nonzero_key_match",
			pattern: wtf8.String(strings.Repeat("a", 1000) + "q"),
			input:   wtf8.String(strings.Repeat("a", 999) + strings.Repeat("q", 100) + strings.Repeat("A", 1000) + "Q"),
			want:    []int{1099, 2100},
		},
		{
			name:    "nonletter_key_match",
			pattern: wtf8.String(strings.Repeat("a", 200) + "!"),
			input:   wtf8.String(strings.Repeat("!", 200) + strings.Repeat("A", 200) + "!"),
			want:    []int{200, 401},
		},
		{
			name:    "periodic_overlap",
			pattern: wtf8.String(strings.Repeat("abac", 20) + "d"),
			input:   wtf8.String(strings.Repeat("ABAC", 19) + "ab" + strings.Repeat("AbAc", 20) + "D"),
			want:    []int{78, 159},
		},
		{
			name:    "prefix_with_suffix_regex",
			pattern: wtf8.String(strings.Repeat("q", 500) + `a\d+`),
			input:   wtf8.String(strings.Repeat("q", 1000) + strings.Repeat("Q", 500) + "A42"),
			want:    []int{1000, 1503},
		},
	}
	var m regexp.Matcher
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			re := mustCompile(t, tc.pattern, "i")
			got := mustMatch(t, re, nil, &m, tc.input, 0)
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}

	// Verify polling during KMP fallback on a long subject.
	re := mustCompile(t, wtf8.String(strings.Repeat("q", 1000)+"a"), "i")
	longInput := wtf8.String(strings.Repeat("q", 1<<19))
	p := &countPoller{}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stop); !ok {
					panic(r)
				}
			}
		}()
		_, _ = re.Match(p, &m, longInput, 0)
	}()
	if p.n != 1 {
		t.Errorf("KMP fallback: Poll called %d times, want 1", p.n)
	}
}

func TestNamedGroupMetadata(t *testing.T) {
	reNone := mustCompile(t, `(a)(b)`, "")
	if reNone.HasDuplicateNames() {
		t.Errorf("reNone.HasDuplicateNames() = true, want false")
	}
	if len(reNone.Names()) != 0 {
		t.Errorf("reNone.Names() = %v, want empty", reNone.Names())
	}
	if got := reNone.GroupIndices(nil, "a"); got != nil {
		t.Errorf("reNone.GroupIndices(a) = %v, want nil", got)
	}

	reUnique := mustCompile(t, `(?<a>x)(b)(?<c>y)`, "")
	if reUnique.HasDuplicateNames() {
		t.Errorf("reUnique.HasDuplicateNames() = true, want false")
	}
	if got := reUnique.GroupIndices(nil, "a"); !slices.Equal(got, []int{1}) {
		t.Errorf("reUnique.GroupIndices(a) = %v, want [1]", got)
	}
	if got := reUnique.GroupIndices(nil, "c"); !slices.Equal(got, []int{3}) {
		t.Errorf("reUnique.GroupIndices(c) = %v, want [3]", got)
	}
	if got := reUnique.GroupIndices(nil, "b"); got != nil {
		t.Errorf("reUnique.GroupIndices(b) = %v, want nil", got)
	}

	reDup := mustCompile(t, `(?:(?<x>a)|(?<x>b))(?<y>c)`, "")
	if !reDup.HasDuplicateNames() {
		t.Errorf("reDup.HasDuplicateNames() = false, want true")
	}
	if got := reDup.GroupIndices(nil, "x"); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("reDup.GroupIndices(x) = %v, want [1 2]", got)
	}
	if got := reDup.GroupIndices(nil, "y"); !slices.Equal(got, []int{3}) {
		t.Errorf("reDup.GroupIndices(y) = %v, want [3]", got)
	}

	if got := regexp.MaxNamedGroupLenForTest(reNone); got != 0 {
		t.Errorf("reNone maxNamedGroupLen = %d, want 0", got)
	}
	if got := regexp.MaxNamedGroupLenForTest(reUnique); got != 1 {
		t.Errorf("reUnique maxNamedGroupLen = %d, want 1", got)
	}
	oversized := wtf8.String(strings.Repeat("a", 1<<20))
	if got := reNone.GroupIndices(nil, oversized); got != nil {
		t.Errorf("reNone.GroupIndices(oversized) = %v, want nil", got)
	}
	if got := reUnique.GroupIndices(nil, oversized); got != nil {
		t.Errorf("reUnique.GroupIndices(oversized) = %v, want nil", got)
	}
}

func TestStringPropertyCache(t *testing.T) {
	const family = "\U0001F468\u200d\U0001F469\u200d\U0001F467"
	const keycap = "1\ufe0f\u20e3"
	patterns := []struct {
		pattern wtf8.String
		flags   wtf8.String
		input   wtf8.String
		want    []int
	}{
		{`^\p{RGI_Emoji}$`, "v", family, []int{0, 8}},
		{`^[\p{RGI_Emoji}]$`, "v", family, []int{0, 8}},
		{`^\p{RGI_Emoji}$`, "iv", family, []int{0, 8}},
		{`^\p{Emoji_Keycap_Sequence}$`, "v", keycap, []int{0, 3}},
		{`^\p{RGI_Emoji}$`, "v", "a", nil},
	}

	// Run repeatedly and concurrently to verify cache determinism, immutability, and race safety.
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			var m regexp.Matcher
			for range 3 {
				for _, tc := range patterns {
					re := mustCompile(t, tc.pattern, tc.flags)
					got := mustMatch(t, re, nil, &m, tc.input, 0)
					if !slices.Equal(got, tc.want) {
						t.Errorf("/%s/%s on %q: got %v, want %v", tc.pattern, tc.flags, tc.input, got, tc.want)
					}
				}
			}
		})
	}
	wg.Wait()
}

func TestMatchOutOfRangeStart(t *testing.T) {
	re := mustCompile(t, "$", "")
	var m regexp.Matcher
	for _, input := range []wtf8.String{"abc", "α😀"} {
		n := wtf8.Len(nil, input)
		for _, start := range []int{-10, -1, n + 1, n + 100} {
			if got := mustMatch(t, re, nil, &m, input, start); got != nil {
				t.Errorf("Match(%q, %d) = %v, want nil", input, start, got)
			}
			if got := mustFind(t, re, nil, &m, input, start); got != nil {
				t.Errorf("Find(%q, %d) = %v, want nil", input, start, got)
			}
		}
	}
}

func TestNestedQuantifiersWidthMemoizedAndPolled(t *testing.T) {
	// Deeply nested quantifiers wrapping a wide alternation must compile in linear time
	// without quadratic re-traversal of width(n).
	// The depth stays within the nesting limit on GOARCH=wasm.
	const depth = 300
	var b strings.Builder
	for range depth {
		b.WriteString("(?:")
	}
	b.WriteString("a")
	for range 500 {
		b.WriteString("|b")
	}
	for range depth {
		b.WriteString(")+")
	}
	re, err := regexp.Compile(nil, unicodeversion.Default(), wtf8.String(b.String()), 0)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	var m regexp.Matcher
	if got := mustMatch(t, re, nil, &m, "a", 0); !slices.Equal(got, []int{0, 1}) {
		t.Errorf("Match(\"a\") = %v, want [0 1]", got)
	}
}

func TestFirstSetSkipsAfterAnyAndPolls(t *testing.T) {
	// Many large Unicode classes after an "any" branch (lookahead) or in an optional sequence
	// should compile cleanly and invoke poll proportionally.
	pat := wtf8.String(`(?:(?=a)|` + strings.Repeat(`\p{L}|`, 40) + `z)`)
	re, err := regexp.Compile(nil, unicodeversion.Default(), pat, regexp.FlagUnicode)
	if err != nil {
		t.Fatalf("Compile(alt) failed: %v", err)
	}
	var m regexp.Matcher
	if got := mustMatch(t, re, nil, &m, "a", 0); !slices.Equal(got, []int{0, 0}) {
		t.Errorf("Match(\"a\") = %v, want [0 0]", got)
	}

	seqPat := wtf8.String(strings.Repeat(`\p{L}?`, 200))
	var p tickPoller
	if _, err := regexp.Compile(&p, unicodeversion.Default(), seqPat, regexp.FlagUnicode); err != nil {
		t.Fatalf("Compile(seq) failed: %v", err)
	}
	if p.n < 4 {
		t.Errorf("Compile(seq) polls = %d, want at least 4", p.n)
	}
}

func TestClassEscapeCaseFold(t *testing.T) {
	tests := []struct {
		pattern wtf8.String
		flags   wtf8.String
		input   wtf8.String
		want    []int
	}{
		// \D with /i.
		{pattern: `^\D$`, flags: "i", input: "a", want: []int{0, 1}},
		{pattern: `^\D$`, flags: "i", input: "ſ", want: []int{0, 1}},
		{pattern: `^\D$`, flags: "i", input: "0", want: nil},
		{pattern: `^\D$`, flags: "iu", input: "9", want: nil},
		{pattern: `^\D$`, flags: "iu", input: "K", want: []int{0, 1}},
		// \W with /iu vs /i.
		{pattern: `^\W$`, flags: "iu", input: "a", want: nil},
		{pattern: `^\W$`, flags: "iu", input: "A", want: nil},
		{pattern: `^\W$`, flags: "iu", input: "_", want: nil},
		{pattern: `^\W$`, flags: "iu", input: "ſ", want: nil},
		{pattern: `^\W$`, flags: "iu", input: "K", want: nil},
		{pattern: `^\W$`, flags: "iu", input: "-", want: []int{0, 1}},
		{pattern: `^\W$`, flags: "i", input: "ſ", want: []int{0, 1}},
		{pattern: `^\W$`, flags: "i", input: "K", want: []int{0, 1}},
		{pattern: `^\W$`, flags: "i", input: "a", want: nil},
		// \P{Ll} under /ui vs /vi vs [^\P{Ll}]/ui.
		// U+0138 ('ĸ') is in Ll and has no simple case-folding partner outside Ll.
		{pattern: `^\P{Ll}$`, flags: "ui", input: "a", want: []int{0, 1}},
		{pattern: `^\P{Ll}$`, flags: "ui", input: "A", want: []int{0, 1}},
		{pattern: `^\P{Ll}$`, flags: "ui", input: "0", want: []int{0, 1}},
		{pattern: `^\P{Ll}$`, flags: "ui", input: "\u0138", want: nil},
		{pattern: `^\P{Ll}$`, flags: "vi", input: "a", want: nil},
		{pattern: `^\P{Ll}$`, flags: "vi", input: "A", want: nil},
		{pattern: `^\P{Ll}$`, flags: "vi", input: "\u0138", want: nil},
		{pattern: `^\P{Ll}$`, flags: "vi", input: "0", want: []int{0, 1}},
		{pattern: `^[^\P{Ll}]$`, flags: "ui", input: "a", want: nil},
		{pattern: `^[^\P{Ll}]$`, flags: "ui", input: "A", want: nil},
		{pattern: `^[^\P{Ll}]$`, flags: "ui", input: "0", want: nil},
		{pattern: `^[^\P{Ll}]$`, flags: "ui", input: "\u0138", want: []int{0, 1}},
		{pattern: `^[\P{Ll}]$`, flags: "ui", input: "a", want: []int{0, 1}},
		{pattern: `^[\P{Ll}]$`, flags: "vi", input: "a", want: nil},
		{pattern: `^[\P{Ll}]$`, flags: "vi", input: "0", want: []int{0, 1}},
		{pattern: `^[^\P{Ll}]$`, flags: "vi", input: "a", want: []int{0, 1}},
		{pattern: `^[^\P{Ll}]$`, flags: "vi", input: "A", want: []int{0, 1}},
		{pattern: `^[^\P{Ll}]$`, flags: "vi", input: "0", want: nil},
		// [\D]/vi and combined complemented classes.
		{pattern: `^[\D]$`, flags: "vi", input: "a", want: []int{0, 1}},
		{pattern: `^[\D]$`, flags: "vi", input: "ſ", want: []int{0, 1}},
		{pattern: `^[\D]$`, flags: "vi", input: "0", want: nil},
		{pattern: `^[\D\S\W]$`, flags: "vi", input: "0", want: []int{0, 1}},
		{pattern: `^[\D\S\W]$`, flags: "iu", input: " ", want: []int{0, 1}},
		{pattern: `^[^\W]$`, flags: "iu", input: "K", want: []int{0, 1}},
		{pattern: `^[^\W]$`, flags: "iu", input: "-", want: nil},
		// Modifiers toggling IgnoreCase locally.
		{pattern: `^(?-i:\W)$`, flags: "iu", input: "K", want: []int{0, 1}},
		{pattern: `^(?i:\W)$`, flags: "u", input: "K", want: nil},
		{pattern: `^(?-i:\P{Ll})$`, flags: "vi", input: "A", want: []int{0, 1}},
		{pattern: `^(?-i:\P{Ll})$`, flags: "vi", input: "a", want: nil},
		{pattern: `^(?i:\P{Ll})$`, flags: "v", input: "A", want: nil},
	}
	var m regexp.Matcher
	for _, tc := range tests {
		re := mustCompile(t, tc.pattern, tc.flags)
		got := mustMatch(t, re, nil, &m, tc.input, 0)
		if !slices.Equal(got, tc.want) {
			t.Errorf("/%s/%s on %q: got %v, want %v", tc.pattern, tc.flags, tc.input, got, tc.want)
		}
	}
}

func TestDefaultMaxStackLargeMatch(t *testing.T) {
	re := mustCompile(t, `^(.|\n)*x`, "")
	// 400,000 characters exceeds the former 1<<20 cap (~259k) and fits in 2<<20 (~518k).
	input := wtf8.String(strings.Repeat("ab", 200000) + "x")
	var m regexp.Matcher
	got := mustMatch(t, re, nil, &m, input, 0)
	if !slices.Equal(got, []int{0, 400001, 399999, 400000}) {
		t.Errorf("got %v, want [0 400001 399999 400000]", got)
	}

	// Lowering MaxStack on a reused Matcher must still enforce the smaller limit.
	m.MaxStack = 100
	_, err := re.Match(nil, &m, wtf8.String(strings.Repeat("a", 500)+"x"), 0)
	if !errors.Is(err, regexp.ErrStackOverflow) {
		t.Errorf("reused Matcher with lowered MaxStack: err = %v, want ErrStackOverflow", err)
	}
}

func matchRecoverOverflow(poller poll.Poller, re *regexp.Regexp, m *regexp.Matcher, s wtf8.String, start int) (got []int, overflow, stopped bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(stop); ok {
				stopped = true
				return
			}
			panic(r)
		}
	}()
	caps, err := re.Match(poller, m, s, start)
	if errors.Is(err, regexp.ErrStackOverflow) {
		return nil, true, false
	}
	if err != nil {
		panic(err)
	}
	return slices.Clone(caps), false, false
}

func TestMaxStackGrowthAndOverflow(t *testing.T) {
	t.Run("clamp doubled capacity", func(t *testing.T) {
		re := mustCompile(t, `^(.|\n)*x`, "")
		// 19 chars need ~76 frames: initial 64 doubles to 128, clamped to MaxStack=100.
		var m regexp.Matcher
		m.MaxStack = 100
		got, overflow, _ := matchRecoverOverflow(nil, re, &m, wtf8.String(strings.Repeat("a", 19)+"x"), 0)
		if overflow {
			t.Errorf("unexpected ErrStackOverflow")
		}
		if !slices.Equal(got, []int{0, 20, 18, 19}) {
			t.Errorf("got %v, want [0 20 18 19]", got)
		}
	})

	t.Run("repEnd two-frame growth and overflow", func(t *testing.T) {
		// 60 outer captures plus repStart's 2 regs and the alternation's choice frame put
		// len(stack) at 63 when repEnd splices 2 frames (63+2 > 64).
		pat := wtf8.String(strings.Repeat("(", 60) + `(?:|a){2,}x` + strings.Repeat(")", 60))
		re := mustCompile(t, pat, "")

		var m regexp.Matcher
		m.MaxStack = 150
		got, overflow, _ := matchRecoverOverflow(nil, re, &m, "x", 0)
		if overflow {
			t.Errorf("repEnd growth with MaxStack=150: unexpected ErrStackOverflow")
		}
		if len(got) < 2 || got[0] != 0 || got[1] != 1 {
			t.Errorf("repEnd growth with MaxStack=150: got %v, want match [0 1 ...]", got)
		}

		// With MaxStack=64, len(stack) reaches 63 before repEnd needs 2 frames (65 > 64).
		var mOver regexp.Matcher
		mOver.MaxStack = 64
		_, overflow, _ = matchRecoverOverflow(nil, re, &mOver, "x", 0)
		if !overflow {
			t.Errorf("repEnd with MaxStack=64: did not panic with ErrStackOverflow")
		}
	})

	t.Run("overflow from setCap", func(t *testing.T) {
		pat := wtf8.String(strings.Repeat("(", 65) + "a" + strings.Repeat(")", 65))
		re := mustCompile(t, pat, "")
		var m regexp.Matcher
		m.MaxStack = 64
		_, overflow, _ := matchRecoverOverflow(nil, re, &m, "a", 0)
		if !overflow {
			t.Errorf("setCap overflow: did not panic with ErrStackOverflow")
		}
	})

	t.Run("overflow from setReg", func(t *testing.T) {
		pat := wtf8.String(strings.Repeat("(?:", 33) + "a" + strings.Repeat("){1,2}", 33))
		re := mustCompile(t, pat, "")
		var m regexp.Matcher
		m.MaxStack = 64
		_, overflow, _ := matchRecoverOverflow(nil, re, &m, "a", 0)
		if !overflow {
			t.Errorf("setReg overflow: did not panic with ErrStackOverflow")
		}
	})

	t.Run("clamp reused stack in non-ASCII run", func(t *testing.T) {
		re := mustCompile(t, `^(.|\n)*x`, "")
		input := wtf8.String("é" + strings.Repeat("a", 200) + "x")
		var m regexp.Matcher
		got, overflow, _ := matchRecoverOverflow(nil, re, &m, input, 0)
		if overflow {
			t.Fatalf("initial non-ASCII match: unexpected ErrStackOverflow")
		}
		if !slices.Equal(got, []int{0, 202, 200, 201}) {
			t.Errorf("initial non-ASCII match: got %v, want [0 202 200 201]", got)
		}

		m.MaxStack = 100
		_, overflow, _ = matchRecoverOverflow(nil, re, &m, input, 0)
		if !overflow {
			t.Errorf("reused Matcher non-ASCII match with MaxStack=100: did not panic with ErrStackOverflow")
		}
	})
}

// FuzzMaxStack compares matching with the default MaxStack against a smaller MaxStack on a
// reused Matcher, and checks that a subsequent default-limit match reproduces the first result.
func FuzzMaxStack(f *testing.F) {
	atoms := []string{"a", "b", "ab", "abc", "x", "xyz", "1", ".", `\d`, `\w`, `\s`, "[ab]", "[^a]", "(a)", "(ab|b)", "(?:a|bc)", "a*", "b+", "a?", ".*", ".*?", ".{2}", `\d{1,3}`, "b{2,}", "(a|)", "^", "$", `\b`, "(?=b)", "(?!a)", "(?<=a)", "(?<!b)", `\1`, "é", "😀", `\uD83D`, `\uDE00`, "(?:ab){1,2}", "a{0,2}", "(x)?", "(?:)", "[a-c]{2,}", "日本", "(?<n>b)", `\k<n>`, "(?i:b)", `[\q{ab|c}]`}
	inputs := []string{"", "a", "abc", "aabbcc", "xabcabcx", "ababab", "aaa bbb ccc abc", "x1 xyz 12 xyz9", "é日本ab😀abc", "\x01ab\x02c\x01\x02", "ccab\nabcc", "xxabab日本abc", "ABCabcAbC xYz"}
	seed := uint32(1)
	rnd := func(n int) int {
		seed = seed*1103515245 + 12345
		return int(seed>>8) % n
	}
	for range 300 {
		var p strings.Builder
		for range 1 + rnd(5) {
			p.WriteString(atoms[rnd(len(atoms))])
			if rnd(8) == 0 {
				p.WriteString("|")
			}
		}
		f.Add(p.String(), inputs[rnd(len(inputs))], uint16(8+rnd(4089)))
	}
	f.Add(`^(.|\n)*x`, "é"+strings.Repeat("a", 80)+"x", uint16(64))
	f.Add(`(?:|a){3,}x`, "aaax", uint16(8))
	f.Add(strings.Repeat("(", 20)+"a"+strings.Repeat(")", 20), "a", uint16(16))
	flagSets := []wtf8.String{"", "i", "m", "s", "u", "v"}
	f.Fuzz(func(t *testing.T, pattern, input string, smallLimit uint16) {
		p := wtf8.FromValidUTF8(nil, pattern)
		var us []uint16
		for _, r := range input {
			switch r {
			case 1:
				us = append(us, 0xD83D)
			case 2:
				us = append(us, 0xDE00)
			default:
				if r >= 0x10000 {
					r -= 0x10000
					us = append(us, uint16(0xD800+r>>10), uint16(0xDC00+r&0x3FF))
				} else {
					us = append(us, uint16(r))
				}
			}
		}
		s := wtf8.FromUTF16(us)
		limit := 8 + int(smallLimit)%4089
		poller := &stopAtPoller{n: 1 << 10}
		var m regexp.Matcher
		for _, flags := range flagSets {
			fl, err := regexp.ParseFlags(flags)
			if err != nil {
				t.Fatal(err)
			}
			re, err := regexp.Compile(nil, unicodeversion.Default(), p, fl)
			if err != nil {
				continue
			}
			for start := 0; start <= len(us); start++ {
				m.MaxStack = 0
				first, overflow1, stopped1 := matchRecoverOverflow(poller, re, &m, s, start)
				if stopped1 {
					t.Skip("too slow")
				}
				if overflow1 {
					continue
				}

				m.MaxStack = limit
				second, overflow2, stopped2 := matchRecoverOverflow(poller, re, &m, s, start)
				if stopped2 {
					t.Skip("too slow")
				}
				if !overflow2 && !slices.Equal(second, first) {
					t.Errorf("MaxStack=%d /%s/%s on %q from %d: got %v, want %v", limit, pattern, flags, input, start, second, first)
				}

				m.MaxStack = 0
				third, overflow3, stopped3 := matchRecoverOverflow(poller, re, &m, s, start)
				if stopped3 {
					t.Skip("too slow")
				}
				if overflow3 || !slices.Equal(third, first) {
					t.Errorf("reused default MaxStack after %d /%s/%s on %q from %d: overflow=%v got %v, want %v", limit, pattern, flags, input, start, overflow3, third, first)
				}
			}
		}
	})
}

func TestStarMaxInt32Limit(t *testing.T) {
	var m regexp.Matcher
	for _, tc := range []struct {
		pattern wtf8.String
		input   wtf8.String
		want    []int
	}{
		{
			pattern: `b[^x]{0,2147483647}`,
			input:   "ba",
			want:    []int{0, 2},
		},
		{
			pattern: `b[\s\S]{0,2147483647}a`,
			input:   "ba",
			want:    []int{0, 2},
		},
		{
			pattern: `ba{0,2147483647}`,
			input:   "ba",
			want:    []int{0, 2},
		},
	} {
		re := mustCompile(t, tc.pattern, "")
		got := mustMatch(t, re, nil, &m, tc.input, 0)
		if !slices.Equal(got, tc.want) {
			t.Errorf("/%s/ on %q: got %v, want %v", tc.pattern, tc.input, got, tc.want)
		}
	}
}

func TestFoldedLiteralRuns(t *testing.T) {
	const n = 1 << 16
	// A supplementary character crosses the parser page boundary in non-Unicode mode.
	prefix := strings.Repeat("a", n-1)
	re := mustCompile(t, wtf8.String("(?<="+prefix+"😀)bC"), "i")
	var m regexp.Matcher
	if got := mustMatch(t, re, nil, &m, wtf8.String(prefix+"😀Bc"), 0); !slices.Equal(got, []int{n + 1, n + 3}) {
		t.Errorf("lookbehind: %v", got)
	}
	re = mustCompile(t, "^(?:ks)+$", "iu")
	if got := mustMatch(t, re, nil, &m, "KſKS", 0); !slices.Equal(got, []int{0, 4}) {
		t.Errorf("Unicode fold: %v", got)
	}
}

func TestUnicodeSetsStringPropertyLimit(t *testing.T) {
	// A single \p{RGI_Emoji} compiles and matches multi-rune emoji sequences.
	re := mustCompile(t, `\p{RGI_Emoji}`, "v")
	var m regexp.Matcher
	if got := mustMatch(t, re, nil, &m, "a\U0001F469\u200D\U0001F4BBb", 0); !slices.Equal(got, []int{1, 6}) {
		t.Errorf("Match(RGI_Emoji) = %v, want [1 6]", got)
	}
	// Repeating \p{RGI_Emoji} past the node/instruction limit fails cleanly with a syntax error
	// in both Validate and Compile.
	pat := wtf8.String(strings.Repeat(`\p{RGI_Emoji}`, 200))
	vErr := regexp.Validate(nil, unicodeversion.Default(), pat, "v")
	_, cErr := regexp.Compile(nil, unicodeversion.Default(), pat, regexp.FlagUnicodeSets)
	if !errors.Is(cErr, regexp.ErrSyntax) {
		t.Errorf("Compile(repeated RGI_Emoji) error = %v, want ErrSyntax", cErr)
	}
	if !sameError(vErr, cErr) {
		t.Errorf("repeated RGI_Emoji parity: Validate=%v, Compile=%v", vErr, cErr)
	}
}

func TestValidateCompileSizeParity(t *testing.T) {
	tests := []struct {
		name    string
		pattern wtf8.String
		flags   wtf8.String
		wantErr bool
	}{
		{
			name:    "repeated RGI_Emoji",
			pattern: wtf8.String(strings.Repeat(`\p{RGI_Emoji}`, 200)),
			flags:   "v",
			wantErr: true,
		},
		{
			name:    "repeated RGI_Emoji in lookbehind",
			pattern: wtf8.String(`(?<=` + strings.Repeat(`\p{RGI_Emoji}`, 80) + `)`),
			flags:   "v",
			wantErr: true,
		},
		{
			name:    "repeated class string union",
			pattern: wtf8.String(strings.Repeat(`[\p{RGI_Emoji}\q{ab}]`, 200)),
			flags:   "v",
			wantErr: true,
		},
		{
			name:    "repeated class string subtraction empties strings",
			pattern: wtf8.String(strings.Repeat(`[\p{RGI_Emoji}--\p{RGI_Emoji}]`, 200)),
			flags:   "v",
			wantErr: false,
		},
		{
			name:    "oversized alternation",
			pattern: wtf8.String(strings.Repeat("a|", 200000) + "a"),
			flags:   "",
			wantErr: true,
		},
		{
			name:    "oversized quantifiers",
			pattern: wtf8.String(strings.Repeat("a*", 150000)),
			flags:   "",
			wantErr: true,
		},
		{
			name:    "oversized lookbehind literal",
			pattern: wtf8.String("(?<=" + strings.Repeat("a", 600000) + ")"),
			flags:   "",
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, err := regexp.ParseFlags(tc.flags)
			if err != nil {
				t.Fatalf("ParseFlags(%q): %v", tc.flags, err)
			}
			vErr := regexp.Validate(nil, unicodeversion.Default(), tc.pattern, tc.flags)
			_, cErr := regexp.Compile(nil, unicodeversion.Default(), tc.pattern, f)
			if tc.wantErr {
				if !errors.Is(cErr, regexp.ErrSyntax) {
					t.Errorf("Compile error = %v, want ErrSyntax", cErr)
				}
			} else if cErr != nil {
				t.Errorf("Compile error = %v, want nil", cErr)
			}
			if !sameError(vErr, cErr) {
				t.Errorf("parity mismatch: Validate=%v, Compile=%v", vErr, cErr)
			}
		})
	}
}

func TestClassCompactionAllocations(t *testing.T) {
	allocs := func(n int) float64 {
		pattern := wtf8.String("[" + strings.Repeat("a", n))
		return testing.AllocsPerRun(1, func() {
			if _, err := regexp.Compile(nil, unicodeversion.Default(), pattern, 0); err == nil {
				t.Error("unterminated class compiled successfully")
			}
		})
	}
	if small, large := allocs(16<<10), allocs(8<<20); large > small+1 {
		t.Errorf("growing a repeated class increased allocations from %v to %v", small, large)
	}
}

func TestRepeatedClassPropertyCompactionAndPoll(t *testing.T) {
	for _, flags := range []regexp.Flags{regexp.FlagUnicode, regexp.FlagUnicodeSets} {
		pat := wtf8.String("[" + strings.Repeat(`\p{CWCM}`, 2000) + "]")
		var p tickPoller
		re, err := regexp.Compile(&p, unicodeversion.Default(), pat, flags)
		if err != nil {
			t.Fatalf("Compile(flags=%s) failed: %v", flags, err)
		}
		if p.n == 0 {
			t.Errorf("Compile(flags=%s) polls = 0, want > 0", flags)
		}
		var m regexp.Matcher
		if got := mustMatch(t, re, nil, &m, "a", 0); !slices.Equal(got, []int{0, 1}) {
			t.Errorf("Match(flags=%s, \"a\") = %v, want [0 1]", flags, got)
		}
		if got := mustMatch(t, re, nil, &m, "0", 0); got != nil {
			t.Errorf("Match(flags=%s, \"0\") = %v, want nil", flags, got)
		}

		// Verify cancellation stops compilation promptly.
		stop := errors.New("stop-class-compile")
		var cp cancelPoller
		cp.limit = 2
		cp.err = stop
		var got any
		func() {
			defer func() { got = recover() }()
			_, _ = regexp.Compile(&cp, unicodeversion.Default(), pat, flags)
		}()
		if got != stop {
			t.Errorf("Compile(flags=%s) cancel recover = %v, want %v", flags, got, stop)
		}
	}
}

type cancelPoller struct {
	n     int
	limit int
	err   error
}

func (p *cancelPoller) Poll() {
	p.n++
	if p.n >= p.limit {
		panic(p.err)
	}
}

func TestRegexpByteSize(t *testing.T) {
	pat := wtf8.String(strings.Repeat(`(\p{L}|\p{N})`, 30))
	re := mustCompile(t, pat, "u")
	if got := re.ByteSize(); got <= len(pat)*10 {
		t.Errorf("ByteSize(len=%d) = %d, want > %d", len(pat), got, len(pat)*10)
	}
}

func TestMatcherReleaseClearsPollerAndCaps(t *testing.T) {
	var m regexp.Matcher

	// 1. Verify poller is cleared after match so a dropped poller (e.g. ExecutionContext) is collected.
	// Pad past Go's tiny-allocator threshold so weak.Make does not share a slot with
	// small pointer-free slices retained by Matcher (e.g. caps/out on 32-bit platforms).
	type paddedPoller struct {
		tickPoller
		_ [32]byte
	}
	var wp weak.Pointer[paddedPoller]
	func() {
		p := new(paddedPoller)
		wp = weak.Make(p)
		re := mustCompile(t, "abc", "")
		if got := mustMatch(t, re, p, &m, "xyzabc", 0); got == nil {
			t.Fatal("expected match")
		}
	}()
	var collected bool
	for range 30 {
		runtime.GC()
		if wp.Value() == nil {
			collected = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !collected {
		t.Error("Matcher retained poller after Match returned")
	}

	// 2. Verify oversized capture/reg/lookaround slices are dropped after a non-match
	// and after a subsequent small match.
	bigPat := wtf8.String(strings.Repeat("(a)", 300) + "z")
	bigRe := mustCompile(t, bigPat, "")
	// Non-match: release(false) drops caps/out/capsLow immediately.
	if got := mustMatch(t, bigRe, nil, &m, wtf8.String(strings.Repeat("a", 300)), 0); got != nil {
		t.Fatal("expected non-match")
	}
	_, capsCap, outCap, orderCap, capsLowCap, regsCap, looksCap := regexp.MatcherCapacitiesForTest(&m)
	if capsCap > regexp.MaxIdleCapturesForTest || outCap > regexp.MaxIdleCapturesForTest ||
		orderCap > regexp.MaxIdleCapturesForTest || capsLowCap > regexp.MaxIdleCapturesForTest ||
		regsCap > regexp.MaxIdleRegsForTest || looksCap > regexp.MaxIdleLooksForTest {
		t.Errorf("oversized capacities after non-match: caps=%d out=%d order=%d capsLow=%d regs=%d looks=%d",
			capsCap, outCap, orderCap, capsLowCap, regsCap, looksCap)
	}

	// Match with >300 captures, verify Span works, then ReleaseIdle drops oversized buffers.
	if got := mustMatch(t, bigRe, nil, &m, wtf8.String(strings.Repeat("a", 300)+"z"), 0); got == nil {
		t.Fatal("expected match")
	}
	if start, end := m.Span(300); start.Byte != 299 || end.Byte != 300 {
		t.Errorf("Span(300) = (%v, %v), want (299, 300)", start, end)
	}
	m.ReleaseIdle()
	_, capsCap, outCap, orderCap, capsLowCap, regsCap, looksCap = regexp.MatcherCapacitiesForTest(&m)
	if capsCap > regexp.MaxIdleCapturesForTest || outCap > regexp.MaxIdleCapturesForTest ||
		orderCap > regexp.MaxIdleCapturesForTest || capsLowCap > regexp.MaxIdleCapturesForTest ||
		regsCap > regexp.MaxIdleRegsForTest || looksCap > regexp.MaxIdleLooksForTest {
		t.Errorf("oversized capacities after ReleaseIdle: caps=%d out=%d order=%d capsLow=%d regs=%d looks=%d",
			capsCap, outCap, orderCap, capsLowCap, regsCap, looksCap)
	}

	// Match with >300 captures, then run a small match and verify caps shrink.
	if got := mustMatch(t, bigRe, nil, &m, wtf8.String(strings.Repeat("a", 300)+"z"), 0); got == nil {
		t.Fatal("expected match")
	}
	smallRe := mustCompile(t, "a", "")
	if got := mustMatch(t, smallRe, nil, &m, "a", 0); got == nil {
		t.Fatal("expected small match")
	}
	_, capsCap, outCap, orderCap, capsLowCap, regsCap, looksCap = regexp.MatcherCapacitiesForTest(&m)
	if capsCap > regexp.MaxIdleCapturesForTest || outCap > regexp.MaxIdleCapturesForTest ||
		orderCap > regexp.MaxIdleCapturesForTest || capsLowCap > regexp.MaxIdleCapturesForTest ||
		regsCap > regexp.MaxIdleRegsForTest || looksCap > regexp.MaxIdleLooksForTest {
		t.Errorf("oversized capacities after small match: caps=%d out=%d order=%d capsLow=%d regs=%d looks=%d",
			capsCap, outCap, orderCap, capsLowCap, regsCap, looksCap)
	}

	// 3. Verify poller and oversized buffers are released when Poll panics mid-match.
	var wpPanic weak.Pointer[paddedPoller]
	func() {
		p := new(paddedPoller)
		wpPanic = weak.Make(p)
		panicRe := mustCompile(t, wtf8.String(strings.Repeat("(a)", 300)+"(?:b+)+$"), "")
		input := wtf8.String(strings.Repeat("a", 300) + strings.Repeat("b", 40) + "c")
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stop); !ok {
					panic(r)
				}
			}
		}()
		_, _ = panicRe.Match(poll.Func(func() {
			p.Poll()
			panic(stop{})
		}), &m, input, 0)
	}()
	_, capsCap, outCap, orderCap, capsLowCap, regsCap, looksCap = regexp.MatcherCapacitiesForTest(&m)
	if capsCap > regexp.MaxIdleCapturesForTest || outCap > regexp.MaxIdleCapturesForTest ||
		orderCap > regexp.MaxIdleCapturesForTest || capsLowCap > regexp.MaxIdleCapturesForTest ||
		regsCap > regexp.MaxIdleRegsForTest || looksCap > regexp.MaxIdleLooksForTest {
		t.Errorf("oversized capacities after poll panic: caps=%d out=%d order=%d capsLow=%d regs=%d looks=%d",
			capsCap, outCap, orderCap, capsLowCap, regsCap, looksCap)
	}
	collected = false
	for range 30 {
		runtime.GC()
		if wpPanic.Value() == nil {
			collected = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !collected {
		t.Error("Matcher retained poller after poll panic")
	}
	runtime.KeepAlive(&m)
}

func TestUnicodeSetsRepeatedSubtractAndWholeLiteral(t *testing.T) {
	pat := wtf8.String(`[\p{RGI_Emoji}` + strings.Repeat("--a", 200) + `]`)
	if err := regexp.Validate(nil, unicodeversion.Default(), pat, "v"); err != nil {
		t.Fatalf("Validate(%q) failed: %v", pat[:32], err)
	}
	re := mustCompile(t, pat, "v")
	var m regexp.Matcher
	if got := mustMatch(t, re, nil, &m, "😀", 0); !slices.Equal(got, []int{0, 2}) {
		t.Errorf("Match emoji = %v, want [0 2]", got)
	}

	// Huge plain ASCII literal pattern (> 1 MiB) should report WholeLiteral without rescanning UTF-8.
	bigLit := wtf8.String(strings.Repeat("a", (1<<20)+16))
	bigRe := mustCompile(t, bigLit, "")
	if got, ok := bigRe.WholeLiteral(); !ok || len(got) != len(bigLit) {
		t.Errorf("WholeLiteral(bigLit) = (len=%d, %v), want (len=%d, true)", len(got), ok, len(bigLit))
	}
}

func TestAltDispatchByteSizeAndNoASCIIPoll(t *testing.T) {
	// Non-ASCII literal keeps WholeLiteral intact when prog.noASCII is set.
	nonASCIIRe := mustCompile(t, "こんにちは", "")
	if got, ok := nonASCIIRe.WholeLiteral(); !ok || got != "こんにちは" {
		t.Errorf("WholeLiteral(こんにちは) = (%q, %v), want (\"こんにちは\", true)", got, ok)
	}

	// Repeated failing matches on prog.noASCII must still poll.
	var polls int
	poller := poll.Func(func() { polls++ })
	var m regexp.Matcher
	for range 1 << 15 {
		if got := mustMatch(t, nonASCIIRe, poller, &m, "ascii", 0); got != nil {
			t.Fatalf("unexpected match: %v", got)
		}
	}
	if polls == 0 {
		t.Error("expected poller to be called during repeated noASCII short-circuit matches")
	}

	// Dispatched alternation accounts for its dispatch table in ByteSize.
	smallAlt := mustCompile(t, "a1|b1|c1|d1", "")
	dispatchedAlt := mustCompile(t, "a1|b1|c1|d1|e1|f1|g1|h1|i1", "")
	if dispatchedAlt.ByteSize() <= smallAlt.ByteSize()+1024 {
		t.Errorf("dispatched ByteSize = %d, expected at least 1024 bytes above small alt (%d)",
			dispatchedAlt.ByteSize(), smallAlt.ByteSize())
	}
	if regexp.AltTableCountForTest(dispatchedAlt) == 0 {
		t.Error("expected dispatchedAlt to emit at least one alt dispatch table")
	}
}

func TestAltDispatchBoundedAmplification(t *testing.T) {
	// buildAmp constructs an alternation with k distinct single-byte lead branches
	// plus one branch matching any of those k lead bytes followed by sub, so naive
	// lead-byte dispatch would duplicate sub k times.
	buildAmp := func(k int, sub string) string {
		var b strings.Builder
		b.WriteString("(?:")
		for i := range k {
			fmt.Fprintf(&b, "\\x%02x!|", i)
		}
		fmt.Fprintf(&b, "[\\x00-\\x%02x]%s)", k-1, sub)
		return b.String()
	}

	leaf := strings.Repeat("(?:xy|zw)", 12) + "END"
	cases := []struct {
		name  string
		outer int
		inner int
	}{
		{
			name:  "40x40",
			outer: 40,
			inner: 40,
		},
		{
			name:  "128x128",
			outer: 128,
			inner: 128,
		},
	}
	var m regexp.Matcher
	wantLeaf := strings.Repeat("xy", 12) + "END"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pat := wtf8.String(buildAmp(tc.outer, buildAmp(tc.inner, leaf)))
			re := mustCompile(t, pat, "")
			if insts := regexp.InstCountForTest(re); insts > limits.MaxRegExpInsts {
				t.Errorf("InstCount = %d, want <= %d", insts, limits.MaxRegExpInsts)
			}
			if bs := re.ByteSize(); bs > limits.MaxRegExpInsts*64 {
				t.Errorf("ByteSize = %d, unexpectedly large", bs)
			}
			// Match through the shared nested branch.
			hit := wtf8.String("\x05\x06" + wantLeaf)
			if got := mustMatch(t, re, nil, &m, hit, 0); !slices.Equal(got, []int{0, len(hit)}) {
				t.Errorf("Match(hit) = %v, want [0 %d]", got, len(hit))
			}
			// Match through a distinct outer branch.
			outerHit := wtf8.String("\x05!")
			if got := mustMatch(t, re, nil, &m, outerHit, 0); !slices.Equal(got, []int{0, 2}) {
				t.Errorf("Match(outerHit) = %v, want [0 2]", got)
			}
			// Non-match.
			if got := mustMatch(t, re, nil, &m, "\x05\x06nope", 0); got != nil {
				t.Errorf("Match(non-match) = %v, want nil", got)
			}
		})
	}
}

func TestPollASCIIStraightLine(t *testing.T) {
	t.Run("repeated cheap attempts", func(t *testing.T) {
		re := mustCompile(t, `a[bc]`, "")
		input := wtf8.String(strings.Repeat("a", 60000))
		var m regexp.Matcher
		var p tickPoller
		if got := mustMatch(t, re, &p, &m, input, 0); got != nil {
			t.Fatalf("Match = %v, want nil", got)
		}
		if p.n < 3 {
			t.Errorf("got %d polls, want at least 3", p.n)
		}
	})

	t.Run("long straight-line program", func(t *testing.T) {
		const n = 20000
		re := mustCompile(t, wtf8.String(strings.Repeat(`\d`, n)), "")
		input := wtf8.String(strings.Repeat("0", n))
		var m regexp.Matcher
		var p tickPoller
		// Prime the matcher so the initial step budget is full before the match under test.
		mustMatch(t, mustCompile(t, `.`, ""), &p, &m, "x", 0)
		p.n = 0
		if got := mustMatch(t, re, &p, &m, input, 0); !slices.Equal(got, []int{0, n}) {
			t.Fatalf("Match = %v, want [0 %d]", got, n)
		}
		if p.n < 1 {
			t.Errorf("got %d polls for %d-instruction straight-line ASCII match, want at least 1", p.n, n)
		}
	})

	t.Run("short literals and word boundaries", func(t *testing.T) {
		pattern := wtf8.String("[ab]" + strings.Repeat(strings.Repeat("a", 64)+`\B`, 8190) + "[01]")
		re := mustCompile(t, pattern, "")
		input := wtf8.String(strings.Repeat("a", 8190*64+16384))
		var m regexp.Matcher
		// Prime the matcher so the initial step budget is full before the match under test.
		mustMatch(t, mustCompile(t, `.`, ""), nil, &m, "x", 0)
		stopped := false
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(stop); ok {
						stopped = true
						return
					}
					panic(r)
				}
			}()
			_, _ = re.Match(&stopAtPoller{n: 1}, &m, input, 0)
		}()
		if !stopped {
			t.Errorf("match was not stopped by poller")
		}
	})

	t.Run("repeated near-pollInterval straight-line attempts", func(t *testing.T) {
		const n = 16380
		re := mustCompile(t, wtf8.String(strings.Repeat(`\d`, n)+"[xy]"), "")
		input := wtf8.String(strings.Repeat("0", n+8))
		var m regexp.Matcher
		mustMatch(t, mustCompile(t, `.`, ""), nil, &m, "x", 0)
		stopped := false
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(stop); ok {
						stopped = true
						return
					}
					panic(r)
				}
			}()
			_, _ = re.Match(&stopAtPoller{n: 1}, &m, input, 0)
		}()
		if !stopped {
			t.Errorf("match was not stopped by poller")
		}
	})
}

// TestSkipToFirstBytesIsLinear checks that a search for one of several first bytes does not scan
// the rest of the subject for the bytes that are absent.
func TestSkipToFirstBytesIsLinear(t *testing.T) {
	short := wtf8.String(strings.Repeat("x", 1<<9))
	long := wtf8.String(strings.Repeat("x", 1<<20))
	for _, pattern := range []wtf8.String{`[ax]`, `[acex]`} {
		re := mustCompile(t, pattern, "")
		var m regexp.Matcher
		elapsed := func(input wtf8.String) time.Duration {
			start := time.Now()
			for i := range 1 << 14 {
				pos := i & 0xff
				m.SetASCII(input, true)
				if got := mustFind(t, re, nil, &m, input, pos); !slices.Equal(got, []int{pos, pos + 1}) {
					t.Fatalf("/%s/: Find from %d = %v", pattern, pos, got)
				}
			}
			return time.Since(start)
		}
		// Scanning far ahead for each match takes over twenty times as long.
		// Retry a few times so a single scheduling or GC pause does not fail the check.
		var s, l time.Duration
		var ok bool
		for range 5 {
			s, l = elapsed(short), elapsed(long)
			if l <= 8*s {
				ok = true
				break
			}
		}
		if !ok {
			t.Errorf("/%s/: matches take %v in a short subject and %v in a long one", pattern, s, l)
		}
	}
}

func TestSkipToFirstBytesAcrossWindows(t *testing.T) {
	re := mustCompile(t, `[acex]`, "")
	var m regexp.Matcher
	for _, first := range []int{0, 255, 256, 767, 768, 3000} {
		for _, b := range []string{"a", "x"} {
			// The later byte must not hide the first one, whichever is searched for first.
			input := wtf8.String(strings.Repeat("-", first) + b + "-ax")
			if got := mustFind(t, re, nil, &m, input, 0); !slices.Equal(got, []int{first, first + 1}) {
				t.Errorf("Find of %q at %d = %v", b, first, got)
			}
		}
	}
	if got := mustFind(t, re, nil, &m, wtf8.String(strings.Repeat("-", 3000)), 0); got != nil {
		t.Errorf("Find without a match = %v, want nil", got)
	}
}

// TestNestedAltDispatchOverflow checks that nested alternations that exceed the instruction limit
// while they are dispatched are not compiled again at each level.
func TestNestedAltDispatchOverflow(t *testing.T) {
	// The groups compile to more instructions than the parser counts for them, so the pattern is
	// accepted and still exceeds the limit.
	body := `(?<=` + strings.Repeat(`(?:a|\p{RGI_Emoji})`, limits.MaxRegExpInsts/17000) +
		strings.Repeat(`(?:a|(\u00e9))`, 2360) + `)`
	pattern := func(depth int) wtf8.String {
		return wtf8.String(strings.Repeat(`(?:a|b*c|c1|d|e|f|g|h`, depth) + body + strings.Repeat(`)`, depth))
	}
	var shallow tickPoller
	re, err := regexp.Compile(&shallow, unicodeversion.Default(), pattern(1), regexp.FlagUnicodeSets)
	if err != nil {
		t.Fatal(err)
	}
	if n := regexp.InstCountForTest(re); n <= limits.MaxRegExpInsts {
		t.Fatalf("the pattern compiles to %d instructions, want more than %d", n, limits.MaxRegExpInsts)
	}
	const depth = 12
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(stop); !ok {
				panic(r)
			}
			t.Errorf("Compile at depth %d polls more than twice as often as at depth 1 (%d polls)", depth, shallow.n)
		}
	}()
	if _, err := regexp.Compile(&stopAtPoller{n: 2 * shallow.n}, unicodeversion.Default(), pattern(depth), regexp.FlagUnicodeSets); err != nil {
		t.Error(err)
	}
}

// TestFoldedPropertyClassesPoll checks that closing classes over case equivalence polls.
func TestFoldedPropertyClassesPoll(t *testing.T) {
	var p tickPoller
	if _, err := regexp.Compile(&p, unicodeversion.Default(), wtf8.String(strings.Repeat(`\p{L}`, 1000)), regexp.FlagUnicode|regexp.FlagIgnoreCase); err != nil {
		t.Fatal(err)
	}
	if p.n < 10 {
		t.Errorf("got %d polls for 1000 classes, want at least 10", p.n)
	}
}

func TestPollDuplicateNamedBackref(t *testing.T) {
	const dupes = 2000
	var b strings.Builder
	b.WriteString("(?:")
	for i := range dupes {
		if i > 0 {
			b.WriteByte('|')
		}
		b.WriteString("(?<x>x)")
	}
	b.WriteString(`)?a\k<x>[yz]`)
	re := mustCompile(t, wtf8.String(b.String()), "")

	var m regexp.Matcher
	// Verify matching behavior with duplicate named capture groups.
	if got := mustMatch(t, re, nil, &m, "xaxy", 0); len(got) < 2 || got[0] != 0 || got[1] != 4 {
		t.Fatalf("Match(%q) = %v, want span [0 4]", "xaxy", got)
	}

	// Prime the matcher so the initial step budget is full before the match under test.
	var p tickPoller
	mustMatch(t, mustCompile(t, `.`, ""), &p, &m, "x", 0)
	p.n = 0

	// Each position matches 'a', scans all dupes unset refs in backref, then fails on [yz].
	input := wtf8.String(strings.Repeat("a", 20))
	if got := mustMatch(t, re, &p, &m, input, 0); got != nil {
		t.Fatalf("Match = %v, want nil", got)
	}
	if p.n < 2 {
		t.Errorf("got %d polls for %d duplicate-named backref scans, want at least 2", p.n, dupes*len(input))
	}

	// Verify cooperative cancellation stops the duplicate-named backref scan.
	mustMatch(t, mustCompile(t, `.`, ""), nil, &m, "x", 0)
	stopped := false
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stop); ok {
					stopped = true
					return
				}
				panic(r)
			}
		}()
		_, _ = re.Match(&stopAtPoller{n: 1}, &m, input, 0)
	}()
	if !stopped {
		t.Errorf("match was not stopped by poller")
	}
}

func TestPollMatchMissPaths(t *testing.T) {
	const size = 100_000 // <= scanChunk (256 KiB), > pollInterval (16384)
	asciiMiss := wtf8.String(strings.Repeat("a", size))
	nonASCIIMiss := wtf8.String(strings.Repeat("é", size/2))
	anchoredMiss := wtf8.String(strings.Repeat("a", size-1) + "b")

	cases := []struct {
		name    string
		pattern wtf8.String
		flags   wtf8.String
		input   wtf8.String
	}{
		{
			name:    "anchored prefix",
			pattern: wtf8.String("^" + strings.Repeat("a", size)),
			input:   anchoredMiss,
		},
		{
			name:    "need literal",
			pattern: `.*needle`,
			input:   asciiMiss,
		},
		{
			name:    "skip prefix",
			pattern: `needle.*`,
			input:   asciiMiss,
		},
		{
			name:    "skip foldPrefix",
			pattern: `needle.*`,
			flags:   "i",
			input:   asciiMiss,
		},
		{
			name:    "skip first single byte",
			pattern: `[z]`,
			input:   asciiMiss,
		},
		{
			name:    "skip first multi byte",
			pattern: `[xy]`,
			input:   asciiMiss,
		},
		{
			name:    "skip first ASCII range",
			pattern: `[x-z]`,
			input:   asciiMiss,
		},
		{
			name:    "skip first ASCII table",
			pattern: `[qwxz!@#]`,
			input:   asciiMiss,
		},
		{
			name:    "skip first non-ASCII",
			pattern: `[z]`,
			input:   nonASCIIMiss,
		},
	}

	primer := mustCompile(t, `.`, "")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			re := mustCompile(t, tc.pattern, tc.flags)
			var m regexp.Matcher
			var p tickPoller
			// Prime the matcher so the initial step budget is full before the match under test.
			mustMatch(t, primer, &p, &m, "x", 0)
			p.n = 0

			if got := mustMatch(t, re, &p, &m, tc.input, 0); got != nil {
				t.Fatalf("Match = %v, want nil", got)
			}
			if p.n < 1 {
				t.Errorf("got %d polls on %d-byte miss, want at least 1", p.n, len(tc.input))
			}
		})
	}
}

type allocChargePoller struct {
	polls        int
	charged      int
	totalCharged int
}

func (p *allocChargePoller) Poll() {
	p.polls++
}

func (p *allocChargePoller) ChargeAlloc(bytes int) {
	p.charged += bytes
	p.totalCharged += bytes
	for p.charged >= poll.Interval {
		p.charged -= poll.Interval
		p.polls++
	}
}

func TestStringsNodeSortFlushResidual(t *testing.T) {
	const prefixLen = 499
	makePair := func() [][]rune {
		a := make([]rune, prefixLen+1)
		b := make([]rune, prefixLen+1)
		for i := range prefixLen {
			a[i] = 'a'
			b[i] = 'a'
		}
		a[prefixLen] = 'b'
		b[prefixLen] = 'a'
		return [][]rune{a, b}
	}

	var p allocChargePoller
	regexp.SortStringsNodeForTest(&p, makePair())
	if p.polls != 0 {
		t.Errorf("single small sort triggered %d polls, want 0", p.polls)
	}
	if p.totalCharged < prefixLen {
		t.Errorf("single small sort charged %d, want at least %d", p.totalCharged, prefixLen)
	}

	const calls = (poll.Interval / prefixLen) + 10
	for range calls {
		regexp.SortStringsNodeForTest(&p, makePair())
	}
	if p.polls < 1 {
		t.Errorf("after %d small sorts (totalCharged=%d), got %d polls, want at least 1", calls+1, p.totalCharged, p.polls)
	}
}

func TestPollMatcherResidualAccounting(t *testing.T) {
	primer := mustCompile(t, `.`, "")

	t.Run("DirtyCaptures", func(t *testing.T) {
		// 500 capture groups (1000 dirty capture slots cleared per Match attempt) with a leading
		// [xy] that enters run/runASCII and immediately fails on [z0] so each attempt does almost
		// no instruction work beyond clearing dirty captures.
		re := mustCompile(t, wtf8.String("^[xy][z0]"+strings.Repeat("(a)?", 500)), "")
		asciiInput := wtf8.String("x")
		nonASCIIInput := wtf8.String("x\u00e9")

		runRepeated := func(input wtf8.String) int {
			var m regexp.Matcher
			var p tickPoller
			// Prime the matcher so the initial step budget is full before the attempts under test.
			mustMatch(t, primer, &p, &m, "x", 0)
			p.n = 0
			for range 50 {
				if got := mustMatch(t, re, &p, &m, input, 0); got != nil {
					t.Fatalf("Match(%q) = %v, want nil", input, got)
				}
			}
			return p.n
		}

		asciiPolls := runRepeated(asciiInput)
		nonASCIIPolls := runRepeated(nonASCIIInput)
		if asciiPolls < 2 {
			t.Errorf("ASCII repeated dirty-capture clears polled %d times, want at least 2", asciiPolls)
		}
		if asciiPolls != nonASCIIPolls {
			t.Errorf("repeated dirty-capture clears polls: ASCII = %d, non-ASCII = %d", asciiPolls, nonASCIIPolls)
		}
	})

	t.Run("NegativeLookaheadUnwind", func(t *testing.T) {
		// Each attempt matches a 200-iteration negative lookahead, pushing < pollInterval frames
		// and unwinding them on lookahead failure; repeated attempts accumulate in m.steps.
		re := mustCompile(t, `^(?!(?:a|b){200})[az]`, "")
		asciiInput := wtf8.String(strings.Repeat("a", 200))
		nonASCIIInput := wtf8.String(strings.Repeat("a", 200) + "\u00e9")

		runRepeated := func(input wtf8.String) int {
			var m regexp.Matcher
			var p tickPoller
			mustMatch(t, primer, &p, &m, "x", 0)
			p.n = 0
			for range 40 {
				if got := mustMatch(t, re, &p, &m, input, 0); got != nil {
					t.Fatalf("Match(%q) = %v, want nil", input, got)
				}
			}
			return p.n
		}

		asciiPolls := runRepeated(asciiInput)
		nonASCIIPolls := runRepeated(nonASCIIInput)
		if asciiPolls < 2 {
			t.Errorf("ASCII repeated negative-lookahead unwinds polled %d times, want at least 2", asciiPolls)
		}
		if asciiPolls != nonASCIIPolls {
			t.Errorf("repeated negative-lookahead unwinds polls: ASCII = %d, non-ASCII = %d", asciiPolls, nonASCIIPolls)
		}
	})
}

func TestAltDispatchEmptyLeadBudget(t *testing.T) {
	// Empty alternatives ([], \P{Any}) must not inflate activeSubs or bypass altDupBudget.
	cases := []struct {
		name    string
		pattern wtf8.String
		flags   wtf8.String
		input   wtf8.String
		want    []int
	}{
		{
			name: "empty_class_with_overlapping_literal",
			pattern: wtf8.String(
				strings.Repeat("[]|", 256) +
					"a1|b1|c1|d1|e1|f1|g1|h1|" +
					"[a-z]" + strings.Repeat("x", 2048),
			),
			input: wtf8.String("z" + strings.Repeat("x", 2048)),
			want:  []int{0, 2049},
		},
		{
			name: "empty_class_with_overlapping_foldrun",
			pattern: wtf8.String(
				strings.Repeat("[]|", 256) +
					"a1|b1|c1|d1|e1|f1|g1|h1|" +
					"[a-z]" + strings.Repeat("q", 2048),
			),
			flags: "i",
			input: wtf8.String("Z" + strings.Repeat("Q", 2048)),
			want:  []int{0, 2049},
		},
		{
			name: "v_empty_property_escape",
			pattern: wtf8.String(
				strings.Repeat(`\P{Any}|`, 256) +
					"a1|b1|c1|d1|e1|f1|g1|h1|" +
					"[a-z]" + strings.Repeat("y", 2048),
			),
			flags: "v",
			input: wtf8.String("m" + strings.Repeat("y", 2048)),
			want:  []int{0, 2049},
		},
	}

	var m regexp.Matcher
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			re := mustCompile(t, tc.pattern, tc.flags)
			if n := regexp.InstCountForTest(re); n > limits.MaxRegExpInsts {
				t.Errorf("inst count = %d, want <= %d", n, limits.MaxRegExpInsts)
			}
			if sz := re.ByteSize(); sz <= 0 || sz > 1<<20 {
				t.Errorf("ByteSize() = %d, want in (0, %d]", sz, 1<<20)
			}
			got := mustMatch(t, re, nil, &m, tc.input, 0)
			if !slices.Equal(got, tc.want) {
				t.Errorf("Match = %v, want %v", got, tc.want)
			}
		})
	}

	// Verify saturating ByteSize arithmetic never overflows to negative on 32-bit or 64-bit.
	if got := regexp.AddByteSizeForTest(int64(math.MaxInt)-10, 100); got != int64(math.MaxInt) {
		t.Errorf("AddByteSizeForTest(MaxInt-10, 100) = %d, want MaxInt", got)
	}
	if got := regexp.AddByteSizeForTest(1, int64(math.MaxInt)); got != int64(math.MaxInt) {
		t.Errorf("AddByteSizeForTest(1, MaxInt) = %d, want MaxInt", got)
	}
	if got := regexp.AddByteSizeForTest(128, 256); got != 384 {
		t.Errorf("AddByteSizeForTest(128, 256) = %d, want 384", got)
	}
}

func TestValidateCompileVEmptyEscapeAgreement(t *testing.T) {
	// Each unit [\P{Any}\q{ab}] or [\p{sc=Hrkt}\q{ab}] charges 4 nodes (opGroup + opAlt + lit + hasSet)
	// plus 1 opSeq node for the top-level sequence.
	maxUnits := (limits.MaxRegExpNodes - 1) / 4
	for _, unit := range []string{`[\P{Any}\q{ab}]`, `[\p{sc=Hrkt}\q{ab}]`} {
		t.Run(unit, func(t *testing.T) {
			okPat := wtf8.String(strings.Repeat(unit, maxUnits))
			if err := regexp.Validate(nil, unicodeversion.Default(), okPat, "v"); err != nil {
				t.Errorf("Validate(maxUnits=%d): unexpected error %v", maxUnits, err)
			}
			if _, err := regexp.Compile(nil, unicodeversion.Default(), okPat, regexp.FlagUnicodeSets); err != nil {
				t.Errorf("Compile(maxUnits=%d): unexpected error %v", maxUnits, err)
			}

			overPat := wtf8.String(strings.Repeat(unit, maxUnits+1))
			valErr := regexp.Validate(nil, unicodeversion.Default(), overPat, "v")
			_, cmpErr := regexp.Compile(nil, unicodeversion.Default(), overPat, regexp.FlagUnicodeSets)
			if valErr == nil {
				t.Errorf("Validate(maxUnits+1=%d): expected error, got nil", maxUnits+1)
			}
			if cmpErr == nil {
				t.Errorf("Compile(maxUnits+1=%d): expected error, got nil", maxUnits+1)
			}
		})
	}
}

func TestIgnoreCaseLiteralNonASCIILinear(t *testing.T) {
	const n = 20_000
	subject := wtf8.String("é" + strings.Repeat("a", n) + "b")
	missPat := wtf8.String(strings.Repeat("a", n/2) + "c")
	hitPat := wtf8.String(strings.Repeat("a", n/2) + "b")

	for _, flags := range []wtf8.String{"i", "iu", "iv"} {
		t.Run("flags_"+string(flags), func(t *testing.T) {
			reMiss := mustCompile(t, missPat, flags)
			var m regexp.Matcher
			var p tickPoller
			if got := mustMatch(t, reMiss, &p, &m, subject, 0); got != nil {
				t.Errorf("miss Match = %v, want nil", got)
			}
			// Linear matching over 20 KiB polls at most a few times; O(N^2) polls thousands of times.
			if p.n > 16 {
				t.Errorf("miss polls = %d, want <= 16 (linear search)", p.n)
			}

			reHit := mustCompile(t, hitPat, flags)
			p.n = 0
			want := []int{1 + n/2, 1 + n + 1}
			if got := mustMatch(t, reHit, &p, &m, subject, 0); !slices.Equal(got, want) {
				t.Errorf("hit Match = %v, want %v", got, want)
			}
			if p.n > 16 {
				t.Errorf("hit polls = %d, want <= 16 (linear search)", p.n)
			}
		})
	}

	// Patterns with k/s under /iu and /iv must still match U+212A and U+017F.
	var m regexp.Matcher
	for _, flags := range []wtf8.String{"iu", "iv"} {
		reK := mustCompile(t, "abckdef", flags)
		if got := mustMatch(t, reK, nil, &m, "éabc\u212Adef", 0); !slices.Equal(got, []int{1, 8}) {
			t.Errorf("/abckdef/%s on Kelvin = %v, want [1 8]", flags, got)
		}
		reS := mustCompile(t, "abcsdef", flags)
		if got := mustMatch(t, reS, nil, &m, "éabc\u017Fdef", 0); !slices.Equal(got, []int{1, 8}) {
			t.Errorf("/abcsdef/%s on long s = %v, want [1 8]", flags, got)
		}
	}
}

func TestAltCommonPrefixInstBudget(t *testing.T) {
	prefix := strings.Repeat("a", 64)
	cases := []struct {
		name    string
		pattern wtf8.String
		flags   wtf8.String
		match   wtf8.String
		nomatch wtf8.String
		maxInst int
	}{
		{
			name:    "literal_64",
			pattern: wtf8.String("(?:" + prefix + "x|" + prefix + "y)"),
			match:   wtf8.String(prefix + "y"),
			nomatch: wtf8.String(prefix + "z"),
			maxInst: 16,
		},
		{
			name:    "fold_64",
			pattern: wtf8.String("(?:" + prefix + "x|" + prefix + "y)"),
			flags:   "i",
			match:   wtf8.String(strings.ToUpper(prefix) + "Y"),
			nomatch: wtf8.String(strings.ToUpper(prefix) + "Z"),
			maxInst: 16,
		},
		{
			name:    "mixed_modifier",
			pattern: `(?:(?i:abcd)Ef1|(?i:abcd)Ef2)`,
			match:   "AbCdEf2",
			nomatch: "AbCdEF2",
			maxInst: 16,
		},
	}

	var m regexp.Matcher
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			re := mustCompile(t, tc.pattern, tc.flags)
			if n := regexp.InstCountForTest(re); n > tc.maxInst {
				t.Errorf("inst count = %d, want <= %d", n, tc.maxInst)
			}
			if got := mustMatch(t, re, nil, &m, tc.match, 0); got == nil {
				t.Errorf("expected match on %q, got nil", tc.match)
			}
			if got := mustMatch(t, re, nil, &m, tc.nomatch, 0); got != nil {
				t.Errorf("expected no match on %q, got %v", tc.nomatch, got)
			}
		})
	}

	// Repeating many common-prefix alternations must stay within MaxRegExpInsts.
	const reps = 2000
	unit := "(?:" + prefix + "x|" + prefix + "y)"
	re := mustCompile(t, wtf8.String(strings.Repeat(unit, reps)), "")
	if n := regexp.InstCountForTest(re); n > limits.MaxRegExpInsts {
		t.Errorf("repeated common-prefix inst count = %d, want <= %d", n, limits.MaxRegExpInsts)
	}
}

func TestRegExpAllocCharging(t *testing.T) {
	t.Run("invalid_long_property_name_rejected_early", func(t *testing.T) {
		pat := wtf8.String("é\\p{" + strings.Repeat("a", 64<<10) + "}")
		var p allocChargePoller
		_, err := regexp.Compile(&p, unicodeversion.Default(), pat, regexp.FlagUnicode)
		if err == nil {
			t.Errorf("expected syntax error for overlong property name, got nil")
		}
	})

	t.Run("v_q_disjunction_charges_alloc", func(t *testing.T) {
		n := 64 << 10
		if limits.SmallAddressSpace {
			n = 32 << 10
		}
		pat := wtf8.String(`[\q{` + strings.Repeat("a", n) + `}]`)
		var p allocChargePoller
		if _, err := regexp.Compile(&p, unicodeversion.Default(), pat, regexp.FlagUnicodeSets); err != nil {
			t.Fatalf("Compile: %v", err)
		}
		if p.polls < 1 {
			t.Errorf("polls = %d, want >= 1", p.polls)
		}
	})

	t.Run("prog_insts_growth_charges_alloc", func(t *testing.T) {
		n := 8192
		if limits.SmallAddressSpace {
			n = 4096
		}
		pat := wtf8.String(strings.Repeat("(?:a|b)", n))
		var p allocChargePoller
		if _, err := regexp.Compile(&p, unicodeversion.Default(), pat, 0); err != nil {
			t.Fatalf("Compile: %v", err)
		}
		if p.polls < 1 {
			t.Errorf("polls = %d, want >= 1", p.polls)
		}
	})
}

type cancelAllocPoller struct {
	allocChargePoller
	maxPolls int
	sentinel any
}

func (p *cancelAllocPoller) Poll() {
	p.polls++
	if p.maxPolls > 0 && p.polls >= p.maxPolls {
		panic(p.sentinel)
	}
}

func (p *cancelAllocPoller) ChargeAlloc(bytes int) {
	p.charged += bytes
	p.totalCharged += bytes
	for p.charged >= poll.Interval {
		p.charged -= poll.Interval
		p.Poll()
	}
}

func TestClassSetUnionCloneAndMergeAllocAndCancel(t *testing.T) {
	n := 4096
	if limits.SmallAddressSpace {
		n = 2048
	}
	buildDisj := func(prefix byte, count int) string {
		var sb strings.Builder
		sb.WriteString(`\q{`)
		for i := range count {
			if i > 0 {
				sb.WriteByte('|')
			}
			sb.WriteByte(prefix)
			sb.WriteByte(byte('a' + (i>>12)&0xf))
			sb.WriteByte(byte('a' + (i>>8)&0xf))
			sb.WriteByte(byte('a' + (i>>4)&0xf))
			sb.WriteByte(byte('a' + i&0xf))
		}
		sb.WriteByte('}')
		return sb.String()
	}

	left := buildDisj('x', n)
	right := buildDisj('y', n)
	unionPat := wtf8.String("[" + left + right + "]")
	propUnionPat := wtf8.String(`[\p{RGI_Emoji}` + right + "]")

	for _, tc := range []struct {
		name  string
		pat   wtf8.String
		match wtf8.String
	}{
		{
			name:  "two_q_disjunctions",
			pat:   unionPat,
			match: "yaaaa",
		},
		{
			name:  "string_property_and_q",
			pat:   propUnionPat,
			match: "yaaaa",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p allocChargePoller
			re, err := regexp.Compile(&p, unicodeversion.Default(), tc.pat, regexp.FlagUnicodeSets)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			if p.polls < 2 {
				t.Errorf("polls = %d, want >= 2", p.polls)
			}
			if p.totalCharged < poll.Interval {
				t.Errorf("totalCharged = %d, want >= %d", p.totalCharged, poll.Interval)
			}
			var m regexp.Matcher
			if got := mustMatch(t, re, nil, &m, tc.match, 0); got == nil {
				t.Errorf("expected match for %q, got nil", tc.match)
			}

			sentinel := struct{}{}
			cp := cancelAllocPoller{
				maxPolls: 2,
				sentinel: sentinel,
			}
			var canceled bool
			func() {
				defer func() {
					if r := recover(); r != nil {
						if r == sentinel {
							canceled = true
							return
						}
						panic(r)
					}
				}()
				_, _ = regexp.Compile(&cp, unicodeversion.Default(), tc.pat, regexp.FlagUnicodeSets)
			}()
			if !canceled {
				t.Errorf("Compile did not cancel after %d polls (polls=%d)", cp.maxPolls, cp.polls)
			}
		})
	}
}

func TestClassSetDiscardedStringsEnforceMaxRegExpNodes(t *testing.T) {
	t.Run("q_disjunction_intersect_empty", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString(`[\q{`)
		for i := range limits.MaxRegExpNodes + 1 {
			if i > 0 {
				sb.WriteByte('|')
			}
			sb.WriteString("aa")
		}
		sb.WriteString(`}&&[]]`)
		pat := wtf8.String(sb.String())

		if err := regexp.Validate(nil, unicodeversion.Default(), pat, "v"); err == nil {
			t.Error("Validate: expected error exceeding MaxRegExpNodes, got nil")
		}
		if _, err := regexp.Compile(nil, unicodeversion.Default(), pat, regexp.FlagUnicodeSets); err == nil {
			t.Error("Compile: expected error exceeding MaxRegExpNodes, got nil")
		}
	})

	t.Run("negated_class_with_discarded_q_disjunction", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString(`[^[\q{`)
		for i := range limits.MaxRegExpNodes + 1 {
			if i > 0 {
				sb.WriteByte('|')
			}
			sb.WriteString("aa")
		}
		sb.WriteString(`}&&[]]]`)
		pat := wtf8.String(sb.String())

		if err := regexp.Validate(nil, unicodeversion.Default(), pat, "v"); err == nil {
			t.Error("Validate: expected error exceeding MaxRegExpNodes, got nil")
		}
		if _, err := regexp.Compile(nil, unicodeversion.Default(), pat, regexp.FlagUnicodeSets); err == nil {
			t.Error("Compile: expected error exceeding MaxRegExpNodes, got nil")
		}
	})

	t.Run("q_disjunction_subtract_self", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString(`[\q{`)
		for i := range limits.MaxRegExpNodes + 1 {
			if i > 0 {
				sb.WriteByte('|')
			}
			sb.WriteString("aa")
		}
		sb.WriteString(`}--\q{aa}]`)
		pat := wtf8.String(sb.String())

		if err := regexp.Validate(nil, unicodeversion.Default(), pat, "v"); err == nil {
			t.Error("Validate: expected error exceeding MaxRegExpNodes, got nil")
		}
		if _, err := regexp.Compile(nil, unicodeversion.Default(), pat, regexp.FlagUnicodeSets); err == nil {
			t.Error("Compile: expected error exceeding MaxRegExpNodes, got nil")
		}
	})
}

func TestUnicodeSetsValidateCompileParity(t *testing.T) {
	// Patterns near or across MaxRegExpInsts / MaxRegExpNodes boundaries must get the exact
	// same accept/reject decision from Validate and Compile.
	cases := []struct {
		name     string
		pattern  wtf8.String
		flags    wtf8.String
		flagBits regexp.Flags
		wantOK   bool
	}{
		{
			name:     "dedup_rgi_emoji_union",
			pattern:  wtf8.String("[" + strings.Repeat(`\p{RGI_Emoji}`, 120) + "]"),
			flags:    "v",
			flagBits: regexp.FlagUnicodeSets,
			wantOK:   true,
		},
		{
			name:     "subtract_rgi_emoji_self",
			pattern:  wtf8.String(strings.Repeat(`[\p{RGI_Emoji}--\p{RGI_Emoji}]`, 120)),
			flags:    "v",
			flagBits: regexp.FlagUnicodeSets,
			wantOK:   true,
		},
		{
			name:     "disjoint_intersect_rgi_emoji",
			pattern:  wtf8.String(strings.Repeat(`[\p{RGI_Emoji}&&\q{foo}]`, 120)),
			flags:    "v",
			flagBits: regexp.FlagUnicodeSets,
			wantOK:   true,
		},
		{
			name:     "empty_q_disjoint_intersect_exceeds_nodes",
			pattern:  wtf8.String(strings.Repeat(`[\q{}&&\q{aa}]`, limits.MaxRegExpNodes/3+1)),
			flags:    "v",
			flagBits: regexp.FlagUnicodeSets,
			wantOK:   false,
		},
		{
			name:     "empty_q_exceeds_nodes",
			pattern:  wtf8.String(strings.Repeat(`[\q{}]`, limits.MaxRegExpNodes/3+1)),
			flags:    "v",
			flagBits: regexp.FlagUnicodeSets,
			wantOK:   false,
		},
		{
			name:     "folded_q_dedup",
			pattern:  wtf8.String(`[\q{aa}\q{AA}]`),
			flags:    "vi",
			flagBits: regexp.FlagUnicodeSets | regexp.FlagIgnoreCase,
			wantOK:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			valErr := regexp.Validate(nil, unicodeversion.Default(), tc.pattern, tc.flags)
			_, compErr := regexp.Compile(nil, unicodeversion.Default(), tc.pattern, tc.flagBits)
			if (valErr == nil) != (compErr == nil) {
				t.Errorf("Validate/Compile divergence: Validate=%v, Compile=%v", valErr, compErr)
			}
			if (valErr == nil) != tc.wantOK {
				t.Errorf("got err=%v, wantOK=%v", valErr, tc.wantOK)
			}
		})
	}
}

func TestParserChargeRejectsNegativeAndOverflow(t *testing.T) {
	cases := []struct {
		name  string
		nodes int64
		insts int64
	}{
		{name: "negative_nodes", nodes: -1, insts: 0},
		{name: "negative_insts", nodes: 0, insts: -1},
		{name: "min_int32_insts", nodes: 0, insts: math.MinInt32},
		{name: "max_int64_insts", nodes: 0, insts: math.MaxInt64},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := regexp.ParserChargeForTest(tc.nodes, tc.insts)
			if !errors.Is(err, regexp.ErrSyntax) {
				t.Errorf("ParserChargeForTest(%d, %d) = %v, want ErrSyntax", tc.nodes, tc.insts, err)
			}
		})
	}
}

func TestMatcherLongLiteralIndexPolls(t *testing.T) {
	// A long literal needle (> 32 bytes) inside a <= 256 KiB subject must use polled linear
	// search rather than unpolled strings.Index.
	needle := strings.Repeat("a", 32767) + "b"
	subject := wtf8.String(strings.Repeat("a", 65536))
	re := mustCompile(t, wtf8.String(needle), "")
	var m regexp.Matcher
	p := &countPoller{}
	stopped := false
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stop); ok {
					stopped = true
					return
				}
				panic(r)
			}
		}()
		_, _ = re.Match(p, &m, subject, 0)
	}()
	if !stopped || p.n == 0 {
		t.Errorf("long literal match did not poll (stopped=%v, polls=%d)", stopped, p.n)
	}
}

type nopPoller struct{}

func (nopPoller) Poll() {}

func TestMatcherReleaseIdleClearsPinsAndMidMatchShrinkPreservesState(t *testing.T) {
	var m regexp.Matcher
	subj := wtf8.String("α" + strings.Repeat("a", 32))
	p := nopPoller{}
	regexp.MatcherPinForTest(&m, subj, p)
	if !regexp.MatcherHasRetainedRefsForTest(&m) {
		t.Fatal("expected matcher to hold pinned subject/poller references before ReleaseIdle")
	}
	m.ReleaseIdle()
	if regexp.MatcherHasRetainedRefsForTest(&m) {
		t.Error("ReleaseIdle left retained subject or poller references on Matcher")
	}

	// Grow capture buffers past maxIdleCaptures, then run a small non-ASCII match so
	// (*Regexp).match triggers mid-match buffer shrinking after setting m.s/m.poller/m.asciiS.
	bigRe := mustCompile(t, wtf8.String(strings.Repeat("(a)", 300)+"z"), "")
	if got := mustMatch(t, bigRe, nil, &m, wtf8.String(strings.Repeat("a", 300)+"z"), 0); got == nil {
		t.Fatal("expected big match")
	}
	smallRe := mustCompile(t, "é(b)", "")
	smallSubj := wtf8.String("αébc")
	m.SetASCII(smallSubj, false)
	got := mustMatch(t, smallRe, p, &m, smallSubj, 0)
	want := []int{1, 3, 2, 3}
	if !slices.Equal(got, want) {
		t.Errorf("small match after oversized match = %v, want %v", got, want)
	}
	_, capsCap, outCap, _, capsLowCap, _, _ := regexp.MatcherCapacitiesForTest(&m)
	if capsCap > regexp.MaxIdleCapturesForTest || outCap > regexp.MaxIdleCapturesForTest || capsLowCap > regexp.MaxIdleCapturesForTest {
		t.Errorf("oversized capacities after mid-match shrink: caps=%d out=%d capsLow=%d", capsCap, outCap, capsLowCap)
	}
	if regexp.MatcherHasRetainedRefsForTest(&m) {
		t.Error("matcher retained subject or poller references after match returned")
	}
}
