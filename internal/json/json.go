// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package json implements JSON for JavaScript values, whose strings are in WTF-8: parsing text
// into values, calling a reviver on them, converting values to text, and the lexical grammar.
//
// A scanning function takes the text and the index at which to start. It returns the index
// after what it scanned and true, or the index of the first byte that does not fit the grammar
// and false. An index equal to the length of the text means that the text ended too early.
package json

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// isSpace reports whether c is JSON whitespace.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// scanLiteral scans the literal word, such as true, at i.
func scanLiteral(s wtf8.String, i int, word wtf8.String) (int, bool) {
	if strings.HasPrefix(string(s[i:]), string(word)) {
		return i + len(word), true
	}
	//ekuma:bounded-loop word is a JSON keyword literal (true, false, null; len <= 5)
	for k := 0; k < len(word) && i < len(s) && s[i] == word[k]; k++ {
		i++
	}
	return i, false
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// scanNumber scans a number at i and returns its value, end offset, updated lastPoll offset, and ok.
// poller, which may be nil, is called now and then while a long number is scanned, and may stop the scan by panicking.
func scanNumber(poller poll.Poller, s wtf8.String, i, lastPoll int) (float64, int, int, bool) {
	start := i
	neg := false
	if i < len(s) && s[i] == '-' {
		neg = true
		i++
	}
	if i >= len(s) || !isDigit(s[i]) {
		return 0, i, lastPoll, false
	}
	var n int64
	digits := 0
	if s[i] == '0' {
		i++
		digits = 1
	} else {
		for i < len(s) && isDigit(s[i]) && digits < 15 {
			n = n*10 + int64(s[i]-'0')
			i++
			digits++
		}
		if i < len(s) && isDigit(s[i]) {
			var end int
			end, lastPoll = skipDigits(poller, s, i, lastPoll)
			digits += end - i
			i = end
		}
	}
	exact := digits <= 15
	if i < len(s) && s[i] == '.' {
		i++
		if i >= len(s) || !isDigit(s[i]) {
			return 0, i, lastPoll, false
		}
		i, lastPoll = skipDigits(poller, s, i, lastPoll)
		exact = false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if i >= len(s) || !isDigit(s[i]) {
			return 0, i, lastPoll, false
		}
		i, lastPoll = skipDigits(poller, s, i, lastPoll)
		exact = false
	}
	if !exact {
		return numconv.ParseValidatedDecimal(poller, string(s[start:i])), i, lastPoll, true
	}
	f := float64(n)
	if neg {
		f = -f
	}
	return f, i, lastPoll, true
}

func finishSkipNumber(poller poll.Poller, i, lastPoll int, ok bool) (int, bool) {
	if rem := i - lastPoll; poller != nil && rem >= poll.WorkThreshold {
		poll.Work(poller, rem)
	}
	return i, ok
}

// skipNumber scans a number at i without computing its value.
func skipNumber(poller poll.Poller, s wtf8.String, i int) (int, bool) {
	lastPoll := i
	if i < len(s) && s[i] == '-' {
		i++
	}
	if i >= len(s) || !isDigit(s[i]) {
		return finishSkipNumber(poller, i, lastPoll, false)
	}
	if s[i] == '0' {
		i++
	} else {
		i, lastPoll = skipDigits(poller, s, i+1, lastPoll)
	}
	if i < len(s) && s[i] == '.' {
		i++
		if i >= len(s) || !isDigit(s[i]) {
			return finishSkipNumber(poller, i, lastPoll, false)
		}
		i, lastPoll = skipDigits(poller, s, i+1, lastPoll)
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if i >= len(s) || !isDigit(s[i]) {
			return finishSkipNumber(poller, i, lastPoll, false)
		}
		i, lastPoll = skipDigits(poller, s, i+1, lastPoll)
	}
	return finishSkipNumber(poller, i, lastPoll, true)
}

// scanStep is the number of bytes that a scan of a long token or run of white space covers
// between two calls of its poll function.
const scanStep = 1 << 16

// skipDigits returns the end of the run of digits in s from i and the updated lastPoll offset,
// calling poller between the steps of a long run.
func skipDigits(poller poll.Poller, s wtf8.String, i, lastPoll int) (int, int) {
	for {
		chunk := scanStep
		if poller != nil {
			if i-lastPoll >= scanStep {
				poller.Poll()
				lastPoll = i
			}
			chunk = scanStep - (i - lastPoll)
		}
		end := i + min(chunk, len(s)-i)
		//ekuma:bounded-chunk scans at most scanStep bytes between cumulative polls
		for i < end && isDigit(s[i]) {
			i++
		}
		if i < end || i == len(s) {
			return i, lastPoll
		}
		if poller != nil {
			poller.Poll()
			lastPoll = i
		}
	}
}

// scanString scans a string whose opening quote is at i and returns its contents, end offset,
// updated lastPoll offset, whether it is sliced from s, whether its decoded byte length exceeded
// limit, and whether it is valid.
// The contents of a string without escapes are a substring of s, and sliced is true.
// Otherwise they are built in b, which [scanString] resets first, and sliced is false.
// When the decoded string exceeds limit, scanning continues to validate the rest of the token
// without buffering further bytes.
// poller is as for [scanNumber].
func scanString(poller poll.Poller, s wtf8.String, i, lastPoll int, b *wtf8.Buffer, limit int) (wtf8.String, int, int, bool, bool, bool) {
	start := i + 1
	i = start
	for i < len(s) {
		chunk := scanStep
		if poller != nil {
			if i-lastPoll >= scanStep {
				poller.Poll()
				lastPoll = i
			}
			chunk = scanStep - (i - lastPoll)
		}
		end := i + min(chunk, len(s)-i)
		//ekuma:bounded-chunk scans at most scanStep bytes between cumulative polls
		for i < end {
			c := s[i]
			if c == '"' {
				str := s[start:i]
				return str, i + 1, lastPoll, true, len(str) > limit, true
			}
			if c < 0x20 {
				return "", i, lastPoll, false, false, false
			}
			if c == '\\' {
				goto escaped
			}
			i++
		}
		if i < len(s) && poller != nil {
			poller.Poll()
			lastPoll = i
		}
	}
	return "", i, lastPoll, false, false, false

escaped:
	// The string has escapes. b joins the halves of a pair that an escape and the text around it form.
	b.Reset()
	overflow := i-start > limit
	writePolled := func(chunk wtf8.String) {
		if overflow || len(chunk) == 0 {
			return
		}
		if len(chunk) > limit-b.Len()+2 {
			overflow = true
			return
		}
		for part := range wtf8.Chunks(poller, chunk, scanStep) {
			b.WriteString(poller, part)
		}
		if b.Len() > limit {
			overflow = true
		}
	}
	appendByte := func(c byte) {
		if overflow {
			return
		}
		if b.Len() >= limit {
			overflow = true
			return
		}
		b.AppendByte(poller, c)
	}
	writePolled(s[start:i])
	var pace poll.Pacer
	if start > lastPoll {
		pace.Steps(poller, start-lastPoll)
	}
	for {
		run := i
		for i < len(s) && s[i] != '"' && s[i] != '\\' && s[i] >= 0x20 {
			i++
			pace.Step(poller)
		}
		if i >= len(s) || s[i] < 0x20 {
			pace.Flush(poller)
			return "", i, i, false, false, false
		}
		writePolled(s[run:i])
		if s[i] == '"' {
			pace.Flush(poller)
			if overflow {
				return "", i + 1, i + 1, false, true, true
			}
			return b.String(poller), i + 1, i + 1, false, false, true
		}
		escape := i
		i++
		if i >= len(s) {
			pace.Flush(poller)
			return "", i, i, false, false, false
		}
		c := s[i]
		switch c {
		case '"', '\\', '/':
			appendByte(c)
		case 'b':
			appendByte('\b')
		case 'f':
			appendByte('\f')
		case 'n':
			appendByte('\n')
		case 'r':
			appendByte('\r')
		case 't':
			appendByte('\t')
		case 'u':
			var u uint16
			for range 4 {
				i++
				if i >= len(s) {
					pace.Flush(poller)
					return "", i, i, false, false, false
				}
				d := numconv.DigitValue(s[i])
				if d >= 16 {
					pace.Flush(poller)
					return "", i, i, false, false, false
				}
				u = u<<4 | uint16(d)
			}
			if !overflow {
				if b.Len() >= limit {
					overflow = true
				} else {
					b.WriteUnit(poller, u)
					if b.Len() > limit {
						overflow = true
					}
				}
			}
		default:
			pace.Flush(poller)
			return "", i, i, false, false, false
		}
		i++
		pace.Steps(poller, i-escape)
	}
}

// skipString scans a string whose opening quote is at i without building its contents.
func skipString(poller poll.Poller, s wtf8.String, i int) (int, bool) {
	i++
	var pace poll.Pacer
	for i < len(s) {
		start := i
		switch c := s[i]; {
		case c == '"':
			pace.Flush(poller)
			return i + 1, true
		case c < 0x20:
			pace.Flush(poller)
			return i, false
		case c == '\\':
			i++
			if i >= len(s) {
				pace.Flush(poller)
				return i, false
			}
			switch s[i] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			case 'u':
				for range 4 {
					i++
					if i >= len(s) || numconv.DigitValue(s[i]) >= 16 {
						pace.Flush(poller)
						return i, false
					}
				}
			default:
				pace.Flush(poller)
				return i, false
			}
		}
		i++
		pace.Steps(poller, i-start)
	}
	pace.Flush(poller)
	return i, false
}

