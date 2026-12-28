// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/big"
	"math/rand/v2"
	"reflect"
	"slices"
	"sync"
	"time"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/datetime"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/localetag"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	"github.com/hajimehoshi/ekuma/internal/xerrors"
)

// noCopy may be added to structs which must not be copied after the first use.
// See https://golang.org/issues/8005#issuecomment-190753527 for details.
type noCopy struct{}

func (*noCopy) Lock()   {}
func (*noCopy) Unlock() {}

// VMOptions configures a [VM] created by [NewVM].
type VMOptions struct {
	// UnicodeVersion selects the Unicode Standard version used by the VM.
	// The zero value uses the build toolchain's unicode.Version, clamped to
	// Ekuma's highest supported version.
	// Supported Unicode versions track Ekuma's supported Go versions (from
	// go.mod's minimum Go version onward); older Unicode versions may be
	// dropped when go.mod's minimum Go version is raised.
	UnicodeVersion UnicodeVersion
}

// VM is a JavaScript virtual machine with the standard built-in objects.
// The zero value is ready to use. A VM must not be copied after first use.
// Discard the VM after a context stops a call, an [*InternalError], or a host
// callback that panics or calls [runtime.Goexit]. Further calls panic.
// A VM and its values and realms must not be used from more than one goroutine at a time.
type VM struct {
	noCopy            noCopy
	inPureCallback    bool
	unicodeVersion    unicodeversion.Version
	hasUnicodeVersion bool

	e *engine.Host

	initialRealm *Realm

	// args is the storage of the arguments of the functions implemented in Go that are running.
	args []Value

	// callArgs is the storage of the arguments of the calls from Go that are running.
	callArgs []value.Value

	interrupts *interruptRequests

	// ctxs holds the active contexts of running calls, from outermost to innermost.
	ctxs []context.Context

	// valuePath holds the maps and slices that ValueOf is converting, from the outermost one.
	valuePath []containerID

	// valueMaps and valueSliceElems index active containers when len(valuePath) exceeds valuePathLinearLimit.
	valueMaps       map[uintptr]struct{}
	valueSliceElems map[*any]struct{}
}

const valuePathLinearLimit = 32

// containerID identifies a map by its pointer, or a slice by the element slot currently being converted.
type containerID struct {
	mapPtr uintptr
	elem   *any
}

// interruptRequest is the request of a call to stop, which the context of the call makes when
// it is done.
type interruptRequest struct {
	cause error

	// released is whether the call has ended.
	released bool
}

// interruptRequests are the requests of the running calls whose contexts are done.
type interruptRequests struct {
	m sync.Mutex

	// pending are the requests in the order in which they were made. The engine is asked to stop
	// with the cause of the first one for as long as there is one.
	pending []*interruptRequest
}

// request adds req with cause, unless its call has ended. It may be called from any goroutine.
func (r *interruptRequests) request(e *engine.Host, req *interruptRequest, cause error) {
	r.m.Lock()
	defer r.m.Unlock()
	if req.released {
		return
	}
	req.cause = cause
	r.pending = append(r.pending, req)
	if len(r.pending) == 1 {
		e.Interrupt(cause)
	}
}

// release ends the call of req and withdraws req. The requests of the other calls stay.
func (r *interruptRequests) release(e *engine.Host, req *interruptRequest) {
	r.m.Lock()
	defer r.m.Unlock()
	req.released = true
	i := slices.Index(r.pending, req)
	if i < 0 {
		return
	}
	r.pending = slices.Delete(r.pending, i, i+1)
	if i != 0 {
		return
	}
	if len(r.pending) == 0 {
		e.ClearInterrupt()
		return
	}
	// An inner call can finish before observing its request. Keep the enclosing
	// call's cancellation armed in that case.
	e.ReplaceInterrupt(r.pending[0].cause)
}

func (vm *VM) hostContext() *engine.ExecutionContext {
	return vm.e.ActiveContext()
}

func (vm *VM) checkReentry() {
	if vm != nil && vm.inPureCallback {
		vm.e.Discard()
		panic("ekuma: SetClock or SetRandomSource callback cannot call into VM")
	}
}

// NewVM creates a new [VM] configured with opts. A nil opts is treated as the zero value.
func NewVM(opts *VMOptions) (*VM, error) {
	var o VMOptions
	if opts != nil {
		o = *opts
	}
	ver, err := resolveUnicodeVersion(o.UnicodeVersion)
	if err != nil {
		return nil, err
	}
	vm := &VM{
		unicodeVersion:    ver,
		hasUnicodeVersion: true,
	}
	vm.initIfNeeded()
	return vm, nil
}

