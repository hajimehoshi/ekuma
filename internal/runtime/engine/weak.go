// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"maps"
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
	cells map[uint64]*finalizationCell

	// cleanups tracks the targets and tokens registered by this registry with queue.
	// It outlives the registry so queue can release its references when the registry is collected.
	cleanups *cellCleanups

	// targets maps a target to the identifiers of its cells.
	targets map[weak.Pointer[heap.Object]][]uint64

	// tokens maps an unregister token to the identifiers of its cells.
	tokens map[weak.Pointer[heap.Object]][]uint64

	peakCells   int
	peakTargets int
	peakTokens  int
	lastID      uint64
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
	reg         weak.Pointer[FinalizationRegistry]
	regCleanup  runtime.Cleanup
	targets     map[weak.Pointer[heap.Object]]struct{}
	targetsPeak int
	tokens      map[weak.Pointer[heap.Object]]struct{}
	tokensPeak  int
}

// cleanupEntry holds the single runtime.Cleanup for a target or unregister token shared across
// registries in an agent. Guarded by finalizationQueue.mu.
type cleanupEntry struct {
	cleanup    runtime.Cleanup
	registries map[*cellCleanups]struct{}
	peak       int
}

// finalizationQueue deduplicates runtime.AddCleanup per target and per unregister token across
// all FinalizationRegistry objects of an agent and queues collected targets and tokens.
// The cleanup goroutine of the Go runtime adds to it, and the agent takes from it.
type finalizationQueue struct {
	pending       atomic.Bool
	tokensPending atomic.Bool
	mailbox       weak.Pointer[mailbox]

	mu             sync.Mutex
	discarded      bool
	registries     map[*cellCleanups]struct{}
	registriesPeak int
	targets        map[weak.Pointer[heap.Object]]*cleanupEntry
	targetsPeak    int
	tokens         map[weak.Pointer[heap.Object]]*cleanupEntry
	tokensPeak     int
	dead           []weak.Pointer[heap.Object]
	head           int
	oversizedDead  bool
	deadTokens     []weak.Pointer[heap.Object]

	// Agent-owned state for draining the currently active dead target across registries.
	activeTarget weak.Pointer[heap.Object]
	activeRegs   []*cellCleanups
}

func shrinkFinalizationMap[K comparable, V any](p poll.Poller, m map[K]V, peak *int) map[K]V {
	n := len(m)
	if !poll.ShouldShrinkMap(n, *peak, minShrinkMapPeak) {
		return m
	}
	m = poll.ShrinkMap(p, m, *peak, minShrinkMapPeak)
	*peak = n
	return m
}

// shrinkGCMap shrinks a map during Go runtime.AddCleanup where no poller exists.
func shrinkGCMap[K comparable, V any](m map[K]V, peak *int) map[K]V {
	n := len(m)
	if !poll.ShouldShrinkMap(n, *peak, minShrinkMapPeak) {
		return m
	}
	if n == 0 {
		*peak = 0
		return nil
	}
	dst := make(map[K]V, n)
	maps.Copy(dst, m)
	*peak = n
	return dst
}

func (q *finalizationQueue) register(c *cellCleanups, regCleanup runtime.Cleanup) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.discarded {
		return
	}
	c.regCleanup = regCleanup
	if q.registries == nil {
		q.registries = map[*cellCleanups]struct{}{}
	}
	q.registries[c] = struct{}{}
	if len(q.registries) > q.registriesPeak {
		q.registriesPeak = len(q.registries)
	}
}

func (q *finalizationQueue) addTarget(targetObj *heap.Object, tw weak.Pointer[heap.Object], c *cellCleanups) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.discarded {
		return
	}
	if c.targets == nil {
		c.targets = map[weak.Pointer[heap.Object]]struct{}{}
	}
	c.targets[tw] = struct{}{}
	if len(c.targets) > c.targetsPeak {
		c.targetsPeak = len(c.targets)
	}
	if q.targets == nil {
		q.targets = map[weak.Pointer[heap.Object]]*cleanupEntry{}
	}
	e := q.targets[tw]
	if e == nil {
		e = &cleanupEntry{
			cleanup: runtime.AddCleanup(targetObj, func(w weak.Pointer[heap.Object]) {
				q.push(w)
			}, tw),
			registries: map[*cellCleanups]struct{}{
				c: {},
			},
			peak: 1,
		}
		q.targets[tw] = e
		if len(q.targets) > q.targetsPeak {
			q.targetsPeak = len(q.targets)
		}
		return
	}
	e.registries[c] = struct{}{}
	if len(e.registries) > e.peak {
		e.peak = len(e.registries)
	}
}

