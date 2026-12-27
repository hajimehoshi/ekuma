// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"cmp"
	"iter"
	"slices"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/modulegraph"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

// epochDepsCache memoizes asyncTransitiveDependencies results for acyclic linked
// non-TLA modules during a downward evaluation walk, invalidating automatically
// whenever an external status transition advances the agent's statusEpoch.
type epochDepsCache struct {
	evals *moduleEvaluations
	epoch uint64
	//ekuma:retention-policy call-scoped module evaluation memoization cache invalidated on statusEpoch advance and discarded on return
	entries map[*Module][]*Module
}

func newEpochDepsCache(cx *ExecutionContext) *epochDepsCache {
	return &epochDepsCache{
		evals: &cx.moduleEvaluations,
		epoch: cx.moduleEvaluations.statusEpoch,
	}
}

func (c *epochDepsCache) validate() {
	if c.evals.statusEpoch != c.epoch {
		c.entries = nil
		c.epoch = c.evals.statusEpoch
	}
}

func (c *epochDepsCache) get(m *Module) ([]*Module, bool) {
	if c == nil {
		return nil, false
	}
	c.validate()
	deps, ok := c.entries[m]
	return deps, ok
}

func (c *epochDepsCache) set(cx *ExecutionContext, m *Module, deps []*Module) {
	if c == nil {
		return
	}
	c.validate()
	if c.entries == nil {
		c.entries = poll.MakeMap[*Module, []*Module](cx, 1)
	}
	if _, ok := c.entries[m]; !ok {
		poll.BeforeAllocFor[struct {
			key   *Module
			value []*Module
		}](cx, 1)
	}
	c.entries[m] = deps
}

func (c *epochDepsCache) transitionOwn(m *Module, fn func()) {
	c.validate()
	if _, stale := c.entries[m]; stale {
		c.entries = nil
	}
	fn()
	c.epoch = c.evals.statusEpoch
}

// moduleEvaluations tracks the evaluation order and status transitions of the modules of an agent.
type moduleEvaluations struct {
	// asyncOrder is the last [[AsyncEvaluationOrder]] that was given out.
	asyncOrder int
	// statusEpoch increments whenever a cyclic module changes evaluation status.
	statusEpoch uint64
}

// nextAsyncOrder returns a new [[AsyncEvaluationOrder]], greater than all the earlier ones.
func (e *moduleEvaluations) nextAsyncOrder() int {
	e.asyncOrder++
	return e.asyncOrder
}

// Evaluate implements Evaluate, after [Module.Link] when m is not linked. It returns the promise of the evaluation. A failure to load or
// link, which comes before any module code runs, is reported as an [*heap.Error].
func (m *Module) Evaluate() (heap.Value, error) {
	cx := &m.ref.realm.context
	return cx.enter(func() heap.Value {
		cx.loadAndLink(m)
		return cx.evaluateModule(m)
	})
}

func (root *Module) evaluationPromise() heap.Value {
	if root.topLevelCapability == nil {
		root.topLevelCapability = root.ref.realm.context.newIntrinsicCapability()
	}
	return heap.RawObjectValue(root.topLevelCapability.promise)
}

func (m *Module) resolveEvaluation() {
	if c := m.topLevelCapability; c != nil {
		m.ref.realm.context.ResolveCapability(c, heap.Undefined)
	}
}

// evaluateModule implements Evaluate: it returns the promise of the evaluation of m.
func (cx *ExecutionContext) evaluateModule(m *Module) heap.Value {
	if !m.isCyclic() {
		c := cx.newIntrinsicCapability()
		cx.ResolveCapability(c, heap.Undefined)
		return heap.RawObjectValue(c.promise)
	}

	if m.cycleRoot != nil {
		m = m.cycleRoot
	}
	if c := m.topLevelCapability; c != nil {
		return heap.RawObjectValue(c.promise)
	}
	promise := m.evaluationPromise()
	var stack []*Module
	if e, ok := cx.innerModuleEvaluation(m, &stack); !ok {
		var pacer poll.Pacer
		for _, s := range stack {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			s.unlinkAsyncDeps(cx)
			s.evalError = e
			s.hasError = true
			s.markEvaluated()
		}
		pacer.Flush(cx)
		m.ref.realm.context.RejectCapability(m.topLevelCapability, e)
	} else if m.async == nil || m.async.order <= 0 {
		m.resolveEvaluation()
	}
	return promise
}

