// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"sync/atomic"

	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// RealmPart is the storage state of a realm, which the realm embeds.
type RealmPart struct {
	intrinsics [intrinsicCount]*Object

	shapes shapeTable

	arrayIter arrayIterCache

	arrayCtor arrayCtorCache

	regExpOriginals regExpOriginals

	// matchResultShapes are the shapes of RegExp match results of this realm.
	matchResultShapes matchResultShapes

	global *Object

	// globalThis is the global this value, which a host can set to a global proxy.
	globalThis *Object

	// globalLex holds the top-level let, const and class declarations.
	globalLex *Object

	// pendingGlobals marks built-in globals not yet materialized as slots on global.
	// canonicalGlobals marks built-in globals still occupying their canonical OwnKeys positions.
	pendingGlobals   [2]uint64
	canonicalGlobals [2]uint64

	// objectTagStrings are results of Object.prototype.toString, by tag.
	objectTagStrings map[wtf8.String]Value

	// strictCallee is the callee property of unmapped arguments objects, or the zero value
	// until it is needed.
	strictCallee Value

	// regExpFlagStrings holds the value of the flags getter for each set of the 8 flags, once
	// computed. It is nil until it is needed.
	regExpFlagStrings *[1 << 8]Value

	// asyncFromSyncProto is %AsyncFromSyncIteratorPrototype%, or nil until it is needed.
	asyncFromSyncProto *Object

	legacyRegExp legacyRegExpStatics

	// shortStrCache caches unpacked short strings for repeated regexp and string-kernel reads.
	shortStrCache *[shortStrCacheSize]shortStrCacheEntry

	// localShort caches realm-localized empty and 1-byte ASCII strings for LocalString.
	localShort atomic.Pointer[localShortStrings]

	// Space is the space of the agent of the realm.
	*Space

	// owner is the execution context of the realm. Only executionContextOf and the
	// interpreter loop read it.
	owner any
}

func (r *RealmPart) Global() *Object                             { return r.global }
func (r *RealmPart) SetGlobal(o *Object)                         { r.global = o }
func (r *RealmPart) GlobalThis() *Object                         { return r.globalThis }
func (r *RealmPart) SetGlobalThis(o *Object)                     { r.globalThis = o }
func (r *RealmPart) GlobalLex() *Object                          { return r.globalLex }
func (r *RealmPart) SetGlobalLex(o *Object)                      { r.globalLex = o }
func (r *RealmPart) ObjectTagStrings() map[wtf8.String]Value     { return r.objectTagStrings }
func (r *RealmPart) SetObjectTagStrings(m map[wtf8.String]Value) { r.objectTagStrings = m }
func (r *RealmPart) StrictCallee() Value                         { return r.strictCallee }
func (r *RealmPart) SetStrictCallee(v Value)                     { r.strictCallee = v }
func (r *RealmPart) RegExpFlagStrings() *[1 << 8]Value           { return r.regExpFlagStrings }
func (r *RealmPart) SetRegExpFlagStrings(t *[1 << 8]Value)       { r.regExpFlagStrings = t }
func (r *RealmPart) AsyncFromSyncProto() *Object                 { return r.asyncFromSyncProto }
func (r *RealmPart) SetAsyncFromSyncProto(o *Object)             { r.asyncFromSyncProto = o }
func (r *RealmPart) Owner() any                                  { return r.owner }
func (r *RealmPart) SetOwner(owner any)                          { r.owner = owner }
func (r *RealmPart) AllIntrinsics() []*Object                    { return r.intrinsics[:] }

func (r *RealmPart) ObjectShape() *Shape   { return r.shapes.object }
func (r *RealmPart) ArrayShape() *Shape    { return r.shapes.array }
func (r *RealmPart) FunctionShape() *Shape { return r.shapes.function }
func (r *RealmPart) ProxyShape() *Shape    { return r.shapes.proxy }
func (r *RealmPart) NullProtoShape(f shapeFamily) *Shape {
	return r.shapes.nullProto[f]
}

// InitCorePrototypes creates the core prototypes and initial shapes of r.
func (r *RealmPart) InitCorePrototypes(functionProtoNative Native) {
	r.shapes.nullProto[OrdinaryRoot] = r.newShape(nil, r, OrdinaryRoot)
	r.shapes.proxy = r.RootShape(nil, r, DelegatedRoot)
	objectProto := NewObject(r.shapes.nullProto[OrdinaryRoot])
	r.intrinsics[IntrinsicObjectPrototype] = objectProto
	r.shapes.object = r.ShapeFor(objectProto)
	functionProto := r.newNativeFunctionWithShape(r.FunctionShapeFor(objectProto), functionProtoNative)
	r.intrinsics[IntrinsicFunctionPrototype] = functionProto
	r.shapes.function = r.FunctionShapeFor(functionProto)
	r.shapes.materializedFunction = r.ShapeFor(functionProto)
	arrayProto := newArray(r.RootShape(objectProto, r, ArrayRoot), nil)
	r.intrinsics[IntrinsicArrayPrototype] = arrayProto
	r.shapes.array = r.RootShape(arrayProto, r, ArrayRoot)
	stringProto := NewObjectWithState(r.ShapeFor(objectProto), ClassString, EmptyString().RawObject())
	r.intrinsics[IntrinsicStringPrototype] = stringProto
	// A primitive string has its own length even when an ordinary object with the same
	// prototype inherits its length.
	r.shapes.str = r.RootShape(stringProto, r, primitiveStringRoot)
	r.initShortStrings()
}

func (o *Object) CreationRealm() *RealmPart {
	if o.class == ClassProxy {
		st := o.ExtState().(*ProxyState)
		if st.IsGlobal() {
			if st.target == nil {
				return nil
			}
			o = st.target
		}
	}
	return o.shape.realm
}
