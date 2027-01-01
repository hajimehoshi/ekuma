// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"crypto/subtle"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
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

func (cx *ExecutionContext) promiseJobEnvelope(callback *heap.Object) jobEnvelope {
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

func (e jobEnvelope) forCallback(callback *heap.Object) jobEnvelope {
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
// An interruption or internal failure stops the entire chain of calls.
func (cx *ExecutionContext) enter(f func() heap.Value) (result heap.Value, err error) {
	return cx.enterWithJobs(f, true)
}

// enterNoJobs runs f as a call from Go without draining jobs or reporting uncaught exceptions.
func (cx *ExecutionContext) enterNoJobs(f func() heap.Value) (result heap.Value, err error) {
	return cx.enterWithJobs(f, false)
}

func (cx *ExecutionContext) enterWithJobs(f func() heap.Value, drainJobs bool) (result heap.Value, err error) {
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

type parsePoller struct {
	first     poll.Poller
	second    poll.Poller
	allocDebt int
}

func (p *parsePoller) Poll() {
	p.allocDebt = 0
	p.first.Poll()
	p.second.Poll()
}

func (p *parsePoller) ChargeAlloc(bytes int) {
	if bytes <= 0 {
		return
	}
	if ac, ok := p.first.(poll.AllocCharger); ok {
		ac.ChargeAlloc(bytes)
	}
	if ac, ok := p.second.(poll.AllocCharger); ok {
		ac.ChargeAlloc(bytes)
		return
	}
	if bytes >= poll.Interval-p.allocDebt {
		p.allocDebt = 0
		p.second.Poll()
		return
	}
	p.allocDebt += bytes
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
	return &parsePoller{
		first:  cx,
		second: poller,
	}
}

// runningPoll returns cx while JavaScript is running, or nil otherwise.
func (cx *ExecutionContext) runningPoll() poll.Poller {
	if cx.Running() {
		return cx
	}
	return nil
}

// enterBoundary implements [ExecutionContext.enter] and [ExecutionContext.enterNoJobs].
func (cx *ExecutionContext) enterBoundary(f func() heap.Value, drainJobs bool) (result heap.Value, err error) {
	wasRunning := cx.Running()
	outermost := cx.entered.Add(1) == 1
	prevTransCache := heap.SpaceEnableTransCache(cx.space)
	defer heap.SpaceRestoreTransCache(cx.space, prevTransCache)
	if !outermost {
		cx.entryFrames = append(cx.entryFrames, cx.frames.len())
		cx.entryNatives = append(cx.entryNatives, len(cx.natives))
	}
	var completed bool
	defer func() {
		if !outermost {
			cx.entryFrames = cx.entryFrames[:len(cx.entryFrames)-1]
			cx.entryNatives = cx.entryNatives[:len(cx.entryNatives)-1]
		}
		if !completed {
			cx.activate()
			r := recover()
			var finalize func() error
			if !wasRunning {
				finalize = cx.prepareOutermostFailure(r)
			} else {
				cx.prepareNestedFailure(r)
			}
			cx.entered.Add(-1)
			if !wasRunning {
				result, err = heap.Undefined, finalize()
				return
			}
			if r != nil {
				panic(r)
			}
			return
		}
		// The cache sweep can poll and interrupt an otherwise completed call.
		defer func() {
			cx.entered.Add(-1)
			if !wasRunning && cx.unusable.Load() {
				cx.Discard()
			}
		}()
		if outermost {
			cx.exitReclaim()
		}
	}()
	// A nested call cannot resume a stopped execution.
	cx.ResumeInterruption()
	if !drainJobs {
		if !cx.protect(func() {
			result = f()
		}) {
			result, err = heap.Undefined, cx.takeException()
		}
	} else {
		ok := cx.protect(func() {
			result = f()
		})
		cx.checkBoundaryInterrupt()
		var thrown heap.Value
		if !ok {
			thrown = cx.takeThrown()
			if outermost {
				cx.reportUncaughtException(thrown, cx.thrownAt)
			}
		}
		var jobErr error
		if outermost {
			heap.SpaceClearKeptObjects(cx.space)
			cx.clearStale()
			if !cx.protect(func() {
				cx.runJobs()
			}) {
				jobErr = cx.takeException()
			}
		}
		if jobErr != nil {
			result, err = heap.Undefined, jobErr
		} else if !ok {
			result, err = heap.Undefined, heap.SpaceErrorOf(cx.space, thrown)
		}
	}
	cx.checkBoundaryInterrupt()
	completed = true
	return result, err
}

// checkBoundaryInterrupt resumes an active interruption or polls a pending interrupt request
// while polling is active at the engine boundary.
func (cx *ExecutionContext) checkBoundaryInterrupt() {
	cx.ResumeInterruption()
	if cx.canPoll() && heap.PollerInterrupted(&cx.space.Poller) {
		cx.Poll()
	}
}

// exitReclaim runs outermost exit cleanup in two phases: O(1) non-polling idle buffer release,
// followed by a single GC-epoch-gated weak-table and compiled-cache sweep when idle and usable.
func (cx *ExecutionContext) exitReclaim() {
	cx.releaseIdle()
	if !cx.jobs.isEmpty() || cx.unusable.Load() {
		return
	}
	cx.sweepEpoch()
}

// releaseIdle performs Phase 1 (O(1), non-polling) release of idle buffers and temporary pins.
func (ag *agent) releaseIdle() {
	heap.SpaceClearKeptObjects(&ag.space)
	heap.SpaceDisableTransCache(&ag.space)
	heap.SpaceRegExpMatcher(&ag.space).ReleaseIdle()
	ag.clearStale()
	ag.releaseFrames()
	ag.releaseOpenUpvals()
	ag.releaseValueScratch()
	ag.releaseStack()
}

// sweepEpoch performs Phase 2 (GC-epoch-gated sweep) for weak tables and compiled caches.
func (cx *ExecutionContext) sweepEpoch() {
	needSpace := heap.SpaceNeedsSweep(cx.space)
	hasCompiled := cx.codeCache.hasEntries()
	if !needSpace && !hasCompiled {
		return
	}
	ep := heap.CurrentGCEpoch()
	needSpace = needSpace && heap.GCCyclesElapsedAt(cx.lastSweepEpoch, ep)
	needCompiled := hasCompiled && heap.GCCyclesElapsedAt(cx.codeCache.epoch, ep)
	if !needSpace && !needCompiled {
		return
	}
	cx.protect(func() {
		if needSpace {
			heap.SpaceSweepStaleEpoch(cx.space, cx, ep)
			cx.lastSweepEpoch = ep
		}
		if needCompiled {
			cx.sweepCodeCache(cx, ep)
		}
	})
}

// DisableTransCache drops the strong pin on the shape transition cache and prevents re-pinning
// until restored with [Host.RestoreTransCache].
func (h *Host) DisableTransCache() bool {
	return heap.SpaceDisableTransCache(&h.agent.space)
}

// RestoreTransCache restores the transition cache state returned by [Host.DisableTransCache].
func (h *Host) RestoreTransCache(disabled bool) {
	heap.SpaceRestoreTransCache(&h.agent.space, disabled)
}

// EnterPoll marks a host-side context-aware call that recovers interruption signals.
func (h *Host) EnterPoll() {
	h.pollDepth++
}

// LeavePoll ends a host-side context-aware call started with [Host.EnterPoll].
func (h *Host) LeavePoll() {
	h.pollDepth--
}

// InHostCall reports whether the agent is inside an active host call or engine execution.
func (h *Host) InHostCall() bool {
	return h.Running() || h.pollDepth > 0
}

// inHostCall reports whether ag is inside an active host call or engine execution.
func (ag *agent) inHostCall() bool {
	return ag.Running() || ag.pollDepth > 0
}

// canPoll reports whether interruption polling is active for cx.
func (cx *ExecutionContext) canPoll() bool {
	return cx.pollDepth > 0
}

// prepareNestedFailure records a nested failure before decrementing entered.
func (ag *agent) prepareNestedFailure(r any) {
	switch v := r.(type) {
	case *heap.InterruptSignal:
		if heap.PollerOwnsInterrupt(&ag.space.Poller, v) {
			return
		}
	case *xerrors.InternalError:
		if v.Claim(ag.id) {
			ag.setFailure(v)
			return
		}
	}
	ag.setUnusable()
	ag.mailbox.poke()
}

// prepareOutermostFailure cleans up the agent stack while entered > 0 so it cannot race with a
// concurrent Discard, and returns a finalizer to run after entered is decremented.
func (ag *agent) prepareOutermostFailure(r any) func() error {
	ag.discardStack(true)
	switch v := r.(type) {
	case *heap.InterruptSignal:
		if heap.PollerOwnsInterrupt(&ag.space.Poller, v) {
			if ag.pollDepth <= 1 {
				ag.setUnusable()
				heap.PollerClearRaised(&ag.space.Poller)
				return func() error {
					ag.Discard()
					return &InterruptedError{
						Cause: v.Cause,
					}
				}
			}
			return func() error {
				return &InterruptedError{
					Cause: v.Cause,
				}
			}
		}
	case *xerrors.InternalError:
		if v.Claim(ag.id) {
			if ag.pollDepth <= 1 {
				ag.setUnusable()
				ag.setFailure(nil)
				return func() error {
					ag.Discard()
					return v
				}
			}
			ag.setFailure(v)
			return func() error {
				return v
			}
		}
	}
	ag.setUnusable()
	return func() error {
		ag.Discard()
		if r != nil {
			panic(r)
		}
		return nil
	}
}

// During a nested failure, the enclosing defers still refer to the stack.
func (ag *agent) discardStack(force bool) {
	if !force && ag.Running() {
		return
	}
	ag.closeUpvals(0)
	ag.openUpvals = nil
	ag.frames.reset()
	ag.stack, ag.natives, ag.entryFrames, ag.entryNatives = nil, nil, nil, nil
	ag.sp, ag.stackHigh, ag.depth = 0, 0, 0
	ag.callerRealm = nil
	ag.thrown = heap.Undefined
	ag.valueScratch = nil
	heap.SpaceClearKeptObjects(&ag.space)
	heap.SpaceDisableTransCache(&ag.space)
}

// RecoverInterrupt returns the failure of this call and propagates other panics.
// A nested failure stays raised until the outermost call leaves the agent.
func (ag *agent) RecoverInterrupt(r any) error {
	switch v := r.(type) {
	case *heap.InterruptSignal:
		if heap.PollerOwnsInterrupt(&ag.space.Poller, v) {
			if !ag.inHostCall() {
				heap.PollerClearRaised(&ag.space.Poller)
				ag.Discard()
			}
			return &InterruptedError{
				Cause: v.Cause,
			}
		}
	case *xerrors.InternalError:
		if v.Claim(ag.id) {
			if ag.inHostCall() {
				ag.setFailure(v)
			} else {
				ag.setFailure(nil)
				ag.Discard()
			}
			return v
		}
	}
	panic(r)
}

// Discard permanently stops the agent and unregisters its asynchronous waiters.
func (ag *agent) Discard() {
	ag.setUnusable()
	ag.mailbox.poke()
	if ag.Running() {
		return
	}
	if ag.discarded.Swap(true) {
		return
	}
	ag.discardStack(false)
	//ekuma:bounded-loop agent teardown unregisters all pending waiters
	for w := range ag.asyncWaiters.all {
		unlist(w)
	}
	ag.mailbox.close()
	ag.pendingNotifications = nil
	ag.asyncWaiters.clearCleanup()
	ag.asyncWaiters = asyncWaiters{}
	ag.jobs = jobQueue{}
	ag.rejections = rejectionTracker{}
	ag.codeCache = agentCodeCache{}
	if ag.finalization != nil {
		ag.finalization.discard()
		ag.finalization = nil
	}
}

func (cx *ExecutionContext) reportUncaughtException(thrown heap.Value, site throwSite) {
	if cx.realm.exceptionReporter != nil {
		cx.protect(func() {
			cx.realm.exceptionReporter(thrown, site.location(cx))
		})
		cx.thrown = heap.Undefined
	}
}
