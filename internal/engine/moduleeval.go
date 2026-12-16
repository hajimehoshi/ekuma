// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"cmp"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/modulegraph"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// asyncDepsCache memoizes asyncTransitiveDependencies results for acyclic linked
// non-TLA modules during a downward evaluation walk.
type asyncDepsCache struct {
	rootIndex int
	entries   map[*Module][]*Module
}

// moduleEvaluations tracks the evaluation order of the modules of an agent.
type moduleEvaluations struct {
	// Nested evaluations share the discovery order until the outermost one returns.
	dfsIndex int

	// nestedModules records modules entered during a reentrant evaluation
	// while an outer evaluation is still active.
	nestedModules map[*Module]bool

	// waitingOn maps a module to the dependencies it is waiting on via waitForModule
	// during the current outermost evaluation.
	waitingOn map[*Module][]*Module

	// joinedAsync maps members of a joined component to its async entry.
	joinedAsync map[*Module]*Module

	// asyncDeps caches acyclic asyncTransitiveDependencies results during a downward
	// evaluation walk and is invalidated when a cached module enters evaluation or an
	// async module settles.
	asyncDeps *asyncDepsCache

	// asyncOrder is the last [[AsyncEvaluationOrder]] that was given out.
	asyncOrder int
}

// nextAsyncOrder returns a new [[AsyncEvaluationOrder]], greater than all the earlier ones.
func (e *moduleEvaluations) nextAsyncOrder() int {
	e.asyncOrder++
	return e.asyncOrder
}

// Evaluate implements Evaluate, after [Module.Link] when m is not linked. It returns the promise of the evaluation. A failure to load or
// link, which comes before any module code runs, is reported as an [*storage.Error].
func (m *Module) Evaluate() (storage.Value, error) {
	cx := &m.ref.realm.context
	return cx.enter(func() storage.Value {
		cx.loadAndLink(m)
		return cx.evaluateModule(m)
	})
}

// moduleSCC holds the shared evaluation settlement state of a strongly connected component
// (cycle) of cyclic modules. Reentrant evaluations that discover a larger cycle merge components
// via union-find with path compression so every member resolves to the same canonical component.
type moduleSCC struct {
	parent *moduleSCC

	// root is the canonical cycle root module of this component.
	root *Module

	// evalError is the shared [[EvaluationError]] of the component when hasError is set.
	// Per-module TLA error checks (proposal-defer-import-eval PR #97) still inspect Module.hasError.
	evalError storage.Value
	hasError  bool

	// topLevelCapability is the primary [[TopLevelCapability]] of the component, created in
	// root's realm. extraCapabilities holds capabilities adopted from components merged into
	// this one during reentrant evaluation.
	topLevelCapability *PromiseCapability
	extraCapabilities  []*PromiseCapability
}

// find returns the canonical representative of c with path compression.
func (c *moduleSCC) find() *moduleSCC {
	if c == nil || c.parent == nil {
		return c
	}
	var pacer poll.Pacer
	poller := &c.root.ref.realm.context
	root := c
	for root.parent != nil {
		pacer.Steps(poller, modulePollStep)
		root = root.parent
	}
	for cur := c; cur != root; {
		pacer.Steps(poller, modulePollStep)
		next := cur.parent
		cur.parent = root
		cur = next
	}
	return root
}

// isEvaluated reports whether the component's canonical root has finished evaluating.
func (c *moduleSCC) isEvaluated() bool {
	c = c.find()
	return c != nil && c.root.status == moduleEvaluated
}

// promise returns the component's top-level evaluation promise, creating the capability in the
// canonical root module's own realm if needed.
func (c *moduleSCC) promise() storage.Value {
	c = c.find()
	if c.topLevelCapability == nil {
		c.topLevelCapability = c.root.ref.realm.context.newIntrinsicCapability()
	}
	return storage.RawObjectValue(c.topLevelCapability.promise)
}

