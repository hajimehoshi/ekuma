// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"slices"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Space is the state of an agent that its objects and values need: the property keys and the
// strings, the symbols, the shapes that belong to no realm, the epoch and the IDs that the inline
// caches rely on, and the objects that WeakRefs keep alive. The objects of an agent lead to its
// space through their shapes. It also holds what operations on them need besides: the state of
// polling, whether the host set a clock or a time zone, the BigInt bit limit, and the RegExp
// matcher.
//
// It must not refer to the agent, a realm, a frame or an execution context, except that a shape
// records its realm. HostDefinedValue belongs to the host and is opaque to the engine.
type Space struct {
	// Poller comes first, as the interpreter loop reads its flag often.
	Poller

	keys keys

	strings stringTable

	// MissHolder holds undefined in its one slot, where the cache entries of properties that
	// were not found point.
	MissHolder *Object

	// ProtoEpoch changes whenever the prototype of an object changes, the properties of a
	// prototype object change, or the slots of a prototype object move.
	ProtoEpoch uint32

	// ProtoElemsDirty is set if a prototype may have had a stored index or changed its own
	// prototype.
	ProtoElemsDirty bool

	lastReadShapeID uint32

	nextTransSlot uint8
	transCache    weak.Pointer[[256]transCacheEntry]

	sparseIndices sparseIndexCache

	// IndexStrings holds the pre-packed strings of the smallest array indices that were made, by
	// index, and zero values for the others.
	IndexStrings []Value

	// SymbolShape is the shape of the symbols of the agent. It records the space that they belong
	// to, and no lookup starts from it.
	SymbolShape *Shape

	// matchResultShapes are the shapes of RegExp match results of the realm that made them last.
	matchResultShapes matchResultShapes

	builtins builtinLayout

	// MaxBigIntResultBits is the bit limit for checked BigInt results.
	// Tests lower it to exercise overflow with small operands.
	MaxBigIntResultBits int64

	// symbolRegistry is the GlobalSymbolRegistry List, by key.
	symbolRegistry map[wtf8.String]*Object

	// keptObjects is the [[KeptAlive]] list.
	keptObjects keptObjects

	// HasHostClock is set if a host function gives the current time.
	HasHostClock bool

	// HasHostTimeZone is set if the host configured the local time zone.
	HasHostTimeZone bool

	// RegExpMatcher matches regular expressions. Nothing that a match runs starts another one.
	RegExpMatcher regexp.Matcher

	// HostDefinedValue is the value that [Space.HostDefined] returns.
	HostDefinedValue any
}

// HostDefined returns the host-defined value of the agent.
func (sp *Space) HostDefined() any {
	return sp.HostDefinedValue
}

// HostDefined returns the host-defined value of the agent that owns o, or nil for shared values.
func (o *Object) HostDefined() any {
	if o.shape == nil || o.shape.Space == nil {
		return nil
	}
	return o.shape.Space.HostDefinedValue
}

// HostDefined returns the host-defined value of the agent that owns v, or nil for shared values.
func (v Value) HostDefined() any {
	if v.o == nil {
		return nil
	}
	return v.o.HostDefined()
}

// Owns reports whether o belongs to the agent of sp or is shared by all agents.
func (sp *Space) Owns(o *Object) bool {
	return o.shape == nil || o.shape.Space == sp || o.shape.Space == nil
}

// OwnsValue reports whether v belongs to the agent of sp or is shared by all agents.
func (sp *Space) OwnsValue(v Value) bool {
	return v.o == nil || sp.Owns(v.o)
}

// InitMissHolder creates the object that MissHolder describes, with the shape s.
func (sp *Space) InitMissHolder(s *Shape) {
	w := &tailObjectWith[[1]Value]{}
	o := w.Init()
	o.kind = KindObject
	o.shape = s
	o.pinned = PinnedSlots
	o.InitSlots(w.storage[:])
	sp.MissHolder = o
}

// InternedStringCount returns the number of entries in the interned string table of sp.
func (sp *Space) InternedStringCount() int {
	return len(sp.strings.interned.entries)
}

// BuiltinHolders returns a copy of the objects that received a private shape during built-in
// initialization.
func (sp *Space) BuiltinHolders() []*Object {
	return slices.Clone(sp.builtins.objects)
}
