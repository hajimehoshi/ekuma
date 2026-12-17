// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const (
	nativeFuncSourcePrefix wtf8.String = "function "
	nativeFuncSourceSuffix wtf8.String = "() { [native code] }"
	nativeFuncSourceTail   wtf8.String = " }"
)

func nativeFunctionSourceName(cx *ExecutionContext, fn *storage.Function) wtf8.String {
	name := fn.NativeName()
	if code := fn.Code(); code != nil {
		name = code.Name()
	}
	// The name is a PropertyName after at most one accessor word, and is left out when it is not.
	n := string(name)
	if rest, ok := strings.CutPrefix(n, "get "); ok {
		n = rest
	} else if rest, ok := strings.CutPrefix(n, "set "); ok {
		n = rest
	}
	if !parser.IsPropertyName(cx, wtf8.String(n)) {
		return ""
	}
	return name
}

// FunctionSourceText returns the result of Function.prototype.toString for the callable object f.
func FunctionSourceText(cx *ExecutionContext, f *storage.Object) wtf8.String {
	return functionSourceTextLimited(cx, f, limits.MaxStringLength)
}

func functionSourceTextLimited(cx *ExecutionContext, f *storage.Object, limit int) wtf8.String {
	fn := f.Fn()
	if code := fn.Code(); code != nil && code.Source != "" {
		parentLen := code.SourceBackingLen
		if code.Lines != nil {
			parentLen = max(parentLen, code.Lines.SourceLen())
		}
		if parentLen >= 4096 && len(code.Source) <= parentLen/4 {
			return wtf8.Clone(cx, code.Source)
		}
		return code.Source
	}
	name := nativeFunctionSourceName(cx, fn)
	if len(name) > limit-len(nativeFuncSourcePrefix)-len(nativeFuncSourceSuffix) {
		cx.ThrowRangeError("invalid string length")
	}
	var b wtf8.LimitedBuilder
	b.Limit = limit
	if !b.TryWriteString(cx, nativeFuncSourcePrefix) ||
		!b.TryWriteString(cx, name) ||
		!b.TryWriteString(cx, nativeFuncSourceSuffix) {
		cx.ThrowRangeError("invalid string length")
	}
	return b.String()
}

func functionDescription(cx *ExecutionContext, f *storage.Object) wtf8.String {
	fn := f.Fn()
	if code := fn.Code(); code != nil && code.Source != "" {
		raw := code.Source
		if len(raw) <= 128 {
			return wtf8.Clone(cx, raw)
		}
		if p128 := wtf8.Seek(raw, wtf8.Pos{}, 128); p128.Byte == len(raw) && !p128.Low {
			return wtf8.Clone(cx, raw)
		}
		p111 := wtf8.Seek(raw, wtf8.Pos{}, 111)
		prefix, _ := wtf8.Slice(raw, wtf8.Pos{}, p111)
		r1, s1 := wtf8.DecodeLastRune(raw)
		var suffix wtf8.String
		if r1 >= 0x10000 {
			suffix = raw[len(raw)-s1:]
		} else {
			r2, s2 := wtf8.DecodeLastRune(raw[:len(raw)-s1])
			if r2 >= 0x10000 {
				var sb wtf8.Buffer
				sb.WriteRune(0xDC00 + ((r2 - 0x10000) & 0x3FF))
				sb.WriteString(raw[len(raw)-s1:])
				suffix = sb.String()
			} else {
				suffix = raw[len(raw)-s1-s2:]
			}
		}
		return prefix + "...<omitted>..." + suffix
	}
	name := nativeFunctionSourceName(cx, fn)
	maxName := 128 - len(nativeFuncSourcePrefix) - len(nativeFuncSourceSuffix)
	if len(name) <= maxName {
		return nativeFuncSourcePrefix + name + nativeFuncSourceSuffix
	}
	if p := wtf8.Seek(name, wtf8.Pos{}, maxName); p.Byte == len(name) && !p.Low {
		return nativeFuncSourcePrefix + name + nativeFuncSourceSuffix
	}
	pPrefix := wtf8.Seek(name, wtf8.Pos{}, 111-len(nativeFuncSourcePrefix))
	sub, _ := wtf8.Slice(name, wtf8.Pos{}, pPrefix)
	prefix := nativeFuncSourcePrefix + sub
	return prefix + "...<omitted>..." + nativeFuncSourceTail
}

// This file holds the operations for Go code outside the engine. Unlike the rest of the engine,
// they report a JavaScript exception as an error.

// GlobalObject returns the global object.
func (cx *ExecutionContext) GlobalObject() storage.Value {
	return storage.RawObjectValue(cx.realm.Global())
}

