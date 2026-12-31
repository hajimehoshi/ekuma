// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"runtime"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
)

func TestArrayFromAsyncReleasesStateAfterSettlement(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "AsyncIterableResolve",
			src: `
				(() => {
					const payload = { tag: "payload" };
					const thisArg = { tag: "thisArg" };
					const mapper = function(v) { return v; };
					const iter = {
						i: 0,
						next() {
							if (this.i < 2) {
								this.i++;
								return Promise.resolve({ done: false, value: this.i });
							}
							return Promise.resolve({ done: true, value: undefined });
						}
					};
					const iterable = {
						payload,
						[Symbol.asyncIterator]() { return iter; }
					};
					track(payload, thisArg, mapper, iter, iterable);
					globalThis.settled = Array.fromAsync(iterable, mapper, thisArg).then((arr) => {
						track(arr);
						return arr.length;
					});
				})();
			`,
		},
		{
			name: "AsyncIterableCloseAndReject",
			src: `
				(() => {
					const payload = { tag: "payload" };
					const thisArg = { tag: "thisArg" };
					const mapper = function() { throw new Error("boom"); };
					const iter = {
						next() { return Promise.resolve({ done: false, value: 1 }); },
						return() { return Promise.resolve({ done: true, value: undefined }); }
					};
					const iterable = {
						payload,
						[Symbol.asyncIterator]() { return iter; }
					};
					track(payload, thisArg, mapper, iter, iterable);
					globalThis.settled = Array.fromAsync(iterable, mapper, thisArg).catch(() => "caught");
				})();
			`,
		},
		{
			name: "ArrayLikeResolve",
			src: `
				(() => {
					const thisArg = { tag: "thisArg" };
					const mapper = function(v) { return v + 1; };
					const arrayLike = { length: 2, 0: Promise.resolve(1), 1: Promise.resolve(2) };
					track(thisArg, mapper, arrayLike);
					globalThis.settled = Array.fromAsync(arrayLike, mapper, thisArg).then((arr) => {
						track(arr);
						return arr.length;
					});
				})();
			`,
		},
		{
			name: "ArrayLikeReject",
			src: `
				(() => {
					const thisArg = { tag: "thisArg" };
					const mapper = function() { throw new Error("boom"); };
					const arrayLike = { length: 2, 0: Promise.resolve(1), 1: Promise.resolve(2) };
					track(thisArg, mapper, arrayLike);
					globalThis.settled = Array.fromAsync(arrayLike, mapper, thisArg).catch(() => "caught");
				})();
			`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)

			var tracked []weak.Pointer[value.Object]
			track := cx.NewFunction("track", func(cx *engine.ExecutionContext, _ value.Value, args []value.Value) value.Value {
				for _, a := range args {
					if a.IsObject() {
						tracked = append(tracked, weak.Make(a.Object()))
					}
				}
				return value.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.HostString("track", engine.PanicOnOverflow), track); err != nil {
				t.Fatal(err)
			}

			evalBuiltinScript(t, cx, tc.name+".js", tc.src)
			if _, err := cx.RunJobs(); err != nil {
				t.Fatalf("RunJobs: %v", err)
			}
			// Clear the settled promise reference so only retained fromAsync state could keep objects alive.
			evalBuiltinScript(t, cx, "clear.js", `delete globalThis.settled;`)

			if len(tracked) == 0 {
				t.Fatal("no objects tracked")
			}

			allCollected := false
			for range 20 {
				runtime.GC()
				alive := 0
				for _, wp := range tracked {
					if wp.Value() != nil {
						alive++
					}
				}
				if alive == 0 {
					allCollected = true
					break
				}
			}
			if !allCollected {
				alive := 0
				for _, wp := range tracked {
					if wp.Value() != nil {
						alive++
					}
				}
				t.Errorf("%s: %d of %d tracked objects still live after Array.fromAsync settlement", tc.name, alive, len(tracked))
			}
			runtime.KeepAlive(cx)
		})
	}
}