// initIfNeeded initializes vm or checks that it can still be used.
func (vm *VM) initIfNeeded() {
	if vm == nil {
		panic("ekuma: nil VM")
	}
	vm.checkReentry()
	if vm.e == nil {
		cx, host := engine.NewExecutionContextWithOptions(vm, engine.AgentOptions{
			UnicodeVersion:    vm.unicodeVersion,
			HasUnicodeVersion: vm.hasUnicodeVersion,
		})
		vm.e = host
		vm.interrupts = &interruptRequests{}
		builtin.Install(cx)
		vm.initialRealm = vm.realmOf(cx)
		return
	}
	if vm.e.HostDefined() != any(vm) {
		if vm.e.Running() {
			vm.e.Discard()
		}
		panic("ekuma: VM used through a copy")
	}
	vm.e.CheckUsable()
}

// ValueOf returns x as a JavaScript value:
//
//	| Go                     | JavaScript             |
//	| ---------------------- | ---------------------- |
//	| Value                  | [its value]            |
//	| Func                   | function               |
//	| nil                    | null                   |
//	| bool                   | boolean                |
//	| integers and floats    | number                 |
//	| *big.Int               | bigint                 |
//	| *SharedDataBlock       | new SharedArrayBuffer  |
//	| string                 | string                 |
//	| []any                  | new array              |
//	| map[string]any         | new object             |
//
// A string is taken to be UTF-8. Go integer types (including int64, uint64, and uintptr) convert
// to IEEE-754 float64 JavaScript Numbers, losing precision above 2^53. The keys of a map become
// properties in sorted order; JavaScript lists array index keys first, in numeric order.
// A function of the type underlying [Func] is taken as a [Func].
// ValueOf panics when x is not one of the expected types, or is a nil pointer, a nil [Func],
// a pointer to a zero [SharedDataBlock], a *big.Int of more than 2^30 bits, the largest BigInt,
// or a string exceeding the maximum string length.
// It panics for a string, symbol, object or function of another VM,
// for an object or function from another realm across a ShadowRealm boundary,
// including values nested in arrays and maps,
// for a map or slice that contains itself,
// for containers nested beyond the nesting depth limit, or for more than 2^24
// containers and elements in total, counting each map entry as one element.
//
// The objects that ValueOf creates belong to the initial realm.
func (vm *VM) ValueOf(x any) Value {
	return enterValueOf(vm, nil, false, x)
}

// valueOf converts x into a JavaScript value in cx inside an interrupt-protected execution boundary.
func (vm *VM) valueOf(cx *engine.ExecutionContext, x any) value.Value {
	return vm.valueOfWith(cx, x, engine.PanicOnOverflow)
}

// valueOfState tracks total converted elements across a single ValueOf traversal.
type valueOfState struct {
	steps    int64
	pacer    poll.Pacer
	overflow engine.OverflowMode
}

// maxValueElements bounds the total number of elements materialized by a single ValueOf call.
const maxValueElements = 1 << 24

func stepValueOf[P poll.Mode](s *valueOfState, cx *engine.ExecutionContext, p P, n int64) {
	s.steps += n
	if s.steps > maxValueElements {
		if poll.Enabled[P]() && s.overflow == engine.ThrowOnOverflow {
			cx.ThrowRangeError("maximum value size exceeded")
		}
		panic("ekuma: ValueOf: maximum value size exceeded")
	}
	if poll.Enabled[P]() {
		const valueOfPollWeight = poll.Interval / (1 << 13)
		//ekuma:bounded-narrow n <= maxValueElements (1 << 24) after the ceiling check above
		poll.Steps(&s.pacer, p, int(n)*valueOfPollWeight)
	}
}

// valueOfUnpolled converts x into a JavaScript value in cx without polling or throwing JavaScript
// exceptions.
func (vm *VM) valueOfUnpolled(cx *engine.ExecutionContext, x any) value.Value {
	return valueOfMode(vm, cx, poll.Noop{}, x, engine.PanicOnOverflow)
}

// valueOfPrimitive converts a Go nil, bool, or numeric value into a value.Value without
// polling or throwing.
func valueOfPrimitive(x any) (value.Value, bool) {
	switch x := x.(type) {
	case nil:
		return value.Null, true
	case bool:
		return value.Bool(x), true
	case int:
		return value.Number(float64(x)), true
	case int8:
		return value.Number(float64(x)), true
	case int16:
		return value.Number(float64(x)), true
	case int32:
		return value.Number(float64(x)), true
	case int64:
		return value.Number(float64(x)), true
	case uint:
		return value.Number(float64(x)), true
	case uint8:
		return value.Number(float64(x)), true
	case uint16:
		return value.Number(float64(x)), true
	case uint32:
		return value.Number(float64(x)), true
	case uint64:
		return value.Number(float64(x)), true
	case uintptr:
		return value.Number(float64(x)), true
	case float32:
		return value.Number(float64(x)), true
	case float64:
		return value.Number(x), true
	}
	return value.Value{}, false
}

