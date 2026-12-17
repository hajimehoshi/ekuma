// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// promiseState is a value of [[promiseState]].
type promiseState uint8

const (
	promisePending promiseState = iota
	PromiseFulfilled
	PromiseRejected
)

// promiseData holds the internal slots of a Promise object.
type promiseData struct {
	state     promiseState
	isHandled bool

	// result is the [[PromiseResult]].
	result storage.Value

	// reactions are the pairs of [[PromiseFulfillReactions]] and [[PromiseRejectReactions]]
	// that PerformPromiseThen appends together, in order.
	reactions []pendingReaction
}

type reactionKind uint8

const (
	// reactionHandlers calls onFulfilled or onRejected and settles the capability with the result.
	reactionHandlers reactionKind = iota

	// reactionAwait resumes the suspended async function or async generator gen with
	// the value, or throws the reason into it.
	reactionAwait

	// reactionAwaitReturn resumes the async generator gen with a return of the value,
	// or throws the reason into it.
	reactionAwaitReturn

	// reactionAsyncGeneratorReturn completes the request at the front of the queue of
	// the async generator gen, as AsyncGeneratorAwaitReturn does.
	reactionAsyncGeneratorReturn

	// reactionUnwrap resolves the capability with an iterator result of the value with done,
	// as AsyncFromSyncIteratorContinuation does. A rejection first closes iterator if present.
	reactionUnwrap

	// reactionNative calls native.
	reactionNative

	// reactionModule settles an async module evaluation after its body settles.
	reactionModule
)

// pendingReaction pairs the fulfill and reject reactions registered by PerformPromiseThen.
type pendingReaction struct {
	action                  reactionAction
	onFulfilled, onRejected *storage.Object
	env                     jobEnvelope
}

// reactionAction describes what the selected reaction does with its argument.
type reactionAction struct {
	kind reactionKind
	done bool

	// capability is the [[Capability]], or nil when it is undefined.
	capability *PromiseCapability

	// target holds the kind-specific target (*generator, *Module, awaitHandler, or *storage.Object).
	target any
}

// awaitHandler continues a built-in async function after an Await: v is the value of
// the awaited promise, or its rejection reason when rejected is set.
type awaitHandler func(cx *ExecutionContext, v storage.Value, rejected bool)

// promiseResolvingState holds the mutable state shared by an intrinsic promise's resolving
// functions. Clearing promise, realm, and onSettle on settlement avoids retaining them through
// a kept resolving function.
type promiseResolvingState struct {
	promise         *storage.Object
	realm           *storage.RealmPart
	onSettle        func()
	moreOnSettle    []func()
	alreadyResolved bool
}

func (s *promiseResolvingState) addOnSettle(f func()) {
	if s.onSettle == nil {
		s.onSettle = f
		return
	}
	s.moreOnSettle = append(s.moreOnSettle, f)
}

func (s *promiseResolvingState) claim() (*storage.Object, *storage.RealmPart, bool) {
	if s.alreadyResolved {
		return nil, nil, false
	}
	s.alreadyResolved = true
	p, realm, onSettle, more := s.promise, s.realm, s.onSettle, s.moreOnSettle
	s.promise = nil
	s.realm = nil
	s.onSettle = nil
	s.moreOnSettle = nil
	if onSettle != nil {
		onSettle()
		for i, f := range more {
			if realm != nil {
				realm.PollAtIndex(int64(i))
			}
			f()
		}
	}
	return p, realm, true
}

// PromiseCapability is a PromiseCapability Record.
type PromiseCapability struct {
	promise *storage.Object

	// resolve and reject are the [[Resolve]] and [[Reject]] functions. In a capability of
	// newIntrinsicCapability, they are nil until something asks for them.
	resolve, reject *storage.Object

	// state is the shared resolving state of an intrinsic capability once its resolving
	// functions are created.
	state *promiseResolvingState

	// onSettle and moreOnSettle run once when an intrinsic capability is first settled,
	// if registered before state is allocated.
	onSettle     func()
	moreOnSettle []func()

	// intrinsic is set when the agent created the promise and its resolving functions are
	// the ones of CreateResolvingFunctions, which then share alreadyResolved.
	intrinsic       bool
	alreadyResolved bool
}

func isIntrinsicNative(o *storage.Object, n storage.Native) bool {
	if o == nil {
		return false
	}
	fn := o.Fn()
	return fn != nil && fn.Info() != nil && fn.Info().Native().Index() == n.Index()
}

// SetOnSettle registers f to run once when c is first settled, if c uses intrinsic resolving
// functions belonging to its promise. If an intrinsic capability is already settled, f runs
// immediately.
func (c *PromiseCapability) SetOnSettle(f func()) {
	if c.intrinsic {
		if c.isAlreadyResolved() {
			f()
			return
		}
		if c.state != nil {
			c.state.addOnSettle(f)
			return
		}
		if c.onSettle == nil {
			c.onSettle = f
		} else {
			c.moreOnSettle = append(c.moreOnSettle, f)
		}
		return
	}
	if c.promise == nil || !isIntrinsicNative(c.resolve, nativePromiseResolveFunction) || !isIntrinsicNative(c.reject, nativePromiseRejectFunction) {
		return
	}
	s, ok := c.resolve.ExtState().(*promiseResolvingState)
	rs, rok := c.reject.ExtState().(*promiseResolvingState)
	if !ok || !rok || s != rs || s.alreadyResolved || s.promise != c.promise {
		return
	}
	s.addOnSettle(f)
}

