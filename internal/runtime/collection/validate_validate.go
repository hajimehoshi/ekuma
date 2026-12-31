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
	if t.gen.next != nil || t.gen.removed != nil || t.gen.cleared || t.gen.detached || t.gen.live != 0 || t.gen.retiredEpoch != 0 {
		panic("collection: invalid current generation state")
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
	if !t.gen.hasPrev() && t.gen.prevLive != 0 {
		panic("collection: current generation has non-zero prevLive without predecessor")
	}
	// Walk backward along strongPrev links only.
	for cur := t.gen; cur.strongPrev != nil; cur = cur.strongPrev {
		prev := cur.strongPrev
		if !cur.prev.isZero() {
			panic("collection: generation has both strongPrev and weak prev")
		}
		if prev.cleared || prev.detached || prev.next != cur {
			panic("collection: strongPrev points to cleared or detached generation")
		}
		if prev.retired != nil {
			panic("collection: retired generation retains retired list")
		}
		if prev.live <= 0 || cur.prevLive != prev.live {
			panic("collection: inconsistent generation live / prevLive count")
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
		for i := 1; i < len(prev.removed); i++ {
			if prev.removed[i-1] >= prev.removed[i] {
				panic("collection: generation removed slice is not strictly increasing")
			}
		}
	}
}
