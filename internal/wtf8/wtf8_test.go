// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package wtf8_test

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// samples are code unit sequences that cover ASCII, two- and three-byte code points,
// pairs, and lone surrogates in every position.
var samples = [][]uint16{
	{},
	{'a'},
	{'a', 0xE9, 0x3042, 'z'},
	{0xD83D, 0xDE00},
	{'a', 0xD83D, 0xDE00, 'b', 0xD83D, 0xDE01},
	{0xD83D},
	{0xDE00},
	{0xDE00, 0xD83D},
	{0xD83D, 0xD83D, 0xDE00, 0xDE00},
	{0xE000, 0xFFFF, 0xD800, 0xDC00},
}

func TestRoundTrip(t *testing.T) {
	for _, u := range samples {
		s := wtf8.FromUTF16(u)
		if got := wtf8.AppendUTF16(nil, s); !slices.Equal(got, u) {
			t.Errorf("AppendUTF16(FromUTF16(%x)) = %x", u, got)
		}
		if got, want := wtf8.Len(nil, s), len(u); got != want {
			t.Errorf("Len(FromUTF16(%x)) = %d, want %d", u, got, want)
		}
	}
}

// TestWordScans checks the functions that scan a word at a time with code points and lone
// surrogates at every offset from the start of a word.
func TestWordScans(t *testing.T) {
	for pad := range 17 {
		for _, u := range samples {
			units := make([]uint16, pad, pad+2*len(u))
			for i := range units {
				units[i] = 'a'
			}
			units = append(units, u...)
			units = append(units, u...)
			s := wtf8.FromUTF16(units)
			if got, want := wtf8.Len(nil, s), len(units); got != want {
				t.Errorf("Len(FromUTF16(%x)) = %d, want %d", units, got, want)
			}
			// Decode makes one rune of each pair and of each lone surrogate.
			if got, want := wtf8.CountCodePoints(s), len(utf16.Decode(units)); got != want {
				t.Errorf("CountCodePoints(FromUTF16(%x)) = %d, want %d", units, got, want)
			}
			ascii := !slices.ContainsFunc(units, func(c uint16) bool { return c >= 0x80 })
			if got := wtf8.IsASCII(s); got != ascii {
				t.Errorf("IsASCII(FromUTF16(%x)) = %t, want %t", units, got, ascii)
			}
		}
	}
}

func TestToLowerASCII(t *testing.T) {
	const s = "ÉA\xed\xa0\x80Z\xff"
	const want = "Éa\xed\xa0\x80z\xff"
	if got := wtf8.ToLowerASCII(nil, s); got != want {
		t.Errorf("ToLowerASCII(%q) = %q, want %q", s, got, want)
	}
}

func TestSeekAtSlice(t *testing.T) {
	for _, u := range samples {
		s := wtf8.FromUTF16(u)
		// Seek from every position to every position, so both directions and both halves are covered.
		for from := 0; from <= len(u); from++ {
			start := wtf8.Seek(s, wtf8.Pos{}, from)
			for i := 0; i <= len(u); i++ {
				p := wtf8.Seek(s, start, i)
				if p.Unit != i {
					t.Errorf("Seek(%x, from %d, %d).Unit = %d", u, from, i, p.Unit)
					continue
				}
				if i < len(u) {
					if got := wtf8.At(s, p); got != u[i] {
						t.Errorf("At(%x, %d) = %x, want %x (from %d)", u, i, got, u[i], from)
					}
				}
				if from <= i {
					got, _ := wtf8.Slice(nil, s, start, p)
					if want := wtf8.FromUTF16(u[from:i]); got != want {
						t.Errorf("Slice(%x, %d, %d) = %x, want %x", u, from, i, got, want)
					}
				}
			}
		}
	}
}

func TestConcat(t *testing.T) {
	for _, a := range samples {
		for _, b := range samples {
			got := wtf8.Concat(nil, wtf8.FromUTF16(a), wtf8.FromUTF16(b))
			want := wtf8.FromUTF16(append(slices.Clone(a), b...))
			if got != want {
				t.Errorf("Concat(%x, %x) = %x, want %x", a, b, got, want)
			}
		}
	}
}

func TestBuilderSnapshot(t *testing.T) {
	var b wtf8.Builder
	b.WriteString("x")
	b.WriteRune(0xD83D)
	snapshot := b.String()
	b.WriteRune(0xDE00)
	if got, want := b.String(), wtf8.String("x😀"); got != want {
		t.Errorf("String() after the low surrogate = %q, want %q", got, want)
	}
	if want := wtf8.String("x\xed\xa0\xbd"); snapshot != want {
		t.Errorf("snapshot = %q, want %q", snapshot, want)
	}
}

func TestBuilderWriteString(t *testing.T) {
	for _, a := range samples {
		for _, s := range samples {
			var b wtf8.Builder
			b.WriteString(wtf8.FromUTF16(a))
			b.WriteString(wtf8.FromUTF16(s))
			if got, want := b.String(), wtf8.FromUTF16(slices.Concat(a, s)); got != want {
				t.Errorf("WriteString(%x) after %x = %x, want %x", s, a, got, want)
			}
		}
	}
}

func TestWriteRepeated(t *testing.T) {
	for _, a := range samples {
		for _, s := range samples {
			for _, count := range []int{1, 5} {
				b := wtf8.LimitedBuffer{Limit: limits.MaxStringLength}
				b.WriteString(nil, wtf8.FromUTF16(a))
				if !b.TryWriteRepeated(nil, wtf8.FromUTF16(s), count) {
					t.Fatalf("TryWriteRepeated(%x, %d) after %x returned false", s, count, a)
				}
				want := slices.Clone(a)
				for range count {
					want = append(want, s...)
				}
				if got := b.String(nil); got != wtf8.FromUTF16(want) {
					t.Errorf("TryWriteRepeated(%x, %d) after %x = %x, want %x", s, count, a, got, wtf8.FromUTF16(want))
				}
			}
		}
	}
}

func TestCompare(t *testing.T) {
	// A common prefix longer than the chunks that Compare skips, which ends inside one.
	var long []uint16
	for i := range 35 {
		long = append(long, 'a'+uint16(i%3), 0x3042)
	}
	for _, prefix := range [][]uint16{nil, long} {
		for _, a := range samples {
			for _, b := range samples {
				a, b := slices.Concat(prefix, a), slices.Concat(prefix, b)
				got := wtf8.Compare(nil, wtf8.FromUTF16(a), wtf8.FromUTF16(b))
				want := slices.CompareFunc(a, b, cmp.Compare[uint16])
				if got != want {
					t.Errorf("Compare(%x, %x) = %d, want %d", a, b, got, want)
				}
			}
		}
	}
}

func TestToValidUTF8(t *testing.T) {
	// The last two lone surrogates are in a row, and each becomes a U+FFFD of its own.
	got := wtf8.ToValidUTF8(nil, wtf8.FromUTF16([]uint16{'a', 0xD83D, 'b', 0xD83D, 0xDE00, 0xDE00, 0xD83D}))
	want := "a�b\U0001F600��"
	if got != want {
		t.Errorf("ToValidUTF8 = %q, want %q", got, want)
	}
}

func TestToWellFormed(t *testing.T) {
	wellFormed := wtf8.String("hello \U0001F600 world")
	if got, changed := wtf8.ToWellFormed(nil, wellFormed); changed || got != wellFormed {
		t.Errorf("ToWellFormed(wellFormed) = (%q, %t), want (%q, false)", got, changed, wellFormed)
	}
	illFormed := wtf8.FromUTF16([]uint16{'a', 0xD800, 'b'})
	want := wtf8.String("a\uFFFDb")
	if got, changed := wtf8.ToWellFormed(nil, illFormed); !changed || got != want {
		t.Errorf("ToWellFormed(illFormed) = (%q, %t), want (%q, true)", got, changed, want)
	}
}

