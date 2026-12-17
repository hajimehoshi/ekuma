// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"math"
	"math/big"
	"slices"
	"strconv"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/quiet"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func (cx *ExecutionContext) throwTDZ(name *storage.Object) {
	if name.RawString() == "this" {
		cx.ThrowReferenceError("must call super constructor in derived class before accessing 'this' or returning from derived constructor")
	}
	cx.ThrowReferenceError("cannot access '" + wtf8.DisplayUTF8(name.RawString()) + "' before initialization")
}

func (cx *ExecutionContext) throwReadOnly(v storage.Value, k storage.PropKey) {
	cx.ThrowTypeError("cannot assign to read only property '" + wtf8.DisplayUTF8(cx.KeyString(k)) + "' of " + cx.DisplayString(v))
}

// callAt returns the index of the call instruction of fp that ends before pc, past its extra.
func callAt(fp *storage.FuncProto, pc int) int {
	pc--
	for fp.Code()[pc].Op == bytecode.OpExtra {
		pc--
	}
	return pc
}

// calleeName names the function that the call instruction at pc calls, for an error message.
func (ag *agent) calleeName(fp *storage.FuncProto, pc int) wtf8.String {
	target := fp.Code()[pc].B
	for j := pc - 1; j >= 0 && j >= pc-64; j-- {
		in := fp.Code()[j]
		if in.Op == bytecode.OpExtra || in.A != target {
			continue
		}
		switch in.Op {
		case bytecode.OpGetProp, bytecode.OpGetPropChain, bytecode.OpGetPropAdd, bytecode.OpGetMethod:
			return fp.Keys()[in.C].RawString()
		case bytecode.OpGetGlobal:
			return fp.Keys()[in.B].RawString()
		}
		break
	}
	return ""
}

// throwNotCallable throws the TypeError for the call instruction of fp that ends before pc,
// whose callee is not a function.
func (cx *ExecutionContext) throwNotCallable(fp *storage.FuncProto, pc int, regs []storage.Value) {
	pc = callAt(fp, pc)
	name := wtf8.DisplayUTF8(cx.calleeName(fp, pc))
	if name == "" {
		name = cx.DisplayString(regs[fp.Code()[pc].B])
	}
	cx.ThrowTypeError(name + " is not a function")
}

// throwNotConstructor throws the TypeError for the call instruction of fp that ends before pc,
// whose callee is not a constructor.
func (cx *ExecutionContext) throwNotConstructor(fp *storage.FuncProto, pc int, regs []storage.Value) {
	pc = callAt(fp, pc)
	name := wtf8.DisplayUTF8(cx.calleeName(fp, pc))
	if name == "" {
		name = cx.DisplayString(regs[fp.Code()[pc].B])
	}
	cx.ThrowTypeError(name + " is not a constructor")
}

// getGlobal reads the global variable key, as strict code does when strict is set. When it does
// not exist, it throws a ReferenceError unless orUndef is set.
func (cx *ExecutionContext) getGlobal(key *storage.Object, c *storage.GlobalCache, orUndef, strict bool) storage.Value {
	r := cx.realmPart
	g := r.Global()
	if v, ok := cx.getGlobalLexical(key, c); ok {
		return v
	}
	if p, ok := g.Shape().Lookup(key); ok && p.Flags()&storage.FlagAccessor == 0 {
		v := g.SlotValue(p)
		if v.IsPendingGlobal() {
			v = cx.readPendingGlobal(g, p, v.PendingGlobalFamily())
		}
		c.Remember(g, g, p)
		return v
	}
	if _, id, ok := r.PendingBuiltinGlobal(key); ok {
		r.MaterializePendingGlobalSlot(id, key)
		return cx.getGlobal(key, c, orUndef, strict)
	}
	switch l := quiet.ContextOf(r).LookupNamed(g, key); l.Kind() {
	case storage.LookupAbsent, storage.LookupNumericMiss:
		if orUndef {
			return storage.Undefined
		}
		cx.ThrowReferenceError(wtf8.DisplayUTF8(key.RawString()) + " is not defined")
	case storage.LookupSlot:
		v, getter, _ := cx.readNamedSlot(g, l.Holder(), l.Prop(), nil)
		if getter != nil {
			return cx.Call(getter, storage.RawObjectValue(r.GlobalThis()))
		}
		return v
	}
	k := storage.NamedKey(key)
	if !cx.HasProperty(g, k) {
		if orUndef {
			return storage.Undefined
		}
		cx.ThrowReferenceError(wtf8.DisplayUTF8(key.RawString()) + " is not defined")
	}
	// HasBinding can create a lexical binding or remove the property or its prototype.
	// GetBindingValue selects the binding again in the same global environment.
	if v, ok := cx.getGlobalLexical(key, c); ok {
		return v
	}
	if !cx.HasProperty(g, k) {
		if strict {
			cx.ThrowReferenceError(wtf8.DisplayUTF8(key.RawString()) + " is not defined")
		}
		return storage.Undefined
	}
	return cx.getProp(g, k, storage.RawObjectValue(r.GlobalThis()))
}

func (cx *ExecutionContext) getGlobalLexical(key *storage.Object, c *storage.GlobalCache) (storage.Value, bool) {
	r := cx.realmPart
	p, ok := r.GlobalLex().Shape().Lookup(key)
	if !ok {
		return storage.Undefined, false
	}
	v := r.GlobalLex().SlotValue(p)
	if v.RawObject() == tdzObject {
		cx.throwTDZ(key)
	}
	// Only initialized bindings enter the cache, and they stay initialized.
	c.Remember(r.Global(), r.GlobalLex(), p)
	return v, true
}

// resolveGlobal returns undefined for a global binding and null for an unresolvable name.
func (cx *ExecutionContext) resolveGlobal(key *storage.Object, c *storage.GlobalCache) storage.Value {
	g := cx.realm.Global()
	_, lex := cx.realm.GlobalLex().Shape().Lookup(key)
	if _, own := g.Shape().Lookup(key); lex || own {
		if c != nil {
			c.SetGlobal(g, g.Shape())
		}
		return storage.Undefined
	}
	if _, _, ok := cx.realmPart.PendingBuiltinGlobal(key); ok {
		return storage.Undefined
	}
	if cx.HasProperty(g, storage.NamedKey(key)) {
		return storage.Undefined
	}
	return storage.Null
}

// setGlobal writes a resolved binding in the global environment.
func (cx *ExecutionContext) setGlobal(key *storage.Object, val storage.Value, c *storage.GlobalCache, strict bool) {
	r := cx.realm
	g := r.Global()
	if p, ok := r.GlobalLex().Shape().Lookup(key); ok {
		if r.GlobalLex().SlotValue(p).RawObject() == tdzObject {
			cx.throwTDZ(key)
		}
		if !r.GlobalLex().StoreData(p, val) {
			cx.ThrowTypeError("assignment to constant variable '" + wtf8.DisplayUTF8(key.RawString()) + "'")
		}
		// As in getGlobal, c refers only to initialized bindings.
		c.Remember(g, r.GlobalLex(), p)
		return
	}
	if p, ok := g.Shape().Lookup(key); ok {
		if g.StoreData(p, val) {
			c.Remember(g, g, p)
			return
		}
	} else if spec, id, pending := cx.realmPart.PendingBuiltinGlobal(key); pending {
		if spec.Flags&storage.FlagWritable == 0 {
			if strict {
				cx.throwReadOnly(storage.RawObjectValue(g), storage.NamedKey(key))
			}
			return
		}
		cx.realmPart.ClearPendingGlobal(id)
		cx.Add(g, key, val, spec.Flags)
		return
	}
	k := storage.NamedKey(key)
	// SetMutableBinding checks whether the binding still exists. A proxy can observe
	// the check even in sloppy code.
	if !cx.HasProperty(g, k) && strict {
		cx.ThrowReferenceError(wtf8.DisplayUTF8(key.RawString()) + " is not defined")
	}
	if !cx.setProp(g, k, val, storage.RawObjectValue(r.GlobalThis())) && strict {
		cx.throwReadOnly(storage.RawObjectValue(g), k)
	}
}

// putGlobal resolves the global variable key and assigns val to it, as PutValue does
// right after ResolveBinding.
func (cx *ExecutionContext) putGlobal(key *storage.Object, val storage.Value, c *storage.GlobalCache, strict bool) {
	// The resolution does not fill c, which holds the slot only for the store.
	if cx.resolveGlobal(key, nil).IsNull() {
		cx.setScoped(storage.Null.RawObject(), key, val, strict)
		return
	}
	cx.setGlobal(key, val, c, strict)
}

