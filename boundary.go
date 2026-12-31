// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	"github.com/hajimehoshi/ekuma/internal/xerrors"
)

func (v Value) owner() *VM {
	if v.realm != nil {
		return v.realm.vm
	}
	return nil
}

const maxForeignPanicStringBytes = 256

func foreignValueSummary(v Value) string {
	if v.value.IsString() {
		s := v.value.String()
		if len(s) > maxForeignPanicStringBytes {
			end := wtf8.ChunkEnd(s, maxForeignPanicStringBytes-3)
			return wtf8.DisplayUTF8(s[:end]) + "..."
		}
		return wtf8.DisplayUTF8(s)
	}
	return "<" + valueType(v.value).String() + ">"
}

// acceptVMValue checks VM ownership before passing v to the engine.
func (vm *VM) acceptVMValue(v Value) value.Value {
	if owner := v.owner(); owner != nil {
		owner.e.CheckUsable()
		if owner != vm {
			panic("ekuma: value belongs to another VM: " + foreignValueSummary(v))
		}
	}
	return v.value
}

// acceptValue checks VM ownership and ShadowRealm isolation before passing v into cx.
func (vm *VM) acceptValue(cx *engine.ExecutionContext, v Value) value.Value {
	val := vm.acceptVMValue(v)
	if cx != nil && cx.CrossesShadowRealmBoundary(val) {
		panic("ekuma: value crosses a ShadowRealm boundary")
	}
	return val
}

// acceptResult checks a host result inside an interrupt-protected call.
func (vm *VM) acceptResult(cx *engine.ExecutionContext, v Value) value.Value {
	return vm.acceptValue(cx, v)
}

func entryRealm(vm *VM, r *Realm, useRealm bool) *Realm {
	if useRealm {
		r.checkInit()
		r.vm.initIfNeeded()
		return r
	}
	vm.initIfNeeded()
	return vm.initialRealm
}

func enterValueOf(vm *VM, r *Realm, useRealm bool, x any) Value {
	realm := entryRealm(vm, r, useRealm)
	return realm.vm.fromEngine(realm.cx, realm.vm.valueOfUnpolled(realm.cx, x))
}

func enterSyncValue(vm *VM, r *Realm, useRealm bool, v Value, checkShadowRealm bool) *Realm {
	realm := entryRealm(vm, r, useRealm)
	if checkShadowRealm {
		realm.vm.acceptValue(realm.cx, v)
	} else {
		realm.vm.acceptVMValue(v)
	}
	return realm
}

func enterSyncValueMap(vm *VM, r *Realm, useRealm bool, exports map[string]Value) (*Realm, []string, []Value) {
	realm := entryRealm(vm, r, useRealm)
	//ekuma:bounded-alloc context-free host API (no poller)
	names := make([]string, 0, len(exports))
	//ekuma:bounded-loop context-free public Go API for host module setup
	for exportName := range exports {
		names = append(names, exportName)
	}
	//ekuma:bounded-stdlib host-supplied synthetic module export names
	slices.Sort(names)
	//ekuma:bounded-alloc context-free host API (no poller)
	vals := make([]Value, len(names))
	//ekuma:bounded-loop context-free public Go API for host module setup
	for i, exportName := range names {
		//ekuma:bounded-stdlib host-supplied synthetic module export map
		vals[i] = exports[exportName]
		realm.vm.acceptValue(realm.cx, vals[i])
	}

	return realm, names, vals
}

type entrySpec struct {
	vm           *VM
	cx           *engine.ExecutionContext
	receiver     Value
	direct       Value
	args         []any
	singleArg    any
	hasSingleArg bool
	reject       bool
	rejectActive bool
	valueMethod  string
	valueKind    valueReceiverKind
}

// The first bound operand supplies the VM for entry and ownership checks.
func (v Value) checkOperand(host *VM) (*VM, error) {
	if host != nil {
		host.acceptVMValue(v)
		return host, nil
	}
	host = v.owner()
	host.checkReentry()
	if host != nil && host.e.Unusable() {
		host.e.CheckUsable()
		if err := host.resume(); err != nil {
			return nil, err
		}
	}
	return host, nil
}