func (c *PromiseCapability) isAlreadyResolved() bool {
	return c.alreadyResolved || (c.state != nil && c.state.alreadyResolved)
}

func (c *PromiseCapability) markResolved() (*storage.Object, *storage.RealmPart, bool) {
	if c.state != nil {
		p, realm, ok := c.state.claim()
		if ok {
			c.alreadyResolved = true
		}
		return p, realm, ok
	}
	if c.alreadyResolved {
		return nil, nil, false
	}
	c.alreadyResolved = true
	onSettle, more := c.onSettle, c.moreOnSettle
	c.onSettle = nil
	c.moreOnSettle = nil
	realm := c.promise.CreationRealm()
	if onSettle != nil {
		onSettle()
		for i, f := range more {
			if realm != nil {
				realm.PollAtIndex(int64(i))
			}
			f()
		}
	}
	return c.promise, realm, true
}

// Promise returns the [[Promise]] of c.
func (c *PromiseCapability) Promise() storage.Value {
	return storage.RawObjectValue(c.promise)
}

type jobKind uint8

const (
	jobReaction jobKind = iota
	jobThenable
	jobResolve
	jobCallback
)

// job is a pending microtask.
type job struct {
	kind jobKind

	// rejected is set for a rejection reaction.
	rejected bool

	env      jobEnvelope
	reaction reactionAction

	// argument is the settlement value, rejection reason or thenable.
	argument storage.Value

	// promise is the promise to resolve in a thenable or resolve job.
	promise *storage.Object

	// notifiedBlock and notifiedByteIndex record the wait target of a notified Atomics.waitAsync
	// resolve job so Discard can forward the notification if the job never runs.
	notifiedBlock     weak.Pointer[storage.SharedDataBlock]
	notifiedByteIndex int

	// callback is the selected reaction handler, the then method, or the callback of
	// [ExecutionContext.QueueMicrotask].
	callback *storage.Object
}

// IsPromise implements IsPromise.
func IsPromise(v storage.Value) bool {
	return v.IsObject() && v.RawObject().Class() == storage.ClassPromise
}

// PromiseStateOf returns the [[promiseState]] and the [[PromiseResult]] of the promise p.
func PromiseStateOf(p storage.Value) (promiseState, storage.Value) {
	d := promiseOf(p.RawObject())
	return d.state, d.result
}

func promiseOf(o *storage.Object) *promiseData {
	return o.ExtState().(*promiseData)
}

// NewPromiseObject returns a pending Promise object with the prototype proto.
func (cx *ExecutionContext) NewPromiseObject(proto *storage.Object) *storage.Object {
	return newPromiseObject(cx.ShapeFor(proto))
}

func newPromiseObject(s *storage.Shape) *storage.Object {
	w := &promiseObject{
		state: promiseData{
			result: storage.Undefined,
		},
	}
	return w.InitWithState(s, storage.ClassPromise, &w.state)
}

// promiseObject is a Promise object together with its state, so that creating one is a single
// allocation.
type promiseObject struct {
	propertyObject
	state promiseData
}

// NewIntrinsicPromiseCapability returns the capability of a new promise of %Promise%.
func (cx *ExecutionContext) NewIntrinsicPromiseCapability() *PromiseCapability {
	return cx.newIntrinsicCapability()
}

// newIntrinsicCapability returns the capability of a new promise of %Promise%,
// as NewPromiseCapability(%Promise%) does.
func (cx *ExecutionContext) newIntrinsicCapability() *PromiseCapability {
	proto := cx.Intrinsic(storage.IntrinsicPromisePrototype)
	return &PromiseCapability{
		promise:   newPromiseObject(cx.ShapeForRealm(proto, cx.realmPart)),
		intrinsic: true,
	}
}

// CreateResolvingFunctions implements CreateResolvingFunctions for the promise p.
// The result is a capability whose resolving functions are those functions.
func (cx *ExecutionContext) CreateResolvingFunctions(p *storage.Object) *PromiseCapability {
	c := &PromiseCapability{
		promise:   p,
		intrinsic: true,
	}
	cx.createResolvingFunctions(c)
	return c
}

func (cx *ExecutionContext) createResolvingFunctions(c *PromiseCapability) {
	s := &promiseResolvingState{
		alreadyResolved: c.alreadyResolved,
	}
	if !c.alreadyResolved {
		s.promise = c.promise
		s.realm = cx.realmPart
		s.onSettle = c.onSettle
		s.moreOnSettle = c.moreOnSettle
	}
	c.onSettle = nil
	c.moreOnSettle = nil
	c.state = s
	c.resolve = cx.NewNativeWithState("", 1, nativePromiseResolveFunction, s)
	c.reject = cx.NewNativeWithState("", 1, nativePromiseRejectFunction, s)
}

// promiseResolveFunction is the code of the promise resolve functions. Their state is a
// *promiseResolvingState.
func promiseResolveFunction(cx *ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := cx.ActiveNativeState().(*promiseResolvingState)
	if p, realm, ok := s.claim(); ok {
		cx.resolvePromise(realm, p, argAt(args, 0))
	}
	return storage.Undefined
}

