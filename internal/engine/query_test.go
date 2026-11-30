// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/engine"
)

func TestQueryOfMissingKeyNotInterned(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query string
	}{
		{
			name:  "get",
			query: `o[k]`,
		},
		{
			name:  "in",
			query: `k in o`,
		},
		{
			name:  "Object.hasOwn",
			query: `Object.hasOwn(o, k)`,
		},
		{
			name:  "hasOwnProperty",
			query: `o.hasOwnProperty(k)`,
		},
		{
			name:  "Reflect.has",
			query: `Reflect.has(o, k)`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			if _, err := runScript(cx, "warm", `o = {}; var k = "warm"; `+tc.query); err != nil {
				t.Fatalf("runScript: %v", err)
			}
			before := engine.InternedCount(cx)
			if _, err := runScript(cx, "query", `
				o = {};
				for (let i = 0; i < 10000; i++) {
					const k = "k" + i;
					`+tc.query+`;
				}
			`); err != nil {
				t.Fatalf("runScript: %v", err)
			}
			if got := engine.InternedCount(cx); got != before {
				t.Errorf("got %d interned strings, want %d", got, before)
			}
		})
	}
}
