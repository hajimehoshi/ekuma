// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"encoding/binary"
	"math"

	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// SetBuiltinInitializer registers the lazy initializer for built-in families of cx.
// The initializer must run without calling guest or host code.
func (cx *ExecutionContext) SetBuiltinInitializer(init func(*ExecutionContext, storage.BuiltinFamily)) {
	cx.realm.builtinInit = init
}

// SetJSONParser registers the JSON text parser used by [ExecutionContext.ParseJSONModule].
// The parser must run without calling guest or host code.
func (cx *ExecutionContext) SetJSONParser(parse func(*ExecutionContext, wtf8.String) storage.Value) {
	cx.realm.parseJSON = parse
}

// JSONParserState returns the cached JSON parser state of cx's agent, or nil.
func (cx *ExecutionContext) JSONParserState() any {
	return cx.agent.jsonParser
}

// SetJSONParserState stores the cached JSON parser state on cx's agent.
func (cx *ExecutionContext) SetJSONParserState(state any) {
	cx.agent.jsonParser = state
}

// ReserveBuiltinGlobal reserves the position of a global property belonging to family.
func (cx *ExecutionContext) ReserveBuiltinGlobal(name wtf8.String, family storage.BuiltinFamily) {
	cx.ReserveGlobal(cx.Intern(name), family)
}

// FillBuiltinGlobal installs a built-in global value if the reserved property is still pending.
func (cx *ExecutionContext) FillBuiltinGlobal(name wtf8.String, v storage.Value) {
	cx.FillPendingGlobal(cx.Intern(name), v)
}

// SetBinaryInitializer registers the initializer for the binary built-ins of cx.
// The initializer must run without calling guest or host code.
func (cx *ExecutionContext) SetBinaryInitializer(init func(*ExecutionContext)) {
	cx.realm.initBinaryBuiltins = init
}

// ReserveBinaryGlobal reserves the position of a binary constructor on the global object.
func (cx *ExecutionContext) ReserveBinaryGlobal(name wtf8.String) {
	cx.ReserveGlobal(cx.Intern(name), storage.FamilyBinary)
}

// FillBinaryGlobal installs a binary constructor if the reserved property is still pending.
func (cx *ExecutionContext) FillBinaryGlobal(name wtf8.String, ctor *storage.Object) {
	cx.FillPendingGlobal(cx.Intern(name), storage.ObjectValue(ctor))
}

// EnableLazyGlobals marks all standard built-in globals of cx's realm for on-demand creation.
func (cx *ExecutionContext) EnableLazyGlobals(includeIntl bool) {
	cx.realmPart.EnableLazyGlobals(includeIntl)
}

// MarkCorePrototypesLazy marks the core built-in prototypes of cx's realm as lazy so their
// own methods are populated on first property access or constructor use.
func (cx *ExecutionContext) MarkCorePrototypesLazy() {
	r := cx.realm
	cx.MarkLazyPrototype(r.Intrinsic(storage.IntrinsicObjectPrototype))
	cx.MarkLazyPrototype(r.Intrinsic(storage.IntrinsicFunctionPrototype))
	cx.MarkLazyPrototype(r.Intrinsic(storage.IntrinsicArrayPrototype))
	cx.MarkLazyPrototype(r.Intrinsic(storage.IntrinsicStringPrototype))
	if np := r.Intrinsic(storage.IntrinsicNumberPrototype); np != nil {
		cx.MarkLazyPrototype(np)
	}
}

func (cx *ExecutionContext) endLazyPrototypeForFamily(f storage.BuiltinFamily) {
	r := cx.realm
	switch f {
	case storage.FamilyObject:
		cx.EndLazyPrototype(r.Intrinsic(storage.IntrinsicObjectPrototype), storage.OrdinaryRoot)
	case storage.FamilyFunction:
		cx.EndLazyPrototype(r.Intrinsic(storage.IntrinsicFunctionPrototype), storage.LazyFunctionRoot)
	case storage.FamilyArray:
		cx.EndLazyPrototype(r.Intrinsic(storage.IntrinsicArrayPrototype), storage.ArrayRoot)
	case storage.FamilyString:
		cx.EndLazyPrototype(r.Intrinsic(storage.IntrinsicStringPrototype), storage.OrdinaryRoot)
	case storage.FamilyNumber:
		if np := r.Intrinsic(storage.IntrinsicNumberPrototype); np != nil {
			cx.EndLazyPrototype(np, storage.OrdinaryRoot)
		}
	}
}

func (cx *ExecutionContext) initLazyPrototype(o *storage.Object) {
	rcx := cx.contextOf(o.CreationRealm())
	r := rcx.realm
	switch o {
	case r.Intrinsic(storage.IntrinsicObjectPrototype):
		rcx.initBuiltinFamily(storage.FamilyObject)
	case r.Intrinsic(storage.IntrinsicFunctionPrototype):
		rcx.initBuiltinFamily(storage.FamilyFunction)
	case r.Intrinsic(storage.IntrinsicArrayPrototype):
		rcx.initBuiltinFamily(storage.FamilyArray)
	case r.Intrinsic(storage.IntrinsicStringPrototype):
		rcx.initBuiltinFamily(storage.FamilyString)
	case r.Intrinsic(storage.IntrinsicNumberPrototype):
		rcx.initBuiltinFamily(storage.FamilyNumber)
	}
}

