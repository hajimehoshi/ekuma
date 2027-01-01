// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"slices"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/regexp"
)

// Space is the state of an agent that its objects and values need: the property keys and the
// strings, the symbols, the shapes that belong to no realm, the epoch and the IDs that the inline
// caches rely on, and the objects that WeakRefs keep alive. The objects of an agent lead to its
// space through their shapes. It also holds what operations on them need besides: the state of
// polling, whether the host set a clock or a time zone, the BigInt bit limit, and the RegExp
// matcher.
//
// It must not refer to the agent, a realm, a frame or an execution context, except that a shape
// records its realm. hostDefinedValue belongs to the host and is opaque to the engine.
type Space struct {
	// Poller comes first, as the interpreter loop reads its flag often.
	Poller

	keys keys

	strings stringTable

	// missHolder holds undefined in its one slot, where the cache entries of properties that
	// were not found point.
	missHolder *Object

	// protoEpoch changes whenever the prototype of an object changes, the properties of a
	// prototype object change, or the slots of a prototype object move.
	protoEpoch uint64

	// crossRealmProtoEpoch advances whenever a prototype object is linked to a prototype
	// from a foreign realm, invalidating cached own-property shapes that may now retain it.
	crossRealmProtoEpoch uint64

	// protoElemsDirty is set if a prototype may have had a stored index or changed its own
	// prototype.
	protoElemsDirty bool

	lastReadShapeID uint32
	nextShapeID     uint64

	nextTransSlot        uint8
	transCachePuts       uint8
	transCacheSkip       uint8
	transCacheHits       uint16
	transCacheHitsAtPuts uint16
	transCacheEpoch      uint32
	transCacheDisabled   bool
	//ekuma:retention-policy execution-scoped shape transition cache pinned only during enterBoundary and cleared on host callbacks, GC epoch change, and exit
	transCache     *[256]transCacheEntry
	transCacheWeak weak.Pointer[[256]transCacheEntry]

	sparseIndices    sparseIndexCache
	largeIndices     largeIndexCache
	transitionShapes sweptTable[uint64, Shape]
	lastSweepEpoch   uint32

	// indexStrings holds the pre-packed strings of the smallest array indices that were made, by
	// index, and zero values for the others.
	//ekuma:retention-policy per-space array index string cache bounded by indexStringCount (1024)
	indexStrings []Value

	// symbolShape is the shape of the symbols of the agent. It records the space that they belong
	// to, and no lookup starts from it.
	symbolShape *Shape

	builtins builtinLayout

	// maxBigIntResultBits is the bit limit for checked BigInt results.
	// Tests lower it to exercise overflow with small operands.
	maxBigIntResultBits int64

	// symbolRegistry is the GlobalSymbolRegistry List, by key.
	symbolRegistry symbolRegistry

	// keptObjects is the [[KeptAlive]] list.
	keptObjects keptObjects

	// hasHostClock is set if a host function gives the current time.
	hasHostClock bool

	// hasHostTimeZone is set if the host configured the local time zone.
	hasHostTimeZone bool

	// hasDateTimeZoneNameHook is set if Date formatting calls an ECMA-402 time zone name hook.
	hasDateTimeZoneNameHook bool

	// regExpMatcher matches regular expressions. Nothing that a match runs starts another one.
	regExpMatcher regexp.Matcher

	// hostDefinedValue is the value that [Space.HostDefined] returns.
	hostDefinedValue any
}

func (sp *Space) allocShapeID() uint64 {
	if sp == nil {
		return 0
	}
	sp.nextShapeID++
	return sp.nextShapeID
}

// SpaceInitPrimitiveShapes initializes the agent's realm-independent symbol shape.
func SpaceInitPrimitiveShapes(sp *Space) {
	sp.symbolShape = &Shape{
		id:    sp.allocShapeID(),
		space: sp,
		small: []shapeEntry{},
	}
}

func SpaceMissHolder(sp *Space) *Object                 { return sp.missHolder }
func SpaceProtoEpoch(sp *Space) uint64                  { return sp.protoEpoch }
func SpaceCrossRealmProtoEpoch(sp *Space) uint64        { return sp.crossRealmProtoEpoch }
func SpaceProtoElemsDirty(sp *Space) bool               { return sp.protoElemsDirty }
func SpaceIndexStrings(sp *Space) []Value               { return sp.indexStrings }
func SpaceSetIndexStrings(sp *Space, s []Value)         { sp.indexStrings = s }
func SpaceMaxBigIntResultBits(sp *Space) int64          { return sp.maxBigIntResultBits }
func SpaceSetMaxBigIntResultBits(sp *Space, n int64)    { sp.maxBigIntResultBits = n }
func SpaceHasHostClock(sp *Space) bool                  { return sp.hasHostClock }
func SpaceSetHasHostClock(sp *Space, v bool)            { sp.hasHostClock = v }
func SpaceHasHostTimeZone(sp *Space) bool               { return sp.hasHostTimeZone }
func SpaceSetHasHostTimeZone(sp *Space, v bool)         { sp.hasHostTimeZone = v }
func SpaceHasDateTimeZoneNameHook(sp *Space) bool       { return sp.hasDateTimeZoneNameHook }
func SpaceSetHasDateTimeZoneNameHook(sp *Space, v bool) { sp.hasDateTimeZoneNameHook = v }
func SpaceRegExpMatcher(sp *Space) *regexp.Matcher      { return &sp.regExpMatcher }
func SpaceSetHostDefined(sp *Space, v any)              { sp.hostDefinedValue = v }