// mergeInto merges c into target atomically, transferring c's capabilities and error state onto
// target and redirecting c's parent to target.
func (c *moduleSCC) mergeInto(target *moduleSCC) {
	c = c.find()
	target = target.find()
	if c == nil || target == nil || c == target {
		return
	}
	if c.topLevelCapability != nil {
		if target.topLevelCapability == nil {
			target.topLevelCapability = c.topLevelCapability
		} else if c.topLevelCapability != target.topLevelCapability {
			target.extraCapabilities = append(target.extraCapabilities, c.topLevelCapability)
		}
		c.topLevelCapability = nil
	}
	if len(c.extraCapabilities) > 0 {
		target.extraCapabilities = append(target.extraCapabilities, c.extraCapabilities...)
		c.extraCapabilities = nil
	}
	if c.hasError && !target.hasError {
		target.evalError = c.evalError
		target.hasError = true
	}
	c.parent = target
}

func (c *moduleSCC) setError(e storage.Value) {
	c = c.find()
	if c == nil || c.hasError {
		return
	}
	c.evalError = e
	c.hasError = true
}

func (c *moduleSCC) resolve(cx *ExecutionContext) {
	c = c.find()
	if c == nil {
		return
	}
	if cap := c.topLevelCapability; cap != nil {
		cx.contextOf(cap.resolvingRealm()).ResolveCapability(cap, storage.Undefined)
	}
	if len(c.extraCapabilities) > 0 {
		extras := c.extraCapabilities
		c.extraCapabilities = nil
		for i, cap := range extras {
			cx.PollAt(int64(i))
			cx.contextOf(cap.resolvingRealm()).ResolveCapability(cap, storage.Undefined)
		}
	}
}

func (c *moduleSCC) reject(cx *ExecutionContext, e storage.Value) {
	c = c.find()
	if c == nil {
		return
	}
	if cap := c.topLevelCapability; cap != nil {
		cx.contextOf(cap.resolvingRealm()).RejectCapability(cap, e)
	}
	if len(c.extraCapabilities) > 0 {
		extras := c.extraCapabilities
		c.extraCapabilities = nil
		for i, cap := range extras {
			cx.PollAt(int64(i))
			cx.contextOf(cap.resolvingRealm()).RejectCapability(cap, e)
		}
	}
}

// ensureSCC returns m's canonical moduleSCC, creating a singleton component rooted at m if none
// exists yet.
func (m *Module) ensureSCC() *moduleSCC {
	if m.scc == nil {
		m.scc = &moduleSCC{
			root:      m,
			evalError: m.evalError,
			hasError:  m.hasError,
		}
		return m.scc
	}
	c := m.scc.find()
	m.scc = c
	return c
}

// cycleRoot returns the canonical root module of m's SCC, or nil if m has no SCC yet.
func (m *Module) cycleRoot() *Module {
	if c := m.scc.find(); c != nil {
		m.scc = c
		return c.root
	}
	return nil
}

// attachSCC joins m (and any existing component m belonged to) into target.
func (m *Module) attachSCC(target *moduleSCC) {
	target = target.find()
	if m.scc != nil {
		m.scc.mergeInto(target)
	}
	m.scc = target
}