// promiseRejectFunction is the code of the promise reject functions. Their state is a
// *promiseResolvingState.
func promiseRejectFunction(cx *ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := cx.ActiveNativeState().(*promiseResolvingState)
	if p, _, ok := s.claim(); ok {
		cx.rejectPromise(p, argAt(args, 0))
	}
	return storage.Undefined
}

func argAt(args []storage.Value, i int) storage.Value {
	if i < len(args) {
		return args[i]
	}
	return storage.Undefined
}

// NewPromiseCapability implements NewPromiseCapability.
func (cx *ExecutionContext) NewPromiseCapability(c storage.Value) *PromiseCapability {
	if !c.IsObject() || !cx.IsConstructor(c.RawObject()) {
		cx.ThrowTypeError(cx.DisplayString(c) + " is not a constructor")
	}
	if c.RawObject() == cx.Intrinsic(storage.IntrinsicPromise) {
		// Constructing %Promise% with an executor observes nothing that this does not.
		return cx.newIntrinsicCapability()
	}
	fs := &resolvingFunctions{
		resolve: storage.Undefined,
		reject:  storage.Undefined,
	}
	executor := cx.NewNativeWithState("", 2, nativeCapabilityExecutor, fs)
	p := cx.Construct(c.RawObject(), []storage.Value{storage.RawObjectValue(executor)}, c.RawObject())
	if !fs.resolve.IsCallable() {
		cx.ThrowTypeError("promise capability resolve function is not callable")
	}
	if !fs.reject.IsCallable() {
		cx.ThrowTypeError("promise capability reject function is not callable")
	}
	return &PromiseCapability{
		promise: p,
		resolve: fs.resolve.RawObject(),
		reject:  fs.reject.RawObject(),
	}
}

// resolvingFunctions is the Record that NewPromiseCapability collects the resolving functions in.
type resolvingFunctions struct {
	resolve, reject storage.Value
}

// capabilityExecutor is the code of the executors of NewPromiseCapability. Their state is a
// *resolvingFunctions.
func capabilityExecutor(cx *ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	fs := cx.ActiveNativeState().(*resolvingFunctions)
	if !fs.resolve.IsUndefined() {
		cx.ThrowTypeError("promise capability resolve function is already set")
	}
	if !fs.reject.IsUndefined() {
		cx.ThrowTypeError("promise capability reject function is already set")
	}
	fs.resolve, fs.reject = argAt(args, 0), argAt(args, 1)
	return storage.Undefined
}

// ensureResolvingFunctions materializes the deferred functions of an intrinsic capability.
func (ag *agent) ensureResolvingFunctions(c *PromiseCapability) {
	if c.resolve == nil {
		CreationContext(c.promise).createResolvingFunctions(c)
	}
}

// CapabilityResolve returns the [[Resolve]] function of c.
func (ag *agent) CapabilityResolve(c *PromiseCapability) storage.Value {
	ag.ensureResolvingFunctions(c)
	return storage.RawObjectValue(c.resolve)
}

// CapabilityReject returns the [[Reject]] function of c.
func (ag *agent) CapabilityReject(c *PromiseCapability) storage.Value {
	ag.ensureResolvingFunctions(c)
	return storage.RawObjectValue(c.reject)
}

// resolvingRealm returns the realm of an intrinsic capability's resolving functions.
func (c *PromiseCapability) resolvingRealm() *storage.RealmPart {
	if c.resolve != nil {
		// A thenable job creates its own resolving functions in the job's realm.
		return c.resolve.Fn().Info().Realm()
	}
	return c.promise.CreationRealm()
}

// canSettleDirectly reports whether the intrinsic resolving functions run in the current realm.
func (c *PromiseCapability) canSettleDirectly(cx *ExecutionContext) bool {
	return c.intrinsic && (!cx.trackJobRealms || c.resolvingRealm() == cx.realmPart)
}

// ResolveCapability calls the [[Resolve]] function of c with v and returns its result.
func (cx *ExecutionContext) ResolveCapability(c *PromiseCapability, v storage.Value) storage.Value {
	if c.canSettleDirectly(cx) {
		if p, realm, ok := c.markResolved(); ok {
			cx.resolvePromise(realm, p, v)
		}
		return storage.Undefined
	}
	return cx.Call(cx.CapabilityResolve(c).RawObject(), storage.Undefined, v)
}

func (c *PromiseCapability) hasOnSettle() bool {
	return c.onSettle != nil || (c.state != nil && c.state.onSettle != nil)
}

// CallCapabilityResolve calls the [[Resolve]] function of c with v and returns its result, as
// [ExecutionContext.ResolveCapability] does, and shows the frame of the function where the call
// can be observed.
func (cx *ExecutionContext) CallCapabilityResolve(c *PromiseCapability, v storage.Value) storage.Value {
	if !c.hasOnSettle() && cx.quietJobs().tryCallCapabilityResolve(c, v) {
		return storage.Undefined
	}
	return cx.Call(cx.CapabilityResolve(c).RawObject(), storage.Undefined, v)
}

func (q quietJobs) tryCallCapabilityResolve(c *PromiseCapability, v storage.Value) bool {
	if !c.canSettleDirectly(q.cx) {
		return false
	}
	if c.isAlreadyResolved() {
		return true
	}
	then, ok := q.cx.Quiet().ResolutionThen(c.promise, v)
	if !ok {
		return false
	}
	c.alreadyResolved = true
	if c.state != nil {
		c.state.alreadyResolved = true
		c.state.promise = nil
		c.state.realm = nil
	}
	q.cx.resolvePromiseWithThen(c.promise, v, then)
	return true
}

