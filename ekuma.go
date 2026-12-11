// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package ekuma is a JavaScript engine written in pure Go.
//
// The API follows [syscall/js] where possible. The differences come from JavaScript
// running inside the process: there can be several VMs, an exception is returned as an error
// and not thrown as a panic, and the methods that parse source text, execute JavaScript or run
// pending jobs, including property and module operations, take a [context.Context] for
// cancellation.
//
// A context stops everything that runs under it: when a [Func] reads a property or calls
// a function, that is stopped by the context of the call that led to the [Func]. When
// a [Func] makes a call with another context and that context stops the call, everything
// stops: the outermost Go call that executes JavaScript returns the cause of that context,
// and the [Func] does not continue. A [Func] that recovers the stop runs no more JavaScript,
// and the stop continues when it returns. A context that becomes done after its call returns
// has no effect.
//
// Host callbacks ([Func], [VM.SetUnhandledRejection], [VM.SetModuleLoader], and
// [VM.SetImportMeta]) receive the [context.Context] of the innermost active Go call into
// the VM. Callbacks invoked while draining pending jobs or reporting unhandled rejections
// receive the context of the outermost call draining those jobs, rather than the context
// of the earlier call that queued them; use [VM.WithContinuationData] to carry host state
// captured at registration time across asynchronous continuations.
//
// Internal operation failures return an [*InternalError] from the outermost Go call
// executing JavaScript. They stop execution without running JavaScript catch or finally
// blocks, discard pending jobs, and reject module evaluations whose execution they unwind or
// whose resumption is among the discarded jobs. Side effects remain, and promises for abandoned
// async work may remain pending.
//
// Pending promise jobs run before the outermost Go call that takes a [context.Context] returns,
// including property operations, module operations and calls that throw. Parsing JavaScript
// source text with [ParseUnboundScript], [ParseUnboundModule], [Realm.ParseScript],
// [Realm.ParseModule], [VM.ParseScript] or [VM.ParseModule] runs no JavaScript and no pending
// jobs, while [Realm.ParseJSONModule] and [VM.ParseJSONModule] run pending jobs. Calls reentered
// from host callbacks leave jobs to the outermost call. An interruption discards pending jobs.
// It closes the generators and rejects the module evaluations whose execution it unwinds or
// whose resumption is among the discarded jobs, including the job that calls the then method of
// an awaited thenable whose constructor is not Promise. A module suspended at a top-level await
// on a promise that is still pending otherwise remains pending and resumes if that promise
// settles later; promises for abandoned async work may remain pending.
// [VM.AwaitJobs] waits for asynchronous notifications and runs their jobs.
//
// A panic in a [Func], or in another host function called by JavaScript, passes
// through Go calls unchanged after restoring the VM's execution state. Host callbacks
// may recover panics from reentrant calls. At the outermost boundary, pending jobs and
// unhandled rejection reports are discarded. Module evaluations whose execution a panic
// unwinds, or whose resumption is among the discarded jobs, are rejected before returning to
// the host.
// Aborted generators are closed without running JavaScript catch or finally blocks.
// Side effects remain, and promises for abandoned async work may remain pending.
// Host callbacks must not call [runtime.Goexit], which leaves the VM unusable.
//
// The ekumavalidate build tag enables internal checks on the bytecode the compiler emits
// and on its execution by the VM.
package ekuma

import (
	"context"
	"errors"
	"runtime"
	"strconv"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/xerrors"
)

// ValueError reports an operation that is unsupported for a [Value]'s type.
// Operations that do not return an error panic with a [*ValueError] instead.
// An operation that returns an error checks the type first: when the type is unsupported,
// the error is a [*ValueError] even if the operation's context is already done.
type ValueError struct {
	Method string
	Type   Type
}

func (e *ValueError) Error() string {
	return "ekuma: call of " + e.Method + " on " + e.Type.String()
}

// SyntaxError reports a failure to parse or compile a script or module.
type SyntaxError struct {
	// File is the name of the script or module.
	File string

	// Line is the 1-based line number of the error.
	Line int

	// Column is the 1-based column number of the error, counted in code points, or 0 if unknown.
	Column int

	Message string
}

func (e *SyntaxError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Column > 0 {
		return "SyntaxError: " + e.Message + " (" + e.File + ":" + strconv.Itoa(e.Line) + ":" + strconv.Itoa(e.Column) + ")"
	}
	return "SyntaxError: " + e.Message + " (" + e.File + ":" + strconv.Itoa(e.Line) + ")"
}

