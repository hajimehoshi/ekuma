// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"crypto/subtle"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/xerrors"
)

// hostContext is the host state in effect during an entry into the agent.
type hostContext struct {
	continuationData any

	// enteredRealm stays fixed across ordinary cross-realm calls.
	enteredRealm *realm
}

// jobEnvelope bundles the execution realm and captured continuation data for an asynchronous
// job, cleanup callback, or module resumption.
type jobEnvelope struct {
	context          *ExecutionContext
	continuationData any
}

func (cx *ExecutionContext) currentJobEnvelope() jobEnvelope {
	return jobEnvelope{
		context:          cx,
		continuationData: cx.continuationData,
	}
}

func (cx *ExecutionContext) contextJobEnvelope(target *ExecutionContext) jobEnvelope {
	return jobEnvelope{
		context:          target,
		continuationData: cx.continuationData,
	}
}

func (cx *ExecutionContext) promiseJobEnvelope(callback *storage.Object) jobEnvelope {
	return jobEnvelope{
		context:          cx.promiseJobContext(callback),
		continuationData: cx.continuationData,
	}
}

func (e jobEnvelope) withContext(target *ExecutionContext) jobEnvelope {
	return jobEnvelope{
		context:          target,
		continuationData: e.continuationData,
	}
}

func (e jobEnvelope) forCallback(callback *storage.Object) jobEnvelope {
	return e.withContext(e.context.promiseJobContext(callback))
}

func (e jobEnvelope) hasDetachedGlobal() bool {
	return e.context.trackJobRealms && e.context.hasDetachedGlobal(e.context.realm)
}

// enter installs the envelope's host state across calls in its execution realm.
func (e jobEnvelope) enter(f func(cx *ExecutionContext)) {
	cx := e.context
	// The outer host call already entered the only realm in a single-realm agent.
	if cx.trackJobRealms {
		caller := cx.activate()
		entered := cx.enteredRealm
		cx.enteredRealm = cx.realm
		defer func() {
			cx.enteredRealm = entered
			caller.activate()
		}()
	}
	previous := cx.continuationData
	cx.continuationData = e.continuationData
	defer cx.SetContinuationData(previous)
	f(cx)
}

// runIfAttached runs f inside e when its realm is attached, and reports whether f ran.
func (e jobEnvelope) runIfAttached(f func(cx *ExecutionContext)) bool {
	if e.hasDetachedGlobal() {
		return false
	}
	e.enter(f)
	return true
}

// enter runs f as a call from Go and drains jobs at the outermost boundary, including
// after a JavaScript exception.
//
// An interruption or internal failure ends the outermost such call. When a host callback
// enters the engine again, the signal passes through that inner call and the Go code.
func (cx *ExecutionContext) enter(f func() storage.Value) (result storage.Value, err error) {
	return cx.enterWithJobs(f, true)
}

// enterNoJobs runs f as a call from Go without draining jobs or reporting uncaught exceptions.
func (cx *ExecutionContext) enterNoJobs(f func() storage.Value) (result storage.Value, err error) {
	return cx.enterWithJobs(f, false)
}

func (cx *ExecutionContext) enterWithJobs(f func() storage.Value, drainJobs bool) (result storage.Value, err error) {
	if previous := cx.activate(); previous != cx {
		defer previous.activate()
	}
	if cx.entered.Load() > 0 {
		return cx.enterBoundary(f, drainJobs)
	}
	cx.enteredRealm = cx.realm
	cx.captureThrowSites = drainJobs && cx.realm.exceptionReporter != nil
	defer func() {
		cx.enteredRealm = nil
		cx.captureThrowSites = false
		cx.thrownAt = throwSite{}
	}()
	// Data independent timing stays enabled for the goroutine across rescheduling, so the
	// nested calls need nothing more.
	subtle.WithDataIndependentTiming(func() {
		result, err = cx.enterBoundary(f, drainJobs)
	})
	return result, err
}

// parsePoll returns the poller of a parse, which calls poller. While JavaScript is running,
// it also stops the parse at an interruption.
func (cx *ExecutionContext) parsePoll(poller poll.Poller) poll.Poller {
	if !cx.Running() {
		// An interruption ends a call from Go, and there is none outside running JavaScript.
		return poller
	}
	if poller == nil {
		return cx
	}
	return poll.Func(func() {
		cx.Poll()
		poller.Poll()
	})
}

// runningPoll returns cx while JavaScript is running, or nil otherwise.
func (cx *ExecutionContext) runningPoll() poll.Poller {
	if cx.Running() {
		return cx
	}
	return nil
}