// RejectCapability calls the [[Reject]] function of c with v and returns its result.
func (cx *ExecutionContext) RejectCapability(c *PromiseCapability, v storage.Value) storage.Value {
	if c.canSettleDirectly(cx) {
		if p, _, ok := c.markResolved(); ok {
			cx.rejectPromise(p, v)
		}
		return storage.Undefined
	}
	return cx.Call(cx.CapabilityReject(c).RawObject(), storage.Undefined, v)
}

// IfAbruptRejectPromise implements IfAbruptRejectPromise for what f does: when f throws,
// it rejects c with the exception and reports false.
func (cx *ExecutionContext) IfAbruptRejectPromise(c *PromiseCapability, f func()) bool {
	if cx.protect(f) {
		return true
	}
	e := cx.thrown
	cx.thrown = storage.Undefined
	cx.RejectCapability(c, e)
	return false
}

// resolvePromise is what a promise resolve function does with resolution once it was not
// already resolved: the promise resolution procedure.
func (cx *ExecutionContext) resolvePromise(resolverRealm *storage.RealmPart, p *storage.Object, resolution storage.Value) {
	if resolution.RawObject() == p {
		cx.rejectPromise(p, executionContextOf(resolverRealm).NewError(ErrorKindType, "chaining cycle detected for promise"))
		return
	}
	if !resolution.IsObject() {
		cx.fulfillPromise(p, resolution)
		return
	}
	var then storage.Value
	if !cx.protect(func() {
		then = cx.GetV(resolution, cx.Key(storage.KeyThen))
	}) {
		e := cx.thrown
		cx.thrown = storage.Undefined
		cx.rejectPromise(p, e)
		return
	}
	cx.resolvePromiseWithThen(p, resolution, then)
}

// tryResolvePromise resolves p with v, or leaves p pending when resolution needs its caller's frame.
func (q quietJobs) tryResolvePromise(p *storage.Object, v storage.Value) bool {
	then, ok := q.cx.Quiet().ResolutionThen(p, v)
	if ok {
		q.cx.resolvePromiseWithThen(p, v, then)
	}
	return ok
}

// resolvePromiseWithThen is the part of resolvePromise after the read of then from resolution.
func (cx *ExecutionContext) resolvePromiseWithThen(p *storage.Object, resolution, then storage.Value) {
	if !then.IsCallable() {
		cx.fulfillPromise(p, resolution)
		return
	}
	cx.enqueueThenableJob(p, resolution, then)
}

// enqueueThenableJob enqueues NewPromiseResolveThenableJob with the current continuation data.
func (cx *ExecutionContext) enqueueThenableJob(p *storage.Object, thenable, then storage.Value) {
	cx.enqueuePromiseJob(job{
		kind:     jobThenable,
		env:      cx.promiseJobEnvelope(then.RawObject()),
		argument: thenable,
		promise:  p,
		callback: then.RawObject(),
	})
}

// fulfillPromise implements FulfillPromise.
func (cx *ExecutionContext) fulfillPromise(p *storage.Object, v storage.Value) {
	d := promiseOf(p)
	reactions := d.reactions
	d.reactions = nil
	d.result = v
	d.state = PromiseFulfilled
	cx.triggerPromiseReactions(reactions, v, false)
}

// rejectPromise implements RejectPromise.
func (cx *ExecutionContext) rejectPromise(p *storage.Object, reason storage.Value) {
	d := promiseOf(p)
	reactions := d.reactions
	d.reactions = nil
	d.result = reason
	d.state = PromiseRejected
	if !d.isHandled {
		cx.hostPromiseRejectionTracker(p, false)
	}
	cx.triggerPromiseReactions(reactions, reason, true)
}

// triggerPromiseReactions implements TriggerPromiseReactions.
func (cx *ExecutionContext) triggerPromiseReactions(reactions []pendingReaction, arg storage.Value, rejected bool) {
	for i := range reactions {
		cx.PollAt(int64(i))
		cx.enqueueReactionJob(&reactions[i], arg, rejected)
	}
}

// PerformPromiseThen implements PerformPromiseThen for the promise p. c is nil when
// the result capability is undefined, and the result is then undefined.
func (cx *ExecutionContext) PerformPromiseThen(p storage.Value, onFulfilled, onRejected storage.Value, c *PromiseCapability) storage.Value {
	r := pendingReaction{
		action: reactionAction{
			kind:       reactionHandlers,
			capability: c,
		},
		env: jobEnvelope{
			continuationData: cx.continuationData,
		},
	}
	if onFulfilled.IsCallable() {
		r.onFulfilled = onFulfilled.RawObject()
	}
	if onRejected.IsCallable() {
		r.onRejected = onRejected.RawObject()
	}
	cx.addReaction(p.RawObject(), &r)
	if c == nil {
		return storage.Undefined
	}
	return storage.RawObjectValue(c.promise)
}