type moduleEvaluationFrame struct {
	m *Module
	//ekuma:retention-policy call-scoped DFS stack frame during innerModuleEvaluation; discarded on return
	deps []*Module
	i    int
}

// asyncParentNode is an intrusive doubly-linked node in an asyncParentList.
// Active nodes hold a strong parent reference; retired nodes clear strong,
// retain a weak reference, and link into the retired chain for GC sweeping.
type asyncParentNode struct {
	strong      *Module
	weak        weak.Pointer[Module]
	orderPrev   *asyncParentNode
	orderNext   *asyncParentNode
	retiredPrev *asyncParentNode
	retiredNext *asyncParentNode
	isRetired   bool
}

func (n *asyncParentNode) parent() *Module {
	if n.strong != nil {
		return n.strong
	}
	return n.weak.Value()
}

// asyncParentList tracks modules awaiting an async dependency in registration
// order. Retiring a parent weakens its reference in place while linking it
// into the retired chain so unreachable failed cycles can be swept.
type asyncParentList struct {
	orderHead   *asyncParentNode
	orderTail   *asyncParentNode
	orderLen    int
	retiredHead *asyncParentNode
	retiredTail *asyncParentNode
	retiredLen  int
	sweepAt     int
	sweepEpoch  uint32
}

const minWeakParentSweep = 8

func (l *asyncParentList) empty() bool {
	return l.orderHead == nil
}

func (l *asyncParentList) push(parent *Module) *asyncParentNode {
	n := &asyncParentNode{
		strong:    parent,
		orderPrev: l.orderTail,
	}
	if l.orderTail != nil {
		l.orderTail.orderNext = n
	} else {
		l.orderHead = n
	}
	l.orderTail = n
	l.orderLen++
	return n
}

func (l *asyncParentList) unlinkOrder(n *asyncParentNode) {
	if n.orderPrev != nil {
		n.orderPrev.orderNext = n.orderNext
	} else {
		l.orderHead = n.orderNext
	}
	if n.orderNext != nil {
		n.orderNext.orderPrev = n.orderPrev
	} else {
		l.orderTail = n.orderPrev
	}
	n.orderPrev = nil
	n.orderNext = nil
	l.orderLen--
}

func (l *asyncParentList) unlinkRetired(n *asyncParentNode) {
	if n.retiredPrev != nil {
		n.retiredPrev.retiredNext = n.retiredNext
	} else {
		l.retiredHead = n.retiredNext
	}
	if n.retiredNext != nil {
		n.retiredNext.retiredPrev = n.retiredPrev
	} else {
		l.retiredTail = n.retiredPrev
	}
	n.retiredPrev = nil
	n.retiredNext = nil
	n.isRetired = false
	l.retiredLen--
}

func (l *asyncParentList) weaken(cx *ExecutionContext, n *asyncParentNode) {
	if n.isRetired {
		return
	}
	if l.sweepEpoch == 0 {
		l.sweepEpoch = heap.CurrentGCEpoch()
	}
	n.weak = weak.Make(n.strong)
	n.strong = nil
	n.isRetired = true
	n.retiredPrev = l.retiredTail
	if l.retiredTail != nil {
		l.retiredTail.retiredNext = n
	} else {
		l.retiredHead = n
	}
	l.retiredTail = n
	l.retiredLen++
	if l.retiredLen >= max(minWeakParentSweep, l.sweepAt) {
		if ep, ok := heap.GCCyclesElapsed(l.sweepEpoch); ok {
			l.sweep(cx)
			l.sweepEpoch = ep
		} else {
			l.sweepAt = max(minWeakParentSweep, l.retiredLen*2)
		}
	}
}

func (l *asyncParentList) remove(n *asyncParentNode) *Module {
	parent := n.parent()
	l.unlinkOrder(n)
	if n.isRetired {
		l.unlinkRetired(n)
		if l.retiredLen == 0 {
			l.sweepAt = 0
			l.sweepEpoch = 0
		} else if l.retiredLen <= l.sweepAt/4 {
			l.sweepAt = max(minWeakParentSweep, 2*l.retiredLen)
		}
	}
	n.strong = nil
	n.weak = weak.Pointer[Module]{}
	return parent
}

