// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestStackClipping(t *testing.T) {
	part := wtf8.String(strings.Repeat("a", 2*storage.PollInterval))
	var polls int
	got := storage.FormatStack(poll.Func(func() { polls++ }), part, part+"文字", 2*len(part)+4)
	if got != part+": "+part {
		t.Errorf("got %d stack bytes, want %d ending before the split rune", len(got), 2*len(part)+2)
	}
	if polls < 2 {
		t.Errorf("got %d polls copying the stack, want at least 2", polls)
	}
	if got := storage.FormatStack(nil, "abc😀", "message", 5); got != "abc" {
		t.Errorf("clipped name = %q", got)
	}
}
