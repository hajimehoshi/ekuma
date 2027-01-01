// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"fmt"
	"math/big"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/runtime/quiet"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// NewExecutionContextWithBigIntResultLimit limits checked BigInt results to maxBits bits.
func NewExecutionContextWithBigIntResultLimit(maxBits int64) *ExecutionContext {
	cx, _ := NewExecutionContext(nil)
	heap.SpaceSetMaxBigIntResultBits(cx.space, maxBits)
	return cx
}

// InternedCount returns the number of entries in the table of interned strings of cx.
func InternedCount(cx *ExecutionContext) int {
	return heap.SpaceInternedStringCount(cx.space)
}

// ObjectTransitionCount returns the number of transitions from the empty shape of the objects
// whose prototype is %Object.prototype%.
func ObjectTransitionCount(cx *ExecutionContext) int {
	return heap.RealmObjectShape(&cx.realm.realmPart).TransitionCount()
}

// ElementStorage returns the number of values that the storage of the elements of the object
// v has room for, including those that removing its first elements left unused.
func ElementStorage(v heap.Value) int {
	return heap.ObjectElemsStorage(heap.ValueRawObject(v))
}

// StackSize returns the number of slots of the stack of cx.
func StackSize(cx *ExecutionContext) int {
	return len(cx.stack)
}

// EnsureStackForTest grows the VM value stack of cx to hold at least n slots plus headroom.
func EnsureStackForTest(cx *ExecutionContext, n int) {
	cx.ensureStack(n)
}

// JobStorage returns the number of jobs that the storage of the job queue of cx has room for.
func JobStorage(cx *ExecutionContext) int {
	return cx.jobs.jobs.BackingCap()
}

// TraceShortcut records the distance to the next dispatched instruction of f after each
// execution of its single op site. bypass forces that site to take its generic path.
func TraceShortcut(t *testing.T, f heap.Value, op bytecode.Opcode, bypass bool, distances *[]int) {
	t.Helper()
	fp := heap.ObjectFn(heap.ValueRawObject(f)).Code()
	code := fp.Code()
	site := -1
	for pc, i := range code {
		if i.Op == op {
			if site >= 0 {
				t.Fatalf("multiple %v sites in %s", op, fp.Name())
			}
			site = pc
		}
	}
	if site < 0 {
		t.Fatalf("no %v site in %s", op, fp.Name())
	}

	switch op {
	case bytecode.OpCopyPropToGlobal:
		if code[site+1].Op != bytecode.OpGetProp {
			t.Fatal("expected the source property read after OpCopyPropToGlobal")
		}
	case bytecode.OpGetPropChain:
		if code[site+1].Op != bytecode.OpGetProp {
			t.Fatal("expected a second named read after OpGetPropChain")
		}
	case bytecode.OpGetMethod:
		call := code[site+1]
		if call.Op != bytecode.OpCall || call.B != code[site].A {
			t.Fatal("expected a call of the loaded method after OpGetMethod")
		}
	case bytecode.OpMulAdd:
		if code[site+1].Op != bytecode.OpExtra {
			t.Fatal("expected OpExtra after OpMulAdd")
		}
		if bypass {
			SetBypassAllFastPaths(executionContextOf(fp.Realm()), true)
		}
	case bytecode.OpIncGetIndex, bytecode.OpPostIncGetIndex:
		if bypass {
			SetBypassAllFastPaths(executionContextOf(fp.Realm()), true)
		}
	case bytecode.OpIterNextPair:
		if code[site+1].Op != bytecode.OpExtra || code[site+2].Op != bytecode.OpIterNext {
			t.Fatal("expected the extra word and ordinary iterator step after OpIterNextPair")
		}
		if bypass {
			// Give this VM its own copy and keep the offsets of handlers and jumps.
			code = slices.Clone(code)
			jump := bytecode.Instr{
				Op: bytecode.OpJump,
				A:  int32(site + 2),
			}
			code[site], code[site+1] = jump, jump
			fp.SetCode(code)
		}
	default:
		t.Fatalf("unsupported shortcut %v", op)
	}

	var stepping bool
	executionContextOf(fp.Realm()).checks.observeSteps(func(current *heap.FuncProto, pc int) {
		if current != fp {
			return
		}
		if stepping {
			*distances = append(*distances, pc-site)
		}
		stepping = pc == site
		if stepping && bypass && op == bytecode.OpCopyPropToGlobal {
			store := code[code[site].C-1]
			fp.Globals()[store.C] = heap.GlobalCache{}
		}
		if stepping && bypass && (op == bytecode.OpGetPropChain || op == bytecode.OpGetMethod) {
			// A cold lookup dispatches the following read or call separately.
			fp.Caches()[code[site].C] = heap.PropCache{}
		}
	})
}

// ValidateExec reports whether the interpreter checks the code that it runs.
const ValidateExec = validateExec

// TraceQuietMultiplications counts annotated multiplies of f dispatched by execQuiet.
func TraceQuietMultiplications(f heap.Value, count *int) {
	fp := heap.ObjectFn(heap.ValueRawObject(f)).Code()
	executionContextOf(fp.Realm()).checks.observeSteps(func(current *heap.FuncProto, pc int) {
		if current != fp || (fp.Code()[pc].Op != bytecode.OpMulAdd && fp.Code()[pc].Op != bytecode.OpMulAddAcc) {
			return
		}
		var callers [8]uintptr
		frames := runtime.CallersFrames(callers[:runtime.Callers(1, callers[:])])
		for {
			frame, more := frames.Next()
			if strings.HasSuffix(frame.Function, ".(*agent).execQuiet") {
				*count += 1
				return
			}
			if !more {
				return
			}
		}
	})
}

// TierStepCounts records how many instructions each interpreter loop dispatched.
type TierStepCounts struct {
	Fast  int
	Quiet int
	Slow  int
}

// TraceTierSteps counts instructions of f dispatched by execFast, execQuiet, and exec.
func TraceTierSteps(f heap.Value, counts *TierStepCounts) {
	fp := heap.ObjectFn(heap.ValueRawObject(f)).Code()
	executionContextOf(fp.Realm()).checks.observeSteps(func(current *heap.FuncProto, pc int) {
		if current != fp {
			return
		}
		var callers [8]uintptr
		frames := runtime.CallersFrames(callers[:runtime.Callers(1, callers[:])])
		for {
			frame, more := frames.Next()
			switch {
			case strings.HasSuffix(frame.Function, ".(*agent).execFast"):
				counts.Fast++
				return
			case strings.HasSuffix(frame.Function, ".(*agent).execQuiet"):
				counts.Quiet++
				return
			case strings.HasSuffix(frame.Function, ".(*agent).exec"):
				counts.Slow++
				return
			}
			if !more {
				return
			}
		}
	})
}