// checkGlobalDecl throws when declaring key at the top level of a script would conflict
// with an existing declaration. what is a bytecode Decl kind.
func (cx *ExecutionContext) checkGlobalDecl(key *storage.Object, what int) {
	r := cx.realm
	switch what {
	case bytecode.DeclVarName, bytecode.DeclLexical:
		if _, lex := r.GlobalLex().Shape().Lookup(key); lex {
			cx.ThrowSyntaxError("identifier '" + wtf8.DisplayUTF8(key.RawString()) + "' has already been declared")
		}
		if what == bytecode.DeclLexical {
			if d, ok := cx.getOwnPropertyAttrs(r.Global(), storage.NamedKey(key)); ok && !d.configurable {
				cx.ThrowSyntaxError("identifier '" + wtf8.DisplayUTF8(key.RawString()) + "' has already been declared")
			}
		}
	case bytecode.DeclVar:
		if !cx.HasOwnProperty(r.Global(), storage.NamedKey(key)) && !cx.IsExtensible(r.Global()) {
			cx.ThrowTypeError("cannot declare global variable '" + wtf8.DisplayUTF8(key.RawString()) + "'")
		}
	case bytecode.DeclFunction:
		d, ok := cx.getOwnPropertyAttrs(r.Global(), storage.NamedKey(key))
		switch {
		case !ok:
			if !cx.IsExtensible(r.Global()) {
				cx.ThrowTypeError("cannot declare global function '" + wtf8.DisplayUTF8(key.RawString()) + "'")
			}
		case d.configurable:
		case d.accessor || !d.writable || !d.enumerable:
			cx.ThrowTypeError("cannot declare global function '" + wtf8.DisplayUTF8(key.RawString()) + "'")
		}
	}
}

// declareGlobalVar implements CreateGlobalVarBinding, and CreateGlobalFunctionBinding when
// flags has [bytecode.GlobalVarFunc]. flags is a set of the bytecode GlobalVar flags.
func (cx *ExecutionContext) declareGlobalVar(key *storage.Object, flags int, fn storage.Value) {
	g := cx.realm.Global()
	k := storage.NamedKey(key)
	d, ok := cx.getOwnPropertyAttrs(g, k)
	attrs := storage.FlagEnumerable | storage.FlagWritable
	if flags&bytecode.GlobalVarDeletable != 0 {
		attrs |= storage.FlagConfigurable
	}
	if flags&bytecode.GlobalVarFunc == 0 {
		if !ok {
			cx.DefinePropertyOrThrow(g, k, storage.DataDesc(storage.Undefined, attrs))
		}
		return
	}
	if !ok || d.configurable {
		cx.DefinePropertyOrThrow(g, k, storage.DataDesc(fn, attrs))
		return
	}
	cx.DefinePropertyOrThrow(g, k, storage.ValueDesc(fn))
}

// declareGlobalAnnexB declares the global variable key of a block-level function of sloppy
// code, as Annex B.3.2.2 and B.3.2.3 do, and reports whether it is declared. It declares
// nothing when a global lexical declaration of key exists or CanDeclareGlobalVar(key) is false.
// flags is a set of the bytecode GlobalVar flags.
func (cx *ExecutionContext) declareGlobalAnnexB(key *storage.Object, flags int) bool {
	r := cx.realm
	if _, lex := r.GlobalLex().Shape().Lookup(key); lex {
		return false
	}
	if !cx.HasOwnProperty(r.Global(), storage.NamedKey(key)) && !cx.IsExtensible(r.Global()) {
		return false
	}
	cx.declareGlobalVar(key, flags&^bytecode.GlobalVarFunc, storage.Undefined)
	return true
}

// declareGlobalLex creates the uninitialized global lexical binding key.
func (cx *ExecutionContext) declareGlobalLex(key *storage.Object, isConst bool) {
	r := cx.realm
	flags := storage.FlagsData
	if isConst {
		flags = storage.FlagEnumerable | storage.FlagConfigurable
	}
	cx.Add(r.GlobalLex(), key, tdz, flags)
	// The binding may hide a property of the global object, and the bindings may have moved,
	// so the global variable caches must not apply any longer.
	r.Global().RenewShape()
}

func (cx *ExecutionContext) initGlobalLex(key *storage.Object, val storage.Value) {
	r := cx.realm
	r.GlobalLex().InitBinding(key, val)
}

// getValue returns v[k], or the getter to call.
func (cx *ExecutionContext) getValue(v, k storage.Value) (storage.Value, *storage.Object) {
	if k.IsNumber() {
		if i, ok := storage.NumberIndex(k.Number()); ok {
			if o := v.RawObject(); o != nil && o.Class() == storage.ClassTypedArray {
				return cx.typedArrayGet(o, i), nil
			}
			return cx.getIndex(v, i)
		}
	} else if k.IsString() {
		// An element in elems is an own data property, whatever object v is.
		if i, ok := k.KnownArrayIndex(); ok {
			if o := v.RawObject(); o != nil {
				if e, ok := o.ElementAt(i); ok {
					return e, nil
				}
			}
		}
	}
	// The receiver is checked before the key is converted.
	if v.IsNullish() {
		cx.ThrowTypeError("cannot read properties of " + cx.DisplayString(v) + " (reading '" + cx.DisplayString(k) + "')")
	}
	key := cx.QueryKey(k)
	if key.Key() == nil {
		return cx.getIndex(v, key.Idx())
	}
	if key.Idx() == storage.MissingKey {
		return cx.getMissing(v, key)
	}
	return cx.getNamed(v, key.Key(), nil)
}

// setValue stores v[k] = val and returns the setter to call, if any. A store that fails throws
// a TypeError in strict mode.
func (cx *ExecutionContext) setValue(v, k, val storage.Value, strict bool) *storage.Object {
	setter, ok, key := cx.storeValue(v, k, val)
	if !ok && strict {
		cx.throwReadOnly(v, key)
	}
	return setter
}

// storeValue stores v[k] = val. The first two results are those of setNamed, and the last is k
// converted to a property key when the store fails.
func (cx *ExecutionContext) storeValue(v, k, val storage.Value) (*storage.Object, bool, storage.PropKey) {
	if k.IsNumber() {
		if i, ok := storage.NumberIndex(k.Number()); ok {
			if o := v.RawObject(); o != nil && o.Class() == storage.ClassTypedArray {
				return nil, cx.typedArraySet(o, i, val), storage.IndexKey(i)
			}
			setter, ok := cx.setIndex(v, i, val)
			return setter, ok, storage.IndexKey(i)
		}
	} else if k.IsString() {
		// An element in elems is a writable own data property, whatever object v is.
		if i, ok := k.KnownArrayIndex(); ok {
			if o := v.RawObject(); o != nil && o.HasProperties() && o.HasElementAt(i) {
				if o.ElemOverflows(i, val, storage.FlagsData) {
					cx.ThrowRangeError("invalid array length")
				}
				o.StoreElement(i, val)
				return nil, true, storage.PropKey{}
			}
		}
	}
	if v.IsNullish() {
		cx.ThrowTypeError("cannot set properties of " + cx.DisplayString(v) + " (setting '" + cx.DisplayString(k) + "')")
	}
	key := cx.ToPropertyKey(k)
	if key.Key() == nil {
		setter, ok := cx.setIndex(v, key.Idx(), val)
		return setter, ok, key
	}
	setter, ok := cx.setNamed(v, key.Key(), val, nil)
	return setter, ok, key
}

// deleteValue implements the delete operator on a property.
func (cx *ExecutionContext) deleteValue(v, k storage.Value, strict bool) storage.Value {
	if v.IsNullish() {
		cx.ThrowTypeError("cannot convert undefined or null to object")
	}
	key := cx.ToPropertyKey(k)
	o := cx.ToObject(v)
	ok := cx.DeleteProp(o, key)
	if !ok && strict {
		cx.ThrowTypeError("cannot delete property '" + wtf8.DisplayUTF8(cx.KeyString(key)) + "' of " + cx.DisplayString(v))
	}
	return storage.Bool(ok)
}

// superBase implements GetSuperBase for the home object home.
func (cx *ExecutionContext) superBase(home storage.Value) storage.Value {
	if !home.IsObject() {
		cx.ThrowSyntaxError("'super' keyword unexpected here")
	}
	if p := cx.ProtoOf(home.RawObject()); p != nil {
		return storage.ObjectValue(p)
	}
	return storage.Null
}

// superObject returns the object that a super property access with the super base base starts from.
func (cx *ExecutionContext) superObject(base storage.Value) *storage.Object {
	if base.IsNull() {
		cx.ThrowTypeError("cannot access a property of a null prototype through 'super'")
	}
	return base.RawObject()
}

// getSuper reads the property k of the super base base with the this value this,
// and returns the property key as well.
func (cx *ExecutionContext) getSuper(base, k, this storage.Value) (storage.Value, storage.PropKey) {
	o := cx.superObject(base)
	key := cx.ToPropertyKey(k)
	return cx.getProp(o, key, this), key
}

func (cx *ExecutionContext) setSuper(base, k, val, this storage.Value, strict bool) {
	o := cx.superObject(base)
	key := cx.ToPropertyKey(k)
	if !cx.setProp(o, key, val, this) && strict {
		cx.throwReadOnly(this, key)
	}
}

