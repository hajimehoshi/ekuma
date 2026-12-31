// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestModuleEvalAllocPolling(t *testing.T) {
	// Size graphs dynamically from poll.AllocLimit so they cross poll.Interval on
	// both 64-bit and 32-bit targets.
	type mapEntry struct {
		key   uintptr
		value bool
	}
	mapLimit := poll.AllocLimit[mapEntry]()
	// A chain of modules exercises frames/stack/state/seen growth; scaling by
	// pointer size keeps the count proportional to poll.AllocLimit on 32-bit targets.
	chainLen := max(256, mapLimit/int(unsafe.Sizeof(uintptr(0))))
	fanoutLen := max(256, mapLimit/int(unsafe.Sizeof(uintptr(0))))

	newModuleVM := func(t *testing.T, sources map[string]string, entryName string) (*engine.ExecutionContext, *engine.Host, *engine.Module) {
		t.Helper()
		cx, host := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		engine.SetModuleLoaderForTest(cx, func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
			spec := string(req.Specifier)
			src, ok := sources[spec]
			if !ok {
				return nil, fmt.Errorf("unknown module %q", spec)
			}
			return cx.ParseModule(nil, spec+".mjs", src, nil)
		})
		entry, err := cx.ParseModule(nil, entryName+".mjs", sources[entryName], nil)
		if err != nil {
			t.Fatalf("ParseModule(%s): %v", entryName, err)
		}
		return cx, host, entry
	}

	t.Run("DeferredChainAndReadyForSync", func(t *testing.T) {
		sources := make(map[string]string, chainLen+1)
		for i := range chainLen {
			name := fmt.Sprintf("m%d", i)
			if i == chainLen-1 {
				sources[name] = "export const v = 42;"
			} else {
				sources[name] = fmt.Sprintf("import {v as next} from %q;\nexport const v = next;\n", fmt.Sprintf("m%d", i+1))
			}
		}
		sources["entry"] = "import defer * as ns from \"m0\";\nexport const result = ns.v;\n"

		t.Run("Watchdog", func(t *testing.T) {
			_, host, entry := newModuleVM(t, sources, "entry")
			var evalErr error
			polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
				_, evalErr = entry.Evaluate()
			})
			if evalErr != nil {
				t.Errorf("Evaluate: %v", evalErr)
			}
			if polls == 0 {
				t.Error("polls = 0, want > 0")
			}
		})

		t.Run("Interrupt", func(t *testing.T) {
			_, host, entry := newModuleVM(t, sources, "entry")
			cause := errors.New("poll budget")
			var evalErr error
			polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
				_, evalErr = entry.Evaluate()
			})
			if !errors.Is(evalErr, cause) {
				t.Errorf("Evaluate error = %v (polls=%d), want %v", evalErr, polls, cause)
			}
		})
	})

	t.Run("AsyncFulfilledFanout", func(t *testing.T) {
		sources := make(map[string]string, fanoutLen+2)
		sources["gate"] = "await Promise.resolve();\nexport const v = 1;\n"
		var entrySrc strings.Builder
		for i := range fanoutLen {
			name := fmt.Sprintf("p%d", i)
			sources[name] = "import {v} from \"gate\";\nexport const x = v;\n"
			fmt.Fprintf(&entrySrc, "import {x as x%d} from %q;\n", i, name)
		}
		entrySrc.WriteString("export const done = x0;\n")
		sources["entry"] = entrySrc.String()

		t.Run("Watchdog", func(t *testing.T) {
			_, host, entry := newModuleVM(t, sources, "entry")
			var evalErr error
			polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
				if _, evalErr = entry.Evaluate(); evalErr == nil {
					_, evalErr = host.AwaitJobs()
				}
			})
			if evalErr != nil {
				t.Errorf("Evaluate/AwaitJobs: %v", evalErr)
			}
			if polls == 0 {
				t.Error("polls = 0, want > 0")
			}
		})

		t.Run("Interrupt", func(t *testing.T) {
			_, host, entry := newModuleVM(t, sources, "entry")
			cause := errors.New("poll budget")
			var evalErr error
			polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
				if _, evalErr = entry.Evaluate(); evalErr == nil {
					_, evalErr = host.AwaitJobs()
				}
			})
			if !errors.Is(evalErr, cause) {
				t.Errorf("Evaluate/AwaitJobs error = %v (polls=%d), want %v", evalErr, polls, cause)
			}
		})
	})

	t.Run("AsyncRejectedFanout", func(t *testing.T) {
		sources := make(map[string]string, fanoutLen+2)
		sources["gate"] = "await Promise.resolve();\nthrow new Error('boom');\n"
		var entrySrc strings.Builder
		for i := range fanoutLen {
			name := fmt.Sprintf("r%d", i)
			sources[name] = "import \"gate\";\nexport const x = 1;\n"
			fmt.Fprintf(&entrySrc, "import {x as x%d} from %q;\n", i, name)
		}
		entrySrc.WriteString("export const done = x0;\n")
		sources["entry"] = entrySrc.String()

		t.Run("Watchdog", func(t *testing.T) {
			_, host, entry := newModuleVM(t, sources, "entry")
			var evalErr error
			var promise heap.Value
			polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
				if promise, evalErr = entry.Evaluate(); evalErr == nil {
					_, evalErr = host.AwaitJobs()
				}
			})
			if evalErr != nil {
				t.Errorf("Evaluate/AwaitJobs: %v", evalErr)
			}
			if promise.IsUndefined() {
				t.Error("Evaluate returned undefined promise")
			}
			if polls == 0 {
				t.Error("polls = 0, want > 0")
			}
		})

		t.Run("Interrupt", func(t *testing.T) {
			_, host, entry := newModuleVM(t, sources, "entry")
			cause := errors.New("poll budget")
			var evalErr error
			polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
				if _, evalErr = entry.Evaluate(); evalErr == nil {
					_, evalErr = host.AwaitJobs()
				}
			})
			if !errors.Is(evalErr, cause) {
				t.Errorf("Evaluate/AwaitJobs error = %v (polls=%d), want %v", evalErr, polls, cause)
			}
		})
	})
}