// Registers is the registers of a running frame, loaded when it was created or last reloaded.
type Registers struct {
	ag   *agent
	fp   *heap.FuncProto
	regs []heap.Value
}

// NewRegisters starts a frame of f and loads its registers.
func NewRegisters(f *bytecode.Func) *Registers {
	fp := heap.NewFuncProto(nil, f, nil)
	ag := &agent{
		active:        &ExecutionContext{},
		maxStackSlots: limits.DefaultMaxStackSlots,
	}
	ag.frames.push().fp = fp
	ag.ensureStack(fp.Nregs() + 1)
	return &Registers{
		ag:   ag,
		fp:   fp,
		regs: ag.stack[:fp.Nregs()+1],
	}
}

// Step checks the instruction at pc as the interpreter loop does before running it.
func (r *Registers) Step(pc int) {
	r.ag.checkStep(r.fp, pc, r.regs)
}

// EnsureStack makes room on the stack as a call does, without reloading the registers.
func (r *Registers) EnsureStack() {
	r.ag.ensureStack(r.fp.Nregs() + 1)
}

// Reload loads the registers as the interpreter loop does after a call.
func (r *Registers) Reload() {
	r.regs = r.ag.reload(r.regs, 0, r.fp)
}

// Set stores v in the register i of the registers loaded last.
func (r *Registers) Set(i int, v heap.Value) {
	r.regs[i] = v
}

// Get returns the register i of the registers loaded last.
func (r *Registers) Get(i int) heap.Value {
	return r.regs[i]
}

// CheckDispatchSequence checks successive instruction offsets in a frame of f.
func CheckDispatchSequence(f *bytecode.Func, pcs ...int) {
	fp := heap.NewFuncProto(nil, f, nil)
	ag := &agent{
		active:        &ExecutionContext{},
		stack:         make([]heap.Value, fp.Nregs()+1),
		maxStackSlots: limits.DefaultMaxStackSlots,
	}
	ag.frames.push().fp = fp
	for _, pc := range pcs {
		ag.checkStep(fp, pc, ag.stack)
	}
}

// SetBypassAllFastPaths disables interpreter quiet kernels and direct quiet fast paths on cx for differential tests.
func SetBypassAllFastPaths(cx *ExecutionContext, bypass bool) {
	cx.disableQuietKernels = bypass
}

// UnfuseFunc clones f and its nested Protos into an unoptimized reference form that still passes
// [bytecode.Func.Validate]: it clears fusion, discard, and accumulate flags, demotes optional
// fused opcodes to their base forms, and restores full register clear.
func UnfuseFunc(f *bytecode.Func) *bytecode.Func {
	cp := *f
	cp.Shortcuts = nil
	cp.Code = slices.Clone(f.Code)
	cp.Consts = slices.Clone(f.Consts)
	cp.Keys = slices.Clone(f.Keys)
	cp.ClearFrom = cp.NumParams
	cp.NumClear = cp.NumRegs
	for i := 0; i < len(cp.Code); i++ {
		in := &cp.Code[i]
		in.Flags &^= bytecode.FlagFuseNext | bytecode.FlagFuseCompound | bytecode.FlagUnrollIncGetIndex |
			bytecode.FlagAccumulate | bytecode.FlagUnusedResult | bytecode.FlagSameProp
		if base, ok := in.Op.UnfuseTo(); ok {
			in.Op = base
			continue
		}
		switch in.Op {
		case bytecode.OpCopyPropToGlobal:
			store := cp.Code[in.C-1]
			in.Op = bytecode.OpResolveGlobal
			in.B = store.B
			in.C = int32(cp.NumGlobalCaches)
			cp.NumGlobalCaches++
		case bytecode.OpIterNextPair:
			target := int32(i + 2)
			cp.Code[i] = bytecode.Instr{
				Op: bytecode.OpJump,
				A:  target,
			}
			cp.Code[i+1] = bytecode.Instr{
				Op: bytecode.OpJump,
				A:  target,
			}
			i++
		}
	}
	if len(f.Protos) > 0 {
		cp.Protos = make([]*bytecode.Func, len(f.Protos))
		for i, p := range f.Protos {
			cp.Protos[i] = UnfuseFunc(p)
		}
	}
	return &cp
}

// DisableScriptShortcuts prepares every FuncProto in s and clears its frameless call/new shortcuts
// (LeafKind, ReturnedProperty, SimpleCtor, ForwardCtor, SimpleNewWrapper).
func DisableScriptShortcuts(s *Script) {
	s.code.ClearShortcuts()
}

// BindUnfusedScript clones u's bytecode into its unfused reference form, validates it, binds it to
// cx, and disables all FuncProto frameless shortcuts.
func BindUnfusedScript(cx *ExecutionContext, u *UnboundScript) (*Script, error) {
	unfused := UnfuseFunc(u.code)
	if err := unfused.Validate(); err != nil {
		return nil, err
	}
	s := &Script{
		code: cx.linkShared(unfused, &scriptOrModule{
			file:  u.file,
			realm: cx.realm,
		}),
	}
	DisableScriptShortcuts(s)
	return s, nil
}

// BindScriptFunc binds a caller-constructed bytecode function to cx as a Script without
// running compiler optimization or validation, for negative runtime validation tests.
func BindScriptFunc(cx *ExecutionContext, f *bytecode.Func) *Script {
	return &Script{
		code: cx.linkShared(f, &scriptOrModule{
			file:  f.File,
			realm: cx.realm,
		}),
	}
}

// ParseUnoptimizedScript compiles src with compiler optimizations disabled, validates it,
// and binds it to cx with all FuncProto frameless shortcuts disabled.
func ParseUnoptimizedScript(cx *ExecutionContext, file string, src wtf8.String) (*Script, error) {
	prog, err := parser.ParseScript(src, parser.Options{})
	if err != nil {
		return nil, err
	}
	bc, err := compiler.CompileScriptUnoptimized(nil, prog, file)
	if err != nil {
		return nil, err
	}
	if err := bc.Validate(); err != nil {
		return nil, err
	}
	s := &Script{
		code: cx.linkShared(bc, &scriptOrModule{
			file:  file,
			realm: cx.realm,
		}),
	}
	DisableScriptShortcuts(s)
	return s, nil
}

// ParseUnfusedScript compiles src, rewrites the compiled bytecode into its unfused reference form,
// validates it, binds it to cx, and disables all FuncProto frameless shortcuts.
func ParseUnfusedScript(cx *ExecutionContext, file string, src wtf8.String) (*Script, error) {
	bc, err := compileScriptCode(nil, cx.unicodeVersion, file, src)
	if err != nil {
		return nil, err
	}
	unfused := UnfuseFunc(bc)
	if err := unfused.Validate(); err != nil {
		return nil, err
	}
	s := &Script{
		code: cx.linkShared(unfused, &scriptOrModule{
			file:  file,
			realm: cx.realm,
		}),
	}
	DisableScriptShortcuts(s)
	return s, nil
}

