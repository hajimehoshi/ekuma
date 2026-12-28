// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

import (
	"slices"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
)

// charSet is a set of characters: sorted, disjoint and non-adjacent inclusive ranges,
// stored as the pairs lo0, hi0, lo1, hi1, ...
type charSet []rune

const maxRune = 0x10FFFF

// charSetCompactThreshold is the minimum length in runes at which accumulated unnormalized
// character-set ranges are normalized incrementally.
const charSetCompactThreshold = 4096

func (s charSet) has(c rune) bool {
	return s.find(c) >= 0
}

// find returns the index in s of the lower bound of the range that holds c, or -1.
func (s charSet) find(c rune) int {
	// The sets are usually short, so a linear scan of the first pairs beats a binary search.
	if len(s) <= 8 {
		//ekuma:bounded-loop linear scan guarded by len(s) <= 8; binary search over disjoint Unicode ranges takes at most 21 iterations
		for i := 0; i+1 < len(s); i += 2 {
			if c < s[i] {
				return -1
			}
			if c <= s[i+1] {
				return i
			}
		}
		return -1
	}
	// Find the first range that does not end before c.
	lo, hi := 0, len(s)/2
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if s[2*mid+1] < c {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if i := 2 * lo; i < len(s) && s[i] <= c {
		return i
	}
	return -1
}

// normalize returns s with its pairs sorted and merged. It does not modify s, which may be shared.
func (s charSet) normalize(poller poll.Poller) charSet {
	return s.normalizeInto(poller, nil)
}

type charRange struct{ lo, hi rune }

// normalizeInto may overwrite s when scratch is supplied by its sole owner.
func (s charSet) normalizeInto(poller poll.Poller, scratch *[]charRange) charSet {
	n := len(s) / 2
	if n <= 1 {
		return s
	}
	var pacer poll.Pacer
	ok := true
	for i := 2; i < len(s); i += 2 {
		pacer.Step(poller)
		if s[i] <= s[i-1]+1 {
			ok = false
			break
		}
	}
	if ok {
		pacer.Flush(poller)
		return s
	}
	var ps []charRange
	if scratch != nil && cap(*scratch) >= n {
		ps = (*scratch)[:n]
	} else {
		ps = poll.MakeSlice[charRange](poller, n)
	}
	var out charSet
	if scratch != nil {
		*scratch = ps
		out = s[:0]
	} else {
		out = poll.MakeSlice[rune](poller, len(s))[:0]
	}
	for i := range ps {
		pacer.Step(poller)
		ps[i] = charRange{
			lo: s[2*i],
			hi: s[2*i+1],
		}
	}
	poll.SortFunc(poller, ps, charSetCompactThreshold, func(a, b charRange) int {
		return int(a.lo - b.lo)
	})
	for _, p := range ps {
		pacer.Step(poller)
		if k := len(out); k > 0 && p.lo <= out[k-1]+1 {
			out[k-1] = max(out[k-1], p.hi)
			continue
		}
		out = poll.AppendSlice(poller, out, p.lo, p.hi)
	}
	pacer.Flush(poller)
	return out
}

func (s charSet) union(t charSet) charSet {
	//ekuma:bounded-alloc builds static Unicode property charSet tables
	out := make(charSet, 0, len(s)+len(t))
	out = poll.AppendSlice(poll.Bounded, out, s...)
	out = poll.AppendSlice(poll.Bounded, out, t...)
	return out.normalize(poll.Bounded)
}

// complement returns the characters from 0 to top that are not in s.
func (s charSet) complement(top rune, poller poll.Poller) charSet {
	var out charSet
	var pacer poll.Pacer
	next := rune(0)
	for i := 0; i < len(s); i += 2 {
		pacer.Step(poller)
		if s[i] > top {
			break
		}
		if s[i] > next {
			out = poll.AppendSlice(poller, out, next, s[i]-1)
		}
		next = s[i+1] + 1
	}
	if next <= top {
		out = poll.AppendSlice(poller, out, next, top)
	}
	pacer.Flush(poller)
	return out
}

func (s charSet) intersect(t charSet, poller poll.Poller) charSet {
	var out charSet
	var pacer poll.Pacer
	i, j := 0, 0
	for i < len(s) && j < len(t) {
		pacer.Step(poller)
		lo := max(s[i], t[j])
		hi := min(s[i+1], t[j+1])
		if lo <= hi {
			out = poll.AppendSlice(poller, out, lo, hi)
		}
		if s[i+1] < t[j+1] {
			i += 2
		} else {
			j += 2
		}
	}
	pacer.Flush(poller)
	return out
}

func (s charSet) subtract(t charSet, poller poll.Poller) charSet {
	return s.intersect(t.complement(maxRune, poller), poller)
}

func setOf(r ...rune) charSet {
	//ekuma:bounded-alloc builds small case-fold equivalence sets (<= 4 runes)
	s := make(charSet, 0, 2*len(r))
	//ekuma:bounded-loop internal helper only called on fixed small rune lists for static character sets
	for _, c := range r {
		s = append(s, c, c)
	}
	return s.normalize(poll.Bounded)
}

var (
	digitSet           = charSet{'0', '9'}
	wordSet            = charSet{'0', '9', 'A', 'Z', '_', '_', 'a', 'z'}
	wordSetUnicodeFold = charSet{'0', '9', 'A', 'Z', '_', '_', 'a', 'z', 0x17F, 0x17F, 0x212A, 0x212A}
	spaceSet           = charSet{
		'\t', '\r',
		' ', ' ',
		0xA0, 0xA0,
		0x1680, 0x1680,
		0x2000, 0x200A,
		0x2028, 0x2029,
		0x202F, 0x202F,
		0x205F, 0x205F,
		0x3000, 0x3000,
		0xFEFF, 0xFEFF,
	}
	lineTerminators = charSet{'\n', '\n', '\r', '\r', 0x2028, 0x2029}
)

// Case folding.
//
// A character class is matched case-insensitively by closing it over case equivalence
// at compile time: the closure holds every character whose canonical form is the canonical
// form of a member. The equivalence classes differ between the unicode modes, which use
// simple case folding, and the other mode, which uses the upper case mapping.

// canonUCS2 implements Canonicalize for a code unit when neither the u nor the v flag is set.
func canonUCS2(ver unicodeversion.Version, c rune) rune {
	if c < 0x80 {
		if 'a' <= c && c <= 'z' {
			return c - 'a' + 'A'
		}
		return c
	}
	if c > 0xFFFF {
		return c
	}
	d := getVersionTables(ver)
	if d.noUpperSingle.has(c) {
		return c
	}
	u, ok := d.simpleUpper[c]
	if !ok || u < 0x80 || u > 0xFFFF {
		return c
	}
	return u
}

// canonUnicode returns a canonical representative of the simple case folding class of c:
// its smallest member.
func canonUnicode(ver unicodeversion.Version, c rune) rune {
	if c < 0x80 {
		if 'a' <= c && c <= 'z' {
			return c - 'a' + 'A'
		}
		return c
	}
	if cl := folds(ver, true).classOf[c]; len(cl) != 0 {
		return cl[0]
	}
	return c
}

// foldClasses lists, for one canonicalization, the characters that are equivalent to
// other characters, grouped by class.
type foldClasses struct {
	// members holds every character of a class of at least two characters, sorted.
	members charSet
	// classOf maps each such character to its class.
	classOf map[rune][]rune
}

var (
	ucs2Folds    [unicodeversion.Count]foldClasses
	ucs2Once     [unicodeversion.Count]sync.Once
	unicodeFolds [unicodeversion.Count]foldClasses
	unicodeOnce  [unicodeversion.Count]sync.Once
)

func buildFolds(ver unicodeversion.Version, unicodeMode bool) foldClasses {
	d := getVersionTables(ver)
	byCanon := map[rune][]rune{}
	add := func(c, canonical rune) {
		cl := byCanon[canonical]
		if len(cl) == 0 {
			cl = append(cl, canonical)
		}
		byCanon[canonical] = append(cl, c)
	}
	if unicodeMode {
		for _, pair := range d.simpleFoldPairs {
			add(pair[0], pair[1])
		}
	} else {
		for c := rune('a'); c <= 'z'; c++ {
			add(c, c-'a'+'A')
		}
		for c := range d.simpleUpper {
			if c >= 0x80 && c <= 0xFFFF {
				if k := canonUCS2(ver, c); k != c {
					add(c, k)
				}
			}
		}
	}
	f := foldClasses{
		classOf: map[rune][]rune{},
	}
	for _, cl := range byCanon {
		slices.Sort(cl)
		for _, c := range cl {
			f.classOf[c] = cl
			f.members = append(f.members, c, c)
		}
	}
	f.members = f.members.normalize(poll.Bounded)
	return f
}

func folds(ver unicodeversion.Version, unicodeMode bool) *foldClasses {
	if !ver.Valid() {
		panic("regexp: unsupported Unicode version " + ver.String())
	}
	if unicodeMode {
		unicodeOnce[ver].Do(func() {
			unicodeFolds[ver] = buildFolds(ver, true)
		})
		return &unicodeFolds[ver]
	}
	ucs2Once[ver].Do(func() {
		ucs2Folds[ver] = buildFolds(ver, false)
	})
	return &ucs2Folds[ver]
}

// foldClosure returns the normalized set s with every character that is case-equivalent to a
// member added. The result is s itself when nothing is added.
func foldClosure(poller poll.Poller, ver unicodeversion.Version, s charSet, unicodeMode bool) charSet {
	f := folds(ver, unicodeMode)
	common := s.intersect(f.members, poller)
	var added charSet
	//ekuma:bounded-loop iterates intersection with static Unicode case-folding table (bounded constant number of folding code points and equivalence classes of size <= 4)
	for i := 0; i < len(common); i += 2 {
		//ekuma:bounded-loop iterates intersection with static Unicode case-folding table (bounded constant number of folding code points and equivalence classes of size <= 4)
		for c := common[i]; c <= common[i+1]; c++ {
			//ekuma:bounded-loop iterates intersection with static Unicode case-folding table (bounded constant number of folding code points and equivalence classes of size <= 4)
			for _, e := range f.classOf[c] {
				if !s.has(e) {
					added = poll.AppendSlice(poller, added, e, e)
				}
			}
		}
	}
	if len(added) == 0 {
		return s
	}
	merged := poll.MakeSliceCap[rune](poller, len(s), len(s)+len(added))
	poll.Copy(poller, merged, s)
	merged = poll.AppendSlice(poller, merged, added...)
	var scratch []charRange
	merged = charSet(merged).normalizeInto(poller, &scratch)
	out := poll.MakeSlice[rune](poller, len(merged))
	poll.Copy(poller, out, merged)
	return out
}

// foldEquivalents returns the characters that are case-equivalent to c, including c.
func foldEquivalents(ver unicodeversion.Version, c rune, unicodeMode bool) []rune {
	if cl, ok := folds(ver, unicodeMode).classOf[c]; ok {
		return cl
	}
	return []rune{c}
}
