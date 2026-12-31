// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

import (
	"cmp"
	"math"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

type nodeOp uint8

const (
	opEmpty     nodeOp = iota
	opChar             // r
	opLit              // the characters of set one after another, not ranges, at least two
	opClass            // set
	opSeq              // subs
	opAlt              // subs
	opCapture          // capture index cap, subs[0]
	opGroup            // subs[0], with the flags of the node (a modifier group or a plain group)
	opRepeat           // subs[0] repeated from min to max (-1 is unbounded), captures from cap to capEnd
	opLineStart        // ^
	opLineEnd          // $
	opBufferEnd        // \Z
	opWordB            // \b, or \B when neg
	opLook             // subs[0] as a lookaround: behind, neg
	opBackref          // refs
)

// node is a node of the parsed pattern. flags are the flags that apply to the node,
// after the modifiers of the enclosing groups.
type node struct {
	op      nodeOp
	flags   Flags
	ver     unicodeversion.Version
	neg     bool
	behind  bool
	greedy  bool
	r       rune
	set     charSet
	origCap int
	subs    []*node
	min     int
	max     int
	cap     int
	capEnd  int
	refs    []int
	name    wtf8.String
	nameID  int
}

// unbounded is the max of a quantifier without an upper bound.
const unbounded = -1

// countLimit is the largest clamped lower bound of a quantifier. Larger lower bounds are clamped
// to it, while bounded upper bounds preserve their optional span (hi - lo) up to maxRepeatSpan.
// Both exceed limits.MaxStringLength and satisfy countLimit + maxRepeatSpan == math.MaxInt32.
const (
	countLimit    = 1 << 30
	maxRepeatSpan = (1 << 30) - 1
)

type tree struct {
	root              *node
	groupCount        int
	insts             int
	groupNames        []wtf8.String
	groupNameIDs      []int
	names             []wtf8.String
	namedGroupIDs     poll.StringMap[wtf8.String, int]
	namedGroupIndices [][]int
	hasDuplicateNames bool
}

// pathNode is a node in the parent-pointer tree of disjunction alternatives for named groups.
type pathNode struct {
	parent int32
	disj   int32
	alt    int32
	depth  int32
}

type parser struct {
	ascii  wtf8.String
	pages  [][]rune
	length int
	pos    int
	flags  Flags
	ver    unicodeversion.Version

	unicode     bool // u or v: the pattern is a sequence of code points
	unicodeSets bool // v
	named       bool // the NamedCaptureGroups parameter of the grammar
	hasNames    bool // at least one named capture group appeared in the prescan

	// validateOnly makes the parser check the pattern without building nodes or character sets.
	validateOnly bool

	groupCount    int // the total, from the prescan
	nextGroup     int
	groupNames    []wtf8.String // by group index, or nil before the first named group
	groupPathNode []int32       // by group index, index into pathNodes for named groups
	pathNodes     []pathNode
	curPath       int32
	disjCounter   int32
	namedRefs     []namedRef
	depth         int
	nodes         int
	insts         int
	behind        bool

	// spare is a node of a character that a literal took over, for the next character.
	spare *node

	poller poll.Poller
	pacer  poll.Pacer

	// derived holds the closures and complements of large sets by hash, for a pattern that
	// repeats a class.
	derived map[uint64]derivedSet

	err *syntaxError
}

// namedRef is a backreference by name. node is nil when the parser only validates.
type namedRef struct {
	name wtf8.String
	node *node
}

type syntaxPanic struct{}

func (p *parser) fail(msg string) {
	p.err = &syntaxError{msg: msg}
	panic(syntaxPanic{})
}

// parse parses the pattern source with the flags. poller, which may be nil,
// is called now and then during a long pattern.
func parse(poller poll.Poller, ver unicodeversion.Version, source wtf8.String, flags Flags) (*tree, error) {
	p := parser{
		ver:    ver,
		poller: poller,
	}
	p.init(source, flags)
	t, err := p.parsePattern()
	p.pacer.Flush(poller)
	return t, err
}

// validate reports the error that parse reports for the pattern source with the flags, if any.
// poller, which may be nil, is called now and then during a long pattern.
func validate(poller poll.Poller, ver unicodeversion.Version, source wtf8.String, flags Flags) error {
	p := parser{
		ver:          ver,
		validateOnly: true,
		poller:       poller,
	}
	p.init(source, flags)
	_, err := p.parsePattern()
	p.pacer.Flush(poller)
	return err
}

func (p *parser) init(source wtf8.String, flags Flags) {
	p.flags = flags
	p.unicode = flags&(FlagUnicode|FlagUnicodeSets) != 0
	p.unicodeSets = flags&FlagUnicodeSets != 0
	p.curPath = -1
	p.readSource(source)
	count, hasNames := p.prescan()
	p.groupCount = count
	p.hasNames = hasNames
	p.named = p.unicode || hasNames
}

// ASCII source can be indexed directly. Other patterns use fixed-size pages
// so decoding and allocation advance together even for a large pattern.
const sourcePage = 1 << 16

func appendCharged[T any](poller poll.Poller, s []T, v T) []T {
	if len(s) == cap(s) {
		poll.BeforeAllocFor[T](poller, max(1, cap(s)*2))
	}
	return append(s, v)
}

func (p *parser) readSource(source wtf8.String) {
	for i := 0; ; i += sourcePage {
		if i >= len(source) {
			p.ascii, p.length = source, len(source)
			return
		}
		if !wtf8.IsASCII(source[i:min(i+sourcePage, len(source))]) {
			break
		}
		p.step(min(sourcePage, len(source)-i))
	}
	add := func(r rune) {
		if p.length%sourcePage == 0 {
			p.pages = appendCharged(p.poller, p.pages, poll.MakeSliceCap[rune](p.poller, 0, min(sourcePage, len(source)-p.length)))
		}
		last := len(p.pages) - 1
		p.pages[last] = append(p.pages[last], r)
		p.length++
	}
	for i := 0; i < len(source); {
		p.step(1)
		r, size := wtf8.DecodeRune(source[i:])
		i += size
		if !p.unicode && r >= 0x10000 {
			r -= 0x10000
			add(0xD800 + r>>10)
			add(0xDC00 + r&0x3FF)
			continue
		}
		add(r)
	}
}

func (p *parser) at(i int) rune {
	if p.ascii != "" {
		return rune(p.ascii[i])
	}
	return p.pages[i/sourcePage][i%sourcePage]
}

// prescan counts the capturing groups and reports whether there is a group name.
func (p *parser) prescan() (int, bool) {
	n := 0
	named := false
	depth := 0
	for i := 0; i < p.length; i++ {
		p.step(1)
		switch p.at(i) {
		case '\\':
			i++
		case '[':
			if depth == 0 || p.unicodeSets {
				depth++
			}
		case ']':
			if depth > 0 {
				depth--
			}
		case '(':
			if depth > 0 {
				continue
			}
			if i+1 < p.length && p.at(i+1) == '?' {
				if i+2 < p.length && p.at(i+2) == '<' && i+3 < p.length && p.at(i+3) != '=' && p.at(i+3) != '!' {
					n++
					named = true
				}
				continue
			}
			n++
		}
	}
	return n, named
}

// step counts n steps of the parser, and checks the poller periodically.
func (p *parser) step(n int) {
	p.pacer.Steps(p.poller, n)
}

func (p *parser) poll() {
	if p.poller != nil {
		p.poller.Poll()
	}
}

func (p *parser) eof() bool {
	return p.pos >= p.length
}

func (p *parser) peek() rune {
	if p.pos < p.length {
		return p.at(p.pos)
	}
	return -1
}

func (p *parser) peekAt(i int) rune {
	if p.pos+i < p.length {
		return p.at(p.pos + i)
	}
	return -1
}

func (p *parser) lookingAt(s string) bool {
	i := 0
	//ekuma:bounded-loop only called with 2-byte operators (&& and --)
	for _, c := range s {
		if p.peekAt(i) != c {
			return false
		}
		i++
	}
	return true
}

// parsePattern parses the whole pattern. The tree is nil when the parser only validates.
func (p *parser) parsePattern() (t *tree, err error) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(syntaxPanic); !ok {
				panic(r)
			}
			t, err = nil, p.err
		}
	}()
	p.charge(0, 3)
	root := p.parseDisjunction()
	if !p.eof() {
		if p.peek() == ')' {
			p.fail("unmatched ')'")
		}
		p.fail("unexpected character")
	}
	// Resolve the named backreferences.
	var byName poll.StringMap[wtf8.String, int]
	var names []wtf8.String
	var byID [][]int
	var groupNameIDs []int
	if p.groupNames != nil {
		if !p.validateOnly {
			groupNameIDs = poll.MakeSlice[int](p.poller, p.groupCount+1)
			for i := range groupNameIDs {
				p.step(1)
				groupNameIDs[i] = -1
			}
		}
		for i, n := range p.groupNames {
			p.step(1)
			if n == "" {
				continue
			}
			id, ok := byName.Get(p.poller, &p.pacer, n)
			if !ok {
				id = len(names)
				names = appendCharged(p.poller, names, n)
				byID = appendCharged(p.poller, byID, nil)
				byName.Set(p.poller, &p.pacer, n, id)
			}
			byID[id] = appendCharged(p.poller, byID[id], i)
			if groupNameIDs != nil {
				groupNameIDs[i] = id
			}
		}
	}
	for _, r := range p.namedRefs {
		p.step(1)
		id, ok := byName.Get(p.poller, &p.pacer, r.name)
		if !ok {
			p.fail("invalid named capture referenced")
		}
		if r.node != nil {
			r.node.refs = byID[id]
			r.node.nameID = id
		}
	}
	// Group indices are in preorder of the parse tree, so two occurrences of a name can both
	// participate if and only if two adjacent occurrences in list can both participate.
	hasDuplicateNames := false
	for _, list := range byID {
		p.step(1)
		if len(list) < 2 {
			continue
		}
		hasDuplicateNames = true
		for i := 1; i < len(list); i++ {
			p.step(1)
			if p.mightBothParticipate(p.groupPathNode[list[i-1]], p.groupPathNode[list[i]]) {
				p.fail("duplicate capture group name")
			}
		}
	}
	if p.validateOnly {
		return nil, nil
	}
	groupNames := p.groupNames
	if len(groupNames) < p.groupCount+1 {
		padded := poll.MakeSlice[wtf8.String](p.poller, p.groupCount+1)
		poll.Copy(p.poller, padded, groupNames)
		groupNames = padded
	}
	return &tree{
		root:              root,
		groupCount:        p.groupCount,
		insts:             p.insts,
		groupNames:        groupNames,
		groupNameIDs:      groupNameIDs,
		names:             names,
		namedGroupIDs:     byName,
		namedGroupIndices: byID,
		hasDuplicateNames: hasDuplicateNames,
	}, nil
}

