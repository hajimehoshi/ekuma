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

func TestRequestKeyAllocPolling(t *testing.T) {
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
		var key string
		polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
			key = engine.RequestKeyForTest(engine.PollerOf(cx), req)
		})
		if key == "" {
			t.Error("requestKey returned empty string")
		}
		if polls == 0 {
			t.Error("polls = 0, want > 0")
		}
	})

	t.Run("Interrupt", func(t *testing.T) {
		cx, host := engine.NewExecutionContext(nil)
		cause := errors.New("requestKey poll budget")
		var gotErr error
		polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
			defer func() {
				if r := recover(); r != nil {
					gotErr = cx.RecoverInterrupt(r)
				}
			}()
			_ = engine.RequestKeyForTest(engine.PollerOf(cx), req)
		})
		if !errors.Is(gotErr, cause) {
			t.Errorf("requestKey interrupt error = %v (polls=%d), want %v", gotErr, polls, cause)
		}
	})
}