func TestHashModuleRequestPolling(t *testing.T) {
	val := wtf8.String(strings.Repeat("v", 512))
	attrCount := max(16, (poll.AllocLimit[byte]()+1)/len(val)+4)
	attrs := make([]bytecode.ImportAttribute, attrCount)
	for i := range attrs {
		attrs[i] = bytecode.ImportAttribute{
			Key:   wtf8.String(fmt.Sprintf("k%04d", i)),
			Value: val,
		}
	}
	req := engine.ModuleRequest{
		Specifier:  wtf8.String(strings.Repeat("s", poll.AllocLimit[byte]()+1)),
		Attributes: attrs,
	}

	t.Run("Watchdog", func(t *testing.T) {
		cx, host := engine.NewExecutionContext(nil)
		var h uint64
		polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
			h = engine.HashModuleRequestForTest(engine.PollerOf(cx), req)
		})
		if h == 0 {
			t.Error("hashModuleRequest returned 0")
		}
		if polls == 0 {
			t.Error("polls = 0, want > 0")
		}
	})

	t.Run("Interrupt", func(t *testing.T) {
		cx, host := engine.NewExecutionContext(nil)
		cause := errors.New("hashModuleRequest poll budget")
		var gotErr error
		polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
			defer func() {
				if r := recover(); r != nil {
					gotErr = cx.RecoverInterrupt(r)
				}
			}()
			_ = engine.HashModuleRequestForTest(engine.PollerOf(cx), req)
		})
		if !errors.Is(gotErr, cause) {
			t.Errorf("hashModuleRequest interrupt error = %v (polls=%d), want %v", gotErr, polls, cause)
		}
	})
}

func evalScriptForPollTest(cx *engine.ExecutionContext, name, src string) (heap.Value, error) {
	u, err := engine.ParseUnboundScript(nil, cx.UnicodeVersion(), name, src)
	if err != nil {
		return heap.Undefined, err
	}
	v, _, err := cx.BindScript(u).ScriptEvaluation()
	return v, err
}

