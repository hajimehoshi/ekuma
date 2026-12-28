// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

import (
	"compress/flate"
	"encoding/binary"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
)

type versionTables struct {
	gcAliases              map[string]string
	scriptAliases          map[string]string
	categories             map[string]charSet
	scripts                map[string]charSet
	scriptExtensions       map[string]charSet
	scriptExtensionsListed charSet
	binaryProperties       map[string]charSet
	idStart                charSet
	idContinue             charSet
	simpleFoldPairs        [][2]rune
	simpleUpper            map[rune]rune
	noUpperSingle          charSet
	stringProperties       map[string][]string
}

var (
	baseTables       *versionTables
	baseTablesOnce   sync.Once
	loadedTables     [unicodeversion.Count]*versionTables
	loadedTablesOnce [unicodeversion.Count]sync.Once
)

func getBaseTables() *versionTables {
	baseTablesOnce.Do(func() {
		baseTables = loadBaseTables()
	})
	return baseTables
}

func getVersionTables(ver unicodeversion.Version) *versionTables {
	if !ver.Valid() {
		panic("regexp: unsupported Unicode version " + ver.String())
	}
	if ver == unicodeversion.Latest() {
		return getBaseTables()
	}
	loadedTablesOnce[ver].Do(func() {
		loadedTables[ver] = loadDeltaTables(ver, getBaseTables())
	})
	return loadedTables[ver]
}

func inflateTableData(data string) []byte {
	r := flate.NewReader(strings.NewReader(data))
	raw, err := io.ReadAll(r)
	if err != nil {
		panic("regexp: corrupt Unicode table: " + err.Error())
	}
	if err := r.Close(); err != nil {
		panic("regexp: corrupt Unicode table: " + err.Error())
	}
	return raw
}

type tableDecoder struct {
	buf []byte
}

func (d *tableDecoder) uvarint() uint64 {
	v, n := binary.Uvarint(d.buf)
	if n <= 0 {
		panic("regexp: corrupt Unicode table varint")
	}
	d.buf = d.buf[n:]
	return v
}

func (d *tableDecoder) count() int {
	v := d.uvarint()
	if v > math.MaxInt32 {
		panic("regexp: corrupt Unicode table count")
	}
	return int(v)
}

func (d *tableDecoder) varint() int64 {
	v, n := binary.Varint(d.buf)
	if n <= 0 {
		panic("regexp: corrupt Unicode table varint")
	}
	d.buf = d.buf[n:]
	return v
}

func (d *tableDecoder) str() string {
	n := d.count()
	s := string(d.buf[:n])
	d.buf = d.buf[n:]
	return s
}

func (d *tableDecoder) stringMap() map[string]string {
	n := d.count()
	m := make(map[string]string, n)
	for range n {
		k := d.str()
		v := d.str()
		m[k] = v
	}
	return m
}

func (d *tableDecoder) stringMapDelta(base map[string]string) map[string]string {
	remN := d.count()
	removed := make([]string, remN)
	for i := range remN {
		removed[i] = d.str()
	}
	chgN := d.count()
	if remN == 0 && chgN == 0 {
		return base
	}
	out := maps.Clone(base)
	for _, k := range removed {
		delete(out, k)
	}
	for range chgN {
		k := d.str()
		v := d.str()
		out[k] = v
	}
	return out
}

func (d *tableDecoder) charSet() charSet {
	n := d.count()
	if n == 0 {
		return nil
	}
	out := make(charSet, 2*n)
	var prev rune
	for i := range n {
		lo := prev + rune(d.uvarint())
		hi := lo + rune(d.uvarint())
		out[2*i] = lo
		out[2*i+1] = hi
		prev = hi
	}
	return out
}

func (d *tableDecoder) charSetMap() map[string]charSet {
	n := d.count()
	m := make(map[string]charSet, n)
	for range n {
		k := d.str()
		m[k] = d.charSet()
	}
	return m
}

func (d *tableDecoder) charSetMapDelta(base map[string]charSet) map[string]charSet {
	remN := d.count()
	removed := make([]string, remN)
	for i := range remN {
		removed[i] = d.str()
	}
	chgN := d.count()
	if remN == 0 && chgN == 0 {
		return base
	}
	out := maps.Clone(base)
	for _, k := range removed {
		delete(out, k)
	}
	for range chgN {
		k := d.str()
		diff := d.charSet()
		out[k] = symDiff(base[k], diff)
	}
	return out
}

func (d *tableDecoder) runePairs() [][2]rune {
	n := d.count()
	if n == 0 {
		return nil
	}
	out := make([][2]rune, n)
	var prev rune
	for i := range n {
		from := prev + rune(d.uvarint())
		to := from + rune(d.varint())
		out[i] = [2]rune{from, to}
		prev = from
	}
	return out
}

