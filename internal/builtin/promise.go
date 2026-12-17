// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin

import (
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	rtvalue "github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// invoke implements Invoke for the property key of v.
func invoke(cx *engine.ExecutionContext, v rtvalue.Value, key *rtvalue.Object, args ...rtvalue.Value) rtvalue.Value {
	return cx.CallValue(cx.GetV(v, key), v, args...)
}

// getPromiseResolve implements GetPromiseResolve.
func getPromiseResolve(cx *engine.ExecutionContext, c rtvalue.Value) rtvalue.Value {
	r := cx.GetV(c, cx.Intern("resolve"))
	if !r.IsCallable() {
		cx.ThrowTypeError("the resolve method of the promise constructor is not a function")
	}
	return r
}

// promiseCombinator implements the steps that Promise.all, Promise.allSettled, Promise.any
// and Promise.race share. perform is called for every value of the iterable with the result
// of the resolve method of c, as their Perform operations do, and done when the iterator is
// exhausted. The iterator is closed when the call of the resolve method or perform throws.
func promiseCombinator(cx *engine.ExecutionContext, c, iterable rtvalue.Value, perform func(c *engine.PromiseCapability, next rtvalue.Value), done func(c *engine.PromiseCapability)) rtvalue.Value {
	pc := cx.NewPromiseCapability(c)
	var resolve rtvalue.Value
	if !cx.IfAbruptRejectPromise(pc, func() {
		resolve = getPromiseResolve(cx, c)
	}) {
		return pc.Promise()
	}
	var it, next rtvalue.Value
	if !cx.IfAbruptRejectPromise(pc, func() {
		it, next = cx.GetIterator(iterable)
	}) {
		return pc.Promise()
	}
	cx.IfAbruptRejectPromise(pc, func() {
		for {
			v, ok := cx.IteratorStepValue(it, next)
			if !ok {
				done(pc)
				return
			}
			cx.IfAbruptCloseIterator(it, func() {
				perform(pc, cx.CallValue(resolve, c, v))
			})
		}
	})
	return pc.Promise()
}

// promiseElements collects promise combinator results in input order.
type promiseElements struct {
	values    []rtvalue.Value
	remaining int
	settled   bool
}

func newPromiseElements() promiseElements {
	// The iteration itself counts as pending until it is exhausted.
	return promiseElements{
		remaining: 1,
	}
}

func (e *promiseElements) reserve(cx *engine.ExecutionContext) int {
	if e.settled {
		return -1
	}
	index := len(e.values)
	e.values = cx.AppendListValue(e.values, rtvalue.Undefined)
	e.remaining++
	return index
}

// discard clears collected values once the combinator has settled early.
func (e *promiseElements) discard() {
	e.settled = true
	e.values = nil
}

// complete counts one pending contribution as done and reports whether it was the last.
func (e *promiseElements) complete() bool {
	e.remaining--
	return e.remaining == 0
}

// take transfers the collected values to the caller.
func (e *promiseElements) take() []rtvalue.Value {
	vals := e.values
	// Element callbacks can stay reachable after settlement.
	e.values = nil
	return vals
}

// aggregateError returns the AggregateError of the collected values.
func (e *promiseElements) aggregateError(cx *engine.ExecutionContext) rtvalue.Value {
	err := cx.NewError(engine.ErrorKindAggregate, "all promises were rejected")
	cx.Define(err.Object(), cx.Key(rtvalue.KeyErrors), rtvalue.ObjectValue(cx.NewArray(e.take())), rtvalue.FlagsHidden)
	return err
}

// promiseElement is the state of the functions that settle an element of a promise combinator.
type promiseElement struct {
	alreadyCalled bool
	index         int
	elements      *promiseElements
	capability    *engine.PromiseCapability
}

// resolveWith completes the element with v, and resolves the capability with the array of the
// collected values when it was the last, returning the result of that call or undefined.
func (el *promiseElement) resolveWith(cx *engine.ExecutionContext, e *promiseElements, pc *engine.PromiseCapability, v rtvalue.Value) rtvalue.Value {
	if e.settled {
		return rtvalue.Undefined
	}
	e.values[el.index] = v
	if e.complete() {
		return cx.CallCapabilityResolve(pc, rtvalue.ObjectValue(cx.NewArray(e.take())))
	}
	return rtvalue.Undefined
}

// promiseAllResolveElement is the code of the Promise.all resolve element functions. Their state
// is a *promiseElement.
func promiseAllResolveElement(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	el := cx.ActiveNativeState().(*promiseElement)
	if el.alreadyCalled {
		return rtvalue.Undefined
	}
	el.alreadyCalled = true
	e, pc := el.elements, el.capability
	el.elements = nil
	el.capability = nil
	return el.resolveWith(cx, e, pc, arg(args, 0))
}

// promiseAllSettledResolveElement is the code of the Promise.allSettled resolve element functions.
// Their state is a *promiseElement, which the reject element function shares.
func promiseAllSettledResolveElement(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	el := cx.ActiveNativeState().(*promiseElement)
	if el.alreadyCalled {
		return rtvalue.Undefined
	}
	el.alreadyCalled = true
	e, pc := el.elements, el.capability
	el.elements = nil
	el.capability = nil
	return el.resolveWith(cx, e, pc, fulfilledResult(cx, arg(args, 0)))
}

// promiseAllSettledRejectElement is the code of the Promise.allSettled reject element functions.
// Their state is a *promiseElement, which the resolve element function shares.
func promiseAllSettledRejectElement(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	el := cx.ActiveNativeState().(*promiseElement)
	if el.alreadyCalled {
		return rtvalue.Undefined
	}
	el.alreadyCalled = true
	e, pc := el.elements, el.capability
	el.elements = nil
	el.capability = nil
	return el.resolveWith(cx, e, pc, rejectedResult(cx, arg(args, 0)))
}

// promiseAnyRejectElement is the code of the Promise.any reject element functions. Their state is
// a *promiseElement.
func promiseAnyRejectElement(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	el := cx.ActiveNativeState().(*promiseElement)
	if el.alreadyCalled {
		return rtvalue.Undefined
	}
	el.alreadyCalled = true
	e, pc := el.elements, el.capability
	el.elements = nil
	el.capability = nil
	if e.settled {
		return rtvalue.Undefined
	}
	e.values[el.index] = arg(args, 0)
	if e.complete() {
		return cx.RejectCapability(pc, e.aggregateError(cx))
	}
	return rtvalue.Undefined
}

// fulfilledResult returns the object that describes an element fulfilled with v.
func fulfilledResult(cx *engine.ExecutionContext, v rtvalue.Value) rtvalue.Value {
	return settledResult(cx, "fulfilled", cx.Key(rtvalue.KeyValue), v)
}

// rejectedResult returns the object that describes an element rejected with v.
func rejectedResult(cx *engine.ExecutionContext, v rtvalue.Value) rtvalue.Value {
	return settledResult(cx, "rejected", cx.Key(rtvalue.KeyReason), v)
}

// settledResult returns the object that describes a settled element, with v under key.
func settledResult(cx *engine.ExecutionContext, status wtf8.String, key *rtvalue.Object, v rtvalue.Value) rtvalue.Value {
	return rtvalue.ObjectValue(cx.NewObjectFromProperties(
		[]rtvalue.PropKey{rtvalue.NamedKey(cx.Key(rtvalue.KeyStatus)), rtvalue.NamedKey(key)},
		[]rtvalue.Value{cx.NewString(status), v},
	))
}

// keyedPromiseElements pairs each reserved slot with its property key.
type keyedPromiseElements struct {
	promiseElements
	keys []rtvalue.PropKey
}

// discard clears collected keys and values once the combinator has settled early.
func (e *keyedPromiseElements) discard() {
	e.promiseElements.discard()
	e.keys = nil
}

// resolveIfDone resolves pc with the result object when no element is left unsettled,
// returning the result of that call or undefined.
func (e *keyedPromiseElements) resolveIfDone(cx *engine.ExecutionContext, pc *engine.PromiseCapability) rtvalue.Value {
	if e.complete() && !e.settled {
		keys, vals := e.keys, e.take()
		e.keys = nil
		return cx.CallCapabilityResolve(pc, rtvalue.ObjectValue(createKeyedPromiseCombinatorResultObject(cx, keys, vals)))
	}
	return rtvalue.Undefined
}

// keyedPromiseElement is the state of the functions that settle an element of a keyed promise
// combinator.
type keyedPromiseElement struct {
	alreadyCalled bool
	index         int
	elements      *keyedPromiseElements
	capability    *engine.PromiseCapability
}

// resolveWith completes the element with v, and resolves the capability when it was the last,
// returning the result of that call or undefined.
func (el *keyedPromiseElement) resolveWith(cx *engine.ExecutionContext, e *keyedPromiseElements, pc *engine.PromiseCapability, v rtvalue.Value) rtvalue.Value {
	if e.settled {
		return rtvalue.Undefined
	}
	e.values[el.index] = v
	return e.resolveIfDone(cx, pc)
}

// promiseAllKeyedResolveElement is the code of the Promise.allKeyed resolve element functions.
// Their state is a *keyedPromiseElement.
func promiseAllKeyedResolveElement(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	el := cx.ActiveNativeState().(*keyedPromiseElement)
	if el.alreadyCalled {
		return rtvalue.Undefined
	}
	el.alreadyCalled = true
	e, pc := el.elements, el.capability
	el.elements = nil
	el.capability = nil
	return el.resolveWith(cx, e, pc, arg(args, 0))
}

// promiseAllSettledKeyedResolveElement is the code of the Promise.allSettledKeyed resolve element
// functions. Their state is a *keyedPromiseElement, which the reject element function shares.
func promiseAllSettledKeyedResolveElement(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	el := cx.ActiveNativeState().(*keyedPromiseElement)
	if el.alreadyCalled {
		return rtvalue.Undefined
	}
	el.alreadyCalled = true
	e, pc := el.elements, el.capability
	el.elements = nil
	el.capability = nil
	return el.resolveWith(cx, e, pc, fulfilledResult(cx, arg(args, 0)))
}

// promiseAllSettledKeyedRejectElement is the code of the Promise.allSettledKeyed reject element
// functions. Their state is a *keyedPromiseElement, which the resolve element function shares.
func promiseAllSettledKeyedRejectElement(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	el := cx.ActiveNativeState().(*keyedPromiseElement)
	if el.alreadyCalled {
		return rtvalue.Undefined
	}
	el.alreadyCalled = true
	e, pc := el.elements, el.capability
	el.elements = nil
	el.capability = nil
	return el.resolveWith(cx, e, pc, rejectedResult(cx, arg(args, 0)))
}

// createKeyedPromiseCombinatorResultObject implements CreateKeyedPromiseCombinatorResultObject.
func createKeyedPromiseCombinatorResultObject(cx *engine.ExecutionContext, keys []rtvalue.PropKey, values []rtvalue.Value) *rtvalue.Object {
	o := cx.NewObject(nil)
	for i, k := range keys {
		cx.PollStep()
		cx.CreateDataPropertyOrThrow(o, k, values[i])
	}
	return o
}

// promiseKeyedCombinator implements Promise.allKeyed, or Promise.allSettledKeyed when
// settled is true.
func promiseKeyedCombinator(cx *engine.ExecutionContext, c, promises rtvalue.Value, settled bool, name string) rtvalue.Value {
	pc := cx.NewPromiseCapability(c)
	var resolve rtvalue.Value
	if !cx.IfAbruptRejectPromise(pc, func() {
		resolve = getPromiseResolve(cx, c)
	}) {
		return pc.Promise()
	}
	if !promises.IsObject() {
		cx.RejectCapability(pc, cx.NewError(engine.ErrorKindType, name+" called on non-object"))
		return pc.Promise()
	}
	cx.IfAbruptRejectPromise(pc, func() {
		performPromiseAllKeyed(cx, settled, promises.Object(), c, pc, resolve)
	})
	return pc.Promise()
}

var (
	nativePromiseAllSettledKeyedResolveElement = engine.RegisterNative(promiseAllSettledKeyedResolveElement)
	nativePromiseAllSettledKeyedRejectElement  = engine.RegisterNative(promiseAllSettledKeyedRejectElement)
	nativePromiseAllKeyedResolveElement        = engine.RegisterNative(promiseAllKeyedResolveElement)
)

// performPromiseAllKeyed implements PerformPromiseAllKeyed. settled selects the all-settled variant.
func performPromiseAllKeyed(cx *engine.ExecutionContext, settled bool, promises *rtvalue.Object, c rtvalue.Value, pc *engine.PromiseCapability, resolve rtvalue.Value) {
	e := &keyedPromiseElements{
		promiseElements: newPromiseElements(),
	}
	pc.SetOnSettle(e.discard)
	for _, k := range cx.OwnKeys(promises) {
		cx.PollStep()
		d, ok := cx.GetOwnProperty(promises, k)
		if !ok || !d.Enumerable() {
			continue
		}
		v := cx.Get(promises, k)
		i := e.reserve(cx)
		if !e.settled {
			e.keys = append(e.keys, k)
		}
		next := cx.CallValue(resolve, c, v)
		el := &keyedPromiseElement{
			index:      i,
			elements:   e,
			capability: pc,
		}
		var onFulfilled, onRejected rtvalue.Value
		if settled {
			onFulfilled = rtvalue.ObjectValue(cx.NewNativeWithState("", 1, nativePromiseAllSettledKeyedResolveElement, el))
			onRejected = rtvalue.ObjectValue(cx.NewNativeWithState("", 1, nativePromiseAllSettledKeyedRejectElement, el))
		} else {
			onFulfilled = rtvalue.ObjectValue(cx.NewNativeWithState("", 1, nativePromiseAllKeyedResolveElement, el))
			onRejected = cx.CapabilityReject(pc)
		}
		invoke(cx, next, cx.Key(rtvalue.KeyThen), onFulfilled, onRejected)
	}
	e.resolveIfDone(cx, pc)
}

// promiseFinally is the state of the then finally and catch finally functions.
type promiseFinally struct {
	onFinally   *rtvalue.Object
	constructor *rtvalue.Object
}

var nativePromiseValueThunk = engine.RegisterNative(promiseValueThunk)

// promiseThenFinally is the code of the then finally functions. Their state is a *promiseFinally.
func promiseThenFinally(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	f := cx.ActiveNativeState().(*promiseFinally)
	value := arg(args, 0)
	result := cx.Call(f.onFinally, rtvalue.Undefined)
	p := cx.PromiseResolve(f.constructor, result)
	valueThunk := cx.NewNativeWithState("", 0, nativePromiseValueThunk, value)
	return invoke(cx, p, cx.Key(rtvalue.KeyThen), rtvalue.ObjectValue(valueThunk))
}

var nativePromiseThrower = engine.RegisterNative(promiseThrower)

// promiseCatchFinally is the code of the catch finally functions. Their state is a *promiseFinally.
func promiseCatchFinally(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	f := cx.ActiveNativeState().(*promiseFinally)
	reason := arg(args, 0)
	result := cx.Call(f.onFinally, rtvalue.Undefined)
	p := cx.PromiseResolve(f.constructor, result)
	thrower := cx.NewNativeWithState("", 0, nativePromiseThrower, reason)
	return invoke(cx, p, cx.Key(rtvalue.KeyThen), rtvalue.ObjectValue(thrower))
}

// promiseValueThunk is the code of the functions that return the value of a then finally function.
// Their state is the value, a [rtvalue.Value].
func promiseValueThunk(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	return cx.ActiveNativeState().(rtvalue.Value)
}

// promiseThrower is the code of the functions that throw the reason of a catch finally function.
// Their state is the reason, a [rtvalue.Value].
func promiseThrower(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	cx.Throw(cx.ActiveNativeState().(rtvalue.Value))
	return rtvalue.Undefined
}

var (
	nativePromiseConstructor     = engine.RegisterNative(promiseConstructor)
	nativePromiseAll             = engine.RegisterNative(promiseAll)
	nativePromiseAllSettled      = engine.RegisterNative(promiseAllSettled)
	nativePromiseAllKeyed        = engine.RegisterNative(promiseAllKeyed)
	nativePromiseAllSettledKeyed = engine.RegisterNative(promiseAllSettledKeyed)
	nativePromiseAny             = engine.RegisterNative(promiseAny)
	nativePromiseRace            = engine.RegisterNative(promiseRace)
	nativePromiseReject          = engine.RegisterNative(promiseReject)
	nativePromiseResolve         = engine.RegisterNative(promiseResolve)
	nativePromiseTry             = engine.RegisterNative(promiseTry)
	nativePromiseWithResolvers   = engine.RegisterNative(promiseWithResolvers)
	nativePromiseCatch           = engine.RegisterNative(promiseCatch)
	nativePromiseFinallyMethod   = engine.RegisterNative(promiseFinallyMethod)
	nativePromiseThen            = engine.RegisterNative(promiseThen)
)

func initPromise(cx *engine.ExecutionContext) {
	proto := cx.NewObject(cx.Intrinsic(rtvalue.IntrinsicObjectPrototype))
	cx.SetIntrinsic(rtvalue.IntrinsicPromisePrototype, proto)
	ctor := lazyConstructor(cx, "Promise", 1, rtvalue.IntrinsicPromisePrototype, nativePromiseConstructor)
	cx.SetIntrinsic(rtvalue.IntrinsicPromise, ctor)
	speciesGetter(cx, ctor)

	method(cx, ctor, "all", 1, nativePromiseAll)
	method(cx, ctor, "allSettled", 1, nativePromiseAllSettled)
	method(cx, ctor, "allKeyed", 1, nativePromiseAllKeyed)
	method(cx, ctor, "allSettledKeyed", 1, nativePromiseAllSettledKeyed)
	method(cx, ctor, "any", 1, nativePromiseAny)
	method(cx, ctor, "race", 1, nativePromiseRace)
	method(cx, ctor, "reject", 1, nativePromiseReject)
	method(cx, ctor, "resolve", 1, nativePromiseResolve)
	method(cx, ctor, "try", 1, nativePromiseTry)
	method(cx, ctor, "withResolvers", 0, nativePromiseWithResolvers)

	method(cx, proto, "catch", 1, nativePromiseCatch)
	method(cx, proto, "finally", 1, nativePromiseFinallyMethod)
	method(cx, proto, "then", 2, nativePromiseThen)

	cx.Define(proto, cx.WellKnownSymbol(rtvalue.SymbolToStringTag), cx.SharedString("Promise"), rtvalue.FlagConfigurable)
}

func promiseConstructor(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	nt := cx.GetNewTarget()
	if nt == nil {
		cx.ThrowTypeError("Promise constructor cannot be invoked without 'new'")
	}
	executor := arg(args, 0)
	if !executor.IsCallable() {
		cx.ThrowTypeError("Promise resolver " + cx.DisplayString(executor) + " is not a function")
	}
	p := cx.NewPromiseObject(cx.GetPrototypeFromConstructor(nt, rtvalue.IntrinsicPromisePrototype))
	rf := cx.CreateResolvingFunctions(p)
	cx.IfAbruptRejectPromise(rf, func() {
		cx.Call(executor.Object(), rtvalue.Undefined, cx.CapabilityResolve(rf), cx.CapabilityReject(rf))
	})
	return rtvalue.ObjectValue(p)
}

var nativePromiseAllResolveElement = engine.RegisterNative(promiseAllResolveElement)

func promiseAll(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	e := newPromiseElements()
	var attached bool
	return promiseCombinator(cx, this, arg(args, 0), func(pc *engine.PromiseCapability, next rtvalue.Value) {
		if !attached {
			attached = true
			pc.SetOnSettle(e.discard)
		}
		el := &promiseElement{
			index:      e.reserve(cx),
			elements:   &e,
			capability: pc,
		}
		onFulfilled := cx.NewNativeWithState("", 1, nativePromiseAllResolveElement, el)
		invoke(cx, next, cx.Key(rtvalue.KeyThen), rtvalue.ObjectValue(onFulfilled), cx.CapabilityReject(pc))
	}, func(pc *engine.PromiseCapability) {
		if e.complete() && !e.settled {
			cx.CallCapabilityResolve(pc, rtvalue.ObjectValue(cx.NewArray(e.take())))
		}
	})
}

var (
	nativePromiseAllSettledResolveElement = engine.RegisterNative(promiseAllSettledResolveElement)
	nativePromiseAllSettledRejectElement  = engine.RegisterNative(promiseAllSettledRejectElement)
)

func promiseAllSettled(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	e := newPromiseElements()
	var attached bool
	return promiseCombinator(cx, this, arg(args, 0), func(pc *engine.PromiseCapability, next rtvalue.Value) {
		if !attached {
			attached = true
			pc.SetOnSettle(e.discard)
		}
		el := &promiseElement{
			index:      e.reserve(cx),
			elements:   &e,
			capability: pc,
		}
		onFulfilled := cx.NewNativeWithState("", 1, nativePromiseAllSettledResolveElement, el)
		onRejected := cx.NewNativeWithState("", 1, nativePromiseAllSettledRejectElement, el)
		invoke(cx, next, cx.Key(rtvalue.KeyThen), rtvalue.ObjectValue(onFulfilled), rtvalue.ObjectValue(onRejected))
	}, func(pc *engine.PromiseCapability) {
		if e.complete() && !e.settled {
			cx.CallCapabilityResolve(pc, rtvalue.ObjectValue(cx.NewArray(e.take())))
		}
	})
}

func promiseAllKeyed(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	return promiseKeyedCombinator(cx, this, arg(args, 0), false, "Promise.allKeyed")
}

func promiseAllSettledKeyed(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	return promiseKeyedCombinator(cx, this, arg(args, 0), true, "Promise.allSettledKeyed")
}

var nativePromiseAnyRejectElement = engine.RegisterNative(promiseAnyRejectElement)

func promiseAny(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	e := newPromiseElements()
	var attached bool
	return promiseCombinator(cx, this, arg(args, 0), func(pc *engine.PromiseCapability, next rtvalue.Value) {
		if !attached {
			attached = true
			pc.SetOnSettle(e.discard)
		}
		el := &promiseElement{
			index:      e.reserve(cx),
			elements:   &e,
			capability: pc,
		}
		onRejected := cx.NewNativeWithState("", 1, nativePromiseAnyRejectElement, el)
		invoke(cx, next, cx.Key(rtvalue.KeyThen), cx.CapabilityResolve(pc), rtvalue.ObjectValue(onRejected))
	}, func(pc *engine.PromiseCapability) {
		if e.complete() && !e.settled {
			cx.Throw(e.aggregateError(cx))
		}
	})
}

func promiseRace(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	return promiseCombinator(cx, this, arg(args, 0), func(pc *engine.PromiseCapability, next rtvalue.Value) {
		invoke(cx, next, cx.Key(rtvalue.KeyThen), cx.CapabilityResolve(pc), cx.CapabilityReject(pc))
	}, func(pc *engine.PromiseCapability) {})
}

func promiseReject(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	pc := cx.NewPromiseCapability(this)
	cx.RejectCapability(pc, arg(args, 0))
	return pc.Promise()
}

func promiseResolve(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	if !this.IsObject() {
		cx.ThrowTypeError("Promise.resolve called on non-object")
	}
	return cx.PromiseResolve(this.Object(), arg(args, 0))
}

func promiseTry(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	if !this.IsObject() {
		cx.ThrowTypeError("Promise.try called on non-object")
	}
	// Follow ECMA-262 #3883: invoke the callback before constructing a capability and
	// use PromiseResolve on normal completion to avoid wrapping an existing promise.
	// Engines that have not adopted #3883 yet (e.g. older V8/Node or QuickJS) allocate
	// the capability first.
	var status rtvalue.Value
	e, ok := cx.Completion(func() {
		status = cx.CallValue(arg(args, 0), rtvalue.Undefined, args[min(1, len(args)):]...)
	})
	if ok {
		return cx.PromiseResolve(this.Object(), status)
	}
	pc := cx.NewPromiseCapability(this)
	cx.RejectCapability(pc, e)
	return pc.Promise()
}

func promiseWithResolvers(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	pc := cx.NewPromiseCapability(this)
	o := cx.NewObjectFromProperties(
		[]rtvalue.PropKey{
			rtvalue.NamedKey(cx.Intern("promise")),
			rtvalue.NamedKey(cx.Intern("resolve")),
			rtvalue.NamedKey(cx.Intern("reject")),
		},
		[]rtvalue.Value{pc.Promise(), cx.CapabilityResolve(pc), cx.CapabilityReject(pc)},
	)
	return rtvalue.ObjectValue(o)
}

func promiseCatch(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	return invoke(cx, this, cx.Key(rtvalue.KeyThen), rtvalue.Undefined, arg(args, 0))
}

var (
	nativePromiseThenFinally  = engine.RegisterNative(promiseThenFinally)
	nativePromiseCatchFinally = engine.RegisterNative(promiseCatchFinally)
)

func promiseFinallyMethod(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	if !this.IsObject() {
		cx.ThrowTypeError("Promise.prototype.finally called on non-object")
	}
	c := speciesConstructor(cx, this.Object(), cx.Intrinsic(rtvalue.IntrinsicPromise))
	onFinally := arg(args, 0)
	thenFinally, catchFinally := onFinally, onFinally
	if onFinally.IsCallable() {
		f := &promiseFinally{
			onFinally:   onFinally.Object(),
			constructor: c,
		}
		thenFinally = rtvalue.ObjectValue(cx.NewNativeWithState("", 1, nativePromiseThenFinally, f))
		catchFinally = rtvalue.ObjectValue(cx.NewNativeWithState("", 1, nativePromiseCatchFinally, f))
	}
	return invoke(cx, this, cx.Key(rtvalue.KeyThen), thenFinally, catchFinally)
}

func promiseThen(cx *engine.ExecutionContext, this rtvalue.Value, args []rtvalue.Value) rtvalue.Value {
	if !engine.IsPromise(this) {
		cx.ThrowTypeError("Promise.prototype.then called on incompatible receiver " + cx.DisplayString(this))
	}
	c := speciesConstructor(cx, this.Object(), cx.Intrinsic(rtvalue.IntrinsicPromise))
	pc := cx.NewPromiseCapability(rtvalue.ObjectValue(c))
	return cx.PerformPromiseThen(this, arg(args, 0), arg(args, 1), pc)
}
