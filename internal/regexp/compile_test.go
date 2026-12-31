// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestAltDispatchRollbackReleasesCapacity(t *testing.T) {
	// Build a prefix whose emitted instruction count exceeds parser.insts slightly
	// (via iNoASCII guards on non-ASCII sub-branches) so compileAltDispatch begins
	// emitting a dispatch table, hits maxDispatchInsts, and runs rollback().
	const chunkLen = 10_000
	const noASCIICount = 40
	// Each (?:ab|(?:あい)) parses as 4 insts (iSplit, iStr, iJmp, iStr) and emits
	// 5 insts (adding iNoASCII for the non-ASCII branch).
	targetPrefix := limits.MaxRegExpInsts - 20 - noASCIICount*5
	chunks := targetPrefix / (chunkLen + 2)
	rem := targetPrefix % (chunkLen + 2)
	prefix := strings.Repeat("(?<="+strings.Repeat("z", chunkLen)+")", chunks)
	if rem > 2 {
		prefix += "(?<=" + strings.Repeat("z", rem-2) + ")"
	}
	prefix += strings.Repeat("(?:ab|(?:あい))", noASCIICount)
	tail := "(?:a1|b1|c1|d1|e1|f1|g1|h1|i1|j1|k1|l1|m1|n1|o1|p1)"
	pat := wtf8.String(prefix + tail)

	re := mustCompile(t, pat, "")
	if got := regexp.AltTableCountForTest(re); got != 0 {
		t.Errorf("AltTableCount = %d, want 0 after dispatch rollback", got)
	}
	instsCap, _, _, _, altTablesCap := regexp.ProgramCapacitiesForTest(re)
	if altTablesCap != 0 {
		t.Errorf("altTablesCap = %d, want 0 after rollback shrink", altTablesCap)
	}
	if bs := re.ByteSize(); bs < instsCap*32 {
		t.Errorf("ByteSize = %d, want >= instsCap*32 (%d)", bs, instsCap*32)
	}

	var m regexp.Matcher
	subject := wtf8.String(strings.Repeat("z", chunkLen) + strings.Repeat("ab", noASCIICount) + "a1")
	if got := mustMatch(t, re, nil, &m, subject, chunkLen); !slices.Equal(got, []int{chunkLen, len(subject)}) {
		t.Errorf("Match = %v, want [%d %d]", got, chunkLen, len(subject))
	}
}

func TestByteSizeSaturatesAndDeduplicatesRefs(t *testing.T) {
	// Saturating arithmetic on CompileWithSource's ByteSize accumulation must
	// clamp to math.MaxInt rather than wrapping negative on 32-bit or 64-bit.
	gotSat := regexp.SaturatingRegexpByteSizeForTest(
		math.MaxInt-10,
		100,
		10,
		map[wtf8.String][]int{"a": {1, 2, 3}},
	)
	if gotSat != math.MaxInt {
		t.Errorf("SaturatingRegexpByteSizeForTest = %d, want %d", gotSat, math.MaxInt)
	}

	// Repeated backreferences to the same named or numeric capture group must
	// deduplicate into a single prog.refs entry.
	n := min(512, max(16, poll.AllocLimit[int]()/8))
	namedPat := wtf8.String(
		"(?:" + strings.Repeat("(?<a>x)|", n) + "(?<a>x))" + strings.Repeat(`\k<a>`, n),
	)
	namedRe := mustCompile(t, namedPat, "")
	if refs := regexp.RefsCountForTest(namedRe); refs != 1 {
		t.Errorf("named backref RefsCount = %d, want 1", refs)
	}
	if bs := namedRe.ByteSize(); bs <= 0 {
		t.Errorf("named backref ByteSize = %d, want > 0", bs)
	}
	var m regexp.Matcher
	subject := wtf8.String(strings.Repeat("x", n+1))
	if got := mustMatch(t, namedRe, nil, &m, subject, 0); len(got) < 2 || got[0] != 0 || got[1] != n+1 {
		t.Errorf("named backref Match = %v, want full match [0 %d ...]", got, n+1)
	}

	numPat := wtf8.String("(x)" + strings.Repeat(`\1`, n))
	numRe := mustCompile(t, numPat, "")
	if refs := regexp.RefsCountForTest(numRe); refs != 1 {
		t.Errorf("numeric backref RefsCount = %d, want 1", refs)
	}
	if bs := numRe.ByteSize(); bs <= 0 {
		t.Errorf("numeric backref ByteSize = %d, want > 0", bs)
	}
}

