// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"
	"errors"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/poll"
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
//
// If a context stops a module operation, the VM becomes unusable.
// Only [Module.Name] remains available on the module.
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
// The error is a [*SyntaxError] when src is not a valid module.
// If ctx stops parsing, the error is the cause of ctx.
func ParseUnboundModule(ctx context.Context, name, src string) (*UnboundModule, error) {
	m, err := pollContext(ctx, nil, func(poller poll.Poller) (*engine.UnboundModule, error) {
		return engine.ParseUnboundModule(poller, name, src)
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
			Specifier:    wtf8.ToValidUTF8(cx, req.Specifier),
			Attributes:   map[string]string{},
		}
		if referrer != nil {
			r.Referrer = referrer.HostDefined().(*Module)
		}
		for _, a := range req.Attributes {
			r.Attributes[wtf8.ToValidUTF8(cx, a.Key)] = wtf8.ToValidUTF8(cx, a.Value)
		}
		var m *Module
		var err error
		vm.callHost(func(ctx context.Context) {
			m, err = f(ctx, r)
		})
		if err != nil {
			return nil, vm.engineError(err)
		}
		if m == nil {
			return nil, nil
		}
		if m.vm == nil || m.m == nil {
			if vm.e.Running() {
				vm.e.Discard()
			}
			panic("ekuma: module loader returned an uninitialized Module")
		}
		if m.vm != vm {
			if vm.e.Running() {
				vm.e.Discard()
			}
			m.vm.initIfNeeded()
			if m.vm.e.Running() {
				m.vm.e.Discard()
			}
			panic("ekuma: module loader returned a Module of another VM")
		}
		m.vm.initIfNeeded()
		return m.m, nil
	})
}

// engineError converts an error of the host to the error types of the engine.
func (vm *VM) engineError(err error) error {
	if ex, ok := errors.AsType[*ScriptError](err); ok && ex != nil {
		return &storage.Error{Value: vm.acceptResult(ex.Value)}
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
// Reentrant access during f sees the same object. It receives the properties
// after f returns, skipping any that cannot be defined.
func (vm *VM) SetImportMeta(f func(ctx context.Context, m *Module) map[string]any) {
	vm.initIfNeeded()
	if f == nil {
		vm.e.SetHostGetImportMetaProperties(nil)
		return
	}
	vm.e.SetHostGetImportMetaProperties(func(cx *engine.ExecutionContext, m *engine.Module) ([]storage.PropKey, []storage.Value) {
		pm := m.HostDefined().(*Module)
		var props map[string]any
		vm.callHost(func(ctx context.Context) {
			props = f(ctx, pm)
		})
		defer func() {
			if r := recover(); r != nil {
				vm.poisonRunningForeignAny(props)
				panic(r)
			}
		}()
		var state valueOfState
		return vm.mapProperties(pm.realm.cx, props, &state)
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
	if vm.e != nil && vm.e.Unusable() {
		for _, v := range exports {
			vm.poisonRunningForeign(v)
		}
	}
	vm.initIfNeeded()
	return vm.initialRealm.NewSyntheticModule(name, exports)
}

// NewDefaultExportSyntheticModule is [Realm.NewDefaultExportSyntheticModule] of the initial realm.
func (vm *VM) NewDefaultExportSyntheticModule(name string, v Value) *Module {
	if vm.e != nil && vm.e.Unusable() {
		vm.poisonRunningForeign(v)
	}
	vm.initIfNeeded()
	return vm.initialRealm.NewDefaultExportSyntheticModule(name, v)
}

func (m *Module) checkInit() {
	if m == nil || m.vm == nil || m.realm == nil || m.m == nil {
		panic("ekuma: uninitialized Module")
	}
}

// Name returns the name that m was created with.
func (m *Module) Name() string {
	m.checkInit()
	return m.name
}

// LoadRequestedModules loads the modules that m and its dependencies import, with the loader
// of the VM. [Module.Link], [Module.Evaluate] and [Module.Namespace] call it, so calling it
// is needed only to load before linking. A failed import returns a [*ScriptError] holding
// the value thrown as described by [VM.SetModuleLoader]. When the loader returns an ordinary
// Go error, [errors.Is] matches that error through the returned [*ScriptError].
func (m *Module) LoadRequestedModules(ctx context.Context) error {
	m.checkInit()
	_, err := m.vm.enterRun(ctx, m.realm.cx, Undefined, nil, func() (storage.Value, error) {
		return storage.Undefined, m.m.LoadRequestedModules()
	})
	return err
}

// Link links m and its dependencies: it resolves their imports without evaluating module code.
// It calls [Module.LoadRequestedModules] first. [Module.Evaluate] and [Module.Namespace] call
// it, so calling it is needed only to link before evaluating. The error is the error of
// [Module.LoadRequestedModules], or a [*ScriptError] holding a JavaScript SyntaxError for an import
// that does not resolve. Link may be retried after a JavaScript exception.
func (m *Module) Link(ctx context.Context) error {
	m.checkInit()
	_, err := m.vm.enterRun(ctx, m.realm.cx, Undefined, nil, func() (storage.Value, error) {
		return storage.Undefined, m.m.Link()
	})
	return err
}

// Evaluate evaluates m and its dependencies and returns a promise for the evaluation.
// It calls [Module.Link] first. An exception thrown by a module rejects the promise.
// Evaluating a source text module again returns the same promise. A synthetic or JSON
// module returns a new fulfilled promise each time.
// The error is the error of [Module.Link].
func (m *Module) Evaluate(ctx context.Context) (Value, error) {
	m.checkInit()
	return m.vm.enterRun(ctx, m.realm.cx, Undefined, nil, func() (storage.Value, error) {
		return m.m.Evaluate()
	})
}

// Namespace returns the module namespace object of m. It calls [Module.Link] first, and the
// error is the error of [Module.Link]. Before m is evaluated, reading an export that is not
// initialized yet throws a ReferenceError.
func (m *Module) Namespace(ctx context.Context) (Value, error) {
	m.checkInit()
	return m.vm.enterRun(ctx, m.realm.cx, Undefined, nil, func() (storage.Value, error) {
		return m.m.GetModuleNamespace()
	})
}