func (l *asyncParentList) sweep(cx *ExecutionContext) {
	var pacer poll.Pacer
	for n := l.retiredHead; n != nil; {
		pacer.Step(cx)
		next := n.retiredNext
		if n.weak.Value() == nil {
			l.unlinkOrder(n)
			l.unlinkRetired(n)
			n.weak = weak.Pointer[Module]{}
		}
		n = next
	}
	pacer.Flush(cx)
	// Wait for the number of live retired parents to double.
	l.sweepAt = max(minWeakParentSweep, l.retiredLen*2)
}

func (l *asyncParentList) popFront() (*Module, bool) {
	if l.orderHead == nil {
		return nil, false
	}
	return l.remove(l.orderHead), true
}

func (l *asyncParentList) parents(cx *ExecutionContext) iter.Seq[*Module] {
	return func(yield func(*Module) bool) {
		for n := l.orderHead; n != nil; n = n.orderNext {
			cx.PollStep()
			if parent := n.parent(); parent != nil && !yield(parent) {
				return
			}
		}
	}
}

func (m *Module) waitForModule(cx *ExecutionContext, dep *Module) {
	a := m.ensureAsync()
	// Distinct imports can resolve to the same cycle root.
	if a.deps[dep] != nil {
		return
	}
	if a.deps == nil {
		a.deps = poll.MakeMap[*Module, *asyncParentNode](cx, 1)
	}
	poll.BeforeAllocFor[struct {
		key   *Module
		value *asyncParentNode
	}](cx, 1)
	a.deps[dep] = dep.ensureAsync().parents.push(m)
}

func (m *Module) unlinkAsyncDeps(cx *ExecutionContext) {
	if m.async == nil {
		return
	}
	for dep, node := range m.async.deps {
		cx.PollStep()
		if dep.async != nil {
			dep.async.parents.remove(node)
		}
	}
	m.async.deps = nil
}

// retireFailedCycle releases code that can no longer run and transitions
// unstarted members awaiting external dependencies to moduleFailedSCCWaiting.
// A reachable member must still observe its own dependencies' outcomes for
// static import defer.
func (root *Module) retireFailedCycle(cx *ExecutionContext) {
	if root.scc == nil {
		return
	}
	for _, m := range root.scc.cycleAsync {
		cx.PollStep()
		// Members already scheduled by GatherAvailableAncestors still
		// execute and can record their own failures.
		if m.status != moduleEvaluatingAsync || !m.hasAsyncDeps() {
			continue
		}
		m.setStatus(moduleFailedSCCWaiting)
		m.releaseExecution()
		for dep, node := range m.async.deps {
			cx.PollStep()
			if dep.async != nil {
				dep.async.parents.weaken(cx, node)
			}
		}
	}
}

func appendModuleSlice[T any](cx *ExecutionContext, s []T, v T) []T {
	if len(s) == cap(s) {
		room := max(8, cap(s)+cap(s)/2)
		grown := poll.MakeSliceCap[T](cx, len(s), room)
		Copy(cx, grown, s)
		s = grown
	}
	return append(s, v)
}

