// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"runtime"
	"strings"
	"testing"
	"unsafe"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestEvalAndShadowRealmDoNotPinGoBackingString(t *testing.T) {
	t.Run("Eval", func(t *testing.T) {
		cx := newTestContext(t)
		var wp weak.Pointer[byte]
		func() {
			big := strings.Repeat(" ", 1<<20) + "(() => 'ok')"
			wp = weak.Make(unsafe.StringData(big))
			tiny := big[1<<20:]
			g := cx.GlobalObject().Object()
			cx.Define(g, cx.Intern("evalSrc"), cx.NewString(wtf8.String(tiny)), heap.FlagsData)
			evalHelperTestScript(t, cx, "eval-slice.js", `
				var kept = eval(evalSrc);
				evalSrc = null;
			`)
		}()
		for range 10 {
			runtime.GC()
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("eval pinned the large Go backing buffer of a tiny string slice")
		}
		if got := string(cx.ToString(evalHelperTestScript(t, cx, "call.js", "kept()"))); got != "ok" {
			t.Errorf("kept() = %q, want %q", got, "ok")
		}
	})

	t.Run("ShadowRealmEvaluate", func(t *testing.T) {
		cx := newTestContext(t)
		var wp weak.Pointer[byte]
		func() {
			big := strings.Repeat(" ", 1<<20) + "(() => 'ok')"
			wp = weak.Make(unsafe.StringData(big))
			tiny := big[1<<20:]
			g := cx.GlobalObject().Object()
			cx.Define(g, cx.Intern("evalSrc"), cx.NewString(wtf8.String(tiny)), heap.FlagsData)
			evalHelperTestScript(t, cx, "sr-slice.js", `
				var sr = new ShadowRealm();
				var kept = sr.evaluate(evalSrc);
				evalSrc = null;
			`)
		}()
		for range 10 {
			runtime.GC()
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("ShadowRealm.prototype.evaluate pinned the large Go backing buffer of a tiny string slice")
		}
		if got := string(cx.ToString(evalHelperTestScript(t, cx, "call.js", "kept()"))); got != "ok" {
			t.Errorf("kept() = %q, want %q", got, "ok")
		}
	})
}