func TestWriteStringBytes(t *testing.T) {
	for _, tc := range []struct {
		prefix wtf8.String
		want   wtf8.String
	}{
		{
			prefix: "\xed\xa0\xbd",
			want:   "😀x",
		},
		{
			prefix: "a",
			want:   "a\xed\xb8\x80x",
		},
	} {
		var b wtf8.Buffer
		b.WriteString(nil, tc.prefix)
		b.WriteStringBytes(nil, []byte("\xed\xb8\x80x"))
		if got := b.String(nil); got != tc.want {
			t.Errorf("WriteStringBytes after %q = %q, want %q", tc.prefix, got, tc.want)
		}
	}
}

func TestBufferRelease(t *testing.T) {
	var b wtf8.Buffer
	b.Grow(nil, 1024)
	b.WriteString(nil, "short")
	b.Reset()
	if b.Len() != 0 || b.Cap() < 1024 {
		t.Fatalf("unexpected pre-Release state: len=%d cap=%d", b.Len(), b.Cap())
	}
	b.Release(256)
	if b.Len() != 0 || b.Cap() != 0 {
		t.Errorf("Release(256) retained oversized cap: len=%d cap=%d", b.Len(), b.Cap())
	}
	b.Grow(nil, 64)
	b.WriteString(nil, "keep")
	b.Release(256)
	if b.Len() != 0 || b.Cap() < 64 {
		t.Errorf("Release(256) dropped small buffer: len=%d cap=%d", b.Len(), b.Cap())
	}
}

func TestLimitedBuffer(t *testing.T) {
	// Multi-byte fill that exceeds byte limit even when code-unit count is small.
	b := wtf8.LimitedBuffer{Limit: 10}
	if !b.TryWriteString(nil, "ab") {
		t.Fatal("TryWriteString failed within limit")
	}
	if b.TryWriteRepeated(nil, "😀", 3) {
		t.Fatal("TryWriteRepeated succeeded past byte limit")
	}
	if got := b.String(nil); got != "ab" {
		t.Errorf("buffer modified on rejected write: %q", got)
	}
	if !b.TryWriteRepeated(nil, "😀", 2) {
		t.Fatal("TryWriteRepeated failed at exact byte limit")
	}
	if got := b.String(nil); got != "ab😀😀" {
		t.Errorf("got %q, want %q", got, "ab😀😀")
	}

	// Surrogate pair merge across boundary reduces length by 2 bytes (3+3 -> 4).
	b2 := wtf8.LimitedBuffer{Limit: 4}
	if !b2.TryWriteString(nil, "\xed\xa0\xbd") {
		t.Fatal("writing high surrogate failed")
	}
	if !b2.TryWriteString(nil, "\xed\xb8\x80") {
		t.Fatal("writing joining low surrogate failed at exact limit")
	}
	if got := b2.String(nil); got != "😀" {
		t.Errorf("got %q, want %q", got, "😀")
	}

	b3 := wtf8.LimitedBuffer{Limit: 4}
	if !b3.TryWriteStringBytes(nil, []byte("\xed\xa0\xbd")) {
		t.Fatal("TryWriteStringBytes high surrogate failed")
	}
	if b3.TryWriteStringBytes(nil, []byte("ab")) {
		t.Fatal("TryWriteStringBytes succeeded past limit")
	}
	if !b3.TryWriteStringBytes(nil, []byte("\xed\xb8\x80")) {
		t.Fatal("TryWriteStringBytes joining low surrogate failed at exact limit")
	}
	if got := b3.String(nil); got != "😀" {
		t.Errorf("got %q, want %q", got, "😀")
	}

	// Grow must clamp capacity to Limit and never panic or allocate past Limit.
	b4 := wtf8.LimitedBuffer{Limit: 16}
	b4.Grow(nil, 1<<20)
	if b4.Cap() > b4.Limit {
		t.Errorf("LimitedBuffer.Grow exceeded Limit: cap=%d, limit=%d", b4.Cap(), b4.Limit)
	}
}

func TestLimitedBuilderPollAcrossWrites(t *testing.T) {
	var polls int
	p := poll.Func(func() { polls++ })
	b := wtf8.LimitedBuilder{
		Limit: poll.Interval + 4,
	}
	b.Grow(nil, poll.Interval+4)
	prefix := wtf8.String(strings.Repeat("a", poll.Interval-2))
	if !b.TryWriteString(p, prefix) || !b.TryWriteByte(p, 'b') || !b.TryWriteString(p, "😀c") {
		t.Fatal("write within byte limit failed")
	}
	if polls != 1 {
		t.Errorf("polls = %d, want 1", polls)
	}
	if got := b.String()[len(prefix):]; got != "b😀c" {
		t.Errorf("suffix = %q, want b😀c", got)
	}
}

type allocRecordingPoller struct {
	polls   int
	charged int64
}

func (p *allocRecordingPoller) Poll() {
	p.polls++
}

func (p *allocRecordingPoller) ChargeAlloc(bytes int) {
	p.charged += int64(bytes)
}

func TestLimitedBuilderGrowthCharging(t *testing.T) {
	var p allocRecordingPoller
	b := wtf8.LimitedBuilder{
		Limit: poll.Interval * 4,
	}
	b.Grow(&p, poll.WorkThreshold)
	if p.charged != poll.WorkThreshold {
		t.Errorf("charged after Grow = %d, want %d", p.charged, poll.WorkThreshold)
	}
	for range poll.Interval + 1 {
		if !b.TryWriteByte(&p, 'a') {
			t.Fatal("TryWriteByte failed within limit")
		}
	}
	if p.polls == 0 {
		t.Error("expected doubling growth across poll.Interval to trigger Poll")
	}
}

func TestLimitedBuilderTryWriteByte(t *testing.T) {
	// Limit enforcement including a pending high surrogate (3 bytes).
	b := wtf8.LimitedBuilder{
		Limit: 4,
	}
	if !b.TryWriteString(nil, "\xed\xa0\xbd") {
		t.Fatal("writing high surrogate failed")
	}
	if !b.TryWriteByte(nil, 'a') {
		t.Error("TryWriteByte failed at exact byte limit")
	}
	if b.TryWriteByte(nil, 'b') {
		t.Error("TryWriteByte succeeded past byte limit")
	}
	if got := b.String(); got != "\xed\xa0\xbda" {
		t.Errorf("got %q, want %q", got, "\xed\xa0\xbda")
	}

	// Polling triggers once per poll.Interval bytes.
	var polls int
	p := poll.Func(func() { polls++ })
	pb := wtf8.LimitedBuilder{
		Limit: poll.Interval + 1,
	}
	pb.Grow(nil, poll.Interval+1)
	for range poll.Interval {
		if !pb.TryWriteByte(p, 'x') {
			t.Fatal("TryWriteByte failed within limit")
		}
	}
	if polls != 1 {
		t.Errorf("polls = %d, want 1", polls)
	}

	// Zero heap allocations on the pre-grown fast path.
	const runs = 100
	ab := wtf8.LimitedBuilder{
		Limit: runs + 10,
	}
	ab.Grow(nil, runs+10)
	allocs := testing.AllocsPerRun(runs, func() {
		if !ab.TryWriteByte(nil, 'a') {
			t.Error("TryWriteByte failed")
		}
	})
	if allocs != 0 {
		t.Errorf("TryWriteByte allocs = %v, want 0", allocs)
	}
}