func (q *finalizationQueue) addToken(tokenObj *heap.Object, w weak.Pointer[heap.Object], c *cellCleanups) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.discarded {
		return
	}
	if c.tokens == nil {
		c.tokens = map[weak.Pointer[heap.Object]]struct{}{}
	}
	c.tokens[w] = struct{}{}
	if len(c.tokens) > c.tokensPeak {
		c.tokensPeak = len(c.tokens)
	}
	if q.tokens == nil {
		q.tokens = map[weak.Pointer[heap.Object]]*cleanupEntry{}
	}
	e := q.tokens[w]
	if e == nil {
		e = &cleanupEntry{
			cleanup: runtime.AddCleanup(tokenObj, func(w weak.Pointer[heap.Object]) {
				q.pushToken(w)
			}, w),
			registries: map[*cellCleanups]struct{}{
				c: {},
			},
			peak: 1,
		}
		q.tokens[w] = e
		if len(q.tokens) > q.tokensPeak {
			q.tokensPeak = len(q.tokens)
		}
		return
	}
	e.registries[c] = struct{}{}
	if len(e.registries) > e.peak {
		e.peak = len(e.registries)
	}
}

func (q *finalizationQueue) detachTarget(poller poll.Poller, tw weak.Pointer[heap.Object], c *cellCleanups) (runtime.Cleanup, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(c.targets, tw)
	c.targets = shrinkFinalizationMap(poller, c.targets, &c.targetsPeak)
	e := q.targets[tw]
	if e == nil {
		return runtime.Cleanup{}, false
	}
	delete(e.registries, c)
	if len(e.registries) == 0 {
		delete(q.targets, tw)
		q.targets = shrinkFinalizationMap(poller, q.targets, &q.targetsPeak)
		return e.cleanup, true
	}
	e.registries = shrinkFinalizationMap(poller, e.registries, &e.peak)
	return runtime.Cleanup{}, false
}

func (q *finalizationQueue) removeTarget(poller poll.Poller, tw weak.Pointer[heap.Object], c *cellCleanups) {
	if cleanup, stop := q.detachTarget(poller, tw, c); stop {
		cleanup.Stop()
	}
}

func (q *finalizationQueue) detachToken(poller poll.Poller, w weak.Pointer[heap.Object], c *cellCleanups) (runtime.Cleanup, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(c.tokens, w)
	c.tokens = shrinkFinalizationMap(poller, c.tokens, &c.tokensPeak)
	e := q.tokens[w]
	if e == nil {
		return runtime.Cleanup{}, false
	}
	delete(e.registries, c)
	if len(e.registries) == 0 {
		delete(q.tokens, w)
		q.tokens = shrinkFinalizationMap(poller, q.tokens, &q.tokensPeak)
		return e.cleanup, true
	}
	e.registries = shrinkFinalizationMap(poller, e.registries, &e.peak)
	return runtime.Cleanup{}, false
}

func (q *finalizationQueue) removeToken(poller poll.Poller, w weak.Pointer[heap.Object], c *cellCleanups) {
	if cleanup, stop := q.detachToken(poller, w, c); stop {
		cleanup.Stop()
	}
}

func (q *finalizationQueue) deleteCellToken(poller poll.Poller, c *cellCleanups, w weak.Pointer[heap.Object]) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(c.tokens, w)
	c.tokens = shrinkFinalizationMap(poller, c.tokens, &c.tokensPeak)
}

func (q *finalizationQueue) detachRegistry(c *cellCleanups) []runtime.Cleanup {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, ok := q.registries[c]; !ok {
		return nil
	}
	delete(q.registries, c)
	q.registries = shrinkGCMap(q.registries, &q.registriesPeak)
	var toStop []runtime.Cleanup
	for tw := range c.targets {
		e := q.targets[tw]
		if e == nil {
			continue
		}
		delete(e.registries, c)
		if len(e.registries) == 0 {
			delete(q.targets, tw)
			toStop = append(toStop, e.cleanup)
		} else {
			e.registries = shrinkGCMap(e.registries, &e.peak)
		}
	}
	c.targets = nil
	c.targetsPeak = 0
	q.targets = shrinkGCMap(q.targets, &q.targetsPeak)
	for w := range c.tokens {
		e := q.tokens[w]
		if e == nil {
			continue
		}
		delete(e.registries, c)
		if len(e.registries) == 0 {
			delete(q.tokens, w)
			toStop = append(toStop, e.cleanup)
		} else {
			e.registries = shrinkGCMap(e.registries, &e.peak)
		}
	}
	c.tokens = nil
	c.tokensPeak = 0
	q.tokens = shrinkGCMap(q.tokens, &q.tokensPeak)
	return toStop
}

