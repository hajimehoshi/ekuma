// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package collection

import (
	"fmt"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

// EntryStorage returns the number of entries that the storage of t has room for.
func EntryStorage(t *Table) int {
	return t.capacity()
}

// SlotLen returns the number of open-addressing slots allocated by t.
func SlotLen(t *Table) int {
	return len(t.slots)
}

// BlockPointerStorage returns the number of pointers to blocks of entries that t has room for,
// and the first place of that storage, which identifies it, or nil when there is none.
func BlockPointerStorage(t *Table) (int, **[blockSize]entry) {
	if cap(t.blocks) == 0 {
		return 0, nil
	}
	return cap(t.blocks), &t.blocks[:1][0]
}

// SetHashSeeds sets the seeds of the hashes of the numbers, the short strings and the BigInts that
// fit in an int64, and returns a function that restores them. No table may outlive a change.
func SetHashSeeds(s0, s1 uint64) func() {
	old0, old1 := seed0, seed1
	seed0, seed1 = s0, s1
	return func() {
		seed0, seed1 = old0, old1
	}
}

// CheckSlotRoom returns an error when a probe for a missing key of t might not end.
func CheckSlotRoom(t *Table) error {
	if t.indexed && len(t.slots) > 0 && len(t.slots) < 2*min(t.capacity(), maxEntries) {
		return fmt.Errorf("%d slots for storage of %d entries", len(t.slots), t.capacity())
	}
	return nil
}

// GenerationChainLength returns the number of generation nodes from c.gen to the current generation.
func GenerationChainLength(c *Cursor) int {
	n := 0
	for g := c.gen; g != nil; g = g.next {
		n++
	}
	return n
}

// CheckInvariants returns an error when the structure of t is inconsistent.
func CheckInvariants(t *Table) error {
	if err := t.checkEntries(); err != nil {
		return err
	}
	if err := t.checkIndex(); err != nil {
		return err
	}
	if t.gen != nil {
		if t.gen.next != nil || t.gen.removed != nil || t.gen.cleared {
			return fmt.Errorf("the current generation has ended")
		}
		var active int
		for _, s := range t.gen.weakCursors {
			if s.ptr != (weak.Pointer[Cursor]{}) {
				active++
			}
		}
		if active != t.gen.weakActive {
			return fmt.Errorf("weakActive = %d, non-zero weakCursors = %d", t.gen.weakActive, active)
		}
		if t.gen.weakActive == 0 && (t.gen.weakCursors != nil || t.gen.weakFree != 0) {
			return fmt.Errorf("weakActive = 0 with weakCursors=(len=%d, cap=%d), weakFree=%d", len(t.gen.weakCursors), cap(t.gen.weakCursors), t.gen.weakFree)
		}
		var freeCount int
		seen := make([]bool, len(t.gen.weakCursors))
		for idx := t.gen.weakFree; idx != 0; {
			i := int(idx - 1)
			if i < 0 || i >= len(t.gen.weakCursors) {
				return fmt.Errorf("weakFree index %d out of range [0, %d)", i, len(t.gen.weakCursors))
			}
			if seen[i] {
				return fmt.Errorf("weakFree cycle at index %d", i)
			}
			if t.gen.weakCursors[i].ptr != (weak.Pointer[Cursor]{}) {
				return fmt.Errorf("weakFree slot %d holds a non-zero cursor pointer", i)
			}
			seen[i] = true
			freeCount++
			idx = t.gen.weakCursors[i].next
		}
		if active+freeCount != len(t.gen.weakCursors) {
			return fmt.Errorf("weakActive (%d) + weakFree (%d) != len(weakCursors) (%d)", active, freeCount, len(t.gen.weakCursors))
		}
	}
	return nil
}

// checkEntries checks the storage of the entries and their counts.
func (t *Table) checkEntries() error {
	if t.blocks != nil && t.small != nil {
		return fmt.Errorf("entries in both a slice and blocks")
	}
	if t.n > t.capacity() {
		return fmt.Errorf("%d entries in storage of %d", t.n, t.capacity())
	}
	if len(t.small) > blockSize {
		return fmt.Errorf("a slice of %d entries", len(t.small))
	}
	for i, b := range t.blocks[:cap(t.blocks)] {
		if (b != nil) != (i < len(t.blocks)) {
			return fmt.Errorf("block pointer %d of %d: nil is %t", i, len(t.blocks), b == nil)
		}
	}
	if cap(t.blocks)/4 > len(t.blocks) {
		return fmt.Errorf("room for %d block pointers, %d used", cap(t.blocks), len(t.blocks))
	}
	if !t.indexed && (t.blocks != nil || t.live > smallSize) {
		return fmt.Errorf("%d entries are not indexed, blocks is nil: %t", t.live, t.blocks == nil)
	}

	live, head := 0, 0
	for i := range t.n {
		e := t.at(i)
		if !e.deleted() {
			live++
			continue
		}
		if i == head {
			head++
		}
		if !e.value.IsUndefined() {
			return fmt.Errorf("the deleted entry %d keeps a value", i)
		}
	}
	for i := t.n; i < t.capacity(); i++ {
		if e := t.at(i); !e.key.IsUndefined() || !e.value.IsUndefined() {
			return fmt.Errorf("the unused entry %d of %d keeps a key or a value", i, t.n)
		}
	}
	if t.live != live || t.head != head {
		return fmt.Errorf("live = %d and head = %d, want %d and %d", t.live, t.head, live, head)
	}
	return nil
}

// checkIndex checks that the slots and the maps locate exactly the live entries.
func (t *Table) checkIndex() error {
	if !t.indexed {
		if t.slots != nil || t.strs != nil || t.objs != nil {
			return fmt.Errorf("a table that is not indexed keeps an index")
		}
		return nil
	}
	if err := CheckSlotRoom(t); err != nil {
		return err
	}
	if len(t.slots)&(len(t.slots)-1) != 0 {
		return fmt.Errorf("%d slots", len(t.slots))
	}

	// slotOfEntry holds the slot of each entry, or -1.
	slotOfEntry := make([]int, t.n)
	for i := range slotOfEntry {
		slotOfEntry[i] = -1
	}
	for s, sl := range t.slots {
		if sl.index <= 0 {
			continue
		}
		idx := int(sl.index - 1)
		if idx >= t.n {
			return fmt.Errorf("slot %d locates the entry %d of %d", s, idx, t.n)
		}
		if o := slotOfEntry[idx]; o >= 0 {
			return fmt.Errorf("slots %d and %d locate the entry %d", o, s, idx)
		}
		slotOfEntry[idx] = s
	}

	strs, objs := 0, 0
	for i := range t.n {
		e := t.at(i)
		if e.deleted() {
			continue
		}
		if !hashed(e.key) {
			if slotOfEntry[i] >= 0 {
				return fmt.Errorf("a slot locates the entry %d, whose key is in a map", i)
			}
			var at int32
			var ok bool
			if e.key.IsString() {
				strs++
				at, ok = t.strs[e.key.String()]
			} else {
				objs++
				at, ok = t.objs[objKey(e.key)]
			}
			if !ok || int(at) != i {
				return fmt.Errorf("a map locates the entry %d at %d, found: %t", i, at, ok)
			}
			continue
		}
		if e.key.IsNumber() && e.key.Number() == 0 && !heap.SameValue(nil, e.key, heap.Number(0)) {
			return fmt.Errorf("the entry %d has the key -0", i)
		}
		s := slotOfEntry[i]
		if s < 0 {
			return fmt.Errorf("no slot locates the entry %d", i)
		}
		h := hashKey(nil, e.key)
		if t.slots[s].hash != h {
			return fmt.Errorf("the slot of the entry %d has the hash %#x, want %#x", i, t.slots[s].hash, h)
		}
		mask := len(t.slots) - 1
		for p := int(h) & mask; p != s; p = (p + 1) & mask {
			if t.slots[p].index == 0 {
				return fmt.Errorf("the empty slot %d cuts the entry %d off", p, i)
			}
		}
	}
	// The maps hold nothing else.
	if len(t.strs) != strs || len(t.objs) != objs {
		return fmt.Errorf("maps of %d strings and %d objects, want %d and %d", len(t.strs), len(t.objs), strs, objs)
	}
	return nil
}

// SlotCount returns the number of slots for n entries.
func SlotCount(n int) int {
	return slotCount(n)
}

func (t *Table) CopyFrom(poller poll.Poller, src *Table) {
	t.copyFrom(poller, src)
}

// WeakPrevGenRemoved returns a weak pointer to the first element of t.prevGen.removed,
// or a zero weak pointer if prevGen or its removed slice is absent.
func WeakPrevGenRemoved(t *Table) weak.Pointer[int32] {
	prev := t.prevGen.Value()
	if prev == nil || len(prev.removed) == 0 {
		return weak.Pointer[int32]{}
	}
	return weak.Make(&prev.removed[0])
}

// WeakCursorStorage returns the active count, length, and capacity of t.gen.weakCursors.
func WeakCursorStorage(t *Table) (active, length, capacity int) {
	if t.gen == nil {
		return 0, 0, 0
	}
	return t.gen.weakActive, len(t.gen.weakCursors), cap(t.gen.weakCursors)
}

// PrevGenWeakCursorStorage returns the active count, length, and capacity of t.prevGen.weakCursors.
func PrevGenWeakCursorStorage(t *Table) (active, length, capacity int) {
	prev := t.prevGen.Value()
	if prev == nil {
		return 0, 0, 0
	}
	return prev.weakActive, len(prev.weakCursors), cap(prev.weakCursors)
}

// HasGeneration reports whether t currently retains a generation or previous generation reference.
func HasGeneration(t *Table) bool {
	return t.gen != nil || t.prevGen != (weak.Pointer[generation]{})
}

// PrevGenRemovedBacking returns the backing-array pointer, length, and capacity of t.prevGen.removed.
func PrevGenRemovedBacking(t *Table) (*int32, int, int) {
	prev := t.prevGen.Value()
	if prev == nil || len(prev.removed) == 0 {
		return nil, 0, 0
	}
	return &prev.removed[0], len(prev.removed), cap(prev.removed)
}
