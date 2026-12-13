// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// FunctionCaller returns the value of the caller property of the non-strict ordinary function f:
// the function that made the innermost running call of f, or null. It throws a TypeError when f
// is not such a function.
func (cx *ExecutionContext) FunctionCaller(f storage.Value) storage.Value {
	i := cx.innermostCall(f)
	if i < 0 {
		return storage.Null
	}
	return cx.callerOf(i)
}

// FunctionArguments returns the value of the arguments property of the non-strict ordinary
// function f: a new arguments object of the innermost running call of f, or null. It throws a
// TypeError when f is not such a function.
func (cx *ExecutionContext) FunctionArguments(f storage.Value) storage.Value {
	i := cx.innermostCall(f)
	if i < 0 {
		return storage.Null
	}
	return storage.RawObjectValue(cx.callArguments(i))
}

// innermostCall returns the index of the frame of the innermost running call of the non-strict
// ordinary function f, or -1 when f is not running. It throws a TypeError when f is not such a
// function.
func (cx *ExecutionContext) innermostCall(f storage.Value) int {
	o := f.RawObject()
	if o == nil || o.Fn() == nil || o.Fn().Code() == nil || !o.Fn().Code().LegacyCallerArguments() {
		cx.ThrowTypeError("'caller' and 'arguments' are only available on non-strict functions")
	}
	minFrame := 0
	if n := len(cx.entryFrames); n > 0 {
		minFrame = cx.entryFrames[n-1]
	}
	i := len(cx.frames) - 1
	for i >= minFrame && cx.frames[i].cl != o {
		i--
	}
	if i < minFrame {
		return -1
	}
	return i
}

// callArguments returns a new arguments object with the current arguments of the call of
// frames[i], which are not mapped to its parameters.
func (cx *ExecutionContext) callArguments(i int) *storage.Object {
	fr := &cx.frames[i]
	params := cx.frameRegs(fr)[:min(fr.argc, fr.fp.Nparams())]
	// The parameters now share their values with the arguments object.
	for i, v := range params {
		cx.PollAt(int64(i))
		v.Seal()
	}
	cx.Intrinsic(storage.IntrinsicArrayPrototypeValues)
	o := cx.NewArgumentsObject(params, cx.extraArgs(fr))
	cx.Add(o, cx.Key(storage.KeyCallee), storage.RawObjectValue(fr.cl), storage.FlagsHidden)
	return o
}

// callerOf returns the function that made the call of frames[i], or null when the call came
// from a native function that shows a frame or from script code, or when the caller is strict, a
// generator or an async function. After a proper tail call, the caller is that of the function
// that made it.
func (ag *agent) callerOf(i int) storage.Value {
	// Eval code runs on behalf of the code that calls eval.
	j := i - 1
	for j >= 0 && ag.frames[j].fp.IsEval {
		j--
	}
	if j < 0 {
		return storage.Null
	}
	// A native function called by the frame j or an eval frame above it made the call, unless
	// it shows no frame.
	for k := len(ag.natives) - 1; k >= 0 && ag.natives[k].frames > j; k-- {
		if c := &ag.natives[k]; c.frames <= i && c.showsFrame() {
			return storage.Null
		}
	}
	// A reentrant host entry starts a new call boundary with no ECMAScript caller.
	for k := len(ag.entryFrames) - 1; k >= 0 && ag.entryFrames[k] > j; k-- {
		if ag.entryFrames[k] <= i {
			return storage.Null
		}
	}
	fp := ag.frames[j].fp
	if fp.IsScript || fp.Strict() || fp.IsGenerator() || fp.IsAsync() {
		return storage.Null
	}
	return storage.RawObjectValue(ag.frames[j].cl)
}