// instanceOf implements InstanceofOperator with cx active. site is the inline cache of the
// OpInstanceof that evaluates it, or nil.
func (cx *ExecutionContext) instanceOf(v, c storage.Value, site *storage.PropCache) bool {
	if !c.IsObject() {
		cx.ThrowTypeError("right-hand side of 'instanceof' is not an object")
	}
	defaultMethod := cx.Intrinsic(storage.IntrinsicFunctionPrototypeHasInstance)
	for i := int64(0); ; i++ {
		cx.PollAt(i)
		method := defaultMethod
		if !cx.InheritsHasInstance(c.RawObject()) {
			site = nil
			method = cx.GetMethod(c, cx.WellKnownSymbol(storage.SymbolHasInstance))
		}
		if method == nil {
			if !c.IsCallable() {
				cx.ThrowTypeError("right-hand side of 'instanceof' is not callable")
			}
			// OrdinaryHasInstance of a bound function is InstanceofOperator of its target.
			if b := c.RawObject().Fn().Bound(); b != nil {
				c = storage.RawObjectValue(b.Target())
				continue
			}
			return cx.OrdinaryHasInstance(c, v)
		}
		if method == defaultMethod && !cx.Interrupted() {
			call := defaultHasInstanceCall{
				method:   method,
				receiver: c.RawObject(),
			}
			return call.run(cx, v, site)
		}
		return storage.ToBoolean(cx.Call(method, c, v))
	}
}

// defaultHasInstanceCall is a selected call of the current realm's default @@hasInstance.
type defaultHasInstanceCall struct {
	method   *storage.Object
	receiver *storage.Object
}

// enterThrough records the selected calls from the receiver through last. Each intervening
// bound target was proved to inherit the same method before any observable operation.
func (call defaultHasInstanceCall) enterThrough(cx *ExecutionContext, last *storage.Object) int {
	depth := len(cx.natives)
	for ctor := call.receiver; ; ctor = ctor.Fn().Bound().Target() {
		cx.pushNative(call.method, storage.RawObjectValue(ctor), nil)
		if ctor == last {
			return depth
		}
	}
}

func (call defaultHasInstanceCall) run(cx *ExecutionContext, v storage.Value, site *storage.PropCache) bool {
	ctor := call.receiver
	for i := int64(0); ctor.Fn() != nil && ctor.Fn().Bound() != nil; i++ {
		cx.PollAt(i)
		target := ctor.Fn().Bound().Target()
		if cx.Interrupted() || !cx.InheritsHasInstance(target) {
			// Looking up the target's method can observe the enclosing calls.
			depth := call.enterThrough(cx, ctor)
			result := cx.instanceOf(v, storage.RawObjectValue(target), nil)
			cx.truncateNatives(depth)
			return result
		}
		ctor, site = target, nil
	}
	if ctor.Fn() == nil || !v.IsObject() {
		return false
	}
	slot := cx.OwnFunctionPrototypeSlot(ctor, site)
	h := v.RawObject()
	if slot != nil && slot.IsObject() {
		for i := int64(0); h.Class() != storage.ClassProxy; i++ {
			cx.PollAt(i)
			h = h.Shape().Proto()
			if h == slot.RawObject() {
				return true
			}
			if h == nil {
				return false
			}
		}
	}
	depth := call.enterThrough(cx, ctor)
	result := cx.hasPrototype(h, cx.readInstancePrototype(ctor, slot))
	cx.truncateNatives(depth)
	return result
}

// OrdinaryHasInstance implements OrdinaryHasInstance.
func (cx *ExecutionContext) OrdinaryHasInstance(c, v storage.Value) bool {
	if !c.IsCallable() {
		return false
	}
	if b := c.RawObject().Fn().Bound(); b != nil {
		var result bool
		cx.Run(func() {
			result = cx.instanceOf(v, storage.RawObjectValue(b.Target()), nil)
		})
		return result
	}
	if !v.IsObject() {
		return false
	}
	slot := cx.OwnFunctionPrototypeSlot(c.RawObject(), nil)
	return cx.hasPrototype(v.RawObject(), cx.readInstancePrototype(c.RawObject(), slot))
}

func (cx *ExecutionContext) readInstancePrototype(ctor *storage.Object, slot *storage.Value) *storage.Object {
	var p storage.Value
	if slot == nil {
		p = cx.GetV(storage.RawObjectValue(ctor), cx.Key(storage.KeyPrototype))
	} else {
		p = *slot
		if !p.IsUndefined() && p.RawObject().Kind() == storage.KindAccessor {
			if getter := p.Accessor().Getter(); getter != nil {
				p = cx.Call(getter, storage.RawObjectValue(ctor))
			}
		}
	}
	if !p.IsObject() {
		cx.ThrowTypeError("function has non-object prototype in instanceof check")
	}
	return p.RawObject()
}

func (cx *ExecutionContext) hasPrototype(o, proto *storage.Object) bool {
	for i, h := int64(0), cx.ProtoOf(o); h != nil; i, h = i+1, cx.ProtoOf(h) {
		cx.PollAt(i)
		if h == proto {
			return true
		}
	}
	return false
}

// privateStorage returns the object holding o's private elements.
func (cx *ExecutionContext) privateStorage(o *storage.Object) *storage.Object {
	if o.Class() == storage.ClassProxy {
		st := o.ExtState().(*storage.ProxyState)
		if st.IsGlobal() {
			if !st.AllowsGlobalAccess(cx.realm.globalProxyHandler) {
				cx.ThrowTypeError("no access")
			}
			return st.Target()
		}
	}
	return o
}

// hasPrivate reports whether o has the private element name.
func (cx *ExecutionContext) hasPrivate(o, name *storage.Object) bool {
	_, ok := cx.privateStorage(o).Shape().Lookup(name)
	return ok
}

// getPrivate returns the private element name of v, or the getter to call.
func (cx *ExecutionContext) getPrivate(v storage.Value, name *storage.Object) (storage.Value, *storage.Object) {
	if v.IsObject() {
		o := cx.privateStorage(v.RawObject())
		if p, ok := o.Shape().Lookup(name); ok {
			val := o.SlotValue(p)
			if p.Flags()&storage.FlagAccessor != 0 {
				g := val.Accessor().Getter()
				if g == nil {
					cx.ThrowTypeError("'#" + wtf8.DisplayUTF8(name.RawString()) + "' was defined without a getter")
				}
				return storage.Undefined, g
			}
			return val, nil
		}
	}
	cx.ThrowTypeError("cannot read private member #" + wtf8.DisplayUTF8(name.RawString()) + " from an object whose class did not declare it")
	return storage.Undefined, nil
}

// setPrivate stores val as the private element name of v, or returns the setter to call.
func (cx *ExecutionContext) setPrivate(v storage.Value, name *storage.Object, val storage.Value) *storage.Object {
	if v.IsObject() {
		o := cx.privateStorage(v.RawObject())
		if p, ok := o.Shape().Lookup(name); ok {
			if p.Flags()&storage.FlagAccessor != 0 {
				s := o.SlotValue(p).Accessor().Setter()
				if s == nil {
					cx.ThrowTypeError("'#" + wtf8.DisplayUTF8(name.RawString()) + "' was defined without a setter")
				}
				return s
			}
			if !o.StoreData(p, val) {
				cx.ThrowTypeError("private method '#" + wtf8.DisplayUTF8(name.RawString()) + "' is not writable")
			}
			return nil
		}
	}
	cx.ThrowTypeError("cannot write private member #" + wtf8.DisplayUTF8(name.RawString()) + " to an object whose class did not declare it")
	return nil
}

// definePrivate adds the private element name to v. val is the field value, a method, or an accessor.
func (cx *ExecutionContext) definePrivate(v storage.Value, name *storage.Object, val storage.Value) {
	if !v.IsObject() {
		cx.ThrowTypeError("cannot define a private member on a non-object")
	}
	o := cx.privateStorage(v.RawObject())
	if _, ok := o.Shape().Lookup(name); ok {
		cx.ThrowTypeError("cannot initialize #" + wtf8.DisplayUTF8(name.RawString()) + " twice on the same object")
	}
	if !cx.IsExtensible(o) {
		cx.ThrowTypeError("cannot define private member #" + wtf8.DisplayUTF8(name.RawString()) + " on an object that is not extensible")
	}
	// Re-check after IsExtensible, which may run a proxy trap that adds the same private element.
	if _, ok := o.Shape().Lookup(name); ok {
		cx.ThrowTypeError("cannot initialize #" + wtf8.DisplayUTF8(name.RawString()) + " twice on the same object")
	}
	flags := storage.FlagWritable
	switch {
	case !val.IsUndefined() && val.RawObject().Kind() == storage.KindAccessor:
		flags = storage.FlagAccessor
	case name.IsPrivateMethod():
		// The name stands for a method, which cannot be assigned to.
		flags = 0
	}
	cx.Add(o, name, val, flags)
}