// objectOfLeaf converts a non-container host object value (Func or *SharedDataBlock) into a
// value.Value without polling or throwing.
func objectOfLeaf(cx *engine.ExecutionContext, x any) (value.Value, bool) {
	switch x := x.(type) {
	case func(context.Context, Value, []Value) (any, error):
		if x == nil {
			panic("ekuma: ValueOf: nil Func")
		}
		return funcOf(cx, "", Func(x)), true
	case Func:
		if x == nil {
			panic("ekuma: ValueOf: nil Func")
		}
		return funcOf(cx, "", x), true
	case *SharedDataBlock:
		if x == nil || x.b == nil {
			panic("ekuma: ValueOf: invalid *SharedDataBlock")
		}
		proto := cx.Intrinsic(value.IntrinsicSharedArrayBufferPrototype)
		return value.ObjectValue(cx.NewSharedArrayBufferObject(proto, x.b)), true
	}
	return value.Value{}, false
}

func mapContainerID(x map[string]any) containerID {
	return containerID{
		mapPtr: reflect.ValueOf(x).Pointer(),
	}
}

// hasSliceCycleInPath reports whether any active ancestor slice element slot on path lies within
// x's element address range.
func hasSliceCycleInPath(path []containerID, x []any) bool {
	start := uintptr(unsafe.Pointer(&x[0]))
	last := uintptr(unsafe.Pointer(&x[len(x)-1]))
	//ekuma:bounded-loop iterates container path bounded by container nesting depth limit
	for _, c := range path {
		if c.elem != nil {
			p := uintptr(unsafe.Pointer(c.elem))
			if p >= start && p <= last {
				return true
			}
		}
	}
	return false
}

// hasSliceCycle reports whether any active ancestor slice element slot on vm.valuePath
// lies within x's element address range.
func (vm *VM) hasSliceCycle(x []any) bool {
	if vm.valueSliceElems != nil && len(x) <= len(vm.valuePath) {
		//ekuma:bounded-loop scans at most len(vm.valuePath) <= maxValueDepth slice elements
		for i := range x {
			if _, ok := vm.valueSliceElems[&x[i]]; ok {
				return true
			}
		}
		return false
	}
	return hasSliceCycleInPath(vm.valuePath, x)
}

func (vm *VM) setContainerElem(pathIdx int, elem *any) {
	prev := vm.valuePath[pathIdx].elem
	vm.valuePath[pathIdx].elem = elem
	if vm.valueSliceElems != nil {
		if prev != nil {
			delete(vm.valueSliceElems, prev)
		}
		if elem != nil {
			vm.valueSliceElems[elem] = struct{}{}
		}
	}
}

func (vm *VM) checkContainerCycle(id containerID) {
	if id.mapPtr == 0 {
		return
	}
	if vm.valueMaps != nil {
		if _, ok := vm.valueMaps[id.mapPtr]; ok {
			panic("ekuma: ValueOf: cyclic value")
		}
		return
	}
	//ekuma:bounded-stdlib bounded by maxValueDepth container nesting stack
	if slices.Contains(vm.valuePath, id) {
		panic("ekuma: ValueOf: cyclic value")
	}
}

func (vm *VM) pushContainer(id containerID) int {
	vm.valuePath = append(vm.valuePath, id)
	if len(vm.valuePath) > valuePathLinearLimit && vm.valueMaps == nil {
		vm.valueMaps = make(map[uintptr]struct{}, valuePathLinearLimit+1)
		vm.valueSliceElems = make(map[*any]struct{}, valuePathLinearLimit+1)
		//ekuma:bounded-loop populates active container maps once at valuePathLinearLimit (32)
		for _, c := range vm.valuePath {
			if c.mapPtr != 0 {
				vm.valueMaps[c.mapPtr] = struct{}{}
			}
			if c.elem != nil {
				vm.valueSliceElems[c.elem] = struct{}{}
			}
		}
	} else if vm.valueMaps != nil {
		if id.mapPtr != 0 {
			vm.valueMaps[id.mapPtr] = struct{}{}
		}
		if id.elem != nil {
			vm.valueSliceElems[id.elem] = struct{}{}
		}
	}
	return len(vm.valuePath) - 1
}

// valueOfWith converts x into a JavaScript value in cx inside an interrupt-protected execution
// boundary. overflow applies to an oversized *big.Int or string, and to excessive container size or
// nesting, anywhere in x.
func (vm *VM) valueOfWith(cx *engine.ExecutionContext, x any, overflow engine.OverflowMode) value.Value {
	return valueOfMode(vm, cx, cx, x, overflow)
}

func valueOfMode[P poll.Mode](vm *VM, cx *engine.ExecutionContext, p P, x any, overflow engine.OverflowMode) value.Value {
	if v, ok := valueOfPrimitive(x); ok {
		return v
	}
	state := valueOfState{
		overflow: overflow,
	}
	v := valueOfRecMode(vm, cx, p, x, &state)
	poll.Flush(&state.pacer, p)
	return v
}

