// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestQuietBigIntAccumulation(t *testing.T) {
	if !engine.ValidateExec {
		t.Skip("requires instruction tracing")
	}
	cx := newTestContext(t)
	f, err := runScript(cx, "quiet-bigint.js", `
		function accumulate(initial) {
			let term = initial, sum = 1n << 64n;
			for (let i = 0; i < 8; i++) {
				sum += term * term;
				term += 1n;
			}
			return sum;
		}
		accumulate;
	`)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	engine.TraceQuietMultiplications(f, &count)
	if _, err := runScript(cx, "quiet-bigint-calls.js", `
		accumulate(1n << 27n);
		accumulate(1n << 123n);
	`); err != nil {
		t.Fatal(err)
	}
	if got, want := count, 14; got != want {
		t.Errorf("annotated multiplies in execQuiet: got %d, want %d", got, want)
	}
}

func TestRequireCoercibleTiers(t *testing.T) {
	tiers := []struct {
		name string
		tier uint8
	}{
		{
			name: "quiet",
			tier: engine.ExecTierQuiet,
		},
		{
			name: "slow",
			tier: engine.ExecTierSlow,
		},
	}

	const src = `
		function plain(v) {
			const {} = v;
			const { ...rest } = v;
			return typeof rest;
		}
		function* gen(v) {
			const {} = v;
			const { ...rest } = v;
			yield typeof rest;
		}
		function checkThrows(fn, v) {
			try {
				fn(v);
				return false;
			} catch (e) {
				return e instanceof TypeError;
			}
		}
		plain({}) === "object" &&
		plain(42) === "object" &&
		plain("hi") === "object" &&
		gen({}).next().value === "object" &&
		gen(42).next().value === "object" &&
		gen("hi").next().value === "object" &&
		checkThrows(plain, null) &&
		checkThrows(plain, undefined) &&
		checkThrows(v => gen(v).next(), null) &&
		checkThrows(v => gen(v).next(), undefined);
	`

	for _, tc := range tiers {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			engine.SetExecTier(cx, tc.tier)
			v, err := runScript(cx, "require_coercible_"+tc.name+".js", src)
			if err != nil {
				t.Fatalf("runScript: %v", err)
			}
			if !v.IsBool() || !storage.ToBoolean(v) {
				t.Errorf("tier %s: got %v, want true", tc.name, v)
			}
		})
	}
}
