// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"
	"math"
	"math/big"
	"strconv"

	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// Type is the type of a JavaScript value. Null has type [TypeNull], and
// callable objects have type [TypeFunction], including those with [[IsHTMLDDA]].
type Type int

const (
	TypeUndefined Type = iota
	TypeNull
	TypeBoolean
	TypeNumber
	TypeString
	TypeSymbol
	TypeBigInt
	TypeObject
	TypeFunction
)

func (t Type) String() string {
	switch t {
	case TypeUndefined:
		return "undefined"
	case TypeNull:
		return "null"
	case TypeBoolean:
		return "boolean"
	case TypeNumber:
		return "number"
	case TypeString:
		return "string"
	case TypeSymbol:
		return "symbol"
	case TypeBigInt:
		return "bigint"
	case TypeObject:
		return "object"
	case TypeFunction:
		return "function"
	}
	return "Type(" + strconv.Itoa(int(t)) + ")"
}

// Value is a JavaScript value. The zero value is undefined.
//
// Values cannot be compared with ==. Use [Value.Equal] to compare them with JavaScript
// === semantics.
//
// Strings, symbols, objects and functions belong to their creating VM and may pass between
// its realms. Passing them into another VM panics, including through
// host callback results and exceptions. Other primitives may pass between VMs.
// To share SharedArrayBuffer memory, pass its [SharedDataBlock] to [VM.ValueOf].
//
// When the VM becomes unusable, methods that take a context panic.
// Other methods remain available.
type Value struct {
	value storage.Value
}

// canonicalNaN is the NaN that [Value.Float] returns.
var canonicalNaN = math.Float64frombits(0x7ff8000000000000)

// fromEngine converts a value of the engine to a [Value].
func fromEngine(v storage.Value) Value {
	return Value{
		value: v,
	}
}

// fromEngineIn converts a value of the engine to a [Value]. Shared strings belong to the realm of cx.
func fromEngineIn(cx *engine.ExecutionContext, v storage.Value) Value {
	return fromEngine(cx.LocalString(v))
}

var (
	// Undefined is the value undefined.
	Undefined Value

	// Null is the value null.
	Null = fromEngine(storage.Null)
)

// Type returns the type of v.
func (v Value) Type() Type {
	e := v.value
	switch {
	case e.IsUndefined():
		return TypeUndefined
	case e.IsNumber():
		return TypeNumber
	case e.IsNull():
		return TypeNull
	case e.IsBool():
		return TypeBoolean
	case e.IsString():
		return TypeString
	case e.IsSymbol():
		return TypeSymbol
	case e.IsCallable():
		return TypeFunction
	case e.IsObject():
		return TypeObject
	}
	return TypeBigInt
}

// IsUndefined reports whether v is undefined.
func (v Value) IsUndefined() bool {
	return v.value.IsUndefined()
}

// IsNull reports whether v is null.
func (v Value) IsNull() bool {
	return v.value.IsNull()
}

// IsNaN reports whether v is the number NaN.
func (v Value) IsNaN() bool {
	return v.value.IsNumber() && math.IsNaN(v.value.Number())
}

// Truthy returns the boolean that v converts to.
func (v Value) Truthy() bool {
	return storage.ToBoolean(v.value)
}

// Bool returns the boolean v. It panics with a [*ValueError] when v is not a boolean.
func (v Value) Bool() bool {
	e := v.value
	if !e.IsBool() {
		panic(&ValueError{
			Method: "Value.Bool",
			Type:   v.Type(),
		})
	}
	return storage.ToBoolean(e)
}

// Float returns the number v. A NaN always has the bits 0x7ff8000000000000. Float panics with
// a [*ValueError] when v is not a number.
func (v Value) Float() float64 {
	if !v.value.IsNumber() {
		panic(&ValueError{
			Method: "Value.Float",
			Type:   v.Type(),
		})
	}
	n := v.value.Number()
	if math.IsNaN(n) {
		return canonicalNaN
	}
	return n
}

