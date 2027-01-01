// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"errors"
	"math/big"
	"math/bits"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func catchInterrupt(fn func()) *heap.InterruptSignal {
	var sig *heap.InterruptSignal
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				if s, ok := rec.(*heap.InterruptSignal); ok {
					sig = s
					return
				}
				panic(rec)
			}
		}()
		fn()
	}()
	return sig
}

func TestSparseIndexTreeAllocCharging(t *testing.T) {
	// Size the sparse object dynamically from poll.Interval so B-tree node allocations
	// cross the allocation-debt threshold on both 32-bit and 64-bit targets.
	const minKeysPerNode = 31
	approxNodeBytes := int(unsafe.Sizeof([64]uint32{})) + int(unsafe.Sizeof(uintptr(0)))
	nodesNeeded := poll.Interval/approxNodeBytes + 2
	numIndices := max(128, nodesNeeded*minKeysPerNode)

	t.Run("sparseIndexCache", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		a := r.NewArray(nil)
		// Force sparse storage by adding non-default attributes on index 0.
		heap.RealmReplaceOwn(r, a, heap.IndexKey(0), heap.Number(0), heap.FlagEnumerable)
		for i := 1; i <= numIndices; i++ {
			heap.SpaceAdd(r.Space, a, heap.RealmIndexName(r, uint32(i*17)), heap.Number(float64(i)), heap.FlagsData)
		}

		cause := errors.New("sparse tree interrupted")
		heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
		heap.PollerSetInterrupted(&r.Space.Poller, true)

		sig := catchInterrupt(func() {
			heap.RealmSkipHoles(r, a, 1, int64(numIndices*17+10))
		})
		if sig == nil || !errors.Is(sig.Cause, cause) {
			t.Errorf("sparseIndexCache.ensure interrupt = %v, want cause %v", sig, cause)
		}
	})

	t.Run("largeIndexCache", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		o := heap.NewObject(heap.RealmObjectShape(r))
		const base = int64(heap.MaxArrayIndex) + 10
		for i := range numIndices {
			k := r.Intern(wtf8.String(strconv.FormatInt(base+int64(i)*17, 10)))
			heap.SpaceAdd(r.Space, o, k, heap.Number(float64(i)), heap.FlagsData)
		}

		cause := errors.New("large tree interrupted")
		heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
		heap.PollerSetInterrupted(&r.Space.Poller, true)

		sig := catchInterrupt(func() {
			heap.RealmSkipHoles(r, o, base, base+int64(numIndices)*17+10)
		})
		if sig == nil || !errors.Is(sig.Cause, cause) {
			t.Errorf("largeIndexCache.ensure interrupt = %v, want cause %v", sig, cause)
		}
	})
}

func TestRealmIndexNamePollCharging(t *testing.T) {
	r := heap.NewTestArrayRealm()
	// Intern enough distinct index strings to trigger string-table growth and allocation debt.
	n := max(4096, poll.AllocLimit[uintptr]()*2)

	cause := errors.New("index name interrupted")
	heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
	heap.PollerSetInterrupted(&r.Space.Poller, true)

	sig := catchInterrupt(func() {
		for i := 10; i < 10+n; i++ {
			_ = heap.RealmIndexName(r, uint32(i))
		}
	})
	if sig == nil || !errors.Is(sig.Cause, cause) {
		t.Errorf("RealmIndexName interrupt = %v, want cause %v", sig, cause)
	}
}

func TestErrorStackBuilderCharging(t *testing.T) {
	r := heap.NewTestArrayRealm()
	msg := wtf8.String(strings.Repeat("e", poll.Interval*2+17))

	cause := errors.New("error stack interrupted")
	heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
	heap.PollerSetInterrupted(&r.Space.Poller, true)

	sig := catchInterrupt(func() {
		_ = heap.FormatStack(&r.Space.Poller, "Error", msg, limits.MaxStringLength)
	})
	if sig == nil || !errors.Is(sig.Cause, cause) {
		t.Errorf("FormatStack interrupt = %v, want cause %v", sig, cause)
	}
}

