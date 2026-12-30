// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package unorm_test

import (
	"math"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/unorm"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestStringInSteps(t *testing.T) {
	// Each repetition starts with a starter, so its expected form is independent
	// of its neighbors even when a chunk boundary falls in the middle of it.
	const count = 1 << 14
	s := strings.Repeat("e\u0301가ﬁḋ\u0323", count)
	for _, tc := range []struct {
		form unorm.Form
		want string
	}{
		{
			form: unorm.NFC,
			want: "é가ﬁḍ\u0307",
		},
		{
			form: unorm.NFD,
			want: "e\u0301가ﬁd\u0323\u0307",
		},
		{
			form: unorm.NFKC,
			want: "é가fiḍ\u0307",
		},
		{
			form: unorm.NFKD,
			want: "e\u0301가fid\u0323\u0307",
		},
	} {
		if got := unorm.String(nil, unicodeversion.Default(), tc.form, s); got != strings.Repeat(tc.want, count) {
			t.Errorf("form %v: incorrect normalization across chunks", tc.form)
		}
	}
}

func TestStringLongRun(t *testing.T) {
	// A run of non-starters without any boundary is sorted by combining class.
	const n = 1 << 16
	s := "a" + strings.Repeat("̧̨́", n)
	for _, tc := range []struct {
		form unorm.Form
		want string
	}{
		{
			form: unorm.NFD,
			want: "a" + strings.Repeat("̧̨", n) + strings.Repeat("́", n),
		},
		{
			form: unorm.NFC,
			want: "á" + strings.Repeat("̧̨", n) + strings.Repeat("́", n-1),
		},
	} {
		var polls int
		got := unorm.String(poll.Func(func() { polls++ }), unicodeversion.Default(), tc.form, s+"b")
		if got != tc.want+"b" {
			t.Errorf("form %v: got %d bytes, want %d", tc.form, len(got), len(tc.want)+1)
		}
		if polls < 8 {
			t.Errorf("form %v: got %d polls, want at least 8", tc.form, polls)
		}
	}
}

func TestCombiningMarkAtChunkBoundary(t *testing.T) {
	// U+1ACF has combining class 230. The following dot
	// below moves across the chunk boundary and composes with the A.
	const end = "A\u0315\u1acf"
	prefix := strings.Repeat("x", (1<<16)-len(end))
	got := unorm.String(nil, unicodeversion.Default(), unorm.NFC, prefix+end+"\u0323")
	if want := prefix + "Ạ\u1acf\u0315"; got != want {
		t.Errorf("normalized suffix = %+q, want %+q", strings.TrimPrefix(got, prefix), strings.TrimPrefix(want, prefix))
	}
}

func TestLastBoundaryWindow(t *testing.T) {
	// A starter placed exactly boundaryWindow (256) bytes from the end followed by 255 bytes of
	// combining marks (126 * 2-byte U+0301 + 3-byte U+1ACF) must be found by LastBoundary.
	tail := "b" + strings.Repeat("\u0301", 126) + "\u1acf"
	if len(tail) != 256 {
		t.Fatalf("len(tail) = %d, want 256", len(tail))
	}
	s := "xxxxxxxxxx" + tail
	if got, want := unorm.LastBoundary(unicodeversion.Default(), unorm.NFD, s), 10; got != want {
		t.Errorf("LastBoundary = %d, want %d", got, want)
	}
}

func TestStringExpandingMultiChunk(t *testing.T) {
	const count = 100_000
	s := strings.Repeat("é", count)
	want := strings.Repeat("e\u0301", count)
	if got := unorm.String(nil, unicodeversion.Default(), unorm.NFD, s); got != want {
		t.Errorf("NFD expanding multi-chunk mismatch: got %d bytes, want %d", len(got), len(want))
	}
	if got := unorm.String(nil, unicodeversion.Default(), unorm.NFKD, s); got != want {
		t.Errorf("NFKD expanding multi-chunk mismatch: got %d bytes, want %d", len(got), len(want))
	}
}

