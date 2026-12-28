// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package srcpos_test

import (
	"math"
	"runtime"
	"strings"
	"testing"
	"unsafe"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/srcpos"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestPosition(t *testing.T) {
	type position struct {
		offset int32
		line   int
		column int
	}
	for _, tc := range []struct {
		name      string
		src       wtf8.String
		positions []position
	}{
		{
			// U+2014 shares its first two bytes with U+2028 and U+2029.
			name: "LF only",
			src:  "é—\nx\n",
			positions: []position{
				{offset: 0, line: 1, column: 1},
				{offset: 2, line: 1, column: 2},
				{offset: 5, line: 1, column: 3},
				{offset: 6, line: 2, column: 1},
				{offset: 8, line: 3, column: 1},
			},
		},
		{
			name: "LS and PS without CR",
			src:  "a b \nc",
			positions: []position{
				{offset: 1, line: 1, column: 2},
				{offset: 4, line: 2, column: 1},
				{offset: 5, line: 2, column: 2},
				{offset: 8, line: 3, column: 1},
				{offset: 9, line: 4, column: 1},
				{offset: 10, line: 4, column: 2},
			},
		},
		{
			name: "CRLF mid-offset",
			src:  "ab\r\ncd",
			positions: []position{
				{offset: 2, line: 1, column: 3},
				{offset: 3, line: 1, column: 4},
				{offset: 4, line: 2, column: 1},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := srcpos.NewTable(tc.src)
			for _, p := range tc.positions {
				if line, column := srcpos.Position(nil, tc.src, int(p.offset)); line != p.line || column != p.column {
					t.Errorf("Position(%d): got %d:%d, want %d:%d", p.offset, line, column, p.line, p.column)
				}
				if line, column := lines.Position(nil, p.offset); line != p.line || column != p.column {
					t.Errorf("Table.Position(%d): got %d:%d, want %d:%d", p.offset, line, column, p.line, p.column)
				}
			}
		})
	}
}

func TestTable(t *testing.T) {
	long := wtf8.String(strings.Repeat("aé𝒜", 200))
	longASCII := wtf8.String(strings.Repeat("abc", 400))
	for _, tc := range []struct {
		name string
		src  wtf8.String
	}{
		{
			name: "CR and non-ASCII",
			src:  "a\r\nbé\rc d " + long + "\n" + long + "\r\n\r\nz",
		},
		{
			name: "ASCII",
			src:  "a\nb c " + longASCII + "\n" + longASCII + "\n\nz",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var offsets []int
			for i := range tc.src {
				offsets = append(offsets, i)
			}
			offsets = append(offsets, len(tc.src))

			lines := srcpos.NewTable(tc.src)
			for _, o := range offsets {
				wantLine, wantColumn := srcpos.Position(nil, tc.src, o)
				if line, column := lines.Position(nil, int32(o)); line != wantLine || column != wantColumn {
					t.Errorf("Table.Position(%d): got %d:%d, want %d:%d", o, line, column, wantLine, wantColumn)
				}
			}
		})
	}
}

func TestSourceLineASCIIAndSeparators(t *testing.T) {
	testCases := []struct {
		name     string
		src      wtf8.String
		offset   int32
		wantText wtf8.String
		wantLine int
		wantCol  int
	}{
		{
			name:     "ASCII LF",
			src:      "first\nsecond\nthird",
			offset:   8,
			wantText: "second",
			wantLine: 2,
			wantCol:  3,
		},
		{
			name:     "ASCII CRLF",
			src:      "first\r\nsecond\r\nthird",
			offset:   9,
			wantText: "second",
			wantLine: 2,
			wantCol:  3,
		},
		{
			name:     "non-ASCII LS and PS",
			src:      "a\u2028é\u2029z",
			offset:   4,
			wantText: "é",
			wantLine: 2,
			wantCol:  1,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tbl := srcpos.NewTable(tc.src)
			text, line, col := tbl.SourceLine(nil, tc.offset)
			if wtf8.String(text.Str) != tc.wantText || line != tc.wantLine || col != tc.wantCol {
				t.Errorf("SourceLine(%d): got (%q, %d, %d), want (%q, %d, %d)", tc.offset, text.Str, line, col, tc.wantText, tc.wantLine, tc.wantCol)
			}
		})
	}
}