// Int returns the number v truncated toward zero to an int. NaN gives 0, and a number below or
// above the range of an int gives [math.MinInt] or [math.MaxInt]. It panics with a
// [*ValueError] when v is not a number.
func (v Value) Int() int {
	if !v.value.IsNumber() {
		panic(&ValueError{
			Method: "Value.Int",
			Type:   v.Type(),
		})
	}
	n := v.value.Number()
	switch {
	case math.IsNaN(n):
		return 0
	case n >= math.MaxInt:
		return math.MaxInt
	case n <= math.MinInt:
		return math.MinInt
	}
	return int(n)
}

// BigInt returns the BigInt v as a new [*big.Int]. It panics with a [*ValueError] when v is not
// a BigInt.
func (v Value) BigInt() *big.Int {
	e := v.value
	if !e.IsBigInt() {
		panic(&ValueError{
			Method: "Value.BigInt",
			Type:   v.Type(),
		})
	}
	if i, ok := e.BigInt64(); ok {
		return big.NewInt(i)
	}
	return new(big.Int).Set(e.BigInt())
}

// String returns the string v as UTF-8, with lone surrogates replaced by U+FFFD.
// For a value of another type, it returns a description such as "<object>" or "<number: 42>"
// and runs no JavaScript.
func (v Value) String() string {
	switch t := v.Type(); t {
	case TypeString:
		return engine.GoString(v.value)
	case TypeBoolean:
		return "<boolean: " + strconv.FormatBool(v.Bool()) + ">"
	case TypeNumber:
		return "<number: " + strconv.FormatFloat(v.value.Number(), 'g', -1, 64) + ">"
	default:
		return "<" + t.String() + ">"
	}
}

// Equal reports whether v and w are equal according to the JavaScript === operator.
func (v Value) Equal(w Value) bool {
	return storage.IsStrictlyEqualUnpolled(v.value, w.value)
}

// SetHostData associates data with the object or function v, replacing any previous host data.
// The data is inaccessible from JavaScript. It runs no JavaScript and panics with a [*ValueError]
// when v is not an object or function.
func (v Value) SetHostData(data any) {
	if !v.value.IsObject() {
		panic(&ValueError{
			Method: "Value.SetHostData",
			Type:   v.Type(),
		})
	}
	v.value.Object().SetHostData(data)
}

// HostData returns the host data associated with v, or nil when v is not an object or function or
// has none. It runs no JavaScript.
func (v Value) HostData() any {
	if !v.value.IsObject() {
		return nil
	}
	return v.value.Object().HostData()
}

type valueReceiverKind uint8

const (
	valueReceiverProperty valueReceiverKind = iota
	valueReceiverFunction
)

// enter checks receiver VM lifetime, direct Value operands, and receiver type before context cancellation.
// Conversion of Go containers belongs to the interruptible operation.
func (v Value) enter(method string, kind valueReceiverKind, operand Value, args ...any) (*VM, error) {
	host, _ := v.value.HostDefined().(*VM)
	if host == nil {
		firstOwner, _ := operand.value.HostDefined().(*VM)
		if firstOwner == nil {
			for _, arg := range args {
				if a, ok := arg.(Value); ok {
					if owner, _ := a.value.HostDefined().(*VM); owner != nil {
						firstOwner = owner
						break
					}
				}
			}
		}
		if firstOwner != nil {
			if firstOwner.e.Unusable() {
				firstOwner.poisonRunningForeignOperands(operand, args...)
				firstOwner.e.ResumeInterruption()
			}
			firstOwner.acceptDirectOperands(operand, args...)
		}
		return nil, &ValueError{
			Method: method,
			Type:   v.Type(),
		}
	}
	if host.e.Unusable() {
		host.poisonRunningForeignOperands(operand, args...)
		host.e.ResumeInterruption()
	}
	host.acceptDirectOperands(operand, args...)
	if v.value.IsSymbol() || (kind == valueReceiverFunction && v.Type() != TypeFunction) {
		return nil, &ValueError{
			Method: method,
			Type:   v.Type(),
		}
	}
	return host, nil
}

// runOp validates receiver ownership, direct Value operands, and receiver type, then runs f
// inside the receiver VM's interrupt-protected execution boundary.
func (v Value) runOp(ctx context.Context, method string, kind valueReceiverKind, operand Value, args []any, f func(vm *VM, cx *engine.ExecutionContext) (storage.Value, error)) (Value, error) {
	vm, err := v.enter(method, kind, operand, args...)
	if err != nil {
		return Undefined, err
	}
	cx := vm.hostContext()
	return vm.run(ctx, v.resultContext(cx), func() (storage.Value, error) {
		return f(vm, cx)
	})
}

