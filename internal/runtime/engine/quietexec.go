// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:generate go run gendispatch.go

package engine

import (
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
)

func stringToNumberFast(poller poll.Poller, v heap.Value) float64 {
	if n := len(heap.ObjectRawString(heap.ValueRawObject(v))); n > 0 && n <= shortstrings.MaxBytes {
		if f, ok := shortstrings.ParseShortFloat(heap.ValueShortStringBits(v), n); ok {
			return f
		}
	}
	return numconv.StringToNumber(poller, v.String())
}

// fastPrepend reports whether OpPrependK can stay in execFast.
func fastPrepend(x, prefix heap.Value) bool {
	n := prefix.StringByteLength()
	o := heap.ValueRawObject(x)
	if !heap.ObjectIsExclusiveASCII(o) {
		return x.StringByteLength()+n <= shortstrings.MaxBytes &&
			(n == 0 || x.StringByteLength() == 0 || shortstrings.IsASCII(heap.ValueShortStringBits(x)|heap.ValueShortStringBits(prefix)))
	}
	if n == 0 {
		return true
	}
	if n > 16 || !KnownASCII(prefix) {
		return false
	}
	d := heap.DequeBuilder(o)
	return d != nil && n <= d.Start()
}

// quietDelete handles deletion on ordinary objects without calling user code.
func (cx *ExecutionContext) quietDelete(v, key heap.Value, strict bool) (heap.Value, bool) {
	if !v.IsObject() || heap.ObjectIsExotic(heap.ValueRawObject(v)) {
		return heap.Value{}, false
	}
	o := heap.ValueRawObject(v)
	if key.IsNumber() {
		idx := uint32(key.Number())
		if float64(idx) != key.Number() || idx > heap.MaxArrayIndex || !heap.ObjectIsPlainIndexedDeleteTarget(o) {
			return heap.Value{}, false
		}
		if heap.ObjectHasElementAt(o, idx) && !heap.RealmDeleteElement(cx.realmPart, o, idx) {
			return heap.Value{}, false
		}
		return heap.True, true
	}
	if !key.IsString() || !heap.ObjectIsInterned(heap.ValueRawObject(key)) {
		return heap.Value{}, false
	}
	if _, isIdx := heap.ObjectArrayIndex(heap.ValueRawObject(key)); isIdx {
		return heap.Value{}, false
	}
	deleted, handled := heap.SpaceDeletePlainNamed(cx.space, o, heap.ValueRawObject(key))
	if !handled || !deleted && strict {
		return heap.Value{}, false
	}
	return heap.Bool(deleted), true
}

func (cx *ExecutionContext) quietIterRest(fr *frame, pc int, it, array heap.Value) (*heap.Object, bool) {
	if heap.PollerInterrupted(&cx.space.Poller) {
		return nil, false
	}
	if it.IsUndefined() {
		return cx.NewArray(nil), true
	}
	if !it.IsNumber() {
		return nil, false
	}
	o := heap.ValueRawObject(array)
	j := uint32(it.Number())
	if uint64(heap.ObjectLength(o)) > uint64(j)+poll.Interval {
		fr.pc = pc
	}
	return heap.RealmNewArraySlice(cx.realmPart, o, j)
}

// quietBigInt64 handles a binary instruction whose left operand is an inline BigInt.
func (ag *agent) quietBigInt64(i *bytecode.Instr, regs []heap.Value) bool {
	// Only register forms have a BigInt operation. Other forms use C as an immediate.
	op, ok := bigIntOp(i.Op)
	if !ok || heap.SpaceMaxBigIntResultBits(&ag.space) < heap.MaxBigInt64Bits || !heap.ValueIsBigInt64(regs[i.C]) {
		return false
	}
	result, ok := heap.ArithBigInt64(op, heap.ValueBigInt64Value(regs[i.B]), heap.ValueBigInt64Value(regs[i.C]))
	if ok {
		regs[i.A] = result
	}
	return ok
}