// nameGroup records the name of the capturing group idx and its path node.
func (p *parser) nameGroup(idx int, name wtf8.String) {
	if len(p.groupNames) <= idx {
		need := idx + 1
		if cap(p.groupNames) < need {
			newCap := max(need, cap(p.groupNames)*2, 8)
			names := poll.MakeSliceCap[wtf8.String](p.poller, need, newCap)
			poll.Copy(p.poller, names, p.groupNames)
			p.groupNames = names
			paths := poll.MakeSliceCap[int32](p.poller, need, newCap)
			poll.Copy(p.poller, paths, p.groupPathNode)
			p.groupPathNode = paths
		} else {
			p.groupNames = p.groupNames[:need]
			p.groupPathNode = p.groupPathNode[:need]
		}
	}
	p.groupNames[idx] = name
	p.groupPathNode[idx] = p.curPath
}

// mightBothParticipate reports whether the groups at path nodes a and b are not in different
// alternatives of one disjunction.
func (p *parser) mightBothParticipate(a, b int32) bool {
	if a == b || a < 0 || b < 0 {
		return true
	}
	na, nb := p.pathNodes[a], p.pathNodes[b]
	for na.depth > nb.depth {
		p.step(1)
		a = na.parent
		if a == b || a < 0 {
			return true
		}
		na = p.pathNodes[a]
	}
	for nb.depth > na.depth {
		p.step(1)
		b = nb.parent
		if a == b || b < 0 {
			return true
		}
		nb = p.pathNodes[b]
	}
	for a != b {
		p.step(1)
		if na.disj == nb.disj {
			return false
		}
		a = na.parent
		b = nb.parent
		if a < 0 || b < 0 {
			return true
		}
		na = p.pathNodes[a]
		nb = p.pathNodes[b]
	}
	return true
}

func (p *parser) charge(nodes, insts int) {
	if nodes > limits.MaxRegExpNodes-p.nodes || insts > limits.MaxRegExpInsts-p.insts {
		p.fail("regular expression is too large")
	}
	p.nodes += nodes
	p.insts += insts
}

func (p *parser) newNode(op nodeOp) *node {
	poll.BeforeAllocFor[node](p.poller, 1)
	return &node{
		op:    op,
		flags: p.flags,
	}
}

// enter counts a level of nesting, which leave ends.
func (p *parser) enter() {
	p.depth++
	if p.depth > limits.MaxRegExpDepth {
		p.fail("regular expression is nested too deeply")
	}
}

func (p *parser) leave() {
	p.depth--
}

func (p *parser) parseDisjunction() *node {
	p.enter()
	defer p.leave()
	var parent int32
	var disj int32
	if p.hasNames {
		parent = p.curPath
		disj = p.disjCounter
		p.disjCounter++
	}
	var alts []*node
	for i := 0; ; i++ {
		p.step(1)
		if p.hasNames {
			p.curPath = int32(len(p.pathNodes))
			var depth int32
			if parent >= 0 {
				depth = p.pathNodes[parent].depth + 1
			}
			p.pathNodes = appendCharged(p.poller, p.pathNodes, pathNode{
				parent: parent,
				disj:   disj,
				alt:    int32(i),
				depth:  depth,
			})
		}
		alt := p.parseAlternative()
		if !p.validateOnly {
			alts = appendCharged(p.poller, alts, alt)
		}
		if p.peek() != '|' {
			break
		}
		if i == 0 {
			p.charge(1, 2)
		} else {
			p.charge(0, 2)
		}
		p.pos++
	}
	if p.hasNames {
		p.curPath = parent
	}
	if p.validateOnly {
		return nil
	}
	if len(alts) == 1 {
		return alts[0]
	}
	n := p.newNode(opAlt)
	n.subs = alts
	return n
}

func (p *parser) parseAlternative() *node {
	var terms []*node
	var termCount int
	var litLen int
	shrinkLastLit := func() {
		if !p.validateOnly && len(terms) > 0 {
			if last := terms[len(terms)-1]; last.op == opLit && limits.ShouldDetach(len(last.set)*4, cap(last.set)*4) {
				dst := poll.MakeSlice[rune](p.poller, len(last.set))
				poll.Copy(p.poller, dst, last.set)
				last.set = dst
			}
		}
	}
	for !p.eof() && p.peek() != '|' && p.peek() != ')' {
		p.step(1)
		term, ch, isChar := p.parseTerm()
		if isChar {
			if litLen > 0 && litLen < sourcePage {
				if !p.fold() {
					if p.behind {
						p.charge(0, 1)
					} else if ch >= 0xD800 && ch <= 0xDFFF {
						p.charge(0, 2)
					}
				}
				litLen++
				if !p.validateOnly {
					last := terms[len(terms)-1]
					if last.op == opChar {
						last.op = opLit
						last.set = charSet{last.r, term.r}
					} else {
						if len(last.set) == 4096 && p.length-p.pos >= sourcePage {
							poll.BeforeAllocFor[rune](p.poller, sourcePage)
							//ekuma:bounded-stdlib grows alternative slice proportionally to parsed pattern tokens
							last.set = slices.Grow(last.set, sourcePage-len(last.set))
						}
						last.set = appendCharged(p.poller, last.set, term.r)
					}
					p.spare = term
				}
				continue
			}
			insts := 1
			if !p.behind && !p.fold() && ch >= 0xD800 && ch <= 0xDFFF {
				insts = 2
			}
			p.charge(1, insts)
			litLen = 1
		} else {
			if litLen > 0 {
				shrinkLastLit()
			}
			litLen = 0
		}
		termCount++
		if termCount == 2 {
			p.charge(1, 0)
		}
		if !p.validateOnly {
			terms = appendCharged(p.poller, terms, term)
		}
	}
	if litLen > 0 {
		shrinkLastLit()
	}
	if termCount == 0 {
		p.charge(1, 0)
	}
	if p.validateOnly {
		return nil
	}
	switch len(terms) {
	case 0:
		return p.newNode(opEmpty)
	case 1:
		return terms[0]
	}
	n := p.newNode(opSeq)
	n.subs = terms
	return n
}

