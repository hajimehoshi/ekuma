// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package waiterlist provides lists of waiters that refer to the waiters weakly.
package waiterlist

import (
	"maps"
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// metrics.Read makes a local sample escape. Share one sample under the
// lock so an epoch check does not itself allocate, and fall back to the
// last cached epoch under contention so concurrent callers do not serialize.
var (
	gcSampleMu    sync.Mutex
	cachedGCEpoch atomic.Uint32
	gcSample      = [1]metrics.Sample{
		{
			Name: "/gc/cycles/total:gc-cycles",
		},
	}
)

// currentGCEpoch returns the number of completed GC cycles plus one.
func currentGCEpoch() uint32 {
	if gcSampleMu.TryLock() {
		defer gcSampleMu.Unlock()
		metrics.Read(gcSample[:])
		ep := uint32(gcSample[0].Value.Uint64()) + 1
		cachedGCEpoch.Store(ep)
		return ep
	}
	if ep := cachedGCEpoch.Load(); ep != 0 {
		return ep
	}
	return currentGCEpochLocked()
}

func currentGCEpochLocked() uint32 {
	gcSampleMu.Lock()
	defer gcSampleMu.Unlock()
	metrics.Read(gcSample[:])
	ep := uint32(gcSample[0].Value.Uint64()) + 1
	cachedGCEpoch.Store(ep)
	return ep
}

func gcCyclesElapsedAt(lastEpoch, curEpoch uint32) bool {
	return int32(curEpoch-lastEpoch) >= 2
}

const (
	// minFullSweep is half the smallest number of additions at which Add starts a sweep pass.
	minFullSweep = 32

	// minCompactPeak is the smallest peak map length at which compact shrinks a sparse map.
	minCompactPeak = 64

	// sweepStepBudget is the maximum number of nodes inspected per incremental sweep step.
	sweepStepBudget = 64

	// compactStepBudget is the maximum number of map entries migrated per incremental compact step.
	compactStepBudget = 16
)

// Waiter is a waiter with the data of its user, which is in at most one list.
type Waiter[T any] struct {
	// Data is the data of the user.
	Data T

	node *node[T]
}

// node is an intrusive doubly-linked list entry referring weakly to a Waiter.
// Each node belongs to both its per-index FIFO list and the global sweep list.
type node[T any] struct {
	w        weak.Pointer[Waiter[T]]
	sequence uint64
	index    int
	list     *list[T]

	prev    *node[T]
	next    *node[T]
	allPrev *node[T]
	allNext *node[T]
}

// list is a FIFO doubly-linked list of waiter nodes for a single index.
type list[T any] struct {
	head  *node[T]
	tail  *node[T]
	count int
}

// indexMap maps byte indices to per-index waiter lists with incremental O(1) compaction.
type indexMap[T any] struct {
	cur     map[int]*list[T]
	old     map[int]*list[T]
	peak    int
	curPeak int
}

func (m *indexMap[T]) finishCompaction() {
	m.old = nil
	if len(m.cur) == 0 {
		m.cur = nil
		m.peak = 0
		m.curPeak = 0
		return
	}
	m.peak = max(m.curPeak, len(m.cur))
	m.curPeak = 0
}

func (m *indexMap[T]) at(index int) *list[T] {
	if l := m.cur[index]; l != nil {
		return l
	}
	if m.old != nil {
		if l := m.old[index]; l != nil {
			delete(m.old, index)
			if m.cur == nil {
				m.cur = map[int]*list[T]{}
			}
			m.cur[index] = l
			if len(m.cur) > m.curPeak {
				m.curPeak = len(m.cur)
			}
			if len(m.old) == 0 {
				m.finishCompaction()
			}
			return l
		}
	}
	return nil
}

func (m *indexMap[T]) set(index int, l *list[T]) {
	if m.cur == nil {
		m.cur = map[int]*list[T]{}
	}
	m.cur[index] = l
	if m.old != nil {
		if len(m.cur) > m.curPeak {
			m.curPeak = len(m.cur)
		}
		delete(m.old, index)
		if len(m.old) == 0 {
			m.finishCompaction()
		}
		return
	}
	if len(m.cur) > m.peak {
		m.peak = len(m.cur)
	}
}

func (m *indexMap[T]) delete(index int) {
	delete(m.cur, index)
	if m.old != nil {
		delete(m.old, index)
		if len(m.old) == 0 {
			m.finishCompaction()
		}
	}
}

func (m *indexMap[T]) len() int {
	return len(m.cur) + len(m.old)
}

func (m *indexMap[T]) allocated() bool {
	return m.cur != nil || m.old != nil
}

func (m *indexMap[T]) compactStep(budget int) {
	n := m.len()
	if n == 0 {
		m.cur = nil
		m.old = nil
		m.peak = 0
		m.curPeak = 0
		return
	}
	if m.old == nil {
		if m.peak <= minCompactPeak || n > (m.peak-1)/4 {
			return
		}
		if n <= minCompactPeak {
			next := make(map[int]*list[T], n)
			//ekuma:bounded-stdlib bounded by minCompactPeak (64)
			maps.Copy(next, m.cur)
			m.cur = next
			m.peak = n
			return
		}
		m.old = m.cur
		m.cur = map[int]*list[T]{}
		m.curPeak = 0
	}
	moved := 0
	//ekuma:bounded-loop bounded by compactStepBudget
	for k, v := range m.old {
		delete(m.old, k)
		m.cur[k] = v
		moved++
		if moved >= budget {
			break
		}
	}
	if len(m.cur) > m.curPeak {
		m.curPeak = len(m.cur)
	}
	if len(m.old) == 0 {
		m.finishCompaction()
	}
}

func (m *indexMap[T]) compactAll() {
	n := m.len()
	if n == 0 {
		m.cur = nil
		m.old = nil
		m.peak = 0
		m.curPeak = 0
		return
	}
	if m.old == nil && (m.peak <= minCompactPeak || n > (m.peak-1)/4) {
		return
	}
	//ekuma:bounded-alloc explicit full sweep outside hot path
	next := make(map[int]*list[T], n)
	//ekuma:bounded-stdlib explicit full sweep outside hot path
	maps.Copy(next, m.cur)
	//ekuma:bounded-stdlib explicit full sweep outside hot path
	maps.Copy(next, m.old)
	m.cur = next
	m.old = nil
	m.peak = n
	m.curPeak = 0
}

// BeforeAdd charges p for the allocations that [Lists.Add] may perform for one waiter.
// Callers that guard [Lists] with a mutex should call BeforeAdd before acquiring the lock.
func BeforeAdd[T any](p poll.Poller) {
	poll.BeforeAllocFor[node[T]](p, 1)
	poll.BeforeAllocFor[list[T]](p, 1)
	poll.BeforeAllocFor[struct {
		key   int
		value *list[T]
	}](p, 1)
}

// Lists holds waiter lists by index, which do not keep their waiters from being collected, and must
// not be used concurrently except for MarkNeedsSweep.
type Lists[T any] struct {
	lists indexMap[T]

	allHead *node[T]
	allTail *node[T]

	sweepCur       *node[T]
	sweepMaxSeq    uint64
	addsSinceSweep int
	totalListed    int
	lastSweptTotal int
	lastSweepEpoch uint32
	needsSweep     atomic.Bool
	sequence       uint64
}

// MarkNeedsSweep requests a sweep at the next list operation.
func (s *Lists[T]) MarkNeedsSweep() { s.needsSweep.Store(true) }

func (s *Lists[T]) maybeStartSweep(checkPeriodic bool) {
	if s.sweepCur != nil {
		return
	}
	if s.needsSweep.Load() {
		s.needsSweep.Store(false)
		s.startSweepPass()
		return
	}
	if !checkPeriodic {
		return
	}
	threshold := 2 * max(s.lastSweptTotal, minFullSweep)
	if s.addsSinceSweep < threshold {
		return
	}
	if ep := currentGCEpoch(); gcCyclesElapsedAt(s.lastSweepEpoch, ep) {
		s.startSweepPass()
	} else {
		s.addsSinceSweep = threshold - minFullSweep
	}
}

func (s *Lists[T]) finishSweep() {
	s.sweepCur = nil
	s.lastSweptTotal = s.totalListed
	s.lastSweepEpoch = currentGCEpoch()
	s.addsSinceSweep = 0
}

func (s *Lists[T]) startSweepPass() {
	if s.allHead == nil {
		s.finishSweep()
		return
	}
	s.sweepCur = s.allHead
	s.sweepMaxSeq = s.sequence
	s.addsSinceSweep = 0
}

func (s *Lists[T]) sweepStep(budget int) {
	if s.sweepCur == nil {
		return
	}
	//ekuma:bounded-loop bounded by budget under Atomics mutex lock
	for steps := 0; steps < budget && s.sweepCur != nil; steps++ {
		n := s.sweepCur
		if n.sequence > s.sweepMaxSeq {
			s.sweepCur = nil
			break
		}
		s.sweepCur = n.allNext
		if n.w.Value() == nil {
			s.unlinkNode(n)
		}
	}
	if s.sweepCur == nil {
		s.finishSweep()
	}
}

func (s *Lists[T]) unlinkNode(n *node[T]) {
	l := n.list
	if n.prev != nil {
		n.prev.next = n.next
	} else {
		l.head = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	} else {
		l.tail = n.prev
	}
	l.count--
	if l.count == 0 {
		s.lists.delete(n.index)
	}

	finishedSweep := false
	if s.sweepCur == n {
		s.sweepCur = n.allNext
		if s.sweepCur == nil || s.sweepCur.sequence > s.sweepMaxSeq {
			finishedSweep = true
		}
	}
	if n.allPrev != nil {
		n.allPrev.allNext = n.allNext
	} else {
		s.allHead = n.allNext
	}
	if n.allNext != nil {
		n.allNext.allPrev = n.allPrev
	} else {
		s.allTail = n.allPrev
	}

	n.prev = nil
	n.next = nil
	n.allPrev = nil
	n.allNext = nil
	n.list = nil
	s.noteRemoved(1)
	if finishedSweep {
		s.finishSweep()
	}
}

// Add adds w, which must not be in any list, at the end of the list of index.
func (s *Lists[T]) Add(index int, w *Waiter[T]) {
	s.maybeStartSweep(true)
	s.sweepStep(sweepStepBudget)
	s.lists.compactStep(compactStepBudget)

	l := s.lists.at(index)
	if l == nil {
		l = &list[T]{}
		s.lists.set(index, l)
	}
	s.sequence++
	n := &node[T]{
		w:        weak.Make(w),
		sequence: s.sequence,
		index:    index,
		list:     l,
		prev:     l.tail,
		allPrev:  s.allTail,
	}
	if l.tail != nil {
		l.tail.next = n
	} else {
		l.head = n
	}
	l.tail = n
	if s.allTail != nil {
		s.allTail.allNext = n
	} else {
		s.allHead = n
	}
	s.allTail = n

	w.node = n
	l.count++
	s.totalListed++
	s.addsSinceSweep++
}

func (s *Lists[T]) noteRemoved(n int) {
	if n <= 0 {
		return
	}
	s.totalListed -= n
	if s.lastSweptTotal > s.totalListed {
		s.lastSweptTotal = s.totalListed
	}
}

// Remove removes w, which must not be in the lists of another Lists, from its list and reports
// whether it was in one.
func (s *Lists[T]) Remove(w *Waiter[T]) bool {
	s.maybeStartSweep(false)
	s.sweepStep(sweepStepBudget)
	n := w.node
	if n == nil {
		s.lists.compactStep(compactStepBudget)
		return false
	}
	w.node = nil
	s.unlinkNode(n)
	s.lists.compactStep(compactStepBudget)
	return true
}

// RemoveFirst removes and returns the first count waiters of the list of index. count must not be
// negative and may be +Inf.
func (s *Lists[T]) RemoveFirst(index int, count float64) []*Waiter[T] {
	return s.RemoveThrough(index, count, s.sequence)
}

// Sequence returns the sequence number of the most recent addition.
func (s *Lists[T]) Sequence() uint64 { return s.sequence }

// RemoveThrough is like RemoveFirst but excludes waiters added after sequence.
func (s *Lists[T]) RemoveThrough(index int, count float64, sequence uint64) []*Waiter[T] {
	return s.RemoveThroughInto(nil, index, count, sequence)
}

// RemoveThroughInto is like [Lists.RemoveThrough] but appends the removed waiters into dst.
func (s *Lists[T]) RemoveThroughInto(dst []*Waiter[T], index int, count float64, sequence uint64) []*Waiter[T] {
	ws := dst
	rem := count
	//ekuma:bounded-loop drains requested waiters for non-batched callers
	for rem > 0 {
		before := len(ws)
		var more bool
		ws, more = s.RemoveThroughBudget(ws, index, rem, sequence, 1024)
		rem -= float64(len(ws) - before)
		if !more {
			break
		}
	}
	return ws
}

// RemoveThroughBudget removes up to count live waiters added at or before sequence from index,
// inspecting at most maxInspect nodes (including collected ones) and appending live waiters to dst.
// It reports whether eligible waiters may remain at index after this step.
func (s *Lists[T]) RemoveThroughBudget(dst []*Waiter[T], index int, count float64, sequence uint64, maxInspect int) ([]*Waiter[T], bool) {
	s.maybeStartSweep(false)
	s.sweepStep(sweepStepBudget)
	l := s.lists.at(index)
	if l == nil {
		s.lists.compactStep(compactStepBudget)
		return dst, false
	}
	baseLen := len(dst)
	ws := dst
	//ekuma:bounded-loop bounded by maxInspect under Atomics mutex lock
	for inspected := 0; inspected < maxInspect && l.head != nil && float64(len(ws)-baseLen) < count; inspected++ {
		n := l.head
		if n.sequence > sequence {
			break
		}
		w := n.w.Value()
		s.unlinkNode(n)
		if w != nil {
			w.node = nil
			ws = append(ws, w)
		}
	}
	more := l.head != nil && l.head.sequence <= sequence
	s.lists.compactStep(compactStepBudget)
	return ws, more
}

// Len returns the number of indices currently holding waiter lists.
func (s *Lists[T]) Len() int {
	return s.lists.len()
}

// SweepStep performs one bounded incremental sweep and map-compaction step of up to budget
// entries, and reports whether no sweep or compaction work remains.
func (s *Lists[T]) SweepStep(budget int) bool {
	if s.sweepCur == nil && s.needsSweep.Load() {
		s.needsSweep.Store(false)
		s.startSweepPass()
	}
	s.sweepStep(budget)
	s.lists.compactStep(budget)
	return s.sweepCur == nil && s.lists.old == nil && !s.needsSweep.Load()
}

// Sweep removes collected waiters from all lists and reclaims empty lists.
func (s *Lists[T]) Sweep() {
	s.needsSweep.Store(false)
	s.startSweepPass()
	//ekuma:bounded-loop explicit full sweep outside hot path
	for s.sweepCur != nil {
		s.sweepStep(sweepStepBudget)
	}
	s.lists.compactAll()
}
