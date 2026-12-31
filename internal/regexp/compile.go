// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

import (
	"math"
	"math/bits"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

type instOp uint8

const (
	iMatch     instOp = iota
	iChar             // the character n
	iSet              // a character of the class cls
	iStr              // the WTF-8 bytes strs[n] (forward only)
	iFoldRun          // the characters runs[n] with case folding
	iJmp              // goto x
	iSplit            // try x, then y
	iSave             // caps[n] = pos
	iLineStart        // ^; multiline when n is 1
	iLineEnd          // $; multiline when n is 1, \Z when n is 2
	iWordB            // \b, or \B when neg; n is 1 when the word characters include ſ and K
	iBackref          // the groups refs[n]; fold
	iLookStart        // neg, back; x is the instruction after the matching iLookEnd
	iLookEnd
	iRepStart // reg n
	iRepCheck // reg n; min y, max z, greedy; x is the exit
	iRepBody  // reg n; clears captures from y to z
	iRepEnd   // reg n; min y; x is the iRepCheck
	iStar     // the character n, or a character of cls when cls is set, from x to y times; greedy
	iNoASCII  // fails immediately on a pure-ASCII subject; no-op otherwise
	iAlt      // dispatches by lead byte s[pos] using altTables[n]
)

type starDrain uint8

const (
	starDrainFull       starDrain = iota // standard char-by-char backtracking
	starDrainOmit                        // atomic: no retreat can succeed
	starDrainRetryEntry                  // word boundary with min 0: retry continuation only at entry
)

type inst struct {
	cls        *class
	n          int32
	x          int32
	y          int32
	z          int32
	op         instOp
	drain      starDrain
	back       bool
	neg        bool
	greedy     bool
	fold       bool
	hasNextLit bool
	nextLit    byte
}

const (
	classNegAll   = 255
	classASCIIRng = 254
)

// class is a compiled character class.
type class struct {
	ascii    [2]uint64
	set      charSet
	nonASCII bool
	negCount uint8
	neg0     byte
	neg1     byte
}

func newClass(s charSet) *class {
	c := &class{set: s}
	//ekuma:bounded-loop breaks as soon as s[i+1] >= 0x80 so both loops visit at most 128 ASCII code points
	for i := 0; i < len(s); i += 2 {
		//ekuma:bounded-loop breaks as soon as s[i+1] >= 0x80 so both loops visit at most 128 ASCII code points
		for r := s[i]; r <= s[i+1] && r < 0x80; r++ {
			c.ascii[r>>6] |= 1 << (r & 63)
		}
		if s[i+1] >= 0x80 {
			c.nonASCII = true
			break
		}
	}
	missing := 128 - (bits.OnesCount64(c.ascii[0]) + bits.OnesCount64(c.ascii[1]))
	switch missing {
	case 0:
		c.negCount = classNegAll
	case 1, 2:
		c.negCount = uint8(missing)
		found := 0
		for b := range 128 {
			if c.ascii[b>>6]&(1<<(b&63)) == 0 {
				if found == 0 {
					c.neg0 = byte(b)
				} else {
					c.neg1 = byte(b)
				}
				found++
			}
		}
	default:
		if cnt := 128 - missing; cnt > 0 {
			var lo, hi int
			if c.ascii[0] != 0 {
				lo = bits.TrailingZeros64(c.ascii[0])
			} else {
				lo = 64 + bits.TrailingZeros64(c.ascii[1])
			}
			if c.ascii[1] != 0 {
				hi = 127 - bits.LeadingZeros64(c.ascii[1])
			} else {
				hi = 63 - bits.LeadingZeros64(c.ascii[0])
			}
			if hi-lo+1 == cnt {
				c.negCount = classASCIIRng
				c.neg0 = byte(lo)
				c.neg1 = byte(hi)
			}
		}
	}
	return c
}

func (c *class) has(r rune) bool {
	if r < 0x80 {
		return c.ascii[r>>6]&(1<<(r&63)) != 0
	}
	return c.nonASCII && c.set.has(r)
}

const (
	firstASCIIRange = 254
	firstASCIIMany  = 255
)

type program struct {
	insts     []inst
	strs      []wtf8.String
	runs      [][]rune
	refs      [][]int
	altTables [][256]int32
	nregs     int
	ncaps     int
	ver       unicodeversion.Version
	unicode   bool
	noASCII   bool

	// anchored is set when every match starts at the beginning of the input.
	anchored bool

	// first, when not nil, tells by the byte at a position whether a match can start there.
	first *[256]bool

	// firstASCIICount encodes how many ASCII bytes can start a match in an ASCII subject
	// when first is not nil: 0 means none, 1..4 means only firstB0..firstB3 can,
	// firstASCIIRange means the contiguous range [firstB0, firstB1], and firstASCIIMany
	// means any other set.
	firstASCIICount uint8
	firstB0         byte
	firstB1         byte
	firstB2         byte
	firstB3         byte

	// prefix, when not empty, is a literal that every match starts with.
	prefix wtf8.String

	// foldPrefix is an ASCII prefix for case-insensitive search.
	// Prefixes up to maxSearchLiteral are lowercase. Longer ones alias the pattern.
	foldPrefix    wtf8.String
	foldPrefixKey int
	foldWhole     bool
	foldNonASCII  bool

	// need, when not empty, is a literal that every match contains, starting at least
	// needMin and at most needMax characters after the start of the match. needMax is
	// unbounded when there is no upper bound.
	need    wtf8.String
	needMin int
	needMax int

	// prefixKey and needKey are the offsets in prefix and need of the bytes that a search for
	// them looks for first.
	prefixKey int
	needKey   int

	// asciiStepCost is the maximum unpolled work of a straight-line run in runASCII
	// between polled boundaries (at least 1). Programs with asciiStepCost > pollInterval
	// run in (*Matcher).run instead of runASCII.
	asciiStepCost int

	// parkPC is the instruction index of a top-level unbounded greedy iStar whose greedy
	// extent can be parked as the next unanchored search start position on match failure,
	// or -1 when no such instruction exists.
	parkPC int32

	// whole is set when the pattern is prefix alone, without groups.
	whole bool

	// plainASCII is set when prefix is known to contain only ASCII bytes.
	plainASCII bool

	// byteSize is the approximate compiled memory size in bytes.
	byteSize int
}

type instCostKey struct {
	n    *node
	back bool
}

type compiler struct {
	prog    *program
	ver     unicodeversion.Version
	unicode bool
	poller  poll.Poller
	pacer   poll.Pacer

	// foldClasses are the classes of the characters that match their case variants, by the
	// character.
	foldClasses map[rune]*class

	// foldRuns maps an opLit node to its index in prog.runs so duplicated branches share one run.
	foldRuns map[*node]int32

	// singleRefs and namedRefs deduplicate prog.refs entries by single group index or group name ID.
	singleRefs map[int]int32
	namedRefs  map[int]int32

	// widths memoizes width results for compound AST nodes.
	widths map[*node][2]int

	// asciiOK memoizes whether compound AST nodes can match on a pure-ASCII subject.
	asciiOK map[*node]bool

	// firsts memoizes first-character analysis for compound AST nodes.
	firsts map[*node]firstInfo

	// instCost memoizes linear instruction-cost estimates for AST nodes.
	instCost map[instCostKey]int

	// altDupBudget is the remaining compiler-wide budget of extra instructions that
	// compileAltDispatch may emit across all dispatch tables in a single compile.
	altDupBudget int

	// dispatching is set during a speculative compileAltDispatch. dispatchOverflow is set when
	// the instructions then exceed maxDispatchInsts, which unwinds to the outermost dispatch,
	// the one that started at dispatchStartPC.
	dispatching      bool
	dispatchStartPC  int
	dispatchOverflow bool

	// linearAlts is set after a dispatch overflows. The remaining alternations are compiled
	// without dispatch, so a compile rolls back at most once.
	linearAlts bool

	// inNoASCII is set while compiling a subtree already guarded by prog.noASCII or iNoASCII.
	inNoASCII bool
}

func compile(poller poll.Poller, ver unicodeversion.Version, t *tree, pattern wtf8.String, flags Flags) *program {
	c := &compiler{
		prog: &program{
			ncaps:   2 * (t.groupCount + 1),
			ver:     ver,
			unicode: flags&(FlagUnicode|FlagUnicodeSets) != 0,
			parkPC:  -1,
		},
		ver:          ver,
		unicode:      flags&(FlagUnicode|FlagUnicodeSets) != 0,
		poller:       poller,
		altDupBudget: min(maxAltDispatchExtraInsts, max(0, limits.MaxRegExpInsts-t.insts)),
	}
	rootASCII := c.canMatchASCII(t.root)
	c.prog.noASCII = !rootASCII
	c.inNoASCII = !rootASCII
	c.emit(inst{op: iSave, n: 0})
	c.node(t.root, false)
	c.emit(inst{op: iMatch})
	maxStraight := 1
	straight := 0
	for pc := range len(c.prog.insts) - 1 {
		c.step(1)
		in := &c.prog.insts[pc]
		if in.op == iStar {
			in.drain = c.classifyStarDrain(pc)
			if in.drain == starDrainFull {
				if b, ok := nextLiteralByte(c.prog, &c.prog.insts[pc+1]); ok {
					in.hasNextLit = true
					in.nextLit = b
				}
			}
		}
		if pc == 0 {
			continue
		}
		switch in.op {
		case iJmp, iSplit, iLookStart, iLookEnd, iRepCheck, iRepEnd, iStar, iNoASCII, iAlt:
			straight = 0
		case iStr:
			if n := len(c.prog.strs[in.n]); n > quickScan {
				straight = 0
			} else {
				straight += max(1, n)
			}
		case iRepBody:
			straight += max(1, int(in.z-in.y))
		case iBackref:
			straight += max(1, len(c.prog.refs[in.n]))
		default:
			straight++
		}
		if straight > maxStraight {
			maxStraight = straight
		}
	}
	c.prog.asciiStepCost = maxStraight
	// A long plain ASCII pattern can use its source as the entire search
	// key without copying it into the bounded prefix buffers.
	if len(pattern) > maxSearchLiteral {
		if ok, hasKS := c.plainASCII(pattern); ok {
			if flags&FlagIgnoreCase != 0 {
				c.prog.foldPrefix = pattern
				c.prog.foldWhole = true
				c.prog.foldNonASCII = !c.unicode || !hasKS
			} else {
				c.prog.prefix, c.prog.whole, c.prog.plainASCII = pattern, true, true
			}
			c.prog.byteSize = c.computeByteSize()
			c.pacer.Flush(poller)
			return c.prog
		}
	}
	c.analyze(t.root)
	c.prog.parkPC = c.findParkPC()
	c.prog.byteSize = c.computeByteSize()
	c.pacer.Flush(poller)
	return c.prog
}

func isASCIIWordStar(in *inst) bool {
	if in.cls != nil {
		return !in.cls.nonASCII &&
			in.cls.ascii[0]&^wordASCII[0] == 0 &&
			in.cls.ascii[1]&^wordASCII[1] == 0
	}
	r := rune(in.n)
	if r < 0 || r >= 0x80 {
		return false
	}
	return wordASCII[r>>6]&(1<<(r&63)) != 0
}

func starDisjointFromRune(in *inst, r rune) bool {
	if in.cls != nil {
		return !in.cls.has(r)
	}
	return rune(in.n) != r
}

func (c *compiler) charSetsDisjoint(a, b charSet) bool {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		c.step(1)
		if a[i+1] < b[j] {
			i += 2
		} else if b[j+1] < a[i] {
			j += 2
		} else {
			return false
		}
	}
	return true
}

