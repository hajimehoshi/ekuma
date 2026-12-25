// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"runtime"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
)

func TestTailArrayLikeNoLargeAllocation(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	// Warm up script compilation/runtime before measuring allocations.
	evalTestScript(t, cx, "warmup.js", `
		function noop() {}
		function tailApply(arg) {
			"use strict";
			return noop.apply(null, arg);
		}
		function tailReflect(arg) {
			"use strict";
			return Reflect.apply(noop, null, arg);
		}
		tailApply({ length: 0 });
		tailReflect({ length: 0 });
	`)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	v := evalTestScript(t, cx, "run.js", `
		function run(fn) {
			try {
				fn({ length: 1 << 24, get 0() { throw "boom"; } });
			} catch (e) {
				return e;
			}
			return "no throw";
		}
		run(tailApply) + "|" + run(tailReflect);
	`)
	runtime.ReadMemStats(&after)

	if got := v.String(); got != "boom|boom" {
		t.Fatalf("got %q, want %q", got, "boom|boom")
	}
	if delta := after.TotalAlloc - before.TotalAlloc; delta > 16<<20 {
		t.Errorf("TotalAlloc delta = %d bytes, want <= %d (tailArrayLike must cap initial slice capacity)", delta, 16<<20)
	}
}

func TestTailCallFrameLifetime(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	// A top-level host call returns and throws from a tail call to a native function.
	fnVal := evalTestScript(t, cx, "top_native.js", `
		(function topTailNative(mode) {
			"use strict";
			if (mode === "ok") {
				return Math.max(3, 9);
			}
			if (mode === "err") {
				return Error("top");
			}
			return Function.prototype.apply.call(123, null, []);
		})
	`)
	res, err := cx.HostCall(fnVal, value.Undefined, []value.Value{cx.HostString("ok", engine.PanicOnOverflow)})
	if err != nil {
		t.Fatalf("topTailNative(ok): %v", err)
	}
	if !res.IsNumber() || res.Number() != 9 {
		t.Errorf("topTailNative(ok) = %v, want 9", res)
	}
	errVal, err := cx.HostCall(fnVal, value.Undefined, []value.Value{cx.HostString("err", engine.PanicOnOverflow)})
	if err != nil {
		t.Fatalf("topTailNative(err): %v", err)
	}
	stackVal, err := cx.HostGet(errVal, cx.HostString("stack", engine.PanicOnOverflow))
	if err != nil {
		t.Fatalf("get stack: %v", err)
	}
	if strings.Contains(string(stackVal.String()), "topTailNative") {
		t.Errorf("topTailNative(err).stack contains topTailNative:\n%s", stackVal.String())
	}
	if _, err := cx.HostCall(fnVal, value.Undefined, []value.Value{cx.HostString("throw", engine.PanicOnOverflow)}); err == nil {
		t.Errorf("topTailNative(throw) did not return an error")
	}
}

func TestCrossRealmTailCall(t *testing.T) {
	cxA, _ := engine.NewExecutionContext(nil)
	builtin.Install(cxA)
	cxB := cxA.CreateRealm(builtin.Install)

	if err := cxA.HostSet(value.ObjectValue(cxA.Global()), cxA.HostString("realmB", engine.PanicOnOverflow), value.ObjectValue(cxB.Global())); err != nil {
		t.Fatalf("set realmB: %v", err)
	}

	// A direct host call from realm A into realm B's strict tail-caller.
	tailFromB := evalTestScript(t, cxB, "tail_from_b.js", `
		(function tailFromB(p) { "use strict"; return p(10, 20); })
	`)
	proxyFromB := evalTestScript(t, cxA, "proxy_for_top.js", `
		globalThis.topSeenArgs = null;
		new realmB.Proxy(function() {}, {
			apply(target, thisArg, argArray) {
				globalThis.topSeenArgs = argArray;
				return argArray.length;
			},
		});
	`)
	res, err := cxA.HostCall(tailFromB, value.Undefined, []value.Value{proxyFromB})
	if err != nil {
		t.Fatalf("HostCall(tailFromB, proxy): %v", err)
	}
	if !res.IsNumber() || res.Number() != 2 {
		t.Errorf("HostCall(tailFromB, proxy) = %v, want 2", res)
	}
	okVal := evalTestScript(t, cxA, "check_top_args.js", `
		Object.getPrototypeOf(globalThis.topSeenArgs) === realmB.Array.prototype && (globalThis.topSeenArgs instanceof realmB.Array) && !(globalThis.topSeenArgs instanceof Array)
	`)
	if !okVal.IsBool() || !value.ToBoolean(okVal) {
		t.Errorf("top-level host tail call into Proxy created argArray in wrong realm")
	}

	revokedProxy := evalTestScript(t, cxA, "revoked_for_top.js", `
		const r = realmB.Proxy.revocable(function() {}, {});
		r.revoke();
		r.proxy;
	`)
	_, err = cxA.HostCall(tailFromB, value.Undefined, []value.Value{revokedProxy})
	if err == nil {
		t.Errorf("HostCall(tailFromB, revokedProxy) did not return an error")
	}
}
