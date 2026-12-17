// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"container/heap"
	"maps"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/quiet"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/waiterlist"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// This file holds the Atomics operations on shared data blocks and the waiters of Atomics.wait
// and Atomics.waitAsync.
//
// Agents that share a data block belong to the same agent cluster, and may run on different
// goroutines. The mutex of a SharedDataBlock is the critical section of all its waiter lists,
// and every access to its bytes holds it, so that the Atomics operations are atomic and the other
// accesses are free of data races.
//
// The waiter lists are stored on their data block, so that a waiter that nothing can notify any
// more is collected with its block. The lists refer to their waiters weakly, and the agent of a
// waiter of Atomics.waitAsync holds it until the job that resolves its promise is queued, so
// that an agent that is dropped while waiting is collected even when its block lives on. Such a
// waiter leaves its list without being notified.
//
// A notified waiter of Atomics.waitAsync is posted to the mailbox of its agent,
// which resolves its promise on its own goroutine when it runs the jobs. [agent.AwaitJobs] returns
// when the mailbox is not empty.
//
// The agent has no timers. A timeout job runs when the jobs run after its time: after each job
// and whenever the promise jobs are drained, the waiters whose time has passed are notified with
// "timed-out".

// waiter is a Waiter Record. The mutex of its block guards its place in the waiter lists.
type waiter = waiterlist.Waiter[waiterData]

// waiterData is what the engine keeps in a waiter. The mutex of block does not guard it.
type waiterData struct {
	agent *agent

	// promise is the promise of [[PromiseCapability]] of an asynchronous wait.
	promise *storage.Object

	// promiseContext is the execution context that created promise.
	promiseContext *ExecutionContext

	// done is closed when a synchronous wait is notified.
	done chan struct{}

	// block is held weakly so an unreachable SharedDataBlock can be collected while its
	// waiting agent stays alive.
	block weak.Pointer[storage.SharedDataBlock]

	// hasDeadline reports whether the waiter has a finite timeout.
	hasDeadline bool

	// claimed is set when the waiter is removed from its waiter list for notification or
	// timeout, or when a collected block's waiter is claimed by expiration.
	claimed atomic.Bool

	// deadline is [[TimeoutTime]] of a waiter with a finite timeout.
	deadline time.Time

	// mailboxNext links notifications in FIFO order under the mailbox mutex.
	mailboxNext *waiter

	// seq orders the waiters with the same deadline by their creation.
	seq uint64

	// timedIndex is the index of the waiter in a waiterHeap, or -1.
	timedIndex int
}

// waiterHeap is a heap of waiters ordered by deadline.
type waiterHeap []*waiter

func (h waiterHeap) Len() int {
	return len(h)
}

func (h waiterHeap) Less(i, j int) bool {
	if !h[i].Data.deadline.Equal(h[j].Data.deadline) {
		return h[i].Data.deadline.Before(h[j].Data.deadline)
	}
	return h[i].Data.seq < h[j].Data.seq
}

func (h waiterHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].Data.timedIndex = i
	h[j].Data.timedIndex = j
}

func (h *waiterHeap) Push(x any) {
	w := x.(*waiter)
	w.Data.timedIndex = len(*h)
	*h = append(*h, w)
}

func (h *waiterHeap) Pop() any {
	old := *h
	w := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	w.Data.timedIndex = -1
	return w
}

// mailbox holds asynchronous waiters notified by other agents.
// Its methods may be called from any goroutine.
type mailbox struct {
	mu     sync.Mutex
	closed bool

	// head and tail form a FIFO singly-linked list of notified waiters, guarded by mu.
	head *waiter
	tail *waiter

	// count is the number of queued waiters, for checking without mu.
	count atomic.Int32

	// wake holds a token when the agent may have something to do: a waiter was posted or an
	// interruption was requested. A blocked agent waits for it. It is created on first wait.
	wake atomic.Pointer[chan struct{}]
}

// wakeChan returns the wakeup channel of m, creating it on first use.
func (m *mailbox) wakeChan() <-chan struct{} {
	if ch := m.wake.Load(); ch != nil {
		return *ch
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if ch := m.wake.Load(); ch != nil {
		return *ch
	}
	ch := make(chan struct{}, 1)
	m.wake.Store(&ch)
	return ch
}

// isEmpty reports whether there are no notified waiters.
func (m *mailbox) isEmpty() bool {
	return m.count.Load() == 0
}

// poke wakes the agent if it is blocked.
func (m *mailbox) poke() {
	if ch := m.wake.Load(); ch != nil {
		select {
		case *ch <- struct{}{}:
		default:
		}
	}
}

func (m *mailbox) add(w *waiter) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || w.Data.agent.Unusable() {
		return false
	}
	if m.tail != nil {
		m.tail.Data.mailboxNext = w
	} else {
		m.head = w
	}
	m.tail = w
	m.count.Add(1)
	return true
}

