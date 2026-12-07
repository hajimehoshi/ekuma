// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"math"

	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// MatchRegExp matches re against the string s at the code unit index start, or after it unless re
// is sticky. It returns the code unit indices of the captures, or nil when there is no match. They
// are valid until the next match.
func (q Context) MatchRegExp(re *regexp.Regexp, s storage.Value, start int) []int {
	m := &q.Realm.RegExpMatcher
	str := s.Str()
	ascii := s.IsASCII()
	m.SetASCII(str, ascii)
	if !ascii && start > 0 && !s.IsShortString() {
		m.SetPosition(str, s.O.Seek(start))
	}
	return re.Match(m, str, start, q.Realm)
}

// FindRegExp is like [Context.MatchRegExp], but it finds the first match at start or after it
// even when re is sticky.
func (q Context) FindRegExp(re *regexp.Regexp, s storage.Value, start int) []int {
	m := &q.Realm.RegExpMatcher
	str := s.Str()
	ascii := s.IsASCII()
	m.SetASCII(str, ascii)
	if !ascii && start > 0 && !s.IsShortString() {
		m.SetPosition(str, s.O.Seek(start))
	}
	return re.Find(m, str, start, q.Realm)
}

// RegExpMatchSpan returns the positions in the subject of the capture i of the last match, which
// must have succeeded.
func (q Context) RegExpMatchSpan(i int) (start, end wtf8.Pos) {
	return q.Realm.RegExpMatcher.Span(i)
}

// MatchCapture returns capture i of the match the matcher still holds, or undefined.
func (q Context) MatchCapture(s storage.Value, caps []int, i int) storage.Value {
	if caps[2*i] < 0 {
		return storage.Undefined
	}
	if s.IsASCII() || s.IsShortString() {
		return Capture(q, s, caps, i)
	}
	start, end := q.RegExpMatchSpan(i)
	text := s.O.Str()
	if start.Byte == 0 && !start.Low && end.Byte == len(text) && !end.Low {
		return s
	}
	return q.NewString(storage.DetachSlice(len(text), wtf8.Slice(text, start, end)))
}

// RecordRegExpMatch updates the legacy static properties of %RegExp% after a match of the RegExp
// object r against s with the capture indices caps. It does nothing when the [[Realm]] of r is not
// the current realm.
func (q Context) RecordRegExpMatch(r *storage.Object, s storage.Value, caps []int) {
	st, ok := r.RegExpState()
	if !ok || st.Realm != q.Realm {
		return
	}
	if st.Legacy {
		q.UpdateLegacyRegExpStaticProperties(s, caps)
		return
	}
	q.invalidateLegacyRegExpStaticProperties()
}

// RecordRegExpMatch2 is like [Context.RecordRegExpMatch] for a match without capturing groups
// whose span is from start to end.
func (q Context) RecordRegExpMatch2(r *storage.Object, s storage.Value, start, end int) {
	st, ok := r.RegExpState()
	if !ok || st.Realm != q.Realm {
		return
	}
	if st.Legacy {
		q.setLegacyRegExpSubject(s)
		q.Realm.LegacyRegExp.Caps = append(q.Realm.LegacyRegExp.Caps[:0], start, end)
		return
	}
	q.invalidateLegacyRegExpStaticProperties()
}

func (q Context) setLegacyRegExpSubject(s storage.Value) {
	l := &q.Realm.LegacyRegExp
	if l.Input.O != s.O || math.Float64bits(l.Input.N) != math.Float64bits(s.N) {
		l.Input = s
	}
	if l.Str.O != s.O || math.Float64bits(l.Str.N) != math.Float64bits(s.N) {
		l.Str = s
	}
}

func (q Context) invalidateLegacyRegExpStaticProperties() {
	l := &q.Realm.LegacyRegExp
	l.Input = storage.Undefined
	l.Str = storage.Undefined
	l.Caps = l.Caps[:0]
}

// UpdateLegacyRegExpStaticProperties implements UpdateLegacyRegExpStaticProperties for %RegExp%
// after a match against s with the capture indices caps.
func (q Context) UpdateLegacyRegExpStaticProperties(s storage.Value, caps []int) {
	q.setLegacyRegExpSubject(s)
	q.Realm.LegacyRegExp.Caps = append(q.Realm.LegacyRegExp.Caps[:0], caps...)
}

// RegExpLastIndex returns the value of the own lastIndex property of o, or false when o may not
// have it as a writable data property where ExecutionContext.RegExpAlloc puts it.
func (q Context) RegExpLastIndex(o *storage.Object) (storage.Value, bool) {
	return q.Realm.RegExpLastIndex(o)
}

// SetRegExpLastIndex sets the own lastIndex property of o to v and reports true, or reports
// false when o may not have it as a writable data property where ExecutionContext.RegExpAlloc puts it.
func (q Context) SetRegExpLastIndex(o *storage.Object, v storage.Value) bool {
	return q.Realm.SetRegExpLastIndex(o, v)
}

// UnmodifiedRegExpMatcher returns the compiled pattern of o when o is an initialized RegExp object
// whose prototype is %RegExp.prototype% and whose only own property is a writable lastIndex, while
// the properties recorded by [storage.RealmPart.RecordRegExpOriginals] are unchanged, and nil
// otherwise. When it is not nil, those properties are the only ones that reading the recorded keys
// from o finds, and lastIndex is an ordinary data property.
func (q Context) UnmodifiedRegExpMatcher(o *storage.Object) *regexp.Regexp {
	return q.Realm.UnmodifiedRegExpMatcher(o)
}