// CorruptCaches makes every filled cache of the function f answer wrongly for the receivers that
// it already answers for.
func CorruptCaches(f heap.Value) {
	fp := heap.ObjectFn(heap.ValueRawObject(f)).Code()
	fp.CorruptCaches(heap.ValueRawObject(f))
}

// BuiltinHolders returns the objects that have got a private shape since the creation of the
// built-in objects of cx started. It is empty once their creation has ended.
func BuiltinHolders(cx *ExecutionContext) []*heap.Object {
	return heap.SpaceBuiltinHolders(cx.space)
}

// InitAllBuiltins initializes all lazy built-in families of cx.
func InitAllBuiltins(cx *ExecutionContext) {
	for f := heap.BuiltinFamily(1); f < heap.FamilyCount; f++ {
		cx.initBuiltinFamily(f)
	}
}

// RunningFunction returns the innermost running function written in JavaScript, or undefined.
func RunningFunction(cx *ExecutionContext) heap.Value {
	if cx.frames.len() > 0 {
		return heap.RawObjectValue(cx.frames.top().cl)
	}
	return heap.Undefined
}

// Shortcut is a native function of a realm that has forms that its callers use instead of calling it.
type Shortcut struct {
	// Name is the name of the function, qualified with that of the object that holds it.
	Name string

	Func      heap.Value
	Contract  ShortcutContract
	Frameless bool

	// Forms are the names of the forms.
	Forms []string
}

// Shortcuts returns the native functions with forms that holders, the global object and the
// intrinsics of cx lead to. It calls observe for what happens to them from then on: "start" when
// a form or, as the form "native", the function starts, and "taken" or "declined" when a form ends.
func Shortcuts(t *testing.T, cx *ExecutionContext, holders []*heap.Object, observe func(s *Shortcut, form, event string)) ([]*Shortcut, func()) {
	return shortcutsMatching(t, cx, holders, "", observe)
}

// ShortcutFor returns the single shortcut named name in holders and wraps only it with observe.
func ShortcutFor(t *testing.T, cx *ExecutionContext, holders []*heap.Object, name string, observe func(s *Shortcut, form, event string)) (*Shortcut, func()) {
	list, cleanup := shortcutsMatching(t, cx, holders, name, observe)
	if len(list) != 1 {
		cleanup()
		t.Fatalf("shortcut %q: found %d matches, want 1", name, len(list))
	}
	return list[0], cleanup
}

func shortcutsMatching(t *testing.T, cx *ExecutionContext, holders []*heap.Object, only string, observe func(s *Shortcut, form, event string)) ([]*Shortcut, func()) {
	t.Helper()
	var objects []*heap.Object
	names := map[*heap.Object]string{}
	visit := func(o *heap.Object, name string) {
		if o == nil || heap.ObjectClass(o) == heap.ClassProxy {
			return
		}
		if old, ok := names[o]; !ok {
			names[o] = name
			objects = append(objects, o)
		} else if old == "" {
			names[o] = name
		}
	}
	for _, o := range holders {
		visit(o, "")
	}
	visit(heap.RealmGlobal(&cx.realm.realmPart), "")
	for _, o := range heap.RealmAllIntrinsics(&cx.realm.realmPart) {
		visit(o, "")
	}
	// The slice grows while it is visited.
	for i := 0; i < len(objects); i++ {
		o := objects[i]
		visit(cx.ProtoOf(o), "")
		for _, k := range cx.OwnKeys(o) {
			if d, ok := cx.GetOwnProperty(o, k); ok {
				name := holderName(cx, o) + string(cx.KeyString(k))
				visit(d.Value().Object(), name)
				visit(d.Getter(), name)
				visit(d.Setter(), name)
			}
		}
	}
	count := nativeFastCount
	var cleaned bool
	cleanup := func() {
		if cleaned {
			return
		}
		cleaned = true
		clear(nativeTable.fasts[count+1:])
		nativeFastCount = count
	}
	t.Cleanup(cleanup)
	var shortcuts []*Shortcut
	for _, o := range objects {
		if heap.ObjectFn(o) == nil || heap.ObjectFn(o).Info() == nil || nativeFastOf(heap.ObjectFn(o).Info().Native()) == nil && heap.ObjectFn(o).Info().Extremum() == extremumNone {
			continue
		}
		s := &Shortcut{
			Name:      names[o],
			Func:      heap.RawObjectValue(o),
			Frameless: heap.ObjectFn(o).Frameless(),
		}
		if s.Name == "" {
			s.Name = string(heap.ObjectFn(o).NativeName())
		}
		if only != "" && s.Name != only {
			continue
		}
		s.wrap(t, observe)
		if o == heap.RealmIntrinsic(&cx.realm.realmPart, heap.IntrinsicArrayPrototypePush) || o == heap.RealmIntrinsic(&cx.realm.realmPart, heap.IntrinsicArrayPrototypePop) {
			// The interpreter runs calls of the function itself.
			s.Forms = append(s.Forms, "intrinsic")
		}
		shortcuts = append(shortcuts, s)
	}
	return shortcuts, cleanup
}

// holderName returns the prefix for the names of the properties of the built-in object o.
func holderName(cx *ExecutionContext, o *heap.Object) string {
	if heap.ObjectFn(o) != nil {
		return string(heap.ObjectFn(o).NativeName()) + "."
	}
	if v, ok := heap.DiagnosticDataProperty(o, cx.Key(heap.KeyConstructor)); ok && heap.ObjectFn(heap.ValueRawObject(v)) != nil {
		if d, ok := cx.GetOwnProperty(heap.ValueRawObject(v), heap.NamedKey(cx.Key(heap.KeyPrototype))); ok && heap.ValueRawObject(d.Value()) == o {
			return string(heap.ObjectFn(heap.ValueRawObject(v)).NativeName()) + ".prototype."
		}
	}
	if v, ok := heap.DiagnosticDataProperty(o, cx.WellKnownSymbol(heap.SymbolToStringTag)); ok && v.IsString() {
		return string(v.String()) + "."
	}
	return ""
}