// SpaceEnableTransCache allows pinning the shape transition cache and returns the previous
// disabled state for [SpaceRestoreTransCache].
func SpaceEnableTransCache(sp *Space) bool {
	prev := sp.transCacheDisabled
	sp.transCacheDisabled = false
	return prev
}

// SpaceDisableTransCache drops the strong pin on the shape transition cache and prevents
// re-pinning until restored. It returns the previous disabled state for [SpaceRestoreTransCache].
func SpaceDisableTransCache(sp *Space) bool {
	prev := sp.transCacheDisabled
	sp.transCacheDisabled = true
	sp.transCache = nil
	return prev
}

// SpaceRestoreTransCache restores the transition cache disabled state returned by
// [SpaceEnableTransCache] or [SpaceDisableTransCache], dropping any strong pin when disabled.
func SpaceRestoreTransCache(sp *Space, disabled bool) {
	sp.transCacheDisabled = disabled
	if disabled {
		sp.transCache = nil
	}
}

// CurrentGCEpoch returns the number of completed GC cycles plus one.
func CurrentGCEpoch() uint32 {
	return currentGCEpoch()
}

// GCCyclesElapsed reports whether at least two completed GC cycles have elapsed since lastEpoch,
// returning the current GC epoch.
func GCCyclesElapsed(lastEpoch uint32) (uint32, bool) {
	return gcCyclesElapsed(lastEpoch)
}

// GCCyclesElapsedAt reports whether at least two completed GC cycles have elapsed between
// lastEpoch and curEpoch.
func GCCyclesElapsedAt(lastEpoch, curEpoch uint32) bool {
	return gcCyclesElapsedAt(lastEpoch, curEpoch)
}

// SpaceNeedsSweep reports whether sp has weak or idle tables eligible for epoch sweeping.
func SpaceNeedsSweep(sp *Space) bool {
	return sp.sparseIndices.retainedCount() > maxIdleSparseIndices ||
		sp.largeIndices.retainedCount() > maxIdleSparseIndices ||
		sp.symbolRegistry.hasEntries() ||
		sp.strings.idleSweepDue() ||
		len(sp.transitionShapes.entries) > 0
}

// SpaceSweepStale advances weak-table sweeping for interned strings, the symbol registry, and
// live shape transition tables when at least two garbage collection cycles have completed since
// the last sweep.
func SpaceSweepStale(sp *Space, p poll.Poller) {
	if !SpaceNeedsSweep(sp) {
		return
	}
	SpaceSweepStaleEpoch(sp, p, currentGCEpoch())
}

// SpaceSweepStaleEpoch advances weak-table sweeping for sp using a pre-fetched GC epoch.
func SpaceSweepStaleEpoch(sp *Space, p poll.Poller, ep uint32) {
	if !gcCyclesElapsedAt(sp.lastSweepEpoch, ep) {
		return
	}
	// Loading the weak pointer during marking keeps the shape alive for that cycle.
	if sp.sparseIndices.retainedCount() > maxIdleSparseIndices {
		sp.sparseIndices.sweepStale()
	}
	if sp.largeIndices.retainedCount() > maxIdleSparseIndices {
		sp.largeIndices.sweepStale()
	}
	sp.strings.sweepIfNewEpoch(p, ep)
	sp.symbolRegistry.sweepIfNewEpoch(p, ep)
	sp.sweepTransitionShapes(p, ep)
	sp.lastSweepEpoch = ep
}

func (sp *Space) sweepTransitionShapes(p poll.Poller, ep uint32) {
	t := &sp.transitionShapes
	if len(t.entries) == 0 {
		return
	}
	t.peak = max(t.peak, len(t.entries))
	mode := poll.Active{Poller: p}
	var pacer poll.Pacer
	for id, r := range t.entries {
		poll.Step(&pacer, mode)
		s := r.value()
		if s == nil {
			delete(t.entries, id)
			continue
		}
		if len(s.transitions.rest.entries) > 0 && (gcCyclesElapsedAt(s.transitions.rest.epoch, ep) || s.transitions.rest.partial) {
			sweptTableSweep(&s.transitions.rest, mode, nil)
		}
		if len(s.transitions.rest.entries) == 0 {
			delete(t.entries, id)
		}
	}
	poll.Flush(&pacer, mode)
	if poll.ShouldShrinkMap(len(t.entries), t.peak, minShrinkSweptTable) {
		t.entries = poll.ShrinkMapMode(mode, t.entries, t.peak, minShrinkSweptTable)
		t.peak = len(t.entries)
	}
	n := len(t.entries)
	t.sweepAt = n + n/2
	t.inserts = 0
	t.partial = false
	t.epoch = ep
}

// HostDefined returns the host-defined value of the agent.
func (sp *Space) HostDefined() any {
	return sp.hostDefinedValue
}

// SpaceInitMissHolder creates the object that missHolder describes, with the shape s.
func SpaceInitMissHolder(sp *Space, s *Shape) {
	w := &tailObjectWith[[1]Value]{}
	o := w.init()
	o.kind = KindObject
	o.shape = s
	o.pinned = pinnedSlots
	o.initSlots(w.storage[:])
	sp.missHolder = o
}

// SpaceInternedStringCount returns the number of entries in the interned string table of sp.
func SpaceInternedStringCount(sp *Space) int {
	return sp.strings.count()
}

// SpaceBuiltinHolders returns a copy of the objects that received a private shape during built-in
// initialization.
func SpaceBuiltinHolders(sp *Space) []*Object {
	//ekuma:bounded-stdlib clones fixed built-in holder table
	return slices.Clone(sp.builtins.objects)
}