// innerModuleEvaluation implements InnerModuleEvaluation for the module root.
// ok is false when the evaluation throws, and the result is the exception then.
func (cx *ExecutionContext) innerModuleEvaluation(root *Module, stack *[]*Module) (heap.Value, bool) {
	var frames []moduleEvaluationFrame

	// A deferred namespace read may evaluate a disjoint synchronous graph
	// while this walk is suspended in a module body.
	var dfsIndex int
	cache := newEpochDepsCache(cx)
	// enter starts the evaluation of the module m. It returns m's [[EvaluationError]] and false
	// when m was evaluated with an error, and reports in its last result whether it pushed a
	// frame for m.
	enter := func(m *Module) (heap.Value, bool, bool) {
		if !m.isCyclic() {
			return heap.Undefined, true, false
		}
		switch m.status {
		case moduleEvaluatingAsync, moduleFailedSCCWaiting, moduleEvaluated:
			if m.hasError {
				return m.evalError, false, false
			}
			return heap.Undefined, true, false
		case moduleEvaluating:
			return heap.Undefined, true, false
		}
		cache.transitionOwn(m, func() {
			m.setStatus(moduleEvaluating)
		})
		m.scc = &moduleSCC{
			dfsIndex:         dfsIndex,
			dfsAncestorIndex: dfsIndex,
		}
		dfsIndex++
		deps := m.evaluationList(cx, cache)
		*stack = appendModuleSlice(cx, *stack, m)
		frames = appendModuleSlice(cx, frames, moduleEvaluationFrame{
			m:    m,
			deps: deps,
		})
		return heap.Undefined, true, true
	}
	// after continues the importer after the evaluation of its requested module dep.
	after := func(f *moduleEvaluationFrame, dep *Module) (heap.Value, bool) {
		if !dep.isCyclic() {
			return heap.Undefined, true
		}
		m := f.m
		if dep.status == moduleEvaluating {
			m.scc.dfsAncestorIndex = min(m.scc.dfsAncestorIndex, dep.scc.dfsAncestorIndex)
		} else if dep.cycleRoot != nil {
			dep = dep.cycleRoot
			if dep.hasError {
				return dep.evalError, false
			}
		}
		if dep.async != nil && dep.async.order > 0 {
			m.waitForModule(cx, dep)
		}
		return heap.Undefined, true
	}
	if e, ok, _ := enter(root); !ok {
		return e, false
	}
	var pacer poll.Pacer
	for len(frames) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		top := &frames[len(frames)-1]
		m := top.m
		if top.i < len(top.deps) {
			dep := top.deps[top.i]
			top.i++
			e, ok, pushed := enter(dep)
			if !ok {
				pacer.Flush(cx)
				return e, false
			}
			if pushed {
				continue
			}
			if e, ok := after(top, dep); !ok {
				pacer.Flush(cx)
				return e, false
			}
			continue
		}
		frames = frames[:len(frames)-1]
		if m.hasAsyncDeps() || m.node.Code().HasTLA {
			a := m.ensureAsync()
			a.order = cx.moduleEvaluations.nextAsyncOrder()
			a.evalEnv = cx.contextJobEnvelope(&m.ref.realm.context)
			if len(a.deps) == 0 {
				cx.executeAsyncModule(m)
			}
		} else if e, ok := cx.Completion(func() {
			cx.Call(m.fn, heap.Undefined)
		}); !ok {
			pacer.Flush(cx)
			return e, false
		}
		if m.scc.dfsAncestorIndex == m.scc.dfsIndex {
			for {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				s := (*stack)[len(*stack)-1]
				*stack = (*stack)[:len(*stack)-1]
				s.cycleRoot = m
				if s.async == nil || s.async.order <= 0 {
					cache.transitionOwn(s, func() {
						s.markEvaluated()
					})
				} else {
					cache.transitionOwn(s, func() {
						s.setStatus(moduleEvaluatingAsync)
					})
					if s != m {
						m.scc.cycleAsync = appendModuleSlice(cx, m.scc.cycleAsync, s)
						s.scc = nil
					}
				}
				if s == m {
					break
				}
			}
			if m.scc != nil && len(m.scc.cycleAsync) == 0 {
				m.scc = nil
			}
		}
		if n := len(frames); n > 0 {
			if e, ok := after(&frames[n-1], m); !ok {
				pacer.Flush(cx)
				return e, false
			}
		}
	}
	pacer.Flush(cx)
	return heap.Undefined, true
}

// minListedSet is the length from which evaluationList checks for duplicates in a set.
const minListedSet = 16

// evaluationList returns the modules that the evaluation of m evaluates first: those that it
// requests, except that a source-phase import contributes none and a deferred import
// contributes only the asynchronous transitive dependencies of the deferred module.
func (m *Module) evaluationList(cx *ExecutionContext, cache *epochDepsCache) []*Module {
	var list []*Module
	// listed holds the modules of list once it is long.
	var listed map[*Module]bool
	var pacer poll.Pacer
	add := func(dep *Module) {
		if listed == nil && len(list) < minListedSet {
			//ekuma:bounded-stdlib bounded by module graph size
			if !slices.Contains(list, dep) {
				list = append(list, dep)
			}
			return
		}
		if listed == nil {
			listed = poll.MakeMap[*Module, bool](cx, max(len(list)+1, 2*minListedSet))
			for _, m := range list {
				pacer.Step(cx)
				listed[m] = true
			}
		}
		if !listed[dep] {
			poll.BeforeAllocFor[struct {
				key   *Module
				value bool
			}](cx, 1)
			listed[dep] = true
			if len(list) == cap(list) {
				list = GrowList(cx, list, heap.MaxValueSliceLen())
			}
			list = append(list, dep)
		}
	}
	for i, r := range m.node.Code().Requests {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		dep := m.node.Requested()[i].Module()
		switch r.Phase {
		case bytecode.PhaseDefer:
			for _, d := range dep.asyncTransitiveDependencies(cx, cache) {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				add(d)
			}
		case bytecode.PhaseSource:
		default:
			add(dep)
		}
	}
	pacer.Flush(cx)
	return list
}

