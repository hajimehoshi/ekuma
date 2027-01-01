// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	"github.com/hajimehoshi/ekuma/internal/xstrings"
)

const maxRegExpKernelBytes = poll.Interval

func cachedString(q Context, s heap.Value) wtf8.String {
	if heap.ValueIsShortString(s) {
		return heap.RealmCachedStr(q.realm, s)
	}
	return heap.ValueRawObject(s).String()
}

func RegExpExecKernel(q Context, this, s heap.Value) (heap.Value, bool) {
	if !this.IsObject() || !s.IsString() || s.StringByteLength() > maxRegExpKernelBytes {
		return heap.Undefined, false
	}
	r := this.Object()
	re := r.RegExpMatcher()
	if re == nil {
		return heap.Undefined, false
	}
	flags := re.Flags()
	if literal, matched, ok := r.RegExpLiteral(); ok && len(literal) <= maxRegExpKernelBytes {
		if flags&regexp.FlagHasIndices != 0 {
			return heap.Undefined, false
		}
		lastIndex, ok := q.RegExpLastIndex(r)
		if !ok || !lastIndex.IsNumber() {
			return heap.Undefined, false
		}
		text := cachedString(q, s)
		if flags&(regexp.FlagGlobal|regexp.FlagSticky) == 0 {
			var gap int
			if len(literal) <= xstrings.ShortSub {
				//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB) and xstrings.ShortSub (32)
				gap = strings.Index(string(text), string(literal))
			} else {
				gap = xstrings.Index(&q.realm.Poller, text, literal)
			}
			if gap < 0 {
				q.ChargeWork(max(1, len(text)))
				return heap.Null, true
			}
			var start, end int
			scanned := gap + len(literal)
			if heap.RealmIsASCII(q.realm, s) {
				start = gap
				end = gap + len(literal)
			} else {
				if gap > 0 {
					start = wtf8.Len(&q.realm.Poller, text[:gap])
					scanned += gap
				}
				end = start + heap.RealmStringLength(q.realm, matched)
			}
			q.ChargeWork(max(1, scanned))
			q.recordRegExpMatch2(r, s, start, end)
			if q.discard {
				return heap.Undefined, true
			}
			return heap.ObjectValue(q.realm.NewLiteralMatchResult(matched, heap.Number(float64(start)), s)), true
		}
		index := numconv.ToLength(lastIndex.Number())
		if index > 0 && index > int64(heap.RealmStringLength(q.realm, s)) {
			q.SetRegExpLastIndex(r, heap.Number(0))
			return heap.Null, true
		}
		from := limits.NarrowInt(index)
		start, end, scanned := findLiteral(q, s, text, literal, heap.RealmStringLength(q.realm, matched), heap.RealmIsASCII(q.realm, s), from, flags)
		q.ChargeWork(scanned)
		if start < 0 {
			q.SetRegExpLastIndex(r, heap.Number(0))
			return heap.Null, true
		}
		q.SetRegExpLastIndex(r, heap.Number(float64(end)))
		q.recordRegExpMatch2(r, s, start, end)
		if q.discard {
			return heap.Undefined, true
		}
		return heap.ObjectValue(q.realm.NewLiteralMatchResult(matched, heap.Number(float64(start)), s)), true
	}
	if !plainMatchResult(re) {
		return heap.Undefined, false
	}
	lastIndex, ok := q.RegExpLastIndex(r)
	if !ok || !lastIndex.IsNumber() {
		return heap.Undefined, false
	}
	stateful := flags&(regexp.FlagGlobal|regexp.FlagSticky) != 0
	var from int
	if stateful {
		index := numconv.ToLength(lastIndex.Number())
		if index > 0 && index > int64(heap.RealmStringLength(q.realm, s)) {
			q.SetRegExpLastIndex(r, heap.Number(0))
			return heap.Null, true
		}
		from = limits.NarrowInt(index)
	}
	text := cachedString(q, s)
	sticky := flags&regexp.FlagSticky != 0
	ascii := heap.RealmIsASCII(q.realm, s)
	m := heap.SpaceRegExpMatcher(q.realm.Space)
	if !ascii && from > 0 && !heap.ValueIsShortString(s) {
		m.SetPosition(text, heap.ObjectSeek(heap.ValueRawObject(s), q.realm, from))
	}
	m.SetASCII(text, ascii)
	caps, err := re.Match(q.realm, m, text, from)
	if err != nil {
		return heap.Undefined, false
	}
	if caps == nil {
		chargeRegExpScan(q, len(text), from, 0, false, sticky)
		if stateful {
			q.SetRegExpLastIndex(r, heap.Number(0))
		}
		return heap.Null, true
	}
	chargeRegExpScan(q, len(text), from, caps[1], true, sticky)
	if stateful {
		q.SetRegExpLastIndex(r, heap.Number(float64(caps[1])))
	}
	n := re.GroupCount()
	if n == 0 {
		q.recordRegExpMatch2(r, s, caps[0], caps[1])
		if q.discard {
			return heap.Undefined, true
		}
		return heap.ObjectValue(q.realm.NewLiteralMatchResult(q.LastMatchCapture(s, caps, 0), heap.Number(float64(caps[0])), s)), true
	}
	q.RecordRegExpMatch(r, s, caps)
	if q.discard {
		return heap.Undefined, true
	}
	index := heap.Number(float64(caps[0]))
	a, elems := heap.RealmNewMatchResultStorage(q.realm, n+1, index, s)
	for i := 0; i <= n; i++ {
		heap.PollerPollAtIndex(&q.realm.Space.Poller, int64(i))
		elems[i] = q.LastMatchCapture(s, caps, i)
	}
	heap.PollerFinishPollAt(&q.realm.Space.Poller, int64(n+1))
	return heap.ObjectValue(a), true
}