func (cx *ExecutionContext) initBuiltinFamily(f storage.BuiltinFamily) {
	if f == storage.FamilyNone {
		return
	}
	bit := uint64(1) << f
	if cx.realm.builtinInited&bit != 0 {
		return
	}
	if f == storage.FamilyBinary && cx.realm.initBinaryBuiltins != nil {
		init := cx.realm.initBinaryBuiltins
		cx.realm.initBinaryBuiltins = nil
		cx.realm.builtinInited |= bit
		if cx.StartBuiltins() {
			defer cx.FinishBuiltins()
		}
		cx.Run(func() {
			init(cx)
		})
		return
	}
	init := cx.realm.builtinInit
	if init == nil {
		return
	}
	cx.realm.builtinInited |= bit
	cx.endLazyPrototypeForFamily(f)
	if cx.StartBuiltins() {
		defer cx.FinishBuiltins()
	}
	cx.Run(func() {
		init(cx, f)
	})
}

// Intrinsic returns the intrinsic object identified by id in cx's realm, or nil if unavailable.
func (cx *ExecutionContext) Intrinsic(id storage.Intrinsic) *storage.Object {
	if o := cx.realmPart.Intrinsic(id); o != nil {
		return o
	}
	return cx.initIntrinsic(id)
}

func (cx *ExecutionContext) initIntrinsic(id storage.Intrinsic) *storage.Object {
	if f := id.Family(); f != storage.FamilyNone {
		cx.initBuiltinFamily(f)
		return cx.realmPart.Intrinsic(id)
	}
	return nil
}

// checkBufferLength throws a RangeError when a data block of n bytes cannot be created.
func (cx *ExecutionContext) checkBufferLength(n int64) {
	if n > MaxBufferLength {
		cx.ThrowRangeError("array buffer allocation failed")
	}
}

// NewArrayBufferObject implements AllocateArrayBuffer and AllocateSharedArrayBuffer:
// it returns a buffer object of byteLength zero bytes with the prototype proto.
// maxByteLength is -1 for a buffer whose length is fixed. It throws a RangeError
// when the lengths are too large.
func (cx *ExecutionContext) NewArrayBufferObject(proto *storage.Object, byteLength, maxByteLength int64, shared bool) *storage.Object {
	cx.checkBufferLength(byteLength)
	cx.checkBufferLength(maxByteLength)
	if shared {
		return cx.NewSharedArrayBufferObject(proto, storage.NewSharedDataBlock(byteLength, maxByteLength))
	}
	return cx.NewArrayBufferFromBytes(proto, make([]byte, byteLength), int(maxByteLength))
}

// NewOwnedArrayBufferObject returns a fixed-length ArrayBuffer with the prototype proto whose data
// block is data, which it keeps. The caller must not retain or modify data afterwards.
// It throws a RangeError when len(data) is too large.
func (cx *ExecutionContext) NewOwnedArrayBufferObject(proto *storage.Object, data []byte) *storage.Object {
	cx.checkBufferLength(int64(len(data)))
	if data == nil {
		data = []byte{}
	}
	return cx.NewArrayBufferFromBytes(proto, data, -1)
}

// TransferArrayBuffer implements the end of ArrayBufferCopyAndDetach: it returns a new ArrayBuffer
// with the prototype proto that has the first newByteLength bytes of the buffer object o,
// zero-filled beyond its length, and detaches o. maxByteLength is -1 for a buffer whose length is fixed.
// The new buffer is immutable when immutable is set. o must be mutable and have no detach key.
// It throws a RangeError when the lengths are too large.
func (cx *ExecutionContext) TransferArrayBuffer(o *storage.Object, proto *storage.Object, newByteLength, maxByteLength int64, immutable bool) *storage.Object {
	cx.checkBufferLength(newByteLength)
	cx.checkBufferLength(maxByteLength)
	b := o.ExtState().(*storage.ArrayBuffer)
	n := int(newByteLength)
	var data []byte
	buf := b.Bytes()
	if old := len(buf); n <= cap(buf) && n >= cap(buf)/2 {
		// The data block moves to the new buffer.
		data = buf[:n]
		if n > old {
			clear(data[old:])
		}
	} else {
		data = make([]byte, n)
		copy(data, buf)
	}
	b.Detach()
	r := cx.NewArrayBufferFromBytes(proto, data, int(maxByteLength))
	r.ExtState().(*storage.ArrayBuffer).SetImmutable(immutable)
	return r
}

// ToElementValue converts v as TypedArraySetElement does for an element of the type t:
// by ToBigInt for a BigInt type and by ToNumber otherwise.
func (cx *ExecutionContext) ToElementValue(t element.Type, v storage.Value) storage.Value {
	if t.IsBigInt() {
		return cx.ToBigInt(v)
	}
	if v.IsNumber() {
		return v
	}
	return storage.Number(cx.ToNumber(v))
}

