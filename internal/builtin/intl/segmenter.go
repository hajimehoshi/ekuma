// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl

import (
	"slices"
	"sort"

	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/intl/segment"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// segmenterData holds the internal slots of an Intl.Segmenter object.
type segmenterData struct {
	locale      string
	granularity string
}

func (sd *segmenterData) kind() segment.Granularity {
	switch sd.granularity {
	case "word":
		return segment.Word
	case "sentence":
		return segment.Sentence
	}
	return segment.Grapheme
}

const (
	// segmentLargeThreshold is the byte length above which segmentsData avoids materializing
	// full-string rune, index, and boundary slices.
	segmentLargeThreshold = 1 << 17
	// segmentBlockBytes is the byte spacing between UTF-16/WTF-8 checkpoints for large non-ASCII strings.
	segmentBlockBytes = 1 << 12
	// segmentIterWindowBytes is the target window size for lazy iterator advancement on large strings.
	segmentIterWindowBytes = 1 << 14
)

type segmentWindow struct {
	startByte int
	endByte   int
	startUnit int
	ascii     bool
	// segBytes and segUnits record the byte and UTF-16 unit offset of each boundary in bounds
	// relative to the window start. Nil when ascii is true.
	segBytes []int32
	segUnits []int32
	bounds   []segment.Boundary
}

// segmentsData holds the internal slots of a Segments object.
type segmentsData struct {
	segmenter *segmenterData
	str       value.Value
	large     bool
	ascii     bool
	// Small-string fields (used when !large):
	// runes are the code points of a non-ASCII string until bounds are computed.
	// Nil for pure-ASCII strings and once bounds are set.
	runes []rune
	// units are the code unit indices of the runes, with the length of the string last.
	// Nil for pure-ASCII strings, where rune index, code unit index, and byte offset are equal.
	units []int32
	// bytes are the WTF-8 byte offsets of the runes in str, with len(str.String()) last.
	// Nil for pure-ASCII strings.
	bytes []int32
	// bounds are computed on first use.
	bounds []segment.Boundary

	// Large-string fields (used when large):
	totalUnits int
	blockBytes []int32
	blockUnits []int32
	wins       [4]segmentWindow
}

func newSegmentsData(cx *engine.ExecutionContext, sd *segmenterData, str value.Value, s wtf8.String) *segmentsData {
	cx.PollStep()
	if len(s) > segmentLargeThreshold {
		return &segmentsData{
			segmenter:  sd,
			str:        str,
			large:      true,
			ascii:      engine.KnownASCII(str),
			totalUnits: -1,
		}
	}
	var ascii bool
	var nonASCIIStart int
	if engine.KnownASCII(str) {
		ascii = true
	} else if len(s) <= poll.Interval {
		ascii = str.IsASCII(cx)
	} else {
		ascii = true
		for base, end := range poll.Ranges(cx, len(s), poll.Interval) {
			if !wtf8.IsASCII(s[base:end]) {
				ascii = false
				nonASCIIStart = base
				break
			}
		}
	}
	if ascii {
		// Pure ASCII: every byte is one rune and one UTF-16 code unit, so units and bytes
		// are identity mappings and runes are materialized only if boundaries are requested.
		return &segmentsData{
			segmenter: sd,
			str:       str,
			ascii:     true,
		}
	}
	// Every code point starts with a byte that is not a continuation byte.
	n := nonASCIIStart
	var pace poll.Pacer
	for i := nonASCIIStart; i < len(s); i++ {
		pace.Step(cx)
		if s[i]&0xC0 != 0x80 {
			n++
		}
	}
	pace.Flush(cx)
	d := &segmentsData{
		segmenter: sd,
		str:       str,
		runes:     poll.MakeSliceCap[rune](cx, 0, n),
		units:     poll.MakeSliceCap[int32](cx, 0, n+1),
		bytes:     poll.MakeSliceCap[int32](cx, 0, n+1),
	}
	var u, off int32
	var p poll.Pacer
	for len(s) > 0 {
		p.Step(cx)
		r, size := wtf8.DecodeRune(s)
		s = s[size:]
		d.runes = append(d.runes, r)
		d.units = append(d.units, u)
		d.bytes = append(d.bytes, off)
		off += int32(size)
		if r > 0xFFFF {
			u += 2
		} else {
			u++
		}
	}
	d.units = append(d.units, u)
	d.bytes = append(d.bytes, off)
	p.Flush(cx)
	return d
}

func (d *segmentsData) ensureCheckpoints(cx *engine.ExecutionContext) {
	if d.ascii || d.totalUnits >= 0 {
		return
	}
	s := d.str.String()
	// Check ASCII in polled chunks first; pure ASCII needs no checkpoint table.
	allASCII := true
	for base, end := range poll.Ranges(cx, len(s), poll.Interval) {
		if !wtf8.IsASCII(s[base:end]) {
			allASCII = false
			break
		}
	}
	if allASCII {
		d.ascii = true
		d.totalUnits = len(s)
		return
	}
	estBlocks := len(s)/segmentBlockBytes + 2
	d.blockBytes = poll.MakeSliceCap[int32](cx, 0, estBlocks)
	d.blockUnits = poll.MakeSliceCap[int32](cx, 0, estBlocks)
	var off, u int32
	nextBlock := int32(0)
	var p poll.Pacer
	for int(off) < len(s) {
		p.Step(cx)
		if off >= nextBlock {
			d.blockBytes = append(d.blockBytes, off)
			d.blockUnits = append(d.blockUnits, u)
			nextBlock = off + segmentBlockBytes
		}
		r, size := wtf8.DecodeRune(s[off:])
		off += int32(size)
		if r > 0xFFFF {
			u += 2
		} else {
			u++
		}
	}
	d.blockBytes = append(d.blockBytes, off)
	d.blockUnits = append(d.blockUnits, u)
	d.totalUnits = int(u)
	p.Flush(cx)
}

func (d *segmentsData) unitToByte(cx *engine.ExecutionContext, n int) int {
	if d.ascii {
		return n
	}
	d.ensureCheckpoints(cx)
	if d.ascii {
		return n
	}
	bi, found := slices.BinarySearch(d.blockUnits, int32(n))
	if !found {
		bi--
	}
	s := d.str.String()
	off := int(d.blockBytes[bi])
	u := int(d.blockUnits[bi])
	//ekuma:bounded-loop binary-searches checkpoint table then scans within one segmentBlockBytes (4096-byte) block
	for off < len(s) {
		r, size := wtf8.DecodeRune(s[off:])
		ru := 1
		if r > 0xFFFF {
			ru = 2
		}
		if u+ru > n {
			return off
		}
		u += ru
		off += size
	}
	return len(s)
}

func (d *segmentsData) byteToUnit(cx *engine.ExecutionContext, byteOff int) int {
	if d.ascii {
		return byteOff
	}
	d.ensureCheckpoints(cx)
	if d.ascii {
		return byteOff
	}
	bi, found := slices.BinarySearch(d.blockBytes, int32(byteOff))
	if !found {
		bi--
	}
	s := d.str.String()
	off := int(d.blockBytes[bi])
	u := int(d.blockUnits[bi])
	//ekuma:bounded-loop binary-searches checkpoint table then scans within one segmentBlockBytes (4096-byte) block
	for off < byteOff {
		r, size := wtf8.DecodeRune(s[off:])
		off += size
		if r > 0xFFFF {
			u += 2
		} else {
			u++
		}
	}
	return u
}

func (d *segmentsData) buildWindow(cx *engine.ExecutionContext, startByte, endByte int) segmentWindow {
	s := d.str.String()[startByte:endByte]
	startUnit := d.byteToUnit(cx, startByte)
	if d.ascii {
		return segmentWindow{
			startByte: startByte,
			endByte:   endByte,
			startUnit: startUnit,
			ascii:     true,
			bounds:    segment.BoundariesASCII(cx, cx.UnicodeVersion(), d.segmenter.kind(), string(s), d.segmenter.locale),
		}
	}
	var n int
	var p poll.Pacer
	for i := 0; i < len(s); i++ {
		p.Step(cx)
		if s[i]&0xC0 != 0x80 {
			n++
		}
	}
	p.Flush(cx)
	runes := poll.MakeSlice[rune](cx, n)
	var off int
	for i := 0; i < n; i++ {
		p.Step(cx)
		r, size := wtf8.DecodeRune(s[off:])
		runes[i] = r
		off += size
	}
	p.Flush(cx)
	bounds := segment.Boundaries(cx, cx.UnicodeVersion(), d.segmenter.kind(), runes, d.segmenter.locale)
	segBytes := poll.MakeSlice[int32](cx, len(bounds))
	segUnits := poll.MakeSlice[int32](cx, len(bounds))
	var byteOff, unitOff int32
	var k int
	for i, r := range runes {
		p.Step(cx)
		if k < len(bounds) && int(bounds[k].Index()) == i {
			segBytes[k] = byteOff
			segUnits[k] = unitOff
			k++
		}
		switch {
		case r < 0x80:
			byteOff++
			unitOff++
		case r < 0x800:
			byteOff += 2
			unitOff++
		case r <= 0xFFFF:
			byteOff += 3
			unitOff++
		default:
			byteOff += 4
			unitOff += 2
		}
	}
	if k < len(bounds) {
		segBytes[k] = byteOff
		segUnits[k] = unitOff
	}
	p.Flush(cx)
	return segmentWindow{
		startByte: startByte,
		endByte:   endByte,
		startUnit: startUnit,
		segBytes:  segBytes,
		segUnits:  segUnits,
		bounds:    bounds,
	}
}

func (d *segmentsData) findSafeWindowEnd(cx *engine.ExecutionContext, fromByte, minEndByte int) int {
	s := d.str.String()
	if fromByte >= len(s) {
		return len(s)
	}
	kind := d.segmenter.kind()
	ver := cx.UnicodeVersion()
	prev, size := wtf8.DecodeRune(s[fromByte:])
	pos := fromByte + size
	var p poll.Pacer
	for pos < len(s) {
		p.Step(cx)
		next, nsize := wtf8.DecodeRune(s[pos:])
		if pos >= minEndByte && segment.SafeBreak(ver, kind, prev, next) {
			p.Flush(cx)
			return pos
		}
		prev = next
		pos += nsize
	}
	p.Flush(cx)
	return len(s)
}

func (d *segmentsData) findSafeWindowStart(cx *engine.ExecutionContext, byteOff int) int {
	if byteOff <= 0 {
		return 0
	}
	s := d.str.String()
	kind := d.segmenter.kind()
	ver := cx.UnicodeVersion()
	next, _ := wtf8.DecodeRune(s[byteOff:])
	pos := byteOff
	var p poll.Pacer
	for pos > 0 {
		p.Step(cx)
		prev, psize := wtf8.DecodeLastRune(s[:pos])
		if segment.SafeBreak(ver, kind, prev, next) {
			p.Flush(cx)
			return pos
		}
		next = prev
		pos -= psize
	}
	p.Flush(cx)
	return 0
}

func (d *segmentsData) segmentDataFromWindow(cx *engine.ExecutionContext, w *segmentWindow, k int) value.Value {
	var seg wtf8.String
	var index float64
	if w.ascii {
		start, end := w.bounds[k].Index(), w.bounds[k+1].Index()
		seg = d.str.String()[w.startByte+int(start) : w.startByte+int(end)]
		index = float64(w.startUnit + int(start))
	} else {
		seg = d.str.String()[w.startByte+int(w.segBytes[k]) : w.startByte+int(w.segBytes[k+1])]
		index = float64(w.startUnit + int(w.segUnits[k]))
	}
	keys := [4]value.PropKey{
		value.NamedKey(cx.Intern("segment")),
		value.NamedKey(cx.Intern("index")),
		value.NamedKey(cx.Intern("input")),
	}
	vals := [4]value.Value{cx.SliceExistingString(d.str, seg), value.Number(index), d.str}
	propertyCount := 3
	if d.segmenter.granularity == "word" {
		keys[3] = value.NamedKey(cx.Intern("isWordLike"))
		vals[3] = value.Bool(w.bounds[k+1].IsWordLike())
		propertyCount++
	}
	return value.ObjectValue(cx.NewObjectFromProperties(keys[:propertyCount], vals[:propertyCount]))
}

func (d *segmentsData) containingLarge(cx *engine.ExecutionContext, n int) value.Value {
	byteOff := d.unitToByte(cx, n)
	var w *segmentWindow
	for i := range d.wins {
		if d.wins[i].endByte > d.wins[i].startByte && byteOff >= d.wins[i].startByte && byteOff < d.wins[i].endByte {
			if i > 0 {
				hit := d.wins[i]
				copy(d.wins[1:i+1], d.wins[0:i])
				d.wins[0] = hit
			}
			w = &d.wins[0]
			break
		}
	}
	if w == nil {
		winStart := d.findSafeWindowStart(cx, byteOff)
		winEnd := d.findSafeWindowEnd(cx, byteOff, byteOff+1)
		copy(d.wins[1:], d.wins[:len(d.wins)-1])
		d.wins[0] = d.buildWindow(cx, winStart, winEnd)
		w = &d.wins[0]
	}
	relUnit := n - w.startUnit
	var k int
	if w.ascii {
		bs := w.bounds
		k = sort.Search(len(bs), func(i int) bool { return bs[i].Index() > int32(relUnit) }) - 1
	} else {
		k = sort.Search(len(w.segUnits), func(i int) bool { return w.segUnits[i] > int32(relUnit) }) - 1
	}
	return d.segmentDataFromWindow(cx, w, k)
}

func (d *segmentsData) boundaries(cx *engine.ExecutionContext) []segment.Boundary {
	if d.bounds == nil {
		if d.units == nil {
			s := d.str.String()
			if len(s) == 0 {
				return nil
			}
			d.bounds = segment.BoundariesASCII(cx, cx.UnicodeVersion(), d.segmenter.kind(), string(s), d.segmenter.locale)
		} else {
			d.bounds = segment.Boundaries(cx, cx.UnicodeVersion(), d.segmenter.kind(), d.runes, d.segmenter.locale)
			d.runes = nil
		}
	}
	return d.bounds
}

// length returns the number of the code units of the string.
func (d *segmentsData) length(cx *engine.ExecutionContext) int {
	if d.large {
		if d.ascii {
			return d.str.StringByteLength()
		}
		d.ensureCheckpoints(cx)
		return d.totalUnits
	}
	if d.units == nil {
		return d.str.StringByteLength()
	}
	return int(d.units[len(d.units)-1])
}

// segmentAt returns the index of the segment that contains the code unit n.
func (d *segmentsData) segmentAt(cx *engine.ExecutionContext, n int) int {
	// The rune that contains the code unit n.
	ri := n
	if d.units != nil {
		var found bool
		ri, found = slices.BinarySearch(d.units, int32(n))
		if !found {
			ri--
		}
	}
	bs := d.boundaries(cx)
	return sort.Search(len(bs), func(i int) bool { return bs[i].Index() > int32(ri) }) - 1
}

// segmentData implements CreateSegmentDataObject for segment k.
func (d *segmentsData) segmentData(cx *engine.ExecutionContext, k int) value.Value {
	start, end := d.bounds[k].Index(), d.bounds[k+1].Index()
	var seg wtf8.String
	var index float64
	if d.units == nil {
		seg = d.str.String()[start:end]
		index = float64(start)
	} else {
		seg = d.str.String()[d.bytes[start]:d.bytes[end]]
		index = float64(d.units[start])
	}
	keys := [4]value.PropKey{
		value.NamedKey(cx.Intern("segment")),
		value.NamedKey(cx.Intern("index")),
		value.NamedKey(cx.Intern("input")),
	}
	vals := [4]value.Value{cx.SliceExistingString(d.str, seg), value.Number(index), d.str}
	propertyCount := 3
	if d.segmenter.granularity == "word" {
		keys[3] = value.NamedKey(cx.Intern("isWordLike"))
		vals[3] = value.Bool(d.bounds[k+1].IsWordLike())
		propertyCount++
	}
	return value.ObjectValue(cx.NewObjectFromProperties(keys[:propertyCount], vals[:propertyCount]))
}

// segmentIteratorData holds the internal slots of a Segment Iterator object.
type segmentIteratorData struct {
	segments *segmentsData
	// next is the index of the next segment (for small strings) or the index inside win (for large strings).
	next int
	// bytePos and win are used for lazy windowed iteration of large strings.
	bytePos int
	win     segmentWindow
}

// newSegmenter implements the Intl.Segmenter constructor.
func newSegmenter(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	nt := cx.GetNewTarget()
	if nt == nil {
		cx.ThrowTypeError("constructor Intl.Segmenter requires 'new'")
	}
	proto := cx.GetPrototypeFromConstructor(nt, value.IntrinsicIntlSegmenterPrototype)
	requested := canonicalizeLocaleList(cx, arg(args, 0))
	// GetOptionsObject.
	options := getOptionsObject(cx, arg(args, 1), "Intl.Segmenter")
	bestFit := localeMatcher(cx, options)
	res := locale.ResolveLocale(cx, requested, defaultLocale(cx), bestFit, nil)
	sd := &segmenterData{
		locale:      res.Locale,
		granularity: getStringOption(cx, options, "granularity", "grapheme", "grapheme", "word", "sentence"),
	}
	return value.ObjectValue(cx.NewIntlObject(proto, sd))
}

func requireSegmenter(cx *engine.ExecutionContext, sd *segmenterData, name string) {
	if sd == nil {
		cx.ThrowTypeError("Intl.Segmenter.prototype." + name + " called on an object that is not an Intl.Segmenter")
	}
}

func requireSegments(cx *engine.ExecutionContext, d *segmentsData, name string) {
	if d == nil {
		cx.ThrowTypeError("%Segments.prototype%." + name + " called on an object that is not a Segments object")
	}
}

var (
	nativeNewSegmenter             = engine.RegisterNative(newSegmenter)
	nativeSegmenterResolvedOptions = engine.RegisterNative(segmenterResolvedOptions)
	nativeSegmenterSegment         = engine.RegisterNative(segmenterSegment)
	nativeSegmentsContaining       = engine.RegisterNative(segmentsContaining)
	nativeSegmentsIterator         = engine.RegisterNative(segmentsIterator)
	nativeSegmentIteratorNext      = engine.RegisterNative(segmentIteratorNext)
)

// initSegmenter defines Intl.Segmenter.
func initSegmenter(cx *engine.ExecutionContext, ns *value.Object) {
	ctor, proto := constructor(cx, ns, "Segmenter", 0, value.IntrinsicIntlSegmenterPrototype, nativeNewSegmenter)

	segmentsProto := cx.NewObject(cx.Intrinsic(value.IntrinsicObjectPrototype))
	cx.SetIntrinsic(value.IntrinsicIntlSegmentsPrototype, segmentsProto)
	iterProto := cx.NewObject(cx.Intrinsic(value.IntrinsicIteratorPrototype))
	cx.SetIntrinsic(value.IntrinsicIntlSegmentIteratorPrototype, iterProto)

	method(cx, ctor, "supportedLocalesOf", 1, nativeSupportedLocalesOf)
	method(cx, proto, "resolvedOptions", 0, nativeSegmenterResolvedOptions)
	method(cx, proto, "segment", 1, nativeSegmenterSegment)
	cx.Define(proto, cx.WellKnownSymbol(value.SymbolToStringTag), cx.SharedStringUnpolled("Intl.Segmenter"), value.FlagConfigurable)

	method(cx, segmentsProto, "containing", 1, nativeSegmentsContaining)
	cx.Define(segmentsProto, cx.WellKnownSymbol(value.SymbolIterator), value.ObjectValue(cx.NewNative("[Symbol.iterator]", 0, nativeSegmentsIterator)), value.FlagsHidden)

	method(cx, iterProto, "next", 0, nativeSegmentIteratorNext)
	cx.Define(iterProto, cx.WellKnownSymbol(value.SymbolToStringTag), cx.SharedStringUnpolled("Segmenter String Iterator"), value.FlagConfigurable)
}

func segmenterResolvedOptions(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	sd, _ := value.IntlData(this).(*segmenterData)
	requireSegmenter(cx, sd, "resolvedOptions")
	out := cx.NewObjectFromProperties(
		[]value.PropKey{value.NamedKey(cx.Intern("locale")), value.NamedKey(cx.Intern("granularity"))},
		[]value.Value{cx.NewString(wtf8.FromASCII(sd.locale)), cx.NewString(wtf8.FromASCII(sd.granularity))},
	)
	return value.ObjectValue(out)
}

func segmenterSegment(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	sd, _ := value.IntlData(this).(*segmenterData)
	requireSegmenter(cx, sd, "segment")
	str := cx.ToStringValue(arg(args, 0))
	return value.ObjectValue(cx.NewIntlObject(cx.Intrinsic(value.IntrinsicIntlSegmentsPrototype), newSegmentsData(cx, sd, str, str.String())))
}

func segmentsContaining(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	d, _ := value.IntlData(this).(*segmentsData)
	requireSegments(cx, d, "containing")
	n := cx.ToIntegerOrInfinity(arg(args, 0))
	if n < 0 || n >= float64(d.length(cx)) {
		return value.Undefined
	}
	if d.large {
		return d.containingLarge(cx, int(n))
	}
	return d.segmentData(cx, d.segmentAt(cx, int(n)))
}

func segmentsIterator(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	d, _ := value.IntlData(this).(*segmentsData)
	requireSegments(cx, d, "[Symbol.iterator]")
	return value.ObjectValue(cx.NewIntlObject(cx.Intrinsic(value.IntrinsicIntlSegmentIteratorPrototype), &segmentIteratorData{
		segments: d,
	}))
}

func segmentIteratorNext(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	it, ok := value.IntlData(this).(*segmentIteratorData)
	if !ok {
		cx.ThrowTypeError("%SegmentIteratorPrototype%.next called on an object that is not a Segment Iterator")
	}
	d := it.segments
	if d == nil {
		return cx.CreateIterResultObject(value.Undefined, true)
	}
	if d.large {
		if it.next+1 >= len(it.win.bounds) {
			totalBytes := d.str.StringByteLength()
			if it.bytePos >= totalBytes {
				it.segments = nil
				it.win = segmentWindow{}
				return cx.CreateIterResultObject(value.Undefined, true)
			}
			winStart := it.bytePos
			winEnd := d.findSafeWindowEnd(cx, winStart, min(winStart+segmentIterWindowBytes, totalBytes))
			it.win = d.buildWindow(cx, winStart, winEnd)
			it.next = 0
		}
		v := d.segmentDataFromWindow(cx, &it.win, it.next)
		it.next++
		if it.next+1 >= len(it.win.bounds) {
			it.bytePos = it.win.endByte
			it.win = segmentWindow{}
			if it.bytePos >= d.str.StringByteLength() {
				it.segments = nil
			}
		}
		return cx.CreateIterResultObject(v, false)
	}
	bs := d.boundaries(cx)
	if it.next+1 >= len(bs) {
		it.segments = nil
		it.win = segmentWindow{}
		return cx.CreateIterResultObject(value.Undefined, true)
	}
	v := d.segmentData(cx, it.next)
	it.next++
	if it.next+1 >= len(bs) {
		it.segments = nil
	}
	return cx.CreateIterResultObject(v, false)
}
