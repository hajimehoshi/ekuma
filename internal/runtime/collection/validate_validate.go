// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ekumavalidate

package collection

// validateGenerations asserts structural invariants of the generation chain under ekumavalidate
// without dereferencing weak generation links.
func (t *Table) validateGenerations() {
	if t.gen == nil {
		return
	}
	if t.gen.next != nil || t.gen.removed != nil || t.gen.extraRemoved != nil || t.gen.cleared || t.gen.detached || t.gen.live != 0 || t.gen.retiredEpoch != 0 {
		panic("collection: invalid current generation state")
	}
	if t.gen.inCollapse || t.gen.collapsePrev != nil || t.gen.collapseNext != nil {
		panic("collection: current generation linked into collapse list")
	}
	if t.gen.cursors < 0 {
		panic("collection: negative cursor count on current generation")
	}
	if active, length, capacity := t.gen.weakCursors.Storage(); active < 0 || active > length || length > capacity || (active == 0 && (length != 0 || capacity != 0)) {
		panic("collection: invalid weakCursors storage on current generation")
	}
	if t.gen.strongPrev != nil && !t.gen.prev.isZero() {
		panic("collection: current generation has both strongPrev and weak prev")
	}
	if !t.gen.hasPrev() {
		if t.gen.prevLive != 0 {
			panic("collection: current generation has non-zero prevLive without predecessor")
		}
		if t.gen.chain != nil {
			panic("collection: current generation retains chain without predecessor")
		}
	} else {
		if t.gen.chain == nil || len(t.gen.chain.retired) == 0 {
			panic("collection: current generation has predecessor without retired chain")
		}
	}
	// Validate the pending collapse list on t.gen.chain if present.
	if ch := t.gen.chain; ch != nil {
		var prev *generation
		for g := ch.collapseHead; g != nil; g = g.collapseNext {
			if !g.inCollapse || g.collapsePrev != prev {
				panic("collection: corrupted collapse list links")
			}
			if g.chain != ch || g.cleared || g.detached || g.next == nil {
				panic("collection: invalid generation in collapse list")
			}
			if !g.isZeroCursor() || g.strongPrev == nil {
				panic("collection: non-collapsible generation in collapse list")
			}
			prev = g
		}
	}
	// Walk backward along strongPrev links only.
	cur := t.gen
	for cur.strongPrev != nil {
		prev := cur.strongPrev
		if !cur.prev.isZero() {
			panic("collection: generation has both strongPrev and weak prev")
		}
		if prev.cleared || prev.detached || prev.next != cur {
			panic("collection: strongPrev points to cleared or detached generation")
		}
		if prev.chain != t.gen.chain {
			panic("collection: retired generation has mismatched chain")
		}
		if prev.live <= 0 || cur.prevLive != prev.live || prev.retiredEpoch == 0 {
			panic("collection: inconsistent generation live / prevLive / epoch")
		}
		if prev.cursors < 0 {
			panic("collection: negative cursor count on retired generation")
		}
		if active, length, capacity := prev.weakCursors.Storage(); active < 0 || active > length || length > capacity || (active == 0 && (length != 0 || capacity != 0)) {
			panic("collection: invalid weakCursors storage on retired generation")
		}
		if prev.isZeroCursor() && !prev.hasPrev() {
			panic("collection: strongPrev points to head-less zero-cursor generation")
		}
		if prev.cursors == 0 && prev.strongPrev == nil && prev.weakCursors.Active() > 0 {
			panic("collection: strongPrev points to weak-only generation")
		}
		wantCollapse := prev.isZeroCursor() && prev.strongPrev != nil
		if prev.inCollapse != wantCollapse {
			panic("collection: inconsistent inCollapse state on strongPrev chain")
		}
		if !prev.inCollapse && (prev.collapsePrev != nil || prev.collapseNext != nil) {
			panic("collection: dangling collapse links on non-queued generation")
		}
		validateRemovedRuns(prev.removed, prev.extraRemoved)
		cur = prev
	}
	if !cur.hasPrev() && cur.prevLive != 0 {
		panic("collection: head generation has non-zero prevLive without predecessor")
	}
}

func validateRemovedRuns(removed []int32, extraRemoved [][]int32) {
	for i := 1; i < len(removed); i++ {
		if removed[i-1] >= removed[i] {
			panic("collection: generation removed slice is not strictly increasing")
		}
	}
	if len(extraRemoved) == 0 {
		return
	}
	if len(extraRemoved) > 25 {
		panic("collection: excessive size-tiered removed runs")
	}
	prevLen := len(removed)
	for _, run := range extraRemoved {
		if len(run) == 0 {
			panic("collection: empty run in extraRemoved")
		}
		if prevLen < 2*len(run) {
			panic("collection: extraRemoved violates size-tier invariant")
		}
		for i := 1; i < len(run); i++ {
			if run[i-1] >= run[i] {
				panic("collection: extraRemoved run is not strictly increasing")
			}
		}
		prevLen = len(run)
	}
}