func (p *parser) parseTerm() (*node, rune, bool) {
	c := p.peek()
	var atom *node
	var ch rune
	var isChar bool
	quantifiable := true
	groups := p.nextGroup
	switch c {
	case '^':
		p.pos++
		p.charge(1, 1)
		if p.validateOnly {
			return nil, 0, false
		}
		return p.newNode(opLineStart), 0, false
	case '$':
		p.pos++
		p.charge(1, 1)
		if p.validateOnly {
			return nil, 0, false
		}
		return p.newNode(opLineEnd), 0, false
	case '\\':
		switch e := p.peekAt(1); e {
		case 'b', 'B':
			p.pos += 2
			p.charge(1, 1)
			if p.validateOnly {
				return nil, 0, false
			}
			n := p.newNode(opWordB)
			n.neg = e == 'B'
			return n, 0, false
		case 'A', 'z', 'Z':
			if p.unicode {
				p.pos += 2
				p.charge(1, 1)
				if p.validateOnly {
					return nil, 0, false
				}
				switch e {
				case 'A':
					n := p.newNode(opLineStart)
					n.flags &^= FlagMultiline
					return n, 0, false
				case 'z':
					n := p.newNode(opLineEnd)
					n.flags &^= FlagMultiline
					return n, 0, false
				default:
					return p.newNode(opBufferEnd), 0, false
				}
			}
		}
		atom, ch, isChar = p.parseAtomEscape()
	case '(':
		atom, quantifiable = p.parseGroup()
	case '.':
		p.pos++
		p.charge(1, 1)
		atom = p.dotNode()
	case '[':
		atom = p.parseClass()
	case '*', '+', '?':
		p.fail("nothing to repeat")
	case '{':
		if p.unicode {
			p.fail("nothing to repeat")
		}
		if _, _, _, _, ok := p.braceQuantifier(p.pos); ok {
			p.fail("nothing to repeat")
		}
		p.pos++
		atom, ch, isChar = p.charNode(c), c, true
	case '}', ']':
		if p.unicode {
			p.fail("lone quantifier brackets")
		}
		p.pos++
		atom, ch, isChar = p.charNode(c), c, true
	default:
		p.pos++
		atom, ch, isChar = p.charNode(c), c, true
	}
	return p.parseQuantifier(atom, ch, isChar, quantifiable, groups)
}

func (p *parser) top() rune {
	if p.unicode {
		return maxRune
	}
	return 0xFFFF
}

// derivedSetMinLen is the length from which a derived set is kept for the rest of the pattern.
const derivedSetMinLen = 64

// derivedSet is the closure or the complement out of in. Neither is modified.
type derivedSet struct {
	complement bool
	in         charSet
	out        charSet
}

// foldClosure returns the normalized set s closed over case equivalence. The result may be
// shared.
func (p *parser) foldClosure(s charSet) charSet {
	p.step(len(s) + 1)
	if len(s) == 0 || s[len(s)-1] < 0x80 {
		return foldClosure(p.poller, p.ver, s, p.unicode)
	}
	return p.derive(s, false)
}

// complement returns the characters of the pattern's mode that are not in the normalized set s.
// The result may be shared.
func (p *parser) complement(s charSet) charSet {
	p.step(len(s) + 1)
	if len(s) < derivedSetMinLen {
		return s.complement(p.top(), p.poller)
	}
	return p.derive(s, true)
}

func (p *parser) derive(s charSet, complement bool) charSet {
	h := uint64(14695981039346656037)
	if complement {
		h++
	}
	for _, r := range s {
		p.step(1)
		h ^= uint64(r)
		h *= 1099511628211
	}
	if d, ok := p.derived[h]; ok && d.complement == complement && p.equalSets(d.in, s) {
		return d.out
	}
	var out charSet
	if complement {
		out = s.complement(p.top(), p.poller)
	} else {
		p.step(len(folds(p.ver, p.unicode).classOf))
		out = foldClosure(p.poller, p.ver, s, p.unicode)
	}
	// Another reference must not grow into the storage of out.
	out = slices.Clip(out)
	if p.derived == nil {
		p.derived = map[uint64]derivedSet{}
	}
	p.derived[h] = derivedSet{
		complement: complement,
		in:         s,
		out:        out,
	}
	return out
}

func (p *parser) equalSets(a, b charSet) bool {
	if len(a) != len(b) {
		return false
	}
	for i, r := range a {
		p.step(1)
		if r != b[i] {
			return false
		}
	}
	return true
}

// dotNode returns the node of '.', or nil when the parser only validates.
func (p *parser) dotNode() *node {
	if p.validateOnly {
		return nil
	}
	if p.flags&FlagDotAll != 0 {
		return p.classNode(charSet{0, p.top()})
	}
	return p.classNode(lineTerminators.complement(p.top(), poll.Bounded))
}

// charNode returns the node of c, or nil when the parser only validates.
func (p *parser) charNode(c rune) *node {
	if p.validateOnly {
		return nil
	}
	n := p.spare
	if n == nil {
		n = p.newNode(opChar)
	} else {
		p.spare = nil
		*n = node{op: opChar, flags: p.flags}
	}
	n.r = c
	return n
}

// braceQuantifier parses {n}, {n,} or {n,m} at i and returns the bounds and the position after it.
// ordered reports whether the upper bound, if any, is at least the lower bound before clamping.
func (p *parser) braceQuantifier(i int) (lo, hi, end int, ordered, ok bool) {
	if i >= p.length || p.at(i) != '{' {
		return 0, 0, 0, false, false
	}
	i++
	loStart := i
	lo, i, ok = p.decimal(i)
	if !ok {
		return 0, 0, 0, false, false
	}
	loEnd := i
	hi = lo
	ordered = true
	hasHi := false
	hiStart, hiEnd := 0, 0
	if i < p.length && p.at(i) == ',' {
		i++
		hi = unbounded
		if i < p.length && p.at(i) >= '0' && p.at(i) <= '9' {
			hasHi = true
			hiStart = i
			hi, i, _ = p.decimal(i)
			hiEnd = i
			ordered = p.compareDigits(hiStart, hiEnd, loStart, loEnd) >= 0
		}
	}
	if i >= p.length || p.at(i) != '}' {
		return 0, 0, 0, false, false
	}
	if hasHi && ordered && (lo == countLimit || hi == countLimit) {
		span := p.diffDigits(hiStart, hiEnd, loStart, loEnd, maxRepeatSpan+1)
		if span > maxRepeatSpan {
			hi = unbounded
		} else {
			hi = lo + span
		}
	}
	return lo, hi, i + 1, ordered, true
}

// compareDigits compares the numbers that the decimal digits a and b denote, and returns -1, 0
// or +1.
func (p *parser) compareDigits(a, endA, b, endB int) int {
	for a < endA && p.at(a) == '0' {
		p.step(1)
		a++
	}
	for b < endB && p.at(b) == '0' {
		p.step(1)
		b++
	}
	if n := cmp.Compare(endA-a, endB-b); n != 0 {
		return n
	}
	for a < endA {
		p.step(1)
		if n := cmp.Compare(p.at(a), p.at(b)); n != 0 {
			return n
		}
		a++
		b++
	}
	return 0
}

// diffDigits computes (hi - lo) for decimal digit spans with hi >= lo, clamped to limit.
func (p *parser) diffDigits(hiStart, hiEnd, loStart, loEnd, limit int) int {
	for hiStart < hiEnd && p.at(hiStart) == '0' {
		p.step(1)
		hiStart++
	}
	for loStart < loEnd && p.at(loStart) == '0' {
		p.step(1)
		loStart++
	}
	var diff int64
	var place int64 = 1
	borrow := 0
	i := hiEnd - 1
	j := loEnd - 1
	for i >= hiStart {
		p.step(1)
		dh := int(p.at(i) - '0')
		dl := 0
		if j >= loStart {
			dl = int(p.at(j) - '0')
			j--
		}
		d := dh - dl - borrow
		if d < 0 {
			d += 10
			borrow = 1
		} else {
			borrow = 0
		}
		if d != 0 {
			if place > int64(limit) || diff+int64(d)*place > int64(limit) {
				return limit
			}
			diff += int64(d) * place
		}
		if place <= int64(limit) {
			place *= 10
		}
		i--
	}
	//ekuma:bounded-narrow clamped to limit (<= countLimit) before converting to int
	return int(diff)
}

// decimal parses decimal digits at i, clamping the value to countLimit.
func (p *parser) decimal(i int) (int, int, bool) {
	start := i
	v := 0
	for i < p.length && p.at(i) >= '0' && p.at(i) <= '9' {
		p.step(1)
		//ekuma:bounded-narrow clamped to countLimit before converting to int
		v = int(min(int64(v)*10+int64(p.at(i)-'0'), countLimit))
		i++
	}
	return v, i, i > start
}

// parseQuantifier parses the quantifier of atom, if any. groups is the number of the capturing
// groups before atom.
func (p *parser) parseQuantifier(atom *node, ch rune, isChar, quantifiable bool, groups int) (*node, rune, bool) {
	lo, hi := 0, 0
	switch p.peek() {
	case '*':
		lo, hi = 0, unbounded
		p.pos++
	case '+':
		lo, hi = 1, unbounded
		p.pos++
	case '?':
		lo, hi = 0, 1
		p.pos++
	case '{':
		l, h, end, ordered, ok := p.braceQuantifier(p.pos)
		if !ok {
			if p.unicode {
				p.fail("incomplete quantifier")
			}
			return atom, ch, isChar
		}
		if !ordered {
			p.fail("numbers out of order in {} quantifier")
		}
		lo, hi = l, h
		p.pos = end
	default:
		return atom, ch, isChar
	}
	if !quantifiable {
		p.fail("nothing to repeat")
	}
	greedy := true
	if p.peek() == '?' {
		p.pos++
		greedy = false
	}
	if isChar {
		p.charge(1, 1)
	}
	p.charge(1, 4)
	if p.validateOnly {
		return nil, 0, false
	}
	n := p.newNode(opRepeat)
	n.min, n.max = lo, hi
	n.greedy = greedy
	n.subs = []*node{atom}
	// The groups of atom are numbered from groups+1 up to p.nextGroup.
	if p.nextGroup > groups {
		n.cap, n.capEnd = groups+1, p.nextGroup+1
	}
	return n, 0, false
}