func TestLimitedBuilder(t *testing.T) {
	b := wtf8.LimitedBuilder{Limit: 10}
	b.Grow(nil, 1<<20) // Must clamp to Limit - Len() without huge allocation.
	if !b.TryWriteString(nil, "ab") {
		t.Fatal("TryWriteString failed within limit")
	}
	if b.TryWriteString(nil, "😀😀😀") {
		t.Fatal("TryWriteString succeeded past byte limit")
	}
	if got := b.String(); got != "ab" {
		t.Errorf("builder modified on rejected write: %q", got)
	}
	if !b.TryWriteString(nil, "😀😀") {
		t.Fatal("TryWriteString failed at exact byte limit")
	}
	if b.TryWriteString(nil, "x") {
		t.Fatal("TryWriteString succeeded past exact limit")
	}
	if got := b.String(); got != "ab😀😀" {
		t.Errorf("got %q, want %q", got, "ab😀😀")
	}

	// Surrogate pair merge across TryWriteString boundary (3+3 -> 4 bytes).
	b2 := wtf8.LimitedBuilder{Limit: 4}
	if !b2.TryWriteString(nil, "\xed\xa0\xbd") {
		t.Fatal("writing high surrogate failed")
	}
	if b2.TryWriteString(nil, "ab") {
		t.Fatal("writing 2 ASCII bytes past limit succeeded")
	}
	if !b2.TryWriteString(nil, "\xed\xb8\x80") {
		t.Fatal("writing joining low surrogate failed at exact limit")
	}
	if got := b2.String(); got != "😀" {
		t.Errorf("got %q, want %q", got, "😀")
	}

	// Surrogate pair merge with trailing bytes after the low surrogate.
	b3 := wtf8.LimitedBuilder{Limit: 6}
	if !b3.TryWriteString(nil, "a\xed\xa0\xbd") {
		t.Fatal("writing prefix + high surrogate failed")
	}
	if b3.TryWriteString(nil, "\xed\xb8\x80xy") {
		t.Fatal("writing low surrogate + 2 bytes past limit succeeded")
	}
	if !b3.TryWriteString(nil, "\xed\xb8\x80x") {
		t.Fatal("writing low surrogate + 1 byte failed at exact limit")
	}
	if got := b3.String(); got != "a😀x" {
		t.Errorf("got %q, want %q", got, "a😀x")
	}

	// TryWriteRune with surrogate pair merge (3 -> 4 bytes, net +1).
	b4 := wtf8.LimitedBuilder{Limit: 4}
	if !b4.TryWriteRune(nil, 0xD83D) {
		t.Fatal("TryWriteRune high surrogate failed")
	}
	if b4.TryWriteRune(nil, 0x00E9) {
		t.Fatal("TryWriteRune 2-byte rune past limit succeeded")
	}
	if !b4.TryWriteRune(nil, 0xDE00) {
		t.Fatal("TryWriteRune joining low surrogate failed at exact limit")
	}
	if got := b4.String(); got != "😀" {
		t.Errorf("got %q, want %q", got, "😀")
	}
}

func TestToValidUTF8Runs(t *testing.T) {
	hi := wtf8.String("\xed\xa0\x80")
	lo := wtf8.String("\xed\xb0\x80")
	// Hangul '한' (U+D55C) starts with 0xED 0x95 (valid UTF-8, not a surrogate).
	hangul := wtf8.String("한")
	cases := []struct {
		in   wtf8.String
		want string
	}{
		{"plain ascii", "plain ascii"},
		{hangul + "ok", "한ok"},
		{hi, "\uFFFD"},
		{hi + "abc" + lo, "\uFFFDabc\uFFFD"},
		{"prefix" + hangul + hi + "mid" + lo + "suffix", "prefix한\uFFFDmid\uFFFDsuffix"},
		{lo + hi, "\uFFFD\uFFFD"},
	}
	for _, tc := range cases {
		if got := wtf8.ToValidUTF8(nil, tc.in); got != tc.want {
			t.Errorf("ToValidUTF8(%x) = %q, want %q", string(tc.in), got, tc.want)
		}
	}
}

func TestMapWellFormedSkipsEmptyRuns(t *testing.T) {
	hi := wtf8.String("\xed\xa0\x80")
	lo := wtf8.String("\xed\xb0\x80")
	in := lo + hi + "abc" + hi + hi + "def" + lo
	var seen []string
	got := wtf8.MapWellFormed(nil, in, func(_ poll.Poller, s string) string {
		seen = append(seen, s)
		return strings.ToUpper(s)
	})
	want := lo + hi + "ABC" + hi + hi + "DEF" + lo
	if got != want {
		t.Errorf("MapWellFormed = %x, want %x", string(got), string(want))
	}
	if len(seen) != 2 || seen[0] != "abc" || seen[1] != "def" {
		t.Errorf("runs passed to f = %q, want [\"abc\" \"def\"]", seen)
	}
}

func BenchmarkToValidUTF8(b *testing.B) {
	s := wtf8.String(strings.Repeat("hello world ", 1000) + "\xed\xa0\x80" + strings.Repeat("tail ", 100))
	b.ReportAllocs()
	for b.Loop() {
		if got := wtf8.ToValidUTF8(nil, s); len(got) != len(s) {
			b.Fatalf("len = %d, want %d", len(got), len(s))
		}
	}
}

func TestFromValidUTF8Poll(t *testing.T) {
	const chunk = 64 * 1024

	cases := []struct {
		name string
		in   string
	}{
		{"small valid", "hello 世界 😀"},
		{"small invalid", "a\xff\xfe" + "b\xed\xa0\x80c"},
		{"large ascii", strings.Repeat("a", chunk*3+17)},
		{"large utf8 2-byte across boundary", strings.Repeat("a", chunk-1) + "é" + strings.Repeat("b", chunk)},
		{"large utf8 3-byte across boundary", strings.Repeat("a", chunk-2) + "한" + strings.Repeat("b", chunk)},
		{"large utf8 4-byte across boundary", strings.Repeat("a", chunk-3) + "😀" + strings.Repeat("b", chunk)},
		{"large invalid run across boundary", strings.Repeat("a", chunk-2) + "\xff\xfe\xfd\xfc" + strings.Repeat("b", chunk) + "\x80\x81"},
		{"large invalid early then boundary", "\xff" + strings.Repeat("a", chunk-2) + "\xff\xfe\xfd\xfc" + strings.Repeat("😀", chunk/4) + "\x80"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var polls int
			got := wtf8.FromValidUTF8(poll.Func(func() { polls++ }), tc.in)
			want := wtf8.FromValidUTF8(nil, tc.in)
			if got != want {
				t.Errorf("FromValidUTF8Poll mismatch (len got=%d want=%d)", len(got), len(want))
			}
			if len(tc.in) > chunk && polls == 0 {
				t.Errorf("expected poll to be called for len=%d", len(tc.in))
			}
		})
	}

	t.Run("stops on poll panic", func(t *testing.T) {
		type stop struct{}
		inputs := []struct {
			name string
			in   string
		}{
			{"ascii", strings.Repeat("a", chunk*4)},
			{"valid utf8", strings.Repeat("😀", chunk)},
			{"invalid utf8", strings.Repeat("\xffa", chunk*2)},
		}
		for _, tc := range inputs {
			t.Run(tc.name, func(t *testing.T) {
				var polls int
				var stopped bool
				func() {
					defer func() {
						if r := recover(); r == (stop{}) {
							stopped = true
						} else if r != nil {
							panic(r)
						}
					}()
					_ = wtf8.FromValidUTF8(poll.Func(func() {
						polls++
						if polls == 2 {
							panic(stop{})
						}
					}), tc.in)
				}()
				if !stopped {
					t.Errorf("FromValidUTF8Poll did not stop on poll panic (polls=%d)", polls)
				}
			})
		}
	})
}