// resultContext returns the execution context in which to localize shared strings
// returned or thrown by an operation on v.
func (v Value) resultContext(fallback *engine.ExecutionContext) *engine.ExecutionContext {
	if cx := engine.ValueCreationContext(v.value); cx != nil {
		return cx
	}
	return fallback
}

// Get returns the value of the property named name on v.
//
// The error is a [*ValueError] when v is not an object, a function or a string,
// and a [*ScriptError] when the operation throws a JavaScript exception.
// If ctx is already done or interrupts the operation or its jobs, the error is the cause of ctx.
func (v Value) Get(ctx context.Context, name string) (Value, error) {
	return v.runOp(ctx, "Value.Get", valueReceiverProperty, Undefined, nil, func(_ *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return cx.HostGet(v.value, cx.StringFromGo(name))
	})
}

// GetWithValueKey is like [Value.Get], but key is converted to a property key the way the
// expression v[key] converts it, and a conversion that throws is a [*ScriptError]. It panics if key
// belongs to a different VM from v.
func (v Value) GetWithValueKey(ctx context.Context, key Value) (Value, error) {
	return v.runOp(ctx, "Value.GetWithValueKey", valueReceiverProperty, key, nil, func(_ *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return cx.HostGet(v.value, key.value)
	})
}

// Set sets the property named name on v to [VM.ValueOf](x), as an assignment in strict
// mode does. The errors are those of [Value.Get].
func (v Value) Set(ctx context.Context, name string, x any) error {
	_, err := v.runOp(ctx, "Value.Set", valueReceiverProperty, Undefined, []any{x}, func(vm *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return storage.Undefined, cx.HostSet(v.value, cx.StringFromGo(name), vm.valueOf(vm.initialRealm.cx, x))
	})
	return err
}

// SetWithValueKey is like [Value.Set], but takes key as [Value.GetWithValueKey] does.
func (v Value) SetWithValueKey(ctx context.Context, key Value, x any) error {
	_, err := v.runOp(ctx, "Value.SetWithValueKey", valueReceiverProperty, key, []any{x}, func(vm *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return storage.Undefined, cx.HostSet(v.value, key.value, vm.valueOf(vm.initialRealm.cx, x))
	})
	return err
}

// Delete deletes the property named name from v, as the delete operator in strict mode does.
// The errors are those of [Value.Get].
func (v Value) Delete(ctx context.Context, name string) error {
	_, err := v.runOp(ctx, "Value.Delete", valueReceiverProperty, Undefined, nil, func(_ *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return storage.Undefined, cx.HostDelete(v.value, cx.StringFromGo(name))
	})
	return err
}

// DeleteWithValueKey is like [Value.Delete], but takes key as [Value.GetWithValueKey] does.
func (v Value) DeleteWithValueKey(ctx context.Context, key Value) error {
	_, err := v.runOp(ctx, "Value.DeleteWithValueKey", valueReceiverProperty, key, nil, func(_ *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return storage.Undefined, cx.HostDelete(v.value, key.value)
	})
	return err
}

func (vm *VM) indexKey(i int) storage.Value {
	if uint64(i) <= storage.MaxArrayIndex {
		return storage.Number(float64(i))
	}
	return vm.hostContext().StringFromGo(strconv.Itoa(i))
}

// Index returns the property of v named by the decimal representation of i.
// The errors are those of [Value.Get].
func (v Value) Index(ctx context.Context, i int) (Value, error) {
	return v.runOp(ctx, "Value.Index", valueReceiverProperty, Undefined, nil, func(vm *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return cx.HostGet(v.value, vm.indexKey(i))
	})
}

// SetIndex sets the property of v named by the decimal representation of i to [VM.ValueOf](x).
// The errors are those of [Value.Get].
func (v Value) SetIndex(ctx context.Context, i int, x any) error {
	_, err := v.runOp(ctx, "Value.SetIndex", valueReceiverProperty, Undefined, []any{x}, func(vm *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return storage.Undefined, cx.HostSet(v.value, vm.indexKey(i), vm.valueOf(vm.initialRealm.cx, x))
	})
	return err
}