func TestIgnoreCaseLiteralDetachesSourcePage(t *testing.T) {
	t.Run("early_lit_end", func(t *testing.T) {
		// The first alternative reaches 4096 runes while >65536 runes remain in the
		// pattern, triggering sourcePage pre-growth, then ends at 4097 runes.
		pat := wtf8.String(strings.Repeat("a", 4097) + "|" + strings.Repeat("b", 70_000))
		re := mustCompile(t, pat, "i")
		lens, caps := regexp.RunCapacitiesForTest(re)
		foundShort := false
		for i, l := range lens {
			if l == 4097 {
				foundShort = true
				if caps[i] >= 1<<16 {
					t.Errorf("prog.runs[%d] len=%d cap=%d, retained sourcePage backing array", i, l, caps[i])
				}
			}
		}
		if !foundShort {
			t.Errorf("expected a 4097-rune fold run in prog.runs, got lens=%v", lens)
		}

		var m regexp.Matcher
		subj := wtf8.String(strings.Repeat("A", 4097))
		if got := mustMatch(t, re, nil, &m, subj, 0); !slices.Equal(got, []int{0, 4097}) {
			t.Errorf("Match(A*4097) = %v, want [0 4097]", got)
		}
	})

	t.Run("strip_leading_chars", func(t *testing.T) {
		if !regexp.StripLeadingCharsDetachesForTest(1<<16, (1<<16)-36) {
			t.Error("stripLeadingChars did not detach small tail from 65536-rune backing array")
		}
		if !regexp.StripLeadingCharsMultiStageDetachesForTest(1<<16, 4000, 15) {
			t.Error("multi-stage stripLeadingChars did not detach tail from 65536-rune backing array")
		}

		prefix := strings.Repeat("a", 5000)
		pat := wtf8.String(prefix + "bb|" + prefix + "cc")
		re := mustCompile(t, pat, "i")
		var m regexp.Matcher
		subj := wtf8.String(strings.Repeat("A", 5000) + "CC")
		if got := mustMatch(t, re, nil, &m, subj, 0); !slices.Equal(got, []int{0, 5002}) {
			t.Errorf("Match(A*5000+CC) = %v, want [0 5002]", got)
		}
	})

	t.Run("multi_stage_staircase_alternation", func(t *testing.T) {
		// Build a 10-stage /i staircase alternation where each stage strips 1000 runes
		// so single-step cap comparison would not trigger limits.ShouldDetach, yet the
		// final short fold-run tail must be detached and accurately accounted in ByteSize.
		const stages = 10
		const step = 1000
		var b strings.Builder
		for i := range stages {
			if i > 0 {
				b.WriteByte('|')
			}
			b.WriteString(strings.Repeat("a", (i+1)*step))
			b.WriteByte(byte('b' + i))
			b.WriteByte(byte('b' + i))
		}
		re := mustCompile(t, wtf8.String(b.String()), "i")
		lens, caps := regexp.RunCapacitiesForTest(re)
		var runBytes int
		for i, l := range lens {
			if caps[i] > l*2 && caps[i] > 64 {
				t.Errorf("prog.runs[%d] len=%d cap=%d retained oversized backing array", i, l, caps[i])
			}
			runBytes += caps[i] * 4
		}
		if bs := re.ByteSize(); bs < runBytes {
			t.Errorf("ByteSize = %d, want >= retained run bytes %d", bs, runBytes)
		}
		var m regexp.Matcher
		subj := wtf8.String(strings.Repeat("A", stages*step) + "KK")
		if got := mustMatch(t, re, nil, &m, subj, 0); !slices.Equal(got, []int{0, len(subj)}) {
			t.Errorf("Match(staircase) = %v, want [0 %d]", got, len(subj))
		}
	})
}