// evaluateModule implements Evaluate: it returns the promise of the evaluation of m.
func (cx *ExecutionContext) evaluateModule(m *Module) storage.Value {
	if !m.isCyclic() {
		c := cx.newIntrinsicCapability()
		cx.ResolveCapability(c, storage.Undefined)
		return storage.RawObjectValue(c.promise)
	}
	if m.status == moduleEvaluatingAsync || m.status == moduleEvaluated {
		if root := m.cycleRoot(); root != nil {
			m = root
		}
	} else if m.status == moduleEvaluating {
		// Keep the root whose promise escapes even if a throw prevents the SCC pop.
		root, _ := cx.moduleEvaluations.activeCycleRoot(cx, m, nil)
		target := root.ensureSCC()
		m.attachSCC(target)
		m = root
	}
	if c := m.scc.find(); (c != nil && c.topLevelCapability != nil) || m.status == moduleEvaluating {
		return m.evaluationPromise()
	}
	var stack []*Module
	outermost := cx.moduleEvaluations.dfsIndex == 0
	if outermost {
		// Publish the module's promise before any reentry.
		m.evaluationPromise()
	}
	defer func() {
		if outermost {
			cx.moduleEvaluations.dfsIndex = 0
			cx.moduleEvaluations.nestedModules = nil
			cx.moduleEvaluations.waitingOn = nil
			cx.moduleEvaluations.joinedAsync = nil
			cx.moduleEvaluations.asyncDeps = nil
		}
		for _, s := range stack {
			s.evalStack = nil
			s.evalList = nil
		}
	}()
	e, ok := cx.innerModuleEvaluation(m, &stack)
	// A reentrant entry can turn out to belong to an enclosing evaluation.
	// Wait until its owner is known before creating a nested promise.
	ownerSCC := m.ensureSCC()
	owner := ownerSCC.root
	promise := ownerSCC.promise()
	if !ok {
		var pacer poll.Pacer
		for _, s := range stack {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			s.markEvaluated()
			s.evalError = e
			s.hasError = true
			s.evalEnv = jobEnvelope{}
			s.evalStack = nil
			s.evalList = nil
			if sc := s.scc.find(); sc != nil && sc != ownerSCC {
				if sc.root.status != moduleEvaluating {
					sc.setError(e)
					sc.reject(cx, sc.evalError)
				}
			}
		}
		if owner == m || owner.status != moduleEvaluating {
			ownerSCC.setError(e)
			ownerSCC.reject(cx, ownerSCC.evalError)
		}
		for _, s := range stack {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			parents := s.asyncParents
			s.asyncParents = nil
			rejectErr := e
			if sc := s.scc.find(); sc != nil && sc.hasError {
				rejectErr = sc.evalError
			}
			for _, parent := range parents {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				cx.asyncModuleExecutionRejected(parent, rejectErr)
			}
		}
	} else if owner == m && m.asyncOrder <= 0 {
		ownerSCC.resolve(cx)
	}
	return promise
}

func (m *Module) evaluationPromise() storage.Value {
	return m.ensureSCC().promise()
}

// activeCycleRoot finds the earliest active member of m's component, including
// requests not yet visited. The second result is the first member on the
// importer's stack, or nil if the importer is outside the component.
func (e *moduleEvaluations) activeCycleRoot(cx *ExecutionContext, m, importer *Module) (*Module, *Module) {
	// A host callback can start another evaluation without an import edge.
	// Follow the requests from m, then trace the reverse edges to find
	// which of the reachable modules also have a path back to m.
	parents := map[*Module][]*Module{m: nil}
	work := []*Module{m}
	rootIndex := (*m.evalStack)[0].dfsIndex
	cache := &asyncDepsCache{
		rootIndex: rootIndex,
		entries:   map[*Module][]*Module{},
	}
	var pacer poll.Pacer
	for len(work) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		s := work[len(work)-1]
		work = work[:len(work)-1]
		list := s.evalList
		if s.status == moduleLinked {
			list = s.evaluationList(cx, rootIndex, cache)
		}
		for _, d := range list {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			if !d.isCyclic() || d.status == moduleEvaluatingAsync || d.status == moduleEvaluated {
				continue
			}
			if _, seen := parents[d]; !seen {
				work = append(work, d)
			}
			parents[d] = append(parents[d], s)
		}
	}

	// The import edge already gives importer a path to m.
	_, backEdge := parents[importer]
	root := m
	var localRoot *Module
	work = append(work, m)
	for len(work) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		s := work[len(work)-1]
		work = work[:len(work)-1]
		if s.status == moduleEvaluating {
			if s.dfsIndex < root.dfsIndex {
				root = s
			}
			if backEdge && s.evalStack == importer.evalStack {
				if localRoot == nil || s.dfsIndex < localRoot.dfsIndex {
					localRoot = s
				}
			}
		}
		work = append(work, parents[s]...)
		delete(parents, s)
	}
	return root, localRoot
}

// joinActiveCycle moves a completed component of a reentrant evaluation
// next to its outer root, below any unrelated frames still running there.
func (e *moduleEvaluations) joinActiveCycle(cx *ExecutionContext, m, root *Module) {
	stack := m.evalStack
	start := slices.Index(*stack, m)
	members := (*stack)[start:]
	*stack = (*stack)[:start]
	outer := root.evalStack
	at := slices.Index(*outer, root) + 1
	*outer = slices.Insert(*outer, at, members...)
	if m.asyncOrder > 0 && e.joinedAsync == nil {
		e.joinedAsync = make(map[*Module]*Module)
	}
	target := root.ensureSCC()
	var pacer poll.Pacer
	for i, s := range members {
		cx.PollAt(int64(i))
		pacer.Steps(cx, modulePollStep)
		// A back edge to m can precede the assignment of its async order.
		// Every subsequent importer enters the component through m.
		if m.asyncOrder > 0 {
			e.joinedAsync[s] = m
		}
		s.evalStack = outer
		s.dfsAncestorIndex = root.dfsIndex
		s.attachSCC(target)
	}
}