// addReaction is the part of PerformPromiseThen after the reaction records are created.
func (cx *ExecutionContext) addReaction(p *storage.Object, r *pendingReaction) {
	d := promiseOf(p)
	switch d.state {
	case promisePending:
		d.reactions = append(d.reactions, *r)
	case PromiseFulfilled:
		cx.enqueueReactionJob(r, d.result, false)
	case PromiseRejected:
		if !d.isHandled {
			cx.hostPromiseRejectionTracker(p, true)
		}
		cx.enqueueReactionJob(r, d.result, true)
	}
	d.isHandled = true
}

func (cx *ExecutionContext) addNativeReaction(p *storage.Object, handler awaitHandler) {
	cx.addReaction(p, &pendingReaction{
		action: reactionAction{
			kind:   reactionNative,
			target: handler,
		},
		env: cx.currentJobEnvelope(),
	})
}

// enqueueReactionJob implements NewPromiseReactionJob and HostEnqueuePromiseJob.
func (cx *ExecutionContext) enqueueReactionJob(r *pendingReaction, arg storage.Value, rejected bool) {
	handler, other := r.onFulfilled, r.onRejected
	if rejected {
		handler, other = other, handler
	}
	env := r.env
	if r.action.kind == reactionHandlers {
		// The host uses the other handler's realm for an absent handler,
		// falling back to the enqueueing realm when both are absent.
		callback := handler
		if callback == nil {
			callback = other
		}
		env = env.withContext(cx.promiseJobContext(callback))
	}
	cx.enqueuePromiseJob(job{
		kind:     jobReaction,
		env:      env,
		reaction: r.action,
		rejected: rejected,
		argument: arg,
		callback: handler,
	})
}

// PromiseResolve implements PromiseResolve for the constructor c.
func (cx *ExecutionContext) PromiseResolve(c *storage.Object, x storage.Value) storage.Value {
	if IsPromise(x) {
		if ctor := cx.GetV(x, cx.Key(storage.KeyConstructor)); ctor.RawObject() == c {
			return x
		}
	}
	pc := cx.NewPromiseCapability(storage.RawObjectValue(c))
	cx.CallCapabilityResolve(pc, x)
	return storage.RawObjectValue(pc.promise)
}

// Await implements Await for a built-in async function: k continues the function in
// a later job with the value that v settles to. An exception that PromiseResolve throws
// propagates, and k is not called then.
func (cx *ExecutionContext) Await(v storage.Value, k awaitHandler) {
	cx.awaitValue(v, reactionAction{
		kind:   reactionNative,
		target: k,
	})
}

// tryAwait suspends g in its own realm on v, or leaves the exception pending if PromiseResolve
// throws.
func (g *generator) tryAwait(v storage.Value, kind reactionKind) bool {
	cx := g.bodyContext()
	action := reactionAction{
		kind:   kind,
		target: g,
	}
	if cx.quietJobs().tryAwait(v, action) {
		return true
	}
	// A property read sees the suspended function, including when a return
	// request resumes an async generator at yield.
	var ok bool
	g.underFrame(func() {
		ok = cx.protect(func() {
			cx.awaitValue(v, action)
		})
	})
	return ok
}

// tryAwait registers action for v, or does nothing and returns false when a property read can run code.
func (q quietJobs) tryAwait(v storage.Value, action reactionAction) bool {
	cx := q.cx
	r := pendingReaction{
		action: action,
		env:    cx.currentJobEnvelope(),
	}
	if IsPromise(v) {
		ctor := cx.LookupDataSlot(v.RawObject(), cx.Key(storage.KeyConstructor))
		if ctor.Holder() == nil {
			return false
		}
		promiseCtor := cx.realmPart.Intrinsic(storage.IntrinsicPromise)
		if promiseCtor != nil && ctor.Value().RawObject() == promiseCtor {
			cx.addReaction(v.RawObject(), &r)
			return true
		}
	}
	then, ok := cx.Quiet().PromiseThen(v)
	if !ok {
		return false
	}
	if then.IsCallable() {
		proto := cx.realmPart.Intrinsic(storage.IntrinsicPromisePrototype)
		if proto == nil {
			// awaitValue can initialize the Promise family.
			return false
		}
		p := cx.NewPromiseObject(proto)
		cx.enqueueThenableJob(p, v, then)
		cx.addReaction(p, &r)
	} else {
		// PromiseResolve would immediately fulfill with v.
		cx.enqueueReactionJob(&r, v, false)
	}
	return true
}

// awaitValue performs PromiseResolve and registers the implicit handlers for an await.
func (cx *ExecutionContext) awaitValue(v storage.Value, action reactionAction) {
	var p *storage.Object
	var rejected bool
	switch {
	case IsPromise(v):
		if ctor := cx.GetV(v, cx.Key(storage.KeyConstructor)); ctor.RawObject() == cx.Intrinsic(storage.IntrinsicPromise) {
			p = v.RawObject()
		} else {
			p = cx.NewPromiseObject(cx.Intrinsic(storage.IntrinsicPromisePrototype))
			cx.resolvePromise(cx.realmPart, p, v)
		}
	case v.IsObject():
		var then storage.Value
		if e, ok := cx.Completion(func() {
			then = cx.GetV(v, cx.Key(storage.KeyThen))
		}); !ok {
			v, rejected = e, true
		} else if then.IsCallable() {
			p = cx.NewPromiseObject(cx.Intrinsic(storage.IntrinsicPromisePrototype))
			cx.enqueueThenableJob(p, v, then)
		}
	}
	r := pendingReaction{
		action: action,
		env:    cx.currentJobEnvelope(),
	}
	if p != nil {
		cx.addReaction(p, &r)
		return
	}
	// PromiseResolve would have settled immediately with v.
	cx.enqueueReactionJob(&r, v, rejected)
}

