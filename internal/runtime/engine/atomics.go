// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	containerheap "container/heap"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/runtime/quiet"
	"github.com/hajimehoshi/ekuma/internal/waiterlist"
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
	promise *heap.Object

	// promiseContext is the execution context that created promise.
	promiseContext *ExecutionContext

	// done is closed when a synchronous wait is notified.
	done chan struct{}

	// block is held weakly so an unreachable SharedDataBlock can be collected while its
	// waiting agent stays alive.
	block weak.Pointer[heap.SharedDataBlock]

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

// mailbox holds asynchronous waiters in notification order.
// Its methods may be called from any goroutine.
type mailbox struct {
	mu     sync.Mutex
	closed bool

	// head and tail form a FIFO singly-linked list of notified waiters, guarded by mu.
	head *waiter
	tail *waiter

	// pending reports whether any notifications are queued, for checking without mu.
	pending atomic.Bool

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
	return !m.pending.Load()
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
	m.pending.Store(true)
	return true
}

func (m *mailbox) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	m.head = nil
	m.tail = nil
	m.pending.Store(false)
	m.poke()
}

func (m *mailbox) take() *waiter {
	m.mu.Lock()
	defer m.mu.Unlock()
	head := m.head
	m.head = nil
	m.tail = nil
	m.pending.Store(false)
	return head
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
func (cx *ExecutionContext) Wait(t *heap.TypedArray, i int, v uint64, timeout float64, async bool) (heap.Value, bool) {
	blk := t.ArrayBuffer().SharedDataBlock()
	byteIndex := t.ByteOffset() + i*t.ElementType().Size()
	var waitDuration time.Duration
	var hasDeadline bool
	if !async {
		// A synchronous timeout that a time.Duration cannot hold, about 292 years, never expires.
		waitDuration, hasDeadline = timeoutDuration(timeout)
	}
	if !async && heap.PollerInterrupted(&cx.space.Poller) {
		cx.Poll()
	}
	if !compareBlockValue(blk, byteIndex, t.ElementType(), v) {
		return heap.ObjectValue(cx.Intern("not-equal")), false
	}
	if timeout == 0 {
		return heap.ObjectValue(cx.Intern("timed-out")), false
	}
	var deadline time.Time
	if async {
		cx.pruneOrphanWaiters()
		// A finite timeout beyond the reachable system clock range can never expire.
		if !math.IsInf(timeout, 1) && timeout <= quiet.MaxClockSpanMillis {
			deadline, hasDeadline = asyncDeadline(cx.Now(), timeout)
		}
		// Charge all allocations for this async waiter strictly outside blk.Lock()
		// and before compareAndAdd publishes w to blk's waiter list.
		cx.asyncWaiters.beforeAdd(cx, blk, hasDeadline)
	} else {
		if hasDeadline {
			deadline = cx.Now().Add(waitDuration)
			if deadline.After(quiet.MaxSystemTime()) {
				deadline = time.Time{}
				hasDeadline = false
			}
		}
		poll.BeforeAllocFor[waiter](cx, 1)
		if waiterListsOf(blk) == nil {
			poll.BeforeAllocFor[blockWaiterState](cx, 1)
		}
		waiterlist.BeforeAdd[waiterData](cx)
	}
	w := &waiter{
		Data: waiterData{
			agent:       cx.agent,
			block:       weak.Make(blk),
			hasDeadline: hasDeadline,
			deadline:    deadline,
			timedIndex:  -1,
		},
	}
	if async {
		w.Data.promise = cx.NewPromiseObject(cx.Intrinsic(heap.IntrinsicPromisePrototype))
		w.Data.promiseContext = cx
	} else {
		w.Data.done = make(chan struct{})
	}
	if !compareAndAdd(blk, w, byteIndex, t.ElementType(), v) {
		return heap.ObjectValue(cx.Intern("not-equal")), false
	}
	if !async {
		return cx.suspend(blk, w, waitDuration), false
	}
	cx.asyncWaiters.add(cx.agent, blk, w)
	runtime.KeepAlive(blk)
	return heap.RawObjectValue(w.Data.promise), true
}

// timeoutDuration rounds a non-negative millisecond timeout up to nanoseconds
// and reports whether it fits in a time.Duration.
func timeoutDuration(timeout float64) (time.Duration, bool) {
	whole, frac := math.Modf(timeout)
	if whole > float64(math.MaxInt64/int64(time.Millisecond)) {
		return 0, false
	}
	ns := frac * float64(time.Millisecond)
	tail, _ := numconv.TruncInt64(math.Ceil(ns))
	// The multiplication can round down to an integer before Ceil sees it.
	if ns == math.Trunc(ns) && math.FMA(frac, float64(time.Millisecond), -ns) > 0 {
		tail++
	}
	ms, _ := numconv.TruncInt64(whole)
	d := ms * int64(time.Millisecond)
	if d > math.MaxInt64-tail {
		return 0, false
	}
	return time.Duration(d + tail), true
}

// asyncDeadline adds a finite non-negative millisecond timeout within
// [0, quiet.MaxClockSpanMillis] to now and reports whether the resulting
// deadline is reachable by the clamped system clock.
func asyncDeadline(now time.Time, timeout float64) (time.Time, bool) {
	deadline := addAsyncTimeout(now, timeout)
	if deadline.After(quiet.MaxSystemTime()) {
		return time.Time{}, false
	}
	return deadline, true
}

// addAsyncTimeout advances now by a finite non-negative millisecond timeout within
// [0, quiet.MaxClockSpanMillis].
func addAsyncTimeout(now time.Time, timeout float64) time.Time {
	if d, ok := timeoutDuration(timeout); ok {
		return now.Add(d)
	}
	whole, frac := math.Modf(timeout)
	ms, _ := numconv.TruncInt64(whole)
	tail, _ := timeoutDuration(frac)
	addNsec := ms%1000*int64(time.Millisecond) + int64(tail)
	return time.Unix(now.Unix()+ms/1000, int64(now.Nanosecond())+addNsec).UTC()
}

// blockWaiterState holds a SharedDataBlock's waiter lists and serializes Atomics.notify
// across batches with concurrent notifications and waiter removals.
// Lock order: notifyMu before blk.Lock() before agent.mailbox.mu.
type blockWaiterState struct {
	waiterlist.Lists[waiterData]
	notifyMu sync.Mutex
}

// compareAndAdd reports whether the element of the type t at byteIndex of blk has the encoding v,
// and then adds w to the waiter list of byteIndex on a match.
func compareAndAdd(blk *heap.SharedDataBlock, w *waiter, byteIndex int, t element.Type, v uint64) bool {
	b := blk.Lock()
	defer blk.Unlock()
	if !element.Equal(t, element.Load(b[byteIndex:], t), v) {
		return false
	}
	state := waiterListsOf(blk)
	if state == nil {
		state = &blockWaiterState{}
		blk.SetWaiterLists(state)
	}
	state.Add(byteIndex, w)
	return true
}

// waiterListsOf returns the waiter lists state of blk, or nil when no waiter was added.
// A waiter is held by its agent: by the suspended call of a synchronous wait, and by the agent of
// an asynchronous one.
func waiterListsOf(blk *heap.SharedDataBlock) *blockWaiterState {
	state, _ := blk.WaiterLists().(*blockWaiterState)
	return state
}

func waiterListsLocked(blk *heap.SharedDataBlock) *blockWaiterState {
	blk.Lock()
	defer blk.Unlock()
	return waiterListsOf(blk)
}

// unlist removes w, which was added to a waiter list, from it and reports whether it was there.
func unlist(w *waiter) bool {
	blk := w.Data.block.Value()
	if blk == nil {
		return w.Data.claimed.CompareAndSwap(false, true)
	}
	state := waiterListsOf(blk)
	if state == nil {
		state = waiterListsLocked(blk)
		if state == nil {
			return false
		}
	}
	state.notifyMu.Lock()
	defer state.notifyMu.Unlock()
	return unlistLocked(blk, state, w)
}

func unlistLocked(blk *heap.SharedDataBlock, state *blockWaiterState, w *waiter) bool {
	blk.Lock()
	defer blk.Unlock()
	if !state.Remove(w) {
		return false
	}
	w.Data.claimed.Store(true)
	return true
}

// minClockPoll is the shortest wait before re-checking a host clock that lagged behind a timer.
const minClockPoll = time.Millisecond

// suspend implements SuspendThisAgent for the synchronous waiter w, which is in its list,
// and returns the result of the wait.
func (cx *ExecutionContext) suspend(blk *heap.SharedDataBlock, w *waiter, waitDuration time.Duration) heap.Value {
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
	if heap.PollerInterrupted(&cx.space.Poller) {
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
			if heap.PollerInterrupted(&cx.space.Poller) || cx.Unusable() {
				cx.Poll()
			}
		}
	}
}

