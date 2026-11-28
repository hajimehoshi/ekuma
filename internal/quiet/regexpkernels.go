// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const maxRegExpKernelBytes = storage.PollInterval

func RegExpExecKernel(q Context, this, s storage.Value) (storage.Value, bool) {
	if !this.IsObject() || !s.IsString() || s.StringByteLength() > maxRegExpKernelBytes {
		return storage.Undefined, false
	}
	r := this.Object()
	re := r.RegExpMatcher()
	if re == nil || !plainMatchResult(re) {
		return storage.Undefined, false
	}
	lastIndex, ok := q.RegExpLastIndex(r)
	if !ok || !lastIndex.IsNumber() {
		return storage.Undefined, false
	}
	flags := re.Flags()
	stateful := flags&(regexp.FlagGlobal|regexp.FlagSticky) != 0
	var from int
	if stateful {
		index := numconv.ToLength(lastIndex.Number())
		if index > 0 && index > int64(s.StringLength()) {
			q.SetRegExpLastIndex(r, storage.Number(0))
			return storage.Null, true
		}
		from = int(index)
	}
	text := s.Str()
	if literal, matched, ok := r.RegExpLiteral(); ok && len(literal) <= maxRegExpKernelBytes {
		start, end := findLiteral(text, literal, s.IsASCII(), from, flags)
		if start < 0 {
			if stateful {
				q.SetRegExpLastIndex(r, storage.Number(0))
			}
			return storage.Null, true
		}
		if stateful {
			q.SetRegExpLastIndex(r, storage.Number(float64(end)))
		}
		q.RecordRegExpMatch2(r, s, start, end)
		return storage.ObjectValue(q.Realm.NewLiteralMatchResult(matched, storage.Number(float64(start)), s)), true
	}
	m := &q.Realm.RegExpMatcher
	m.SetASCII(text, s.IsASCII())
	caps := re.Match(m, text, from, q)
	if caps == nil {
		if stateful {
			q.SetRegExpLastIndex(r, storage.Number(0))
		}
		return storage.Null, true
	}
	if stateful {
		q.SetRegExpLastIndex(r, storage.Number(float64(caps[1])))
	}
	index := storage.Number(float64(caps[0]))
	n := re.GroupCount()
	if n == 0 {
		q.RecordRegExpMatch2(r, s, caps[0], caps[1])
		return storage.ObjectValue(q.Realm.NewLiteralMatchResult(q.MatchCapture(s, caps, 0), index, s)), true
	}
	q.RecordRegExpMatch(r, s, caps)
	a := q.Realm.NewArrayWithRoom(n+1, 3)
	for i := 0; i <= n; i++ {
		a.SetElement(int64(i), q.MatchCapture(s, caps, i))
	}
	q.Realm.DefineMatchResultProperties(a, index, s, storage.Undefined)
	return storage.ObjectValue(a), true
}

func plainMatchResult(re *regexp.Regexp) bool {
	return len(re.Names()) == 0 && re.Flags()&regexp.FlagHasIndices == 0
}

// findLiteral returns the UTF-16 span of the match or -1, -1 on a miss.
func findLiteral(s, literal wtf8.String, ascii bool, from int, flags regexp.Flags) (int, int) {
	sticky := flags&regexp.FlagSticky != 0
	byteOffset := from
	if !ascii {
		pos := wtf8.Seek(s, wtf8.Pos{}, from)
		byteOffset = pos.Byte
		if pos.Low {
			switch {
			case flags&(regexp.FlagUnicode|regexp.FlagUnicodeSets) != 0:
				from--
			case sticky:
				return -1, -1
			default:
				// A whole literal cannot start with the low half of the code point.
				from++
				byteOffset += 4
			}
		}
	}
	gap := literalByteIndex(s[byteOffset:], literal, sticky)
	if gap < 0 {
		return -1, -1
	}
	if ascii {
		start := from + gap
		return start, start + len(literal)
	}
	start := from + wtf8.Len(s[byteOffset:byteOffset+gap])
	return start, start + wtf8.Len(literal)
}

func literalByteIndex(s, literal wtf8.String, sticky bool) int {
	if sticky {
		if strings.HasPrefix(string(s), string(literal)) {
			return 0
		}
		return -1
	}
	return strings.Index(string(s), string(literal))
}