func TestLimitedBufferTryWriteRepeated(t *testing.T) {
	fills := []wtf8.String{
		"a",
		"ab",
		"abc",
		"abcd",
		"abcde",
		"abcdef",
		"abcdefg",
		"abcdefgh",
		"abcdefghi",
		"\xed\xa0\x80", // lone high surrogate U+D800
	}
	boundaries := []int{1 << 16, 1 << 17, 1<<17 + 1<<15}
	for _, fill := range fills {
		for _, target := range boundaries {
			base := target / len(fill)
			for _, count := range []int{base - 1, base, base + 1, base + 2} {
				if count <= 0 {
					continue
				}
				var polls int
				b := wtf8.LimitedBuffer{Limit: count*len(fill) + 16}
				ok := b.TryWriteRepeated(poll.Func(func() {
					polls++
				}), fill, count)
				if !ok {
					t.Errorf("TryWriteRepeated(len=%d, count=%d) returned false", len(fill), count)
					continue
				}
				want := wtf8.String(strings.Repeat(string(fill), count))
				if got := b.String(nil); got != want {
					t.Errorf("TryWriteRepeated(len=%d, count=%d) content mismatch (got len=%d, want len=%d)", len(fill), count, len(got), len(want))
					break
				}
				if count*len(fill) >= 1<<17 && polls == 0 {
					t.Errorf("TryWriteRepeated(len=%d, count=%d) did not poll", len(fill), count)
				}
			}
		}
	}
}

func TestIsCanonical(t *testing.T) {
	hi := wtf8.String("\xed\xa0\x80")    // U+D800
	hiMax := wtf8.String("\xed\xaf\xbf") // U+DBFF
	lo := wtf8.String("\xed\xb0\x80")    // U+DC00
	loMax := wtf8.String("\xed\xbf\xbf") // U+DFFF

	cases := []struct {
		name string
		in   wtf8.String
		want bool
	}{
		{
			name: "empty",
			in:   "",
			want: true,
		},
		{
			name: "short ascii",
			in:   "hello",
			want: true,
		},
		{
			name: "long ascii word scan",
			in:   wtf8.String(strings.Repeat("abcdefgh", 4) + "xyz"),
			want: true,
		},
		{
			name: "valid utf8 multi-byte boundaries",
			in:   "\u0080\u07ff\u0800\ud7ff\ue000\uffff\U00010000\U0010ffff",
			want: true,
		},
		{
			name: "lone high surrogate",
			in:   hi,
			want: true,
		},
		{
			name: "lone low surrogate",
			in:   lo,
			want: true,
		},
		{
			name: "high followed by high",
			in:   hi + hiMax,
			want: true,
		},
		{
			name: "low followed by high",
			in:   loMax + hi,
			want: true,
		},
		{
			name: "high separated from low by ascii",
			in:   hi + "a" + lo,
			want: true,
		},
		{
			name: "high separated from low by non-surrogate",
			in:   hi + "한" + lo,
			want: true,
		},
		{
			name: "unmerged high then low pair",
			in:   hi + lo,
			want: false,
		},
		{
			name: "high high low unmerged at end",
			in:   hi + hiMax + loMax,
			want: false,
		},
		{
			name: "leading continuation byte",
			in:   "\x80",
			want: false,
		},
		{
			name: "trailing continuation byte",
			in:   "a\xbf",
			want: false,
		},
		{
			name: "truncated 2-byte",
			in:   "\xc2",
			want: false,
		},
		{
			name: "truncated 3-byte",
			in:   "\xe0\xa0",
			want: false,
		},
		{
			name: "truncated 4-byte",
			in:   "\xf0\x90\x80",
			want: false,
		},
		{
			name: "overlong 2-byte lead 0xc0",
			in:   "\xc0\x80",
			want: false,
		},
		{
			name: "overlong 2-byte lead 0xc1",
			in:   "\xc1\xbf",
			want: false,
		},
		{
			name: "overlong 3-byte 0xe0 0x9f",
			in:   "\xe0\x9f\xbf",
			want: false,
		},
		{
			name: "overlong 4-byte 0xf0 0x8f",
			in:   "\xf0\x8f\xbf\xbf",
			want: false,
		},
		{
			name: "above U+10FFFF 0xf4 0x90",
			in:   "\xf4\x90\x80\x80",
			want: false,
		},
		{
			name: "invalid lead 0xf5",
			in:   "\xf5\x80\x80\x80",
			want: false,
		},
		{
			name: "non-continuation byte in surrogate",
			in:   "\xed\xa0\x7f",
			want: false,
		},
		{
			name: "non-continuation second byte in 3-byte",
			in:   "\xe1\x7f\x80",
			want: false,
		},
		{
			name: "non-continuation third byte in 4-byte",
			in:   "\xf1\x80\x7f\x80",
			want: false,
		},
	}

	for _, tc := range cases {
		if got := wtf8.IsCanonical(tc.in); got != tc.want {
			t.Errorf("IsCanonical(%s, %x) = %t, want %t", tc.name, string(tc.in), got, tc.want)
		}
	}
}

func TestChunkEnd(t *testing.T) {
	// "a" (1 byte) + "é" (2 bytes) + "\xed\xa0\x80" (3 bytes) + "😀" (4 bytes) = 10 bytes.
	s := wtf8.String("aé\xed\xa0\x80😀")
	cases := []struct {
		stop int
		want int
	}{
		{
			stop: -5,
			want: 0,
		},
		{
			stop: 0,
			want: 0,
		},
		{
			stop: 1,
			want: 1,
		},
		{
			stop: 2, // inside 2-byte "é"
			want: 3,
		},
		{
			stop: 3,
			want: 3,
		},
		{
			stop: 4, // inside 3-byte lone surrogate
			want: 6,
		},
		{
			stop: 5, // inside 3-byte lone surrogate
			want: 6,
		},
		{
			stop: 6,
			want: 6,
		},
		{
			stop: 7, // inside 4-byte "😀"
			want: 10,
		},
		{
			stop: 9, // last byte of 4-byte "😀"
			want: 10,
		},
		{
			stop: 10,
			want: 10,
		},
		{
			stop: 99,
			want: 10,
		},
	}
	for _, tc := range cases {
		if got := wtf8.ChunkEnd(s, tc.stop); got != tc.want {
			t.Errorf("ChunkEnd(%q, %d) = %d, want %d", s, tc.stop, got, tc.want)
		}
	}
}

func TestMapWellFormedLimitedZeroRemaining(t *testing.T) {
	// Lone surrogate fills the exact limit; the following non-empty well-formed suffix must fail
	// without calling f with remaining == 0.
	s := wtf8.String("aaa\xed\xa0\x80" + strings.Repeat("\u0344", 1<<14))
	var calls int
	_, ok := wtf8.MapWellFormedLimited(nil, s, 6, func(_ poll.Poller, part string, remaining int) (wtf8.BackedString, bool) {
		calls++
		if remaining <= 0 {
			t.Errorf("callback invoked with remaining = %d", remaining)
		}
		return wtf8.OwnedBackedString(part), true
	})
	if ok {
		t.Errorf("MapWellFormedLimited succeeded past exact limit")
	}
	if calls != 1 {
		t.Errorf("callback called %d times, want 1", calls)
	}
}