// quietCall runs a fixed-arity native kernel on arguments already in place.
func (cx *ExecutionContext) quietCall(fr *frame, f *heap.Object, this heap.Value, args []heap.Value, pc int, discard bool) (heap.Value, bool) {
	if len(args) > 2 || f == nil || heap.ObjectFn(f) == nil || heap.PollerInterrupted(&cx.space.Poller) {
		return heap.Value{}, false
	}
	if len(args) == 0 && this.IsNumber() && f == heap.RealmIntrinsic(&cx.realm.realmPart, heap.IntrinsicNumberPrototypeToString) {
		return heap.RealmNumberToString(cx.realmPart, this.Number()), true
	}
	info := heap.ObjectFn(f).Info()
	if info == nil {
		return heap.Value{}, false
	}
	if cx.disableQuietKernels || !info.Native().HasFast() {
		if len(args) == 2 && f == heap.RealmIntrinsic(&cx.realm.realmPart, heap.IntrinsicFunctionPrototypeApply) && !this.IsUndefined() && heap.ValueRawObject(this) == heap.RealmIntrinsic(&cx.realm.realmPart, heap.IntrinsicStringPrototypeConcat) {
			arg0, arg1 := args[0], args[1]
			if arg0.IsString() && arg1.IsObject() && heap.ObjectElemCount(heap.ValueRawObject(arg1)) <= MaxCallArgs {
				fr.pc = pc
				if v, ok := heap.RealmConcatASCIIStringsFromArray(cx.realmPart, arg0, heap.ValueRawObject(arg1)); ok {
					return v, true
				}
			}
		}
		return heap.Value{}, false
	}
	if info.Realm() != cx.realmPart || info.Extremum() != extremumNone ||
		f == heap.RealmIntrinsic(&cx.realm.realmPart, heap.IntrinsicArrayPrototypePush) || f == heap.RealmIntrinsic(&cx.realm.realmPart, heap.IntrinsicArrayPrototypePop) {
		return heap.Value{}, false
	}
	k := nativeFastOf(info.Native())
	if k.contract.Frame != FrameUnobservable || (k.contract.Pace != PaceShort && k.contract.Pace != PacePolled) {
		return heap.Value{}, false
	}
	// A polled kernel needs the continuation PC of the call itself.
	fr.pc = pc
	switch len(args) {
	case 0:
		if k.method0 != nil {
			return k.method0(cx.quietDiscard(discard), this)
		}
	case 1:
		x := args[0]
		if k.number1 != nil && x.IsNumber() {
			return heap.Number(k.number1(x.Number())), true
		}
		if k.method1 != nil {
			return k.method1(cx.quietDiscard(discard), this, x)
		}
	case 2:
		x, y := args[0], args[1]
		if k.number2 != nil && x.IsNumber() && y.IsNumber() {
			return heap.Number(k.number2(x.Number(), y.Number())), true
		}
		if k.method2 != nil {
			return k.method2(cx.quietDiscard(discard), this, x, y)
		}
	}
	return heap.Value{}, false
}

// concatPrimitive concatenates two strings or formats a number next to an empty string.
func (cx *ExecutionContext) concatPrimitive(x, y heap.Value, pc int) (heap.Value, bool) {
	if x.IsString() {
		if y.IsString() {
			if v, ok := heap.RealmExtendTailASCII(cx.realmPart, heap.ValueRawObject(x), y, false); ok {
				return v, true
			}
			// A concatenation that exceeds the string length limit throws at this instruction.
			cx.frames.top().pc = pc
			return cx.Concat(x, y), true
		}
		if y.IsNumber() && x.StringByteLength() == 0 {
			return heap.RealmNumberToString(cx.realmPart, y.Number()), true
		}
	}
	if x.IsNumber() && y.IsString() && y.StringByteLength() == 0 {
		return heap.RealmNumberToString(cx.realmPart, x.Number()), true
	}
	return heap.Value{}, false
}
