// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

// FunctionCaller returns the value of the caller property of the non-strict ordinary function f:
// the function that made the innermost running call of f, or null. It throws a TypeError when f
// is not such a function.
func (cx *ExecutionContext) FunctionCaller(f heap.Value) heap.Value {
	i := cx.innermostCall(f)
	if i < 0 {
		return heap.Null
	}
	return cx.callerOf(i)
}

// FunctionArguments returns the value of the arguments property of the non-strict ordinary
// function f: a new arguments object of the innermost running call of f, or null. It throws a
// TypeError when f is not such a function.
func (cx *ExecutionContext) FunctionArguments(f heap.Value) heap.Value {
	i := cx.innermostCall(f)
	if i < 0 {
		return heap.Null
	}
	return heap.RawObjectValue(cx.callArguments(i))
}

// innermostCall returns the index of the frame of the innermost running call of the non-strict
// ordinary function f, or -1 when f is not running. It throws a TypeError when f is not such a
// function.
func (cx *ExecutionContext) innermostCall(f heap.Value) int {
	o := heap.ValueRawObject(f)
	if o == nil || heap.ObjectFn(o) == nil || heap.ObjectFn(o).Code() == nil || !heap.ObjectFn(o).Code().LegacyCallerArguments() {
		cx.ThrowTypeError("'caller' and 'arguments' are only available on non-strict functions")
	}
	minFrame := 0
	if n := len(cx.entryFrames); n > 0 {
		minFrame = cx.entryFrames[n-1]
	}
	i := cx.frames.len() - 1
	//ekuma:bounded-loop scans frames bounded by maxFrames
	for i >= minFrame && cx.frames.at(i).cl != o {
		i--
	}
	if i < minFrame {
		return -1
	}
	return i
}

// callArguments returns a new arguments object with the current arguments of the call of
// frames[i], which are not mapped to its parameters.
func (cx *ExecutionContext) callArguments(i int) *heap.Object {
	fr := cx.frames.at(i)
	params := cx.frameRegs(fr)[:min(fr.argc, fr.fp.Nparams())]
	// The parameters now share their values with the arguments object.
	for i, v := range params {
		cx.PollAt(int64(i))
		heap.ValueSeal(v)
	}
	cx.FinishPollAt(int64(len(params)))
	cx.Intrinsic(heap.IntrinsicArrayPrototypeValues)
	extra := cx.extraArgs(fr)
	o := heap.RealmNewArgumentsObject(cx.realmPart, len(params)+len(extra), params, extra)
	heap.SpaceAdd(cx.space, o, cx.Key(heap.KeyCallee), heap.RawObjectValue(fr.cl), heap.FlagsHidden)
	return o
}

// callerOf returns the function that made the call of frames[i], or null when the call came
// from a native function that shows a frame or from script code, or when the caller is strict, a
// generator or an async function. After a proper tail call, the caller is that of the function
// that made it.
func (ag *agent) callerOf(i int) heap.Value {
	// Eval code runs on behalf of the code that calls eval.
	j := i - 1
	//ekuma:bounded-loop scans frames, natives, and entryFrames bounded by maxFrames and maxNatives
	for j >= 0 && ag.frames.at(j).fp.IsEval {
		j--
	}
	if j < 0 {
		return heap.Null
	}
	// A native function called by the frame j or an eval frame above it made the call, unless
	// it shows no frame.
	//ekuma:bounded-loop scans frames, natives, and entryFrames bounded by maxFrames and maxNatives
	for k := len(ag.natives) - 1; k >= 0 && ag.natives[k].frames > j; k-- {
		if c := &ag.natives[k]; c.frames <= i && c.showsFrame() {
			return heap.Null
		}
	}
	// A reentrant host entry starts a new call boundary with no ECMAScript caller.
	//ekuma:bounded-loop scans frames, natives, and entryFrames bounded by maxFrames and maxNatives
	for k := len(ag.entryFrames) - 1; k >= 0 && ag.entryFrames[k] > j; k-- {
		if ag.entryFrames[k] <= i {
			return heap.Null
		}
	}
	fp := ag.frames.at(j).fp
	if fp.IsScript || fp.Strict() || fp.IsGenerator() || fp.IsAsync() {
		return heap.Null
	}
	return heap.RawObjectValue(ag.frames.at(j).cl)
}
