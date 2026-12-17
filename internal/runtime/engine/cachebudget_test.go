// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
)

func TestCompiledCacheBudget(t *testing.T) {
	engine.CheckCompiledCacheBudgetOversizedAndDelete(t)
	engine.CheckCompiledCacheBudgetNoDuplicates(t)
	engine.CheckCompiledCacheBudgetCompactsDeadEntries(t)
}