func TestOrderCanonicallyPollsWithoutBoundary(t *testing.T) {
	// Hangul V (U+1161) has CCC=0 and NFC_QC=Maybe, so cut() finds no boundary; orderCanonically
	// must still poll across the starters and short combining runs.
	s := strings.Repeat("\u1161\u0301\u0323", 1<<14)
	var polls int
	got := unorm.String(poll.Func(func() { polls++ }), unicodeversion.Default(), unorm.NFC, s)
	want := strings.Repeat("\u1161\u0323\u0301", 1<<14)
	if got != want {
		t.Fatalf("normalized string mismatch: got %d bytes, want %d", len(got), len(want))
	}
	if polls == 0 {
		t.Error("expected poll calls during orderCanonically")
	}
}

func TestStringLimitedExactBudgetBeforeSuffix(t *testing.T) {
	// Chunk 1 normalizes to exactly maxBytes, leaving a large boundary-free \u0344 suffix.
	// StringLimited must fail immediately without scanning or normalizing the suffix with
	// rem == 0 (unbounded).
	prefix := strings.Repeat("a", (1<<16)-1)
	suffix := "b" + strings.Repeat("\u0344", 1<<17)
	var polls int
	if _, ok := unorm.StringLimited(poll.Func(func() { polls++ }), unicodeversion.Default(), unorm.NFD, prefix+suffix, len(prefix)); ok {
		t.Errorf("StringLimited succeeded when suffix exceeded maxBytes")
	}
	if polls > 4 {
		t.Errorf("StringLimited polled %d times, want <= 4 (suffix should not be scanned or normalized)", polls)
	}

	// Exact maxBytes with no remaining suffix must still succeed.
	got, ok := unorm.StringLimited(nil, unicodeversion.Default(), unorm.NFD, prefix+"b", len(prefix)+1)
	if !ok {
		t.Errorf("StringLimited failed at exact maxBytes")
	}
	if got != prefix+"b" {
		t.Errorf("StringLimited output length = %d, want %d", len(got), len(prefix)+1)
	}
}

func TestStringLimitedStrictBounds(t *testing.T) {
	large := strings.Repeat("é", 1<<17)

	// Negative maxBytes must fail immediately even for empty input.
	if got, ok := unorm.StringLimited(nil, unicodeversion.Default(), unorm.NFC, "", -1); ok || got != "" {
		t.Errorf("StringLimited(NFC, \"\", -1) = (%q, %v), want (\"\", false)", got, ok)
	}
	var polls int
	if got, ok := unorm.StringLimited(poll.Func(func() { polls++ }), unicodeversion.Default(), unorm.NFD, large, -1); ok || got != "" {
		t.Errorf("StringLimited(NFD, large, -1) = (%d bytes, %v), want (0, false)", len(got), ok)
	}
	if polls != 0 {
		t.Errorf("StringLimited with maxBytes=-1 polled %d times, want 0", polls)
	}

	// Zero maxBytes accepts only the empty string and rejects non-empty inputs in O(1).
	if got, ok := unorm.StringLimited(nil, unicodeversion.Default(), unorm.NFC, "", 0); !ok || got != "" {
		t.Errorf("StringLimited(NFC, \"\", 0) = (%q, %v), want (\"\", true)", got, ok)
	}
	polls = 0
	if got, ok := unorm.StringLimited(poll.Func(func() { polls++ }), unicodeversion.Default(), unorm.NFD, large, 0); ok || got != "" {
		t.Errorf("StringLimited(NFD, large, 0) = (%d bytes, %v), want (0, false)", len(got), ok)
	}
	if polls != 0 {
		t.Errorf("StringLimited with maxBytes=0 polled %d times, want 0", polls)
	}

	// math.MaxInt behaves as effectively unbounded without signed-int overflow.
	if got, ok := unorm.StringLimited(nil, unicodeversion.Default(), unorm.NFD, "é", math.MaxInt); !ok || got != "e\u0301" {
		t.Errorf("StringLimited(NFD, \"é\", math.MaxInt) = (%q, %v), want (%q, true)", got, ok, "e\u0301")
	}
}