func (p *parser) parseGroup() (*node, bool) {
	p.pos++ // (
	if p.peek() != '?' {
		p.charge(1, 2)
		p.nextGroup++
		idx := p.nextGroup
		sub := p.parseDisjunction()
		p.expect(')')
		return p.captureNode(idx, "", sub), true
	}
	p.pos++ // ?
	switch c := p.peek(); c {
	case ':':
		p.pos++
		sub := p.parseDisjunction()
		p.expect(')')
		return p.groupNode(sub), true
	case '=', '!':
		p.pos++
		savedBehind := p.behind
		p.behind = false
		sub := p.parseDisjunction()
		p.behind = savedBehind
		p.expect(')')
		// Annex B allows quantifying a lookahead without the u and v flags.
		return p.lookNode(sub, c == '!', false), !p.unicode
	case '<':
		if p.peekAt(1) == '=' || p.peekAt(1) == '!' {
			neg := p.peekAt(1) == '!'
			p.pos += 2
			savedBehind := p.behind
			p.behind = true
			sub := p.parseDisjunction()
			p.behind = savedBehind
			p.expect(')')
			return p.lookNode(sub, neg, true), false
		}
		p.pos++
		name := p.parseGroupName()
		p.charge(1, 2)
		p.nextGroup++
		idx := p.nextGroup
		p.nameGroup(idx, name)
		sub := p.parseDisjunction()
		p.expect(')')
		return p.captureNode(idx, name, sub), true
	default:
		return p.parseModifiers(), true
	}
}

// captureNode returns the node of the capturing group idx over sub, or nil when the parser only
// validates.
func (p *parser) captureNode(idx int, name wtf8.String, sub *node) *node {
	if p.validateOnly {
		return nil
	}
	n := p.newNode(opCapture)
	n.cap = idx
	n.name = name
	n.subs = []*node{sub}
	return n
}

// groupNode returns the node of a non-capturing group over sub, or nil when the parser only
// validates.
func (p *parser) groupNode(sub *node) *node {
	p.charge(1, 0)
	if p.validateOnly {
		return nil
	}
	n := p.newNode(opGroup)
	n.subs = []*node{sub}
	return n
}

// lookNode returns the node of a lookaround over sub, or nil when the parser only validates.
func (p *parser) lookNode(sub *node, neg, behind bool) *node {
	p.charge(1, 2)
	if p.validateOnly {
		return nil
	}
	n := p.newNode(opLook)
	n.neg = neg
	n.behind = behind
	n.subs = []*node{sub}
	return n
}

// parseModifiers parses the modifiers of (?ims-ims: ...) after the question mark.
func (p *parser) parseModifiers() *node {
	var add, remove Flags
	seen := Flags(0)
	letter := func(c rune) Flags {
		switch c {
		case 'i':
			return FlagIgnoreCase
		case 'm':
			return FlagMultiline
		case 's':
			return FlagDotAll
		}
		return 0
	}
	//ekuma:bounded-loop accepts only distinct flags from {i, m, s} (at most 3 iterations per loop)
	for {
		f := letter(p.peek())
		if f == 0 {
			break
		}
		if seen&f != 0 {
			p.fail("repeated flag in modifiers")
		}
		seen |= f
		add |= f
		p.pos++
	}
	dash := false
	if p.peek() == '-' {
		dash = true
		p.pos++
		//ekuma:bounded-loop accepts only distinct flags from {i, m, s} (at most 3 iterations per loop)
		for {
			f := letter(p.peek())
			if f == 0 {
				break
			}
			if seen&f != 0 {
				p.fail("repeated flag in modifiers")
			}
			seen |= f
			remove |= f
			p.pos++
		}
	}
	if p.peek() != ':' {
		p.fail("invalid group")
	}
	if dash && add == 0 && remove == 0 {
		p.fail("invalid group")
	}
	if !dash && add == 0 {
		p.fail("invalid group")
	}
	p.pos++
	saved := p.flags
	p.flags = p.flags&^remove | add
	// The group has the flags of its contents.
	n := p.groupNode(p.parseDisjunction())
	p.flags = saved
	p.expect(')')
	return n
}

func (p *parser) expect(c rune) {
	if p.peek() != c {
		if c == ')' {
			p.fail("unterminated group")
		}
		p.fail("expected " + string(c))
	}
	p.pos++
}

// parseGroupName parses a RegExpIdentifierName followed by '>'.
func (p *parser) parseGroupName() wtf8.String {
	b := wtf8.LimitedBuilder{
		Limit: math.MaxInt,
	}
	first := true
	for {
		p.step(1)
		c := p.peek()
		if c == '>' && !first {
			p.pos++
			s, c := b.OwnString(p.poller)
			if limits.ShouldDetach(len(s), c) {
				return wtf8.Clone(p.poller, s)
			}
			return s
		}
		if c < 0 {
			p.fail("invalid capture group name")
		}
		p.pos++
		if c == '\\' {
			if p.peek() != 'u' {
				p.fail("invalid capture group name")
			}
			p.pos++
			r, ok := p.unicodeEscape(true)
			if !ok {
				p.fail("invalid Unicode escape in group name")
			}
			c = r
		} else if !p.unicode && isHigh(c) && isLow(p.peek()) {
			c = combine(c, p.peek())
			p.pos++
		}
		if first && !isIDStart(p.ver, c) || !first && !isIDContinue(p.ver, c) {
			p.fail("invalid capture group name")
		}
		b.TryWriteRune(p.poller, c)
		first = false
	}
}

func isHigh(c rune) bool { return c >= 0xD800 && c <= 0xDBFF }
func isLow(c rune) bool  { return c >= 0xDC00 && c <= 0xDFFF }

func combine(hi, lo rune) rune {
	return 0x10000 + (hi-0xD800)<<10 + (lo - 0xDC00)
}

func isIDStart(ver unicodeversion.Version, c rune) bool {
	return c == '$' || c == '_' || IsIDStart(ver, c)
}

func isIDContinue(ver unicodeversion.Version, c rune) bool {
	return c == '$' || c == 0x200C || c == 0x200D || IsIDContinue(ver, c)
}

func hexVal(c rune) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// hex parses n hexadecimal digits at the current position.
func (p *parser) hex(n int) (rune, bool) {
	v := rune(0)
	//ekuma:bounded-loop only called with fixed digit count n <= 4
	for i := range n {
		d := hexVal(p.peekAt(i))
		if d < 0 {
			return 0, false
		}
		v = v<<4 | rune(d)
	}
	p.pos += n
	return v, true
}

// unicodeEscape parses the rest of an escape after \u. With unicodeMode, it accepts \u{...}
// and joins an escaped surrogate pair. It consumes nothing when it fails.
func (p *parser) unicodeEscape(unicodeMode bool) (rune, bool) {
	start := p.pos
	if unicodeMode && p.peek() == '{' {
		p.pos++
		v := rune(0)
		digits := 0
		for {
			p.step(1)
			d := hexVal(p.peek())
			if d < 0 {
				break
			}
			v = v<<4 | rune(d)
			if v > maxRune {
				p.pos = start
				return 0, false
			}
			digits++
			p.pos++
		}
		if digits == 0 || p.peek() != '}' {
			p.pos = start
			return 0, false
		}
		p.pos++
		return v, true
	}
	v, ok := p.hex(4)
	if !ok {
		return 0, false
	}
	if unicodeMode && isHigh(v) && p.peek() == '\\' && p.peekAt(1) == 'u' {
		save := p.pos
		p.pos += 2
		if lo, ok := p.hex(4); ok && isLow(lo) {
			return combine(v, lo), true
		}
		p.pos = save
	}
	return v, true
}

func isSyntaxChar(c rune) bool {
	switch c {
	case '^', '$', '\\', '.', '*', '+', '?', '(', ')', '[', ']', '{', '}', '|':
		return true
	}
	return false
}

