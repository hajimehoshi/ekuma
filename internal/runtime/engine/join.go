// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"slices"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

// joinGuard holds the objects that are being joined, to stop at cycles.
type joinGuard struct {
	//ekuma:retention-policy active Array.prototype.join cycle-detection stack bounded by call depth; entries nilled on leave
	joining []*heap.Object
}

// enter adds o and reports whether it was not being joined. leave must be called when it
// reports true.
func (g *joinGuard) enter(o *heap.Object) bool {
	//ekuma:bounded-stdlib bounded by call stack recursion depth
	if slices.Contains(g.joining, o) {
		return false
	}
	g.joining = append(g.joining, o)
	return true
}

// leave removes the object that the last call of enter added.
func (g *joinGuard) leave() {
	last := len(g.joining) - 1
	g.joining[last] = nil
	g.joining = g.joining[:last]
}

// EnterJoin starts joining o in Array.prototype.join, Array.prototype.toLocaleString, or
// TypedArray.prototype.toLocaleString and reports whether o was not already active.
// [ExecutionContext.LeaveJoin] must be called when it reports true.
func (cx *ExecutionContext) EnterJoin(o *heap.Object) bool {
	return cx.agent.joins.enter(o)
}

// LeaveJoin ends what the last successful call of [ExecutionContext.EnterJoin] started.
func (cx *ExecutionContext) LeaveJoin() {
	cx.agent.joins.leave()
}
