// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestCachedKeyWithStringMeta(t *testing.T) {
	r := heap.NewTestArrayRealm()
	// >32-byte non-ASCII string so StringLength populates *stringMeta.
	raw := wtf8.String(strings.Repeat("あ", 16))
	interned := r.Intern(raw)

	v := r.NewString(raw)
	o := heap.ValueRawObject(v)
	if got := heap.ObjectStringLengthUnpolled(o); got != 16 {
		t.Fatalf("StringLength = %d, want 16", got)
	}
	if _, ok := heap.ObjectCachedKey(o); ok {
		t.Error("CachedKey reported cached before QueryStringKey")
	}

	qk := heap.SpaceQueryStringKey(r.Space, o)
	if qk.Key() != interned {
		t.Errorf("QueryStringKey returned %p, want interned key %p", qk.Key(), interned)
	}
	got, ok := heap.ObjectCachedKey(o)
	if !ok {
		t.Error("CachedKey missed after QueryStringKey on string with stringMeta")
	}
	if got != interned {
		t.Errorf("CachedKey = %p, want %p", got, interned)
	}
}

func TestLargeStringLookupPolls(t *testing.T) {
	assertInterrupted := func(name string, fn func()) {
		t.Helper()
		var got any
		func() {
			defer func() {
				got = recover()
			}()
			fn()
		}()
		if _, ok := got.(*heap.InterruptSignal); !ok {
			t.Errorf("%s: expected *heap.InterruptSignal panic, got %T (%v)", name, got, got)
		}
	}

	r := heap.NewTestArrayRealm()
	// Populate largeStringTable so lookup enters largeStringLookup.
	r.Intern(wtf8.String(strings.Repeat("a", 2048)))

	// Use a string longer than poll.Chunk so hashLargeStringMode polls.
	bigRaw := wtf8.String(strings.Repeat("b", poll.Chunk+1))
	o := heap.NewObject(heap.RealmObjectShape(r))

	setCanceled := func() func() {
		cause := context.Canceled
		heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
		heap.PollerSetInterrupted(&r.Space.Poller, true)
		return func() {
			heap.PollerSetInterrupted(&r.Space.Poller, false)
			heap.PollerSetInterruptCause(&r.Space.Poller, nil)
			heap.PollerClearRaised(&r.Space.Poller)
		}
	}

	assertInterrupted("SpaceQueryStringKey", func() {
		k := heap.ValueRawObject(r.NewString(bigRaw))
		defer setCanceled()()
		heap.SpaceQueryStringKey(r.Space, k)
	})

	assertInterrupted("RealmHasOwnPropertyPlain", func() {
		kv := r.NewString(bigRaw)
		defer setCanceled()()
		heap.RealmHasOwnPropertyPlain(r, o, kv)
	})
}

func TestRealmNumberToString(t *testing.T) {
	r := heap.NewTestArrayRealm()
	tests := []struct {
		in    float64
		want  wtf8.String
		short bool
	}{
		{
			in:    0,
			want:  "0",
			short: true,
		},
		{
			in:    math.Copysign(0, -1),
			want:  "0",
			short: true,
		},
		{
			in:    1.5,
			want:  "1.5",
			short: true,
		},
		{
			in:    -0.25,
			want:  "-0.25",
			short: true,
		},
		{
			in:    999999.1,
			want:  "999999.1",
			short: true,
		},
		{
			in:    1000000.1,
			want:  "1000000.1",
			short: false,
		},
		{
			in:    12345678000000.1,
			want:  "12345678000000.1",
			short: false,
		},
		{
			in:    0.30000000000000004,
			want:  "0.30000000000000004",
			short: false,
		},
		{
			in:    -0.0000012345678901234567,
			want:  "-0.0000012345678901234567",
			short: false,
		},
		{
			in:    1e-6,
			want:  "0.000001",
			short: true,
		},
		{
			in:    1e-7,
			want:  "1e-7",
			short: true,
		},
		{
			in:    1e21,
			want:  "1e+21",
			short: true,
		},
		{
			in:    5e-324,
			want:  "5e-324",
			short: true,
		},
		{
			in:    math.NaN(),
			want:  "NaN",
			short: true,
		},
		{
			in:    math.Inf(1),
			want:  "Infinity",
			short: true,
		},
		{
			in:    math.Inf(-1),
			want:  "-Infinity",
			short: false,
		},
	}
	for _, tt := range tests {
		v := heap.RealmNumberToString(r, tt.in)
		if got := v.String(); got != tt.want {
			t.Errorf("RealmNumberToString(%v) = %q, want %q", tt.in, got, tt.want)
		}
		if got := heap.ValueIsShortString(v); got != tt.short {
			t.Errorf("RealmNumberToString(%v) short=%t, want %t", tt.in, got, tt.short)
		}
	}
}

