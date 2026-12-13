// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package wtf8

import "strings"

const (
	pollChunk = 1 << 16
	pollHits  = 1 << 14
)

// MapWellFormedPoll applies f to each maximal run without lone surrogates, preserving the lone surrogates,
// and calls poll periodically over long strings. f must return valid UTF-8.
func MapWellFormedPoll(s String, f func(string) string, poll func()) String {
	if len(s) == 0 {
		return ""
	}
	i := loneSurrogateIndex(s, poll)
	if i == len(s) {
		return String(f(string(s)))
	}
	var b Buffer
	b.Grow(min(len(s), pollChunk))
	if i > 0 {
		b.WriteString(String(f(string(s[:i]))))
	}
	s = s[i:]
	var runs int
	for len(s) > 0 {
		runs++
		if poll != nil && runs&(pollHits-1) == 0 {
			poll()
		}
		r, size := DecodeRune(s)
		b.WriteRune(r)
		s = s[size:]
		if len(s) == 0 {
			break
		}
		i = loneSurrogateIndex(s, poll)
		if i > 0 {
			b.WriteString(String(f(string(s[:i]))))
		}
		s = s[i:]
	}
	return b.String()
}

// MapWellFormedLimitedPoll is [MapWellFormedPoll] bounded to at most limit output bytes.
// It reports false when the result would exceed limit.
func MapWellFormedLimitedPoll(s String, limit int, f func(s string, remaining int) (string, bool), poll func()) (String, bool) {
	if limit < 0 {
		return "", false
	}
	if len(s) == 0 {
		return "", true
	}
	i := loneSurrogateIndex(s, poll)
	if i == len(s) {
		out, ok := f(string(s), limit)
		if !ok || len(out) > limit {
			return "", false
		}
		return String(out), true
	}
	if limit < 3 {
		return "", false
	}
	b := LimitedBuilder{Limit: limit}
	if i > 0 {
		out, ok := f(string(s[:i]), limit-b.Len())
		if !ok || !b.TryWriteStringPoll(String(out), poll) {
			return "", false
		}
	}
	s = s[i:]
	var runs int
	for len(s) > 0 {
		runs++
		if poll != nil && runs&(pollHits-1) == 0 {
			poll()
		}
		r, size := DecodeRune(s)
		if !b.tryWriteRune(r) {
			return "", false
		}
		s = s[size:]
		if len(s) == 0 {
			break
		}
		i = loneSurrogateIndex(s, poll)
		if i > 0 {
			rem := limit - b.Len()
			if rem <= 0 {
				return "", false
			}
			out, ok := f(string(s[:i]), rem)
			if !ok || !b.TryWriteStringPoll(String(out), poll) {
				return "", false
			}
		}
		s = s[i:]
	}
	res, _ := b.OwnString()
	return res, true
}

// loneSurrogateIndex returns the offset of the first lone surrogate in s, or len(s).
func loneSurrogateIndex(s String, poll func()) int {
	// A surrogate is ED A0..BF xx, and a well-formed character never starts with ED followed by
	// A0 or more.
	var hits int
	for i := 0; i < len(s); {
		end := min(i+pollChunk, len(s))
		j := strings.IndexByte(string(s[i:end]), 0xED)
		if j < 0 {
			i = end
			if poll != nil && i < len(s) {
				poll()
			}
			continue
		}
		i += j
		if i+2 < len(s) && s[i+1] >= 0xA0 {
			return i
		}
		i++
		hits++
		if poll != nil && hits&(pollHits-1) == 0 {
			poll()
		}
	}
	return len(s)
}
