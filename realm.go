// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"context"
	"slices"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Realm is a realm of a [VM]: a global object with its own standard built-in objects.
//
// The realms of a VM share its promise jobs, settings and other state, except for their
// global objects and built-in objects. Values may pass between realms. A realm is not a
// security boundary: an object of a realm gives access to the built-in objects of its realm.
type Realm struct {
	vm *VM
	cx *engine.ExecutionContext
}

// InitialRealm returns the realm created with vm, in which the methods of vm operate.
func (vm *VM) InitialRealm() *Realm {
	vm.initIfNeeded()
	return vm.initialRealm
}

// Global returns the global object of the initial realm.
func (vm *VM) Global() Value {
	vm.initIfNeeded()
	return vm.initialRealm.Global()
}

// NewRealm returns a new realm of vm.
func (vm *VM) NewRealm() *Realm {
	vm.initIfNeeded()
	return vm.realmOf(vm.e.CreateRealm(builtin.Install))
}

// realmOf returns the public realm for cx.
func (vm *VM) realmOf(cx *engine.ExecutionContext) *Realm {
	if pr, ok := cx.RealmHostDefined().(*Realm); ok {
		return pr
	}
	pr := &Realm{
		vm: vm,
		cx: cx,
	}
	cx.SetRealmHostDefined(pr)
	return pr
}

func (r *Realm) checkInit() {
	if r == nil || r.vm == nil || r.cx == nil {
		panic("ekuma: uninitialized Realm")
	}
}

// in runs f with r as the current realm of its VM.
func (r *Realm) in(f func()) {
	r.context().Run(f)
}

func (r *Realm) context() *engine.ExecutionContext {
	r.checkInit()
	r.vm.initIfNeeded()
	return r.cx
}

// Global returns the global object of r.
func (r *Realm) Global() Value {
	return fromEngine(r.context().GlobalObject())
}

// ValueOf is like [VM.ValueOf], but the objects that it creates belong to r.
func (r *Realm) ValueOf(x any) Value {
	if r == nil || r.vm == nil || r.cx == nil {
		(*VM)(nil).poisonRunningForeignAny(x)
		panic("ekuma: uninitialized Realm")
	}
	if r.vm.e != nil && r.vm.e.Unusable() {
		r.vm.poisonRunningForeignAny(x)
	}
	cx := r.context()
	return fromEngineIn(cx, r.vm.valueOfUnpolled(cx, x))
}

// FuncOf is like [VM.FuncOf], but the function belongs to and runs in r.
// If f returns a [*ScriptError], directly or wrapped, the function throws its stored value,
// which may be a primitive or an object from any realm of the same VM. For any other
// non-nil error, the function throws a new Error object in r.
func (r *Realm) FuncOf(name string, f Func) Value {
	return fromEngine(funcOf(r.context(), name, f))
}

// NewArrayBuffer is like [VM.NewArrayBuffer], but the ArrayBuffer belongs to r.
func (r *Realm) NewArrayBuffer(b []byte) Value {
	cx := r.context()
	if len(b) > engine.MaxBufferLength {
		panic("ekuma: NewArrayBuffer: the slice is too long for an ArrayBuffer")
	}
	proto := cx.Intrinsic(storage.IntrinsicArrayBufferPrototype)
	return fromEngine(storage.ObjectValue(cx.NewHostArrayBufferObject(proto, b)))
}

// NewPromise returns a new pending promise of r and the resolver that settles it.
func (r *Realm) NewPromise() (Value, *PromiseResolver) {
	cx := r.context()
	c := cx.NewIntrinsicPromiseCapability()
	return fromEngine(c.Promise()), &PromiseResolver{
		realm: r,
		c:     c,
	}
}

// ParseScript parses src as the source text of a script of r. name identifies the script in error
// messages and stack traces, and in the [ModuleRequest.ReferrerName] of its import() calls.
// The error is a [*SyntaxError] when src is not a valid script.
// If ctx stops parsing or binding, the VM becomes unusable.
func (r *Realm) ParseScript(ctx context.Context, name, src string) (*Script, error) {
	r.checkInit()
	es, err := pollContext(ctx, r.vm, func(poller poll.Poller) (*engine.Script, error) {
		return r.cx.ParseUTF8Script(poller, name, src)
	})
	if err != nil {
		return nil, err
	}
	return &Script{
		vm:    r.vm,
		realm: r,
		s:     es,
	}, nil
}

func (r *Realm) parseScript(ctx context.Context, name string, src wtf8.String) (*Script, error) {
	r.checkInit()
	es, err := pollContext(ctx, r.vm, func(poller poll.Poller) (*engine.Script, error) {
		return r.cx.ParseScript(poller, name, src)
	})
	if err != nil {
		return nil, err
	}
	return &Script{
		vm:    r.vm,
		realm: r,
		s:     es,
	}, nil
}

