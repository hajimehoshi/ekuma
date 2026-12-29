// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"weak"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// CreateShadowRealm creates a new realm initialized by install and returns a [RealmRef] for it.
func (cx *ExecutionContext) CreateShadowRealm(install func(*ExecutionContext)) RealmRef {
	return cx.createRealm(true, install).RealmRef()
}

// NewShadowRealmObject returns a ShadowRealm object with the prototype proto whose
// [[ShadowRealm]] is target.
func (cx *ExecutionContext) NewShadowRealmObject(proto *heap.Object, target RealmRef) *heap.Object {
	return heap.NewObjectWithState(heap.RealmShapeFor(cx.realmPart, proto), heap.ClassShadowRealm, target.cx.realm)
}

// NewWrappedFunction returns a ShadowRealm wrapped function in cx's realm that calls f with
// target as its internal state.
func (cx *ExecutionContext) NewWrappedFunction(f heap.Native, target *heap.Object) *heap.Object {
	fn := heap.RealmNewNativeWithState(cx.realmPart, "", 0, f, target)
	heap.ObjectFn(fn).SetCrossRealm()
	return fn
}

// ValidateShadowRealmObject implements ValidateShadowRealmObject, and returns a [RealmRef]
// for its shadow realm.
func (cx *ExecutionContext) ValidateShadowRealmObject(o heap.Value) RealmRef {
	if !o.IsObject() || heap.ObjectClass(heap.ValueRawObject(o)) != heap.ClassShadowRealm {
		cx.ThrowTypeError("the receiver is not a ShadowRealm")
	}
	return RealmRef{cx: &heap.ObjectExtState(heap.ValueRawObject(o)).(*realm).context}
}

// crossesShadowRealm reports whether a and b are distinct realms and at least one is a ShadowRealm.
func crossesShadowRealm(a, b *realm) bool {
	return (a.isShadow || b.isShadow) && a != b
}

// CrossesShadowRealmBoundary reports whether v is an object whose creation realm differs from
// cx's realm when either realm is a ShadowRealm.
func (cx *ExecutionContext) CrossesShadowRealmBoundary(v heap.Value) bool {
	return cx.crossesShadowRealmBoundary(cx.realm, v)
}

func (cx *ExecutionContext) crossesShadowRealmBoundary(dst *realm, v heap.Value) bool {
	if !v.IsObject() {
		return false
	}
	rp := heap.ObjectCreationRealm(heap.ValueRawObject(v))
	if rp == nil {
		return dst.isShadow
	}
	return crossesShadowRealm(dst, cx.contextOf(rp).realm)
}

// EvalInRealm evaluates the string text in the target realm as an indirect eval there would, as code
// without a ScriptOrModule. It throws a SyntaxError of the current realm when text is not a valid
// script. It reports false when the evaluation throws, and the result is the exception then.
func (cx *ExecutionContext) EvalInRealm(target RealmRef, text heap.Value) (heap.Value, bool) {
	src := text.String()
	cacheable := len(src) <= maxEvalCacheSource
	var k codeCacheKey
	var p *heap.FuncProto
	if cacheable {
		k = codeCacheKey{
			kind:   codeCacheIndirectEval,
			realm:  weak.Make(target.cx.realm),
			script: weak.Make(target.cx.realm.referrer),
			body:   src,
		}
		target.Enter(func(tcx *ExecutionContext) {
			p = tcx.getCodeCache(k, tcx.realm.referrer)
		})
	}
	var bc *bytecode.Func
	if p == nil {
		// Compile in the caller's realm so any SyntaxError is created there.
		bc, k.body = cx.compileEval(nil, 0, src)
	}
	var result, e heap.Value
	var ok bool
	target.Enter(func(tcx *ExecutionContext) {
		if p == nil {
			p = tcx.linkDynamicCode(k, bc, tcx.realm.referrer, cacheable)
		}
		f := tcx.newScriptFunction(p)
		e, ok = tcx.Completion(func() {
			result = tcx.Call(f, heap.RawObjectValue(heap.RealmGlobalThis(&tcx.realm.realmPart)))
		})
	})
	if !ok {
		return e, false
	}
	return result, true
}

// ImportInRealm loads specifier with r as the referrer and returns a promise of that realm for
// the module namespace.
func (r RealmRef) ImportInRealm(specifier wtf8.String) *heap.Object {
	var p *heap.Object
	r.Enter(func(cx *ExecutionContext) {
		c := cx.newIntrinsicCapability()
		p = c.promise
		m, e, ok := cx.loadImportedModule(cx.realm.referrer, ModuleRequest{
			Specifier: specifier,
		})
		if !ok {
			cx.RejectCapability(c, e)
			return
		}
		cx.continueDynamicImport(c, m, bytecode.PhaseEvaluation, true)
	})
	return p
}
