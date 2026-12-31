// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

// This file holds the weak collections, WeakRef and FinalizationRegistry.

// NewWeakMapObject returns a WeakMap object without entries with the prototype proto.
func (cx *ExecutionContext) NewWeakMapObject(proto *heap.Object) *heap.Object {
	return heap.NewObjectWithState(heap.RealmShapeFor(cx.realmPart, proto), heap.ClassWeakMap, heap.NewWeakTable())
}

// NewWeakSetObject returns a WeakSet object without entries with the prototype proto.
func (cx *ExecutionContext) NewWeakSetObject(proto *heap.Object) *heap.Object {
	return heap.NewObjectWithState(heap.RealmShapeFor(cx.realmPart, proto), heap.ClassWeakSet, heap.NewWeakTable())
}

// NewWeakRefObject returns a WeakRef object with the prototype proto whose target is v,
// for which CanBeHeldWeakly must hold.
func (cx *ExecutionContext) NewWeakRefObject(proto *heap.Object, v heap.Value) *heap.Object {
	return heap.NewObjectWithState(heap.RealmShapeFor(cx.realmPart, proto), heap.ClassWeakRef, weak.Make(heap.ValueRawObject(v)))
}

// FinalizationRegistry is the state of a FinalizationRegistry object.
type FinalizationRegistry struct {
	self weak.Pointer[FinalizationRegistry]

	// callback is the [[CleanupCallback]].
	callback *heap.Object

	// env is the job envelope captured when the registry was created, used to resolve
	// the cleanup job's realm and as its fallback context.
	env jobEnvelope

	queue *finalizationQueue

	// cells are the registrations by their identifiers.
	cells poll.PeakMap[uint64, *finalizationCell]

	// cleanups tracks the targets and tokens registered by this registry with queue.
	// It outlives the registry so queue can release its references when the registry is collected.
	cleanups *cellCleanups

	// targets maps a target to the identifiers of its cells.
	targets poll.PeakMap[weak.Pointer[heap.Object], []uint64]

	// tokens maps an unregister token to the identifiers of its cells.
	tokens poll.PeakMap[weak.Pointer[heap.Object], []uint64]

	lastID uint64
}

const (
	// minShrinkMapPeak is the peak entry count below which FinalizationRegistry maps are not reallocated to shrink.
	minShrinkMapPeak = 64

	// maxIdleDeadCells is the slice capacity up to which finalizationQueue keeps its dead-target backing array.
	maxIdleDeadCells = 1024
)

// finalizationCell is a record of the [[Cells]] of a FinalizationRegistry.
type finalizationCell struct {
	target      weak.Pointer[heap.Object]
	targetIndex int
	held        heap.Value
	token       weak.Pointer[heap.Object]
	hasToken    bool

	// tokenIndex is the index of the cell in the identifiers of the cells of its token.
	tokenIndex int
}

// cellCleanups tracks the targets and tokens registered by a FinalizationRegistry with its
// finalizationQueue. It holds no strong reference to the registry so the registry can be collected.
// All fields except reg are protected by finalizationQueue.mu.
type cellCleanups struct {
	reg        weak.Pointer[FinalizationRegistry]
	regCleanup runtime.Cleanup
	targets    poll.PeakMap[weak.Pointer[heap.Object], struct{}]
	tokens     poll.PeakMap[weak.Pointer[heap.Object], struct{}]
}

// finalizationQueue deduplicates runtime.AddCleanup per target and per unregister token across
// all FinalizationRegistry objects of an agent and queues collected targets and tokens.
// The cleanup goroutine of the Go runtime adds to it, and the agent takes from it.
type finalizationQueue struct {
	pending    atomic.Bool
	mailbox    weak.Pointer[mailbox]
	deadTokens cleanupChannel[weak.Pointer[heap.Object]]

	mu         sync.Mutex
	discarded  bool
	registries poll.PeakMap[*cellCleanups, struct{}]
	targets    dedupCleanupTable[weak.Pointer[heap.Object], *cellCleanups]
	tokens     dedupCleanupTable[weak.Pointer[heap.Object], *cellCleanups]
	dead       poll.ShiftQueue[weak.Pointer[heap.Object]]

	// Agent-owned state for draining the currently active dead target across registries.
	activeTarget      weak.Pointer[heap.Object]
	activeTargetEntry *cleanupEntry[*cellCleanups]

	// Agent-owned state for draining dead unregister tokens across registries.
	pendingDeadTokens    []weak.Pointer[heap.Object]
	activeDeadToken      weak.Pointer[heap.Object]
	activeDeadTokenEntry *cleanupEntry[*cellCleanups]
}