func valueOfRecMode[P poll.Mode](vm *VM, cx *engine.ExecutionContext, p P, x any, state *valueOfState) value.Value {
	if v, ok := valueOfPrimitive(x); ok {
		return v
	}
	if v, ok := objectOfLeaf(cx, x); ok {
		return v
	}
	switch x := x.(type) {
	case Value:
		if poll.Enabled[P]() {
			return vm.acceptResult(cx, x)
		}
		return vm.acceptValue(cx, x)
	case *big.Int:
		if x == nil {
			panic("ekuma: ValueOf: nil *big.Int")
		}
		if poll.Enabled[P]() {
			return cx.HostBigInt(x, state.overflow)
		}
		return engine.HostBigIntUnpolled(x)
	case string:
		if poll.Enabled[P]() {
			return cx.HostString(x, state.overflow)
		}
		return cx.HostStringUnpolled(x)
	case []any, map[string]any:
		return objectOfMode(vm, cx, p, x, state)
	}
	panic(fmt.Sprintf("ekuma: ValueOf: invalid value of type %T", x))
}

// objectOfMode converts a host container value into an object of the execution realm.
func objectOfMode[P poll.Mode](vm *VM, cx *engine.ExecutionContext, p P, x any, state *valueOfState) value.Value {
	switch x := x.(type) {
	case []any:
		stepValueOf(state, cx, p, 1)
		if int64(len(x)) > maxValueElements-state.steps {
			if poll.Enabled[P]() && state.overflow == engine.ThrowOnOverflow {
				cx.ThrowRangeError("maximum value size exceeded")
			}
			panic("ekuma: ValueOf: maximum value size exceeded")
		}
		if len(x) == 0 {
			if poll.Enabled[P]() {
				return cx.NewArrayOf(nil)
			}
			return cx.NewArrayOfUnpolled(nil)
		}
		if vm.hasSliceCycle(x) {
			panic("ekuma: ValueOf: cyclic value")
		}
		pathIdx := enterContainerMode(vm, cx, p, containerID{}, state.overflow)
		defer vm.leaveContainer(pathIdx)
		initCap := min(len(x), poll.Interval)
		if poll.Enabled[P]() {
			poll.BeforeAllocFor[value.Value](p, initCap)
		}
		//ekuma:bounded-alloc bounded by maxValueElements
		elems := make([]value.Value, 0, initCap)
		for i := range x {
			stepValueOf(state, cx, p, 1)
			vm.setContainerElem(pathIdx, &x[i])
			if poll.Enabled[P]() && len(elems) == cap(elems) {
				poll.BeforeAllocFor[value.Value](p, max(1, cap(elems)*2))
			}
			elems = append(elems, valueOfRecMode(vm, cx, p, x[i], state))
		}
		if poll.Enabled[P]() {
			return cx.NewArrayOf(elems)
		}
		return cx.NewArrayOfUnpolled(elems)
	case map[string]any:
		propKeys, propVals := mapPropertiesMode(vm, cx, p, x, state)
		if poll.Enabled[P]() {
			return value.ObjectValue(cx.NewObjectFromProperties(propKeys, propVals))
		}
		return value.ObjectValue(cx.NewObjectFromPropertiesUnpolled(propKeys, propVals))
	}
	panic("not reached")
}

func mapPropertiesMode[P poll.Mode](vm *VM, cx *engine.ExecutionContext, p P, x map[string]any, state *valueOfState) ([]value.PropKey, []value.Value) {
	stepValueOf(state, cx, p, 1)
	if int64(len(x)) > maxValueElements-state.steps {
		if poll.Enabled[P]() && state.overflow == engine.ThrowOnOverflow {
			cx.ThrowRangeError("maximum value size exceeded")
		}
		panic("ekuma: ValueOf: maximum value size exceeded")
	}
	if len(x) > 0 {
		defer vm.leaveContainer(enterContainerMode(vm, cx, p, mapContainerID(x), state.overflow))
	}
	initCap := min(len(x), poll.Interval)
	if poll.Enabled[P]() {
		poll.BeforeAllocFor[string](p, initCap)
	}
	//ekuma:bounded-alloc bounded by maxValueElements
	keys := make([]string, 0, initCap)
	var pacer poll.Pacer
	for k := range x {
		poll.Step(&pacer, p)
		if poll.Enabled[P]() && len(keys) == cap(keys) {
			poll.BeforeAllocFor[string](p, max(1, cap(keys)*2))
		}
		keys = append(keys, k)
	}
	poll.Flush(&pacer, p)
	if len(keys) > 1 {
		if poll.Enabled[P]() {
			var cmpPacer poll.Pacer
			poll.SortFunc(p, keys, poll.Interval, func(a, b string) int {
				return compareStringsMode(p, &cmpPacer, a, b)
			})
			poll.Flush(&cmpPacer, p)
		} else {
			//ekuma:bounded-stdlib sorts Go map keys bounded by maxValueElements
			slices.Sort(keys)
		}
	}
	if poll.Enabled[P]() {
		poll.BeforeAllocFor[value.PropKey](p, initCap)
		poll.BeforeAllocFor[value.Value](p, initCap)
	}
	//ekuma:bounded-alloc bounded by maxValueElements
	propKeys := make([]value.PropKey, 0, initCap)
	//ekuma:bounded-alloc bounded by maxValueElements
	propVals := make([]value.Value, 0, initCap)
	for _, k := range keys {
		stepValueOf(state, cx, p, 1)
		if poll.Enabled[P]() {
			if len(propKeys) == cap(propKeys) {
				poll.BeforeAllocFor[value.PropKey](p, max(1, cap(propKeys)*2))
			}
			if len(propVals) == cap(propVals) {
				poll.BeforeAllocFor[value.Value](p, max(1, cap(propVals)*2))
			}
			propKeys = append(propKeys, cx.HostPropKey(k, state.overflow))
		} else {
			propKeys = append(propKeys, cx.HostPropKeyUnpolled(k))
		}
		propVals = append(propVals, valueOfRecMode(vm, cx, p, x[k], state))
	}
	return propKeys, propVals
}