func (m *mailbox) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	m.head = nil
	m.tail = nil
	m.count.Store(0)
	m.poke()
}

// take removes and returns the linked list of notified waiters and its length.
func (m *mailbox) take() (head, tail *waiter, n int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	head, tail = m.head, m.tail
	n = m.count.Load()
	m.head = nil
	m.tail = nil
	m.count.Store(0)
	return head, tail, n
}

// requeue prepends a previously taken list of waiters back to the front of m.
func (m *mailbox) requeue(head, tail *waiter, n int32) {
	if head == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	tail.Data.mailboxNext = m.head
	if m.head == nil {
		m.tail = tail
	}
	m.head = head
	m.count.Add(n)
}

// SetAgentCanSuspend sets whether the agent can suspend, which Atomics.wait requires.
// An agent that can suspend must not run on a thread that must not block.
func (ag *agent) SetAgentCanSuspend(canSuspend bool) {
	ag.canSuspend = canSuspend
}

// AgentCanSuspend implements AgentCanSuspend.
func (ag *agent) AgentCanSuspend() bool {
	return ag.canSuspend
}

// Wait implements the steps of DoWait from the critical section on, for the element i of the
// Int32Array or BigInt64Array t on a shared buffer, the encoding v and a timeout in milliseconds
// that is not negative and may be +Inf. A synchronous wait suspends the agent, which must be able
// to, and returns "ok", "not-equal" or "timed-out". An asynchronous wait returns "not-equal" or
// "timed-out" without waiting, or reports true and returns a promise that resolves to "ok" when
// [ExecutionContext.NotifyWaiters] in any agent notifies the waiter, or to "timed-out" after the timeout.
//
// An interruption ends a synchronous wait.
func (cx *ExecutionContext) Wait(t *storage.TypedArray, i int, v uint64, timeout float64, async bool) (storage.Value, bool) {
	blk := t.ArrayBuffer().SharedDataBlock()
	byteIndex := t.ByteOffset() + i*t.ElementType().Size()
	var waitDuration time.Duration
	var hasDeadline bool
	if async {
		// A finite timeout beyond the full supported clock span can never expire.
		if !math.IsInf(timeout, 1) && timeout <= quiet.MaxClockSpanMillis {
			hasDeadline = true
		}
	} else {
		// A synchronous timeout that a time.Duration cannot hold, about 292 years, never expires.
		if ns := timeout * float64(time.Millisecond); ns < math.MaxInt64 {
			waitDuration = time.Duration(ns)
			hasDeadline = true
		}
	}
	if !async && cx.Interrupted() {
		cx.Poll()
	}
	if !compareBlockValue(blk, byteIndex, t.ElementType(), v) {
		return storage.ObjectValue(cx.Intern("not-equal")), false
	}
	if timeout == 0 {
		return storage.ObjectValue(cx.Intern("timed-out")), false
	}
	w := &waiter{
		Data: waiterData{
			agent:       cx.agent,
			block:       weak.Make(blk),
			hasDeadline: hasDeadline,
			timedIndex:  -1,
		},
	}
	if async {
		cx.pruneOrphanWaiters()
		w.Data.promise = cx.NewPromiseObject(cx.Intrinsic(storage.IntrinsicPromisePrototype))
		w.Data.promiseContext = cx
	} else {
		w.Data.done = make(chan struct{})
	}
	if hasDeadline {
		now := cx.Now()
		if async {
			w.Data.deadline = addAsyncTimeout(now, timeout)
		} else {
			w.Data.deadline = now.Add(waitDuration)
		}
	}
	if !compareAndAdd(blk, w, byteIndex, t.ElementType(), v) {
		return storage.ObjectValue(cx.Intern("not-equal")), false
	}
	if !async {
		return cx.suspend(blk, w, waitDuration), false
	}
	cx.asyncWaiters.add(cx.agent, blk, w)
	runtime.KeepAlive(blk)
	return storage.RawObjectValue(w.Data.promise), true
}