func (q *finalizationQueue) register(c *cellCleanups, regCleanup runtime.Cleanup) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.discarded {
		return
	}
	c.regCleanup = regCleanup
	q.registries.Set(c, struct{}{})
}

func (q *finalizationQueue) addTarget(targetObj *heap.Object, tw weak.Pointer[heap.Object], c *cellCleanups) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.discarded {
		return
	}
	q.targets.add(tw, c, &c.targets, func() runtime.Cleanup {
		return runtime.AddCleanup(targetObj, func(w weak.Pointer[heap.Object]) {
			q.push(w)
		}, tw)
	})
}

func (q *finalizationQueue) addToken(tokenObj *heap.Object, w weak.Pointer[heap.Object], c *cellCleanups) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.discarded {
		return
	}
	q.tokens.add(w, c, &c.tokens, func() runtime.Cleanup {
		return runtime.AddCleanup(tokenObj, func(w weak.Pointer[heap.Object]) {
			q.deadTokens.push(w)
		}, w)
	})
}

func (q *finalizationQueue) detachTarget(tw weak.Pointer[heap.Object], c *cellCleanups) (runtime.Cleanup, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.targets.detach(tw, c, &c.targets)
}

func (q *finalizationQueue) shrinkTarget(poller poll.Poller, tw weak.Pointer[heap.Object], c *cellCleanups) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.targets.shrink(poller, tw, &c.targets, minShrinkMapPeak)
}

func (q *finalizationQueue) detachToken(w weak.Pointer[heap.Object], c *cellCleanups) (runtime.Cleanup, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.tokens.detach(w, c, &c.tokens)
}

func (q *finalizationQueue) shrinkToken(poller poll.Poller, w weak.Pointer[heap.Object], c *cellCleanups) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.tokens.shrink(poller, w, &c.tokens, minShrinkMapPeak)
}

func (q *finalizationQueue) detachCellToken(c *cellCleanups, w weak.Pointer[heap.Object]) {
	q.mu.Lock()
	defer q.mu.Unlock()
	c.tokens.Delete(w)
}

func (q *finalizationQueue) shrinkCellTokens(poller poll.Poller, c *cellCleanups) {
	q.mu.Lock()
	defer q.mu.Unlock()
	c.tokens.ShrinkIfNeeded(poller, minShrinkMapPeak)
}

func (q *finalizationQueue) detachRegistry(c *cellCleanups) []runtime.Cleanup {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.registries.Has(c) {
		return nil
	}
	q.registries.Delete(c)
	q.registries.ShrinkIfNeeded(poll.Noop{}, minShrinkMapPeak)
	var toStop []runtime.Cleanup
	toStop = q.targets.detachOwner(c, &c.targets, minShrinkMapPeak, toStop)
	toStop = q.tokens.detachOwner(c, &c.tokens, minShrinkMapPeak, toStop)
	return toStop
}

func (q *finalizationQueue) collectRegistry(c *cellCleanups) {
	//ekuma:bounded-loop runs on Go runtime.Cleanup goroutine after GC with no execution context
	for _, cleanup := range q.detachRegistry(c) {
		cleanup.Stop()
	}
}

func (q *finalizationQueue) detachAll() []runtime.Cleanup {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.discarded = true
	//ekuma:bounded-alloc VM teardown runs under mutex without a poller
	toStop := make([]runtime.Cleanup, 0, q.registries.Len()+q.targets.len()+q.tokens.len())
	//ekuma:bounded-loop runs during agent.Discard when the VM is already unusable
	for c := range q.registries.All() {
		toStop = append(toStop, c.regCleanup)
		c.targets.Reset()
		c.tokens.Reset()
	}
	toStop = q.targets.drainCleanups(toStop)
	toStop = q.tokens.drainCleanups(toStop)
	q.registries.Reset()
	q.dead.Reset()
	q.deadTokens.close()
	q.pending.Store(false)
	return toStop
}

