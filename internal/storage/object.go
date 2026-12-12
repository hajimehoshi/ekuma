// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"unsafe"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// [Object] flags.
const (
	// ObjInterned marks a string that is the unique representative of its contents,
	// so that it can serve as a property key compared by identity.
	ObjInterned uint8 = 1 << iota

	// ObjASCIIKnown says that ObjASCII is valid.
	ObjASCIIKnown
	ObjASCII

	// ObjNotExtensible marks an object that refuses new properties.
	ObjNotExtensible

	// ObjIsProto marks an object that is the prototype of some shape. Changing the properties
	// of such an object invalidates the inline caches that looked through it.
	ObjIsProto

	// ObjFrozenLength marks an array whose length is not writable, or a private name for a method.
	ObjFrozenLength

	// ObjSparse marks an object that has properties with array index keys outside elems:
	// they are in the shape under their canonical string keys. elems only ever holds
	// data properties that are writable, enumerable and configurable.
	ObjSparse

	// ObjExotic marks an object whose named properties cannot be found by looking at its shape alone.
	ObjExotic
)

// ObjReversed marks a string whose Text holds its contents with the bytes in reverse order.
// Its bit is that of ObjFrozenLength, which only arrays and private names use. The byte length,
// the ASCII-ness and the UTF-16 length of Text are those of the contents, so only a read of the
// contents themselves needs [Object.Str].
const ObjReversed = ObjFrozenLength

// ObjExclusive marks a string or BigInt owned by a variable's register and eligible for
// in-place updates. Its bit is that of ObjSparse, which only objects use.
const ObjExclusive = ObjSparse

// objKept marks an interned string that the agent keeps alive for as long as it lives. Its bit is
// that of ObjIsProto, which strings never use.
const objKept = ObjIsProto

// objShortPlaceholder marks the shared per-length placeholder objects of packed short strings.
// Its bit is that of ObjNotExtensible, which strings never use.
const objShortPlaceholder = ObjNotExtensible

// objOwnedText marks a string whose backing text is known to be smaller than minDetachParentBytes
// and not a slice of a larger string. Its bit is that of ObjExotic, which strings never use.
const objOwnedText = ObjExotic

// [Object] pinned bits, which mark storage that stays reachable after the slots or the elements
// of the object move out of it.
const (
	// PinnedSlots and PinnedElems mark slots and elements that may be in the object's allocation.
	PinnedSlots uint8 = 1 << iota
	PinnedElems

	// PinnedGlobalSlots marks the slots of a global object or of the global lexical bindings,
	// which the inline caches of global variables point into.
	PinnedGlobalSlots
)

// SharedElems is the bit of [Object.Pinned] that marks elements which are the constants of an
// array literal, shared by the arrays that it made. They have no holes and no room for more
// elements.
const SharedElems = PinnedGlobalSlots << 1

// PackedNums is the bit of [Object.Pinned] that marks arrays and plain objects whose elements are
// stored as float64 values in the slice header of [objectTail.elems].
const PackedNums = SharedElems << 1

// PackedInts is the bit of [Object.Pinned] that marks arrays whose elements are stored as
// int32 values in the slice header of [objectTail.elems].
const PackedInts = PackedNums << 1

// PackedMask matches either packed numeric array representation.
const PackedMask = PackedNums | PackedInts

// SharedTail is the bit of [Object.Pinned] that marks an object sharing another object's
// read-only [objectTail] (in particular [RealmPart.NewArrayOfConstants] sharing the template's
// tail). Any write to the tail must give the object a tail of its own first via [Object.ownTail].
const SharedTail = PackedInts << 1

// pinnedSampled is the bit of [Object.pinned] that marks an object recorded as a shape's
// sampled instance.
const pinnedSampled = SharedTail << 1

// class distinguishes the built-in objects that have internal state or exotic behavior.
type class uint8

const (
	ClassObject class = iota
	ClassArray
	ClassFunction
	ClassError
	ClassBoolean
	ClassNumber
	ClassString
	ClassSymbol
	ClassBigInt
	ClassArguments
	ClassDate
	ClassRegExp
	ClassMap
	ClassSet
	ClassWeakMap
	ClassWeakSet
	ClassWeakRef
	ClassFinalizationRegistry
	ClassArrayBuffer
	ClassTypedArray
	ClassDataView
	ClassPromise
	ClassGenerator
	ClassProxy
	ClassGlobalProxyHandler
	ClassIterator
	ClassForIn
	ClassPrivateName
	ClassModuleNamespace
	ClassRawJSON
	ClassDisposableStack
	ClassAsyncDisposableStack
	ClassTemporal
	ClassIntl
	ClassShadowRealm
	ClassModuleSource
	// ClassLazy is an ordinary object whose properties are not defined yet.
	ClassLazy

	// ClassEvalScope is the scope of OpEvalScope, whose properties are the variables that
	// direct evals declare in a function.
	ClassEvalScope

	// classDeferredAccessor marks an internal accessor template.
	classDeferredAccessor
)