// NotifyWaiters implements RemoveWaiters and NotifyWaiter for the waiters of byteIndex of the
// shared buffer b, which may belong to any agent: it notifies the first count waiters, and returns
// how many it notified. count must not be negative and may be +Inf.
func (cx *ExecutionContext) NotifyWaiters(b *heap.ArrayBuffer, byteIndex int, count float64) int {
	if count <= 0 {
		return 0
	}
	return cx.notifyWaiters(b.SharedDataBlock(), byteIndex, count)
}

func (cx *ExecutionContext) notifyWaiters(blk *heap.SharedDataBlock, byteIndex int, count float64) int {
	state := waiterListsOf(blk)
	if state == nil {
		state = waiterListsLocked(blk)
		if state == nil {
			return 0
		}
	}
	delivered := cx.notifyWaitersLocked(blk, state, byteIndex, count)
	cx.receiveNotifications()
	return delivered
}

func (cx *ExecutionContext) notifyWaitersLocked(blk *heap.SharedDataBlock, state *blockWaiterState, byteIndex int, count float64) int {
	state.notifyMu.Lock()
	defer state.notifyMu.Unlock()
	var delivered int
	var sequence uint64
	const stackBatchSize = 64
	const heapBatchSize = 1024
	var stackBuf [stackBatchSize]*waiter
	buf := stackBuf[:0]
	for count > 0 {
		batch := min(count, float64(cap(buf)))
		accepted, more := cx.deliverWaiterBatchLocked(blk, &state.Lists, byteIndex, batch, &sequence, buf[:0], heapBatchSize)
		delivered += accepted
		count -= float64(accepted)
		if !more || count <= 0 {
			break
		}
		cx.Poll()
		if cap(buf) < heapBatchSize {
			buf = poll.MakeSliceCap[*waiter](cx, 0, heapBatchSize)
		}
	}
	return delivered
}

