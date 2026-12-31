// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"fmt"
	"hash/maphash"
	"unsafe"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const (
	// KindCount is the number of kinds.
	KindCount = kindCount

	// KindFirstObject is the first kind of objects.
	KindFirstObject = kindFirstObject

	// PackedIntThreshold is the minimum length at which dense int32 arrays compact to []int32.
	PackedIntThreshold = packedIntThreshold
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
	return newTestArrayRealm()
}

// SharesStringBacking reports whether child's text points within parent's backing byte array.
func SharesStringBacking(parent, child Value) bool {
	if ValueIsShortString(parent) || ValueIsShortString(child) {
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

// MarkDequeShared marks [start, end) of d as shared.
func MarkDequeShared(d *DequeBuf, start, end int) {
	d.markShared(start, end)
}

// HasOwnedText reports whether v carries the owned-text mark.
func HasOwnedText(v Value) bool {
	return v.IsString() && !ValueIsShortString(v) && v.o.flags&objOwnedText != 0
}

func FormatStack(poller poll.Poller, name, msg wtf8.String, limit int) wtf8.String {
	return wtf8.String(formatStack(poller, name, msg, nil, limit).Str)
}

var (
	MapRoom           = mapRoom
	NewArray          = newArray
	NewFunctionObject = newFunctionObject
)

func (b *StringBuf) WriteByte(c byte) error {
	var p Poller
	return b.writeByte(&p, c)
}

func (b *StringBuf) MarkShared(n int) {
	b.markShared(n)
}

// CorruptPropCacheEntryForTest writes an unvalidated CacheEntry directly into c's first (slot 0),
// second (slot 1), or overflow[0] (slot 2) slot for testing ekumavalidate checks.
func CorruptPropCacheEntryForTest(c *PropCache, slot int, kind uint8, shape, next *Shape, holder *Object) {
	e := CacheEntry{
		shape:  shape,
		kind:   kind,
		holder: holder,
		next:   next,
	}
	switch slot {
	case 0:
		c.first = e
	case 1:
		c.second = e
	case 2:
		if c.reads == nil {
			c.reads = &namedReads{}
		}
		if c.reads.poly == nil {
			c.reads.poly = new(cacheOverflow)
		}
		c.reads.poly.entries[0] = e
	}
}

// CorruptGlobalCacheForTest writes unvalidated fields directly into c for testing ekumavalidate checks.
func CorruptGlobalCacheForTest(c *GlobalCache, shape *Shape, holder *Object) {
	c.shape = shape
	c.holder = holder
}

func (o *PropertyObject) Init() *Object {
	return o.init()
}

func (s *Shape) Without(key *Object) *Shape {
	return s.without(key)
}

func SpaceNewShape(sp *Space, proto *Object, r *RealmPart, family shapeFamily) *Shape {
	return sp.newShape(proto, r, family)
}

func RealmNewOwnedASCIIString(r *RealmPart, s wtf8.String) Value {
	return r.newOwnedASCIIString(s)
}

func ObjectInitSlots(o *Object, storage []Value) {
	o.initSlots(storage)
}

func ObjectAppendSlot(o *Object, v Value) {
	o.appendSlot(v)
}

func ObjectInitElems(o *Object, storage []Value) {
	o.initElems(storage)
}

func ObjectPackNumsForTest(o *Object, nums []float64) {
	o.packNums(nums)
}

func ObjectReserveElems(o *Object, n int) {
	o.reserveElems(n)
}

const (
	IdleSweepInterval   = idleSweepInterval
	KindFunction        = kindFunction
	KindHTMLDDA         = kindHTMLDDA
	KindNumber          = kindNumber
	PinnedElems         = pinnedElems
	PinnedSlots         = pinnedSlots
	PrimitiveStringRoot = primitiveStringRoot
)

func (d *ErrorData) Pending() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pending
}

func NewErrorObjectForTest(r *RealmPart, d *ErrorData) Value {
	return ObjectValue(NewObjectWithState(r.shapes.object, ClassError, d))
}

// InternedIsStrongForTest reports whether s is currently held by a strong reference in r's string table.
func InternedIsStrongForTest(r *RealmPart, s wtf8.String) bool {
	if len(s) > largeInternedBytes {
		h := maphash.String(largeStringSeed, string(s))
		b, ok := r.strings.large.entries[h]
		if !ok {
			return false
		}
		if b.only.strong != nil && ObjectRawString(b.only.strong) == s {
			return true
		}
		for _, ref := range b.extra {
			if ref.strong != nil && ObjectRawString(ref.strong) == s {
				return true
			}
		}
		return false
	}
	ref, ok := r.strings.interned.entries[s]
	return ok && ref.strong != nil
}

// IsKeptForTest reports whether o has objKept set.
func IsKeptForTest(o *Object) bool {
	return isKept(o)
}

// SyncStringTableEpochForTest sweeps r's string table once to align its epoch with the current GC epoch.
func SyncStringTableEpochForTest(r *RealmPart) {
	sweptTableSweep(&r.strings.interned, poll.Noop{}, isKept)
	largeStringSweep(&r.strings.large, poll.Noop{})
}

// LargeStringTableForTest wraps largeStringTable for deterministic hash-collision tests.
type LargeStringTableForTest struct {
	t largeStringTable
}

func (l *LargeStringTableForTest) LookupHash(h uint64, s wtf8.String) *Object {
	return largeStringLookupHash(&l.t, poll.Noop{}, h, s)
}

func (l *LargeStringTableForTest) LookupHashPolled(p poll.Poller, h uint64, s wtf8.String) *Object {
	return largeStringLookupHash(&l.t, poll.Active{Poller: p}, h, s)
}

func (l *LargeStringTableForTest) AddHash(h uint64, o *Object) {
	largeStringAddHash(&l.t, poll.Noop{}, h, o)
}

func (l *LargeStringTableForTest) AddHashPolled(p poll.Poller, h uint64, o *Object) {
	largeStringAddHash(&l.t, poll.Active{Poller: p}, h, o)
}

func (l *LargeStringTableForTest) Sweep() {
	largeStringSweep(&l.t, poll.Noop{})
}

func (l *LargeStringTableForTest) SweepAt() int {
	return l.t.sweepAt
}

func (l *LargeStringTableForTest) Epoch() uint32 {
	return l.t.epoch
}

func (l *LargeStringTableForTest) Count() int {
	return l.t.count
}

func (l *LargeStringTableForTest) BucketCount() int {
	return len(l.t.entries)
}

func (l *LargeStringTableForTest) EntriesIsNil() bool {
	return l.t.entries == nil
}

func (l *LargeStringTableForTest) Peak() int {
	return l.t.peak
}

// NewLargeInternedObjectForTest creates an interned string object with cloned text for table tests.
func NewLargeInternedObjectForTest(r *RealmPart, s wtf8.String, kept bool) *Object {
	flags := objInterned
	if kept {
		flags |= objKept
	}
	o := &keyTextObject{
		kind:  KindString,
		flags: flags,
		shape: sharedStringShape,
		text:  wtf8.Clone(&r.Poller, s),
		keyID: r.strings.allocKeyID(),
	}
	return newText(&o.textObject)
}

// LookupInternedForTest looks up s in r's interned string tables without inserting.
func LookupInternedForTest(r *RealmPart, s wtf8.String) *Object {
	return r.lookupInterned(s)
}

// WeakStringBackingForTest returns a weak pointer to the first byte of o's string backing array.
func WeakStringBackingForTest(o *Object) weak.Pointer[byte] {
	return weak.Make(unsafe.StringData(string(ObjectRawString(o))))
}

// SweptTableForTest wraps sweptTable[int, int] for testing periodic sweep scaling.
type SweptTableForTest struct {
	t sweptTable[int, int]
}

func (s *SweptTableForTest) Get(key int) *int {
	return s.t.get(key)
}

func (s *SweptTableForTest) Put(key int, v *int, minSweep int, storeWeak bool) {
	s.t.put(nil, key, v, minSweep, storeWeak, nil)
}

func (s *SweptTableForTest) Sweep() {
	s.t.sweep(nil, nil)
}

func (s *SweptTableForTest) IsStrong(key int) bool {
	ref, ok := s.t.entries[key]
	return ok && ref.strong != nil
}

func (s *SweptTableForTest) EntriesIsNil() bool {
	return s.t.entries == nil
}

func (s *SweptTableForTest) Peak() int {
	return s.t.peak
}

// SparseIndicesCapForTest returns the number of entries retained in r's sparseIndexCache.
func SparseIndicesCapForTest(r *RealmPart) int {
	return r.sparseIndices.retainedCount()
}

// ListSparseIndicesForTest populates r's sparseIndexCache for o and returns the cached slice length.
func ListSparseIndicesForTest(r *RealmPart, o *Object) int {
	return len(r.sparseIndices.list(o))
}

// SymbolRegistryCountForTest returns the number of map entries in r's symbolRegistry.
func SymbolRegistryCountForTest(r *RealmPart) int {
	n := len(r.symbolRegistry.table.entries)
	if r.symbolRegistry.large != nil {
		n += r.symbolRegistry.large.count
	}
	return n
}

// WeakTableKeysRoomForTest returns t.keys.room (or 0 if t.keys is nil).
func WeakTableKeysRoomForTest(t *WeakTable) int {
	if t.keys == nil {
		return 0
	}
	t.keys.mu.Lock()
	defer t.keys.mu.Unlock()
	return t.keys.room
}

// WeakTableKeysSweepAtForTest returns t.keys.sweepAt (or 0 if t.keys is nil).
func WeakTableKeysSweepAtForTest(t *WeakTable) int {
	if t.keys == nil {
		return 0
	}
	t.keys.mu.Lock()
	defer t.keys.mu.Unlock()
	return t.keys.sweepAt
}

// ShapeExtraEpochForTest returns s.extraEpoch.
func ShapeExtraEpochForTest(s *Shape) uint32 {
	return s.extraEpoch
}

// ShapeTransitionEpochForTest returns s.transitions.rest.epoch.
func ShapeTransitionEpochForTest(s *Shape) uint32 {
	return s.transitions.rest.epoch
}

// WeakTablePrimSlotsLenForTest returns len(t.prims.slots) (or 0 if t.prims is nil).
func WeakTablePrimSlotsLenForTest(t *WeakTable) int {
	if t.prims == nil {
		return 0
	}
	return len(t.prims.slots)
}

// WeakTableConsistentForTest checks internal invariants across t, t.keys, t.prims, and keys.
func WeakTableConsistentForTest(t *WeakTable, keys []Value) error {
	if t.keys != nil {
		t.keys.mu.Lock()
		n, room := len(t.keys.entries), t.keys.room
		t.keys.mu.Unlock()
		if room < n {
			return fmt.Errorf("weakTableKeys.room=%d < len(entries)=%d", room, n)
		}
	}
	for i, k := range keys {
		w := k.o.weak()
		if w == nil {
			continue
		}
		var inFirst, inRest bool
		var stored Value
		if ex := w.extra; ex != nil && ex.self != (weak.Pointer[weakEntries]{}) {
			ex.mu.Lock()
			if w.firstTable == t.self {
				inFirst = true
				stored = w.first
			}
			if v, ok := ex.rest[t.self]; ok {
				inRest = true
				stored = v
			}
			ex.mu.Unlock()
		} else if w.firstTable == t.self {
			inFirst = true
			stored = w.first
		}
		inPrim := t.findPrim(w.extra) != nil
		locations := 0
		if inFirst {
			locations++
		}
		if inRest {
			locations++
		}
		if inPrim {
			locations++
		}
		if locations > 1 {
			return fmt.Errorf("key %d stored in multiple locations: first=%v rest=%v prim=%v", i, inFirst, inRest, inPrim)
		}
		needsTracking := (inFirst || inRest) && !isWeakPrimitive(stored)
		var tracked bool
		if t.keys != nil && w.extra != nil && w.extra.self != (weak.Pointer[weakEntries]{}) {
			t.keys.mu.Lock()
			_, tracked = t.keys.entries[w.extra.self]
			t.keys.mu.Unlock()
		}
		if needsTracking && !tracked {
			return fmt.Errorf("key %d has heap value in table but is not tracked in t.keys", i)
		}
		if !needsTracking && tracked {
			return fmt.Errorf("key %d has no heap value in table but is still tracked in t.keys", i)
		}
	}
	return nil
}

// ElemsLenAndSparseForTest returns o.elemsLen and whether objSparse is set on o.
func ElemsLenAndSparseForTest(o *Object) (int, bool) {
	return ObjectElemCount(o), o.flags&objSparse != 0
}

// ObjectTailIsNilForTest reports whether o has a nil objectTail.
func ObjectTailIsNilForTest(o *Object) bool {
	return o.objectTail == nil
}

// ObjectWithNumsLayoutForTest returns (objectSize, numSlotsOffset, boxedSizes, numSizes,
// numSlotsPtrEnd) for verifying that [1..4]float64 storage sits past the pointer prefix of
// objectWithNums.
func ObjectWithNumsLayoutForTest() (objSize, storageOff uintptr, boxedSizes, numSizes [4]uintptr) {
	objSize = unsafe.Sizeof(Object{})
	storageOff = numSlotsOffset
	boxedSizes = [4]uintptr{
		unsafe.Sizeof(objectWith[[1]Value]{}),
		unsafe.Sizeof(objectWith[[2]Value]{}),
		unsafe.Sizeof(objectWith[[3]Value]{}),
		unsafe.Sizeof(objectWith[[4]Value]{}),
	}
	numSizes = [4]uintptr{
		unsafe.Sizeof(objectWithNums[[1]float64]{}),
		unsafe.Sizeof(objectWithNums[[2]float64]{}),
		unsafe.Sizeof(objectWithNums[[3]float64]{}),
		unsafe.Sizeof(objectWithNums[[4]float64]{}),
	}
	return objSize, storageOff, boxedSizes, numSizes
}

// WeakElemsBackingForTest returns a weak pointer to the backing allocation of o's elements.
func WeakElemsBackingForTest(o *Object) weak.Pointer[byte] {
	if o.objectTail == nil || o.elemsLen == 0 || o.elemsData == nil {
		return weak.Pointer[byte]{}
	}
	return weak.Make((*byte)(o.elemsData))
}

// InternedCountForTest returns the number of entries in r.strings.interned.
func InternedCountForTest(r *RealmPart) int {
	return len(r.strings.interned.entries)
}

const MinPrivateShrinkCap = minPrivateShrinkCap

// NewTestTwoRealms returns two realms sharing one Space with function and object shapes initialized.
func NewTestTwoRealms() (a, b *RealmPart) {
	sp := &Space{}
	SpaceInitPrimitiveShapes(sp)
	initRealm := func() *RealmPart {
		r := &RealmPart{Space: sp}
		objProto := NewObject(SpaceNewShape(sp, nil, r, OrdinaryRoot))
		fnProto := NewObject(SpaceNewShape(sp, objProto, r, OrdinaryRoot))
		r.SetIntrinsic(IntrinsicObjectPrototype, objProto)
		r.SetIntrinsic(IntrinsicFunctionPrototype, fnProto)
		r.shapes.object = SpaceNewShape(sp, objProto, r, OrdinaryRoot)
		r.shapes.function = RealmFunctionShapeFor(r, fnProto)
		r.shapes.materializedFunction = RealmShapeFor(r, fnProto)
		return r
	}
	return initRealm(), initRealm()
}

// NewLazyNativeFuncForTest creates an unmaterialized native function object owned by r.
func NewLazyNativeFuncForTest(r *RealmPart, name wtf8.String, length int32) *Object {
	info := &nativeInfo{
		realm:  r,
		name:   name,
		length: length,
	}
	return newFunctionObject(r.shapes.function, &Function{info: info})
}

// ShapeRealm returns the owning RealmPart of o's shape.
func ShapeRealm(o *Object) *RealmPart {
	return o.shape.realm
}

// PinSlotsForTest marks o's slots backing storage as pinned and returns the full backing slice.
func PinSlotsForTest(o *Object) []Value {
	o.pinned |= pinnedSlots
	s := o.slotsSlice()
	return s[:cap(s)]
}

// LargeInternedCountForTest returns the number of entries in r.strings.large.entries.
func LargeInternedCountForTest(r *RealmPart) int {
	return len(r.strings.large.entries)
}

// LargeInternedSweepAtForTest returns r.strings.large.sweepAt.
func LargeInternedSweepAtForTest(r *RealmPart) int {
	return r.strings.large.sweepAt
}

// LargeInternedEpochForTest returns r.strings.large.epoch.
func LargeInternedEpochForTest(r *RealmPart) uint32 {
	return r.strings.large.epoch
}

// WeakPrimsIsNilForTest reports whether t.prims is nil.
func WeakPrimsIsNilForTest(t *WeakTable) bool {
	return t.prims == nil
}

// SparseIndexCacheCapForTest returns the number of entries retained in sp's sparseIndexCache.
func SparseIndexCacheCapForTest(sp *Space) int {
	return sp.sparseIndices.retainedCount()
}

// SparseIndexCacheSlotsForTest is the maximum slot count of sparseIndexCache.
const SparseIndexCacheSlotsForTest = sparseIndexCacheSlots

// SparseIndexCacheHasShapeForTest reports whether s is currently cached in sp's sparseIndexCache.
func SparseIndexCacheHasShapeForTest(sp *Space, s *Shape) bool {
	return sp.sparseIndices.hasShape(s)
}

// SparseIndexCacheCountForTest returns the number of cached shapes in sp's sparseIndexCache.
func SparseIndexCacheCountForTest(sp *Space) int {
	return sp.sparseIndices.count
}

// LargeIndexCacheCountForTest returns the number of cached shapes in sp's largeIndexCache.
func LargeIndexCacheCountForTest(sp *Space) int {
	return sp.largeIndices.count
}

// LargeIndexCacheCapForTest returns the number of entries retained in sp's largeIndexCache.
func LargeIndexCacheCapForTest(sp *Space) int {
	return sp.largeIndices.retainedCount()
}

// LargeIndexCacheNextGEForTest queries sp's largeIndexCache for o starting at target.
func LargeIndexCacheNextGEForTest(sp *Space, o *Object, target int64) (int64, bool) {
	return sp.largeIndices.nextGE(o, target)
}

// ObjectSlotsWeakForTest returns a weak pointer to o's current slot backing array, if any.
func ObjectSlotsWeakForTest(o *Object) weak.Pointer[Value] {
	if o.slots == nil {
		return weak.Pointer[Value]{}
	}
	return weak.Make(o.slots)
}

// PopulateSparseIndexCacheForTest populates sp.sparseIndices from o.
func PopulateSparseIndexCacheForTest(o *Object) []uint32 {
	return o.shape.space.sparseIndices.list(o)
}

// ObjectSlotRoomForTest returns the capacity of o's slot storage.
func ObjectSlotRoomForTest(o *Object) int {
	return o.slotRoom()
}

// MapBlockTakeCapForTest stores a Value slice of backingCap in a fresh mapBlock and returns
// the capacity of a slice taken for wantCap.
func MapBlockTakeCapForTest(backingCap, wantCap int) (int, bool) {
	var m mapBlock[Value]
	buf := make([]Value, 0, backingCap)
	for range 64 {
		m.put(buf)
		if got := m.take(wantCap); got != nil {
			return cap(got), true
		}
	}
	return 0, false
}

// FunctionMaterializeConsistentForTest checks that the function object o is either
// completely unmaterialized or completely materialized with length and name properties.
func FunctionMaterializeConsistentForTest(r *RealmPart, o *Object) error {
	if o == nil || o.fn == nil {
		return fmt.Errorf("object has nil function state")
	}
	if !o.fn.materialized {
		if o.flags&objExotic == 0 {
			return fmt.Errorf("unmaterialized function cleared objExotic")
		}
		if o.shape != r.shapes.function {
			return fmt.Errorf("unmaterialized function changed shape")
		}
		if got := ObjectSlotCount(o); got != 0 {
			return fmt.Errorf("unmaterialized function has %d own slots, want 0", got)
		}
		return nil
	}
	if o.flags&objExotic != 0 {
		return fmt.Errorf("materialized function retained objExotic")
	}
	if o.shape == r.shapes.function {
		return fmt.Errorf("materialized function kept lazy function shape")
	}
	for _, key := range []CommonKey{KeyLength, KeyName} {
		p, ok := o.shape.Lookup(r.Key(key))
		if !ok {
			return fmt.Errorf("materialized function missing property %v", key)
		}
		if int(p.slot) >= ObjectSlotCount(o) {
			return fmt.Errorf("materialized function property %v slot %d out of range %d", key, p.slot, ObjectSlotCount(o))
		}
	}
	return nil
}

// ArrayStorageConsistentForTest checks structural invariants on the array object o.
func ArrayStorageConsistentForTest(o *Object) error {
	if o == nil || o.kind != KindArray {
		return fmt.Errorf("expected KindArray object")
	}
	if o.pinned&packedMask == packedMask {
		return fmt.Errorf("array has both packedInts and packedNums set")
	}
	if o.isPackedInts() && o.pinned&sharedElems != 0 {
		return fmt.Errorf("packedInts array has sharedElems set")
	}
	n := ObjectElemCount(o)
	if int64(n) > int64(o.length) {
		return fmt.Errorf("array elemsLen %d exceeds length %d", n, o.length)
	}
	if room := ObjectElemRoom(o); n > room {
		return fmt.Errorf("array elemsLen %d exceeds room %d", n, room)
	}
	if n > 0 && (o.objectTail == nil || o.elemsData == nil) {
		return fmt.Errorf("array has elemsLen %d with nil backing storage", n)
	}
	if !o.isPacked() && o.pinned&sharedElems != 0 {
		for i, v := range o.valueElems() {
			if v.IsHole() {
				return fmt.Errorf("sharedElems array contains hole at %d", i)
			}
		}
	}
	return nil
}

// ObjectShareShapeForTest converts o's private shape into a flatBased shared root shape.
func ObjectShareShapeForTest(o *Object) {
	o.shareShape()
}

// PropCacheFirstForTest returns a copy of c.first for white-box cache-slot tests.
func PropCacheFirstForTest(c *PropCache) CacheEntry {
	return c.first
}

// PropCacheSecondForTest returns a copy of c.second for white-box cache-slot tests.
func PropCacheSecondForTest(c *PropCache) CacheEntry {
	return c.second
}

// PropCacheHasOverflowForTest reports whether c has a polymorphic overflow table.
func PropCacheHasOverflowForTest(c *PropCache) bool {
	return c.overflow() != nil
}

// ForwardCtorEntriesForTest returns the applyEpoch and per-entry epochs and root shapes
// currently stored in fc.
func ForwardCtorEntriesForTest(fc *forwardCtor) (applyEpoch uint64, epochs []uint64, roots []*Shape) {
	epochs = make([]uint64, fc.entryCount)
	roots = make([]*Shape, fc.entryCount)
	for i := range fc.entryCount {
		epochs[i] = fc.entries[i].epoch
		roots[i] = fc.entries[i].root
	}
	return fc.applyEpoch, epochs, roots
}

// ForwardCtorApplyRefIsNilForTest reports whether fc.applyRef is nil.
func ForwardCtorApplyRefIsNilForTest(fc *forwardCtor) bool {
	return fc.applyRef == nil
}

// ForwardCtorSeedForTest seeds fc with a single entry and non-nil applyRef/applyEpoch,
// then removes slot 0 via removeSlot for unit testing.
func ForwardCtorSeedAndRemoveOnlySlotForTest(fc *forwardCtor, root *Shape, epoch uint64) {
	var dummy Value
	fc.applyRef = &dummy
	fc.applyEpoch = epoch
	fc.entries[0] = forwardCtorEntry{
		root:  root,
		epoch: epoch,
	}
	fc.entryCount = 1
	fc.nextSlot = 0
	fc.removeSlot(0)
}

// ErrorRetainedForTest reports whether e still retains raw or data after formatting.
func ErrorRetainedForTest(e *Error) (hasRaw, hasData bool) {
	return e.raw != "", e.data != nil
}

// MaxBuiltinGlobalNameLenForTest returns the cached maximum built-in global name length.
func MaxBuiltinGlobalNameLenForTest() int {
	return maxBuiltinGlobalNameLen
}
