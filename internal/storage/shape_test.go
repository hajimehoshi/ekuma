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
	k1 := storage.NewObject(nil)
	k2 := storage.NewObject(nil)
	k3 := storage.NewObject(nil)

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

func TestDetachSlice(t *testing.T) {
	parent := wtf8.String(strings.Repeat("a", 512))
	piece := parent[:24]
	got := storage.DetachSlice(len(parent), piece)
	if got != piece {
		t.Errorf("DetachSlice content = %q, want %q", got, piece)
	}
}