func TestNodeInstCostLookbehindAndLoneSurrogates(t *testing.T) {
	fwdCost, err := regexp.NodeInstCostForTest(wtf8.String(strings.Repeat("a", 512)), 0)
	if err != nil {
		t.Fatalf("NodeInstCostForTest(fwd): %v", err)
	}
	if fwdCost >= 64 {
		t.Errorf("forward ASCII literal cost = %d, want < 64", fwdCost)
	}

	lbCost, err := regexp.NodeInstCostForTest(wtf8.String("(?<="+strings.Repeat("a", 512)+")"), 0)
	if err != nil {
		t.Fatalf("NodeInstCostForTest(lookbehind): %v", err)
	}
	if lbCost < 512 {
		t.Errorf("lookbehind literal cost = %d, want >= 512", lbCost)
	}

	lbFoldCost, err := regexp.NodeInstCostForTest(wtf8.String("(?<="+strings.Repeat("a", 512)+")"), regexp.FlagIgnoreCase)
	if err != nil {
		t.Fatalf("NodeInstCostForTest(lookbehind /i): %v", err)
	}
	if lbFoldCost >= 64 {
		t.Errorf("case-insensitive lookbehind literal cost = %d, want < 64", lbFoldCost)
	}

	surrCost, err := regexp.NodeInstCostForTest(wtf8.String(strings.Repeat(`\uD800`, 512)), 0)
	if err != nil {
		t.Fatalf("NodeInstCostForTest(lone surrogates): %v", err)
	}
	if surrCost < 1024 {
		t.Errorf("lone-surrogate literal cost = %d, want >= 1024", surrCost)
	}

	// Dispatched alternation with a shared branch containing a large lookbehind
	// or lone-surrogate literal must respect the instruction budget.
	var b strings.Builder
	for i := range 32 {
		fmt.Fprintf(&b, "\\x%02x!|", i)
	}
	basePrefix := b.String()
	budgetCases := []struct {
		name string
		pat  wtf8.String
	}{
		{
			name: "lookbehind_shared",
			pat:  wtf8.String(basePrefix + `[\x00-\x1f](?<=` + strings.Repeat("a", 4096) + `)`),
		},
		{
			name: "lone_surrogate_shared",
			pat:  wtf8.String(basePrefix + `[\x00-\x1f]` + strings.Repeat(`\uD800`, 2048)),
		},
	}
	for _, tc := range budgetCases {
		t.Run(tc.name, func(t *testing.T) {
			re := mustCompile(t, tc.pat, "")
			if insts := regexp.InstCountForTest(re); insts > limits.MaxRegExpInsts {
				t.Errorf("InstCount = %d, want <= %d", insts, limits.MaxRegExpInsts)
			}
			if got := regexp.AltTableCountForTest(re); got != 0 {
				t.Errorf("AltTableCount = %d, want 0 when shared branch exceeds dup budget", got)
			}
		})
	}
}

func TestHasBackrefToAnyLinear(t *testing.T) {
	n := min(512, max(16, poll.AllocLimit[int]()/8))
	// Unreferenced opened capture before an atomic greedy iStar: findParkPC
	// calls hasBackrefToAny on deduplicated prog.refs.
	unreferencedPat := wtf8.String(
		`(\w+)!(?:` + strings.Repeat("(?<a>x)|", n) + `(?<a>x))` + strings.Repeat(`\k<a>`, n),
	)
	var polls int
	poller := poll.Func(func() { polls++ })
	re, err := regexp.Compile(poller, unicodeversion.Default(), unreferencedPat, 0)
	if err != nil {
		t.Fatalf("Compile(unreferenced): %v", err)
	}
	if refs := regexp.RefsCountForTest(re); refs != 1 {
		t.Errorf("RefsCount = %d, want 1", refs)
	}
	if park := regexp.ParkPCForTest(re); park < 0 {
		t.Errorf("ParkPC = %d, want >= 0 when opened capture is not backreferenced", park)
	}
	if polls > 32 {
		t.Errorf("compile polls = %d, expected linear compilation with <= 32 polls", polls)
	}

	// Referenced opened capture must disable parking.
	referencedPat := wtf8.String(
		`(\w+)!(?:` + strings.Repeat("(?<a>x)|", n) + `(?<a>x))` + strings.Repeat(`\k<a>`, n) + `\1`,
	)
	refRe := mustCompile(t, referencedPat, "")
	if park := regexp.ParkPCForTest(refRe); park != -1 {
		t.Errorf("ParkPC = %d, want -1 when opened capture is backreferenced", park)
	}
	var m regexp.Matcher
	subj := wtf8.String("ab!" + strings.Repeat("x", n+1) + "ab")
	if got := mustMatch(t, refRe, nil, &m, subj, 0); len(got) < 4 || got[0] != 0 || got[1] != len(subj) {
		t.Errorf("Match(referenced) = %v, want full match [0 %d ...]", got, len(subj))
	}

	// Opened captures spanning > 64 group indices exercise the map fallback path.
	widePat := wtf8.String(`((?:^(?:` + strings.Repeat("(a)", 70) + `)|(\w+)!))\1`)
	wideRe := mustCompile(t, widePat, "")
	if park := regexp.ParkPCForTest(wideRe); park != -1 {
		t.Errorf("wide ParkPC = %d, want -1 when outer opened capture is backreferenced", park)
	}
	wideSubj := wtf8.String("zz!zz!")
	if got := mustMatch(t, wideRe, nil, &m, wideSubj, 0); len(got) < 2 || got[0] != 0 || got[1] != len(wideSubj) {
		t.Errorf("Match(wide) = %v, want full match [0 %d ...]", got, len(wideSubj))
	}
}