// bigIntOp maps a binary arithmetic or bitwise opcode to its [storage.BigIntOp].
func bigIntOp(op bytecode.Opcode) (storage.BigIntOp, bool) {
	switch op {
	case bytecode.OpSub:
		return storage.BigIntSub, true
	case bytecode.OpMul:
		return storage.BigIntMul, true
	case bytecode.OpDiv:
		return storage.BigIntDiv, true
	case bytecode.OpMod:
		return storage.BigIntMod, true
	case bytecode.OpExp:
		return storage.BigIntExp, true
	case bytecode.OpBitOr:
		return storage.BigIntBitOr, true
	case bytecode.OpBitAnd:
		return storage.BigIntBitAnd, true
	case bytecode.OpBitXor:
		return storage.BigIntBitXor, true
	case bytecode.OpShl:
		return storage.BigIntShl, true
	case bytecode.OpShr:
		return storage.BigIntShr, true
	default:
		return 0, false
	}
}

// arith implements the binary arithmetic operators other than + for operands that are not both numbers.
func (cx *ExecutionContext) arith(op bytecode.Opcode, x, y storage.Value) storage.Value {
	if xi, ok := x.BigInt64(); ok && cx.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
		if yi, ok := y.BigInt64(); ok {
			if bop, ok := bigIntOp(op); ok {
				if r, ok := storage.ArithBigInt64(bop, xi, yi); ok {
					return r
				}
			}
		}
	}
	x = cx.ToNumeric(x)
	y = cx.ToNumeric(y)
	if x.IsNumber() && y.IsNumber() {
		a, b := x.Number(), y.Number()
		switch op {
		case bytecode.OpSub:
			return storage.Number(a - b)
		case bytecode.OpMul:
			return storage.Number(a * b)
		case bytecode.OpDiv:
			return storage.Number(a / b)
		case bytecode.OpMod:
			return storage.Number(math.Mod(a, b))
		case bytecode.OpExp:
			return storage.Number(numconv.NumberPow(a, b))
		case bytecode.OpBitOr:
			return storage.Number(float64(numconv.ToInt32(a) | numconv.ToInt32(b)))
		case bytecode.OpBitAnd:
			return storage.Number(float64(numconv.ToInt32(a) & numconv.ToInt32(b)))
		case bytecode.OpBitXor:
			return storage.Number(float64(numconv.ToInt32(a) ^ numconv.ToInt32(b)))
		case bytecode.OpShl:
			return storage.Number(float64(numconv.ToInt32(a) << (numconv.ToUint32(b) & 31)))
		case bytecode.OpShr:
			return storage.Number(float64(numconv.ToInt32(a) >> (numconv.ToUint32(b) & 31)))
		case bytecode.OpUShr:
			return storage.Number(float64(numconv.ToUint32(a) >> (numconv.ToUint32(b) & 31)))
		}
		panic("engine: not an arithmetic opcode")
	}
	if x.IsNumber() || y.IsNumber() {
		cx.ThrowTypeError("cannot mix BigInt and other types, use explicit conversions")
	}
	switch op {
	case bytecode.OpSub:
		return cx.subBigInts(x, y)
	case bytecode.OpMul:
		return cx.mulBigInts(x, y)
	}
	// The bitwise operations and the shifts on huge BigInts cannot stop once they start, so a
	// pending interruption is taken before them.
	if cx.Interrupted() {
		cx.Poll()
	}
	a, b := x.BigInt(), y.BigInt()
	r := new(big.Int)
	switch op {
	case bytecode.OpDiv:
		if b.Sign() == 0 {
			cx.ThrowRangeError("division by zero")
		}
		r, _ = numconv.QuoRemBigInt(cx, a, b)
	case bytecode.OpMod:
		if b.Sign() == 0 {
			cx.ThrowRangeError("division by zero")
		}
		_, r = numconv.QuoRemBigInt(cx, a, b)
	case bytecode.OpExp:
		if b.Sign() < 0 {
			cx.ThrowRangeError("exponent must be non-negative")
		}
		if a.CmpAbs(big.NewInt(1)) <= 0 {
			r.Exp(a, b, nil)
			break
		}
		// The result of a base other than 0, 1 and -1 has more bits than the exponent.
		if !b.IsInt64() || b.Int64() >= maxBigIntBits {
			cx.ThrowRangeError("maximum BigInt size exceeded")
		}
		n := b.Int64()
		size := numconv.PowBitLen(a, n)
		cx.CheckBigIntBits(size)
		if size > bigExpStepBits {
			numconv.ExpBigInt(cx, r, a, n)
		} else {
			r.Exp(a, b, nil)
		}
		cx.CheckBigIntBits(int64(r.BitLen()))
	case bytecode.OpBitOr:
		r.Or(a, b)
		cx.CheckBigIntBits(int64(r.BitLen()))
	case bytecode.OpBitAnd:
		r.And(a, b)
		cx.CheckBigIntBits(int64(r.BitLen()))
	case bytecode.OpBitXor:
		r.Xor(a, b)
		cx.CheckBigIntBits(int64(r.BitLen()))
	case bytecode.OpShl, bytecode.OpShr:
		n := b
		if op == bytecode.OpShr {
			n = new(big.Int).Neg(b)
		}
		switch {
		case !n.IsInt64() || n.Int64() > 1<<30:
			if n.Sign() > 0 && a.Sign() != 0 {
				cx.ThrowRangeError("maximum BigInt size exceeded")
			}
			if a.Sign() < 0 && n.Sign() < 0 {
				r.SetInt64(-1)
			}
		case n.Sign() >= 0:
			if a.Sign() != 0 {
				cx.CheckBigIntBits(int64(a.BitLen()) + n.Int64())
				r.Lsh(a, uint(n.Int64()))
			}
		case n.Int64() < -(1 << 30):
			if a.Sign() < 0 {
				r.SetInt64(-1)
			}
		default:
			r.Rsh(a, uint(-n.Int64()))
		}
	case bytecode.OpUShr:
		cx.ThrowTypeError("BigInts have no unsigned right shift, use >> instead")
	default:
		panic("engine: not an arithmetic opcode")
	}
	return storage.NewBigInt(r)
}

func (cx *ExecutionContext) negate(x storage.Value) storage.Value {
	if i, ok := x.BigInt64(); ok && i != math.MinInt64 {
		return storage.BigIntFromInt64(-i)
	}
	x = cx.ToNumeric(x)
	if x.IsNumber() {
		return storage.Number(-x.Number())
	}
	return storage.NewBigInt(new(big.Int).Neg(x.BigInt()))
}

func (cx *ExecutionContext) bitNot(x storage.Value) storage.Value {
	if i, ok := x.BigInt64(); ok && cx.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
		return storage.BigIntFromInt64(^i)
	}
	x = cx.ToNumeric(x)
	if x.IsNumber() {
		return storage.Number(float64(^numconv.ToInt32(x.Number())))
	}
	r := new(big.Int).Not(x.BigInt())
	cx.CheckBigIntBits(int64(r.BitLen()))
	return storage.NewBigInt(r)
}

// step implements ++ and -- for an operand that is not a number: it adds d to x.
func (cx *ExecutionContext) step(x storage.Value, d int64) storage.Value {
	if i, ok := x.BigInt64(); ok && cx.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
		if s, ok := storage.Add64(i, d); ok {
			return storage.BigIntFromInt64(s)
		}
	}
	x = cx.ToNumeric(x)
	if x.IsNumber() {
		return storage.Number(x.Number() + float64(d))
	}
	return cx.addBigInts(x, storage.BigIntFromInt64(d))
}

// appendPrivateAccessor merges a private getter/setter half into an existing [bytecode.ElemAccessor]
// entry with the same private name at its first position, or appends a new entry.
func (cx *ExecutionContext) appendPrivateAccessor(elems []storage.ClassElement, key storage.Value, getter, setter *storage.Object) []storage.ClassElement {
	pk := key.RawObject()
	for i := range elems {
		cx.PollAt(int64(i))
		if elems[i].Kind == bytecode.ElemAccessor && elems[i].Key.RawObject() == pk {
			if getter != nil {
				elems[i].Val = getter
			}
			if setter != nil {
				elems[i].Setter = setter
			}
			return elems
		}
	}
	return append(elems, storage.ClassElement{
		Kind:   bytecode.ElemAccessor,
		Key:    key,
		Val:    getter,
		Setter: setter,
	})
}

// addClassElementOp performs the [bytecode.OpAddField] instruction i with its [bytecode.OpExtra] x.
func (cx *ExecutionContext) addClassElementOp(regs []storage.Value, i, x *bytecode.Instr) {
	var v, v2 storage.Value
	if i.C >= 0 {
		v = regs[i.C]
	}
	if x.B >= 0 {
		v2 = regs[x.B]
	}
	cx.addClassElement(regs[i.A].RawObject(), regs[i.B], v, v2, int(x.A))
}

