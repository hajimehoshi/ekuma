// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestStringBufDoublingGrowth(t *testing.T) {
	t.Run("WriteString", func(t *testing.T) {
		var sb storage.StringBuf
		sb.Grow(64)
		prevCap := sb.Room()
		var growths int
		for range 20000 {
			sb.WriteString("abcdef")
			if c := sb.Room(); c != prevCap {
				if c < prevCap*2 {
					t.Errorf("growth %d: cap = %d, want at least %d (2x %d)", growths+1, c, prevCap*2, prevCap)
				}
				prevCap = c
				growths++
			}
		}
		if sb.Len() != 120000 {
			t.Errorf("Len() = %d, want 120000", sb.Len())
		}
		if growths > 11 {
			t.Errorf("growths = %d, want <= 11", growths)
		}
	})

	t.Run("Write", func(t *testing.T) {
		var sb storage.StringBuf
		sb.Grow(512)
		sb.Write(bytes.Repeat([]byte{'a'}, 512))
		prevCap := sb.Room()
		sb.Write([]byte("bc"))
		if got := sb.Room(); got < prevCap*2 {
			t.Errorf("Write after full 512-byte buffer: cap = %d, want at least %d", got, prevCap*2)
		}
		if got := sb.String(); got != strings.Repeat("a", 512)+"bc" {
			t.Errorf("String() mismatch: len=%d", len(got))
		}
	})

	t.Run("WriteByte", func(t *testing.T) {
		var sb storage.StringBuf
		sb.Grow(512)
		sb.WriteString(strings.Repeat("a", 512))
		prevCap := sb.Room()
		if err := sb.WriteByte('z'); err != nil {
			t.Fatalf("WriteByte: %v", err)
		}
		if got := sb.Room(); got < prevCap*2 {
			t.Errorf("WriteByte after full 512-byte buffer: cap = %d, want at least %d", got, prevCap*2)
		}
		if got := sb.String(); got != strings.Repeat("a", 512)+"z" {
			t.Errorf("String() mismatch: len=%d", len(got))
		}
	})

	t.Run("StopDoublingAt1MiB", func(t *testing.T) {
		const limit = 1 << 20
		fill := bytes.Repeat([]byte{'a'}, limit)
		cases := []struct {
			name  string
			write func(*storage.StringBuf)
		}{
			{
				name: "WriteString",
				write: func(sb *storage.StringBuf) {
					sb.WriteString("bc")
				},
			},
			{
				name: "Write",
				write: func(sb *storage.StringBuf) {
					sb.Write([]byte("bc"))
				},
			},
			{
				name: "WriteByte",
				write: func(sb *storage.StringBuf) {
					if err := sb.WriteByte('z'); err != nil {
						t.Errorf("WriteByte: %v", err)
					}
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var sb storage.StringBuf
				sb.Grow(limit)
				sb.Write(fill)
				prevCap := sb.Room()
				if prevCap < limit {
					t.Fatalf("Room() = %d, want >= %d", prevCap, limit)
				}
				if slack := prevCap - sb.Len(); slack > 0 {
					sb.Write(make([]byte, slack))
				}
				tc.write(&sb)
				if got := sb.Room(); got <= prevCap || got >= prevCap*2 {
					t.Errorf("cap after growth from %d = %d, want in (%d, %d)", prevCap, got, prevCap, prevCap*2)
				}
			})
		}
	})
}