func TestCheckpointsOfAllocCharging(t *testing.T) {
	r := heap.NewTestArrayRealm()
	// A non-ASCII string with mostly 1-byte ASCII bytes forces checkpointsOf to grow its
	// uint32 checkpoint slice past its initial len(s)/(3*64)+1 capacity and cross poll.Interval.
	nCheckpoints := poll.AllocLimit[uint32]() + 64
	raw := wtf8.String("\u00e9" + strings.Repeat("a", nCheckpoints*64))
	v := r.NewString(raw)
	o := heap.ValueRawObject(v)
	targetIdx := heap.ObjectStringLengthUnpolled(o) / 2

	cause := errors.New("checkpointsOf interrupted")
	heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
	heap.PollerSetInterrupted(&r.Space.Poller, true)

	sig := catchInterrupt(func() {
		_ = heap.ObjectUnitAt(o, &r.Space.Poller, targetIdx)
	})
	if sig == nil || !errors.Is(sig.Cause, cause) {
		t.Errorf("checkpointsOf interrupt = %v, want cause %v", sig, cause)
	}
}

func TestCompareBigIntsPollCharging(t *testing.T) {
	const wordBytes = bits.UintSize / 8
	const words = poll.Interval / wordBytes

	t.Run("ByteCalibratedMultiChunk", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		x := new(big.Int).Lsh(big.NewInt(1), uint(3*words*bits.UintSize))
		y := new(big.Int).Set(x)

		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		got := heap.CompareBigInts(&r.Space.Poller, x, y)
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
		if got != 0 {
			t.Errorf("CompareBigInts = %d, want 0", got)
		}
		if polls < 2 {
			t.Errorf("polls = %d, want >= 2 for 3*poll.Interval bytes", polls)
		}
	})

	t.Run("EarlyExitWorkAccounting", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		totalWords := words + 16
		x := new(big.Int).Lsh(big.NewInt(1), uint(totalWords*bits.UintSize))
		// Differ halfway through the first word-chunk so the scan exits early before the first poll.
		diffBit := uint((totalWords - words/2) * bits.UintSize)
		y := new(big.Int).Add(x, new(big.Int).Lsh(big.NewInt(1), diffBit))

		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		for range 3 {
			if got := heap.CompareBigInts(&r.Space.Poller, x, y); got != -1 {
				t.Errorf("CompareBigInts = %d, want -1", got)
			}
		}
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
		if polls == 0 {
			t.Error("polls = 0 after 3 early-exit BigInt comparisons, want > 0")
		}
	})
}

func TestCopyElementsWithinNoOpCharging(t *testing.T) {
	const count = poll.Interval / 2
	r := heap.NewTestArrayRealm()
	vals := make([]heap.Value, count)
	for i := range vals {
		vals[i] = heap.Number(float64(i))
	}
	a := r.NewArray(vals)

	heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
	for range 3 {
		if !heap.RealmCopyElementsWithin(r, a, count, 0, 0, count) {
			t.Fatal("RealmCopyElementsWithin returned false")
		}
	}
	polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
	if polls == 0 {
		t.Error("polls = 0 after 3 no-op RealmCopyElementsWithin calls, want > 0")
	}
}

func TestSkipHolesShortProtoChainCharging(t *testing.T) {
	r := heap.NewTestArrayRealm()
	// Chain depth below fastProtoWalkLimit (32).
	const depth = 16
	cur := heap.NewObject(heap.RealmObjectShape(r))
	for range depth {
		cur = heap.NewObject(heap.RealmShapeFor(r, cur))
	}
	calls := poll.Interval/depth + 2

	t.Run("Forward", func(t *testing.T) {
		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		for range calls {
			_ = heap.RealmSkipHoles(r, cur, 0, 10)
		}
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
		if polls == 0 {
			t.Error("polls = 0 after repeated short proto-chain RealmSkipHoles calls, want > 0")
		}
	})

	t.Run("Backward", func(t *testing.T) {
		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		for range calls {
			_ = heap.RealmSkipHolesBackward(r, cur, 10, -1)
		}
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
		if polls == 0 {
			t.Error("polls = 0 after repeated short proto-chain RealmSkipHolesBackward calls, want > 0")
		}
	})
}

