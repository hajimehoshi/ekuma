// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ekumavalidate

package poll_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

func TestBoundedValidatePanics(t *testing.T) {
	t.Parallel()

	type block [64 << 10]byte
	blockChunk := poll.ChunkFor[block]()
	overIntervalStr := strings.Repeat("a", poll.Interval+1)

	cases := []struct {
		name string
		fn   func()
	}{
		{
			name: "Poll",
			fn: func() {
				poll.Bounded.Poll()
			},
		},
		{
			name: "PacerSteps",
			fn: func() {
				var p poll.Pacer
				p.Steps(poll.Bounded, poll.Interval)
			},
		},
		{
			name: "RangesMultiChunk",
			fn: func() {
				for range poll.Ranges(poll.Bounded, 2, 1) {
				}
			},
		},
		{
			name: "Work",
			fn: func() {
				poll.Work(poll.Bounded, poll.Interval+1)
			},
		},
		{
			name: "BeforeAllocBytes",
			fn: func() {
				poll.BeforeAllocBytes(poll.Bounded, poll.Interval+1)
			},
		},
		{
			name: "BeforeAllocFor",
			fn: func() {
				poll.BeforeAllocFor[uint64](poll.Bounded, poll.AllocLimit[uint64]()+1)
			},
		},
		{
			name: "BeforeAllocForZeroSize",
			fn: func() {
				poll.BeforeAllocFor[struct{}](poll.Bounded, poll.Interval+1)
			},
		},
		{
			name: "Copy",
			fn: func() {
				src := make([]block, blockChunk+1)
				dst := make([]block, blockChunk+1)
				poll.Copy(poll.Bounded, dst, src)
			},
		},
		{
			name: "CopyString",
			fn: func() {
				src := strings.Repeat("x", poll.Chunk+1)
				dst := make([]byte, poll.Chunk+1)
				poll.CopyString(poll.Bounded, dst, src)
			},
		},
		{
			name: "Clear",
			fn: func() {
				s := make([]block, blockChunk+1)
				poll.Clear(poll.Bounded, s)
			},
		},
		{
			name: "CompareString",
			fn: func() {
				_ = poll.CompareString(poll.Bounded, overIntervalStr, overIntervalStr)
			},
		},
		{
			name: "EqualString",
			fn: func() {
				_ = poll.EqualString(poll.Bounded, overIntervalStr, overIntervalStr)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				if r := recover(); r == nil {
					t.Errorf("%s did not panic on poll.Bounded breach", tc.name)
				}
			}()
			tc.fn()
		})
	}
}
