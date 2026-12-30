// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package wtf8

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

const (
	pollChunk = 1 << 16
	pollHits  = 1 << 14
)

// MapWellFormed applies f to each maximal run without lone surrogates, preserving the lone surrogates,
// and calls p periodically over long strings. f must return valid UTF-8.
func MapWellFormed(p poll.Poller, s String, f func(p poll.Poller, s string) string) String {
	if len(s) == 0 {
		return ""
	}
	i := loneSurrogateIndex(p, s)
	if i == len(s) {
		return String(f(p, string(s)))
	}
	var b Buffer
	b.Grow(p, min(len(s), pollChunk))
	if i > 0 {
		b.WriteString(p, String(f(p, string(s[:i]))))
	}
	s = s[i:]
	var pacer poll.Pacer
	for len(s) > 0 {
		pacer.Step(p)
		r, size := DecodeRune(s)
		b.WriteRune(p, r)
		s = s[size:]
		if len(s) == 0 {
			break
		}
		i = loneSurrogateIndex(p, s)
		if i > 0 {
			b.WriteString(p, String(f(p, string(s[:i]))))
		}
		s = s[i:]
	}
	pacer.Flush(p)
	return b.String(p)
}

// MapWellFormedLimited is [MapWellFormed] bounded to at most limit output bytes.
// It reports false when the result would exceed limit.
func MapWellFormedLimited(p poll.Poller, s String, limit int, f func(p poll.Poller, s string, remaining int) (BackedString, bool)) (BackedString, bool) {
	if limit < 0 {
		return BackedString{}, false
	}
	if len(s) == 0 {
		return BackedString{}, true
	}
	i := loneSurrogateIndex(p, s)
	if i == len(s) {
		out, ok := f(p, string(s), limit)
		if !ok || len(out.Str) > limit {
			return BackedString{}, false
		}
		return out, true
	}
	if limit < 3 {
		return BackedString{}, false
	}
	b := LimitedBuilder{Limit: limit}
	if i > 0 {
		out, ok := f(p, string(s[:i]), limit-b.Len())
		if !ok || !b.TryWriteString(p, String(out.Str)) {
			return BackedString{}, false
		}
	}
	s = s[i:]
	var pacer poll.Pacer
	for len(s) > 0 {
		pacer.Step(p)
		r, size := DecodeRune(s)
		if !b.TryWriteRune(p, r) {
			pacer.Flush(p)
			return BackedString{}, false
		}
		s = s[size:]
		if len(s) == 0 {
			break
		}
		i = loneSurrogateIndex(p, s)
		if i > 0 {
			rem := limit - b.Len()
			if rem <= 0 {
				pacer.Flush(p)
				return BackedString{}, false
			}
			out, ok := f(p, string(s[:i]), rem)
			if !ok || !b.TryWriteString(p, String(out.Str)) {
				pacer.Flush(p)
				return BackedString{}, false
			}
		}
		s = s[i:]
	}
	pacer.Flush(p)
	return b.BackedString(p), true
}

// loneSurrogateIndex returns the offset of the first lone surrogate in s, or len(s).
func loneSurrogateIndex(p poll.Poller, s String) int {
	// A surrogate is ED A0..BF xx, and a well-formed character never starts with ED followed by
	// A0 or more.
	var hits int
	var lastPoll int
	for i := 0; i < len(s); {
		chunk := pollChunk
		if p != nil {
			if i-lastPoll >= pollChunk {
				p.Poll()
				lastPoll = i
			}
			chunk = pollChunk - (i - lastPoll)
		}
		end := i + min(chunk, len(s)-i)
		j := strings.IndexByte(string(s[i:end]), 0xED)
		if j < 0 {
			i = end
			if p != nil && i < len(s) {
				p.Poll()
				lastPoll = i
			}
			continue
		}
		i += j
		if i+2 < len(s) && s[i+1] >= 0xA0 {
			if rem := i - lastPoll; p != nil && rem >= poll.WorkThreshold {
				poll.Work(p, rem)
			}
			return i
		}
		i++
		hits++
		if p != nil && len(s) > pollChunk && (hits&(pollHits-1) == 0 || i-lastPoll >= pollChunk) {
			p.Poll()
			lastPoll = i
		}
	}
	if rem := len(s) - lastPoll; p != nil && rem >= poll.WorkThreshold {
		poll.Work(p, rem)
	}
	return len(s)
}