type moduleEvaluationFrame struct {
	m         *Module
	i         int // index of the next dependency in m.evalList
	asyncDeps map[*Module]bool
}

func (f *moduleEvaluationFrame) waitForModule(e *moduleEvaluations, dep *Module) {
	// Distinct imports can resolve to the same cycle root or joined component.
	if len(f.m.evalList) > 1 {
		if f.asyncDeps[dep] {
			return
		}
		if f.asyncDeps == nil {
			f.asyncDeps = make(map[*Module]bool)
		}
		f.asyncDeps[dep] = true
	}
	f.m.pendingAsyncDeps++
	dep.asyncParents = append(dep.asyncParents, f.m)
	if e.nestedModules != nil {
		if e.waitingOn == nil {
			e.waitingOn = make(map[*Module][]*Module)
		}
		e.waitingOn[f.m] = append(e.waitingOn[f.m], dep)
	}
}

// innerModuleEvaluation implements InnerModuleEvaluation for the module root.
// ok is false when the evaluation throws, and the result is the exception then.
func (cx *ExecutionContext) innerModuleEvaluation(root *Module, stack *[]*Module) (storage.Value, bool) {
	var frames []moduleEvaluationFrame
	// enter starts the evaluation of the module m. It returns m's [[EvaluationError]] and false
	// when m was evaluated with an error, and reports in its last result whether it pushed a
	// frame for m.
	enter := func(m *Module) (storage.Value, bool, bool) {
		if !m.isCyclic() {
			return storage.Undefined, true, false
		}
		switch m.status {
		case moduleEvaluatingAsync, moduleEvaluated:
			// A synchronous reentrant evaluation shares the outer cycle's error.
			if m.asyncOrder == asyncOrderUnset {
				if c := m.scc.find(); c != nil && c.hasError {
					return c.evalError, false, false
				}
			}
			if m.hasError {
				return m.evalError, false, false
			}
			return storage.Undefined, true, false
		case moduleEvaluating:
			return storage.Undefined, true, false
		}
		m.status = moduleEvaluating
		if cx.moduleEvaluations.asyncDeps != nil {
			if _, stale := cx.moduleEvaluations.asyncDeps.entries[m]; stale {
				cx.moduleEvaluations.asyncDeps = nil
			}
		}
		m.dfsIndex = cx.moduleEvaluations.dfsIndex
		m.dfsAncestorIndex = m.dfsIndex
		cx.moduleEvaluations.dfsIndex++
		if root.dfsIndex != 0 {
			if cx.moduleEvaluations.nestedModules == nil {
				cx.moduleEvaluations.nestedModules = make(map[*Module]bool)
			}
			cx.moduleEvaluations.nestedModules[m] = true
		}
		m.pendingAsyncDeps = 0
		m.evalEnv = cx.contextJobEnvelope(&m.ref.realm.context)
		m.evalStack = stack
		*stack = append(*stack, m)
		if cx.moduleEvaluations.asyncDeps == nil || cx.moduleEvaluations.asyncDeps.rootIndex != root.dfsIndex {
			cx.moduleEvaluations.asyncDeps = &asyncDepsCache{
				rootIndex: root.dfsIndex,
				entries:   map[*Module][]*Module{},
			}
		}
		m.evalList = m.evaluationList(cx, root.dfsIndex, cx.moduleEvaluations.asyncDeps)
		frames = append(frames, moduleEvaluationFrame{
			m: m,
		})
		return storage.Undefined, true, true
	}
	// after continues the importer after the evaluation of its requested module dep.
	after := func(f *moduleEvaluationFrame, dep *Module) (storage.Value, bool) {
		if !dep.isCyclic() {
			return storage.Undefined, true
		}
		m := f.m
		if dep.status == moduleEvaluating {
			if dep.evalStack == stack {
				m.dfsAncestorIndex = min(m.dfsAncestorIndex, dep.dfsAncestorIndex)
			} else {
				root, localRoot := cx.moduleEvaluations.activeCycleRoot(cx, dep, m)
				if localRoot == nil {
					// The outer cycle may still discover an async dependency.
					f.waitForModule(&cx.moduleEvaluations, root)
					return storage.Undefined, true
				}
				// Keep the local members together until the first one returns.
				m.dfsAncestorIndex = min(m.dfsAncestorIndex, localRoot.dfsIndex)
				target := root.ensureSCC()
				m.attachSCC(target)
				localRoot.attachSCC(target)
			}
			if joined := cx.moduleEvaluations.joinedAsync[dep]; joined != nil {
				dep = joined
			}
		} else {
			if c := dep.scc.find(); c != nil {
				if c.hasError {
					return c.evalError, false
				}
				dep = c.root
			} else if dep.hasError {
				return dep.evalError, false
			}
		}
		if dep.asyncOrder > 0 {
			f.waitForModule(&cx.moduleEvaluations, dep)
		}
		return storage.Undefined, true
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
		if top.i < len(m.evalList) {
			dep := m.evalList[top.i]
			top.i++
			e, ok, pushed := enter(dep)
			if !ok {
				return e, false
			}
			if pushed {
				continue
			}
			if e, ok := after(top, dep); !ok {
				return e, false
			}
			continue
		}
		frames = frames[:len(frames)-1]
		if m.pendingAsyncDeps > 0 || m.node.Code().HasTLA {
			m.asyncOrder = cx.moduleEvaluations.nextAsyncOrder()
			if m.pendingAsyncDeps == 0 {
				cx.executeAsyncModule(m)
			}
		} else if e, ok := cx.Completion(func() {
			cx.Call(m.fn, storage.Undefined)
		}); !ok {
			return e, false
		}
		if m.dfsAncestorIndex == m.dfsIndex {
			if outerRoot := m.cycleRoot(); outerRoot != nil && outerRoot.evalStack != stack {
				cx.moduleEvaluations.joinActiveCycle(cx, m, outerRoot)
			} else {
				target := m.ensureSCC()
				for {
					cx.PollStep()
					pacer.Steps(cx, modulePollStep)
					s := (*stack)[len(*stack)-1]
					*stack = (*stack)[:len(*stack)-1]
					s.evalStack = nil
					s.evalList = nil
					s.attachSCC(target)
					if s.asyncOrder <= 0 && len(s.asyncParents) > 0 {
						// A synchronous root can have importers on a reentrant stack.
						cx.asyncModuleExecutionFulfilled(s)
					} else if s.asyncOrder <= 0 {
						s.markEvaluated()
						s.evalEnv = jobEnvelope{}
					} else {
						s.status = moduleEvaluatingAsync
					}
					if s == m {
						if m.asyncOrder <= 0 && m != root {
							target.resolve(cx)
						}
						break
					}
				}
			}
		}
		if n := len(frames); n > 0 {
			if e, ok := after(&frames[n-1], m); !ok {
				return e, false
			}
		}
	}
	return storage.Undefined, true
}