// isSCCEvaluated implements IsModuleSCCEvaluated.
func (m *Module) isSCCEvaluated() bool {
	if m.cycleRoot != nil {
		m = m.cycleRoot
	}
	return m.status == moduleEvaluated
}

func (m *Module) isAsyncActive() bool {
	return m.node.Code().HasTLA || m.status != moduleLinked
}

// asyncTransitiveDependencies implements GatherAsynchronousTransitiveDependencies as amended by
// https://github.com/tc39/proposal-defer-import-eval/pull/97.
func (m *Module) asyncTransitiveDependencies(cx *ExecutionContext, cache *epochDepsCache) []*Module {
	if !m.isCyclic() {
		return nil
	}
	if m.isSCCEvaluated() {
		// Per proposal-defer-import-eval PR #97, check the module's own [[HasTLA]] and
		// [[EvaluationError]] rather than the SCC's shared error.
		if m.node.Code().HasTLA && m.hasError {
			return []*Module{m}
		}
		return nil
	}
	if m.isAsyncActive() {
		return []*Module{m}
	}
	if cached, ok := cache.get(m); ok {
		return cached
	}

	const (
		stateVisiting uint8 = 1
		stateDone     uint8 = 2
	)
	type frame struct {
		m       *Module
		i       int
		noCache bool
		res     []*Module
		resSet  map[*Module]bool
	}
	var pacer poll.Pacer
	appendUnique := func(f *frame, dep *Module) {
		if f.resSet == nil && len(f.res) < minListedSet {
			//ekuma:bounded-stdlib slices.Contains bounded to minListedSet (16)
			if !slices.Contains(f.res, dep) {
				f.res = append(f.res, dep)
			}
			return
		}
		if f.resSet == nil {
			f.resSet = poll.MakeMap[*Module, bool](cx, max(len(f.res)+1, 2*minListedSet))
			for _, d := range f.res {
				pacer.Step(cx)
				f.resSet[d] = true
			}
		}
		if !f.resSet[dep] {
			poll.BeforeAllocFor[struct {
				key   *Module
				value bool
			}](cx, 1)
			f.resSet[dep] = true
			if len(f.res) == cap(f.res) {
				grown := poll.MakeSliceCap[*Module](cx, len(f.res), max(2*minListedSet, len(f.res)+len(f.res)/2))
				poll.Copy(cx, grown, f.res)
				f.res = grown
			}
			f.res = append(f.res, dep)
		}
	}
	mergeRes := func(dst *frame, src []*Module) {
		if len(src) == 0 {
			return
		}
		if len(dst.res) == 0 {
			// Cap to len so any later append copies instead of mutating a cached slice.
			dst.res = src[:len(src):len(src)]
			return
		}
		for _, d := range src {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			appendUnique(dst, d)
		}
	}

	state := poll.MakeMap[*Module, uint8](cx, 1)
	state[m] = stateVisiting
	frames := poll.MakeSliceCap[frame](cx, 0, 1)
	frames = append(frames, frame{
		m:       m,
		noCache: m.status != moduleLinked,
	})
	for len(frames) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		top := &frames[len(frames)-1]
		if top.i < len(top.m.node.Requested()) {
			i := top.i
			top.i++
			if top.m.node.Code().Requests[i].Phase == bytecode.PhaseSource {
				continue
			}
			dep := top.m.node.Requested()[i].Module()
			if !dep.isCyclic() {
				continue
			}
			if dep.isSCCEvaluated() {
				if dep.node.Code().HasTLA && dep.hasError {
					appendUnique(top, dep)
				}
				continue
			}
			if dep.isAsyncActive() {
				if dep.status == moduleEvaluating {
					top.noCache = true
				}
				appendUnique(top, dep)
				continue
			}
			if dep.status == moduleLinked {
				if cached, ok := cache.get(dep); ok {
					mergeRes(top, cached)
					continue
				}
			}
			if st := state[dep]; st != 0 {
				// dep is either on the current stack (a cycle) or already finished with
				// noCache set (not in cache). Either way, top's result cannot be cached.
				top.noCache = true
				continue
			}
			poll.BeforeAllocFor[struct {
				key   *Module
				value uint8
			}](cx, 1)
			state[dep] = stateVisiting
			frames = appendModuleSlice(cx, frames, frame{
				m:       dep,
				noCache: dep.status != moduleLinked,
			})
			continue
		}
		finished := *top
		frames = frames[:len(frames)-1]
		state[finished.m] = stateDone
		if !finished.noCache {
			cache.set(cx, finished.m, finished.res)
		}
		if len(frames) == 0 {
			pacer.Flush(cx)
			return finished.res
		}
		parent := &frames[len(frames)-1]
		if finished.noCache {
			parent.noCache = true
		}
		mergeRes(parent, finished.res)
	}
	pacer.Flush(cx)
	return nil
}