func (q *finalizationQueue) discard() {
	q.activeTarget = weak.Pointer[heap.Object]{}
	q.activeTargetEntry = nil
	q.pendingDeadTokens = nil
	q.activeDeadToken = weak.Pointer[heap.Object]{}
	q.activeDeadTokenEntry = nil
	//ekuma:bounded-loop runs during agent.Discard when the VM is already unusable
	for _, cleanup := range q.detachAll() {
		cleanup.Stop()
	}
}

func (q *finalizationQueue) push(w weak.Pointer[heap.Object]) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.discarded {
		return
	}
	q.dead.Push(poll.Noop{}, w)
	q.pending.Store(true)
	if mb := q.mailbox.Value(); mb != nil {
		mb.poke()
	}
}

func (q *finalizationQueue) takeTokenEntry(w weak.Pointer[heap.Object]) *cleanupEntry[*cellCleanups] {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.tokens.take(w)
}

func (q *finalizationQueue) shrinkTokenEntries(poller poll.Poller) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.tokens.shrinkEntries(poller, minShrinkMapPeak)
}

func (q *finalizationQueue) takeTargetEntry(tw weak.Pointer[heap.Object]) *cleanupEntry[*cellCleanups] {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.targets.take(tw)
}

func (q *finalizationQueue) shrinkTargetEntries(poller poll.Poller) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.targets.shrinkEntries(poller, minShrinkMapPeak)
}

func (q *finalizationQueue) drainDeadTokens(poller poll.Poller) {
	if q.activeDeadTokenEntry == nil && len(q.pendingDeadTokens) == 0 && !q.deadTokens.isPending() {
		return
	}
	var pacer poll.Pacer
	for {
		if q.activeDeadTokenEntry != nil {
			w := q.activeDeadToken
			entry := q.activeDeadTokenEntry
			if entry.owners.Len() == 0 {
				q.activeDeadToken = weak.Pointer[heap.Object]{}
				q.activeDeadTokenEntry = nil
				continue
			}
			for c := range entry.owners.All() {
				pacer.Step(poller)
				if r := c.reg.Value(); r != nil {
					r.removeDeadToken(poller, w)
				}
				q.detachCellToken(c, w)
				entry.owners.Delete(c)
				if entry.owners.Len() == 0 {
					q.activeDeadToken = weak.Pointer[heap.Object]{}
					q.activeDeadTokenEntry = nil
				}
				q.shrinkCellTokens(poller, c)
			}
			continue
		}
		pacer.Step(poller)
		if len(q.pendingDeadTokens) == 0 {
			if !q.deadTokens.isPending() {
				pacer.Flush(poller)
				return
			}
			q.pendingDeadTokens = q.deadTokens.take()
			if len(q.pendingDeadTokens) == 0 {
				pacer.Flush(poller)
				return
			}
		}
		last := len(q.pendingDeadTokens) - 1
		w := q.pendingDeadTokens[last]
		if w.Value() != nil {
			q.pendingDeadTokens[last] = weak.Pointer[heap.Object]{}
			q.pendingDeadTokens = q.pendingDeadTokens[:last]
			if last == 0 {
				q.pendingDeadTokens = nil
			}
			continue
		}
		entry := q.takeTokenEntry(w)
		q.pendingDeadTokens[last] = weak.Pointer[heap.Object]{}
		q.pendingDeadTokens = q.pendingDeadTokens[:last]
		if last == 0 {
			q.pendingDeadTokens = nil
		}
		if entry != nil && entry.owners.Len() > 0 {
			q.activeDeadToken = w
			q.activeDeadTokenEntry = entry
		}
		q.shrinkTokenEntries(poller)
	}
}

func (q *finalizationQueue) pop() (weak.Pointer[heap.Object], bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	w, ok := q.dead.Pop(poll.Noop{}, maxIdleDeadCells)
	if !ok {
		q.pending.Store(false)
		return weak.Pointer[heap.Object]{}, false
	}
	if q.dead.IsEmpty() {
		q.pending.Store(false)
	}
	return w, true
}