// Call calls the method named name on v with v as this. The arguments are converted with
// [VM.ValueOf].
// The errors are those of [Value.Get], and a [*ScriptError] when the method throws. When the
// property is missing or its value is not a function, the error is a [*ScriptError] holding a
// TypeError.
func (v Value) Call(ctx context.Context, name string, args ...any) (Value, error) {
	return v.runOp(ctx, "Value.Call", valueReceiverProperty, Undefined, args, func(vm *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return vm.withArgs(args, func(a []storage.Value) (storage.Value, error) {
			return cx.HostCallMethod(v.value, cx.StringFromGo(name), a)
		})
	})
}

// CallWithValueKey is like [Value.Call], but takes key as [Value.GetWithValueKey] does.
func (v Value) CallWithValueKey(ctx context.Context, key Value, args ...any) (Value, error) {
	return v.runOp(ctx, "Value.CallWithValueKey", valueReceiverProperty, key, args, func(vm *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return vm.withArgs(args, func(a []storage.Value) (storage.Value, error) {
			return cx.HostCallMethod(v.value, key.value, a)
		})
	})
}

// Invoke calls the function v with undefined as this. The arguments are converted with
// [VM.ValueOf]. The error is a [*ValueError] when v is not a function, and a [*ScriptError] when it
// throws.
func (v Value) Invoke(ctx context.Context, args ...any) (Value, error) {
	return v.invoke(ctx, "Value.Invoke", false, Undefined, args)
}

// InvokeWithThis is like [Value.Invoke], but calls v with this as the this value. It panics if
// this belongs to a different VM from v.
func (v Value) InvokeWithThis(ctx context.Context, this Value, args ...any) (Value, error) {
	return v.invoke(ctx, "Value.InvokeWithThis", false, this, args)
}

// New calls the function v as a constructor, as the new operator does. The arguments are
// converted with [VM.ValueOf]. The errors are those of [Value.Invoke].
func (v Value) New(ctx context.Context, args ...any) (Value, error) {
	return v.invoke(ctx, "Value.New", true, Undefined, args)
}

func (v Value) invoke(ctx context.Context, method string, construct bool, this Value, args []any) (Value, error) {
	return v.runOp(ctx, method, valueReceiverFunction, this, args, func(vm *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return vm.withArgs(args, func(a []storage.Value) (storage.Value, error) {
			if construct {
				return cx.HostConstruct(v.value, a)
			}
			return cx.HostCall(v.value, this.value, a)
		})
	})
}

// InstanceOf reports whether v is an instance of the constructor t, as the instanceof
// operator does.
// The errors are those of [Value.Get], for t. It panics if v
// belongs to a different VM from t.
func (v Value) InstanceOf(ctx context.Context, t Value) (bool, error) {
	r, err := t.runOp(ctx, "Value.InstanceOf", valueReceiverProperty, v, nil, func(_ *VM, cx *engine.ExecutionContext) (storage.Value, error) {
		return cx.HostInstanceOf(v.value, t.value)
	})
	return r.Truthy(), err
}

// PromiseState is the state of a promise.
type PromiseState int

const (
	PromisePending PromiseState = iota
	PromiseFulfilled
	PromiseRejected
)

func (s PromiseState) String() string {
	switch s {
	case PromisePending:
		return "pending"
	case PromiseFulfilled:
		return "fulfilled"
	case PromiseRejected:
		return "rejected"
	}
	return "PromiseState(" + strconv.Itoa(int(s)) + ")"
}

// IsPromise reports whether v is a Promise object. A mere thenable is not a Promise object.
func (v Value) IsPromise() bool {
	return engine.IsPromise(v.value)
}

// PromiseState returns the state of the promise v and, unless it is pending, its result: the
// value it was fulfilled with or the reason it was rejected with. It runs no JavaScript and
// does not mark a rejected promise as handled. It panics with a [*ValueError] when v is not a
// promise.
func (v Value) PromiseState() (PromiseState, Value) {
	e := v.value
	if !engine.IsPromise(e) {
		panic(&ValueError{
			Method: "Value.PromiseState",
			Type:   v.Type(),
		})
	}
	s, r := engine.PromiseStateOf(e)
	cx := engine.CreationContext(e.Object())
	switch s {
	case engine.PromiseFulfilled:
		return PromiseFulfilled, fromEngineIn(cx, r)
	case engine.PromiseRejected:
		return PromiseRejected, fromEngineIn(cx, r)
	}
	return PromisePending, Undefined
}