func (q *finalizationQueue) collectRegistry(c *cellCleanups) {
	for _, cleanup := range q.detachRegistry(c) {
		cleanup.Stop()
	}
}

func (q *finalizationQueue) detachAll() []runtime.Cleanup {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.discarded = true
	toStop := make([]runtime.Cleanup, 0, len(q.registries)+len(q.targets)+len(q.tokens))
	for c := range q.registries {
		toStop = append(toStop, c.regCleanup)
		c.targets = nil
		c.targetsPeak = 0
		c.tokens = nil
		c.tokensPeak = 0
	}
	for _, e := range q.targets {
		toStop = append(toStop, e.cleanup)
	}
	for _, e := range q.tokens {
		toStop = append(toStop, e.cleanup)
	}
	q.registries = nil
	q.registriesPeak = 0
	q.targets = nil
	q.targetsPeak = 0
	q.tokens = nil
	q.tokensPeak = 0
	q.dead = nil
	q.head = 0
	q.oversizedDead = false
	q.deadTokens = nil
	q.pending.Store(false)
	q.tokensPending.Store(false)
	return toStop
}

func (q *finalizationQueue) discard() {
	q.activeTarget = weak.Pointer[heap.Object]{}
	q.activeRegs = nil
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
	q.dead = append(q.dead, w)
	q.pending.Store(true)
	if mb := q.mailbox.Value(); mb != nil {
		mb.poke()
	}
}

func (q *finalizationQueue) pushToken(w weak.Pointer[heap.Object]) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.discarded {
		return
	}
	q.deadTokens = append(q.deadTokens, w)
	q.tokensPending.Store(true)
	if mb := q.mailbox.Value(); mb != nil {
		mb.poke()
	}
}

func (q *finalizationQueue) takeDeadTokens() []weak.Pointer[heap.Object] {
	q.mu.Lock()
	defer q.mu.Unlock()
	tokens := q.deadTokens
	q.deadTokens = nil
	q.tokensPending.Store(false)
	return tokens
}

func (q *finalizationQueue) takeTokenEntry(poller poll.Poller, w weak.Pointer[heap.Object]) *cleanupEntry {
	q.mu.Lock()
	defer q.mu.Unlock()
	e := q.tokens[w]
	if e == nil {
		return nil
	}
	delete(q.tokens, w)
	q.tokens = shrinkFinalizationMap(poller, q.tokens, &q.tokensPeak)
	return e
}

func (q *finalizationQueue) takeTargetEntry(poller poll.Poller, tw weak.Pointer[heap.Object]) *cleanupEntry {
	q.mu.Lock()
	defer q.mu.Unlock()
	e := q.targets[tw]
	if e == nil {
		return nil
	}
	delete(q.targets, tw)
	q.targets = shrinkFinalizationMap(poller, q.targets, &q.targetsPeak)
	return e
}

func (q *finalizationQueue) drainDeadTokens(poller poll.Poller) {
	if !q.tokensPending.Load() {
		return
	}
	var pacer poll.Pacer
	for _, w := range q.takeDeadTokens() {
		pacer.Step(poller)
		if w.Value() != nil {
			continue
		}
		entry := q.takeTokenEntry(poller, w)
		if entry == nil {
			continue
		}
		for c := range entry.registries {
			pacer.Step(poller)
			q.deleteCellToken(poller, c, w)
			if r := c.reg.Value(); r != nil {
				r.removeDeadToken(poller, w)
			}
		}
	}
}