// addClassElement registers an instance element of the class ctor, or defines a static element at once.
// For a field, v is the function that computes the initial value, or with [bytecode.ElemValue]
// in kind, the initial value itself. For an accessor, v is the getter and v2 is the setter (either
// may be undefined).
func (cx *ExecutionContext) addClassElement(ctor *storage.Object, key, v, v2 storage.Value, kind int) {
	base := kind &^ (bytecode.ElemStatic | bytecode.ElemValue)
	var e storage.ClassElement
	switch base {
	case bytecode.ElemGetter:
		e = storage.ClassElement{
			Kind: bytecode.ElemAccessor,
			Key:  key,
			Val:  v.RawObject(),
		}
	case bytecode.ElemSetter:
		e = storage.ClassElement{
			Kind:   bytecode.ElemAccessor,
			Key:    key,
			Setter: v.RawObject(),
		}
	case bytecode.ElemAccessor:
		e = storage.ClassElement{
			Kind:   bytecode.ElemAccessor,
			Key:    key,
			Val:    v.RawObject(),
			Setter: v2.RawObject(),
		}
	default:
		e = storage.ClassElement{
			Kind: base,
			Key:  key,
		}
		if kind&bytecode.ElemValue != 0 {
			e.Init = v
		} else {
			e.Val = v.RawObject()
		}
	}
	if kind&bytecode.ElemStatic != 0 {
		cx.defineClassElement(storage.RawObjectValue(ctor), &e)
		return
	}
	if e.Kind == bytecode.ElemAccessor {
		pk := e.Key.RawObject()
		fields := ctor.OwnFunction().Fields()
		for i := range fields {
			cx.PollAt(int64(i))
			if fields[i].Kind == bytecode.ElemAccessor && fields[i].Key.RawObject() == pk {
				if e.Val != nil {
					fields[i].Val = e.Val
				}
				if e.Setter != nil {
					fields[i].Setter = e.Setter
				}
				return
			}
		}
	}
	ctor.OwnFunction().AddField(e)
}

// initFields defines the instance elements of the class ctor on this.
func (cx *ExecutionContext) initFields(ctor *storage.Object, this storage.Value) {
	fields := ctor.Fn().Fields()
	// Private methods and accessors exist before any field initializer runs.
	for i := range fields {
		cx.PollAt(int64(i))
		if e := &fields[i]; e.Kind != bytecode.ElemField && e.Kind != elemInitializer {
			cx.defineClassElement(this, e)
		}
	}
	for i := range fields {
		cx.PollAt(int64(i))
		switch e := &fields[i]; e.Kind {
		case bytecode.ElemField:
			cx.defineClassElement(this, e)
		case elemInitializer:
			cx.Call(e.Val, this)
		}
	}
}

func (cx *ExecutionContext) defineClassElement(this storage.Value, e *storage.ClassElement) {
	private := !e.Key.IsUndefined() && e.Key.RawObject().Class() == storage.ClassPrivateName
	switch e.Kind {
	case bytecode.ElemField:
		v := e.Init
		if e.Val != nil {
			v = cx.Call(e.Val, this)
		}
		if e.Dec != nil {
			for _, init := range e.Dec.Initializers {
				v = cx.Call(init, this, v)
			}
		}
		if private {
			cx.definePrivate(this, e.Key.RawObject(), v)
		} else {
			cx.definePublicField(this.RawObject(), e.Key, v, &e.Cache)
		}
		if e.Dec != nil {
			for _, init := range e.Dec.Extra {
				cx.Call(init, this)
			}
		}
	case bytecode.ElemMethod:
		cx.definePrivate(this, e.Key.RawObject(), storage.RawObjectValue(e.Val))
	case bytecode.ElemAccessor:
		cx.definePrivate(this, e.Key.RawObject(), storage.NewAccessor(e.Val, e.Setter))
	}
}

// defineField implements CreateDataPropertyOrThrow for a computed key, as object literals
// and public class fields use it.
func (cx *ExecutionContext) defineField(o *storage.Object, k, val storage.Value) {
	cx.CreateDataPropertyOrThrow(o, cx.ToPropertyKey(k), val)
}

// defineFieldK defines the enumerable data property key of o.
func (cx *ExecutionContext) defineFieldK(o *storage.Object, key *storage.Object, val storage.Value, c *storage.PropCache) {
	if o.IsPlainFieldTarget() {
		if _, ok := o.Shape().Lookup(key); !ok {
			old := o.Shape()
			cx.Add(o, key, val, storage.FlagsData)
			if !old.Private() && !o.Shape().Private() && cx.CanCacheShape(old) && cx.CanCacheShape(o.Shape()) {
				c.SetAdd(old, o.Shape(), 0)
			}
			return
		}
	}
	cx.CreateDataPropertyOrThrow(o, storage.NamedKey(key), val)
}

// definePublicField implements CreateDataPropertyOrThrow for the public class field k of o.
// c caches the shape transition of the field, whose key is always k.
func (cx *ExecutionContext) definePublicField(o *storage.Object, k, val storage.Value, c *storage.PropCache) {
	if o.IsPlainFieldTarget() && o.Shape() == c.Shape() && c.Kind() == storage.CacheAdd {
		if validateExec {
			cx.checkDefineHit(nil, 0, o, cx.ToPropertyKey(k).Key(), c.Next())
		}
		c.AddTo(o, val)
		return
	}
	if pk := cx.ToPropertyKey(k); pk.Key() != nil {
		cx.defineFieldK(o, pk.Key(), val, c)
		return
	}
	cx.defineField(o, k, val)
}

// defineMethod defines the method f under the key k of o.
func (cx *ExecutionContext) defineMethod(o *storage.Object, k, f storage.Value) {
	f.RawObject().OwnFunction().SetHome(o)
	cx.DefinePropertyOrThrow(o, cx.ToPropertyKey(k), storage.DataDesc(f, storage.FlagsHidden))
}

// defineAccessor defines the getter or setter f under the key k of o.
func (cx *ExecutionContext) defineAccessor(o *storage.Object, k storage.Value, f *storage.Object, isSetter, enumerable bool) {
	f.OwnFunction().SetHome(o)
	var d storage.PropDesc
	d.SetEnumerable(enumerable)
	d.SetConfigurable(true)
	if isSetter {
		d.SetSetter(f)
	} else {
		d.SetGetter(f)
	}
	cx.DefinePropertyOrThrow(o, cx.ToPropertyKey(k), d)
}

// funcNameOfKey returns the name that SetFunctionName gives a function for the property key or private name k.
func (cx *ExecutionContext) funcNameOfKey(k storage.Value) wtf8.String {
	switch {
	case k.IsSymbol():
		if k.RawObject().Class() == storage.ClassPrivateName {
			raw := k.RawObject().RawString()
			if len(raw) > limits.MaxStringLength-1 {
				cx.ThrowRangeError("invalid string length")
			}
			return "#" + raw
		}
		if k.RawObject().ExtState() != nil {
			if len(k.RawObject().RawString()) > limits.MaxStringLength-2 {
				cx.ThrowRangeError("invalid string length")
			}
			return "[" + k.RawObject().RawString() + "]"
		}
		return ""
	case k.IsString():
		return k.String()
	}
	return cx.ToString(k)
}

// setFuncName implements SetFunctionName for the function or class f, which must be anonymous.
func (cx *ExecutionContext) setFuncName(f, k storage.Value, prefix int) {
	if !f.IsCallable() {
		return
	}
	var nameVal storage.Value
	if prefix == bytecode.NamePrefixNone && !k.IsSymbol() {
		nameVal = cx.CopyString(cx.ToStringValue(k))
		if nameVal.StringByteLength() > limits.MaxStringLength {
			cx.ThrowRangeError("invalid string length")
		}
	} else {
		name := cx.funcNameOfKey(k)
		switch prefix {
		case bytecode.NamePrefixGet:
			if len(name) > limits.MaxStringLength-len("get ") {
				cx.ThrowRangeError("invalid string length")
			}
			name = "get " + name
		case bytecode.NamePrefixSet:
			if len(name) > limits.MaxStringLength-len("set ") {
				cx.ThrowRangeError("invalid string length")
			}
			name = "set " + name
		default:
			if len(name) > limits.MaxStringLength {
				cx.ThrowRangeError("invalid string length")
			}
		}
		nameVal = cx.NewString(name)
	}
	o := f.RawObject()
	if o.Fn().IsMaterialized() {
		if _, ok := o.Shape().Lookup(cx.Key(storage.KeyName)); ok {
			if d, _ := cx.GetOwnProperty(o, storage.NamedKey(cx.Key(storage.KeyName))); d.IsAccessor() || !d.Value().IsString() || d.Value().RawString() != "" {
				return
			}
		}
		cx.defineOwnProperty(o, storage.NamedKey(cx.Key(storage.KeyName)), storage.DataDesc(nameVal, storage.FlagConfigurable))
		return
	}
	// The name is part of the code of an unmaterialized function, which closures share,
	// so give this one its properties now.
	cx.materializeFunction(o)
	cx.Define(o, cx.Key(storage.KeyName), nameVal, storage.FlagConfigurable)
}