// addAsyncTimeout advances now by a finite non-negative millisecond timeout within
// [0, quiet.MaxClockSpanMillis].
func addAsyncTimeout(now time.Time, timeout float64) time.Time {
	if ns, ok := numconv.TruncInt64(timeout * float64(time.Millisecond)); ok {
		return now.Add(time.Duration(ns))
	}
	wholeMs, fracMs := math.Modf(timeout)
	ms, _ := numconv.TruncInt64(wholeMs)
	fracNs, _ := numconv.TruncInt64(fracMs * float64(time.Millisecond))
	addSec := ms / 1000
	addNsec := (ms%1000)*int64(time.Millisecond) + fracNs
	return time.Unix(now.Unix()+addSec, int64(now.Nanosecond())+addNsec).UTC()
}

// compareAndAdd reports whether the element of the type t at byteIndex of blk has the encoding v,
// and then adds w to the waiter list of byteIndex on a match.
func compareAndAdd(blk *storage.SharedDataBlock, w *waiter, byteIndex int, t element.Type, v uint64) bool {
	b := blk.Lock()
	defer blk.Unlock()
	if !element.Equal(t, element.Load(b[byteIndex:], t), v) {
		return false
	}
	lists := waiterListsOf(blk)
	if lists == nil {
		lists = &waiterlist.Lists[waiterData]{}
		blk.SetWaiterLists(lists)
	}
	lists.Add(byteIndex, w)
	return true
}

// waiterListsOf returns the waiter lists of blk by byte index, or nil when no
// waiter was added. A waiter is held by its agent: by the suspended call of a synchronous wait, and
// by the agent of an asynchronous one.
func waiterListsOf(blk *storage.SharedDataBlock) *waiterlist.Lists[waiterData] {
	lists, _ := blk.WaiterLists().(*waiterlist.Lists[waiterData])
	return lists
}

// unlist removes w, which was added to a waiter list, from it and reports whether it was there.
func unlist(w *waiter) bool {
	blk := w.Data.block.Value()
	if blk == nil {
		return w.Data.claimed.CompareAndSwap(false, true)
	}
	blk.Lock()
	defer blk.Unlock()
	if !waiterListsOf(blk).Remove(w) {
		return false
	}
	w.Data.claimed.Store(true)
	return true
}

// minClockPoll is the shortest wait before re-checking a host clock that lagged behind a timer.
const minClockPoll = time.Millisecond

// suspend implements SuspendThisAgent for the synchronous waiter w, which is in its list,
// and returns the result of the wait.
func (cx *ExecutionContext) suspend(blk *storage.SharedDataBlock, w *waiter, waitDuration time.Duration) storage.Value {
	defer runtime.KeepAlive(blk)
	var consumed bool
	defer func() {
		if !consumed {
			unlist(w)
		}
	}()
	var timer *time.Timer
	var expired <-chan time.Time
	if w.Data.hasDeadline {
		timer = time.NewTimer(waitDuration)
		defer timer.Stop()
		expired = timer.C
	}
	wake := cx.mailbox.wakeChan()
	if cx.PendingInterruptCause() != nil {
		cx.Poll()
	}
	if cx.Unusable() {
		cx.Poll()
	}
	for {
		select {
		case <-w.Data.done:
			consumed = true
			return cx.NewString("ok")
		case <-expired:
			// The timer measures real time, which the clock may run behind.
			now := cx.Now()
			if d := w.Data.deadline.Sub(now); d > 0 {
				timer.Reset(max(d, minClockPoll))
				continue
			}
			if unlist(w) {
				consumed = true
				return cx.NewString("timed-out")
			}
			// A notification came first.
			consumed = true
			return cx.NewString("ok")
		case <-wake:
			// The posted waiters wait for the end of the wait.
			if cx.PendingInterruptCause() != nil || cx.Unusable() {
				cx.Poll()
			}
		}
	}
}

// NotifyWaiters implements RemoveWaiters and NotifyWaiter for the waiters of byteIndex of the
// shared buffer b, which may belong to any agent: it notifies the first count waiters, and returns
// how many it notified. count must not be negative and may be +Inf.
func (cx *ExecutionContext) NotifyWaiters(b *storage.ArrayBuffer, byteIndex int, count float64) int {
	if count <= 0 {
		return 0
	}
	return cx.notifyWaiters(b.SharedDataBlock(), byteIndex, count)
}

