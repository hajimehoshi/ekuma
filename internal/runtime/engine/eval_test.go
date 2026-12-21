// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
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

	// Verify error realm when loader fails: closure created during s1.js rejects with main realm's TypeError,
	// while closure created during s2.js rejects with other realm's TypeError.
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
			failMain().catch(e => errChecks.push(e instanceof TypeError ? "main-ok" : "main-bad")),
			failOther().catch(e => errChecks.push(e instanceof OtherTypeError ? "other-ok" : "other-bad")),
		]);
	`)
	if got := string(cx.ToString(evalHelperTestScript(t, cx, "check-err-res.js", `errChecks.join(",")`))); got != "main-ok,other-ok" {
		t.Errorf("error realm checks = %q, want %q", got, "main-ok,other-ok")
	}
	_ = mods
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