// Object is every heap value: plain objects, arrays, functions, strings, symbols, and the singletons.
type Object struct {
	kind  Kind
	class class
	flags uint8

	// pinned holds the pinned bits of the storage of slots and elems, [SharedElems],
	// [PackedNums], [PackedInts], and [SharedTail]. A string, which has none of these, holds its
	// [ConcatCount] in the low bits instead.
	pinned uint8

	// length is the length of an array (which is at least its element count), 0 or the array index
	// plus one for a string (see [Object.ArrayIndex]), or packed slotLen | slotCap<<16 for objects
	// with properties other than arrays (when slotCap < slotCapOverflow; larger capacities and
	// array slot counts live in [objectMeta]).
	length uint32

	// shape is the layout of slots. Only the singletons and internal values have none.
	shape *Shape

	// objectTail holds what plain objects and most strings do not need. It is never nil: such an
	// object shares zeroTail (or a shared template tail when [SharedTail] is set), which is never
	// written. See [Object.ownTail].
	*objectTail

	// slots points to the values of the named properties in the order of the shape. Primitive
	// values have none: a string or a symbol is a [textObject] whose text begins at this offset.
	// See [Object.Text].
	slots *Value
}

// Text returns the content of a string or the description of a symbol. A string marked
// ObjReversed holds its bytes in reverse order. Packed-string sentinels use zero bytes to carry
// only the byte length. o must be a string or a symbol.
func (o *Object) Text() wtf8.String {
	if ValidateExec && o.kind != KindString && o.kind != KindSymbol {
		panic("storage: Text on non-string/symbol object")
	}
	return (*textObject)(unsafe.Pointer(o)).text
}

// isShortPlaceholder reports whether o is a shared per-length placeholder for packed short strings.
func (o *Object) isShortPlaceholder() bool {
	return o.kind == KindString && o.flags&objShortPlaceholder != 0
}

// SetText makes s the text of the string or the symbol o.
func (o *Object) SetText(s wtf8.String) {
	if ValidateExec && (o.kind != KindString && o.kind != KindSymbol || o.isShortPlaceholder()) {
		panic("storage: SetText on non-string/symbol or short-string placeholder")
	}
	(*textObject)(unsafe.Pointer(o)).text = s
}

// textObject is an Object of a string or a symbol, with its text starting at the offset of
// [Object.slots]. Its prefix layout matches [Object] with the same pointers at the same offsets,
// followed by the length word of text and builder. Every string and symbol is allocated as a
// textObject (or [textTailObject]), so that the collector sees its pointers.
type textObject struct {
	kind   Kind
	class  class
	flags  uint8
	pinned uint8
	length uint32
	shape  *Shape
	*objectTail
	text wtf8.String

	// builder is the builder that the string is the tail or the head of: a *ReversedBuilder when
	// the string is marked ObjReversed, and a *StringBuf otherwise. See concat.go.
	builder unsafe.Pointer
}

// The prefix layouts of textObject and Object must agree.
const (
	_ = -uint(unsafe.Sizeof(Object{}) ^ (8 + 3*unsafe.Sizeof(uintptr(0))))
	_ = -uint(unsafe.Sizeof(wtf8.String("")) ^ (2 * unsafe.Sizeof(uintptr(0))))
	_ = -uint(unsafe.Sizeof(textObject{}) ^ (unsafe.Sizeof(Object{}) + 2*unsafe.Sizeof(uintptr(0))))
	_ = -uint(unsafe.Offsetof(textObject{}.length) ^ unsafe.Offsetof(Object{}.length))
	_ = -uint(unsafe.Offsetof(textObject{}.shape) ^ unsafe.Offsetof(Object{}.shape))
	_ = -uint(unsafe.Offsetof(textObject{}.objectTail) ^ unsafe.Offsetof(Object{}.objectTail))
	_ = -uint(unsafe.Offsetof(textObject{}.text) ^ unsafe.Offsetof(Object{}.slots))
)

// stringBuilder returns the builder word of the string o.
func (o *Object) stringBuilder() unsafe.Pointer {
	return (*textObject)(unsafe.Pointer(o)).builder
}

// tailBuf returns the buffer of a tail builder string, or nil.
func (o *Object) tailBuf() *StringBuf {
	return (*StringBuf)((*textObject)(unsafe.Pointer(o)).builder)
}

// headBuf returns the buffer of a reversed-head builder string, or nil.
func (o *Object) headBuf() *StringBuf {
	if p := (*textObject)(unsafe.Pointer(o)).builder; p != nil {
		return &(*ReversedBuilder)(p).sb
	}
	return nil
}

// setBufText updates the text of an exclusive builder string to sb's current contents.
func (o *Object) setBufText(sb *StringBuf) {
	(*textObject)(unsafe.Pointer(o)).text = wtf8.String(unsafe.String(unsafe.SliceData(sb.buf), len(sb.buf)))
}

func (o *Object) checkSetBufText(sb *StringBuf) {
	var want *StringBuf
	if o.flags&ObjReversed != 0 {
		want = o.headBuf()
	} else {
		want = o.tailBuf()
	}
	if o.kind != KindString || o.flags&(ObjExclusive|ObjInterned|ObjASCIIKnown|ObjASCII) != ObjExclusive|ObjASCIIKnown|ObjASCII || o.length != 0 || want != sb {
		panic("storage: SetBufText on a string that is not an exclusive ASCII builder")
	}
}

// ClearBuilder records that the string o is no longer the tail or the head of a builder.
func (o *Object) ClearBuilder() {
	if ValidateExec && (o.kind != KindString || o.isShortPlaceholder()) {
		panic("storage: ClearBuilder on non-string or short-string placeholder")
	}
	(*textObject)(unsafe.Pointer(o)).builder = nil
}

// newText returns the Object of t.
func newText(t *textObject) *Object {
	return (*Object)(unsafe.Pointer(t))
}