func TestTablePollInterruptAndRetry(t *testing.T) {
	type stop struct{}
	src := wtf8.String(strings.Repeat("é", 40000) + "\n" + strings.Repeat("a", 40000))
	tbl := srcpos.NewTable(src)
	var stopped bool
	func() {
		defer func() {
			if _, ok := recover().(stop); ok {
				stopped = true
			}
		}()
		tbl.Position(poll.Func(func() { panic(stop{}) }), int32(len(src)-1))
	}()
	if !stopped {
		t.Fatalf("PositionPoll did not invoke poll on long source")
	}
	// A subsequent unpolled call must still succeed after the interrupted initialization.
	line, col := tbl.Position(nil, int32(len(src)-1))
	if line != 2 || col != 40000 {
		t.Errorf("Position after interrupted init: got (%d, %d), want (2, 40000)", line, col)
	}
	text, sline, scol := tbl.SourceLine(nil, int32(len(src)-1))
	if len(text.Str) != 40000 || sline != 2 || scol != 40000 {
		t.Errorf("SourceLine after interrupted init: got (len=%d, %d, %d), want (len=40000, 2, 40000)", len(text.Str), sline, scol)
	}
}

func TestPositionPoll(t *testing.T) {
	type stop struct{}
	for _, tc := range []struct {
		name string
		src  wtf8.String
	}{
		{
			name: "multi-line",
			src:  wtf8.String(strings.Repeat("a\n", 100000)),
		},
		{
			name: "single-line non-ASCII",
			src:  wtf8.String(strings.Repeat("é", 100000)),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var polls int
			line, col := srcpos.Position(poll.Func(func() {
				polls++
			}), tc.src, len(tc.src)-1)
			wantLine, wantCol := srcpos.Position(nil, tc.src, len(tc.src)-1)
			if line != wantLine || col != wantCol {
				t.Errorf("PositionPoll = (%d, %d), want (%d, %d)", line, col, wantLine, wantCol)
			}
			if polls == 0 {
				t.Errorf("PositionPoll did not invoke poll")
			}

			var stopped bool
			func() {
				defer func() {
					if _, ok := recover().(stop); ok {
						stopped = true
					}
				}()
				_, _ = srcpos.Position(poll.Func(func() {
					panic(stop{})
				}), tc.src, len(tc.src)-1)
			}()
			if !stopped {
				t.Errorf("PositionPoll did not propagate poll panic")
			}
		})
	}
}