func TestMapWellFormedLimitedStrictBounds(t *testing.T) {
	hi := wtf8.String("\xed\xa0\x80")
	identity := func(_ poll.Poller, part string, remaining int) (wtf8.BackedString, bool) {
		if len(part) > remaining {
			return wtf8.BackedString{}, false
		}
		return wtf8.OwnedBackedString(part), true
	}

	// Negative limit rejects empty, well-formed, and lone-surrogate inputs without calling f.
	for _, in := range []wtf8.String{"", "abc", hi, "a" + hi} {
		var calls int
		got, ok := wtf8.MapWellFormedLimited(nil, in, -1, func(_ poll.Poller, part string, remaining int) (wtf8.BackedString, bool) {
			calls++
			return wtf8.OwnedBackedString(part), true
		})
		if ok || got.Str != "" {
			t.Errorf("MapWellFormedLimited(%q, -1) = (%q, %v), want (\"\", false)", in, got.Str, ok)
		}
		if calls != 0 {
			t.Errorf("MapWellFormedLimited(%q, -1) called f %d times, want 0", in, calls)
		}
	}

	// Zero limit accepts empty input and well-formed input mapped to empty, and rejects non-empty outputs and lone surrogates.
	if got, ok := wtf8.MapWellFormedLimited(nil, "", 0, identity); !ok || got.Str != "" {
		t.Errorf("MapWellFormedLimited(\"\", 0) = (%q, %v), want (\"\", true)", got.Str, ok)
	}
	if got, ok := wtf8.MapWellFormedLimited(nil, "abc", 0, func(poll.Poller, string, int) (wtf8.BackedString, bool) { return wtf8.BackedString{}, true }); !ok || got.Str != "" {
		t.Errorf("MapWellFormedLimited(\"abc\", 0, drop) = (%q, %v), want (\"\", true)", got.Str, ok)
	}
	if got, ok := wtf8.MapWellFormedLimited(nil, "abc", 0, func(_ poll.Poller, part string, _ int) (wtf8.BackedString, bool) {
		return wtf8.OwnedBackedString(part), true
	}); ok || got.Str != "" {
		t.Errorf("MapWellFormedLimited(\"abc\", 0, copy) = (%q, %v), want (\"\", false)", got.Str, ok)
	}
	var calls int
	if got, ok := wtf8.MapWellFormedLimited(nil, "a"+hi, 2, func(_ poll.Poller, part string, remaining int) (wtf8.BackedString, bool) {
		calls++
		return wtf8.OwnedBackedString(part), true
	}); ok || got.Str != "" {
		t.Errorf("MapWellFormedLimited(a+hi, 2) = (%q, %v), want (\"\", false)", got.Str, ok)
	}
	if calls != 0 {
		t.Errorf("MapWellFormedLimited(a+hi, 2) called f %d times, want 0", calls)
	}

	// math.MaxInt succeeds without signed-int overflow.
	if got, ok := wtf8.MapWellFormedLimited(nil, "a"+hi+"b", math.MaxInt, identity); !ok || got.Str != string("a"+hi+"b") {
		t.Errorf("MapWellFormedLimited(a+hi+b, math.MaxInt) = (%q, %v), want (%q, true)", got.Str, ok, "a"+hi+"b")
	}
}

func TestBuilderOwnString(t *testing.T) {
	t.Run("LargeDetachmentPolls", func(t *testing.T) {
		var b wtf8.Builder
		b.Grow(4 * (poll.Chunk + 1))
		b.WriteString(wtf8.String(strings.Repeat("a", poll.Chunk+1)))
		var polls int
		b.OwnString(poll.Func(func() { polls++ }))
		if polls == 0 {
			t.Error("detaching a large builder result did not poll")
		}
	})

	t.Run("BoundedSlackRetainsBuffer", func(t *testing.T) {
		var b wtf8.Builder
		b.Grow(4096)
		want := wtf8.String(strings.Repeat("a", 2000))
		b.WriteString(want)

		s1, c1 := b.OwnString(nil)
		s2, _ := b.OwnString(nil)
		if s1 != want {
			t.Errorf("got len=%d, want len=%d", len(s1), len(want))
		}
		if c1 != b.Cap() || c1 < 4096 {
			t.Errorf("cap = %d, want b.Cap() = %d (>= 4096)", c1, b.Cap())
		}
		if unsafe.StringData(string(s1)) != unsafe.StringData(string(s2)) {
			t.Error("bounded-slack OwnString unexpectedly detached from builder buffer")
		}
	})

	t.Run("ExcessSlackDetaches", func(t *testing.T) {
		var b wtf8.Builder
		b.Grow(4096)
		want := wtf8.String("é" + strings.Repeat("a", 200))
		b.WriteString(want)

		s1, c1 := b.OwnString(nil)
		s2, _ := b.OwnString(nil)
		if s1 != want {
			t.Errorf("got %q, want %q", s1, want)
		}
		if c1 != len(want) {
			t.Errorf("cap = %d, want %d", c1, len(want))
		}
		if unsafe.StringData(string(s1)) == unsafe.StringData(string(s2)) {
			t.Error("excess-slack OwnString retained builder buffer")
		}
	})

	t.Run("TrailingHighSurrogateRetainsBuffer", func(t *testing.T) {
		var b wtf8.Builder
		b.Grow(4096)
		b.WriteString(wtf8.String(strings.Repeat("a", 2000)))
		b.WriteRune(0xD800)

		s1, c1 := b.OwnString(nil)
		s2, _ := b.OwnString(nil)
		want := wtf8.String(strings.Repeat("a", 2000) + "\xed\xa0\x80")
		if s1 != want {
			t.Errorf("got len=%d, want len=%d", len(s1), len(want))
		}
		if c1 != b.Cap() || c1 < 4096 {
			t.Errorf("cap = %d, want b.Cap() = %d (>= 4096)", c1, b.Cap())
		}
		if unsafe.StringData(string(s1)) != unsafe.StringData(string(s2)) {
			t.Error("trailing-high OwnString unexpectedly detached from builder buffer")
		}
	})

	t.Run("OnlyHighSurrogateDetaches", func(t *testing.T) {
		var b wtf8.Builder
		b.Grow(4096)
		b.WriteRune(0xD800)

		s1, c1 := b.OwnString(nil)
		s2, _ := b.OwnString(nil)
		want := wtf8.String("\xed\xa0\x80")
		if s1 != want {
			t.Errorf("got %q, want %q", s1, want)
		}
		if c1 != len(want) {
			t.Errorf("cap = %d, want %d", c1, len(want))
		}
		if unsafe.StringData(string(s1)) == unsafe.StringData(string(s2)) {
			t.Error("only-high OwnString retained builder buffer")
		}
	})
}

func TestClone(t *testing.T) {
	if got := wtf8.Clone(nil, ""); got != "" {
		t.Errorf("Clone empty = %q, want empty", got)
	}

	// Small string detaches backing storage without polling.
	var smallPolls int
	smallPoller := poll.Func(func() { smallPolls++ })
	parent := wtf8.String("prefix_" + strings.Repeat("a", 512))
	sub := parent[:300]
	cloned := wtf8.Clone(smallPoller, sub)
	if cloned != sub {
		t.Errorf("Clone small mismatch: len=%d, want %d", len(cloned), len(sub))
	}
	if unsafe.StringData(string(cloned)) == unsafe.StringData(string(sub)) {
		t.Error("Clone small did not detach from parent")
	}
	if smallPolls != 0 {
		t.Errorf("Clone small polls = %d, want 0", smallPolls)
	}

	// Large string (> poll.Chunk) polls before allocating and between chunks, and detaches.
	var largePolls int
	largePoller := poll.Func(func() { largePolls++ })
	large := wtf8.String(strings.Repeat("x", 2*poll.Chunk+123))
	largeCloned := wtf8.Clone(largePoller, large)
	if largeCloned != large {
		t.Errorf("Clone large mismatch: len=%d, want %d", len(largeCloned), len(large))
	}
	if unsafe.StringData(string(largeCloned)) == unsafe.StringData(string(large)) {
		t.Error("Clone large did not detach from parent")
	}
	if largePolls < 3 {
		t.Errorf("Clone large polls = %d, want >= 3", largePolls)
	}
}

func TestSurrogateConversionAllocation(t *testing.T) {
	s := wtf8.String(strings.Repeat("\xed\xa0\x80", poll.Interval) + strings.Repeat("a", 3*poll.Interval))
	for _, convert := range []func(poll.Poller, wtf8.String) string{wtf8.ToValidUTF8, wtf8.ToClonedValidUTF8} {
		var polls int
		p := poll.Func(func() { polls++ })
		var got string
		if n := testing.AllocsPerRun(30, func() { polls = 0; got = convert(p, s) }); n != 1 {
			t.Errorf("allocations = %v, want one output buffer", n)
		}
		if len(got) != len(s) || polls < 5 {
			t.Errorf("converted %d bytes with %d polls", len(got), polls)
		}
	}
}

var backedSink wtf8.BackedString