// compareStringsMode compares a and b lexicographically, polling p in chunks of poll.Interval bytes.
func compareStringsMode[P poll.Mode](p P, pacer *poll.Pacer, a, b string) int {
	n := min(len(a), len(b))
	if n <= poll.Interval {
		poll.Steps(pacer, p, n+1)
		return cmp.Compare(a, b)
	}
	for i := 0; i < n; {
		end := i + min(poll.Interval, n-i)
		poll.Steps(pacer, p, end-i)
		if c := cmp.Compare(a[i:end], b[i:end]); c != 0 {
			return c
		}
		i = end
	}
	return cmp.Compare(len(a), len(b))
}

// enterContainerMode adds id to vm.valuePath and returns its index there. It panics when id is
// already on the path, and panics or throws a RangeError when the nesting depth limit is exceeded.
func enterContainerMode[P poll.Mode](vm *VM, cx *engine.ExecutionContext, _ P, id containerID, overflow engine.OverflowMode) int {
	vm.checkContainerCycle(id)
	if len(vm.valuePath) >= limits.MaxValueDepth {
		if poll.Enabled[P]() && overflow == engine.ThrowOnOverflow {
			cx.ThrowRangeError("maximum nesting depth exceeded")
		}
		panic("ekuma: ValueOf: nesting depth exceeded")
	}
	return vm.pushContainer(id)
}

// leaveContainer removes the entries of vm.valuePath from the index i.
func (vm *VM) leaveContainer(i int) {
	if vm.valueMaps != nil {
		if i == 0 {
			vm.valueMaps = nil
			vm.valueSliceElems = nil
		} else {
			//ekuma:bounded-loop removes popped entries bounded by container nesting depth limit
			for _, c := range vm.valuePath[i:] {
				if c.mapPtr != 0 {
					delete(vm.valueMaps, c.mapPtr)
				}
				if c.elem != nil {
					delete(vm.valueSliceElems, c.elem)
				}
			}
		}
	}
	//ekuma:bounded-bulk defer cleanup; vm.valuePath bounded by container nesting depth
	clear(vm.valuePath[i:])
	vm.valuePath = vm.valuePath[:i]
	if i == 0 && cap(vm.valuePath) > maxIdleArgs {
		vm.valuePath = nil
	}
}

// Func is a function implemented in Go.
//
// ctx is the context of the innermost active Go call into the VM, or of the outermost call
// draining pending jobs when the function runs in a job.
//
// args is valid only until the function returns. The result is converted with [Realm.ValueOf]
// of the realm of the function, except that a *big.Int in the result of more than 2^30 bits,
// a string exceeding the maximum string length, nesting beyond the depth limit, or more
// than 2^24 containers and elements in total throw a RangeError. Returning (nil, nil) yields
// JavaScript null; return [Undefined], nil to yield undefined.
//
// On a non-nil error, the result is ignored and the function throws the value of the
// first non-nil [*ScriptError] found in [errors.AsType] order, skipping nil matches.
// A value from another VM causes a panic. Unwrap must not form cycles.
// If there is no match, the function throws a new Error object with the error's message
// ("<nil>" for a typed-nil error). [ScriptError.Unwrap] of a [*ScriptError] holding
// that object returns the error.
type Func func(ctx context.Context, this Value, args []Value) (any, error)

// FuncOf returns a non-constructor JavaScript function of the initial realm with length 0 that
// calls f. name is the name of the function, which stack traces show. FuncOf panics when f is nil
// or name exceeds the maximum string length.
func (vm *VM) FuncOf(name string, f Func) Value {
	vm.initIfNeeded()
	return vm.initialRealm.FuncOf(name, f)
}

// funcOf implements [Realm.FuncOf] for the execution context.
func funcOf(cx *engine.ExecutionContext, name string, f Func) value.Value {
	if f == nil {
		panic("ekuma: FuncOf: nil Func")
	}
	return value.ObjectValue(cx.NewNativeWithState(wtf8.CloneUnpolled(engine.HostWTF8Unpolled(name)), 0, nativeHostFunction, f))
}

// nativeHostFunction leads to the code that makes its function objects.
var nativeHostFunction value.Native

func init() {
	nativeHostFunction = engine.RegisterNative(hostFunction)
}

