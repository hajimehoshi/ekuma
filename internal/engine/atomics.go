// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"container/heap"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/waiterlist"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	"github.com/hajimehoshi/ekuma/internal/xerrors"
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
// A waiter of Atomics.waitAsync that another agent notifies is posted to the mailbox of its agent,
// which resolves its promise on its own goroutine when it runs the jobs. A waiter whose resolve
// job was discarded on interruption is also returned to the mailbox. [agent.AwaitJobs] returns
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

	// block is the data block whose waiter lists the waiter is added to.
	block *storage.SharedDataBlock

	// deadline is [[TimeoutTime]] of a waiter with a finite timeout.
	deadline time.Time

	// timedOut records that the waiter expired rather than being notified, so a discarded
	// resolve job re-queued into the mailbox settles with "timed-out".
	timedOut bool

	// aborted is set under the agent's mailbox mutex if a panicking wait discards the waiter
	// before registering it, so a concurrent post ignores it.
	aborted bool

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

// mailbox holds Atomics.waitAsync waiters waiting for their resolve jobs to be queued: waiters
// notified by other agents and waiters whose resolve jobs were preserved across an interruption.
// Its methods may be called from any goroutine.
type mailbox struct {
	mu sync.Mutex

	// notified are the queued waiters of Atomics.waitAsync, oldest first. It is guarded by mu.
	notified []*waiter

	// count is len(notified), for checking without mu.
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
	if w.Data.aborted {
		return false
	}
	m.notified = append(m.notified, w)
	m.count.Store(int32(len(m.notified)))
	return true
}

func (m *mailbox) prepend(ws []*waiter) {
	if len(ws) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := make([]*waiter, 0, len(ws)+len(m.notified))
	for _, w := range ws {
		if !w.Data.aborted {
			kept = append(kept, w)
		}
	}
	if len(kept) == 0 {
		return
	}
	m.notified = append(kept, m.notified...)
	m.count.Store(int32(len(m.notified)))
}

// abort marks w as discarded and removes it from the mailbox if it was already posted.
func (m *mailbox) abort(w *waiter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w.Data.aborted = true
	for i, queued := range m.notified {
		if queued == w {
			copy(m.notified[i:], m.notified[i+1:])
			m.notified[len(m.notified)-1] = nil
			m.notified = m.notified[:len(m.notified)-1]
			m.count.Store(int32(len(m.notified)))
			return
		}
	}
}

// take removes and returns the notified waiters.
func (m *mailbox) take() []*waiter {
	m.mu.Lock()
	defer m.mu.Unlock()
	ws := m.notified
	m.notified = nil
	m.count.Store(0)
	return ws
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
	w := &waiter{
		Data: waiterData{
			agent:      cx.agent,
			block:      blk,
			timedIndex: -1,
		},
	}
	if async {
		w.Data.promise = cx.NewPromiseObject(cx.Intrinsic(storage.IntrinsicPromisePrototype))
		w.Data.promiseContext = cx
	} else {
		w.Data.done = make(chan struct{})
		if cx.Interrupted() {
			cx.Poll()
		}
	}
	add := timeout > 0
	if !compareAndAdd(blk, w, byteIndex, t.ElementType(), v, add) {
		return cx.NewString("not-equal"), false
	}
	if !add {
		return cx.NewString("timed-out"), false
	}
	if async {
		cx.asyncWaiters.add(w)
	}
	var deadline time.Time
	var waitDuration time.Duration
	var hasDeadline bool
	// A timeout that a time.Duration cannot hold, about 292 years, never expires.
	if ns := timeout * float64(time.Millisecond); ns < math.MaxInt64 {
		waitDuration = time.Duration(ns)
		hasDeadline = true
		var now time.Time
		func() {
			var ok bool
			defer func() {
				if !ok {
					if async {
						cx.asyncWaiters.remove(w)
					}
					if !unlist(w) {
						if async {
							cx.mailbox.abort(w)
						}
						// Forward the notification to whichever waiter is currently first on byteIndex.
						cx.forwardNotification(blk, byteIndex)
					}
				}
			}()
			now = cx.Now()
			ok = true
		}()
		deadline = now.Add(waitDuration)
	}
	if !async {
		return cx.suspend(w, byteIndex, deadline, waitDuration, hasDeadline), false
	}
	// A re-entrant Atomics.notify inside cx.Now may have already resolved and removed w.
	if hasDeadline && cx.asyncWaiters.has(w) {
		cx.asyncWaiters.setDeadline(w, deadline)
	}
	return storage.RawObjectValue(w.Data.promise), true
}