// A batch commits notifications in list order. The first batch fixes the
// last eligible waiter so callers can release the block lock between batches
// while notifyMu serializes concurrent Atomics.notify calls.
func (cx *ExecutionContext) deliverWaiterBatchLocked(blk *heap.SharedDataBlock, lists *waiterlist.Lists[waiterData], byteIndex int, count float64, sequence *uint64, buf []*waiter, maxInspect int) (accepted int, more bool) {
	blk.Lock()
	defer blk.Unlock()
	if *sequence == 0 {
		*sequence = lists.Sequence()
	}
	ws, hasMore := lists.RemoveThroughBudget(buf, byteIndex, count, *sequence, maxInspect)
	//ekuma:bounded-chunk bounded by heapBatchSize (1024) under SharedDataBlock lock
	for _, w := range ws {
		w.Data.claimed.Store(true)
		if w.Data.done != nil {
			close(w.Data.done)
			accepted++
		} else if w.Data.agent.post(w) {
			accepted++
		}
	}
	//ekuma:bounded-bulk bounded by heapBatchSize (1024) under SharedDataBlock lock
	clear(ws)
	return accepted, hasMore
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
func (ag *agent) resolveWaiter(w *waiter, result heap.Value) {
	ag.resolveWaiterWith(ag, w, result)
}

func (ag *agent) resolveWaiterWith(poller poll.Poller, w *waiter, result heap.Value) {
	// Settling a waiter is an agent task. Its promise reactions use their own
	// realms' microtask queues. Enqueue without polling so w is removed from
	// asyncWaiters before any interruption can unwind.
	ag.jobs.enqueue(poll.Bounded, job{
		kind:     jobResolve,
		promise:  w.Data.promise,
		argument: result,
		env: jobEnvelope{
			context: w.Data.promiseContext,
		},
	})
	ag.asyncWaiters.remove(poller, w)
}

// hasPendingNotifications reports whether any notified waiters are waiting to be resolved.
func (ag *agent) hasPendingNotifications() bool {
	return ag.pendingNotifications != nil || !ag.mailbox.isEmpty()
}

// receiveNotifications queues resolve jobs for waiters posted to the mailbox.
func (ag *agent) receiveNotifications() {
	ag.receiveNotificationsWith(ag)
}

func (ag *agent) receiveNotificationsWith(poller poll.Poller) {
	var pacer poll.Pacer
	okResult := heap.RealmShortString(nil, "ok")
	for {
		if ag.pendingNotifications == nil {
			if ag.mailbox.isEmpty() {
				pacer.Flush(poller)
				return
			}
			ag.pendingNotifications = ag.mailbox.take()
			if ag.pendingNotifications == nil {
				pacer.Flush(poller)
				return
			}
		}
		pacer.Step(poller)
		ag.jobs.beforeEnqueue(poller)
		w := ag.pendingNotifications
		ag.pendingNotifications = w.Data.mailboxNext
		w.Data.mailboxNext = nil
		ag.resolveWaiterWith(poller, w, okResult)
	}
}

// AwaitJobs waits for work and returns false if there are no jobs or waiters.
func (ag *agent) AwaitJobs() (waited bool, err error) {
	wasRunning := ag.Running()
	ag.awaiting.Store(true)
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
				err = finalize()
				return
			}
			if r != nil {
				panic(r)
			}
			return
		}
		ag.awaiting.Store(false)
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
// When no immediate work or timed waiter deadline is pending and unhandled rejections
// are unreportable and not deferred, it resets the rejection tracker so stale rejections
// neither leak nor spin.
func (ag *agent) asyncWorkReadiness() workReadiness {
	ag.pruneOrphanWaiters()
	deadline, hasDeadline := ag.asyncWaiters.earliestDeadline()
	r := workReadiness{
		hasJobs:          !ag.jobs.isEmpty(),
		hasMailbox:       ag.hasPendingNotifications(),
		hasRejections:    ag.rejections.hasReportable(),
		hasFinalizations: ag.finalizationPending(),
		hasAsyncWaiters:  !ag.asyncWaiters.isEmpty(),
		hasDeadline:      hasDeadline,
		earliestDeadline: deadline,
	}
	if !r.hasImmediateWork() && !r.hasDeadline && ag.rejections.live > 0 && !ag.rejections.deferred {
		ag.rejections.reset()
	}
	return r
}

