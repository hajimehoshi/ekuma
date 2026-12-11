// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"
	"errors"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Module is a module record of a [VM].
//
// Running a module involves three steps: [Module.LoadRequestedModules], [Module.Link] and
// [Module.Evaluate]. Each step first completes any unfinished prerequisites.
// [Module.Namespace] performs the first two steps. These methods may be called in any order;
// completed steps are not repeated. A call from inside the module loader that
// has to load a module that is still being loaded returns a [*ScriptError] holding a TypeError.
type Module struct {
	vm    *VM
	realm *Realm
	m     *engine.Module
	name  string
}

// UnboundModule is a JavaScript source text module parsed for no particular VM.
// It is immutable and may be bound concurrently by separate VMs.
type UnboundModule struct {
	m    *engine.UnboundModule
	name string
}

// ParseUnboundModule parses src as the source text of a module for no particular VM.
// name identifies the bound module as in [Realm.ParseModule].
// The error is a [*SyntaxError] when src is not a valid module. If ctx is already done,
// ParseUnboundModule returns the cause of ctx without parsing. When ctx becomes done during the
// parse, the parse stops, and the error is the cause of ctx.
func ParseUnboundModule(ctx context.Context, name, src string) (*UnboundModule, error) {
	m, err := pollContext(ctx, func(poll func()) (*engine.UnboundModule, error) {
		m, err := engine.ParseUnboundModule(name, src, poll)
		return m, publicError(err)
	})
	if err != nil {
		return nil, err
	}
	return &UnboundModule{
		m:    m,
		name: name,
	}, nil
}

// ModuleRequest is a request to load a module.
type ModuleRequest struct {
	// Realm is the realm of the code requesting the import.
	//
	// For import() in code that the indirect eval or the Function constructor of another
	// realm created, Realm and ReferrerName are those of the script or module that called
	// eval or Function, while the promise of import() belongs to the other realm.
	// For ShadowRealm.prototype.importValue, Realm is the realm of the ShadowRealm, which is
	// neither [VM.InitialRealm] nor a result of [VM.NewRealm].
	Realm *Realm

	// Referrer is the importing module, or nil if the import is not requested by a module.
	Referrer *Module

	// ReferrerName is the name of the importing script or module, or empty.
	ReferrerName string

	// Specifier is the module specifier of the import.
	Specifier string

	// Attributes are the import attributes of the with clause.
	Attributes map[string]string
}

// SetModuleLoader sets f as the implementation of HostLoadImportedModule, which import
// declarations and import() use. ctx is the context of the innermost active Go call into
// the VM. f must return a [*Module] belonging to vm and return the
// same [*Module] for repeated requests for the same module.
//
// The error of f is thrown the way the error of a [Func] is, except that a [*SyntaxError]
// throws a JavaScript SyntaxError. import() rejects its promise with it, and the methods of
// [Module] return it as a [*ScriptError].
//
// Unsupported attributes cause a SyntaxError when loading a static import and cause import()
// to reject its promise with a TypeError.
//
// An import fails with a TypeError when there is no loader, when f returns a nil [*Module]
// without an error, or when the module is being loaded by a call that has not finished.
// A nil f removes the loader. The loader applies to subsequent module loads. Already loaded
// modules retain their loaded dependencies.
func (vm *VM) SetModuleLoader(f func(ctx context.Context, req ModuleRequest) (*Module, error)) {
	vm.initIfNeeded()
	if f == nil {
		vm.e.SetHostLoadImportedModule(nil)
		return
	}
	vm.e.SetHostLoadImportedModule(func(cx *engine.ExecutionContext, referrer *engine.Module, file string, referrerContext *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
		r := ModuleRequest{
			Realm:        vm.realmOf(referrerContext),
			ReferrerName: file,
			Specifier:    wtf8.ToValidUTF8Poll(req.Specifier, cx.Poll),
			Attributes:   map[string]string{},
		}
		if referrer != nil {
			r.Referrer = referrer.HostDefined().(*Module)
		}
		for _, a := range req.Attributes {
			r.Attributes[wtf8.ToValidUTF8Poll(a.Key, cx.Poll)] = wtf8.ToValidUTF8Poll(a.Value, cx.Poll)
		}
		ctx := vm.ctx
		m, err := f(ctx, r)
		cx.ResumeInterruption()
		vm.interruptIfDone(ctx)
		if err != nil {
			return nil, vm.engineError(err)
		}
		if m == nil {
			return nil, nil
		}
		if m.vm != vm {
			panic("ekuma: module loader returned a Module of another VM")
		}
		return m.m, nil
	})
}