// copyDataProperties implements CopyDataProperties.
func (cx *ExecutionContext) copyDataProperties(dst *storage.Object, src storage.Value, excluded []storage.Value) {
	if src.IsNullish() {
		return
	}
	from := cx.ToObject(src)
	if cx.Interrupted() {
		cx.Poll()
	}
	if len(excluded) == 0 && (dst.TakeDataProperties(from) || cx.MergeDataProperties(dst, from)) {
		return
	}
	var skip []storage.PropKey
	for i, e := range excluded {
		cx.PollAt(int64(i))
		skip = append(skip, cx.ToPropertyKey(e))
	}
	ks := cx.OwnKeys(from)
	if !dst.IsExotic() {
		// The keys of the elements come first, and the other keys usually get slots.
		elems := 0
		for elems < len(ks) && ks[elems].IsIndex() {
			cx.PollAt(int64(elems))
			elems++
		}
		dst.ReserveSlots(len(ks) - elems)
	}
	var pacer poll.Pacer
keys:
	for _, k := range ks {
		pacer.Steps(cx, 1+len(skip))
		for i, s := range skip {
			cx.PollAt(int64(i))
			if s == k {
				continue keys
			}
		}
		d, ok := cx.GetOwnProperty(from, k)
		if !ok || !d.Enumerable() {
			continue
		}
		val := d.Value()
		if d.IsAccessor() || from.Class() == storage.ClassProxy {
			val = cx.getProp(from, k, storage.RawObjectValue(from))
		}
		cx.CreateDataPropertyOrThrow(dst, k, val)
	}
}

// setupClass makes the function ctor a class constructor that extends parent,
// which is hole for a class without an extends clause. It returns the prototype object.
func (cx *ExecutionContext) setupClass(ctor *storage.Object, parent storage.Value) *storage.Object {
	protoParent := cx.Intrinsic(storage.IntrinsicObjectPrototype)
	ctorParent := cx.Intrinsic(storage.IntrinsicFunctionPrototype)
	if !parent.IsHole() {
		switch {
		case parent.IsNull():
			protoParent = nil
		case !parent.IsCallable() || !cx.IsConstructor(parent.RawObject()):
			cx.ThrowTypeError("class extends value " + cx.DisplayString(parent) + " is not a constructor or null")
		default:
			p := cx.GetV(parent, cx.Key(storage.KeyPrototype))
			switch {
			case p.IsObject():
				protoParent = p.RawObject()
			case p.IsNull():
				protoParent = nil
			default:
				cx.ThrowTypeError("class extends value does not have valid prototype property")
			}
			ctorParent = parent.RawObject()
		}
	}
	proto := cx.NewObject(protoParent)
	fn := ctor.StartMaterialized(cx.ShapeFor(ctorParent))
	fn.SetHome(proto)
	code := fn.Code()
	cx.Add(ctor, cx.Key(storage.KeyLength), storage.Number(float64(code.Length())), storage.FlagConfigurable)
	cx.Add(ctor, cx.Key(storage.KeyName), cx.NewString(code.Name()), storage.FlagConfigurable)
	cx.Add(ctor, cx.Key(storage.KeyPrototype), storage.RawObjectValue(proto), 0)
	cx.Add(proto, cx.Key(storage.KeyConstructor), storage.RawObjectValue(ctor), storage.FlagsHidden)
	return proto
}

// IsConstructor implements IsConstructor.
func (cx *ExecutionContext) IsConstructor(f *storage.Object) bool {
	return f.Fn() != nil && f.Fn().IsConstructor()
}

// Call calls the callable object f.
func (cx *ExecutionContext) Call(f *storage.Object, this storage.Value, args ...storage.Value) storage.Value {
	return cx.callOnStack(f, this, args)
}

// CallElementList returns a copy of the elements of arr if they can all be read directly,
// throwing RangeError when a provably side-effect-free array exceeds MaxCallArgs.
func (cx *ExecutionContext) CallElementList(arr storage.Value) ([]storage.Value, bool) {
	if !arr.IsObject() {
		return nil, false
	}
	o := arr.RawObject()
	if o.ElementsPlain() {
		if o.ElemCount() > MaxCallArgs {
			cx.ThrowRangeError("too many arguments")
		}
		return o.ElementList()
	}
	if !o.IsSparse() && o.HolesAreAbsent() && o.Length() > MaxCallArgs {
		cx.ThrowRangeError("too many arguments")
	}
	return nil, false
}

// CallWithArray calls f with a snapshot of the elements of arr if they can all be read directly.
func (cx *ExecutionContext) CallWithArray(f *storage.Object, this, arr storage.Value) (storage.Value, bool) {
	if !arr.IsObject() {
		return storage.Undefined, false
	}
	var ta *storage.TypedArray
	var n int
	if arr.RawObject().Class() == storage.ClassTypedArray {
		lr := cx.Lookup(arr.RawObject(), cx.Key(storage.KeyLength))
		if lr.Kind() != storage.LookupSlot {
			return storage.Undefined, false
		}
		_, getter, _ := cx.space.ReadNamedSlot(arr.RawObject(), lr.Holder(), lr.Prop(), nil)
		if getter != cx.Intrinsic(storage.IntrinsicTypedArrayPrototypeLengthGetter) {
			return storage.Undefined, false
		}
		ta = arr.RawObject().ExtState().(*storage.TypedArray)
		if ta.ElementType().IsBigInt() {
			return storage.Undefined, false
		}
		n, _ = ta.Length()
		if n > MaxCallArgs {
			cx.ThrowRangeError("too many arguments")
		}
		if cx.Interrupted() {
			cx.Poll()
		}
	} else {
		o := arr.RawObject()
		if o.ElementsPlain() {
			n = o.ElemCount()
			if n > MaxCallArgs {
				cx.ThrowRangeError("too many arguments")
			}
		} else if !o.IsSparse() && o.HolesAreAbsent() {
			if o.Length() > MaxCallArgs {
				cx.ThrowRangeError("too many arguments")
			}
			return storage.Undefined, false
		} else {
			return storage.Undefined, false
		}
	}
	base := cx.sp
	if fn := f.Fn(); fn != nil && fn.Bound() == nil && fn.Info() == nil && !fn.IsClassConstructor() &&
		!fn.Code().IsGenerator() && !fn.Code().IsAsync() && !cx.Interrupted() && len(cx.frames) < maxFrames {
		// A plain closure gets its arguments written once, where its frame starts.
		cx.ensureStack(base + n + fn.Code().Nregs() + 1)
		if ta != nil {
			cx.CopyTypedArrayTo(cx.stack[base:base+n], ta)
		} else {
			cx.CopyElementsTo(cx.stack[base:base+n], arr.RawObject())
		}
		cx.pushFrame(f, this, base, n, 0, false, nil)
		r := cx.run(len(cx.frames)-1, fn.Code().Realm())
		cx.sp = base
		return r, true
	}
	cx.ensureStack(base + n)
	if ta != nil {
		cx.CopyTypedArrayTo(cx.stack[base:base+n], ta)
	} else {
		cx.CopyElementsTo(cx.stack[base:base+n], arr.RawObject())
	}
	cx.sp = base + n
	var r storage.Value
	if fn := f.Fn(); fn != nil && fn.Info() != nil && !cx.Interrupted() {
		// A native function needs none of the other checks of callSlow.
		r = cx.callNative(f, this, cx.stack[base:base+n:base+n], nil)
	} else {
		r = cx.callSlow(f, this, cx.stack[base:base+n:base+n], false, nil)
	}
	cx.sp = base
	return r, true
}

// CallValue calls f, which must be callable, or throws a TypeError.
func (cx *ExecutionContext) CallValue(f, this storage.Value, args ...storage.Value) storage.Value {
	if !f.IsCallable() {
		cx.ThrowTypeError(cx.DisplayString(f) + " is not a function")
	}
	return cx.callOnStack(f.RawObject(), this, args)
}