func (q *finalizationQueue) pop() (weak.Pointer[heap.Object], bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.head == len(q.dead) {
		q.pending.Store(false)
		return weak.Pointer[heap.Object]{}, false
	}
	w := q.dead[q.head]
	q.dead[q.head] = weak.Pointer[heap.Object]{}
	q.head++
	if q.head == len(q.dead) {
		if q.oversizedDead || cap(q.dead) > maxIdleDeadCells {
			q.dead = nil
			q.oversizedDead = false
		} else {
			q.dead = q.dead[:0]
		}
		q.head = 0
	} else if q.head >= maxIdleDeadCells && q.head*2 >= len(q.dead) {
		// The backing array exceeds the idle limit even if only a small
		// suffix remains visible. Release it when the queue drains.
		q.oversizedDead = true
		q.dead = q.dead[q.head:]
		q.head = 0
	}
	return w, true
}

func (q *finalizationQueue) nextDeadCell(poller poll.Poller) (*FinalizationRegistry, uint64, *finalizationCell, bool) {
	var pacer poll.Pacer
	for {
		pacer.Step(poller)
		for len(q.activeRegs) > 0 {
			pacer.Step(poller)
			last := len(q.activeRegs) - 1
			c := q.activeRegs[last]
			r := c.reg.Value()
			if r == nil {
				q.activeRegs[last] = nil
				q.activeRegs = q.activeRegs[:last]
				continue
			}
			ids := r.targets[q.activeTarget]
			if len(ids) == 0 {
				q.activeRegs[last] = nil
				q.activeRegs = q.activeRegs[:last]
				continue
			}
			id := ids[len(ids)-1]
			return r, id, r.cells[id], true
		}
		q.activeTarget = weak.Pointer[heap.Object]{}
		q.activeRegs = nil
		tw, ok := q.pop()
		if !ok {
			return nil, 0, nil, false
		}
		if tw.Value() != nil {
			continue
		}
		entry := q.takeTargetEntry(poller, tw)
		if entry == nil || len(entry.registries) == 0 {
			continue
		}
		q.activeTarget = tw
		q.activeRegs = poll.MakeSliceCap[*cellCleanups](poller, 0, len(entry.registries))
		for c := range entry.registries {
			pacer.Step(poller)
			q.activeRegs = append(q.activeRegs, c)
		}
	}
}

