// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package collection_test

import (
	"math"
	"math/big"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/collection"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// rest returns the keys from the cursor c on as numbers.
func rest(t *collection.Table, c *collection.Cursor) []float64 {
	var out []float64
	for {
		k, _, ok := t.Next(nil, c)
		if !ok {
			return out
		}
		out = append(out, k.Number())
	}
}

func seq(from, to int) []float64 {
	var out []float64
	for i := from; i < to; i++ {
		out = append(out, float64(i))
	}
	return out
}

func TestCursorAcrossCompaction(t *testing.T) {
	var tab collection.Table
	for i := range 100 {
		tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
	}
	c := tab.Start()
	if got := rest(&tab, &c); len(got) != 100 {
		t.Fatalf("got %d keys, want 100", len(got))
	}
	c = tab.Start()
	for range 10 {
		tab.Next(nil, &c)
	}
	// Deleting most entries compacts the table several times, and a deleted key that is
	// added again moves to the end.
	for i := range 80 {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	tab.Set(nil, heap.Number(5), heap.Undefined)
	want := append(seq(80, 100), 5)
	if got := rest(&tab, &c); !slices.Equal(got, want) {
		t.Errorf("after compaction: got %v, want %v", got, want)
	}
	if got := tab.Size(); got != 21 {
		t.Errorf("Size: got %d, want 21", got)
	}

	c = tab.Start()
	tab.Next(nil, &c)
	tab.Clear(nil)
	tab.Set(nil, heap.Number(1), heap.Undefined)
	tab.Set(nil, heap.Number(2), heap.Undefined)
	if got, want := rest(&tab, &c), []float64{1, 2}; !slices.Equal(got, want) {
		t.Errorf("after Clear: got %v, want %v", got, want)
	}
}

func TestSameValueZero(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	// Below and above the size at which the table indexes its keys.
	for _, filler := range []int{0, 20} {
		var tab collection.Table
		for i := range filler {
			tab.Set(nil, heap.Number(float64(1000+i)), heap.Undefined)
		}
		tab.Set(nil, heap.Number(math.Copysign(0, -1)), heap.Number(1))
		tab.Set(nil, heap.Number(math.NaN()), heap.Number(2))
		tab.Set(nil, cx.NewString("key"), heap.Number(3))
		o := heap.ObjectValue(cx.NewObject(nil))
		tab.Set(nil, o, heap.Number(4))

		for _, tc := range []struct {
			key  heap.Value
			want float64
		}{
			{
				key:  heap.Number(0),
				want: 1,
			},
			{
				key:  heap.Number(math.Float64frombits(0x7ff8_0000_dead_beef)),
				want: 2,
			},
			{
				// The interned key has the same bytes as the packed key.
				key:  heap.ObjectValue(cx.Intern("key")),
				want: 3,
			},
			{
				key:  o,
				want: 4,
			},
		} {
			v, ok := tab.Get(nil, tc.key)
			if !ok || v.Number() != tc.want {
				t.Errorf("filler %d: Get(%s) = %v, %t; want %v", filler, cx.DisplayString(tc.key), cx.DisplayString(v), ok, tc.want)
			}
		}
		if tab.Has(nil, heap.ObjectValue(cx.NewObject(nil))) {
			t.Errorf("filler %d: another object is found", filler)
		}
		c := tab.Start()
		for {
			k, _, ok := tab.Next(nil, &c)
			if !ok {
				t.Errorf("filler %d: no zero key", filler)
				break
			}
			if k.IsNumber() && k.Number() == 0 {
				if math.Signbit(k.Number()) {
					t.Errorf("filler %d: the key -0 is not stored as +0", filler)
				}
				break
			}
		}
		// The trailing NUL changes the length but leaves the packed bits alone.
		tab.Set(nil, cx.NewString("key\x00"), heap.Number(5))
		if !tab.Delete(nil, heap.ObjectValue(cx.Intern("key"))) {
			t.Errorf("filler %d: Delete(key) returned false", filler)
		}
		if v, ok := tab.Get(nil, cx.NewString("key\x00")); !ok || v.Number() != 5 {
			t.Errorf("filler %d: Get(key with trailing NUL) after Delete = %v, %t; want 5, true", filler, v.Number(), ok)
		}
	}
}

func TestSameValueZeroBigInts(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	big64 := func() heap.Value {
		return heap.NewBigInt(nil, new(big.Int).Lsh(big.NewInt(1), 64))
	}
	// Below and above the size at which the table indexes its keys.
	for _, filler := range []int{0, 20} {
		var tab collection.Table
		for i := range filler {
			tab.Set(nil, heap.Number(float64(1000+i)), heap.Undefined)
		}
		// The bits of -1n are those of a NaN, and the bits of the smallest int64 are those of -0.
		tab.Set(nil, heap.BigIntFromInt64(-1), heap.Number(1))
		tab.Set(nil, heap.BigIntFromInt64(math.MinInt64), heap.Number(2))
		tab.Set(nil, big64(), heap.Number(3))
		tab.Set(nil, heap.NewBigInt(nil, new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 64))), heap.Number(4))
		// A key of many bits is stored and found quickly.
		huge := new(big.Int).Lsh(big.NewInt(3), 1<<26)
		tab.Set(nil, heap.NewBigInt(nil, huge), heap.Number(5))

		for _, tc := range []struct {
			key  heap.Value
			want float64
		}{
			{
				key:  heap.BigIntFromInt64(-1),
				want: 1,
			},
			{
				key:  heap.BigIntFromInt64(math.MinInt64),
				want: 2,
			},
			{
				// A BigInt with the same value that is another object.
				key:  big64(),
				want: 3,
			},
			{
				key:  heap.NewBigInt(nil, new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 64))),
				want: 4,
			},
			{
				key:  heap.NewBigInt(nil, new(big.Int).Set(huge)),
				want: 5,
			},
		} {
			v, ok := tab.Get(nil, tc.key)
			if !ok || v.Number() != tc.want {
				t.Errorf("filler %d: Get of %d bits = %v, %t; want %v", filler, tc.key.BigInt().BitLen(), cx.DisplayString(v), ok, tc.want)
			}
		}
		if tab.Has(nil, heap.BigIntFromInt64(0)) {
			t.Errorf("filler %d: 0n is found", filler)
		}
	}
}

// TestFindAfterDeletes tests that every live key is found while deleted entries are in the
// table, after the table grows, and in a clone.
func TestFindAfterDeletes(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	// A new string for every call, so that keys are found by their contents.
	key := func(i int) heap.Value {
		switch i % 4 {
		case 0:
			return heap.Number(float64(i))
		case 1:
			return cx.NewString(wtf8.String(strconv.Itoa(i)))
		case 2:
			return heap.BigIntFromInt64(-int64(i))
		default:
			return cx.NewString(wtf8.String("a key longer than sixteen bytes " + strconv.Itoa(i)))
		}
	}
	check := func(name string, tab *collection.Table, n int) {
		for i := range n {
			deleted := i < 300 && i%5 == 0
			if v, ok := tab.Get(nil, key(i)); ok == deleted || ok && v.Number() != float64(i) {
				t.Errorf("%s: Get(%d) = %s, %t", name, i, cx.DisplayString(v), ok)
			}
		}
	}
	var tab collection.Table
	for i := range 300 {
		tab.Set(nil, key(i), heap.Number(float64(i)))
	}
	// Too few deletions to compact the table.
	for i := 0; i < 300; i += 5 {
		tab.Delete(nil, key(i))
	}
	check("after deletes", &tab, 300)
	for i := 300; i < 1000; i++ {
		tab.Set(nil, key(i), heap.Number(float64(i)))
	}
	check("after growth", &tab, 1000)
	check("clone", tab.Clone(nil), 1000)
}

// TestGrowthByUnhashedKeys tests that number keys are found and missed when the storage of the
// entries grows only by keys that the slots do not locate.
func TestGrowthByUnhashedKeys(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	var tab collection.Table
	var numbers int
	for i := range 1000 {
		if tab.Size() == collection.EntryStorage(&tab) {
			tab.Set(nil, cx.NewString(wtf8.String("a key longer than sixteen bytes "+strconv.Itoa(i))), heap.Undefined)
			continue
		}
		tab.Set(nil, heap.Number(float64(numbers)), heap.Undefined)
		numbers++
	}
	for i := range numbers + 1 {
		if got, want := tab.Has(nil, heap.Number(float64(i))), i < numbers; got != want {
			t.Errorf("Has(%d) = %t, want %t", i, got, want)
		}
	}
}

