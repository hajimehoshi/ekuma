// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package quiet holds the operations that run no script or host code, for the engine and for the
// built-in objects, and the fast forms of built-in functions made of them. It must not depend on
// the engine.
package quiet

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Context binds operations that run no script or host code to one realm of an agent.
// A shortcut must preserve the ordinary result and effects or decline before changing observable state.
type Context struct {
	Realm *storage.RealmPart

	// Discard says that the caller discards the return value of a method kernel, so the kernel
	// may return Undefined after performing all observable effects.
	Discard bool
}

// ContextOf returns the quiet context of the realm that embeds r.
func ContextOf(r *storage.RealmPart) Context {
	return Context{
		Realm: r,
	}
}

// ContextOfDiscard returns the quiet context of the realm that embeds r with the given Discard flag.
func ContextOfDiscard(r *storage.RealmPart, discard bool) Context {
	return Context{
		Realm:   r,
		Discard: discard,
	}
}

// NewArray is [storage.RealmPart.NewArray].
func (q Context) NewArray(elems []storage.Value) *storage.Object {
	return q.Realm.NewArray(elems)
}

// NewArrayPair is [storage.RealmPart.NewArrayPair].
func (q Context) NewArrayPair(a, b storage.Value) *storage.Object {
	return q.Realm.NewArrayPair(a, b)
}

// NewString is [storage.RealmPart.NewString].
func (q Context) NewString(s wtf8.String) storage.Value {
	return q.Realm.NewString(s)
}

// NewASCIIString is [storage.RealmPart.NewASCIIString].
func (q Context) NewASCIIString(s wtf8.String) storage.Value {
	return q.Realm.NewASCIIString(s)
}

// NewASCIIStringBytes is [storage.RealmPart.NewASCIIStringBytes].
func (q Context) NewASCIIStringBytes(b []byte) storage.Value {
	return q.Realm.NewASCIIStringBytes(b)
}

// NewStringBytes is [storage.RealmPart.NewStringBytes].
func (q Context) NewStringBytes(b []byte) storage.Value {
	return q.Realm.NewStringBytes(b)
}

// NewStringBuilder is [storage.RealmPart.NewStringBuilder].
func (q Context) NewStringBuilder(b *strings.Builder, ascii bool) storage.Value {
	return q.Realm.NewStringBuilder(b, ascii)
}

// UnitString is [storage.RealmPart.UnitString].
func (q Context) UnitString(u uint16) storage.Value {
	return q.Realm.UnitString(u)
}

// Substring is [storage.RealmPart.Substring].
func (q Context) Substring(s storage.Value, start, end int) storage.Value {
	return q.Realm.Substring(s, start, end)
}

// SliceString is [storage.RealmPart.SliceString].
func (q Context) SliceString(parent storage.Value, piece wtf8.String) storage.Value {
	return q.Realm.SliceString(parent, piece)
}

// CreationContext returns the quiet context of the creation realm of o.
func CreationContext(o *storage.Object) Context {
	return Context{
		Realm: o.CreationRealm(),
	}
}

// Poll is [storage.Poller.Poll].
func (q Context) Poll() {
	q.Realm.Poll()
}

// Intrinsic returns the intrinsic object id of q's realm, or nil when it is not initialized yet.
// It does not initialize built-ins on demand.
func (q Context) Intrinsic(id storage.Intrinsic) *storage.Object {
	return q.Realm.Intrinsic(id)
}

// Key is [storage.Space.Key].
func (q Context) Key(k storage.CommonKey) *storage.Object {
	return q.Realm.Key(k)
}

// WellKnownSymbol is [storage.Space.WellKnownSymbol].
func (q Context) WellKnownSymbol(s storage.WellKnownSymbol) *storage.Object {
	return q.Realm.WellKnownSymbol(s)
}

// NumberToString returns Number::toString of n as a string value.
func (q Context) NumberToString(n float64) storage.Value {
	return q.Realm.NumberToString(n)
}