// wrap fills in the forms of s and makes them call observe.
func (s *Shortcut) wrap(t *testing.T, observe func(s *Shortcut, form, event string)) {
	t.Helper()
	fn := heap.ObjectFn(heap.ValueRawObject(s.Func))
	ObserveNative(s.Func, func() {
		observe(s, "native", "start")
	})
	if fn.Info().Extremum() != extremumNone {
		s.Forms = append(s.Forms, "extremum")
	}
	fast := nativeFastOf(fn.Info().Native())
	if fast == nil {
		return
	}
	s.Contract = fast.contract
	ended := func(form string, taken bool) {
		if taken {
			observe(s, form, "taken")
		} else {
			observe(s, form, "declined")
		}
	}
	wrapped := *fast
	for field, value := range reflect.ValueOf(*fast).Fields() {
		if value.Kind() != reflect.Func || value.IsNil() {
			continue
		}
		form := field.Name
		s.Forms = append(s.Forms, form)
		switch form {
		case "step":
			wrapped.step = func(cx *ExecutionContext, this heap.Value) (heap.Value, iteratorStepStatus) {
				observe(s, form, "start")
				v, st := fast.step(cx, this)
				ended(form, st != iteratorStepDeclined)
				return v, st
			}
		case "framedStep":
			wrapped.framedStep = func(cx *ExecutionContext, this heap.Value) (heap.Value, iteratorStepStatus) {
				observe(s, form, "start")
				v, st := fast.framedStep(cx, this)
				ended(form, true)
				return v, st
			}
		case "arrayIndex":
			wrapped.arrayIndex = func(cx *ExecutionContext, o *heap.Object, i uint32) heap.Value {
				observe(s, form, "start")
				v := fast.arrayIndex(cx, o, i)
				ended(form, true)
				return v
			}
		case "pairStep":
			wrapped.pairStep = func(state any) (heap.Value, heap.Value, quiet.PairStep) {
				observe(s, form, "start")
				a, b, st := fast.pairStep(state)
				ended(form, st != quiet.PairDeclined)
				return a, b, st
			}
		case "number1":
			wrapped.number1 = func(x float64) float64 {
				observe(s, form, "start")
				defer ended(form, true)
				return fast.number1(x)
			}
		case "number2":
			wrapped.number2 = func(x, y float64) float64 {
				observe(s, form, "start")
				defer ended(form, true)
				return fast.number2(x, y)
			}
		case "method0":
			wrapped.method0 = func(q quiet.Context, this heap.Value) (heap.Value, bool) {
				observe(s, form, "start")
				v, ok := fast.method0(q, this)
				ended(form, ok)
				return v, ok
			}
		case "method1":
			wrapped.method1 = func(q quiet.Context, this, x heap.Value) (heap.Value, bool) {
				observe(s, form, "start")
				v, ok := fast.method1(q, this, x)
				ended(form, ok)
				return v, ok
			}
		case "method2":
			wrapped.method2 = func(q quiet.Context, this, x, y heap.Value) (heap.Value, bool) {
				observe(s, form, "start")
				v, ok := fast.method2(q, this, x, y)
				ended(form, ok)
				return v, ok
			}
		default:
			t.Fatalf("%s has a form %s that the test does not know", s.Name, form)
		}
	}
	fn.SetNative(heap.NewNative(fn.Info().Native().Index(), addNativeFast(&wrapped)))
}

// observers maps the functions of [ObserveNative] to functions that observe the calls of the code
// that they had, which keep nothing alive longer.
var observers = heap.NewWeakTable()

var nativeObserved = RegisterNative(func(cx *ExecutionContext, this heap.Value, args []heap.Value) heap.Value {
	return observer(cx.activeNative())(cx, this, args)
})

func observer(f *heap.Object) NativeFunc {
	v, _ := observers.Get(heap.RawObjectValue(f))
	return heap.ObjectExtState(heap.ValueRawObject(v)).(NativeFunc)
}

// ObserveNative makes the native function f call observe whenever it starts.
func ObserveNative(f heap.Value, observe func()) {
	fn := heap.ObjectFn(heap.ValueRawObject(f))
	info := fn.Info()
	code := nativeCodeOf(info.Native())
	if info.Native().Index() == nativeObserved.Index() {
		code = observer(heap.ValueRawObject(f))
	}
	observers.Set(f, executionContextOf(info.Realm()).NewFunction("", func(cx *ExecutionContext, this heap.Value, args []heap.Value) heap.Value {
		observe()
		return code(cx, this, args)
	}))
	fn.SetNative(heap.NewNative(nativeObserved.Index(), info.Native().FastIndex()))
}

// NewGoConstructor returns a function with the code f that can be called with new.
func NewGoConstructor(cx *ExecutionContext, name string, f NativeFunc) *heap.Object {
	o := heap.ValueRawObject(cx.NewFunction(name, f))
	heap.ObjectFn(o).SetConstructor(true)
	return o
}

// NewArrayAtMaxLength returns a new array without elements whose length is the largest array
// length.
func NewArrayAtMaxLength(cx *ExecutionContext) heap.Value {
	a := cx.NewArray(nil)
	heap.ObjectGrowLength(a, heap.MaxArrayIndex+1)
	return heap.RawObjectValue(a)
}

// ArrayLiteralStep evaluates an element of an array literal that builds the array a: the value v
// when kind is "element", a hole when kind is "hole", and a spread of v when kind is "spread". It
// returns the exception that the step throws and false, or true when it throws none.
func ArrayLiteralStep(cx *ExecutionContext, a heap.Value, kind string, v heap.Value) (heap.Value, bool) {
	ok := cx.protect(func() {
		switch kind {
		case "element":
			cx.arrayAppend(heap.ValueRawObject(a), v, heap.Undefined, nil)
		case "hole":
			cx.arrayHole(heap.ValueRawObject(a))
		case "spread":
			cx.appendIterable(heap.ValueRawObject(a), v, -1)
		default:
			panic("engine: unknown array literal step " + kind)
		}
	})
	if !ok {
		return cx.thrown, false
	}
	return heap.Undefined, true
}

// ArraysPlain reports whether new arrays of cx meet what the shortcuts for arrays require of the
// prototypes and the constructor of arrays.
func ArraysPlain(cx *ExecutionContext) bool {
	a := cx.NewArray(nil)
	return heap.RealmArrayProtoPlain(cx.realmPart) && heap.ObjectHolesAreAbsent(a) && heap.RealmArrayCtorPlain(cx.realmPart, a) &&
		heap.RealmArrayIterationPlain(cx.realmPart, a) && heap.SpacePairDestructuringPlain(cx.space, cx.realmPart)
}

// The thresholds of the gate of the memo of concatenations.
const (
	MemoWindow = memoWindow
	MemoSkip   = memoSkip
)

func countCodeCacheKind(c *agentCodeCache, r *realm, kind codeCacheKind) int {
	wr := weak.Make(r)
	n := 0
	for k := range c.hot {
		if k.kind == kind && k.realm == wr {
			n++
		}
	}
	for k := range c.cold {
		if k.kind == kind && k.realm == wr {
			n++
		}
	}
	return n
}