func TestBackedStringSliceAndAllocs(t *testing.T) {
	// Small or threshold substrings of a large backing detach immediately.
	parent := strings.Repeat("a", 16384)
	bs := wtf8.OwnedBackedString(parent)

	small := bs.Slice(nil, 0, 4096)
	if !small.IsDetached() || small.Backing != 4096 || len(small.Str) != 4096 {
		t.Errorf("Slice(0, 4096) = {len=%d, backing=%d}, want detached 4096", len(small.Str), small.Backing)
	}
	if unsafe.StringData(small.Str) == unsafe.StringData(parent) {
		t.Error("Slice(0, 4096) still aliases 16384-byte parent")
	}

	// Large substring (> 4096 and > backing/4) stays shared and preserves backing.
	large := bs.Slice(nil, 0, 8192)
	if large.IsDetached() || large.Backing != 16384 || len(large.Str) != 8192 {
		t.Errorf("Slice(0, 8192) = {len=%d, backing=%d}, want shared len=8192 backing=16384", len(large.Str), large.Backing)
	}
	if unsafe.StringData(large.Str) != unsafe.StringData(parent) {
		t.Error("Slice(0, 8192) unexpectedly detached")
	}

	// Chained Sub from shared large slice detaches when <= 4096 or <= backing/4.
	chained := large.Sub(nil, large.Str[:4096])
	if !chained.IsDetached() || chained.Backing != 4096 {
		t.Errorf("chained Sub(4096) = {len=%d, backing=%d}, want detached 4096", len(chained.Str), chained.Backing)
	}
	if unsafe.StringData(chained.Str) == unsafe.StringData(parent) {
		t.Error("chained Sub(4096) still aliases 16384-byte parent")
	}

	// Already-detached strings incur 0 allocations on full Slice/Sub/NewBackedString.
	detached := wtf8.OwnedBackedString(strings.Repeat("b", 128))
	if n := testing.AllocsPerRun(100, func() {
		backedSink = detached.Slice(nil, 0, len(detached.Str))
	}); n != 0 {
		t.Errorf("Slice(full) on detached string allocs = %v, want 0", n)
	}
	if n := testing.AllocsPerRun(100, func() {
		backedSink = detached.Slice(nil, 0, 64)
	}); n != 0 {
		t.Errorf("Slice(64B) on small detached string allocs = %v, want 0", n)
	}
	if n := testing.AllocsPerRun(100, func() {
		backedSink = wtf8.NewBackedString(nil, parent, len(parent))
	}); n != 0 {
		t.Errorf("NewBackedString(full large) allocs = %v, want 0", n)
	}
}

type recordingPoller struct {
	polls   int
	charged int
}

func (p *recordingPoller) Poll() {
	p.polls++
}

func (p *recordingPoller) ChargeAlloc(bytes int) {
	p.charged += bytes
}

func TestSlicePoll(t *testing.T) {
	// Sub-chunk surrogate-splitting slice charges BeforeAllocBytes when >= WorkThreshold.
	subStr := wtf8.String("😀" + strings.Repeat("a", 4096) + "😀")
	a := wtf8.Seek(subStr, wtf8.Pos{}, 1)
	b := wtf8.Seek(subStr, a, 2+4096+1)
	var rp recordingPoller
	got, cloned := wtf8.Slice(&rp, subStr, a, b)
	if !cloned {
		t.Error("sub-chunk surrogate-splitting Slice: cloned = false, want true")
	}
	if !wtf8.IsCanonical(got) {
		t.Error("sub-chunk surrogate-splitting Slice: result is not canonical")
	}
	wantSub := wtf8.String("\xed\xb8\x80" + strings.Repeat("a", 4096) + "\xed\xa0\xbd")
	if got != wantSub {
		t.Errorf("sub-chunk Slice mismatch: len=%d, want len=%d", len(got), len(wantSub))
	}
	if rp.polls != 0 || rp.charged != len(wantSub) {
		t.Errorf("sub-chunk Slice poll/charge = (%d, %d), want (0, %d)", rp.polls, rp.charged, len(wantSub))
	}

	// Large surrogate-splitting slice polls before allocating and between 64 KiB chunks.
	const chunk = 1 << 16
	largeMid := strings.Repeat("b", 2*chunk+17)
	largeStr := wtf8.String("😀" + largeMid + "😀")
	la := wtf8.Seek(largeStr, wtf8.Pos{}, 1)
	lb := wtf8.Seek(largeStr, la, 2+len(largeMid)+1)
	var lrp recordingPoller
	lgot, lcloned := wtf8.Slice(&lrp, largeStr, la, lb)
	if !lcloned {
		t.Error("large surrogate-splitting Slice: cloned = false, want true")
	}
	if !wtf8.IsCanonical(lgot) {
		t.Error("large surrogate-splitting Slice: result is not canonical")
	}
	wantLarge := wtf8.String("\xed\xb8\x80" + largeMid + "\xed\xa0\xbd")
	if lgot != wantLarge {
		t.Errorf("large Slice mismatch: len=%d, want len=%d", len(lgot), len(wantLarge))
	}
	// 1 poll before Grow + 2 polls between chunks of 2*chunk+17 bytes = 3 polls.
	if lrp.polls != 3 {
		t.Errorf("large Slice polls = %d, want 3", lrp.polls)
	}
}

func TestStringBuilderGrowthPollCharge(t *testing.T) {
	t.Run("WriteBackedString", func(t *testing.T) {
		var b strings.Builder
		var rp recordingPoller
		chunk := wtf8.OwnedBackedString(strings.Repeat("a", 8192))
		for range 16 {
			wtf8.WriteBackedString(&rp, &b, chunk)
		}
		if rp.polls == 0 && rp.charged < b.Cap() {
			t.Errorf("WriteBackedString polls=%d charged=%d, want polls > 0 or charged >= %d", rp.polls, rp.charged, b.Cap())
		}
	})

	t.Run("ToLowerASCII", func(t *testing.T) {
		in := wtf8.String(strings.Repeat("A", poll.Interval*2+17))
		var rp recordingPoller
		got := wtf8.ToLowerASCII(&rp, in)
		if len(got) != len(in) || got[0] != 'a' || got[len(got)-1] != 'a' {
			t.Fatalf("ToLowerASCII unexpected result len=%d", len(got))
		}
		if rp.polls < 2 {
			t.Errorf("ToLowerASCII polls = %d, want >= 2", rp.polls)
		}
	})

	t.Run("FromValidUTF8Backed", func(t *testing.T) {
		// Sub-chunk invalid UTF-8 expands 1 byte -> 3 bytes and must charge growth.
		subInvalid := strings.Repeat("\xff", 4096)
		var subRP recordingPoller
		subOut := wtf8.FromValidUTF8Backed(&subRP, subInvalid)
		if len(subOut.Str) == 0 {
			t.Fatal("FromValidUTF8Backed sub-chunk returned empty string")
		}
		if subRP.charged < 4096 {
			t.Errorf("FromValidUTF8Backed sub-chunk charged = %d, want >= 4096", subRP.charged)
		}

		// Multi-chunk invalid UTF-8 must poll while growing the builder.
		bigInvalid := strings.Repeat("a\xff", poll.Interval)
		var bigRP recordingPoller
		bigOut := wtf8.FromValidUTF8Backed(&bigRP, bigInvalid)
		if len(bigOut.Str) == 0 {
			t.Fatal("FromValidUTF8Backed large returned empty string")
		}
		if bigRP.polls < 2 {
			t.Errorf("FromValidUTF8Backed large polls = %d, want >= 2", bigRP.polls)
		}
	})

	t.Run("BufferString", func(t *testing.T) {
		var buf wtf8.Buffer
		buf.WriteString(nil, wtf8.String(strings.Repeat("x", poll.Chunk+1024)))
		var rp recordingPoller
		got := buf.String(&rp)
		if len(got) != poll.Chunk+1024 {
			t.Fatalf("Buffer.String len = %d, want %d", len(got), poll.Chunk+1024)
		}
		// Grow polls once for > poll.Interval, and Write chunks at poll.Interval.
		if rp.polls < 2 {
			t.Errorf("Buffer.String polls = %d, want >= 2", rp.polls)
		}
	})

	t.Run("CloneLarge", func(t *testing.T) {
		in := wtf8.String(strings.Repeat("z", poll.Chunk+1024))
		var rp recordingPoller
		got := wtf8.Clone(&rp, in)
		if len(got) != len(in) {
			t.Fatalf("Clone len = %d, want %d", len(got), len(in))
		}
		if rp.polls < 2 {
			t.Errorf("Clone large polls = %d, want >= 2", rp.polls)
		}
	})
}