func TestLoadImportedModulePolling(t *testing.T) {
	hugeSpec := strings.Repeat("m", poll.Interval*2+17)

	newVM := func(t *testing.T) (*engine.ExecutionContext, *engine.Host, *int) {
		t.Helper()
		cx, host := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		var loads int
		engine.SetModuleLoaderForTest(cx, func(_ *engine.ExecutionContext, _ *engine.Module, _ string, _ *engine.ExecutionContext, req engine.ModuleRequest) (*engine.Module, error) {
			loads++
			if string(req.Specifier) != hugeSpec {
				return nil, fmt.Errorf("unexpected specifier len %d", len(req.Specifier))
			}
			if len(req.Attributes) > 0 && string(req.Attributes[0].Key) == "type" && string(req.Attributes[0].Value) == "json" {
				return cx.ParseModule(nil, "huge-json.mjs", "export default 'json';", nil)
			}
			return cx.ParseModule(nil, "huge.mjs", "export default 'js';", nil)
		})
		return cx, host, &loads
	}

	t.Run("SemanticsAndWatchdog", func(t *testing.T) {
		cx, host, loads := newVM(t)
		src := fmt.Sprintf(`
			const spec = %q;
			globalThis.res = Promise.all([
				import(spec),
				import(spec),
				import(spec, { with: { type: "json" } }),
			]).then(([a, b, c]) => (a === b ? "same" : "diff") + ":" + a.default + ":" + c.default);
		`, hugeSpec)
		u, err := engine.ParseUnboundScript(nil, cx.UnicodeVersion(), "dyn-import.js", src)
		if err != nil {
			t.Fatalf("ParseUnboundScript: %v", err)
		}
		script := cx.BindScript(u)
		var evalErr error
		polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
			if _, _, evalErr = script.ScriptEvaluation(); evalErr == nil {
				_, evalErr = host.AwaitJobs()
			}
		})
		if evalErr != nil {
			t.Fatalf("ScriptEvaluation/AwaitJobs: %v", evalErr)
		}
		if polls == 0 {
			t.Error("polls = 0, want > 0")
		}
		if *loads != 2 {
			t.Errorf("loader calls = %d, want 2 (cached same request, distinct attributes)", *loads)
		}
		if _, err := evalScriptForPollTest(cx, "check.js", `var out; res.then(v => { out = v; });`); err != nil {
			t.Fatalf("check.js: %v", err)
		}
		if _, err := host.AwaitJobs(); err != nil {
			t.Fatalf("AwaitJobs: %v", err)
		}
		val, err := evalScriptForPollTest(cx, "read.js", `out`)
		if err != nil {
			t.Fatalf("read.js: %v", err)
		}
		if string(val.String()) != "same:js:json" {
			t.Errorf("result = %q, want %q", val.String(), "same:js:json")
		}
	})

	t.Run("Interrupt", func(t *testing.T) {
		cx, host, _ := newVM(t)
		setup := fmt.Sprintf(`globalThis.hugeSpec = %q;`, hugeSpec)
		if _, err := evalScriptForPollTest(cx, "setup.js", setup); err != nil {
			t.Fatalf("setup: %v", err)
		}
		if _, err := evalScriptForPollTest(cx, "prime.js", `import(hugeSpec);`); err != nil {
			t.Fatalf("prime: %v", err)
		}
		if _, err := host.AwaitJobs(); err != nil {
			t.Fatalf("prime AwaitJobs: %v", err)
		}
		u, err := engine.ParseUnboundScript(nil, cx.UnicodeVersion(), "cached-import.js", `import(hugeSpec);`)
		if err != nil {
			t.Fatalf("ParseUnboundScript: %v", err)
		}
		script := cx.BindScript(u)
		cause := errors.New("loadImportedModule poll budget")
		var evalErr error
		polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
			_, _, evalErr = script.ScriptEvaluation()
		})
		if !errors.Is(evalErr, cause) {
			t.Errorf("cached import error = %v (polls=%d), want %v", evalErr, polls, cause)
		}
	})
}

