// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package quiet holds realm-bound operations and fast-path built-in kernels that run no script or
// host code, for use by internal/engine and internal/builtin.
//
// Key invariants:
//   - Package quiet must not import internal/engine. Non-reentrancy is guaranteed at compile time
//     and further verified by TestQuietContextBoundary.
//   - A [Context] binds quiet operations to one realm of an agent. Every fast-path kernel must
//     either produce the exact observable result and side effects of the ordinary algorithm or
//     decline before mutating observable state so the caller can fall back to the general path.
//   - Quiet helpers must respect exotic objects and prototype chains rather than bypassing them
//     through raw slot reads.
package quiet

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Context binds operations that run no script or host code to one realm of an agent.
// A shortcut must preserve the ordinary result and effects or decline before changing observable state.
type Context struct {
	realm *storage.RealmPart

	// discard says that the caller discards the return value of a method kernel, so the kernel
	// may return Undefined after performing all observable effects.
	discard bool
}

// Realm returns the realm to which q is bound.
func (q Context) Realm() *storage.RealmPart {
	return q.realm
}

// ContextOf returns the quiet context of the realm that embeds r.
func ContextOf(r *storage.RealmPart) Context {
	return Context{
		realm: r,
	}
}

// ContextOfDiscard returns the quiet context of the realm that embeds r with the given discard flag.
func ContextOfDiscard(r *storage.RealmPart, discard bool) Context {
	return Context{
		realm:   r,
		discard: discard,
	}
}

// newArray is [storage.RealmPart.NewArray].
func (q Context) newArray(elems []storage.Value) *storage.Object {
	return q.realm.NewArray(elems)
}

// newArrayPair is [storage.RealmPart.NewArrayPair].
func (q Context) newArrayPair(a, b storage.Value) *storage.Object {
	return q.realm.NewArrayPair(a, b)
}

// newString is [storage.RealmPart.NewString].
func (q Context) newString(s wtf8.String) storage.Value {
	return q.realm.NewString(s)
}

// newASCIIStringBytes is [storage.RealmPart.NewASCIIStringBytes].
func (q Context) newASCIIStringBytes(b []byte) storage.Value {
	return q.realm.NewASCIIStringBytes(b)
}

// newStringBytes is [storage.RealmPart.NewStringBytes].
func (q Context) newStringBytes(b []byte) storage.Value {
	return q.realm.NewStringBytes(b)
}

// newStringBuilder is [storage.RealmPart.NewStringBuilder].
func (q Context) newStringBuilder(b *strings.Builder, ascii bool) storage.Value {
	return q.realm.NewStringBuilder(b, ascii)
}

// unitString is [storage.RealmPart.UnitString].
func (q Context) unitString(u uint16) storage.Value {
	return q.realm.UnitString(u)
}

// substring is [storage.RealmPart.Substring].
func (q Context) substring(s storage.Value, start, end int) storage.Value {
	return q.realm.Substring(s, start, end)
}

// sliceString is [storage.RealmPart.SliceString].
func (q Context) sliceString(parent storage.Value, piece wtf8.String) storage.Value {
	return q.realm.SliceString(parent, piece)
}

// creationContext returns the quiet context of the creation realm of o.
func creationContext(o *storage.Object) Context {
	return Context{
		realm: o.CreationRealm(),
	}
}

// Poll is [storage.Poller.Poll].
func (q Context) Poll() {
	q.realm.Poll()
}

// intrinsic returns the intrinsic object id of q's realm, or nil when it is not initialized yet.
// It does not initialize built-ins on demand.
func (q Context) intrinsic(id storage.Intrinsic) *storage.Object {
	return q.realm.Intrinsic(id)
}

// key is [storage.Space.Key].
func (q Context) key(k storage.CommonKey) *storage.Object {
	return q.realm.Key(k)
}

// wellKnownSymbol is [storage.Space.WellKnownSymbol].
func (q Context) wellKnownSymbol(s storage.WellKnownSymbol) *storage.Object {
	return q.realm.WellKnownSymbol(s)
}

// NumberToString returns Number::toString of n as a string value.
func (q Context) NumberToString(n float64) storage.Value {
	return q.realm.NumberToString(n)
}