func RegExpTestKernel(q Context, this, s heap.Value) (heap.Value, bool) {
	if !this.IsObject() || !s.IsString() || s.StringByteLength() > maxRegExpKernelBytes {
		return heap.Undefined, false
	}
	r := this.Object()
	re := q.UnmodifiedRegExpMatcher(r)
	if re == nil {
		return heap.Undefined, false
	}
	lastIndex, ok := q.RegExpLastIndex(r)
	if !ok || !lastIndex.IsNumber() {
		return heap.Undefined, false
	}
	flags := re.Flags()
	stateful := flags&(regexp.FlagGlobal|regexp.FlagSticky) != 0
	var from int
	if stateful {
		index := numconv.ToLength(lastIndex.Number())
		if index > 0 && index > int64(heap.RealmStringLength(q.realm, s)) {
			q.SetRegExpLastIndex(r, heap.Number(0))
			return heap.False, true
		}
		from = limits.NarrowInt(index)
	}
	text := cachedString(q, s)
	sticky := flags&regexp.FlagSticky != 0
	if literal, matched, ok := r.RegExpLiteral(); ok && len(literal) <= maxRegExpKernelBytes {
		if !stateful {
			var gap int
			if len(literal) <= xstrings.ShortSub {
				//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB) and xstrings.ShortSub (32)
				gap = strings.Index(string(text), string(literal))
			} else {
				gap = xstrings.Index(&q.realm.Poller, text, literal)
			}
			if gap < 0 {
				q.ChargeWork(max(1, len(text)))
				return heap.False, true
			}
			var start, end int
			scanned := gap + len(literal)
			if heap.RealmIsASCII(q.realm, s) {
				start = gap
				end = gap + len(literal)
			} else {
				if gap > 0 {
					start = wtf8.Len(&q.realm.Poller, text[:gap])
					scanned += gap
				}
				end = start + heap.RealmStringLength(q.realm, matched)
			}
			q.ChargeWork(max(1, scanned))
			q.recordRegExpMatch2(r, s, start, end)
			return heap.True, true
		}
		start, end, scanned := findLiteral(q, s, text, literal, heap.RealmStringLength(q.realm, matched), heap.RealmIsASCII(q.realm, s), from, flags)
		q.ChargeWork(scanned)
		if start < 0 {
			q.SetRegExpLastIndex(r, heap.Number(0))
			return heap.False, true
		}
		q.SetRegExpLastIndex(r, heap.Number(float64(end)))
		q.recordRegExpMatch2(r, s, start, end)
		return heap.True, true
	}
	ascii := heap.RealmIsASCII(q.realm, s)
	m := heap.SpaceRegExpMatcher(q.realm.Space)
	if !ascii && from > 0 && !heap.ValueIsShortString(s) {
		m.SetPosition(text, heap.ObjectSeek(heap.ValueRawObject(s), q.realm, from))
	}
	m.SetASCII(text, ascii)
	caps, err := re.Match(q.realm, m, text, from)
	if err != nil {
		return heap.Undefined, false
	}
	if caps == nil {
		chargeRegExpScan(q, len(text), from, 0, false, sticky)
		if stateful {
			q.SetRegExpLastIndex(r, heap.Number(0))
		}
		return heap.False, true
	}
	chargeRegExpScan(q, len(text), from, caps[1], true, sticky)
	if stateful {
		q.SetRegExpLastIndex(r, heap.Number(float64(caps[1])))
	}
	recordRegExpMatch(q, r, s, re.GroupCount(), caps, caps[0], caps[1])
	return heap.True, true
}

func chargeRegExpScan(q Context, textLen, from, end int, matched, sticky bool) {
	if matched {
		q.ChargeWork(max(1, end-from))
		return
	}
	if sticky {
		q.ChargeWork(1)
		return
	}
	q.ChargeWork(max(1, textLen-from))
}

func plainMatchResult(re *regexp.Regexp) bool {
	return len(re.Names()) == 0 && re.Flags()&regexp.FlagHasIndices == 0 && re.GroupCount() <= maxRegExpKernelBytes && int64(re.GroupCount())+1 <= heap.MaxValueSliceLen()
}

// findLiteral returns the UTF-16 span of the match (or -1, -1 on a miss) and the byte work scanned.
func findLiteral(q Context, subject heap.Value, s, literal wtf8.String, literalUnits int, ascii bool, from int, flags regexp.Flags) (int, int, int) {
	sticky := flags&regexp.FlagSticky != 0
	byteOffset := from
	if !ascii && from > 0 {
		var pos wtf8.Pos
		if heap.ValueIsShortString(subject) {
			pos = wtf8.Seek(s, wtf8.Pos{}, from)
		} else {
			pos = heap.ObjectSeek(heap.ValueRawObject(subject), q.realm, from)
		}
		byteOffset = pos.Byte
		if pos.Low {
			switch {
			case flags&(regexp.FlagUnicode|regexp.FlagUnicodeSets) != 0:
				from--
			case sticky:
				return -1, -1, 1
			default:
				// A whole literal cannot start with the low half of the code point.
				from++
				byteOffset += 4
			}
		}
	}
	rest := s[byteOffset:]
	var gap int
	if sticky || len(literal) <= xstrings.ShortSub {
		gap = literalByteIndex(rest, literal, sticky)
	} else {
		gap = xstrings.Index(&q.realm.Poller, rest, literal)
	}
	if gap < 0 {
		var scanBytes int
		if len(rest) >= len(literal) {
			if sticky {
				scanBytes = len(literal)
			} else {
				scanBytes = len(rest)
			}
		}
		return -1, -1, max(1, scanBytes)
	}
	scanned := gap + len(literal)
	if ascii {
		start := from + gap
		return start, start + len(literal), max(1, scanned)
	}
	start := from
	if gap > 0 {
		start += wtf8.Len(&q.realm.Poller, rest[:gap])
		scanned += gap
	}
	return start, start + literalUnits, max(1, scanned)
}

// literalByteIndex searches s for literal. Callers guarantee len(s) <= maxRegExpKernelBytes
// and, when !sticky, len(literal) <= xstrings.ShortSub.
func literalByteIndex(s, literal wtf8.String, sticky bool) int {
	if sticky {
		//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB)
		if strings.HasPrefix(string(s), string(literal)) {
			return 0
		}
		return -1
	}
	//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB) and xstrings.ShortSub (32)
	return strings.Index(string(s), string(literal))
}