func TestClosureCapturesActiveScriptOrModule(t *testing.T) {
	cx := newTestContext(t)
	other := cx.CreateRealm(builtin.Install)

	// Create factory functions with [[ScriptOrModule]] == null in other via EvalInRealm.
	var factory heap.Value
	ok := false
	cx.Run(func() {
		factory, ok = cx.EvalInRealm(other.RealmRef(), cx.HostString(`
			(() => ({
				makeDirect() { return () => import("./dep.mjs"); },
				makeNested() { return () => () => import("./dep.mjs"); },
				makeDirectEval() { return () => eval('import("./dep.mjs")'); },
			}))()
		`, true))
	})
	if !ok {
		t.Fatal("EvalInRealm failed to create factory")
	}

	g := cx.GlobalObject().Object()
	cx.Define(g, cx.Intern("factory"), factory, heap.FlagsData)
	other.Run(func() {
		other.Define(other.GlobalObject().Object(), other.Intern("factory"), factory, heap.FlagsData)
	})

	var calls []string
	var mods []*engine.Module
	cx.SetHostLoadImportedModule(func(callCx *engine.ExecutionContext, _ *engine.Module, file string, refCx *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
		realmTag := "other"
		if refCx == cx {
			realmTag = "main"
		}
		calls = append(calls, realmTag+":"+file+":"+string(req.Specifier))
		if string(req.Specifier) == "./fail.mjs" {
			return nil, nil
		}
		m, err := refCx.ParseModule(nil, file+"->"+string(req.Specifier), `export const tag = `+`"`+realmTag+":"+file+`";`, nil)
		if err != nil {
			return nil, err
		}
		mods = append(mods, m)
		return m, nil
	})

	// Capture closures while s1.js (main realm) and s2.js (other realm) are active.
	innerMain := evalHelperTestScript(t, cx, "s1.js", `({
		direct: factory.makeDirect(),
		nested: factory.makeNested()(),
		directEval: factory.makeDirectEval(),
	})`)
	var innerOther heap.Value
	other.Run(func() {
		innerOther = evalHelperTestScript(t, other, "s2.js", `factory.makeDirect()`)
	})

	// Call the captured closures from a third script s3.js so neither s1.js nor s2.js is on the stack.
	cx.Define(g, cx.Intern("innerMain"), innerMain, heap.FlagsData)
	cx.Define(g, cx.Intern("innerOther"), innerOther, heap.FlagsData)
	evalHelperTestScript(t, cx, "s3.js", `
		var results = [];
		Promise.all([
			innerMain.direct(),
			innerMain.nested(),
			innerMain.directEval(),
			innerOther(),
		]).then(nsList => {
			results = nsList.map(ns => ns.tag);
		});
	`)

	got := string(cx.ToString(evalHelperTestScript(t, cx, "check.js", `results.join(",")`)))
	want := "main:s1.js,main:s1.js,main:s1.js,other:s2.js"
	if got != want {
		t.Errorf("dynamic import tags = %q, want %q", got, want)
	}
	// s1.js should only invoke the host loader once (cached for direct, nested, and directEval).
	if len(calls) != 2 {
		t.Errorf("host loader calls = %v (len %d), want 2 (1 for s1.js, 1 for s2.js)", calls, len(calls))
	}

	// Verify referrer capture and error realm when loader fails: failMain captures s1-fail.js
	// (main realm) and failOther captures s2-fail.js (other realm), while both execute import()
	// in other realm so both reject with other realm's TypeError.
	calls = nil
	var failFactory heap.Value
	cx.Run(func() {
		failFactory, ok = cx.EvalInRealm(other.RealmRef(), cx.HostString(`(() => () => () => import("./fail.mjs"))()`, true))
	})
	if !ok {
		t.Fatal("EvalInRealm failed to create failFactory")
	}
	cx.Define(g, cx.Intern("failFactory"), failFactory, heap.FlagsData)
	other.Run(func() {
		other.Define(other.GlobalObject().Object(), other.Intern("failFactory"), failFactory, heap.FlagsData)
	})
	failMain := evalHelperTestScript(t, cx, "s1-fail.js", `failFactory()`)
	var failOther heap.Value
	other.Run(func() {
		failOther = evalHelperTestScript(t, other, "s2-fail.js", `failFactory()`)
	})
	cx.Define(g, cx.Intern("failMain"), failMain, heap.FlagsData)
	cx.Define(g, cx.Intern("failOther"), failOther, heap.FlagsData)
	var otherTypeError heap.Value
	other.Run(func() {
		otherTypeError = other.Get(other.GlobalObject().Object(), heap.NamedKey(other.Intern("TypeError")))
	})
	cx.Define(g, cx.Intern("OtherTypeError"), otherTypeError, heap.FlagsData)
	evalHelperTestScript(t, cx, "check-err.js", `
		var errChecks = [];
		Promise.all([
			failMain().catch(e => errChecks.push(e instanceof OtherTypeError ? "main-ok" : "main-bad")),
			failOther().catch(e => errChecks.push(e instanceof OtherTypeError ? "other-ok" : "other-bad")),
		]);
	`)
	if got := string(cx.ToString(evalHelperTestScript(t, cx, "check-err-res.js", `errChecks.join(",")`))); got != "main-ok,other-ok" {
		t.Errorf("error realm checks = %q, want %q", got, "main-ok,other-ok")
	}
	if got := strings.Join(calls, ","); got != "main:s1-fail.js:./fail.mjs,other:s2-fail.js:./fail.mjs" {
		t.Errorf("failed import loader calls = %q, want %q", got, "main:s1-fail.js:./fail.mjs,other:s2-fail.js:./fail.mjs")
	}
	_ = mods
}