func TestMapWellFormedResidualWork(t *testing.T) {
	const (
		runs  = 4000
		calls = 32
	)
	in := wtf8.String(strings.Repeat("\xed\xa0\x80", runs))

	var rp recordingPoller
	for range calls {
		got := wtf8.MapWellFormed(&rp, in, func(_ poll.Poller, s string) string { return s })
		if len(got) != len(in) {
			t.Errorf("MapWellFormed len = %d, want %d", len(got), len(in))
		}
	}
	if rp.charged < calls*runs {
		t.Errorf("MapWellFormed charged = %d, want >= %d", rp.charged, calls*runs)
	}

	var rpLimited recordingPoller
	for range calls {
		got, ok := wtf8.MapWellFormedLimited(&rpLimited, in, len(in), func(_ poll.Poller, s string, _ int) (wtf8.BackedString, bool) {
			return wtf8.OwnedBackedString(s), true
		})
		if !ok || len(got.Str) != len(in) {
			t.Errorf("MapWellFormedLimited = (%d, %v), want (%d, true)", len(got.Str), ok, len(in))
		}
	}
	if rpLimited.charged < calls*runs {
		t.Errorf("MapWellFormedLimited charged = %d, want >= %d", rpLimited.charged, calls*runs)
	}

	// Early limit overflow must still flush accumulated steps.
	const halfRuns = runs / 2
	var rpOverflow recordingPoller
	for range calls {
		_, ok := wtf8.MapWellFormedLimited(&rpOverflow, in, halfRuns*3, func(_ poll.Poller, s string, _ int) (wtf8.BackedString, bool) {
			return wtf8.OwnedBackedString(s), true
		})
		if ok {
			t.Errorf("MapWellFormedLimited overflow returned ok = true, want false")
		}
	}
	if rpOverflow.charged < calls*halfRuns {
		t.Errorf("MapWellFormedLimited overflow charged = %d, want >= %d", rpOverflow.charged, calls*halfRuns)
	}
}

func TestMapWellFormedNonSurrogateEDPolls(t *testing.T) {
	// U+D000 encodes as ED 80 80 (0xED followed by < 0xA0). Repeating it just below pollChunk
	// must still poll every pollChunk scanned bytes.
	seg := strings.Repeat("a", poll.Interval-4) + "\uD000"
	in := wtf8.String(strings.Repeat(seg, 8))

	var rp recordingPoller
	got := wtf8.MapWellFormed(&rp, in, func(_ poll.Poller, s string) string { return s })
	if len(got) != len(in) {
		t.Fatalf("MapWellFormed len = %d, want %d", len(got), len(in))
	}
	if rp.polls < 7 {
		t.Errorf("MapWellFormed polls = %d, want >= 7", rp.polls)
	}
}

func TestEqualFirstChunkMismatchPolls(t *testing.T) {
	base := strings.Repeat("a", poll.Interval+16)
	mismatchStart := "b" + base[1:]
	mismatchEnd := base[:poll.Interval-1] + "b" + base[poll.Interval:]

	for _, tc := range []struct {
		name string
		b    string
	}{
		{
			name: "first_byte",
			b:    mismatchStart,
		},
		{
			name: "last_byte_of_first_chunk",
			b:    mismatchEnd,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rp recordingPoller
			if wtf8.Equal(&rp, base, tc.b) {
				t.Errorf("Equal = true, want false")
			}
			if rp.polls < 1 {
				t.Errorf("Equal polls = %d, want >= 1", rp.polls)
			}
		})
	}
}

func TestAppendJoinedPairPolls(t *testing.T) {
	hi := wtf8.FromUTF16([]uint16{0xD83D})
	lo := wtf8.FromUTF16([]uint16{0xDE00})
	emoji := wtf8.FromUTF16([]uint16{0xD83D, 0xDE00})
	tail := strings.Repeat("x", 3*poll.Interval)
	dst := make([]byte, 0, len(hi)+len(lo)+len(tail))
	dst = append(dst, hi...)

	var rp recordingPoller
	dst = wtf8.AppendJoinedPair(&rp, dst, lo+wtf8.String(tail))
	if got, want := wtf8.String(dst), emoji+wtf8.String(tail); got != want {
		t.Errorf("AppendJoinedPair result mismatch: got len %d, want len %d", len(got), len(want))
	}
	if rp.polls < 2 {
		t.Errorf("AppendJoinedPair polls = %d, want >= 2", rp.polls)
	}
}

func TestDisplayUTF8InvalidBytes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "invalid_byte",
			in:   "bad\xffname.js",
			want: "bad\uFFFDname.js",
		},
		{
			name: "invalid_continuation_and_overlong",
			in:   "a\x80\x81b\xc0\xafc",
			want: "a\uFFFDb\uFFFDc",
		},
		{
			name: "truncated_multibyte",
			in:   "prefix\xe2\x82",
			want: "prefix\uFFFD",
		},
		{
			name: "adjacent_lone_surrogates",
			in:   string(wtf8.FromUTF16([]uint16{0xD800, 0xD801})),
			want: "\uFFFD\uFFFD",
		},
		{
			name: "mixed_surrogate_and_invalid_byte",
			in:   string(wtf8.FromUTF16([]uint16{0xD800})) + "\xff",
			want: "\uFFFD\uFFFD",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := wtf8.DisplayUTF8(tc.in)
			if !utf8.ValidString(got) {
				t.Errorf("DisplayUTF8(%x) = %q is not valid UTF-8", tc.in, got)
			}
			if got != tc.want {
				t.Errorf("DisplayUTF8(%x) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	t.Run("truncation_with_invalid_bytes", func(t *testing.T) {
		longInvalid := strings.Repeat("\x80", 2048)
		got := wtf8.DisplayUTF8(longInvalid)
		if !utf8.ValidString(got) {
			t.Errorf("DisplayUTF8(longInvalid) is not valid UTF-8: %q", got)
		}
		if !strings.HasSuffix(got, "...") {
			t.Errorf("DisplayUTF8(longInvalid) = %q, want suffix ...", got)
		}

		longMixed := strings.Repeat("a", 1018) + "é\xff" + strings.Repeat("b", 100)
		gotMixed := wtf8.DisplayUTF8(longMixed)
		if !utf8.ValidString(gotMixed) {
			t.Errorf("DisplayUTF8(longMixed) is not valid UTF-8: %q", gotMixed)
		}
		if !strings.HasSuffix(gotMixed, "...") {
			t.Errorf("DisplayUTF8(longMixed) = %q, want suffix ...", gotMixed)
		}
	})
}