// engineError converts an error of the host to the error types of the engine.
func (vm *VM) engineError(err error) error {
	if ex, ok := errors.AsType[*ScriptError](err); ok && ex != nil {
		return &storage.Error{Value: vm.acceptValue(ex.Value)}
	}
	if se, ok := errors.AsType[*SyntaxError](err); ok && se != nil {
		return &engine.SyntaxError{
			File:    se.File,
			Line:    se.Line,
			Column:  se.Column,
			Message: se.Message,
		}
	}
	return err
}

// SetImportMeta sets f as the implementation of HostGetImportMetaProperties. On first use of
// import.meta in a module, f supplies its properties, which are converted with [Realm.ValueOf]
// in the module's realm; a value that Realm.ValueOf does not accept panics. ctx is the context
// of the innermost active Go call into the VM. A nil f supplies no properties.
//
// f has no error result, as HostGetImportMetaProperties cannot fail in the specification. A value
// that can fail belongs in the module loader, which can fail the import, or in a function property
// that throws.
//
// A reentrant access during f sees the same object, which receives the properties after f
// returns; properties that cannot be defined (for instance, because reentrant code froze the
// object or defined a non-configurable property with the same key) are skipped. If f panics,
// the next access retries initialization on that object.
func (vm *VM) SetImportMeta(f func(ctx context.Context, m *Module) map[string]any) {
	vm.initIfNeeded()
	if f == nil {
		vm.e.SetHostGetImportMetaProperties(nil)
		return
	}
	vm.e.SetHostGetImportMetaProperties(func(cx *engine.ExecutionContext, m *engine.Module) []engine.ImportMetaProperty {
		pm := m.HostDefined().(*Module)
		ctx := vm.ctx
		props := f(ctx, pm)
		cx.ResumeInterruption()
		vm.interruptIfDone(ctx)
		keys := make([]string, 0, len(props))
		for k := range props {
			cx.PollAt(int64(len(keys)))
			keys = append(keys, k)
		}
		slices.Sort(keys)
		list := make([]engine.ImportMetaProperty, 0, len(keys))
		for i, k := range keys {
			cx.PollAt(int64(i))
			list = append(list, engine.ImportMetaProperty{
				Key:   cx.ToPropertyKey(cx.StringFromGo(k)),
				Value: vm.valueOf(pm.realm.cx, props[k]),
			})
		}
		return list
	})
}

// ParseModule is [Realm.ParseModule] of the initial realm.
func (vm *VM) ParseModule(ctx context.Context, name, src string) (*Module, error) {
	vm.initIfNeeded()
	return vm.initialRealm.ParseModule(ctx, name, src)
}

// BindModule is [Realm.BindModule] of the initial realm.
func (vm *VM) BindModule(u *UnboundModule) *Module {
	vm.initIfNeeded()
	return vm.initialRealm.BindModule(u)
}

// ParseJSONModule is [Realm.ParseJSONModule] of the initial realm.
func (vm *VM) ParseJSONModule(ctx context.Context, name, src string) (*Module, error) {
	vm.initIfNeeded()
	return vm.initialRealm.ParseJSONModule(ctx, name, src)
}

// NewSyntheticModule is [Realm.NewSyntheticModule] of the initial realm.
func (vm *VM) NewSyntheticModule(name string, exports map[string]Value) *Module {
	vm.initIfNeeded()
	return vm.initialRealm.NewSyntheticModule(name, exports)
}

// NewDefaultExportSyntheticModule is [Realm.NewDefaultExportSyntheticModule] of the initial realm.
func (vm *VM) NewDefaultExportSyntheticModule(name string, v Value) *Module {
	vm.initIfNeeded()
	return vm.initialRealm.NewDefaultExportSyntheticModule(name, v)
}

