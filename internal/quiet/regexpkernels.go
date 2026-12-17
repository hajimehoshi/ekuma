// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const maxRegExpKernelBytes = poll.Interval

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
	text := q.realm.CachedStr(s)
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
		q.recordRegExpMatch2(r, s, start, end)
		if q.discard {
			return storage.Undefined, true
		}
		return storage.ObjectValue(q.realm.NewLiteralMatchResult(matched, storage.Number(float64(start)), s)), true
	}
	ascii := q.realm.IsASCII(s)
	m := q.realm.RegExpMatcher()
	m.SetASCII(text, ascii)
	if !ascii && from > 0 && !s.IsShortString() {
		m.SetPosition(text, s.RawObject().Seek(q.realm, from))
	}
	caps, err := re.Match(q.realm, m, text, from)
	if err != nil {
		return storage.Undefined, false
	}
	if caps == nil {
		if stateful {
			q.SetRegExpLastIndex(r, storage.Number(0))
		}
		return storage.Null, true
	}
	if stateful {
		q.SetRegExpLastIndex(r, storage.Number(float64(caps[1])))
	}
	n := re.GroupCount()
	if n == 0 {
		q.recordRegExpMatch2(r, s, caps[0], caps[1])
		if q.discard {
			return storage.Undefined, true
		}
		return storage.ObjectValue(q.realm.NewLiteralMatchResult(q.LastMatchCapture(s, caps, 0), storage.Number(float64(caps[0])), s)), true
	}
	q.RecordRegExpMatch(r, s, caps)
	if q.discard {
		return storage.Undefined, true
	}
	index := storage.Number(float64(caps[0]))
	a, elems := q.realm.NewMatchResultStorage(n+1, index, s)
	for i := 0; i <= n; i++ {
		q.realm.PollAtIndex(int64(i))
		elems[i] = q.LastMatchCapture(s, caps, i)
	}
	return storage.ObjectValue(a), true
}

func RegExpTestKernel(q Context, this, s storage.Value) (storage.Value, bool) {
	if !this.IsObject() || !s.IsString() || s.StringByteLength() > maxRegExpKernelBytes {
		return storage.Undefined, false
	}
	r := this.Object()
	re := q.UnmodifiedRegExpMatcher(r)
	if re == nil {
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
			return storage.False, true
		}
		from = int(index)
	}
	text := q.realm.CachedStr(s)
	if literal, _, ok := r.RegExpLiteral(); ok && len(literal) <= maxRegExpKernelBytes {
		start, end := findLiteral(text, literal, s.IsASCII(), from, flags)
		if start < 0 {
			if stateful {
				q.SetRegExpLastIndex(r, storage.Number(0))
			}
			return storage.False, true
		}
		if stateful {
			q.SetRegExpLastIndex(r, storage.Number(float64(end)))
		}
		q.recordRegExpMatch2(r, s, start, end)
		return storage.True, true
	}
	ascii := q.realm.IsASCII(s)
	m := q.realm.RegExpMatcher()
	m.SetASCII(text, ascii)
	if !ascii && from > 0 && !s.IsShortString() {
		m.SetPosition(text, s.RawObject().Seek(q.realm, from))
	}
	caps, err := re.Match(q.realm, m, text, from)
	if err != nil {
		return storage.Undefined, false
	}
	if caps == nil {
		if stateful {
			q.SetRegExpLastIndex(r, storage.Number(0))
		}
		return storage.False, true
	}
	if stateful {
		q.SetRegExpLastIndex(r, storage.Number(float64(caps[1])))
	}
	recordRegExpMatch(q, r, s, re.GroupCount(), caps, caps[0], caps[1])
	return storage.True, true
}

