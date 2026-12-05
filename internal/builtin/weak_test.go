// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
)

func TestWeakMapGetOrInsertComputedValidation(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	evalTestScript(t, cx, "weakmap_get_or_insert_computed.js", `(() => {
		let called = false;
		let caught = null;
		try {
			new WeakMap().getOrInsertComputed(1, () => {
				called = true;
			});
		} catch (e) {
			caught = e;
		}
		if (!(caught instanceof TypeError)) {
			throw new Error("expected TypeError for invalid weak map key");
		}
		if (called) {
			throw new Error("callback should not run for invalid weak map key");
		}

		caught = null;
		try {
			new WeakMap().getOrInsertComputed(1, null);
		} catch (e) {
			caught = e;
		}
		if (!(caught instanceof TypeError)) {
			throw new Error("expected TypeError for invalid key and non-callable callback");
		}

		const wm = new WeakMap();
		const k = {};
		wm.set(k, 42);
		caught = null;
		try {
			wm.getOrInsertComputed(k, null);
		} catch (e) {
			caught = e;
		}
		if (!(caught instanceof TypeError)) {
			throw new Error("expected TypeError for non-callable callback even when key exists");
		}
	})()`)
}
