// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package srcpos converts byte offsets in source text into lines and columns.
package srcpos

import (
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// Table converts byte offsets in a source text into positions. A Table may be used by multiple
// goroutines at the same time.
type Table struct {
	src wtf8.String

	// baseOffset and baseLine locate src within a larger parent source when this Table covers
	// a line-aligned slice of that parent. Both are zero for a full-source Table.
	baseOffset int32
	baseLine   int32

	linesMu    sync.Mutex
	linesDone  atomic.Bool
	lineStarts []int32

	// ascii reports whether src consists of ASCII characters only.
	ascii bool

	codePointsMu   sync.Mutex
	codePointsDone atomic.Bool

	// codePoints holds the number of code points before each multiple of codePointBlock in src.
	codePoints []int32
}

// codePointBlock is the interval in bytes at which a [Table] counts the code points of its source.
const codePointBlock = 256

// pollBytes is the number of source bytes scanned between two calls of a poll function.
const pollBytes = 1 << 16

// NewTable returns a Table for the prefix of src that fits in int32 byte offsets.
func NewTable(src wtf8.String) *Table {
	if len(src) > math.MaxInt32 {
		end := math.MaxInt32
		for end > 0 && !utf8.RuneStart(src[end]) {
			end--
		}
		src = src[:end]
	}
	return &Table{
		src: src,
	}
}

func (t *Table) initLines(poller poll.Poller) {
	t.linesMu.Lock()
	defer t.linesMu.Unlock()
	if t.linesDone.Load() {
		return
	}
	ascii := isASCII(poller, t.src)
	starts := lineStarts(poller, t.src, ascii)
	t.ascii = ascii
	t.lineStarts = starts
	t.linesDone.Store(true)
}

func (t *Table) initCodePoints(poller poll.Poller) {
	t.codePointsMu.Lock()
	defer t.codePointsMu.Unlock()
	if t.codePointsDone.Load() {
		return
	}
	cp := make([]int32, len(t.src)/codePointBlock+1)
	const pollBlocks = pollBytes / codePointBlock
	for i := 1; i < len(cp); i++ {
		if poller != nil && i%pollBlocks == 0 {
			poller.Poll()
		}
		cp[i] = cp[i-1] + int32(wtf8.CountCodePoints(t.src[(i-1)*codePointBlock:i*codePointBlock]))
	}
	t.codePoints = cp
	t.codePointsDone.Store(true)
}

func (t *Table) locate(poller poll.Poller, offset int32) (index int, at int32) {
	if !t.linesDone.Load() {
		t.initLines(poller)
	}
	at = min(max(offset-t.baseOffset, 0), int32(len(t.src)))
	index = sort.Search(len(t.lineStarts), func(i int) bool {
		return t.lineStarts[i] > at
	}) - 1
	return index, at
}

// SourceLen returns the byte length of the source text held by t.
func (t *Table) SourceLen() int {
	return len(t.src)
}

// Slice returns the substring of t's source covering the parent byte range [start, end).
func (t *Table) Slice(start, end int32) wtf8.String {
	s := min(max(start-t.baseOffset, 0), int32(len(t.src)))
	e := min(max(end-t.baseOffset, s), int32(len(t.src)))
	return t.src[s:e]
}

// SubTable returns a detached Table covering the line-aligned window of [start, end) and the
// slice of that window corresponding to [start, end), when the window is strictly smaller than
// t's source and at most maxLen bytes. It reports false otherwise.
func (t *Table) SubTable(poller poll.Poller, start, end int32, maxLen int) (sub *Table, slice wtf8.String, ok bool) {
	if !t.linesDone.Load() {
		t.initLines(poller)
	}
	lStart := min(max(start-t.baseOffset, 0), int32(len(t.src)))
	lEnd := min(max(end-t.baseOffset, lStart), int32(len(t.src)))
	i := sort.Search(len(t.lineStarts), func(k int) bool {
		return t.lineStarts[k] > lStart
	}) - 1
	j := i
	if lEnd > lStart {
		last := lEnd - 1
		j = sort.Search(len(t.lineStarts), func(k int) bool {
			return t.lineStarts[k] > last
		}) - 1
	}
	winStart := t.lineStarts[i]
	winEnd := int32(len(t.src))
	if j+1 < len(t.lineStarts) {
		winEnd = t.lineStarts[j+1]
	}
	winLen := int(winEnd - winStart)
	if winLen > maxLen || winLen >= len(t.src) {
		return nil, "", false
	}
	win := wtf8.Clone(t.src[winStart:winEnd])
	n := j - i + 1
	subStarts := make([]int32, n)
	var pacer poll.Pacer
	for k := range n {
		pacer.Step(poller)
		subStarts[k] = t.lineStarts[i+k] - winStart
	}
	sub = &Table{
		src:        win,
		baseOffset: t.baseOffset + winStart,
		baseLine:   t.baseLine + int32(i),
		lineStarts: subStarts,
		ascii:      t.ascii,
	}
	sub.linesDone.Store(true)
	return sub, win[lStart-winStart : lEnd-winStart], true
}

// Position converts a byte offset into a 1-based line and a 1-based column counted in code points,
// calling a non-nil poller periodically during long scans.
func (t *Table) Position(poller poll.Poller, offset int32) (line, column int) {
	i, at := t.locate(poller, offset)
	return int(t.baseLine) + i + 1, t.column(poller, t.lineStarts[i], at, t.ascii)
}

// SourceLine returns the line containing offset and its 1-based line and UTF-16 column numbers,
// calling a non-nil poller periodically during long scans.
func (t *Table) SourceLine(poller poll.Poller, offset int32) (text wtf8.String, line, column int) {
	i, at := t.locate(poller, offset)
	start, end := t.lineStarts[i], int32(len(t.src))
	if i+1 < len(t.lineStarts) {
		end = t.lineStarts[i+1]
	}
	column = int(at-start) + 1
	if !t.ascii {
		column = utf16Len(poller, t.src[start:at]) + 1
	}
	return wtf8.String(strings.TrimRight(string(t.src[start:end]), "\r\n\u2028\u2029")), int(t.baseLine) + i + 1, column
}

// column returns the 1-based column of offset on the line starting at lineStart. ascii reports
// whether the source consists of ASCII characters only.
func (t *Table) column(poller poll.Poller, lineStart, offset int32, ascii bool) int {
	if ascii {
		return int(offset-lineStart) + 1
	}
	if offset-lineStart <= 2*codePointBlock {
		return wtf8.CountCodePoints(t.src[lineStart:offset]) + 1
	}
	if !t.codePointsDone.Load() {
		t.initCodePoints(poller)
	}
	return t.codePointsBefore(offset) - t.codePointsBefore(lineStart) + 1
}

// codePointsBefore returns the number of code points in the source before offset.
func (t *Table) codePointsBefore(offset int32) int {
	k := int(offset) / codePointBlock
	return int(t.codePoints[k]) + wtf8.CountCodePoints(t.src[k*codePointBlock:offset])
}

// Position converts a byte offset in src into a 1-based line and a 1-based column counted in
// code points, calling a non-nil poller periodically during long scans.
func Position(poller poll.Poller, src wtf8.String, offset int) (line, column int) {
	offset = min(max(offset, 0), len(src))
	line = 1
	lineStart := 0
	var lastPoll int
	for i := 0; i < offset; i++ {
		if poller != nil && i-lastPoll >= pollBytes {
			poller.Poll()
			lastPoll = i
		}
		switch c := src[i]; {
		case c == '\n':
			line++
			lineStart = i + 1
		case c == '\r':
			if i+1 < len(src) && src[i+1] == '\n' {
				if i+1 >= offset {
					break
				}
				i++
			}
			line++
			lineStart = i + 1
		case c == 0xe2 && len(src)-i > 2 && src[i+1] == 0x80 && (src[i+2] == 0xa8 || src[i+2] == 0xa9):
			if i+2 >= offset {
				break
			}
			i += 2
			line++
			lineStart = i + 1
		}
	}
	return line, countCodePoints(poller, src[lineStart:offset]) + 1
}

func countCodePoints(poller poll.Poller, s wtf8.String) int {
	if poller == nil || len(s) <= pollBytes {
		return wtf8.CountCodePoints(s)
	}
	var n int
	for i := 0; i < len(s); {
		if i > 0 {
			poller.Poll()
		}
		end := i + min(pollBytes, len(s)-i)
		if end < len(s) {
			for k := 0; k < 3 && end > i && !utf8.RuneStart(s[end]); k++ {
				end--
			}
		}
		n += wtf8.CountCodePoints(s[i:end])
		i = end
	}
	return n
}

func isASCII(poller poll.Poller, src wtf8.String) bool {
	for i := 0; i < len(src); {
		if poller != nil && i > 0 {
			poller.Poll()
		}
		end := i + min(pollBytes, len(src)-i)
		if !wtf8.IsASCII(src[i:end]) {
			return false
		}
		i = end
	}
	return true
}

func utf16Len(poller poll.Poller, s wtf8.String) int {
	if len(s) <= pollBytes || poller == nil {
		return wtf8.Len(poller, s)
	}
	var n int
	var lastPoll int
	for i := 0; i < len(s); {
		if i-lastPoll >= pollBytes {
			poller.Poll()
			lastPoll = i
		}
		if s[i] < 0x80 {
			n++
			i++
			continue
		}
		r, size := wtf8.DecodeRune(s[i:])
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
		i += size
	}
	return n
}

func hasByte(poller poll.Poller, s wtf8.String, b byte) bool {
	for i := 0; i < len(s); {
		if poller != nil && i > 0 {
			poller.Poll()
		}
		end := i + min(pollBytes, len(s)-i)
		if strings.IndexByte(string(s[i:end]), b) >= 0 {
			return true
		}
		i = end
	}
	return false
}

// lineStarts returns the offsets at which the lines of src start. ascii reports whether src
// consists of ASCII characters only.
func lineStarts(poller poll.Poller, src wtf8.String, ascii bool) []int32 {
	if !hasByte(poller, src, '\r') && (ascii || !hasLineSeparator(poller, src)) {
		// Every line ends with LF.
		starts := []int32{0}
		for base := 0; base < len(src); {
			if poller != nil && base > 0 {
				poller.Poll()
			}
			end := base + min(pollBytes, len(src)-base)
			chunk := src[base:end]
			for i := 0; ; {
				j := strings.IndexByte(string(chunk[i:]), '\n')
				if j < 0 {
					break
				}
				i += j + 1
				starts = append(starts, int32(base+i))
			}
			base = end
		}
		return starts
	}
	starts := []int32{0}
	var lastPoll int
	for i := 0; i < len(src); i++ {
		if poller != nil && i-lastPoll >= pollBytes {
			poller.Poll()
			lastPoll = i
		}
		switch c := src[i]; {
		case c == '\n':
			starts = append(starts, int32(i+1))
		case c == '\r':
			if i+1 < len(src) && src[i+1] == '\n' {
				i++
			}
			starts = append(starts, int32(i+1))
		case c == 0xe2 && len(src)-i > 2 && src[i+1] == 0x80 && (src[i+2] == 0xa8 || src[i+2] == 0xa9):
			i += 2
			starts = append(starts, int32(i+1))
		}
	}
	return starts
}

// hasLineSeparator reports whether s contains U+2028 or U+2029.
func hasLineSeparator(poller poll.Poller, s wtf8.String) bool {
	var scanned int
	var lastPoll int
	for {
		if poller != nil && scanned-lastPoll >= pollBytes {
			poller.Poll()
			lastPoll = scanned
		}
		i := strings.IndexByte(string(s), 0xe2)
		if i < 0 || len(s)-i <= 2 {
			return false
		}
		if s[i+1] == 0x80 && (s[i+2] == 0xa8 || s[i+2] == 0xa9) {
			return true
		}
		s = s[i+1:]
		scanned += i + 1
	}
}