// TestStorageShrinks tests that deleting most entries gives up the storage that they used.
func TestStorageShrinks(t *testing.T) {
	var tab collection.Table
	for i := range 10000 {
		tab.Append(nil, heap.Number(float64(i)), heap.Undefined)
	}
	for i := range 9990 {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	if got := collection.EntryStorage(&tab); got > 100 {
		t.Errorf("got storage for %d entries, want at most 100", got)
	}
	// The entries left are still found.
	if !tab.Has(nil, heap.Number(9995)) {
		t.Errorf("Has(9995) = false, want true")
	}
}

// TestReserveBeforeEntries tests that a table that reserves room before its first entries finds
// them.
func TestReserveBeforeEntries(t *testing.T) {
	var tab collection.Table
	tab.Reserve(nil, 1000)
	for i := range 10 {
		tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
	}
	for i := range 11 {
		if got, want := tab.Has(nil, heap.Number(float64(i))), i < 10; got != want {
			t.Errorf("Has(%d) = %t, want %t", i, got, want)
		}
	}
}

// TestCopyFromPolls tests that copying many entries polls and copies every entry.
func TestCopyFromPolls(t *testing.T) {
	var src collection.Table
	n := 2 * poll.Interval
	for i := range n {
		src.Append(nil, heap.Number(float64(i)), heap.Undefined)
	}
	var polls int
	var dst collection.Table
	dst.CopyFrom(poll.Func(func() {
		polls++
	}), &src)
	if polls == 0 {
		t.Errorf("no polls while copying %d entries", n)
	}
	if got := dst.Size(); got != n {
		t.Errorf("Size: got %d, want %d", got, n)
	}
	if !dst.Has(nil, heap.Number(float64(n-1))) {
		t.Errorf("Has(%d) = false, want true", n-1)
	}
}

func TestCopyFromAfterDeletingAllEntries(t *testing.T) {
	var src, dst collection.Table
	src.Set(nil, heap.Number(1), heap.Number(42))
	dst.Set(nil, heap.Number(2), heap.Undefined)
	cursor := dst.Start()
	dst.Next(nil, &cursor)
	dst.Delete(nil, heap.Number(2))
	dst.CopyFrom(nil, &src)
	key, value, ok := dst.Next(nil, &cursor)
	if !ok || key.Number() != 1 || value.Number() != 42 {
		t.Errorf("next copied entry = (%v, %v, %t), want (1, 42, true)", key, value, ok)
	}
}

func TestReserveAfterDeletingAllEntries(t *testing.T) {
	var tab collection.Table
	for i := range 8 {
		tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
	}
	for i := range 8 {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	tab.Reserve(nil, 64)
	for i := range 64 {
		tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
	}
	if got := tab.Size(); got != 64 {
		t.Errorf("size = %d, want 64", got)
	}
}

// TestShrinkGivesUpBlockPointers tests that a table that had room for many entries gives up the
// storage of its pointers to blocks, after Trim and after compacting, for one in proportion to its
// entries.
func TestShrinkGivesUpBlockPointers(t *testing.T) {
	const peak, left = 64 * 1024, 100
	for _, tt := range []struct {
		name   string
		fill   func(tab *collection.Table)
		shrink func(tab *collection.Table)
	}{
		{
			name: "trim",
			fill: func(tab *collection.Table) {
				tab.Reserve(nil, peak)
			},
			shrink: func(tab *collection.Table) {
				for i := range left {
					tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
				}
				tab.Trim(nil)
			},
		},
		{
			name: "compact",
			fill: func(tab *collection.Table) {
				for i := range peak {
					tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
				}
			},
			shrink: func(tab *collection.Table) {
				// Deleting most entries compacts the table.
				for i := range peak - left {
					tab.Delete(nil, heap.Number(float64(i)))
				}
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var tab collection.Table
			tt.fill(&tab)
			_, before := collection.BlockPointerStorage(&tab)
			tt.shrink(&tab)
			n, after := collection.BlockPointerStorage(&tab)
			if after == before {
				t.Errorf("kept the storage of the block pointers for %d entries", peak)
			}
			if max := 16; n > max {
				t.Errorf("got room for %d block pointers, want at most %d", n, max)
			}
		})
	}
}

// TestQueue tests that a table from which the oldest entry is deleted for every new one finds
// its entries and keeps storage in proportion to them.
func TestQueue(t *testing.T) {
	const live = 1000
	var tab collection.Table
	var most int
	for i := range 100 * live {
		tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
		if i >= live {
			tab.Delete(nil, heap.Number(float64(i-live)))
		}
		most = max(most, collection.EntryStorage(&tab))
	}
	if most > 3*live {
		t.Errorf("got storage for up to %d entries, want at most %d", most, 3*live)
	}
	if got := tab.Size(); got != live {
		t.Errorf("Size: got %d, want %d", got, live)
	}
	var missing int
	for i := 99 * live; i < 100*live; i++ {
		if !tab.Has(nil, heap.Number(float64(i))) {
			missing++
		}
	}
	if missing > 0 {
		t.Errorf("%d of the last %d keys are not found", missing, live)
	}
}

func TestDeletedUndefinedKey(t *testing.T) {
	for _, filler := range []int{0, 20} {
		var tab collection.Table
		for i := range filler {
			tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
		}
		tab.Set(nil, heap.Undefined, heap.Undefined)
		if !tab.Delete(nil, heap.Undefined) {
			t.Fatalf("filler %d: deleting undefined failed", filler)
		}
		if tab.Has(nil, heap.Undefined) {
			t.Errorf("filler %d: deleted undefined key is still present", filler)
		}
		clone := tab.Clone(nil)
		if clone.Has(nil, heap.Undefined) {
			t.Errorf("filler %d: clone contains deleted undefined key", filler)
		}
		tab.Set(nil, heap.Undefined, heap.Undefined)
		if v, ok := tab.Get(nil, heap.Undefined); !ok || !v.IsUndefined() {
			t.Errorf("filler %d: reinserted undefined key is missing or has the wrong value", filler)
		}
		c := tab.Start()
		for range filler {
			tab.Next(nil, &c)
		}
		if k, v, ok := tab.Next(nil, &c); !ok || !k.IsUndefined() || !v.IsUndefined() {
			t.Errorf("filler %d: reinserted undefined entry is not last", filler)
		}
		if _, _, ok := tab.Next(nil, &c); ok {
			t.Errorf("filler %d: iteration returned a deleted entry", filler)
		}
	}
}

func TestCursorAfterFrontDeletes(t *testing.T) {
	var tab collection.Table
	for i := range 20 {
		tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
	}
	c := tab.Start()
	tab.Next(nil, &c)
	tab.Next(nil, &c)
	// Too few deletions to compact the table: the deleted entries stay in place.
	for _, k := range []float64{0, 1, 2, 3, 4, 7, 5, 6} {
		tab.Delete(nil, heap.Number(k))
	}
	if got, want := rest(&tab, &c), seq(8, 20); !slices.Equal(got, want) {
		t.Errorf("after deleting the first entries: got %v, want %v", got, want)
	}
	tab.Clear(nil)
	tab.Set(nil, heap.Number(1), heap.Undefined)
	tab.Set(nil, heap.Number(2), heap.Undefined)
	c = tab.Start()
	if got, want := rest(&tab, &c), []float64{1, 2}; !slices.Equal(got, want) {
		t.Errorf("after Clear: got %v, want %v", got, want)
	}
}

func TestTableAddAndKeys(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	var tab collection.Table
	if keys := tab.Keys(nil); len(keys) != 0 {
		t.Fatalf("empty Keys = %v, want empty", keys)
	}

	negZero := heap.Number(math.Copysign(0, -1))
	nan := heap.Number(math.NaN())
	shortStr := cx.NewString("abc")
	longStr := cx.NewString("a string longer than sixteen bytes")
	obj := heap.ObjectValue(cx.NewObject(nil))
	bi := heap.BigIntFromInt64(99)

	// Add across small (unindexed) and indexed regimes, including duplicates.
	inputs := []heap.Value{
		negZero, heap.Number(0),
		nan, heap.Number(math.NaN()),
		shortStr, cx.NewString("abc"),
		longStr, cx.NewString("a string longer than sixteen bytes"),
		obj, obj,
		bi, heap.BigIntFromInt64(99),
	}
	for i := range 20 {
		inputs = append(inputs, heap.Number(float64(i+10)))
		inputs = append(inputs, heap.Number(float64(i+10)))
	}
	for _, k := range inputs {
		tab.Add(nil, k)
	}
	if err := collection.CheckInvariants(&tab); err != nil {
		t.Fatalf("CheckInvariants after Add: %v", err)
	}
	if got, want := tab.Size(), 26; got != want {
		t.Fatalf("Size = %d, want %d", got, want)
	}

	// Delete leading and middle keys and verify Keys preserves insertion order of live entries.
	tab.Delete(nil, heap.Number(0))
	tab.Delete(nil, longStr)
	tab.Delete(nil, heap.Number(15))
	if err := collection.CheckInvariants(&tab); err != nil {
		t.Fatalf("CheckInvariants after Delete: %v", err)
	}
	keys := tab.Keys(nil)
	if len(keys) != tab.Size() {
		t.Fatalf("len(Keys) = %d, want %d", len(keys), tab.Size())
	}
	c := tab.Start()
	for i, k := range keys {
		ck, _, ok := tab.Next(nil, &c)
		if !ok || !heap.SameValueZero(nil, k, ck) {
			t.Fatalf("Keys[%d] = %v, cursor = (%v, %t)", i, cx.DisplayString(k), cx.DisplayString(ck), ok)
		}
	}
	if _, _, ok := tab.Next(nil, &c); ok {
		t.Fatal("cursor had more entries than Keys")
	}

	// Keys polls periodically on large tables.
	var bigTab collection.Table
	for i := range poll.Interval + 10 {
		bigTab.Add(nil, heap.Number(float64(i)))
	}
	polls := 0
	bigKeys := bigTab.Keys(poll.Func(func() { polls++ }))
	if len(bigKeys) != poll.Interval+10 {
		t.Fatalf("len(bigKeys) = %d, want %d", len(bigKeys), poll.Interval+10)
	}
	if polls == 0 {
		t.Error("Keys did not call poll on large table")
	}
}

func TestAddNegativeZero(t *testing.T) {
	negZero := heap.Number(math.Copysign(0, -1))
	for _, filler := range []int{0, 20} {
		var tab collection.Table
		for i := range filler {
			tab.Add(nil, heap.Number(float64(i+1)))
		}
		tab.Add(nil, negZero)
		v, ok := tab.Get(nil, heap.Number(0))
		if !ok {
			t.Fatalf("filler %d: Get(0) not found", filler)
		}
		if !v.IsNumber() || v.Number() != 0 || math.Signbit(v.Number()) {
			t.Errorf("filler %d: stored value for Add(-0) = %v (signbit=%t), want +0", filler, v.Number(), math.Signbit(v.Number()))
		}
		c := tab.Start()
		for range filler {
			tab.Next(nil, &c)
		}
		k, val, ok := tab.Next(nil, &c)
		if !ok {
			t.Fatalf("filler %d: Next did not yield added entry", filler)
		}
		if math.Signbit(k.Number()) || math.Signbit(val.Number()) {
			t.Errorf("filler %d: Next yielded signbit key=%t value=%t, want both false", filler, math.Signbit(k.Number()), math.Signbit(val.Number()))
		}
	}
}

func TestGenerationChainBounded(t *testing.T) {
	t.Run("repeated Clear on empty table", func(t *testing.T) {
		var tab collection.Table
		c := tab.Start()
		for range 100_000 {
			tab.Clear(nil)
		}
		if got := collection.GenerationChainLength(&c); got != 1 {
			t.Errorf("GenerationChainLength = %d, want 1", got)
		}
	})

	t.Run("repeated Add and Clear with idle cursor", func(t *testing.T) {
		var tab collection.Table
		c := tab.Start()
		k := heap.Number(1)
		for range 100_000 {
			tab.Add(nil, k)
			tab.Clear(nil)
		}
		if got := collection.GenerationChainLength(&c); got > 2 {
			t.Errorf("GenerationChainLength = %d, want <= 2", got)
		}
		tab.Add(nil, heap.Number(42))
		got, _, ok := tab.Next(nil, &c)
		if !ok || got.Number() != 42 {
			t.Errorf("Next = (%v, %t), want (42, true)", got, ok)
		}
		if _, _, ok := tab.Next(nil, &c); ok {
			t.Errorf("expected cursor to be exhausted")
		}
	})

	t.Run("repeated Add and Delete with idle cursor", func(t *testing.T) {
		var tab collection.Table
		c := tab.Start()
		k := heap.Number(1)
		for range 100_000 {
			tab.Add(nil, k)
			tab.Delete(nil, k)
		}
		if got := collection.GenerationChainLength(&c); got > 2 {
			t.Errorf("GenerationChainLength = %d, want <= 2", got)
		}
		tab.Add(nil, heap.Number(99))
		got, _, ok := tab.Next(nil, &c)
		if !ok || got.Number() != 99 {
			t.Errorf("Next = (%v, %t), want (99, true)", got, ok)
		}
		if _, _, ok := tab.Next(nil, &c); ok {
			t.Errorf("expected cursor to be exhausted")
		}
	})

	t.Run("interleaved cursors across clears and deletions", func(t *testing.T) {
		var tab collection.Table
		tab.Add(nil, heap.Number(1))
		tab.Add(nil, heap.Number(2))
		c1 := tab.Start()
		if k, _, ok := tab.Next(nil, &c1); !ok || k.Number() != 1 {
			t.Fatalf("c1 step 1 = (%v, %t), want (1, true)", k, ok)
		}
		tab.Clear(nil)
		tab.Add(nil, heap.Number(10))
		tab.Add(nil, heap.Number(20))
		c2 := tab.Start()
		if k, _, ok := tab.Next(nil, &c2); !ok || k.Number() != 10 {
			t.Fatalf("c2 step 1 = (%v, %t), want (10, true)", k, ok)
		}
		tab.Clear(nil)
		tab.Add(nil, heap.Number(100))
		tab.Add(nil, heap.Number(200))

		for name, c := range map[string]*collection.Cursor{"c1": &c1, "c2": &c2} {
			var got []float64
			for {
				k, _, ok := tab.Next(nil, c)
				if !ok {
					break
				}
				got = append(got, k.Number())
			}
			if len(got) != 2 || got[0] != 100 || got[1] != 200 {
				t.Errorf("%s yielded %v, want [100 200]", name, got)
			}
		}
	})

	t.Run("NextPolled stops on long generation chain", func(t *testing.T) {
		var tab collection.Table
		// Keep one live entry and observe each generation so compactions cannot coalesce.
		tab.Add(nil, heap.Number(0))
		c := tab.Start()
		const rounds = poll.Interval + 100
		for range rounds {
			_ = tab.Start()
			for i := 1; i <= 8; i++ {
				tab.Add(nil, heap.Number(float64(i)))
			}
			for i := 1; i <= 8; i++ {
				tab.Delete(nil, heap.Number(float64(i)))
			}
		}
		type stop struct{}
		var stopped bool
		func() {
			defer func() {
				if _, ok := recover().(stop); ok {
					stopped = true
				}
			}()
			tab.Next(poll.Func(func() { panic(stop{}) }), &c)
		}()
		if !stopped {
			t.Errorf("NextPolled did not poll on long generation chain")
		}
	})

	t.Run("Coalesces unobserved compactions with live entry", func(t *testing.T) {
		var tab collection.Table
		tab.Add(nil, heap.Number(0))
		c := tab.Start()
		for range 100000 {
			for i := 1; i <= 8; i++ {
				tab.Add(nil, heap.Number(float64(i)))
			}
			for i := 1; i <= 8; i++ {
				tab.Delete(nil, heap.Number(float64(i)))
			}
		}
		if got := collection.GenerationChainLength(&c); got > 2 {
			t.Errorf("GenerationChainLength = %d, want <= 2", got)
		}
		k, _, ok := tab.Next(nil, &c)
		if !ok || k.Number() != 0 {
			t.Errorf("Next = (%v, %v), want (0, true)", k, ok)
		}
		if _, _, ok := tab.Next(nil, &c); ok {
			t.Error("expected end of iteration")
		}
	})

	t.Run("Coalesces unobserved compactions removing surviving entries", func(t *testing.T) {
		var tab collection.Table
		for i := range 20 {
			tab.Add(nil, heap.Number(float64(i)))
		}
		c := tab.Start()
		// Advance past 0, 1, 2 (cursor now sits at index 3, key 3).
		for want := range 3 {
			k, _, ok := tab.Next(nil, &c)
			if !ok || int(k.Number()) != want {
				t.Fatalf("Next = (%v, %v), want (%d, true)", k, ok, want)
			}
		}
		// Trigger multiple unobserved compactions deleting entries both before and after cursor.
		for _, del := range [][]int{
			{0, 2, 4, 6, 8, 10, 12, 14, 16, 18},
			{1, 5, 9, 13, 17},
			{3, 11},
		} {
			for _, k := range del {
				tab.Delete(nil, heap.Number(float64(k)))
			}
			for i := 100; i < 110; i++ {
				tab.Add(nil, heap.Number(float64(i)))
			}
			for i := 100; i < 110; i++ {
				tab.Delete(nil, heap.Number(float64(i)))
			}
		}
		tab.Add(nil, heap.Number(200))
		if got := collection.GenerationChainLength(&c); got > 2 {
			t.Errorf("GenerationChainLength = %d, want <= 2", got)
		}
		var got []int
		for {
			k, _, ok := tab.Next(nil, &c)
			if !ok {
				break
			}
			got = append(got, int(k.Number()))
		}
		want := []int{7, 15, 19, 200}
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("got[%d] = %d, want %d (full %v)", i, got[i], want[i], got)
			}
		}
	})

	t.Run("Abandoned weak cursors do not grow generation chain", func(t *testing.T) {
		var tab collection.Table
		tab.Add(nil, heap.Number(0))
		live := new(collection.Cursor)
		tab.StartWeak(nil, live)

		// Create and abandon weak cursors across GC + compaction cycles.
		var abandoned []weak.Pointer[collection.Cursor]
		for round := range 20 {
			for range 8 {
				c := new(collection.Cursor)
				tab.StartWeak(nil, c)
				abandoned = append(abandoned, weak.Make(c))
			}
			runtime.GC()
			runtime.GC()
			for i := 1; i <= 8; i++ {
				tab.Add(nil, heap.Number(float64(round*10+i)))
			}
			for i := 1; i <= 8; i++ {
				tab.Delete(nil, heap.Number(float64(round*10+i)))
			}
		}
		runtime.GC()
		runtime.GC()
		var stillAlive int
		for _, w := range abandoned {
			if w.Value() != nil {
				stillAlive++
			}
		}
		if stillAlive > 0 {
			t.Errorf("%d of %d abandoned weak cursors still alive after GC", stillAlive, len(abandoned))
		}
		if got := collection.GenerationChainLength(live); got > 2 {
			t.Errorf("GenerationChainLength = %d, want <= 2 after abandoned weak cursors GC", got)
		}
		k, _, ok := tab.Next(nil, live)
		if !ok || k.Number() != 0 {
			t.Errorf("Next = (%v, %v), want (0, true)", k, ok)
		}
		live.Release()
	})

	t.Run("Cleared generation does not link future generations", func(t *testing.T) {
		var tab collection.Table
		tab.Add(nil, heap.Number(1))
		c1 := tab.Start()
		tab.Clear(nil)
		for round := range 100 {
			tab.Add(nil, heap.Number(float64(round)))
			c2 := tab.Start()
			for i := 1; i <= 8; i++ {
				tab.Add(nil, heap.Number(float64(1000+i)))
			}
			for i := 1; i <= 8; i++ {
				tab.Delete(nil, heap.Number(float64(1000+i)))
			}
			c2.Release()
			if round < 99 {
				tab.Clear(nil)
			}
		}
		if got := collection.GenerationChainLength(&c1); got != 1 {
			t.Errorf("GenerationChainLength(&c1) after Clear = %d, want 1", got)
		}
		k, _, ok := tab.Next(nil, &c1)
		if !ok || k.Number() != 99 {
			t.Errorf("Next(&c1) = (%v, %v), want (99, true)", k, ok)
		}
		if _, _, ok := tab.Next(nil, &c1); ok {
			t.Error("expected end of iteration for c1")
		}
		c1.Release()
	})

	t.Run("Released cursors allow compaction coalescing", func(t *testing.T) {
		var tab collection.Table
		tab.Add(nil, heap.Number(0))
		c1 := tab.Start()
		for range 1000 {
			scan := tab.Start()
			for {
				if _, _, ok := tab.Next(nil, &scan); !ok {
					break
				}
			}
			scan.Release()
			for i := 1; i <= 8; i++ {
				tab.Add(nil, heap.Number(float64(i)))
			}
			for i := 1; i <= 8; i++ {
				tab.Delete(nil, heap.Number(float64(i)))
			}
		}
		if got := collection.GenerationChainLength(&c1); got > 2 {
			t.Errorf("GenerationChainLength(&c1) after released scans = %d, want <= 2", got)
		}
		k, _, ok := tab.Next(nil, &c1)
		if !ok || k.Number() != 0 {
			t.Errorf("Next(&c1) = (%v, %v), want (0, true)", k, ok)
		}
		c1.Release()
	})
}