func (c *compiler) starDisjointFromClass(in *inst, cls *class) bool {
	if in.cls == nil {
		return !cls.has(rune(in.n))
	}
	if in.cls.ascii[0]&cls.ascii[0] != 0 || in.cls.ascii[1]&cls.ascii[1] != 0 {
		return false
	}
	if !in.cls.nonASCII || !cls.nonASCII {
		return true
	}
	return c.charSetsDisjoint(in.cls.set, cls.set)
}

func (c *compiler) alwaysMatches(pc, depth int) bool {
	if depth > 8 {
		return false
	}
	insts := c.prog.insts
	for range 32 {
		c.step(1)
		if pc < 0 || pc >= len(insts) {
			return false
		}
		in := &insts[pc]
		switch in.op {
		case iMatch:
			return true
		case iSave:
			pc++
		case iJmp:
			pc = int(in.x)
		case iStar:
			if in.x != 0 {
				return false
			}
			pc++
		case iSplit:
			return c.alwaysMatches(int(in.x), depth+1) || c.alwaysMatches(int(in.y), depth+1)
		default:
			return false
		}
	}
	return false
}

// classifyStarDrain reports whether a greedy iStar at pc can omit interior backtracking.
func (c *compiler) classifyStarDrain(pc int) starDrain {
	insts := c.prog.insts
	in := &insts[pc]
	if !in.greedy || (in.y != unbounded && in.y <= in.x) {
		return starDrainFull
	}
	// Follow straight-line saves and jumps to the first meaningful continuation instruction.
	cur := pc + 1
	var first *inst
	for range 32 {
		c.step(1)
		if cur < 0 || cur >= len(insts) {
			return starDrainFull
		}
		cand := &insts[cur]
		switch cand.op {
		case iSave:
			cur++
			continue
		case iJmp:
			cur = int(cand.x)
			continue
		}
		first = cand
		break
	}
	if first == nil {
		return starDrainFull
	}
	// Total continuation (always matches at the greedy extent).
	if c.alwaysMatches(cur, 0) {
		return starDrainOmit
	}
	// Non-multiline end-of-input assertion: never matches at a retreated position.
	if first.op == iLineEnd && first.n == 0 {
		return starDrainOmit
	}
	// Check whether the first mandatory consumed character (skipping assertions) is disjoint
	// from the loop body.
	scan := cur
	for range 32 {
		c.step(1)
		if scan < 0 || scan >= len(insts) {
			break
		}
		next := &insts[scan]
		switch next.op {
		case iSave, iWordB, iLineStart, iLineEnd:
			scan++
			continue
		case iJmp:
			scan = int(next.x)
			continue
		case iChar:
			if !next.back && starDisjointFromRune(in, rune(next.n)) {
				return starDrainOmit
			}
		case iSet:
			if !next.back && c.starDisjointFromClass(in, next.cls) {
				return starDrainOmit
			}
		case iStr:
			lit := c.prog.strs[next.n]
			if len(lit) == 0 {
				scan++
				continue
			}
			var r rune
			if lit[0] < 0x80 {
				r = rune(lit[0])
			} else {
				r, _ = wtf8.DecodeRune(lit)
				if !c.prog.unicode && r >= 0x10000 {
					r = 0xD800 + ((r - 0x10000) >> 10)
				}
			}
			if starDisjointFromRune(in, r) {
				return starDrainOmit
			}
		case iFoldRun:
			if next.back {
				break
			}
			run := c.prog.runs[next.n]
			if len(run) == 0 {
				scan++
				continue
			}
			disjoint := true
			//ekuma:bounded-loop Unicode simple case folding has at most 4 equivalents
			for _, eq := range foldEquivalents(c.prog.ver, run[0], c.prog.unicode) {
				if !starDisjointFromRune(in, eq) {
					disjoint = false
					break
				}
			}
			if disjoint {
				return starDrainOmit
			}
		}
		break
	}
	// Word boundary after an ASCII word-character loop: interior positions sit between two
	// word characters where \b is always false.
	if first.op == iWordB && !first.neg && isASCIIWordStar(in) {
		if in.x >= 1 {
			return starDrainOmit
		}
		return starDrainRetryEntry
	}
	return starDrainFull
}

// isStartAnchoredBranch reports whether every path from pc requires start-of-input (pos == 0).
func (c *compiler) isStartAnchoredBranch(pc, depth int) bool {
	if depth > 8 {
		return false
	}
	insts := c.prog.insts
	for range 32 {
		c.step(1)
		if pc < 0 || pc >= len(insts) {
			return false
		}
		in := &insts[pc]
		switch in.op {
		case iSave, iNoASCII:
			pc++
		case iJmp:
			pc = int(in.x)
		case iLineStart:
			return in.n == 0
		case iSplit:
			return c.isStartAnchoredBranch(int(in.x), depth+1) && c.isStartAnchoredBranch(int(in.y), depth+1)
		default:
			return false
		}
	}
	return false
}

func (c *compiler) hasBackrefToAny(caps []int32) bool {
	if len(caps) == 0 || len(c.prog.refs) == 0 {
		return false
	}
	lo, hi := caps[0], caps[0]
	//ekuma:bounded-loop caps holds at most 32 opened groups from findParkPC
	for _, capIdx := range caps[1:] {
		if capIdx < lo {
			lo = capIdx
		}
		if capIdx > hi {
			hi = capIdx
		}
	}
	if hi-lo < 64 {
		var mask uint64
		//ekuma:bounded-loop caps holds at most 32 opened groups from findParkPC
		for _, capIdx := range caps {
			mask |= 1 << uint(capIdx-lo)
		}
		for _, groupList := range c.prog.refs {
			c.step(1)
			for _, g := range groupList {
				c.step(1)
				if int32(g) >= lo && int32(g) <= hi && mask&(1<<uint(int32(g)-lo)) != 0 {
					return true
				}
			}
		}
		return false
	}
	//ekuma:bounded-alloc caps holds at most 32 opened groups from findParkPC
	capSet := make(map[int32]struct{}, len(caps))
	//ekuma:bounded-loop caps holds at most 32 opened groups from findParkPC
	for _, capIdx := range caps {
		capSet[capIdx] = struct{}{}
	}
	for _, groupList := range c.prog.refs {
		c.step(1)
		for _, g := range groupList {
			c.step(1)
			if _, ok := capSet[int32(g)]; ok {
				return true
			}
		}
	}
	return false
}