func TestStringLengthPrecomputedAtInterval(t *testing.T) {
	r := heap.NewTestArrayRealm()
	cases := []struct {
		name string
		raw  wtf8.String
		want int
	}{
		{
			name: "ascii_exact_interval",
			raw:  wtf8.String(strings.Repeat("a", poll.Interval)),
			want: poll.Interval,
		},
		{
			name: "non_ascii_exact_interval",
			raw:  wtf8.String(strings.Repeat("a", poll.Interval-3) + "あ"),
			want: poll.Interval - 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := r.NewString(tc.raw)
			if got := v.StringLengthUnpolled(); got != tc.want {
				t.Errorf("StringLength() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestSliceStringInvariants(t *testing.T) {
	r := heap.NewTestArrayRealm()
	minBacking := limits.MinDetachBackingBytes

	cases := []struct {
		name   string
		parent wtf8.String
		slices []int
	}{
		{
			name:   "ascii_exact_min_backing",
			parent: wtf8.String(strings.Repeat("a", minBacking)),
			slices: []int{0, 16, minBacking - 1, minBacking},
		},
		{
			name:   "ascii_double_min_backing",
			parent: wtf8.String(strings.Repeat("b", 2*minBacking)),
			slices: []int{0, minBacking, 2*minBacking - 1, 2 * minBacking},
		},
		{
			name:   "non_ascii_exact_min_backing",
			parent: wtf8.String(strings.Repeat("é", minBacking/2)),
			slices: []int{0, 16, minBacking - 2, minBacking},
		},
		{
			name:   "non_ascii_double_min_backing",
			parent: wtf8.String(strings.Repeat("é", minBacking)),
			slices: []int{0, minBacking, 2*minBacking - 2, 2 * minBacking},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := r.NewString(tc.parent)
			heap.CheckStringInvariants(parent)
			raw := parent.String()
			for _, n := range tc.slices {
				piece := raw[:n]
				got := r.SliceString(parent, piece)
				heap.CheckStringInvariants(got)
				if got.String() != piece {
					t.Errorf("SliceString(len=%d) content mismatch", n)
				}
			}
		})
	}

	t.Run("already_sliced_parents", func(t *testing.T) {
		largeASCII := r.NewString(wtf8.String(strings.Repeat("x", 4*minBacking)))
		midASCII := r.SliceString(largeASCII, largeASCII.String()[:minBacking+2048])
		heap.CheckStringInvariants(midASCII)

		for _, n := range []int{0, 128, len(midASCII.String()) - 1, len(midASCII.String())} {
			piece := midASCII.String()[:n]
			got := r.SliceString(midASCII, piece)
			heap.CheckStringInvariants(got)
			if got.String() != piece {
				t.Errorf("SliceString(midASCII, len=%d) content mismatch", n)
			}
		}

		largeNonASCII := r.NewString(wtf8.String(strings.Repeat("é", 2*minBacking)))
		midNonASCII := r.SliceString(largeNonASCII, largeNonASCII.String()[:minBacking+2048])
		heap.CheckStringInvariants(midNonASCII)

		for _, n := range []int{0, 128, len(midNonASCII.String()) - 2, len(midNonASCII.String())} {
			piece := midNonASCII.String()[:n]
			got := r.SliceString(midNonASCII, piece)
			heap.CheckStringInvariants(got)
			if got.String() != piece {
				t.Errorf("SliceString(midNonASCII, len=%d) content mismatch", n)
			}
		}
	})
}