func StringReplaceKernel(q Context, this, pattern, replacement heap.Value) (heap.Value, bool) {
	if !this.IsString() || !replacement.IsString() ||
		this.StringByteLength() > maxRegExpKernelBytes || replacement.StringByteLength() > maxRegExpKernelBytes {
		return heap.Undefined, false
	}
	rep := heap.RealmCachedStr(q.realm, replacement)
	// Follow ECMA-262 #3009: primitive patterns do not consult @@replace, so String.prototype
	// and Object.prototype do not need to be checked here.
	if pattern.IsString() {
		patLen := pattern.StringByteLength()
		if patLen > maxRegExpKernelBytes {
			return heap.Undefined, false
		}
		textLen := this.StringByteLength()
		repLen := len(rep)
		if !isWellFormedBounded(&q.realm.Poller, pattern) {
			q.ChargeWork(max(1, patLen))
			return heap.Undefined, false
		}
		//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB)
		hasDollar := strings.IndexByte(string(rep), '$') >= 0
		ascii := heap.RealmIsASCII(q.realm, this) && heap.RealmIsASCII(q.realm, replacement)
		if !ascii && (hasDollar || !wellFormedReplace(&q.realm.Poller, this, replacement)) {
			q.ChargeWork(max(1, patLen+repLen+textLen))
			return heap.Undefined, false
		}
		text := heap.RealmCachedStr(q.realm, this)
		q.ChargeWork(max(1, len(text)+patLen+repLen))
		literal := heap.RealmCachedStr(q.realm, pattern)
		if !hasDollar && !shortReplacement(len(text), len(literal), len(rep), 1) {
			return heap.Undefined, false
		}
		if q.discard {
			if !hasDollar || int64(len(text))+int64(len(rep))*int64(max(len(text), 1)) <= int64(limits.StringLength()) {
				return heap.Undefined, true
			}
			return heap.Undefined, false
		}
		var start int
		if len(literal) <= xstrings.ShortSub {
			//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB) and xstrings.ShortSub (32)
			start = strings.Index(string(text), string(literal))
		} else {
			start = xstrings.Index(&q.realm.Poller, text, literal)
		}
		if start < 0 {
			return this, true
		}
		if !hasDollar {
			return replaceOnce(q, text, start, start+len(literal), rep, ascii)
		}
		b := wtf8.LimitedBuilder{Limit: limits.StringLength()}
		b.Grow(q.realm, len(text))
		var pacer poll.Pacer
		span := [2]int{start, start + len(literal)}
		next := substituteDirectMatch(q.realm, &pacer, &b, this, text, true, len(text), rep, nil, span[:], 0)
		pacer.Flush(q.realm)
		if next < 0 || !b.TryWriteString(q.realm, text[next:]) {
			return heap.Undefined, false
		}
		return q.realm.NewBuilderString(&b.Builder), true
	}
	if !pattern.IsObject() {
		return heap.Undefined, false
	}
	r := pattern.Object()
	re := q.UnmodifiedRegExpMatcher(r)
	if re == nil {
		return heap.Undefined, false
	}
	v, st := ReplaceUnmodified(q, r, re, this, rep, true)
	return v, st == UnmodifiedOK
}

// isWellFormedBounded reports whether s is well formed and within maxRegExpKernelBytes.
func isWellFormedBounded(poller poll.Poller, s heap.Value) bool {
	if heap.ValueIsShortString(s) {
		return shortstrings.IsWellFormed(heap.ValueShortStringBits(s))
	}
	if s.StringByteLength() > maxRegExpKernelBytes {
		return false
	}
	return wtf8.IsWellFormed(poller, heap.ValueRawObject(s).String())
}

// wellFormedReplace reports whether s and its replacement text are well formed and within
// maxRegExpKernelBytes. Removing a match or inserting replacement text can join lone surrogates.
func wellFormedReplace(poller poll.Poller, s, replacement heap.Value) bool {
	return isWellFormedBounded(poller, s) && isWellFormedBounded(poller, replacement)
}

// Limit the output before setting lastIndex or recording matches. Larger results and any
// invalid string length error are handled by the generic call.
func shortReplacement(subject, match, replacement, maxMatches int) bool {
	n := int64(subject) + int64(max(replacement-match, 0))*int64(maxMatches)
	return n <= int64(min(limits.StringLength(), maxRegExpKernelBytes))
}

func replacedString(q Context, b []byte, ascii bool) (heap.Value, bool) {
	if ascii {
		return q.newASCIIStringBytes(b)
	}
	return q.newStringBytes(b)
}

func replacedBuilder(q Context, b *strings.Builder, ascii bool) (heap.Value, bool) {
	return q.newStdBuilderString(b, ascii)
}

const maxStackReplaceBytes = 256