// callOnStack calls f with a copy of args on the agent stack, so that args does not escape.
func (cx *ExecutionContext) callOnStack(f *storage.Object, this storage.Value, args []storage.Value) storage.Value {
	n := len(args)
	if n > MaxCallArgs {
		cx.ThrowRangeError("too many arguments")
	}
	base := cx.sp
	if fn := f.Fn(); fn != nil && fn.Bound() == nil && fn.Info() == nil && !fn.IsClassConstructor() &&
		!fn.Code().IsGenerator() && !fn.Code().IsAsync() && !cx.Interrupted() && len(cx.frames) < maxFrames {
		// A plain closure gets its arguments written once, where its frame starts.
		cx.ensureStack(base + n + fn.Code().Nregs() + 1)
		Copy(cx, cx.stack[base:], args)
		cx.pushFrame(f, this, base, n, 0, false, nil)
		r := cx.run(len(cx.frames)-1, fn.Code().Realm())
		cx.sp = base
		return r
	}
	cx.ensureStack(base + n)
	Copy(cx, cx.stack[base:], args)
	cx.sp = base + n
	var r storage.Value
	if fn := f.Fn(); fn != nil && fn.Info() != nil && !cx.Interrupted() {
		// A native function needs none of the other checks of callSlow.
		r = cx.callNative(f, this, cx.stack[base:base+n:base+n], nil)
	} else {
		r = cx.callSlow(f, this, cx.stack[base:base+n:base+n], false, nil)
	}
	cx.sp = base
	return r
}

// callSlow calls f with any kind of callee. With isNew set, this is the object under construction.
func (cx *ExecutionContext) callSlow(f *storage.Object, this storage.Value, args []storage.Value, isNew bool, newTarget *storage.Object) storage.Value {
	if validateExec {
		defer cx.releaseArgs(cx.holdArgs(args))
	}
	if cx.Interrupted() {
		cx.Poll()
	}
	fn := f.Fn()
	if fn == nil {
		cx.ThrowTypeError(cx.DisplayString(storage.RawObjectValue(f)) + " is not a function")
	}
	if fn.Bound() != nil {
		return cx.callBound(f, args)
	}
	if fn.Info() != nil {
		return cx.callNative(f, this, args, nil)
	}
	c := fn.Code()
	if fn.IsClassConstructor() && !isNew && newTarget == nil {
		executionContextOf(c.Realm()).ThrowTypeError("class constructor " + wtf8.DisplayUTF8(c.Name()) + " cannot be invoked without 'new'")
	}
	if c.IsGenerator() || c.IsAsync() {
		return cx.callCoroutine(f, this, args)
	}
	if len(cx.frames) >= maxFrames {
		cx.ThrowRangeError("maximum call stack size exceeded")
	}
	base := cx.sp
	cx.ensureStack(base + len(args) + c.Nregs() + 1)
	Copy(cx, cx.stack[base:], args)
	cx.pushFrame(f, this, base, len(args), 0, isNew, newTarget)
	r := cx.run(len(cx.frames)-1, c.Realm())
	cx.sp = base
	return r
}

// callBound calls the bound function f, unwrapping a chain of bound functions without recursion.
func (cx *ExecutionContext) callBound(f *storage.Object, args []storage.Value) storage.Value {
	head := f
	var this storage.Value
	boundTotal := 0
	for i, b := int64(0), f.Fn().Bound(); b != nil; i, b = i+1, f.Fn().Bound() {
		cx.PollAt(i)
		if k := len(b.Args()); k > MaxCallArgs-boundTotal {
			cx.ThrowRangeError("too many arguments")
		} else {
			boundTotal += k
		}
		f, this = b.Target(), b.This()
	}
	if boundTotal == 0 {
		return cx.callSlow(f, this, args, false, nil)
	}
	if len(args) > MaxCallArgs-boundTotal {
		cx.ThrowRangeError("too many arguments")
	}
	// The combined arguments go on the stack above its top in a single allocation.
	// args may start at base, so move it up before the bound arguments are written.
	base := cx.sp
	total := boundTotal + len(args)
	cx.ensureStack(base + total)
	s := cx.stack[base : base+total : base+total]
	if len(args) > 0 && &args[0] == &s[0] {
		CopyWithin(cx, s, int64(boundTotal), 0, int64(len(args)))
	} else {
		Copy(cx, s[boundTotal:], args)
	}
	pos := boundTotal
	for i, cur := int64(0), head; cur != f; i++ {
		cx.PollAt(i)
		b := cur.Fn().Bound()
		if k := len(b.Args()); k > 0 {
			pos -= k
			Copy(cx, s[pos:], b.Args())
		}
		cur = b.Target()
	}
	cx.sp = base + total
	if validateExec {
		defer cx.releaseArgs(cx.holdArgs(s))
	}
	r := cx.callSlow(f, this, s, false, nil)
	cx.sp = base
	return r
}

// Construct implements Construct: new f(...args) with the given new.target.
func (cx *ExecutionContext) Construct(f *storage.Object, args []storage.Value, newTarget *storage.Object) *storage.Object {
	if len(args) > MaxCallArgs {
		cx.ThrowRangeError("too many arguments")
	}
	if validateExec {
		defer cx.releaseArgs(cx.holdArgs(args))
	}
	if cx.Interrupted() {
		cx.Poll()
	}
	head := f
	fn := f.Fn()
	boundTotal := 0
	for i, b := int64(0), fn.Bound(); b != nil; i, b = i+1, fn.Bound() {
		cx.PollAt(i)
		if k := len(b.Args()); k > MaxCallArgs-boundTotal {
			cx.ThrowRangeError("too many arguments")
		} else {
			boundTotal += k
		}
		if newTarget == f {
			newTarget = b.Target()
		}
		f = b.Target()
		fn = f.Fn()
	}
	if boundTotal > 0 {
		if len(args) > MaxCallArgs-boundTotal || int64(boundTotal)+int64(len(args)) > storage.MaxValueSliceLen() {
			cx.ThrowRangeError("too many arguments")
		}
		combined := MakeValues(cx, int64(boundTotal)+int64(len(args)))
		Copy(cx, combined[boundTotal:], args)
		pos := boundTotal
		for i, cur := int64(0), head; cur != f; i++ {
			cx.PollAt(i)
			b := cur.Fn().Bound()
			if k := len(b.Args()); k > 0 {
				pos -= k
				Copy(cx, combined[pos:], b.Args())
			}
			cur = b.Target()
		}
		args = combined
	}
	if fn.Info() != nil {
		r := cx.callNative(f, storage.Undefined, args, newTarget)
		if !r.IsObject() {
			cx.ThrowTypeError("constructor did not return an object")
		}
		return r.RawObject()
	}
	this := tdz
	if !fn.IsDerived() {
		proto := cx.GetPrototypeFromConstructor(newTarget, storage.IntrinsicObjectPrototype)
		this = storage.RawObjectValue(storage.NewInstance(cx.ShapeForRealm(proto, fn.Code().Realm())))
	}
	r := cx.callSlow(f, this, args, !fn.IsDerived(), newTarget)
	if !r.IsObject() {
		cx.ThrowTypeError("constructor did not return an object")
	}
	return r.RawObject()
}

// GetPrototypeFromConstructor implements GetPrototypeFromConstructor.
// A nil ctor selects defaultProto in the current realm.
func (cx *ExecutionContext) GetPrototypeFromConstructor(ctor *storage.Object, defaultProto storage.Intrinsic) *storage.Object {
	r := cx.realm
	if ctor != nil {
		if f := ctor.Fn(); f != nil && f.Info() != nil && f.Info().HasFixedPrototype() {
			return f.Info().Realm().Intrinsic(f.Info().Prototype())
		}
		if p := cx.GetV(storage.RawObjectValue(ctor), cx.Key(storage.KeyPrototype)); p.IsObject() {
			return p.RawObject()
		}
		r = cx.functionContext(ctor).realm
	}
	if storage.IntrinsicTemporalInstantPrototype <= defaultProto && defaultProto <= storage.IntrinsicIntlSegmenterPrototype {
		ns := r.context.Intrinsic(storage.IntrinsicTemporal)
		if defaultProto >= storage.IntrinsicIntlCollatorPrototype {
			ns = r.context.Intrinsic(storage.IntrinsicIntl)
		}
		if ns != nil {
			cx.InitLazyObject(ns)
		}
	}
	if proto := r.context.Intrinsic(defaultProto); proto != nil {
		return proto
	}
	panic("engine: uninitialized intrinsic prototype " + strconv.Itoa(int(defaultProto)))
}

// NewNative returns a function object of the native function f.
func (cx *ExecutionContext) NewNative(name wtf8.String, length int, f storage.Native) *storage.Object {
	return cx.NewNativeWithState(name, length, f, nil)
}

// NewNativeWithState returns a function object of the native function f whose internal slots are state.
// f finds them with [agent.ActiveNativeState].
func (cx *ExecutionContext) NewNativeWithState(name wtf8.String, length int, f storage.Native, state any) *storage.Object {
	return cx.realmPart.NewNativeWithState(name, length, f, state)
}

// shortcutFrame states how a shortcut accounts for the frame that calls of its function show.
type shortcutFrame uint8

const (
	// frameUndeclared is not a valid statement.
	frameUndeclared shortcutFrame = iota

	// FrameUnobservable says that nothing that the shortcut does can observe the frame: it
	// neither throws nor runs JavaScript or host code, and declines where the function may.
	FrameUnobservable

	// frameRecorded says that the selected method records its frame around what can observe it.
	frameRecorded
)