func (ag *agent) waitForJobs() bool {
	var wake <-chan struct{}
	var minWait time.Duration
	for {
		ag.ResumeInterruption()
		if heap.PollerInterrupted(&ag.space.Poller) {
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
		if heap.PollerInterrupted(&ag.space.Poller) {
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
		if heap.PollerInterrupted(&ag.space.Poller) {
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

// Running reports whether a call from Go into ag is running.
func (ag *agent) Running() bool {
	return ag.entered.Load() > 0 || ag.awaiting.Load()
}

// RunJobs drains pending jobs and reports whether any ran. The agent must be idle.
func (cx *ExecutionContext) RunJobs() (ran bool, err error) {
	cx.jobsRan = false
	// enter drains the pending jobs after this empty callback returns.
	_, err = cx.enter(func() heap.Value {
		return heap.Undefined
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
	if !cx.asyncWaiters.hasExpired(now) {
		return
	}
	timedOut := heap.ObjectValue(cx.Intern("timed-out"))
	for {
		if !cx.asyncWaiters.hasExpired(now) {
			pacer.Flush(cx)
			cx.asyncWaiters.shrinkTimed(cx)
			return
		}
		pacer.Step(cx)
		cx.jobs.beforeEnqueue(cx)
		w, ok := cx.asyncWaiters.popExpired(now)
		if !ok {
			pacer.Flush(cx)
			cx.asyncWaiters.shrinkTimed(cx)
			return
		}
		// A waiter that another agent notified first is in the mailbox.
		if unlist(w) {
			cx.resolveWaiter(w, timedOut)
		} else {
			cx.asyncWaiters.shrinkTimed(cx)
		}
	}
}

// asyncWaiterToken is a uniquely owned, non-tiny heap allocation used as the
// runtime.AddCleanup target for an agent's pending asynchronous waiters.
type asyncWaiterToken struct {
	_ [2]uint64
}

// asyncWaiterBlocks tracks the shared data blocks on which an agent has pending
// asynchronous waiters, using weak pointers so unreachable blocks can still be collected.
type asyncWaiterBlocks struct {
	blocks        poll.PeakMap[weak.Pointer[heap.SharedDataBlock], int]
	blockCleanups poll.PeakMap[weak.Pointer[heap.SharedDataBlock], runtime.Cleanup]
	dead          *cleanupChannel[weak.Pointer[heap.SharedDataBlock]]
}

func compareBlockValue(blk *heap.SharedDataBlock, byteIndex int, typ element.Type, expected uint64) bool {
	b := blk.Lock()
	defer blk.Unlock()
	return element.Load(b[byteIndex:], typ) == expected
}

func sweepAgentBlocks(state *asyncWaiterBlocks) {
	//ekuma:bounded-loop GC cleanup goroutine with no execution context
	for wp := range state.blocks.All() {
		if blk := wp.Value(); blk != nil {
			state.sweepBlock(blk)
		}
	}
	//ekuma:bounded-loop GC cleanup goroutine with no execution context
	for _, c := range state.blockCleanups.All() {
		c.Stop()
	}
	if state.dead != nil {
		state.dead.close()
	}
}

func (s *asyncWaiterBlocks) sweepBlock(blk *heap.SharedDataBlock) {
	state := waiterListsOf(blk)
	if state == nil {
		return
	}
	state.MarkNeedsSweep()
	//ekuma:bounded-loop GC cleanup goroutine with no execution context; releases blk.Lock() between bounded steps
	for !sweepBlockStep(blk, state) {
	}
}

func sweepBlockStep(blk *heap.SharedDataBlock, state *blockWaiterState) bool {
	blk.Lock()
	defer blk.Unlock()
	return state.SweepStep(64)
}

const (
	// minShrinkWaitersPeak is the peak map size above which asyncWaiters can shrink s.all.
	minShrinkWaitersPeak = 64

	// minShrinkTimedCap is the capacity above which asyncWaiters can shrink s.timed.
	minShrinkTimedCap = 64
)

// asyncWaiters holds the waiters of Atomics.waitAsync of an agent until the job that resolves
// their promise is queued.
// The waiter lists of the data blocks refer to them weakly, so that an agent that is dropped while
// waiting is collected.
type asyncWaiters struct {
	// timed holds the waiters with a deadline. Each of them is also in all.
	//ekuma:retention-policy active timed Atomics.waitAsync min-heap; shrunk via shrinkTimed on removal
	timed waiterHeap

	// seq numbers the waiters of timed by their creation.
	seq uint64

	// all holds all the waiters. A waiter that popExpired returned stays in it until the job that
	// resolves its promise is queued, which waits for the mailbox when another agent notified the
	// waiter first.
	//ekuma:retention-policy active Atomics.waitAsync waiter set; shrunk via shrinkAll on removal
	all     map[*waiter]struct{}
	allPeak int

	// indefiniteByBlock groups indefinite waiters (hasDeadline == false) by their block's
	// weak pointer so block collection can release them without scanning all waiters.
	indefiniteByBlock poll.PeakMap[weak.Pointer[heap.SharedDataBlock], *indefiniteWaiters]

	// cleanupToken, cleanup, and blocks register a single GC cleanup for the agent while it
	// has pending asynchronous waiters so dead entries are swept from live shared data blocks.
	cleanupToken *asyncWaiterToken
	cleanup      runtime.Cleanup
	blocks       *asyncWaiterBlocks

	// pendingDeadBlocks retains dead block weak pointers taken from blocks.dead across poll interrupts.
	pendingDeadBlocks []weak.Pointer[heap.SharedDataBlock]
}

type indefiniteWaiters struct {
	waiters poll.PeakMap[*waiter, struct{}]
}

func (s *asyncWaiters) shrinkIndefinite(poller poll.Poller, ws *indefiniteWaiters) {
	ws.waiters.ShrinkIfNeeded(poller, minShrinkWaitersPeak)
}

func (s *asyncWaiters) isEmpty() bool {
	return len(s.all) == 0
}

func (s *asyncWaiters) hasDeadline() bool {
	return len(s.timed) != 0
}

// beforeAdd charges the heap allocations performed by Wait and add before compareAndAdd
// acquires blk.Lock() and publishes the waiter. Once compareAndAdd returns true, add runs
// without polling so an InterruptSignal cannot leave an untracked waiter on blk.
func (s *asyncWaiters) beforeAdd(p poll.Poller, blk *heap.SharedDataBlock, hasDeadline bool) {
	poll.BeforeAllocFor[waiter](p, 1)
	poll.BeforeAllocFor[promiseObject](p, 1)
	if waiterListsOf(blk) == nil {
		poll.BeforeAllocFor[blockWaiterState](p, 1)
	}
	waiterlist.BeforeAdd[waiterData](p)
	poll.BeforeAllocFor[*waiter](p, 1)
	if s.blocks == nil {
		poll.BeforeAllocFor[asyncWaiterBlocks](p, 1)
		poll.BeforeAllocFor[asyncWaiterToken](p, 1)
	}
	wp := weak.Make(blk)
	if s.blocks == nil || !s.blocks.blocks.Has(wp) {
		poll.BeforeAllocFor[struct {
			key   weak.Pointer[heap.SharedDataBlock]
			value int
		}](p, 1)
	}
	if hasDeadline {
		if len(s.timed) == cap(s.timed) {
			poll.BeforeAllocFor[*waiter](p, max(1, cap(s.timed)*2))
		}
		return
	}
	if s.indefiniteByBlock.At(wp) == nil {
		poll.BeforeAllocFor[indefiniteWaiters](p, 1)
		s.indefiniteByBlock.BeforeSet(p)
		if s.blocks == nil || s.blocks.dead == nil {
			poll.BeforeAllocFor[cleanupChannel[weak.Pointer[heap.SharedDataBlock]]](p, 1)
		}
		poll.BeforeAllocFor[struct {
			key   weak.Pointer[heap.SharedDataBlock]
			value runtime.Cleanup
		}](p, 1)
	}
	poll.BeforeAllocFor[struct {
		key   *waiter
		value struct{}
	}](p, 1)
}

func (s *asyncWaiters) add(ag *agent, blk *heap.SharedDataBlock, w *waiter) {
	if s.all == nil {
		s.all = map[*waiter]struct{}{}
	}
	s.all[w] = struct{}{}
	if len(s.all) > s.allPeak {
		s.allPeak = len(s.all)
	}
	if s.blocks == nil {
		s.blocks = &asyncWaiterBlocks{}
		s.cleanupToken = &asyncWaiterToken{}
		s.cleanup = runtime.AddCleanup(s.cleanupToken, sweepAgentBlocks, s.blocks)
	}
	wp := w.Data.block
	s.blocks.blocks.Set(wp, s.blocks.blocks.At(wp)+1)
	if w.Data.hasDeadline {
		w.Data.seq = s.seq
		s.seq++
		containerheap.Push(&s.timed, w)
		return
	}
	ws := s.indefiniteByBlock.At(wp)
	if ws == nil {
		ws = &indefiniteWaiters{}
		s.indefiniteByBlock.Set(wp, ws)
		if s.blocks.dead == nil {
			s.blocks.dead = &cleanupChannel[weak.Pointer[heap.SharedDataBlock]]{}
			s.blocks.dead.init(&ag.mailbox)
		}
		q := s.blocks.dead
		s.blocks.blockCleanups.Set(wp, runtime.AddCleanup(blk, func(wp weak.Pointer[heap.SharedDataBlock]) {
			q.push(wp)
		}, wp))
	}
	ws.waiters.Set(w, struct{}{})
}

// remove removes w and its deadline, if it has one.
func (s *asyncWaiters) remove(poller poll.Poller, w *waiter) {
	var removedAll bool
	var shrinkWS *indefiniteWaiters
	var removedIndefiniteBlock bool
	if _, ok := s.all[w]; ok {
		removedAll = true
		delete(s.all, w)
		wp := w.Data.block
		if !w.Data.hasDeadline {
			shrinkWS, removedIndefiniteBlock = s.detachIndefinite(wp, w)
		}
		if s.blocks != nil {
			if n := s.blocks.blocks.At(wp) - 1; n > 0 {
				s.blocks.blocks.Set(wp, n)
			} else {
				s.blocks.blocks.Delete(wp)
			}
			if len(s.all) == 0 {
				s.clearCleanup()
			}
		}
	}
	var removedTimed bool
	if w.Data.timedIndex >= 0 {
		containerheap.Remove(&s.timed, w.Data.timedIndex)
		removedTimed = true
	}
	if shrinkWS != nil {
		s.shrinkIndefinite(poller, shrinkWS)
	}
	if removedIndefiniteBlock {
		s.shrinkIndefiniteBlocks(poller)
	}
	if removedAll {
		s.shrinkAll(poller)
	}
	if removedTimed {
		s.shrinkTimed(poller)
	}
}

func (s *asyncWaiters) detachIndefinite(wp weak.Pointer[heap.SharedDataBlock], w *waiter) (*indefiniteWaiters, bool) {
	ws := s.indefiniteByBlock.At(wp)
	if ws == nil {
		return nil, false
	}
	ws.waiters.Delete(w)
	if ws.waiters.Len() == 0 {
		s.indefiniteByBlock.Delete(wp)
		if s.blocks != nil {
			if c, ok := s.blocks.blockCleanups.Get(wp); ok {
				c.Stop()
				s.blocks.blockCleanups.Delete(wp)
			}
		}
		return nil, true
	}
	return ws, false
}

// pruneOrphanWaiters releases indefinite asynchronous waiters whose shared data blocks have
// been collected and that have no claimed or pending notification.
func (ag *agent) pruneOrphanWaiters() {
	ag.asyncWaiters.pruneOrphanWaiters(ag)
}

func (s *asyncWaiters) pruneOrphanWaiters(poller poll.Poller) {
	if len(s.pendingDeadBlocks) == 0 && (s.blocks == nil || s.blocks.dead == nil || !s.blocks.dead.isPending()) {
		return
	}
	var pacer poll.Pacer
	for {
		if len(s.pendingDeadBlocks) == 0 {
			if s.blocks == nil || s.blocks.dead == nil || !s.blocks.dead.isPending() {
				break
			}
			s.pendingDeadBlocks = s.blocks.dead.take()
			if len(s.pendingDeadBlocks) == 0 {
				break
			}
			continue
		}
		pacer.Step(poller)
		last := len(s.pendingDeadBlocks) - 1
		wp := s.pendingDeadBlocks[last]
		ws := s.indefiniteByBlock.At(wp)
		if ws != nil {
			for w := range ws.waiters.All() {
				pacer.Step(poller)
				if w.Data.claimed.Load() {
					continue
				}
				ws.waiters.Delete(w)
				delete(s.all, w)
				if s.blocks != nil {
					if n := s.blocks.blocks.At(wp) - 1; n > 0 {
						s.blocks.blocks.Set(wp, n)
					} else {
						s.blocks.blocks.Delete(wp)
					}
				}
			}
			if s.blocks != nil {
				s.blocks.blockCleanups.Delete(wp)
			}
			if ws.waiters.Len() == 0 {
				s.indefiniteByBlock.Delete(wp)
			}
		}
		s.pendingDeadBlocks[last] = weak.Pointer[heap.SharedDataBlock]{}
		s.pendingDeadBlocks = s.pendingDeadBlocks[:last]
		if last == 0 {
			s.pendingDeadBlocks = nil
		}
		if len(s.all) == 0 {
			s.clearCleanup()
		}
		if ws != nil && ws.waiters.Len() > 0 {
			s.shrinkIndefinite(poller, ws)
		}
	}
	pacer.Flush(poller)
	s.shrinkIndefiniteBlocks(poller)
	s.shrinkAll(poller)
}

func (s *asyncWaiters) shrinkIndefiniteBlocks(p poll.Poller) {
	s.indefiniteByBlock.ShrinkIfNeeded(p, minShrinkWaitersPeak)
	if s.blocks != nil {
		s.blocks.blockCleanups.ShrinkIfNeeded(p, minShrinkWaitersPeak)
	}
}

func (s *asyncWaiters) shrinkAll(p poll.Poller) {
	n := len(s.all)
	if poll.ShouldShrinkMap(n, s.allPeak, minShrinkWaitersPeak) {
		s.all = poll.ShrinkMap(p, s.all, s.allPeak, minShrinkWaitersPeak)
		s.allPeak = n
	}
	if s.blocks != nil {
		s.blocks.blocks.ShrinkIfNeeded(p, minShrinkWaitersPeak)
	}
}

func (s *asyncWaiters) shrinkTimed(poller poll.Poller) {
	s.timed = poll.ShrinkSlice(poller, s.timed, minShrinkTimedCap)
}

func (s *asyncWaiters) clearCleanup() {
	s.pendingDeadBlocks = nil
	if s.blocks == nil {
		return
	}
	s.cleanup.Stop()
	s.cleanup = runtime.Cleanup{}
	s.cleanupToken = nil
	//ekuma:bounded-loop stops block cleanups during agent teardown or when last waiter is removed
	for _, c := range s.blocks.blockCleanups.All() {
		c.Stop()
	}
	s.blocks.blockCleanups.Reset()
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

// hasExpired reports whether the earliest timed waiter has reached now.
func (s *asyncWaiters) hasExpired(now time.Time) bool {
	return len(s.timed) != 0 && !s.timed[0].Data.deadline.After(now)
}

// popExpired returns the waiter with the earliest deadline, if that is not after now. It removes
// the deadline but not the waiter.
func (s *asyncWaiters) popExpired(now time.Time) (*waiter, bool) {
	if !s.hasExpired(now) {
		return nil, false
	}
	return containerheap.Pop(&s.timed).(*waiter), true
}