// InternalError is a failure of an internal engine operation.
type InternalError struct {
	// Err is the underlying failure.
	Err error
}

func (e *InternalError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the underlying failure.
func (e *InternalError) Unwrap() error {
	return e.Err
}

// PanicError is the cause of a module evaluation that a Go panic rejected: one that the panic
// unwound, or one whose resumption was among the pending jobs that it discarded.
type PanicError struct {
	// Value is the recovered panic value.
	Value any
}

func (e *PanicError) Error() string {
	return "ekuma: panic"
}

// Unwrap returns e.Value if it implements error, or nil otherwise.
func (e *PanicError) Unwrap() error {
	err, _ := e.Value.(error)
	return err
}

// ScriptError is a JavaScript exception: one that reached Go, or one for a [Func] to throw.
type ScriptError struct {
	// Value is the thrown value.
	Value Value
}

// Error returns the stack trace or the message of a thrown object that has one,
// and a description of any other thrown value. It runs no JavaScript.
func (e *ScriptError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return engine.ThrownMessage(e.Value.value)
}

// Unwrap returns the Go error that e.Value was made from, or nil when it was not.
func (e *ScriptError) Unwrap() error {
	if e == nil {
		return nil
	}
	return publicInternalError(storage.GoError(e.Value.value))
}

// publicError converts an error of the engine to the error types of this package.
func publicError(err error) error {
	return publicErrorIn(nil, err)
}

// publicErrorIn is like publicError, but the value of a [*ScriptError] is converted as
// fromEngineIn(cx, ...) converts it, unless cx is nil.
func publicErrorIn(cx *engine.ExecutionContext, err error) error {
	if err == nil {
		return nil
	}
	if interrupted, ok := errors.AsType[*engine.InterruptedError](err); ok && interrupted.Cause != nil {
		return interrupted.Cause
	}
	if se, ok := errors.AsType[*engine.SyntaxError](err); ok {
		return &SyntaxError{
			File:    se.File,
			Line:    se.Line,
			Column:  se.Column,
			Message: se.Message,
		}
	}
	if ex, ok := errors.AsType[*storage.Error](err); ok {
		v := ex.Value
		if cx != nil {
			v = cx.LocalString(v)
		}
		return &ScriptError{Value: fromEngine(v)}
	}
	return publicInternalError(err)
}

func publicInternalError(err error) error {
	if e, ok := err.(*xerrors.InternalError); ok {
		return &InternalError{
			Err: e,
		}
	}
	if e, ok := err.(*engine.PanicError); ok {
		return &PanicError{
			Value: e.Value,
		}
	}
	return err
}

// parsePollHook is an optional test-only hook invoked on each pollContext poll.
var parsePollHook func()

// contextDone is what the poll function of [pollContext] panics with.
type contextDone struct{}

// pollContext returns the result of f, which runs no JavaScript, and passes f a poll function
// that stops f when ctx is done. The error is the cause of ctx when ctx is done before f
// starts or when the poll function stops f.
func pollContext[T any](ctx context.Context, f func(poll func()) (T, error)) (result T, err error) {
	if ctx.Err() != nil {
		return result, context.Cause(ctx)
	}
	done := ctx.Done()
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if _, ok := r.(contextDone); !ok {
			panic(r)
		}
		var zero T
		result, err = zero, context.Cause(ctx)
	}()
	return f(func() {
		if parsePollHook != nil {
			parsePollHook()
		}
		if runtime.GOOS == "js" {
			// The goroutine that makes ctx done runs only when this one yields.
			runtime.Gosched()
		}
		select {
		case <-done:
			panic(contextDone{})
		default:
		}
	})
}

// parseIn returns the result of f, which parses source text in vm, as [pollContext] does. As in
// [VM.run], a done ctx that stops f inside running JavaScript stops everything.
func parseIn[T any](ctx context.Context, vm *VM, f func(poll func()) (T, error)) (T, error) {
	result, err := pollContext(ctx, func(poll func()) (T, error) {
		result, err := f(poll)
		return result, publicError(err)
	})
	if err != nil && vm.e.Running() && ctx.Err() != nil {
		vm.interrupt(context.Cause(ctx))
	}
	return result, err
}

// thrownValue returns the JavaScript value that the error of a [Func] throws.
func (vm *VM) thrownValue(cx *engine.ExecutionContext, err error) storage.Value {
	if ex, ok := errors.AsType[*ScriptError](err); ok && ex != nil {
		return vm.acceptValue(ex.Value)
	}
	return cx.NewGoError(err)
}