func TestCombiningMarkRunOrderingAndPoll(t *testing.T) {
	// Combine marks with different CCCs (U+0316 CCC=220 vs U+0301/U+0302/U+0300 CCC=230) across a
	// run longer than orderSortBlock (4096) to verify canonical ordering, stability within equal
	// CCCs, and polling.
	const reps = 2000
	input := "a" + strings.Repeat("\u0301\u0316\u0302\u0300", reps)
	want := "a" + strings.Repeat("\u0316", reps) + strings.Repeat("\u0301\u0302\u0300", reps)

	var polls int
	got, ok := unorm.StringLimited(poll.Func(func() { polls++ }), unicodeversion.Default(), unorm.NFD, input, len(want))
	if !ok {
		t.Fatalf("StringLimited(NFD) returned ok=false")
	}
	if got != want {
		t.Errorf("StringLimited(NFD) output mismatch (got len %d, want len %d)", len(got), len(want))
	}
	if polls == 0 {
		t.Errorf("StringLimited(NFD) polls = 0, want > 0")
	}

	// Verify cancellation interrupts a long combining-mark run promptly.
	const stopSentinel = "unorm-cancel"
	var count int
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = unorm.StringLimited(poll.Func(func() {
			count++
			if count >= 2 {
				panic(stopSentinel)
			}
		}), unicodeversion.Default(), unorm.NFD, input, len(want))
	}()
	if recovered != stopSentinel {
		t.Errorf("cancellation recover = %v, want %v", recovered, stopSentinel)
	}
}

func TestQuickCheckRunes(t *testing.T) {
	rs := make([]rune, 20000)
	for i := range rs {
		rs[i] = 'あ'
	}
	var polls int
	if !unorm.QuickCheckRunes(poll.Func(func() { polls++ }), unicodeversion.Default(), unorm.NFKC, rs) {
		t.Error("QuickCheckRunes returned false for already-NFKC runes")
	}
	if polls == 0 {
		t.Error("QuickCheckRunes did not poll on long rune slice")
	}
	rs[len(rs)-1] = '\u3300' // compatibility character, not NFKC
	if unorm.QuickCheckRunes(nil, unicodeversion.Default(), unorm.NFKC, rs) {
		t.Error("QuickCheckRunes returned true for non-NFKC rune")
	}
}

