// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"math/big"
	"testing"

	"github.com/hajimehoshi/ekuma"
)

func TestValueProxy(t *testing.T) {
	ctx := t.Context()

	t.Run("OrdinaryCallableConstructible", func(t *testing.T) {
		cases := []struct {
			name      string
			targetSrc string
			wantType  ekuma.Type
		}{
			{
				name:      "OrdinaryObject",
				targetSrc: `({ a: 1 })`,
				wantType:  ekuma.TypeObject,
			},
			{
				name:      "Callable",
				targetSrc: `(() => 42)`,
				wantType:  ekuma.TypeFunction,
			},
			{
				name:      "Constructible",
				targetSrc: `(class C {})`,
				wantType:  ekuma.TypeFunction,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var vm ekuma.VM
				pair, err := runScript(ctx, &vm, tc.name, `(() => {
					const target = `+tc.targetSrc+`;
					const proxy = new Proxy(target, {});
					return { target, proxy };
				})()`)
				if err != nil {
					t.Fatalf("runScript: %v", err)
				}
				origTarget, err := pair.Get(ctx, "target")
				if err != nil {
					t.Fatalf("Get target: %v", err)
				}
				proxy, err := pair.Get(ctx, "proxy")
				if err != nil {
					t.Fatalf("Get proxy: %v", err)
				}

				if got := proxy.Type(); got != tc.wantType {
					t.Errorf("proxy.Type() = %v, want %v", got, tc.wantType)
				}
				if !proxy.IsProxy() {
					t.Errorf("proxy.IsProxy() = false, want true")
				}
				gotTarget, ok := proxy.ProxyTarget()
				if !ok {
					t.Errorf("proxy.ProxyTarget() ok = false, want true")
				}
				if !gotTarget.Equal(origTarget) {
					t.Errorf("proxy.ProxyTarget() did not equal original target")
				}
			})
		}
	})

	t.Run("Revocable", func(t *testing.T) {
		var vm ekuma.VM
		obj, err := runScript(ctx, &vm, "revocable.js", `(() => {
			const target = { x: 1 };
			const r = Proxy.revocable(target, {});
			return { target, proxy: r.proxy, revoke: r.revoke };
		})()`)
		if err != nil {
			t.Fatalf("runScript: %v", err)
		}
		origTarget, err := obj.Get(ctx, "target")
		if err != nil {
			t.Fatalf("Get target: %v", err)
		}
		proxy, err := obj.Get(ctx, "proxy")
		if err != nil {
			t.Fatalf("Get proxy: %v", err)
		}
		revoke, err := obj.Get(ctx, "revoke")
		if err != nil {
			t.Fatalf("Get revoke: %v", err)
		}

		if !proxy.IsProxy() {
			t.Errorf("before revoke: IsProxy() = false, want true")
		}
		gotTarget, ok := proxy.ProxyTarget()
		if !ok || !gotTarget.Equal(origTarget) {
			t.Errorf("before revoke: ProxyTarget() = (%v, %v), want original target, true", gotTarget, ok)
		}

		if _, err := revoke.Invoke(ctx); err != nil {
			t.Fatalf("revoke(): %v", err)
		}

		if !proxy.IsProxy() {
			t.Errorf("after revoke: IsProxy() = false, want true")
		}
		revokedTarget, ok := proxy.ProxyTarget()
		if ok || !revokedTarget.IsUndefined() {
			t.Errorf("after revoke: ProxyTarget() = (%v, %v), want (undefined, false)", revokedTarget, ok)
		}
	})

	t.Run("NestedSingleUnwrap", func(t *testing.T) {
		var vm ekuma.VM
		obj, err := runScript(ctx, &vm, "nested.js", `(() => {
			const leaf = { leaf: true };
			const inner = new Proxy(leaf, {});
			const outer = new Proxy(inner, {});
			return { leaf, inner, outer };
		})()`)
		if err != nil {
			t.Fatalf("runScript: %v", err)
		}
		leaf, err := obj.Get(ctx, "leaf")
		if err != nil {
			t.Fatalf("Get leaf: %v", err)
		}
		inner, err := obj.Get(ctx, "inner")
		if err != nil {
			t.Fatalf("Get inner: %v", err)
		}
		outer, err := obj.Get(ctx, "outer")
		if err != nil {
			t.Fatalf("Get outer: %v", err)
		}

		first, ok := outer.ProxyTarget()
		if !ok || !first.Equal(inner) {
			t.Errorf("outer.ProxyTarget() = (%v, %v), want inner, true", first, ok)
		}
		if !first.IsProxy() {
			t.Errorf("outer.ProxyTarget().IsProxy() = false, want true")
		}
		second, ok := first.ProxyTarget()
		if !ok || !second.Equal(leaf) {
			t.Errorf("inner.ProxyTarget() = (%v, %v), want leaf, true", second, ok)
		}
		if second.IsProxy() {
			t.Errorf("leaf.IsProxy() = true, want false")
		}
	})

	t.Run("NoTrapExecution", func(t *testing.T) {
		var vm ekuma.VM
		obj, err := runScript(ctx, &vm, "traps.js", `(() => {
			let trapCalls = 0;
			const target = { ok: true };
			const handler = new Proxy({}, {
				get() {
					trapCalls++;
					throw new Error("trap must not run");
				},
			});
			const proxy = new Proxy(target, handler);
			return { target, proxy, count: () => trapCalls };
		})()`)
		if err != nil {
			t.Fatalf("runScript: %v", err)
		}
		target, err := obj.Get(ctx, "target")
		if err != nil {
			t.Fatalf("Get target: %v", err)
		}
		proxy, err := obj.Get(ctx, "proxy")
		if err != nil {
			t.Fatalf("Get proxy: %v", err)
		}
		countFn, err := obj.Get(ctx, "count")
		if err != nil {
			t.Fatalf("Get count: %v", err)
		}

		if !proxy.IsProxy() {
			t.Errorf("IsProxy() = false, want true")
		}
		got, ok := proxy.ProxyTarget()
		if !ok || !got.Equal(target) {
			t.Errorf("ProxyTarget() = (%v, %v), want target, true", got, ok)
		}
		countVal, err := countFn.Invoke(ctx)
		if err != nil {
			t.Fatalf("count(): %v", err)
		}
		if gotCount := countVal.Int(); gotCount != 0 {
			t.Errorf("trapCalls = %d, want 0", gotCount)
		}
	})

	t.Run("NonProxyValues", func(t *testing.T) {
		var vm ekuma.VM
		sym, err := runScript(ctx, &vm, "sym.js", `Symbol("s")`)
		if err != nil {
			t.Fatalf("Symbol: %v", err)
		}
		plainObj, err := runScript(ctx, &vm, "obj.js", `({})`)
		if err != nil {
			t.Fatalf("object: %v", err)
		}
		arr, err := runScript(ctx, &vm, "arr.js", `[1, 2]`)
		if err != nil {
			t.Fatalf("array: %v", err)
		}
		fn, err := runScript(ctx, &vm, "fn.js", `(() => {})`)
		if err != nil {
			t.Fatalf("function: %v", err)
		}
		p, _ := vm.NewPromise()

		cases := []struct {
			name string
			val  ekuma.Value
		}{
			{
				name: "Undefined",
				val:  ekuma.Undefined(),
			},
			{
				name: "Null",
				val:  ekuma.Null(),
			},
			{
				name: "Boolean",
				val:  vm.ValueOf(true),
			},
			{
				name: "Number",
				val:  vm.ValueOf(42),
			},
			{
				name: "String",
				val:  vm.ValueOf("hello"),
			},
			{
				name: "Symbol",
				val:  sym,
			},
			{
				name: "BigInt",
				val:  vm.ValueOf(big.NewInt(99)),
			},
			{
				name: "Object",
				val:  plainObj,
			},
			{
				name: "Array",
				val:  arr,
			},
			{
				name: "Function",
				val:  fn,
			},
			{
				name: "Promise",
				val:  p,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if tc.val.IsProxy() {
					t.Errorf("IsProxy() = true, want false")
				}
				recovered := recoverHostPanic(func() {
					_, _ = tc.val.ProxyTarget()
				})
				ve, ok := recovered.(*ekuma.ValueError)
				if !ok {
					t.Errorf("ProxyTarget() panic = %T (%v), want *ekuma.ValueError", recovered, recovered)
					return
				}
				if ve.Method != "Value.ProxyTarget" {
					t.Errorf("ValueError.Method = %q, want %q", ve.Method, "Value.ProxyTarget")
				}
				if ve.Type != tc.val.Type() {
					t.Errorf("ValueError.Type = %v, want %v", ve.Type, tc.val.Type())
				}
			})
		}
	})

	t.Run("CrossRealm", func(t *testing.T) {
		var vm ekuma.VM
		realmA := vm.InitialRealm()
		realmB := vm.NewRealm()

		objCtorA, err := realmA.Global().Get(ctx, "Object")
		if err != nil {
			t.Fatalf("realmA Object: %v", err)
		}
		objCtorB, err := realmB.Global().Get(ctx, "Object")
		if err != nil {
			t.Fatalf("realmB Object: %v", err)
		}

		proxyCtorA, err := realmA.Global().Get(ctx, "Proxy")
		if err != nil {
			t.Fatalf("realmA Proxy: %v", err)
		}
		proxyCtorB, err := realmB.Global().Get(ctx, "Proxy")
		if err != nil {
			t.Fatalf("realmB Proxy: %v", err)
		}

		cases := []struct {
			name             string
			proxyCtor        ekuma.Value
			targetRealm      *ekuma.Realm
			wantTargetCtor   ekuma.Value
			wantOtherObjCtor ekuma.Value
		}{
			{
				name:             "ProxyInA_TargetInB",
				proxyCtor:        proxyCtorA,
				targetRealm:      realmB,
				wantTargetCtor:   objCtorB,
				wantOtherObjCtor: objCtorA,
			},
			{
				name:             "ProxyInB_TargetInA",
				proxyCtor:        proxyCtorB,
				targetRealm:      realmA,
				wantTargetCtor:   objCtorA,
				wantOtherObjCtor: objCtorB,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				target, err := runScriptInRealm(ctx, tc.targetRealm, "target.js", `({})`)
				if err != nil {
					t.Fatalf("create target: %v", err)
				}
				handler := tc.targetRealm.ValueOf(map[string]any{})
				proxy, err := tc.proxyCtor.New(ctx, target, handler)
				if err != nil {
					t.Fatalf("new Proxy: %v", err)
				}
				if !proxy.IsProxy() {
					t.Errorf("IsProxy() = false, want true")
				}
				gotTarget, ok := proxy.ProxyTarget()
				if !ok || !gotTarget.Equal(target) {
					t.Fatalf("ProxyTarget() = (%v, %v), want target, true", gotTarget, ok)
				}

				// Value.Set converts Go maps in the receiver's realm, verifying gotTarget
				// retained its own creation realm rather than the Proxy's realm.
				if err := gotTarget.Set(ctx, "probe", map[string]any{"k": 1}); err != nil {
					t.Fatalf("Set probe: %v", err)
				}
				probe, err := gotTarget.Get(ctx, "probe")
				if err != nil {
					t.Fatalf("Get probe: %v", err)
				}
				if isTargetRealm, err := probe.InstanceOf(ctx, tc.wantTargetCtor); err != nil || !isTargetRealm {
					t.Errorf("probe instanceof targetRealm.Object = %v, %v, want true, nil", isTargetRealm, err)
				}
				if isOtherRealm, err := probe.InstanceOf(ctx, tc.wantOtherObjCtor); err != nil || isOtherRealm {
					t.Errorf("probe instanceof otherRealm.Object = %v, %v, want false, nil", isOtherRealm, err)
				}
			})
		}
	})
}