// hostPromiseRejectionTracker implements HostPromiseRejectionTracker. handle selects
// the "handle" operation, and the "reject" operation otherwise.
//
// The promises that are rejected without a handler when the job queue is drained are
// the unhandled rejections, which notifyRejectedPromises reports.
func (ag *agent) hostPromiseRejectionTracker(p *storage.Object, handle bool) {
	if !handle {
		ag.rejections.add(p)
		return
	}
	ag.rejections.remove(ag, p)
}

// unhandledRejectionFunc is the type of the function that is told about a promise that was
// rejected with reason and has no handler.
type unhandledRejectionFunc func(cx *ExecutionContext, promise, reason storage.Value)

// SetHostUnhandledRejection sets f as the function that is told about the unhandled
// rejections, in the order of rejection, after the jobs ran. f may call into ag. Without
// one, the unhandled rejections are discarded.
func (ag *agent) SetHostUnhandledRejection(f unhandledRejectionFunc) {
	ag.rejections.setNotify(f)
}

// DeferUnhandledRejections postpones rejection reports across job checkpoints.
func (ag *agent) DeferUnhandledRejections() {
	ag.rejections.deferReports()
}

// TakeUnhandledRejection ends deferral, returning the first unhandled reason and clearing all reports.
func (ag *agent) TakeUnhandledRejection() (storage.Value, bool) {
	p := ag.rejections.endDeferral(ag)
	if p == nil {
		return storage.Undefined, false
	}
	return promiseOf(p).result, true
}

// smallRejections is the number of tracked rejected promises up to which removal scans linearly
// without allocating an index map.
const smallRejections = 8

// maxIdleRejections is the slice capacity up to which rejectionTracker keeps its backing array on reset.
const maxIdleRejections = 1024

// rejectionTracker holds the rejected promises without a handler.
type rejectionTracker struct {
	// promises are the rejected promises without a handler, in the order of rejection, among
	// nil entries left by removals.
	promises []*storage.Object

	// live is the number of non-nil entries in promises.
	live int

	// index maps each live promise to its index in promises once len(promises) exceeds smallRejections.
	index map[*storage.Object]int

	// notify is the function that is told about the unhandled rejections, or nil.
	notify unhandledRejectionFunc

	// generation is incremented whenever notify is cleared to nil, invalidating in-flight batches.
	generation uint64

	// deferred keeps pending rejections across job checkpoints.
	deferred bool
}

func (t *rejectionTracker) setNotify(f unhandledRejectionFunc) {
	t.notify = f
	if f == nil {
		t.generation++
		if !t.deferred {
			t.reset()
		}
	}
}

func (t *rejectionTracker) add(p *storage.Object) {
	idx := len(t.promises)
	t.promises = append(t.promises, p)
	t.live++
	if t.index != nil {
		t.index[p] = idx
	} else if len(t.promises) > smallRejections {
		t.index = make(map[*storage.Object]int, len(t.promises))
		for i, q := range t.promises {
			if q != nil {
				t.index[q] = i
			}
		}
	}
}

// remove removes p, if it is there.
func (t *rejectionTracker) remove(poller poll.Poller, p *storage.Object) {
	if t.live == 0 {
		return
	}
	if last := len(t.promises) - 1; t.promises[last] == p {
		if t.index != nil {
			delete(t.index, p)
		}
		t.promises = storage.WithoutLast(t.promises)
		t.live--
		if t.live == 0 {
			t.reset()
		} else if len(t.promises) >= maxIdleRejections && t.live*2 <= len(t.promises) {
			t.compact(poller)
		}
		return
	}
	if t.index != nil {
		i, ok := t.index[p]
		if !ok {
			return
		}
		delete(t.index, p)
		t.promises[i] = nil
		t.live--
		if t.live == 0 {
			t.reset()
		} else if (len(t.promises) > smallRejections && t.live*4 <= len(t.promises)) || (len(t.promises) >= maxIdleRejections && t.live*2 <= len(t.promises)) {
			t.compact(poller)
		}
		return
	}
	for i, q := range t.promises {
		if q == p {
			t.promises[i] = nil
			t.live--
			if t.live == 0 {
				t.reset()
			}
			return
		}
	}
}

func (t *rejectionTracker) compact(poller poll.Poller) {
	compacted := make([]*storage.Object, 0, t.live)
	var index map[*storage.Object]int
	if t.index != nil {
		index = make(map[*storage.Object]int, t.live)
	}
	var pacer poll.Pacer
	for _, p := range t.promises {
		pacer.Step(poller)
		if p != nil {
			if index != nil {
				index[p] = len(compacted)
			}
			compacted = append(compacted, p)
		}
	}
	t.promises = compacted
	t.index = index
}

// reset removes all the promises.
func (t *rejectionTracker) reset() {
	t.promises = storage.Truncated(t.promises, 0)
	t.live = 0
	t.index = nil
	if cap(t.promises) > maxIdleRejections {
		t.promises = nil
	}
}

// deferReports keeps the promises from takeForReport until endDeferral.
func (t *rejectionTracker) deferReports() {
	t.deferred = true
}