// ExceptionLocation identifies the throw site. Line and Column are 1-based,
// Column counts UTF-16 code units, and zero indicates an unknown position.
type ExceptionLocation struct {
	File       string
	Line       int
	Column     int
	SourceLine wtf8.String
}

// SetExceptionReporter sets the current realm's handler for exceptions escaping
// an outermost host call or a queued callback. The handler receives the thrown
// value and its source location before the next microtask runs.
func (cx *ExecutionContext) SetExceptionReporter(report func(storage.Value, ExceptionLocation)) {
	cx.realm.exceptionReporter = report
}

// ExceptionDescription describes a thrown Error or proxy without invoking JavaScript.
// It returns undefined when the host should convert the thrown value to a string.
// objectToString and errorToString are the reporting realm's original built-in methods.
func (cx *ExecutionContext) ExceptionDescription(v, objectToString, errorToString storage.Value) storage.Value {
	if !v.IsObject() {
		return storage.Undefined
	}
	o := v.RawObject()
	for i := int64(0); o.Class() == storage.ClassProxy; i++ {
		cx.PollAt(i)
		st := o.ExtState().(*storage.ProxyState)
		if st.IsGlobal() {
			// Shell globals are ordinary receivers for exception reporting.
			if o == v.RawObject() {
				return storage.Undefined
			}
			break
		}
		o = st.Target()
		if o == nil {
			return cx.NewString("null")
		}
	}
	if o == v.RawObject() && o.Class() != storage.ClassError {
		return storage.Undefined
	}
	if o.Fn() != nil {
		return cx.NewString(functionDescription(cx, o))
	}
	method, _ := storage.DiagnosticDataProperty(o, cx.Key(storage.KeyToString))
	if o.Class() == storage.ClassError || storage.IsStrictlyEqual(method, errorToString) {
		name, _ := storage.DiagnosticDataProperty(o, cx.Key(storage.KeyName))
		message, _ := storage.DiagnosticDataProperty(o, cx.Key(storage.KeyMessage))
		if !message.IsString() {
			message = storage.EmptyString()
		}
		if !name.IsString() || name.StringLength() == 0 {
			return message
		}
		if message.StringLength() == 0 {
			return name
		}
		return cx.ConcatStrings([]storage.Value{name, cx.NewString(": "), message})
	}
	if storage.IsStrictlyEqual(method, objectToString) {
		ctor, _ := storage.DiagnosticDataProperty(o, cx.Key(storage.KeyConstructor))
		if ctor.IsCallable() && ctor.RawObject().Class() != storage.ClassProxy {
			if name := diagnosticFunctionName(ctor.RawObject().Fn()); name != "" {
				return cx.NewString("#<" + name + ">")
			}
		}
	}
	return cx.NewString("[object Object]")
}

func diagnosticFunctionName(fn *storage.Function) wtf8.String {
	const limit = 1000
	var prefix wtf8.Buffer
	for fn.Bound() != nil {
		prefix.WriteString("bound ")
		if prefix.Len() >= limit {
			return prefix.String()[:limit]
		}
		fn = fn.Bound().Target().Fn()
	}
	name := fn.NativeName()
	if code := fn.Code(); code != nil {
		name = code.Name()
	}
	end := wtf8.Seek(name, wtf8.Pos{}, limit-prefix.Len())
	sub, _ := wtf8.Slice(name, wtf8.Pos{}, end)
	return prefix.String() + sub
}

// NewFunction returns a function implemented by f. name is UTF-8.
func (cx *ExecutionContext) NewFunction(name string, f NativeFunc) storage.Value {
	return storage.RawObjectValue(cx.newGoFunction(wtf8.CloneUnpolled(HostStringText(name)), f))
}

// newGoFunction returns a function with the code f, which need not be registered.
func (cx *ExecutionContext) newGoFunction(name wtf8.String, f NativeFunc) *storage.Object {
	if f == nil {
		panic("engine: nil function")
	}
	return cx.NewNativeWithState(name, 0, nativeGoFunction, f)
}

// goFunction is the code of the functions that newGoFunction makes. Their state is a [NativeFunc].
func goFunction(cx *ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	cx.ReleaseTransCache()
	return cx.ActiveNativeState().(NativeFunc)(cx, this, args)
}

// NewHTMLDDA returns a function implemented by f that has the [[IsHTMLDDA]] internal slot.
func (cx *ExecutionContext) NewHTMLDDA(f NativeFunc) storage.Value {
	o := cx.newGoFunction("", f)
	o.MakeHTMLDDA()
	cx.madeHTMLDDA = true
	return storage.RawObjectValue(o)
}