func (cx *ExecutionContext) notifyWaiters(blk *storage.SharedDataBlock, byteIndex int, count float64) int {
	var delivered int
	var sequence uint64
	const batchSize = poll.Interval - 1
	for count > 0 {
		batch := min(count, float64(batchSize))
		accepted, removed := cx.deliverWaiterBatchLocked(blk, byteIndex, batch, &sequence)
		delivered += accepted
		count -= float64(accepted)
		if removed < int(batch) || count <= 0 {
			break
		}
		cx.Poll()
	}
	if !cx.mailbox.isEmpty() {
		cx.receiveNotifications()
	}
	return delivered
}

// A batch commits notifications in list order. The first batch fixes the
// last eligible waiter so callers can release the lock between batches.
func (cx *ExecutionContext) deliverWaiterBatchLocked(blk *storage.SharedDataBlock, byteIndex int, count float64, sequence *uint64) (accepted, removed int) {
	blk.Lock()
	defer blk.Unlock()
	lists := waiterListsOf(blk)
	if lists == nil {
		return 0, 0
	}
	if *sequence == 0 {
		*sequence = lists.Sequence()
	}
	ws := lists.RemoveThrough(byteIndex, count, *sequence)
	for _, w := range ws {
		w.Data.claimed.Store(true)
		if w.Data.done != nil {
			close(w.Data.done)
			accepted++
		} else if w.Data.agent.post(w) {
			accepted++
		}
	}
	return accepted, len(ws)
}

// post reports whether ag accepted the notification of w. It may run on any goroutine.
func (ag *agent) post(w *waiter) bool {
	if !ag.mailbox.add(w) {
		return false
	}
	ag.mailbox.poke()
	return true
}

// resolveWaiter implements EnqueueResolveInAgentJob for the asynchronous waiter w of ag, which is
// no longer in its list.
func (ag *agent) resolveWaiter(w *waiter, result wtf8.String) {
	// Settling a waiter is an agent task. Its promise reactions use their own
	// realms' microtask queues.
	ag.jobs.enqueue(job{
		kind:     jobResolve,
		promise:  w.Data.promise,
		argument: w.Data.promiseContext.NewString(result),
		env: jobEnvelope{
			context: w.Data.promiseContext,
		},
	})
	ag.asyncWaiters.remove(ag, w)
}

// receiveNotifications queues resolve jobs for waiters posted to the mailbox.
func (ag *agent) receiveNotifications() {
	if ag.mailbox.isEmpty() {
		return
	}
	head, tail, n := ag.mailbox.take()
	defer func() {
		if head != nil {
			ag.mailbox.requeue(head, tail, n)
		}
	}()
	for i := int64(0); head != nil; i++ {
		ag.PollAt(i)
		w := head
		head = w.Data.mailboxNext

		w.Data.mailboxNext = nil
		n--
		ag.resolveWaiter(w, "ok")
	}
}

// AwaitJobs waits for work and returns false if there are no jobs or waiters.
func (ag *agent) AwaitJobs() (waited bool, err error) {
	wasRunning := ag.Running()
	ag.awaiting.Store(true)
	if !wasRunning {
		runningAgents.Add(1)
	}
	var completed bool
	defer func() {
		if !completed {
			r := recover()
			var finalize func() error
			if !wasRunning {
				finalize = ag.prepareOutermostFailure(r)
			} else {
				ag.prepareNestedFailure(r)
			}
			ag.awaiting.Store(false)
			if !wasRunning {
				runningAgents.Add(-1)
				err = finalize()
				return
			}
			if r != nil {
				panic(r)
			}
			return
		}
		ag.awaiting.Store(false)
		if !wasRunning {
			runningAgents.Add(-1)
		}
		if ag.unusable.Load() {
			ag.Discard()
		}
	}()
	waited = ag.waitForJobs()
	completed = true
	return waited, nil
}

// workReadiness describes the pending asynchronous work of an agent.
type workReadiness struct {
	hasJobs          bool
	hasMailbox       bool
	hasRejections    bool
	hasFinalizations bool
	hasAsyncWaiters  bool
	hasDeadline      bool
	earliestDeadline time.Time
}

func (r workReadiness) hasImmediateWork() bool {
	return r.hasJobs || r.hasMailbox || r.hasRejections || r.hasFinalizations
}