func StringReplaceKernel(q Context, this, pattern, replacement storage.Value) (storage.Value, bool) {
	if !this.IsString() || !replacement.IsString() ||
		this.StringByteLength() > maxRegExpKernelBytes || replacement.StringByteLength() > maxRegExpKernelBytes {
		return storage.Undefined, false
	}
	rep := replacement.Str()
	if strings.IndexByte(string(rep), '$') >= 0 {
		return storage.Undefined, false
	}
	text := this.Str()
	ascii := this.IsASCII() && replacement.IsASCII()
	if pattern.IsString() {
		if pattern.StringByteLength() > maxRegExpKernelBytes || !pattern.IsWellFormed() || !ascii && !wellFormedReplace(this, replacement) {
			return storage.Undefined, false
		}
		literal := pattern.Str()
		if !shortReplacement(len(text), len(literal), len(rep), 1) {
			return storage.Undefined, false
		}
		start := strings.Index(string(text), string(literal))
		if start < 0 {
			return this, true
		}
		return replaceOnce(q, text, start, start+len(literal), rep, ascii), true
	}
	if !pattern.IsObject() {
		return storage.Undefined, false
	}
	r := pattern.Object()
	literal, _, hasLiteral := r.RegExpLiteral()
	if !ascii && !hasLiteral {
		return storage.Undefined, false
	}
	re := q.UnmodifiedRegExpMatcher(r)
	if re == nil || !plainMatchResult(re) {
		return storage.Undefined, false
	}
	if lastIndex, _ := q.RegExpLastIndex(r); !lastIndex.IsNumber() {
		return storage.Undefined, false
	}
	flags := re.Flags()
	global, sticky := flags&regexp.FlagGlobal != 0, flags&regexp.FlagSticky != 0
	if sticky && !global {
		return storage.Undefined, false
	}
	if hasLiteral && len(literal) <= maxRegExpKernelBytes {
		maxMatches := 1
		if global {
			maxMatches = len(text) / len(literal)
		}
		if !shortReplacement(len(text), len(literal), len(rep), maxMatches) || !ascii && !wellFormedReplace(this, replacement) {
			return storage.Undefined, false
		}
		return replaceLiteralRegExp(q, r, this, text, literal, rep, ascii, global, sticky), true
	}
	if !ascii {
		return storage.Undefined, false
	}
	maxMatches := 1
	if global {
		maxMatches = len(text) + 1
	}
	if !shortReplacement(len(text), 0, len(rep), maxMatches) {
		return storage.Undefined, false
	}
	return replaceRegExp(q, r, re, this, text, rep, global), true
}

// wellFormedReplace reports whether s and its replacement text are well formed. Removing a match
// or inserting replacement text can join lone surrogates.
func wellFormedReplace(s, replacement storage.Value) bool {
	return s.IsWellFormed() && replacement.IsWellFormed()
}

// Limit the output before setting lastIndex or recording matches. Larger results and any
// invalid string length error are handled by the generic call.
func shortReplacement(subject, match, replacement, maxMatches int) bool {
	n := int64(subject) + int64(max(replacement-match, 0))*int64(maxMatches)
	return n <= min(storage.MaxStringLength, maxRegExpKernelBytes)
}

func replacedString(q Context, b []byte, ascii bool) storage.Value {
	if ascii {
		return q.NewASCIIStringBytes(b)
	}
	return q.NewString(wtf8.String(b))
}

func replacedText(q Context, s wtf8.String, ascii bool) storage.Value {
	if ascii {
		return q.NewASCIIString(s)
	}
	return q.NewString(s)
}

func replaceOnce(q Context, text wtf8.String, start, end int, rep wtf8.String, ascii bool) storage.Value {
	n := len(text) - (end - start) + len(rep)
	if n <= shortstrings.MaxBytes {
		var buf [shortstrings.MaxBytes]byte
		out := append(buf[:0], text[:start]...)
		out = append(out, rep...)
		out = append(out, text[end:]...)
		return replacedString(q, out, ascii)
	}
	var b strings.Builder
	b.Grow(n)
	b.WriteString(string(text[:start]))
	b.WriteString(string(rep))
	b.WriteString(string(text[end:]))
	return replacedText(q, wtf8.String(b.String()), ascii)
}