// enterBoundary implements [ExecutionContext.enter] and [ExecutionContext.enterNoJobs].
func (cx *ExecutionContext) enterBoundary(f func() storage.Value, drainJobs bool) (result storage.Value, err error) {
	outermost := cx.entered.Add(1) == 1
	if !outermost {
		cx.entryFrames = append(cx.entryFrames, len(cx.frames))
		cx.entryNatives = append(cx.entryNatives, len(cx.natives))
	}
	var completed bool
	defer func() {
		cx.entered.Add(-1)
		if !outermost {
			cx.entryFrames = cx.entryFrames[:len(cx.entryFrames)-1]
			cx.entryNatives = cx.entryNatives[:len(cx.entryNatives)-1]
		}
		if !completed {
			cx.activate()
			result, err = storage.Undefined, cx.endFailure(recover())
			return
		}
		if outermost {
			cx.ClearKeptObjects()
			cx.ReleaseTransCache()
			cx.clearStale()
			cx.releaseStack()
		}
	}()
	// A host callback that recovered an interruption runs no more JavaScript.
	cx.ResumeInterruption()
	if !drainJobs {
		if !cx.protect(func() {
			result = f()
		}) {
			result, err = storage.Undefined, cx.takeException()
		}
		cx.ResumeInterruption()
		completed = true
		return result, err
	}
	if !cx.protect(func() {
		ok := cx.protect(func() {
			result = f()
		})
		cx.ResumeInterruption()
		thrown := cx.takeThrown()
		site := cx.thrownAt
		if !ok && outermost {
			cx.reportUncaughtException(thrown, site)
		}
		if outermost {
			cx.ClearKeptObjects()
			cx.clearStale()
		}
		cx.runJobs()
		cx.ResumeInterruption()
		if !ok {
			cx.thrown, cx.thrownAt = thrown, site
			panic(errThrow)
		}
	}) {
		result, err = storage.Undefined, cx.takeException()
	}
	completed = true
	return result, err
}

// EnterPoll marks a host-side context-aware call that recovers interruption signals.
func (h *Host) EnterPoll() {
	h.pollDepth++
}

// LeavePoll ends a host-side context-aware call started with [Host.EnterPoll].
func (h *Host) LeavePoll() {
	h.pollDepth--
}

// canPoll reports whether interruption polling is active for cx.
func (cx *ExecutionContext) canPoll() bool {
	return cx.pollDepth > 0
}

// endFailure propagates nested failures and releases the abandoned interpreter stack
// once the last call has unwound. A nil r here means runtime.Goexit.
func (ag *agent) endFailure(r any) error {
	switch v := r.(type) {
	case *storage.InterruptSignal:
		if ag.OwnsInterrupt(v) {
			ag.discardStack()
			return ag.RecoverInterrupt(v)
		}
	case *xerrors.InternalError:
		if v.Claim(ag) {
			ag.discardStack()
			return ag.RecoverInterrupt(v)
		}
	}
	ag.Discard()
	if r != nil {
		panic(r)
	}
	return nil
}

// During a nested failure, the enclosing defers still refer to the stack.
func (ag *agent) discardStack() {
	if ag.Running() {
		return
	}
	ag.closeUpvals(0)
	ag.openUpvals = nil
	ag.stack, ag.frames, ag.natives, ag.entryFrames, ag.entryNatives = nil, nil, nil, nil, nil
	ag.sp, ag.stackHigh, ag.framesHigh, ag.depth = 0, 0, 0, 0
	ag.callerRealm = nil
	ag.thrown = storage.Undefined
	ag.ClearKeptObjects()
	ag.ReleaseTransCache()
}

// IsEngineUnwind reports whether r is an internal engine exception unwind or
// an interruption signal owned by ag.
func (ag *agent) IsEngineUnwind(r any) bool {
	if r == any(errThrow) {
		return true
	}
	if sig, ok := r.(*storage.InterruptSignal); ok {
		return ag.OwnsInterrupt(sig)
	}
	return false
}

// RecoverInterrupt returns the failure of an outermost call and propagates other panics.
func (ag *agent) RecoverInterrupt(r any) error {
	switch v := r.(type) {
	case *storage.InterruptSignal:
		if ag.OwnsInterrupt(v) {
			if !ag.Running() {
				ag.ClearRaised()
				return &InterruptedError{
					Cause: v.Cause,
				}
			}
		}
	case *xerrors.InternalError:
		if v.Claim(ag) {
			if !ag.Running() {
				ag.failure.Store(nil)
				return v
			}
			ag.failure.Store(v)
		}
	}
	panic(r)
}

// Discard permanently stops the agent and unregisters its asynchronous waiters.
func (ag *agent) Discard() {
	ag.unusable.Store(true)
	if ag.Running() {
		return
	}
	if ag.discarded.Swap(true) {
		return
	}
	ag.discardStack()
	for w := range ag.asyncWaiters.all {
		unlist(w)
	}
	for w := ag.mailbox.close(); w != nil; {
		next := w.Data.mailboxNext
		blk := w.Data.mailboxBlock
		w.Data.mailboxPrev = nil
		w.Data.mailboxNext = nil
		w.Data.mailboxBlock = nil
		w.Data.inMailbox = false
		if blk != nil {
			forwardNotification(nil, blk, w)
		}
		w = next
	}
	if ag.asyncWaiters.blocks != nil {
		for _, c := range ag.asyncWaiters.blocks.blockCleanups {
			c.Stop()
		}
	}
	ag.asyncWaiters.clearCleanup()
	ag.asyncWaiters = asyncWaiters{}
	ag.jobs = jobQueue{}
	ag.rejections = rejectionTracker{}
	if ag.finalization != nil {
		ag.finalization.discard()
		ag.finalization = nil
	}
}

func (cx *ExecutionContext) reportUncaughtException(thrown storage.Value, site throwSite) {
	if cx.realm.exceptionReporter != nil {
		cx.protect(func() {
			cx.realm.exceptionReporter(thrown, site.location(cx))
		})
		cx.thrown = storage.Undefined
	}
}
