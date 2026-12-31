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

	t.Run("QueuedNextBehindReturnReleasedOnDraining", func(t *testing.T) {
		cx := newTestContext(t)
		var wp weak.Pointer[heap.Object]
		func() {
			v := evalHelperTestScript(t, cx, "ag-drain-next.js", `
				const gate = Promise.withResolvers();
				const retGate = Promise.withResolvers();
				async function* gen() {
					await gate.promise;
				}
				const g = gen();
				g.next();
				var retP = g.return(retGate.promise);
				let payload = { big: new Array(1024) };
				var nextP = g.next(payload);
				var out = payload;
				payload = null;
				gate.resolve();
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
		for range 20 {
			runtime.GC()
			if wp.Value() == nil {
				break
			}
		}
		if wp.Value() != nil {
			t.Error("draining async generator retained queued .next() payload behind pending .return()")
		}
		evalHelperTestScript(t, cx, "finish.js", `
			var retRes, nextRes;
			retP.then(r => { retRes = r; });
			nextP.then(r => { nextRes = r; });
			retGate.resolve("done-val");
		`)
		for {
			ran, err := cx.RunJobs()
			if err != nil {
				t.Fatal(err)
			}
			if !ran {
				break
			}
		}
		evalHelperTestScript(t, cx, "verify.js", `
			if (!retRes || retRes.value !== "done-val" || !retRes.done) {
				throw new Error("unexpected return result");
			}
			if (!nextRes || nextRes.value !== undefined || !nextRes.done) {
				throw new Error("unexpected next result");
			}
		`)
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

func TestAsyncArrowDoesNotRetainCallReceiver(t *testing.T) {
	cases := []struct {
		name string
		call string
	}{
		{
			name: "MethodCall",
			call: `
				let recv = { big: new Array(1024), fn: arrow };
				const p = recv.fn();
				var out = recv;
				recv = null;
			`,
		},
		{
			name: "FunctionPrototypeCall",
			call: `
				let recv = { big: new Array(1024) };
				const p = arrow.call(recv);
				var out = recv;
				recv = null;
			`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			var wp weak.Pointer[heap.Object]
			func() {
				v := evalHelperTestScript(t, cx, "async-arrow-this.js", `
					const gate = Promise.withResolvers();
					const lexicalThis = { tag: "lexical" };
					function makeArrow() {
						return async () => {
							await gate.promise;
							const directThis = this;
							const evalThis = eval("this");
							const stack = new Error("boom").stack;
							return directThis === lexicalThis && evalThis === lexicalThis && typeof stack === "string" && stack.length > 0;
						};
					}
					const arrow = makeArrow.call(lexicalThis);
					`+tc.call+`
					globalThis.pending = p;
					globalThis.gate = gate;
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
				t.Errorf("suspended async arrow (%s) retained call receiver across await", tc.name)
			}

			// Verify lexical this, nested direct eval("this"), and Error.stack after resuming.
			evalHelperTestScript(t, cx, "resume.js", `
				globalThis.result = undefined;
				globalThis.pending.then(v => { globalThis.result = v; });
				globalThis.gate.resolve();
			`)
			for {
				ran, err := cx.RunJobs()
				if err != nil {
					t.Fatal(err)
				}
				if !ran {
					break
				}
			}
			got := evalHelperTestScript(t, cx, "check.js", "globalThis.result")
			if !got.IsBool() || !heap.ToBoolean(got) {
				t.Errorf("resumed async arrow (%s) result = %v, want true", tc.name, got)
			}
			runtime.KeepAlive(cx)
		})
	}
}