// findParkPC finds a top-level unbounded greedy atomic iStar whose greedy extent can be used
// to skip failed interior start positions in an unanchored search.
func (c *compiler) findParkPC() int32 {
	if c.prog.anchored {
		return -1
	}
	insts := c.prog.insts
	cur := 1
	var openedCaps []int32
	var skipJumps []int32
	hasLeadingWordB := false
	for range 32 {
		c.step(1)
		if cur < 0 || cur >= len(insts) {
			return -1
		}
		in := &insts[cur]
		switch in.op {
		case iSave:
			if in.n >= 2 && in.n%2 == 0 {
				openedCaps = append(openedCaps, in.n/2)
			}
			cur++
		case iJmp:
			cur = int(in.x)
		case iSplit:
			if hasLeadingWordB || int(in.x) != cur+1 || int(in.y) <= int(in.x) || int(in.y) > len(insts) {
				return -1
			}
			end := &insts[in.y-1]
			if end.op != iJmp || !c.isStartAnchoredBranch(int(in.x), 0) {
				return -1
			}
			skipJumps = append(skipJumps, end.x)
			cur = int(in.y)
		case iWordB:
			if in.neg || hasLeadingWordB {
				return -1
			}
			hasLeadingWordB = true
			cur++
		case iStar:
			if !in.greedy || in.y != unbounded || in.drain == starDrainFull {
				return -1
			}
			if hasLeadingWordB && (in.x < 1 || !isASCIIWordStar(in)) {
				return -1
			}
			// Every skipped start-anchored branch must jump past parkPC so it cannot
			// flow into the parked loop after consuming input.
			//ekuma:bounded-loop skipJumps holds at most 32 entries from the outer loop
			for _, dst := range skipJumps {
				if int(dst) <= cur {
					return -1
				}
			}
			if len(openedCaps) > 0 && c.hasBackrefToAny(openedCaps) {
				return -1
			}
			return int32(cur)
		default:
			return -1
		}
	}
	return -1
}

func addByteSize(total, delta int64) int64 {
	if delta <= 0 {
		return total
	}
	if delta >= int64(math.MaxInt) || total >= int64(math.MaxInt)-delta {
		return int64(math.MaxInt)
	}
	return total + delta
}

func (c *compiler) computeByteSize() int {
	p := c.prog
	// Base overhead for Regexp and program structs.
	var size int64 = 128
	size = addByteSize(size, int64(cap(p.insts))*32)
	if p.first != nil {
		size = addByteSize(size, 256)
	}
	size = addByteSize(size, int64(len(p.prefix))+int64(len(p.foldPrefix))+int64(len(p.need)))
	var seen map[*class]struct{}
	for i := range p.insts {
		c.step(1)
		if cls := p.insts[i].cls; cls != nil {
			if seen == nil {
				seen = map[*class]struct{}{}
			}
			if _, ok := seen[cls]; !ok {
				seen[cls] = struct{}{}
				size = addByteSize(size, 48+int64(len(cls.set))*4)
			}
		}
	}
	size = addByteSize(size, int64(cap(p.strs))*16)
	for _, s := range p.strs {
		c.step(1)
		size = addByteSize(size, int64(len(s)))
	}
	size = addByteSize(size, int64(cap(p.runs))*24)
	for _, r := range p.runs {
		c.step(1)
		size = addByteSize(size, int64(cap(r))*4)
	}
	size = addByteSize(size, int64(cap(p.refs))*24)
	for _, r := range p.refs {
		c.step(1)
		size = addByteSize(size, int64(cap(r))*8)
	}
	size = addByteSize(size, int64(cap(p.altTables))*256*4)
	return limits.ClampInt(size, 0, math.MaxInt)
}

func (c *compiler) plainASCII(s wtf8.String) (ok, hasKS bool) {
	for i := range len(s) {
		c.step(1)
		b := s[i]
		if b >= 0x80 || isSyntaxChar(rune(b)) {
			return false, false
		}
		if b == 'k' || b == 'K' || b == 's' || b == 'S' {
			hasKS = true
		}
	}
	return true, hasKS
}

// step counts n steps of the compiler, and checks the poller periodically.
func (c *compiler) step(n int) {
	c.pacer.Steps(c.poller, n)
}

func (c *compiler) emit(i inst) int {
	if c.dispatching && (c.dispatchOverflow || len(c.prog.insts) >= maxDispatchInsts) {
		c.dispatchOverflow = true
		return c.dispatchStartPC
	}
	c.prog.insts = appendCharged(c.poller, c.prog.insts, i)
	return len(c.prog.insts) - 1
}

func (c *compiler) pc() int {
	return len(c.prog.insts)
}

func (c *compiler) newReg() int {
	c.prog.nregs++
	return c.prog.nregs - 1
}

// charInst returns the instruction that matches the character r of the node n.
func (c *compiler) charInst(n *node, r rune, back bool) inst {
	return c.charInstFold(r, n.flags&FlagIgnoreCase != 0, back)
}

func (c *compiler) charInstFold(r rune, fold, back bool) inst {
	if fold {
		if cls, ok := c.foldClasses[r]; ok {
			return inst{
				op:   iSet,
				cls:  cls,
				back: back,
			}
		}
		eq := foldEquivalents(c.ver, r, c.unicode)
		if len(eq) > 1 {
			cls := newClass(setOf(eq...))
			if c.foldClasses == nil {
				c.foldClasses = map[rune]*class{}
			}
			c.foldClasses[r] = cls
			return inst{
				op:   iSet,
				cls:  cls,
				back: back,
			}
		}
	}
	return inst{
		op:   iChar,
		n:    int32(r),
		back: back,
	}
}

// literal reports whether the character r of a node with the flags matches only r.
func (c *compiler) literal(flags Flags, r rune) bool {
	return flags&FlagIgnoreCase == 0 || len(foldEquivalents(c.ver, r, c.unicode)) <= 1
}

// chars returns the characters that n matches one after another, when n is a character or a
// literal.
func chars(n *node) ([]rune, bool) {
	switch n.op {
	case opChar:
		return []rune{n.r}, true
	case opLit:
		return n.set, true
	}
	return nil, false
}

func (c *compiler) node(n *node, back bool) {
	if c.dispatchOverflow {
		return
	}
	c.step(1)
	if !c.inNoASCII && isCompoundNode(n.op) && !c.canMatchASCII(n) {
		c.emit(inst{op: iNoASCII})
		c.inNoASCII = true
		c.compileNode(n, back)
		c.inNoASCII = false
		return
	}
	c.compileNode(n, back)
}

func isCompoundNode(op nodeOp) bool {
	switch op {
	case opSeq, opAlt, opCapture, opGroup, opRepeat, opLook:
		return true
	}
	return false
}