func literalReplaceCapacity(textLen, litLen, repLen int) int {
	if repLen <= litLen {
		return textLen
	}
	maxOut := textLen + (repLen-litLen)*(textLen/litLen)
	if maxOut <= 2*textLen {
		return maxOut
	}
	return textLen + 2*(repLen-litLen)
}

func recordLiteralMatch(q Context, r *storage.Object, s storage.Value, text wtf8.String, byteStart, byteEnd int) {
	start, end := byteStart, byteEnd
	if !s.IsASCII() {
		start = wtf8.Len(text[:byteStart])
		end = start + wtf8.Len(text[byteStart:byteEnd])
	}
	q.RecordRegExpMatch2(r, s, start, end)
}

func replaceLiteralRegExp(q Context, r *storage.Object, s storage.Value, text, literal, rep wtf8.String, ascii, global, sticky bool) storage.Value {
	gap := literalByteIndex(text, literal, sticky)
	if gap < 0 {
		if global {
			q.SetRegExpLastIndex(r, storage.Number(0))
		}
		return s
	}
	firstStart, firstEnd := gap, gap+len(literal)
	if !global {
		recordLiteralMatch(q, r, s, text, firstStart, firstEnd)
		return replaceOnce(q, text, firstStart, firstEnd, rep, ascii)
	}
	lastStart, next := firstStart, firstEnd
	gap = literalByteIndex(text[next:], literal, sticky)
	if gap < 0 {
		q.SetRegExpLastIndex(r, storage.Number(0))
		recordLiteralMatch(q, r, s, text, lastStart, next)
		return replaceOnce(q, text, firstStart, firstEnd, rep, ascii)
	}
	var b strings.Builder
	b.Grow(literalReplaceCapacity(len(text), len(literal), len(rep)))
	b.WriteString(string(text[:firstStart]))
	b.WriteString(string(rep))
	for {
		lastStart = next + gap
		b.WriteString(string(text[next:lastStart]))
		b.WriteString(string(rep))
		next = lastStart + len(literal)
		gap = literalByteIndex(text[next:], literal, sticky)
		if gap < 0 {
			break
		}
	}
	b.WriteString(string(text[next:]))
	q.SetRegExpLastIndex(r, storage.Number(0))
	recordLiteralMatch(q, r, s, text, lastStart, next)
	return replacedText(q, wtf8.String(b.String()), ascii)
}

func recordRegExpMatch(q Context, r *storage.Object, s storage.Value, groupCount int, caps []int, start, end int) {
	if groupCount == 0 {
		q.RecordRegExpMatch2(r, s, start, end)
		return
	}
	q.RecordRegExpMatch(r, s, caps)
}

func replaceRegExp(q Context, r *storage.Object, re *regexp.Regexp, s storage.Value, text, rep wtf8.String, global bool) storage.Value {
	m := &q.Realm.RegExpMatcher
	m.SetASCII(text, true)
	caps := re.Match(m, text, 0, q)
	if caps == nil {
		if global {
			q.SetRegExpLastIndex(r, storage.Number(0))
		}
		return s
	}
	firstStart, firstEnd := caps[0], caps[1]
	groupCount := re.GroupCount()
	if !global {
		recordRegExpMatch(q, r, s, groupCount, caps, firstStart, firstEnd)
		return replaceOnce(q, text, firstStart, firstEnd, rep, true)
	}
	var lastBuf [12]int
	var last []int
	if groupCount > 0 {
		if len(caps) <= len(lastBuf) {
			last = lastBuf[:len(caps)]
		} else {
			last = make([]int, len(caps))
		}
		copy(last, caps)
	}
	lastStart, next := firstStart, firstEnd
	pos := next
	if firstStart == next {
		pos++
	}
	if pos <= len(text) {
		caps = re.Match(m, text, pos, q)
	} else {
		caps = nil
	}
	if caps == nil {
		q.SetRegExpLastIndex(r, storage.Number(0))
		recordRegExpMatch(q, r, s, groupCount, last, lastStart, next)
		return replaceOnce(q, text, firstStart, firstEnd, rep, true)
	}
	var b strings.Builder
	b.Grow(max(len(text), len(text)-(firstEnd-firstStart)-(caps[1]-caps[0])+2*len(rep)))
	b.WriteString(string(text[:firstStart]))
	b.WriteString(string(rep))
	for {
		if groupCount > 0 {
			copy(last, caps)
		}
		lastStart = caps[0]
		b.WriteString(string(text[next:lastStart]))
		b.WriteString(string(rep))
		next = caps[1]
		pos = next
		if lastStart == next {
			pos++
		}
		if pos > len(text) {
			break
		}
		caps = re.Match(m, text, pos, q)
		if caps == nil {
			break
		}
	}
	b.WriteString(string(text[next:]))
	q.SetRegExpLastIndex(r, storage.Number(0))
	recordRegExpMatch(q, r, s, groupCount, last, lastStart, next)
	return q.NewASCIIString(wtf8.String(b.String()))
}

