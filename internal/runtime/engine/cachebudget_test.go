// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
)

func TestCompiledCacheBudget(t *testing.T) {
	engine.CheckCompiledCacheBudgetOversizedAndDelete(t)
	engine.CheckCompiledCacheBudgetNoDuplicates(t)
	engine.CheckCompiledCacheBudgetCompactsDeadEntries(t)
}

func TestLazyRegExpCacheBudget(t *testing.T) {
	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "lazy.js", `var f = new Function("return () => /a{1000}/")();`)
	before := engine.CompiledCacheBytes(cx)
	evalHelperTestScript(t, cx, "run.js", "f()")
	after := engine.CompiledCacheBytes(cx)
	if after <= before {
		t.Errorf("cache charge after lazy compilation = %d, want more than %d", after, before)
	}
	evalHelperTestScript(t, cx, "again.js", "f()")
	if got := engine.CompiledCacheBytes(cx); got != after {
		t.Errorf("cache bytes after reuse = %d, want %d", got, after)
	}
	evalHelperTestScript(t, cx, "large.js", `(0, eval)("/" + "(a|b)".repeat(5000) + "/")`)
	if got := engine.EvalCacheLen(cx); got != 0 {
		t.Errorf("eval cache retained %d oversized entries", got)
	}
}

func TestDynamicCacheFilenameBudget(t *testing.T) {
	cx := newTestContext(t)
	if _, err := runScript(cx, strings.Repeat("x", 513<<10), `new Function("return 1"); (0, eval)("1")`); err != nil {
		t.Fatal(err)
	}
	if got := engine.CompiledCacheBytes(cx); got != 0 {
		t.Errorf("cached %d bytes for oversized script filename", got)
	}
}