func (q *finalizationQueue) nextDeadCell(poller poll.Poller) (*FinalizationRegistry, uint64, *finalizationCell, bool) {
	var pacer poll.Pacer
	for {
		pacer.Step(poller)
		if q.activeTargetEntry != nil {
			for c := range q.activeTargetEntry.owners.All() {
				pacer.Step(poller)
				r := c.reg.Value()
				if r == nil {
					q.activeTargetEntry.owners.Delete(c)
					continue
				}
				ids := r.targets.At(q.activeTarget)
				if len(ids) == 0 {
					q.activeTargetEntry.owners.Delete(c)
					continue
				}
				id := ids[len(ids)-1]
				pacer.Flush(poller)
				return r, id, r.cells.At(id), true
			}
			q.activeTarget = weak.Pointer[heap.Object]{}
			q.activeTargetEntry = nil
		}
		tw, ok := q.pop()
		if !ok {
			pacer.Flush(poller)
			return nil, 0, nil, false
		}
		if tw.Value() != nil {
			continue
		}
		entry := q.takeTargetEntry(tw)
		if entry != nil && entry.owners.Len() > 0 {
			q.activeTarget = tw
			q.activeTargetEntry = entry
		}
		q.shrinkTargetEntries(poller)
	}
}

// NewFinalizationRegistryObject returns a FinalizationRegistry object with the prototype proto
// and the cleanup callback callback.
func (cx *ExecutionContext) NewFinalizationRegistryObject(proto *heap.Object, callback *heap.Object) *heap.Object {
	poll.BeforeAllocFor[FinalizationRegistry](cx, 1)
	poll.BeforeAllocFor[cellCleanups](cx, 1)
	if cx.finalization == nil {
		cx.finalization = &finalizationQueue{
			mailbox: weak.Make(&cx.mailbox),
		}
		cx.finalization.deadTokens.init(&cx.mailbox)
	}
	cleanups := &cellCleanups{}
	r := &FinalizationRegistry{
		callback: callback,
		env:      cx.currentJobEnvelope(),
		queue:    cx.finalization,
		cleanups: cleanups,
	}
	r.self = weak.Make(r)
	cleanups.reg = r.self
	q := cx.finalization
	q.register(cleanups, runtime.AddCleanup(r, func(c *cellCleanups) {
		q.collectRegistry(c)
	}, cleanups))
	return heap.NewObjectWithState(heap.RealmShapeFor(cx.realmPart, proto), heap.ClassFinalizationRegistry, r)
}

// FinalizationRegistryData returns the state of the FinalizationRegistry object v,
// or nil when v is not a FinalizationRegistry object.
func FinalizationRegistryData(v heap.Value) *FinalizationRegistry {
	if v.IsObject() && heap.ObjectClass(heap.ValueRawObject(v)) == heap.ClassFinalizationRegistry {
		return heap.ObjectExtState(heap.ValueRawObject(v)).(*FinalizationRegistry)
	}
	return nil
}

// Register adds a cell with the target target, the held value held and the unregister
// token token. target, and token unless it is undefined, must be values for which
// CanBeHeldWeakly holds.
func (r *FinalizationRegistry) Register(poller poll.Poller, target, held, token heap.Value) {
	r.queue.drainDeadTokens(poller)
	targetObj := heap.ValueRawObject(target)
	tw := weak.Make(targetObj)
	var tokenObj *heap.Object
	var w weak.Pointer[heap.Object]
	var ids []uint64
	var tokenExists bool
	if !token.IsUndefined() {
		tokenObj = heap.ValueRawObject(token)
		w = weak.Make(tokenObj)
		ids, tokenExists = r.tokens.Get(w)
	}
	tids, targetExists := r.targets.Get(tw)

	// Charge potential allocations before mutating r so an interruption leaves r unchanged.
	poll.BeforeAllocFor[finalizationCell](poller, 1)
	if !token.IsUndefined() {
		if len(ids) == cap(ids) {
			poll.BeforeAllocFor[uint64](poller, max(1, cap(ids)*2))
		}
		if !tokenExists {
			r.tokens.BeforeSet(poller)
		}
	}
	if len(tids) == cap(tids) {
		poll.BeforeAllocFor[uint64](poller, max(1, cap(tids)*2))
	}
	if !targetExists {
		r.targets.BeforeSet(poller)
	}
	r.cells.BeforeSet(poller)
	if !token.IsUndefined() && len(ids) == cap(ids) {
		poll.BeforeAllocFor[uint64](poller, max(1, cap(ids)*2))
	}
	if len(tids) == cap(tids) {
		poll.BeforeAllocFor[uint64](poller, max(1, cap(tids)*2))
	}

	r.lastID++
	id := r.lastID
	c := &finalizationCell{
		target: tw,
		held:   held,
	}
	q := r.queue
	if !token.IsUndefined() {
		c.token = w
		c.hasToken = true
		c.tokenIndex = len(ids)
		r.tokens.Set(w, append(ids, id))
		if !tokenExists {
			q.addToken(tokenObj, w, r.cleanups)
		}
	}
	c.targetIndex = len(tids)
	r.targets.Set(tw, append(tids, id))
	if !targetExists {
		q.addTarget(targetObj, tw, r.cleanups)
	}
	r.cells.Set(id, c)
}

