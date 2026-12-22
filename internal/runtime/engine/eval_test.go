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

func TestClosureScriptCaptureGatedOnEvalOrImport(t *testing.T) {
	t.Run("nested inner import and direct eval still capture active module", func(t *testing.T) {
		cx := newTestContext(t)
		var factory heap.Value
		ok := false
		cx.Run(func() {
			factory, ok = cx.EvalInRealm(cx.RealmRef(), cx.HostString(`
				(() => ({
					makeImport() { return () => () => import("./dep.mjs"); },
					makeEval() { return () => () => eval('import("./dep.mjs")'); },
				}))()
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
			globalThis.makeImport = factory.makeImport();
			globalThis.makeEval = factory.makeEval();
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

		evalHelperTestScript(t, cx, "other.js", `
			var gotValues = [];
			Promise.all([
				globalThis.makeImport()(),
				globalThis.makeEval()(),
			]).then(list => {
				gotValues = list.map(ns => ns.v);
			});
		`)
		if got := string(cx.ToString(evalHelperTestScript(t, cx, "check.js", `gotValues.join(",")`))); got != "42,42" {
			t.Errorf("gotValues = %q, want %q", got, "42,42")
		}
		if got := strings.Join(loadedFrom, ","); got != "origin.mjs:./dep.mjs" {
			t.Errorf("loadedFrom = %q, want %q", got, "origin.mjs:./dep.mjs")
		}
	})

	t.Run("plain closure does not register in closureScripts or pin module", func(t *testing.T) {
		cx := newTestContext(t)
		var factory heap.Value
		ok := false
		cx.Run(func() {
			factory, ok = cx.EvalInRealm(cx.RealmRef(), cx.HostString(`
				(() => ({
					makePlain() { return () => 123; },
					makeNestedPlain() { return () => () => 456; },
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
				globalThis.plain1 = factory.makePlain();
				globalThis.plain2 = factory.makeNestedPlain()();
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
			t.Error("plain closures without import() or direct eval pinned the referrer *Module")
		}
		if got := string(cx.ToString(evalHelperTestScript(t, cx, "call-plain.js", `plain1() + "," + plain2()`))); got != "123,456" {
			t.Errorf("plain closures returned %q, want %q", got, "123,456")
		}
	})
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