// asyncWorkReadiness inspects all asynchronous work queues of ag.
// When jobs and mailbox are empty and unhandled rejections are unreportable and not deferred,
// it resets the rejection tracker so stale rejections neither leak nor spin.
func (ag *agent) asyncWorkReadiness() workReadiness {
	ag.pruneOrphanWaiters()
	deadline, hasDeadline := ag.asyncWaiters.earliestDeadline()
	r := workReadiness{
		hasJobs:          !ag.jobs.isEmpty(),
		hasMailbox:       !ag.mailbox.isEmpty(),
		hasRejections:    ag.rejections.hasReportable(),
		hasFinalizations: ag.finalizationPending(),
		hasAsyncWaiters:  !ag.asyncWaiters.isEmpty(),
		hasDeadline:      hasDeadline,
		earliestDeadline: deadline,
	}
	if !r.hasJobs && !r.hasMailbox && !r.hasRejections && ag.rejections.live > 0 && !ag.rejections.deferred {
		ag.rejections.reset()
	}
	return r
}

func (ag *agent) waitForJobs() bool {
	var wake <-chan struct{}
	var minWait time.Duration
	for {
		ag.ResumeInterruption()
		if ag.Interrupted() {
			ag.Poll()
		}
		ready := ag.asyncWorkReadiness()
		if ready.hasImmediateWork() {
			return true
		}
		if !ready.hasAsyncWaiters {
			return false
		}
		if wake == nil {
			// Ensure the wakeup channel exists before re-checking interrupt/mailbox state.
			wake = ag.mailbox.wakeChan()
			continue
		}
		expired, lagged := ag.awaitWake(wake, minWait)
		if expired {
			return true
		}
		if lagged {
			minWait = minClockPoll
		} else {
			minWait = 0
		}
	}
}

// awaitWake blocks until the mailbox of ag is poked or the earliest timeout of its waiters
// passes, reporting whether the timeout passed and whether the timer fired before the clock
// reached the deadline.
func (ag *agent) awaitWake(wake <-chan struct{}, minWait time.Duration) (expired, lagged bool) {
	var timerCh <-chan time.Time
	ready := ag.asyncWorkReadiness()
	if ready.hasImmediateWork() || !ready.hasAsyncWaiters {
		return false, false
	}
	if ready.hasDeadline {

		now := ag.Now()
		ag.ResumeInterruption()
		if ag.PendingInterruptCause() != nil {
			return false, false
		}
		ready = ag.asyncWorkReadiness()
		if ready.hasImmediateWork() || !ready.hasAsyncWaiters {
			return false, false
		}
		if ready.hasDeadline {
			d := ready.earliestDeadline.Sub(now)
			if d <= 0 {
				return true, false
			}
			t := time.NewTimer(max(d, minWait))
			defer t.Stop()
			timerCh = t.C
		}
	}
	select {
	case <-timerCh:
		// The timer measures real time, which the clock may run behind.

		now := ag.Now()
		ag.ResumeInterruption()
		if ag.PendingInterruptCause() != nil {
			return false, false
		}
		ready := ag.asyncWorkReadiness()
		if ready.hasImmediateWork() || !ready.hasDeadline {
			return false, false
		}
		if !ready.earliestDeadline.After(now) {
			return true, false
		}
		return false, true
	case <-wake:
		return false, false
	}
}

var runningAgents atomic.Int64

// AnyAgentRunning reports whether any agent in the process is currently running.
func AnyAgentRunning() bool {
	return runningAgents.Load() > 0
}

// Running reports whether a call from Go into ag is running.
func (ag *agent) Running() bool {
	return ag.entered.Load() > 0 || ag.awaiting.Load()
}

// HasOtherRunning reports whether any other agent in the process is currently running.
func (ag *agent) HasOtherRunning() bool {
	n := runningAgents.Load()
	if ag != nil && ag.Running() {
		return n > 1
	}
	return n > 0
}

// RunJobs drains pending jobs and reports whether any ran. The agent must be idle.
func (cx *ExecutionContext) RunJobs() (ran bool, err error) {
	cx.jobsRan = false
	// enter drains the pending jobs after this empty callback returns.
	_, err = cx.enter(func() storage.Value {
		return storage.Undefined
	})
	return cx.jobsRan, err
}

// expireWaiters queues timeout jobs for the waiters whose deadline has passed.
func (cx *ExecutionContext) expireWaiters() {
	var pacer poll.Pacer
	if !cx.asyncWaiters.hasDeadline() {
		return
	}
	now := cx.Now()
	for {
		pacer.Step(cx)
		w, ok := cx.asyncWaiters.popExpired(cx, now)
		if !ok {
			return
		}
		// A waiter that another agent notified first is in the mailbox.
		if unlist(w) {
			cx.resolveWaiter(w, "timed-out")
		}
	}
}