// EvalCacheLen returns the number of indirect-eval entries cached for cx's realm.
func EvalCacheLen(cx *ExecutionContext) int {
	return countCodeCacheKind(&cx.codeCache, cx.realm, codeCacheIndirectEval)
}

// FuncCacheLen returns the number of dynamic-function entries cached for cx's realm.
func FuncCacheLen(cx *ExecutionContext) int {
	return countCodeCacheKind(&cx.codeCache, cx.realm, codeCacheDynamicFunc)
}

// CodeCacheLen returns the total number of entries in the agent's dynamic code cache.
func CodeCacheLen(cx *ExecutionContext) int {
	return cx.codeCache.len()
}

// CodeCacheBytes returns the total tracked source bytes in the agent's dynamic code cache.
func CodeCacheBytes(cx *ExecutionContext) int {
	return cx.codeCache.bytes()
}

// CodeCacheGenCounts returns the entry counts in the hot and cold generations of cx's code cache.
func CodeCacheGenCounts(cx *ExecutionContext) (hot, cold int) {
	return len(cx.codeCache.hot), len(cx.codeCache.cold)
}

// RegExpCacheLen returns the number of entries in the agent's compiled RegExp cache.
func RegExpCacheLen(cx *ExecutionContext) int {
	return cx.regExps.cache.Len()
}

// RegExpCacheBytes returns the total accounted byte size in the agent's compiled RegExp cache.
func RegExpCacheBytes(cx *ExecutionContext) int {
	return cx.regExps.cache.Bytes()
}

// MaxRegExpCacheBytes is the maximum byte budget of the compiled RegExp cache.
const MaxRegExpCacheBytes = maxRegExpCacheBytes

// PrivateOrderCap returns the capacity of the Order slice of a private-shaped object.
func PrivateOrderCap(v heap.Value) int {
	return heap.ObjectShape(heap.ValueRawObject(v)).OrderCap()
}

// SetBinaryInitializer registers the initializer for the binary built-ins of cx.
// The initializer must run without calling guest or host code.
func (cx *ExecutionContext) SetBinaryInitializer(init func(*ExecutionContext)) {
	cx.realm.initBinaryBuiltins = init
}

// ReserveBinaryGlobal reserves the position of a binary constructor on the global object.
func (cx *ExecutionContext) ReserveBinaryGlobal(name wtf8.String) {
	heap.RealmReserveGlobal(cx.realmPart, cx.Intern(name), heap.FamilyBinary)
}

func (cx *ExecutionContext) Prepend(a, b heap.Value) heap.Value {
	return cx.prependString(a, b)
}

// NewPlainObject returns a new empty object.
func (cx *ExecutionContext) NewPlainObject() heap.Value {
	return heap.RawObjectValue(cx.NewOrdinaryObject())
}

const (
	FrameRecorded   = frameRecorded
	FrameUndeclared = frameUndeclared
	PaceUndeclared  = paceUndeclared
)

// WaitForSyncSuspend waits until cx has entered suspend on a synchronous wait.
func WaitForSyncSuspend(cx *ExecutionContext) {
	for cx.mailbox.wake.Load() == nil {
		runtime.Gosched()
	}
}

// RunFinalizationCleanups runs pending finalization cleanups and dead-token removals on cx.
func RunFinalizationCleanups(cx *ExecutionContext) bool {
	return cx.runFinalizationCleanups()
}

// FinalizationRegistryStats returns internal table counts and peak sizes of r.
func FinalizationRegistryStats(r *FinalizationRegistry) (cells, tokens, tokenCleanups, peakCells, peakTokens int) {
	r.queue.mu.Lock()
	defer r.queue.mu.Unlock()
	return r.cells.Len(), r.tokens.Len(), r.cleanups.tokens.Len(), r.cells.Peak(), r.tokens.Peak()
}

// FinalizationQueueDeadCap returns the backing capacity of cx's dead-cell queue.
func FinalizationQueueDeadCap(cx *ExecutionContext) int {
	if cx.finalization == nil {
		return 0
	}
	cx.finalization.mu.Lock()
	defer cx.finalization.mu.Unlock()
	return cx.finalization.dead.BackingCap()
}

// FinalizationQueueActiveRegistries returns the number of active registries tracked on cx's queue.
func FinalizationQueueActiveRegistries(cx *ExecutionContext) int {
	if cx.finalization == nil {
		return 0
	}
	cx.finalization.mu.Lock()
	defer cx.finalization.mu.Unlock()
	return cx.finalization.registries.Len()
}

// DiscardAgent discards cx's agent.
func DiscardAgent(cx *ExecutionContext) {
	cx.Discard()
}

// DrainFinalizationBurst returns the remaining capacity after draining n dead cells.
func DrainFinalizationBurst(n int) int {
	q := &finalizationQueue{}
	for range n {
		q.push(weak.Pointer[heap.Object]{})
	}
	for {
		if _, ok := q.pop(); !ok {
			return q.dead.BackingCap()
		}
	}
}

// PromisePending re-exports promisePending for external engine tests.
const PromisePending = promisePending

// SetModuleLoaderForTest installs a synchronous module loader on cx's agent.
func SetModuleLoaderForTest(cx *ExecutionContext, f func(cx *ExecutionContext, referrer *Module, file string, referrerContext *ExecutionContext, req ModuleRequest) (*Module, error)) {
	cx.SetHostLoadImportedModule(f)
}

// CheckModuleEvaluatedInvariants checks internal post-evaluation invariants on m.
// It returns a non-empty diagnostic message if any invariant is violated.
func CheckModuleEvaluatedInvariants(m *Module) string {
	if m.status == moduleEvaluating {
		return "module remained in moduleEvaluating status"
	}
	if m.status == moduleEvaluatingAsync {
		return "module remained in moduleEvaluatingAsync status after jobs drained"
	}
	if m.status == moduleFailedSCCWaiting {
		return "module remained in moduleFailedSCCWaiting status after jobs drained"
	}
	if m.status == moduleEvaluated {
		if m.scc != nil {
			return "evaluated module retained scc state"
		}
		if m.async != nil {
			return "evaluated module retained async state"
		}
	}
	if m.status == moduleEvaluated && m.topLevelCapability != nil {
		state, _ := PromiseStateOf(heap.RawObjectValue(m.topLevelCapability.promise))
		if state == PromisePending {
			return "evaluated module has pending topLevelCapability"
		}
	}
	return ""
}

// IsModuleEvaluated reports whether m has reached moduleEvaluated status.
func IsModuleEvaluated(m *Module) bool {
	return m.status == moduleEvaluated
}