// Unregister removes the cells whose unregister token is token and reports whether there was any.
// token must be a value for which CanBeHeldWeakly holds. poller, which may be nil, is called now
// and then over many cells and may stop the removal by panicking, leaving the cells that were
// not removed yet.
func (r *FinalizationRegistry) Unregister(poller poll.Poller, token heap.Value) bool {
	r.queue.drainDeadTokens(poller)
	w := weak.Make(heap.ValueRawObject(token))
	ids, ok := r.tokens.Get(w)
	if !ok {
		return false
	}
	var pacer poll.Pacer
	for i, id := range slices.Backward(ids) {
		pacer.Step(poller)
		var hasCell bool
		var target weak.Pointer[heap.Object]
		var targetIDs []uint64
		var targetEmpty bool
		if c, ok := r.cells.Get(id); ok {
			hasCell = true
			target = c.target
			r.cells.Delete(id)
			targetIDs, targetEmpty = r.detachCellTarget(id, c)
			if targetEmpty {
				if cleanup, stop := r.queue.detachTarget(target, r.cleanups); stop {
					cleanup.Stop()
				}
			}
		}
		if i == 0 {
			r.tokens.Delete(w)
			if cleanup, stop := r.queue.detachToken(w, r.cleanups); stop {
				cleanup.Stop()
			}
		} else {
			r.tokens.Set(w, ids[:i])
		}
		if hasCell {
			if targetEmpty {
				r.queue.shrinkTarget(poller, target, r.cleanups)
			} else {
				r.shrinkTargetIDs(poller, target, targetIDs)
			}
		}
	}
	pacer.Flush(poller)
	r.queue.shrinkToken(poller, w, r.cleanups)
	r.cells.ShrinkIfNeeded(poller, minShrinkMapPeak)
	r.targets.ShrinkIfNeeded(poller, minShrinkMapPeak)
	r.tokens.ShrinkIfNeeded(poller, minShrinkMapPeak)
	return true
}

// removeDeadToken detaches a collected unregister token from its live cells and drops its entry.
func (r *FinalizationRegistry) removeDeadToken(poller poll.Poller, w weak.Pointer[heap.Object]) {
	ids, ok := r.tokens.Get(w)
	if !ok {
		return
	}
	if len(ids) == 0 {
		r.tokens.Delete(w)
		r.tokens.ShrinkIfNeeded(poller, minShrinkMapPeak)
		return
	}
	var pacer poll.Pacer
	for i, id := range slices.Backward(ids) {
		pacer.Step(poller)
		if c, ok := r.cells.Get(id); ok {
			c.hasToken = false
			c.token = weak.Pointer[heap.Object]{}
			c.tokenIndex = 0
		}
		if i == 0 {
			r.tokens.Delete(w)
		} else {
			r.tokens.Set(w, ids[:i])
		}
	}
	pacer.Flush(poller)
	r.tokens.ShrinkIfNeeded(poller, minShrinkMapPeak)
}

func (r *FinalizationRegistry) detachCellTarget(id uint64, c *finalizationCell) ([]uint64, bool) {
	ids := r.targets.At(c.target)
	last := len(ids) - 1
	if moved := ids[last]; moved != id {
		ids[c.targetIndex] = moved
		r.cells.At(moved).targetIndex = c.targetIndex
	}
	ids[last] = 0
	if last == 0 {
		r.targets.Delete(c.target)
		return nil, true
	}
	ids = ids[:last]
	r.targets.Set(c.target, ids)
	return ids, false
}