// hostFunction is the code of the functions that [Realm.FuncOf] makes. Their state is a [Func].
func hostFunction(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	f := cx.ActiveNativeState().(Func)
	vm := cx.HostDefined().(*VM)
	n := len(vm.args)
	if len(args) > 0 {
		defer vm.dropArgs(n)
		for i, a := range args {
			cx.PollAt(int64(i))
			vm.args = append(vm.args, vm.fromEngine(cx, a))
		}
		cx.FinishPollAt(int64(len(args)))
	}
	var res any
	var err error
	vm.callHost(func(ctx context.Context) {
		res, err = f(ctx, vm.fromEngine(cx, this), vm.args[n:len(vm.args):len(vm.args)])
	})
	return vm.acceptHostResult(cx, res, err)
}

// maxIdleArgs is the maximum capacity retained by VM.args and VM.callArgs when idle at top level.
const maxIdleArgs = 1024

// dropArgs removes the arguments from the index n on.
func (vm *VM) dropArgs(n int) {
	if n == 0 && cap(vm.args) > maxIdleArgs {
		vm.args = nil
		return
	}
	dropped := vm.args[n:]
	vm.args = vm.args[:n]
	if len(dropped) > 4 {
		clear(dropped)
		return
	}
	// Clearing a few values one by one costs less than the setup of clear.
	for i := len(dropped) - 1; i >= 0; i-- {
		dropped[i] = Value{}
	}
}

// withArgs converts the arguments of a call with [Realm.ValueOf] in cx and passes them to f.
func (vm *VM) withArgs(cx *engine.ExecutionContext, args []any, f func(args []value.Value) (value.Value, error)) (value.Value, error) {
	n := len(vm.callArgs)
	defer func() {
		if n == 0 && cap(vm.callArgs) > maxIdleArgs {
			vm.callArgs = nil
		} else {
			//ekuma:bounded-bulk defer cleanup on Go-to-JS call return/unwind
			clear(vm.callArgs[n:])
			vm.callArgs = vm.callArgs[:n]
		}
	}()
	for i, a := range args {
		cx.PollAt(int64(i))
		vm.callArgs = append(vm.callArgs, vm.valueOf(cx, a))
	}
	cx.FinishPollAt(int64(len(args)))
	return f(vm.callArgs[n:len(vm.callArgs):len(vm.callArgs)])
}

// run calls f, which executes JavaScript, and stops it when ctx is done. The result and a thrown
// value of f are converted in cx.
func (vm *VM) run(ctx context.Context, cx *engine.ExecutionContext, f func(vm *VM, cx *engine.ExecutionContext) (value.Value, error)) (res Value, err error) {
	if err := vm.resume(); err != nil {
		return Value{}, err
	}
	if ctx.Err() != nil {
		return Value{}, vm.cancel(context.Cause(ctx))
	}
	vm.e.EnterPoll()
	vm.ctxs = append(vm.ctxs, ctx)
	var stop func() bool
	var req *interruptRequest
	if done := ctx.Done(); done != nil {
		alreadyArmed := false
		//ekuma:bounded-loop scans active vm.ctxs bounded by reentrant Go-to-JS call stack depth
		for _, prev := range vm.ctxs[:len(vm.ctxs)-1] {
			if prev.Done() == done {
				alreadyArmed = true
				break
			}
		}
		if !alreadyArmed {
			req = &interruptRequest{}
			stop = context.AfterFunc(ctx, func() {
				vm.interrupts.request(vm.e, req, context.Cause(ctx))
			})
		}
	}
	var finished bool
	defer func() {
		vm.e.LeavePoll()
		n := len(vm.ctxs) - 1
		vm.ctxs[n] = nil
		vm.ctxs = vm.ctxs[:n]
		if stop != nil && !stop() {
			vm.interrupts.release(vm.e, req)
		}
		if r := recover(); r != nil {
			res, err = Value{}, publicErrorIn(vm, cx, vm.e.RecoverInterrupt(r))
			return
		}
		if !finished {
			// runtime.Goexit unwound f before it reached the engine boundary.
			vm.e.Discard()
			return
		}
		if err != nil {
			err = vm.operationError(cx, err)
		}
	}()
	var v value.Value
	v, err = f(vm, cx)
	finished = true
	if !isFatalEngineError(err) {
		vm.checkInterrupt()
	}
	return vm.fromEngine(cx, v), err
}

func isFatalEngineError(err error) bool {
	if err == nil {
		return false
	}
	if _, ok := errors.AsType[*engine.InterruptedError](err); ok {
		return true
	}
	_, ok := errors.AsType[*xerrors.InternalError](err)
	return ok
}

func (vm *VM) currentCtx() context.Context {
	if len(vm.ctxs) == 0 {
		return nil
	}
	return vm.ctxs[len(vm.ctxs)-1]
}

