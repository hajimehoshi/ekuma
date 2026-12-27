// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

import (
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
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
