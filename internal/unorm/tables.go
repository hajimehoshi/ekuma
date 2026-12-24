// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package unorm

import (
	"bytes"
	"cmp"
	"compress/flate"
	_ "embed"
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/xerrors"
)

//go:generate go run gen.go

// The Unicode normalization data is under the Unicode License v3 in internal/unicode/LICENSE.
//
//go:embed tables-17.0.0.deflate
var tables17_0_0 string

//go:embed tables-18.0.0.deflate
var tables18_0_0 string

var tablesCompressed = [unicodeversion.Count]string{
	unicodeversion.V17_0_0: tables17_0_0,
	unicodeversion.V18_0_0: tables18_0_0,
}

type normTable struct {
	data          string
	leafStart     uint32
	mappingsStart uint32
	pairsStart    uint32
	mappings      string
	pairs         string
}

var (
	normTablesOnce [unicodeversion.Count]sync.Once
	normTables     [unicodeversion.Count]normTable
)

func decodeTable(compressed string) normTable {
	r := flate.NewReader(strings.NewReader(compressed))
	defer r.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		panic(&xerrors.InternalError{
			Op:  "unorm",
			Err: err,
		})
	}
	data := buf.String()
	leafStart := binary.LittleEndian.Uint32([]byte(data[:4]))
	mappingsStart := binary.LittleEndian.Uint32([]byte(data[4:8]))
	pairsStart := binary.LittleEndian.Uint32([]byte(data[8:12]))
	return normTable{
		data:          data,
		leafStart:     leafStart,
		mappingsStart: mappingsStart,
		pairsStart:    pairsStart,
		mappings:      data[mappingsStart:pairsStart],
		pairs:         data[pairsStart:],
	}
}

func tableFor(ver unicodeversion.Version) *normTable {
	if !ver.Valid() {
		panic(&xerrors.InternalError{
			Op:  "unorm",
			Err: fmt.Errorf("%w: %s", unicodeversion.ErrUnsupported, ver),
		})
	}
	normTablesOnce[ver].Do(func() {
		normTables[ver] = decodeTable(tablesCompressed[ver])
	})
	return &normTables[ver]
}

// Form is a Unicode normalization form.
type Form int

const (
	NFC Form = iota
	NFD
	NFKC
	NFKD
)

// A property holds the combining class, quick-check and compatibility flags,
// and offset of the length-prefixed UTF-8 decomposition mapping.
type property uint32

func (t *normTable) lookup(r rune) property {
	if r < utf8.RuneSelf || r > utf8.MaxRune {
		return 0
	}
	const (
		leafShift = 4
		leafSize  = 1 << leafShift
		midShift  = 6
		midSize   = 1 << midShift
		topShift  = leafShift + midShift
		headerLen = 12
		midStart  = headerLen + (utf8.MaxRune+1)>>topShift
	)
	midBlock := uint32(t.data[headerLen+int(r>>topShift)])
	midOff := uint32(midStart) + (midBlock*midSize+uint32((r>>leafShift)&(midSize-1)))*2
	leafBlock := uint32(binary.LittleEndian.Uint16([]byte(t.data[midOff : midOff+2])))
	leafOff := t.leafStart + (leafBlock*leafSize+uint32(r&(leafSize-1)))*4
	return property(binary.LittleEndian.Uint32([]byte(t.data[leafOff : leafOff+4])))
}

// CombiningClass returns the canonical combining class of r.
func CombiningClass(r rune) uint8 {
	return CombiningClassVersion(unicodeversion.Default(), r)
}

// CombiningClassVersion returns the canonical combining class of r for the given Unicode version.
func CombiningClassVersion(ver unicodeversion.Version, r rune) uint8 {
	return uint8(tableFor(ver).lookup(r))
}

func (t *normTable) mapping(p property, form Form) string {
	offset := int(p >> 16)
	if offset == 0 || (p&(1<<12) != 0 && (form == NFC || form == NFD)) {
		return ""
	}
	return t.mappings[offset+1 : offset+1+int(t.mappings[offset])]
}

func (p property) quickYes(form Form) bool {
	return p&(1<<(8+form)) == 0
}

// BoundaryBefore reports whether normalization can split immediately before r.
func BoundaryBefore(form Form, r rune) bool {
	return BoundaryBeforeVersion(unicodeversion.Default(), form, r)
}

// BoundaryBeforeVersion reports whether normalization can split immediately before r
// for the given Unicode version.
func BoundaryBeforeVersion(ver unicodeversion.Version, form Form, r rune) bool {
	return tableFor(ver).boundaryBefore(form, r)
}

func (t *normTable) boundaryBefore(form Form, r rune) bool {
	//ekuma:bounded-loop follows single-rune Unicode decomposition chain (fixed depth <= 4)
	for {
		p := t.lookup(r)
		s := t.mapping(p, form)
		if s == "" {
			return uint8(p) == 0 && (form == NFD || form == NFKD || p.quickYes(NFC))
		}
		r, _ = utf8.DecodeRuneInString(s)
	}
}

const (
	hangulBase  = 0xac00
	lBase       = 0x1100
	vBase       = 0x1161
	tBase       = 0x11a7
	lCount      = 19
	vCount      = 21
	tCount      = 28
	hangulCount = lCount * vCount * tCount
)

//ekuma:bounded-recursion bounded by Unicode canonical/compatibility decomposition depth (<= 4)
func appendDecomposed(t *normTable, chars []normChar, r rune, form Form) []normChar {
	if index := r - hangulBase; 0 <= index && index < hangulCount {
		chars = append(chars, newNormChar(lBase+index/(vCount*tCount), 0), newNormChar(vBase+index/tCount%vCount, 0))
		if t := index % tCount; t != 0 {
			chars = append(chars, newNormChar(tBase+t, 0))
		}
		return chars
	}
	p := t.lookup(r)
	mapping := t.mapping(p, form)
	if mapping == "" {
		return append(chars, newNormChar(r, uint8(p)))
	}
	//ekuma:bounded-loop iterates single-rune Unicode decomposition mapping (<= maxDecompLen = 18)
	for _, d := range mapping {
		chars = appendDecomposed(t, chars, d, form)
	}
	return chars
}

func (t *normTable) primaryComposite(a, b rune) (rune, bool) {
	if t.lookup(b).quickYes(NFC) {
		return 0, false
	}
	if l, v := a-lBase, b-vBase; 0 <= l && l < lCount && 0 <= v && v < vCount {
		return hangulBase + (l*vCount+v)*tCount, true
	}
	if lv, t := a-hangulBase, b-tBase; 0 <= lv && lv < hangulCount && lv%tCount == 0 && 0 < t && t < tCount {
		return a + t, true
	}
	key := uint64(a)<<21 | uint64(b)
	// Each composition packs (a<<42 | b<<21 | composite) into a sorted uint64.
	const size = 8
	i, ok := sort.Find(len(t.pairs)/size, func(i int) int {
		return cmp.Compare(key, binary.LittleEndian.Uint64([]byte(t.pairs[i*size:i*size+8]))>>21)
	})
	if !ok {
		return 0, false
	}
	return rune(binary.LittleEndian.Uint64([]byte(t.pairs[i*size:i*size+8])) & (1<<21 - 1)), true
}
