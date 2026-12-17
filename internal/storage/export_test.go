// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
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
	r := newTestArrayRealm()
	r.initShortStrings()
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
	b.sb.markShared(n)
}

// HasOwnedText reports whether v carries the owned-text mark.
func HasOwnedText(v Value) bool {
	return v.IsString() && !v.IsShortString() && v.o.flags&objOwnedText != 0
}

func FormatStack(poller poll.Poller, name, msg wtf8.String, limit int) wtf8.String {
	return formatStack(poller, name, msg, nil, limit)
}

var (
	NewArray          = newArray
	NewFunctionObject = newFunctionObject
)

func (b *StringBuf) WriteByte(c byte) error {
	return b.writeByte(c)
}

func (b *ReversedBuilder) Len() int { return b.sb.Len() }

func (b *StringBuf) MarkShared(n int) {
	b.markShared(n)
}

func (e *CacheEntry) SetSetter(s *Shape, setter *Object, epoch uint64) {
	e.setSetter(s, setter, epoch)
}

func (e *CacheEntry) SetAdd(old, next *Shape, epoch uint64) {
	e.setAdd(old, next, epoch)
}

func (e *CacheEntry) SetInstanceShape(proto *Object, next *Shape) {
	e.setInstanceShape(proto, next)
}

func (e *CacheEntry) SetOwn(s *Shape, slot int32) {
	e.setOwn(s, slot)
}

func (e *CacheEntry) SetInheritedOwn(s *Shape, slot int32, epoch uint64) {
	e.setInheritedOwn(s, slot, epoch)
}

func (e *CacheEntry) SetOwnGetter(s *Shape, slot int32) {
	e.setOwnGetter(s, slot)
}

func (e *CacheEntry) SetProto(s *Shape, ref *Value, epoch uint64) {
	e.setProto(s, ref, epoch)
}

func (e *CacheEntry) SetGetter(s *Shape, getter *Object, epoch uint64) {
	e.setGetter(s, getter, epoch)
}

func (o *PropertyObject) Init() *Object {
	return o.init()
}

func (s *Shape) Without(key *Object) *Shape {
	return s.without(key)
}

func (sp *Space) NewShape(proto *Object, r *RealmPart, family shapeFamily) *Shape {
	return sp.newShape(proto, r, family)
}

func (r *RealmPart) NewOwnedASCIIString(s wtf8.String) Value {
	return r.newOwnedASCIIString(s)
}

func (o *Object) InitSlots(storage []Value) {
	o.initSlots(storage)
}

func (o *Object) AppendSlot(v Value) {
	o.appendSlot(v)
}

func (o *Object) InitElems(storage []Value) {
	o.initElems(storage)
}

func (o *Object) ReserveElems(n int) {
	o.reserveElems(n)
}