// NewFinalizationRegistryObject returns a FinalizationRegistry object with the prototype proto
// and the cleanup callback callback.
func (cx *ExecutionContext) NewFinalizationRegistryObject(proto *heap.Object, callback *heap.Object) *heap.Object {
	if cx.finalization == nil {
		cx.finalization = &finalizationQueue{
			mailbox:    weak.Make(&cx.mailbox),
			registries: map[*cellCleanups]struct{}{},
		}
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
	r.lastID++
	id := r.lastID
	targetObj := heap.ValueRawObject(target)
	tw := weak.Make(targetObj)
	c := &finalizationCell{
		target: tw,
		held:   held,
	}
	q := r.queue
	if !token.IsUndefined() {
		tokenObj := heap.ValueRawObject(token)
		w := weak.Make(tokenObj)
		c.token = w
		c.hasToken = true
		if r.tokens == nil {
			r.tokens = map[weak.Pointer[heap.Object]][]uint64{}
		}
		ids, exists := r.tokens[w]
		c.tokenIndex = len(ids)
		r.tokens[w] = append(ids, id)
		if !exists {
			q.addToken(tokenObj, w, r.cleanups)
			if len(r.tokens) > r.peakTokens {
				r.peakTokens = len(r.tokens)
			}
		}
	}
	if r.targets == nil {
		r.targets = map[weak.Pointer[heap.Object]][]uint64{}
	}
	tids, exists := r.targets[tw]
	c.targetIndex = len(tids)
	r.targets[tw] = append(tids, id)
	if !exists {
		q.addTarget(targetObj, tw, r.cleanups)
		if len(r.targets) > r.peakTargets {
			r.peakTargets = len(r.targets)
		}
	}
	if r.cells == nil {
		r.cells = map[uint64]*finalizationCell{}
	}
	r.cells[id] = c
	if len(r.cells) > r.peakCells {
		r.peakCells = len(r.cells)
	}
}

// Unregister removes the cells whose unregister token is token and reports whether there was any.
// token must be a value for which CanBeHeldWeakly holds. poller, which may be nil, is called now
// and then over many cells and may stop the removal by panicking, leaving the cells that were
// not removed yet.
func (r *FinalizationRegistry) Unregister(poller poll.Poller, token heap.Value) bool {
	r.queue.drainDeadTokens(poller)
	w := weak.Make(heap.ValueRawObject(token))
	ids, ok := r.tokens[w]
	if !ok {
		return false
	}
	var pacer poll.Pacer
	for i, id := range slices.Backward(ids) {
		pacer.Step(poller)
		if c, ok := r.cells[id]; ok {
			r.removeCellTarget(poller, id, c)
			delete(r.cells, id)
		}
		r.tokens[w] = ids[:i]
	}
	delete(r.tokens, w)
	r.queue.removeToken(poller, w, r.cleanups)
	r.shrinkCells(poller)
	r.shrinkTargets(poller)
	r.shrinkTokens(poller)
	return true
}

// removeDeadToken detaches a collected unregister token from its live cells and drops its entry.
func (r *FinalizationRegistry) removeDeadToken(poller poll.Poller, w weak.Pointer[heap.Object]) {
	ids, ok := r.tokens[w]
	if !ok {
		return
	}
	var pacer poll.Pacer
	for i, id := range slices.Backward(ids) {
		pacer.Step(poller)
		if c, ok := r.cells[id]; ok {
			c.hasToken = false
			c.token = weak.Pointer[heap.Object]{}
			c.tokenIndex = 0
		}
		r.tokens[w] = ids[:i]
	}
	delete(r.tokens, w)
	r.shrinkTokens(poller)
}

func (r *FinalizationRegistry) removeCellTarget(poller poll.Poller, id uint64, c *finalizationCell) {
	ids := r.targets[c.target]
	last := len(ids) - 1
	if moved := ids[last]; moved != id {
		ids[c.targetIndex] = moved
		r.cells[moved].targetIndex = c.targetIndex
	}
	ids[last] = 0
	if last == 0 {
		delete(r.targets, c.target)
		r.queue.removeTarget(poller, c.target, r.cleanups)
	} else {
		r.targets[c.target] = poll.ShrinkSlice(poller, ids[:last], minShrinkMapPeak)
	}
}

// remove removes the cell id, whose target was collected.
func (r *FinalizationRegistry) remove(poller poll.Poller, id uint64, c *finalizationCell) {
	delete(r.cells, id)
	r.removeCellTarget(poller, id, c)
	if c.hasToken {
		// The last cell of the token takes the place of the removed one.
		ids := r.tokens[c.token]
		last := len(ids) - 1
		if moved := ids[last]; moved != id {
			ids[c.tokenIndex] = moved
			r.cells[moved].tokenIndex = c.tokenIndex
		}
		ids[last] = 0
		if last == 0 {
			delete(r.tokens, c.token)
			r.queue.removeToken(poller, c.token, r.cleanups)
			r.shrinkTokens(poller)
		} else {
			r.tokens[c.token] = poll.ShrinkSlice(poller, ids[:last], minShrinkMapPeak)
		}
	}
	r.shrinkTargets(poller)
	r.shrinkCells(poller)
}

func (r *FinalizationRegistry) shrinkCells(p poll.Poller) {
	n := len(r.cells)
	if !poll.ShouldShrinkMap(n, r.peakCells, minShrinkMapPeak) {
		return
	}
	r.cells = poll.ShrinkMap(p, r.cells, r.peakCells, minShrinkMapPeak)
	r.peakCells = n
}

func (r *FinalizationRegistry) shrinkTargets(p poll.Poller) {
	n := len(r.targets)
	if !poll.ShouldShrinkMap(n, r.peakTargets, minShrinkMapPeak) {
		return
	}
	r.targets = poll.ShrinkMap(p, r.targets, r.peakTargets, minShrinkMapPeak)
	r.peakTargets = n
}

func (r *FinalizationRegistry) shrinkTokens(p poll.Poller) {
	n := len(r.tokens)
	if !poll.ShouldShrinkMap(n, r.peakTokens, minShrinkMapPeak) {
		return
	}
	r.tokens = poll.ShrinkMap(p, r.tokens, r.peakTokens, minShrinkMapPeak)
	r.peakTokens = n
}

// finalizationPending reports whether a target or unregister token of a FinalizationRegistry may
// have been collected without being processed yet.
func (ag *agent) finalizationPending() bool {
	q := ag.finalization
	return q != nil && (q.pending.Load() || q.tokensPending.Load() || len(q.activeRegs) > 0)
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
		if !cx.jobs.isEmpty() || !cx.mailbox.isEmpty() {
			return true
		}
	}
}