// asyncWaiterToken is a uniquely owned, non-tiny heap allocation used as the
// runtime.AddCleanup target for an agent's pending asynchronous waiters.
type asyncWaiterToken struct {
	_ [2]uint64
}

// deadWaiterBlocks receives weak pointers to shared data blocks that were collected while
// an agent had indefinite asynchronous waiters on them.
// The Go runtime cleanup goroutine pushes to it, and the owning agent drains it.
type deadWaiterBlocks struct {
	pending atomic.Bool
	mailbox weak.Pointer[mailbox]

	mu     sync.Mutex
	closed bool
	blocks []weak.Pointer[storage.SharedDataBlock]
}

func (q *deadWaiterBlocks) push(wp weak.Pointer[storage.SharedDataBlock]) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.blocks = append(q.blocks, wp)
	q.pending.Store(true)
	if mb := q.mailbox.Value(); mb != nil {
		mb.poke()
	}
}

func (q *deadWaiterBlocks) take() []weak.Pointer[storage.SharedDataBlock] {
	q.mu.Lock()
	defer q.mu.Unlock()
	blocks := q.blocks
	q.blocks = nil
	q.pending.Store(false)
	return blocks
}

func (q *deadWaiterBlocks) requeue(blocks []weak.Pointer[storage.SharedDataBlock]) {
	if len(blocks) == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.blocks = append(blocks, q.blocks...)
	q.pending.Store(true)
}

func (q *deadWaiterBlocks) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.blocks = nil
	q.pending.Store(false)
}

// asyncWaiterBlocks tracks the shared data blocks on which an agent has pending
// asynchronous waiters, using weak pointers so unreachable blocks can still be collected.
type asyncWaiterBlocks struct {
	blocks        map[weak.Pointer[storage.SharedDataBlock]]int
	blockCleanups map[weak.Pointer[storage.SharedDataBlock]]runtime.Cleanup
	dead          *deadWaiterBlocks
}

func compareBlockValue(blk *storage.SharedDataBlock, byteIndex int, typ element.Type, expected uint64) bool {
	b := blk.Lock()
	defer blk.Unlock()
	return element.Load(b[byteIndex:], typ) == expected
}

func sweepAgentBlocks(state *asyncWaiterBlocks) {
	for wp := range state.blocks {
		if blk := wp.Value(); blk != nil {
			state.sweepBlock(blk)
		}
	}
	for _, c := range state.blockCleanups {
		c.Stop()
	}
	if state.dead != nil {
		state.dead.close()
	}
}

func (s *asyncWaiterBlocks) sweepBlock(blk *storage.SharedDataBlock) {
	lists := waiterListsOf(blk)
	if lists == nil {
		return
	}
	if !blk.TryLock() {
		lists.MarkNeedsSweep()
		return
	}
	defer blk.Unlock()
	lists.Sweep()
}

const (
	// minShrinkWaitersPeak is the smallest peak map size at which asyncWaiters reallocates s.all.
	minShrinkWaitersPeak = 64

	// minShrinkTimedCap is the smallest slice capacity at which asyncWaiters shrinks s.timed.
	minShrinkTimedCap = 64
)

// asyncWaiters holds the waiters of Atomics.waitAsync of an agent until the job that resolves
// their promise is queued.
// The waiter lists of the data blocks refer to them weakly, so that an agent that is dropped while
// waiting is collected.
type asyncWaiters struct {
	// timed holds the waiters with a deadline. Each of them is also in all.
	timed waiterHeap

	// seq numbers the waiters of timed by their creation.
	seq uint64

	// all holds all the waiters. A waiter that popExpired returned stays in it until the job that
	// resolves its promise is queued, which waits for the mailbox when another agent notified the
	// waiter first.
	all map[*waiter]struct{}

	// allPeak is the largest len(all) since the map was allocated or shrunk.
	allPeak int

	// indefiniteByBlock groups indefinite waiters (hasDeadline == false) by their block's
	// weak pointer so block collection can release them without scanning all waiters.
	indefiniteByBlock    map[weak.Pointer[storage.SharedDataBlock]]map[*waiter]struct{}
	indefiniteBlocksPeak int

	// cleanupToken, cleanup, and blocks register a single GC cleanup for the agent while it
	// has pending asynchronous waiters so dead entries are swept from live shared data blocks.
	cleanupToken *asyncWaiterToken
	cleanup      runtime.Cleanup
	blocks       *asyncWaiterBlocks
}

