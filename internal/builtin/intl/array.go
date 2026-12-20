// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl

import (
	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
)

// joinLocaleStrings implements the toLocaleString methods of arrays for the first n elements of
// the object o.
func joinLocaleStrings(cx *engine.ExecutionContext, o *value.Object, n int64, args []value.Value) value.Value {
	if !cx.EnterLocaleJoin(o) {
		return cx.NewString("")
	}
	defer cx.LeaveLocaleJoin()
	locales, options := arg(args, 0), arg(args, 1)
	method := cx.Key(value.KeyToLocaleString)
	jb := builtin.NewJoinBuilder(n, ",")
	for i := int64(0); i < n; {
		if i > 0 {
			cx.Poll()
		}
		i = joinLocaleRun(cx, &jb, o, i, min(n, i+poll.Interval), n, method, locales, options)
	}
	return jb.Finish(cx)
}

// joinLocaleRun writes the locale strings of elements of o from i up to end, or further when
// holes follow, to jb, and returns the index after the last one it wrote.
func joinLocaleRun(cx *engine.ExecutionContext, jb *builtin.JoinBuilder, o *value.Object, i, end, n int64, method *value.Object, locales, options value.Value) int64 {
	for ; i < end; i++ {
		if i > 0 {
			jb.WriteSeparator(cx)
		}
		e, ok := value.Element(o, i)
		if !ok {
			if lastHole, skipped := jb.SkipHoles(cx, o, i, n); skipped {
				// The indices from i to lastHole read as undefined.
				i = lastHole
				e = value.Undefined
			} else {
				cx.Poll()
				var key value.PropKey
				if i <= value.MaxArrayIndex {
					key = value.IndexKey(uint32(i))
				} else {
					key = cx.ToPropertyKey(value.Number(float64(i)))
				}
				e = cx.Get(o, key)
			}
		}
		if !e.IsNullish() {
			jb.WriteString(cx, cx.ToString(cx.CallValue(cx.GetV(e, method), e, locales, options)))
		}
	}
	return i
}

var nativeArrayToLocaleString = engine.RegisterNative(arrayToLocaleString)

// ArrayToLocaleString implements ECMA-402 Array.prototype.toLocaleString.
var ArrayToLocaleString = nativeArrayToLocaleString

func arrayToLocaleString(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	o := cx.ToObject(this)
	return joinLocaleStrings(cx, o, cx.LengthOfArrayLike(o), args)
}

var nativeTypedArrayToLocaleString = engine.RegisterNative(typedArrayToLocaleString)

// TypedArrayToLocaleString implements the ECMA-402 typed array locale method.
var TypedArrayToLocaleString = nativeTypedArrayToLocaleString

func typedArrayToLocaleString(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	// ValidateTypedArray.
	t := value.TypedArrayData(this)
	if t == nil {
		cx.ThrowTypeError("%TypedArray%.prototype.toLocaleString: this is not a typed array")
	}
	n, ok := t.Length()
	if !ok {
		cx.ThrowTypeError("%TypedArray%.prototype.toLocaleString: the typed array is detached or out of bounds")
	}
	return joinLocaleStrings(cx, this.Object(), int64(n), args)
}