func TestSearchPackedPollCadence(t *testing.T) {
	r := heap.NewTestArrayRealm()
	n := max(64, heap.PackedIntThreshold)
	for _, tc := range []struct {
		name   string
		fill   heap.Value
		target heap.Value
	}{
		{
			name:   "PackedInts",
			fill:   heap.Number(5),
			target: heap.Number(4),
		},
		{
			name:   "PackedNums",
			fill:   heap.Number(5.5),
			target: heap.Number(4.5),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := r.NewArray(make([]heap.Value, n))
			if filled, overflow := heap.RealmFillElements(r, a, int64(n), 0, int64(n), tc.fill); !filled || overflow {
				t.Fatalf("RealmFillElements = (%v, %v), want (true, false)", filled, overflow)
			}
			// Backward search from index 1 to -1 must not spuriously poll at index 0.
			heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
			found, _ := heap.RealmSearchElements(r, a, 1, -1, tc.target, false)
			polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
			if found != -1 {
				t.Errorf("found = %d, want -1", found)
			}
			if polls != 0 {
				t.Errorf("polls = %d on 2-element backward search, want 0", polls)
			}
		})
	}
}

func TestCloneObjectAllocBeforeCopyInterrupt(t *testing.T) {
	t.Run("ObjectTakeDataProperties_boxedElems", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		n := poll.AllocLimit[heap.Value]() + 64
		if n > poll.Interval {
			t.Fatalf("n = %d exceeds poll.Interval (%d)", n, poll.Interval)
		}
		src := heap.NewObject(heap.RealmObjectShape(r))
		heap.SpaceAdd(r.Space, src, r.Intern("x"), heap.Number(1), heap.FlagsData)
		elems := make([]heap.Value, n)
		for i := range elems {
			elems[i] = heap.True
		}
		heap.ObjectInitElems(src, elems)

		dst := heap.NewObject(heap.RealmObjectShape(r))
		heap.PollerResetAllocDebt(&r.Space.Poller)

		cause := errors.New("take data properties interrupted")
		heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
		heap.PollerSetInterrupted(&r.Space.Poller, true)

		sig := catchInterrupt(func() {
			_ = heap.ObjectTakeDataProperties(dst, src)
		})
		if sig == nil || !errors.Is(sig.Cause, cause) {
			t.Errorf("ObjectTakeDataProperties interrupt = %v, want cause %v", sig, cause)
		}
	})

	t.Run("RealmCloneOrdinaryObject_packedNums", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		n := poll.AllocLimit[float64]() + 64
		if n > poll.Interval {
			t.Fatalf("n = %d exceeds poll.Interval (%d)", n, poll.Interval)
		}
		src := heap.NewObject(heap.RealmObjectShape(r))
		heap.SpaceAdd(r.Space, src, r.Intern("x"), heap.Number(1), heap.FlagsData)
		nums := make([]float64, n)
		for i := range nums {
			nums[i] = float64(i) + 0.5
		}
		heap.ObjectPackNumsForTest(src, nums)

		heap.PollerResetAllocDebt(&r.Space.Poller)

		cause := errors.New("clone ordinary object interrupted")
		heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
		heap.PollerSetInterrupted(&r.Space.Poller, true)

		sig := catchInterrupt(func() {
			_, _ = heap.RealmCloneOrdinaryObject(r, src)
		})
		if sig == nil || !errors.Is(sig.Cause, cause) {
			t.Errorf("RealmCloneOrdinaryObject interrupt = %v, want cause %v", sig, cause)
		}
	})
}

func TestLargeStringLookupPollCharging(t *testing.T) {
	t.Run("SpaceQueryStringKey_subInterval", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		const n = 32 * 1024
		raw := wtf8.String(strings.Repeat("k", n))
		interned := r.Intern(raw)
		if interned == nil {
			t.Fatal("Intern returned nil")
		}
		// Distinct non-interned string of the same content exercises hash + equalLargeStringMode.
		nonInterned := heap.ValueRawObject(r.NewString(wtf8.CloneUnpolled(raw)))

		heap.PollerResetAllocDebt(&r.Space.Poller)
		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		for range 4 {
			qk := heap.SpaceQueryStringKey(r.Space, nonInterned)
			if qk.Key() != interned {
				t.Errorf("SpaceQueryStringKey returned %v, want interned key", qk.Key())
			}
		}
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
		if polls == 0 {
			t.Error("polls = 0 after repeated large SpaceQueryStringKey lookups, want > 0")
		}
	})

	t.Run("LargeStringTable_collisionChunk0Mismatch", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		const hash uint64 = 0x123456789abcdef0
		base := strings.Repeat("a", 3*poll.Interval)
		s1 := wtf8.String(base)
		s2 := wtf8.String(base[:poll.Interval/2] + "b" + base[poll.Interval/2+1:])

		var tbl heap.LargeStringTableForTest
		stored := heap.NewLargeInternedObjectForTest(r, s1, true)
		tbl.AddHash(hash, stored)

		heap.PollerResetAllocDebt(&r.Space.Poller)
		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		for range 2 {
			if got := tbl.LookupHashPolled(&r.Space.Poller, hash, s2); got != nil {
				t.Errorf("LookupHashPolled mismatch = %v, want nil", got)
			}
		}
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
		if polls == 0 {
			t.Error("polls = 0 after large hash-collision chunk-0 mismatches, want > 0")
		}
	})
}