// enterContext is the single Go->VM entry gate for context-taking operations.
// Callers validate receiver initialization (checkInit) before building spec.
// Top-level Value and *ScriptError ownership checks run here before entering vm.run;
// nested values inside []any or map[string]any and wrapped *ScriptError chains are
// validated during interrupt-polled conversion inside the boundary.
func enterContext(ctx context.Context, spec entrySpec, fn func(vm *VM, cx *engine.ExecutionContext) (value.Value, error)) (Value, error) {
	vm := spec.vm
	if vm != nil {
		vm.initIfNeeded()
		if vm.e.Unusable() {
			if err := vm.resume(); err != nil {
				return Value{}, err
			}
		}
		if spec.hasSingleArg {
			if v, ok := spec.singleArg.(Value); ok {
				vm.acceptValue(spec.cx, v)
			}
			if spec.reject {
				checkRejection(spec.singleArg)
				if se, ok := spec.singleArg.(*ScriptError); ok && se != nil {
					vm.acceptValue(spec.cx, se.Value)
				}
			}
		}
	} else {
		var err error
		vm, err = spec.receiver.checkOperand(nil)
		if err != nil {
			return Value{}, err
		}
		vm, err = spec.direct.checkOperand(vm)
		if err != nil {
			return Value{}, err
		}
		if spec.hasSingleArg {
			if val, ok := spec.singleArg.(Value); ok {
				vm, err = val.checkOperand(vm)
				if err != nil {
					return Value{}, err
				}
			}
		}
	}
	//ekuma:bounded-loop checks direct Go operands before entering the execution boundary
	for _, arg := range spec.args {
		if val, ok := arg.(Value); ok {
			var err error
			vm, err = val.checkOperand(vm)
			if err != nil {
				return Value{}, err
			}
		}
	}
	if spec.valueMethod != "" {
		if spec.valueKind == valueReceiverInstanceOf {
			if spec.direct.owner() == nil || spec.direct.value.IsSymbol() {
				return Value{}, &ValueError{
					Method: spec.valueMethod,
					Type:   spec.direct.Type(),
				}
			}
		} else if spec.receiver.owner() == nil || spec.receiver.value.IsSymbol() || (spec.valueKind == valueReceiverFunction && spec.receiver.Type() != TypeFunction) {
			return Value{}, &ValueError{
				Method: spec.valueMethod,
				Type:   spec.receiver.Type(),
			}
		}
	}
	if spec.rejectActive {
		if err := vm.resume(); err != nil {
			return Value{}, err
		}
		if vm.e.Running() {
			return Value{}, ErrRunning
		}
	}
	cx := spec.cx
	if cx == nil {
		switch {
		case spec.valueKind == valueReceiverInstanceOf:
			cx = spec.direct.resultContext(vm.hostContext())
		case spec.valueMethod != "":
			cx = spec.receiver.resultContext(vm.hostContext())
		default:
			cx = vm.hostContext()
		}
	}
	vm.checkEntryShadowRealm(cx, spec)
	return vm.run(ctx, cx, fn)
}

// withVMContext runs body inside vm's context, interruption, Goexit, and poisoning lifecycle.
// When armAsync is true, it enters poll depth and arms a deduplicated context.AfterFunc
// interrupt request for ctx.
func withVMContext[T any](
	ctx context.Context,
	vm *VM,
	cx *engine.ExecutionContext,
	armAsync bool,
	body func() (T, error),
) (res T, err error) {
	if err = vm.resume(); err != nil {
		return res, err
	}
	if ctx.Err() != nil {
		return res, vm.cancel(context.Cause(ctx))
	}
	if armAsync {
		vm.e.EnterPoll()
	}
	vm.ctxs = append(vm.ctxs, ctx)
	var stop func() bool
	var req *interruptRequest
	if armAsync {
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
	}
	var finished bool
	defer func() {
		if armAsync {
			vm.e.LeavePoll()
		}
		n := len(vm.ctxs) - 1
		vm.ctxs[n] = nil
		vm.ctxs = vm.ctxs[:n]
		if stop != nil && !stop() {
			vm.interrupts.release(vm.e, req)
		}
		if r := recover(); r != nil {
			var zero T
			res, err = zero, publicErrorIn(vm, cx, vm.e.RecoverInterrupt(r))
			return
		}
		if !finished {
			// runtime.Goexit unwound body before it reached the engine boundary.
			vm.e.Discard()
			return
		}
		if err != nil {
			err = vm.operationError(cx, err)
		}
	}()
	res, err = body()
	finished = true
	if !isFatalEngineError(err) {
		vm.e.CheckInterruption()
		vm.checkInterrupt()
	}
	return res, err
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

func (vm *VM) checkEntryShadowRealm(cx *engine.ExecutionContext, spec entrySpec) {
	if cx == nil {
		return
	}
	vm.acceptValue(cx, spec.receiver)
	vm.acceptValue(cx, spec.direct)
	if spec.hasSingleArg {
		if v, ok := spec.singleArg.(Value); ok {
			vm.acceptValue(cx, v)
		}
		if spec.reject {
			if se, ok := spec.singleArg.(*ScriptError); ok && se != nil {
				vm.acceptValue(cx, se.Value)
			}
		}
	}
	//ekuma:bounded-loop checks direct Go operands before entering the execution boundary
	for _, arg := range spec.args {
		if v, ok := arg.(Value); ok {
			vm.acceptValue(cx, v)
		}
	}
}

func isNilError(err error) bool {
	if err == nil {
		return true
	}
	v := reflect.ValueOf(err)
	switch v.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return v.IsNil()
	}
	return false
}