// callHost invokes a host callback with the active context and enforces post-callback
// interruption propagation.
func (vm *VM) callHost(f func(ctx context.Context)) {
	var returned bool
	defer func() {
		if !returned && vm.e != nil && !vm.e.Running() {
			vm.e.Discard()
		}
	}()
	f(vm.currentCtx())
	returned = true
	if vm.e == nil {
		return
	}
	if vm.e.InHostCall() {
		vm.checkInterrupt()
	} else {
		vm.e.ResumeInterruption()
	}
}

// recoverStop converts an engine signal raised while checking the active contexts.
func (vm *VM) recoverStop(err *error) {
	if r := recover(); r != nil {
		*err = publicErrorIn(vm, nil, vm.e.RecoverInterrupt(r))
	}
}

func (vm *VM) resume() (err error) {
	if vm.e.InHostCall() {
		defer vm.recoverStop(&err)
		vm.checkInterrupt()
	}
	return nil
}

// cancel stops the enclosing call, or ends the lifetime of an idle VM.
func (vm *VM) cancel(cause error) (err error) {
	if vm.e.InHostCall() {
		defer vm.recoverStop(&err)
		vm.interrupt(cause)
	}
	vm.e.Discard()
	return cause
}

func (vm *VM) operationError(cx *engine.ExecutionContext, err error) error {
	if _, ok := errors.AsType[*engine.InterruptedError](err); ok {
		if !vm.e.InHostCall() {
			vm.e.Discard()
		}
	} else if failure, ok := errors.AsType[*xerrors.InternalError](err); ok {
		if vm.e.InHostCall() {
			vm.e.RecoverInterrupt(failure)
		} else {
			vm.e.Discard()
		}
	}
	return publicErrorIn(vm, cx, err)
}

// interrupt requests an interruption with cause and stops the running JavaScript.
func (vm *VM) interrupt(cause error) {
	var req interruptRequest
	vm.interrupts.request(vm.e, &req, cause)
	defer vm.interrupts.release(vm.e, &req)
	vm.e.Poll()
}

// checkInterrupt stops execution if an interruption is unwinding or any active context is done.
func (vm *VM) checkInterrupt() {
	vm.e.ResumeInterruption()
	// The interruption that a context requests once it is done can still be on its way, and the
	// JavaScript that follows may not poll before the call ends.
	for _, c := range vm.ctxs {
		if c.Err() != nil {
			vm.e.CheckInterruption()
			vm.interrupt(context.Cause(c))
		}
	}
}

// pollInterrupt yields on single-threaded targets and stops execution if an interruption is
// pending or any active context is done.
func (vm *VM) pollInterrupt() {
	vm.e.Poll()
	vm.checkInterrupt()
}

// ErrRunning is returned by [VM.AwaitJobs] and [Module.Evaluate] when the VM is running JavaScript.
var ErrRunning = errors.New("ekuma: VM is already running JavaScript")

// AwaitJobs runs pending jobs, waiting for an Atomics.waitAsync waiter to be
// notified or time out if necessary. It reports true if jobs were run, or
// false without blocking if there are no pending jobs or asynchronous waiters.
// It returns [ErrRunning] if the VM is running JavaScript, or the cause of ctx
// if ctx is already done or stops the wait or a job. A stop makes the VM unusable.
func (vm *VM) AwaitJobs(ctx context.Context) (bool, error) {
	var anyRan bool
	_, err := enterContext(ctx, entrySpec{
		vm:           vm,
		rejectActive: true,
	}, func(vm *VM, cx *engine.ExecutionContext) (value.Value, error) {
		for {
			waited, err := vm.e.AwaitJobs()
			if !waited {
				return value.Undefined, err
			}
			ran, err := cx.RunJobs()
			anyRan = anyRan || ran
			if ran || err != nil {
				return value.Undefined, err
			}
		}
	})
	return anyRan, err
}

// SetLocale sets the default locale for locale-sensitive operations in every realm.
// It has no observable formatting effect unless package github.com/hajimehoshi/ekuma/intl is
// imported. A locale that is not available uses its longest available prefix, such as "ja" for
// "ja-XX", and an empty locale or one without an available prefix uses the host default. Existing
// Intl instances keep their locale. A malformed locale returns an error without changing the
// default.
func (vm *VM) SetLocale(locale string) error {
	vm.initIfNeeded()
	if locale != "" {
		t, ok := localetag.Parse(poll.Noop{}, locale)
		if !ok {
			return fmt.Errorf("ekuma: invalid locale %q", locale)
		}
		locale = t.String(poll.Noop{})
	}
	vm.e.SetDefaultLocale(locale)
	return nil
}

// SetTimeZone sets loc as the local time zone for Date, the system time zone for Temporal,
// and the default time zone for new Intl.DateTimeFormat instances.
// A nil loc restores the local time zone of the host.
// A location with an IANA identifier supplies its own rules for all three APIs.
// An offset in such a location that rounds to 24 hours or more in magnitude
// is treated as zero. A fixed location with such an offset is treated as UTC.
// Explicit time zone lookups in JavaScript use the platform's rules.
// For other locations, all three APIs truncate offsets to whole minutes and use UTC
// for offsets outside ±23:59. Date uses the offset at the given instant, while Temporal
// and Intl use the current offset.
func (vm *VM) SetTimeZone(loc *time.Location) {
	vm.initIfNeeded()
	if loc == nil {
		vm.e.SetDefaultTimeZone(nil)
		return
	}
	vm.e.SetDefaultTimeZone(datetime.LocationZone(loc))
}

