// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin

import "github.com/hajimehoshi/ekuma/internal/storage"

var (
	AppendStringPart        = appendStringPart
	ReplacementCapacity     = replacementCapacity
	RegExpEscape            = regExpEscape
	TypedArrayJoinOverflows = typedArrayJoinOverflows
	JoinSeparatorsOverflow  = joinSeparatorsOverflow
)

// RegExpStringIteratorRefs returns the matcher and input string objects held by a RegExp String
// Iterator, and reports whether v is one.
func RegExpStringIteratorRefs(v storage.Value) (r, s *storage.Object, ok bool) {
	st, ok := storage.IteratorState(v).(*regexpStringIterator)
	if !ok {
		return nil, nil, false
	}
	var so *storage.Object
	if !st.s.IsUndefined() {
		so = st.s.MaterializeString()
	}
	return st.r, so, true
}