// readyForSyncExecution implements ReadyForSyncExecution as amended by
// https://github.com/tc39/proposal-defer-import-eval/pull/97.
func (m *Module) readyForSyncExecution(cx *ExecutionContext) bool {
	seen := poll.MakeMap[*Module, bool](cx, 1)
	work := poll.MakeSliceCap[*modulegraph.Node[*Module]](cx, 0, 1)
	work = append(work, &m.node)
	var pacer poll.Pacer
	for len(work) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		mod := work[len(work)-1].Module()
		work = work[:len(work)-1]
		if seen[mod] || !mod.isCyclic() {
			continue
		}
		poll.BeforeAllocFor[struct {
			key   *Module
			value bool
		}](cx, 1)
		seen[mod] = true
		if mod.isSCCEvaluated() {
			continue
		}
		if mod.status != moduleLinked || mod.node.Code().HasTLA {
			pacer.Flush(cx)
			return false
		}
		for i, dep := range mod.node.Requested() {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			if mod.node.Code().Requests[i].Phase != bytecode.PhaseSource {
				work = appendModuleSlice(cx, work, dep)
			}
		}
	}
	pacer.Flush(cx)
	return true
}

// evaluateModuleSync implements EvaluateModuleSync.
func (cx *ExecutionContext) evaluateModuleSync(m *Module) {
	if !m.isCyclic() {
		return
	}
	if !m.isSCCEvaluated() && !m.readyForSyncExecution(cx) {
		cx.ThrowTypeError("the deferred module cannot be evaluated synchronously")
	}
	p := heap.ValueRawObject(cx.evaluateModule(m))
	if d := promiseOf(p); d.state == PromiseRejected {
		if !d.isHandled {
			cx.hostPromiseRejectionTracker(p, true)
			d.isHandled = true
		}
		cx.Throw(d.result)
	}
}

// executeAsyncModule implements ExecuteAsyncModule.
func (cx *ExecutionContext) executeAsyncModule(m *Module) {
	if heap.PollerInterrupted(&cx.space.Poller) {
		cx.Poll()
	}
	mcx := &m.ref.realm.context
	p := mcx.callAsync(m.fn, heap.Undefined, nil)
	mcx.addReaction(heap.ValueRawObject(p), &pendingReaction{
		action: reactionAction{
			kind:   reactionModule,
			target: m,
		},
		env: cx.contextJobEnvelope(mcx),
	})
}