// valid reports whether s is a single JSON primitive value. When it is not, it also returns the
// index at which the grammar fails. poller, which may be nil, is called now and then during a long
// scan and may stop it by panicking.
func valid(poller poll.Poller, s wtf8.String) (int, bool) {
	if len(s) == 0 {
		return 0, false
	}
	var i int
	var ok bool
	switch s[0] {
	case '"':
		i, ok = skipString(poller, s, 0)
	case 't':
		i, ok = scanLiteral(s, 0, "true")
	case 'f':
		i, ok = scanLiteral(s, 0, "false")
	case 'n':
		i, ok = scanLiteral(s, 0, "null")
	default:
		i, ok = skipNumber(poller, s, 0)
	}
	if !ok {
		return i, false
	}
	return i, i == len(s)
}

const hexDigits = "0123456789abcdef"

// plain says which bytes [appendQuote] copies as they are.
// 0xED is excluded because it may start a lone surrogate.
var plain = func() (t [256]bool) {
	for c := 0x20; c < 0x100; c++ {
		t[c] = c != '"' && c != '\\' && c != 0xED
	}
	return t
}()

// appendQuote implements QuoteJSONString for the string s and appends the result to dst.
func appendQuote(dst []byte, s wtf8.String) []byte {
	dst = append(dst, '"')
	dst = appendEscaped(dst, s)
	return append(dst, '"')
}