func TestCrossRealmModuleLoadErrorRealm(t *testing.T) {
	cases := []struct {
		name      string
		wantCtor  string
		setupLoad func(t *testing.T, cx, other *engine.ExecutionContext, modB *engine.Module)
	}{
		{
			name:     "missing loader",
			wantCtor: "TypeError",
			setupLoad: func(t *testing.T, cx, _ *engine.ExecutionContext, modB *engine.Module) {
				cx.SetHostLoadImportedModule(func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
					if string(req.Specifier) == "./b.mjs" {
						// Clear loader before loadModuleGraph loads modB's dependency.
						cx.SetHostLoadImportedModule(nil)
						return modB, nil
					}
					return nil, nil
				})
			},
		},
		{
			name:     "host error",
			wantCtor: "Error",
			setupLoad: func(_ *testing.T, cx, _ *engine.ExecutionContext, modB *engine.Module) {
				cx.SetHostLoadImportedModule(func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
					if string(req.Specifier) == "./b.mjs" {
						return modB, nil
					}
					return nil, errors.New("load failed")
				})
			},
		},
		{
			name:     "host syntax error",
			wantCtor: "SyntaxError",
			setupLoad: func(_ *testing.T, cx, _ *engine.ExecutionContext, modB *engine.Module) {
				cx.SetHostLoadImportedModule(func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
					if string(req.Specifier) == "./b.mjs" {
						return modB, nil
					}
					return nil, &engine.SyntaxError{
						File:    "dep.mjs",
						Line:    1,
						Column:  1,
						Message: "bad syntax",
					}
				})
			},
		},
		{
			name:     "nil module",
			wantCtor: "TypeError",
			setupLoad: func(_ *testing.T, cx, _ *engine.ExecutionContext, modB *engine.Module) {
				cx.SetHostLoadImportedModule(func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
					if string(req.Specifier) == "./b.mjs" {
						return modB, nil
					}
					return nil, nil
				})
			},
		},
		{
			name:     "shadowrealm boundary",
			wantCtor: "TypeError",
			setupLoad: func(t *testing.T, cx, other *engine.ExecutionContext, modB *engine.Module) {
				shadow := cx.CreateShadowRealm(builtin.Install)
				var shadowMod *engine.Module
				shadow.Enter(func(scx *engine.ExecutionContext) {
					var err error
					shadowMod, err = scx.ParseModule(nil, "shadow.mjs", `export const s = 1;`, nil)
					if err != nil {
						t.Fatalf("ParseModule(shadow.mjs): %v", err)
					}
				})
				cx.SetHostLoadImportedModule(func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
					if string(req.Specifier) == "./b.mjs" {
						return modB, nil
					}
					return shadowMod, nil
				})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			other := cx.CreateRealm(builtin.Install)

			var modB *engine.Module
			other.Run(func() {
				var err error
				modB, err = other.ParseModule(nil, "b.mjs", `import "./dep.mjs"; export const x = 1;`, nil)
				if err != nil {
					t.Fatalf("ParseModule(b.mjs): %v", err)
				}
			})

			tc.setupLoad(t, cx, other, modB)

			evalHelperTestScript(t, cx, "a.js", `
				globalThis.loadErr = null;
				import("./b.mjs").catch(e => { globalThis.loadErr = e; });
			`)
			got := string(cx.ToString(evalHelperTestScript(t, cx, "check.js", `
				globalThis.loadErr instanceof `+tc.wantCtor+` ? "caller-ok" : "wrong-realm:" + (globalThis.loadErr && globalThis.loadErr.name)
			`)))
			if got != "caller-ok" {
				t.Errorf("%s: got %q, want %q", tc.name, got, "caller-ok")
			}
		})
	}
}

