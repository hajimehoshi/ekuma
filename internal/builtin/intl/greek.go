// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl

import (
	"strings"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/unorm"
	"github.com/hajimehoshi/ekuma/internal/xstrings"
)

type greekMarkForm uint8

// A precomposed mark takes precedence when both forms occur on a letter.
const (
	noMark greekMarkForm = iota
	combiningMark
	precomposedMark
)

type greekDiacritics struct {
	accent         greekMarkForm
	diaeresis      greekMarkForm
	iotaSubscripts int
}

func (d *greekDiacritics) add(r rune, form greekMarkForm) bool {
	switch r {
	case '\u0300', '\u0301', '\u0302', '\u0303', '\u0311', '\u0342':
		d.accent = max(d.accent, form)
	case '\u0308':
		d.diaeresis = max(d.diaeresis, form)
	case '\u0344': // Combining dialytika tonos.
		d.accent = max(d.accent, form)
		d.diaeresis = max(d.diaeresis, form)
	case '\u0345':
		d.iotaSubscripts++
	case '\u0304', '\u0306', '\u0313', '\u0314', '\u0343':
		// Length and breathing marks drop out in uppercase.
	default:
		return false
	}
	return true
}

func (d greekDiacritics) writeUpper(cx *engine.ExecutionContext, m *caseMapper, upper rune, keepAccent bool) {
	if keepAccent && d.accent == precomposedMark {
		upper = 'Ή'
	}
	if d.diaeresis == precomposedMark {
		switch upper {
		case 'Ι':
			upper = 'Ϊ'
			d.diaeresis = noMark
		case 'Υ':
			upper = 'Ϋ'
			d.diaeresis = noMark
		}
	}
	m.write(cx, string(upper))
	if d.diaeresis != noMark {
		m.write(cx, "\u0308")
	}
	if keepAccent && d.accent == combiningMark {
		m.write(cx, "\u0301")
	}
	var pace poll.Pacer
	for range d.iotaSubscripts {
		pace.Steps(cx, poll.Interval/pollRunes)
		m.write(cx, "Ι")
	}
	pace.Flush(cx)
}

func isGreekCaseLetter(ver unicodeversion.Version, r rune) bool {
	// Greek and Coptic, Greek Extended, and the canonically equivalent ohm sign.
	if !(r >= 0x0370 && r <= 0x03ff || r >= 0x1f00 && r <= 0x1fff || r == 'Ω') {
		return false
	}
	return regexp.HasCategory(ver, "L", r) && regexp.HasScript(ver, "Greek", r)
}

func greekUpper(cx *engine.ExecutionContext, m *caseMapper) {
	ver := cx.UnicodeVersion()
	s := m.src
	var previousAccent greekMarkForm
	var pace poll.Pacer
	for i := 0; i < len(s); {
		pace.Steps(cx, poll.Interval/pollRunes)
		r, size := utf8.DecodeRuneInString(s[i:])
		if !isGreekCaseLetter(ver, r) {
			previousAccent = noMark
			i += size
			continue
		}
		var marks greekDiacritics
		d := unorm.String(cx, ver, unorm.NFD, s[i:i+size])
		r, baseSize := utf8.DecodeRuneInString(d)
		//ekuma:bounded-loop iterates over NFD combining marks of a single rune (<= 4 marks); outer loop polls
		for _, mark := range d[baseSize:] {
			marks.add(mark, precomposedMark)
		}
		end := i + size
		for _, mark := range s[end:] {
			if !marks.add(mark, combiningMark) {
				break
			}
			end += utf8.RuneLen(mark)
			pace.Steps(cx, poll.Interval/pollRunes)
		}

		upper := regexp.SimpleToUpper(ver, r)
		if upper == 'Ι' || upper == 'Υ' {
			// A removed vowel accent marks the hiatus on the following vowel.
			marks.diaeresis = max(marks.diaeresis, previousAccent)
		}
		previousAccent = noMark
		// A precomposed Ϊ or Ϋ ends the transfer even if its vowel had an accent.
		if strings.ContainsRune("ΑΕΗΙΟΥΩ", upper) && marks.diaeresis != precomposedMark {
			previousAccent = marks.accent
		}
		// The disjunctive ή ("or") keeps its accent when it stands alone.
		keepAccent := upper == 'Η' && marks.accent != noMark && marks.iotaSubscripts == 0 &&
			!xstrings.EndsWithCasedLetter(cx, ver, s[:i]) && !xstrings.StartsWithCasedLetter(cx, ver, s[end:])
		m.writeDefault(cx, i)
		marks.writeUpper(cx, m, upper, keepAccent)
		m.start = end
		i = end
	}
	pace.Flush(cx)
}