// Name returns the name that m was created with.
func (m *Module) Name() string {
	return m.name
}

// LoadRequestedModules loads the modules that m and its dependencies import, with the loader
// of the VM. [Module.Link], [Module.Evaluate] and [Module.Namespace] call it, so calling it
// is needed only to load before linking. A failed import returns a [*ScriptError] holding
// the value thrown as described by [VM.SetModuleLoader]. When the loader returns an ordinary
// Go error, [errors.Is] matches that error through the returned [*ScriptError].
//
// Pending promise jobs run before the outermost Go call returns, unless it is called from a
// host callback. If ctx is already done or interrupts the operation or its jobs, the error is
// the cause of ctx, and pending jobs are discarded. Internal operation failures return an
// [*InternalError].
func (m *Module) LoadRequestedModules(ctx context.Context) error {
	m.vm.initIfNeeded()
	_, err := m.vm.run(ctx, m.realm.cx, func() (storage.Value, error) {
		return storage.Undefined, m.m.LoadRequestedModules()
	})
	return err
}

// Link links m and its dependencies: it resolves their imports without evaluating module code.
// It calls [Module.LoadRequestedModules] first. [Module.Evaluate] and [Module.Namespace] call
// it, so calling it is needed only to link before evaluating. The error is the error of
// [Module.LoadRequestedModules], or a [*ScriptError] holding a JavaScript SyntaxError for an import
// that does not resolve. Link may be retried after a failure.
//
// Pending promise jobs run before the outermost Go call returns, unless it is called from a
// host callback. If ctx is already done or interrupts the operation or its jobs, the error is
// the cause of ctx, and pending jobs are discarded. Internal operation failures return an
// [*InternalError].
func (m *Module) Link(ctx context.Context) error {
	m.vm.initIfNeeded()
	_, err := m.vm.run(ctx, m.realm.cx, func() (storage.Value, error) {
		return storage.Undefined, m.m.Link()
	})
	return err
}

// Evaluate evaluates m and its dependencies and returns a promise for the evaluation.
// It calls [Module.Link] first. An exception thrown by a module rejects the promise.
// Evaluating a source text module again returns the same promise. A synthetic or JSON
// module returns a new fulfilled promise each time.
//
// Pending promise jobs run before the outermost Go call that executes JavaScript returns.
// An Evaluate call made from a host callback can return with jobs still pending.
// An interruption discards pending jobs.
//
// The error is the error of [Module.Link]. If ctx is already done, Evaluate returns the cause of
// ctx without linking or evaluating m. When ctx becomes done during the evaluation, the
// evaluation stops at its next loop iteration or call, and the error is the cause of ctx.
// A call that a context, internal failure, or Go panic stops rejects, with an Error, the
// promises of the module evaluations that it unwinds and of those whose resumption is among
// the pending jobs that it discards: [ScriptError.Unwrap] of a [*ScriptError] holding such a
// reason returns the cause of ctx, an [*InternalError], or a [*PanicError].
// Any other evaluation suspended at a top-level await on a promise that is still pending is left
// pending, as the package documentation describes.
// Internal operation failures return an [*InternalError].
func (m *Module) Evaluate(ctx context.Context) (Value, error) {
	vm := m.vm
	vm.initIfNeeded()
	return vm.run(ctx, m.realm.cx, func() (storage.Value, error) {
		return m.m.Evaluate()
	})
}

// Namespace returns the module namespace object of m. It calls [Module.Link] first, and the
// error is the error of [Module.Link]. Before m is evaluated, reading an export that is not
// initialized yet throws a ReferenceError.
//
// Pending promise jobs run before the outermost Go call returns, unless it is called from a
// host callback. If ctx is already done or interrupts the operation or its jobs, the error is
// the cause of ctx, and pending jobs are discarded. Internal operation failures return an
// [*InternalError].
func (m *Module) Namespace(ctx context.Context) (Value, error) {
	m.vm.initIfNeeded()
	return m.vm.run(ctx, m.realm.cx, func() (storage.Value, error) {
		return m.m.GetModuleNamespace()
	})
}
