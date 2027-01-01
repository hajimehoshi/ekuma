// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

import (
	"math"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

var ErrSyntax = errSyntax

type Error = syntaxError

const PollSteps = pollSteps

func SortStringsNodeForTest(poller poll.Poller, strs [][]rune) {
	p := parser{
		poller: poller,
	}
	p.stringsNode(strs, nil)
}

func MatcherCapacitiesForTest(m *Matcher) (stack, caps, out, order, capsLow, regs, looks int) {
	return cap(m.stack), cap(m.caps), cap(m.out), cap(m.order), cap(m.capsLow), cap(m.regs), cap(m.looks)
}

func InstCountForTest(re *Regexp) int {
	return len(re.prog.insts)
}

func AltTableCountForTest(re *Regexp) int {
	return len(re.prog.altTables)
}

const (
	MaxIdleStackForTest    = maxIdleStack
	MaxIdleCapturesForTest = maxIdleCaptures
	MaxIdleRegsForTest     = maxIdleRegs
	MaxIdleLooksForTest    = maxIdleLooks
)

type CharSet = charSet

var (
	DigitSet           = digitSet
	SpaceSet           = spaceSet
	WordSet            = wordSet
	WordSetUnicodeFold = wordSetUnicodeFold
)

func FoldClosure(s CharSet, unicodeMode bool) CharSet {
	return foldClosure(poll.Bounded, unicodeversion.Default(), s, unicodeMode)
}

func IsASCIIWordStarCharForTest(r rune) bool {
	return isASCIIWordStar(&inst{
		op: iStar,
		n:  int32(r),
	})
}

func IsASCIIWordStarClassForTest(r rune) bool {
	return isASCIIWordStar(&inst{
		op:  iStar,
		cls: newClass(charSet{r, r}),
	})
}

func IsWordASCIIForTest(b byte) bool {
	return wordASCII[b>>6]&(1<<(b&63)) != 0
}

var AddByteSizeForTest = addByteSize

func ProgramCapacitiesForTest(re *Regexp) (instsCap, strsCap, runsCap, refsCap, altTablesCap int) {
	p := re.prog
	return cap(p.insts), cap(p.strs), cap(p.runs), cap(p.refs), cap(p.altTables)
}

func RunCapacitiesForTest(re *Regexp) (lens, caps []int) {
	for _, r := range re.prog.runs {
		lens = append(lens, len(r))
		caps = append(caps, cap(r))
	}
	return lens, caps
}

func RefsCountForTest(re *Regexp) int {
	return len(re.prog.refs)
}

func ParkPCForTest(re *Regexp) int32 {
	return re.prog.parkPC
}

func StripLeadingCharsDetachesForTest(litLen, stripCount int) bool {
	buf := make(charSet, litLen)
	for i := range buf {
		buf[i] = 'a'
	}
	in := &node{
		op:    opLit,
		flags: FlagIgnoreCase,
		set:   buf,
	}
	c := &compiler{}
	out, rem := c.stripLeadingChars(in, stripCount)
	if rem != 0 || out.op != opLit || len(out.set) != litLen-stripCount {
		return false
	}
	return &out.set[0] != &buf[stripCount]
}

func StripLeadingCharsMultiStageDetachesForTest(litLen, step, stages int) bool {
	buf := make(charSet, litLen)
	for i := range buf {
		buf[i] = 'a'
	}
	cur := &node{
		op:    opLit,
		flags: FlagIgnoreCase,
		set:   buf,
	}
	c := &compiler{}
	for range stages {
		var rem int
		cur, rem = c.stripLeadingChars(cur, step)
		if rem != 0 || cur.op != opLit {
			return false
		}
	}
	totalStripped := step * stages
	if len(cur.set) != litLen-totalStripped {
		return false
	}
	return &cur.set[0] != &buf[totalStripped]
}

func MaxNamedGroupLenForTest(re *Regexp) int {
	return re.maxNamedGroupLen
}

func NodeInstCostForTest(pattern wtf8.String, flags Flags) (int, error) {
	ver := unicodeversion.Default()
	t, err := parse(nil, ver, pattern, flags)
	if err != nil {
		return 0, err
	}
	c := &compiler{
		ver:     ver,
		unicode: flags&(FlagUnicode|FlagUnicodeSets) != 0,
	}
	return c.nodeInstCost(t.root, false), nil
}

func SaturatingRegexpByteSizeForTest(progSize int, groupNames, names int, namedGroups map[wtf8.String][]int) int {
	size := int64(progSize)
	size = addByteSize(size, int64(groupNames)*16)
	size = addByteSize(size, int64(names)*16)
	for name, idxs := range namedGroups {
		size = addByteSize(size, 32+int64(len(name))+int64(len(idxs))*8)
	}
	return limits.ClampInt(size, 0, math.MaxInt)
}

func ParserChargeForTest(nodes, insts int64) (err error) {
	var p parser
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(syntaxPanic); ok {
				err = p.err
				return
			}
			panic(r)
		}
	}()
	p.charge(nodes, insts)
	return nil
}

func MatcherPinForTest(m *Matcher, s wtf8.String, p poll.Poller) {
	m.s = s
	m.asciiS = s
	m.lastS = s
	m.poller = p
}

func MatcherHasRetainedRefsForTest(m *Matcher) bool {
	return m.s != "" || m.asciiS != "" || m.lastS != "" || m.poller != nil
}