type allocDebtPoller struct {
	polls   int
	debt    int
	stopAt  int
	stopped any
}

func (p *allocDebtPoller) Poll() {
	p.polls++
	if p.stopAt > 0 && p.polls >= p.stopAt {
		panic(p.stopped)
	}
}

func (p *allocDebtPoller) ChargeAlloc(bytes int) {
	if bytes <= 0 {
		return
	}
	p.debt += bytes
	if p.debt >= poll.Interval {
		p.debt %= poll.Interval
		p.Poll()
	}
}

func TestRegExpSliceGrowthAllocPoll(t *testing.T) {
	t.Run("CompileCharClassAndAlt", func(t *testing.T) {
		// Exceed poll.AllocLimit[rune]() so charSet growth in addClassAtom/addClassRange and
		// single-char alternation crosses poll.Interval on both 32-bit and 64-bit targets.
		n := poll.AllocLimit[rune]()/2 + 64
		var b strings.Builder
		b.WriteByte('[')
		for i := range n {
			b.WriteRune(rune(0x0100 + i*2))
		}
		b.WriteByte(']')
		pat := wtf8.String(b.String())

		dp := &allocDebtPoller{}
		if _, err := regexp.Compile(dp, unicodeversion.Default(), pat, 0); err != nil {
			t.Fatalf("Compile: %v", err)
		}
		if dp.polls == 0 {
			t.Error("compile polls = 0, want > 0")
		}

		sentinel := "regexp-compile-stop"
		stop := &allocDebtPoller{
			stopAt:  1,
			stopped: sentinel,
		}
		var caught any
		func() {
			defer func() {
				caught = recover()
			}()
			_, _ = regexp.Compile(stop, unicodeversion.Default(), pat, 0)
		}()
		if caught != sentinel {
			t.Errorf("compile interrupt = %v, want %v", caught, sentinel)
		}
	})

	t.Run("MatchNonASCIICapturesOrder", func(t *testing.T) {
		// Enough captures that m.order ([]int) crosses poll.AllocLimit[int]()/2.
		caps := min(5000, poll.AllocLimit[int]()/2+64)
		pat := wtf8.String(strings.Repeat("(a)", caps) + "é")
		re := mustCompile(t, pat, "")
		subj := wtf8.String(strings.Repeat("a", caps) + "é")

		var m regexp.Matcher
		dp := &allocDebtPoller{}
		got, err := re.Match(dp, &m, subj, 0)
		if err != nil {
			t.Fatalf("Match: %v", err)
		}
		if len(got) < 2 || got[0] != 0 {
			t.Errorf("Match = %v, want match at 0", got)
		}
		if dp.polls == 0 {
			t.Error("match polls = 0, want > 0")
		}

		// Interrupt during match/resultsNonASCIIMany and verify matcher reuse still works.
		sentinel := "regexp-order-stop"
		stop := &allocDebtPoller{
			stopAt:  1,
			stopped: sentinel,
		}
		var caught any
		func() {
			defer func() {
				caught = recover()
			}()
			_, _ = re.Match(stop, &m, subj, 0)
		}()
		if caught != sentinel {
			t.Errorf("match interrupt = %v, want %v", caught, sentinel)
		}
		if again := mustMatch(t, mustCompile(t, "é", ""), nil, &m, "é", 0); len(again) != 2 || again[0] != 0 || again[1] != 1 {
			t.Errorf("reuse after interrupt = %v, want [0 1]", again)
		}
	})

	t.Run("MatchNestedLookarounds", func(t *testing.T) {
		depth := min(256, limits.MaxRegExpDepth/2)
		pat := wtf8.String(strings.Repeat("(?=", depth) + "a" + strings.Repeat(")", depth))
		re := mustCompile(t, pat, "")
		var m regexp.Matcher
		dp := &allocDebtPoller{}
		got, err := re.Match(dp, &m, "a", 0)
		if err != nil {
			t.Fatalf("Match: %v", err)
		}
		if len(got) != 2 || got[0] != 0 || got[1] != 0 {
			t.Errorf("Match = %v, want [0 0]", got)
		}
		if dp.debt == 0 && dp.polls == 0 {
			t.Error("nested lookarounds charged no allocation debt or polls")
		}
	})
}