// textTailObject is a textObject together with its tail.
type textTailObject struct {
	textObject
	tail objectTail
}

func (t *textTailObject) Init() *Object {
	t.objectTail = &t.tail
	return newText(&t.textObject)
}

// objectTail holds the fields of an object that plain objects do not use.
type objectTail struct {
	// elems holds the properties whose keys are array indices, by index, when neither
	// [PackedNums] nor [PackedInts] is set. An element that does not exist holds Hole.
	// When [PackedNums] or [PackedInts] is set on [Object.pinned], its slice header holds
	// the []float64 or []int32 elements instead.
	elems []Value

	// fn is set for a callable object. A closure must call OwnFunction before changing its state.
	fn *Function

	// ext is the internal state of a built-in object or the push size hint of a closure.
	// For a string it is the [DequeBuf] whose both ends the string is, or, for a string that is
	// not interned, the interned string with the same content once that was looked up. For a
	// symbol it is true when the symbol has a description.
	// When the object has side data, ext is its *objectMeta, or *weakEntries when it only has
	// weak collection entries, which holds the internal state instead. See [Object.ExtState]
	// and [Object.meta].
	ext any
}

// zeroTail is the tail of the objects that have no elements, function state or internal state.
var zeroTail objectTail

// ownTail returns the tail of o, which it gives o first if o shares zeroTail or a shared tail.
func (o *Object) ownTail() *objectTail {
	if o.objectTail == &zeroTail || o.pinned&SharedTail != 0 {
		o.newTail()
	}
	return o.objectTail
}

// newTail gives o a tail of its own. It stays out of line so that ownTail can be inlined.
//
//go:noinline
func (o *Object) newTail() {
	var elems []Value
	if o.pinned&SharedTail != 0 {
		elems = o.elems
		o.pinned &^= SharedTail
	}
	o.objectTail = &objectTail{elems: elems}
}

// PropertyObject keeps an object's header and its tail in one allocation, for the objects that
// have elements, function state or internal state.
type PropertyObject struct {
	Object
	objectTail
}

func (o *PropertyObject) Init() *Object {
	o.Object.objectTail = &o.objectTail
	return &o.Object
}

// plainObject is an object without a tail of its own.
type plainObject struct {
	Object
}

func (o *plainObject) Init() *Object {
	o.Object.objectTail = &zeroTail
	return &o.Object
}

// weakTail gives an object its own tail and entry store in one allocation.
type weakTail struct {
	objectTail
	entries weakEntries
}

// objectMeta is the side data that few objects need: what indexing a non-ASCII string needs,
// the entries in weak collections of an object or a symbol, the empty shapes of the objects
// whose prototype is this object, and the room that removing the first elements of an array left.
type objectMeta struct {
	// length and cursor are the cached UTF-16 view of a string that is not ASCII:
	// its length, or 0 before it is known, and the position of the most recent access.
	// Only a string of at most MaxStringLength bytes has them, so they fit in 32 bits.
	length int32
	cursor stringPos

	// checkpoints holds the positions of the code units of such a string whose indices are
	// multiples of checkpointInterval, once an access far from cursor needed one. See
	// [checkpointsOf].
	checkpoints *[]uint32

	// weak holds the values that the weak collections associate with an object or a symbol,
	// by collection. See [WeakTable].
	weak *weakEntries

	protoShapes prototypeShapeCache

	// otherProtoShapes holds the roots for receivers with special named properties.
	otherProtoShapes *[DelegatedRoot - ArrayRoot]prototypeShapeCache

	// shiftedElems is the number of unused values before the elements of an array in their
	// storage, left by removing the first elements. It counts only while the elements have the
	// capacity shiftedCap: growing them makes the capacity greater, and the operations that can
	// make it smaller keep the two in step. See [Object.ElemsStorage].
	shiftedElems int
	shiftedCap   int

	// slotLen and slotCap hold the length and capacity of [Object.slots] for arrays with named
	// properties (other than exact-fit match results) and for objects whose slot capacity reaches
	// slotCapOverflow.
	slotLen int
	slotCap int

	// ext is the internal state of the object that has this side data.
	ext any

	// hostData is the host-defined data associated with the object.
	hostData any
}

// isEmpty reports whether m holds no non-zero side data.
func (m *objectMeta) isEmpty() bool {
	return m.length == 0 &&
		m.cursor == (stringPos{}) &&
		m.checkpoints == nil &&
		m.weak == nil &&
		m.protoShapes == (prototypeShapeCache{}) &&
		m.otherProtoShapes == nil &&
		m.shiftedElems == 0 &&
		m.shiftedCap == 0 &&
		m.slotLen == 0 &&
		m.slotCap == 0 &&
		m.ext == nil &&
		m.hostData == nil
}

// HostData returns the host data associated with o, or nil when it has none.
func (o *Object) HostData() any {
	if m := o.meta(); m != nil {
		return m.hostData
	}
	return nil
}

// SetHostData associates data with o.
func (o *Object) SetHostData(data any) {
	if data == nil {
		if m := o.meta(); m != nil {
			m.hostData = nil
		}
		return
	}
	o.ensureMeta().hostData = data
}

// ExtState returns the internal state of o.
func (o *Object) ExtState() any {
	switch ext := o.ext.(type) {
	case *objectMeta:
		return ext.ext
	case *weakEntries:
		return nil
	default:
		return ext
	}
}