func TestSubTablePositionsAndSourceLine(t *testing.T) {
	prefix := strings.Repeat("// pad line\r\n", 400)
	middle := "const α = '😀';\r\nfunction f() { return '😀' + x; }\u2028const β = 2;\u2029"
	suffix := strings.Repeat("// tail line\n", 400)
	full := wtf8.String(prefix + middle + suffix)
	start := int32(len(prefix) + len("const α = '😀';\r\n"))
	end := start + int32(len("function f() { return '😀' + x; }"))

	parent := srcpos.NewTable(full)
	sub, slice, ok := parent.SubTable(nil, start, end, len(full)/2)
	if !ok {
		t.Fatal("SubTable returned ok=false, want true")
	}
	if got, want := wtf8.String(slice.Str), full[start:end]; got != want {
		t.Errorf("SubTable slice = %q, want %q", got, want)
	}
	for off := start; off <= end; off++ {
		if off < int32(len(full)) && (full[off]&0xc0) == 0x80 {
			continue
		}
		gotLine, gotCol := sub.Position(nil, off)
		wantLine, wantCol := parent.Position(nil, off)
		if gotLine != wantLine || gotCol != wantCol {
			t.Errorf("Position(%d) = (%d, %d), want (%d, %d)", off, gotLine, gotCol, wantLine, wantCol)
		}
		gotText, gotSLine, gotSCol := sub.SourceLine(nil, off)
		wantText, wantSLine, wantSCol := parent.SourceLine(nil, off)
		if gotText.Str != wantText.Str || gotSLine != wantSLine || gotSCol != wantSCol {
			t.Errorf("SourceLine(%d) = (%q, %d, %d), want (%q, %d, %d)", off, gotText.Str, gotSLine, gotSCol, wantText.Str, wantSLine, wantSCol)
		}
	}

	// Verify maxLen rejects oversized windows.
	if _, _, ok := parent.SubTable(nil, start, end, 4); ok {
		t.Error("SubTable succeeded despite maxLen=4")
	}

	// Verify the detached table does not retain the parent source string.
	var kept *srcpos.Table
	wParent := func() weak.Pointer[byte] {
		s := strings.Repeat("// pad\n", 1000) + "function g() { return 1; }\n" + strings.Repeat("// tail\n", 1000)
		p := srcpos.NewTable(wtf8.String(s))
		off := int32(strings.Index(s, "function g"))
		subTable, _, ok := p.SubTable(nil, off, off+int32(len("function g() { return 1; }")), len(s)/2)
		if !ok {
			t.Fatal("SubTable returned ok=false")
		}
		kept = subTable
		return weak.Make(unsafe.StringData(s))
	}()
	for range 5 {
		runtime.GC()
	}
	if wParent.Value() != nil {
		t.Error("detached srcpos.Table retained the parent source")
	}
	runtime.KeepAlive(kept)
}