func TestBoundedValidateBoundaryCases(t *testing.T) {
	t.Parallel()

	// 49,152 B of valid 3-byte Hangul (16,384 0xED bytes) fits within a single poll.Interval.
	hangul := wtf8.String(strings.Repeat("가", 16384))
	if !wtf8.IsWellFormed(poll.Bounded, hangul) {
		t.Error("IsWellFormed(Bounded, hangul) = false, want true")
	}

	// Slice with an exact 65,536-byte middle section and split surrogate endpoints.
	var sb strings.Builder
	sb.WriteString("\U0001F600")
	sb.WriteString(strings.Repeat("a", poll.Interval))
	sb.WriteString("\U0001F600")
	s := wtf8.String(sb.String())
	a := wtf8.Pos{Unit: 1, Byte: 0, Low: true}
	b := wtf8.Pos{Unit: 2 + poll.Interval + 1, Byte: 4 + poll.Interval, Low: true}
	got, ok := wtf8.Slice(poll.Noop{}, s, a, b)
	if !ok || len(got) != 3+poll.Interval+3 {
		t.Errorf("Slice(64 KiB mid) = (len %d, %t), want (len %d, true)", len(got), ok, 3+poll.Interval+3)
	}

	// FromUTF16 with > 65,536 code units must not panic under -tags=ekumavalidate.
	units := make([]uint16, poll.Interval+10)
	for i := range units {
		units[i] = 'a'
	}
	if out := wtf8.FromUTF16(units); len(out) != len(units) {
		t.Errorf("FromUTF16 len = %d, want %d", len(out), len(units))
	}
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

func TestSubIntervalWorkCharging(t *testing.T) {
	const (
		n    = 8 * 1024
		reps = poll.Interval/n + 2
	)
	ascii := wtf8.String(strings.Repeat("a", n))
	asciiWithZ := wtf8.String(strings.Repeat("a", n-1) + "z")
	nonASCII := strings.Repeat("é", n/2)
	asciiBytes := []byte(ascii)

	for _, tc := range []struct {
		name string
		run  func(p poll.Poller)
	}{
		{
			name: "Len",
			run: func(p poll.Poller) {
				if got := wtf8.Len(p, ascii); got != n {
					t.Errorf("Len = %d, want %d", got, n)
				}
			},
		},
		{
			name: "ToLowerASCII_identity",
			run: func(p poll.Poller) {
				if got := wtf8.ToLowerASCII(p, ascii); got != ascii {
					t.Errorf("ToLowerASCII mismatch")
				}
			},
		},
		{
			name: "Equal",
			run: func(p poll.Poller) {
				if !wtf8.Equal(p, ascii, ascii) {
					t.Error("Equal = false, want true")
				}
			},
		},
		{
			name: "Compare",
			run: func(p poll.Poller) {
				if got := wtf8.Compare(p, ascii, ascii); got != 0 {
					t.Errorf("Compare = %d, want 0", got)
				}
			},
		},
		{
			name: "IsWellFormed",
			run: func(p poll.Poller) {
				if !wtf8.IsWellFormed(p, ascii) {
					t.Error("IsWellFormed = false, want true")
				}
			},
		},
		{
			name: "ToValidUTF8_identity",
			run: func(p poll.Poller) {
				if got := wtf8.ToValidUTF8(p, ascii); len(got) != n {
					t.Errorf("ToValidUTF8 len = %d, want %d", len(got), n)
				}
			},
		},
		{
			name: "FromValidUTF8Backed_nonASCII",
			run: func(p poll.Poller) {
				if got := wtf8.FromValidUTF8Backed(p, nonASCII); len(got.Str) != len(nonASCII) {
					t.Errorf("FromValidUTF8Backed len = %d, want %d", len(got.Str), len(nonASCII))
				}
			},
		},
		{
			name: "IndexByte_notFound",
			run: func(p poll.Poller) {
				if got := wtf8.IndexByte(p, ascii, 'z'); got != -1 {
					t.Errorf("IndexByte = %d, want -1", got)
				}
			},
		},
		{
			name: "IndexByte_match",
			run: func(p poll.Poller) {
				if got := wtf8.IndexByte(p, asciiWithZ, 'z'); got != n-1 {
					t.Errorf("IndexByte = %d, want %d", got, n-1)
				}
			},
		},
		{
			name: "ASCIIString",
			run: func(p poll.Poller) {
				if _, ok := wtf8.ASCIIString(p, ascii, 0); !ok {
					t.Error("ASCIIString = false, want true")
				}
			},
		},
		{
			name: "Chunks",
			run: func(p poll.Poller) {
				for range wtf8.Chunks(p, ascii, poll.Interval) {
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dp debtPoller
			for range reps {
				tc.run(&dp)
			}
			if dp.polls == 0 {
				t.Errorf("%s: polls = 0 after %d sub-interval calls, want > 0", tc.name, reps)
			}
		})
	}

	t.Run("Buffer_WriteString_reused", func(t *testing.T) {
		var buf wtf8.Buffer
		buf.Grow(nil, n)
		initCap := buf.Cap()
		var dp debtPoller
		for range reps {
			buf.Reset()
			buf.WriteString(&dp, ascii)
		}
		if buf.Cap() != initCap {
			t.Errorf("Buffer.Cap() grew from %d to %d", initCap, buf.Cap())
		}
		if dp.polls == 0 {
			t.Errorf("Buffer.WriteString polls = 0 after %d reused writes, want > 0", reps)
		}
	})

	t.Run("Buffer_WriteStringBytes_reused", func(t *testing.T) {
		var buf wtf8.Buffer
		buf.Grow(nil, n)
		initCap := buf.Cap()
		var dp debtPoller
		for range reps {
			buf.Reset()
			buf.WriteStringBytes(&dp, asciiBytes)
		}
		if buf.Cap() != initCap {
			t.Errorf("Buffer.Cap() grew from %d to %d", initCap, buf.Cap())
		}
		if dp.polls == 0 {
			t.Errorf("Buffer.WriteStringBytes polls = 0 after %d reused writes, want > 0", reps)
		}
	})
}

func TestChunk0EarlyExitWorkCharging(t *testing.T) {
	const (
		total  = 3 * poll.Interval
		offset = 32 * 1024
		reps   = poll.Interval/offset + 2
	)
	base := strings.Repeat("a", total)
	multiASCII := wtf8.String(base)
	multiNonASCII := wtf8.String(base[:offset] + "é" + base[offset+2:])
	multiDiff := wtf8.String(base[:offset] + "b" + base[offset+1:])
	multiMatch := wtf8.String(base[:offset] + "z" + base[offset+1:])
	multiLoneSurr := wtf8.String(base[:offset] + "\xed\xa0\x80" + base[offset+3:])
	subLoneSurr := wtf8.String(base[:offset] + "\xed\xa0\x80" + base[:offset])

	for _, tc := range []struct {
		name string
		run  func(p poll.Poller)
	}{
		{
			name: "Chunks_break",
			run: func(p poll.Poller) {
				for range wtf8.Chunks(p, multiASCII, poll.Interval) {
					break
				}
			},
		},
		{
			name: "ASCIIString_nonASCII",
			run: func(p poll.Poller) {
				if _, ok := wtf8.ASCIIString(p, multiNonASCII, 0); ok {
					t.Error("ASCIIString = true, want false")
				}
			},
		},
		{
			name: "Compare_mismatch",
			run: func(p poll.Poller) {
				if got := wtf8.Compare(p, multiASCII, multiDiff); got >= 0 {
					t.Errorf("Compare = %d, want < 0", got)
				}
			},
		},
		{
			name: "IndexByte_match",
			run: func(p poll.Poller) {
				if got := wtf8.IndexByte(p, multiMatch, 'z'); got != offset {
					t.Errorf("IndexByte = %d, want %d", got, offset)
				}
			},
		},
		{
			name: "IsWellFormed_loneSurrogate",
			run: func(p poll.Poller) {
				if wtf8.IsWellFormed(p, multiLoneSurr) {
					t.Error("IsWellFormed = true, want false")
				}
			},
		},
		{
			name: "ToValidUTF8_subChunkLoneSurrogate",
			run: func(p poll.Poller) {
				if got := wtf8.ToValidUTF8(p, subLoneSurr); len(got) != len(subLoneSurr) {
					t.Errorf("ToValidUTF8 len = %d, want %d", len(got), len(subLoneSurr))
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dp debtPoller
			for range reps {
				tc.run(&dp)
			}
			if dp.polls == 0 {
				t.Errorf("%s: polls = 0 after %d chunk-0 early-exit calls, want > 0", tc.name, reps)
			}
		})
	}
}