// minListedSet is the length from which evaluationList checks for duplicates in a set.
const minListedSet = 16

// evaluationList returns the modules that the evaluation of m evaluates first: those that it
// requests, except that a source-phase import contributes none and a deferred import
// contributes only the asynchronous transitive dependencies of the deferred module.
func (m *Module) evaluationList(cx *ExecutionContext, rootIndex int, cache *asyncDepsCache) []*Module {
	var list []*Module
	// listed holds the modules of list once it is long.
	var listed map[*Module]bool
	add := func(dep *Module) {
		if listed == nil && len(list) < minListedSet {
			if !slices.Contains(list, dep) {
				list = append(list, dep)
			}
			return
		}
		if listed == nil {
			listed = make(map[*Module]bool, 2*len(list))
			for _, m := range list {
				listed[m] = true
			}
		}
		if !listed[dep] {
			listed[dep] = true
			list = append(list, dep)
		}
	}
	var pacer poll.Pacer
	for i, r := range m.node.Code().Requests {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		dep := m.node.Requested()[i].Module()
		switch r.Phase {
		case bytecode.PhaseDefer:
			for _, d := range dep.asyncTransitiveDependencies(cx, rootIndex, cache) {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				add(d)
			}
		case bytecode.PhaseSource:
		default:
			add(dep)
		}
	}
	return list
}

