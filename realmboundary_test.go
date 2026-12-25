// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma"
)

func assertErrorRealmAndType(t *testing.T, ctx context.Context, errVal ekuma.Value, wantRealm *ekuma.Realm, wantCtor string) {
	t.Helper()
	if got := ekuma.ObjectCreationRealm(errVal); got != wantRealm {
		t.Errorf("ObjectCreationRealm(err) = %p, want %p", got, wantRealm)
	}
	ctor, err := wantRealm.Global().Get(ctx, wantCtor)
	if err != nil {
		t.Fatalf("get %s on wantRealm: %v", wantCtor, err)
	}
	ok, err := errVal.InstanceOf(ctx, ctor)
	if err != nil {
		t.Fatalf("InstanceOf(%s): %v", wantCtor, err)
	}
	if !ok {
		t.Errorf("error is not an instance of wantRealm.%s", wantCtor)
	}
}

func TestCrossRealmErrorOriginMatrix(t *testing.T) {
	ctx := t.Context()

	type realmChoice int
	const (
		wantCallerRealm realmChoice = iota
		wantTargetRealm
	)

	cases := []struct {
		name      string
		wantRealm realmChoice
		wantCtor  string
		run       func(t *testing.T, vm *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value
	}{
		// Dynamic import() failures: ECMA-262 EvaluateImportCall, InnerModuleLoading,
		// and InnerModuleLinking create rejection errors in the active caller realm.
		{
			name:      "DynamicImport/LoaderError",
			wantRealm: wantCallerRealm,
			wantCtor:  "Error",
			run: func(t *testing.T, vm *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				modB, err := target.ParseModule(ctx, "b.mjs", `import "./dep.mjs"; export const x = 1;`)
				if err != nil {
					t.Fatal(err)
				}
				vm.SetModuleLoader(func(_ context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
					if req.Specifier == "./b.mjs" {
						return modB, nil
					}
					return nil, errors.New("loader failed")
				})
				p, err := runScriptInRealm(ctx, caller, "caller.js", `import("./b.mjs")`)
				if err != nil {
					t.Fatal(err)
				}
				st, reason := p.PromiseState()
				if st != ekuma.PromiseRejected {
					t.Fatalf("promise state = %v, want rejected", st)
				}
				return reason
			},
		},
		{
			name:      "DynamicImport/UnsupportedImportAttributeDirect",
			wantRealm: wantCallerRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, vm *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				modB, err := target.ParseModule(ctx, "b.mjs", `export const x = 1;`)
				if err != nil {
					t.Fatal(err)
				}
				vm.SetModuleLoader(func(_ context.Context, _ ekuma.ModuleRequest) (*ekuma.Module, error) {
					return modB, nil
				})
				p, err := runScriptInRealm(ctx, caller, "caller.js", `import("./b.mjs", { with: { unsupported: "1" } })`)
				if err != nil {
					t.Fatal(err)
				}
				st, reason := p.PromiseState()
				if st != ekuma.PromiseRejected {
					t.Fatalf("promise state = %v, want rejected", st)
				}
				return reason
			},
		},
		{
			name:      "DynamicImport/UnsupportedImportAttributeTransitive",
			wantRealm: wantCallerRealm,
			wantCtor:  "SyntaxError",
			run: func(t *testing.T, vm *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				modB, err := target.ParseModule(ctx, "b.mjs", `import "./dep.mjs" with { unsupported: "1" }; export const x = 1;`)
				if err != nil {
					t.Fatal(err)
				}
				vm.SetModuleLoader(func(_ context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
					if req.Specifier == "./b.mjs" {
						return modB, nil
					}
					return nil, errors.New("unexpected load")
				})
				p, err := runScriptInRealm(ctx, caller, "caller.js", `import("./b.mjs")`)
				if err != nil {
					t.Fatal(err)
				}
				st, reason := p.PromiseState()
				if st != ekuma.PromiseRejected {
					t.Fatalf("promise state = %v, want rejected", st)
				}
				return reason
			},
		},
		{
			name:      "DynamicImport/MissingExportResolutionError",
			wantRealm: wantCallerRealm,
			wantCtor:  "SyntaxError",
			run: func(t *testing.T, vm *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				modB, err := target.ParseModule(ctx, "b.mjs", `import { missing } from "./dep.mjs"; export const x = missing;`)
				if err != nil {
					t.Fatal(err)
				}
				dep, err := target.ParseModule(ctx, "dep.mjs", `export const present = 1;`)
				if err != nil {
					t.Fatal(err)
				}
				vm.SetModuleLoader(func(_ context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
					if req.Specifier == "./b.mjs" {
						return modB, nil
					}
					return dep, nil
				})
				p, err := runScriptInRealm(ctx, caller, "caller.js", `import("./b.mjs")`)
				if err != nil {
					t.Fatal(err)
				}
				st, reason := p.PromiseState()
				if st != ekuma.PromiseRejected {
					t.Fatalf("promise state = %v, want rejected", st)
				}
				return reason
			},
		},
		{
			name:      "DynamicImport/SyntaxError",
			wantRealm: wantCallerRealm,
			wantCtor:  "SyntaxError",
			run: func(t *testing.T, vm *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				modB, err := target.ParseModule(ctx, "b.mjs", `import "./bad.mjs"; export const x = 1;`)
				if err != nil {
					t.Fatal(err)
				}
				vm.SetModuleLoader(func(lctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
					if req.Specifier == "./b.mjs" {
						return modB, nil
					}
					return target.ParseModule(lctx, "bad.mjs", `export const = ;`)
				})
				p, err := runScriptInRealm(ctx, caller, "caller.js", `import("./b.mjs")`)
				if err != nil {
					t.Fatal(err)
				}
				st, reason := p.PromiseState()
				if st != ekuma.PromiseRejected {
					t.Fatalf("promise state = %v, want rejected", st)
				}
				return reason
			},
		},
		{
			name:      "DynamicImport/ReentrantLoadingError",
			wantRealm: wantCallerRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, vm *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				modB, err := target.ParseModule(ctx, "b.mjs", `import "./trigger.mjs"; export const x = 1;`)
				if err != nil {
					t.Fatal(err)
				}
				var reentered bool
				var reentrantPromise ekuma.Value
				vm.SetModuleLoader(func(lctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
					switch req.Specifier {
					case "./b.mjs":
						return modB, nil
					case "./trigger.mjs":
						if !reentered {
							reentered = true
							var err error
							reentrantPromise, err = runScriptInRealm(lctx, caller, "reenter.js", `import("./b.mjs")`)
							if err != nil {
								t.Fatalf("reentrant import: %v", err)
							}
						}
						return target.ParseModule(lctx, "trigger.mjs", `export const y = 2;`)
					}
					return nil, errors.New("unexpected specifier")
				})
				if err := modB.Link(ctx); err != nil {
					t.Fatal(err)
				}
				st, reason := reentrantPromise.PromiseState()
				if st != ekuma.PromiseRejected {
					t.Fatalf("reentrant promise state = %v, want rejected", st)
				}
				return reason
			},
		},

		// Cross-realm tail-call stack overflow: RangeError is created in the target realm
		// of the tail-called Function.prototype.apply / Reflect.apply.
		{
			name:      "TailCallStackOverflow/FunctionPrototypeApply",
			wantRealm: wantTargetRealm,
			wantCtor:  "RangeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "tail-apply.js", `
					"use strict";
					function noop() {}
					const huge = new Array(1 << 25);
					function f() { return target.Function.prototype.apply.call(noop, null, huge); }
					try { f(); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "TailCallStackOverflow/ReflectApply",
			wantRealm: wantTargetRealm,
			wantCtor:  "RangeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "tail-reflect-apply.js", `
					"use strict";
					function noop() {}
					const huge = new Array(1 << 25);
					function f() { return target.Reflect.apply(noop, null, huge); }
					try { f(); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},

		// Cross-realm indirect eval and new target.Function(...):
		// ECMA-262 PerformEval and CreateDynamicFunction execute in targetRealm.
		{
			name:      "IndirectEval/SyntaxError",
			wantRealm: wantTargetRealm,
			wantCtor:  "SyntaxError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "eval-syntax.js", `
					try { (0, target.eval)("1 +"); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "IndirectEval/ReferenceError",
			wantRealm: wantTargetRealm,
			wantCtor:  "ReferenceError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "eval-ref.js", `
					try { (0, target.eval)("undeclaredCrossRealmVar"); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "IndirectEval/TypeError",
			wantRealm: wantTargetRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "eval-type.js", `
					try { (0, target.eval)("null.x"); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "FunctionConstructor/SyntaxError",
			wantRealm: wantTargetRealm,
			wantCtor:  "SyntaxError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "fn-syntax.js", `
					try { new target.Function("1 +"); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "FunctionConstructor/RuntimeReferenceError",
			wantRealm: wantTargetRealm,
			wantCtor:  "ReferenceError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "fn-ref.js", `
					const f = new target.Function("return undeclaredCrossRealmVar;");
					try { f(); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "FunctionConstructor/RuntimeTypeError",
			wantRealm: wantTargetRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "fn-type.js", `
					const f = new target.Function("return null.x;");
					try { f(); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},

		// Cross-realm Proxy internal methods: ECMA-262 10.5 Proxy internal methods do not
		// switch the running execution context, so revoked-proxy, non-callable trap, and
		// invariant-violation TypeErrors are created in callerRealm.
		{
			name:      "Proxy/InvariantViolation",
			wantRealm: wantCallerRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				p, err := runScriptInRealm(ctx, target, "proxy.js", `
					const obj = Object.defineProperty({}, "x", {
						value: 1,
						writable: false,
						configurable: false,
					});
					new Proxy(obj, { get() { return 2; } });
				`)
				if err != nil {
					t.Fatal(err)
				}
				if err := caller.Global().Set(ctx, "proxy", p); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "trigger-proxy.js", `
					try { proxy.x; null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "Proxy/NonCallableTrap",
			wantRealm: wantCallerRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				p, err := runScriptInRealm(ctx, target, "proxy-trap.js", `
					new Proxy({}, { get: 42 });
				`)
				if err != nil {
					t.Fatal(err)
				}
				if err := caller.Global().Set(ctx, "proxy", p); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "trigger-proxy-trap.js", `
					try { proxy.x; null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "Proxy/Revoked",
			wantRealm: wantCallerRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				p, err := runScriptInRealm(ctx, target, "proxy-revoked.js", `
					const { proxy, revoke } = Proxy.revocable({}, {});
					revoke();
					proxy;
				`)
				if err != nil {
					t.Fatal(err)
				}
				if err := caller.Global().Set(ctx, "proxy", p); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "trigger-proxy-revoked.js", `
					try { proxy.x; null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},

		// Cross-realm Function.prototype.{call,apply} and Reflect.{apply,construct}:
		// ECMA-262 built-in functions execute in their own [[Realm]] (targetRealm).
		{
			name:      "FunctionPrototypeCall/NonCallable",
			wantRealm: wantTargetRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "call-noncallable.js", `
					try { target.Function.prototype.call.call(123); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "FunctionPrototypeApply/NonCallable",
			wantRealm: wantTargetRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "apply-noncallable.js", `
					try { target.Function.prototype.apply.call(123, null, []); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "FunctionPrototypeApply/InvalidArgList",
			wantRealm: wantTargetRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "apply-badargs.js", `
					try { target.Function.prototype.apply.call(() => {}, null, 123); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "ReflectApply/NonCallable",
			wantRealm: wantTargetRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "reflect-apply-noncallable.js", `
					try { target.Reflect.apply(123, null, []); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "ReflectApply/InvalidArgList",
			wantRealm: wantTargetRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "reflect-apply-badargs.js", `
					try { target.Reflect.apply(() => {}, null, 123); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "ReflectConstruct/NonConstructor",
			wantRealm: wantTargetRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "reflect-construct-nonctor.js", `
					try { target.Reflect.construct(() => {}, []); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "ReflectConstruct/NonConstructorNewTarget",
			wantRealm: wantTargetRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "reflect-construct-badnewtarget.js", `
					try { target.Reflect.construct(function() {}, [], () => {}); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "ReflectConstruct/InvalidArgList",
			wantRealm: wantTargetRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				if err := caller.Global().Set(ctx, "target", target.Global()); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "reflect-construct-badargs.js", `
					try { target.Reflect.construct(function() {}, 123); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},

		// Host Go callbacks and *ekuma.ScriptError crossing between callerRealm and targetRealm.
		{
			name:      "HostCallback/TargetFuncPlainGoErrorCalledFromCaller",
			wantRealm: wantTargetRealm,
			wantCtor:  "Error",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				fn := target.FuncOf("fail", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					return nil, errors.New("host failure")
				})
				if err := caller.Global().Set(ctx, "hostFail", fn); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "host-target-err.js", `
					try { hostFail(); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "HostCallback/CallerFuncPlainGoErrorCalledFromTarget",
			wantRealm: wantCallerRealm,
			wantCtor:  "Error",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				fn := caller.FuncOf("fail", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					return nil, errors.New("host failure")
				})
				if err := target.Global().Set(ctx, "hostFail", fn); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, target, "host-caller-err.js", `
					try { hostFail(); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "HostCallback/ScriptErrorPreservesTargetOrigin",
			wantRealm: wantTargetRealm,
			wantCtor:  "RangeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				targetErr, err := runScriptInRealm(ctx, target, "make-err.js", `new RangeError("from target")`)
				if err != nil {
					t.Fatal(err)
				}
				fn := caller.FuncOf("throwTargetErr", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					return nil, &ekuma.ScriptError{
						Value: targetErr,
					}
				})
				if err := caller.Global().Set(ctx, "throwTargetErr", fn); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "catch-script-err.js", `
					try { throwTargetErr(); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
		{
			name:      "HostCallback/ScriptErrorPreservesCallerOrigin",
			wantRealm: wantCallerRealm,
			wantCtor:  "TypeError",
			run: func(t *testing.T, _ *ekuma.VM, caller, target *ekuma.Realm) ekuma.Value {
				callerErr, err := runScriptInRealm(ctx, caller, "make-err.js", `new TypeError("from caller")`)
				if err != nil {
					t.Fatal(err)
				}
				fn := target.FuncOf("throwCallerErr", func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
					return nil, &ekuma.ScriptError{
						Value: callerErr,
					}
				})
				if err := caller.Global().Set(ctx, "throwCallerErr", fn); err != nil {
					t.Fatal(err)
				}
				v, err := runScriptInRealm(ctx, caller, "catch-caller-script-err.js", `
					try { throwCallerErr(); null; } catch (e) { e; }
				`)
				if err != nil {
					t.Fatal(err)
				}
				return v
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var vm ekuma.VM
			caller := vm.InitialRealm()
			target := vm.NewRealm()

			errVal := tc.run(t, &vm, caller, target)
			want := caller
			if tc.wantRealm == wantTargetRealm {
				want = target
			}
			assertErrorRealmAndType(t, ctx, errVal, want, tc.wantCtor)
		})
	}
}

func TestShadowRealmIsolationContract(t *testing.T) {
	ctx := t.Context()

	t.Run("BoundaryErrorsBelongToCallerRealm", func(t *testing.T) {
		cases := []struct {
			name     string
			wantCtor string
			run      func(t *testing.T, vm *ekuma.VM, caller *ekuma.Realm) ekuma.Value
		}{
			{
				name:     "Evaluate/NonPrimitiveReturn",
				wantCtor: "TypeError",
				run: func(t *testing.T, _ *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					v, err := runScriptInRealm(ctx, caller, "eval-obj.js", `
						const sr = new ShadowRealm();
						try { sr.evaluate("({ secret: 1 })"); null; } catch (e) { e; }
					`)
					if err != nil {
						t.Fatal(err)
					}
					return v
				},
			},
			{
				name:     "Evaluate/SyntaxError",
				wantCtor: "SyntaxError",
				run: func(t *testing.T, _ *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					v, err := runScriptInRealm(ctx, caller, "eval-syntax.js", `
						const sr = new ShadowRealm();
						try { sr.evaluate("1 +"); null; } catch (e) { e; }
					`)
					if err != nil {
						t.Fatal(err)
					}
					return v
				},
			},
			{
				name:     "Evaluate/ThrownObject",
				wantCtor: "TypeError",
				run: func(t *testing.T, _ *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					v, err := runScriptInRealm(ctx, caller, "eval-throw-obj.js", `
						const sr = new ShadowRealm();
						try { sr.evaluate("throw { secret: 1 }"); null; } catch (e) { e; }
					`)
					if err != nil {
						t.Fatal(err)
					}
					return v
				},
			},
			{
				name:     "Evaluate/ThrownShadowError",
				wantCtor: "TypeError",
				run: func(t *testing.T, _ *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					v, err := runScriptInRealm(ctx, caller, "eval-throw-err.js", `
						const sr = new ShadowRealm();
						try { sr.evaluate("throw Object.assign(new RangeError('boom'), { secret: 1 })"); null; } catch (e) { e; }
					`)
					if err != nil {
						t.Fatal(err)
					}
					return v
				},
			},
			{
				name:     "ImportValue/MissingExport",
				wantCtor: "TypeError",
				run: func(t *testing.T, vm *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					vm.SetModuleLoader(func(lctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
						return req.Realm.ParseModule(lctx, req.Specifier, `export const present = 1;`)
					})
					p, err := runScriptInRealm(ctx, caller, "import-missing.js", `
						new ShadowRealm().importValue("mod", "missing");
					`)
					if err != nil {
						t.Fatal(err)
					}
					st, reason := p.PromiseState()
					if st != ekuma.PromiseRejected {
						t.Fatalf("promise state = %v, want rejected", st)
					}
					return reason
				},
			},
			{
				name:     "ImportValue/NonPrimitiveExport",
				wantCtor: "TypeError",
				run: func(t *testing.T, vm *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					vm.SetModuleLoader(func(lctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
						return req.Realm.ParseModule(lctx, req.Specifier, `export const obj = { secret: 1 };`)
					})
					p, err := runScriptInRealm(ctx, caller, "import-obj.js", `
						new ShadowRealm().importValue("mod", "obj");
					`)
					if err != nil {
						t.Fatal(err)
					}
					st, reason := p.PromiseState()
					if st != ekuma.PromiseRejected {
						t.Fatalf("promise state = %v, want rejected", st)
					}
					return reason
				},
			},
			{
				name:     "ImportValue/ModuleThrowsObject",
				wantCtor: "TypeError",
				run: func(t *testing.T, vm *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					vm.SetModuleLoader(func(lctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
						return req.Realm.ParseModule(lctx, req.Specifier, `throw { secret: 1 }; export const x = 1;`)
					})
					p, err := runScriptInRealm(ctx, caller, "import-throw.js", `
						new ShadowRealm().importValue("mod", "x");
					`)
					if err != nil {
						t.Fatal(err)
					}
					st, reason := p.PromiseState()
					if st != ekuma.PromiseRejected {
						t.Fatalf("promise state = %v, want rejected", st)
					}
					return reason
				},
			},
			{
				name:     "ImportValue/LoaderReturnsOuterModule",
				wantCtor: "TypeError",
				run: func(t *testing.T, vm *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					outerMod, err := caller.ParseModule(ctx, "outer.mjs", `export const x = 1;`)
					if err != nil {
						t.Fatal(err)
					}
					vm.SetModuleLoader(func(_ context.Context, _ ekuma.ModuleRequest) (*ekuma.Module, error) {
						return outerMod, nil
					})
					p, err := runScriptInRealm(ctx, caller, "import-outer-mod.js", `
						new ShadowRealm().importValue("outer", "x");
					`)
					if err != nil {
						t.Fatal(err)
					}
					st, reason := p.PromiseState()
					if st != ekuma.PromiseRejected {
						t.Fatalf("promise state = %v, want rejected", st)
					}
					return reason
				},
			},
			{
				name:     "ImportValue/LoaderReturnsNonPrimitiveScriptError",
				wantCtor: "TypeError",
				run: func(t *testing.T, vm *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					outerObj := caller.ValueOf(map[string]any{
						"secret": 1,
					})
					vm.SetModuleLoader(func(_ context.Context, _ ekuma.ModuleRequest) (*ekuma.Module, error) {
						return nil, &ekuma.ScriptError{
							Value: outerObj,
						}
					})
					p, err := runScriptInRealm(ctx, caller, "import-outer-err.js", `
						new ShadowRealm().importValue("mod", "x");
					`)
					if err != nil {
						t.Fatal(err)
					}
					st, reason := p.PromiseState()
					if st != ekuma.PromiseRejected {
						t.Fatalf("promise state = %v, want rejected", st)
					}
					return reason
				},
			},
			{
				name:     "WrappedCallable/NonPrimitiveArgument",
				wantCtor: "TypeError",
				run: func(t *testing.T, _ *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					v, err := runScriptInRealm(ctx, caller, "wrap-arg.js", `
						const f = new ShadowRealm().evaluate("x => x");
						try { f({ secret: 1 }); null; } catch (e) { e; }
					`)
					if err != nil {
						t.Fatal(err)
					}
					return v
				},
			},
			{
				name:     "WrappedCallable/NonPrimitiveReturn",
				wantCtor: "TypeError",
				run: func(t *testing.T, _ *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					v, err := runScriptInRealm(ctx, caller, "wrap-ret.js", `
						const f = new ShadowRealm().evaluate("() => ({ secret: 1 })");
						try { f(); null; } catch (e) { e; }
					`)
					if err != nil {
						t.Fatal(err)
					}
					return v
				},
			},
			{
				name:     "WrappedCallable/ThrownObject",
				wantCtor: "TypeError",
				run: func(t *testing.T, _ *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					v, err := runScriptInRealm(ctx, caller, "wrap-throw.js", `
						const f = new ShadowRealm().evaluate("() => { throw { secret: 1 }; }");
						try { f(); null; } catch (e) { e; }
					`)
					if err != nil {
						t.Fatal(err)
					}
					return v
				},
			},
			{
				name:     "WrappedCallable/ConstructWithNew",
				wantCtor: "TypeError",
				run: func(t *testing.T, _ *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					v, err := runScriptInRealm(ctx, caller, "wrap-new.js", `
						const f = new ShadowRealm().evaluate("function C() {} C");
						try { new f(); null; } catch (e) { e; }
					`)
					if err != nil {
						t.Fatal(err)
					}
					return v
				},
			},
			{
				name:     "WrappedCallable/ShadowCallbackPassingObjectToCaller",
				wantCtor: "TypeError",
				run: func(t *testing.T, _ *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					v, err := runScriptInRealm(ctx, caller, "wrap-cb.js", `
						let leaked = false;
						const f = new ShadowRealm().evaluate("cb => cb({ secret: 1 })");
						let caught = null;
						try { f(() => { leaked = true; }); } catch (e) { caught = e; }
						if (leaked) throw new Error("caller callback received ShadowRealm object");
						caught;
					`)
					if err != nil {
						t.Fatal(err)
					}
					return v
				},
			},
			{
				name:     "OuterDynamicImport/LoaderReturnsShadowModule",
				wantCtor: "TypeError",
				run: func(t *testing.T, vm *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					var shadowMod *ekuma.Module
					vm.SetModuleLoader(func(lctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
						if req.Specifier == "seed" {
							m, err := req.Realm.ParseModule(lctx, "seed.mjs", `export const ok = 1;`)
							if err != nil {
								return nil, err
							}
							shadowMod = m
							return m, nil
						}
						return shadowMod, nil
					})
					if _, err := runScriptInRealm(ctx, caller, "seed.js", `new ShadowRealm().importValue("seed", "ok")`); err != nil {
						t.Fatal(err)
					}
					p, err := runScriptInRealm(ctx, caller, "outer-import-shadow.js", `import("shadow")`)
					if err != nil {
						t.Fatal(err)
					}
					st, reason := p.PromiseState()
					if st != ekuma.PromiseRejected {
						t.Fatalf("promise state = %v, want rejected", st)
					}
					return reason
				},
			},
			{
				name:     "OuterDynamicImport/LoaderReturnsShadowScriptError",
				wantCtor: "TypeError",
				run: func(t *testing.T, vm *ekuma.VM, caller *ekuma.Realm) ekuma.Value {
					var shadowSecret ekuma.Value
					vm.SetModuleLoader(func(lctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
						if req.Specifier == "seed" {
							shadowSecret = req.Realm.ValueOf(map[string]any{
								"secret": 1,
							})
							return req.Realm.ParseModule(lctx, "seed.mjs", `export const ok = 1;`)
						}
						return nil, &ekuma.ScriptError{
							Value: shadowSecret,
						}
					})
					if _, err := runScriptInRealm(ctx, caller, "seed.js", `new ShadowRealm().importValue("seed", "ok")`); err != nil {
						t.Fatal(err)
					}
					p, err := runScriptInRealm(ctx, caller, "outer-import-shadow-err.js", `import("shadow-err")`)
					if err != nil {
						t.Fatal(err)
					}
					st, reason := p.PromiseState()
					if st != ekuma.PromiseRejected {
						t.Fatalf("promise state = %v, want rejected", st)
					}
					return reason
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var vm ekuma.VM
				caller := vm.InitialRealm()
				errVal := tc.run(t, &vm, caller)
				assertErrorRealmAndType(t, ctx, errVal, caller, tc.wantCtor)

				// Confirm no object payload leaked onto the boundary error.
				secretVal, err := errVal.Get(ctx, "secret")
				if err != nil {
					t.Fatalf("errVal.Get(secret): %v", err)
				}
				if secretVal.Type() != ekuma.TypeUndefined {
					t.Errorf("errVal.secret = %v, want undefined", secretVal)
				}
			})
		}
	})

	t.Run("HostAPIRefusesCrossShadowRealmObjects", func(t *testing.T) {
		var vm ekuma.VM
		caller := vm.InitialRealm()
		var shadow *ekuma.Realm
		vm.SetModuleLoader(func(lctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
			shadow = req.Realm
			return req.Realm.ParseModule(lctx, req.Specifier, `export const ok = 1;`)
		})
		if _, err := runScriptInRealm(ctx, caller, "seed.js", `new ShadowRealm().importValue("seed", "ok")`); err != nil {
			t.Fatal(err)
		}
		if shadow == nil {
			t.Fatal("ShadowRealm was not captured")
		}
		callerObj := caller.ValueOf(map[string]any{
			"secret": 1,
		})
		shadowObj := shadow.ValueOf(map[string]any{
			"secret": 2,
		})

		if p := recoverHostPanic(func() { shadow.ValueOf(callerObj) }); p == nil {
			t.Error("shadow.ValueOf(callerObj): expected panic")
		}
		if p := recoverHostPanic(func() { caller.ValueOf(shadowObj) }); p == nil {
			t.Error("caller.ValueOf(shadowObj): expected panic")
		}
		// Idle pre-execution panics must leave the VM usable.
		v, err := runScriptInRealm(ctx, caller, "usable.js", `1 + 2`)
		if err != nil {
			t.Fatalf("VM became unusable after pre-execution panic: %v", err)
		}
		if v.Int() != 3 {
			t.Errorf("usable check = %d, want 3", v.Int())
		}
	})
}

func TestCrossRealmErrorDoesNotRetainDisposableRealm(t *testing.T) {
	ctx := t.Context()

	t.Run("DisposableRealm", func(t *testing.T) {
		var vm ekuma.VM
		caller := vm.InitialRealm()

		trigger := func() weak.Pointer[ekuma.Realm] {
			disposable := vm.NewRealm()
			weakRealm := weak.Make(disposable)

			if err := caller.Global().Set(ctx, "tmpTarget", disposable.Global()); err != nil {
				t.Fatal(err)
			}
			errVal, err := runScriptInRealm(ctx, caller, "trigger.js", `
				(() => {
					const t = globalThis.tmpTarget;
					delete globalThis.tmpTarget;
					try { new t.Function("1 +"); return null; } catch (e) { return e; }
				})()
			`)
			if err != nil {
				t.Fatal(err)
			}
			if got := ekuma.ObjectCreationRealm(errVal); got != disposable {
				t.Errorf("ObjectCreationRealm(err) = %p, want disposable %p", got, disposable)
			}
			return weakRealm
		}

		weakRealm := trigger()
		runtime.GC()
		runtime.GC()
		if weakRealm.Value() != nil {
			t.Error("disposable realm was retained after cross-realm error was dropped")
		}
	})

	t.Run("DisposableShadowRealm", func(t *testing.T) {
		var vm ekuma.VM
		caller := vm.InitialRealm()

		trigger := func() weak.Pointer[ekuma.Realm] {
			var weakShadow weak.Pointer[ekuma.Realm]
			vm.SetModuleLoader(func(lctx context.Context, req ekuma.ModuleRequest) (*ekuma.Module, error) {
				weakShadow = weak.Make(req.Realm)
				return req.Realm.ParseModule(lctx, req.Specifier, `export const obj = { secret: 1 };`)
			})
			_, err := runScriptInRealm(ctx, caller, "shadow-trigger.js", `
				(() => {
					const sr = new ShadowRealm();
					try { sr.evaluate("throw { secret: 1 }"); } catch (e) {
						if (!(e instanceof TypeError)) throw new Error("expected TypeError");
					}
					sr.importValue("mod", "obj").catch(e => {
						if (!(e instanceof TypeError)) throw new Error("expected TypeError");
					});
				})()
			`)
			if err != nil {
				t.Fatal(err)
			}
			vm.SetModuleLoader(nil)
			if weakShadow == (weak.Pointer[ekuma.Realm]{}) {
				t.Fatal("ShadowRealm was not captured")
			}
			return weakShadow
		}

		weakShadow := trigger()
		runtime.GC()
		runtime.GC()
		if weakShadow.Value() != nil {
			t.Error("disposable ShadowRealm was retained after boundary error was dropped")
		}
	})
}

func TestCrossRealmNonTailCallAndApply(t *testing.T) {
	ctx := t.Context()

	t.Run("TypeErrorRealm", func(t *testing.T) {
		cases := []struct {
			name        string
			runInTarget bool
			src         string
		}{
			{
				name: "ApplyRevokedProxy",
				src: `
					const rev = Proxy.revocable(() => {}, {});
					rev.revoke();
					let err = null;
					try { target.Function.prototype.apply.call(rev.proxy, null, []); } catch (e) { err = e; }
					err;
				`,
			},
			{
				name: "CallRevokedProxy",
				src: `
					const rev = Proxy.revocable(() => {}, {});
					rev.revoke();
					let err = null;
					try { target.Function.prototype.call.call(rev.proxy, null); } catch (e) { err = e; }
					err;
				`,
			},
			{
				name: "ApplyNonCallableApplyTrap",
				src: `
					const p = new Proxy(() => {}, { apply: 42 });
					let err = null;
					try { target.Function.prototype.apply.call(p, null, []); } catch (e) { err = e; }
					err;
				`,
			},
			{
				name: "CallNonCallableApplyTrap",
				src: `
					const p = new Proxy(() => {}, { apply: 42 });
					let err = null;
					try { target.Function.prototype.call.call(p, null, 1); } catch (e) { err = e; }
					err;
				`,
			},
			{
				name: "ApplyBound0RevokedProxy",
				src: `
					const rev = Proxy.revocable(() => {}, {});
					const b = rev.proxy.bind(null);
					rev.revoke();
					let err = null;
					try { target.Function.prototype.apply.call(b, null, []); } catch (e) { err = e; }
					err;
				`,
			},
			{
				name: "CallBound0RevokedProxy",
				src: `
					const rev = Proxy.revocable(() => {}, {});
					const b = rev.proxy.bind(null);
					rev.revoke();
					let err = null;
					try { target.Function.prototype.call.call(b, null); } catch (e) { err = e; }
					err;
				`,
			},
			{
				name: "ApplyBound1RevokedProxy",
				src: `
					const rev = Proxy.revocable(() => {}, {});
					const b = rev.proxy.bind(null, 1);
					rev.revoke();
					let err = null;
					try { target.Function.prototype.apply.call(b, null, [2]); } catch (e) { err = e; }
					err;
				`,
			},
			{
				name: "CallBound1RevokedProxy",
				src: `
					const rev = Proxy.revocable(() => {}, {});
					const b = rev.proxy.bind(null, 1);
					rev.revoke();
					let err = null;
					try { target.Function.prototype.call.call(b, null, 2); } catch (e) { err = e; }
					err;
				`,
			},
			{
				name: "ApplyBound0NonCallableTrap",
				src: `
					const p = new Proxy(() => {}, { apply: 42 });
					const b = p.bind(null);
					let err = null;
					try { target.Function.prototype.apply.call(b, null, []); } catch (e) { err = e; }
					err;
				`,
			},
			{
				name: "CallBound1NonCallableTrap",
				src: `
					const p = new Proxy(() => {}, { apply: 42 });
					const b = p.bind(null, 1);
					let err = null;
					try { target.Function.prototype.call.call(b, null, 2); } catch (e) { err = e; }
					err;
				`,
			},
			{
				name: "ChainedCallToCrossRealmApply",
				src: `
					const rev = Proxy.revocable(() => {}, {});
					rev.revoke();
					let err = null;
					try { Function.prototype.call.call(target.Function.prototype.apply, rev.proxy, null, []); } catch (e) { err = e; }
					err;
				`,
			},
			{
				name:        "ReverseDirectionApplyRevokedProxy",
				runInTarget: true,
				src: `
					const rev = Proxy.revocable(() => {}, {});
					rev.revoke();
					let err = null;
					try { caller.Function.prototype.apply.call(rev.proxy, null, []); } catch (e) { err = e; }
					err;
				`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var vm ekuma.VM
				r1 := vm.InitialRealm()
				r2 := vm.NewRealm()
				if err := r1.Global().Set(ctx, "target", r2.Global()); err != nil {
					t.Fatal(err)
				}
				if err := r2.Global().Set(ctx, "caller", r1.Global()); err != nil {
					t.Fatal(err)
				}
				execRealm, wantRealm := r1, r2
				if tc.runInTarget {
					execRealm, wantRealm = r2, r1
				}
				v, err := runScriptInRealm(ctx, execRealm, tc.name+".js", tc.src)
				if err != nil {
					t.Fatal(err)
				}
				assertErrorRealmAndType(t, ctx, v, wantRealm, "TypeError")
			})
		}
	})

	t.Run("ProxyApplyTrapArgArrayRealm", func(t *testing.T) {
		cases := []struct {
			name string
			src  string
		}{
			{
				name: "ApplyDirectProxy",
				src: `
					let seen = null;
					const p = new Proxy(() => {}, { apply(_t, _this, args) { seen = args; } });
					target.Function.prototype.apply.call(p, null, [1, 2]);
					seen;
				`,
			},
			{
				name: "CallDirectProxy",
				src: `
					let seen = null;
					const p = new Proxy(() => {}, { apply(_t, _this, args) { seen = args; } });
					target.Function.prototype.call.call(p, null, 1, 2);
					seen;
				`,
			},
			{
				name: "ApplyBound0Proxy",
				src: `
					let seen = null;
					const p = new Proxy(() => {}, { apply(_t, _this, args) { seen = args; } });
					const b = p.bind(null);
					target.Function.prototype.apply.call(b, null, [1, 2]);
					seen;
				`,
			},
			{
				name: "CallBound0Proxy",
				src: `
					let seen = null;
					const p = new Proxy(() => {}, { apply(_t, _this, args) { seen = args; } });
					const b = p.bind(null);
					target.Function.prototype.call.call(b, null, 1, 2);
					seen;
				`,
			},
			{
				name: "ApplyBound1Proxy",
				src: `
					let seen = null;
					const p = new Proxy(() => {}, { apply(_t, _this, args) { seen = args; } });
					const b = p.bind(null, 0);
					target.Function.prototype.apply.call(b, null, [1, 2]);
					seen;
				`,
			},
			{
				name: "CallBound1Proxy",
				src: `
					let seen = null;
					const p = new Proxy(() => {}, { apply(_t, _this, args) { seen = args; } });
					const b = p.bind(null, 0);
					target.Function.prototype.call.call(b, null, 1, 2);
					seen;
				`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var vm ekuma.VM
				r1 := vm.InitialRealm()
				r2 := vm.NewRealm()
				if err := r1.Global().Set(ctx, "target", r2.Global()); err != nil {
					t.Fatal(err)
				}
				argArray, err := runScriptInRealm(ctx, r1, tc.name+".js", tc.src)
				if err != nil {
					t.Fatal(err)
				}
				assertErrorRealmAndType(t, ctx, argArray, r2, "Array")
				r1Array, err := r1.Global().Get(ctx, "Array")
				if err != nil {
					t.Fatal(err)
				}
				inR1, err := argArray.InstanceOf(ctx, r1Array)
				if err != nil {
					t.Fatal(err)
				}
				if inR1 {
					t.Error("argArray is unexpectedly an instance of r1.Array")
				}
			})
		}
	})
}