// SetExtState sets the internal state of o to v.
func (o *Object) SetExtState(v any) {
	if ValidateExec && o.isShortPlaceholder() {
		panic("storage: SetExtState on short-string placeholder")
	}
	switch ext := o.ext.(type) {
	case *objectMeta:
		ext.ext = v
		return
	case *weakEntries:
		if v != nil {
			o.ownTail().ext = &objectMeta{
				weak: ext,
				ext:  v,
			}
		}
		return
	}
	if v != nil || o.objectTail != &zeroTail {
		o.ownTail().ext = v
	}
}

// ExtConcatCount returns the concatenation count of the string o, or 0.
func (o *Object) ExtConcatCount() ConcatCount {
	if ValidateExec && o.kind != KindString {
		panic("storage: ExtConcatCount on non-string")
	}
	return ConcatCount(o.pinned)
}

// CachedKey returns the cached interned property key for the string o, and reports whether there
// is one.
func (o *Object) CachedKey() (*Object, bool) {
	if ValidateExec && (o.kind != KindString || o.isShortPlaceholder()) {
		panic("storage: CachedKey on non-string or short-string placeholder")
	}
	if k, ok := o.ext.(*Object); ok {
		return k, true
	}
	if m, ok := o.ext.(*objectMeta); ok {
		k, ok := m.ext.(*Object)
		return k, ok
	}
	return nil, false
}

// meta returns the side data of o, or nil when it has none.
func (o *Object) meta() *objectMeta {
	m, _ := o.ext.(*objectMeta)
	return m
}

// ensureMeta returns the side data of o, creating it if needed.
func (o *Object) ensureMeta() *objectMeta {
	if ValidateExec && o.isShortPlaceholder() {
		panic("storage: ensureMeta on short-string placeholder")
	}
	if m := o.meta(); m != nil {
		return m
	}
	m := &objectMeta{}
	if w, ok := o.ext.(*weakEntries); ok {
		m.weak = w
	} else {
		m.ext = o.ext
	}
	o.ownTail().ext = m
	return m
}

func (o *Object) weak() *weakEntries {
	switch ext := o.ext.(type) {
	case *weakEntries:
		return ext
	case *objectMeta:
		return ext.weak
	default:
		return nil
	}
}

func (o *Object) ensureWeak() *weakEntries {
	switch ext := o.ext.(type) {
	case *weakEntries:
		return ext
	case nil:
		if o.objectTail == &zeroTail {
			t := &weakTail{}
			t.ext = &t.entries
			o.objectTail = &t.objectTail
			return &t.entries
		}
		w := &weakEntries{}
		o.ownTail().ext = w
		return w
	default:
		m := o.ensureMeta()
		if m.weak == nil {
			m.weak = &weakEntries{}
		}
		return m.weak
	}
}

// DelegatesPropertyAccess reports whether a lookup must use the object's property operations
// even when its storage has no matching key.
func (o *Object) DelegatesPropertyAccess() bool {
	if ValidateExec && !o.HasProperties() {
		panic("storage: DelegatesPropertyAccess on non-object")
	}
	return o.flags&ObjExotic != 0 && o.shape.family == DelegatedRoot
}

// IndicesInElements reports whether elems accounts for all own indexed properties.
func (o *Object) IndicesInElements() bool {
	return (o.kind == KindObject && o.class == ClassObject || o.kind == KindArray) && o.flags&(ObjSparse|ObjExotic) == 0
}

// HasSpecialNamedProperties reports whether o's named properties cannot be resolved or mutated
// through its shape alone: exotic objects (proxies, lazy objects/prototypes, functions,
// namespaces, arguments) and the global object and the global lexical bindings object of a
// realm.
func (o *Object) HasSpecialNamedProperties() bool {
	if ValidateExec && !o.HasProperties() {
		panic("storage: HasSpecialNamedProperties on non-object")
	}
	return o.flags&ObjExotic != 0 || o.pinned&PinnedGlobalSlots != 0
}

// IsPlainFieldTarget reports whether a new enumerable data field can be added directly to o's
// shape without exotic, prototype, extensibility, or global-object checks.
func (o *Object) IsPlainFieldTarget() bool {
	if ValidateExec && !o.HasProperties() {
		panic("storage: IsPlainFieldTarget on non-object")
	}
	return o.class == ClassObject && o.flags&(ObjNotExtensible|ObjIsProto|ObjExotic) == 0 && o.pinned&PinnedGlobalSlots == 0
}

// IsPlainIndexedDeleteTarget reports whether deleting an array index on o can update elems
// directly without falling back to DeleteProp (excluding exotic, sparse, String, and TypedArray).
func (o *Object) IsPlainIndexedDeleteTarget() bool {
	if ValidateExec && !o.HasProperties() {
		panic("storage: IsPlainIndexedDeleteTarget on non-object")
	}
	return o.flags&(ObjExotic|ObjSparse) == 0 && o.class != ClassString && o.class != ClassTypedArray
}

// IsPlainOwnKeysTarget reports whether o's enumerable own keys can be read directly from its
// elements and shape without invoking OwnKeys.
func (o *Object) IsPlainOwnKeysTarget() bool {
	if ValidateExec && !o.HasProperties() {
		panic("storage: IsPlainOwnKeysTarget on non-object")
	}
	return (o.class == ClassObject || o.class == ClassArray || o.class == ClassFunction) &&
		o.flags&(ObjSparse|ObjExotic) == 0 && o.pinned&PinnedGlobalSlots == 0
}