// isSCCEvaluated implements IsModuleSCCEvaluated.
func (m *Module) isSCCEvaluated() bool {
	if c := m.scc.find(); c != nil {
		return c.isEvaluated()
	}
	return m.status == moduleEvaluated
}

// isAsyncActive reports whether an unevaluated cyclic module m should be collected directly
// as an asynchronous dependency during GatherAsynchronousTransitiveDependencies.
func (e *moduleEvaluations) isAsyncActive(cx *ExecutionContext, m *Module) bool {
	if m.node.Code().HasTLA {
		return true
	}
	if m.status != moduleEvaluating && m.status != moduleEvaluatingAsync && m.status != moduleEvaluated && m.asyncOrder <= 0 {
		return false
	}
	// A non-TLA module entered during a reentrant evaluation that depends on an
	// active enclosing evaluation can form a wait cycle if collected directly.
	// Follow its requested modules in that case, while preserving independent
	// active reentrant dependencies.
	if e != nil && e.nestedModules[m] && e.reachesEnclosingEval(cx, m) {
		return false
	}
	return true
}

// reachesEnclosingEval reports whether a nested non-TLA module m depends on an
// active enclosing evaluation.
func (e *moduleEvaluations) reachesEnclosingEval(cx *ExecutionContext, m *Module) bool {
	ownStack := m.evalStack
	ownRootIndex := -1
	if ownStack != nil {
		ownRootIndex = (*ownStack)[0].dfsIndex
		if ownRootIndex == 0 {
			return false
		}
	}
	seen := map[*Module]bool{m: true}
	work := []*Module{m}
	var pacer poll.Pacer
	push := func(dep *Module) bool {
		if !dep.isCyclic() || dep.isSCCEvaluated() {
			return false
		}
		if dep.status == moduleEvaluating && dep.evalStack != nil {
			if ownStack == nil {
				return true
			}
			if dep.evalStack != ownStack && (*dep.evalStack)[0].dfsIndex < ownRootIndex {
				return true
			}
		}
		if !seen[dep] {
			seen[dep] = true
			work = append(work, dep)
		}
		return false
	}
	for len(work) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		u := work[len(work)-1]
		work = work[:len(work)-1]
		if root := u.cycleRoot(); root != nil && root != u {
			if push(root) {
				return true
			}
		}
		for _, dep := range e.waitingOn[u] {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			if push(dep) {
				return true
			}
		}
		switch u.status {
		case moduleEvaluating:
			for _, dep := range u.evalList {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				if push(dep) {
					return true
				}
			}
		case moduleLinked:
			for i, r := range u.node.Code().Requests {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				if r.Phase == bytecode.PhaseSource {
					continue
				}
				if push(u.node.Requested()[i].Module()) {
					return true
				}
			}
		}
	}
	return false
}