// shortcutPace states how a shortcut accounts for the interruptions that its function takes.
type shortcutPace uint8

const (
	// paceUndeclared is not a valid statement.
	paceUndeclared shortcutPace = iota

	// PaceShort says that the function takes no interruption where the shortcut does not
	// decline: it does a bounded number of operations on its operands.
	PaceShort

	// PacePolled says that the shortcut can run for a time that depends on the script, and
	// checks for an interruption as often as the function.
	PacePolled
)

// ShortcutContract states what the forms of a native function that its callers use instead of
// calling it preserve of the call. The function shows a frame.
type ShortcutContract struct {
	Frame shortcutFrame
	Pace  shortcutPace
}

// numberKernel1 and numberKernel2 compute a function of one or two numbers. They neither throw
// nor run code.
type (
	numberKernel1 func(x float64) float64
	numberKernel2 func(x, y float64) float64
)

const (
	extremumNone storage.Extremum = iota
	ExtremumMin
	ExtremumMax
)

// SetExtremum says that the native function f is Math.min or Math.max, as e names. The contract of
// its number kernels holds for what the interpreter computes.
func (ag *agent) SetExtremum(f *storage.Object, e storage.Extremum) {
	f.Fn().SetExtremum(e)
}

// SetFrameless makes calls of the native function f show no frame: stack traces leave them out,
// and the caller of a function that f calls is the one that called f.
func (ag *agent) SetFrameless(f *storage.Object) {
	f.Fn().SetFrameless()
}

// methodKernel0, methodKernel1 and methodKernel2 compute a function for its this value and no,
// one or two arguments. They neither throw nor run code, and report false when the function has
// to be called instead.
type (
	methodKernel0 func(q quiet.Context, this storage.Value) (storage.Value, bool)
	methodKernel1 func(q quiet.Context, this, x storage.Value) (storage.Value, bool)
	methodKernel2 func(q quiet.Context, this, x, y storage.Value) (storage.Value, bool)
)

// NewNativeConstructor returns a function object of the native function f that can be called with new.
// f learns the constructor it is constructing for from [agent.GetNewTarget].
func (cx *ExecutionContext) NewNativeConstructor(name wtf8.String, length int, f storage.Native) *storage.Object {
	return cx.NewNativeConstructorWithState(name, length, f, nil)
}

// NewNativeConstructorWithState returns a constructor function object of the native function f
// whose internal slots are state.
func (cx *ExecutionContext) NewNativeConstructorWithState(name wtf8.String, length int, f storage.Native, state any) *storage.Object {
	o := cx.NewNativeWithState(name, length, f, state)
	o.Fn().SetConstructor(true)
	return o
}

// NewNativeConstructorWithProto returns a constructor function object of the native function f
// whose prototype is proto.
func (cx *ExecutionContext) NewNativeConstructorWithProto(proto *storage.Object, name wtf8.String, length int, f storage.Native) *storage.Object {
	return cx.NewNativeConstructorWithProtoAndState(proto, name, length, f, nil)
}

// NewNativeConstructorWithProtoAndState returns a constructor function object of the native
// function f whose prototype is proto and whose internal slots are state.
func (cx *ExecutionContext) NewNativeConstructorWithProtoAndState(proto *storage.Object, name wtf8.String, length int, f storage.Native, state any) *storage.Object {
	o := cx.realmPart.NewNativeWithProtoAndState(proto, name, length, f, state)
	o.Fn().SetConstructor(true)
	return o
}

// DefineConstructorPrototype defines the property prototype of the constructor c, which
// NewNativeConstructor returned in the current realm, as the intrinsic id, which the property
// then holds for good.
func (cx *ExecutionContext) DefineConstructorPrototype(c *storage.Object, id storage.Intrinsic) {
	cx.Define(c, cx.Key(storage.KeyPrototype), storage.RawObjectValue(cx.Intrinsic(id)), 0)
	c.Fn().SetFixedPrototype(id)
}

// GetNewTarget implements GetNewTarget for the running native function: it returns the
// constructor the function is being constructed for, or nil when it was called.
func (ag *agent) GetNewTarget() *storage.Object {
	if n := len(ag.natives); n > 0 {
		return ag.natives[n-1].newTarget
	}
	return nil
}

// activeNative returns the active function object of the running native code, which is a native
// function or a proxy. It is another one while that code calls functions.
func (ag *agent) activeNative() *storage.Object {
	return ag.natives[len(ag.natives)-1].f
}

// ActiveNativeState returns the internal slots of the active native function.
func (ag *agent) ActiveNativeState() any {
	return ag.activeNative().ExtState()
}

// findScope returns the innermost of the depth innermost dynamic scopes of the running
// function cl that has the variable key, or nil.
func (cx *ExecutionContext) findScope(cl *storage.Object, key *storage.Object, depth int) *storage.Object {
	k := storage.NamedKey(key)
	for _, scopes := range [...][]*storage.Object{cx.frames[len(cx.frames)-1].scopes, cl.Fn().CapturedScopes()} {
		for _, o := range slices.Backward(scopes) {
			if depth == 0 {
				return nil
			}
			depth--
			if !cx.HasProperty(o, k) {
				continue
			}
			if o.Class() == storage.ClassEvalScope {
				return o
			}
			if u := cx.getProp(o, storage.NamedKey(cx.WellKnownSymbol(storage.SymbolUnscopables)), storage.RawObjectValue(o)); u.IsObject() {
				if storage.ToBoolean(cx.getProp(u.RawObject(), k, u)) {
					continue
				}
			}
			return o
		}
	}
	return nil
}

// openScopes returns a copy of the dynamic scopes that are open in the running function cl,
// innermost last, or nil when none are.
func (ag *agent) openScopes(cl *storage.Object) *[]*storage.Object {
	scopes := slices.Concat(cl.Fn().CapturedScopes(), ag.frames[len(ag.frames)-1].scopes)
	if len(scopes) == 0 {
		return nil
	}
	return &scopes
}

// getScoped implements GetBindingValue of the object environment record of the dynamic scope o.
func (cx *ExecutionContext) getScoped(o *storage.Object, key *storage.Object, strict bool) storage.Value {
	k := storage.NamedKey(key)
	if !cx.HasProperty(o, k) {
		if strict {
			cx.ThrowReferenceError(wtf8.DisplayUTF8(key.RawString()) + " is not defined")
		}
		return storage.Undefined
	}
	return cx.getProp(o, k, storage.RawObjectValue(o))
}

// setScoped writes to a dynamic scope or performs PutValue on an unresolvable reference.
func (cx *ExecutionContext) setScoped(o *storage.Object, key *storage.Object, val storage.Value, strict bool) {
	k := storage.NamedKey(key)
	if o == storage.Null.RawObject() {
		if strict {
			cx.ThrowReferenceError(wtf8.DisplayUTF8(key.RawString()) + " is not defined")
		}
		r := cx.realm
		cx.setProp(r.Global(), k, val, storage.RawObjectValue(r.GlobalThis()))
		return
	}
	if !cx.HasProperty(o, k) && strict {
		cx.ThrowReferenceError(wtf8.DisplayUTF8(key.RawString()) + " is not defined")
	}
	if !cx.setProp(o, k, val, storage.RawObjectValue(o)) && strict {
		cx.throwReadOnly(storage.RawObjectValue(o), k)
	}
}

// deleteName deletes the global variable key.
func (cx *ExecutionContext) deleteName(key *storage.Object) bool {
	r := cx.realm
	if _, ok := r.GlobalLex().Shape().Lookup(key); ok {
		return false
	}
	g := r.Global()
	if p, ok := g.Shape().Lookup(key); ok {
		if !cx.deleteOwnSlot(g, key, p) {
			return false
		}
		cx.realmPart.ClearCanonicalGlobal(key)
		return true
	}
	if spec, id, pending := cx.realmPart.PendingBuiltinGlobal(key); pending {
		if spec.Flags&storage.FlagConfigurable == 0 {
			return false
		}
		cx.realmPart.ClearCanonicalGlobalID(id)
		return true
	}
	// An inherited HasBinding check can create a lexical binding or an own global property.
	k := storage.NamedKey(key)
	if !cx.Quiet().Delegates(g) || !cx.HasProperty(g, k) {
		return true
	}
	if _, ok := r.GlobalLex().Shape().Lookup(key); ok {
		return false
	}
	return cx.DeleteProp(g, k)
}

// BoundFunctionCreate implements BoundFunctionCreate. It copies args.
func (cx *ExecutionContext) BoundFunctionCreate(target *storage.Object, this storage.Value, args []storage.Value) *storage.Object {
	s := cx.ShapeForRealm(cx.ProtoOf(target), target.Shape().Realm())
	return storage.NewBoundFunction(s, target, this, args)
}