func plainMatchResult(re *regexp.Regexp) bool {
	return len(re.Names()) == 0 && re.Flags()&regexp.FlagHasIndices == 0 && re.GroupCount() <= maxRegExpKernelBytes && int64(re.GroupCount())+1 <= storage.MaxValueSliceLen()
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
	start := from + wtf8.Len(nil, s[byteOffset:byteOffset+gap])
	return start, start + wtf8.Len(nil, literal)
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
	rep := q.realm.CachedStr(replacement)
	hasDollar := strings.IndexByte(string(rep), '$') >= 0
	ascii := this.IsASCII() && replacement.IsASCII()
	if hasDollar && !ascii {
		return storage.Undefined, false
	}
	text := q.realm.CachedStr(this)
	// Follow ECMA-262 #3009: primitive patterns do not consult @@replace, so String.prototype
	// and Object.prototype do not need to be checked here.
	if pattern.IsString() {
		if pattern.StringByteLength() > maxRegExpKernelBytes || !isWellFormedBounded(pattern) || !ascii && !wellFormedReplace(this, replacement) {
			return storage.Undefined, false
		}
		literal := q.realm.CachedStr(pattern)
		if !hasDollar && !shortReplacement(len(text), len(literal), len(rep), 1) {
			return storage.Undefined, false
		}
		if q.discard && !hasDollar {
			return storage.Undefined, true
		}
		start := strings.Index(string(text), string(literal))
		if start < 0 {
			return this, true
		}
		if hasDollar {
			return replaceOnceSubst(q, text, start, start+len(literal), nil, 0, rep)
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
		if hasDollar {
			return replaceLiteralRegExpSubst(q, r, this, text, literal, rep, global, sticky)
		}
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
	if hasDollar {
		if global && int64(len(text))*int64(len(rep)) > maxRegExpKernelBytes*4 {
			return storage.Undefined, false
		}
		return replaceRegExpSubst(q, r, re, this, text, rep, global)
	}
	maxMatches := 1
	if global {
		maxMatches = len(text) + 1
	}
	if !shortReplacement(len(text), 0, len(rep), maxMatches) {
		return storage.Undefined, false
	}
	return replaceRegExp(q, r, re, this, text, rep, global)
}

// isWellFormedBounded reports whether s is well formed and within maxRegExpKernelBytes.
func isWellFormedBounded(s storage.Value) bool {
	if s.IsShortString() {
		return shortstrings.IsWellFormed(s.ShortStringBits())
	}
	if s.StringByteLength() > maxRegExpKernelBytes {
		return false
	}
	return wtf8.IsWellFormed(nil, s.RawObject().String())
}

// wellFormedReplace reports whether s and its replacement text are well formed and within
// maxRegExpKernelBytes. Removing a match or inserting replacement text can join lone surrogates.
func wellFormedReplace(s, replacement storage.Value) bool {
	return isWellFormedBounded(s) && isWellFormedBounded(replacement)
}

// Limit the output before setting lastIndex or recording matches. Larger results and any
// invalid string length error are handled by the generic call.
func shortReplacement(subject, match, replacement, maxMatches int) bool {
	n := int64(subject) + int64(max(replacement-match, 0))*int64(maxMatches)
	return n <= min(limits.MaxStringLength, maxRegExpKernelBytes)
}

func replacedString(q Context, b []byte, ascii bool) storage.Value {
	if ascii {
		return q.newASCIIStringBytes(b)
	}
	return q.newStringBytes(b)
}

func replacedBuilder(q Context, b *strings.Builder, ascii bool) storage.Value {
	return q.newStringBuilder(b, ascii)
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
	return replacedBuilder(q, &b, ascii)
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
		start = wtf8.Len(q.realm, text[:byteStart])
		end = start + wtf8.Len(q.realm, text[byteStart:byteEnd])
	}
	q.recordRegExpMatch2(r, s, start, end)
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
		if q.discard {
			return storage.Undefined
		}
		return replaceOnce(q, text, firstStart, firstEnd, rep, ascii)
	}
	if q.discard {
		lastStart, next := firstStart, firstEnd
		for {
			gap = literalByteIndex(text[next:], literal, sticky)
			if gap < 0 {
				break
			}
			lastStart = next + gap
			next = lastStart + len(literal)
		}
		q.SetRegExpLastIndex(r, storage.Number(0))
		recordLiteralMatch(q, r, s, text, lastStart, next)
		return storage.Undefined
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
	return replacedBuilder(q, &b, ascii)
}

func recordRegExpMatch(q Context, r *storage.Object, s storage.Value, groupCount int, caps []int, start, end int) {
	if groupCount == 0 {
		q.recordRegExpMatch2(r, s, start, end)
		return
	}
	q.RecordRegExpMatch(r, s, caps)
}

func snapshotRegExpMatch(dst *storage.LegacyRegExpMatch, groupCount int, caps []int) {
	if groupCount == 0 {
		dst.Set2(caps[0], caps[1])
		return
	}
	dst.Set(caps)
}

func replaceRegExp(q Context, r *storage.Object, re *regexp.Regexp, s storage.Value, text, rep wtf8.String, global bool) (storage.Value, bool) {
	m := q.realm.RegExpMatcher()
	m.SetASCII(text, true)
	caps, err := re.Match(q.realm, m, text, 0)
	if err != nil {
		return storage.Undefined, false
	}
	if caps == nil {
		if global {
			q.SetRegExpLastIndex(r, storage.Number(0))
		}
		return s, true
	}
	firstStart, firstEnd := caps[0], caps[1]
	groupCount := re.GroupCount()
	if !global {
		recordRegExpMatch(q, r, s, groupCount, caps, firstStart, firstEnd)
		if q.discard {
			return storage.Undefined, true
		}
		return replaceOnce(q, text, firstStart, firstEnd, rep, true), true
	}
	var lastMatch storage.LegacyRegExpMatch
	snapshotRegExpMatch(&lastMatch, groupCount, caps)
	next := firstEnd
	pos := next
	if firstStart == next {
		pos++
	}
	if q.discard {
		for pos <= len(text) {
			m.SetASCII(text, true)
			caps, err = re.Match(q.realm, m, text, pos)
			if err != nil {
				return storage.Undefined, false
			}
			if caps == nil {
				break
			}
			snapshotRegExpMatch(&lastMatch, groupCount, caps)
			pos = caps[1]
			if caps[0] == pos {
				pos++
			}
		}
		q.SetRegExpLastIndex(r, storage.Number(0))
		q.recordRegExpMatchSnapshot(r, s, &lastMatch)
		return storage.Undefined, true
	}
	if pos <= len(text) {
		m.SetASCII(text, true)
		caps, err = re.Match(q.realm, m, text, pos)
		if err != nil {
			return storage.Undefined, false
		}
	} else {
		caps = nil
	}
	if caps == nil {
		q.SetRegExpLastIndex(r, storage.Number(0))
		q.recordRegExpMatchSnapshot(r, s, &lastMatch)
		return replaceOnce(q, text, firstStart, firstEnd, rep, true), true
	}
	var b strings.Builder
	b.Grow(max(len(text), len(text)-(firstEnd-firstStart)-(caps[1]-caps[0])+2*len(rep)))
	b.WriteString(string(text[:firstStart]))
	b.WriteString(string(rep))
	for {
		snapshotRegExpMatch(&lastMatch, groupCount, caps)
		lastStart := caps[0]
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
		m.SetASCII(text, true)
		caps, err = re.Match(q.realm, m, text, pos)
		if err != nil {
			return storage.Undefined, false
		}
		if caps == nil {
			break
		}
	}
	b.WriteString(string(text[next:]))
	q.SetRegExpLastIndex(r, storage.Number(0))
	q.recordRegExpMatchSnapshot(r, s, &lastMatch)
	return replacedBuilder(q, &b, true), true
}

func writeLimitedASCII(b *strings.Builder, s wtf8.String) bool {
	if len(s) > maxRegExpKernelBytes-b.Len() {
		return false
	}
	b.WriteString(string(s))
	return true
}

// appendSubstitutionASCII expands ECMAScript GetSubstitution for ASCII subject and template
// with no named capturing groups, returning false if the output exceeds maxRegExpKernelBytes.
func appendSubstitutionASCII(b *strings.Builder, text wtf8.String, start, end int, caps []int, groupCount int, template wtf8.String) bool {
	for i := 0; i < len(template); {
		if template[i] != '$' || i+1 >= len(template) {
			j := strings.IndexByte(string(template[i+1:]), '$')
			if j < 0 {
				return writeLimitedASCII(b, template[i:])
			}
			if !writeLimitedASCII(b, template[i:i+1+j]) {
				return false
			}
			i += 1 + j
			continue
		}
		switch next := template[i+1]; {
		case next == '$':
			if !writeLimitedASCII(b, "$") {
				return false
			}
			i += 2
		case next == '&':
			if !writeLimitedASCII(b, text[start:end]) {
				return false
			}
			i += 2
		case next == '`':
			if !writeLimitedASCII(b, text[:start]) {
				return false
			}
			i += 2
		case next == '\'':
			if !writeLimitedASCII(b, text[end:]) {
				return false
			}
			i += 2
		case next >= '0' && next <= '9':
			digits := 1
			index := int(next - '0')
			if i+2 < len(template) && template[i+2] >= '0' && template[i+2] <= '9' {
				digits = 2
				index = index*10 + int(template[i+2]-'0')
			}
			if index > groupCount && digits == 2 {
				digits = 1
				index = int(next - '0')
			}
			if index >= 1 && index <= groupCount {
				if cs := caps[2*index]; cs >= 0 {
					if !writeLimitedASCII(b, text[cs:caps[2*index+1]]) {
						return false
					}
				}
			} else {
				if !writeLimitedASCII(b, template[i:i+1+digits]) {
					return false
				}
			}
			i += 1 + digits
		default:
			if !writeLimitedASCII(b, "$") {
				return false
			}
			i++
		}
	}
	return true
}

// substLenASCII computes the byte length of ECMAScript GetSubstitution for ASCII subject and
// template with no named capturing groups, returning false if it exceeds remain.
func substLenASCII(text wtf8.String, start, end int, caps []int, groupCount int, template wtf8.String, remain int) (int, bool) {
	out := 0
	add := func(n int) bool {
		if n > remain-out {
			return false
		}
		out += n
		return true
	}
	for i := 0; i < len(template); {
		if template[i] != '$' || i+1 >= len(template) {
			j := strings.IndexByte(string(template[i+1:]), '$')
			if j < 0 {
				if !add(len(template) - i) {
					return 0, false
				}
				return out, true
			}
			if !add(1 + j) {
				return 0, false
			}
			i += 1 + j
			continue
		}
		switch next := template[i+1]; {
		case next == '$':
			if !add(1) {
				return 0, false
			}
			i += 2
		case next == '&':
			if !add(end - start) {
				return 0, false
			}
			i += 2
		case next == '`':
			if !add(start) {
				return 0, false
			}
			i += 2
		case next == '\'':
			if !add(len(text) - end) {
				return 0, false
			}
			i += 2
		case next >= '0' && next <= '9':
			digits := 1
			index := int(next - '0')
			if i+2 < len(template) && template[i+2] >= '0' && template[i+2] <= '9' {
				digits = 2
				index = index*10 + int(template[i+2]-'0')
			}
			if index > groupCount && digits == 2 {
				digits = 1
				index = int(next - '0')
			}
			if index >= 1 && index <= groupCount {
				if cs := caps[2*index]; cs >= 0 {
					if !add(caps[2*index+1] - cs) {
						return 0, false
					}
				}
			} else {
				if !add(1 + digits) {
					return 0, false
				}
			}
			i += 1 + digits
		default:
			if !add(1) {
				return 0, false
			}
			i++
		}
	}
	return out, true
}

func replaceOnceSubst(q Context, text wtf8.String, start, end int, caps []int, groupCount int, rep wtf8.String) (storage.Value, bool) {
	if q.discard {
		remain := maxRegExpKernelBytes - start - (len(text) - end)
		if remain < 0 {
			return storage.Undefined, false
		}
		if _, ok := substLenASCII(text, start, end, caps, groupCount, rep, remain); !ok {
			return storage.Undefined, false
		}
		return storage.Undefined, true
	}
	var b strings.Builder
	b.Grow(len(text))
	if !writeLimitedASCII(&b, text[:start]) ||
		!appendSubstitutionASCII(&b, text, start, end, caps, groupCount, rep) ||
		!writeLimitedASCII(&b, text[end:]) {
		return storage.Undefined, false
	}
	return replacedBuilder(q, &b, true), true
}

func replaceLiteralRegExpSubst(q Context, r *storage.Object, s storage.Value, text, literal, rep wtf8.String, global, sticky bool) (storage.Value, bool) {
	gap := literalByteIndex(text, literal, sticky)
	if gap < 0 {
		if global {
			q.SetRegExpLastIndex(r, storage.Number(0))
		}
		return s, true
	}
	firstStart, firstEnd := gap, gap+len(literal)
	if !global {
		v, ok := replaceOnceSubst(q, text, firstStart, firstEnd, nil, 0, rep)
		if !ok {
			return storage.Undefined, false
		}
		q.recordRegExpMatch2(r, s, firstStart, firstEnd)
		return v, true
	}
	if q.discard {
		remain := maxRegExpKernelBytes - firstStart
		if remain < 0 {
			return storage.Undefined, false
		}
		n, ok := substLenASCII(text, firstStart, firstEnd, nil, 0, rep, remain)
		if !ok {
			return storage.Undefined, false
		}
		remain -= n
		lastStart, next := firstStart, firstEnd
		for {
			gap = literalByteIndex(text[next:], literal, sticky)
			if gap < 0 {
				break
			}
			lastStart = next + gap
			if remain -= lastStart - next; remain < 0 {
				return storage.Undefined, false
			}
			next = lastStart + len(literal)
			n, ok = substLenASCII(text, lastStart, next, nil, 0, rep, remain)
			if !ok {
				return storage.Undefined, false
			}
			remain -= n
		}
		if len(text)-next > remain {
			return storage.Undefined, false
		}
		q.SetRegExpLastIndex(r, storage.Number(0))
		q.recordRegExpMatch2(r, s, lastStart, next)
		return storage.Undefined, true
	}
	var b strings.Builder
	b.Grow(len(text))
	lastStart, next := firstStart, firstEnd
	if !writeLimitedASCII(&b, text[:firstStart]) || !appendSubstitutionASCII(&b, text, firstStart, firstEnd, nil, 0, rep) {
		return storage.Undefined, false
	}
	for {
		gap = literalByteIndex(text[next:], literal, sticky)
		if gap < 0 {
			break
		}
		lastStart = next + gap
		if !writeLimitedASCII(&b, text[next:lastStart]) {
			return storage.Undefined, false
		}
		next = lastStart + len(literal)
		if !appendSubstitutionASCII(&b, text, lastStart, next, nil, 0, rep) {
			return storage.Undefined, false
		}
	}
	if !writeLimitedASCII(&b, text[next:]) {
		return storage.Undefined, false
	}
	q.SetRegExpLastIndex(r, storage.Number(0))
	q.recordRegExpMatch2(r, s, lastStart, next)
	return replacedBuilder(q, &b, true), true
}

func replaceRegExpSubst(q Context, r *storage.Object, re *regexp.Regexp, s storage.Value, text, rep wtf8.String, global bool) (storage.Value, bool) {
	m := q.realm.RegExpMatcher()
	m.SetASCII(text, true)
	caps, err := re.Match(q.realm, m, text, 0)
	if err != nil {
		return storage.Undefined, false
	}
	if caps == nil {
		if global {
			q.SetRegExpLastIndex(r, storage.Number(0))
		}
		return s, true
	}
	firstStart, firstEnd := caps[0], caps[1]
	groupCount := re.GroupCount()
	if !global {
		v, ok := replaceOnceSubst(q, text, firstStart, firstEnd, caps, groupCount, rep)
		if !ok {
			return storage.Undefined, false
		}
		recordRegExpMatch(q, r, s, groupCount, caps, firstStart, firstEnd)
		return v, true
	}
	var lastMatch storage.LegacyRegExpMatch
	snapshotRegExpMatch(&lastMatch, groupCount, caps)
	if q.discard {
		remain := maxRegExpKernelBytes - firstStart
		if remain < 0 {
			return storage.Undefined, false
		}
		n, ok := substLenASCII(text, firstStart, firstEnd, caps, groupCount, rep, remain)
		if !ok {
			return storage.Undefined, false
		}
		remain -= n
		lastStart, next := firstStart, firstEnd
		for {
			pos := next
			if lastStart == next {
				pos++
			}
			if pos > len(text) {
				break
			}
			m.SetASCII(text, true)
			caps, err = re.Match(q.realm, m, text, pos)
			if err != nil {
				return storage.Undefined, false
			}
			if caps == nil {
				break
			}
			lastStart = caps[0]
			if remain -= lastStart - next; remain < 0 {
				return storage.Undefined, false
			}
			next = caps[1]
			n, ok = substLenASCII(text, lastStart, next, caps, groupCount, rep, remain)
			if !ok {
				return storage.Undefined, false
			}
			remain -= n
			snapshotRegExpMatch(&lastMatch, groupCount, caps)
		}
		if len(text)-next > remain {
			return storage.Undefined, false
		}
		q.SetRegExpLastIndex(r, storage.Number(0))
		q.recordRegExpMatchSnapshot(r, s, &lastMatch)
		return storage.Undefined, true
	}
	var b strings.Builder
	b.Grow(len(text))
	lastStart, next := firstStart, firstEnd
	if !writeLimitedASCII(&b, text[:firstStart]) || !appendSubstitutionASCII(&b, text, firstStart, firstEnd, caps, groupCount, rep) {
		return storage.Undefined, false
	}
	for {
		pos := next
		if lastStart == next {
			pos++
		}
		if pos > len(text) {
			break
		}
		m.SetASCII(text, true)
		caps, err = re.Match(q.realm, m, text, pos)
		if err != nil {
			return storage.Undefined, false
		}
		if caps == nil {
			break
		}
		lastStart = caps[0]
		if !writeLimitedASCII(&b, text[next:lastStart]) {
			return storage.Undefined, false
		}
		next = caps[1]
		if !appendSubstitutionASCII(&b, text, lastStart, next, caps, groupCount, rep) {
			return storage.Undefined, false
		}
		snapshotRegExpMatch(&lastMatch, groupCount, caps)
	}
	if !writeLimitedASCII(&b, text[next:]) {
		return storage.Undefined, false
	}
	q.SetRegExpLastIndex(r, storage.Number(0))
	q.recordRegExpMatchSnapshot(r, s, &lastMatch)
	return replacedBuilder(q, &b, true), true
}

// UnmodifiedPattern returns the source and matcher of r when [Context.UnmodifiedRegExpMatcher]
// accepts r. It reports false otherwise.
func UnmodifiedPattern(q Context, r *storage.Object) (wtf8.String, *regexp.Regexp, bool) {
	m := q.UnmodifiedRegExpMatcher(r)
	if m == nil {
		return "", nil, false
	}
	src, _ := r.RegExpOriginal()
	return src, m, true
}

// AdvanceStringIndex implements AdvanceStringIndex.
func AdvanceStringIndex(poller poll.Poller, s storage.Value, index int64, unicode bool) int64 {
	if !unicode {
		return index + 1
	}
	n := int64(s.StringLength())
	if index+1 >= n {
		return index + 1
	}
	if u := s.UnitAt(poller, int(index)); wtf8.IsHighSurrogate(rune(u)) {
		if lo := s.UnitAt(poller, int(index)+1); wtf8.IsLowSurrogate(rune(lo)) {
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
	return q.substring(s, a, b)
}

// StringSplitKernel is the 1-argument fast path for String.prototype.split with an unmodified RegExp.
func StringSplitKernel(q Context, this, sep storage.Value) (storage.Value, bool) {
	if !this.IsString() || !sep.IsObject() || this.StringByteLength() > maxRegExpKernelBytes {
		return storage.Undefined, false
	}
	r := sep.Object()
	re := q.UnmodifiedRegExpMatcher(r)
	if re == nil {
		return storage.Undefined, false
	}
	v, res := SplitUnmodified(q, r, re, this, ^uint32(0), re.Flags()&(regexp.FlagUnicode|regexp.FlagUnicodeSets) != 0)
	return v, res == storage.FastOK
}

// StringMatchKernel is the 1-argument fast path for String.prototype.match with an unmodified RegExp.
func StringMatchKernel(q Context, this, pat storage.Value) (storage.Value, bool) {
	if !this.IsString() || !pat.IsObject() || this.StringByteLength() > maxRegExpKernelBytes {
		return storage.Undefined, false
	}
	r := pat.Object()
	re := q.UnmodifiedRegExpMatcher(r)
	if re == nil || !plainMatchResult(re) {
		return storage.Undefined, false
	}
	if lastIndex, ok := q.RegExpLastIndex(r); !ok || !lastIndex.IsNumber() {
		return storage.Undefined, false
	}
	flags := re.Flags()
	if flags&regexp.FlagGlobal == 0 {
		return RegExpExecKernel(q, pat, this)
	}
	// An empty pattern can match at every position, including the end.
	size := this.StringLength()
	if int64(size) >= storage.MaxValueSliceLen() {
		return storage.Undefined, false
	}
	text := q.realm.CachedStr(this)
	ascii := this.IsASCII()
	unicodeMatching := flags&(regexp.FlagUnicode|regexp.FlagUnicodeSets) != 0
	m := q.realm.RegExpMatcher()
	groupCount := re.GroupCount()
	var out []storage.Value
	var lastMatch storage.LegacyRegExpMatch
	var curPos wtf8.Pos
	var hasCurPos bool
	for pos := 0; pos <= size; {
		m.SetASCII(text, ascii)
		if !ascii && pos > 0 {
			if hasCurPos && curPos.Unit == pos {
				m.SetPosition(text, curPos)
			} else if hasCurPos && pos > curPos.Unit && pos-curPos.Unit <= 2 {
				curPos = wtf8.Seek(text, curPos, pos)
				m.SetPosition(text, curPos)
			} else if !this.IsShortString() {
				curPos = this.RawObject().Seek(q.realm, pos)
				hasCurPos = true
				m.SetPosition(text, curPos)
			}
		}
		caps, err := re.Match(q.realm, m, text, pos)
		if err != nil {
			return storage.Undefined, false
		}
		if caps == nil {
			break
		}
		if !ascii {
			_, curPos = m.Span(0)
			hasCurPos = true
		}
		snapshotRegExpMatch(&lastMatch, groupCount, caps)
		if !q.discard {
			out = append(out, q.LastMatchCapture(this, caps, 0))
		}
		pos = caps[1]
		if caps[0] == pos {
			pos = int(AdvanceStringIndex(q.realm, this, int64(pos), unicodeMatching))
		}
	}
	q.SetRegExpLastIndex(r, storage.Number(0))
	if lastMatch.HasMatch() {
		q.recordRegExpMatchSnapshot(r, this, &lastMatch)
	}
	if q.discard {
		return storage.Undefined, true
	}
	if !lastMatch.HasMatch() {
		return storage.Null, true
	}
	return storage.ObjectValue(q.newArray(out)), true
}

// SplitUnmodified returns the array of at most lim strings that splitting s by the matches of re
// makes, when [Context.UnmodifiedRegExpMatcher] accepts r. It returns [storage.FastOverflow] when
// the result would exceed [storage.MaxValueSliceLen], or [storage.FastDeclined] otherwise.
func SplitUnmodified(qx Context, r *storage.Object, re *regexp.Regexp, s storage.Value, lim uint32, unicodeMatching bool) (storage.Value, storage.FastResult) {
	if qx.UnmodifiedRegExpMatcher(r) == nil {
		return storage.Undefined, storage.FastDeclined
	}
	maxLen := storage.MaxValueSliceLen()
	size := s.StringLength()
	if size == 0 {
		// The splitter is sticky and its lastIndex is 0, so it can only match at 0.
		caps, err := qx.findRegExp(re, s, 0)
		if err != nil {
			return storage.Undefined, storage.FastDeclined
		}
		if caps != nil {
			qx.UpdateLegacyRegExpStaticProperties(s, caps)
			if qx.discard {
				return storage.Undefined, storage.FastOK
			}
			return storage.ObjectValue(qx.newArray(nil)), storage.FastOK
		}
		if maxLen < 1 {
			return storage.Undefined, storage.FastOverflow
		}
		if qx.discard {
			return storage.Undefined, storage.FastOK
		}
		return storage.ObjectValue(qx.newArray([]storage.Value{s})), storage.FastOK
	}
	if qx.discard {
		var count uint64
		var pacer poll.Pacer
		var lastMatch storage.LegacyRegExpMatch
		p, q := 0, 0
		for q < size {
			pacer.Step(&qx.realm.Poller)
			caps, err := qx.findRegExpBeforeEnd(re, s, q)
			if err != nil {
				return storage.Undefined, storage.FastDeclined
			}
			if caps == nil || caps[0] >= size {
				break
			}
			lastMatch.Set(caps)
			q = caps[0]
			end := caps[1]
			if end == p {
				q = int(AdvanceStringIndex(qx.realm, s, int64(q), unicodeMatching))
				continue
			}
			if int64(count) >= maxLen {
				return storage.Undefined, storage.FastOverflow
			}
			count++
			if count == uint64(lim) {
				qx.realm.UpdateLegacyRegExpStaticPropertiesMatch(s, &lastMatch)
				return storage.Undefined, storage.FastOK
			}
			p = end
			if ng := uint64(len(caps)/2 - 1); ng > 0 {
				add := min(ng, uint64(lim)-count)
				if int64(add) > maxLen-int64(count) {
					return storage.Undefined, storage.FastOverflow
				}
				count += add
				if count == uint64(lim) {
					qx.realm.UpdateLegacyRegExpStaticPropertiesMatch(s, &lastMatch)
					return storage.Undefined, storage.FastOK
				}
			}
			q = p
		}
		if int64(count) >= maxLen {
			return storage.Undefined, storage.FastOverflow
		}
		if lastMatch.HasMatch() {
			qx.realm.UpdateLegacyRegExpStaticPropertiesMatch(s, &lastMatch)
		}
		return storage.Undefined, storage.FastOK
	}
	var out []storage.Value
	var pacer poll.Pacer
	var lastMatch storage.LegacyRegExpMatch
	p, q := 0, 0
	for q < size {
		pacer.Step(&qx.realm.Poller)
		caps, err := qx.findRegExpBeforeEnd(re, s, q)
		if err != nil {
			return storage.Undefined, storage.FastDeclined
		}
		if caps == nil || caps[0] >= size {
			break
		}
		lastMatch.Set(caps)
		q = caps[0]
		end := caps[1]
		if end == p {
			q = int(AdvanceStringIndex(qx.realm, s, int64(q), unicodeMatching))
			continue
		}
		var ok bool
		if out, ok = storage.AppendValue(out, qx.substring(s, p, q)); !ok {
			return storage.Undefined, storage.FastOverflow
		}
		if uint32(len(out)) == lim {
			qx.realm.UpdateLegacyRegExpStaticPropertiesMatch(s, &lastMatch)
			return storage.ObjectValue(qx.newArray(out)), storage.FastOK
		}
		p = end
		for i := 1; i < len(caps)/2; i++ {
			pacer.Step(&qx.realm.Poller)
			if out, ok = storage.AppendValue(out, Capture(qx, s, caps, i)); !ok {
				return storage.Undefined, storage.FastOverflow
			}
			if uint32(len(out)) == lim {
				qx.realm.UpdateLegacyRegExpStaticPropertiesMatch(s, &lastMatch)
				return storage.ObjectValue(qx.newArray(out)), storage.FastOK
			}
		}
		q = p
	}
	var ok bool
	if out, ok = storage.AppendValue(out, qx.substring(s, p, size)); !ok {
		return storage.Undefined, storage.FastOverflow
	}
	if lastMatch.HasMatch() {
		qx.realm.UpdateLegacyRegExpStaticPropertiesMatch(s, &lastMatch)
	}
	return storage.ObjectValue(qx.newArray(out)), storage.FastOK
}