// compareAndAdd reports whether the element of the type t at byteIndex of blk has the encoding v,
// and then adds w to the waiter list of byteIndex when add is set.
func compareAndAdd(blk *storage.SharedDataBlock, w *waiter, byteIndex int, t element.Type, v uint64, add bool) bool {
	b := blk.Lock()
	defer blk.Unlock()
	if !element.Equal(t, element.Load(b[byteIndex:], t), v) {
		return false
	}
	if add {
		lists := waiterListsOf(blk)
		if lists == nil {
			lists = &waiterlist.Lists[waiterData]{}
			blk.SetWaiterLists(lists)
		}
		lists.Add(byteIndex, w)
	}
	return true
}

// waiterListsOf returns the waiter lists of the locked block blk by byte index, or nil when no
// waiter was added. A waiter is held by its agent: by the suspended call of a synchronous wait, and
// by the agent of an asynchronous one.
func waiterListsOf(blk *storage.SharedDataBlock) *waiterlist.Lists[waiterData] {
	lists, _ := blk.WaiterLists().(*waiterlist.Lists[waiterData])
	return lists
}

// unlist removes w, which was added to a waiter list, from it and reports whether it was there.
func unlist(w *waiter) bool {
	blk := w.Data.block
	blk.Lock()
	defer blk.Unlock()
	return waiterListsOf(blk).Remove(w)
}

// removeWaiters implements RemoveWaiters: it removes and returns the first count waiters of
// byteIndex of blk. count must not be negative and may be +Inf.
func removeWaiters(blk *storage.SharedDataBlock, byteIndex int, count float64) []*waiter {
	blk.Lock()
	defer blk.Unlock()
	lists := waiterListsOf(blk)
	if lists == nil {
		return nil
	}
	return lists.RemoveFirst(byteIndex, count)
}

// minClockPoll is the shortest wait before re-checking a host clock that lagged behind a timer.
const minClockPoll = time.Millisecond

// suspend implements SuspendThisAgent for the synchronous waiter w, which is in its list,
// and returns the result of the wait.
func (cx *ExecutionContext) suspend(w *waiter, byteIndex int, deadline time.Time, waitDuration time.Duration, hasDeadline bool) storage.Value {
	var consumed bool
	// An interruption or panic leaves the list, forwarding any notification that already popped w.
	defer func() {
		if !consumed && !unlist(w) {
			cx.forwardNotification(w.Data.block, byteIndex)
		}
	}()
	var timer *time.Timer
	var expired <-chan time.Time
	if hasDeadline {
		timer = time.NewTimer(waitDuration)
		defer timer.Stop()
		expired = timer.C
	}
	wake := cx.mailbox.wakeChan()
	if cx.PendingInterruptCause() != nil {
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
			if d := deadline.Sub(now); d > 0 {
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
			if cx.PendingInterruptCause() != nil {
				cx.Poll()
			}
		}
	}
}

// NotifyWaiters implements RemoveWaiters and NotifyWaiter for the waiters of byteIndex of the
// shared buffer b, which may belong to any agent: it notifies the first count waiters, and returns
// how many it notified. count must not be negative and may be +Inf.
func (cx *ExecutionContext) NotifyWaiters(b *storage.ArrayBuffer, byteIndex int, count float64) int {
	ws := removeWaiters(b.SharedDataBlock(), byteIndex, count)
	for _, w := range ws {
		switch {
		case w.Data.done != nil:
			close(w.Data.done)
		case w.Data.agent == cx.agent:
			cx.resolveWaiter(w, "ok")
		default:
			w.Data.agent.post(w)
		}
	}
	return len(ws)
}

