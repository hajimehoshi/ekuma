// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package builtin installs the standard ECMAScript built-in objects in each realm.
package builtin

import (
	"math"
	"sync/atomic"

	"github.com/hajimehoshi/ekuma/internal/datetime"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/quiet"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// arg returns the argument i, or undefined when it was not passed.
func arg(args []storage.Value, i int) storage.Value {
	if i < len(args) {
		return args[i]
	}
	return storage.Undefined
}

// shortContract is the contract of the kernels that run in a short time.
var shortContract = engine.ShortcutContract{
	Frame: engine.FrameUnobservable,
	Pace:  engine.PaceShort,
}

// polledContract is the contract of the kernels that check for an interruption as they run.
var polledContract = engine.ShortcutContract{
	Frame: engine.FrameUnobservable,
	Pace:  engine.PacePolled,
}

// method defines the non-enumerable function name on o.
func method(cx *engine.ExecutionContext, o *storage.Object, name wtf8.String, length int, f storage.Native) *storage.Object {
	fn := cx.NewNative(name, length, f)
	cx.Define(o, cx.InternUnpolled(name), storage.ObjectValue(fn), storage.FlagsHidden)
	return fn
}

// methodWithState is [method] for a function whose internal slots are state.
func methodWithState(cx *engine.ExecutionContext, o *storage.Object, name wtf8.String, length int, f storage.Native, state any) *storage.Object {
	fn := cx.NewNativeWithState(name, length, f, state)
	cx.Define(o, cx.InternUnpolled(name), storage.ObjectValue(fn), storage.FlagsHidden)
	return fn
}

// symMethod defines the non-enumerable function under the symbol key on o.
func symMethod(cx *engine.ExecutionContext, o *storage.Object, key *storage.Object, name wtf8.String, length int, f storage.Native) *storage.Object {
	fn := cx.NewNative(name, length, f)
	cx.Define(o, key, storage.ObjectValue(fn), storage.FlagsHidden)
	return fn
}

// getter defines the accessor property key on o with the getter f, named "get " + name, and
// returns the getter.
func getter(cx *engine.ExecutionContext, o *storage.Object, key *storage.Object, name wtf8.String, f storage.Native) *storage.Object {
	return getterWithState(cx, o, key, name, f, nil)
}

// getterWithState is [getter] for a getter whose internal slots are state.
func getterWithState(cx *engine.ExecutionContext, o *storage.Object, key *storage.Object, name wtf8.String, f storage.Native, state any) *storage.Object {
	g := cx.NewNativeWithState("get "+name, 0, f, state)
	cx.DefineAccessor(o, key, g, nil, storage.FlagConfigurable)
	return g
}

// constant defines the property name of o that cannot be changed.
func constant(cx *engine.ExecutionContext, o *storage.Object, name wtf8.String, v storage.Value) {
	cx.Define(o, cx.InternUnpolled(name), v, 0)
}

// constructor creates the constructor function name with the intrinsic prototype protoID,
// and defines it as a global.
func constructor(cx *engine.ExecutionContext, name wtf8.String, length int, protoID storage.Intrinsic, f storage.Native) *storage.Object {
	c := newConstructor(cx, name, length, protoID, f)
	cx.Define(cx.GlobalObject().Object(), cx.InternUnpolled(name), storage.ObjectValue(c), storage.FlagsHidden)
	return c
}

// lazyConstructor creates the constructor function name with the intrinsic prototype protoID,
// and installs it in the reserved global property if still pending.
func lazyConstructor(cx *engine.ExecutionContext, name wtf8.String, length int, protoID storage.Intrinsic, f storage.Native) *storage.Object {
	c := newConstructor(cx, name, length, protoID, f)
	cx.FillBuiltinGlobal(name, storage.ObjectValue(c))
	return c
}

// lazyConstructorWithState is [lazyConstructor] for a constructor whose internal slots are state.
func lazyConstructorWithState(cx *engine.ExecutionContext, name wtf8.String, length int, protoID storage.Intrinsic, f storage.Native, state any) *storage.Object {
	c := cx.NewNativeConstructorWithState(name, length, f, state)
	cx.DefineConstructorPrototype(c, protoID)
	cx.Define(cx.Intrinsic(protoID), cx.Key(storage.KeyConstructor), storage.ObjectValue(c), storage.FlagsHidden)
	cx.FillBuiltinGlobal(name, storage.ObjectValue(c))
	return c
}

// lazyConstructorWithProtoAndState is [lazyConstructorWithState] for a constructor whose prototype
// is proto.
func lazyConstructorWithProtoAndState(cx *engine.ExecutionContext, proto *storage.Object, name wtf8.String, length int, protoID storage.Intrinsic, f storage.Native, state any) *storage.Object {
	c := cx.NewNativeConstructorWithProtoAndState(proto, name, length, f, state)
	cx.DefineConstructorPrototype(c, protoID)
	cx.Define(cx.Intrinsic(protoID), cx.Key(storage.KeyConstructor), storage.ObjectValue(c), storage.FlagsHidden)
	cx.FillBuiltinGlobal(name, storage.ObjectValue(c))
	return c
}

// lazyGlobalMethod creates the native function name and installs it in the reserved global
// property if still pending.
func lazyGlobalMethod(cx *engine.ExecutionContext, name wtf8.String, length int, f storage.Native) *storage.Object {
	fn := cx.NewNative(name, length, f)
	cx.FillBuiltinGlobal(name, storage.ObjectValue(fn))
	return fn
}

func newConstructor(cx *engine.ExecutionContext, name wtf8.String, length int, protoID storage.Intrinsic, f storage.Native) *storage.Object {
	c := cx.NewNativeConstructor(name, length, f)
	cx.DefineConstructorPrototype(c, protoID)
	cx.Define(cx.Intrinsic(protoID), cx.Key(storage.KeyConstructor), storage.ObjectValue(c), storage.FlagsHidden)
	return c
}

// thisObject returns this as an object, or throws a TypeError naming the method.
func thisObject(cx *engine.ExecutionContext, this storage.Value, what string) *storage.Object {
	if !this.IsObject() {
		cx.ThrowTypeError(what + " called on non-object")
	}
	return this.Object()
}

// setterThatIgnoresPrototypeProperties implements SetterThatIgnoresPrototypeProperties:
// it sets the property key of this to v unless this is home. what names the setter in errors.
func setterThatIgnoresPrototypeProperties(cx *engine.ExecutionContext, this storage.Value, home *storage.Object, key storage.PropKey, v storage.Value, what string) {
	if !this.IsObject() {
		cx.ThrowTypeError(what + " called on non-object")
	}
	o := this.Object()
	if o == home {
		cx.ThrowTypeError("cannot assign to read only property '" + wtf8.DisplayUTF8(cx.KeyString(key)) + "'")
	}
	if _, ok := cx.GetOwnProperty(o, key); !ok {
		cx.CreateDataPropertyOrThrow(o, key, v)
		return
	}
	cx.Set(o, key, v)
}

// IntlHooks provides the ECMA-402 built-in methods and namespace initializer.
type IntlHooks struct {
	InitNamespace            func(*engine.ExecutionContext)
	NumberToLocaleString     storage.Native
	BigIntToLocaleString     storage.Native
	ArrayToLocaleString      storage.Native
	TypedArrayToLocaleString storage.Native
	DateToLocaleString       storage.Native
	DateToLocaleDateString   storage.Native
	DateToLocaleTimeString   storage.Native
	DateTimeZoneName         func(cx *engine.ExecutionContext, tz datetime.TimeZone, t int64, offset datetime.MinuteOffset) string
	InitStringLocale         func(*engine.ExecutionContext, *storage.Object, *storage.Object, *storage.Object)
	InitTemporalLocale       func(*engine.ExecutionContext, *storage.Object)
}

var intlHooks atomic.Pointer[IntlHooks]

// SetIntlHooks registers the ECMA-402 hooks used when built-in families initialize.
// It must be called before any VM is created, typically from an init function.
func SetIntlHooks(h IntlHooks) {
	intlHooks.Store(&h)
	quiet.SetDateTimeZoneNameHook(h.DateTimeZoneName != nil)
}

func currentIntlHooks() IntlHooks {
	if p := intlHooks.Load(); p != nil {
		return *p
	}
	return IntlHooks{}
}

func intlHooksOf(cx *engine.ExecutionContext) IntlHooks {
	if h, ok := cx.IntlHooks().(IntlHooks); ok {
		return h
	}
	return currentIntlHooks()
}

// extensions are the functions that [RegisterExtension] registers.
var extensions []func(cx *engine.ExecutionContext)

// RegisterExtension registers install to define further built-in objects in each realm that
// [Install] creates, after the standard ones. It must be called before any VM is created,
// typically from an init function.
func RegisterExtension(install func(cx *engine.ExecutionContext)) {
	extensions = append(extensions, install)
}

var nativeThrowRestrictedProperty = engine.RegisterNative(throwRestrictedProperty)

func initThrowTypeError(cx *engine.ExecutionContext) {
	throwTypeError := cx.NewNative("", 0, nativeThrowRestrictedProperty)
	if !cx.Quiet().SealOrFreezePlain(throwTypeError, true) {
		panic("builtin: cannot freeze %ThrowTypeError%")
	}
	cx.SetIntrinsic(storage.IntrinsicThrowTypeError, throwTypeError)
}

func initFamily(cx *engine.ExecutionContext, f storage.BuiltinFamily) {
	switch f {
	case storage.FamilyObject:
		initObject(cx)
	case storage.FamilyFunction:
		initFunction(cx)
	case storage.FamilyThrowTypeError:
		initThrowTypeError(cx)
	case storage.FamilyError:
		initError(cx)
	case storage.FamilyArray:
		initArray(cx)
	case storage.FamilyString:
		initString(cx)
	case storage.FamilyRegExp:
		initRegExp(cx)
	case storage.FamilyNumber:
		initNumber(cx)
	case storage.FamilyBoolean:
		initBoolean(cx)
	case storage.FamilySymbol:
		initSymbol(cx)
	case storage.FamilyBigInt:
		initBigInt(cx)
	case storage.FamilyMath:
		initMath(cx)
	case storage.FamilyIterators:
		initIterators(cx)
		initIteratorHelpers(cx)
	case storage.FamilyJSON:
		initJSON(cx)
	case storage.FamilyReflect:
		initReflect(cx)
	case storage.FamilyProxy:
		initProxy(cx)
	case storage.FamilyMap:
		initMap(cx)
	case storage.FamilySet:
		initSet(cx)
	case storage.FamilyWeakMap:
		initWeakMap(cx)
	case storage.FamilyWeakSet:
		initWeakSet(cx)
	case storage.FamilyWeakRef:
		initWeakRef(cx)
	case storage.FamilyFinalizationRegistry:
		initFinalizationRegistry(cx)
	case storage.FamilyDate:
		initDate(cx)
	case storage.FamilyTemporal:
		initTemporal(cx)
	case storage.FamilyShadowRealm:
		initShadowRealm(cx)
	case storage.FamilyAbstractModuleSource:
		initAbstractModuleSource(cx)
	case storage.FamilyPromise:
		initPromise(cx)
	case storage.FamilyAsync:
		initAsync(cx)
	case storage.FamilyDisposableStacks:
		initDisposableStacks(cx)
	case storage.FamilyBinary:
		initBinary(cx)
	case storage.FamilyAtomics:
		initAtomics(cx)
	case storage.FamilyParseFunctions:
		initParseFunctions(cx)
	case storage.FamilyGlobalFunctions:
		initGlobalFunctions(cx)
	case storage.FamilyIntl:
		if h := intlHooksOf(cx); h.InitNamespace != nil {
			h.InitNamespace(cx)
		}
	}
}

// Install creates the standard built-in objects of the realm of cx, and those of the registered extensions.
func Install(cx *engine.ExecutionContext) {
	if cx.IntlHooks() == nil {
		cx.SetIntlHooks(currentIntlHooks())
	}
	cx.SetBuiltinInitializer(initFamily)
	cx.SetJSONParser(parseJSONText)

	objectProto := cx.Intrinsic(storage.IntrinsicObjectPrototype)
	cx.SetIntrinsic(storage.IntrinsicNumberPrototype, cx.NewNumberObject(0, objectProto))
	cx.MarkCorePrototypesLazy()
	cx.EnableLazyGlobals(intlHooksOf(cx).InitNamespace != nil)

	if len(extensions) > 0 {
		if cx.StartBuiltins() {
			defer cx.FinishBuiltins()
		}
		for _, install := range extensions {
			install(cx)
		}
	}
}

func throwRestrictedProperty(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	cx.ThrowTypeError("'caller', 'callee', and 'arguments' properties may not be accessed on strict mode functions or the arguments objects for calls to them")
	return storage.Undefined
}

// objectPrototypeToString implements Object.prototype.toString for the value v, which is neither undefined nor null.
func objectPrototypeToString(cx *engine.ExecutionContext, v storage.Value) storage.Value {
	if !v.IsObject() {
		// A wrapper object from ToObject is observable only by code that the lookup of
		// @@toStringTag runs.
		if t, ok := cx.Quiet().GetVWithoutCall(v, cx.WellKnownSymbol(storage.SymbolToStringTag)); ok {
			if t.IsString() {
				return cx.ObjectTagString(t.String())
			}
			return cx.ObjectTagString(primitiveTag(v))
		}
	}
	return objectToString(cx, cx.ToObject(v))
}

// primitiveTag returns the builtinTag of Object.prototype.toString for the object that
// ToObject makes of the primitive v.
func primitiveTag(v storage.Value) wtf8.String {
	switch {
	case v.IsString():
		return "String"
	case v.IsNumber():
		return "Number"
	case v.IsBool():
		return "Boolean"
	}
	return "Object"
}

// objectToString implements Object.prototype.toString for the object o.
func objectToString(cx *engine.ExecutionContext, o *storage.Object) storage.Value {
	tag := cx.BuiltinTag(o)
	if t := cx.GetV(storage.ObjectValue(o), cx.WellKnownSymbol(storage.SymbolToStringTag)); t.IsString() {
		tag = t.String()
	}
	return cx.ObjectTagString(tag)
}

// setIntegrity implements SetIntegrityLevel. frozen selects frozen over sealed.
func setIntegrity(cx *engine.ExecutionContext, o *storage.Object, frozen bool) {
	if cx.Quiet().SealOrFreezePlain(o, frozen) {
		return
	}
	if !cx.PreventExtensions(o) {
		cx.ThrowTypeError("cannot prevent extensions")
	}
	var pacer poll.Pacer
	for _, k := range cx.OwnKeys(o) {
		pacer.Step(cx)
		var d storage.PropDesc
		d.SetConfigurable(false)
		if frozen {
			cur, ok := cx.GetOwnProperty(o, k)
			if !ok {
				continue
			}
			if !cur.IsAccessor() {
				d.SetWritable(false)
			}
		}
		cx.DefinePropertyOrThrow(o, k, d)
	}
}

// testIntegrity implements TestIntegrityLevel.
func testIntegrity(cx *engine.ExecutionContext, o *storage.Object, frozen bool) bool {
	if cx.IsExtensible(o) {
		return false
	}
	var pacer poll.Pacer
	for _, k := range cx.OwnKeys(o) {
		pacer.Step(cx)
		d, ok := cx.GetOwnProperty(o, k)
		if !ok {
			continue
		}
		if d.Configurable() {
			return false
		}
		if frozen && !d.IsAccessor() && d.Writable() {
			return false
		}
	}
	return true
}

// enumerableOwn returns the values of the enumerable own string-keyed properties of o, or their
// key-value pairs when entries is set.
func enumerableOwn(cx *engine.ExecutionContext, o *storage.Object, entries bool) []storage.Value {
	if out, ok := cx.Quiet().PlainEnumerableOwn(o, entries); ok {
		return out
	}
	ks := cx.OwnKeys(o)
	out := engine.MakeValuesInitialCap(int64(len(ks)))
	var pacer poll.Pacer
	for _, k := range ks {
		pacer.Step(cx)
		if k.IsSymbol() {
			continue
		}
		d, ok := cx.GetOwnProperty(o, k)
		if !ok || !d.Enumerable() {
			continue
		}
		v := cx.Get(o, k)
		if entries {
			v = storage.ObjectValue(cx.NewArrayPair(cx.KeyValue(k), v))
		}
		out = cx.AppendListValue(out, v)
	}
	return out
}

func objectDefineProperties(cx *engine.ExecutionContext, o *storage.Object, props storage.Value) {
	src := cx.ToObject(props)
	type entry struct {
		k storage.PropKey
		d storage.PropDesc
	}
	ks := cx.OwnKeys(src)
	limit := storage.ListLimit[entry]()
	list := make([]entry, 0, engine.InitialArrayLikeCap(min(int64(len(ks)), limit)))
	for _, k := range ks {
		cx.PollStep()
		d, ok := cx.GetOwnProperty(src, k)
		if !ok || !d.Enumerable() {
			continue
		}
		desc := cx.ToPropertyDescriptor(cx.Get(src, k))
		if len(list) == cap(list) {
			list = engine.GrowList(cx, list, limit)
		}
		list = append(list, entry{
			k: k,
			d: desc,
		})
	}
	for _, e := range list {
		cx.PollStep()
		cx.DefinePropertyOrThrow(o, e.k, e.d)
	}
}

var (
	nativeObjectConstructor    = engine.RegisterNative(objectConstructor)
	nativeObjectHasOwnProperty = engine.RegisterNativeWithKernels(objectHasOwnProperty, engine.Kernels{
		Method1:  quiet.ObjectHasOwnPropertyKernel,
		Contract: shortContract,
	})
	nativeObjectIsPrototypeOf             = engine.RegisterNative(objectIsPrototypeOf)
	nativeObjectPropertyIsEnumerable      = engine.RegisterNative(objectPropertyIsEnumerable)
	nativeObjectToStringMethod            = engine.RegisterNative(objectToStringMethod)
	nativeObjectToLocaleString            = engine.RegisterNative(objectToLocaleString)
	nativeObjectValueOf                   = engine.RegisterNative(objectValueOf)
	nativeObjectProtoGetter               = engine.RegisterNative(objectProtoGetter)
	nativeObjectProtoSetter               = engine.RegisterNative(objectProtoSetter)
	nativeObjectDefineGetter              = engine.RegisterNative(objectDefineGetter)
	nativeObjectDefineSetter              = engine.RegisterNative(objectDefineSetter)
	nativeObjectLookupGetter              = engine.RegisterNative(objectLookupGetter)
	nativeObjectLookupSetter              = engine.RegisterNative(objectLookupSetter)
	nativeObjectGetPrototypeOf            = engine.RegisterNative(objectGetPrototypeOf)
	nativeObjectSetPrototypeOf            = engine.RegisterNative(objectSetPrototypeOf)
	nativeObjectCreate                    = engine.RegisterNative(objectCreate)
	nativeObjectDefineProperty            = engine.RegisterNative(objectDefineProperty)
	nativeObjectDefinePropertiesMethod    = engine.RegisterNative(objectDefinePropertiesMethod)
	nativeObjectGetOwnPropertyDescriptor  = engine.RegisterNative(objectGetOwnPropertyDescriptor)
	nativeObjectGetOwnPropertyDescriptors = engine.RegisterNative(objectGetOwnPropertyDescriptors)
	nativeObjectGetOwnPropertyNames       = engine.RegisterNative(objectGetOwnPropertyNames)
	nativeObjectGetOwnPropertySymbols     = engine.RegisterNative(objectGetOwnPropertySymbols)
	nativeObjectKeys                      = engine.RegisterNative(objectKeys)
	nativeObjectValues                    = engine.RegisterNative(objectValues)
	nativeObjectEntries                   = engine.RegisterNative(objectEntries)
	nativeObjectAssign                    = engine.RegisterNative(objectAssign)
	nativeObjectFreeze                    = engine.RegisterNative(objectFreeze)
	nativeObjectSeal                      = engine.RegisterNative(objectSeal)
	nativeObjectPreventExtensions         = engine.RegisterNative(objectPreventExtensions)
	nativeObjectIsFrozen                  = engine.RegisterNative(objectIsFrozen)
	nativeObjectIsSealed                  = engine.RegisterNative(objectIsSealed)
	nativeObjectIsExtensible              = engine.RegisterNative(objectIsExtensible)
	nativeObjectIs                        = engine.RegisterNative(objectIs)
	nativeObjectFromEntries               = engine.RegisterNative(objectFromEntries)
	nativeObjectHasOwn                    = engine.RegisterNative(objectHasOwn)
)

func initObject(cx *engine.ExecutionContext) {
	proto := cx.Intrinsic(storage.IntrinsicObjectPrototype)
	ctor := lazyConstructor(cx, "Object", 1, storage.IntrinsicObjectPrototype, nativeObjectConstructor)
	cx.SetIntrinsic(storage.IntrinsicObject, ctor)

	method(cx, proto, "hasOwnProperty", 1, nativeObjectHasOwnProperty)
	method(cx, proto, "isPrototypeOf", 1, nativeObjectIsPrototypeOf)
	method(cx, proto, "propertyIsEnumerable", 1, nativeObjectPropertyIsEnumerable)
	method(cx, proto, "toString", 0, nativeObjectToStringMethod)
	method(cx, proto, "toLocaleString", 0, nativeObjectToLocaleString)
	method(cx, proto, "valueOf", 0, nativeObjectValueOf)
	protoKey := cx.InternUnpolled("__proto__")
	cx.DefineAccessor(proto, protoKey,
		cx.NewNative("get __proto__", 0, nativeObjectProtoGetter),
		cx.NewNative("set __proto__", 1, nativeObjectProtoSetter),
		storage.FlagConfigurable)

	method(cx, proto, "__defineGetter__", 2, nativeObjectDefineGetter)
	method(cx, proto, "__defineSetter__", 2, nativeObjectDefineSetter)
	method(cx, proto, "__lookupGetter__", 1, nativeObjectLookupGetter)
	method(cx, proto, "__lookupSetter__", 1, nativeObjectLookupSetter)

	method(cx, ctor, "getPrototypeOf", 1, nativeObjectGetPrototypeOf)
	method(cx, ctor, "setPrototypeOf", 2, nativeObjectSetPrototypeOf)
	method(cx, ctor, "create", 2, nativeObjectCreate)
	method(cx, ctor, "defineProperty", 3, nativeObjectDefineProperty)
	method(cx, ctor, "defineProperties", 2, nativeObjectDefinePropertiesMethod)
	method(cx, ctor, "getOwnPropertyDescriptor", 2, nativeObjectGetOwnPropertyDescriptor)
	method(cx, ctor, "getOwnPropertyDescriptors", 1, nativeObjectGetOwnPropertyDescriptors)
	method(cx, ctor, "getOwnPropertyNames", 1, nativeObjectGetOwnPropertyNames)
	method(cx, ctor, "getOwnPropertySymbols", 1, nativeObjectGetOwnPropertySymbols)
	method(cx, ctor, "keys", 1, nativeObjectKeys)
	method(cx, ctor, "values", 1, nativeObjectValues)
	method(cx, ctor, "entries", 1, nativeObjectEntries)
	method(cx, ctor, "assign", 2, nativeObjectAssign)
	method(cx, ctor, "freeze", 1, nativeObjectFreeze)
	method(cx, ctor, "seal", 1, nativeObjectSeal)
	method(cx, ctor, "preventExtensions", 1, nativeObjectPreventExtensions)
	method(cx, ctor, "isFrozen", 1, nativeObjectIsFrozen)
	method(cx, ctor, "isSealed", 1, nativeObjectIsSealed)
	method(cx, ctor, "isExtensible", 1, nativeObjectIsExtensible)
	method(cx, ctor, "is", 2, nativeObjectIs)
	method(cx, ctor, "fromEntries", 1, nativeObjectFromEntries)
	method(cx, ctor, "hasOwn", 2, nativeObjectHasOwn)
	method(cx, ctor, "groupBy", 2, nativeObjectGroupBy)
}

func objectConstructor(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if nt := cx.GetNewTarget(); nt != nil && nt != cx.Intrinsic(storage.IntrinsicObject) {
		return storage.ObjectValue(cx.NewInstance(cx.GetPrototypeFromConstructor(nt, storage.IntrinsicObjectPrototype)))
	}
	v := arg(args, 0)
	if v.IsNullish() {
		return storage.ObjectValue(cx.NewOrdinaryObject())
	}
	return storage.ObjectValue(cx.ToObject(v))
}

func objectHasOwnProperty(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	k := cx.QueryKey(arg(args, 0))
	return storage.Bool(cx.QueryOwnProperty(cx.ToObject(this), k))
}

func objectIsPrototypeOf(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	v := arg(args, 0)
	if !v.IsObject() {
		return storage.False
	}
	o := cx.ToObject(this)
	for i, p := int64(0), cx.ProtoOf(v.Object()); p != nil; i, p = i+1, cx.ProtoOf(p) {
		cx.PollAt(i)
		if p == o {
			return storage.True
		}
	}
	return storage.False
}

func objectPropertyIsEnumerable(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	k := cx.ToPropertyKey(arg(args, 0))
	d, ok := cx.GetOwnProperty(cx.ToObject(this), k)
	return storage.Bool(ok && d.Enumerable())
}

func objectToStringMethod(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	switch {
	case this.IsUndefined():
		return cx.ObjectTagString("Undefined")
	case this.IsNull():
		return cx.ObjectTagString("Null")
	}
	return objectPrototypeToString(cx, this)
}

func objectToLocaleString(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return cx.CallValue(cx.GetV(this, cx.Key(storage.KeyToString)), this)
}

func objectValueOf(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return storage.ObjectValue(cx.ToObject(this))
}

func objectProtoGetter(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if p := cx.ProtoOf(cx.ToObject(this)); p != nil {
		return storage.ObjectValue(p)
	}
	return storage.Null
}

func objectProtoSetter(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	cx.RequireObjectCoercible(this, "Object.prototype.__proto__")
	p := arg(args, 0)
	if !this.IsObject() || !(p.IsObject() || p.IsNull()) {
		return storage.Undefined
	}
	var po *storage.Object
	if p.IsObject() {
		po = p.Object()
	}
	if !cx.SetPrototypeOf(this.Object(), po) {
		cx.ThrowTypeError("cannot set prototype")
	}
	return storage.Undefined
}

func objectDefineGetter(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return objectDefineAccessor(cx, this, args, "__defineGetter__", false)
}

func objectDefineSetter(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return objectDefineAccessor(cx, this, args, "__defineSetter__", true)
}

// objectDefineAccessor implements the method name of Object.prototype, which defines a setter
// with setter and a getter otherwise.
func objectDefineAccessor(cx *engine.ExecutionContext, this storage.Value, args []storage.Value, name string, setter bool) storage.Value {
	o := cx.ToObject(this)
	f := arg(args, 1)
	if !f.IsCallable() {
		cx.ThrowTypeError("Object.prototype." + name + ": expecting function")
	}
	var d storage.PropDesc
	d.SetEnumerable(true)
	d.SetConfigurable(true)
	if setter {
		d.SetSetter(f.Object())
	} else {
		d.SetGetter(f.Object())
	}
	cx.DefinePropertyOrThrow(o, cx.ToPropertyKey(arg(args, 0)), d)
	return storage.Undefined
}

func objectLookupGetter(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return objectLookupAccessor(cx, this, args, false)
}

func objectLookupSetter(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return objectLookupAccessor(cx, this, args, true)
}

// objectLookupAccessor implements the methods of Object.prototype that return the setter of a
// property with setter and its getter otherwise.
func objectLookupAccessor(cx *engine.ExecutionContext, this storage.Value, args []storage.Value, setter bool) storage.Value {
	o := cx.ToObject(this)
	k := cx.ToPropertyKey(arg(args, 0))
	for i := int64(0); o != nil; i, o = i+1, cx.ProtoOf(o) {
		cx.PollAt(i)
		d, ok := cx.GetOwnProperty(o, k)
		if !ok {
			continue
		}
		f := d.Getter()
		if setter {
			f = d.Setter()
		}
		if !d.IsAccessor() || f == nil {
			return storage.Undefined
		}
		return storage.ObjectValue(f)
	}
	return storage.Undefined
}

func objectGetPrototypeOf(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if p := cx.ProtoOf(cx.ToObject(arg(args, 0))); p != nil {
		return storage.ObjectValue(p)
	}
	return storage.Null
}

func objectSetPrototypeOf(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o, p := arg(args, 0), arg(args, 1)
	cx.RequireObjectCoercible(o, "Object.setPrototypeOf")
	if !p.IsObject() && !p.IsNull() {
		cx.ThrowTypeError("object prototype may only be an Object or null: " + cx.DisplayString(p))
	}
	if !o.IsObject() {
		return o
	}
	var po *storage.Object
	if p.IsObject() {
		po = p.Object()
	}
	if !cx.SetPrototypeOf(o.Object(), po) {
		cx.ThrowTypeError("cannot set prototype")
	}
	return o
}

func objectCreate(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	p := arg(args, 0)
	if !p.IsObject() && !p.IsNull() {
		cx.ThrowTypeError("object prototype may only be an Object or null: " + cx.DisplayString(p))
	}
	var po *storage.Object
	if p.IsObject() {
		po = p.Object()
	}
	o := cx.NewObject(po)
	if props := arg(args, 1); !props.IsUndefined() {
		objectDefineProperties(cx, o, props)
	}
	return storage.ObjectValue(o)
}

func objectDefineProperty(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := arg(args, 0)
	if !o.IsObject() {
		cx.ThrowTypeError("Object.defineProperty called on non-object")
	}
	k := cx.ToPropertyKey(arg(args, 1))
	cx.DefinePropertyOrThrow(o.Object(), k, cx.ToPropertyDescriptor(arg(args, 2)))
	return o
}

func objectDefinePropertiesMethod(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := arg(args, 0)
	if !o.IsObject() {
		cx.ThrowTypeError("Object.defineProperties called on non-object")
	}
	objectDefineProperties(cx, o.Object(), arg(args, 1))
	return o
}

func objectGetOwnPropertyDescriptor(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := cx.ToObject(arg(args, 0))
	d, ok := cx.GetOwnProperty(o, cx.ToPropertyKey(arg(args, 1)))
	if !ok {
		return storage.Undefined
	}
	return cx.FromPropertyDescriptor(d)
}

func objectGetOwnPropertyDescriptors(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := cx.ToObject(arg(args, 0))
	out := cx.NewOrdinaryObject()
	var pacer poll.Pacer
	for _, k := range cx.OwnKeys(o) {
		pacer.Step(cx)
		if d, ok := cx.GetOwnProperty(o, k); ok {
			cx.CreateDataPropertyOrThrow(out, k, cx.FromPropertyDescriptor(d))
		}
	}
	return storage.ObjectValue(out)
}

func objectGetOwnPropertyNames(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := cx.ToObject(arg(args, 0))
	ks := cx.OwnKeys(o)
	out := engine.MakeValuesInitialCap(int64(len(ks)))
	var pacer poll.Pacer
	for _, k := range ks {
		pacer.Step(cx)
		if !k.IsSymbol() {
			out = cx.AppendListValue(out, cx.KeyValue(k))
		}
	}
	return storage.ObjectValue(cx.NewArray(out))
}

func objectGetOwnPropertySymbols(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	var out []storage.Value
	var pacer poll.Pacer
	for _, k := range cx.OwnKeys(cx.ToObject(arg(args, 0))) {
		pacer.Step(cx)
		if k.IsSymbol() {
			out = cx.AppendListValue(out, cx.KeyValue(k))
		}
	}
	return storage.ObjectValue(cx.NewArray(out))
}

func objectKeys(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := cx.ToObject(arg(args, 0))
	return keyArray(cx, cx.EnumerableOwnKeys(o, nil))
}

func keyArray(cx *engine.ExecutionContext, ks []storage.PropKey) storage.Value {
	out := engine.MakeValues(cx, int64(len(ks)))
	var pacer poll.Pacer
	for i, k := range ks {
		pacer.Step(cx)
		out[i] = cx.KeyValue(k)
	}
	return storage.ObjectValue(cx.NewArray(out))
}

func objectValues(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return storage.ObjectValue(cx.NewArray(enumerableOwn(cx, cx.ToObject(arg(args, 0)), false)))
}

func objectEntries(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return storage.ObjectValue(cx.NewArray(enumerableOwn(cx, cx.ToObject(arg(args, 0)), true)))
}

func objectAssign(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	to := cx.ToObject(arg(args, 0))
	for _, src := range args[min(1, len(args)):] {
		if src.IsNullish() {
			continue
		}
		from := cx.ToObject(src)
		if cx.Quiet().AssignDataProperties(to, from) {
			continue
		}
		// Reading the keys of a source can look at many elements that are not present.
		cx.Poll()
		for _, k := range cx.OwnKeys(from) {
			cx.PollStep()
			d, ok := cx.GetOwnProperty(from, k)
			if !ok || !d.Enumerable() {
				continue
			}
			cx.Set(to, k, cx.Get(from, k))
		}
	}
	return storage.ObjectValue(to)
}

func objectFreeze(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if o := arg(args, 0); o.IsObject() {
		setIntegrity(cx, o.Object(), true)
	}
	return arg(args, 0)
}

func objectSeal(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if o := arg(args, 0); o.IsObject() {
		setIntegrity(cx, o.Object(), false)
	}
	return arg(args, 0)
}

func objectPreventExtensions(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if o := arg(args, 0); o.IsObject() {
		if !cx.PreventExtensions(o.Object()) {
			cx.ThrowTypeError("cannot prevent extensions")
		}
	}
	return arg(args, 0)
}

func objectIsFrozen(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := arg(args, 0)
	return storage.Bool(!o.IsObject() || testIntegrity(cx, o.Object(), true))
}

func objectIsSealed(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := arg(args, 0)
	return storage.Bool(!o.IsObject() || testIntegrity(cx, o.Object(), false))
}

func objectIsExtensible(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := arg(args, 0)
	return storage.Bool(o.IsObject() && cx.IsExtensible(o.Object()))
}

func objectIs(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return storage.Bool(storage.SameValue(arg(args, 0), arg(args, 1)))
}

func objectFromEntries(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := cx.NewOrdinaryObject()
	cx.Iterate(arg(args, 0), func(e storage.Value) bool {
		if !e.IsObject() {
			cx.ThrowTypeError("iterator value " + cx.DisplayString(e) + " is not an entry object")
		}
		eo := e.Object()
		k, ok := storage.Element(eo, 0)
		if !ok {
			k = cx.Index(e, 0)
		}
		v, ok := storage.Element(eo, 1)
		if !ok {
			v = cx.Index(e, 1)
		}
		cx.CreateDataPropertyOrThrow(o, cx.ToPropertyKey(k), v)
		return true
	})
	return storage.ObjectValue(o)
}

func objectHasOwn(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := cx.ToObject(arg(args, 0))
	return storage.Bool(cx.QueryOwnProperty(o, cx.QueryKey(arg(args, 1))))
}

// listFromArrayLike implements CreateListFromArrayLike.
func listFromArrayLike(cx *engine.ExecutionContext, v storage.Value) []storage.Value {
	if list, ok := cx.CallElementList(v); ok {
		return list
	}
	return readArrayLike(cx, v)
}

func readArrayLike(cx *engine.ExecutionContext, v storage.Value) []storage.Value {
	if v.IsNullish() {
		return nil
	}
	if !v.IsObject() {
		cx.ThrowTypeError("CreateListFromArrayLike called on non-object")
	}
	n := numconv.ToLength(cx.ToNumber(cx.GetV(v, cx.Key(storage.KeyLength))))
	list := engine.MakeValuesInitialCap(n)
	for i := range n {
		cx.PollStep()
		if i >= engine.MaxCallArgs {
			cx.ThrowRangeError("too many arguments")
		}
		list = cx.AppendListValue(list, cx.Index(v, uint32(i)))
	}
	return list
}

var (
	nativeFunctionConstructor     = engine.RegisterNative(functionConstructor)
	nativeFunctionCall            = engine.RegisterNative(functionCall)
	nativeFunctionApply           = engine.RegisterNative(functionApply)
	nativeFunctionBind            = engine.RegisterNative(functionBind)
	nativeFunctionToString        = engine.RegisterNative(functionToString)
	nativeFunctionHasInstance     = engine.RegisterNative(functionHasInstance)
	nativeFunctionCallerGetter    = engine.RegisterNative(functionCallerGetter)
	nativeFunctionArgumentsGetter = engine.RegisterNative(functionArgumentsGetter)
)

func initFunction(cx *engine.ExecutionContext) {
	proto := cx.Intrinsic(storage.IntrinsicFunctionPrototype)
	ctor := lazyConstructor(cx, "Function", 1, storage.IntrinsicFunctionPrototype, nativeFunctionConstructor)
	cx.SetIntrinsic(storage.IntrinsicFunction, ctor)

	call := method(cx, proto, "call", 1, nativeFunctionCall)
	cx.SetIntrinsic(storage.IntrinsicFunctionPrototypeCall, call)
	// The interpreter calls the targets of call and apply directly where it can, so every call
	// of them is invisible to stack traces and to the caller of the functions they call.
	cx.SetFrameless(call)
	apply := method(cx, proto, "apply", 2, nativeFunctionApply)
	cx.SetIntrinsic(storage.IntrinsicFunctionPrototypeApply, apply)
	cx.SetFrameless(apply)
	method(cx, proto, "bind", 1, nativeFunctionBind)
	method(cx, proto, "toString", 0, nativeFunctionToString)
	hasInstance := cx.NewNative("[Symbol.hasInstance]", 1, nativeFunctionHasInstance)
	cx.SetIntrinsic(storage.IntrinsicFunctionPrototypeHasInstance, hasInstance)
	cx.Define(proto, cx.WellKnownSymbol(storage.SymbolHasInstance), storage.ObjectValue(hasInstance), 0)
	// Function.prototype[Symbol.metadata] of the decorator metadata proposal.
	cx.Define(proto, cx.WellKnownSymbol(storage.SymbolMetadata), storage.Null, 0)

	// AddRestrictedFunctionProperties
	throwTypeError := cx.Intrinsic(storage.IntrinsicThrowTypeError)
	cx.DefineAccessor(proto, cx.InternUnpolled("caller"), throwTypeError, throwTypeError, storage.FlagConfigurable)
	cx.DefineAccessor(proto, cx.InternUnpolled("arguments"), throwTypeError, throwTypeError, storage.FlagConfigurable)

	// The getters of the own caller and arguments properties of non-strict functions.
	cx.SetIntrinsic(storage.IntrinsicFunctionCallerGetter, cx.NewNative("get caller", 0, nativeFunctionCallerGetter))
	cx.SetIntrinsic(storage.IntrinsicFunctionArgumentsGetter, cx.NewNative("get arguments", 0, nativeFunctionArgumentsGetter))
}

func functionConstructor(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return cx.CreateDynamicFunction(engine.NormalFunction, args)
}

func functionCall(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if !this.IsCallable() {
		cx.ThrowTypeError("Function.prototype.call called on a value that is not a function")
	}
	return cx.Call(this.Object(), arg(args, 0), args[min(1, len(args)):]...)
}

func functionApply(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if !this.IsCallable() {
		cx.ThrowTypeError("Function.prototype.apply called on a value that is not a function")
	}
	f, thisArg, array := this.Object(), arg(args, 0), arg(args, 1)
	if result, ok := cx.CallWithArray(f, thisArg, array); ok {
		return result
	}
	return cx.Call(f, thisArg, readArrayLike(cx, array)...)
}

func functionBind(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if !this.IsCallable() {
		cx.ThrowTypeError("bind must be called on a function")
	}
	target := this.Object()
	b := cx.BoundFunctionCreate(target, arg(args, 0), args[min(1, len(args)):])
	copyNameAndLength(cx, b, target, "bound ", max(0, len(args)-1))
	return storage.ObjectValue(b)
}

func functionToString(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if !this.IsCallable() {
		cx.ThrowTypeError("Function.prototype.toString requires that 'this' be a Function")
	}
	src := engine.FunctionSourceText(cx, this.Object())
	checkStringLength(cx, len(src))
	return cx.NewString(src)
}

func functionHasInstance(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return storage.Bool(cx.OrdinaryHasInstance(this, arg(args, 0)))
}

func functionCallerGetter(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return cx.FunctionCaller(this)
}

func functionArgumentsGetter(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return cx.FunctionArguments(this)
}

// copyNameAndLength implements CopyNameAndLength.
func copyNameAndLength(cx *engine.ExecutionContext, f, target *storage.Object, prefix wtf8.String, argCount int) {
	length := 0.0
	if cx.HasOwnProperty(target, storage.NamedKey(cx.Key(storage.KeyLength))) {
		if l := cx.GetV(storage.ObjectValue(target), cx.Key(storage.KeyLength)); l.IsNumber() {
			length = math.Max(0, numconv.ToIntegerOrInfinity(l.Number())-float64(argCount))
		}
	}
	name := cx.NewString(prefix)
	if n := cx.GetV(storage.ObjectValue(target), cx.Key(storage.KeyName)); n.IsString() {
		// Concatenating the values keeps a chain of bound functions linear in its length.
		name = cx.Concat(name, n)
	}
	cx.Define(f, cx.Key(storage.KeyLength), storage.Number(length), storage.FlagConfigurable)
	cx.Define(f, cx.Key(storage.KeyName), name, storage.FlagConfigurable)
}

var (
	nativeErrorConstructor = engine.RegisterNative(errorConstructor)
	nativeErrorIsError     = engine.RegisterNative(errorIsError)
	nativeErrorStackGetter = engine.RegisterNative(errorStackGetter)
	nativeErrorStackSetter = engine.RegisterNative(errorStackSetter)
	nativeErrorToString    = engine.RegisterNative(errorToString)
)

func initError(cx *engine.ExecutionContext) {
	errorProto := cx.NewObject(cx.Intrinsic(storage.IntrinsicObjectPrototype))
	cx.SetIntrinsic(storage.IntrinsicErrorPrototype, errorProto)
	names := [engine.ErrorKindCount]string{
		engine.ErrorKindError:      "Error",
		engine.ErrorKindType:       "TypeError",
		engine.ErrorKindRange:      "RangeError",
		engine.ErrorKindReference:  "ReferenceError",
		engine.ErrorKindSyntax:     "SyntaxError",
		engine.ErrorKindEval:       "EvalError",
		engine.ErrorKindURI:        "URIError",
		engine.ErrorKindAggregate:  "AggregateError",
		engine.ErrorKindSuppressed: "SuppressedError",
	}
	var base *storage.Object
	for kind, name := range names {
		kind := engine.ErrorKind(kind)
		protoID := engine.ErrorPrototypeIntrinsic(kind)
		proto := errorProto
		if kind != engine.ErrorKindError {
			proto = cx.NewObject(errorProto)
			cx.SetIntrinsic(protoID, proto)
		}
		length := 1
		switch kind {
		case engine.ErrorKindAggregate:
			length = 2
		case engine.ErrorKindSuppressed:
			length = 3
		}
		var ctor *storage.Object
		if kind == engine.ErrorKindError {
			ctor = lazyConstructorWithState(cx, wtf8.String(name), length, protoID, nativeErrorConstructor, kind)
			base = ctor
		} else {
			ctor = lazyConstructorWithProtoAndState(cx, base, wtf8.String(name), length, protoID, nativeErrorConstructor, kind)
		}
		cx.Define(proto, cx.Key(storage.KeyName), cx.SharedString(wtf8.String(name)), storage.FlagsHidden)
		cx.Define(proto, cx.Key(storage.KeyMessage), cx.NewString(""), storage.FlagsHidden)
	}
	method(cx, base, "isError", 1, nativeErrorIsError)
	cx.DefineAccessor(errorProto, cx.Key(storage.KeyStack),
		cx.NewNative("get stack", 0, nativeErrorStackGetter),
		cx.NewNative("set stack", 1, nativeErrorStackSetter),
		storage.FlagConfigurable)
	method(cx, errorProto, "toString", 0, nativeErrorToString)
}

// errorConstructor is the constructor of the built-in Error types. Its state is an engine.ErrorKind.
func errorConstructor(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	kind := cx.ActiveNativeState().(engine.ErrorKind)
	nt := cx.GetNewTarget()
	e := cx.NewErrorObject(cx.GetPrototypeFromConstructor(nt, engine.ErrorPrototypeIntrinsic(kind)))
	msgArg, optArg := arg(args, 0), arg(args, 1)
	switch kind {
	case engine.ErrorKindAggregate:
		msgArg, optArg = arg(args, 1), arg(args, 2)
	case engine.ErrorKindSuppressed:
		msgArg, optArg = arg(args, 2), storage.Undefined
	}
	var msg wtf8.String
	if !msgArg.IsUndefined() {
		msg = cx.ToString(msgArg)
		cx.Define(e, cx.Key(storage.KeyMessage), cx.NewString(msg), storage.FlagsHidden)
	}
	if optArg.IsObject() && cx.HasProperty(optArg.Object(), storage.NamedKey(cx.Key(storage.KeyCause))) {
		cx.Define(e, cx.Key(storage.KeyCause), cx.GetV(optArg, cx.Key(storage.KeyCause)), storage.FlagsHidden)
	}
	if kind == engine.ErrorKindAggregate {
		var errs []storage.Value
		cx.Iterate(arg(args, 0), func(v storage.Value) bool {
			errs = cx.AppendListValue(errs, v)
			return true
		})
		cx.Define(e, cx.Key(storage.KeyErrors), storage.ObjectValue(cx.NewArray(errs)), storage.FlagsHidden)
	}
	if kind == engine.ErrorKindSuppressed {
		cx.Define(e, cx.Key(storage.KeyError), arg(args, 0), storage.FlagsHidden)
		cx.Define(e, cx.Key(storage.KeySuppressed), arg(args, 1), storage.FlagsHidden)
	}
	cx.RecordStack(e, msg, nt)
	return storage.ObjectValue(e)
}

func errorIsError(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return storage.Bool(storage.IsError(arg(args, 0)))
}

func errorStackGetter(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if !this.IsObject() {
		cx.ThrowTypeError("Error.prototype.stack getter called on non-object")
	}
	if s, ok := cx.ErrorStack(this); ok {
		return cx.NewString(s)
	}
	return storage.Undefined
}

func errorStackSetter(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	setterThatIgnoresPrototypeProperties(cx, this, cx.Intrinsic(storage.IntrinsicErrorPrototype), storage.NamedKey(cx.Key(storage.KeyStack)), arg(args, 0), "Error.prototype.stack setter")
	return storage.Undefined
}

func errorToString(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	o := thisObject(cx, this, "Error.prototype.toString")
	name := wtf8.String("Error")
	if n := cx.GetV(storage.ObjectValue(o), cx.Key(storage.KeyName)); !n.IsUndefined() {
		name = cx.ToString(n)
	}
	var msg wtf8.String
	if m := cx.GetV(storage.ObjectValue(o), cx.Key(storage.KeyMessage)); !m.IsUndefined() {
		msg = cx.ToString(m)
	}
	switch {
	case name == "":
		return cx.NewString(msg)
	case msg == "":
		return cx.NewString(name)
	}
	if len(name) > storage.MaxStringLength-2 || len(msg) > storage.MaxStringLength-2-len(name) {
		cx.ThrowRangeError("invalid string length")
	}
	b := wtf8.LimitedBuilder{Limit: storage.MaxStringLength}
	b.Grow(len(name) + len(msg) + 2)
	b.TryWriteString(cx, name)
	b.TryWriteString(cx, ": ")
	b.TryWriteString(cx, msg)
	return cx.NewBuilderString(&b.Builder)
}

var (
	nativeGlobalParseFloat = engine.RegisterNative(globalParseFloat)
	nativeGlobalParseInt   = engine.RegisterNative(globalParseInt)
)

// initParseFunctions creates the functions parseFloat and parseInt shared by globalThis and Number.
func initParseFunctions(cx *engine.ExecutionContext) {
	parseFloat := cx.NewNative("parseFloat", 1, nativeGlobalParseFloat)
	parseInt := cx.NewNative("parseInt", 2, nativeGlobalParseInt)
	cx.SetIntrinsic(storage.IntrinsicParseFloat, parseFloat)
	cx.SetIntrinsic(storage.IntrinsicParseInt, parseInt)
	cx.FillBuiltinGlobal("parseFloat", storage.ObjectValue(parseFloat))
	cx.FillBuiltinGlobal("parseInt", storage.ObjectValue(parseInt))
}

func globalParseFloat(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return storage.Number(numconv.ParseFloat(cx, cx.ToString(arg(args, 0))))
}

func globalParseInt(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := cx.ToString(arg(args, 0))
	return storage.Number(numconv.ParseInt(cx, s, int(cx.ToInt32(arg(args, 1)))))
}

var (
	nativeGlobalEval     = engine.RegisterNative(globalEval)
	nativeGlobalIsNaN    = engine.RegisterNative(globalIsNaN)
	nativeGlobalIsFinite = engine.RegisterNative(globalIsFinite)
)

// initGlobalFunctions defines the function properties of the global object.
func initGlobalFunctions(cx *engine.ExecutionContext) {
	eval := lazyGlobalMethod(cx, "eval", 1, nativeGlobalEval)
	cx.SetIntrinsic(storage.IntrinsicEval, eval)
	lazyGlobalMethod(cx, "isNaN", 1, nativeGlobalIsNaN)
	lazyGlobalMethod(cx, "isFinite", 1, nativeGlobalIsFinite)
	initURIFunctions(cx)
}

func globalEval(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return cx.PerformEval(arg(args, 0))
}

func globalIsNaN(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	n := cx.ToNumber(arg(args, 0))
	return storage.Bool(n != n)
}

func globalIsFinite(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	n := cx.ToNumber(arg(args, 0))
	return storage.Bool(n == n && !math.IsInf(n, 0))
}