func TestUncachedASCIIPollCharging(t *testing.T) {
	half := wtf8.String(strings.Repeat("a", poll.Interval/2))

	t.Run("ValueIsASCII", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		s1 := r.NewString(half)
		s2 := r.NewString(half)

		heap.PollerResetAllocDebt(&r.Space.Poller)
		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		if !s1.IsASCII(&r.Space.Poller) || !s2.IsASCII(&r.Space.Poller) {
			t.Error("IsASCII = false, want true")
		}
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
		if polls == 0 {
			t.Error("polls = 0 after two half-interval uncached Value.IsASCII calls, want > 0")
		}
	})

	t.Run("ObjectIsASCIIInterrupt", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		s1 := r.NewString(half)
		s2 := r.NewString(half)

		cause := errors.New("ascii scan interrupted")
		heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
		heap.PollerSetInterrupted(&r.Space.Poller, true)
		heap.PollerResetAllocDebt(&r.Space.Poller)

		sig := catchInterrupt(func() {
			_ = heap.ObjectIsASCII(heap.ValueRawObject(s1), &r.Space.Poller)
			_ = heap.ObjectIsASCII(heap.ValueRawObject(s2), &r.Space.Poller)
		})
		if sig == nil || !errors.Is(sig.Cause, cause) {
			t.Errorf("ObjectIsASCII interrupt = %v, want cause %v", sig, cause)
		}
	})

	t.Run("TextIsASCII", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		heap.PollerResetAllocDebt(&r.Space.Poller)
		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		if !heap.TextIsASCII(&r.Space.Poller, heap.Undefined, half) || !heap.TextIsASCII(&r.Space.Poller, heap.Undefined, half) {
			t.Error("TextIsASCII = false, want true")
		}
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
		if polls == 0 {
			t.Error("polls = 0 after two half-interval TextIsASCII calls, want > 0")
		}
	})

	t.Run("RealmJoinStringsUncachedElements", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		elems := []heap.Value{
			r.NewString(half),
			r.NewString(half),
		}
		arr := r.NewArray(elems)

		cause := errors.New("join uncached elements interrupted")
		heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
		heap.PollerSetInterrupted(&r.Space.Poller, true)
		heap.PollerResetAllocDebt(&r.Space.Poller)

		sig := catchInterrupt(func() {
			_, _ = heap.RealmJoinStrings(r, arr, int64(len(elems)), heap.Character(','))
		})
		if sig == nil || !errors.Is(sig.Cause, cause) {
			t.Errorf("RealmJoinStrings interrupt = %v, want cause %v", sig, cause)
		}
	})
}