func replaceOnce(q Context, text wtf8.String, start, end int, rep wtf8.String, ascii bool) (heap.Value, bool) {
	n := len(text) - (end - start) + len(rep)
	if n <= maxStackReplaceBytes {
		var buf [maxStackReplaceBytes]byte
		//ekuma:bounded-alloc guarded by n <= maxStackReplaceBytes (256)
		out := append(buf[:0], text[:start]...)
		//ekuma:bounded-alloc guarded by n <= maxStackReplaceBytes (256)
		out = append(out, rep...)
		//ekuma:bounded-alloc guarded by n <= maxStackReplaceBytes (256)
		out = append(out, text[end:]...)
		return replacedString(q, out, ascii)
	}
	var b strings.Builder
	//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB)
	b.Grow(n)
	//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB)
	b.WriteString(string(text[:start]))
	//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB)
	b.WriteString(string(rep))
	//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB)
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

func recordLiteralMatch(q Context, r *heap.Object, s heap.Value, text wtf8.String, byteStart, byteEnd int) {
	start, end := byteStart, byteEnd
	if !heap.RealmIsASCII(q.realm, s) {
		start = wtf8.Len(q.realm, text[:byteStart])
		end = start + wtf8.Len(q.realm, text[byteStart:byteEnd])
	}
	q.recordRegExpMatch2(r, s, start, end)
}

// replaceLiteralRegExp replaces matches of a short literal RegExp (len(literal) <= xstrings.ShortSub).
func replaceLiteralRegExp(q Context, r *heap.Object, s heap.Value, text, literal, rep wtf8.String, ascii, global, sticky bool) (heap.Value, bool) {
	var gap int
	if sticky {
		gap = literalByteIndex(text, literal, true)
	} else {
		//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB) and xstrings.ShortSub (32)
		gap = strings.Index(string(text), string(literal))
	}
	if gap < 0 {
		if global {
			q.SetRegExpLastIndex(r, heap.Number(0))
		}
		return s, true
	}
	firstStart, firstEnd := gap, gap+len(literal)
	if !global {
		if q.discard {
			recordLiteralMatch(q, r, s, text, firstStart, firstEnd)
			return heap.Undefined, true
		}
		v, ok := replaceOnce(q, text, firstStart, firstEnd, rep, ascii)
		if !ok {
			return heap.Undefined, false
		}
		recordLiteralMatch(q, r, s, text, firstStart, firstEnd)
		return v, true
	}
	if q.discard {
		lastStart, next := firstStart, firstEnd
		//ekuma:bounded-chunk bounded by maxRegExpKernelBytes (poll.Interval) subject and output length
		for {
			gap = literalByteIndex(text[next:], literal, sticky)
			if gap < 0 {
				break
			}
			lastStart = next + gap
			next = lastStart + len(literal)
		}
		q.SetRegExpLastIndex(r, heap.Number(0))
		recordLiteralMatch(q, r, s, text, lastStart, next)
		return heap.Undefined, true
	}
	lastStart, next := firstStart, firstEnd
	if sticky {
		gap = literalByteIndex(text[next:], literal, true)
	} else {
		//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB) and xstrings.ShortSub (32)
		gap = strings.Index(string(text[next:]), string(literal))
	}
	if gap < 0 {
		v, ok := replaceOnce(q, text, firstStart, firstEnd, rep, ascii)
		if !ok {
			return heap.Undefined, false
		}
		q.SetRegExpLastIndex(r, heap.Number(0))
		recordLiteralMatch(q, r, s, text, lastStart, next)
		return v, true
	}
	var buf [maxStackReplaceBytes]byte
	if firstStart+len(rep) <= len(buf) {
		//ekuma:bounded-alloc guarded by firstStart+len(rep) <= len(buf) (256)
		out := append(buf[:0], text[:firstStart]...)
		//ekuma:bounded-alloc guarded by firstStart+len(rep) <= len(buf) (256)
		out = append(out, rep...)
		var overflow bool
		//ekuma:bounded-chunk bounded by maxRegExpKernelBytes (poll.Interval) subject and output length
		for {
			lastStart = next + gap
			if len(out)+(lastStart-next)+len(rep) > len(buf) {
				overflow = true
				break
			}
			//ekuma:bounded-alloc guarded by len(out)+(lastStart-next)+len(rep) <= len(buf) (256)
			out = append(out, text[next:lastStart]...)
			//ekuma:bounded-alloc guarded by len(out)+(lastStart-next)+len(rep) <= len(buf) (256)
			out = append(out, rep...)
			next = lastStart + len(literal)
			if sticky {
				gap = literalByteIndex(text[next:], literal, true)
			} else {
				//ekuma:bounded-stdlib bounded to maxRegExpKernelBytes (64 KiB) and xstrings.ShortSub (32)
				gap = strings.Index(string(text[next:]), string(literal))
			}
			if gap < 0 {
				break
			}
		}
		if !overflow && len(out)+len(text)-next <= len(buf) {
			//ekuma:bounded-alloc guarded by len(out)+len(text)-next <= len(buf) (256)
			out = append(out, text[next:]...)
			v, ok := replacedString(q, out, ascii)
			if !ok {
				return heap.Undefined, false
			}
			q.SetRegExpLastIndex(r, heap.Number(0))
			recordLiteralMatch(q, r, s, text, lastStart, next)
			return v, true
		}
		var b poll.StringBuilder
		b.Grow(q.realm, max(literalReplaceCapacity(len(text), len(literal), len(rep)), len(out)+len(text)-next))
		b.Write(q.realm, out)
		if overflow {
			//ekuma:bounded-chunk bounded by maxRegExpKernelBytes (poll.Interval) subject and output length
			for {
				lastStart = next + gap
				b.WriteString(q.realm, string(text[next:lastStart]))
				b.WriteString(q.realm, string(rep))
				next = lastStart + len(literal)
				gap = literalByteIndex(text[next:], literal, sticky)
				if gap < 0 {
					break
				}
			}
		}
		b.WriteString(q.realm, string(text[next:]))
		if b.Len() > limits.StringLength() {
			return heap.Undefined, false
		}
		if b.Len() > len(text) {
			q.ChargeWork(b.Len() - len(text))
		}
		q.SetRegExpLastIndex(r, heap.Number(0))
		recordLiteralMatch(q, r, s, text, lastStart, next)
		return q.realm.NewChargedBuilderString(&b, ascii), true
	}
	var b poll.StringBuilder
	b.Grow(q.realm, literalReplaceCapacity(len(text), len(literal), len(rep)))
	b.WriteString(q.realm, string(text[:firstStart]))
	b.WriteString(q.realm, string(rep))
	//ekuma:bounded-chunk bounded by maxRegExpKernelBytes (poll.Interval) subject and output length
	for {
		lastStart = next + gap
		b.WriteString(q.realm, string(text[next:lastStart]))
		b.WriteString(q.realm, string(rep))
		next = lastStart + len(literal)
		gap = literalByteIndex(text[next:], literal, sticky)
		if gap < 0 {
			break
		}
	}
	b.WriteString(q.realm, string(text[next:]))
	if b.Len() > limits.StringLength() {
		return heap.Undefined, false
	}
	if b.Len() > len(text) {
		q.ChargeWork(b.Len() - len(text))
	}
	q.SetRegExpLastIndex(r, heap.Number(0))
	recordLiteralMatch(q, r, s, text, lastStart, next)
	return q.realm.NewChargedBuilderString(&b, ascii), true
}

func recordRegExpMatch(q Context, r *heap.Object, s heap.Value, groupCount int, caps []int, start, end int) {
	if groupCount == 0 {
		q.recordRegExpMatch2(r, s, start, end)
		return
	}
	q.RecordRegExpMatch(r, s, caps)
}

func snapshotRegExpMatch(dst *heap.LegacyRegExpMatch, groupCount int, caps []int) {
	if groupCount == 0 {
		heap.LegacyRegExpMatchSet2(dst, caps[0], caps[1])
		return
	}
	heap.LegacyRegExpMatchSet(dst, caps)
}

// UnmodifiedPattern returns the source and matcher of r when [Context.UnmodifiedRegExpMatcher]
// accepts r. It reports false otherwise.
func UnmodifiedPattern(q Context, r *heap.Object) (wtf8.String, *regexp.Regexp, bool) {
	m := q.UnmodifiedRegExpMatcher(r)
	if m == nil {
		return "", nil, false
	}
	src, _ := r.RegExpOriginal()
	return src, m, true
}

// AdvanceStringIndex implements AdvanceStringIndex.
func AdvanceStringIndex(poller poll.Poller, s heap.Value, index int64, unicode bool) int64 {
	if !unicode {
		return index + 1
	}
	n := int64(s.StringLength(poller))
	if index+1 >= n {
		return index + 1
	}
	if u := s.UnitAt(poller, limits.NarrowInt(index)); wtf8.IsHighSurrogate(rune(u)) {
		if lo := s.UnitAt(poller, limits.NarrowInt(index)+1); wtf8.IsLowSurrogate(rune(lo)) {
			return index + 2
		}
	}
	return index + 1
}

// Capture returns the capture i of caps in s, or undefined.
func Capture(q Context, s heap.Value, caps []int, i int) heap.Value {
	a, b := caps[2*i], caps[2*i+1]
	if a < 0 {
		return heap.Undefined
	}
	if a == 0 && b == heap.RealmStringLength(q.realm, s) {
		return s
	}
	return q.substring(s, a, b)
}

// StringSplitKernel is the 1-argument fast path for String.prototype.split with an unmodified RegExp.
func StringSplitKernel(q Context, this, sep heap.Value) (heap.Value, bool) {
	if !this.IsString() || !sep.IsObject() || this.StringByteLength() > maxRegExpKernelBytes {
		return heap.Undefined, false
	}
	r := sep.Object()
	re := q.UnmodifiedRegExpMatcher(r)
	if re == nil {
		return heap.Undefined, false
	}
	v, res := SplitUnmodified(q, r, re, this, ^uint32(0), re.Flags()&(regexp.FlagUnicode|regexp.FlagUnicodeSets) != 0)
	return v, res == heap.FastOK
}

// UnmodifiedStatus reports the outcome of a shared unmodified RegExp helper.
type UnmodifiedStatus uint8

const (
	UnmodifiedOK UnmodifiedStatus = iota
	UnmodifiedDeclined
	UnmodifiedStackOverflow
	UnmodifiedLengthOverflow
)

// StringMatchKernel is the 1-argument fast path for String.prototype.match with an unmodified RegExp.
func StringMatchKernel(q Context, this, pat heap.Value) (heap.Value, bool) {
	if !this.IsString() || !pat.IsObject() || this.StringByteLength() > maxRegExpKernelBytes {
		return heap.Undefined, false
	}
	r := pat.Object()
	re := q.UnmodifiedRegExpMatcher(r)
	if re == nil || !plainMatchResult(re) {
		return heap.Undefined, false
	}
	if lastIndex, ok := q.RegExpLastIndex(r); !ok || !lastIndex.IsNumber() {
		return heap.Undefined, false
	}
	if re.Flags()&regexp.FlagGlobal == 0 {
		return RegExpExecKernel(q, pat, this)
	}
	v, st := MatchGlobalUnmodified(q, r, re, this, true)
	return v, st == UnmodifiedOK
}

// MatchGlobalUnmodified collects all global matches of re against s for an unmodified RegExp r.
// When kernel is true, failures decline without mutating r; otherwise lastIndex and legacy match
// properties are committed even before returning UnmodifiedStackOverflow.
func MatchGlobalUnmodified(q Context, r *heap.Object, re *regexp.Regexp, s heap.Value, kernel bool) (heap.Value, UnmodifiedStatus) {
	if q.bypass {
		return heap.Undefined, UnmodifiedDeclined
	}
	size := heap.RealmStringLength(q.realm, s)
	maxLen := heap.MaxValueSliceLen()
	if kernel && int64(size) >= maxLen {
		return heap.Undefined, UnmodifiedDeclined
	}
	text := heap.RealmCachedStr(q.realm, s)
	q.ChargeWork(len(text))
	ascii := heap.RealmIsASCII(q.realm, s)
	flags := re.Flags()
	unicodeMatching := flags&(regexp.FlagUnicode|regexp.FlagUnicodeSets) != 0
	m := heap.SpaceRegExpMatcher(q.realm.Space)
	groupCount := re.GroupCount()
	var out []heap.Value
	var lastMatch heap.LegacyRegExpMatch
	var curPos wtf8.Pos
	var hasCurPos bool
	for pos := 0; pos <= size; {
		if !kernel {
			heap.PollerPollAtIndex(&q.realm.Space.Poller, int64(len(out)))
		}
		if !ascii && pos > 0 {
			if hasCurPos && curPos.Unit == pos {
				m.SetPosition(text, curPos)
			} else if hasCurPos && pos > curPos.Unit && pos-curPos.Unit <= 2 {
				curPos = wtf8.Seek(text, curPos, pos)
				m.SetPosition(text, curPos)
			} else if !heap.ValueIsShortString(s) {
				curPos = heap.ObjectSeek(heap.ValueRawObject(s), q.realm, pos)
				hasCurPos = true
				m.SetPosition(text, curPos)
			}
		}
		m.SetASCII(text, ascii)
		caps, err := re.Match(q.realm, m, text, pos)
		if err != nil {
			heap.PollerFinishPollAt(&q.realm.Space.Poller, int64(len(out)))
			if kernel {
				return heap.Undefined, UnmodifiedDeclined
			}
			if lastMatch.HasMatch() {
				q.recordRegExpMatchSnapshot(r, s, &lastMatch)
			}
			q.SetRegExpLastIndex(r, heap.Number(float64(pos)))
			return heap.Undefined, UnmodifiedStackOverflow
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
			if int64(len(out)) >= maxLen {
				heap.PollerFinishPollAt(&q.realm.Space.Poller, int64(len(out)))
				if kernel {
					return heap.Undefined, UnmodifiedDeclined
				}
				if lastMatch.HasMatch() {
					q.recordRegExpMatchSnapshot(r, s, &lastMatch)
				}
				q.SetRegExpLastIndex(r, heap.Number(float64(caps[1])))
				return heap.Undefined, UnmodifiedLengthOverflow
			}
			out = poll.Append(&q.realm.Space.Poller, out, q.LastMatchCapture(s, caps, 0))
		}
		pos = caps[1]
		if caps[0] == pos {
			pos = limits.NarrowInt(AdvanceStringIndex(q.realm, s, int64(pos), unicodeMatching))
		}
	}
	heap.PollerFinishPollAt(&q.realm.Space.Poller, int64(len(out)))
	q.SetRegExpLastIndex(r, heap.Number(0))
	if lastMatch.HasMatch() {
		q.recordRegExpMatchSnapshot(r, s, &lastMatch)
	}
	if q.discard {
		return heap.Undefined, UnmodifiedOK
	}
	if !lastMatch.HasMatch() {
		return heap.Null, UnmodifiedOK
	}
	return heap.ObjectValue(q.newArray(out)), UnmodifiedOK
}

// ReplaceUnmodified replaces matches of an unmodified RegExp rx in s using string template.
// When kernel is true, failures decline without mutating rx or legacy match properties.
func ReplaceUnmodified(q Context, rx *heap.Object, re *regexp.Regexp, s heap.Value, template wtf8.String, kernel bool) (heap.Value, UnmodifiedStatus) {
	if q.bypass {
		return heap.Undefined, UnmodifiedDeclined
	}
	if v, ok := q.RegExpLastIndex(rx); !ok || !v.IsNumber() {
		return heap.Undefined, UnmodifiedDeclined
	}
	f := re.Flags()
	global := f&regexp.FlagGlobal != 0
	sticky := f&regexp.FlagSticky != 0
	if !global && sticky {
		return heap.Undefined, UnmodifiedDeclined
	}
	text := cachedString(q, s)
	q.ChargeWork(len(text))
	ascii := heap.RealmIsASCII(q.realm, s)
	m := heap.SpaceRegExpMatcher(q.realm.Space)
	literal, _, hasLiteral := rx.RegExpLiteral()
	var caps []int
	var err error
	if !hasLiteral {
		// Match before preparing the replacement: a subject without a match needs none of it.
		m.SetASCII(text, ascii)
		caps, err = re.Match(q.realm, m, text, 0)
		if caps == nil && err == nil {
			if global {
				q.SetRegExpLastIndex(rx, heap.Number(0))
			}
			return s, UnmodifiedOK
		}
	}
	var hasDollar bool
	var templateASCII bool
	if len(template) <= maxRegExpKernelBytes {
		hasDollar = strings.IndexByte(string(template), '$') >= 0
		scanned := len(template)
		if ascii {
			templateASCII = wtf8.IsASCII(template)
			scanned += len(template)
		}
		if scanned > 0 {
			q.ChargeWork(scanned)
		}
	} else {
		hasDollar = wtf8.IndexByte(q.realm, template, '$') >= 0
	}
	if hasLiteral {
		if !hasDollar && len(text) <= maxRegExpKernelBytes && len(literal) <= xstrings.ShortSub && len(template) <= maxRegExpKernelBytes {
			maxMatches := 1
			if global {
				maxMatches = len(text) / len(literal)
			}
			if shortReplacement(len(text), len(literal), len(template), maxMatches) {
				wellFormed := templateASCII
				if !wellFormed {
					wellFormed = isWellFormedBounded(&q.realm.Poller, s) && wtf8.IsWellFormed(&q.realm.Poller, template)
					if len(template) > 0 {
						q.ChargeWork(len(template))
					}
				}
				if wellFormed {
					if v, ok := replaceLiteralRegExp(q, rx, s, text, literal, template, templateASCII, global, sticky); ok {
						return v, UnmodifiedOK
					}
					return heap.Undefined, UnmodifiedDeclined
				}
			}
		}
		m.SetASCII(text, ascii)
		caps, err = re.Match(q.realm, m, text, 0)
	}
	fullUnicode := f&(regexp.FlagUnicode|regexp.FlagUnicodeSets) != 0
	length := heap.RealmStringLength(q.realm, s)
	groupCount := re.GroupCount()
	maxLen := limits.StringLength()
	b := wtf8.LimitedBuilder{Limit: maxLen}
	var pacer poll.Pacer
	var lastMatch heap.LegacyRegExpMatch
	var curPos wtf8.Pos
	var hasCurPos bool
	next := 0
	// When the caller discards the result of a bounded kernel call, track a strict upper bound
	// on output bytes instead of building the string; decline on potential overflow.
	discardBounded := q.discard && kernel && len(text) <= maxRegExpKernelBytes && len(template) <= maxRegExpKernelBytes
	discardBytes := int64(len(text)) + 2
	var maxMatchBytes int64
	if discardBounded {
		if hasDollar {
			maxMatchBytes = int64(len(template))*int64(max(len(text)+2, 2)) + 2
		} else {
			maxMatchBytes = int64(len(template)) + 2
		}
	}
	for pos := 0; ; {
		if err != nil {
			pacer.Flush(q.realm)
			if kernel {
				return heap.Undefined, UnmodifiedDeclined
			}
			if lastMatch.HasMatch() {
				q.recordRegExpMatchSnapshot(rx, s, &lastMatch)
			}
			if global {
				q.SetRegExpLastIndex(rx, heap.Number(float64(pos)))
			}
			return heap.Undefined, UnmodifiedStackOverflow
		}
		if caps == nil {
			break
		}
		if !ascii {
			_, curPos = m.Span(0)
			hasCurPos = true
		}
		firstMatch := !lastMatch.HasMatch()
		snapshotRegExpMatch(&lastMatch, groupCount, caps)
		if !global && !hasDollar && !q.discard && templateASCII &&
			len(text) <= maxRegExpKernelBytes && shortReplacement(len(text), caps[1]-caps[0], len(template), 1) {
			pacer.Flush(q.realm)
			if v, ok := replaceOnce(q, text, caps[0], caps[1], template, true); ok {
				q.recordRegExpMatchSnapshot(rx, s, &lastMatch)
				return v, UnmodifiedOK
			}
			return heap.Undefined, UnmodifiedDeclined
		}
		if next >= 0 {
			if discardBounded {
				discardBytes += maxMatchBytes
				if discardBytes > int64(maxLen) {
					pacer.Flush(q.realm)
					return heap.Undefined, UnmodifiedDeclined
				}
			} else {
				if firstMatch {
					b.Grow(q.realm, min(len(text), poll.Interval))
				}
				if !hasDollar {
					if caps[0] >= next {
						prefix := substrAt(q.realm, s, text, ascii, next, caps[0])
						if !b.TryWriteString(q.realm, prefix) || !b.TryWriteString(q.realm, template) {
							if kernel {
								pacer.Flush(q.realm)
								return heap.Undefined, UnmodifiedDeclined
							}
							next = -1
							b = wtf8.LimitedBuilder{Limit: maxLen}
						} else {
							next = caps[1]
						}
					}
				} else {
					next = substituteDirectMatch(q.realm, &pacer, &b, s, text, ascii, length, template, re, caps, next)
					if next < 0 {
						if kernel {
							pacer.Flush(q.realm)
							return heap.Undefined, UnmodifiedDeclined
						}
						b = wtf8.LimitedBuilder{Limit: maxLen}
					}
				}
			}
		}
		if !global {
			break
		}
		pos = caps[1]
		if caps[0] == pos {
			if ascii {
				pos++
			} else {
				pos = limits.NarrowInt(AdvanceStringIndex(q.realm, s, int64(pos), fullUnicode))
			}
		}
		if pos > length {
			break
		}
		pacer.Step(q.realm)
		if !ascii {
			if hasCurPos && curPos.Unit == pos {
				m.SetPosition(text, curPos)
			} else if hasCurPos && pos > curPos.Unit && pos-curPos.Unit <= 2 {
				curPos = wtf8.Seek(text, curPos, pos)
				m.SetPosition(text, curPos)
			} else if !heap.ValueIsShortString(s) {
				curPos = heap.ObjectSeek(heap.ValueRawObject(s), q.realm, pos)
				hasCurPos = true
				m.SetPosition(text, curPos)
			}
		}
		m.SetASCII(text, ascii)
		caps, err = re.Match(q.realm, m, text, pos)
	}
	pacer.Flush(q.realm)
	if !lastMatch.HasMatch() {
		if global {
			q.SetRegExpLastIndex(rx, heap.Number(0))
		}
		return s, UnmodifiedOK
	}
	if next < 0 {
		if global {
			q.SetRegExpLastIndex(rx, heap.Number(0))
		}
		q.recordRegExpMatchSnapshot(rx, s, &lastMatch)
		return heap.Undefined, UnmodifiedLengthOverflow
	}
	if discardBounded {
		if global {
			q.SetRegExpLastIndex(rx, heap.Number(0))
		}
		q.recordRegExpMatchSnapshot(rx, s, &lastMatch)
		return heap.Undefined, UnmodifiedOK
	}
	if next < length {
		tail := substrAt(q.realm, s, text, ascii, next, length)
		if !b.TryWriteString(q.realm, tail) {
			if kernel {
				return heap.Undefined, UnmodifiedDeclined
			}
			if global {
				q.SetRegExpLastIndex(rx, heap.Number(0))
			}
			q.recordRegExpMatchSnapshot(rx, s, &lastMatch)
			return heap.Undefined, UnmodifiedLengthOverflow
		}
	}
	if global {
		q.SetRegExpLastIndex(rx, heap.Number(0))
	}
	q.recordRegExpMatchSnapshot(rx, s, &lastMatch)
	if q.discard {
		return heap.Undefined, UnmodifiedOK
	}
	return q.realm.NewBuilderString(&b.Builder), UnmodifiedOK
}

func substrAt(poller poll.Poller, s heap.Value, text wtf8.String, ascii bool, start, end int) wtf8.String {
	if ascii {
		return text[start:end]
	}
	return s.Substring(poller, start, end)
}

// substituteDirectMatch writes the unmatched prefix [next, caps[0]) and the GetSubstitution
// expansion of template for caps into b, returning the index after the match or -1 on overflow.
func substituteDirectMatch(poller poll.Poller, pacer *poll.Pacer, b *wtf8.LimitedBuilder, s heap.Value, text wtf8.String, ascii bool, length int, template wtf8.String, re *regexp.Regexp, caps []int, next int) int {
	start, end := caps[0], caps[1]
	if start < next {
		return next
	}
	if start > next {
		if !b.TryWriteString(poller, substrAt(poller, s, text, ascii, next, start)) {
			return -1
		}
	}
	ncaps := len(caps)/2 - 1
	hasNamed := re != nil && len(re.Names()) > 0
	noGT := false
	for i := 0; i < len(template); {
		pacer.Step(poller)
		c := template[i]
		if c != '$' || i+1 >= len(template) {
			j := wtf8.IndexByte(poller, template[i+1:], '$')
			if j < 0 {
				pacer.Steps(poller, len(template)-i)
				if !b.TryWriteString(poller, template[i:]) {
					return -1
				}
				break
			}
			chunk := template[i : i+1+j]
			pacer.Steps(poller, len(chunk))
			if !b.TryWriteString(poller, chunk) {
				return -1
			}
			i += 1 + j
			continue
		}
		switch nextCh := template[i+1]; {
		case nextCh == '$':
			if !b.TryWriteString(poller, "$") {
				return -1
			}
			i += 2
		case nextCh == '&':
			if !b.TryWriteString(poller, substrAt(poller, s, text, ascii, start, end)) {
				return -1
			}
			i += 2
		case nextCh == '`':
			if !b.TryWriteString(poller, substrAt(poller, s, text, ascii, 0, start)) {
				return -1
			}
			i += 2
		case nextCh == '\'':
			if end < length {
				if !b.TryWriteString(poller, substrAt(poller, s, text, ascii, end, length)) {
					return -1
				}
			}
			i += 2
		case nextCh >= '0' && nextCh <= '9':
			digits := 1
			index := int(nextCh - '0')
			if i+2 < len(template) && template[i+2] >= '0' && template[i+2] <= '9' {
				digits = 2
				index = index*10 + int(template[i+2]-'0')
			}
			if index > ncaps && digits == 2 {
				digits = 1
				index = int(nextCh - '0')
			}
			ref := template[i : i+1+digits]
			if index >= 1 && index <= ncaps {
				if a := caps[2*index]; a >= 0 {
					if !b.TryWriteString(poller, substrAt(poller, s, text, ascii, a, caps[2*index+1])) {
						return -1
					}
				}
			} else {
				if !b.TryWriteString(poller, ref) {
					return -1
				}
			}
			i += len(ref)
		case nextCh == '<':
			if !hasNamed || noGT {
				if !b.TryWriteString(poller, "$<") {
					return -1
				}
				i += 2
				continue
			}
			gt := wtf8.IndexByte(poller, template[i:], '>')
			if gt < 0 {
				pacer.Steps(poller, len(template)-i)
				noGT = true
				if !b.TryWriteString(poller, "$<") {
					return -1
				}
				i += 2
				continue
			}
			name := template[i+2 : i+gt]
			pacer.Steps(poller, gt+1+len(name))
			for _, gi := range re.GroupIndices(poller, name) {
				pacer.Step(poller)
				if a := caps[2*gi]; a >= 0 {
					if !b.TryWriteString(poller, substrAt(poller, s, text, ascii, a, caps[2*gi+1])) {
						return -1
					}
					break
				}
			}
			i += gt + 1
		default:
			if !b.TryWriteString(poller, "$") {
				return -1
			}
			i++
		}
	}
	return end
}

// SplitUnmodified returns the array of at most lim strings that splitting s by the matches of re
// makes, when [Context.UnmodifiedRegExpMatcher] accepts r. It returns [heap.FastOverflow] when
// the result would exceed [heap.MaxValueSliceLen], or [heap.FastDeclined] otherwise.
func SplitUnmodified(qx Context, r *heap.Object, re *regexp.Regexp, s heap.Value, lim uint32, unicodeMatching bool) (result heap.Value, status heap.FastResult) {
	if qx.bypass || qx.UnmodifiedRegExpMatcher(r) == nil {
		return heap.Undefined, heap.FastDeclined
	}
	maxLen := heap.MaxValueSliceLen()
	size := heap.RealmStringLength(qx.realm, s)
	if size == 0 {
		// The splitter is sticky and its lastIndex is 0, so it can only match at 0.
		caps, err := qx.findRegExp(re, s, 0)
		if err != nil {
			return heap.Undefined, heap.FastDeclined
		}
		if caps != nil {
			qx.UpdateLegacyRegExpStaticProperties(s, caps)
			if qx.discard {
				return heap.Undefined, heap.FastOK
			}
			return heap.ObjectValue(qx.newArray(nil)), heap.FastOK
		}
		if maxLen < 1 {
			return heap.Undefined, heap.FastOverflow
		}
		if qx.discard {
			return heap.Undefined, heap.FastOK
		}
		return heap.ObjectValue(qx.newArray([]heap.Value{s})), heap.FastOK
	}
	var lastMatch heap.LegacyRegExpMatch
	// The match precedes the append that can overflow. A declined split is retried.
	defer func() {
		if (status == heap.FastOK || status == heap.FastOverflow) && lastMatch.HasMatch() {
			heap.RealmUpdateLegacyRegExpStaticPropertiesMatch(qx.realm, s, &lastMatch)
		}
	}()
	if qx.discard {
		var count uint64
		var pacer poll.Pacer
		p, q := 0, 0
		for q < size {
			pacer.Step(&qx.realm.Poller)
			caps, err := qx.findRegExpBeforeEnd(re, s, q)
			if err != nil {
				pacer.Flush(&qx.realm.Poller)
				return heap.Undefined, heap.FastDeclined
			}
			if caps == nil || caps[0] >= size {
				break
			}
			heap.LegacyRegExpMatchSet(&lastMatch, caps)
			q = caps[0]
			end := caps[1]
			if end == p {
				//ekuma:bounded-narrow clamped to int64(size) and AdvanceStringIndex (<= MaxStringLength + 1)
				q = int(AdvanceStringIndex(qx.realm, s, int64(q), unicodeMatching))
				continue
			}
			if int64(count) >= maxLen {
				pacer.Flush(&qx.realm.Poller)
				return heap.Undefined, heap.FastOverflow
			}
			count++
			if count == uint64(lim) {
				pacer.Flush(&qx.realm.Poller)
				qx.ChargeWork(max(1, end))
				return heap.Undefined, heap.FastOK
			}
			p = end
			if ng := uint64(len(caps)/2 - 1); ng > 0 {
				add := min(ng, uint64(lim)-count)
				if int64(add) > maxLen-int64(count) {
					pacer.Flush(&qx.realm.Poller)
					return heap.Undefined, heap.FastOverflow
				}
				count += add
				if count == uint64(lim) {
					pacer.Flush(&qx.realm.Poller)
					qx.ChargeWork(max(1, p))
					return heap.Undefined, heap.FastOK
				}
			}
			q = p
		}
		pacer.Flush(&qx.realm.Poller)
		qx.ChargeWork(s.StringByteLength())
		if int64(count) >= maxLen {
			return heap.Undefined, heap.FastOverflow
		}
		return heap.Undefined, heap.FastOK
	}
	var out []heap.Value
	var pacer poll.Pacer
	p, q := 0, 0
	for q < size {
		pacer.Step(&qx.realm.Poller)
		caps, err := qx.findRegExpBeforeEnd(re, s, q)
		if err != nil {
			pacer.Flush(&qx.realm.Poller)
			return heap.Undefined, heap.FastDeclined
		}
		if caps == nil || caps[0] >= size {
			break
		}
		heap.LegacyRegExpMatchSet(&lastMatch, caps)
		q = caps[0]
		end := caps[1]
		if end == p {
			//ekuma:bounded-narrow clamped to int64(size) and AdvanceStringIndex (<= MaxStringLength + 1)
			q = int(AdvanceStringIndex(qx.realm, s, int64(q), unicodeMatching))
			continue
		}
		var ok bool
		if out, ok = heap.AppendValue(&qx.realm.Poller, out, qx.substring(s, p, q)); !ok {
			pacer.Flush(&qx.realm.Poller)
			return heap.Undefined, heap.FastOverflow
		}
		if uint32(len(out)) == lim {
			pacer.Flush(&qx.realm.Poller)
			qx.ChargeWork(max(1, end))
			return heap.ObjectValue(qx.newArray(out)), heap.FastOK
		}
		p = end
		for i := 1; i < len(caps)/2; i++ {
			pacer.Step(&qx.realm.Poller)
			if out, ok = heap.AppendValue(&qx.realm.Poller, out, Capture(qx, s, caps, i)); !ok {
				pacer.Flush(&qx.realm.Poller)
				return heap.Undefined, heap.FastOverflow
			}
			if uint32(len(out)) == lim {
				pacer.Flush(&qx.realm.Poller)
				qx.ChargeWork(max(1, p))
				return heap.ObjectValue(qx.newArray(out)), heap.FastOK
			}
		}
		q = p
	}
	pacer.Flush(&qx.realm.Poller)
	qx.ChargeWork(s.StringByteLength())
	var ok bool
	if out, ok = heap.AppendValue(&qx.realm.Poller, out, qx.substring(s, p, size)); !ok {
		return heap.Undefined, heap.FastOverflow
	}
	return heap.ObjectValue(qx.newArray(out)), heap.FastOK
}
