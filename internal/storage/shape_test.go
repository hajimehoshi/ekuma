// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"runtime"
	"strings"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestTransitionAndDeletionShapesCollected(t *testing.T) {
	root := &storage.Shape{}
	k1 := storage.Character('a').RawObject()
	k2 := storage.Character('b').RawObject()
	k3 := storage.Character('c').RawObject()

	var wOnly, wBranch, wDel weak.Pointer[storage.Shape]
	func() {
		// Single transition (only) and child chain.
		s1 := root.With(k1, storage.FlagsData)
		s12 := s1.With(k2, storage.FlagsData)
		wOnly = weak.Make(s12)

		// Small branch table (< transitionsMinSweep).
		s2 := root.With(k2, storage.FlagsData)
		s23 := s2.With(k3, storage.FlagsData)
		wBranch = weak.Make(s23)

		// Deletion cache on a live shape (s12 -> without k1).
		del := s12.Without(k1)
		wDel = weak.Make(del)
	}()

	for range 4 {
		runtime.GC()
		if wOnly.Value() == nil && wBranch.Value() == nil && wDel.Value() == nil {
			break
		}
	}
	runtime.KeepAlive(root)
	runtime.KeepAlive(k1)
	runtime.KeepAlive(k2)
	runtime.KeepAlive(k3)

	if wOnly.Value() != nil {
		t.Error("dead shape reachable only via transitionTable.only was not collected")
	}
	if wBranch.Value() != nil {
		t.Error("dead shape reachable only via small transitionTable.rest was not collected")
	}
	if wDel.Value() != nil {
		t.Error("dead shape reachable only via Shape.deletion was not collected")
	}
}

var detachSink wtf8.String

func TestDetachSlice(t *testing.T) {
	largeParent := wtf8.String(strings.Repeat("a", 8192))
	smallPiece := largeParent[:24]
	if got := storage.DetachSlice(len(largeParent), smallPiece); got != smallPiece {
		t.Errorf("DetachSlice content = %q, want %q", got, smallPiece)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		detachSink = storage.DetachSlice(len(largeParent), smallPiece)
	}); allocs != 1 {
		t.Errorf("DetachSlice(8192, 24) allocs = %v, want 1", allocs)
	}
	largePiece := largeParent[:512]
	if allocs := testing.AllocsPerRun(100, func() {
		detachSink = storage.DetachSlice(len(largeParent), largePiece)
	}); allocs != 0 {
		t.Errorf("DetachSlice(8192, 512) allocs = %v, want 0", allocs)
	}
	smallParent := wtf8.String(strings.Repeat("a", 512))
	if allocs := testing.AllocsPerRun(100, func() {
		detachSink = storage.DetachSlice(len(smallParent), smallParent[:24])
	}); allocs != 0 {
		t.Errorf("DetachSlice(512, 24) allocs = %v, want 0", allocs)
	}
}