func TestJoinStringsSeparatorScan(t *testing.T) {
	half := wtf8.String(strings.Repeat("a", poll.Interval/2))

	t.Run("LengthLeq1DoesNotScanSeparator", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		sep0 := r.NewString(half)
		sep1 := r.NewString(half)
		sepPacked := r.NewString(half)
		emptyArr := r.NewArray(nil)
		oneStrArr := r.NewArray([]heap.Value{r.NewString("only")})
		oneIntArr := r.NewArray([]heap.Value{heap.Number(42)})

		heap.PollerResetAllocDebt(&r.Space.Poller)
		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		v0, res0 := heap.RealmJoinStrings(r, emptyArr, 0, sep0)
		v1, res1 := heap.RealmJoinStrings(r, oneStrArr, 1, sep1)
		vp, resp := heap.RealmJoinStrings(r, oneIntArr, 1, sepPacked)
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)

		if res0 != heap.FastOK || v0.String() != "" {
			t.Errorf("length=0: got (%v, %v), want (\"\", FastOK)", v0, res0)
		}
		if res1 != heap.FastOK || v1.String() != "only" {
			t.Errorf("length=1 string: got (%v, %v), want (\"only\", FastOK)", v1, res1)
		}
		if resp != heap.FastDeclined {
			t.Errorf("length=1 boxed number: got (%v, %v), want FastDeclined", vp, resp)
		}
		if polls != 0 {
			t.Errorf("polls = %d for length <= 1 joins, want 0", polls)
		}
		if heap.ObjectIsKnownASCII(heap.ValueRawObject(sep0)) ||
			heap.ObjectIsKnownASCII(heap.ValueRawObject(sep1)) ||
			heap.ObjectIsKnownASCII(heap.ValueRawObject(sepPacked)) {
			t.Error("separator ASCII flag was computed for length <= 1 join")
		}
	})

	t.Run("LengthGt1PollsUncachedSeparator", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		arr := r.NewArray([]heap.Value{heap.Character('x'), heap.Character('y')})
		sep1 := r.NewString(half)
		sep2 := r.NewString(half)

		heap.PollerResetAllocDebt(&r.Space.Poller)
		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		if _, res := heap.RealmJoinStrings(r, arr, 2, sep1); res != heap.FastOK {
			t.Fatalf("first RealmJoinStrings res = %v, want FastOK", res)
		}
		if _, res := heap.RealmJoinStrings(r, arr, 2, sep2); res != heap.FastOK {
			t.Fatalf("second RealmJoinStrings res = %v, want FastOK", res)
		}
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
		if polls == 0 {
			t.Error("polls = 0 after two length>1 joins with uncached half-interval separators, want > 0")
		}
		if !heap.ObjectIsKnownASCII(heap.ValueRawObject(sep1)) || !heap.ObjectIsKnownASCII(heap.ValueRawObject(sep2)) {
			t.Error("separator ASCII flag was not cached after length > 1 join")
		}
	})
}

func TestFindUnitsPollCharging(t *testing.T) {
	r := heap.NewTestArrayRealm()
	// Build a non-ASCII string of surrogate pairs and search for a lone low surrogate at the end
	// so mayMatchInsidePair routes to findUnits and scans UTF-16 units with wtf8.Seek.
	text := r.NewString(wtf8.String(strings.Repeat("\U0001F600", poll.Interval/2+64)))
	// Lone low surrogate encoded in WTF-8 (U+DE01, which does not match U+DE00 of U+1F600).
	sub := r.NewString(wtf8.String("\xed\xb8\x81"))

	cause := errors.New("findUnits interrupted")
	heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
	heap.PollerSetInterrupted(&r.Space.Poller, true)

	sig := catchInterrupt(func() {
		_ = text.UnitIndexOf(&r.Space.Poller, sub, 0)
	})
	if sig == nil || !errors.Is(sig.Cause, cause) {
		t.Errorf("findUnits interrupt = %v, want cause %v", sig, cause)
	}
}

func TestLargeIndexCacheScalingAndBounds(t *testing.T) {
	t.Run("NoLargeIndexSkipsScan", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		o := heap.NewObject(heap.RealmObjectShape(r))
		for i := range 2000 {
			k := r.Intern(wtf8.String("p" + strconv.Itoa(i)))
			heap.SpaceAdd(r.Space, o, k, heap.Number(float64(i)), heap.FlagsData)
		}

		heap.PollerResetAllocDebt(&r.Space.Poller)
		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		for range 500 {
			if _, ok := heap.LargeIndexCacheNextGEForTest(r.Space, o, int64(heap.MaxArrayIndex)+1); ok {
				t.Fatal("unexpected large index found")
			}
		}
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
		if polls != 0 {
			t.Errorf("polls = %d for 500 queries on shape with no large indices, want 0", polls)
		}
		if got := heap.LargeIndexCacheCountForTest(r.Space); got != 0 {
			t.Errorf("largeIndexCache count = %d, want 0", got)
		}
	})

	t.Run("ClearedAfterDelete", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		o := heap.NewObject(heap.RealmObjectShape(r))
		for i := range 1000 {
			k := r.Intern(wtf8.String("p" + strconv.Itoa(i)))
			heap.SpaceAdd(r.Space, o, k, heap.Number(float64(i)), heap.FlagsData)
		}
		largeKey := r.Intern(wtf8.String(strconv.FormatInt(int64(heap.MaxArrayIndex)+10, 10)))
		heap.SpaceAdd(r.Space, o, largeKey, heap.Number(1), heap.FlagsData)

		if idx, ok := heap.LargeIndexCacheNextGEForTest(r.Space, o, int64(heap.MaxArrayIndex)+1); !ok || idx != int64(heap.MaxArrayIndex)+10 {
			t.Fatalf("LargeIndexCacheNextGEForTest = (%d, %v), want (%d, true)", idx, ok, int64(heap.MaxArrayIndex)+10)
		}
		if deleted, handled := heap.SpaceDeletePlainNamed(r.Space, o, largeKey); !deleted || !handled {
			t.Fatalf("SpaceDeletePlainNamed = (%v, %v), want (true, true)", deleted, handled)
		}

		heap.PollerResetAllocDebt(&r.Space.Poller)
		heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
		for range 500 {
			if _, ok := heap.LargeIndexCacheNextGEForTest(r.Space, o, int64(heap.MaxArrayIndex)+1); ok {
				t.Fatal("unexpected large index after delete")
			}
		}
		polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
		if polls != 0 {
			t.Errorf("polls = %d after deleting sole large index, want 0", polls)
		}
		if got := heap.LargeIndexCacheCountForTest(r.Space); got != 0 {
			t.Errorf("largeIndexCache count after delete = %d, want 0", got)
		}
	})
}