func TestClosureScriptCapturePreservesActiveScriptOrModule(t *testing.T) {
	t.Run("indirect eval, new Function, bound eval, valueOf, getter, and microtask", func(t *testing.T) {
		cx := newTestContext(t)
		var factory heap.Value
		ok := false
		cx.Run(func() {
			factory, ok = cx.EvalInRealm(cx.RealmRef(), cx.HostString(`
				(() => {
					const runImport = () => import("./dep.mjs");
					let lastValueOfPromise;
					const valueOfObj = {
						valueOf() {
							lastValueOfPromise = runImport();
							return 1;
						},
					};
					const getterObj = {
						get p() {
							return runImport();
						},
					};
					return {
						makeIndirectEval() { return () => (0, eval)('import("./dep.mjs")'); },
						makeNewFunction() { return () => new Function('return import("./dep.mjs")')(); },
						makeBoundEval() {
							const bound = eval.bind(null, 'import("./dep.mjs")');
							return () => bound();
						},
						makeValueOf() {
							return () => {
								void (+valueOfObj);
								return lastValueOfPromise;
							};
						},
						makeGetter() { return () => getterObj.p; },
					};
				})()
			`, true))
		})
		if !ok {
			t.Fatal("EvalInRealm failed to create factory")
		}
		cx.Define(cx.GlobalObject().Object(), cx.Intern("factory"), factory, heap.FlagsData)

		var loadedFrom []string
		cx.SetHostLoadImportedModule(func(_ *engine.ExecutionContext, _ *engine.Module, file string, refCx *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
			loadedFrom = append(loadedFrom, file+":"+string(req.Specifier))
			return refCx.ParseModule(nil, "dep.mjs", `export const v = 42;`, nil)
		})

		mod, err := cx.ParseModule(nil, "origin.mjs", `
			globalThis.fromIndirectEval = factory.makeIndirectEval();
			globalThis.fromNewFunction = factory.makeNewFunction();
			globalThis.fromBoundEval = factory.makeBoundEval();
			globalThis.fromValueOf = factory.makeValueOf();
			globalThis.fromGetter = factory.makeGetter();
		`, nil)
		if err != nil {
			t.Fatalf("ParseModule: %v", err)
		}
		if err := mod.Link(); err != nil {
			t.Fatalf("Link: %v", err)
		}
		if _, err := mod.Evaluate(); err != nil {
			t.Fatalf("Evaluate: %v", err)
		}

		// Invoke from another script (other.js) and from empty-stack microtasks.
		evalHelperTestScript(t, cx, "other.js", `
			var gotFromScript = [];
			var gotFromMicrotask = [];
			Promise.all([
				globalThis.fromIndirectEval(),
				globalThis.fromNewFunction(),
				globalThis.fromBoundEval(),
				globalThis.fromValueOf(),
				globalThis.fromGetter(),
			]).then(list => {
				gotFromScript = list.map(ns => ns.v);
			});
			Promise.all([
				Promise.resolve().then(globalThis.fromIndirectEval),
				Promise.resolve().then(globalThis.fromNewFunction),
				Promise.resolve().then(globalThis.fromBoundEval),
				Promise.resolve().then(globalThis.fromValueOf),
				Promise.resolve().then(globalThis.fromGetter),
			]).then(list => {
				gotFromMicrotask = list.map(ns => ns.v);
			});
		`)
		if got := string(cx.ToString(evalHelperTestScript(t, cx, "check-script.js", `gotFromScript.join(",")`))); got != "42,42,42,42,42" {
			t.Errorf("gotFromScript = %q, want %q", got, "42,42,42,42,42")
		}
		if got := string(cx.ToString(evalHelperTestScript(t, cx, "check-microtask.js", `gotFromMicrotask.join(",")`))); got != "42,42,42,42,42" {
			t.Errorf("gotFromMicrotask = %q, want %q", got, "42,42,42,42,42")
		}
		if got := strings.Join(loadedFrom, ","); got != "origin.mjs:./dep.mjs" {
			t.Errorf("loadedFrom = %q, want %q", got, "origin.mjs:./dep.mjs")
		}
	})

	t.Run("ShadowRealm.evaluate closure preserves module referrer", func(t *testing.T) {
		cx := newTestContext(t)
		var loadedFrom []string
		cx.SetHostLoadImportedModule(func(_ *engine.ExecutionContext, _ *engine.Module, file string, refCx *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
			loadedFrom = append(loadedFrom, file+":"+string(req.Specifier))
			switch string(req.Specifier) {
			case "./sr-origin.mjs":
				return refCx.ParseModule(nil, "sr-origin.mjs", `
					globalThis.captured = globalThis.makeIndirectEval();
					export const ok = 1;
				`, nil)
			case "./sr-dep.mjs":
				return refCx.ParseModule(nil, "sr-dep.mjs", `export const v = 99;`, nil)
			default:
				return nil, errors.New("unexpected specifier: " + string(req.Specifier))
			}
		})

		evalHelperTestScript(t, cx, "other.js", `
			var sr = new ShadowRealm();
			sr.evaluate('globalThis.makeIndirectEval = () => () => (0, eval)("import(\\"./sr-dep.mjs\\")");');
			var srResult = 0;
			sr.importValue("./sr-origin.mjs", "ok").then(() => {
				var trigger = sr.evaluate(`+"`"+`
					() => {
						globalThis.captured().then(ns => { globalThis.depVal = ns.v; });
					}
				`+"`"+`);
				trigger();
			});
		`)
		if got := string(cx.ToString(evalHelperTestScript(t, cx, "check-sr.js", `String(sr.evaluate('globalThis.depVal'))`))); got != "99" {
			t.Errorf("depVal = %q, want %q", got, "99")
		}
		if got := strings.Join(loadedFrom, ","); got != ":./sr-origin.mjs,sr-origin.mjs:./sr-dep.mjs" {
			t.Errorf("loadedFrom = %q, want %q", got, ":./sr-origin.mjs,sr-origin.mjs:./sr-dep.mjs")
		}
	})
}