// regExpPattern is the pattern that a RegExp object had.
type regExpPattern struct {
	Source  wtf8.String
	Matcher *regexp.Regexp
}

// UnmodifiedPattern returns the pattern of r when [Context.UnmodifiedRegExpMatcher]
// accepts r. It reports false otherwise.
func UnmodifiedPattern(q Context, r *storage.Object) (regExpPattern, bool) {
	m := q.UnmodifiedRegExpMatcher(r)
	if m == nil {
		return regExpPattern{}, false
	}
	src, _ := r.RegExpOriginal()
	return regExpPattern{
		Source:  src,
		Matcher: m,
	}, true
}

// AdvanceStringIndex implements AdvanceStringIndex.
func AdvanceStringIndex(s storage.Value, index int64, unicode bool) int64 {
	if !unicode {
		return index + 1
	}
	n := int64(s.StringLength())
	if index+1 >= n {
		return index + 1
	}
	if u := s.UnitAt(int(index)); wtf8.IsHighSurrogate(rune(u)) {
		if lo := s.UnitAt(int(index) + 1); wtf8.IsLowSurrogate(rune(lo)) {
			return index + 2
		}
	}
	return index + 1
}

// Capture returns the capture i of caps in s, or undefined.
func Capture(q Context, s storage.Value, caps []int, i int) storage.Value {
	a, b := caps[2*i], caps[2*i+1]
	if a < 0 {
		return storage.Undefined
	}
	if a == 0 && b == s.StringLength() {
		return s
	}
	return q.Substring(s, a, b)
}

// SplitUnmodified returns the array of at most lim strings that splitting s by the matches of re
// makes, when [Context.UnmodifiedRegExpMatcher] accepts r. It reports false otherwise.
func SplitUnmodified(qx Context, r *storage.Object, re *regexp.Regexp, s storage.Value, lim uint32, unicodeMatching bool) (storage.Value, bool) {
	if qx.UnmodifiedRegExpMatcher(r) == nil {
		return storage.Undefined, false
	}
	size := s.StringLength()
	if size == 0 {
		// The splitter is sticky and its lastIndex is 0, so it can only match at 0.
		if caps := qx.FindRegExp(re, s, 0); caps != nil {
			qx.UpdateLegacyRegExpStaticProperties(s, caps)
			return storage.ObjectValue(qx.NewArray(nil)), true
		}
		return storage.ObjectValue(qx.NewArray([]storage.Value{s})), true
	}
	var out []storage.Value
	p, q := 0, 0
	for q < size {
		caps := qx.FindRegExp(re, s, q)
		if caps == nil || caps[0] >= size {
			break
		}
		qx.UpdateLegacyRegExpStaticProperties(s, caps)
		q = caps[0]
		end := caps[1]
		if end == p {
			q = int(AdvanceStringIndex(s, int64(q), unicodeMatching))
			continue
		}
		out = append(out, qx.Substring(s, p, q))
		if uint32(len(out)) == lim {
			return storage.ObjectValue(qx.NewArray(out)), true
		}
		p = end
		for i := 1; i < len(caps)/2; i++ {
			out = append(out, Capture(qx, s, caps, i))
			if uint32(len(out)) == lim {
				return storage.ObjectValue(qx.NewArray(out)), true
			}
		}
		q = p
	}
	out = append(out, qx.Substring(s, p, size))
	return storage.ObjectValue(qx.NewArray(out)), true
}
