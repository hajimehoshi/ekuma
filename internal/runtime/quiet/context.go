// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package quiet holds realm-bound operations and fast-path built-in kernels that run no script or
// host code, for use by internal/runtime/engine and internal/builtin.
//
// Key invariants:
//   - Package quiet must not import internal/runtime/engine. The compiler rejects that
//     import cycle. TestQuietContextBoundary checks the operations available to quiet code.
//   - A [Context] binds quiet operations to one realm of an agent. Every fast-path kernel must
//     either produce the exact observable result and side effects of the ordinary algorithm or
//     decline before mutating observable state so the caller can fall back to the general path.
//   - Quiet helpers must respect exotic objects and prototype chains rather than bypassing them
//     through raw slot reads.
package quiet

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Context binds operations that run no script or host code to one realm of an agent.
// A shortcut must preserve the ordinary result and effects or decline before changing observable state.
type Context struct {
	realm *heap.RealmPart

	// discard says that the caller discards the return value of a method kernel, so the kernel
	// may return Undefined after performing all observable effects.
	discard bool

	// bypass disables optional fast paths so differential tests exercise generic fallbacks.
	bypass bool
}

// Realm returns the realm to which q is bound.
func (q Context) Realm() *heap.RealmPart {
	return q.realm
}

// Bypass reports whether optional fast paths are disabled on q.
func (q Context) Bypass() bool {
	return q.bypass
}

// ContextOf returns the quiet context of the realm that embeds r.
func ContextOf(r *heap.RealmPart) Context {
	return Context{
		realm: r,
	}
}

// ContextOfBypass returns the quiet context of the realm that embeds r with the given bypass flag.
func ContextOfBypass(r *heap.RealmPart, bypass bool) Context {
	return Context{
		realm:  r,
		bypass: bypass,
	}
}

// ContextOfDiscard returns the quiet context of the realm that embeds r with the given discard flag.
func ContextOfDiscard(r *heap.RealmPart, discard bool) Context {
	return Context{
		realm:   r,
		discard: discard,
	}
}

// newArray is [heap.RealmPart.NewArray].
func (q Context) newArray(elems []heap.Value) *heap.Object {
	return q.realm.NewArray(elems)
}

// newArrayPair is [heap.RealmPart.NewArrayPair].
func (q Context) newArrayPair(a, b heap.Value) *heap.Object {
	return q.realm.NewArrayPair(a, b)
}

// newString returns s as a string value, declining if s exceeds the active string length limit.
func (q Context) newString(s wtf8.String) (heap.Value, bool) {
	if len(s) > limits.StringLength() {
		return heap.Value{}, false
	}
	return q.realm.NewString(s), true
}

// newASCIIStringBytes returns the ASCII bytes b as a string value, declining if b exceeds the active string length limit.
func (q Context) newASCIIStringBytes(b []byte) (heap.Value, bool) {
	if len(b) > limits.StringLength() {
		return heap.Value{}, false
	}
	return q.realm.NewASCIIStringBytes(b), true
}

// newStringBytes returns the canonical WTF-8 bytes b as a string value, declining if b exceeds the active string length limit.
func (q Context) newStringBytes(b []byte) (heap.Value, bool) {
	if len(b) > limits.StringLength() {
		return heap.Value{}, false
	}
	return q.realm.NewStringBytes(b), true
}

// newStdBuilderString returns b's canonical WTF-8 text as a string value, declining if it exceeds the active string length limit.
func (q Context) newStdBuilderString(b *strings.Builder, ascii bool) (heap.Value, bool) {
	if b.Len() > limits.StringLength() {
		return heap.Value{}, false
	}
	return q.realm.NewStdBuilderString(b, ascii), true
}

// substring is [heap.RealmPart.Substring].
func (q Context) substring(s heap.Value, start, end int) heap.Value {
	return q.realm.Substring(s, start, end)
}

// creationContext returns the quiet context of the creation realm of o.
func creationContext(o *heap.Object) Context {
	return Context{
		realm: heap.ObjectCreationRealm(o),
	}
}

// Poll is [heap.Poller.Poll].
func (q Context) Poll() {
	q.realm.Poll()
}

// ChargeAlloc is [heap.Poller.ChargeAlloc].
func (q Context) ChargeAlloc(bytes int) {
	q.realm.ChargeAlloc(bytes)
}

// ChargeWork is [heap.Poller.ChargeWork].
func (q Context) ChargeWork(n int) {
	q.realm.ChargeWork(n)
}

// intrinsic returns the intrinsic object id of q's realm, or nil when it is not initialized yet.
// It does not initialize built-ins on demand.
func (q Context) intrinsic(id heap.Intrinsic) *heap.Object {
	return heap.RealmIntrinsic(q.realm, id)
}

// key is [heap.Space.Key].
func (q Context) key(k heap.CommonKey) *heap.Object {
	return q.realm.Key(k)
}

// wellKnownSymbol is [heap.Space.WellKnownSymbol].
func (q Context) wellKnownSymbol(s heap.WellKnownSymbol) *heap.Object {
	return q.realm.WellKnownSymbol(s)
}

// NumberToString returns Number::toString of n as a string value, declining if it exceeds the active string length limit.
func (q Context) NumberToString(n float64) (heap.Value, bool) {
	v := heap.RealmNumberToString(q.realm, n)
	if v.StringByteLength() > limits.StringLength() {
		return heap.Value{}, false
	}
	return v, true
}