func TestClosureScriptCaptureDoesNotPinDiscardedContainers(t *testing.T) {
	t.Run("discarded Module with self-referencing closures", func(t *testing.T) {
		cx := newTestContext(t)
		var factory heap.Value
		ok := false
		cx.Run(func() {
			factory, ok = cx.EvalInRealm(cx.RealmRef(), cx.HostString(`
				(() => ({
					makeImport() { return () => import("./dep.mjs"); },
					makeEval() { return () => (0, eval)("1"); },
					makePlain() { return () => 123; },
				}))()
			`, true))
		})
		if !ok {
			t.Fatal("EvalInRealm failed to create factory")
		}
		cx.Define(cx.GlobalObject().Object(), cx.Intern("factory"), factory, heap.FlagsData)

		var wp weak.Pointer[engine.Module]
		func() {
			mod, err := cx.ParseModule(nil, "ephemeral.mjs", `
				const envClosure = factory.makeImport();
				export const exportedClosure = factory.makeEval();
				import.meta.closure = factory.makePlain();
				void envClosure;
			`, nil)
			if err != nil {
				t.Fatalf("ParseModule: %v", err)
			}
			wp = weak.Make(mod)
			if err := mod.Link(); err != nil {
				t.Fatalf("Link: %v", err)
			}
			if _, err := mod.Evaluate(); err != nil {
				t.Fatalf("Evaluate: %v", err)
			}
		}()

		for range 10 {
			runtime.GC()
			evalHelperTestScript(t, cx, "idle.js", "0")
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("discarded *Module referencing closures created inside it was retained")
		}
	})

	t.Run("discarded Script", func(t *testing.T) {
		cx := newTestContext(t)
		var factory heap.Value
		ok := false
		cx.Run(func() {
			factory, ok = cx.EvalInRealm(cx.RealmRef(), cx.HostString(`
				(() => ({
					makeImport() { return () => import("./dep.mjs"); },
				}))()
			`, true))
		})
		if !ok {
			t.Fatal("EvalInRealm failed to create factory")
		}
		cx.Define(cx.GlobalObject().Object(), cx.Intern("factory"), factory, heap.FlagsData)
		cx.SetHostLoadImportedModule(func(_ *engine.ExecutionContext, _ *engine.Module, _ string, refCx *engine.ExecutionContext, _ engine.ModuleRequest) (*engine.Module, error) {
			return refCx.ParseModule(nil, "dep.mjs", `export const v = 1;`, nil)
		})

		var wp weak.Pointer[engine.Script]
		func() {
			u, err := engine.ParseUnboundScript(nil, "ephemeral.js", `
				{
					const c = factory.makeImport();
					c();
				}
			`)
			if err != nil {
				t.Fatalf("ParseUnboundScript: %v", err)
			}
			sc := cx.BindScript(u)
			wp = weak.Make(sc)
			if _, _, err := sc.ScriptEvaluation(); err != nil {
				t.Fatalf("ScriptEvaluation: %v", err)
			}
			for {
				ran, err := cx.RunJobs()
				if err != nil {
					t.Fatalf("RunJobs: %v", err)
				}
				if !ran {
					break
				}
			}
		}()

		for range 10 {
			runtime.GC()
			evalHelperTestScript(t, cx, "idle.js", "0")
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("discarded *Script was retained")
		}
	})

	t.Run("discarded Realm", func(t *testing.T) {
		cx := newTestContext(t)
		var wp weak.Pointer[engine.ExecutionContext]
		func() {
			r := cx.CreateRealm(builtin.Install)
			wp = weak.Make(r)
			var factory heap.Value
			ok := false
			r.Run(func() {
				factory, ok = r.EvalInRealm(r.RealmRef(), r.HostString(`
					(() => ({
						makeImport() { return () => import("./dep.mjs"); },
					}))()
				`, true))
			})
			if !ok {
				t.Fatal("EvalInRealm failed in temporary realm")
			}
			r.Define(r.GlobalObject().Object(), r.Intern("factory"), factory, heap.FlagsData)
			mod, err := r.ParseModule(nil, "realm-mod.mjs", `
				globalThis.retained = factory.makeImport();
			`, nil)
			if err != nil {
				t.Fatalf("ParseModule: %v", err)
			}
			if err := mod.Link(); err != nil {
				t.Fatalf("Link: %v", err)
			}
			if _, err := mod.Evaluate(); err != nil {
				t.Fatalf("Evaluate: %v", err)
			}
		}()

		for range 10 {
			runtime.GC()
			evalHelperTestScript(t, cx, "idle.js", "0")
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("discarded Realm was retained by closure captured on its globalThis")
		}
	})

	t.Run("discarded ShadowRealm", func(t *testing.T) {
		cx := newTestContext(t)
		cx.SetHostLoadImportedModule(func(_ *engine.ExecutionContext, _ *engine.Module, _ string, refCx *engine.ExecutionContext, _ engine.ModuleRequest) (*engine.Module, error) {
			return refCx.ParseModule(nil, "sr-ephemeral.mjs", `
				globalThis.retained = globalThis.makeImport();
				import.meta.closure = globalThis.makeImport();
				export const ok = 1;
			`, nil)
		})

		var wp weak.Pointer[heap.Object]
		func() {
			v := evalHelperTestScript(t, cx, "sr-create.js", `
				(function() {
					const sr = new ShadowRealm();
					sr.evaluate('globalThis.makeImport = () => () => import("./dep.mjs");');
					sr.importValue("./sr-ephemeral.mjs", "ok");
					return sr;
				})()
			`)
			wp = weak.Make(v.Object())
		}()

		for range 10 {
			runtime.GC()
			evalHelperTestScript(t, cx, "idle.js", "0")
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("discarded ShadowRealm was retained by closures created inside it")
		}
	})
}

