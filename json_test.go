// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"testing"

	"github.com/hajimehoshi/ekuma"
)

func TestJSONStringifyArrayHostPanicUnderCanceledContext(t *testing.T) {
	cases := []struct {
		name   string
		script string
	}{
		{
			name: "ToJSON",
			script: `
				JSON.stringify([{ toJSON() { boom(); } }]);
			`,
		},
		{
			name: "Replacer",
			script: `
				JSON.stringify([1, 2], function(key, val) {
					if (key === "0") {
						boom();
					}
					return val;
				});
			`,
		},
		{
			name: "Getter",
			script: `
				const arr = [{}];
				Object.defineProperty(arr, 1, {
					get() { boom(); },
				});
				JSON.stringify(arr);
			`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			const wantPanic = "host boom in JSON.stringify "
			var vm ekuma.VM
			boom := ekuma.Func(func(ctx context.Context, this ekuma.Value, args []ekuma.Value) (any, error) {
				cancel()
				panic(wantPanic + tc.name)
			})
			if err := vm.Global().Set(ctx, "boom", boom); err != nil {
				t.Fatal(err)
			}

			var gotPanic any
			var evalErr error
			func() {
				defer func() { gotPanic = recover() }()
				_, evalErr = runScript(ctx, &vm, tc.name+".js", tc.script)
			}()
			if gotPanic != wantPanic+tc.name {
				t.Errorf("panic = %v (err = %v), want %q", gotPanic, evalErr, wantPanic+tc.name)
			}

			var poisoned any
			func() {
				defer func() { poisoned = recover() }()
				_, _ = runScript(t.Context(), &vm, "after.js", "1 + 1")
			}()
			if poisoned == nil {
				t.Error("VM remained usable after host panic")
			}
		})
	}
}