func TestLeaveSlotsAndTruncateSlotsPoll(t *testing.T) {
	t.Run("leaveSlots", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		o := heap.NewObject(heap.RealmObjectShape(r))
		// Mark o as a prototype so leaveSlots must clear detached slot storage.
		_ = heap.NewObject(heap.RealmShapeFor(r, o))
		n := poll.ChunkFor[heap.Value]() + 64
		for i := range n {
			k := r.Intern(wtf8.String("p" + strconv.Itoa(i)))
			heap.SpaceAdd(r.Space, o, k, heap.Number(float64(i)), heap.FlagsData)
		}

		cause := errors.New("leaveSlots interrupted")
		heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
		heap.PollerSetInterrupted(&r.Space.Poller, true)

		sig := catchInterrupt(func() {
			heap.ObjectReserveSlots(o, n*2)
		})
		if sig == nil || !errors.Is(sig.Cause, cause) {
			t.Errorf("ObjectReserveSlots (leaveSlots) interrupt = %v, want cause %v", sig, cause)
		}
	})

	t.Run("truncateSlots", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		o := heap.NewObject(heap.RealmObjectShape(r))
		heap.ObjectMakePrivate(o)
		n := poll.ChunkFor[heap.Value]() + 64
		// Keep n+2 live slots at the front so deleting the next n slots never triggers compact
		// (deleted <= live), leaving a trailing gap of > ChunkFor[Value]() slots behind the last key.
		total := 2*n + 3
		keys := make([]*heap.Object, total)
		for i := range keys {
			keys[i] = r.Intern(wtf8.String("k" + strconv.Itoa(i)))
			heap.SpaceAdd(r.Space, o, keys[i], heap.Number(float64(i)), heap.FlagsData)
		}
		for i := n + 2; i < total-1; i++ {
			heap.SpaceRemove(r.Space, o, keys[i])
		}

		cause := errors.New("truncateSlots interrupted")
		heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
		heap.PollerSetInterrupted(&r.Space.Poller, true)

		sig := catchInterrupt(func() {
			heap.SpaceRemove(r.Space, o, keys[total-1])
		})
		if sig == nil || !errors.Is(sig.Cause, cause) {
			t.Errorf("SpaceRemove (truncateSlots) interrupt = %v, want cause %v", sig, cause)
		}
	})
}

type comparisonBudgetPoller struct {
	polls   int
	charged int
}

func (p *comparisonBudgetPoller) Poll() {
	p.polls++
}

func (p *comparisonBudgetPoller) ChargeAlloc(bytes int) {
	p.charged += bytes
}

func TestComparisonBudgetFlush(t *testing.T) {
	var b heap.ComparisonBudget
	p := &comparisonBudgetPoller{}

	const subInterval = poll.Interval / 4
	b.Charge(p, subInterval)
	if p.polls != 0 || p.charged != 0 {
		t.Errorf("before Flush: polls=%d charged=%d, want 0, 0", p.polls, p.charged)
	}

	b.Flush(p)
	if p.charged != subInterval {
		t.Errorf("after Flush: charged=%d, want %d", p.charged, subInterval)
	}

	// Second Flush is a no-op because the budget was reset.
	b.Flush(p)
	if p.charged != subInterval {
		t.Errorf("after second Flush: charged=%d, want %d", p.charged, subInterval)
	}
}