// SharedDataBlock is the memory of a SharedArrayBuffer, usable by any VM on any goroutine.
type SharedDataBlock struct {
	b *storage.SharedDataBlock
}

// SharedDataBlock returns the data block of the SharedArrayBuffer v. It panics with
// a [*ValueError] when v is not a SharedArrayBuffer.
func (v Value) SharedDataBlock() *SharedDataBlock {
	if b := storage.ArrayBufferData(v.value); b != nil && b.IsShared() {
		return &SharedDataBlock{b: b.SharedDataBlock()}
	}
	panic(&ValueError{
		Method: "Value.SharedDataBlock",
		Type:   v.Type(),
	})
}

// uint8ArrayData returns the state of v when v is a Uint8Array or a Uint8ClampedArray,
// and panics with a [*ValueError] otherwise.
func uint8ArrayData(v Value, method string) *storage.TypedArray {
	if t := storage.TypedArrayData(v.value); t != nil {
		if e := t.ElementType(); e == element.Uint8 || e == element.Uint8Clamped {
			return t
		}
	}
	panic(&ValueError{
		Method: method,
		Type:   v.Type(),
	})
}

// CopyBytesToGo copies bytes from the Uint8Array or Uint8ClampedArray src to dst
// and returns the number of bytes copied, which is the minimum of their lengths.
// A detached or out of bounds src has no bytes. It panics with a [*ValueError] when src
// is neither a Uint8Array nor a Uint8ClampedArray.
func CopyBytesToGo(dst []byte, src Value) int {
	t := uint8ArrayData(src, "CopyBytesToGo")
	b := t.Lock()
	defer t.Unlock()
	return copy(dst, b)
}

// CopyBytesToJS copies bytes from src to the Uint8Array or Uint8ClampedArray dst
// and returns the number of bytes copied, which is the minimum of their lengths.
// A detached or out of bounds dst has no bytes. It panics with a [*ValueError] when dst
// is neither a Uint8Array nor a Uint8ClampedArray, or is backed by an immutable ArrayBuffer.
func CopyBytesToJS(dst Value, src []byte) int {
	t := uint8ArrayData(dst, "CopyBytesToJS")
	if t.ArrayBuffer().IsImmutable() {
		panic(&ValueError{
			Method: "CopyBytesToJS",
			Type:   dst.Type(),
		})
	}
	b := t.Lock()
	defer t.Unlock()
	return copy(b, src)
}

// NewArrayBuffer returns an ArrayBuffer of the initial realm whose bytes are b, without copying.
// Its length is len(b) and does not change.
//
// The VM reads and writes b only during calls into this package, and never after the ArrayBuffer
// is detached with [VM.DetachArrayBuffer]. Go may read and write b whenever it may call the VM,
// including in a [Func], and either side sees the writes of the other at once.
//
// JavaScript cannot detach the ArrayBuffer: its transfer, transferToFixedLength and
// transferToImmutable methods throw a TypeError. NewArrayBuffer panics when b is longer than an
// ArrayBuffer may be.
func (vm *VM) NewArrayBuffer(b []byte) Value {
	vm.initIfNeeded()
	return vm.initialRealm.NewArrayBuffer(b)
}

// DetachArrayBuffer detaches the ArrayBuffer v, so that v and its views have no bytes.
// Detaching a detached ArrayBuffer does nothing. DetachArrayBuffer panics with a [*ValueError]
// when v is not a mutable ArrayBuffer.
func (vm *VM) DetachArrayBuffer(v Value) {
	vm.enterSync(v)
	if b := storage.ArrayBufferData(v.value); b != nil && !b.IsShared() && !b.IsImmutable() {
		b.Detach()
		return
	}
	panic(&ValueError{
		Method: "VM.DetachArrayBuffer",
		Type:   v.Type(),
	})
}
