// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func TestIsProxyAndProxyTargetOf(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)

	// Internal global proxy must not be reported as a JavaScript Proxy,
	// either while attached or after detachment.
	globalProxy := cx.InstallGlobalProxy(nil, nil, false)
	if engine.IsProxy(globalProxy) {
		t.Errorf("IsProxy(attached global proxy) = true, want false")
	}
	cx.DetachGlobalProxy()
	if engine.IsProxy(globalProxy) {
		t.Errorf("IsProxy(detached global proxy) = true, want false")
	}

	// Normal JavaScript Proxy.
	target := heap.ObjectValue(cx.NewOrdinaryObject())
	handler := heap.ObjectValue(cx.NewOrdinaryObject())
	proxyObj := cx.ProxyCreate(target, handler)
	proxy := heap.ObjectValue(proxyObj)
	if !engine.IsProxy(proxy) {
		t.Errorf("IsProxy(normal proxy) = false, want true")
	}
	gotTarget, ok := engine.ProxyTargetOf(proxy)
	if !ok || gotTarget.Object() != target.Object() {
		t.Errorf("ProxyTargetOf(normal proxy) = (%v, %v), want (%v, true)", gotTarget, ok, target)
	}

	// Revoked JavaScript Proxy.
	engine.RevokeProxy(proxyObj)
	if !engine.IsProxy(proxy) {
		t.Errorf("IsProxy(revoked proxy) = false, want true")
	}
	revokedTarget, ok := engine.ProxyTargetOf(proxy)
	if ok || !revokedTarget.IsUndefined() {
		t.Errorf("ProxyTargetOf(revoked proxy) = (%v, %v), want (undefined, false)", revokedTarget, ok)
	}
}
