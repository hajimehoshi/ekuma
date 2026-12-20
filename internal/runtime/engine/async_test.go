// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"runtime"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func TestAsyncGeneratorReleasesConsumedRequestValue(t *testing.T) {
	t.Run("DirectNextWhileAwaiting", func(t *testing.T) {
		cx := newTestContext(t)
		var wp weak.Pointer[heap.Object]
		func() {
			v := evalHelperTestScript(t, cx, "ag-direct.js", `
				const gate = Promise.withResolvers();
				async function* gen() {
					await gate.promise;
					yield 1;
				}
				const g = gen();
				let payload = { big: new Array(1024) };
				g.next(payload);
				var out = payload;
				payload = null;
				out
			`)
			wp = weak.Make(v.Object())
			evalHelperTestScript(t, cx, "clear.js", "out = null")
		}()
		for {
			ran, err := cx.RunJobs()
			if err != nil {
				t.Fatal(err)
			}
			if !ran {
				break
			}
		}
		for range 10 {
			runtime.GC()
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("suspended async generator retained consumed .next() payload")
		}
		runtime.KeepAlive(cx)
	})

	t.Run("QueuedNextConsumedAcrossAwait", func(t *testing.T) {
		cx := newTestContext(t)
		var wp weak.Pointer[heap.Object]
		func() {
			v := evalHelperTestScript(t, cx, "ag-queued.js", `
				const gate1 = Promise.withResolvers();
				const gate2 = Promise.withResolvers();
				async function* gen() {
					await gate1.promise;
					yield 1;
					{ let t0 = 0, t1 = 0, t2 = 0; void (t0 + t1 + t2); }
					await gate2.promise;
					yield 2;
				}
				const g = gen();
				g.next();
				let payload = { big: new Array(1024) };
				// Queued while g is awaiting gate1.
				g.next(payload);
				var out = payload;
				payload = null;
				gate1.resolve();
				out
			`)
			wp = weak.Make(v.Object())
			evalHelperTestScript(t, cx, "clear.js", "out = null")
		}()
		for {
			ran, err := cx.RunJobs()
			if err != nil {
				t.Fatal(err)
			}
			if !ran {
				break
			}
		}
		for range 10 {
			runtime.GC()
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("suspended async generator retained queued .next() payload after consumption")
		}
		runtime.KeepAlive(cx)
	})

	t.Run("ThrowPayloadNotRetainedInResumeReg", func(t *testing.T) {
		cx := newTestContext(t)
		var wp weak.Pointer[heap.Object]
		func() {
			v := evalHelperTestScript(t, cx, "ag-throw.js", `
				const gate = Promise.withResolvers();
				async function* gen() {
					try {
						let a = 1, b = 2, c = yield 1;
						void (a + b + c);
					} catch {}
					{ let t0 = 0; void t0; }
					await gate.promise;
					yield 2;
				}
				const g = gen();
				g.next();
				let payload = { big: new Array(1024) };
				g.throw(payload);
				var out = payload;
				payload = null;
				out
			`)
			wp = weak.Make(v.Object())
			evalHelperTestScript(t, cx, "clear.js", "out = null")
		}()
		for {
			ran, err := cx.RunJobs()
			if err != nil {
				t.Fatal(err)
			}
			if !ran {
				break
			}
		}
		for range 10 {
			runtime.GC()
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("suspended async generator retained .throw() payload in resume register")
		}
		runtime.KeepAlive(cx)
	})
}