// HasActiveAsyncModules reports whether any module in mods is still actively evaluating.
func HasActiveAsyncModules(mods []*Module) bool {
	for _, m := range mods {
		if m.status == moduleEvaluating || m.status == moduleEvaluatingAsync {
			return true
		}
	}
	return false
}

// ModuleCycleRoot returns the canonical SCC root of m, or nil if m has no SCC.
func ModuleCycleRoot(m *Module) *Module {
	return m.cycleRoot
}

// WeakModuleBodyAndFn returns weak pointers to m's top-level FuncProto and function object.
func WeakModuleBodyAndFn(m *Module) (weak.Pointer[heap.FuncProto], weak.Pointer[heap.Object]) {
	return weak.Make(m.body), weak.Make(m.fn)
}

func AsyncParentCount(m *Module) int {
	if m.async == nil {
		return 0
	}
	return m.async.parents.orderLen
}

func AsyncParentSweep(cx *ExecutionContext, strong, retired, remove int) (before, after int) {
	var l asyncParentList
	var m Module
	for range strong {
		l.push(&m)
	}
	for range retired {
		l.weaken(cx, l.push(&m))
	}
	before = l.sweepAt
	for range remove {
		l.remove(l.orderTail)
	}
	runtime.KeepAlive(&m)
	return before, l.sweepAt
}

// TestAsyncParentNode wraps an asyncParentNode for black-box asyncParentList tests.
type TestAsyncParentNode struct {
	node *asyncParentNode
}

// TestAsyncParentList wraps asyncParentList for black-box weak-sweep tests.
type TestAsyncParentList struct {
	list asyncParentList
}

func (l *TestAsyncParentList) Push(m *Module) *TestAsyncParentNode {
	return &TestAsyncParentNode{
		node: l.list.push(m),
	}
}

func (l *TestAsyncParentList) Weaken(cx *ExecutionContext, n *TestAsyncParentNode) {
	l.list.weaken(cx, n.node)
}

func (l *TestAsyncParentList) RetiredLen() int {
	return l.list.retiredLen
}

func (l *TestAsyncParentList) SweepAt() int {
	return l.list.sweepAt
}

func PromiseReactionStorage(p heap.Value) (int, int, weak.Pointer[pendingReaction]) {
	r := promiseOf(heap.ValueRawObject(p)).reactions
	var backing weak.Pointer[pendingReaction]
	if len(r) > 0 {
		backing = weak.Make(&r[0])
	}
	return len(r), cap(r), backing
}

// AddReaction attaches a native fulfillment/rejection callback to promise p.
func (cx *ExecutionContext) AddReaction(p *heap.Object, fn func(*ExecutionContext, heap.Value, bool)) {
	cx.addNativeReaction(p, fn)
}

// NewPromise creates a new intrinsic promise and its capability for tests.
func (cx *ExecutionContext) NewPromise() (heap.Value, *PromiseCapability) {
	c := cx.newIntrinsicCapability()
	return heap.RawObjectValue(c.promise), c
}

// AsyncWaitersStats returns internal sizing metrics of cx's asyncWaiters.
func AsyncWaitersStats(cx *ExecutionContext) (allLen, allPeak, timedLen, timedCap int, hasAllMap bool) {
	return len(cx.asyncWaiters.all), cx.asyncWaiters.allPeak, len(cx.asyncWaiters.timed), cap(cx.asyncWaiters.timed), cx.asyncWaiters.all != nil
}

// SetMaxStackSlots sets the value-stack slot ceiling for cx's agent.
func SetMaxStackSlots(cx *ExecutionContext, n int) {
	cx.maxStackSlots = n
}

// StackState returns the current length and stackHigh watermark of cx's value stack.
func StackState(cx *ExecutionContext) (stackLen, stackHigh int) {
	return len(cx.stack), cx.stackHigh
}

// FrameCaps returns the backing capacities of cx's JS frame and native call stacks.
func FrameCaps(cx *ExecutionContext) (framesCap, nativesCap int) {
	return cx.frames.cap(), cap(cx.natives)
}

// OpenUpvalsCap returns the backing capacity of cx's open upvalues slice.
func OpenUpvalsCap(cx *ExecutionContext) int {
	return cap(cx.openUpvals)
}

// Execution tier constants for differential testing.
const (
	ExecTierDefault = execTierDefault
	ExecTierQuiet   = execTierQuiet
	ExecTierSlow    = execTierSlow
)

// SetExecTier sets the interpreter dispatch tier of cx's agent.
func SetExecTier(cx *ExecutionContext, tier uint8) {
	cx.execTier = tier
}

// CheckConcatLengthSlow calls checkConcatLengthSlow on parts.
func CheckConcatLengthSlow(cx *ExecutionContext, parts []heap.Value) {
	cx.checkConcatLengthSlow(parts)
}

// FinalizationQueueRegistriesPeak returns the high-water mark of cx's finalizationQueue.registries.
func FinalizationQueueRegistriesPeak(cx *ExecutionContext) int {
	if cx.finalization == nil {
		return 0
	}
	cx.finalization.mu.Lock()
	defer cx.finalization.mu.Unlock()
	return cx.finalization.registries.Peak()
}

// ParseScriptWithTrailingReturnUndef compiles src, appends an unreachable OpReturnUndef to the
// named nested function (re-running shortcut analysis and validation), and binds the script to cx.
func ParseScriptWithTrailingReturnUndef(cx *ExecutionContext, file string, src wtf8.String, fnName string) (*Script, error) {
	bc, err := compileScriptCode(nil, cx.unicodeVersion, file, src)
	if err != nil {
		return nil, err
	}
	var walk func(f *bytecode.Func) bool
	walk = func(f *bytecode.Func) bool {
		if string(f.Name) == fnName {
			f.Code = append(f.Code, bytecode.Instr{
				Op: bytecode.OpReturnUndef,
			})
			f.AnalyzeShortcuts(nil)
			return true
		}
		return slices.ContainsFunc(f.Protos, walk)
	}
	if !walk(bc) {
		return nil, &SyntaxError{
			File:    file,
			Message: "function not found: " + fnName,
		}
	}
	if err := bc.Validate(); err != nil {
		return nil, err
	}
	return &Script{
		code: cx.linkShared(bc, &scriptOrModule{
			file:  file,
			realm: cx.realm,
		}),
	}, nil
}

// FunctionSourceTextLimited calls functionSourceTextLimited with an explicit byte limit for testing.
func FunctionSourceTextLimited(cx *ExecutionContext, f *heap.Object, limit int) wtf8.String {
	return wtf8.String(functionSourceTextLimited(cx, f, limit).Str)
}

func RealmPartOf(cx *ExecutionContext) *heap.RealmPart { return cx.realmPart }
func SpaceOf(cx *ExecutionContext) *heap.Space         { return cx.space }
func PollerOf(cx *ExecutionContext) *heap.Poller       { return &cx.space.Poller }

