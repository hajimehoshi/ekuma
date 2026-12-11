// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"crypto/subtle"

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
//
// A Go panic restores each boundary it escapes. The outermost boundary discards pending
// jobs, including after a recovered inner panic.
func (cx *ExecutionContext) enter(f func() storage.Value) (result storage.Value, err error) {
	if previous := cx.activate(); previous != cx {
		defer previous.activate()
	}
	if cx.entered > 0 {
		return cx.enterBoundary(f)
	}
	cx.enteredRealm = cx.realm
	cx.captureThrowSites = cx.realm.exceptionReporter != nil
	defer func() {
		cx.enteredRealm = nil
		cx.captureThrowSites = false
		cx.thrownAt = throwSite{}
	}()
	// Data independent timing stays enabled for the goroutine across rescheduling, so the
	// nested calls need nothing more.
	subtle.WithDataIndependentTiming(func() {
		result, err = cx.enterBoundary(f)
	})
	return result, err
}

// parsePoll returns the poll function of a parse, which calls poll. While JavaScript is running,
// the function also stops the parse at an interruption.
func (cx *ExecutionContext) parsePoll(poll func()) func() {
	if !cx.Running() {
		// An interruption ends a call from Go, and there is none outside running JavaScript.
		return poll
	}
	if poll == nil {
		return cx.Poll
	}
	return func() {
		cx.Poll()
		poll()
	}
}

// runningPoll returns cx.Poll while JavaScript is running, or nil otherwise.
func (cx *ExecutionContext) runningPoll() func() {
	if cx.Running() {
		return cx.Poll
	}
	return nil
}

// enterBoundary implements [ExecutionContext.enter].
func (cx *ExecutionContext) enterBoundary(f func() storage.Value) (result storage.Value, err error) {
	frames, natives, sp, depth := len(cx.frames), len(cx.natives), cx.sp, cx.depth
	callerRealm := cx.callerRealm
	thrown, site := cx.thrown, cx.thrownAt
	hostContext := cx.hostContext
	outermost := cx.entered == 0
	cx.entered++
	defer func() {
		cx.entered--
		if outermost {
			defer func() {
				if !cx.awaiting {
					cx.ClearRaised()
					if cx.abortCause != nil {
						cause := cx.abortCause
						cx.abortCause = nil
						cx.jobsAborted = true
						if internal, ok := cause.(*xerrors.InternalError); ok {
							result, err = storage.Undefined, internal
						}
						cx.dropJobs(cause)
					}
				}
				cx.ClearKeptObjects()
				cx.ReleaseTransCache()
				cx.clearStale()
				cx.releaseStack()
			}()
		}
		if r := recover(); r != nil {
			sig, interrupted := r.(*storage.InterruptSignal)
			internal, failed := r.(*xerrors.InternalError)
			cx.hostContext = hostContext
			// Only activations belonging to this boundary have lost their Go callers.
			cx.activate()
			for i := frames; i < len(cx.frames); i++ {
				if g := cx.frames[i].gen; g != nil {
					g.abort()
				}
			}
			cx.unwindTo(frames)
			cx.truncateNatives(natives)
			cx.sp, cx.depth = sp, depth
			cx.callerRealm = callerRealm
			cx.thrown, cx.thrownAt = thrown, site
			if interrupted {
				if !outermost || cx.awaiting {
					panic(r)
				}
				result, err = storage.Undefined, &InterruptedError{
					Cause: sig.Cause,
				}
			} else if failed {
				cx.abortCause = internal
				if !outermost || cx.awaiting {
					panic(r)
				}
				return
			} else {
				cx.abortCause = &PanicError{
					Value: r,
				}
				panic(r)
			}
			cause, _ := abortCauseForPanic(sig)
			cx.ClearRaised()
			cx.dropJobs(cause)
		}
	}()
	// A host callback that recovered an interruption runs no more JavaScript.
	cx.ResumeInterruption()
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
		return storage.Undefined, cx.takeException()
	}
	return result, nil
}

// EnterPoll marks a host-side context-aware call that recovers interruption signals.
func (h *Host) EnterPoll() {
	h.pollDepth++
}

// LeavePoll ends a host-side context-aware call started with [Host.EnterPoll].
func (h *Host) LeavePoll() {
	h.pollDepth--
}

// CanPoll reports whether interruption polling is active for cx.
func (cx *ExecutionContext) CanPoll() bool {
	return cx.pollDepth > 0
}

// RecoverInterrupt converts a recovered interruption panic outside [ExecutionContext.enter] into
// an [*InterruptedError] when no engine entry is active, clearing the raised state. Any other
// panic, or an interruption while an engine entry is active, is re-panicked.
func (h *Host) RecoverInterrupt(r any) error {
	if sig, ok := r.(*storage.InterruptSignal); ok && !h.Running() {
		h.ClearRaised()
		return &InterruptedError{
			Cause: sig.Cause,
		}
	}
	panic(r)
}

func (cx *ExecutionContext) reportUncaughtException(thrown storage.Value, site throwSite) {
	if cx.realm.exceptionReporter != nil {
		cx.protect(func() {
			cx.realm.exceptionReporter(thrown, site.location(cx.Poll))
		})
		cx.thrown = storage.Undefined
	}
}