func TestUnicodeSetsLongStringOpsPolling(t *testing.T) {
	// Exceed maxDirectStrKeyRunes (poll.Interval / 4 = 16384) so strings use the polled large-key path.
	longA := strings.Repeat("a", 20000) + "x"
	longB := strings.Repeat("a", 20000) + "y"

	cases := []struct {
		name      string
		pattern   wtf8.String
		flags     regexp.Flags
		wantMatch wtf8.String
		wantMiss  wtf8.String
	}{
		{
			name:      "union",
			pattern:   wtf8.String(`^[\q{` + longA + `}\q{` + longB + `}]$`),
			flags:     regexp.FlagUnicodeSets,
			wantMatch: wtf8.String(longB),
			wantMiss:  wtf8.String(strings.Repeat("a", 20000) + "z"),
		},
		{
			name:      "intersect",
			pattern:   wtf8.String(`^[\q{` + longA + `|` + longB + `}&&\q{` + longB + `}]$`),
			flags:     regexp.FlagUnicodeSets,
			wantMatch: wtf8.String(longB),
			wantMiss:  wtf8.String(longA),
		},
		{
			name:      "subtract",
			pattern:   wtf8.String(`^[\q{` + longA + `|` + longB + `}--\q{` + longA + `}]$`),
			flags:     regexp.FlagUnicodeSets,
			wantMatch: wtf8.String(longB),
			wantMiss:  wtf8.String(longA),
		},
		{
			name:      "ignoreCase_fold",
			pattern:   wtf8.String(`^[\q{` + strings.ToUpper(longA) + `}]$`),
			flags:     regexp.FlagUnicodeSets | regexp.FlagIgnoreCase,
			wantMatch: wtf8.String(longA),
			wantMiss:  wtf8.String(longB),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dp := &allocDebtPoller{}
			re, err := regexp.Compile(dp, unicodeversion.Default(), tc.pattern, tc.flags)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			if dp.polls == 0 {
				t.Errorf("Compile polls = 0, want > 0")
			}

			var m regexp.Matcher
			if got := mustMatch(t, re, nil, &m, tc.wantMatch, 0); got == nil {
				t.Errorf("Match(wantMatch) = nil, want match")
			}
			if got := mustMatch(t, re, nil, &m, tc.wantMiss, 0); got != nil {
				t.Errorf("Match(wantMiss) = %v, want nil", got)
			}

			// Verify cancellation via poller during Compile.
			sentinel := "v-set-cancel"
			stop := &allocDebtPoller{
				stopAt:  2,
				stopped: sentinel,
			}
			var caught any
			func() {
				defer func() {
					caught = recover()
				}()
				_, _ = regexp.Compile(stop, unicodeversion.Default(), tc.pattern, tc.flags)
			}()
			if caught != sentinel {
				t.Errorf("Compile cancel = %v, want %v", caught, sentinel)
			}

			// Verify Validate succeeds and preserves negated-string syntax errors without building strs.
			flagsStr := wtf8.String(tc.flags.String())
			if err := regexp.Validate(nil, unicodeversion.Default(), tc.pattern, flagsStr); err != nil {
				t.Errorf("Validate: %v", err)
			}
		})
	}

	// Negated class containing strings must still fail Validate even when subtraction empties strings.
	for _, bad := range []wtf8.String{
		wtf8.String(`[^[\p{RGI_Emoji}]]`),
		wtf8.String(`[^[\q{` + longA + `}--\q{` + longA + `}]]`),
	} {
		if err := regexp.Validate(nil, unicodeversion.Default(), bad, "v"); err == nil {
			t.Errorf("Validate(%q) = nil, want error", bad[:min(len(bad), 32)])
		}
	}
}