// BindScript returns the script of u for r: the script that [Realm.ParseScript] of r returns
// for the name and source text of u. Binding takes no context and always runs to completion;
// the context of [ParseUnboundScript] covers only the parse of u.
func (r *Realm) BindScript(u *UnboundScript) *Script {
	cx := r.context()
	if u == nil || u.s == nil {
		panic("ekuma: BindScript: nil UnboundScript")
	}
	es := cx.BindScript(u.s)
	return &Script{
		vm:    r.vm,
		realm: r,
		s:     es,
	}
}

// ParseModule parses src as the source text of a module of r. name identifies the module in error
// messages and stack traces, and in the [ModuleRequest.ReferrerName] of its imports.
// The error is a [*SyntaxError] when src is not a valid module.
// If ctx stops parsing, the VM becomes unusable.
func (r *Realm) ParseModule(ctx context.Context, name, src string) (*Module, error) {
	r.checkInit()
	m := r.newModule(name)
	em, err := pollContext(ctx, r.vm, func(poller poll.Poller) (*engine.Module, error) {
		return r.cx.ParseModule(poller, name, src, m)
	})
	if err != nil {
		return nil, err
	}
	m.m = em
	return m, nil
}

// BindModule creates a fresh module record of u in r.
func (r *Realm) BindModule(u *UnboundModule) *Module {
	cx := r.context()
	if u == nil || u.m == nil {
		panic("ekuma: BindModule: nil UnboundModule")
	}
	m := r.newModule(u.name)
	m.m = cx.BindModule(u.m, m)
	return m
}

// ParseJSONModule returns a JSON module of r: a module whose only export is default, with the
// value of src parsed as JSON in r, as the built-in JSON.parse does. Changes to the JSON global
// of r do not affect the result. The error is a [*ScriptError] holding a JavaScript SyntaxError
// when src is not valid JSON, or a RangeError when src exceeds the maximum string length.
// If ctx stops parsing or its jobs, the VM becomes unusable.
func (r *Realm) ParseJSONModule(ctx context.Context, name, src string) (*Module, error) {
	r.checkInit()
	m := r.newModule(name)
	var em *engine.Module
	_, err := r.vm.enterRun(ctx, r.cx, Undefined, nil, func() (storage.Value, error) {
		var err error
		em, err = r.cx.ParseJSONModule(src, m)
		return storage.Undefined, err
	})
	if err != nil {
		return nil, err
	}
	m.m = em
	return m, nil
}

// NewSyntheticModule returns a module of r with the given exports, including a default
// export if exports contains "default". The bindings are fixed at construction.
// It panics if an export name is invalid UTF-8 or exceeds the maximum string length,
// or if an exported value belongs to another VM.
func (r *Realm) NewSyntheticModule(name string, exports map[string]Value) *Module {
	if r == nil || r.vm == nil || r.cx == nil {
		for _, v := range exports {
			(*VM)(nil).poisonRunningForeign(v)
		}
		panic("ekuma: uninitialized Realm")
	}
	names := make([]string, 0, len(exports))
	for exportName := range exports {
		names = append(names, exportName)
	}
	slices.Sort(names)
	vals := make([]Value, len(names))
	for i, exportName := range names {
		vals[i] = exports[exportName]
	}
	r.vm.enterSync(vals...)
	for _, exportName := range names {
		if len(exportName) > storage.MaxStringLength {
			panic("ekuma: NewSyntheticModule: export name too long")
		}
		if !utf8.ValidString(exportName) {
			panic("ekuma: NewSyntheticModule: invalid UTF-8 export name")
		}
	}
	bindings := make([]engine.SyntheticExport, len(names))
	for i, exportName := range names {
		bindings[i] = engine.SyntheticExport{
			Name:  exportName,
			Value: vals[i].value,
		}
	}
	m := r.newModule(name)
	m.m = r.cx.CreateSyntheticModule(bindings, m)
	return m
}

// NewDefaultExportSyntheticModule returns a module of r whose only export is default, with the value v.
// It panics if v belongs to another VM.
func (r *Realm) NewDefaultExportSyntheticModule(name string, v Value) *Module {
	if r == nil || r.vm == nil || r.cx == nil {
		(*VM)(nil).poisonRunningForeign(v)
		panic("ekuma: uninitialized Realm")
	}
	r.vm.enterSync(v)
	m := r.newModule(name)
	m.m = r.cx.CreateDefaultExportSyntheticModule(v.value, m)
	return m
}

// newModule returns a [Module] of r without its module record.
func (r *Realm) newModule(name string) *Module {
	return &Module{
		vm:    r.vm,
		realm: r,
		name:  name,
	}
}