// pendingErrors holds only the remaining siblings at each branch, even for wide joins.
type pendingErrors [][]error

func (p *pendingErrors) push(poller poll.Poller, children []error) {
	if len(*p) == cap(*p) {
		poll.BeforeAllocFor[[]error](poller, max(1, cap(*p)*2))
	}
	*p = append(*p, children)
}

func (p *pendingErrors) next() error {
	i := len(*p) - 1
	siblings := (*p)[i]
	if len(siblings) == 1 {
		*p = (*p)[:i]
	} else {
		(*p)[i] = siblings[1:]
	}
	return siblings[0]
}

// errors.Join calls Error on each child, including typed nils. Other wrappers
// own their formatting, even when they also implement Unwrap() []error.
var joinedErrorType = reflect.TypeOf(errors.Join(ErrRunning))

func clipUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	i := limit
	for k := 0; k < 3 && i > 0 && !utf8.RuneStart(s[i]); k++ {
		i--
	}
	return s[:i]
}

func writeClippedErrorMessage(p poll.Poller, pacer *poll.Pacer, b *poll.StringBuilder, s string, limit int) bool {
	room := limit - b.Len()
	if room <= 0 {
		return true
	}
	clipped := false
	if len(s) > room {
		s = clipUTF8(s, room)
		clipped = true
	}
	for len(s) > 0 {
		chunk := min(len(s), poll.Interval)
		pacer.Steps(p, chunk)
		b.WriteString(p, s[:chunk])
		s = s[chunk:]
	}
	return clipped || b.Len() >= limit
}

type hostErrorOp uint8

const (
	hostErrorMessageOp hostErrorOp = iota
	hostErrorAsScriptOp
	hostErrorAsSyntaxOp
	hostErrorUnwrapOp
	hostErrorUnwrapMultiOp
)

type hostErrorResult struct {
	message   string
	script    *ScriptError
	syntax    *SyntaxError
	matched   bool
	unwrapped error
	children  []error
}

// callHostError invokes a host error interface method through callHost so interruption
// checks apply uniformly across error inspection and formatting.
func (vm *VM) callHostError(err error, op hostErrorOp) hostErrorResult {
	var res hostErrorResult
	vm.callHost(func(context.Context) {
		switch op {
		case hostErrorMessageOp:
			res.message = err.Error()
		case hostErrorAsScriptOp:
			if a, ok := err.(interface{ As(any) bool }); ok {
				res.matched = a.As(&res.script)
			}
		case hostErrorAsSyntaxOp:
			if a, ok := err.(interface{ As(any) bool }); ok {
				res.matched = a.As(&res.syntax)
			}
		case hostErrorUnwrapOp:
			if u, ok := err.(interface{ Unwrap() error }); ok {
				res.unwrapped = u.Unwrap()
			}
		case hostErrorUnwrapMultiOp:
			if u, ok := err.(interface{ Unwrap() []error }); ok {
				res.children = u.Unwrap()
			}
		}
	})
	return res
}

func (vm *VM) hostErrorMessage(p poll.Poller, err error) wtf8.BackedString {
	return vm.hostErrorMessageWithLimit(p, err, limits.MaxStringLength)
}