func TestVersionDifferences(t *testing.T) {
	// U+05C8 gained CCC=10 in Unicode 18.0.0 (CCC=0 in 17.0.0).
	if got := unorm.CombiningClass(unicodeversion.V17_0_0, 0x05c8); got != 0 {
		t.Errorf("CombiningClass(17.0.0, U+05C8) = %d, want 0", got)
	}
	if got := unorm.CombiningClass(unicodeversion.V18_0_0, 0x05c8); got != 10 {
		t.Errorf("CombiningClass(18.0.0, U+05C8) = %d, want 10", got)
	}
	if !unorm.BoundaryBefore(unicodeversion.V17_0_0, unorm.NFC, 0x05c8) {
		t.Error("BoundaryBefore(17.0.0, NFC, U+05C8) = false, want true")
	}
	if unorm.BoundaryBefore(unicodeversion.V18_0_0, unorm.NFC, 0x05c8) {
		t.Error("BoundaryBefore(18.0.0, NFC, U+05C8) = true, want false")
	}
	if got := unorm.LastBoundary(unicodeversion.V17_0_0, unorm.NFC, "a\u05c8"); got != 1 {
		t.Errorf("LastBoundary(17.0.0, NFC, \"a\\u05c8\") = %d, want 1", got)
	}
	if got := unorm.LastBoundary(unicodeversion.V18_0_0, unorm.NFC, "a\u05c8"); got != -1 {
		t.Errorf("LastBoundary(18.0.0, NFC, \"a\\u05c8\") = %d, want -1", got)
	}

	// Canonical ordering and composition: in 17.0.0 U+05C8 is a starter (blocks composition);
	// in 18.0.0 U+05C8 has CCC=10 < CCC(U+0301)=230, so 'a' composes with U+0301.
	const input = "a\u05c8\u0301"
	if got := unorm.String(nil, unicodeversion.V17_0_0, unorm.NFC, input); got != input {
		t.Errorf("String(17.0.0, NFC, %+q) = %+q, want %+q", input, got, input)
	}
	if got := unorm.String(nil, unicodeversion.V18_0_0, unorm.NFC, input); got != "á\u05c8" {
		t.Errorf("String(18.0.0, NFC, %+q) = %+q, want %+q", input, got, "á\u05c8")
	}
	if got, ok := unorm.StringLimited(nil, unicodeversion.V18_0_0, unorm.NFD, "a\u0301\u05c8", 16); !ok || got != "a\u05c8\u0301" {
		t.Errorf("StringLimited(18.0.0, NFD) = (%+q, %v), want (%+q, true)", got, ok, "a\u05c8\u0301")
	}

	// Stream respects the requested Unicode version.
	collectStream := func(ver unicodeversion.Version, s string) string {
		st := unorm.NewStream(ver, unorm.NFC, wtf8.String(s), 4)
		var b strings.Builder
		for {
			span := st.Next(nil)
			if span.Text() == "" && !span.HasMarks() {
				break
			}
			for {
				r, ok := span.NextRune(nil)
				if !ok {
					break
				}
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	if got := collectStream(unicodeversion.V17_0_0, input); got != input {
		t.Errorf("NewStream(17.0.0, NFC, %+q) = %+q, want %+q", input, got, input)
	}
	if got := collectStream(unicodeversion.V18_0_0, input); got != "á\u05c8" {
		t.Errorf("NewStream(18.0.0, NFC, %+q) = %+q, want %+q", input, got, "á\u05c8")
	}

	// U+209D gained compatibility decomposition to 'w' in Unicode 18.0.0.
	if !unorm.QuickCheckRunes(nil, unicodeversion.V17_0_0, unorm.NFKC, []rune{0x209d}) {
		t.Error("QuickCheckRunes(17.0.0, NFKC, U+209D) = false, want true")
	}
	if unorm.QuickCheckRunes(nil, unicodeversion.V18_0_0, unorm.NFKC, []rune{0x209d}) {
		t.Error("QuickCheckRunes(18.0.0, NFKC, U+209D) = true, want false")
	}
	if got := unorm.String(nil, unicodeversion.V17_0_0, unorm.NFKC, "\u209d"); got != "\u209d" {
		t.Errorf("String(17.0.0, NFKC, U+209D) = %+q, want %+q", got, "\u209d")
	}
	if got := unorm.String(nil, unicodeversion.V18_0_0, unorm.NFKC, "\u209d"); got != "w" {
		t.Errorf("String(18.0.0, NFKC, U+209D) = %+q, want %q", got, "w")
	}
}

func BenchmarkStringExpanding(b *testing.B) {
	// 100,000 copies of "é" (200,000 UTF-8 bytes) expands to 300,000 bytes in NFD across ~4 chunks.
	s := strings.Repeat("é", 100_000)
	b.ReportAllocs()
	for b.Loop() {
		_ = unorm.String(nil, unicodeversion.Default(), unorm.NFD, s)
	}
}

type workRecordingPoller struct {
	polls   int
	charged int
}

func (p *workRecordingPoller) Poll() {
	p.polls++
}

func (p *workRecordingPoller) ChargeAlloc(bytes int) {
	p.charged += bytes
}

func TestResidualWorkAccounting(t *testing.T) {
	const (
		steps = 4000
		calls = 32
	)
	ver := unicodeversion.Default()

	t.Run("isCanonicallyOrdered and composeCanonically", func(t *testing.T) {
		// "a" + U+0301 has NFC_QC=Maybe so quickCheck exits immediately, then
		// orderCanonically calls isCanonicallyOrdered and composeCanonically scans all runes.
		s := "a" + strings.Repeat("\u0301", steps)
		var p workRecordingPoller
		for range calls {
			got := unorm.String(&p, ver, unorm.NFC, s)
			if len(got) == 0 {
				t.Errorf("String returned empty result")
			}
		}
		if p.charged < calls*steps {
			t.Errorf("charged = %d, want >= %d", p.charged, calls*steps)
		}
	})

	t.Run("cut past chunk boundary", func(t *testing.T) {
		// No boundary exists inside the first 64 KiB chunk, so cut scans 4000 bytes past chunk.
		s := strings.Repeat("\u0301", (1<<16)/2+steps/2) + "b"
		var p workRecordingPoller
		for range calls {
			got := unorm.String(&p, ver, unorm.NFD, s)
			if len(got) != len(s) {
				t.Errorf("String len = %d, want %d", len(got), len(s))
			}
		}
		if p.charged < calls*steps {
			t.Errorf("charged = %d, want >= %d", p.charged, calls*steps)
		}
	})

	t.Run("reverse during symMerge", func(t *testing.T) {
		// Run length 5000 exceeds orderSortBlock (4096), exercising symMerge -> rotate -> reverse.
		s := "a" + strings.Repeat("\u0301\u0316", 2500)
		var p workRecordingPoller
		for range calls {
			got := unorm.String(&p, ver, unorm.NFD, s)
			if len(got) != len(s) {
				t.Errorf("String len = %d, want %d", len(got), len(s))
			}
		}
		if p.charged < calls*steps {
			t.Errorf("charged = %d, want >= %d", p.charged, calls*steps)
		}
	})
}

type debtPoller struct {
	debt  int
	polls int
}

func (d *debtPoller) Poll() {
	d.debt = 0
	d.polls++
}

func (d *debtPoller) ChargeAlloc(bytes int) {
	if bytes <= 0 {
		return
	}
	if bytes >= poll.Interval-d.debt {
		d.Poll()
		return
	}
	d.debt += bytes
}

func TestSubIntervalAndEarlyExitWorkCharging(t *testing.T) {
	ver := unicodeversion.Default()

	const subRunes = 4096
	normRunes := make([]rune, subRunes)
	for i := range normRunes {
		normRunes[i] = 'あ'
	}

	multiRunes := make([]rune, 3*poll.Interval)
	for i := range multiRunes {
		multiRunes[i] = 'あ'
	}
	multiRunes[subRunes] = '\u3300' // non-NFKC, exits in chunk 0 before pollRunes (16384)

	// 16 KiB of 2-byte UTF-8 (8192 runes < pollRunes = 16384) stays in quickCheck fast path without polling.
	quickStr := strings.Repeat("é", 8*1024)
	streamStr := wtf8.String(strings.Repeat("a", 16*1024))

	for _, tc := range []struct {
		name string
		reps int
		run  func(p poll.Poller)
	}{
		{
			name: "QuickCheckRunes_subInterval",
			reps: poll.Interval/subRunes + 2,
			run: func(p poll.Poller) {
				if !unorm.QuickCheckRunes(p, ver, unorm.NFKC, normRunes) {
					t.Error("QuickCheckRunes = false, want true")
				}
			},
		},
		{
			name: "QuickCheckRunes_chunk0_earlyFalse",
			reps: poll.Interval/subRunes + 2,
			run: func(p poll.Poller) {
				if unorm.QuickCheckRunes(p, ver, unorm.NFKC, multiRunes) {
					t.Error("QuickCheckRunes = true, want false")
				}
			},
		},
		{
			name: "String_quickCheck_fastPath",
			reps: poll.Interval/len(quickStr) + 2,
			run: func(p poll.Poller) {
				if got := unorm.String(p, ver, unorm.NFC, quickStr); len(got) != len(quickStr) {
					t.Errorf("String len = %d, want %d", len(got), len(quickStr))
				}
			},
		},
		{
			name: "Stream_Next_subInterval",
			reps: poll.Interval/len(streamStr) + 2,
			run: func(p poll.Poller) {
				st := unorm.NewStream(ver, unorm.NFC, streamStr, len(streamStr))
				for {
					span := st.Next(p)
					if span.Text() == "" && !span.HasMarks() {
						break
					}
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dp debtPoller
			for range tc.reps {
				tc.run(&dp)
			}
			if dp.polls == 0 {
				t.Errorf("%s: polls = 0 after %d calls, want > 0", tc.name, tc.reps)
			}
		})
	}
}