func TestClosureScriptCaptureBoundedInSingleEvaluate(t *testing.T) {
	cx := newTestContext(t)
	var factory heap.Value
	ok := false
	cx.Run(func() {
		factory, ok = cx.EvalInRealm(cx.RealmRef(), cx.HostString(`
			(() => ({
				makeImport() { return () => import("./dep.mjs"); },
				makeEval() { return () => (0, eval)("1"); },
			}))()
		`, true))
	})
	if !ok {
		t.Fatal("EvalInRealm failed to create factory")
	}
	g := cx.GlobalObject().Object()
	cx.Define(g, cx.Intern("factory"), factory, heap.FlagsData)

	var tracked []weak.Pointer[heap.Object]
	cx.Define(g, cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
		if len(args) > 0 && args[0].IsObject() {
			tracked = append(tracked, weak.Make(args[0].Object()))
		}
		return heap.Undefined
	}), heap.FlagsData)

	liveDuringEval := len(tracked)
	cx.Define(g, cx.Intern("checkCollected"), cx.NewFunction("checkCollected", func(_ *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		for range 10 {
			runtime.GC()
			live := 0
			for _, wp := range tracked {
				if wp.Value() != nil {
					live++
				}
			}
			liveDuringEval = live
			if live == 0 {
				break
			}
		}
		return heap.Undefined
	}), heap.FlagsData)

	mod, err := cx.ParseModule(nil, "loop.mjs", `
		let c;
		for (let i = 0; i < 16; i++) {
			c = factory.makeImport();
			track(c);
			c = factory.makeEval();
			track(c);
		}
		c = null;
		track(c);
		for (let i = 0; i < 2000; i++) {
			factory.makeImport();
			factory.makeEval();
		}
		((a, b, c, d, e, f, g, h) => {})(0, 0, 0, 0, 0, 0, 0, 0);
		checkCollected();
	`, nil)
	if err != nil {
		t.Fatalf("ParseModule: %v", err)
	}
	if err := mod.Link(); err != nil {
		t.Fatalf("Link: %v", err)
	}
	if _, err := mod.Evaluate(); err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if len(tracked) != 32 {
		t.Fatalf("tracked %d closures, want 32", len(tracked))
	}
	if liveDuringEval != 0 {
		t.Errorf("%d/%d discarded closures created during Evaluate were still live before Evaluate returned", liveDuringEval, len(tracked))
	}
}