// NewArrayOf returns a new array with the given elements, which it keeps.
func (cx *ExecutionContext) NewArrayOf(elems []storage.Value) storage.Value {
	return storage.RawObjectValue(cx.NewArray(elems))
}

// NewArrayOfUnpolled returns a new array with the given elements without polling for interruptions.
// It is intended for host APIs that do not take a context.Context and must remain statically
// poll-free.
func (cx *ExecutionContext) NewArrayOfUnpolled(elems []storage.Value) storage.Value {
	return storage.RawObjectValue(cx.NewArrayUnpolled(elems))
}

// GoString returns the content of the string v as UTF-8, with lone surrogates replaced by U+FFFD.
func GoString(v storage.Value) string {
	s, backingLen := v.StringWithBacking()
	if limits.ShouldDetach(len(s), backingLen) {
		return wtf8.ToClonedValidUTF8(nil, s)
	}
	return wtf8.ToValidUTF8(nil, s)
}

// HostGet returns v[key].
func (cx *ExecutionContext) HostGet(v, key storage.Value) (storage.Value, error) {
	return cx.enter(func() storage.Value {
		val, getter := cx.getValue(v, key)
		if getter != nil {
			return cx.Call(getter, v)
		}
		return val
	})
}

// HostSet stores v[key] = val the way strict mode code does.
func (cx *ExecutionContext) HostSet(v, key, val storage.Value) error {
	_, err := cx.enter(func() storage.Value {
		if setter := cx.setValue(v, key, val, true); setter != nil {
			cx.Call(setter, v, val)
		}
		return storage.Undefined
	})
	return err
}

// HostDelete deletes v[key] the way strict mode code does.
func (cx *ExecutionContext) HostDelete(v, key storage.Value) error {
	_, err := cx.enter(func() storage.Value {
		return cx.deleteValue(v, key, true)
	})
	return err
}

// HostCall calls f with the given this value and arguments.
func (cx *ExecutionContext) HostCall(f, this storage.Value, args []storage.Value) (storage.Value, error) {
	return cx.enter(func() storage.Value {
		return cx.CallValue(f, this, args...)
	})
}

// HostCallMethod calls the method v[key] with v as this.
func (cx *ExecutionContext) HostCallMethod(v, key storage.Value, args []storage.Value) (storage.Value, error) {
	return cx.enter(func() storage.Value {
		f, getter := cx.getValue(v, key)
		if getter != nil {
			f = cx.Call(getter, v)
		}
		if !f.IsCallable() {
			cx.ThrowTypeError(cx.DisplayString(key) + " is not a function")
		}
		return cx.CallValue(f, v, args...)
	})
}

// HostConstruct implements new f(...args).
func (cx *ExecutionContext) HostConstruct(f storage.Value, args []storage.Value) (storage.Value, error) {
	return cx.enter(func() storage.Value {
		if !f.IsCallable() || !cx.IsConstructor(f.RawObject()) {
			cx.ThrowTypeError(cx.DisplayString(f) + " is not a constructor")
		}
		return storage.RawObjectValue(cx.Construct(f.RawObject(), args, f.RawObject()))
	})
}

// HostResolve resolves the promise of c with v, as the [[Resolve]] function of c does.
func (cx *ExecutionContext) HostResolve(c *PromiseCapability, v storage.Value) error {
	_, err := cx.enter(func() storage.Value {
		cx.ResolveCapability(c, v)
		return storage.Undefined
	})
	return err
}

// HostReject rejects the promise of c with v, as the [[Reject]] function of c does.
func (cx *ExecutionContext) HostReject(c *PromiseCapability, v storage.Value) error {
	_, err := cx.enter(func() storage.Value {
		cx.RejectCapability(c, v)
		return storage.Undefined
	})
	return err
}

// HostInstanceOf implements v instanceof t.
func (cx *ExecutionContext) HostInstanceOf(v, t storage.Value) (storage.Value, error) {
	return cx.enter(func() storage.Value {
		return storage.Bool(cx.instanceOf(v, t, nil))
	})
}

// ThrownMessage describes the thrown value v for a Go error, without running any JavaScript.
func ThrownMessage(v storage.Value) string {
	if !v.IsObject() || v.RawObject().Shape() == nil {
		// Describing primitives needs no space.
		return "uncaught " + storage.DisplayString(v)
	}
	return v.RawObject().Shape().Space().ErrorOf(v).Error()
}

// ContinuationData returns the continuation data, the value of the host that promise
// reactions, awaits and FinalizationRegistry objects capture when they are made, and that
// their jobs run with.
func (ag *agent) ContinuationData() any {
	return ag.continuationData
}

// SetContinuationData sets data as the continuation data.
func (ag *agent) SetContinuationData(data any) {
	ag.continuationData = data
}