func (vm *VM) hostErrorMessageWithLimit(p poll.Poller, err error, limit int) wtf8.BackedString {
	var pacer poll.Pacer
	var pending pendingErrors
	var b poll.StringBuilder
	for {
		pacer.Step(p)
		var message string
		if !isNilError(err) && reflect.TypeOf(err) == joinedErrorType {
			if children := vm.callHostError(err, hostErrorUnwrapMultiOp).children; len(children) > 0 {
				pending.push(p, children)
				err = pending.next()
				continue
			}
		} else if isNilError(err) {
			message = "<nil>"
		} else {
			message = vm.callHostError(err, hostErrorMessageOp).message
		}
		if b.Len() == 0 && (len(pending) == 0 || len(message) >= limit) {
			pacer.Flush(p)
			clipped := clipUTF8(message, limit)
			if len(clipped) > 0 && len(clipped) <= limits.MinDetachBackingBytes {
				return wtf8.OwnedBackedString(wtf8.Clone(p, clipped))
			}
			return wtf8.NewBackedString(p, clipped, len(message))
		}
		if len(pending) == 0 {
			writeClippedErrorMessage(p, &pacer, &b, message, limit)
			pacer.Flush(p)
			return wtf8.FromStringBuilder(p, &b)
		}
		if writeClippedErrorMessage(p, &pacer, &b, message, limit) {
			pacer.Flush(p)
			return wtf8.FromStringBuilder(p, &b)
		}
		b.AppendByte(p, '\n')
		if b.Len() >= limit {
			pacer.Flush(p)
			return wtf8.FromStringBuilder(p, &b)
		}
		err = pending.next()
	}
}

// inspectHostError walks err once in errors.AsType order, returning the first non-nil
// *ScriptError (highest priority), or else (when wantSyntax is true) the first non-nil
// *SyntaxError, or else the formatted host error message.
func (vm *VM) inspectHostError(p poll.Poller, err error, wantSyntax bool) (*ScriptError, *SyntaxError, wtf8.BackedString) {
	var pacer poll.Pacer
	var pending pendingErrors
	var sy *SyntaxError
	cur := err
	for cur != nil || len(pending) > 0 {
		pacer.Step(p)
		if cur == nil {
			cur = pending.next()
		}
		if match, ok := cur.(*ScriptError); ok && match != nil {
			pacer.Flush(p)
			return match, nil, wtf8.BackedString{}
		}
		if wantSyntax && sy == nil {
			if match, ok := cur.(*SyntaxError); ok && match != nil {
				sy = match
			}
		}
		if isNilError(cur) {
			cur = nil
			continue
		}
		if _, ok := cur.(interface{ As(any) bool }); ok {
			res := vm.callHostError(cur, hostErrorAsScriptOp)
			if res.matched && res.script != nil {
				pacer.Flush(p)
				return res.script, nil, wtf8.BackedString{}
			}
			if wantSyntax && sy == nil {
				res = vm.callHostError(cur, hostErrorAsSyntaxOp)
				if res.matched && res.syntax != nil {
					sy = res.syntax
				}
			}
		}
		switch cur.(type) {
		case interface{ Unwrap() error }:
			cur = vm.callHostError(cur, hostErrorUnwrapOp).unwrapped
		case interface{ Unwrap() []error }:
			children := vm.callHostError(cur, hostErrorUnwrapMultiOp).children
			if len(children) > 0 {
				pending.push(p, children)
			}
			cur = nil
		default:
			cur = nil
		}
	}
	pacer.Flush(p)
	if wantSyntax && sy != nil {
		return nil, sy, wtf8.BackedString{}
	}
	return nil, nil, vm.hostErrorMessage(p, err)
}

func (vm *VM) acceptHostResult(cx *engine.ExecutionContext, res any, err error) value.Value {
	if err != nil {
		se, _, msg := vm.inspectHostError(cx, err, false)
		cx.Throw(vm.thrownValue(cx, se, err, msg))
	}
	return vm.valueOfWith(cx, res, engine.ThrowOnOverflow)
}

func (vm *VM) acceptLoadedModule(cx *engine.ExecutionContext, m *Module, err error) (*engine.Module, error) {
	if err != nil {
		se, sy, msg := vm.inspectHostError(cx, err, true)
		if se == nil && sy != nil {
			return nil, &engine.SyntaxError{
				File:    sy.File,
				Line:    sy.Line,
				Column:  sy.Column,
				Message: sy.Message,
			}
		}
		var v value.Value
		if se != nil {
			v = vm.acceptVMValue(se.Value)
		} else {
			v = cx.NewGoError(err, msg)
		}
		return nil, &value.Error{
			Value: v,
		}
	}
	if m == nil {
		return nil, nil
	}
	if m.vm == nil || m.m == nil {
		panic("ekuma: module loader returned an uninitialized Module")
	}
	if m.vm != vm {
		m.vm.e.CheckUsable()
		panic("ekuma: module loader returned a Module of another VM")
	}
	return m.m, nil
}

func (vm *VM) acceptImportMeta(cx *engine.ExecutionContext, props map[string]any) ([]value.PropKey, []value.Value) {
	var state valueOfState
	keys, vals := mapPropertiesMode(vm, cx, cx, props, &state)
	state.pacer.Flush(cx)
	return keys, vals
}
