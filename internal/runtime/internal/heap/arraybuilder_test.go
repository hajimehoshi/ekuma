// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"runtime"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func TestMapRoomBeyondGrowthBoundary(t *testing.T) {
	// One element past a full growth must not require a nearly full copy.
	const n = 16*heap.MaxPresizedElems + 1
	first := heap.MapRoom(n, heap.MaxPresizedElems)
	next := heap.MapRoom(n, 16*first)
	if want := heap.MaxPresizedElems + 1; next != want {
		t.Errorf("intermediate capacity = %d, want %d", next, want)
	}
}

func TestArrayBuilderReleasesBoxedPrefix(t *testing.T) {
	r := heap.NewTestArrayRealm()
	var ref weak.Pointer[heap.Object]
	func() {
		obj := heap.NewObject(heap.RealmObjectShape(r))
		ref = weak.Make(obj)
		b := heap.RealmNewArrayBuilder(r, 2*heap.MaxPresizedElems)
		for range 2 * heap.MaxPresizedElems {
			if !b.Append(heap.ObjectValue(obj)) {
				t.Fatal("could not build array")
			}
		}
		runtime.KeepAlive(b.Array(2 * heap.MaxPresizedElems))
	}()
	for range 10 {
		runtime.GC()
		if ref.Value() == nil {
			return
		}
	}
	t.Error("idle array storage retained a mapped object")
}

func TestMapBlockPreservesTrueBackingCapacity(t *testing.T) {
	r := heap.NewTestArrayRealm()
	item := heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r)))

	// Prime builderValues.large with a ~1 MiB (62,500-Value) intermediate block by growing past it.
	const primeRoom = 1000000
	primeFirst := heap.MapRoom(primeRoom, heap.MaxPresizedElems) // 62500
	b1 := heap.RealmNewArrayBuilder(r, primeRoom)
	for range primeFirst + 1 {
		if !b1.Append(item) {
			t.Fatal("b1.Append failed")
		}
	}
	runtime.KeepAlive(b1.Array(primeRoom))

	// Take the pooled 62,500-cap block for a smaller room whose initialRoom is 31,250,
	// then stop at 10,000 elements (above 31,250/4 = 7,812 but below 62,500/4 = 15,625).
	// Preserving the true backing capacity lets Array compact instead of pinning the 1 MiB block.
	const smallRoom = 500000
	const produced = 10000
	b2 := heap.RealmNewArrayBuilder(r, smallRoom)
	for range produced {
		if !b2.Append(item) {
			t.Fatal("b2.Append failed")
		}
	}
	a := b2.Array(smallRoom)
	if got := heap.ObjectElemRoom(a); got > produced {
		t.Errorf("ObjectElemRoom = %d for %d produced elements, want <= %d (compacted)", got, produced, produced)
	}
}