// asyncTransitiveDependencies implements GatherAsynchronousTransitiveDependencies as amended by
// https://github.com/tc39/proposal-defer-import-eval/pull/97.
func (m *Module) asyncTransitiveDependencies(cx *ExecutionContext, rootIndex int, cache *asyncDepsCache) []*Module {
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
	if cx.moduleEvaluations.isAsyncActive(cx, m) {
		return []*Module{m}
	}
	if cache != nil && cache.rootIndex == rootIndex {
		if m.status == moduleLinked {
			if cached, ok := cache.entries[m]; ok {
				return cached
			}
		}
	} else {
		cache = nil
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
	appendUnique := func(f *frame, dep *Module) {
		if f.resSet == nil && len(f.res) < minListedSet {
			if !slices.Contains(f.res, dep) {
				f.res = append(f.res, dep)
			}
			return
		}
		if f.resSet == nil {
			f.resSet = make(map[*Module]bool, 2*len(f.res))
			for _, d := range f.res {
				f.resSet[d] = true
			}
		}
		if !f.resSet[dep] {
			f.resSet[dep] = true
			f.res = append(f.res, dep)
		}
	}
	var pacer poll.Pacer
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

	state := map[*Module]uint8{m: stateVisiting}
	frames := []frame{{
		m:       m,
		noCache: m.status != moduleLinked,
	}}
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
			if cx.moduleEvaluations.isAsyncActive(cx, dep) {
				if dep.status == moduleEvaluating {
					top.noCache = true
				}
				appendUnique(top, dep)
				continue
			}
			if dep.status == moduleLinked && cache != nil {
				if cached, ok := cache.entries[dep]; ok {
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
			state[dep] = stateVisiting
			frames = append(frames, frame{
				m:       dep,
				noCache: dep.status != moduleLinked,
			})
			continue
		}
		finished := *top
		frames = frames[:len(frames)-1]
		state[finished.m] = stateDone
		if !finished.noCache && cache != nil {
			cache.entries[finished.m] = finished.res
		}
		if len(frames) == 0 {
			return finished.res
		}
		parent := &frames[len(frames)-1]
		if finished.noCache {
			parent.noCache = true
		}
		mergeRes(parent, finished.res)
	}
	return nil
}

// readyForSyncExecution implements ReadyForSyncExecution as amended by
// https://github.com/tc39/proposal-defer-import-eval/pull/97.
func (m *Module) readyForSyncExecution(cx *ExecutionContext) bool {
	seen := map[*Module]bool{}
	work := []*modulegraph.Node[*Module]{&m.node}
	var pacer poll.Pacer
	for len(work) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		mod := work[len(work)-1].Module()
		work = work[:len(work)-1]
		if seen[mod] || !mod.isCyclic() {
			continue
		}
		seen[mod] = true
		if mod.isSCCEvaluated() {
			continue
		}
		if mod.status != moduleLinked || mod.node.Code().HasTLA {
			return false
		}
		for i, dep := range mod.node.Requested() {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			if mod.node.Code().Requests[i].Phase != bytecode.PhaseSource {
				work = append(work, dep)
			}
		}
	}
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
	p := cx.evaluateModule(m).RawObject()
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
	if cx.Interrupted() {
		cx.Poll()
	}
	mcx := &m.ref.realm.context
	p := mcx.callAsync(m.fn, storage.Undefined, nil)
	mcx.addReaction(p.RawObject(), &pendingReaction{
		action: reactionAction{
			kind:   reactionModule,
			module: m,
		},
		env: cx.contextJobEnvelope(mcx),
	})
}

