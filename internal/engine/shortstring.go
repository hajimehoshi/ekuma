// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	"github.com/hajimehoshi/ekuma/internal/xstrings"
)

// ToWellFormed returns s with lone surrogates replaced by U+FFFD.
// IsWellFormed reports whether the string s contains no lone surrogates, polling periodically
// over long strings.
func (cx *ExecutionContext) IsWellFormed(s storage.Value) bool {
	if s.IsShortString() {
		return shortstrings.IsWellFormed(s.ShortStringBits())
	}
	return wtf8.IsWellFormedPoll(s.RawObject().Str(), cx.Poll)
}

func (cx *ExecutionContext) ToWellFormed(s storage.Value) storage.Value {
	if s.IsShortString() {
		return cx.toWellFormedShort(s, s.ShortStringBits(), len(s.RawObject().Text()))
	}
	text := s.RawObject().Str()
	repaired := wtf8.String(wtf8.ToValidUTF8Poll(text, cx.Poll))
	if repaired == text {
		return s
	}
	return cx.NewString(repaired)
}

func (cx *ExecutionContext) toWellFormedShort(s storage.Value, data uint64, n int) storage.Value {
	repaired := shortstrings.ToWellFormed(data)
	if repaired == data {
		return s
	}
	return cx.realm.PackedShortString(repaired, n)
}

// MapASCII converts s to uppercase if upper is true, or lowercase otherwise.
// s must be a string; false means it is non-ASCII or too long to pack.
func (cx *ExecutionContext) MapASCII(s storage.Value, upper bool) (mapped storage.Value, ok bool) {
	if len(s.RawObject().Text()) > shortstrings.MaxBytes {
		return
	}
	mapped, ok = cx.mapASCII(s, upper)
	return
}

func (cx *ExecutionContext) mapASCII(s storage.Value, upper bool) (storage.Value, bool) {
	data := s.ShortStringBits()
	if !shortstrings.IsASCII(data) {
		return storage.Value{}, false
	}
	n := len(s.RawObject().Text())
	var mapped uint64
	if upper {
		mapped = shortstrings.ToUpperASCII(data)
	} else {
		mapped = shortstrings.ToLowerASCII(data)
	}
	if mapped == data {
		return s, true
	}
	if n == 1 {
		return storage.Character(byte(mapped)), true
	}
	return cx.realm.PackedShortString(mapped, n), true
}

// TrimString trims whitespace from the selected ends of the string s.
func (cx *ExecutionContext) TrimString(s storage.Value, start, end bool) storage.Value {
	if s.IsShortString() {
		return cx.trimShortString(s, start, end)
	}
	text := s.RawObject().Str()
	trimmed := xstrings.TrimWhiteSpacePoll(text, start, end, cx.Poll)
	if len(trimmed) == len(text) {
		return s
	}
	return cx.SliceString(s, trimmed)
}

func (cx *ExecutionContext) trimShortString(s storage.Value, start, end bool) storage.Value {
	data := s.ShortStringBits()
	n := len(s.RawObject().Text())
	var trimmed uint64
	var trimmedN int
	if shortstrings.IsASCII(data) {
		trimmed, trimmedN = shortstrings.TrimASCII(data, n, start, end)
	} else {
		text := shortstrings.String(data, n)
		part := xstrings.TrimWhiteSpacePoll(text, start, end, nil)
		trimmedN = len(part)
		if trimmedN == n {
			return s
		}
		trimmed = shortstrings.Pack(part)
	}
	if trimmedN == n {
		return s
	}
	if trimmedN == 0 {
		return storage.EmptyString()
	}
	if trimmedN == 1 && byte(trimmed) < 0x80 {
		return storage.Character(byte(trimmed))
	}
	return cx.realm.PackedShortString(trimmed, trimmedN)
}