// appendEscaped appends the string s to dst as QuoteJSONString escapes it,
// without the quotes.
func appendEscaped(dst []byte, s wtf8.String) []byte {
	run := 0
	//ekuma:bounded-chunk only called on chunks of length <= quoteChunk (value.PollChunk/8)
	for i := 0; i < len(s); {
		if plain[s[i]] {
			i++
			continue
		}
		c := s[i]
		if c == 0xED {
			// A lone surrogate is ED A0..BF xx. A well-formed character never starts with ED
			// followed by A0 or more.
			if s[i+1] < 0xA0 {
				i++
				continue
			}
			//ekuma:bounded-alloc input <= quoteChunk bytes, producing at most 6*quoteChunk bytes in scratch or reserved output
			dst = append(dst, s[run:i]...)
			r, _ := wtf8.DecodeRune(s[i:])
			dst = append(dst, '\\', 'u', hexDigits[r>>12], hexDigits[r>>8&0xf], hexDigits[r>>4&0xf], hexDigits[r&0xf])
			i += 3
			run = i
			continue
		}
		//ekuma:bounded-alloc input <= quoteChunk bytes, producing at most 6*quoteChunk bytes in scratch or reserved output
		dst = append(dst, s[run:i]...)
		switch c {
		case '"':
			dst = append(dst, '\\', '"')
		case '\\':
			dst = append(dst, '\\', '\\')
		case '\b':
			dst = append(dst, '\\', 'b')
		case '\f':
			dst = append(dst, '\\', 'f')
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		default:
			dst = append(dst, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xf])
		}
		i++
		run = i
	}
	//ekuma:bounded-alloc input <= quoteChunk bytes, producing at most 6*quoteChunk bytes in scratch or reserved output
	return append(dst, s[run:]...)
}