func TestSubTableClippedSingleLine(t *testing.T) {
	prefix := "const α = '😀';" + strings.Repeat("var x = 'é😀';", 400)
	target := "function f() { return '😀' + y; }"
	suffix := strings.Repeat("var z = 1;", 400)
	full := wtf8.String(prefix + target + suffix)
	start := int32(len(prefix))
	end := start + int32(len(target))

	parent := srcpos.NewTable(full)
	sub, slice, ok := parent.SubTable(nil, start, end, 256)
	if !ok {
		t.Fatal("SubTable returned ok=false on clipped single-line span")
	}
	if got, want := wtf8.String(slice.Str), full[start:end]; got != want {
		t.Errorf("SubTable slice = %q, want %q", got, want)
	}
	if sub.SourceLen() > 256 {
		t.Errorf("sub.SourceLen() = %d, want <= 256", sub.SourceLen())
	}

	for off := start; off <= end; off++ {
		if off < int32(len(full)) && (full[off]&0xc0) == 0x80 {
			continue
		}
		gotLine, gotCol := sub.Position(nil, off)
		wantLine, wantCol := parent.Position(nil, off)
		if gotLine != wantLine || gotCol != wantCol {
			t.Errorf("Position(%d) = (%d, %d), want (%d, %d)", off, gotLine, gotCol, wantLine, wantCol)
		}
		gotText, gotSLine, gotSCol := sub.SourceLine(nil, off)
		_, wantSLine, wantSCol := parent.SourceLine(nil, off)
		if gotText.Str != "" {
			t.Errorf("clipped SourceLine(%d) text = %q, want empty", off, gotText.Str)
		}
		if gotSLine != wantSLine || gotSCol != wantSCol {
			t.Errorf("SourceLine(%d) = (%d, %d), want (%d, %d)", off, gotSLine, gotSCol, wantSLine, wantSCol)
		}
	}

	// Verify nested SubTable on an already-clipped Table preserves exact columns.
	innerStart := start + int32(strings.Index(target, "return"))
	innerEnd := innerStart + int32(len("return '😀'"))
	inner, innerSlice, ok := sub.SubTable(nil, innerStart, innerEnd, 32)
	if !ok {
		t.Fatal("nested SubTable returned ok=false")
	}
	if got, want := wtf8.String(innerSlice.Str), full[innerStart:innerEnd]; got != want {
		t.Errorf("nested SubTable slice = %q, want %q", got, want)
	}
	gotLine, gotCol := inner.Position(nil, innerStart)
	wantLine, wantCol := parent.Position(nil, innerStart)
	if gotLine != wantLine || gotCol != wantCol {
		t.Errorf("nested Position(%d) = (%d, %d), want (%d, %d)", innerStart, gotLine, gotCol, wantLine, wantCol)
	}
	_, gotSLine, gotSCol := inner.SourceLine(nil, innerStart)
	_, wantSLine, wantSCol := parent.SourceLine(nil, innerStart)
	if gotSLine != wantSLine || gotSCol != wantSCol {
		t.Errorf("nested SourceLine(%d) = (%d, %d), want (%d, %d)", innerStart, gotSLine, gotSCol, wantSLine, wantSCol)
	}

	// Negative offset on a SubTable with positive baseOffset must clamp to 0 without int32 underflow.
	if got := sub.Slice(nil, math.MinInt32, start+8); wtf8.String(got.Str) != full[start:start+8] {
		t.Errorf("Slice(MinInt32) = %q, want %q", got.Str, full[start:start+8])
	}
	if line, col := sub.Position(nil, math.MinInt32); line != wantLine || col != wantCol {
		// math.MinInt32 clamps to the start of sub, matching parent.Position(start).
		pLine, pCol := parent.Position(nil, start)
		if line != pLine || col != pCol {
			t.Errorf("Position(MinInt32) = (%d, %d), want (%d, %d)", line, col, pLine, pCol)
		}
	}

	// Verify the clipped table does not retain the parent single-line source.
	var kept *srcpos.Table
	wParent := func() weak.Pointer[byte] {
		s := strings.Repeat("/*pad*/", 2000) + "function g() { return 1; }" + strings.Repeat("/*tail*/", 2000)
		p := srcpos.NewTable(wtf8.String(s))
		off := int32(strings.Index(s, "function g"))
		subTable, _, ok := p.SubTable(nil, off, off+int32(len("function g() { return 1; }")), 128)
		if !ok {
			t.Fatal("SubTable returned ok=false")
		}
		kept = subTable
		return weak.Make(unsafe.StringData(s))
	}()
	for range 5 {
		runtime.GC()
	}
	if wParent.Value() != nil {
		t.Error("clipped srcpos.Table retained the parent single-line source")
	}
	runtime.KeepAlive(kept)
}

func TestSubTableAtEOF(t *testing.T) {
	src := wtf8.String("line1\n" + strings.Repeat("a", 64))
	tbl := srcpos.NewTable(src)
	end := int32(len(src))
	for _, start := range []int32{end, end + 10} {
		sub, slice, ok := tbl.SubTable(nil, start, start, 16)
		if !ok {
			t.Errorf("SubTable(%d, %d) returned ok=false, want true", start, start)
			continue
		}
		if slice.Str != "" {
			t.Errorf("SubTable(%d, %d) slice = %q, want empty", start, start, slice.Str)
		}
		if sub == nil {
			t.Errorf("SubTable(%d, %d) returned nil table", start, start)
		}
	}
}

