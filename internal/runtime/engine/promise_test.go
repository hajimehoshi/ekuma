// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
)

func TestReusedResolvingFunctionsReleaseCombinatorStorage(t *testing.T) {
	cx := newTestContext(t)
	reject := evalHelperTestScript(t, cx, "pair.js", `
		const pair = Promise.withResolvers(), handlers = [];
		function C(executor) {
			executor(pair.resolve, pair.reject);
			return pair.promise;
		}
		C.resolve = x => x;
		function watch(n) {
			for (let i = 0; i < n; i++)
				Promise.all.call(C, [{then(resolve) { handlers.push(resolve); }}]);
		}
		watch(128);
		pair.reject
	`)
	// Fill the current allocation so the next watch compacts it. Keep the
	// first hook and one entry of the slice live through collection.
	free, peak := engine.CombinatorStorage(reject)
	evalHelperTestScript(t, cx, "drop.js", fmt.Sprintf("watch(%d); handlers.length = 2", free))
	runtime.GC()
	evalHelperTestScript(t, cx, "watch.js", "watch(1)")
	runtime.GC()
	if peak.Value() != nil {
		t.Error("reused resolving pair retained the peak combinator array")
	}
	runtime.KeepAlive(reject)
}

func TestDeferredRejectionsReleaseTailStorage(t *testing.T) {
	cx := newTestContext(t)
	cx.DeferUnhandledRejections()
	evalHelperTestScript(t, cx, "reject.js", `
		const pending = Array.from({length: 2048}, (_, i) => Promise.reject(i))
	`)
	peak := engine.RejectionStorage(cx)
	evalHelperTestScript(t, cx, "handle.js", `
		while (pending.length > 1) pending.pop().catch(() => {});
	`)
	runtime.GC()
	if peak.Value() != nil {
		t.Error("tail removals retained the peak rejection array")
	}
	if v, ok := cx.TakeUnhandledRejection(); !ok || v.Number() != 0 {
		t.Error("the first rejection was lost")
	}
}