func (c *compiler) compileNode(n *node, back bool) {
	switch n.op {
	case opEmpty:
	case opChar:
		c.emit(c.charInst(n, n.r, back))
	case opLit:
		if n.flags&FlagIgnoreCase != 0 {
			idx, ok := c.foldRuns[n]
			if !ok {
				run := []rune(n.set)
				backingCap := max(n.origCap, cap(run))
				if n.origCap > cap(run) || limits.ShouldDetach(len(run)*4, backingCap*4) {
					dst := poll.MakeSlice[rune](c.poller, len(run))
					poll.Copy(c.poller, dst, run)
					run = dst
				}
				idx = int32(len(c.prog.runs))
				c.prog.runs = appendCharged(c.poller, c.prog.runs, run)
				if c.foldRuns == nil {
					c.foldRuns = map[*node]int32{}
				}
				c.foldRuns[n] = idx
			}
			c.emit(inst{
				op:   iFoldRun,
				n:    idx,
				back: back,
			})
			return
		}
		if back {
			for _, r := range slices.Backward(n.set) {
				c.step(1)
				c.emit(c.charInst(n, r, true))
			}
			return
		}
		c.seq([]*node{n})
	case opClass:
		c.emit(inst{op: iSet, cls: newClass(n.set), back: back})
	case opSeq:
		if back {
			for _, v := range slices.Backward(n.subs) {
				c.node(v, true)
			}
			return
		}
		c.seq(n.subs)
	case opAlt:
		c.compileAlt(n.subs, back, 0, true)
	case opCapture:
		open, close := 2*n.cap, 2*n.cap+1
		if back {
			open, close = close, open
		}
		c.emit(inst{op: iSave, n: int32(open)})
		c.node(n.subs[0], back)
		c.emit(inst{op: iSave, n: int32(close)})
	case opGroup:
		c.node(n.subs[0], back)
	case opRepeat:
		c.repeat(n, back)
	case opLineStart:
		c.emit(inst{op: iLineStart, n: int32(boolInt(n.flags&FlagMultiline != 0))})
	case opLineEnd:
		c.emit(inst{op: iLineEnd, n: int32(boolInt(n.flags&FlagMultiline != 0))})
	case opBufferEnd:
		c.emit(inst{op: iLineEnd, n: 2})
	case opWordB:
		c.emit(inst{op: iWordB, neg: n.neg, n: int32(boolInt(c.unicode && n.flags&FlagIgnoreCase != 0))})
	case opLook:
		start := c.emit(inst{op: iLookStart, neg: n.neg, back: n.behind})
		c.node(n.subs[0], n.behind)
		c.emit(inst{op: iLookEnd, x: int32(start)})
		c.prog.insts[start].x = int32(c.pc())
	case opBackref:
		var idx int32
		var ok bool
		if len(n.refs) == 1 {
			idx, ok = c.singleRefs[n.refs[0]]
			if !ok {
				idx = int32(len(c.prog.refs))
				c.prog.refs = appendCharged(c.poller, c.prog.refs, n.refs)
				if c.singleRefs == nil {
					c.singleRefs = poll.MakeMap[int, int32](c.poller, 1)
				}
				poll.BeforeAllocFor[struct {
					k int
					v int32
				}](c.poller, 1)
				c.singleRefs[n.refs[0]] = idx
			}
		} else if n.name != "" {
			idx, ok = c.namedRefs[n.nameID]
			if !ok {
				idx = int32(len(c.prog.refs))
				c.prog.refs = appendCharged(c.poller, c.prog.refs, n.refs)
				if c.namedRefs == nil {
					c.namedRefs = poll.MakeMap[int, int32](c.poller, 1)
				}
				poll.BeforeAllocFor[struct {
					k int
					v int32
				}](c.poller, 1)
				c.namedRefs[n.nameID] = idx
			}
		} else {
			idx = int32(len(c.prog.refs))
			c.prog.refs = appendCharged(c.poller, c.prog.refs, n.refs)
		}
		c.emit(inst{op: iBackref, n: idx, fold: n.flags&FlagIgnoreCase != 0, back: back})
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

const (
	altDispatchMin           = 8
	maxAltFactorDepth        = 64
	maxAltTables             = 256
	maxAltDispatchExtraInsts = 65536

	// maxDispatchInsts reserves one instruction for the trailing iMatch.
	maxDispatchInsts = limits.MaxRegExpInsts - 1
)

var emptyNode = node{op: opEmpty}

type altCharKey struct {
	r    rune
	fold bool
}

func (c *compiler) charKey(r rune, fold bool) altCharKey {
	if !fold || len(foldEquivalents(c.ver, r, c.unicode)) <= 1 {
		return altCharKey{
			r:    r,
			fold: false,
		}
	}
	if c.unicode {
		r = canonUnicode(c.ver, r)
	} else {
		r = canonUCS2(c.ver, r)
	}
	return altCharKey{
		r:    r,
		fold: true,
	}
}

func (c *compiler) compileAlt(subs []*node, back bool, depth int, canDispatch bool) {
	switch len(subs) {
	case 0:
		return
	case 1:
		c.node(subs[0], back)
		return
	}
	if c.compileAltSingleChars(subs, back) {
		return
	}
	if !back && depth < maxAltFactorDepth {
		if c.compileAltCommonPrefix(subs, depth) {
			return
		}
		if canDispatch && !c.linearAlts && len(subs) >= altDispatchMin && len(c.prog.altTables) < maxAltTables {
			if c.compileAltDispatch(subs, depth) {
				return
			}
		}
	}
	c.compileAltLinear(subs, back)
}

func (c *compiler) compileAltLinear(subs []*node, back bool) {
	var jumps []int
	for i, s := range subs {
		if c.dispatchOverflow {
			return
		}
		if i == len(subs)-1 {
			c.node(s, back)
			break
		}
		split := c.emit(inst{op: iSplit})
		c.prog.insts[split].x = int32(c.pc())
		c.node(s, back)
		jumps = appendCharged(c.poller, jumps, c.emit(inst{op: iJmp}))
		c.prog.insts[split].y = int32(c.pc())
	}
	if c.dispatchOverflow {
		return
	}
	for _, j := range jumps {
		c.step(1)
		c.prog.insts[j].x = int32(c.pc())
	}
}

func unwrapSingleChar(n *node) *node {
	//ekuma:bounded-loop bounded by AST depth (limits.MaxRegExpDepth)
	for {
		switch n.op {
		case opGroup:
			n = n.subs[0]
		case opSeq:
			if len(n.subs) != 1 {
				return nil
			}
			n = n.subs[0]
		case opChar, opClass:
			return n
		default:
			return nil
		}
	}
}

func (c *compiler) compileAltSingleChars(subs []*node, back bool) bool {
	for _, s := range subs {
		c.step(1)
		if unwrapSingleChar(s) == nil {
			return false
		}
	}
	var set charSet
	var scratch []charRange
	compactAt := charSetCompactThreshold
	for _, s := range subs {
		c.step(1)
		leaf := unwrapSingleChar(s)
		switch leaf.op {
		case opChar:
			if leaf.flags&FlagIgnoreCase != 0 {
				eq := foldEquivalents(c.ver, leaf.r, c.unicode)
				for _, r := range eq {
					c.step(1)
					set = poll.AppendSlice(c.poller, set, r, r)
				}
			} else {
				set = poll.AppendSlice(c.poller, set, leaf.r, leaf.r)
			}
		case opClass:
			c.step(len(leaf.set))
			set = poll.AppendSlice(c.poller, set, leaf.set...)
		}
		if len(set) >= compactAt {
			set = set.normalizeInto(c.poller, &scratch)
			compactAt = max(charSetCompactThreshold, len(set)*2)
		}
	}
	if len(set) > 0 {
		c.step(len(set))
		set = set.normalizeInto(c.poller, &scratch)
	}
	c.emit(inst{
		op:   iSet,
		cls:  newClass(set),
		back: back,
	})
	return true
}

func firstCharSpec(n *node) (r rune, fold bool, ok bool) {
	//ekuma:bounded-loop bounded by AST depth (limits.MaxRegExpDepth)
	for {
		switch n.op {
		case opGroup:
			n = n.subs[0]
		case opChar:
			return n.r, n.flags&FlagIgnoreCase != 0, true
		case opLit:
			return n.set[0], n.flags&FlagIgnoreCase != 0, true
		case opSeq:
			if len(n.subs) == 0 {
				return 0, false, false
			}
			n = n.subs[0]
		default:
			return 0, false, false
		}
	}
}

type prefixChar struct {
	r    rune
	fold bool
}

// visitLeadingChars calls fn for each leading literal character of n in order.
// It stops early and returns false when fn returns false or a non-literal node is reached.
func (c *compiler) visitLeadingChars(n *node, fn func(r rune, fold bool) bool) bool {
	c.step(1)
	switch n.op {
	case opGroup:
		return c.visitLeadingChars(n.subs[0], fn)
	case opChar:
		return fn(n.r, n.flags&FlagIgnoreCase != 0)
	case opLit:
		fold := n.flags&FlagIgnoreCase != 0
		for _, r := range n.set {
			c.step(1)
			if !fn(r, fold) {
				return false
			}
		}
		return true
	case opSeq:
		for _, s := range n.subs {
			if !c.visitLeadingChars(s, fn) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func (c *compiler) stripLeadingChars(n *node, count int) (*node, int) {
	if count == 0 {
		return n, 0
	}
	c.step(1)
	switch n.op {
	case opGroup:
		return c.stripLeadingChars(n.subs[0], count)
	case opChar:
		return &emptyNode, count - 1
	case opLit:
		if count >= len(n.set) {
			return &emptyNode, count - len(n.set)
		}
		origCap := max(n.origCap, cap(n.set))
		rem := n.set[count:]
		if len(rem) == 1 {
			return &node{
				op:    opChar,
				flags: n.flags,
				r:     rem[0],
			}, 0
		}
		if limits.ShouldDetach(len(rem)*4, origCap*4) {
			dst := poll.MakeSlice[rune](c.poller, len(rem))
			poll.Copy(c.poller, dst, rem)
			rem = dst
			origCap = cap(rem)
		}
		return &node{
			op:      opLit,
			flags:   n.flags,
			set:     rem,
			origCap: origCap,
		}, 0
	case opSeq:
		for i, sub := range n.subs {
			c.step(1)
			tail, left := c.stripLeadingChars(sub, count)
			count = left
			if count > 0 {
				continue
			}
			if tail == &emptyNode {
				rest := n.subs[i+1:]
				switch len(rest) {
				case 0:
					return &emptyNode, 0
				case 1:
					return rest[0], 0
				default:
					//ekuma:bounded-alloc returns immediately, exiting the loop
					return &node{
						op:    opSeq,
						flags: n.flags,
						subs:  rest,
					}, 0
				}
			}
			if i == len(n.subs)-1 {
				return tail, 0
			}
			rest := poll.MakeSliceCap[*node](c.poller, 0, len(n.subs)-i)
			rest = append(rest, tail)
			rest = poll.AppendSlice(c.poller, rest, n.subs[i+1:]...)
			//ekuma:bounded-alloc returns immediately, exiting the loop
			return &node{
				op:    opSeq,
				flags: n.flags,
				subs:  rest,
			}, 0
		}
		return &emptyNode, count
	default:
		return &emptyNode, count
	}
}

func (c *compiler) emitPrefix(prefix []prefixChar, keys []altCharKey) {
	if len(prefix) == 1 {
		c.emit(c.charInstFold(prefix[0].r, prefix[0].fold, false))
		return
	}
	var run []rune
	for i := 0; i < len(prefix); {
		c.step(1)
		if c.dispatchOverflow {
			return
		}
		run = run[:0]
		if !keys[i].fold {
			for i < len(prefix) && !keys[i].fold {
				c.step(1)
				if len(run) == sourcePage {
					c.literalRun(run)
					run = run[:0]
				}
				run = appendCharged(c.poller, run, prefix[i].r)
				i++
			}
			c.literalRun(run)
			continue
		}
		for i < len(prefix) && (keys[i].fold || len(foldEquivalents(c.ver, prefix[i].r, c.unicode)) <= 1) {
			c.step(1)
			run = appendCharged(c.poller, run, prefix[i].r)
			i++
		}
		if len(run) == 1 {
			c.emit(c.charInstFold(run[0], true, false))
			continue
		}
		runCopy := poll.MakeSlice[rune](c.poller, len(run))
		poll.Copy(c.poller, runCopy, run)
		idx := len(c.prog.runs)
		c.prog.runs = appendCharged(c.poller, c.prog.runs, runCopy)
		c.emit(inst{
			op: iFoldRun,
			n:  int32(idx),
		})
	}
}

func (c *compiler) compileAltCommonPrefix(subs []*node, depth int) bool {
	r0, fold0, ok := firstCharSpec(subs[0])
	if !ok {
		return false
	}
	key0 := c.charKey(r0, fold0)
	for _, s := range subs[1:] {
		c.step(1)
		r, fold, ok := firstCharSpec(s)
		if !ok || c.charKey(r, fold) != key0 {
			return false
		}
	}
	prefix := []prefixChar{{r: r0, fold: fold0}}
	keys := []altCharKey{key0}
	limit := sourcePage
	for _, s := range subs {
		c.step(1)
		if s.op == opChar {
			limit = 1
			break
		}
	}
	if limit > 1 {
		idx := 0
		c.visitLeadingChars(subs[0], func(r rune, fold bool) bool {
			if idx == 0 {
				idx++
				return true
			}
			if idx >= limit {
				return false
			}
			prefix = appendCharged(c.poller, prefix, prefixChar{
				r:    r,
				fold: fold,
			})
			keys = appendCharged(c.poller, keys, c.charKey(r, fold))
			idx++
			return true
		})
		common := len(prefix)
		for _, s := range subs[1:] {
			if common <= 1 {
				break
			}
			matched := 0
			c.visitLeadingChars(s, func(r rune, fold bool) bool {
				if matched >= common {
					return false
				}
				if matched > 0 && c.charKey(r, fold) != keys[matched] {
					return false
				}
				matched++
				return true
			})
			common = matched
		}
		prefix = prefix[:common]
		keys = keys[:common]
	}
	tails := poll.MakeSlice[*node](c.poller, len(subs))
	for i, s := range subs {
		c.step(1)
		tail, rem := c.stripLeadingChars(s, len(prefix))
		if rem != 0 {
			tail = &emptyNode
		}
		tails[i] = tail
	}
	c.emitPrefix(prefix, keys)
	c.compileAlt(tails, false, depth+1, true)
	return true
}

func (c *compiler) markBranchLeads(n *node, leads *[256]bool) bool {
	for {
		c.step(1)
		switch n.op {
		case opGroup, opCapture:
			n = n.subs[0]
		case opChar, opLit:
			r := n.r
			if n.op == opLit {
				r = n.set[0]
			}
			if n.flags&FlagIgnoreCase != 0 {
				for _, eq := range foldEquivalents(c.ver, r, c.unicode) {
					c.step(1)
					markLeads(leads, eq, eq, c.unicode)
				}
			} else {
				markLeads(leads, r, r, c.unicode)
			}
			return true
		case opClass:
			for j := 0; j < len(n.set); j += 2 {
				c.step(1)
				markLeads(leads, n.set[j], n.set[j+1], c.unicode)
			}
			return true
		default:
			f := c.first(n)
			if f.any || f.empty {
				return false
			}
			for j := 0; j < len(f.set); j += 2 {
				c.step(1)
				markLeads(leads, f.set[j], f.set[j+1], c.unicode)
			}
			return true
		}
	}
}

func (c *compiler) compileAltDispatch(subs []*node, depth int) bool {
	var buckets [256][]int
	maxRefs := len(subs) * 4
	activeSubs := 0
	totalRefs := 0
	for i, s := range subs {
		c.step(1)
		// Fast path for a single literal lead rune (no 256-byte scan).
		if r, fold, ok := firstCharSpec(s); ok && (!fold || len(foldEquivalents(c.ver, r, c.unicode)) <= 1) && (c.unicode || r < 0xD800 || r > 0xDFFF) {
			activeSubs++
			totalRefs++
			if totalRefs > maxRefs {
				return false
			}
			b := lead(r)
			buckets[b] = appendCharged(c.poller, buckets[b], i)
			continue
		}
		var leads [256]bool
		if !c.markBranchLeads(s, &leads) {
			return false
		}
		added := 0
		for b := range 256 {
			if leads[b] {
				added++
				totalRefs++
				if totalRefs > maxRefs {
					return false
				}
				buckets[b] = appendCharged(c.poller, buckets[b], i)
			}
		}
		if added > 0 {
			activeSubs++
		}
	}
	if activeSubs == 0 || totalRefs > activeSubs*4 {
		return false
	}
	type altBucket struct {
		hash  uint64
		idxs  []int
		bytes []byte
	}
	var unique []altBucket
	uniqueRefs := 0
	maxUniqueRefs := activeSubs * 2
	for b := range 256 {
		idxs := buckets[b]
		if len(idxs) == 0 {
			continue
		}
		h := uint64(14695981039346656037)
		for _, idx := range idxs {
			c.step(1)
			h ^= uint64(idx)
			h *= 1099511628211
		}
		matched := -1
		for ui := range unique {
			c.step(1)
			if unique[ui].hash == h && c.equalInts(unique[ui].idxs, idxs) {
				matched = ui
				break
			}
		}
		if matched >= 0 {
			unique[matched].bytes = append(unique[matched].bytes, byte(b))
			continue
		}
		uniqueRefs += len(idxs)
		if uniqueRefs > maxUniqueRefs {
			return false
		}
		unique = append(unique, altBucket{
			hash:  h,
			idxs:  idxs,
			bytes: []byte{byte(b)},
		})
	}
	if len(unique) <= 1 {
		return false
	}
	dupEst := 0
	if uniqueRefs > activeSubs {
		extraCtrl := max(0, (2*uniqueRefs-len(unique))-(2*activeSubs-2))
		dupEst = extraCtrl
		if dupEst > c.altDupBudget {
			return false
		}
		useCount := poll.MakeSlice[int](c.poller, len(subs))
		for _, u := range unique {
			c.step(1)
			for _, idx := range u.idxs {
				c.step(1)
				useCount[idx]++
			}
		}
		for i, count := range useCount {
			c.step(1)
			if count <= 1 {
				continue
			}
			cost := c.nodeInstCost(subs[i], false)
			dupEst += (count - 1) * cost
			if dupEst > c.altDupBudget {
				return false
			}
		}
	}
	savedInsts := len(c.prog.insts)
	if savedInsts >= maxDispatchInsts {
		return false
	}
	outermost := !c.dispatching
	savedStrs := len(c.prog.strs)
	savedRuns := len(c.prog.runs)
	savedRefs := len(c.prog.refs)
	savedAltTables := len(c.prog.altTables)
	savedNregs := c.prog.nregs
	savedInNoASCII := c.inNoASCII
	savedDupBudget := c.altDupBudget
	rollback := func() {
		poll.Clear(c.poller, c.prog.insts[savedInsts:])
		c.prog.insts = poll.ShrinkSlice(c.poller, c.prog.insts[:savedInsts], 128)
		poll.Clear(c.poller, c.prog.strs[savedStrs:])
		c.prog.strs = poll.ShrinkSlice(c.poller, c.prog.strs[:savedStrs], 256)
		poll.Clear(c.poller, c.prog.runs[savedRuns:])
		c.prog.runs = poll.ShrinkSlice(c.poller, c.prog.runs[:savedRuns], 128)
		poll.Clear(c.poller, c.prog.refs[savedRefs:])
		c.prog.refs = poll.ShrinkSlice(c.poller, c.prog.refs[:savedRefs], 128)
		c.prog.altTables = poll.ShrinkSlice(c.poller, c.prog.altTables[:savedAltTables], 4)
		c.prog.nregs = savedNregs
		c.inNoASCII = savedInNoASCII
		c.altDupBudget = savedDupBudget
		c.foldRuns = nil
		c.singleRefs = nil
		c.namedRefs = nil
		c.dispatching = false
		c.dispatchOverflow = false
		c.linearAlts = true
	}
	c.altDupBudget -= dupEst
	if outermost {
		c.dispatching = true
		c.dispatchStartPC = savedInsts
	}
	tableIdx := len(c.prog.altTables)
	var tbl [256]int32
	for b := range 256 {
		tbl[b] = -1
	}
	c.prog.altTables = appendCharged(c.poller, c.prog.altTables, tbl)
	c.emit(inst{
		op: iAlt,
		n:  int32(tableIdx),
	})
	var jumps []int
	var bucketSubs []*node
	for ui, u := range unique {
		c.step(1)
		target := int32(c.pc())
		for _, b := range u.bytes {
			c.step(1)
			c.prog.altTables[tableIdx][b] = target
		}
		bucketSubs = bucketSubs[:0]
		for _, idx := range u.idxs {
			c.step(1)
			bucketSubs = appendCharged(c.poller, bucketSubs, subs[idx])
		}
		c.compileAlt(bucketSubs, false, depth+1, false)
		if ui < len(unique)-1 {
			jumps = appendCharged(c.poller, jumps, c.emit(inst{op: iJmp}))
		}
		if c.dispatchOverflow {
			if !outermost {
				return true
			}
			rollback()
			return false
		}
	}
	for _, j := range jumps {
		c.step(1)
		c.prog.insts[j].x = int32(c.pc())
	}
	if outermost {
		c.dispatching = false
	}
	return true
}

func (c *compiler) nodeInstCost(n *node, back bool) int {
	const costCap = limits.MaxRegExpInsts + 1
	switch n.op {
	case opEmpty:
		return 0
	case opChar, opClass, opLineStart, opLineEnd, opBufferEnd, opWordB, opBackref:
		return 1
	case opLit:
		if n.flags&FlagIgnoreCase != 0 {
			// Account for both the instruction and the case-folding run.
			return min(costCap, 1+len(n.set)/32)
		}
		if back {
			// Lookbehind emits one iChar per rune.
			return min(costCap, len(n.set))
		}
		key := instCostKey{n: n, back: false}
		if cost, ok := c.instCost[key]; ok {
			return cost
		}
		chunks := (len(n.set)-1)/sourcePage + 1
		surrogates := 0
		for _, r := range n.set {
			c.step(1)
			if r >= 0xD800 && r <= 0xDFFF {
				surrogates++
			}
		}
		// Account for both instruction expansion (chunks and lone surrogates) and
		// copied literal bytes in prog.strs.
		cost := min(costCap, max(1+len(n.set)/32, chunks+2*surrogates))
		if c.instCost == nil {
			c.instCost = map[instCostKey]int{}
		}
		c.instCost[key] = cost
		return cost
	case opSeq, opAlt, opCapture, opGroup, opRepeat, opLook:
		key := instCostKey{n: n, back: back}
		if cost, ok := c.instCost[key]; ok {
			return cost
		}
		c.step(1)
		var cost int
		switch n.op {
		case opSeq:
			cost = 1
			for _, s := range n.subs {
				c.step(1)
				cost += c.nodeInstCost(s, back)
				if cost >= costCap {
					cost = costCap
					break
				}
			}
		case opAlt:
			cost = 1 + 2*max(0, len(n.subs)-1)
			for _, s := range n.subs {
				c.step(1)
				cost += c.nodeInstCost(s, back)
				if cost >= costCap {
					cost = costCap
					break
				}
			}
		case opCapture:
			cost = min(costCap, c.nodeInstCost(n.subs[0], back)+3)
		case opLook:
			cost = min(costCap, c.nodeInstCost(n.subs[0], n.behind)+3)
		case opGroup:
			cost = min(costCap, c.nodeInstCost(n.subs[0], back)+1)
		case opRepeat:
			cost = min(costCap, c.nodeInstCost(n.subs[0], back)+5)
		}
		if c.instCost == nil {
			c.instCost = map[instCostKey]int{}
		}
		c.instCost[key] = cost
		return cost
	}
	return 1
}

func (c *compiler) equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		c.step(1)
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (c *compiler) charCanMatchASCII(flags Flags, r rune) bool {
	if r < 0x80 {
		return true
	}
	if flags&FlagIgnoreCase == 0 {
		return false
	}
	for _, eq := range foldEquivalents(c.ver, r, c.unicode) {
		c.step(1)
		if eq < 0x80 {
			return true
		}
	}
	return false
}

func (c *compiler) canMatchASCII(n *node) bool {
	switch n.op {
	case opEmpty, opLineStart, opLineEnd, opBufferEnd, opWordB, opBackref:
		return true
	case opChar:
		return c.charCanMatchASCII(n.flags, n.r)
	case opLit:
		for _, r := range n.set {
			c.step(1)
			if !c.charCanMatchASCII(n.flags, r) {
				return false
			}
		}
		return true
	case opClass:
		return len(n.set) > 0 && n.set[0] < 0x80
	case opSeq, opAlt, opCapture, opGroup, opRepeat, opLook:
		if ok, found := c.asciiOK[n]; found {
			return ok
		}
		c.step(1)
		var ok bool
		switch n.op {
		case opSeq:
			ok = true
			for _, s := range n.subs {
				if !c.canMatchASCII(s) {
					ok = false
					break
				}
			}
		case opAlt:
			for _, s := range n.subs {
				c.step(1)
				if c.canMatchASCII(s) {
					ok = true
					break
				}
			}
		case opCapture, opGroup:
			ok = c.canMatchASCII(n.subs[0])
		case opRepeat:
			ok = n.min == 0 || c.canMatchASCII(n.subs[0])
		case opLook:
			ok = n.neg || c.canMatchASCII(n.subs[0])
		}
		if c.asciiOK == nil {
			c.asciiOK = map[*node]bool{}
		}
		c.asciiOK[n] = ok
		return ok
	}
	return true
}

// seq compiles a sequence forward, joining runs of literal characters into strings.
func (c *compiler) seq(subs []*node) {
	var run []rune
	for _, n := range subs {
		if c.dispatchOverflow {
			return
		}
		rs, ok := chars(n)
		if !ok || n.op == opLit && n.flags&FlagIgnoreCase != 0 {
			c.literalRun(run)
			run = run[:0]
			c.node(n, false)
			continue
		}
		for _, r := range rs {
			c.step(1)
			if len(run) == sourcePage {
				c.literalRun(run)
				run = run[:0]
			}
			if c.literal(n.flags, r) {
				run = appendCharged(c.poller, run, r)
				continue
			}
			c.literalRun(run)
			run = run[:0]
			c.emit(c.charInst(n, r, false))
		}
	}
	c.literalRun(run)
}

// literalRun compiles a run of literal characters (code units without the u flag).
// Lone surrogates cannot be compared as bytes, so they get instructions of their own.
func (c *compiler) literalRun(run []rune) {
	var b []byte
	nchars := 0
	var first rune
	flush := func() {
		switch nchars {
		case 0:
		case 1:
			c.emit(inst{op: iChar, n: int32(first)})
		default:
			idx := len(c.prog.strs)
			poll.BeforeAllocBytes(c.poller, int64(len(b)))
			//ekuma:bounded-wtf8 surrogate-pair-merged literal run via wtf8.AppendRune
			c.prog.strs = appendCharged(c.poller, c.prog.strs, wtf8.String(b))
			c.emit(inst{op: iStr, n: int32(idx)})
		}
		b = b[:0]
		nchars = 0
	}
	//ekuma:bounded-loop only called from seq with len(run) capped at sourcePage
	for k := 0; k < len(run); k++ {
		r := run[k]
		if !c.unicode && isHigh(r) && k+1 < len(run) && isLow(run[k+1]) {
			// Without the u flag, a surrogate pair of the pattern is two characters that
			// match the two code units of a supplementary character of the input.
			if nchars == 0 {
				first = r
			}
			b = wtf8.AppendRune(b, combine(r, run[k+1]))
			k++
			nchars += 2
			continue
		}
		if r >= 0xD800 && r <= 0xDFFF {
			flush()
			c.emit(inst{op: iChar, n: int32(r)})
			continue
		}
		if nchars == 0 {
			first = r
		}
		nchars++
		b = wtf8.AppendRune(b, r)
	}
	flush()
}

// singleChar reports whether n matches exactly one character and has no captures,
// and returns the instruction that matches it.
func (c *compiler) singleChar(n *node) (inst, bool) {
	c.step(1)
	switch n.op {
	case opChar:
		return c.charInst(n, n.r, false), true
	case opClass:
		return inst{op: iSet, cls: newClass(n.set)}, true
	case opGroup:
		return c.singleChar(n.subs[0])
	}
	return inst{}, false
}

func (c *compiler) repeat(n *node, back bool) {
	sub := n.subs[0]
	if n.max == 0 {
		return
	}
	if n.min == 1 && n.max == 1 {
		c.node(sub, back)
		return
	}
	if !back {
		if ch, ok := c.singleChar(sub); ok {
			i := inst{op: iStar, x: int32(n.min), y: int32(n.max), greedy: n.greedy}
			if ch.op == iChar {
				i.n = ch.n
			} else {
				i.cls = ch.cls
			}
			c.emit(i)
			return
		}
	}
	if lo, _ := c.width(sub); lo > 0 {
		// An iteration cannot match the empty string, so the loop needs neither a count nor the
		// check for an empty iteration. Each iteration starts where the one before ended.
		switch {
		case n.min == 0 && n.max == 1:
			// A single iteration leaves no captures of an earlier one to clear.
			split := c.emit(inst{op: iSplit})
			c.node(sub, back)
			c.choose(split, split+1, c.pc(), n.greedy)
			return
		case n.min <= 1 && n.max == unbounded && (n.cap == n.capEnd || sub.op == opCapture && n.capEnd-n.cap == 1):
			// The captures of an earlier iteration need no clearing either: there are none, or
			// the iteration is a group without groups inside, which each iteration sets again.
			if n.min == 0 {
				split := c.emit(inst{op: iSplit})
				c.node(sub, back)
				c.emit(inst{op: iJmp, x: int32(split)})
				c.choose(split, split+1, c.pc(), n.greedy)
				return
			}
			body := c.pc()
			c.node(sub, back)
			split := c.emit(inst{op: iSplit})
			c.choose(split, body, split+1, n.greedy)
			return
		}
	}
	r := int32(c.newReg())
	c.emit(inst{op: iRepStart, n: r})
	check := c.emit(inst{op: iRepCheck, n: r, y: int32(n.min), z: int32(n.max), greedy: n.greedy})
	c.emit(inst{op: iRepBody, n: r, y: int32(2 * n.cap), z: int32(2 * n.capEnd)})
	c.node(sub, back)
	c.emit(inst{op: iRepEnd, n: r, y: int32(n.min), x: int32(check)})
	c.prog.insts[check].x = int32(c.pc())
}

// choose makes the iSplit at pc try more, the next iteration of a loop, before less when greedy,
// and the other way round otherwise.
func (c *compiler) choose(pc, more, less int, greedy bool) {
	in := &c.prog.insts[pc]
	if greedy {
		in.x, in.y = int32(more), int32(less)
	} else {
		in.x, in.y = int32(less), int32(more)
	}
}

// Analysis of where a match can start.

// firstInfo is what the start of a node can match: the characters in set, or anything when
// any is set. empty is set when the node can match the empty string.
type firstInfo struct {
	set   charSet
	any   bool
	empty bool
}

func (c *compiler) first(n *node) firstInfo {
	switch n.op {
	case opEmpty, opLineStart, opLineEnd, opBufferEnd, opWordB:
		return firstInfo{empty: true}
	case opChar, opLit:
		r := n.r
		if n.op == opLit {
			r = n.set[0]
		}
		if n.flags&FlagIgnoreCase != 0 {
			return firstInfo{set: setOf(foldEquivalents(c.ver, r, c.unicode)...)}
		}
		return firstInfo{set: charSet{r, r}}
	case opClass:
		return firstInfo{set: n.set}
	case opSeq, opAlt, opCapture, opGroup, opRepeat:
		c.step(1)
		if f, ok := c.firsts[n]; ok {
			return f
		}
		var res firstInfo
		switch n.op {
		case opSeq:
			// The ranges are collected first and normalized incrementally when large.
			var acc firstInfo
			acc.empty = true
			var scratch []charRange
			compactAt := charSetCompactThreshold
			for _, s := range n.subs {
				c.step(1)
				f := c.first(s)
				if f.any {
					acc.any = true
					acc.set = nil
				} else if !acc.any && len(f.set) > 0 {
					c.step(len(f.set))
					acc.set = poll.AppendSlice(c.poller, acc.set, f.set...)
					if len(acc.set) >= compactAt {
						acc.set = acc.set.normalizeInto(c.poller, &scratch)
						compactAt = max(charSetCompactThreshold, len(acc.set)*2)
					}
				}
				if !f.empty {
					acc.empty = false
					break
				}
			}
			if !acc.any && len(acc.set) > 0 {
				c.step(len(acc.set))
				acc.set = acc.set.normalizeInto(c.poller, &scratch)
			}
			res = acc
		case opAlt:
			var acc firstInfo
			var scratch []charRange
			compactAt := charSetCompactThreshold
			for _, s := range n.subs {
				c.step(1)
				f := c.first(s)
				if f.any {
					acc.any = true
					acc.set = nil
				} else if !acc.any && len(f.set) > 0 {
					c.step(len(f.set))
					acc.set = poll.AppendSlice(c.poller, acc.set, f.set...)
					if len(acc.set) >= compactAt {
						acc.set = acc.set.normalizeInto(c.poller, &scratch)
						compactAt = max(charSetCompactThreshold, len(acc.set)*2)
					}
				}
				acc.empty = acc.empty || f.empty
				if acc.any && acc.empty {
					break
				}
			}
			if !acc.any && len(acc.set) > 0 {
				c.step(len(acc.set))
				acc.set = acc.set.normalizeInto(c.poller, &scratch)
			}
			res = acc
		case opCapture, opGroup:
			res = c.first(n.subs[0])
		case opRepeat:
			if n.max == 0 {
				res = firstInfo{empty: true}
			} else {
				res = c.first(n.subs[0])
				if n.min == 0 {
					res.empty = true
				}
			}
		}
		if c.firsts == nil {
			c.firsts = poll.MakeMap[*node, firstInfo](c.poller, 1)
		}
		poll.BeforeAllocFor[struct {
			k *node
			v firstInfo
		}](c.poller, 1)
		c.firsts[n] = res
		return res
	}
	// Lookarounds and backreferences.
	return firstInfo{any: true, empty: true}
}

// anchoredAtStart reports whether every match of n must start at the beginning of the input.
func (c *compiler) anchoredAtStart(n *node) bool {
	c.step(1)
	switch n.op {
	case opLineStart:
		return n.flags&FlagMultiline == 0
	case opSeq:
		return len(n.subs) > 0 && c.anchoredAtStart(n.subs[0])
	case opAlt:
		for _, s := range n.subs {
			if !c.anchoredAtStart(s) {
				return false
			}
		}
		return true
	case opCapture, opGroup:
		return c.anchoredAtStart(n.subs[0])
	case opLook:
		return !n.neg && !n.behind && c.anchoredAtStart(n.subs[0])
	}
	return false
}

func (c *compiler) analyze(root *node) {
	c.prog.anchored = c.anchoredAtStart(root)
	if f := c.first(root); !f.any && !f.empty {
		t := new([256]bool)
		set := f.set
		for i := 0; i < len(set); i += 2 {
			c.step(1)
			lo, hi := set[i], set[i+1]
			markLeads(t, lo, hi, c.unicode)
		}
		c.prog.first = t
		var cnt int
		var bs [4]byte
		lo, hi := 128, -1
		for b := range 128 {
			if t[b] {
				if cnt < 4 {
					bs[cnt] = byte(b)
				}
				if lo == 128 {
					lo = b
				}
				hi = b
				cnt++
			}
		}
		switch {
		case cnt <= 2:
			c.prog.firstASCIICount = uint8(cnt)
			c.prog.firstB0, c.prog.firstB1 = bs[0], bs[1]
		case hi-lo+1 == cnt:
			c.prog.firstASCIICount = firstASCIIRange
			c.prog.firstB0, c.prog.firstB1 = byte(lo), byte(hi)
		case cnt <= 4:
			c.prog.firstASCIICount = uint8(cnt)
			c.prog.firstB0, c.prog.firstB1, c.prog.firstB2, c.prog.firstB3 = bs[0], bs[1], bs[2], bs[3]
		default:
			c.prog.firstASCIICount = firstASCIIMany
		}
		// A literal prefix.
		if i := c.prog.insts[1]; i.op == iStr {
			c.prog.prefix = c.prog.strs[i.n]
		}
	}
	c.analyzeNeed(root)
	if c.prog.need != "" && c.prog.needMax == 0 {
		// Every match starts with the literal.
		if len(c.prog.need) > len(c.prog.prefix) {
			c.prog.prefix = c.prog.need
		}
		c.prog.need = ""
	}
	c.prog.prefixKey = c.rareByte(c.prog.prefix)
	c.prog.needKey = c.rareByte(c.prog.need)
	// A group in a repeat of no iterations has no instructions, so ncaps tells whether there are
	// any groups.
	if insts := c.prog.insts; c.prog.prefix != "" && len(insts) == 3 && c.prog.ncaps == 2 {
		switch i := insts[1]; i.op {
		case iStr:
			c.prog.whole = poll.EqualString(c.poller, c.prog.strs[i.n], c.prog.prefix)
		case iChar:
			//ekuma:bounded-wtf8 single code point from wtf8.AppendRune
			//ekuma:bounded-stdlib single rune is at most 4 bytes
			c.prog.whole = wtf8.String(wtf8.AppendRune(nil, rune(i.n))) == c.prog.prefix
		}
	}
	if !c.prog.whole {
		c.analyzeFoldPrefix(root)
	}
}

// Prefix and required-literal searches are optional filters. Bound their
// scratch space independently of the size of the expression.
const maxSearchLiteral = 1 << 20

// analyzeFoldPrefix extracts a leading ASCII case-insensitive literal when ignoreCase
// prevented exact literal prefix extraction.
func (c *compiler) analyzeFoldPrefix(root *node) {
	nodes := c.appendSeq(nil, root)
	var b []byte
	allConsumed := len(nodes) > 0
	hasKS := false
	for _, n := range nodes {
		c.step(1)
		rs, ok := chars(n)
		if !ok {
			allConsumed = false
			break
		}
		ignoreCase := n.flags&FlagIgnoreCase != 0
		for _, r := range rs {
			c.step(1)
			if r >= 0x80 || len(b) >= maxSearchLiteral {
				allConsumed = false
				goto done
			}
			isLetter := r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
			if isLetter {
				if !ignoreCase {
					allConsumed = false
					goto done
				}
				if r == 'k' || r == 'K' || r == 's' || r == 'S' {
					hasKS = true
				}
				b = appendCharged(c.poller, b, byte(r|0x20))
			} else {
				b = appendCharged(c.poller, b, byte(r))
			}
		}
	}
done:
	if len(b) <= len(c.prog.prefix) {
		return
	}
	poll.BeforeAllocBytes(c.poller, int64(len(b)))
	//ekuma:bounded-wtf8 ASCII case-folded literal bytes
	c.prog.foldPrefix = wtf8.String(b)
	c.prog.foldPrefixKey = c.rareByte(c.prog.foldPrefix)
	c.prog.foldNonASCII = !c.unicode || !hasKS
	if allConsumed && c.prog.ncaps == 2 {
		c.prog.foldWhole = true
	}
}

// rareByte returns the offset of the byte of lit that is the least frequent in text, the first
// one of them on a tie, or 0 for an empty lit.
func (c *compiler) rareByte(lit wtf8.String) int {
	k := 0
	for i := 1; i < len(lit); i++ {
		c.step(1)
		if byteRarity[lit[i]] > byteRarity[lit[k]] {
			k = i
		}
	}
	return k
}

// byteRarity ranks the bytes by how rarely they occur in text, markup and code: a byte ranks
// above the bytes that are more frequent.
var byteRarity = func() [256]uint8 {
	// The ASCII characters from the most frequent on. The others are rarer than all of them.
	const common = " etaoinsrhldcu\"m=/.,<>pfg-wy:b_\\v0k1'2;()\n\t&%#?x3456789jqzETAOINSRHLDCUMPFGWYBVKXJQZ[]{}+*!@$^`|~\r"
	var r [256]uint8
	for b := range r {
		switch {
		case b >= 0xC0:
			// Lead bytes of non-ASCII characters: a text in one script repeats a few of them.
			r[b] = uint8(len(common))
		case b >= 0x80:
			r[b] = uint8(len(common) + 1)
		default:
			r[b] = uint8(len(common) + 2)
		}
	}
	for i := range len(common) {
		r[common[i]] = uint8(i)
	}
	return r
}()

// analyzeNeed finds the longest literal that every match contains in its top-level sequence.
func (c *compiler) analyzeNeed(root *node) {
	nodes := c.appendSeq(nil, root)
	// lo and hi are the bounds of the offset of the current character from the start of a
	// match, and runLo and runHi those of the start of the literal b.
	var lo, hi, runLo, runHi int
	var b []byte
	end := func() {
		if len(b) > len(c.prog.need) {
			poll.BeforeAllocBytes(c.poller, int64(len(b)))
			//ekuma:bounded-wtf8 non-surrogate scalar run encoded via wtf8.AppendRune
			c.prog.need, c.prog.needMin, c.prog.needMax = wtf8.String(b), runLo, runHi
		}
		b = b[:0]
	}
	for _, n := range nodes {
		c.step(1)
		rs, ok := chars(n)
		if !ok {
			end()
			l, h := c.width(n)
			lo, hi = addMin(lo, l), addMax(hi, h)
			continue
		}
		for _, r := range rs {
			c.step(1)
			// A lone surrogate cannot be found as bytes, since it can be half of a pair.
			if len(b) >= maxSearchLiteral || !c.literal(n.flags, r) || r >= 0xD800 && r <= 0xDFFF {
				end()
			} else {
				if len(b) == 0 {
					runLo, runHi = lo, hi
				}
				if cap(b)-len(b) < 4 {
					poll.BeforeAllocFor[byte](c.poller, max(len(b)+4, cap(b)*2))
				}
				b = wtf8.AppendRune(b, r)
			}
			lo, hi = addMin(lo, 1), addMax(hi, 1)
		}
	}
	end()
}

// appendSeq appends the nodes that every match of n matches one after another.
func (c *compiler) appendSeq(nodes []*node, n *node) []*node {
	c.step(1)
	switch n.op {
	case opSeq:
		for _, s := range n.subs {
			nodes = c.appendSeq(nodes, s)
		}
		return nodes
	case opCapture, opGroup:
		return c.appendSeq(nodes, n.subs[0])
	}
	return appendCharged(c.poller, nodes, n)
}

// widthLimit bounds the widths that width computes. A lower bound beyond it is clamped to it,
// and an upper bound beyond it is unbounded.
const widthLimit = 1 << 16

// width returns the least and the greatest number of characters that a match of n spans.
// The greatest is unbounded when there is no upper bound.
func (c *compiler) width(n *node) (lo, hi int) {
	switch n.op {
	case opChar, opClass:
		return 1, 1
	case opLit:
		return mulMin(1, len(n.set)), mulMax(1, len(n.set))
	case opBackref:
		return 0, unbounded
	case opSeq, opAlt, opCapture, opGroup, opRepeat:
		if w, ok := c.widths[n]; ok {
			return w[0], w[1]
		}
		c.step(1)
		switch n.op {
		case opSeq:
			for _, s := range n.subs {
				c.step(1)
				l, h := c.width(s)
				lo, hi = addMin(lo, l), addMax(hi, h)
			}
		case opAlt:
			for i, s := range n.subs {
				c.step(1)
				l, h := c.width(s)
				if i == 0 {
					lo, hi = l, h
					continue
				}
				lo = min(lo, l)
				if hi != unbounded && (h == unbounded || h > hi) {
					hi = h
				}
			}
		case opCapture, opGroup:
			lo, hi = c.width(n.subs[0])
		case opRepeat:
			if n.max != 0 {
				l, h := c.width(n.subs[0])
				lo, hi = mulMin(l, n.min), mulMax(h, n.max)
			}
		}
		if c.widths == nil {
			c.widths = map[*node][2]int{}
		}
		c.widths[n] = [2]int{lo, hi}
		return lo, hi
	}
	// Empty nodes, assertions and lookarounds.
	return 0, 0
}

func addMin(a, b int) int {
	return min(a+b, widthLimit)
}

func addMax(a, b int) int {
	if a == unbounded || b == unbounded || a+b > widthLimit {
		return unbounded
	}
	return a + b
}

func mulMin(a, n int) int {
	if a != 0 && n > widthLimit/a {
		return widthLimit
	}
	return a * n
}

func mulMax(a, n int) int {
	if a == 0 {
		return 0
	}
	if a == unbounded || n == unbounded || n > widthLimit/a {
		return unbounded
	}
	return a * n
}

// markLeads marks the bytes that a position holding a character from lo to hi can start with.
func markLeads(t *[256]bool, lo, hi rune, unicodeMode bool) {
	segs := [][2]rune{{0, 0x7F}, {0x80, 0x7FF}, {0x800, 0xFFFF}, {0x10000, maxRune}}
	//ekuma:bounded-loop iterates 4 fixed UTF-8 byte-length segments and byte range lead(a)..lead(b) (<= 256)
	for _, sg := range segs {
		a, b := max(lo, sg[0]), min(hi, sg[1])
		if a > b {
			continue
		}
		//ekuma:bounded-loop iterates 4 fixed UTF-8 byte-length segments and byte range lead(a)..lead(b) (<= 256)
		for x := lead(a); x <= lead(b); x++ {
			t[x] = true
		}
	}
	if !unicodeMode {
		// A surrogate pair is two code units: the high one is at the lead byte of the
		// pair, and the low one at its third byte.
		if lo <= 0xDBFF && hi >= 0xD800 {
			for x := 0xF0; x <= 0xF4; x++ {
				t[x] = true
			}
		}
		if lo <= 0xDFFF && hi >= 0xDC00 {
			for x := 0x80; x <= 0xBF; x++ {
				t[x] = true
			}
		}
	}
}

func lead(r rune) byte {
	switch {
	case r < 0x80:
		return byte(r)
	case r < 0x800:
		return byte(0xC0 | r>>6)
	case r < 0x10000:
		return byte(0xE0 | r>>12)
	}
	return byte(0xF0 | r>>18)
}
