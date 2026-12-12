// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"unsafe"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const (
	// KindCount is the number of kinds.
	KindCount = kindCount

	// KindFirstObject is the first kind of objects.
	KindFirstObject = kindFirstObject
)

// WeakPrimStorage returns weak pointers to the slots and the last block of the secondary
// primitive entries of t.
func WeakPrimStorage(t *WeakTable) (weak.Pointer[int], weak.Pointer[weakPrimEntry]) {
	p := t.prims
	last := p.blocks[len(p.blocks)-1]
	return weak.Make(&p.slots[0]), weak.Make(&last[0])
}

// NewTestArrayRealm returns a RealmPart initialized for array and short-string tests.
func NewTestArrayRealm() *RealmPart {
	r := newTestArrayRealm()
	r.InitShortStrings()
	return r
}

// SharesStringBacking reports whether child's text points within parent's backing byte array.
func SharesStringBacking(parent, child Value) bool {
	if parent.IsShortString() || child.IsShortString() {
		return false
	}
	p := parent.String()
	c := child.String()
	if len(p) == 0 || len(c) == 0 {
		return false
	}
	pBase := uintptr(unsafe.Pointer(unsafe.StringData(string(p))))
	cBase := uintptr(unsafe.Pointer(unsafe.StringData(string(c))))
	return cBase >= pBase && cBase+uintptr(len(c)) <= pBase+uintptr(len(p))
}

// MarkReversedShared marks the first n bytes of b as shared.
func MarkReversedShared(b *ReversedBuilder, n int) {
	b.sb.MarkShared(n)
}

// HasOwnedText reports whether v carries the owned-text mark.
func HasOwnedText(v Value) bool {
	return v.IsString() && !v.IsShortString() && v.o.flags&objOwnedText != 0
}

func FormatStack(name, msg wtf8.String, limit int, poll func()) wtf8.String {
	return formatStack(name, msg, nil, limit, poll)
}