// RepeatShort returns count copies of s and reports whether the result fits a packed string.
// s must be a string, and count must be nonnegative.
func (cx *ExecutionContext) RepeatShort(s storage.Value, count int) (repeated storage.Value, ok bool) {
	if len(s.RawObject().Text()) > shortstrings.MaxBytes && count != 0 {
		return
	}
	repeated, ok = cx.repeatShort(s, count)
	return
}

func (cx *ExecutionContext) repeatShort(s storage.Value, count int) (storage.Value, bool) {
	if count == 0 {
		return storage.EmptyString(), true
	}
	n := s.StringByteLength()
	if n == 0 {
		return storage.EmptyString(), true
	}
	if count > shortstrings.MaxBytes/n {
		return storage.Value{}, false
	}
	if count == 1 {
		return s, true
	}
	data := s.ShortStringBits()
	repeated, repeatedN, ok := shortstrings.Repeat(data, n, count)
	if !ok {
		return storage.Value{}, false
	}
	return cx.realm.PackedShortString(repeated, repeatedN), true
}

// PadShort pads s with fill to target UTF-16 units and reports whether the result fits.
// s and fill must be strings, fill must be nonempty, and need must be positive and equal target minus s's length.
func (cx *ExecutionContext) PadShort(s, fill storage.Value, target, need int, atStart bool) (padded storage.Value, ok bool) {
	if target > shortstrings.MaxBytes {
		return
	}
	padded, ok = cx.padShort(s, fill, need, atStart)
	return
}

func (cx *ExecutionContext) padShort(s, fill storage.Value, need int, atStart bool) (storage.Value, bool) {
	n := s.StringByteLength()
	if n > shortstrings.MaxBytes {
		return storage.Value{}, false
	}
	data := s.ShortStringBits()
	var fillData uint64
	fillN := fill.StringByteLength()
	var fillLen int
	if fillN > shortstrings.MaxBytes {
		// Only the required prefix contributes to the result.
		text := fill.RawObject().Str()
		end := wtf8.Seek(text, wtf8.Pos{}, need)
		fillN = end.Byte
		if end.Low {
			fillN += 3
		}
		if fillN > shortstrings.MaxBytes {
			return storage.Value{}, false
		}
		fillData = shortstrings.Pack(text[:end.Byte])
		if end.Low {
			var buf [3]byte
			high := wtf8.At(text, wtf8.Pos{Byte: end.Byte})
			tail := shortstrings.Pack(wtf8.String(wtf8.AppendRune(buf[:0], rune(high))))
			fillData |= tail << (8 * end.Byte)
		}
		fillLen = end.Unit
	} else {
		fillData = fill.ShortStringBits()
		fillLen = shortstrings.Len(fillData, fillN)
	}
	padding, paddingN, ok := shortstrings.Repeat(fillData, fillN, need/fillLen)
	if !ok {
		return storage.Value{}, false
	}
	if tailLen := need % fillLen; tailLen != 0 {
		tail, tailN := shortstrings.Slice(fillData, 0, tailLen)
		padding, paddingN, ok = shortstrings.Concat(padding, paddingN, tail, tailN)
		if !ok {
			return storage.Value{}, false
		}
	}
	if atStart {
		data, n, ok = shortstrings.Concat(padding, paddingN, data, n)
	} else {
		data, n, ok = shortstrings.Concat(data, n, padding, paddingN)
	}
	if !ok {
		return storage.Value{}, false
	}
	if n == 1 && byte(data) < 0x80 {
		return storage.Character(byte(data)), true
	}
	return cx.realm.PackedShortString(data, n), true
}

// NewStringBytes returns a string value containing the canonical WTF-8 bytes s.
func (cx *ExecutionContext) NewStringBytes(s []byte) storage.Value {
	if len(s) == 0 {
		return storage.EmptyString()
	}
	if len(s) == 1 && s[0] < 0x80 {
		return storage.Character(s[0])
	}
	if len(s) <= shortstrings.MaxBytes {
		return cx.ShortString(wtf8.String(s))
	}
	return cx.NewOwnedString(wtf8.String(s))
}