// asyncModuleExecutionFulfilled implements AsyncModuleExecutionFulfilled.
func (cx *ExecutionContext) asyncModuleExecutionFulfilled(m *Module) {
	if m.status == moduleEvaluated {
		return
	}
	cx.moduleEvaluations.asyncDeps = nil
	m.asyncOrder = asyncOrderDone
	m.markEvaluated()
	m.evalEnv = jobEnvelope{}
	if c := m.scc.find(); c != nil && c.root == m {
		c.resolve(cx)
	}

	// GatherAvailableAncestors, looping if a synchronous ancestor's execution
	// reentrantly adds new asyncParents while its body runs.
	wakeRoots := []*Module{m}
	var pacer poll.Pacer
	for len(wakeRoots) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		var execList []*Module
		inList := map[*Module]bool{}
		walkedParents := map[*Module]int{}
		work := wakeRoots
		wakeRoots = nil
		for len(work) > 0 {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			mod := work[len(work)-1]
			work = work[:len(work)-1]
			parents := mod.asyncParents
			walkedParents[mod] = len(parents)
			if mod.status == moduleEvaluated || mod.asyncOrder == asyncOrderDone {
				mod.asyncParents = nil
			}
			for _, p := range parents {
				cx.PollStep()
				pacer.Steps(cx, modulePollStep)
				if inList[p] || p.hasError || p.asyncOrder == asyncOrderDone {
					continue
				}
				if c := p.scc.find(); c != nil && c.hasError {
					p.pendingAsyncDeps--
					if p.pendingAsyncDeps == 0 {
						p.asyncOrder = asyncOrderDone
						p.evalEnv = jobEnvelope{}
						if p.evalStack == nil {
							p.markEvaluated()
						}
						work = append(work, p)
					}
					continue
				}
				// A reentrant importer can receive its order before its dependency.
				// Keep the execution list in dependency order, including transitive parents.
				if p.asyncOrder < mod.asyncOrder {
					p.asyncOrder = cx.moduleEvaluations.nextAsyncOrder()
				}
				p.pendingAsyncDeps--
				if p.pendingAsyncDeps == 0 {
					execList = append(execList, p)
					inList[p] = true
					if !p.node.Code().HasTLA {
						work = append(work, p)
					}
				}
			}
		}
		slices.SortFunc(execList, func(a, b *Module) int {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			return cmp.Compare(a.asyncOrder, b.asyncOrder)
		})
		for _, p := range execList {
			cx.PollStep()
			pacer.Steps(cx, modulePollStep)
			switch {
			case p.status == moduleEvaluated:
				// An error of an earlier module in the list rejected it.
			case p.node.Code().HasTLA:
				env := p.evalEnv
				env.enter(func(pcx *ExecutionContext) {
					pcx.executeAsyncModule(p)
				})
			default:
				var e storage.Value
				var ok bool
				env := p.evalEnv
				env.enter(func(pcx *ExecutionContext) {
					e, ok = pcx.Completion(func() {
						pcx.Call(p.fn, storage.Undefined)
					})
				})
				if !ok {
					cx.asyncModuleExecutionRejected(p, e)
					continue
				}
				p.asyncOrder = asyncOrderDone
				p.evalEnv = jobEnvelope{}
				if p.evalStack == nil {
					p.markEvaluated()
					if c := p.scc.find(); c != nil && c.root == p {
						c.resolve(cx)
					}
				}
				walked := walkedParents[p]
				if len(p.asyncParents) > walked {
					p.asyncParents = p.asyncParents[walked:]
					wakeRoots = append(wakeRoots, p)
				} else {
					p.asyncParents = nil
				}
			}
		}
	}
}

// asyncModuleExecutionRejected implements AsyncModuleExecutionRejected.
func (cx *ExecutionContext) asyncModuleExecutionRejected(m *Module, e storage.Value) {
	cx.moduleEvaluations.asyncDeps = nil
	type frame struct {
		m *Module
		i int
	}
	var frames []frame
	reject := func(m *Module) {
		if m.status == moduleEvaluated {
			return
		}
		m.evalError = e
		m.hasError = true
		m.markEvaluated()
		m.asyncOrder = asyncOrderDone
		m.evalEnv = jobEnvelope{}
		// The promise of a module is rejected before those of the modules that wait for it.
		if c := m.scc.find(); c != nil && c.root == m {
			c.setError(e)
			c.reject(cx, c.evalError)
		}
		frames = append(frames, frame{m: m})
	}
	reject(m)
	var pacer poll.Pacer
	for len(frames) > 0 {
		cx.PollStep()
		pacer.Steps(cx, modulePollStep)
		top := &frames[len(frames)-1]
		if top.i < len(top.m.asyncParents) {
			p := top.m.asyncParents[top.i]
			top.i++
			reject(p)
			continue
		}
		top.m.asyncParents = nil
		frames = frames[:len(frames)-1]
	}
}

// evaluateAll evaluates the modules and returns a promise that is fulfilled when all of them
// are, as PerformPromiseAll does for their promises.
func (cx *ExecutionContext) evaluateAll(modules []*Module) storage.Value {
	c := cx.newIntrinsicCapability()
	if len(modules) == 0 {
		cx.ResolveCapability(c, storage.Undefined)
		return storage.RawObjectValue(c.promise)
	}
	// Evaluation can enqueue jobs that must precede even the first reaction.
	promises := make([]*storage.Object, len(modules))
	for i, m := range modules {
		cx.PollAt(int64(i))
		promises[i] = cx.evaluateModule(m).RawObject()
	}
	remaining := len(promises)
	for i, p := range promises {
		cx.PollAt(int64(i))
		cx.addNativeReaction(p, func(cx *ExecutionContext, v storage.Value, rejected bool) {
			if rejected {
				cx.RejectCapability(c, v)
				return
			}
			if remaining--; remaining == 0 {
				cx.ResolveCapability(c, storage.Undefined)
			}
		})
	}
	return storage.RawObjectValue(c.promise)
}