// forwardNotification delivers a single notification to the next waiter on byteIndex of blk.
func (cx *ExecutionContext) forwardNotification(blk *storage.SharedDataBlock, byteIndex int) {
	ws := removeWaiters(blk, byteIndex, 1)
	if len(ws) == 0 {
		return
	}
	w := ws[0]
	if w.Data.done != nil {
		close(w.Data.done)
		return
	}
	// Post even same-agent waiters to the mailbox: forwarding runs during a panic unwind whose
	// outer enterBoundary will run dropJobs, so a queued resolve job would be discarded.
	w.Data.agent.post(w)
}

// post hands the waiter w of ag, which another agent notified, to ag. It may be called from any
// goroutine.
func (ag *agent) post(w *waiter) {
	if ag.mailbox.add(w) {
		ag.mailbox.poke()
	}
}

// resolveWaiter implements EnqueueResolveInAgentJob for the asynchronous waiter w of ag, which is
// no longer in its list. dropJobs re-queues w into the mailbox if an interruption discards the
// resolve job before it runs.
func (ag *agent) resolveWaiter(w *waiter, result wtf8.String) {
	ag.asyncWaiters.remove(w)
	w.Data.timedOut = result == "timed-out"
	// Settling a waiter is an agent task. Its promise reactions use their own
	// realms' microtask queues.
	ag.jobs.enqueue(job{
		kind:     jobResolve,
		promise:  w.Data.promise,
		argument: w.Data.promiseContext.NewString(result),
		env: jobEnvelope{
			context: w.Data.promiseContext,
		},
		waiter: w,
	})
}

// receiveNotifications queues the resolve jobs of the waiters that other agents notified
// (or whose resolve jobs were preserved across an interruption), and reports whether there were any.
func (ag *agent) receiveNotifications() bool {
	if ag.mailbox.isEmpty() {
		return false
	}
	for _, w := range ag.mailbox.take() {
		result := wtf8.String("ok")
		if w.Data.timedOut {
			result = "timed-out"
		}
		ag.resolveWaiter(w, result)
	}
	return true
}