// IsPlainForInTarget reports whether for-in can enumerate o's own keys from elems and shape
// without calling OwnKeys.
func (o *Object) IsPlainForInTarget() bool {
	if ValidateExec && !o.HasProperties() {
		panic("storage: IsPlainForInTarget on non-object")
	}
	return o.flags&(ObjExotic|ObjSparse) == 0 && o.pinned&PinnedGlobalSlots == 0 && o.class != ClassString && o.class != ClassTypedArray && !o.HasHole()
}

// ProxyState returns the internal state of a Proxy object, or (nil, false) for other classes.
func (o *Object) ProxyState() (*ProxyState, bool) {
	if o.class != ClassProxy {
		return nil, false
	}
	return o.ExtState().(*ProxyState), true
}

// StringObjectValue returns the boxed primitive string of a String wrapper object, or (nil, false).
func (o *Object) StringObjectValue() (*Object, bool) {
	if o.class != ClassString {
		return nil, false
	}
	return o.ExtState().(*Object), true
}

// TypedArrayState returns the internal state of a TypedArray object, or (nil, false).
func (o *Object) TypedArrayState() (*TypedArray, bool) {
	if o.class != ClassTypedArray {
		return nil, false
	}
	return o.ExtState().(*TypedArray), true
}

// NewObject returns a new empty object with the prototype proto, which may be nil.
func (r *RealmPart) NewObject(proto *Object) *Object {
	return NewObject(r.ShapeFor(proto))
}

func NewObject(s *Shape) *Object {
	return (&plainObject{Object{
		kind:  KindObject,
		shape: s,
	}}).Init()
}

// maxInstanceSlots bounds the room for properties that NewInstance gives an object.
const maxInstanceSlots = 16

// branchedInstanceSlots is the room for properties that NewInstance gives an object when
// the objects with its shape have been given different properties.
const branchedInstanceSlots = 4

// NewInstance returns a new empty ordinary object with the shape s, with room for the
// properties that objects with s usually gain next.
func NewInstance(s *Shape) *Object {
	var n int
	var sample bool
	if s.transitions.rest.entries != nil {
		// The prototype of a subclass also starts with s.
		n = branchedInstanceSlots
	} else {
		if s.extraSlots > 0 {
			s.allocCount++
			if s.allocCount == 0 {
				sample = s.checkExtraSlots()
			}
		}
		n = int(s.extraSlots)
	}
	o, slots := NewObjectWithStorage(min(n, maxInstanceSlots))
	o.kind = KindObject
	o.shape = s
	o.InitSlots(slots[:0])
	if sample {
		s.sample = weak.Make(o)
		o.pinned |= pinnedSampled
	}
	return o
}

func ctorFieldVal(f CtorField, args []Value) Value {
	switch f.kind {
	case CtorFieldParam:
		if int(f.param) < len(args) {
			return args[f.param]
		}
		return Undefined
	case CtorFieldParamOrDefault:
		if int(f.param) < len(args) && args[f.param].o != nil {
			return args[f.param]
		}
		return f.val
	case CtorFieldParamOrFalsyDefault:
		if int(f.param) < len(args) && ToBoolean(args[f.param]) {
			return args[f.param]
		}
		return f.val
	}
	return f.val
}

func ctorFalsyDefault(v, def Value) Value {
	if v.o == NumberObject {
		if v.n != 0 && v.n == v.n {
			return v
		}
		return def
	}
	if ToBoolean(v) {
		return v
	}
	return def
}