func TestBigIntKeysHashAndAllocs(t *testing.T) {
	maxI64Plus1 := new(big.Int).Add(big.NewInt(math.MaxInt64), big.NewInt(1))
	minI64Minus1 := new(big.Int).Sub(big.NewInt(math.MinInt64), big.NewInt(1))
	multiPos := new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(42))
	multiNeg := new(big.Int).Neg(multiPos)
	hugePos := new(big.Int).Lsh(big.NewInt(1), 4096)

	nums := []*big.Int{
		big.NewInt(0),
		big.NewInt(1),
		big.NewInt(-1),
		big.NewInt(math.MinInt64),
		big.NewInt(math.MaxInt64),
		maxI64Plus1,
		minI64Minus1,
		multiPos,
		multiNeg,
		hugePos,
	}

	var tab collection.Table
	// Populate enough filler entries to force indexed open-addressing mode.
	for i := range 20 {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	for i, n := range nums {
		tab.Set(nil, heap.NewBigInt(nil, new(big.Int).Set(n)), heap.Number(float64(100+i)))
	}

	// Look up each key with a freshly allocated *big.Int to verify hash and equality consistency.
	for i, n := range nums {
		probe := heap.NewBigInt(nil, new(big.Int).Set(n))
		got, ok := tab.Get(nil, probe)
		if !ok || got.Number() != float64(100+i) {
			t.Errorf("Get(%s) = (%v, %t), want (%d, true)", n.String(), got, ok, 100+i)
		}
		if !tab.Has(nil, probe) {
			t.Errorf("Has(%s) = false, want true", n.String())
		}
	}

	// Distinct signs must not collide to the same entry.
	if got, ok := tab.Get(nil, heap.NewBigInt(nil, new(big.Int).Neg(hugePos))); ok {
		t.Errorf("Get(-hugePos) = (%v, true), want absent", got)
	}

	// Verify multi-word BigInt lookup allocates zero bytes on the heap.
	probeHuge := heap.NewBigInt(nil, new(big.Int).Set(hugePos))
	allocs := testing.AllocsPerRun(100, func() {
		if _, ok := tab.Get(nil, probeHuge); !ok {
			t.Fatal("probeHuge not found")
		}
	})
	if allocs != 0 {
		t.Errorf("AllocsPerRun(Table.Get(multiWordBigInt)) = %v, want 0", allocs)
	}

	// Delete and re-check absence.
	if !tab.Delete(nil, probeHuge) {
		t.Error("Delete(probeHuge) = false, want true")
	}
	if tab.Has(nil, probeHuge) {
		t.Error("Has(probeHuge) after Delete = true, want false")
	}
}

