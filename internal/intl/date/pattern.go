// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package date formats dates and times as Intl.DateTimeFormat does, with the CLDR data of
// package cldr. It reproduces the patterns that ICU chooses for the options of
// Intl.DateTimeFormat.
package date

import (
	"slices"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// item is a field or a literal of a date pattern.
type item struct {
	// ch is the pattern letter of a field, or 0 for a literal.
	ch byte
	// n is the length of a field.
	n int
	// lit is the unescaped text of a literal.
	lit string
	// raw is the LDML representation of a parsed literal when it differs from quoteLiteral(lit),
	// preserving CLDR quoting of non-ASCII letters (such as French 'à') for Pattern().
	raw string
}

// pattern is a parsed LDML date pattern whose fields and literals are separated so
// transformations never corrupt quoted literals.
type pattern []item

func isLetter(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// parsePattern returns the parsed pattern of the LDML date pattern p. Adjacent literals are merged.
func parsePattern(p string) pattern {
	var items pattern
	var lit poll.StringBuilder
	litStart := 0
	flush := func(end int) {
		if lit.Len() > 0 {
			items = append(items, item{
				lit: lit.String(),
				raw: p[litStart:end],
			})
			lit.Reset()
		}
	}
	inQuote := false
	//ekuma:bounded-loop parses a fixed CLDR date-time pattern or bounded skeleton
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c == '\'':
			if lit.Len() == 0 && !inQuote {
				litStart = i
			}
			if i+1 < len(p) && p[i+1] == '\'' {
				lit.AppendByte(poll.Bounded, '\'')
				i++
				continue
			}
			inQuote = !inQuote
		case inQuote || !isLetter(c):
			if lit.Len() == 0 && !inQuote {
				litStart = i
			}
			lit.AppendByte(poll.Bounded, c)
		default:
			flush(i)
			n := 1
			//ekuma:bounded-loop parses a fixed CLDR date-time pattern or bounded skeleton
			for i+1 < len(p) && p[i+1] == c {
				n++
				i++
			}
			items = append(items, item{ch: c, n: n})
			litStart = i + 1
		}
	}
	flush(len(p))
	return items
}

func (it item) rawLiteral() string {
	if it.raw != "" {
		return it.raw
	}
	return quoteLiteral(it.lit)
}

// appendItem appends it to p, merging adjacent literals and dropping empty literals.
func appendItem(p pattern, it item) pattern {
	if it.ch == 0 {
		if it.lit == "" {
			return p
		}
		if n := len(p); n > 0 && p[n-1].ch == 0 {
			//ekuma:bounded-alloc merges adjacent literals of a fixed CLDR date-time pattern
			p[n-1].raw = p[n-1].rawLiteral() + it.rawLiteral()
			p[n-1].lit += it.lit
			return p
		}
	}
	return append(p, it)
}

// appendItems appends items to p, preserving merged literals.
func appendItems(p pattern, items pattern) pattern {
	//ekuma:bounded-loop appends items of a fixed CLDR date-time pattern
	for _, it := range items {
		p = appendItem(p, it)
	}
	return p
}

// hasField reports whether p contains an unquoted field with the letter ch.
func (p pattern) hasField(ch byte) bool {
	//ekuma:bounded-loop scans items of a fixed CLDR date-time pattern
	for _, it := range p {
		if it.ch == ch {
			return true
		}
	}
	return false
}

// hasLiteralRune reports whether any literal item of p contains r.
func (p pattern) hasLiteralRune(r rune) bool {
	//ekuma:bounded-loop scans items of a fixed CLDR date-time pattern
	for _, it := range p {
		//ekuma:bounded-stdlib operates on short CLDR pattern
		if it.ch == 0 && strings.ContainsRune(it.lit, r) {
			return true
		}
	}
	return false
}

// clone returns a shallow copy of p.
func (p pattern) clone() pattern {
	//ekuma:bounded-stdlib clones short CLDR pattern slice
	return slices.Clone(p)
}

// String returns p serialized as an LDML date pattern, quoting the literals that need it.
func (p pattern) String() string {
	var b poll.StringBuilder
	//ekuma:bounded-loop serializes items of a fixed CLDR date-time pattern
	for _, it := range p {
		if it.ch != 0 {
			//ekuma:bounded-loop serializes items of a fixed CLDR date-time pattern
			for range it.n {
				b.AppendByte(poll.Bounded, it.ch)
			}
			continue
		}
		b.WriteString(poll.Bounded, it.rawLiteral())
	}
	return b.String()
}

// quoteLiteral returns the literal s quoted for a pattern.
func quoteLiteral(s string) string {
	need := false
	//ekuma:bounded-loop quotes a literal segment of a fixed CLDR date-time pattern
	for i := range len(s) {
		if isLetter(s[i]) || s[i] == '\'' {
			need = true
			break
		}
	}
	if !need {
		return s
	}
	var b poll.StringBuilder
	inQuote := false
	//ekuma:bounded-loop quotes a literal segment of a fixed CLDR date-time pattern
	for i := range len(s) {
		c := s[i]
		switch {
		case c == '\'':
			b.WriteString(poll.Bounded, "''")
		case isLetter(c):
			if !inQuote {
				b.AppendByte(poll.Bounded, '\'')
				inQuote = true
			}
			b.AppendByte(poll.Bounded, c)
		default:
			if inQuote {
				b.AppendByte(poll.Bounded, '\'')
				inQuote = false
			}
			b.AppendByte(poll.Bounded, c)
		}
	}
	if inQuote {
		b.AppendByte(poll.Bounded, '\'')
	}
	return b.String()
}

// substituteMessage replaces "{0}", "{1}", and "{2}" in the CLDR date-time message pattern msg
// with parsed pattern arguments, parsing only the literal segments of msg itself.
func substituteMessage(msg string, args ...pattern) pattern {
	var out pattern
	start := 0
	//ekuma:bounded-loop substitutes {0}/{1}/{2} in fixed CLDR date-time message pattern
	for i := 0; i < len(msg); i++ {
		if msg[i] == '{' && i+2 < len(msg) && msg[i+2] == '}' && '0' <= msg[i+1] && msg[i+1] <= '9' {
			if i > start {
				out = appendItems(out, parsePattern(msg[start:i]))
			}
			if n := int(msg[i+1] - '0'); n < len(args) {
				out = appendItems(out, args[n])
			}
			i += 2
			start = i + 1
		}
	}
	if start < len(msg) {
		out = appendItems(out, parsePattern(msg[start:]))
	}
	return out
}

// formatMessage replaces "{0}", "{1}" and "{2}" in the plain message pattern p with args.
func formatMessage(p string, args ...string) string {
	var b poll.StringBuilder
	//ekuma:bounded-loop substitutes {0}/{1}/{2} in fixed CLDR GMT message pattern
	for i := 0; i < len(p); i++ {
		if p[i] == '{' && i+2 < len(p) && p[i+2] == '}' && '0' <= p[i+1] && p[i+1] <= '9' {
			if n := int(p[i+1] - '0'); n < len(args) {
				b.WriteString(poll.Bounded, args[n])
			}
			i += 2
			continue
		}
		b.AppendByte(poll.Bounded, p[i])
	}
	return b.String()
}