// NewSimpleInstance creates an instance directly at finalShape with fields populated from args.
func NewSimpleInstance(finalShape *Shape, sc *SimpleCtor, args []Value) *Object {
	fields := sc.fields
	nf := len(fields)
	if finalShape.extraSlots == 0 {
		switch nf {
		case 1:
			var v0 Value
			if sc.fastKind == simpleCtorDirectParams && len(args) >= 1 {
				v0 = args[0]
			} else if sc.fastKind == simpleCtorFalsyDefaultParams && len(args) >= 1 {
				v0 = ctorFalsyDefault(args[0], fields[0].val)
			} else {
				v0 = ctorFieldVal(fields[0], args)
			}
			w := &objectWith[[1]Value]{
				kind:       KindObject,
				pinned:     PinnedSlots | PinnedElems,
				shape:      finalShape,
				objectTail: &zeroTail,
				storage:    [1]Value{v0},
			}
			w.initInlineSlots(&w.storage[0], 1, 1)
			return &w.Object
		case 2:
			var v0, v1 Value
			if sc.fastKind == simpleCtorDirectParams && len(args) >= 2 {
				v0, v1 = args[0], args[1]
			} else if sc.fastKind == simpleCtorFalsyDefaultParams && len(args) >= 2 {
				v0 = ctorFalsyDefault(args[0], fields[0].val)
				v1 = ctorFalsyDefault(args[1], fields[1].val)
			} else {
				v0 = ctorFieldVal(fields[0], args)
				v1 = ctorFieldVal(fields[1], args)
			}
			w := &objectWith[[2]Value]{
				kind:       KindObject,
				pinned:     PinnedSlots | PinnedElems,
				shape:      finalShape,
				objectTail: &zeroTail,
				storage:    [2]Value{v0, v1},
			}
			w.initInlineSlots(&w.storage[0], 2, 2)
			return &w.Object
		case 3:
			var v0, v1, v2 Value
			if sc.fastKind == simpleCtorDirectParams && len(args) >= 3 {
				v0, v1, v2 = args[0], args[1], args[2]
			} else if sc.fastKind == simpleCtorFalsyDefaultParams && len(args) >= 3 {
				v0 = ctorFalsyDefault(args[0], fields[0].val)
				v1 = ctorFalsyDefault(args[1], fields[1].val)
				v2 = ctorFalsyDefault(args[2], fields[2].val)
			} else {
				v0 = ctorFieldVal(fields[0], args)
				v1 = ctorFieldVal(fields[1], args)
				v2 = ctorFieldVal(fields[2], args)
			}
			w := &objectWith[[3]Value]{
				kind:       KindObject,
				pinned:     PinnedSlots | PinnedElems,
				shape:      finalShape,
				objectTail: &zeroTail,
				storage:    [3]Value{v0, v1, v2},
			}
			w.initInlineSlots(&w.storage[0], 3, 3)
			return &w.Object
		case 4:
			var v0, v1, v2, v3 Value
			if sc.fastKind == simpleCtorDirectParams && len(args) >= 4 {
				v0, v1, v2, v3 = args[0], args[1], args[2], args[3]
			} else if sc.fastKind == simpleCtorFalsyDefaultParams && len(args) >= 4 {
				v0 = ctorFalsyDefault(args[0], fields[0].val)
				v1 = ctorFalsyDefault(args[1], fields[1].val)
				v2 = ctorFalsyDefault(args[2], fields[2].val)
				v3 = ctorFalsyDefault(args[3], fields[3].val)
			} else {
				v0 = ctorFieldVal(fields[0], args)
				v1 = ctorFieldVal(fields[1], args)
				v2 = ctorFieldVal(fields[2], args)
				v3 = ctorFieldVal(fields[3], args)
			}
			w := &objectWith[[4]Value]{
				kind:       KindObject,
				pinned:     PinnedSlots | PinnedElems,
				shape:      finalShape,
				objectTail: &zeroTail,
				storage:    [4]Value{v0, v1, v2, v3},
			}
			w.initInlineSlots(&w.storage[0], 4, 4)
			return &w.Object
		}
	}
	var sample bool
	finalShape.allocCount++
	if finalShape.allocCount == 0 {
		sample = finalShape.checkExtraSlots()
	}
	room := nf + int(finalShape.extraSlots)
	o, slots := NewObjectWithStorage(min(max(room, nf), maxInstanceSlots))
	o.kind = KindObject
	o.shape = finalShape
	for i, f := range fields {
		slots[i] = ctorFieldVal(f, args)
	}
	o.InitSlots(slots[:nf])
	if sample {
		finalShape.sample = weak.Make(o)
		o.pinned |= pinnedSampled
	}
	return o
}

// NewObjectLit returns a new ordinary object at finalShape with its inline slots populated from
// vals (1 <= len(vals) <= 4).
func NewObjectLit(finalShape *Shape, vals []Value) *Object {
	nf := len(vals)
	if finalShape.extraSlots == 0 {
		switch nf {
		case 1:
			w := &objectWith[[1]Value]{
				kind:       KindObject,
				pinned:     PinnedSlots | PinnedElems,
				shape:      finalShape,
				objectTail: &zeroTail,
				storage:    [1]Value{vals[0]},
			}
			w.initInlineSlots(&w.storage[0], 1, 1)
			return &w.Object
		case 2:
			w := &objectWith[[2]Value]{
				kind:       KindObject,
				pinned:     PinnedSlots | PinnedElems,
				shape:      finalShape,
				objectTail: &zeroTail,
				storage:    [2]Value{vals[0], vals[1]},
			}
			w.initInlineSlots(&w.storage[0], 2, 2)
			return &w.Object
		case 3:
			w := &objectWith[[3]Value]{
				kind:       KindObject,
				pinned:     PinnedSlots | PinnedElems,
				shape:      finalShape,
				objectTail: &zeroTail,
				storage:    [3]Value{vals[0], vals[1], vals[2]},
			}
			w.initInlineSlots(&w.storage[0], 3, 3)
			return &w.Object
		case 4:
			w := &objectWith[[4]Value]{
				kind:       KindObject,
				pinned:     PinnedSlots | PinnedElems,
				shape:      finalShape,
				objectTail: &zeroTail,
				storage:    [4]Value{vals[0], vals[1], vals[2], vals[3]},
			}
			w.initInlineSlots(&w.storage[0], 4, 4)
			return &w.Object
		}
	}
	var sample bool
	finalShape.allocCount++
	if finalShape.allocCount == 0 {
		sample = finalShape.checkExtraSlots()
	}
	room := nf + int(finalShape.extraSlots)
	o, slots := NewObjectWithStorage(min(max(room, nf), maxInstanceSlots))
	o.kind = KindObject
	o.shape = finalShape
	copy(slots, vals)
	o.InitSlots(slots[:nf])
	if sample {
		finalShape.sample = weak.Make(o)
		o.pinned |= pinnedSampled
	}
	return o
}

// NewEmptyObjectWithRoom returns a new empty ordinary object whose prototype is %Object.prototype%,
// with room for n properties.
func (r *RealmPart) NewEmptyObjectWithRoom(n int) *Object {
	o, slots := NewObjectWithStorage(n)
	o.kind = KindObject
	o.shape = r.shapes.object
	o.InitSlots(slots[:0])
	return o
}