func TestCompilerFirstMemoization(t *testing.T) {
	// Nested optional groups inside dispatchable alternations exercise (*compiler).first
	// repeatedly across shared subtrees during compileAltDispatch and analyze.
	var b strings.Builder
	const depth = 24
	for i := range depth {
		b.WriteString("(?:")
		for j := range 8 {
			if j > 0 {
				b.WriteByte('|')
			}
			b.WriteByte(byte('a' + j))
			if j == 7 {
				b.WriteByte('?')
			}
		}
		b.WriteByte(')')
		if i < depth-1 {
			b.WriteByte('?')
		}
	}
	// Wrap in a top-level dispatchable alternation with branches sharing nested optional structure.
	inner := b.String()
	var top strings.Builder
	for j := range 10 {
		if j > 0 {
			top.WriteByte('|')
		}
		top.WriteString("(?:")
		top.WriteString(inner)
		top.WriteByte(byte('0' + j))
		top.WriteByte(')')
	}

	var p tickPoller
	re, err := regexp.Compile(&p, unicodeversion.Default(), wtf8.String(top.String()), 0)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	// Without memoization, nested optional alternations cause excessive repeated first() work.
	if p.n > 50 {
		t.Errorf("Compile polled %d times, want <= 50", p.n)
	}
	var m regexp.Matcher
	if got := mustMatch(t, re, nil, &m, "a0", 0); got == nil {
		t.Errorf("Match(\"a0\") = nil, want match")
	}
}

func TestMatcherPolledASCIIAndSeek(t *testing.T) {
	const bigLen = 3 * (1 << 18) // 3 * scanChunk

	t.Run("isASCII_without_SetASCII", func(t *testing.T) {
		re := mustCompile(t, `^a`, "")
		subj := wtf8.String(strings.Repeat("a", bigLen))
		var m regexp.Matcher
		var p tickPoller
		if got := mustMatch(t, re, &p, &m, subj, 0); got == nil {
			t.Fatal("Match = nil, want match")
		}
		if p.n < 2 {
			t.Errorf("isASCII polls = %d, want >= 2", p.n)
		}

		sentinel := "ascii-scan-stop"
		stop := &allocDebtPoller{
			stopAt:  1,
			stopped: sentinel,
		}
		var caught any
		func() {
			defer func() {
				caught = recover()
			}()
			_, _ = re.Match(stop, &m, subj, 0)
		}()
		if caught != sentinel {
			t.Errorf("isASCII cancel = %v, want %v", caught, sentinel)
		}
	})

	t.Run("bytePos_seek_nonASCII", func(t *testing.T) {
		re := mustCompile(t, `b`, "")
		// Non-ASCII prefix forces bytePos to seek through UTF-16 code units.
		subj := wtf8.String("\u00e9" + strings.Repeat("a", bigLen) + "b")
		var m regexp.Matcher
		var p tickPoller
		got := mustMatch(t, re, &p, &m, subj, bigLen)
		if len(got) != 2 || got[0] != bigLen+1 || got[1] != bigLen+2 {
			t.Errorf("Match = %v, want [%d %d]", got, bigLen+1, bigLen+2)
		}
		if p.n < 2 {
			t.Errorf("seekPos polls = %d, want >= 2", p.n)
		}

		sentinel := "seek-stop"
		stop := &allocDebtPoller{
			stopAt:  1,
			stopped: sentinel,
		}
		var caught any
		func() {
			defer func() {
				caught = recover()
			}()
			_, _ = re.Match(stop, &m, subj, bigLen)
		}()
		if caught != sentinel {
			t.Errorf("seekPos cancel = %v, want %v", caught, sentinel)
		}
		if again := mustMatch(t, re, nil, &m, "b", 0); len(again) != 2 || again[0] != 0 || again[1] != 1 {
			t.Errorf("reuse after seekPos cancel = %v, want [0 1]", again)
		}
	})
}