func TestSlotCount(t *testing.T) {
	limit := collection.MaxEntries()
	if got := collection.SlotCount(limit); got != 2*limit || got > 1<<26 {
		t.Errorf("slot count at limit = %d, want %d and at most 2^26", got, 2*limit)
	}
	if got := collection.SlotCount(limit/2 + 1); got != 2*limit {
		t.Errorf("rounded slot count = %d, want %d", got, 2*limit)
	}
	for _, n := range []int{limit + 1, 1<<29 + 1, 1 << 30, math.MaxInt} {
		if got := collection.SlotCount(n); got != 0 {
			t.Errorf("SlotCount(%d) = %d, want 0", n, got)
		}
	}
}

func TestReserveLimit(t *testing.T) {
	var tab collection.Table
	tab.Add(nil, heap.True)
	if tab.Reserve(nil, collection.MaxEntries()+1) {
		t.Error("accepted an oversized reservation")
	}
	if !tab.Has(nil, heap.True) || tab.Size() != 1 {
		t.Error("failed reservation changed the table")
	}
}

func TestPrevGenCollectedAfterIteratorFinishes(t *testing.T) {
	const n = 500000
	var tab collection.Table
	for i := range n {
		tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
	}

	var weakRemoved weak.Pointer[int32]
	func() {
		cur := tab.Start()
		// Step once so cur observes gen, then delete most entries to force compaction
		// that creates prevGen.removed.
		if _, _, ok := tab.Next(nil, &cur); !ok {
			t.Fatal("initial cursor step failed")
		}
		for i := 1; i < n-1; i++ {
			tab.Delete(nil, heap.Number(float64(i)))
		}
		weakRemoved = collection.WeakPrevGenRemoved(&tab)
		if weakRemoved.Value() == nil {
			t.Fatal("expected prevGen.removed to be populated while cursor is alive")
		}
		// Exhaust the cursor and let it go out of scope.
		for {
			if _, _, ok := tab.Next(nil, &cur); !ok {
				break
			}
		}
	}()

	// Without any further mutations on tab, GC must reclaim prevGen and its removed slice.
	for range 20 {
		runtime.GC()
		if weakRemoved.Value() == nil {
			break
		}
	}
	if weakRemoved.Value() != nil {
		t.Error("Table.prevGen.removed is still retained after all iterators finished")
	}
	runtime.KeepAlive(&tab)
}

func TestLazySlotsAndTombstoneSlack(t *testing.T) {
	// Object-only indexed table does not allocate slots.
	var objTab collection.Table
	for range 32 {
		o := heap.NewObject(nil)
		objTab.Set(nil, heap.RawObjectValue(o), heap.True)
	}
	if got := collection.SlotLen(&objTab); got != 0 {
		t.Errorf("object-only indexed table SlotLen = %d, want 0", got)
	}
	if objTab.Has(nil, heap.Number(1)) {
		t.Error("object-only table unexpectedly matched number key")
	}
	// First hashed key allocates slots lazily.
	objTab.Set(nil, heap.Number(1), heap.True)
	if got := collection.SlotLen(&objTab); got == 0 {
		t.Error("expected slots to be allocated on first hashed key")
	}

	// Alternating delete/set near MaxEntries does not compact on every set.
	prev := heap.SetMaxValueSliceLen(128)
	defer heap.SetMaxValueSliceLen(prev)

	var tab collection.Table
	for i := range 128 {
		if !tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i))) {
			t.Fatalf("Set(%d) failed", i)
		}
	}
	cur := tab.Start()
	for i := range 16 {
		tab.Delete(nil, heap.Number(float64(i)))
		if !tab.Set(nil, heap.Number(float64(1000+i)), heap.Number(float64(i))) {
			t.Fatalf("Set(%d) near MaxEntries failed", 1000+i)
		}
	}
	if err := collection.CheckInvariants(&tab); err != nil {
		t.Errorf("CheckInvariants failed: %v", err)
	}
	if got := collection.GenerationChainLength(&cur); got > 2 {
		t.Errorf("GenerationChainLength = %d, want <= 2 (bounded tombstone slack should avoid per-set compaction)", got)
	}
}

func TestTableDynamicMaxEntries(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	cases := []struct {
		name string
		key  func(i int) heap.Value
	}{
		{
			name: "number",
			key: func(i int) heap.Value {
				return heap.Number(float64(i))
			},
		},
		{
			name: "short_string",
			key: func(i int) heap.Value {
				return cx.NewString(wtf8.String("k" + strconv.Itoa(i)))
			},
		},
		{
			name: "bigint64",
			key: func(i int) heap.Value {
				return heap.BigIntFromInt64(int64(i))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var tab collection.Table
			// Insert enough entries to promote the table to indexed storage with spare capacity.
			const initial = 16
			for i := range initial {
				if !tab.Set(nil, tc.key(i), heap.Number(float64(i))) {
					t.Fatalf("Set(%d) failed", i)
				}
			}

			prev := heap.SetMaxValueSliceLen(initial)
			defer heap.SetMaxValueSliceLen(prev)

			// Updating an existing key must still succeed at the lowered limit.
			if !tab.Set(nil, tc.key(0), heap.Number(999)) {
				t.Errorf("Set(existing) failed at lowered MaxEntries=%d", initial)
			}
			// Inserting a new key must be rejected even though storage has spare capacity.
			if tab.Set(nil, tc.key(initial), heap.Number(float64(initial))) {
				t.Errorf("Set(new) succeeded past lowered MaxEntries=%d (size=%d)", initial, tab.Size())
			}
			if got := tab.Size(); got != initial {
				t.Errorf("Size() = %d, want %d", got, initial)
			}

			// Lowering further below current size must continue rejecting new keys.
			heap.SetMaxValueSliceLen(initial / 2)
			if tab.Set(nil, tc.key(initial+1), heap.Number(1)) {
				t.Errorf("Set(new) succeeded past lowered MaxEntries=%d", initial/2)
			}

			// Restoring the limit allows insertions to proceed again.
			heap.SetMaxValueSliceLen(prev)
			if !tab.Set(nil, tc.key(initial), heap.Number(float64(initial))) {
				t.Errorf("Set(new) failed after restoring MaxEntries")
			}
			if got := tab.Size(); got != initial+1 {
				t.Errorf("Size() = %d, want %d", got, initial+1)
			}
			if err := collection.CheckInvariants(&tab); err != nil {
				t.Errorf("CheckInvariants failed: %v", err)
			}
		})
	}
}

type workChargerPoller struct {
	polls   int
	debt    int
	charges []int
}

func (p *workChargerPoller) Poll() {
	p.polls++
	p.debt = 0
}

func (p *workChargerPoller) ChargeAlloc(bytes int) {
	if bytes <= 0 {
		return
	}
	p.charges = append(p.charges, bytes)
	if bytes >= poll.Interval-p.debt {
		p.Poll()
		return
	}
	p.debt += bytes
}

func TestTableSubIntervalResidualWork(t *testing.T) {
	t.Parallel()

	t.Run("Keys", func(t *testing.T) {
		var tab collection.Table
		const n = 2000
		for i := range n {
			tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
		}

		var p workChargerPoller
		keys := tab.Keys(&p)
		if len(keys) != n {
			t.Fatalf("len(Keys) = %d, want %d", len(keys), n)
		}
		if len(p.charges) < 2 || p.charges[len(p.charges)-1] != n {
			t.Errorf("Keys charges = %v, want trailing residual work charge of %d", p.charges, n)
		}

		// Repeated sub-interval calls must accumulate debt and trigger polls.
		const repeats = poll.Interval/n + 2
		for range repeats {
			_ = tab.Keys(&p)
		}
		if p.polls == 0 {
			t.Errorf("polls = 0 after %d Keys calls over %d entries, want > 0", repeats+1, n)
		}
	})

	t.Run("nextAfterDeletion", func(t *testing.T) {
		var tab collection.Table
		const total = 4000
		const tombstones = 1900
		for i := range total {
			tab.Set(nil, heap.Number(float64(i)), heap.Undefined)
		}
		// Keep entry 0 and entries > tombstones live so head stays at 0 and
		// live count remains above half of total (avoiding compaction).
		for i := 1; i <= tombstones; i++ {
			tab.Delete(nil, heap.Number(float64(i)))
		}

		var p workChargerPoller
		const repeats = poll.Interval/tombstones + 2
		for range repeats {
			c := tab.Start()
			k0, _, ok := tab.Next(&p, &c)
			if !ok || k0.Number() != 0 {
				t.Fatalf("first Next = (%v, %t), want (0, true)", k0, ok)
			}
			k1, _, ok := tab.Next(&p, &c)
			if !ok || k1.Number() != float64(tombstones+1) {
				t.Fatalf("second Next = (%v, %t), want (%d, true)", k1, ok, tombstones+1)
			}
		}
		if p.polls == 0 {
			t.Errorf("polls = 0 after %d tombstone scans of %d entries, want > 0", repeats, tombstones)
		}
	})
}