// NewOrdinaryObjectWithTailRoom returns a new empty ordinary object with an inline objectTail
// and inline room for n named properties, avoiding a second allocation when elements are added.
func (r *RealmPart) NewOrdinaryObjectWithTailRoom(n int) *Object {
	o, slots := NewTailObjectWithStorage(n)
	o.kind = KindObject
	o.pinned &^= PinnedElems
	o.shape = r.shapes.object
	o.InitSlots(slots[:0])
	return o
}

const MaxInlineObjectValues = 16

// NewObjectWithStorage returns an object without a tail of its own and storage for n values. The
// object is zero but for its pinned bits. For a small n, both are a single allocation, and the
// storage may have room for more values.
func NewObjectWithStorage(n int) (*Object, []Value) {
	var o *Object
	var storage []Value
	switch n {
	case 0:
		return (&plainObject{}).Init(), nil
	case 1:
		w := &objectWith[[1]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 2:
		w := &objectWith[[2]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 3:
		w := &objectWith[[3]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 4:
		w := &objectWith[[4]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 5:
		w := &objectWith[[5]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 6:
		w := &objectWith[[6]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 7:
		w := &objectWith[[7]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 8:
		w := &objectWith[[8]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 9:
		w := &objectWith[[9]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 10:
		w := &objectWith[[10]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 11:
		w := &objectWith[[11]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 12:
		w := &objectWith[[12]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 13:
		w := &objectWith[[13]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 14:
		w := &objectWith[[14]Value]{}
		o, storage = w.Init(), w.storage[:]
	// The capacities of the larger storage fill an allocation size class.
	case 15, MaxInlineObjectValues:
		w := &objectWith[[MaxInlineObjectValues]Value]{}
		o, storage = w.Init(), w.storage[:n]
	default:
		return (&plainObject{}).Init(), make([]Value, n)
	}
	// The storage becomes the slots, the elements or both.
	o.pinned = PinnedSlots | PinnedElems
	return o, storage
}

// objectWith is an object without a tail of its own together with storage for its slots or
// elements.
type objectWith[S any] struct {
	plainObject
	storage S
}

// NewTailObjectWithStorage is [NewObjectWithStorage] for an object with a tail of its own, such as
// an array.
func NewTailObjectWithStorage(n int) (*Object, []Value) {
	var o *Object
	var storage []Value
	switch n {
	case 0:
		return (&PropertyObject{}).Init(), nil
	case 1:
		w := &tailObjectWith[[1]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 2:
		w := &tailObjectWith[[2]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 3:
		w := &tailObjectWith[[3]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 4:
		w := &tailObjectWith[[4]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 5:
		w := &tailObjectWith[[5]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 6:
		w := &tailObjectWith[[6]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 7:
		w := &tailObjectWith[[7]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 8:
		w := &tailObjectWith[[8]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 9:
		w := &tailObjectWith[[9]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 10:
		w := &tailObjectWith[[10]Value]{}
		o, storage = w.Init(), w.storage[:]
	case 11:
		w := &tailObjectWith[[11]Value]{}
		o, storage = w.Init(), w.storage[:]
	// The capacities of the larger storage fill an allocation size class.
	case 12, 13:
		w := &tailObjectWith[[13]Value]{}
		o, storage = w.Init(), w.storage[:n]
	case 14, 15:
		w := &tailObjectWith[[15]Value]{}
		o, storage = w.Init(), w.storage[:n]
	case MaxInlineObjectValues:
		w := &tailObjectWith[[MaxInlineObjectValues + 1]Value]{}
		o, storage = w.Init(), w.storage[:n]
	default:
		return (&PropertyObject{}).Init(), make([]Value, n)
	}
	// The storage becomes the slots, the elements or both.
	o.pinned = PinnedSlots | PinnedElems
	return o, storage
}

// tailObjectWith is an object with a tail of its own together with storage for its slots or
// elements.
type tailObjectWith[S any] struct {
	PropertyObject
	storage S
}

// TouchProto records that the named properties of o changed, if o is a prototype: one was added,
// removed or defined, or its attributes changed. Whatever moves the slots of a prototype calls it
// too, because CacheProto entries point into them.
//
// A change of elements, of the length of an array or of the value of a data property does not need
// it. The caches of property lookups and the records of original built-in properties hold named
// properties in slots only.
func (sp *Space) TouchProto(o *Object) {
	if o.flags&ObjIsProto != 0 {
		sp.protoEpoch++
	}
}

func (sp *Space) markPrototype(o *Object) {
	if o.flags&ObjIsProto != 0 {
		return
	}
	o.flags |= ObjIsProto
	if o.ElemCount() != 0 || o.flags&ObjSparse != 0 {
		sp.protoElemsDirty = true
	}
}

func (o *Object) touchProtoElems() {
	if o.flags&ObjIsProto != 0 {
		o.shape.space.protoElemsDirty = true
	}
}

// SetProto changes the prototype of o. It stays out of line to keep ArrayCreate small.
//
//go:noinline
func (sp *Space) SetProto(o *Object, proto *Object) {
	if o.shape.proto != proto {
		sp.rebuildShape(o, proto, o.shape.family)
		sp.protoEpoch++
		o.touchProtoElems()
	}
}

// MakeNonExtensible makes o refuse new properties.
func (o *Object) MakeNonExtensible() {
	if ValidateExec && !o.HasProperties() {
		panic("storage: MakeNonExtensible on non-object")
	}
	o.ensureUnpacked()
	o.flags |= ObjNotExtensible
	// The inline caches that add properties are keyed by shared shapes.
	if !o.shape.private {
		o.shape = o.shape.privateCopyBuilt(true, false, false)
	}
}

// EndLazy makes the lazy object o an ordinary object without properties.
func (sp *Space) EndLazy(o *Object) {
	o.class = ClassObject
	o.SetExtState(nil)
	o.flags &^= ObjExotic
	sp.rebuildShape(o, o.shape.proto, OrdinaryRoot)
}

// MarkLazyPrototype marks a core built-in prototype whose own methods are populated on first use.
func (sp *Space) MarkLazyPrototype(o *Object) {
	if ValidateExec && !o.HasProperties() {
		panic("storage: MarkLazyPrototype on non-object")
	}
	o.flags |= ObjExotic
	sp.rebuildShape(o, o.shape.proto, DelegatedRoot)
}

// IsLazyPrototype reports whether o is an uninitialized lazy core built-in prototype.
func (o *Object) IsLazyPrototype() bool {
	if ValidateExec && !o.HasProperties() {
		panic("storage: IsLazyPrototype on non-object")
	}
	return o.flags&ObjExotic != 0 && o.shape.family == DelegatedRoot &&
		o.class != ClassProxy && o.class != ClassModuleNamespace && o.class != ClassLazy
}

// IsObjectPrototypeKey reports whether key is one of the 12 own properties defined on
// %Object.prototype% by initialization.
func IsObjectPrototypeKey(key *Object) bool {
	if key == nil || key.kind != KindString {
		return false
	}
	switch key.Text() {
	case "constructor", "hasOwnProperty", "isPrototypeOf", "propertyIsEnumerable",
		"toString", "toLocaleString", "valueOf", "__proto__",
		"__defineGetter__", "__defineSetter__", "__lookupGetter__", "__lookupSetter__":
		return true
	}
	return false
}

// EndLazyPrototype restores a lazy core built-in prototype to its normal shape family.
func (sp *Space) EndLazyPrototype(o *Object, family shapeFamily) {
	if !o.IsLazyPrototype() {
		return
	}
	if family != LazyFunctionRoot {
		o.flags &^= ObjExotic
	}
	sp.rebuildShape(o, o.shape.proto, family)
}

// HasProperties reports whether o has property storage, which primitive values lack.
func (o *Object) HasProperties() bool {
	return o.kind >= kindFirstObject
}

// Kind returns the value kind of o.
func (o *Object) Kind() Kind {
	return o.kind
}

// Class returns the built-in class of o.
func (o *Object) Class() class {
	return o.class
}

// Pinned returns the pinned and element-representation bits of o.
func (o *Object) Pinned() uint8 {
	return o.pinned
}

// Fn returns the function state of o, or nil when o is not callable.
func (o *Object) Fn() *Function {
	return o.fn
}

// Shape returns the layout of the slots of o, or nil for the singletons and internal values.
func (o *Object) Shape() *Shape {
	return o.shape
}

// Flags returns the flags of o.
func (o *Object) Flags() uint8 {
	return o.flags
}

// IsReversed reports whether the string o holds its bytes in reverse order.
func (o *Object) IsReversed() bool {
	if ValidateExec && o.kind != KindString {
		panic("storage: IsReversed on non-string")
	}
	return o.flags&ObjReversed != 0
}

// IsExclusive reports whether the string or BigInt o is exclusively owned by a register.
func (o *Object) IsExclusive() bool {
	if ValidateExec && o.kind != KindString && o.kind != KindBigInt {
		panic("storage: IsExclusive on non-string/BigInt")
	}
	return o.flags&ObjExclusive != 0
}

// IsFrozenLength reports whether the length of the array o is read-only.
func (o *Object) IsFrozenLength() bool {
	if ValidateExec && o.kind != KindArray {
		panic("storage: IsFrozenLength on non-array")
	}
	return o.flags&ObjFrozenLength != 0
}

// IsPrivateMethod reports whether the private name o represents a method.
func (o *Object) IsPrivateMethod() bool {
	if ValidateExec && o.class != ClassPrivateName {
		panic("storage: IsPrivateMethod on non-private-name")
	}
	return o.flags&ObjFrozenLength != 0
}

// IsSparse reports whether the object o has array-index properties outside its elements slice.
func (o *Object) IsSparse() bool {
	if ValidateExec && !o.HasProperties() {
		panic("storage: IsSparse on non-object")
	}
	return o.flags&ObjSparse != 0
}

// IsProto reports whether the object o is the prototype of some shape.
func (o *Object) IsProto() bool {
	if ValidateExec && !o.HasProperties() {
		panic("storage: IsProto on non-object")
	}
	return o.flags&ObjIsProto != 0
}

// Length returns the length of the array o.
func (o *Object) Length() uint32 {
	if ValidateExec && o.kind != KindArray {
		panic("storage: Length on non-array")
	}
	return o.length
}

// SetArrayIndex records that the string o stands for the array index i.
func (o *Object) SetArrayIndex(i uint32) {
	if ValidateExec && (o.kind != KindString || o.isShortPlaceholder()) {
		panic("storage: SetArrayIndex on non-string or short-string placeholder")
	}
	o.length = i + 1
}

// GrowLength makes the length of the array o n, which is not smaller.
func (o *Object) GrowLength(n uint32) {
	if ValidateExec && o.kind != KindArray {
		panic("storage: GrowLength on non-array")
	}
	if ValidateExec && n < o.length {
		panic("storage: GrowLength to a smaller length")
	}
	o.length = n
}