func TestCrossRealmReentrantModuleLoadingErrorRealm(t *testing.T) {
	cx := newTestContext(t)
	other := cx.CreateRealm(builtin.Install)

	var modB *engine.Module
	other.Run(func() {
		var err error
		modB, err = other.ParseModule(nil, "b.mjs", `import "./trigger.mjs"; export const x = 1;`, nil)
		if err != nil {
			t.Fatalf("ParseModule(b.mjs): %v", err)
		}
	})

	reentered := false
	cx.SetHostLoadImportedModule(func(callCx *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
		switch string(req.Specifier) {
		case "./b.mjs":
			return modB, nil
		case "./trigger.mjs":
			if !reentered {
				reentered = true
				// Reentrantly dynamically import b.mjs from main realm (cx) while b.mjs is loading.
				evalHelperTestScript(t, cx, "reenter.js", `
					globalThis.reentrantResult = null;
					import("./b.mjs").catch(e => {
						globalThis.reentrantResult = e instanceof TypeError ? "caller-typeerror" : "wrong-realm:" + e.name;
					});
				`)
			}
			m, err := other.ParseModule(nil, "trigger.mjs", `export const y = 2;`, nil)
			return m, err
		}
		return nil, nil
	})

	if err := modB.Link(); err != nil {
		t.Fatalf("modB.Link(): %v", err)
	}
	got := string(cx.ToString(evalHelperTestScript(t, cx, "check-reentrant.js", `globalThis.reentrantResult`)))
	if got != "caller-typeerror" {
		t.Errorf("reentrant cross-realm import() error = %q, want %q", got, "caller-typeerror")
	}
}