func TestTableReserveAllocPolling(t *testing.T) {
	t.Parallel()

	// Derive the block count from poll.AllocLimit so the test crosses poll.Interval
	// on both 64-bit and 32-bit targets.
	const blockSize = 128
	blocksNeeded := poll.AllocLimit[[blockSize]struct {
		key   heap.Value
		value heap.Value
	}]() + 2
	entriesNeeded := blocksNeeded * blockSize

	t.Run("ReserveFromEmptyChargesBlocks", func(t *testing.T) {
		var tab collection.Table
		var p workChargerPoller
		if !tab.Reserve(&p, entriesNeeded) {
			t.Fatalf("Reserve(%d) = false, want true", entriesNeeded)
		}
		if p.polls == 0 {
			t.Errorf("polls = 0 after Reserve(%d), want > 0", entriesNeeded)
		}
		if len(p.charges) < blocksNeeded {
			t.Errorf("len(charges) = %d, want >= %d", len(p.charges), blocksNeeded)
		}
	})

	t.Run("ReserveFromSmallChargesMigratedBlock", func(t *testing.T) {
		var tab collection.Table
		for i := range 4 {
			tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
		}
		var p workChargerPoller
		if !tab.Reserve(&p, entriesNeeded) {
			t.Fatalf("Reserve(%d) = false, want true", entriesNeeded)
		}
		if p.polls == 0 {
			t.Errorf("polls = 0 after Reserve(%d) from small, want > 0", entriesNeeded)
		}
		if got := tab.Size(); got != 4 {
			t.Errorf("Size() = %d, want 4", got)
		}
	})

	t.Run("ReserveInterruptsCleanlyUnderOnePollBudget", func(t *testing.T) {
		var tab collection.Table
		for i := range 4 {
			tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
		}
		type stop struct{}
		var stopped bool
		func() {
			defer func() {
				if _, ok := recover().(stop); ok {
					stopped = true
				}
			}()
			tab.Reserve(&interruptingWorkCharger{
				onPoll: func() {
					panic(stop{})
				},
			}, entriesNeeded)
		}()
		if !stopped {
			t.Errorf("Reserve(%d) did not interrupt under a 1-poll budget", entriesNeeded)
		}
		if got := tab.Size(); got != 4 {
			t.Errorf("Size() after interrupted Reserve = %d, want 4", got)
		}
		if err := collection.CheckInvariants(&tab); err != nil {
			t.Errorf("CheckInvariants after interrupted Reserve: %v", err)
		}
	})
}

type interruptingWorkCharger struct {
	debt   int
	onPoll func()
}

func (p *interruptingWorkCharger) Poll() {
	p.debt = 0
	p.onPoll()
}

func (p *interruptingWorkCharger) ChargeAlloc(bytes int) {
	if bytes <= 0 {
		return
	}
	if bytes >= poll.Interval-p.debt {
		p.Poll()
		return
	}
	p.debt += bytes
}

