// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin

import (
	"math"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/unorm"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const MaxInitialDecodeCap = maxInitialDecodeCap

func FromBase64CapForTest(cx *engine.ExecutionContext, s wtf8.String) int {
	return cap(fromBase64(cx, s, false, "loose", math.MaxInt).bytes)
}

func FromHexCapForTest(cx *engine.ExecutionContext, sVal storage.Value) int {
	return cap(fromHex(cx, sVal, math.MaxInt).bytes)
}

func MapInChunksLimitedForTest(cx *engine.ExecutionContext, s string, limit int, fLimited func(poller poll.Poller, s string, start, end, rem int) (string, bool)) (string, bool) {
	return mapInChunksLimited(cx, s, limit, stringMapping{
		fLimited: fLimited,
		boundary: lastBoundary(unorm.NFD),
	})
}

var (
	AppendStringPart        = appendStringPart
	ReplacementCapacity     = replacementCapacity
	RegExpEscape            = regExpEscape
	TypedArrayJoinOverflows = typedArrayJoinOverflows
	JoinSeparatorsOverflow  = joinSeparatorsOverflow
	LockedRuns              = lockedRuns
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

func ShadowRealmExportGetter(cx *engine.ExecutionContext, target engine.RealmRef, name storage.Value) storage.Value {
	st := &shadowRealmImport{
		target:     target,
		exportName: name,
	}
	return storage.ObjectValue(cx.NewNativeWithState("", 1, nativeShadowRealmExportGetter, st))
}
