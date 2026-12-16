// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"math/big"
	"strconv"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestLocalStringAndCopyStringAllocs(t *testing.T) {
	r1, r2 := storage.NewTestTwoRealms()

	// Warm up per-realm cache for empty and 1-byte ASCII strings.
	empty := r1.LocalString(storage.EmptyString())
	if empty.String() != "" {
		t.Fatalf("LocalString(empty) = %q, want empty", empty.String())
	}
	ch := r1.LocalString(storage.Character('a'))
	if ch.String() != "a" {
		t.Fatalf("LocalString('a') = %q, want \"a\"", ch.String())
	}

	if allocs := testing.AllocsPerRun(100, func() {
		_ = r1.LocalString(storage.EmptyString())
		_ = r1.LocalString(storage.Character('a'))
	}); allocs != 0 {
		t.Errorf("LocalString(empty/ascii) allocs = %v, want 0", allocs)
	}

	short := r1.ShortString("hello")
	copied := r2.CopyString(short)
	if copied.String() != "hello" {
		t.Fatalf("CopyString(short) = %q, want \"hello\"", copied.String())
	}
	if allocs := testing.AllocsPerRun(100, func() {
		_ = r2.CopyString(short)
	}); allocs != 0 {
		t.Errorf("CopyString(short) allocs = %v, want 0", allocs)
	}
}

func TestDisplayBigIntLarge(t *testing.T) {
	for _, bitLen := range []int{4097, 4098, 4099, 4100, 8192} {
		for _, neg := range []bool{false, true} {
			x := new(big.Int).Lsh(big.NewInt(1), uint(bitLen-1))
			// Set a recognizable bit pattern below the top bit.
			pattern := new(big.Int).SetUint64(0x123456789abcdef0)
			pattern.Lsh(pattern, uint(bitLen-65))
			x.Or(x, pattern)
			if neg {
				x.Neg(x)
			}
			lead := new(big.Int).Rsh(new(big.Int).Abs(x), uint(bitLen-64)&^3)
			sign := ""
			if neg {
				sign = "-"
			}
			want := sign + "0x" + lead.Text(16) + "... (" + strconv.Itoa(bitLen) + " bits)"
			v := storage.NewBigInt(x)
			if got := storage.DisplayString(v); got != want {
				t.Errorf("DisplayString(bitLen=%d, neg=%t) = %q, want %q", bitLen, neg, got, want)
			}
		}
	}

	huge := storage.NewBigInt(new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 5000)))
	if allocs := testing.AllocsPerRun(100, func() {
		_ = storage.DisplayString(huge)
	}); allocs > 1 {
		t.Errorf("DisplayString(huge BigInt) allocs = %v, want <= 1", allocs)
	}
}

func TestArrayPackingViaPushAndArrayWithRoom(t *testing.T) {
	r := &storage.RealmPart{
		Space: &storage.Space{},
	}
	r.Space.InitPrimitiveShapes()
	r.InitCorePrototypes(storage.Native{})

	// Start with 3 boxed elements (non-threshold initial cap) and push integers past 2*PackedIntThreshold
	// so at least one slice growth occurs at or above PackedIntThreshold regardless of architecture size classes.
	a := storage.NewArray(r.ArrayShape(), []storage.Value{
		storage.Number(1),
		storage.Number(2),
		storage.Number(3),
	})
	pushLen := 2*storage.PackedIntThreshold + 1
	for i := 3; i < pushLen; i++ {
		if !a.AppendElem(storage.Number(float64(i))) {
			t.Fatalf("AppendElem(%d) failed", i)
		}
		a.Raw().SetLength(uint32(i + 1))
	}
	if !a.Raw().IsPackedInts() {
		t.Errorf("array grown via push from 3 elements: IsPackedInts() = false (IsPackedNums() = %t), want true", a.Raw().IsPackedNums())
	}

	// ArrayBuilder.ArrayWithRoom returns packed storage directly when length equals n.
	n := storage.PackedIntThreshold
	b := r.NewArrayBuilder(n)
	for i := range n {
		b.Append(storage.Number(float64(i)))
	}
	built := b.ArrayWithRoom(uint32(n))
	if !built.Raw().IsPackedInts() {
		t.Errorf("ArrayBuilder.ArrayWithRoom(%d): IsPackedInts() = false, want true", n)
	}
}

type fakeAllocCounter uint64

func (f *fakeAllocCounter) AllocsBytes() uint64 {
	*f += 25
	return uint64(*f)
}

func TestPollerWatchdog(t *testing.T) {
	var p storage.Poller
	counter := fakeAllocCounter(100)
	p.StartPollWatchdog(3, &counter)
	p.Poll()
	p.Poll()
	p.Poll()
	if !p.Interrupted() {
		t.Error("expected Poller.Interrupted() after reaching poll limit")
	}
	polls, maxGap := p.StopPollWatchdog()
	if polls != 3 {
		t.Errorf("polls = %d, want 3", polls)
	}
	if maxGap != 25 {
		t.Errorf("maxGap = %d, want 25", maxGap)
	}
}