func TestSubTableClipsOversizedLineInMultiLineScript(t *testing.T) {
	linePrefix := strings.Repeat("var a=1;", 4000)
	target := "function f() { return '😀' + x; }"
	lineSuffix := strings.Repeat("var b=2;", 4000)
	normalLine := "function g() { return 2; }\n"
	tail := strings.Repeat("// tail line\n", 10000)
	full := wtf8.String(linePrefix + target + lineSuffix + "\n" + normalLine + tail)

	parent := srcpos.NewTable(full)

	// Tiny span on a huge line in a multi-line script must clip to the span instead of retaining the huge line.
	start := int32(len(linePrefix))
	end := start + int32(len(target))
	sub, slice, ok := parent.SubTable(nil, start, end, len(full)/2)
	if !ok {
		t.Fatal("SubTable returned ok=false on huge line")
	}
	if got, want := wtf8.String(slice.Str), full[start:end]; got != want {
		t.Errorf("SubTable slice = %q, want %q", got, want)
	}
	if sub.SourceLen() > 2*len(target) {
		t.Errorf("sub.SourceLen() = %d, want <= %d", sub.SourceLen(), 2*len(target))
	}
	for off := start; off <= end; off++ {
		if off < int32(len(full)) && (full[off]&0xc0) == 0x80 {
			continue
		}
		gotLine, gotCol := sub.Position(nil, off)
		wantLine, wantCol := parent.Position(nil, off)
		if gotLine != wantLine || gotCol != wantCol {
			t.Errorf("Position(%d) = (%d, %d), want (%d, %d)", off, gotLine, gotCol, wantLine, wantCol)
		}
		_, gotSLine, gotSCol := sub.SourceLine(nil, off)
		_, wantSLine, wantSCol := parent.SourceLine(nil, off)
		if gotSLine != wantSLine || gotSCol != wantSCol {
			t.Errorf("SourceLine(%d) pos = (%d, %d), want (%d, %d)", off, gotSLine, gotSCol, wantSLine, wantSCol)
		}
	}

	// Normal-length line in the same script keeps its full source line text.
	gStart := int32(len(linePrefix) + len(target) + len(lineSuffix) + 1)
	gEnd := gStart + int32(len("function g() { return 2; }"))
	gSub, _, ok := parent.SubTable(nil, gStart, gEnd, len(full)/2)
	if !ok {
		t.Fatal("SubTable returned ok=false on normal line")
	}
	gotText, gotLine, gotCol := gSub.SourceLine(nil, gStart)
	wantText, wantLine, wantCol := parent.SourceLine(nil, gStart)
	if gotText.Str != wantText.Str || gotLine != wantLine || gotCol != wantCol {
		t.Errorf("normal line SourceLine = (%q, %d, %d), want (%q, %d, %d)",
			gotText.Str, gotLine, gotCol, wantText.Str, wantLine, wantCol)
	}
	if !wantText.IsDetached() || unsafe.StringData(wantText.Str) == unsafe.StringData(string(full)) {
		t.Error("SourceLine did not detach small line from large source")
	}
}

func BenchmarkTableLocateASCII(b *testing.B) {
	src := wtf8.String(strings.Repeat("var x = foo(bar, baz, 1234567890);\n", 2000))
	mid := int32(len(src) / 2)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		t := srcpos.NewTable(src)
		_, _ = t.Position(nil, mid)
	}
}

type srcposAllocPoller struct {
	debt    int
	polls   int
	charged int
	onPoll  func()
}

func (p *srcposAllocPoller) Poll() {
	p.polls++
	p.debt = 0
	if p.onPoll != nil {
		p.onPoll()
	}
}

func (p *srcposAllocPoller) ChargeAlloc(bytes int) {
	if bytes <= 0 {
		return
	}
	p.charged += bytes
	if bytes >= poll.Interval-p.debt {
		p.Poll()
		return
	}
	p.debt += bytes
}

func TestLineStartsAllocPolling(t *testing.T) {
	t.Parallel()

	// Size from poll.AllocLimit[int32]() so starts growth crosses poll.Interval while
	// total byte length remains below the 64 KiB byte-scan poll interval.
	n := poll.AllocLimit[int32]() + 2

	cases := []struct {
		name string
		src  wtf8.String
	}{
		{
			name: "LFOnly",
			src:  wtf8.String(strings.Repeat("\n", n)),
		},
		{
			name: "General",
			src:  wtf8.String("\r" + strings.Repeat("\n", n)),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/Charged", func(t *testing.T) {
			var p srcposAllocPoller
			tbl := srcpos.NewTable(tc.src)
			line, _ := tbl.Position(&p, int32(len(tc.src)))
			if line < n+1 {
				t.Errorf("line = %d, want >= %d", line, n+1)
			}
			if p.polls == 0 {
				t.Errorf("polls = 0, want > 0 (charged=%d)", p.charged)
			}
			if p.charged == 0 {
				t.Error("charged = 0, want > 0")
			}
		})

		t.Run(tc.name+"/Interrupt", func(t *testing.T) {
			type stop struct{}
			var stopped bool
			func() {
				defer func() {
					if _, ok := recover().(stop); ok {
						stopped = true
					}
				}()
				p := srcposAllocPoller{
					onPoll: func() {
						panic(stop{})
					},
				}
				tbl := srcpos.NewTable(tc.src)
				_, _ = tbl.Position(&p, int32(len(tc.src)))
			}()
			if !stopped {
				t.Errorf("lineStarts(%s) did not interrupt under a 1-poll budget", tc.name)
			}
		})
	}
}