func (d *tableDecoder) runePairsDelta(base [][2]rune) [][2]rune {
	removed := d.runePairs()
	added := d.runePairs()
	if len(removed) == 0 && len(added) == 0 {
		return base
	}
	remMap := make(map[[2]rune]bool, len(removed))
	for _, p := range removed {
		remMap[p] = true
	}
	out := make([][2]rune, 0, len(base)-len(removed)+len(added))
	for _, p := range base {
		if !remMap[p] {
			out = append(out, p)
		}
	}
	out = append(out, added...)
	slices.SortFunc(out, func(a, b [2]rune) int {
		if a[0] != b[0] {
			return int(a[0] - b[0])
		}
		return int(a[1] - b[1])
	})
	return out
}

func (d *tableDecoder) simpleUpperDelta(base map[rune]rune) map[rune]rune {
	removed := d.runePairs()
	added := d.runePairs()
	if len(removed) == 0 && len(added) == 0 {
		return base
	}
	out := maps.Clone(base)
	for _, p := range removed {
		delete(out, p[0])
	}
	for _, p := range added {
		out[p[0]] = p[1]
	}
	return out
}

func (d *tableDecoder) stringSliceMap() map[string][]string {
	n := d.count()
	m := make(map[string][]string, n)
	for range n {
		k := d.str()
		ln := d.count()
		list := make([]string, ln)
		for i := range ln {
			list[i] = d.str()
		}
		m[k] = list
	}
	return m
}

func (d *tableDecoder) stringSliceMapDelta(base map[string][]string) map[string][]string {
	remKeysN := d.count()
	remKeys := make([]string, remKeysN)
	for i := range remKeysN {
		remKeys[i] = d.str()
	}
	chgN := d.count()
	if remKeysN == 0 && chgN == 0 {
		return base
	}
	out := maps.Clone(base)
	for _, k := range remKeys {
		delete(out, k)
	}
	for range chgN {
		k := d.str()
		remN := d.count()
		remSet := make(map[string]bool, remN)
		for range remN {
			remSet[d.str()] = true
		}
		addN := d.count()
		baseList := base[k]
		list := make([]string, 0, len(baseList)-remN+addN)
		for _, s := range baseList {
			if !remSet[s] {
				list = append(list, s)
			}
		}
		for range addN {
			list = append(list, d.str())
		}
		out[k] = list
	}
	return out
}

func symDiff(a, b charSet) charSet {
	if len(b) == 0 {
		return a
	}
	if len(a) == 0 {
		return b
	}
	return a.subtract(b, poll.Bounded).union(b.subtract(a, poll.Bounded))
}

func loadBaseTables() *versionTables {
	d := tableDecoder{buf: inflateTableData(baseTableData)}
	t := &versionTables{
		gcAliases:              d.stringMap(),
		scriptAliases:          d.stringMap(),
		categories:             d.charSetMap(),
		scripts:                d.charSetMap(),
		scriptExtensions:       d.charSetMap(),
		scriptExtensionsListed: d.charSet(),
		binaryProperties:       d.charSetMap(),
		simpleFoldPairs:        d.runePairs(),
	}
	upperPairs := d.runePairs()
	t.simpleUpper = make(map[rune]rune, len(upperPairs))
	for _, p := range upperPairs {
		t.simpleUpper[p[0]] = p[1]
	}
	t.noUpperSingle = d.charSet()
	t.stringProperties = d.stringSliceMap()
	t.idStart = t.binaryProperties["ID_Start"]
	t.idContinue = t.binaryProperties["ID_Continue"]
	return t
}

func loadDeltaTables(ver unicodeversion.Version, base *versionTables) *versionTables {
	d := tableDecoder{buf: inflateTableData(deltaTableData[ver])}
	t := &versionTables{
		gcAliases:              d.stringMapDelta(base.gcAliases),
		scriptAliases:          d.stringMapDelta(base.scriptAliases),
		categories:             d.charSetMapDelta(base.categories),
		scripts:                d.charSetMapDelta(base.scripts),
		scriptExtensions:       d.charSetMapDelta(base.scriptExtensions),
		scriptExtensionsListed: symDiff(base.scriptExtensionsListed, d.charSet()),
		binaryProperties:       d.charSetMapDelta(base.binaryProperties),
		simpleFoldPairs:        d.runePairsDelta(base.simpleFoldPairs),
		simpleUpper:            d.simpleUpperDelta(base.simpleUpper),
		noUpperSingle:          symDiff(base.noUpperSingle, d.charSet()),
		stringProperties:       d.stringSliceMapDelta(base.stringProperties),
	}
	t.idStart = t.binaryProperties["ID_Start"]
	t.idContinue = t.binaryProperties["ID_Continue"]
	return t
}