// SetClock sets now as the clock that gives the current time to Date, Temporal.Now, the
// default date of Intl.DateTimeFormat, and the timeouts of Atomics.wait and Atomics.waitAsync.
// A nil now restores [time.Now]. Only the instant of a time matters, not its location;
// [VM.SetTimeZone] sets the time zone. A timeout ends no earlier than the clock passes it, and
// for Atomics.wait no earlier than its duration in real time. A time outside the range of Date
// reads as the nearest end of the range. now is called on the goroutine that runs JavaScript in
// the VM. Calling back into the VM or any of its realms, values, scripts, modules or
// promise resolvers from now panics and makes the VM unusable.
func (vm *VM) SetClock(now func() time.Time) {
	vm.initIfNeeded()
	if now == nil {
		vm.e.SetClock(nil)
		return
	}
	vm.e.SetClock(func() time.Time {
		var t time.Time
		vm.callHost(func(context.Context) {
			vm.inPureCallback = true
			defer func() { vm.inPureCallback = false }()
			t = now()
		})
		return t
	})
}

type vmRandomSource struct {
	vm  *VM
	src rand.Source
}

func (s vmRandomSource) Uint64() uint64 {
	var v uint64
	s.vm.callHost(func(context.Context) {
		s.vm.inPureCallback = true
		defer func() { s.vm.inPureCallback = false }()
		v = s.src.Uint64()
	})
	return v
}

// SetRandomSource sets src as the source of random numbers for Math.random. A nil src restores
// the default, a source that is seeded randomly. The source applies to the later calls of
// Math.random, which return the numbers that [rand.New](src).Float64 would.
// Calling back into the VM or any of its realms, values, scripts, modules or promise
// resolvers from src panics and makes the VM unusable.
func (vm *VM) SetRandomSource(src rand.Source) {
	vm.initIfNeeded()
	if src == nil {
		vm.e.SetRandomSource(nil)
		return
	}
	vm.e.SetRandomSource(vmRandomSource{
		vm:  vm,
		src: src,
	})
}

// SetCanBlock sets whether Atomics.wait may block the VM. The default is false.
func (vm *VM) SetCanBlock(canBlock bool) {
	vm.initIfNeeded()
	vm.e.SetAgentCanSuspend(canBlock)
}

// SetUnhandledRejection sets f as the callback for each promise rejected with reason
// that has no rejection handler. f is called when the outermost call from Go into
// vm has run the pending jobs, once for each such promise, in the order of rejection.
// ctx is the context of that outermost call. A
// promise is reported once, and a handler added later does not undo the report. This
// includes the promise that [Module.Evaluate] returns for a module that throws.
//
// f may call into vm and run JavaScript. The jobs that this queues, and the reports of the
// promises that this rejects, run before the outermost call returns. Reentrant calls with
// ctx share its cancellation; to format reason without running JavaScript, use
// (&[ScriptError]{Value: reason}).Error().
//
// The reports that are made after the call go to f, including those of promises that were
// rejected earlier in a call that is running. A nil f stops the reports, and the promises
// that would have been reported are discarded.
func (vm *VM) SetUnhandledRejection(f func(ctx context.Context, promise, reason Value)) {
	vm.initIfNeeded()
	if f == nil {
		vm.e.SetHostUnhandledRejection(nil)
		return
	}
	vm.e.SetHostUnhandledRejection(func(cx *engine.ExecutionContext, promise, reason value.Value) {
		// The reason is converted in the realm of the promise, as [Value.PromiseState] converts it.
		vm.callHost(func(ctx context.Context) {
			pcx := engine.CreationContext(promise.Object())
			f(ctx, vm.fromEngine(pcx, promise), vm.fromEngine(pcx, reason))
		})
	})
}

// WithContinuationData calls f with data as the continuation data, and restores the previous
// continuation data when f returns or panics.
//
// A promise job runs with the continuation data that was current when it was registered: when
// then was called, await was reached, or a promise was resolved with a thenable. The cleanup
// callback of a FinalizationRegistry runs with the continuation data that was current when the
// registry was made.
func (vm *VM) WithContinuationData(data any, f func()) {
	vm.initIfNeeded()
	prev := vm.e.ContinuationData()
	vm.e.SetContinuationData(data)
	defer vm.e.SetContinuationData(prev)
	f()
}

// ContinuationData returns the continuation data set by the innermost [VM.WithContinuationData]
// call or running job, or nil if there is none.
func (vm *VM) ContinuationData() any {
	vm.initIfNeeded()
	return vm.e.ContinuationData()
}