// ElementValue decodes a buffer element, throwing on BigInt overflow.
func (cx *ExecutionContext) ElementValue(t element.Type, x uint64) storage.Value {
	return cx.checkElement(cx.ElementFromBits(t, x))
}

func (cx *ExecutionContext) typedArrayGet(o *storage.Object, i uint32) storage.Value {
	return cx.checkElement(storage.TypedArrayGet(o, i))
}

func (cx *ExecutionContext) checkElement(v storage.Value, ok bool) storage.Value {
	if !ok {
		cx.ThrowRangeError("maximum BigInt size exceeded")
	}
	return v
}

// typedArraySet implements [[Set]] of the typed array o for an array index and the receiver o.
// It reports false when the buffer is immutable.
func (cx *ExecutionContext) typedArraySet(o *storage.Object, i uint32, val storage.Value) bool {
	t := o.ExtState().(*storage.TypedArray)
	if val.IsNumber() && t.IsNumberStore() {
		if data, f := t.ArrayBuffer().Bytes(), val.Number(); !t.IsLengthTracking() && uint(i) < uint(t.FixedLength()) {
			switch t.ElementType() {
			case element.Int32:
				if p := t.ByteOffset() + int(i)*4; t.ByteOffset()+t.FixedLength()*4 <= len(data) && f >= -2147483648 && f <= 2147483647 {
					binary.LittleEndian.PutUint32(data[p:], uint32(int32(f)))
					return true
				}
			case element.Float64:
				if p := t.ByteOffset() + int(i)*8; t.ByteOffset()+t.FixedLength()*8 <= len(data) {
					binary.LittleEndian.PutUint64(data[p:], math.Float64bits(f))
					return true
				}
			case element.Uint8:
				if p := t.ByteOffset() + int(i); t.ByteOffset()+t.FixedLength() <= len(data) && f >= -2147483648 && f <= 2147483647 {
					data[p] = byte(int32(f))
					return true
				}
			}
		}
		if b, ok := t.ElementBytes(i); ok {
			element.StoreNumber(b, t.ElementType(), val.Number())
		}
		return true
	}
	if t.ArrayBuffer().IsImmutable() {
		return false
	}
	cx.typedArraySetElement(t, i, val)
	return true
}

// typedArraySetElement implements TypedArraySetElement for the typed array t on a mutable buffer.
func (cx *ExecutionContext) typedArraySetElement(t *storage.TypedArray, i uint32, val storage.Value) {
	val = cx.ToElementValue(t.ElementType(), val)
	if t.ArrayBuffer().IsShared() {
		if uint64(i) <= math.MaxInt {
			t.StoreElement(int(i), storage.ElementBits(t.ElementType(), val))
		}
		return
	}
	// The conversion may have resized or detached the buffer.
	if b, ok := t.ElementBytes(i); ok {
		element.Store(b, t.ElementType(), storage.ElementBits(t.ElementType(), val))
	}
}

// typedArrayDefine implements [[DefineOwnProperty]] of a typed array for an array index.
func (cx *ExecutionContext) typedArrayDefine(o *storage.Object, i uint32, d storage.PropDesc) bool {
	if !storage.TypedArrayHas(o, i) {
		return false
	}
	if storage.TypedArrayImmutable(o) {
		// ValidateAndApplyPropertyDescriptor against a non-configurable, non-writable element.
		if d.HasTrue(storage.HasConfigurable, storage.FlagConfigurable) {
			return false
		}
		if d.HasFalse(storage.HasEnumerable, storage.FlagEnumerable) {
			return false
		}
		if d.IsAccessor() {
			return false
		}
		if d.HasTrue(storage.HasWritable, storage.FlagWritable) {
			return false
		}
		return !d.HasField(storage.HasValue) || storage.SameValue(d.Value(), cx.typedArrayGet(o, i))
	}
	if d.HasFalse(storage.HasConfigurable, storage.FlagConfigurable) {
		return false
	}
	if d.HasFalse(storage.HasEnumerable, storage.FlagEnumerable) {
		return false
	}
	if d.IsAccessor() {
		return false
	}
	if d.HasFalse(storage.HasWritable, storage.FlagWritable) {
		return false
	}
	if d.HasField(storage.HasValue) {
		cx.typedArraySetElement(o.ExtState().(*storage.TypedArray), i, d.Value())
	}
	return true
}

// typedArraySetNamed implements [[Set]] of the typed array o for a canonical numeric string that is
// not an array index, which is never a valid integer index.
func (cx *ExecutionContext) typedArraySetNamed(o *storage.Object, val storage.Value, receiver storage.Value) {
	if receiver.RawObject() == o {
		cx.ToElementValue(o.ExtState().(*storage.TypedArray).ElementType(), val)
	}
}

// isNumericKey reports whether k is an array index or a canonical numeric string,
// which a typed array handles without looking at its properties.
func isNumericKey(k storage.PropKey) bool {
	return k.Key() == nil || storage.IsCanonicalNumericString(k.Key())
}