func InterruptCacheSweep(cx *ExecutionContext, cause error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = cx.RecoverInterrupt(r)
		}
	}()
	_, err = cx.enterNoJobs(func() heap.Value {
		bc := &bytecode.Func{}
		wr := weak.Make(cx.realm)
		cx.codeCache.hot = make(map[codeCacheKey]codeCacheEntry, poll.Interval)
		for i := range poll.Interval {
			k := codeCacheKey{
				kind:  codeCacheDirectEval,
				site:  i,
				realm: wr,
			}
			cx.codeCache.hot[k] = codeCacheEntry{
				key: k,
				bc:  bc,
			}
		}
		cx.codeCache.epoch = ^heap.CurrentGCEpoch()
		cx.Interrupt(cause)
		return heap.Undefined
	})
	return err
}

func IndefiniteWaiterPeak(cx *ExecutionContext, block *heap.SharedDataBlock) int {
	if ws := cx.asyncWaiters.indefiniteByBlock.At(weak.Make(block)); ws != nil {
		return ws.waiters.Peak()
	}
	return 0
}

func CombinatorCount(reject heap.Value) int {
	s := heap.ObjectExtState(reject.Object()).(*promiseResolvingState)
	n := len(s.combinators.rest)
	if s.combinators.first != (weak.Pointer[PromiseCapability]{}) {
		n++
	}
	return n
}

func CombinatorStorage(reject heap.Value) (int, weak.Pointer[weak.Pointer[PromiseCapability]]) {
	s := heap.ObjectExtState(reject.Object()).(*promiseResolvingState)
	return cap(s.combinators.rest) - len(s.combinators.rest), weak.Make(&s.combinators.rest[0])
}

func DisposeStackStorage(dc *DisposeCapability) weak.Pointer[disposableResource] {
	return weak.Make(&dc.stack[0])
}

func RejectionStorage(cx *ExecutionContext) weak.Pointer[*heap.Object] {
	return weak.Make(&cx.rejections.promises[0])
}

// TestCleanupChannel exposes cleanupChannel for black-box unit tests.
type TestCleanupChannel[T any] struct {
	mb mailbox
	ch cleanupChannel[T]
}

// NewTestCleanupChannel returns a TestCleanupChannel wired to a fresh mailbox.
func NewTestCleanupChannel[T any]() *TestCleanupChannel[T] {
	tc := &TestCleanupChannel[T]{}
	tc.ch.init(&tc.mb)
	return tc
}

func (tc *TestCleanupChannel[T]) WakeChan() <-chan struct{} { return tc.mb.wakeChan() }
func (tc *TestCleanupChannel[T]) IsPending() bool           { return tc.ch.isPending() }
func (tc *TestCleanupChannel[T]) Push(v T)                  { tc.ch.push(v) }
func (tc *TestCleanupChannel[T]) Take() []T                 { return tc.ch.take() }
func (tc *TestCleanupChannel[T]) Close()                    { tc.ch.close() }

// TestWeakWatcherList exposes weakWatcherList for black-box unit tests.
type TestWeakWatcherList[T any] struct {
	list weakWatcherList[T]
}

func (l *TestWeakWatcherList[T]) Add(p poll.Poller, v *T)         { l.list.add(p, v) }
func (l *TestWeakWatcherList[T]) Drain(p poll.Poller, f func(*T)) { l.list.drain(p, f) }
func (l *TestWeakWatcherList[T]) RestLenCap() (int, int)          { return len(l.list.rest), cap(l.list.rest) }

func DrainDeadTokens(cx *ExecutionContext, poller poll.Poller) {
	if cx.finalization != nil {
		cx.finalization.drainDeadTokens(poller)
	}
}

func FinalizationPending(cx *ExecutionContext) bool {
	return cx.finalizationPending()
}

func NextDeadCell(cx *ExecutionContext, poller poll.Poller) (*FinalizationRegistry, uint64, heap.Value, bool) {
	if cx.finalization == nil {
		return nil, 0, heap.Undefined, false
	}
	r, id, c, ok := cx.finalization.nextDeadCell(poller)
	if !ok {
		return nil, 0, heap.Undefined, false
	}
	return r, id, c.held, true
}

func RemoveFinalizationCell(r *FinalizationRegistry, poller poll.Poller, id uint64) {
	if c, ok := r.cells.Get(id); ok {
		r.remove(poller, id, c)
	}
}

func ReceiveNotifications(cx *ExecutionContext, poller poll.Poller) {
	cx.receiveNotificationsWith(poller)
}

func HasPendingNotifications(cx *ExecutionContext) bool {
	return cx.hasPendingNotifications()
}

func PruneOrphanWaiters(cx *ExecutionContext, poller poll.Poller) {
	cx.asyncWaiters.pruneOrphanWaiters(poller)
}

func SharedDataBlockWaiterListLen(blk *heap.SharedDataBlock) int {
	blk.Lock()
	defer blk.Unlock()
	if state := waiterListsOf(blk); state != nil {
		return state.Len()
	}
	return 0
}

// TestDedupCleanupTable exposes dedupCleanupTable for black-box unit tests.
type TestDedupCleanupTable[K comparable, Owner comparable] struct {
	table dedupCleanupTable[K, Owner]
}

func (t *TestDedupCleanupTable[K, Owner]) Add(key K, owner Owner, ownerKeys *poll.PeakMap[K, struct{}], register func() runtime.Cleanup) {
	t.table.add(key, owner, ownerKeys, register)
}

func (t *TestDedupCleanupTable[K, Owner]) Detach(key K, owner Owner, ownerKeys *poll.PeakMap[K, struct{}]) (runtime.Cleanup, bool) {
	return t.table.detach(key, owner, ownerKeys)
}

func (t *TestDedupCleanupTable[K, Owner]) Shrink(poller poll.Poller, key K, ownerKeys *poll.PeakMap[K, struct{}], minShrink int) {
	t.table.shrink(poller, key, ownerKeys, minShrink)
}

func (t *TestDedupCleanupTable[K, Owner]) Len() int {
	return t.table.len()
}

func (t *TestDedupCleanupTable[K, Owner]) OwnerCount(key K) int {
	if e := t.table.entries.At(key); e != nil {
		return e.owners.Len()
	}
	return 0
}

// MaxBigIntBits exposes maxBigIntBits for black-box unit tests.
const MaxBigIntBits = maxBigIntBits

// WordBitLen exposes wordBitLen for black-box unit tests.
func WordBitLen(words []big.Word) int64 {
	return wordBitLen(words)
}

