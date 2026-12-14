// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/engine"
	_ "github.com/hajimehoshi/ekuma/intl"
)

func TestNativeTableHeadroom(t *testing.T) {
	count, size := engine.NativeTableUsage()
	limit := size * 3 / 4
	if count == 0 {
		t.Errorf("NativeTableUsage() count = 0, want > 0")
	}
	if count > limit {
		t.Errorf("NativeTableUsage() count = %d, want <= %d (3/4 of %d)", count, limit, size)
	}
}