// AwaitJobs waits for pending jobs, a waiter notification or a timeout. It returns
// false if there are no jobs or waiters, or an InterruptedError if interrupted.
func (ag *agent) AwaitJobs() (waited bool, err error) {
	ag.awaiting = true
	defer func() {
		ag.awaiting = false
		if r := recover(); r != nil {
			switch sig := r.(type) {
			case *storage.InterruptSignal:
				ag.ClearRaised()
				cause, _ := abortCauseForPanic(sig)
				ag.dropJobs(cause)
				waited = false
				err = &InterruptedError{
					Cause: sig.Cause,
				}
			case *xerrors.InternalError:
				ag.abortCause = nil
				ag.ClearRaised()
				ag.dropJobs(sig)
				waited = false
				err = sig
			default:
				ag.abortCause = nil
				ag.ClearRaised()
				ag.dropJobs(&PanicError{
					Value: r,
				})
				panic(r)
			}
			return
		}
		ag.ClearRaised()
		if ag.abortCause != nil {
			cause := ag.abortCause
			ag.abortCause = nil
			waited = false
			if internal, ok := cause.(*xerrors.InternalError); ok {
				err = internal
			}
			ag.dropJobs(cause)
		}
	}()
	var wake <-chan struct{}
	var minWait time.Duration
	for {
		if cause := ag.PendingInterruptCause(); cause != nil {
			err := &InterruptedError{
				Cause: *cause,
			}
			ag.dropJobs(err)
			return false, err
		}
		if ag.abortCause != nil {
			return false, nil
		}
		if !ag.jobs.isEmpty() || ag.FinalizationPending() || !ag.mailbox.isEmpty() {
			return true, nil
		}
		if ag.asyncWaiters.isEmpty() {
			return false, nil
		}
		if wake == nil {
			// Ensure the wakeup channel exists before re-checking interrupt/mailbox state.
			wake = ag.mailbox.wakeChan()
			continue
		}
		expired, lagged := ag.awaitWake(wake, minWait)
		if expired {
			return true, nil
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
	deadline, ok := ag.asyncWaiters.earliestDeadline()
	if ok {
		d := deadline.Sub(ag.Now())
		if ag.abortCause != nil || ag.PendingInterruptCause() != nil {
			return false, false
		}
		if d <= 0 {
			return true, false
		}
		if !ag.jobs.isEmpty() || ag.FinalizationPending() || !ag.mailbox.isEmpty() {
			return false, false
		}
		t := time.NewTimer(max(d, minWait))
		defer t.Stop()
		timerCh = t.C
	}
	select {
	case <-timerCh:
		// The timer measures real time, which the clock may run behind.
		now := ag.Now()
		if ag.abortCause != nil || ag.PendingInterruptCause() != nil {
			return false, false
		}
		if !deadline.After(now) {
			return true, false
		}
		return false, true
	case <-wake:
		return false, false
	}
}

// Running reports whether a call from Go into ag is running.
func (ag *agent) Running() bool {
	return ag.entered > 0 || ag.awaiting
}

// RunJobs runs the pending jobs, as the end of an outermost call into cx does, and reports
// whether any job ran and whether execution aborted. It must not be called while
// [agent.Running] reports true.
func (cx *ExecutionContext) RunJobs() (ran, aborted bool, err error) {
	cx.jobsRan = false
	cx.jobsAborted = false
	// enter drains the pending jobs after this empty callback returns.
	_, err = cx.enter(func() storage.Value {
		return storage.Undefined
	})
	return cx.jobsRan, cx.jobsAborted, err
}

// expireWaiters runs the timeout jobs of the waiters whose deadline has passed, and reports
// whether there were any.
func (cx *ExecutionContext) expireWaiters() bool {
	if !cx.asyncWaiters.hasDeadline() {
		return false
	}
	now := cx.Now()
	if cx.abortCause != nil {
		return false
	}
	var expired bool
	for {
		w, ok := cx.asyncWaiters.popExpired(now)
		if !ok {
			break
		}
		// A waiter that another agent notified first is in the mailbox.
		if unlist(w) {
			cx.resolveWaiter(w, "timed-out")
			expired = true
		}
	}
	return expired
}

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
}

func (s *asyncWaiters) isEmpty() bool {
	return len(s.all) == 0
}

func (s *asyncWaiters) hasDeadline() bool {
	return len(s.timed) != 0
}

func (s *asyncWaiters) has(w *waiter) bool {
	_, ok := s.all[w]
	return ok
}

// add adds w without a deadline.
func (s *asyncWaiters) add(w *waiter) {
	if s.all == nil {
		s.all = map[*waiter]struct{}{}
	}
	s.all[w] = struct{}{}
}

// setDeadline gives the added waiter w, which has no deadline, the given deadline.
func (s *asyncWaiters) setDeadline(w *waiter, deadline time.Time) {
	w.Data.deadline = deadline
	w.Data.seq = s.seq
	s.seq++
	heap.Push(&s.timed, w)
}

// remove removes w and its deadline, if it has one.
func (s *asyncWaiters) remove(w *waiter) {
	delete(s.all, w)
	if w.Data.timedIndex >= 0 {
		heap.Remove(&s.timed, w.Data.timedIndex)
	}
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
func (s *asyncWaiters) popExpired(now time.Time) (*waiter, bool) {
	if len(s.timed) == 0 || s.timed[0].Data.deadline.After(now) {
		return nil, false
	}
	return heap.Pop(&s.timed).(*waiter), true
}