// ArgumentsMapStats reports whether o has an attached argumentsMap and the length and capacity
// of its params slice.
func ArgumentsMapStats(o *heap.Object) (hasMap bool, length, capacity int) {
	m, ok := heap.ObjectExtState(o).(*argumentsMap)
	if !ok || m == nil {
		return false, 0, 0
	}
	return true, len(m.params), cap(m.params)
}

// ArgumentsMapParamsBacking returns a weak pointer to the backing array of o's argumentsMap.params.
func ArgumentsMapParamsBacking(o *heap.Object) weak.Pointer[*heap.Upvalue] {
	m, ok := heap.ObjectExtState(o).(*argumentsMap)
	if !ok || m == nil || len(m.params) == 0 {
		return weak.Pointer[*heap.Upvalue]{}
	}
	return weak.Make(&m.params[0])
}

// ArgumentsMapSparseStats returns the remaining count and sparse map length and peak of o's argumentsMap.
func ArgumentsMapSparseStats(o *heap.Object) (remaining, sparseLen, sparsePeak int) {
	m, ok := heap.ObjectExtState(o).(*argumentsMap)
	if !ok || m == nil {
		return 0, 0, 0
	}
	return m.remaining, m.sparse.Len(), m.sparse.Peak()
}

// ArgumentsMapConsistent checks internal invariants of o's argumentsMap.
func ArgumentsMapConsistent(o *heap.Object) error {
	m, ok := heap.ObjectExtState(o).(*argumentsMap)
	if !ok || m == nil {
		return nil
	}
	if m.remaining <= 0 {
		return fmt.Errorf("argumentsMap attached with remaining=%d", m.remaining)
	}
	if m.params != nil {
		if m.sparse.Len() != 0 {
			return fmt.Errorf("argumentsMap has both params (len=%d) and sparse (len=%d)", len(m.params), m.sparse.Len())
		}
		live := 0
		for _, u := range m.params {
			if u != nil {
				live++
			}
		}
		if live != m.remaining {
			return fmt.Errorf("argumentsMap live params=%d, remaining=%d", live, m.remaining)
		}
		return nil
	}
	if m.sparse.Len() != m.remaining {
		return fmt.Errorf("argumentsMap sparse.Len()=%d, remaining=%d", m.sparse.Len(), m.remaining)
	}
	return nil
}

// RemoveDeadToken runs r.removeDeadToken for the given weak token pointer.
func RemoveDeadToken(r *FinalizationRegistry, poller poll.Poller, w weak.Pointer[heap.Object]) {
	r.removeDeadToken(poller, w)
}

// HashModuleRequestForTest calls hashModuleRequest for testing polling.
func HashModuleRequestForTest(p poll.Poller, r ModuleRequest) uint64 {
	return hashModuleRequest(p, r)
}

// FinalizationRegistryConsistent checks internal invariants of r's cells, targets, and tokens maps.
func FinalizationRegistryConsistent(r *FinalizationRegistry) error {
	for w, ids := range r.tokens.All() {
		if len(ids) == 0 {
			return fmt.Errorf("r.tokens contains empty slice for token %v", w)
		}
		for idx, id := range ids {
			c, ok := r.cells.Get(id)
			if !ok {
				return fmt.Errorf("r.tokens references missing cell %d", id)
			}
			if !c.hasToken || c.token != w || c.tokenIndex != idx {
				return fmt.Errorf("cell %d token mismatch: hasToken=%v tokenMatch=%v tokenIndex=%d want %d",
					id, c.hasToken, c.token == w, c.tokenIndex, idx)
			}
		}
	}
	for tw, ids := range r.targets.All() {
		if len(ids) == 0 {
			return fmt.Errorf("r.targets contains empty slice for target %v", tw)
		}
		for idx, id := range ids {
			c, ok := r.cells.Get(id)
			if !ok {
				return fmt.Errorf("r.targets references missing cell %d", id)
			}
			if c.target != tw || c.targetIndex != idx {
				return fmt.Errorf("cell %d target mismatch: targetMatch=%v targetIndex=%d want %d",
					id, c.target == tw, c.targetIndex, idx)
			}
		}
	}
	for id, c := range r.cells.All() {
		tids, ok := r.targets.Get(c.target)
		if !ok || c.targetIndex < 0 || c.targetIndex >= len(tids) || tids[c.targetIndex] != id {
			return fmt.Errorf("cell %d missing from r.targets at index %d", id, c.targetIndex)
		}
		if c.hasToken {
			ids, ok := r.tokens.Get(c.token)
			if !ok || c.tokenIndex < 0 || c.tokenIndex >= len(ids) || ids[c.tokenIndex] != id {
				return fmt.Errorf("cell %d missing from r.tokens at index %d", id, c.tokenIndex)
			}
		}
	}
	return nil
}

// OpenUpvalsHead returns a pointer to the first element of cx's open upvalue slice, or nil if empty.
func OpenUpvalsHead(cx *ExecutionContext) **heap.Upvalue {
	if len(cx.openUpvals) == 0 {
		return nil
	}
	return &cx.openUpvals[0]
}

// AsyncGenQueueBackingCap returns the backing slice capacity of an async generator's request queue.
func AsyncGenQueueBackingCap(v heap.Value) int {
	if !v.IsObject() {
		return -1
	}
	g, ok := heap.ObjectExtState(heap.ValueRawObject(v)).(*generator)
	if !ok || g.async == nil {
		return -1
	}
	return g.async.queue.BackingCap()
}

// GeneratorForInMissingWeak returns a weak pointer to the first element of the first
// active for-in iterator's missing slice held in the suspended generator v, along with
// its current length and capacity.
func GeneratorForInMissingWeak(v heap.Value) (weak.Pointer[heap.PropKey], int, int) {
	if !v.IsObject() {
		return weak.Pointer[heap.PropKey]{}, 0, 0
	}
	g, ok := heap.ObjectExtState(heap.ValueRawObject(v)).(*generator)
	if !ok {
		return weak.Pointer[heap.PropKey]{}, 0, 0
	}
	for _, r := range g.regs {
		if !r.IsObject() {
			continue
		}
		if it, ok := heap.ObjectExtState(heap.ValueRawObject(r)).(*forIn); ok && len(it.missing) > 0 {
			return weak.Make(&it.missing[0]), len(it.missing), cap(it.missing)
		}
	}
	return weak.Pointer[heap.PropKey]{}, 0, 0
}

// RejectionTrackerResetCapForTest populates a rejectionTracker with n entries, resets it,
// and returns the resulting slice length and capacity along with maxIdleRejections.
func RejectionTrackerResetCapForTest(n int) (length, capacity, limit int) {
	var rt rejectionTracker
	rt.promises = make([]*heap.Object, n)
	rt.live = n
	rt.reset()
	return len(rt.promises), cap(rt.promises), maxIdleRejections
}