// endDeferral ends the deferral of the reports and removes all the promises. It returns the first
// one, or nil when there is none.
func (t *rejectionTracker) endDeferral(poller poll.Poller) *storage.Object {
	if t.live == 0 {
		t.deferred = false
		t.reset()
		return nil
	}
	var p *storage.Object
	var pacer poll.Pacer
	for _, q := range t.promises {
		pacer.Step(poller)
		if q != nil {
			p = q
			break
		}
	}
	t.deferred = false
	t.reset()
	return p
}

func (t *rejectionTracker) hasReportable() bool {
	return t.live > 0 && !t.deferred && t.notify != nil
}

// takeForReport removes and returns the promises to report, in the order of rejection. There is
// none while the reports are deferred. Without a function to tell, the promises are discarded.
func (t *rejectionTracker) takeForReport(poller poll.Poller) []*storage.Object {
	if t.live == 0 || t.deferred {
		return nil
	}
	if t.notify == nil {
		t.reset()
		return nil
	}
	t.index = nil
	if t.live < len(t.promises) {
		t.compact(poller)
	}
	promises := t.promises
	t.promises = nil
	t.live = 0
	return promises
}

// maxIdleJobs is the number of jobs that the storage of the job queue keeps room for when the
// queue drains.
const maxIdleJobs = 1024

// jobQueue is a queue of pending microtasks.
type jobQueue struct {
	// jobs holds the pending jobs from head on.
	jobs []job
	head int
}

func (q *jobQueue) isEmpty() bool {
	return q.head >= len(q.jobs)
}

func (q *jobQueue) enqueue(j job) {
	q.jobs = append(q.jobs, j)
}

// dequeue removes and returns the oldest job. The queue must not be empty.
func (q *jobQueue) dequeue(p *storage.Poller) job {
	if q.head >= maxIdleJobs && q.head*2 >= len(q.jobs) {
		// Compact before popping so an interruption during Copy or Clear cannot drop the
		// dequeued job's notifiedBlock before Discard forwards it.
		n := len(q.jobs) - q.head
		if n < cap(q.jobs)/4 {
			jobs := make([]job, n, 2*n)
			storage.Copy(p, jobs, q.jobs[q.head:])
			q.jobs = jobs
			q.head = 0
		} else {
			storage.Copy(p, q.jobs[:n], q.jobs[q.head:])
			old := q.jobs[n:]
			q.jobs = q.jobs[:n]
			q.head = 0
			storage.Clear(p, old)
		}
	}
	j := q.jobs[q.head]
	q.jobs[q.head] = job{}
	q.head++
	if q.isEmpty() {
		if cap(q.jobs) > maxIdleJobs {
			q.jobs = nil
		} else {
			q.jobs = q.jobs[:0]
		}
		q.head = 0
	}
	return j
}

// promiseJobContext implements the GetFunctionRealm step of both promise job constructors.
func (cx *ExecutionContext) promiseJobContext(callback *storage.Object) *ExecutionContext {
	if cx.trackJobRealms && callback != nil {
		if r := cx.functionRealmOrNil(callback); r != nil {
			return executionContextOf(r)
		}
		// A revoked proxy gets its TypeError from the realm creating the job.
	}
	return cx
}

func (ag *agent) enqueuePromiseJob(j job) {
	if j.env.hasDetachedGlobal() {
		return
	}
	ag.jobs.enqueue(j)
}

// QueueMicrotask queues a call to callback with no arguments and reports an exception
// in the callback's creation realm.
// It throws a TypeError if callback is not callable.
func (cx *ExecutionContext) QueueMicrotask(callback storage.Value) {
	if !callback.IsCallable() {
		cx.ThrowTypeError(cx.DisplayString(callback) + " is not a function")
	}
	if cx.hasDetachedGlobal(cx.realm) {
		return
	}
	cx.jobs.enqueue(job{
		kind:     jobCallback,
		env:      cx.contextJobEnvelope(CreationContext(callback.RawObject())),
		callback: callback.RawObject(),
	})
}

func (j *job) run(cx *ExecutionContext) {
	switch j.kind {
	case jobCallback:
		if thrown, ok := cx.Completion(func() {
			cx.Call(j.callback, storage.Undefined)
		}); !ok {
			cx.reportUncaughtException(thrown, cx.thrownAt)
		}
		return
	case jobResolve:
		cx.resolvePromise(cx.realmPart, j.promise, j.argument)
		return
	case jobThenable:
		cx.protect(func() {
			cx.promiseResolveThenableJob(j.promise, j.argument, j.callback)
		})
		cx.thrown = storage.Undefined
		return
	}
	r := &j.reaction
	switch r.kind {
	case reactionAwait:
		mode := ResumeNext
		if j.rejected {
			mode = ResumeThrow
		}
		r.target.(*generator).resumeAfterAwait(cx, mode, j.argument)
		return
	case reactionAwaitReturn:
		mode := ResumeReturn
		if j.rejected {
			mode = ResumeThrow
		}
		r.target.(*generator).resumeAfterAwait(cx, mode, j.argument)
		return
	case reactionAsyncGeneratorReturn:
		g := r.target.(*generator)
		// A completed return resumes the handler created by the draining context.
		g.completeAsyncStep(cx, j.argument, j.rejected, true)
		g.drainAsyncQueue(cx)
		return
	}
	cx.protect(func() {
		cx.promiseReactionJob(j)
	})
	cx.thrown = storage.Undefined
}