// asyncModuleExecutionFulfilled implements AsyncModuleExecutionFulfilled.
func (cx *ExecutionContext) asyncModuleExecutionFulfilled(m *Module) {
	if m.status == moduleEvaluated {
		return
	}
	parents := m.markEvaluated()
	m.resolveEvaluation()

	var pacer poll.Pacer
	type parentWork struct {
		m       *Module
		parents *asyncParentList
	}
	// Retire failed-SCC dependents only after a dependency actually fulfills,
	// so unexecuted synchronous modules in execList still propagate rejections
	// into failed-SCC members if they throw.
	retireFailedParents := func(root *Module, rootParents *asyncParentList) {
		retireWork := poll.MakeSliceCap[parentWork](cx, 0, 1)
		retireWork = append(retireWork, parentWork{
			m:       root,
			parents: rootParents,
		})
		for len(retireWork) > 0 {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			item := retireWork[len(retireWork)-1]
			retireWork = retireWork[:len(retireWork)-1]
			for p := range item.parents.parents(cx) {
				pacer.Steps(cx, modulePollStep)
				if p.status != moduleFailedSCCWaiting {
					continue
				}
				delete(p.async.deps, item.m)
				if len(p.async.deps) != 0 {
					continue
				}
				pParents := p.markEvaluated()
				if !pParents.empty() {
					retireWork = appendModuleSlice(cx, retireWork, parentWork{
						m:       p,
						parents: &pParents,
					})
				}
			}
		}
	}
	retireFailedParents(m, &parents)

	// GatherAvailableAncestors. Keep each ancestor's parents until its
	// execution succeeds so rejection still reaches them if it throws.
	work := poll.MakeSliceCap[parentWork](cx, 0, 1)
	work = append(work, parentWork{
		m:       m,
		parents: &parents,
	})
	var execList []*Module
	inList := poll.MakeMap[*Module, bool](cx, 1)
	for len(work) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		item := work[len(work)-1]
		work = work[:len(work)-1]
		for p := range item.parents.parents(cx) {
			pacer.Steps(cx, modulePollStep)
			if p.status != moduleEvaluatingAsync {
				continue
			}
			delete(p.async.deps, item.m)
			if inList[p] || p.hasError {
				continue
			}
			if len(p.async.deps) != 0 {
				continue
			}
			p.async.deps = nil
			execList = appendModuleSlice(cx, execList, p)
			poll.BeforeAllocFor[struct {
				key   *Module
				value bool
			}](cx, 1)
			inList[p] = true
			if !p.node.Code().HasTLA {
				work = appendModuleSlice(cx, work, parentWork{
					m:       p,
					parents: &p.async.parents,
				})
			}
		}
	}
	//ekuma:bounded-stdlib sorts async parent module list
	slices.SortFunc(execList, func(a, b *Module) int {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		return cmp.Compare(a.async.order, b.async.order)
	})
	for _, p := range execList {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		switch {
		case p.status == moduleEvaluated:
			// An error of an earlier module in the list rejected it.
		case p.node.Code().HasTLA:
			env := p.async.evalEnv
			env.enter(func(pcx *ExecutionContext) {
				pcx.executeAsyncModule(p)
			})
		default:
			var e heap.Value
			var ok bool
			env := p.async.evalEnv
			env.enter(func(pcx *ExecutionContext) {
				e, ok = pcx.Completion(func() {
					pcx.Call(p.fn, heap.Undefined)
				})
			})
			if !ok {
				cx.asyncModuleExecutionRejected(p, e)
				continue
			}
			pParents := p.markEvaluated()
			p.resolveEvaluation()
			retireFailedParents(p, &pParents)
		}
	}
	pacer.Flush(cx)
}

// asyncModuleExecutionRejected implements AsyncModuleExecutionRejected.
func (cx *ExecutionContext) asyncModuleExecutionRejected(m *Module, e heap.Value) {
	var frames []asyncParentList
	reject := func(m *Module) {
		if m.status == moduleEvaluated {
			return
		}
		m.unlinkAsyncDeps(cx)
		m.evalError = e
		m.hasError = true
		if m == m.cycleRoot {
			m.retireFailedCycle(cx)
		}
		parents := m.markEvaluated()
		// The promise of a module is rejected before those of the modules that wait for it.
		if c := m.topLevelCapability; c != nil {
			m.ref.realm.context.RejectCapability(c, e)
		}
		if !parents.empty() {
			frames = appendModuleSlice(cx, frames, parents)
		}
	}
	reject(m)
	var pacer poll.Pacer
	for len(frames) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		top := &frames[len(frames)-1]
		if parent, ok := top.popFront(); ok {
			if parent != nil {
				reject(parent)
			}
			continue
		}
		frames = frames[:len(frames)-1]
	}
	pacer.Flush(cx)
}

// evaluateAll evaluates the modules and returns a promise that is fulfilled when all of them
// are, as PerformPromiseAll does for their promises.
func (cx *ExecutionContext) evaluateAll(modules []*Module) heap.Value {
	c := cx.newIntrinsicCapability()
	if len(modules) == 0 {
		cx.ResolveCapability(c, heap.Undefined)
		return heap.RawObjectValue(c.promise)
	}
	// Evaluation can enqueue jobs that must precede even the first reaction.
	promises := poll.MakeSlice[*heap.Object](cx, len(modules))
	for i, m := range modules {
		cx.PollAt(int64(i))
		promises[i] = heap.ValueRawObject(cx.evaluateModule(m))
	}
	cx.FinishPollAt(int64(len(modules)))
	cx.waitForAll(c, promises)
	return heap.RawObjectValue(c.promise)
}