func (r *FinalizationRegistry) shrinkTargetIDs(poller poll.Poller, target weak.Pointer[heap.Object], ids []uint64) {
	r.targets.Set(target, poll.ShrinkSlice(poller, ids, minShrinkMapPeak))
}

func (r *FinalizationRegistry) shrinkTokenIDs(poller poll.Poller, token weak.Pointer[heap.Object], ids []uint64) {
	r.tokens.Set(token, poll.ShrinkSlice(poller, ids, minShrinkMapPeak))
}

// remove removes the cell id, whose target was collected.
func (r *FinalizationRegistry) remove(poller poll.Poller, id uint64, c *finalizationCell) {
	r.cells.Delete(id)
	targetIDs, targetEmpty := r.detachCellTarget(id, c)
	if targetEmpty {
		if cleanup, stop := r.queue.detachTarget(c.target, r.cleanups); stop {
			cleanup.Stop()
		}
	}
	var tokenIDs []uint64
	var tokenEmpty bool
	if c.hasToken {
		// The last cell of the token takes the place of the removed one.
		ids := r.tokens.At(c.token)
		last := len(ids) - 1
		if moved := ids[last]; moved != id {
			ids[c.tokenIndex] = moved
			r.cells.At(moved).tokenIndex = c.tokenIndex
		}
		ids[last] = 0
		if last == 0 {
			r.tokens.Delete(c.token)
			tokenEmpty = true
			if cleanup, stop := r.queue.detachToken(c.token, r.cleanups); stop {
				cleanup.Stop()
			}
		} else {
			tokenIDs = ids[:last]
			r.tokens.Set(c.token, tokenIDs)
		}
	}
	if targetEmpty {
		r.queue.shrinkTarget(poller, c.target, r.cleanups)
	} else {
		r.shrinkTargetIDs(poller, c.target, targetIDs)
	}
	if c.hasToken {
		if tokenEmpty {
			r.queue.shrinkToken(poller, c.token, r.cleanups)
			r.tokens.ShrinkIfNeeded(poller, minShrinkMapPeak)
		} else {
			r.shrinkTokenIDs(poller, c.token, tokenIDs)
		}
	}
	r.targets.ShrinkIfNeeded(poller, minShrinkMapPeak)
	r.cells.ShrinkIfNeeded(poller, minShrinkMapPeak)
}

// finalizationPending reports whether a target or unregister token of a FinalizationRegistry may
// have been collected without being processed yet.
func (ag *agent) finalizationPending() bool {
	q := ag.finalization
	return q != nil && (q.pending.Load() || q.deadTokens.isPending() || len(q.pendingDeadTokens) > 0 || q.activeDeadTokenEntry != nil || q.activeTargetEntry != nil)
}

// runFinalizationCleanups calls the cleanup callbacks for the targets that were collected,
// and reports whether any callback ran.
func (cx *ExecutionContext) runFinalizationCleanups() bool {
	if !cx.finalizationPending() {
		return false
	}
	q := cx.finalization
	q.drainDeadTokens(cx)
	ran := false
	for {
		if heap.PollerInterrupted(&cx.space.Poller) {
			cx.Poll()
		}
		r, id, c, ok := q.nextDeadCell(cx)
		if !ok {
			return ran
		}
		r.remove(cx, id, c)
		cleanupEnv := r.env.forCallback(r.callback)
		if !cleanupEnv.runIfAttached(func(jobCx *ExecutionContext) {
			if !jobCx.protect(func() {
				jobCx.Call(r.callback, heap.Undefined, c.held)
			}) {
				thrown := jobCx.takeThrown()
				jobCx.reportUncaughtException(thrown, jobCx.thrownAt)
			}
		}) {
			continue
		}
		ran = true
		cx.ResumeInterruption()
		heap.SpaceClearKeptObjects(cx.space)
		cx.clearStale()
		if !cx.jobs.isEmpty() || cx.hasPendingNotifications() {
			return true
		}
	}
}