func TestWeakCursorDetachesOnMigrationAndExhaustion(t *testing.T) {
	const n = 200
	var tab collection.Table
	for i := range n {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}

	c1 := new(collection.Cursor)
	c2 := new(collection.Cursor)
	tab.StartWeak(nil, c1)
	tab.StartWeak(nil, c2)

	// Step both cursors once, then delete most entries to force compaction into prevGen.
	if k, _, ok := tab.Next(nil, c1); !ok || k.Number() != 0 {
		t.Fatalf("c1 first Next = (%v, %t), want (0, true)", k, ok)
	}
	if k, _, ok := tab.Next(nil, c2); !ok || k.Number() != 0 {
		t.Fatalf("c2 first Next = (%v, %t), want (0, true)", k, ok)
	}
	for i := 1; i < n-2; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	weakRemoved := collection.WeakPrevGenRemoved(&tab)
	if weakRemoved.Value() == nil {
		t.Fatal("expected prevGen.removed to be populated after compaction")
	}

	// Retiring the generation keeps tracking live weak cursors until they migrate or release.
	if active, _, _ := collection.CursorGenWeakCursorStorage(c1); active != 2 {
		t.Errorf("retired generation weakCursors immediately after compaction = active %d, want 2", active)
	}

	// Migrating c1 and c2 to the new generation still yields the surviving entries in order.
	if k, _, ok := tab.Next(nil, c1); !ok || k.Number() != float64(n-2) {
		t.Fatalf("c1 migrated Next = (%v, %t), want (%d, true)", k, ok, n-2)
	}
	if k, _, ok := tab.Next(nil, c2); !ok || k.Number() != float64(n-2) {
		t.Fatalf("c2 migrated Next = (%v, %t), want (%d, true)", k, ok, n-2)
	}
	if active, _, _ := collection.WeakCursorStorage(&tab); active != 2 {
		t.Errorf("gen weakActive after migrations = %d, want 2", active)
	}

	// Exhaust c1 and c2 via Next without calling Release() manually.
	if k, _, ok := tab.Next(nil, c1); !ok || k.Number() != float64(n-1) {
		t.Fatalf("c1 last Next = (%v, %t), want (%d, true)", k, ok, n-1)
	}
	if _, _, ok := tab.Next(nil, c1); ok {
		t.Error("expected c1 to be exhausted")
	}
	if k, _, ok := tab.Next(nil, c2); !ok || k.Number() != float64(n-1) {
		t.Fatalf("c2 last Next = (%v, %t), want (%d, true)", k, ok, n-1)
	}
	if _, _, ok := tab.Next(nil, c2); ok {
		t.Error("expected c2 to be exhausted")
	}
	// Calling Next again on an exhausted weak cursor remains safe and returns false.
	if _, _, ok := tab.Next(nil, c1); ok {
		t.Error("re-calling Next on exhausted weak cursor returned ok=true")
	}

	if active, length, capacity := collection.WeakCursorStorage(&tab); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("gen weakCursors after exhaustion = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}

	// Verify NextDirect also detaches a weak cursor upon exhaustion on a table without deleted entries.
	var clean collection.Table
	clean.Set(nil, heap.Number(1), heap.Number(10))
	c3 := new(collection.Cursor)
	clean.StartWeak(nil, c3)
	if k, _, ok, fast := clean.NextDirect(c3); !fast || !ok || k.Number() != 1 {
		t.Fatalf("c3 NextDirect = (%v, %t, fast=%t), want (1, true, true)", k, ok, fast)
	}
	if _, _, ok, fast := clean.NextDirect(c3); !fast || ok {
		t.Errorf("c3 exhausted NextDirect = (ok=%t, fast=%t), want (false, true)", ok, fast)
	}
	if active, length, capacity := collection.WeakCursorStorage(&clean); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("clean gen weakCursors after NextDirect exhaustion = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}

	// Even while c1 and c2 remain live Go values, prevGen.removed must be reclaimed by GC.
	for range 20 {
		runtime.GC()
		if weakRemoved.Value() == nil {
			break
		}
	}
	if weakRemoved.Value() != nil {
		t.Error("prevGen.removed still retained while exhausted weak cursors remain in scope")
	}
	runtime.KeepAlive(c1)
	runtime.KeepAlive(c2)
	runtime.KeepAlive(&tab)
}

func TestClearEmptyTableReleasesStaleGeneration(t *testing.T) {
	var tab collection.Table
	for range 16 {
		c := new(collection.Cursor)
		tab.StartWeak(nil, c)
	}
	if !collection.HasGeneration(&tab) {
		t.Fatal("expected generation to be present after StartWeak on empty table")
	}

	// Clear on an empty table must still detach stale generation and weakCursors.
	tab.Clear(nil)
	if collection.HasGeneration(&tab) {
		t.Error("Clear on empty table retained stale generation")
	}
	if active, length, capacity := collection.WeakCursorStorage(&tab); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("weakCursors after empty Clear = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}

	// A cursor created before Clear on an empty table still sees newly added entries afterward.
	c := new(collection.Cursor)
	tab.StartWeak(nil, c)
	tab.Clear(nil)
	tab.Set(nil, heap.Number(7), heap.Number(70))
	if k, v, ok := tab.Next(nil, c); !ok || k.Number() != 7 || v.Number() != 70 {
		t.Errorf("Next after empty Clear = (%v, %v, %t), want (7, 70, true)", k, v, ok)
	}
	if _, _, ok := tab.Next(nil, c); ok {
		t.Error("expected cursor to be exhausted")
	}
	if err := collection.CheckInvariants(&tab); err != nil {
		t.Errorf("CheckInvariants: %v", err)
	}
}

func TestSweepWeakCursorsClearsAndShrinks(t *testing.T) {
	var tab collection.Table
	const total = 256
	const keepCount = 4
	kept := make([]*collection.Cursor, keepCount)
	for i := range total {
		c := new(collection.Cursor)
		tab.StartWeak(nil, c)
		if i < keepCount {
			kept[i] = c
		}
	}
	_, _, peakCap := collection.WeakCursorStorage(&tab)
	if peakCap < total {
		t.Fatalf("peak weakCursors cap = %d, want >= %d", peakCap, total)
	}

	// Advance at least 2 GC cycles so dead weak cursors are collected and eligible for sweep.
	runtime.GC()
	runtime.GC()

	// Trigger a sweep on the current generation via StartWeak (when weakActive <= cap/4, or at capacity).
	extra := new(collection.Cursor)
	tab.StartWeak(nil, extra)
	extra.Release()

	// Verify weakCursors shrunk well below peakCap while preserving the kept cursors.
	active, length, capacity := collection.WeakCursorStorage(&tab)
	if active != keepCount || length != keepCount {
		t.Errorf("gen weakCursors after sweep = (active=%d, len=%d), want (%d, %d)", active, length, keepCount, keepCount)
	}
	if capacity >= peakCap {
		t.Errorf("gen weakCursors cap = %d, want < %d after shrinking", capacity, peakCap)
	}

	// Trigger a compaction (keep key 0 live so head stays 0 and dead-head >= live).
	for i := range 16 {
		tab.Add(nil, heap.Number(float64(i)))
	}
	for i := 1; i < 16; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}

	// Retiring the generation into prevGen preserves tracking for the still-live weak cursors
	// until they are released.
	if active, _, _ := collection.PrevGenWeakCursorStorage(&tab); active != keepCount {
		t.Errorf("prevGen weakCursors after compaction = active %d, want %d", active, keepCount)
	}

	for _, c := range kept {
		c.Release()
	}
	if active, length, capacity := collection.PrevGenWeakCursorStorage(&tab); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("prevGen weakCursors after releasing kept cursors = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}
	runtime.KeepAlive(kept)
}

func TestAddWeakCursorAmortizedComplexity(t *testing.T) {
	var tab collection.Table
	// Fill weakCursors to 2^10 - 1 = 1023 live cursors plus 1 churned slot.
	const liveCount = 1023
	live := make([]*collection.Cursor, liveCount)
	for i := range live {
		c := new(collection.Cursor)
		tab.StartWeak(nil, c)
		live[i] = c
	}

	// Add 1 more cursor to hit cap=1024, then release it so 1 slot is dead.
	first := new(collection.Cursor)
	tab.StartWeak(nil, first)
	first.Release()

	// Advance 2 GC cycles so the next StartWeak at len==cap triggers sweepWeakCursors.
	runtime.GC()
	runtime.GC()

	var p workChargerPoller
	const churn = 2000
	for range churn {
		c := new(collection.Cursor)
		tab.StartWeak(&p, c)
		c.Release()
	}

	// Without geometric growth hysteresis, each iteration would sweep all 1023 live cursors
	// (~2,000,000 steps). With hysteresis, total work stays O(liveCount + churn).
	var totalCharge int
	for _, ch := range p.charges {
		totalCharge += ch
	}
	const maxExpectedWork = 200_000
	if totalCharge > maxExpectedWork {
		t.Errorf("addWeakCursor churn charged %d work units (polls=%d), want <= %d (O(1) amortized)", totalCharge, p.polls, maxExpectedWork)
	}
	for _, c := range live {
		c.Release()
	}
	runtime.KeepAlive(live)
}

func TestAdvanceGenerationRepeatedSingleMerges(t *testing.T) {
	var tab collection.Table
	const initial = 2000
	for i := range initial {
		tab.Add(nil, heap.Number(float64(i)))
	}
	cur := tab.Start()
	// Advance once so cur stays in prevGen.
	if k, _, ok := tab.Next(nil, &cur); !ok || k.Number() != 0 {
		t.Fatalf("initial Next = (%v, %t), want (0, true)", k, ok)
	}
	// Delete half the entries to create prevGen with ~1000 removed indices.
	for i := 1; i <= 1000; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}

	lastPtr, lastLen, _ := collection.PrevGenRemovedBacking(&tab)
	if lastPtr == nil || lastLen == 0 {
		t.Fatal("expected prevGen.removed to be populated")
	}

	// Repeatedly trigger compactions that delete 1 surviving entry from prevGen plus
	// enough newer entries to trigger compaction.
	const rounds = 200
	var reallocs int
	nextFresh := initial
	for r := range rounds {
		// Delete 1 surviving entry from prevGen.
		tab.Delete(nil, heap.Number(float64(1001+r)))
		// Add and delete enough newer entries so dead >= live and compaction runs.
		need := tab.Size() + 8
		for j := range need {
			tab.Add(nil, heap.Number(float64(nextFresh+j)))
		}
		for j := range need {
			tab.Delete(nil, heap.Number(float64(nextFresh+j)))
		}
		nextFresh += need

		ptr, length, _ := collection.PrevGenRemovedBacking(&tab)
		if ptr == nil {
			t.Fatalf("round %d: prevGen.removed unexpectedly nil", r)
		}
		if length <= lastLen {
			t.Fatalf("round %d: prevGen.removed len = %d, want > %d", r, length, lastLen)
		}
		if ptr != lastPtr {
			reallocs++
			lastPtr = ptr
		}
		lastLen = length
	}

	// Geometric growth keeps reallocations logarithmic (at most a handful) instead of O(rounds).
	if reallocs > 8 {
		t.Errorf("prev.removed reallocated %d times over %d single-entry merges, want <= 8", reallocs, rounds)
	}
	if got := collection.GenerationChainLength(&cur); got > 2 {
		t.Errorf("GenerationChainLength = %d, want <= 2", got)
	}

	// Verify cursor yields the exact remaining entries in insertion order.
	var got []int
	for {
		k, _, ok := tab.Next(nil, &cur)
		if !ok {
			break
		}
		got = append(got, int(k.Number()))
	}
	wantCount := initial - 1 - 1000 - rounds
	if len(got) != wantCount {
		t.Fatalf("cursor yielded %d entries, want %d", len(got), wantCount)
	}
	for i, v := range got {
		want := 1001 + rounds + i
		if v != want {
			t.Fatalf("got[%d] = %d, want %d", i, v, want)
		}
	}
	cur.Release()
}

func TestConcurrentGCReclaimsWeakCursorsWithoutShading(t *testing.T) {
	var tab collection.Table
	tab.Add(nil, heap.Number(0))

	// Create and abandon weak cursors while continuously mutating/compacting the table
	// and triggering GC. Epoch gating must prevent weak.Pointer.Value() from shading
	// dying cursors or prevGen indefinitely.
	var abandoned []weak.Pointer[collection.Cursor]
	for round := range 30 {
		for range 16 {
			c := new(collection.Cursor)
			tab.StartWeak(nil, c)
			abandoned = append(abandoned, weak.Make(c))
		}
		for i := 1; i <= 16; i++ {
			tab.Add(nil, heap.Number(float64(round*100+i)))
		}
		for i := 1; i <= 16; i++ {
			tab.Delete(nil, heap.Number(float64(round*100+i)))
		}
		if round%3 == 0 {
			runtime.GC()
		}
	}

	// Verify prevGen is also reclaimed while the table continues compacting newer entries.
	var weakRemoved weak.Pointer[int32]
	func() {
		var tmp collection.Table
		for i := range 2000 {
			tmp.Add(nil, heap.Number(float64(i)))
		}
		c := new(collection.Cursor)
		tmp.StartWeak(nil, c)
		for i := 1; i < 1999; i++ {
			tmp.Delete(nil, heap.Number(float64(i)))
		}
		weakRemoved = collection.WeakPrevGenRemoved(&tmp)
		c = nil
		for round := range 20 {
			for i := range 16 {
				tmp.Add(nil, heap.Number(float64(10000+round*100+i)))
			}
			for i := range 16 {
				tmp.Delete(nil, heap.Number(float64(10000+round*100+i)))
			}
			runtime.GC()
			if weakRemoved.Value() == nil {
				break
			}
		}
		runtime.KeepAlive(&tmp)
	}()

	for range 20 {
		runtime.GC()
		var alive int
		for _, w := range abandoned {
			if w.Value() != nil {
				alive++
			}
		}
		if alive == 0 {
			break
		}
	}

	var stillAlive int
	for _, w := range abandoned {
		if w.Value() != nil {
			stillAlive++
		}
	}
	if stillAlive > 0 {
		t.Errorf("%d of %d abandoned weak cursors still alive after GC", stillAlive, len(abandoned))
	}
	if weakRemoved.Value() != nil {
		t.Error("prevGen.removed was still retained across concurrent compactions and GC")
	}
	runtime.KeepAlive(&tab)
}

func TestWeakCursorTwoIteratorFIFOChurnBounded(t *testing.T) {
	var tab collection.Table
	tab.Add(nil, heap.Number(1))

	// Sustained 2-iterator FIFO churn without GC must stay O(1) in weakCursors capacity.
	prev := new(collection.Cursor)
	tab.StartWeak(nil, prev)
	for range 2000 {
		next := new(collection.Cursor)
		tab.StartWeak(nil, next)
		prev.Release()
		prev = next
	}
	active, length, capacity := collection.WeakCursorStorage(&tab)
	if active != 1 {
		t.Errorf("weakActive after FIFO churn = %d, want 1", active)
	}
	if length > 2 || capacity > 8 {
		t.Errorf("weakCursors after 2000 FIFO iterations = (len=%d, cap=%d), want O(1) (len<=2, cap<=8)", length, capacity)
	}
	if err := collection.CheckInvariants(&tab); err != nil {
		t.Errorf("CheckInvariants after FIFO churn: %v", err)
	}

	// Releasing the last live cursor releases weakCursors immediately.
	prev.Release()
	if active, length, capacity := collection.WeakCursorStorage(&tab); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("weakCursors with 0 live cursors = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}
	if err := collection.CheckInvariants(&tab); err != nil {
		t.Errorf("CheckInvariants after release: %v", err)
	}
}

func TestWeakCursorRetiredGenerationAndZeroLiveRelease(t *testing.T) {
	// (a) Compaction with a live strong cursor keeps live weak cursors tracked on the retired
	// generation and drops them once released, while sweeping abandoned weak cursors even when a
	// strong cursor is present.
	var tab collection.Table
	for i := range 32 {
		tab.Add(nil, heap.Number(float64(i)))
	}
	strong := tab.Start()
	weakCursors := make([]*collection.Cursor, 128)
	for i := range weakCursors {
		c := new(collection.Cursor)
		tab.StartWeak(nil, c)
		weakCursors[i] = c
	}
	for range 64 {
		c := new(collection.Cursor)
		tab.StartWeak(nil, c)
	}
	runtime.GC()
	runtime.GC()
	for i := 1; i < 32; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	if active, _, _ := collection.PrevGenWeakCursorStorage(&tab); active != len(weakCursors) {
		t.Errorf("prevGen weakCursors active after compaction with strong cursor = %d, want %d", active, len(weakCursors))
	}
	for _, c := range weakCursors {
		c.Release()
	}
	if active, length, capacity := collection.PrevGenWeakCursorStorage(&tab); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("prevGen weakCursors after releasing weak cursors = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}
	strong.Release()

	// (b) Clear() releases weakCursors on the retired generation.
	var tab2 collection.Table
	for i := range 16 {
		tab2.Add(nil, heap.Number(float64(i)))
	}
	for range 64 {
		c := new(collection.Cursor)
		tab2.StartWeak(nil, c)
	}
	tab2.Clear(nil)
	if collection.HasGeneration(&tab2) {
		t.Error("Clear() retained generation")
	}
	if active, length, capacity := collection.WeakCursorStorage(&tab2); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("weakCursors after Clear() = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}

	// (c) Abandoning all weak cursors without Release() releases cursor storage after GC + compaction.
	var tab3 collection.Table
	for i := range 32 {
		tab3.Add(nil, heap.Number(float64(i)))
	}
	for range 128 {
		c := new(collection.Cursor)
		tab3.StartWeak(nil, c)
	}
	runtime.GC()
	runtime.GC()
	for i := 1; i < 32; i++ {
		tab3.Delete(nil, heap.Number(float64(i)))
	}
	if collection.HasGeneration(&tab3) {
		t.Error("table retained generation after all weak cursors were GC'd and compacted")
	}
	if active, length, capacity := collection.WeakCursorStorage(&tab3); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("weakCursors with 0 live GC'd cursors = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}
}

func TestDormantIteratorBoundedGenerationHistory(t *testing.T) {
	for _, dormantWeak := range []bool{false, true} {
		name := "strong dormant"
		if dormantWeak {
			name = "weak dormant"
		}
		t.Run(name, func(t *testing.T) {
			var tab collection.Table
			const initial = 32
			for i := range initial {
				tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
			}
			dormant := new(collection.Cursor)
			if dormantWeak {
				tab.StartWeak(nil, dormant)
			} else {
				*dormant = tab.Start()
			}
			// Advance dormant cursor past the first 4 entries.
			for i := range 4 {
				k, _, ok := tab.Next(nil, dormant)
				if !ok || k.Number() != float64(i) {
					t.Fatalf("initial Next #%d = (%v, %t), want (%d, true)", i, k, ok, i)
				}
			}

			// Trigger initial compaction so dormant holds G_0.
			for i := 4; i < 28; i++ {
				tab.Delete(nil, heap.Number(float64(i)))
			}

			// Repeatedly run short-lived strong (forEach-style) and weak (for-of-style)
			// iterations that add and delete entries, triggering many compactions.
			const rounds = 60
			for r := range rounds {
				base := 1000 + r*32
				for i := range 32 {
					tab.Set(nil, heap.Number(float64(base+i)), heap.Number(float64(base+i)))
				}
				if r%2 == 0 {
					c := tab.Start()
					tab.Next(nil, &c)
					for i := range 32 {
						tab.Delete(nil, heap.Number(float64(base+i)))
					}
					c.Release()
				} else {
					wc := new(collection.Cursor)
					tab.StartWeak(nil, wc)
					tab.Next(nil, wc)
					for i := range 32 {
						tab.Delete(nil, heap.Number(float64(base+i)))
					}
					wc.Release()
				}
			}

			if got := collection.GenerationChainLength(dormant); got > 5 {
				t.Errorf("GenerationChainLength after %d compaction rounds = %d, want <= 5", rounds, got)
			}
			// Retained removed indices across the entire chain must stay bounded by table size,
			// not grow with cumulative deletions (rounds * 32 = 1920).
			if got := collection.GenerationRemovedLen(dormant); got > initial*3 {
				t.Errorf("GenerationRemovedLen after %d compaction rounds = %d, want <= %d", rounds, got, initial*3)
			}

			// After two GC cycles and one more compaction, epoch-gated intermediate nodes
			// collapse all the way down to dormant's generation and t.gen.
			runtime.GC()
			runtime.GC()
			for i := range 32 {
				tab.Set(nil, heap.Number(float64(8000+i)), heap.Number(float64(8000+i)))
			}
			for i := range 32 {
				tab.Delete(nil, heap.Number(float64(8000+i)))
			}
			if got := collection.GenerationChainLength(dormant); got > 2 {
				t.Errorf("GenerationChainLength after GC + compaction = %d, want <= 2", got)
			}

			// Add two new entries and verify exact ECMA-262 insertion order from dormant cursor.
			tab.Set(nil, heap.Number(9001), heap.Number(9001))
			tab.Set(nil, heap.Number(9002), heap.Number(9002))
			want := []float64{28, 29, 30, 31, 9001, 9002}
			if got := rest(&tab, dormant); !slices.Equal(got, want) {
				t.Errorf("dormant cursor keys = %v, want %v", got, want)
			}
			dormant.Release()
		})

		t.Run(name+" Clear drops all chained history", func(t *testing.T) {
			var tab collection.Table
			for i := range 32 {
				tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
			}
			dormant := new(collection.Cursor)
			if dormantWeak {
				tab.StartWeak(nil, dormant)
			} else {
				*dormant = tab.Start()
			}
			// Build a multi-generation chain with live cursors at intermediate generations.
			var mid []collection.Cursor
			for r := range 5 {
				base := 100 + r*32
				for i := range 32 {
					tab.Set(nil, heap.Number(float64(base+i)), heap.Number(float64(base+i)))
				}
				mid = append(mid, tab.Start())
				for i := range 30 {
					tab.Delete(nil, heap.Number(float64(base+i)))
				}
			}

			tab.Clear(nil)
			if got := collection.GenerationChainLength(dormant); got != 1 {
				t.Errorf("GenerationChainLength after Clear = %d, want 1", got)
			}
			if got := collection.GenerationRemovedLen(dormant); got != 0 {
				t.Errorf("GenerationRemovedLen after Clear = %d, want 0", got)
			}

			tab.Set(nil, heap.Number(42), heap.Number(42))
			tab.Set(nil, heap.Number(43), heap.Number(43))
			if got, want := rest(&tab, dormant), []float64{42, 43}; !slices.Equal(got, want) {
				t.Errorf("dormant cursor after Clear = %v, want %v", got, want)
			}
			dormant.Release()
			for i := range mid {
				mid[i].Release()
			}
		})
	}
}

func TestAbandonedWeakCursorsAcrossRetiredGenerationsDrain(t *testing.T) {
	var tab collection.Table
	const initial = 32
	for i := range initial {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	dormant := tab.Start()
	for i := range 4 {
		if k, _, ok := tab.Next(nil, &dormant); !ok || k.Number() != float64(i) {
			t.Fatalf("initial Next #%d = (%v, %t), want (%d, true)", i, k, ok, i)
		}
	}
	for i := 4; i < 28; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}

	// Create and abandon weak cursors across multiple retired generations without calling Release.
	const rounds = 15
	for r := range rounds {
		base := 1000 + r*32
		for i := range 32 {
			tab.Set(nil, heap.Number(float64(base+i)), heap.Number(float64(base+i)))
		}
		for range 8 {
			wc := new(collection.Cursor)
			tab.StartWeak(nil, wc)
		}
		for i := range 32 {
			tab.Delete(nil, heap.Number(float64(base+i)))
		}
	}

	// After GC cycles and a compaction, all retired generations whose weak cursors were GC'd
	// must sweep and collapse back to dormant's generation and t.gen.
	for range 4 {
		runtime.GC()
		runtime.GC()
		for i := range 32 {
			tab.Set(nil, heap.Number(float64(9000+i)), heap.Number(float64(9000+i)))
		}
		for i := range 32 {
			tab.Delete(nil, heap.Number(float64(9000+i)))
		}
		if collection.GenerationChainLength(&dormant) <= 2 {
			break
		}
	}
	if got := collection.GenerationChainLength(&dormant); got > 2 {
		t.Errorf("GenerationChainLength after GC + compaction = %d, want <= 2", got)
	}
	if got := collection.GenerationRemovedLen(&dormant); got > initial*2 {
		t.Errorf("GenerationRemovedLen = %d, want <= %d", got, initial*2)
	}

	want := []float64{28, 29, 30, 31}
	if got := rest(&tab, &dormant); !slices.Equal(got, want) {
		t.Errorf("dormant cursor keys = %v, want %v", got, want)
	}
	dormant.Release()
}

func TestAlternatingStrongCursorsBoundedGenerationChain(t *testing.T) {
	var tab collection.Table
	const initial = 32
	for i := range initial {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	dormant := tab.Start()
	for i := range 4 {
		if k, _, ok := tab.Next(nil, &dormant); !ok || k.Number() != float64(i) {
			t.Fatalf("initial Next #%d = (%v, %t), want (%d, true)", i, k, ok, i)
		}
	}
	for i := 4; i < 28; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}

	// Alternate overlapping strong cursors: start c2 on the newer generation before releasing c1
	// on the older generation so t.gen.prev always has a live cursor at compaction time.
	const rounds = 60
	c1 := tab.Start()
	for r := range rounds {
		base := 1000 + r*32
		for i := range 32 {
			tab.Set(nil, heap.Number(float64(base+i)), heap.Number(float64(base+i)))
		}
		for i := range 32 {
			tab.Delete(nil, heap.Number(float64(base+i)))
		}
		c2 := tab.Start()
		c1.Release()
		c1 = c2
	}

	if got := collection.GenerationChainLength(&dormant); got > 4 {
		t.Errorf("GenerationChainLength after %d alternating strong cursor rounds = %d, want <= 4", rounds, got)
	}
	if got := collection.GenerationRemovedLen(&dormant); got > initial*3 {
		t.Errorf("GenerationRemovedLen after %d alternating strong cursor rounds = %d, want <= %d", rounds, got, initial*3)
	}

	want := []float64{28, 29, 30, 31}
	if got := rest(&tab, &dormant); !slices.Equal(got, want) {
		t.Errorf("dormant cursor keys = %v, want %v", got, want)
	}
	c1.Release()
	dormant.Release()
}

func TestConcurrentGCNoShadingUnreachableGeneration(t *testing.T) {
	prevProcs := runtime.GOMAXPROCS(2)
	defer runtime.GOMAXPROCS(prevProcs)

	var tab collection.Table
	const initial = 200
	for i := range initial {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	var weakRemoved weak.Pointer[int32]
	func() {
		c := new(collection.Cursor)
		tab.StartWeak(nil, c)
		// Trigger a single compaction so prevGen holds removed entries and is only reachable via c.
		for i := 1; i <= 105; i++ {
			tab.Delete(nil, heap.Number(float64(i)))
		}
		weakRemoved = collection.WeakPrevGenRemoved(&tab)
		if weakRemoved.Value() == nil {
			t.Fatal("expected prevGen.removed to be populated")
		}
	}()

	var cycles atomic.Int32
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Go(func() {
		for !stop.Load() {
			runtime.GC()
			cycles.Add(1)
			runtime.Gosched()
		}
	})

	// Continuously mutate and compact (including deleting surviving entries from the retired
	// generation and churning short-lived cursors) while concurrent GC runs.
	nextSurviving := 106
	for round := 0; cycles.Load() < 8; round++ {
		if nextSurviving < initial-1 {
			tab.Delete(nil, heap.Number(float64(nextSurviving)))
			nextSurviving++
		}
		c := tab.Start()
		base := 10000 + round*128
		for i := range 128 {
			tab.Add(nil, heap.Number(float64(base+i)))
		}
		for i := range 128 {
			tab.Delete(nil, heap.Number(float64(base+i)))
		}
		c.Release()
		if round&7 == 0 {
			runtime.Gosched()
		}
	}
	stop.Store(true)
	wg.Wait()
	runtime.GC()

	if weakRemoved.Value() != nil {
		t.Error("unreachable retired generation was shaded across concurrent GC cycles")
	}
	runtime.KeepAlive(&tab)
}

func TestMergeRemovedZeroLiveClearsAncestors(t *testing.T) {
	var tab collection.Table
	for i := range 32 {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	c0 := tab.Start()
	// Delete 20 entries to create G_0 with a non-empty removed slice and live == 12.
	for i := range 20 {
		tab.Delete(nil, heap.Number(float64(i)))
	}

	c1 := tab.Start()
	// Add 24 entries and delete 20 of them so G_1 is retired after G_0 with non-empty removed.
	for i := 100; i < 124; i++ {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	for i := 100; i < 120; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	if got := collection.GenerationRemovedLen(&c0); got == 0 {
		t.Fatal("expected non-empty removed history on G_0 before clearing")
	}

	// Add a surviving entry in t.gen so t.live > 0, then delete every entry from G_0 and G_1
	// plus enough newer entries to trigger compaction via mergeRemoved with dst.live == 0.
	tab.Set(nil, heap.Number(9999), heap.Number(9999))
	for i := 20; i < 32; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	for i := 120; i < 124; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	for i := 200; i < 220; i++ {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	for i := 200; i < 220; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}

	if got := collection.GenerationChainLength(&c0); got != 1 {
		t.Errorf("GenerationChainLength(c0) after mergeRemoved zero-live = %d, want 1", got)
	}
	if got := collection.GenerationRemovedLen(&c0); got != 0 {
		t.Errorf("GenerationRemovedLen(c0) after mergeRemoved zero-live = %d, want 0", got)
	}
	if got := collection.GenerationRemovedLen(&c1); got != 0 {
		t.Errorf("GenerationRemovedLen(c1) after mergeRemoved zero-live = %d, want 0", got)
	}

	want := []float64{9999}
	if got := rest(&tab, &c0); !slices.Equal(got, want) {
		t.Errorf("c0 keys = %v, want %v", got, want)
	}
	if got := rest(&tab, &c1); !slices.Equal(got, want) {
		t.Errorf("c1 keys = %v, want %v", got, want)
	}
	c0.Release()
	c1.Release()
}

func TestDormantIteratorWithContinuousAbandonedWeakCursorsBounded(t *testing.T) {
	for _, dormantWeak := range []bool{false, true} {
		name := "strong dormant"
		if dormantWeak {
			name = "weak dormant"
		}
		t.Run(name, func(t *testing.T) {
			var tab collection.Table
			const initial = 32
			for i := range initial {
				tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
			}
			dormant := new(collection.Cursor)
			if dormantWeak {
				tab.StartWeak(nil, dormant)
			} else {
				*dormant = tab.Start()
			}
			for i := range 4 {
				if k, _, ok := tab.Next(nil, dormant); !ok || k.Number() != float64(i) {
					t.Fatalf("initial Next #%d = (%v, %t), want (%d, true)", i, k, ok, i)
				}
			}
			for i := 4; i < 28; i++ {
				tab.Delete(nil, heap.Number(float64(i)))
			}

			// Continuously create and abandon weak cursors across many rounds while periodic GC
			// runs. Even though t.gen.prev is continuously replaced with a young weakGenLink,
			// older retired generations must still collapse into dormant's generation.
			const rounds = 60
			for r := range rounds {
				base := 1000 + r*32
				for i := range 32 {
					tab.Set(nil, heap.Number(float64(base+i)), heap.Number(float64(base+i)))
				}
				wc := new(collection.Cursor)
				tab.StartWeak(nil, wc)
				for i := range 32 {
					tab.Delete(nil, heap.Number(float64(base+i)))
				}
				if r%6 == 5 {
					runtime.GC()
					runtime.GC()
				}
			}

			// The chain must stay bounded by roughly the rounds within the last 2 GC cycles,
			// far below the total number of rounds (60 rounds * 32 = 1920 removed entries).
			if got := collection.GenerationChainLength(dormant); got > 20 {
				t.Errorf("GenerationChainLength after %d rounds with abandoned weak cursors = %d, want <= 20", rounds, got)
			}
			if got := collection.GenerationRemovedLen(dormant); got > initial+12*32 {
				t.Errorf("GenerationRemovedLen after %d rounds = %d, want <= %d", rounds, got, initial+12*32)
			}

			// After 2 more GC cycles and one compaction without new cursors, all remaining
			// abandoned generations collapse down to dormant's generation and t.gen.
			runtime.GC()
			runtime.GC()
			for i := range 32 {
				tab.Set(nil, heap.Number(float64(8000+i)), heap.Number(float64(8000+i)))
			}
			for i := range 32 {
				tab.Delete(nil, heap.Number(float64(8000+i)))
			}
			if got := collection.GenerationChainLength(dormant); got > 2 {
				t.Errorf("GenerationChainLength after final GC + compaction = %d, want <= 2", got)
			}
			if got := collection.GenerationRemovedLen(dormant); got > initial {
				t.Errorf("GenerationRemovedLen after final GC + compaction = %d, want <= %d", got, initial)
			}

			// Verify exact ECMA-262 insertion order from the dormant cursor.
			tab.Set(nil, heap.Number(9001), heap.Number(9001))
			want := []float64{28, 29, 30, 31, 9001}
			if got := rest(&tab, dormant); !slices.Equal(got, want) {
				t.Errorf("dormant cursor keys = %v, want %v", got, want)
			}
			dormant.Release()
		})
	}
}

func TestBufferNodeLiveTracksPredecessorAndClearsPromptly(t *testing.T) {
	var tab collection.Table
	for i := range 24 {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	dormant := new(collection.Cursor)
	tab.StartWeak(nil, dormant)
	// Delete 16 entries from the back (keeping key 0 so t.head == 0) to trigger compaction and
	// retire G_0 with live == 8 (entries 0..7).
	for i := 8; i < 24; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}

	// Add 100 newer entries in t.gen, then delete all 8 surviving entries from G_0 plus enough
	// newer entries (keeping 100 so t.head == 0? No, deleting 0..7 advances head to 8, so delete
	// from the back of 100..199 to trigger compaction while G_0 is still epoch-gated).
	for i := 100; i < 200; i++ {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	for i := range 8 {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	for i := 108; i < 200; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}

	// Because all 8 entries from G_0 were deleted, t.gen must clear immediately (t.gen == nil)
	// instead of creating a buffer node sized to t.live.
	if collection.HasGeneration(&tab) {
		t.Error("table retained t.gen after all predecessor entries were deleted")
	}

	want := []float64{100, 101, 102, 103, 104, 105, 106, 107}
	if got := rest(&tab, dormant); !slices.Equal(got, want) {
		t.Errorf("dormant cursor keys = %v, want %v", got, want)
	}
	dormant.Release()
}

func TestZeroLiveIteratorsReclaimsGenerationsAndRestoresFastPath(t *testing.T) {
	var tab collection.Table
	for i := range 128 {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}

	var weakRemoved weak.Pointer[int32]
	func() {
		// Create an abandoned weak cursor on G_0, compact (keeping key 0 so t.head == 0), then
		// create and release a strong cursor on G_1 so G_1 becomes a zero-cursor buffer node
		// backed by weak G_0.
		w := new(collection.Cursor)
		tab.StartWeak(nil, w)
		for i := 1; i <= 80; i++ {
			tab.Delete(nil, heap.Number(float64(i)))
		}
		weakRemoved = collection.WeakPrevGenRemoved(&tab)
		if weakRemoved.Value() == nil {
			t.Fatal("expected prevGen.removed to be populated")
		}

		s := tab.Start()
		for i := 1000; i < 1032; i++ {
			tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
		}
		for i := 1000; i < 1032; i++ {
			tab.Delete(nil, heap.Number(float64(i)))
		}
		s.Release()
	}()

	// After GC cycles and a compaction that deletes only newer entries (len(removed) == 0),
	// both G_0 and the zero-cursor buffer node G_1 must be reclaimed and t.gen must return to nil.
	for range 4 {
		runtime.GC()
		runtime.GC()
		for i := 2000; i < 2064; i++ {
			tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
		}
		for i := 2000; i < 2064; i++ {
			tab.Delete(nil, heap.Number(float64(i)))
		}
		if !collection.HasGeneration(&tab) && weakRemoved.Value() == nil {
			break
		}
	}

	if collection.HasGeneration(&tab) {
		t.Error("t.gen still non-nil after all iterators were released/GC'd and compacted")
	}
	if weakRemoved.Value() != nil {
		t.Error("retired generation removed slice still retained after all iterators were GC'd")
	}

	// Deleting the last entry on an oversized table with a live generation must trigger full
	// Clear cleanup when t.live reaches 0.
	var oversizedTab collection.Table
	oversizedTab.Reserve(nil, 256)
	oversizedTab.Set(nil, heap.Number(1), heap.Number(1))
	c := oversizedTab.Start()
	oversizedTab.Delete(nil, heap.Number(1))
	if collection.HasGeneration(&oversizedTab) {
		t.Error("t.gen still non-nil after deleting last entry on oversized table")
	}
	if got := collection.EntryStorage(&oversizedTab); got != 0 {
		t.Errorf("EntryStorage after deleting last entry on oversized table = %d, want 0", got)
	}
	c.Release()
}

func TestRetiredGenerationWeakCursorsShrinkWithDormantIterator(t *testing.T) {
	var tab collection.Table
	for i := range 32 {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}

	// Create 1 dormant iterator and a burst of 1000 iterators on the same generation.
	const burst = 1000
	dormant := new(collection.Cursor)
	tab.StartWeak(nil, dormant)
	others := make([]*collection.Cursor, burst)
	for i := range others {
		c := new(collection.Cursor)
		tab.StartWeak(nil, c)
		others[i] = c
	}

	// Retire the generation so AddWith is never called on it again.
	for i := 8; i < 32; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	_, _, peakCap := collection.CursorGenWeakCursorStorage(dormant)
	if peakCap < burst {
		t.Fatalf("retired generation peak weakCursors cap = %d, want >= %d", peakCap, burst)
	}

	// Release all 1000 burst iterators while keeping the 1 dormant iterator alive.
	for _, c := range others {
		c.Release()
	}

	active, length, capacity := collection.CursorGenWeakCursorStorage(dormant)
	if active != 1 {
		t.Errorf("retired weakCursors storage = (active=%d, len=%d, cap=%d), want active=1", active, length, capacity)
	}
	if capacity > 64 {
		t.Errorf("retired weakCursors cap with 1 dormant iterator = %d, want <= 64 (peak was %d)", capacity, peakCap)
	}

	// Dormant iterator must still yield exact remaining entries and release cleanly.
	want := []float64{0, 1, 2, 3, 4, 5, 6, 7}
	if got := rest(&tab, dormant); !slices.Equal(got, want) {
		t.Errorf("dormant cursor keys = %v, want %v", got, want)
	}
	dormant.Release()
	if collection.HasGeneration(&tab) {
		t.Error("t.gen still non-nil after releasing last dormant iterator")
	}
}