func TestSubChunkCumulativePolling(t *testing.T) {
	t.Parallel()

	const size = poll.Interval / 2
	asciiSrc := wtf8.String(strings.Repeat("a", size-1) + "\n")
	crlfSrc := wtf8.String("\r\n" + strings.Repeat("a", size-2))
	nonASCIISrc := wtf8.String(strings.Repeat("é", size/2))

	t.Run("Position/ASCII", func(t *testing.T) {
		var p srcposAllocPoller
		for range 3 {
			line, col := srcpos.Position(&p, asciiSrc, len(asciiSrc))
			if line != 2 || col != 1 {
				t.Errorf("Position = (%d, %d), want (2, 1)", line, col)
			}
		}
		if p.polls == 0 {
			t.Errorf("polls = 0 after 3 sub-chunk Position calls, want > 0 (charged=%d)", p.charged)
		}
	})

	t.Run("Position/NonASCII", func(t *testing.T) {
		var p srcposAllocPoller
		for range 3 {
			line, col := srcpos.Position(&p, nonASCIISrc, len(nonASCIISrc))
			if line != 1 || col != size/2+1 {
				t.Errorf("Position = (%d, %d), want (1, %d)", line, col, size/2+1)
			}
		}
		if p.polls == 0 {
			t.Errorf("polls = 0 after 3 sub-chunk non-ASCII Position calls, want > 0 (charged=%d)", p.charged)
		}
	})

	t.Run("Table/ASCII", func(t *testing.T) {
		var p srcposAllocPoller
		for range 3 {
			tbl := srcpos.NewTable(asciiSrc)
			line, col := tbl.Position(&p, int32(len(asciiSrc)))
			if line != 2 || col != 1 {
				t.Errorf("Table.Position = (%d, %d), want (2, 1)", line, col)
			}
		}
		if p.polls == 0 {
			t.Errorf("polls = 0 after 3 sub-chunk Table.Position calls, want > 0 (charged=%d)", p.charged)
		}
	})

	t.Run("Table/CRLF", func(t *testing.T) {
		var p srcposAllocPoller
		for range 3 {
			tbl := srcpos.NewTable(crlfSrc)
			line, col := tbl.Position(&p, int32(len(crlfSrc)))
			if line != 2 || col != size-1 {
				t.Errorf("Table.Position = (%d, %d), want (2, %d)", line, col, size-1)
			}
		}
		if p.polls == 0 {
			t.Errorf("polls = 0 after 3 sub-chunk CRLF Table.Position calls, want > 0 (charged=%d)", p.charged)
		}
	})

	t.Run("Table/NonASCIIInitCodePoints", func(t *testing.T) {
		var p srcposAllocPoller
		for range 3 {
			tbl := srcpos.NewTable(nonASCIISrc)
			line, col := tbl.Position(&p, int32(len(nonASCIISrc)))
			if line != 1 || col != size/2+1 {
				t.Errorf("Table.Position = (%d, %d), want (1, %d)", line, col, size/2+1)
			}
		}
		if p.polls == 0 {
			t.Errorf("polls = 0 after 3 sub-chunk non-ASCII Table.Position calls, want > 0 (charged=%d)", p.charged)
		}
	})
}