func isASCIILetter(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isOctal(c rune) bool {
	return c >= '0' && c <= '7'
}

// legacyOctal parses a LegacyOctalEscapeSequence at the current position.
func (p *parser) legacyOctal() rune {
	c := p.peek()
	v := c - '0'
	p.pos++
	if !isOctal(p.peek()) {
		return v
	}
	v = v*8 + p.peek() - '0'
	p.pos++
	if c <= '3' && isOctal(p.peek()) {
		v = v*8 + p.peek() - '0'
		p.pos++
	}
	return v
}

// parseAtomEscape parses an escape outside a class, at the backslash.
func (p *parser) parseAtomEscape() (*node, rune, bool) {
	p.pos++ // backslash
	if p.eof() {
		p.fail("\\ at end of pattern")
	}
	c := p.peek()
	switch {
	case c >= '1' && c <= '9':
		start := p.pos
		v, end, _ := p.decimal(p.pos)
		if v <= p.groupCount {
			p.pos = end
			p.charge(1, 1)
			if p.validateOnly {
				return nil, 0, false
			}
			n := p.newNode(opBackref)
			n.refs = []int{v}
			return n, 0, false
		}
		if p.unicode {
			p.fail("invalid escape")
		}
		p.pos = start
		if c >= '8' {
			p.pos++
			return p.charNode(c), c, true
		}
		r := p.legacyOctal()
		return p.charNode(r), r, true
	case c == 'k' && p.named:
		p.pos++
		if p.peek() != '<' {
			p.fail("invalid named reference")
		}
		p.pos++
		name := p.parseGroupName()
		p.charge(1, 1)
		var n *node
		if !p.validateOnly {
			n = p.newNode(opBackref)
			n.name = name
		}
		p.namedRefs = appendCharged(p.poller, p.namedRefs, namedRef{
			name: name,
			node: n,
		})
		return n, 0, false
	}
	if set, folded, ok := p.classEscape(!p.validateOnly); ok {
		p.charge(1, 1)
		if p.validateOnly {
			return nil, 0, false
		}
		n := p.newNode(opClass)
		n.set = set
		if !folded && p.flags&FlagIgnoreCase != 0 {
			n.set = p.foldClosure(n.set)
		}
		return n, 0, false
	}
	if p.unicodeSets && c == 'p' {
		// A property of strings.
		if data, ok := p.stringPropertyData(true); ok {
			p.chargeStringPropData(data)
			if p.validateOnly {
				return nil, 0, false
			}
			return p.stringsNodeSorted(data.sorted, data.set), 0, false
		}
	}
	if c == 'c' && !p.unicode && !isASCIILetter(p.peekAt(1)) {
		// Annex B: the backslash is a literal character, and so is the c after it.
		return p.charNode('\\'), '\\', true
	}
	r := p.characterEscape(false)
	return p.charNode(r), r, true
}

// classEscape parses \d \D \s \S \w \W \p{...} \P{...} after the backslash.
// It consumes nothing and reports ok=false for any other escape and for a property of strings.
// folded reports whether set is already closed under case equivalence for the current flags.
// The set is nil when needSet is false.
func (p *parser) classEscape(needSet bool) (set charSet, folded, ok bool) {
	c := p.peek()
	var s charSet
	switch c {
	case 'd', 'D':
		s = digitSet
	case 's', 'S':
		s = spaceSet
	case 'w', 'W':
		s = wordSet
	case 'p', 'P':
		if !p.unicode {
			return nil, false, false
		}
		save := p.pos
		p.pos++
		name, value := p.propertyExpression()
		set, ok := lookupProperty(p.ver, name, value)
		if !ok {
			if c == 'p' && p.unicodeSets && value == "" && isStringProperty(name) {
				p.pos = save
				return nil, false, false
			}
			if c == 'P' && p.unicodeSets && value == "" && isStringProperty(name) {
				p.fail("negated property of strings")
			}
			p.fail("invalid property name")
		}
		if !needSet {
			return nil, false, true
		}
		if c == 'P' {
			if p.unicodeSets && p.flags&FlagIgnoreCase != 0 {
				return p.complement(p.foldClosure(set)), true, true
			}
			set = p.complement(set)
		}
		return set, false, true
	default:
		return nil, false, false
	}
	p.pos++
	if !needSet {
		return nil, false, true
	}
	if (c == 'w' || c == 'W') && p.unicode && p.flags&FlagIgnoreCase != 0 {
		s = wordSetUnicodeFold
	}
	if c >= 'A' && c <= 'Z' {
		s = s.complement(p.top(), poll.Bounded)
	}
	return s, true, true
}

// maxPropertyWordLen exceeds the longest valid Unicode property name or value.
const maxPropertyWordLen = 64

// propertyExpression parses {Name} or {Name=Value} after \p.
func (p *parser) propertyExpression() (string, string) {
	if p.peek() != '{' {
		p.fail("invalid property name")
	}
	p.pos++
	word := func() string {
		start := p.pos
		var buf [maxPropertyWordLen]byte
		n := 0
		for c := p.peek(); isASCIILetter(c) || c >= '0' && c <= '9' || c == '_'; c = p.peek() {
			p.step(1)
			if n >= maxPropertyWordLen {
				p.fail("invalid property name")
			}
			buf[n] = byte(c)
			n++
			p.pos++
		}
		if p.ascii != "" {
			return string(p.ascii[start:p.pos])
		}
		return string(buf[:n])
	}
	name := word()
	value := ""
	if p.peek() == '=' {
		p.pos++
		value = word()
		if value == "" {
			p.fail("invalid property name")
		}
	}
	if name == "" || p.peek() != '}' {
		p.fail("invalid property name")
	}
	p.pos++
	return name, value
}

// stringPropertyData parses \p{...} for a property of strings, returning its precomputed data.
// It consumes nothing and reports ok=false for other properties.
func (p *parser) stringPropertyData(needData bool) (*stringPropData, bool) {
	save := p.pos
	p.pos++
	name, value := p.propertyExpression()
	if value == "" && isStringProperty(name) {
		if !needData {
			return nil, true
		}
		return lookupStringPropertyData(p.ver, name, p.fold())
	}
	p.pos = save
	return nil, false
}

// characterEscape parses a CharacterEscape after the backslash and returns its value.
// inClass selects the class rules for \-.
func (p *parser) characterEscape(inClass bool) rune {
	c := p.peek()
	p.pos++
	switch c {
	case 'f':
		return '\f'
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	case 'v':
		return '\v'
	case 'c':
		if l := p.peek(); isASCIILetter(l) {
			p.pos++
			return l % 32
		}
		if p.unicode {
			p.fail("invalid unicode escape")
		}
		// Callers handle \c without a letter before getting here.
		p.pos--
		return '\\'
	case '0':
		if d := p.peek(); d >= '0' && d <= '9' {
			if p.unicode {
				p.fail("invalid decimal escape")
			}
			p.pos--
			return p.legacyOctal()
		}
		return 0
	case 'x':
		if v, ok := p.hex(2); ok {
			return v
		}
		if p.unicode {
			p.fail("invalid escape")
		}
		return 'x'
	case 'u':
		if v, ok := p.unicodeEscape(p.unicode); ok {
			return v
		}
		if p.unicode {
			p.fail("invalid Unicode escape")
		}
		return 'u'
	}
	if p.unicode {
		if isSyntaxChar(c) || c == '/' || inClass && c == '-' {
			return c
		}
		p.fail("invalid escape")
	}
	if c >= '1' && c <= '9' {
		// In a class, or a decimal escape that is not a backreference.
		if c >= '8' {
			return c
		}
		p.pos--
		return p.legacyOctal()
	}
	if c == 'k' && p.named {
		p.fail("invalid escape")
	}
	return c
}

func (p *parser) classNode(set charSet) *node {
	n := p.newNode(opClass)
	n.set = poll.ShrinkSlice(p.poller, set, 64)
	return n
}

// parseClass parses a character class at the '['.
func (p *parser) parseClass() *node {
	p.pos++
	neg := false
	if p.peek() == '^' {
		neg = true
		p.pos++
	}
	if p.unicodeSets {
		v := p.parseClassSetExpression()
		if neg && v.mayContainStrings {
			p.fail("negated character class may contain strings")
		}
		if neg {
			p.charge(1, 1)
			if p.validateOnly {
				return nil
			}
			return p.classNode(p.complement(v.set))
		}
		p.chargeClassValue(v)
		if p.validateOnly {
			return nil
		}
		return p.classValueNode(v)
	}
	var set charSet
	allFolded := true
	var scratch []charRange
	compactAt := charSetCompactThreshold
	for {
		p.step(1)
		if p.eof() {
			p.fail("unterminated character class")
		}
		if p.peek() == ']' {
			p.pos++
			break
		}
		a := p.classAtom()
		if p.peek() == '-' && p.peekAt(1) != ']' && p.peekAt(1) >= 0 {
			p.pos++
			b := p.classAtom()
			if a.isClass || b.isClass {
				if p.unicode {
					p.fail("invalid character class")
				}
				allFolded = false
				set = p.addClassAtom(set, a)
				set = p.addClassAtom(set, classAtomValue{c: '-'})
				set = p.addClassAtom(set, b)
				if len(set) >= compactAt {
					set = set.normalizeInto(p.poller, &scratch)
					compactAt = max(charSetCompactThreshold, len(set)*2)
				}
				continue
			}
			if a.c > b.c {
				p.fail("range out of order in character class")
			}
			allFolded = false
			set = p.addClassRange(set, a.c, b.c)
			if len(set) >= compactAt {
				set = set.normalizeInto(p.poller, &scratch)
				compactAt = max(charSetCompactThreshold, len(set)*2)
			}
			continue
		}
		if !a.isClass || !a.folded {
			allFolded = false
		}
		set = p.addClassAtom(set, a)
		if len(set) >= compactAt {
			set = set.normalizeInto(p.poller, &scratch)
			compactAt = max(charSetCompactThreshold, len(set)*2)
		}
	}
	p.charge(1, 1)
	if p.validateOnly {
		return nil
	}
	p.step(len(set) + 1)
	set = set.normalizeInto(p.poller, &scratch)
	if !allFolded && p.flags&FlagIgnoreCase != 0 {
		set = p.foldClosure(set)
	}
	if neg {
		set = p.complement(set)
	}
	return p.classNode(set)
}

// classAtomValue is the value of a ClassAtom of a class without the v flag.
type classAtomValue struct {
	// isClass reports whether the atom is a class escape such as \d.
	isClass bool

	// folded reports whether set is already closed under case equivalence for the current flags.
	folded bool

	// set is the set of a class escape. It is nil when the parser only validates.
	set charSet

	// c is the character of any other atom.
	c rune
}

// addClassAtom returns set with the characters of a added, or set itself when the parser only
// validates.
func (p *parser) addClassAtom(set charSet, a classAtomValue) charSet {
	if p.validateOnly {
		return set
	}
	if a.isClass {
		p.step(len(a.set) + 1)
		return poll.AppendSlice(p.poller, set, a.set...)
	}
	return poll.AppendSlice(p.poller, set, a.c, a.c)
}

// addClassRange returns set with the characters from lo to hi added, or set itself when the
// parser only validates.
func (p *parser) addClassRange(set charSet, lo, hi rune) charSet {
	if p.validateOnly {
		return set
	}
	return poll.AppendSlice(p.poller, set, lo, hi)
}

// classAtom parses a ClassAtom of a class without the v flag.
func (p *parser) classAtom() classAtomValue {
	c := p.peek()
	if c < 0 {
		p.fail("unterminated character class")
	}
	p.pos++
	if c != '\\' {
		return classAtomValue{c: c}
	}
	if p.eof() {
		p.fail("\\ at end of pattern")
	}
	switch e := p.peek(); {
	case e == 'b':
		p.pos++
		return classAtomValue{c: 8}
	case e == '-' && p.unicode:
		p.pos++
		return classAtomValue{c: '-'}
	case e == 'c' && !p.unicode:
		if d := p.peekAt(1); d >= '0' && d <= '9' || d == '_' {
			p.pos += 2
			return classAtomValue{c: d % 32}
		}
		if !isASCIILetter(p.peekAt(1)) {
			return classAtomValue{c: '\\'}
		}
	case e == 'B' && p.unicode:
		p.fail("invalid class escape")
	}
	if s, folded, ok := p.classEscape(!p.validateOnly); ok {
		return classAtomValue{
			isClass: true,
			folded:  folded,
			set:     s,
		}
	}
	return classAtomValue{c: p.characterEscape(true)}
}

// classValue is the value of a class with the v flag: characters and strings of other lengths.
type classValue struct {
	set               charSet
	strs              strSet
	mayContainStrings bool
	hasSet            bool
	eagerNodes        int
	valStrCount       int
	valInsts          int
	valHasEmpty       bool
	valProp           *stringPropData
}

func (v *classValue) addString(s []rune, poller poll.Poller, pacer *poll.Pacer) {
	if len(s) == 1 {
		v.set = appendCharged(poller, v.set, s[0])
		v.set = appendCharged(poller, v.set, s[0])
		return
	}
	v.strs.add(poller, pacer, s)
}

func (p *parser) cloneStrSet(src strSet) strSet {
	var dst strSet
	if len(src.short) > 0 {
		precharged := min(len(src.short), poll.AllocLimit[strMapEntry]())
		dst.short = poll.MakeMap[string, []rune](p.poller, precharged)
		i := 0
		for k, s := range src.short {
			p.step(max(1, len(k)))
			if i >= precharged {
				poll.BeforeAllocFor[strMapEntry](p.poller, 1)
			}
			//ekuma:bounded-chunk keys in src.short are <= 3*maxDirectStrKeyRunes < poll.Interval
			dst.short[k] = s
			i++
		}
	}
	if len(src.large) > 0 {
		precharged := min(len(src.large), poll.AllocLimit[strLargeBucketEntry]())
		dst.large = poll.MakeMap[uint64, [][]rune](p.poller, precharged)
		i := 0
		for h, bucket := range src.large {
			p.step(1)
			if i >= precharged {
				poll.BeforeAllocFor[strLargeBucketEntry](p.poller, 1)
			}
			cloned := poll.MakeSlice[[]rune](p.poller, len(bucket))
			poll.Copy(p.poller, cloned, bucket)
			dst.large[h] = cloned
			i++
		}
	}
	dst.n = src.n
	return dst
}

func (p *parser) mergeStrSet(dst *strSet, src strSet) {
	if len(src.short) > 0 {
		if dst.short == nil {
			dst.short = poll.MakeMap[string, []rune](p.poller, 1)
		}
		for k, s := range src.short {
			p.step(max(1, len(k)))
			//ekuma:bounded-chunk keys in src.short are <= 3*maxDirectStrKeyRunes < poll.Interval
			if _, ok := dst.short[k]; !ok {
				poll.BeforeAllocFor[strMapEntry](p.poller, 1)
				dst.n++
			}
			//ekuma:bounded-chunk keys in src.short are <= 3*maxDirectStrKeyRunes < poll.Interval
			dst.short[k] = s
		}
	}
	for h, bucket := range src.large {
		p.step(1)
		for _, s := range bucket {
			p.step(1)
			dst.addLargeHash(p.poller, &p.pacer, h, s)
		}
	}
}

func (p *parser) fold() bool {
	return p.flags&FlagIgnoreCase != 0
}

func (p *parser) parseClassSetExpression() classValue {
	p.enter()
	defer p.leave()
	// Read the first operand, then the operator that decides the kind of expression.
	first, isRange := p.classSetOperandOrRange()
	switch {
	case p.lookingAt("&&"):
		if isRange {
			p.fail("invalid set operation in character class")
		}
		acc := first
		for p.lookingAt("&&") {
			p.step(1)
			p.pos += 2
			if p.peek() == '&' {
				p.fail("invalid set operation in character class")
			}
			b := p.classSetOperand()
			acc = p.intersectValues(acc, b)
		}
		p.expectClassEnd()
		return acc
	case p.lookingAt("--"):
		if isRange {
			p.fail("invalid set operation in character class")
		}
		acc := first
		for p.lookingAt("--") {
			p.step(1)
			p.pos += 2
			b := p.classSetOperand()
			acc = p.subtractValues(acc, b)
		}
		p.expectClassEnd()
		return acc
	}
	// The union accumulates into its own copy of the first operand, which may be shared.
	// Clone acc.strs lazily only if another operand also contributes strings.
	acc := first
	strsCloned := false
	if !p.validateOnly && len(acc.set) > 0 {
		dst := poll.MakeSlice[rune](p.poller, len(acc.set))
		poll.Copy(p.poller, dst, acc.set)
		acc.set = dst
	}
	var scratch []charRange
	compactAt := max(charSetCompactThreshold, len(acc.set)*2)
	for p.peek() != ']' {
		p.step(1)
		if p.eof() {
			p.fail("unterminated character class")
		}
		if p.lookingAt("&&") || p.lookingAt("--") {
			p.fail("invalid set operation in character class")
		}
		b, _ := p.classSetOperandOrRange()
		acc.mayContainStrings = acc.mayContainStrings || b.mayContainStrings
		acc.hasSet = acc.hasSet || b.hasSet
		acc.eagerNodes += b.eagerNodes
		if p.validateOnly {
			acc.valStrCount += b.valStrCount
			acc.valInsts += b.valInsts
			acc.valHasEmpty = acc.valHasEmpty || b.valHasEmpty
			acc.valProp = nil
			continue
		}
		p.step(len(b.set) + 1)
		if len(acc.set)+len(b.set) > cap(acc.set) {
			poll.BeforeAllocFor[rune](p.poller, max(len(acc.set)+len(b.set), cap(acc.set)*2))
		}
		acc.set = append(acc.set, b.set...)
		if len(acc.set) >= compactAt {
			acc.set = acc.set.normalizeInto(p.poller, &scratch)
			compactAt = max(charSetCompactThreshold, len(acc.set)*2)
		}
		if b.strs.len() > 0 {
			if acc.strs.len() == 0 {
				acc.strs = b.strs
				strsCloned = false
			} else {
				if !strsCloned {
					acc.strs = p.cloneStrSet(acc.strs)
					strsCloned = true
				}
				p.mergeStrSet(&acc.strs, b.strs)
			}
		}
	}
	p.pos++
	if !p.validateOnly {
		p.step(len(acc.set) + 1)
		acc.set = acc.set.normalizeInto(p.poller, &scratch)
	}
	return acc
}

func (p *parser) expectClassEnd() {
	if p.peek() != ']' {
		p.fail("invalid set operation in character class")
	}
	p.pos++
}

func (p *parser) intersectValues(a, b classValue) classValue {
	out := classValue{
		mayContainStrings: a.mayContainStrings && b.mayContainStrings,
		hasSet:            a.hasSet && b.hasSet,
	}
	if p.validateOnly {
		out.valStrCount = min(a.valStrCount, b.valStrCount)
		out.valInsts = min(a.valInsts, b.valInsts)
		out.valHasEmpty = a.valHasEmpty && b.valHasEmpty
		out.eagerNodes = min(out.valStrCount, max(a.eagerNodes, b.eagerNodes))
		return out
	}
	p.step(len(a.set) + len(b.set) + 1)
	out.set = a.set.normalize(p.poller).intersect(b.set.normalize(p.poller), p.poller)
	if len(a.strs.short) > 0 && len(b.strs.short) > 0 {
		small, large := a.strs.short, b.strs.short
		if len(small) > len(large) {
			small, large = large, small
		}
		for k, s := range small {
			p.step(max(1, len(k)))
			//ekuma:bounded-chunk keys in small are <= 3*maxDirectStrKeyRunes < poll.Interval
			if _, ok := large[k]; ok {
				if out.strs.short == nil {
					out.strs.short = poll.MakeMap[string, []rune](p.poller, 1)
				}
				poll.BeforeAllocFor[strMapEntry](p.poller, 1)
				//ekuma:bounded-chunk keys in small are <= 3*maxDirectStrKeyRunes < poll.Interval
				out.strs.short[k] = s
				out.strs.n++
			}
		}
	}
	if len(a.strs.large) > 0 && len(b.strs.large) > 0 {
		small, other := a.strs, b.strs
		if len(small.large) > len(other.large) {
			small, other = other, small
		}
		for h, bucket := range small.large {
			if len(other.large[h]) == 0 {
				p.step(1)
				continue
			}
			for _, s := range bucket {
				p.step(1)
				if other.hasLarge(p.poller, &p.pacer, h, s) {
					out.strs.addLargeHash(p.poller, &p.pacer, h, s)
				}
			}
		}
	}
	out.eagerNodes = min(out.strs.len(), max(a.eagerNodes, b.eagerNodes))
	return out
}

func (p *parser) subtractValues(a, b classValue) classValue {
	out := classValue{
		mayContainStrings: a.mayContainStrings,
		hasSet:            a.hasSet,
	}
	if p.validateOnly {
		if a.valProp != nil && a.valProp == b.valProp {
			return out
		}
		out.valStrCount = a.valStrCount
		out.valInsts = a.valInsts
		out.valHasEmpty = a.valHasEmpty
		out.eagerNodes = min(out.valStrCount, a.eagerNodes)
		return out
	}
	p.step(len(a.set) + len(b.set) + 1)
	out.set = a.set.normalize(p.poller).subtract(b.set.normalize(p.poller), p.poller)
	if a.strs.len() > 0 {
		if b.strs.len() == 0 {
			out.strs = a.strs
		} else {
			for k, s := range a.strs.short {
				p.step(max(1, len(k)))
				//ekuma:bounded-chunk keys in a.strs.short are <= 3*maxDirectStrKeyRunes < poll.Interval
				if _, ok := b.strs.short[k]; !ok {
					if out.strs.short == nil {
						out.strs.short = poll.MakeMap[string, []rune](p.poller, 1)
					}
					poll.BeforeAllocFor[strMapEntry](p.poller, 1)
					//ekuma:bounded-chunk keys in a.strs.short are <= 3*maxDirectStrKeyRunes < poll.Interval
					out.strs.short[k] = s
					out.strs.n++
				}
			}
			for h, bucket := range a.strs.large {
				p.step(1)
				for _, s := range bucket {
					p.step(1)
					if !b.strs.hasLarge(p.poller, &p.pacer, h, s) {
						out.strs.addLargeHash(p.poller, &p.pacer, h, s)
					}
				}
			}
		}
	}
	out.eagerNodes = min(out.strs.len(), a.eagerNodes)
	return out
}

// classSetOperandOrRange parses a ClassSetRange or a ClassSetOperand.
func (p *parser) classSetOperandOrRange() (classValue, bool) {
	if p.eof() {
		p.fail("unterminated character class")
	}
	if c := p.peek(); c == ']' {
		// The empty class.
		return classValue{}, false
	}
	if c, ok := p.tryClassSetCharacter(); ok {
		if p.peek() == '-' && p.peekAt(1) != '-' {
			p.pos++
			d, ok := p.tryClassSetCharacter()
			if !ok {
				p.fail("invalid character class range")
			}
			if c > d {
				p.fail("range out of order in character class")
			}
			return p.rangeValue(c, d), true
		}
		return p.rangeValue(c, c), false
	}
	return p.classSetOperand(), false
}

// rangeValue returns the value of the characters from lo to hi.
func (p *parser) rangeValue(lo, hi rune) classValue {
	if p.validateOnly {
		return classValue{hasSet: true}
	}
	return p.foldValue(classValue{set: charSet{lo, hi}, hasSet: true})
}

// foldValue closes v over case equivalence when the i flag applies.
func (p *parser) foldValue(v classValue) classValue {
	if !p.fold() || p.validateOnly {
		return v
	}
	v.set = p.foldClosure(v.set.normalize(p.poller))
	if v.strs.len() > 0 {
		strs := v.strs
		v.strs = strSet{}
		foldOne := func(s []rune) {
			p.step(len(s) + 1)
			f := poll.MakeSlice[rune](p.poller, len(s))
			for i, c := range s {
				p.step(1)
				f[i] = canonUnicode(p.ver, c)
			}
			v.addString(f, p.poller, &p.pacer)
		}
		for _, s := range strs.short {
			foldOne(s)
		}
		for _, bucket := range strs.large {
			p.step(1)
			for _, s := range bucket {
				foldOne(s)
			}
		}
	}
	return v
}

// classSetOperand parses a NestedClass, a ClassStringDisjunction or a ClassSetCharacter.
func (p *parser) classSetOperand() classValue {
	if p.eof() {
		p.fail("unterminated character class")
	}
	switch p.peek() {
	case '[':
		p.pos++
		neg := false
		if p.peek() == '^' {
			neg = true
			p.pos++
		}
		v := p.parseClassSetExpression()
		if neg {
			if v.mayContainStrings {
				p.fail("negated character class may contain strings")
			}
			if p.validateOnly {
				return classValue{hasSet: true}
			}
			return classValue{set: p.complement(v.set.normalize(p.poller)), hasSet: true}
		}
		return v
	case '\\':
		if p.peekAt(1) == 'q' {
			p.pos += 2
			return p.foldValue(p.classStringDisjunction())
		}
		save := p.pos
		p.pos++
		if p.peek() == 'p' {
			if data, ok := p.stringPropertyData(true); ok {
				if p.validateOnly {
					insts := len(data.sorted)
					if data.hasEmpty {
						insts--
					}
					if p.behind && !p.fold() {
						insts = data.totalRunes
					}
					return classValue{
						mayContainStrings: true,
						hasSet:            len(data.set) > 0,
						valStrCount:       len(data.sorted),
						valInsts:          insts,
						valHasEmpty:       data.hasEmpty,
						valProp:           data,
					}
				}
				return classValue{
					set:               data.set,
					strs:              data.strs,
					mayContainStrings: true,
					hasSet:            len(data.set) > 0,
				}
			}
		}
		if s, folded, ok := p.classEscape(!p.validateOnly); ok {
			if p.validateOnly {
				return classValue{hasSet: true}
			}
			if !folded && p.fold() {
				s = p.foldClosure(s)
			}
			return classValue{
				set:    s,
				hasSet: true,
			}
		}
		p.pos = save
	}
	c, ok := p.tryClassSetCharacter()
	if !ok {
		p.fail("invalid character in character class")
	}
	return p.rangeValue(c, c)
}

// classStringDisjunction parses the rest of \q{...} after the q.
func (p *parser) classStringDisjunction() classValue {
	if p.peek() != '{' {
		p.fail("invalid escape")
	}
	p.pos++
	var v classValue
	if p.validateOnly {
		curLen := 0
		curSurrogates := 0
		finish := func() {
			if curLen == 1 {
				v.hasSet = true
				return
			}
			v.mayContainStrings = true
			p.charge(1, 0)
			v.eagerNodes++
			v.valStrCount++
			if curLen == 0 {
				v.valHasEmpty = true
			} else if p.fold() {
				v.valInsts++
			} else if p.behind {
				v.valInsts += curLen
			} else {
				v.valInsts += (curLen-1)/sourcePage + 1 + 2*curSurrogates
			}
		}
		for {
			p.step(1)
			if p.eof() {
				p.fail("unterminated class string disjunction")
			}
			switch p.peek() {
			case '}':
				p.pos++
				finish()
				return v
			case '|':
				p.pos++
				finish()
				curLen = 0
				curSurrogates = 0
				continue
			}
			c, ok := p.tryClassSetCharacter()
			if !ok {
				p.fail("invalid character in class string disjunction")
			}
			curLen++
			if c >= 0xD800 && c <= 0xDFFF {
				curSurrogates++
			}
		}
	}
	var cur []rune
	var scratch []charRange
	compactAt := charSetCompactThreshold
	for {
		p.step(1)
		if p.eof() {
			p.fail("unterminated class string disjunction")
		}
		switch p.peek() {
		case '}':
			p.pos++
			p.addClassString(&v, cur)
			v.set = v.set.normalizeInto(p.poller, &scratch)
			return v
		case '|':
			p.pos++
			p.addClassString(&v, cur)
			if len(v.set) >= compactAt {
				v.set = v.set.normalizeInto(p.poller, &scratch)
				compactAt = max(charSetCompactThreshold, len(v.set)*2)
			}
			cur = nil
			continue
		}
		c, ok := p.tryClassSetCharacter()
		if !ok {
			p.fail("invalid character in class string disjunction")
		}
		cur = appendCharged(p.poller, cur, c)
	}
}

// addClassString adds the string s of a class string disjunction to v.
func (p *parser) addClassString(v *classValue, s []rune) {
	if len(s) != 1 {
		v.mayContainStrings = true
		p.charge(1, 0)
		v.eagerNodes++
	} else {
		v.hasSet = true
	}
	v.addString(s, p.poller, &p.pacer)
}

func isClassSetSyntaxChar(c rune) bool {
	switch c {
	case '(', ')', '[', ']', '{', '}', '/', '-', '\\', '|':
		return true
	}
	return false
}

func isClassSetReservedDouble(c rune) bool {
	switch c {
	case '&', '!', '#', '$', '%', '*', '+', ',', '.', ':', ';', '<', '=', '>', '?', '@', '^', '`', '~':
		return true
	}
	return false
}

func isClassSetReservedPunctuator(c rune) bool {
	switch c {
	case '&', '-', '!', '#', '%', ',', ':', ';', '<', '=', '>', '@', '`', '~':
		return true
	}
	return false
}

// tryClassSetCharacter parses a ClassSetCharacter. It consumes nothing and reports false
// when there is none at the current position, except for errors in escapes.
func (p *parser) tryClassSetCharacter() (rune, bool) {
	c := p.peek()
	if c < 0 {
		return 0, false
	}
	if c == '\\' {
		e := p.peekAt(1)
		switch {
		case e < 0:
			p.fail("\\ at end of pattern")
		case e == 'b':
			p.pos += 2
			return 8, true
		case isClassSetReservedPunctuator(e):
			p.pos += 2
			return e, true
		case e == 'd' || e == 'D' || e == 's' || e == 'S' || e == 'w' || e == 'W' || e == 'p' || e == 'P' || e == 'q':
			return 0, false
		}
		p.pos++
		return p.characterEscape(false), true
	}
	if isClassSetSyntaxChar(c) {
		return 0, false
	}
	if isClassSetReservedDouble(c) && p.peekAt(1) == c {
		p.fail("invalid set operation in character class")
	}
	p.pos++
	return c, true
}

// litInsts returns an upper bound on the instructions emitted for a multi-rune literal s.
func (p *parser) litInsts(s []rune) int {
	if p.fold() {
		return 1
	}
	if p.behind {
		return len(s)
	}
	chunks := (len(s)-1)/sourcePage + 1
	surrogates := 0
	for _, r := range s {
		p.step(1)
		if r >= 0xD800 && r <= 0xDFFF {
			surrogates++
		}
	}
	return chunks + 2*surrogates
}

// chargeStringPropData charges the AST nodes and instructions for a property of strings.
func (p *parser) chargeStringPropData(data *stringPropData) {
	if len(data.sorted) == 0 {
		p.charge(1, 1)
		return
	}
	subs := len(data.sorted)
	nodes := 2 + len(data.sorted)
	nonEmpty := len(data.sorted)
	if data.hasEmpty {
		nonEmpty--
	}
	insts := nonEmpty
	if p.behind && !p.fold() {
		insts = data.totalRunes
	}
	if len(data.set) > 0 {
		subs++
		nodes++
		insts++
	}
	if subs > 1 {
		insts += 2 * (subs - 1)
	}
	p.charge(nodes, insts)
}

// chargeClassValue charges the remaining AST nodes and instructions for a v-flag class value.
// String alternatives from \q{...} are charged eagerly in addClassString and tracked in v.eagerNodes.
func (p *parser) chargeClassValue(v classValue) {
	if p.validateOnly {
		if v.valStrCount == 0 {
			p.charge(1, 1)
			return
		}
		subs := v.valStrCount
		nodes := 2 + max(0, v.valStrCount-v.eagerNodes)
		insts := v.valInsts
		if v.hasSet {
			subs++
			nodes++
			insts++
		}
		if subs > 1 {
			insts += 2 * (subs - 1)
		}
		p.charge(nodes, insts)
		return
	}
	if v.strs.len() == 0 {
		p.charge(1, 1)
		return
	}
	subs := 0
	nodes := 2 + max(0, v.strs.len()-v.eagerNodes) // opGroup + opAlt + uncharged strings
	insts := 0
	hasEmpty := false
	account := func(s []rune) {
		p.step(1)
		switch len(s) {
		case 0:
			hasEmpty = true
		case 1:
			subs++
			insts++
		default:
			subs++
			insts += p.litInsts(s)
		}
	}
	for _, s := range v.strs.short {
		account(s)
	}
	for _, bucket := range v.strs.large {
		p.step(1)
		for _, s := range bucket {
			account(s)
		}
	}
	if len(v.set) > 0 || v.hasSet {
		subs++
		nodes++
		insts++
	}
	if hasEmpty {
		subs++
	}
	if subs > 1 {
		insts += 2 * (subs - 1)
	}
	p.charge(nodes, insts)
}

// classValueNode returns the node that matches a class with the v flag.
func (p *parser) classValueNode(v classValue) *node {
	set := v.set.normalize(p.poller)
	if v.strs.len() == 0 {
		return p.classNode(set)
	}
	strs := poll.MakeSliceCap[[]rune](p.poller, 0, v.strs.len())
	for _, s := range v.strs.short {
		p.step(1)
		strs = append(strs, s)
	}
	for _, bucket := range v.strs.large {
		p.step(1)
		for _, s := range bucket {
			p.step(1)
			strs = append(strs, s)
		}
	}
	return p.stringsNode(strs, set)
}

// stringsNode returns an alternation of the strings, longest first, then of the characters of
// set, then of the empty string when it is one of the strings.
func (p *parser) stringsNode(strs [][]rune, set charSet) *node {
	p.step(len(strs) + 1)
	var cmpPacer poll.Pacer
	//ekuma:bounded-stdlib sorts and deduplicates string-property alternatives bounded by pattern or Unicode property table
	slices.SortStableFunc(strs, func(a, b []rune) int {
		cmpPacer.Step(p.poller)
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		for off := 0; off < len(a); {
			chunk := min(len(a)-off, pollSteps)
			//ekuma:bounded-stdlib sorts and deduplicates string-property alternatives bounded by pattern or Unicode property table
			c := slices.Compare(a[off:off+chunk], b[off:off+chunk])
			cmpPacer.Steps(p.poller, chunk)
			if c != 0 {
				return c
			}
			off += chunk
		}
		return 0
	})
	cmpPacer.Flush(p.poller)
	return p.stringsNodeSorted(strs, set)
}

// stringsNodeSorted is [parser.stringsNode] for strings already sorted longest first.
func (p *parser) stringsNodeSorted(strs [][]rune, set charSet) *node {
	if len(strs) == 0 {
		return p.classNode(set)
	}
	alt := p.newNode(opAlt)
	alt.subs = poll.MakeSliceCap[*node](p.poller, 0, len(strs)+2)
	hasEmpty := false
	for _, s := range strs {
		p.step(len(s) + 1)
		if len(s) == 0 {
			hasEmpty = true
			continue
		}
		if len(s) == 1 {
			alt.subs = append(alt.subs, p.charNode(s[0]))
			continue
		}
		lit := p.newNode(opLit)
		lit.set = s
		alt.subs = append(alt.subs, lit)
	}
	if len(set) > 0 {
		alt.subs = append(alt.subs, p.classNode(set))
	}
	if hasEmpty {
		alt.subs = append(alt.subs, p.newNode(opEmpty))
	}
	n := p.newNode(opGroup)
	n.subs = []*node{alt}
	return n
}