func (s *asyncWaiters) isEmpty() bool {
	return len(s.all) == 0
}

func (s *asyncWaiters) hasDeadline() bool {
	return len(s.timed) != 0
}

func (s *asyncWaiters) add(ag *agent, blk *storage.SharedDataBlock, w *waiter) {
	if s.all == nil {
		s.all = map[*waiter]struct{}{}
	}
	s.all[w] = struct{}{}
	if len(s.all) > s.allPeak {
		s.allPeak = len(s.all)
	}
	if s.blocks == nil {
		s.blocks = &asyncWaiterBlocks{
			blocks: map[weak.Pointer[storage.SharedDataBlock]]int{},
		}
		s.cleanupToken = &asyncWaiterToken{}
		s.cleanup = runtime.AddCleanup(s.cleanupToken, sweepAgentBlocks, s.blocks)
	}
	wp := w.Data.block
	s.blocks.blocks[wp]++
	if w.Data.hasDeadline {
		w.Data.seq = s.seq
		s.seq++
		heap.Push(&s.timed, w)
		return
	}
	if s.indefiniteByBlock == nil {
		s.indefiniteByBlock = map[weak.Pointer[storage.SharedDataBlock]]map[*waiter]struct{}{}
	}
	ws := s.indefiniteByBlock[wp]
	if ws == nil {
		ws = map[*waiter]struct{}{}
		s.indefiniteByBlock[wp] = ws
		if len(s.indefiniteByBlock) > s.indefiniteBlocksPeak {
			s.indefiniteBlocksPeak = len(s.indefiniteByBlock)
		}
		if s.blocks.dead == nil {
			s.blocks.dead = &deadWaiterBlocks{
				mailbox: weak.Make(&ag.mailbox),
			}
		}
		if s.blocks.blockCleanups == nil {
			s.blocks.blockCleanups = map[weak.Pointer[storage.SharedDataBlock]]runtime.Cleanup{}
		}
		q := s.blocks.dead
		s.blocks.blockCleanups[wp] = runtime.AddCleanup(blk, func(wp weak.Pointer[storage.SharedDataBlock]) {
			q.push(wp)
		}, wp)
	}
	ws[w] = struct{}{}
}

// remove removes w and its deadline, if it has one.
func (s *asyncWaiters) remove(poller poll.Poller, w *waiter) {
	if _, ok := s.all[w]; ok {
		delete(s.all, w)
		wp := w.Data.block
		if !w.Data.hasDeadline {
			s.removeIndefinite(wp, w)
		}
		if s.blocks != nil {
			if n := s.blocks.blocks[wp] - 1; n > 0 {
				s.blocks.blocks[wp] = n
			} else {
				delete(s.blocks.blocks, wp)
			}
			if len(s.all) == 0 {
				s.clearCleanup()
			}
		}
		s.shrinkAll()
	}
	if w.Data.timedIndex >= 0 {
		heap.Remove(&s.timed, w.Data.timedIndex)
		s.shrinkTimed(poller)
	}
}

func (s *asyncWaiters) removeIndefinite(wp weak.Pointer[storage.SharedDataBlock], w *waiter) {
	ws := s.indefiniteByBlock[wp]
	if ws == nil {
		return
	}
	delete(ws, w)
	if len(ws) == 0 {
		delete(s.indefiniteByBlock, wp)
		if s.blocks != nil && s.blocks.blockCleanups != nil {
			if c, ok := s.blocks.blockCleanups[wp]; ok {
				c.Stop()
				delete(s.blocks.blockCleanups, wp)
			}
		}
		s.shrinkIndefiniteBlocks()
	}
}