// promiseReactionJob is the job of NewPromiseReactionJob.
func (cx *ExecutionContext) promiseReactionJob(j *job) {
	r, arg, rejected := &j.reaction, j.argument, j.rejected
	switch r.kind {
	case reactionNative:
		r.target.(awaitHandler)(cx, arg, rejected)
		return
	case reactionModule:
		m := r.target.(*Module)
		if rejected {
			cx.asyncModuleExecutionRejected(m, arg)
			return
		}
		cx.asyncModuleExecutionFulfilled(m)
		return
	case reactionUnwrap:
		if !rejected {
			cx.CallCapabilityResolve(r.capability, cx.CreateIterResultObject(arg, r.done))
			return
		}
		if it, ok := r.target.(*storage.Object); ok && it != nil {
			cx.iteratorClose(storage.RawObjectValue(it), true)
		}
		cx.RejectCapability(r.capability, arg)
		return
	}
	result := arg
	abrupt := rejected
	if j.callback != nil {
		abrupt = !cx.protect(func() {
			result = cx.Call(j.callback, storage.Undefined, arg)
		})
		if abrupt {
			result = cx.thrown
			cx.thrown = storage.Undefined
		}
	}
	if r.capability == nil {
		return
	}
	if abrupt {
		cx.RejectCapability(r.capability, result)
	} else {
		cx.CallCapabilityResolve(r.capability, result)
	}
}

// promiseResolveThenableJob is the job of NewPromiseResolveThenableJob.
func (cx *ExecutionContext) promiseResolveThenableJob(p *storage.Object, thenable storage.Value, then *storage.Object) {
	c := cx.CreateResolvingFunctions(p)
	if !cx.protect(func() {
		cx.Call(then, thenable, storage.RawObjectValue(c.resolve), storage.RawObjectValue(c.reject))
	}) {
		cx.RejectCapability(c, cx.takeThrown())
	}
}

// runJobs runs the pending jobs, the timeout jobs of the expired waiters and the resolve jobs of
// the waiters that other agents notified until none is left, and then the cleanup callbacks of
// FinalizationRegistry objects. It does nothing unless it is called by the outermost call
// into the engine, as jobs only run when no other JavaScript is running.
func (cx *ExecutionContext) runJobs() {
	if cx.entered.Load() != 1 || cx.awaiting.Load() {
		return
	}
	for {
		ready := cx.asyncWorkReadiness()
		if !ready.hasImmediateWork() && !ready.hasDeadline {
			return
		}
		for {
			const expireWaitersInterval = 64
			var jobCount int
			for !cx.jobs.isEmpty() {
				if cx.Interrupted() {
					cx.Poll()
				}
				j := cx.jobs.dequeue(&cx.Poller)
				cx.jobsRan = true
				// Detachment drops microtasks even if they were already queued.
				if j.kind == jobResolve {
					j.env.enter(j.run)
				} else {
					j.env.runIfAttached(j.run)
				}
				cx.ClearKeptObjects()
				cx.clearStale()
				// Notifications and timeouts run as soon as they are ready, even while promise
				// jobs keep queuing more. Notifications are taken before timeouts so an arrived
				// notification is delivered before a later timeout.
				cx.receiveNotifications()
				cx.pruneOrphanWaiters()
				jobCount++
				if cx.asyncWaiters.hasDeadline() && (cx.HasHostClock() || jobCount&(expireWaitersInterval-1) == 0) {
					cx.expireWaiters()
				}
			}
			cx.receiveNotifications()
			if cx.asyncWaiters.hasDeadline() {
				cx.expireWaiters()
				cx.receiveNotifications()
			}
			if cx.jobs.isEmpty() && cx.mailbox.isEmpty() {
				break
			}
		}
		ready = cx.asyncWorkReadiness()
		// The reports can queue jobs and reject promises.
		if ready.hasRejections && cx.notifyRejectedPromises() {
			cx.jobsRan = true
			cx.ClearKeptObjects()
			cx.clearStale()
			continue
		}
		cx.ClearKeptObjects()
		cx.clearStale()
		if !ready.hasFinalizations || !cx.runFinalizationCleanups() {
			if !cx.asyncWorkReadiness().hasImmediateWork() {
				return
			}
			continue
		}
		cx.jobsRan = true
	}
}

// notifyRejectedPromises reports the unhandled rejections and removes them, the way the
// HTML standard notifies about rejected promises. It reports whether there were any to
// report.
func (cx *ExecutionContext) notifyRejectedPromises() bool {
	t := &cx.rejections
	if t.live == 0 {
		return false
	}
	// Promises rejected by the reports are added to a new list, and reported next.
	gen := t.generation
	promises := t.takeForReport(cx)
	for i, p := range promises {
		cx.PollAt(int64(i))
		// An earlier report can handle p.
		d := promiseOf(p)
		if d.isHandled {
			continue
		}
		// An earlier report can also remove the function.
		if t.notify == nil || t.generation != gen {
			break
		}
		if cx.Interrupted() {
			cx.Poll()
		}
		t.notify(cx, storage.RawObjectValue(p), d.result)
		cx.ResumeInterruption()
		if cx.Interrupted() {
			cx.Poll()
		}
	}
	return len(promises) != 0
}
