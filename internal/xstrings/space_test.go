// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package xstrings_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	"github.com/hajimehoshi/ekuma/internal/xstrings"
)

func TestTrimWhiteSpaceSubIntervalWorkCharging(t *testing.T) {
	const (
		half = 4 * 1024
		reps = poll.Interval/(2*half) + 2
	)
	pad := strings.Repeat(" ", half)
	s := wtf8.String(pad + "x" + pad)

	var p workDebtPoller
	for range reps {
		if got := xstrings.TrimWhiteSpace(&p, s, true, true); got != "x" {
			t.Errorf("TrimWhiteSpace = %q, want %q", got, "x")
		}
	}
	if p.polls == 0 {
		t.Errorf("polls = 0 after %d sub-interval TrimWhiteSpace calls, want > 0", reps)
	}
}