// pruneOrphanWaiters releases indefinite asynchronous waiters whose shared data blocks have
// been collected and that have no claimed or pending notification.
func (ag *agent) pruneOrphanWaiters() {
	s := &ag.asyncWaiters
	if s.blocks == nil || s.blocks.dead == nil || !s.blocks.dead.pending.Load() {
		return
	}
	q := s.blocks.dead
	deadBlocks := q.take()
	var i int
	defer func() {
		if i < len(deadBlocks) {
			q.requeue(deadBlocks[i:])
		}
	}()
	var pacer poll.Pacer
	for ; i < len(deadBlocks); i++ {
		pacer.Step(ag)
		wp := deadBlocks[i]
		ws := s.indefiniteByBlock[wp]
		if len(ws) == 0 {
			continue
		}
		if s.blocks != nil && s.blocks.blockCleanups != nil {
			delete(s.blocks.blockCleanups, wp)
		}
		for w := range ws {
			pacer.Step(ag)
			if w.Data.claimed.Load() {
				continue
			}
			delete(ws, w)
			delete(s.all, w)
			if s.blocks != nil {
				if n := s.blocks.blocks[wp] - 1; n > 0 {
					s.blocks.blocks[wp] = n
				} else {
					delete(s.blocks.blocks, wp)
				}
			}
		}
		if len(ws) == 0 {
			delete(s.indefiniteByBlock, wp)
		}
	}
	if len(s.all) == 0 {
		s.clearCleanup()
	}
	s.shrinkIndefiniteBlocks()
	s.shrinkAll()
}

func (s *asyncWaiters) shrinkIndefiniteBlocks() {
	n := len(s.indefiniteByBlock)
	if n == 0 {
		s.indefiniteByBlock = nil
		s.indefiniteBlocksPeak = 0
		if s.blocks != nil {
			s.blocks.blockCleanups = nil
		}
		return
	}
	if s.indefiniteBlocksPeak >= minShrinkWaitersPeak && n*4 <= s.indefiniteBlocksPeak {
		shrunk := make(map[weak.Pointer[storage.SharedDataBlock]]map[*waiter]struct{}, n)
		maps.Copy(shrunk, s.indefiniteByBlock)
		s.indefiniteByBlock = shrunk
		if s.blocks != nil && s.blocks.blockCleanups != nil {
			shrunkCleanups := make(map[weak.Pointer[storage.SharedDataBlock]]runtime.Cleanup, n)
			maps.Copy(shrunkCleanups, s.blocks.blockCleanups)
			s.blocks.blockCleanups = shrunkCleanups
		}
		s.indefiniteBlocksPeak = n
	}
}

func (s *asyncWaiters) shrinkAll() {
	n := len(s.all)
	if n == 0 {
		s.all = nil
		s.allPeak = 0
		return
	}
	if s.allPeak >= minShrinkWaitersPeak && n*4 <= s.allPeak {
		shrunk := make(map[*waiter]struct{}, n)
		maps.Copy(shrunk, s.all)
		s.all = shrunk
		if s.blocks != nil && len(s.blocks.blocks) > 0 {
			shrunkBlocks := make(map[weak.Pointer[storage.SharedDataBlock]]int, len(s.blocks.blocks))
			maps.Copy(shrunkBlocks, s.blocks.blocks)
			s.blocks.blocks = shrunkBlocks
		}
		s.allPeak = n
	}
}

func (s *asyncWaiters) shrinkTimed(poller poll.Poller) {
	n := len(s.timed)
	if n == 0 {
		s.timed = nil
		return
	}
	if cap(s.timed) >= minShrinkTimedCap && n*4 <= cap(s.timed) {
		shrunk := make(waiterHeap, n)
		poll.Copy(poller, shrunk, s.timed)
		s.timed = shrunk
	}
}

func (s *asyncWaiters) clearCleanup() {
	if s.blocks == nil {
		return
	}
	s.cleanup.Stop()
	s.cleanup = runtime.Cleanup{}
	s.cleanupToken = nil
	for _, c := range s.blocks.blockCleanups {
		c.Stop()
	}
	s.blocks.blockCleanups = nil
	if s.blocks.dead != nil {
		s.blocks.dead.close()
	}
	s.blocks = nil
}

// earliestDeadline returns the earliest deadline, or reports false when there is none.
func (s *asyncWaiters) earliestDeadline() (time.Time, bool) {
	if len(s.timed) == 0 {
		return time.Time{}, false
	}
	return s.timed[0].Data.deadline, true
}

// popExpired returns the waiter with the earliest deadline, if that is not after now. It removes
// the deadline but not the waiter.
func (s *asyncWaiters) popExpired(poller poll.Poller, now time.Time) (*waiter, bool) {
	if len(s.timed) == 0 || s.timed[0].Data.deadline.After(now) {
		return nil, false
	}
	w := heap.Pop(&s.timed).(*waiter)
	s.shrinkTimed(poller)
	return w, true
}