func TestCodeCacheLookupPolling(t *testing.T) {
	t.Run("LargeKeyInterrupt", func(t *testing.T) {
		cx, host := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		// Body size between poll.Interval (64 KiB) and maxFuncCacheSource (128 KiB).
		body := "/*" + strings.Repeat("x", poll.Interval+1024) + "*/return 1;"
		setup := fmt.Sprintf(`globalThis.bigBody = %q; new Function(bigBody);`, body)
		if _, err := evalScriptForPollTest(cx, "setup.js", setup); err != nil {
			t.Fatalf("setup: %v", err)
		}
		u, err := engine.ParseUnboundScript(nil, cx.UnicodeVersion(), "lookup.js", `new Function(bigBody);`)
		if err != nil {
			t.Fatalf("ParseUnboundScript: %v", err)
		}
		script := cx.BindScript(u)
		cause := errors.New("code cache lookup poll budget")
		var evalErr error
		polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
			_, _, evalErr = script.ScriptEvaluation()
		})
		if !errors.Is(evalErr, cause) {
			t.Errorf("cached Function lookup error = %v (polls=%d), want %v", evalErr, polls, cause)
		}
	})

	t.Run("CumulativeMediumKeyWork", func(t *testing.T) {
		cx, host := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		// Body size between poll.WorkThreshold (1 KiB) and poll.Interval (64 KiB).
		body := "/*" + strings.Repeat("y", 16<<10) + "*/return 1;"
		setup := fmt.Sprintf(`globalThis.medBody = %q; new Function(medBody);`, body)
		if _, err := evalScriptForPollTest(cx, "setup.js", setup); err != nil {
			t.Fatalf("setup: %v", err)
		}
		u, err := engine.ParseUnboundScript(nil, cx.UnicodeVersion(), "loop.js", `
			for (let i = 0; i < 8; i++) {
				new Function(medBody);
			}
		`)
		if err != nil {
			t.Fatalf("ParseUnboundScript: %v", err)
		}
		script := cx.BindScript(u)
		var evalErr error
		polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
			_, _, evalErr = script.ScriptEvaluation()
		})
		if evalErr != nil {
			t.Errorf("loop.js: %v", evalErr)
		}
		if polls == 0 {
			t.Error("polls = 0, want > 0 for cumulative 128 KiB code-cache lookups")
		}
	})
}

func TestCompileEvalPrivateNamesPolling(t *testing.T) {
	cx, host := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	longPriv := "#" + strings.Repeat("p", poll.Interval+1024)
	setup := fmt.Sprintf(`
		class C {
			%s = 1;
			m(code) { return eval(code); }
		}
		globalThis.inst = new C();
	`, longPriv)
	if _, err := evalScriptForPollTest(cx, "setup.js", setup); err != nil {
		t.Fatalf("setup: %v", err)
	}

	t.Run("Watchdog", func(t *testing.T) {
		u, err := engine.ParseUnboundScript(nil, cx.UnicodeVersion(), "eval.js", `inst.m("1 + 1")`)
		if err != nil {
			t.Fatalf("ParseUnboundScript: %v", err)
		}
		script := cx.BindScript(u)
		var evalErr error
		polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
			_, _, evalErr = script.ScriptEvaluation()
		})
		if evalErr != nil {
			t.Errorf("eval.js: %v", evalErr)
		}
		if polls == 0 {
			t.Error("polls = 0, want > 0 for long private name in compileEval")
		}
	})

	t.Run("Interrupt", func(t *testing.T) {
		u, err := engine.ParseUnboundScript(nil, cx.UnicodeVersion(), "eval-interrupt.js", `inst.m("2 + 2")`)
		if err != nil {
			t.Fatalf("ParseUnboundScript: %v", err)
		}
		script := cx.BindScript(u)
		cause := errors.New("compileEval private name poll budget")
		var evalErr error
		polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
			_, _, evalErr = script.ScriptEvaluation()
		})
		if !errors.Is(evalErr, cause) {
			t.Errorf("compileEval interrupt error = %v (polls=%d), want %v", evalErr, polls, cause)
		}
	})
}
