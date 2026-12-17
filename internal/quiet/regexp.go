// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// MatchRegExp matches re against the string s at the code unit index start, or after it unless re
// is sticky. It returns the code unit indices of the captures, or nil when there is no match. They
// are valid until the next match.
func (q Context) MatchRegExp(re *regexp.Regexp, s storage.Value, start int) ([]int, error) {
	m := q.realm.RegExpMatcher()
	str := s.String()
	ascii := q.realm.IsASCII(s)
	m.SetASCII(str, ascii)
	if !ascii && start > 0 && !s.IsShortString() {
		m.SetPosition(str, s.RawObject().Seek(q.realm, start))
	}
	return re.Match(q.realm, m, str, start)
}

// findRegExp is like [Context.MatchRegExp], but it finds the first match at start or after it
// even when re is sticky.
func (q Context) findRegExp(re *regexp.Regexp, s storage.Value, start int) ([]int, error) {
	m := q.realm.RegExpMatcher()
	str := s.String()
	ascii := q.realm.IsASCII(s)
	m.SetASCII(str, ascii)
	if !ascii && start > 0 && !s.IsShortString() {
		m.SetPosition(str, s.RawObject().Seek(q.realm, start))
	}
	return re.Find(q.realm, m, str, start)
}

// findRegExpBeforeEnd is like [Context.findRegExp], but when s is non-empty it only attempts
// matches starting strictly before the end of s.
func (q Context) findRegExpBeforeEnd(re *regexp.Regexp, s storage.Value, start int) ([]int, error) {
	m := q.realm.RegExpMatcher()
	str := s.String()
	ascii := q.realm.IsASCII(s)
	m.SetASCII(str, ascii)
	if !ascii && start > 0 && !s.IsShortString() {
		m.SetPosition(str, s.RawObject().Seek(q.realm, start))
	}
	return re.FindBeforeEnd(q.realm, m, str, start)
}

// regExpMatchSpan returns the positions in the subject of the capture i of the last match, which
// must have succeeded.
func (q Context) regExpMatchSpan(i int) (start, end wtf8.Pos) {
	return q.realm.RegExpMatcher().Span(i)
}

// LastMatchCapture returns capture i of the match the realm matcher still holds, or undefined.
func (q Context) LastMatchCapture(s storage.Value, caps []int, i int) storage.Value {
	if caps[2*i] < 0 {
		return storage.Undefined
	}
	if s.IsASCII() || s.IsShortString() {
		return Capture(q, s, caps, i)
	}
	text := s.RawObject().String()
	start, end := q.regExpMatchSpan(i)
	if storage.ValidateExec {
		if !q.realm.RegExpMatcher().HasLastSubject(text) {
			panic("quiet: LastMatchCapture subject does not match matcher's last match")
		}
		if start.Unit != caps[2*i] || end.Unit != caps[2*i+1] {
			panic("quiet: LastMatchCapture caps do not match matcher's last match")
		}
	}
	if start.Byte == 0 && !start.Low && end.Byte == len(text) && !end.Low {
		return s
	}
	piece, cloned := wtf8.Slice(text, start, end)
	if cloned {
		return q.realm.NewOwnedString(piece)
	}
	return q.sliceString(s, piece)
}

// RecordRegExpMatch updates the legacy static properties of %RegExp% after a match of the RegExp
// object r against s with the capture indices caps. It does nothing when the [[Realm]] of r is not
// the current realm.
func (q Context) RecordRegExpMatch(r *storage.Object, s storage.Value, caps []int) {
	st, ok := r.RegExpState()
	if !ok || st.Realm() != q.realm {
		return
	}
	if st.Legacy() {
		q.UpdateLegacyRegExpStaticProperties(s, caps)
		return
	}
	q.realm.InvalidateLegacyRegExpStaticProperties()
}

// recordRegExpMatch2 is like [Context.RecordRegExpMatch] for a match without capturing groups
// whose span is from start to end.
func (q Context) recordRegExpMatch2(r *storage.Object, s storage.Value, start, end int) {
	st, ok := r.RegExpState()
	if !ok || st.Realm() != q.realm {
		return
	}
	if st.Legacy() {
		q.realm.UpdateLegacyRegExpStaticProperties2(s, start, end)
		return
	}
	q.realm.InvalidateLegacyRegExpStaticProperties()
}

// recordRegExpMatchSnapshot is like [Context.RecordRegExpMatch] using a pre-extracted legacy match.
func (q Context) recordRegExpMatchSnapshot(r *storage.Object, s storage.Value, m *storage.LegacyRegExpMatch) {
	st, ok := r.RegExpState()
	if !ok || st.Realm() != q.realm {
		return
	}
	if st.Legacy() {
		q.realm.UpdateLegacyRegExpStaticPropertiesMatch(s, m)
		return
	}
	q.realm.InvalidateLegacyRegExpStaticProperties()
}

// UpdateLegacyRegExpStaticProperties implements UpdateLegacyRegExpStaticProperties for %RegExp%
// after a match against s with the capture indices caps.
func (q Context) UpdateLegacyRegExpStaticProperties(s storage.Value, caps []int) {
	q.realm.UpdateLegacyRegExpStaticProperties(s, caps)
}

// RegExpLastIndex returns the value of the own lastIndex property of o, or false when o may not
// have it as a writable data property where ExecutionContext.RegExpAlloc puts it.
func (q Context) RegExpLastIndex(o *storage.Object) (storage.Value, bool) {
	return q.realm.RegExpLastIndex(o)
}

// SetRegExpLastIndex sets the own lastIndex property of o to v and reports true, or reports
// false when o may not have it as a writable data property where ExecutionContext.RegExpAlloc puts it.
func (q Context) SetRegExpLastIndex(o *storage.Object, v storage.Value) bool {
	return q.realm.SetRegExpLastIndex(o, v)
}

// UnmodifiedRegExpMatcher returns the compiled pattern of o when o is an initialized RegExp object
// whose prototype is %RegExp.prototype% and whose only own property is a writable lastIndex, while
// the properties recorded by [storage.RealmPart.RecordRegExpOriginals] are unchanged, and nil
// otherwise. When it is not nil, those properties are the only ones that reading the recorded keys
// from o finds, and lastIndex is an ordinary data property.
func (q Context) UnmodifiedRegExpMatcher(o *storage.Object) *regexp.Regexp {
	return q.realm.UnmodifiedRegExpMatcher(o)
}
