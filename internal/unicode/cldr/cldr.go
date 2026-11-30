// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:generate go run gen.go

// Package cldr holds the data of the Unicode Common Locale Data Repository that Intl uses,
// generated from a CLDR release.
//
// Each table is a [Map] or [Strings] named after the CLDR data it comes from. Locale
// identifiers in the tables are BCP 47 language tags with "und" for the root locale.
//
// The tables are under the Unicode License v3 in internal/unicode/LICENSE.
package cldr

import (
	"bytes"
	"compress/flate"
	"io"
	"iter"
	"slices"
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/xerrors"
)

// Strings is a sorted list of strings.
type Strings struct {
	data string
	// ends holds the end offset in data of each string; a string starts where the previous
	// one ends.
	ends []uint32
}

// Len returns the number of strings in s.
func (s Strings) Len() int {
	return len(s.ends)
}

// At returns the string i of s.
func (s Strings) At(i int) string {
	var start uint32
	if i > 0 {
		start = s.ends[i-1]
	}
	return s.data[start:s.ends[i]]
}

// Index returns the index of x in s, or -1 when s does not contain x.
func (s Strings) Index(x string) int {
	lo, hi := 0, len(s.ends)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		switch c := strings.Compare(s.At(m), x); {
		case c == 0:
			return m
		case c < 0:
			lo = m + 1
		default:
			hi = m
		}
	}
	return -1
}

// Contains reports whether s contains x.
func (s Strings) Contains(x string) bool {
	return s.Index(x) >= 0
}

// Map maps the sorted strings of keys to the strings of values with the same index.
type Map struct {
	keys Strings
	// values holds the values of m, except those that blocks holds, which are empty here.
	values Strings
	blocks *blocks
}

// Lookup returns the value of the key k, and reports whether m has the key.
func (m Map) Lookup(k string) (string, bool) {
	i := m.keys.Index(k)
	if i < 0 {
		return "", false
	}
	return m.Value(i), true
}

// Len returns the number of keys in m.
func (m Map) Len() int {
	return m.keys.Len()
}

// Key returns the key i of m in sorted order.
func (m Map) Key(i int) string {
	return m.keys.At(i)
}

// Value returns the value of the key i of m.
func (m Map) Value(i int) string {
	if v := m.values.At(i); v != "" || m.blocks == nil {
		return v
	}
	return m.blocks.value(i, m.values.data)
}

// blocks holds the values of a Map compressed with DEFLATE in blocks of consecutive keys.
// Every non-empty value of the Map that the Map's values do not hold is in a block. The preset
// dictionary of every block is the end of the data of the Map's values, at most
// [maxDictSize] bytes.
type blocks struct {
	// data is the compressed blocks, one after another.
	data string
	// firstKeys holds the index of the first key of each block. The keys of a block end
	// where the next block starts.
	firstKeys []uint32
	// dataEnds holds the end offset in data of each block; a block starts where the
	// previous one ends.
	dataEnds []uint32
	// valueEnds holds, for each key, the end offset of its value in the inflated block that
	// holds the key; a value starts where the previous one of the same block ends.
	valueEnds []uint32
	// inflated holds the inflated blocks, in the order of firstKeys.
	inflated []inflatedBlock
}

type inflatedBlock struct {
	once sync.Once
	data string
	err  error
}

// maxDictSize is the maximum size of a preset dictionary of DEFLATE.
const maxDictSize = 32 << 10

// value returns the value of the key i, which is in a block, with dict the data of the values
// of the Map.
func (b *blocks) value(i int, dict string) string {
	j, ok := slices.BinarySearch(b.firstKeys, uint32(i))
	if !ok {
		j--
	}
	data := b.block(j, dict)
	var start uint32
	if uint32(i) > b.firstKeys[j] {
		start = b.valueEnds[i-1]
	}
	return data[start:b.valueEnds[i]]
}

// block returns the inflated block j.
func (b *blocks) block(j int, dict string) string {
	ib := &b.inflated[j]
	ib.once.Do(func() {
		ib.data, ib.err = b.inflate(j, dict[max(0, len(dict)-maxDictSize):])
	})
	if ib.err != nil {
		panic(ib.err)
	}
	return ib.data
}

// inflate inflates the block j with the preset dictionary dict.
func (b *blocks) inflate(j int, dict string) (string, error) {
	var start uint32
	if j > 0 {
		start = b.dataEnds[j-1]
	}
	r := flate.NewReaderDict(strings.NewReader(b.data[start:b.dataEnds[j]]), []byte(dict))
	defer r.Close()
	var out bytes.Buffer
	if _, err := io.Copy(&out, r); err != nil {
		return "", &xerrors.InternalError{
			Op:  "inflate CLDR block",
			Err: err,
		}
	}
	return out.String(), nil
}

// Absent is the value of a field of a calendar table that the calendar does not have, although
// the tables that it falls back to have one.
const Absent = "\x00"

// FieldStatus reports the result of looking up a field in a CLDR record.
type FieldStatus uint8

const (
	// FieldMissing means the record does not contain the key; callers should continue inheritance.
	FieldMissing FieldStatus = iota
	// FieldBlocked means the record explicitly blocks inheritance of the key (encoded as [Absent]).
	FieldBlocked
	// FieldPresent means the record contains a concrete value for the key.
	FieldPresent
)

// FieldValue is a field entry yielded by [RecordFields].
type FieldValue struct {
	Value   string
	Blocked bool
}

// Field returns the value of the field key in record, a sequence of fields that each start
// with U+001E and hold a key and a value separated by U+001F, and its [FieldStatus].
func Field(record, key string) (string, FieldStatus) {
	i := 0
	for {
		j := strings.Index(record[i:], key)
		if j < 0 {
			return "", FieldMissing
		}
		j += i
		end := j + len(key)
		if j > 0 && record[j-1] == '\x1e' && end < len(record) && record[end] == '\x1f' {
			v := record[end+1:]
			if k := strings.IndexByte(v, '\x1e'); k >= 0 {
				v = v[:k]
			}
			if v == Absent {
				return "", FieldBlocked
			}
			return v, FieldPresent
		}
		i = j + 1
	}
}

// RecordFields returns the keys and structured values of the fields of record, separating
// blocked ([Absent]) fields from present values.
func RecordFields(record string) iter.Seq2[string, FieldValue] {
	return func(yield func(string, FieldValue) bool) {
		for f := range strings.SplitSeq(record, "\x1e") {
			k, v, ok := strings.Cut(f, "\x1f")
			if !ok {
				continue
			}
			var fv FieldValue
			if v == Absent {
				fv.Blocked = true
			} else {
				fv.Value = v
			}
			if !yield(k, fv) {
				return
			}
		}
	}
}

// Fields returns the keys and values of the fields of record, which is in the form of
// [Field].
func Fields(record string) iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for f := range strings.SplitSeq(record, "\x1e") {
			k, v, ok := strings.Cut(f, "\x1f")
			if ok && !yield(k, v) {
				return
			}
		}
	}
}