const (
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
		if b.only.strong != nil && b.only.strong.RawString() == s {
			return true
		}
		for _, ref := range b.extra {
			if ref.strong != nil && ref.strong.RawString() == s {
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
	r.strings.interned.sweep(isKept)
	r.strings.large.sweep()
}

// LargeStringTableForTest wraps largeStringTable for deterministic hash-collision tests.
type LargeStringTableForTest struct {
	t largeStringTable
}

func (l *LargeStringTableForTest) LookupHash(h uint64, s wtf8.String) *Object {
	return l.t.lookupHash(h, s)
}

func (l *LargeStringTableForTest) AddHash(h uint64, o *Object) {
	l.t.addHash(h, o)
}

func (l *LargeStringTableForTest) Sweep() {
	l.t.sweep()
}

func (l *LargeStringTableForTest) Count() int {
	return l.t.count
}

func (l *LargeStringTableForTest) BucketCount() int {
	return len(l.t.entries)
}

// NewLargeInternedObjectForTest creates an interned string object with cloned text for table tests.
func NewLargeInternedObjectForTest(r *RealmPart, s wtf8.String, kept bool) *Object {
	flags := objInterned
	if kept {
		flags |= objKept
	}
	return newText(&textObject{
		kind:       KindString,
		flags:      flags,
		shape:      r.strings.shape,
		text:       wtf8.Clone(&r.Poller, s),
		objectTail: &zeroTail,
	})
}

// LookupInternedForTest looks up s in r's interned string tables without inserting.
func LookupInternedForTest(r *RealmPart, s wtf8.String) *Object {
	return r.lookupInterned(s)
}

// WeakStringBackingForTest returns a weak pointer to the first byte of o's string backing array.
func WeakStringBackingForTest(o *Object) weak.Pointer[byte] {
	return weak.Make(unsafe.StringData(string(o.RawString())))
}

// SweptTableForTest wraps sweptTable[int, int] for testing periodic sweep scaling.
type SweptTableForTest struct {
	t sweptTable[int, int]
}

func (s *SweptTableForTest) Get(key int) *int {
	return s.t.get(key)
}

func (s *SweptTableForTest) Put(key int, v *int, minSweep int, storeWeak bool) {
	s.t.put(key, v, minSweep, storeWeak, nil)
}

func (s *SweptTableForTest) Sweep() {
	s.t.sweep(nil)
}

func (s *SweptTableForTest) IsStrong(key int) bool {
	ref, ok := s.t.entries[key]
	return ok && ref.strong != nil
}

// SparseIndicesCapForTest returns the capacity of r's sparseIndexCache.indices slice.
func SparseIndicesCapForTest(r *RealmPart) int {
	return cap(r.sparseIndices.indices)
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

// WeakTablePrimSlotsLenForTest returns len(t.prims.slots) (or 0 if t.prims is nil).
func WeakTablePrimSlotsLenForTest(t *WeakTable) int {
	if t.prims == nil {
		return 0
	}
	return len(t.prims.slots)
}

// ElemsLenAndSparseForTest returns len(o.elems) and whether objSparse is set on o.
func ElemsLenAndSparseForTest(o *Object) (int, bool) {
	return len(o.elems), o.flags&objSparse != 0
}

// WeakElemsBackingForTest returns a weak pointer to the first element of o.elems.
func WeakElemsBackingForTest(o *Object) weak.Pointer[Value] {
	if len(o.elems) == 0 {
		return weak.Pointer[Value]{}
	}
	return weak.Make(&o.elems[0])
}

// InternedCountForTest returns the number of entries in r.strings.interned.
func InternedCountForTest(r *RealmPart) int {
	return len(r.strings.interned.entries)
}

const MinPrivateShrinkCap = minPrivateShrinkCap

// NewTestTwoRealms returns two realms sharing one Space with function and object shapes initialized.
func NewTestTwoRealms() (a, b *RealmPart) {
	sp := &Space{}
	sp.InitPrimitiveShapes()
	initRealm := func() *RealmPart {
		r := &RealmPart{Space: sp}
		objProto := NewObject(sp.NewShape(nil, r, OrdinaryRoot))
		fnProto := NewObject(sp.NewShape(objProto, r, OrdinaryRoot))
		r.SetIntrinsic(IntrinsicObjectPrototype, objProto)
		r.SetIntrinsic(IntrinsicFunctionPrototype, fnProto)
		r.shapes.object = sp.NewShape(objProto, r, OrdinaryRoot)
		r.shapes.function = r.FunctionShapeFor(fnProto)
		r.shapes.materializedFunction = r.ShapeFor(fnProto)
		r.shapes.str = sp.NewShape(nil, r, PrimitiveStringRoot)
		r.initShortStrings()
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

// CurrentGCEpoch exposes currentGCEpoch for tests.
func CurrentGCEpoch() uint32 {
	return currentGCEpoch()
}

// LargeInternedCountForTest returns the number of entries in r.strings.large.entries.
func LargeInternedCountForTest(r *RealmPart) int {
	return len(r.strings.large.entries)
}

// WeakPrimsIsNilForTest reports whether t.prims is nil.
func WeakPrimsIsNilForTest(t *WeakTable) bool {
	return t.prims == nil
}

// SparseIndexCacheCapForTest returns the capacity of sp.sparseIndices.indices.
func SparseIndexCacheCapForTest(sp *Space) int {
	return cap(sp.sparseIndices.indices)
}

// PopulateSparseIndexCacheForTest populates sp.sparseIndices from o.
func PopulateSparseIndexCacheForTest(o *Object) []uint32 {
	return o.shape.space.sparseIndices.list(o)
}
