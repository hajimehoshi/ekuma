// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"encoding/binary"
	"math"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func ValueIsShortString(v Value) bool {
	return v.IsString() && len(ObjectRawString(v.o)) <= shortstrings.MaxBytes
}

// ValueShortStringBits returns the packed bytes of v. v must be a short string.
func ValueShortStringBits(v Value) uint64 {
	if ValidateExec && !ValueIsShortString(v) {
		panic("storage: ShortStringBits on a non-short string")
	}
	return math.Float64bits(v.n)
}

// PackedShortString returns the bytes and byte length of v, if it is a short string.
// The first byte occupies the low bits.
func (v Value) PackedShortString() (uint64, int, bool) {
	if v.IsString() {
		if n := len(ObjectRawString(v.o)); n <= shortstrings.MaxBytes {
			return math.Float64bits(v.n), n, true
		}
	}
	return 0, 0, false
}

// RealmPackedShortString returns the short string of length n whose packed bytes are data.
func RealmPackedShortString(r *RealmPart, data uint64, n int) Value {
	return Value{
		n: math.Float64frombits(data),
		o: shortStringSentinels[n],
	}
}

func RealmShortString(r *RealmPart, s wtf8.String) Value {
	if ValidateExec && !wtf8.IsCanonical(s) {
		panic("storage: ShortString with non-canonical WTF-8")
	}
	return Value{
		n: math.Float64frombits(shortstrings.Pack(s)),
		o: shortStringSentinels[len(s)],
	}
}

// NewString returns the string s as a value.
func (r *RealmPart) NewString(s wtf8.String) Value {
	if r != nil && r.Space != nil {
		return realmNewString(r, &r.Poller, s)
	}
	return realmNewString(r, poll.Noop{}, s)
}

// NewStringUnpolled returns the string s as a value without polling.
func (r *RealmPart) NewStringUnpolled(s wtf8.String) Value {
	return realmNewString(r, poll.Noop{}, s)
}

func realmNewString[P poll.Mode](r *RealmPart, p P, s wtf8.String) Value {
	if len(s) >= precomputedStringBytes {
		return r.stringWithLength(s, wtf8.LenMode(p, s), len(s))
	}
	return r.smallString(s)
}

func (r *RealmPart) smallString(s wtf8.String) Value {
	if ValidateExec && !wtf8.IsCanonical(s) {
		panic("storage: NewString with non-canonical WTF-8")
	}
	switch len(s) {
	case 0:
		return EmptyString()
	case 1:
		if s[0] < 0x80 {
			return Character(s[0])
		}
	}
	if len(s) <= shortstrings.MaxBytes {
		return RealmShortString(r, s)
	}
	return Value{
		o: newText(&textObject{
			kind:  KindString,
			shape: sharedStringShape,
			text:  s,
		}),
	}
}

// NewStringWithBacking returns s as a string value with a backing buffer of backingLen bytes.
func (r *RealmPart) NewStringWithBacking(s wtf8.String, backingLen int) Value {
	if backingLen <= len(s) || backingLen < limits.MinDetachBackingBytes {
		return r.NewString(s)
	}
	if limits.ShouldDetach(len(s), backingLen) {
		var poller poll.Poller
		if r.Space != nil {
			poller = &r.Poller
		}
		return r.NewString(wtf8.Clone(poller, s))
	}
	return r.newSlicedString(s, backingLen)
}

// NewBackedString returns s as a string value, detaching or preserving its backing size as needed.
func (r *RealmPart) NewBackedString(s wtf8.BackedString) Value {
	//ekuma:bounded-wtf8 canonical WTF-8 or valid UTF-8 BackedString
	return r.NewStringWithBacking(wtf8.String(s.Str), s.Backing)
}

// NewStringWithBackingUnpolled returns s as a string value with a backing buffer of backingLen bytes without polling.
func (r *RealmPart) NewStringWithBackingUnpolled(s wtf8.String, backingLen int) Value {
	if backingLen <= len(s) || backingLen < limits.MinDetachBackingBytes {
		return r.NewStringUnpolled(s)
	}
	if limits.ShouldDetach(len(s), backingLen) {
		return r.NewStringUnpolled(wtf8.CloneUnpolled(s))
	}
	return r.newSlicedStringUnpolled(s, backingLen)
}

// NewBackedStringUnpolled returns s as a string value without polling, detaching or preserving its backing size as needed.
func (r *RealmPart) NewBackedStringUnpolled(s wtf8.BackedString) Value {
	//ekuma:bounded-wtf8 canonical WTF-8 or valid UTF-8 BackedString
	return r.NewStringWithBackingUnpolled(wtf8.String(s.Str), s.Backing)
}

// NewOwnedString returns the string s as a value whose backing text is owned at its own length.
func (r *RealmPart) NewOwnedString(s wtf8.String) Value {
	v := r.NewString(s)
	if !ValueIsShortString(v) && len(s) < limits.MinDetachBackingBytes {
		v.o.flags |= objOwnedText
	}
	return v
}

// NewBuilderString returns b's text as a string value.
func (r *RealmPart) NewBuilderString(b *wtf8.Builder) Value {
	var poller poll.Poller
	if r.Space != nil {
		poller = &r.Poller
	}
	s, c := b.OwnString(poller)
	n := len(s)
	if n <= shortstrings.MaxBytes {
		return r.NewString(s)
	}
	if limits.ShouldDetach(n, c) {
		return r.NewOwnedString(wtf8.Clone(poller, s))
	}
	if c >= limits.MinDetachBackingBytes && n < c {
		return r.newSlicedString(s, c)
	}
	v := r.NewString(s)
	if c < limits.MinDetachBackingBytes {
		v.o.flags |= objOwnedText
	}
	return v
}

// NewStdBuilderString returns b's canonical WTF-8 text as a string value.
// When ascii is true, b must contain ASCII bytes only.
func (r *RealmPart) NewStdBuilderString(b *strings.Builder, ascii bool) Value {
	return r.newBuilderString(b.String(), b.Cap(), ascii)
}

// NewASCIIBuilderString returns b's ASCII text as a string value.
func (r *RealmPart) NewASCIIBuilderString(b *strings.Builder) Value {
	return r.NewStdBuilderString(b, true)
}

// NewChargedBuilderString returns b's canonical WTF-8 text as a string value.
// When ascii is true, b must contain ASCII bytes only.
func (r *RealmPart) NewChargedBuilderString(b *poll.StringBuilder, ascii bool) Value {
	return r.newBuilderString(b.String(), b.Cap(), ascii)
}

// NewChargedASCIIBuilderString returns b's ASCII text as a string value.
func (r *RealmPart) NewChargedASCIIBuilderString(b *poll.StringBuilder) Value {
	return r.NewChargedBuilderString(b, true)
}

func (r *RealmPart) newBuilderString(raw string, c int, ascii bool) Value {
	n := len(raw)
	if n == 0 {
		return EmptyString()
	}
	if n == 1 && raw[0] < 0x80 {
		return Character(raw[0])
	}
	if n <= shortstrings.MaxBytes {
		//ekuma:bounded-wtf8 canonical WTF-8 string builder contents
		s := wtf8.String(raw)
		if ValidateExec && ascii && !wtf8.IsASCII(s) {
			panic("storage: NewStdBuilderString non-ASCII string with ascii=true")
		}
		return RealmShortString(r, s)
	}
	//ekuma:bounded-wtf8 canonical WTF-8 string builder contents
	s := wtf8.String(raw)
	if (c > maxBuilderSlack && n <= c/4) || limits.ShouldDetach(n, c) {
		if ascii && n <= maxDetachBytes {
			if ValidateExec && !wtf8.IsASCII(s) {
				panic("storage: NewStdBuilderString non-ASCII string with ascii=true")
			}
			return r.newInlineASCIIString(s)
		}
		var poller poll.Poller
		if r.Space != nil {
			poller = &r.Poller
		}
		s = wtf8.Clone(poller, s)
		c = n
	}
	if c >= limits.MinDetachBackingBytes && n < c {
		if ascii {
			if ValidateExec && !wtf8.IsASCII(s) {
				panic("storage: NewStdBuilderString non-ASCII string with ascii=true")
			}
			return r.newSlicedASCIIString(s, c)
		}
		return r.newSlicedString(s, c)
	}
	var v Value
	if ascii {
		if ValidateExec && !wtf8.IsASCII(s) {
			panic("storage: NewStdBuilderString non-ASCII string with ascii=true")
		}
		v = r.newLongASCIIString(s)
	} else {
		v = r.NewString(s)
	}
	if !ValueIsShortString(v) && c < limits.MinDetachBackingBytes {
		v.o.flags |= objOwnedText
	}
	return v
}

func realmSharedString[P poll.Mode](r *RealmPart, p P, s wtf8.String) Value {
	if r != nil && r.Space != nil {
		if o := spaceLookupInterned(r.Space, p, s); o != nil {
			return ObjectValue(o)
		}
	}
	return realmNewString(r, p, s)
}

// SharedString returns the string s as a value that may be the same object as a property key
// with the same contents.
func (r *RealmPart) SharedString(s wtf8.String) Value {
	if r != nil && r.Space != nil {
		return realmSharedString(r, &r.Poller, s)
	}
	return realmSharedString(r, poll.Noop{}, s)
}

// SharedStringUnpolled returns the string s as a shared string value without polling.
func (r *RealmPart) SharedStringUnpolled(s wtf8.String) Value {
	return realmSharedString(r, poll.Noop{}, s)
}

// UnitString returns the string that consists of the code unit u.
func (r *RealmPart) UnitString(u uint16) Value {
	if u < 0x80 {
		return Character(byte(u))
	}
	var buf [utf8.UTFMax]byte
	//ekuma:bounded-wtf8 single code unit from wtf8.AppendRune
	return RealmShortString(r, wtf8.String(wtf8.AppendRune(buf[:0], rune(u))))
}

// StringFromCodeUnits returns the string value whose code units are units.
func (r *RealmPart) StringFromCodeUnits(units []uint16) Value {
	// Every code unit takes at least one byte.
	if len(units) > shortstrings.MaxBytes {
		poller := &r.Space.Poller
		b := wtf8.LimitedBuilder{
			Limit: math.MaxInt,
		}
		b.Grow(poller, min(len(units), poll.Chunk))
		for i, u := range units {
			PollerPollAtIndex(poller, int64(i))
			b.TryWriteUnit(poller, u)
		}
		PollerFinishPollAt(poller, int64(len(units)))
		return r.NewBuilderString(&b.Builder)
	}
	var b shortstrings.Builder
	for _, u := range units {
		b.WriteUnit(u)
	}
	return r.builtString(&b)
}

// CodePointsToString returns the string value of points, code points that may be surrogates.
func (r *RealmPart) CodePointsToString(points []rune) Value {
	// Every code point takes at least one byte.
	if len(points) > shortstrings.MaxBytes {
		poller := &r.Space.Poller
		b := wtf8.LimitedBuilder{
			Limit: math.MaxInt,
		}
		b.Grow(poller, min(len(points), poll.Chunk))
		for i, c := range points {
			PollerPollAtIndex(poller, int64(i))
			b.TryWriteRune(poller, c)
		}
		PollerFinishPollAt(poller, int64(len(points)))
		return r.NewBuilderString(&b.Builder)
	}
	var b shortstrings.Builder
	for _, c := range points {
		b.WriteRune(c)
	}
	return r.builtString(&b)
}

// builtString returns b's string as a string value.
func (r *RealmPart) builtString(b *shortstrings.Builder) Value {
	data, n, ok := b.Packed()
	if !ok {
		return r.NewOwnedString(b.String())
	}
	if n == 0 {
		return EmptyString()
	}
	if n == 1 && byte(data) < 0x80 {
		return Character(byte(data))
	}
	return Value{
		n: math.Float64frombits(data),
		o: shortStringSentinels[n],
	}
}

// RealmNewASCIIString returns the string value for the ASCII string s.
func RealmNewASCIIString(r *RealmPart, s wtf8.String) Value {
	switch len(s) {
	case 0:
		return EmptyString()
	case 1:
		return Character(s[0])
	}
	if len(s) <= shortstrings.MaxBytes {
		return RealmShortString(r, s)
	}
	return r.newLongASCIIString(s)
}

// newOwnedASCIIString returns the ASCII string s as a value whose backing text is owned at its own length.
func (r *RealmPart) newOwnedASCIIString(s wtf8.String) Value {
	v := RealmNewASCIIString(r, s)
	if !ValueIsShortString(v) && len(s) < limits.MinDetachBackingBytes {
		v.o.flags |= objOwnedText
	}
	return v
}

type asciiText16 struct {
	textObject
	buf [16]byte
}

type asciiText32 struct {
	textObject
	buf [32]byte
}

type asciiText64 struct {
	textObject
	buf [64]byte
}

type asciiText128 struct {
	textObject
	buf [128]byte
}

type asciiText256 struct {
	textObject
	buf [256]byte
}

// NewASCIIStringBytes returns the string value for the ASCII bytes b.
func (r *RealmPart) NewASCIIStringBytes(b []byte) Value {
	n := len(b)
	switch n {
	case 0:
		return EmptyString()
	case 1:
		return Character(b[0])
	}
	if n <= shortstrings.MaxBytes {
		return r.shortStringBytes(b)
	}
	switch {
	case n <= 16:
		a := &asciiText16{
			kind:  KindString,
			flags: objASCIIKnown | objASCII | objOwnedText,
			shape: sharedStringShape,
		}
		copy(a.buf[:], b)
		a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], n))
		return Value{o: newText(&a.textObject)}
	case n <= 32:
		a := &asciiText32{
			kind:  KindString,
			flags: objASCIIKnown | objASCII | objOwnedText,
			shape: sharedStringShape,
		}
		copy(a.buf[:], b)
		a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], n))
		return Value{o: newText(&a.textObject)}
	case n <= 64:
		a := &asciiText64{
			kind:  KindString,
			flags: objASCIIKnown | objASCII | objOwnedText,
			shape: sharedStringShape,
		}
		copy(a.buf[:], b)
		a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], n))
		return Value{o: newText(&a.textObject)}
	case n <= 128:
		a := &asciiText128{
			kind:  KindString,
			flags: objASCIIKnown | objASCII | objOwnedText,
			shape: sharedStringShape,
		}
		copy(a.buf[:], b)
		a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], n))
		return Value{o: newText(&a.textObject)}
	case n <= 256:
		a := &asciiText256{
			kind:  KindString,
			flags: objASCIIKnown | objASCII | objOwnedText,
			shape: sharedStringShape,
		}
		copy(a.buf[:], b)
		a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], n))
		return Value{o: newText(&a.textObject)}
	}
	return r.newOwnedASCIIString(wtf8.FromASCII(string(b)))
}

// NewStringBytes returns the string value for the canonical WTF-8 bytes b.
func (r *RealmPart) NewStringBytes(b []byte) Value {
	switch len(b) {
	case 0:
		return EmptyString()
	case 1:
		if b[0] < 0x80 {
			return Character(b[0])
		}
	}
	if len(b) <= shortstrings.MaxBytes {
		//ekuma:bounded-wtf8 canonical WTF-8 byte slice
		return RealmShortString(r, wtf8.String(b))
	}
	//ekuma:bounded-wtf8 canonical WTF-8 byte slice
	return r.NewOwnedString(wtf8.String(b))
}

func (r *RealmPart) shortStringBytes(b []byte) Value {
	var data [shortstrings.MaxBytes]byte
	copy(data[:], b)
	return Value{
		n: math.Float64frombits(binary.LittleEndian.Uint64(data[:])),
		o: shortStringSentinels[len(b)],
	}
}

type metaText struct {
	textObject
	tail objectTail
	meta stringMeta
}

func (o *Object) backingLen() int {
	if m := o.stringMeta(); m != nil && m.backingLen > 0 {
		return m.backingLen
	}
	if p := o.stringBuilder(); p != nil {
		if o.flags&objDeque != 0 {
			return max(len(ObjectRawString(o)), cap((*DequeBuf)(p).buf))
		}
		return max(len(ObjectRawString(o)), (*StringBuf)(p).Room())
	}
	return len(ObjectRawString(o))
}

func (r *RealmPart) newSlicedASCIIString(s wtf8.String, backingLen int) Value {
	a := &metaText{
		kind:  KindString,
		flags: objASCIIKnown | objASCII,
		shape: sharedStringShape,
		text:  s,
		meta: stringMeta{
			backingLen: backingLen,
		},
	}
	a.tail.ext = &a.meta
	a.textObject.objectTail = &a.tail
	v := Value{o: newText(&a.textObject)}
	if ValidateExec {
		CheckStringInvariants(v)
	}
	return v
}

// RealmNewString returns s as a value, checking poller during long scans.
func RealmNewString(r *RealmPart, p poll.Poller, s wtf8.String) Value {
	if len(s) < precomputedStringBytes {
		return r.smallString(s)
	}
	return r.stringWithLength(s, wtf8.Len(p, s), len(s))
}

func (r *RealmPart) largeString(s wtf8.String, backingLen int) Value {
	var p poll.Poller
	if r != nil && r.Space != nil {
		p = &r.Poller
	}
	return r.stringWithLength(s, wtf8.Len(p, s), backingLen)
}

func (r *RealmPart) stringWithLength(s wtf8.String, n, backingLen int) Value {
	if backingLen > len(s) {
		if n == len(s) {
			return r.newSlicedASCIIString(s, backingLen)
		}
		return r.newSlicedNonASCIIStringWithLength(s, n, backingLen)
	}
	if n == len(s) {
		return r.newLongASCIIString(s)
	}
	return r.newNonASCIIStringWithLength(s, n)
}

func (r *RealmPart) newSmallSlicedString(s wtf8.String, backingLen int) Value {
	a := &metaText{
		kind:  KindString,
		shape: sharedStringShape,
		text:  s,
		meta: stringMeta{
			backingLen: backingLen,
		},
	}
	a.tail.ext = &a.meta
	a.textObject.objectTail = &a.tail
	v := Value{o: newText(&a.textObject)}
	if ValidateExec {
		CheckStringInvariants(v)
	}
	return v
}

func (r *RealmPart) newSlicedStringUnpolled(s wtf8.String, backingLen int) Value {
	if len(s) >= precomputedStringBytes {
		return r.stringWithLength(s, wtf8.LenUnpolled(s), backingLen)
	}
	return r.newSmallSlicedString(s, backingLen)
}

func (r *RealmPart) newSlicedString(s wtf8.String, backingLen int) Value {
	if len(s) >= precomputedStringBytes {
		return r.largeString(s, backingLen)
	}
	return r.newSmallSlicedString(s, backingLen)
}

func (r *RealmPart) newSlicedNonASCIIStringWithLength(s wtf8.String, unitLen, backingLen int) Value {
	a := &metaText{
		kind:  KindString,
		flags: objASCIIKnown,
		shape: sharedStringShape,
		text:  s,
		meta: stringMeta{
			length:     unitLen,
			backingLen: backingLen,
		},
	}
	a.tail.ext = &a.meta
	a.textObject.objectTail = &a.tail
	v := Value{o: newText(&a.textObject)}
	if ValidateExec {
		CheckStringInvariants(v)
	}
	return v
}

func (r *RealmPart) newNonASCIIStringWithLength(s wtf8.String, unitLen int) Value {
	if len(s) <= shortstrings.MaxBytes {
		return RealmShortString(r, s)
	}
	if len(s) > maxUncachedLength {
		a := &metaText{
			kind:  KindString,
			flags: objASCIIKnown,
			shape: sharedStringShape,
			text:  s,
			meta: stringMeta{
				length: unitLen,
			},
		}
		a.tail.ext = &a.meta
		a.textObject.objectTail = &a.tail
		return Value{o: newText(&a.textObject)}
	}
	return Value{
		o: newText(&textObject{
			kind:  KindString,
			flags: objASCIIKnown,
			shape: sharedStringShape,
			text:  s,
		}),
	}
}

func (r *RealmPart) newLongASCIIString(s wtf8.String) Value {
	return Value{
		o: newText(&textObject{
			kind:  KindString,
			flags: objASCIIKnown | objASCII,
			shape: sharedStringShape,
			text:  s,
		}),
	}
}

// RealmNumberToString is quiet.Context.NumberToString.
func RealmNumberToString(r *RealmPart, n float64) Value {
	if i := int64(n); i >= -9_999_999 && i <= 99_999_999 && float64(i) == n {
		if uint64(i) < 100 {
			if i < 10 {
				return Character('0' + byte(i))
			}
			return RealmPackedShortString(r, numconv.DecimalPair(uint32(i)), 2)
		}
		negative := i < 0
		if negative {
			i = -i
		}
		var data uint64
		var length int
		u := uint32(i)
		for u >= 10 {
			data = data<<16 | numconv.DecimalPair(u%100)
			length += 2
			u /= 100
		}
		if u != 0 {
			data = data<<8 | uint64('0'+u)
			length++
		}
		if negative {
			data = data<<8 | '-'
			length++
		}
		return Value{
			n: math.Float64frombits(data),
			o: shortStringSentinels[length],
		}
	}
	var buf [32]byte
	length := numconv.FormatNumber(&buf, n)
	if length <= shortstrings.MaxBytes {
		return Value{
			n: math.Float64frombits(binary.LittleEndian.Uint64(buf[:8])),
			o: shortStringSentinels[length],
		}
	}
	if length <= 16 {
		a := &asciiText16{
			kind:  KindString,
			flags: objASCIIKnown | objASCII | objOwnedText,
			shape: sharedStringShape,
		}
		a.buf = [16]byte(buf[:16])
		a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], length))
		return Value{o: newText(&a.textObject)}
	}
	a := &asciiText32{
		kind:  KindString,
		flags: objASCIIKnown | objASCII | objOwnedText,
		shape: sharedStringShape,
	}
	a.buf = buf
	a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], length))
	return Value{o: newText(&a.textObject)}
}

func ValueShortText(v Value) wtf8.String {
	return shortstrings.String(math.Float64bits(v.n), len(ObjectRawString(v.o)))
}

const shortStrCacheSize = 2048

type shortStrCacheEntry struct {
	data uint64
	n    uint8
	s    wtf8.String
}

// RealmCachedStr returns the content of the string v.
func RealmCachedStr(r *RealmPart, v Value) wtf8.String {
	if v.o.flags&objInterned != 0 {
		return ObjectRawString(v.o)
	}
	if !ValueIsShortString(v) {
		return v.o.String()
	}
	return r.cachedShortStr(v)
}

func (r *RealmPart) cachedShortStr(v Value) wtf8.String {
	n := len(ObjectRawString(v.o))
	data := math.Float64bits(v.n)
	if n <= 1 && data < 128 {
		return shortstrings.String(data, n)
	}
	c := r.shortStrCache
	if c == nil {
		c = new([shortStrCacheSize]shortStrCacheEntry)
		r.shortStrCache = c
	}
	idx := (data ^ (data >> 23) ^ uint64(n)*0x9e3779b97f4a7c15) & (shortStrCacheSize - 1)
	e := &c[idx]
	if e.data == data && int(e.n) == n {
		return e.s
	}
	s := shortstrings.String(data, n)
	e.data = data
	e.n = uint8(n)
	e.s = s
	return s
}

// String returns the canonical WTF-8 content of the string value.
func (v Value) String() wtf8.String {
	if v.o.flags&objInterned != 0 {
		return ObjectRawString(v.o)
	}
	return v.stringSlow()
}

func (v Value) stringSlow() wtf8.String {
	if ValueIsShortString(v) {
		return ValueShortText(v)
	}
	return ObjectRawString(v.o)
}

// ValueStringWithBacking returns the string's WTF-8 text and its backing buffer byte length.
// v must be a string.
func ValueStringWithBacking(v Value) (wtf8.String, int) {
	if v.o.flags&objInterned != 0 {
		s := ObjectRawString(v.o)
		return s, len(s)
	}
	if ValueIsShortString(v) {
		s := ValueShortText(v)
		return s, len(s)
	}
	return ObjectRawString(v.o), v.o.backingLen()
}

// StringLength returns the number of UTF-16 code units in the string value, polling poller on
// uncached scans.
func (v Value) StringLength(poller poll.Poller) int {
	if v.o.flags&(objASCIIKnown|objASCII) == objASCIIKnown|objASCII {
		return len(ObjectRawString(v.o))
	}
	return v.stringLengthSlow(poller)
}

// StringLengthUnpolled returns the number of UTF-16 code units in the string value without
// polling.
func (v Value) StringLengthUnpolled() int {
	if v.o.flags&(objASCIIKnown|objASCII) == objASCIIKnown|objASCII {
		return len(ObjectRawString(v.o))
	}
	return v.stringLengthSlow(poll.Bounded)
}

// RealmStringLength returns the number of UTF-16 code units in the string value, polling r on long scans.
func RealmStringLength(r *RealmPart, v Value) int {
	return v.StringLength(&r.Poller)
}

// RealmIsASCII reports whether the string value contains only ASCII code units, polling r on long scans.
func RealmIsASCII(r *RealmPart, v Value) bool {
	if v.o.flags&objASCIIKnown != 0 {
		return v.o.flags&objASCII != 0
	}
	if len(ObjectRawString(v.o)) <= shortstrings.MaxBytes && v.o.flags&objInterned == 0 {
		return shortstrings.IsASCII(math.Float64bits(v.n))
	}
	return v.o.isASCII(&r.Poller)
}

func (v Value) stringLengthSlow(poller poll.Poller) int {
	if ValueIsShortString(v) {
		// Interned objects own the text used by this cache.
		if v.o.flags&(objInterned|objASCIIKnown) == objInterned {
			ObjectCacheASCII(v.o, poll.Bounded)
		}
		return shortstrings.Len(math.Float64bits(v.n), len(ObjectRawString(v.o)))
	}
	return v.o.stringLength(poller)
}

// ValueMaterializeString returns a heap object for the string v, allocating one if v is a
// non-interned short string. v must be a string.
func ValueMaterializeString(v Value) *Object {
	if !ValueIsShortString(v) || v.o.flags&objInterned != 0 {
		return v.o
	}
	return newText(&textObject{
		kind:  KindString,
		shape: v.o.shape,
		text:  ValueShortText(v),
	})
}

// UnitAt returns the code unit at i in the string value. i must be in range.
func (v Value) UnitAt(poller poll.Poller, i int) uint16 {
	if !ValueIsShortString(v) {
		return ObjectUnitAt(v.o, poller, i)
	}
	return shortstrings.UnitAt(math.Float64bits(v.n), i)
}

// CodePointAt returns the code point starting at UTF-16 index i. i must be in range.
func (v Value) CodePointAt(poller poll.Poller, i int) rune {
	if !ValueIsShortString(v) {
		return v.o.codePointAt(poller, i)
	}
	return shortstrings.CodePointAt(math.Float64bits(v.n), i)
}

// Substring returns the string's code units from start up to end, which must be in range and in order.
func (v Value) Substring(poller poll.Poller, start, end int) wtf8.String {
	if v.o.flags&(objASCIIKnown|objASCII) == objASCIIKnown|objASCII {
		return ObjectRawString(v.o)[start:end]
	}
	return v.substringSlow(poller, start, end)
}

func (v Value) substringSlow(poller poll.Poller, start, end int) wtf8.String {
	if !ValueIsShortString(v) {
		sub, _ := v.o.substring(poller, start, end)
		return sub
	}
	data, n := shortstrings.Slice(math.Float64bits(v.n), start, end)
	return shortstrings.String(data, n)
}

// SubstringEquals reports whether the substring from start up to end equals other.
// Both values must be strings, and the UTF-16 indices must be in range and in order.
func (v Value) SubstringEquals(poller poll.Poller, start, end int, other Value) bool {
	if !ValueIsShortString(v) {
		// Cutting through a surrogate pair can require materializing the substring.
		// Bound each piece before slicing, including the partial pairs at its ends.
		const units = poll.Interval / 3
		if end-start > units {
			if other.StringLength(poller) != end-start {
				return false
			}
			for i, next := range poll.Ranges(poller, end-start, units) {
				a, _ := v.o.substring(poller, start+i, start+next)
				b, _ := other.o.substring(poller, i, next)
				//ekuma:bounded-chunk chunked by poll.Ranges to <= poll.Interval/3 code units
				if a != b {
					return false
				}
			}
			return true
		}
		part, _ := v.o.substring(poller, start, end)
		if ValueIsShortString(other) {
			return len(part) == len(ObjectRawString(other.o)) && shortstrings.Pack(part) == math.Float64bits(other.n)
		}
		if len(part) >= poll.WorkThreshold {
			poll.Work(poller, len(part))
		}
		//ekuma:bounded-chunk end-start <= poll.Interval/3 code units with poll.Work charged above
		return part == other.o.String()
	}
	data, n := shortstrings.Slice(math.Float64bits(v.n), start, end)
	if ValueIsShortString(other) {
		return n == len(ObjectRawString(other.o)) && data == math.Float64bits(other.n)
	}
	return false
}

func ValueWriteShortString(v Value, b *strings.Builder) {
	data := shortstrings.Bytes(math.Float64bits(v.n))
	b.Write(data[:len(ObjectRawString(v.o))])
}

const (
	// maxBuilderSlack is the largest builder capacity kept behind a short result without
	// copying it into a right-sized string.
	maxBuilderSlack = 64

	// maxInlineDetachBytes is the byte length up to which a substring is detached unconditionally.
	maxInlineDetachBytes = 64

	// maxDetachBytes is the maximum byte length of a slice detached from a large parent string.
	maxDetachBytes = 256
)

// newInlineASCIIString allocates an ASCII string of length > shortstrings.MaxBytes and <= 256
// with its bytes copied inline into the textObject in a single allocation.
func (r *RealmPart) newInlineASCIIString(s wtf8.String) Value {
	n := len(s)
	switch {
	case n <= 16:
		a := &asciiText16{
			kind:  KindString,
			flags: objASCIIKnown | objASCII | objOwnedText,
			shape: sharedStringShape,
		}
		copy(a.buf[:], s)
		a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], n))
		return Value{o: newText(&a.textObject)}
	case n <= 32:
		a := &asciiText32{
			kind:  KindString,
			flags: objASCIIKnown | objASCII | objOwnedText,
			shape: sharedStringShape,
		}
		copy(a.buf[:], s)
		a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], n))
		return Value{o: newText(&a.textObject)}
	case n <= 64:
		a := &asciiText64{
			kind:  KindString,
			flags: objASCIIKnown | objASCII | objOwnedText,
			shape: sharedStringShape,
		}
		copy(a.buf[:], s)
		a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], n))
		return Value{o: newText(&a.textObject)}
	case n <= 128:
		a := &asciiText128{
			kind:  KindString,
			flags: objASCIIKnown | objASCII | objOwnedText,
			shape: sharedStringShape,
		}
		copy(a.buf[:], s)
		a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], n))
		return Value{o: newText(&a.textObject)}
	default:
		a := &asciiText256{
			kind:  KindString,
			flags: objASCIIKnown | objASCII | objOwnedText,
			shape: sharedStringShape,
		}
		copy(a.buf[:], s)
		a.text = wtf8.FromASCII(unsafe.String(&a.buf[0], n))
		return Value{o: newText(&a.textObject)}
	}
}

func (r *RealmPart) substringASCII(sub wtf8.String, shareBacking bool, parentBackingLen int) Value {
	if len(sub) <= shortstrings.MaxBytes {
		return RealmNewASCIIString(r, sub)
	}
	if len(sub) <= maxInlineDetachBytes || (!shareBacking && len(sub) <= maxDetachBytes) {
		return r.newInlineASCIIString(sub)
	}
	if parentBackingLen > len(sub) && parentBackingLen >= limits.MinDetachBackingBytes {
		if limits.ShouldDetach(len(sub), parentBackingLen) {
			var poller poll.Poller
			if r.Space != nil {
				poller = &r.Poller
			}
			return r.newOwnedASCIIString(wtf8.Clone(poller, sub))
		}
		return r.newSlicedASCIIString(sub, parentBackingLen)
	}
	v := r.newLongASCIIString(sub)
	if shareBacking {
		v.o.flags |= objOwnedText
	}
	return v
}

// SliceString returns piece, a sub-slice of parent's text, as a string value.
// parent may be the zero value when the backing size is unknown.
func (r *RealmPart) SliceString(parent Value, piece wtf8.String) Value {
	if len(piece) <= shortstrings.MaxBytes {
		return r.NewString(piece)
	}
	var parentBackingLen int
	var shareBacking bool
	if parent.IsString() && !ValueIsShortString(parent) {
		parentBackingLen = parent.o.backingLen()
		if ValidateExec && len(piece) > parentBackingLen {
			panic("storage: SliceString piece longer than parent backing")
		}
		shareBacking = parent.o.flags&objOwnedText != 0 && parentBackingLen < limits.MinDetachBackingBytes
	}
	var poller poll.Poller
	if r.Space != nil {
		poller = &r.Poller
	}
	detachLarge := limits.ShouldDetach(len(piece), parentBackingLen)
	if parent.IsString() && !ValueIsShortString(parent) && parent.o.isASCII(poller) {
		if ValidateExec && !wtf8.IsASCII(piece) {
			panic("storage: SliceString non-ASCII piece from ASCII parent")
		}
		if !shareBacking && len(piece) <= maxDetachBytes {
			return r.newInlineASCIIString(piece)
		}
		if detachLarge {
			return r.newOwnedASCIIString(wtf8.Clone(poller, piece))
		}
		if parentBackingLen > len(piece) && parentBackingLen >= limits.MinDetachBackingBytes {
			return r.newSlicedASCIIString(piece, parentBackingLen)
		}
		v := r.newLongASCIIString(piece)
		if shareBacking {
			v.o.flags |= objOwnedText
		}
		return v
	}
	if (!shareBacking && len(piece) <= maxDetachBytes) || detachLarge {
		return r.NewOwnedString(wtf8.Clone(poller, piece))
	}
	if parentBackingLen > len(piece) && parentBackingLen >= limits.MinDetachBackingBytes {
		return r.newSlicedString(piece, parentBackingLen)
	}
	v := r.NewString(piece)
	if shareBacking {
		v.o.flags |= objOwnedText
	}
	return v
}

// Substring returns the code units of s from start up to end, which must be in range and in order.
func (r *RealmPart) Substring(s Value, start, end int) Value {
	if !ValueIsShortString(s) {
		var poller poll.Poller
		if r.Space != nil {
			poller = &r.Poller
		}
		parentBackingLen := s.o.backingLen()
		shareBacking := s.o.flags&objOwnedText != 0 && parentBackingLen < limits.MinDetachBackingBytes
		sub, cloned := s.o.substring(poller, start, end)
		if !cloned && len(sub) == len(ObjectRawString(s.o)) {
			ValueSeal(s)
			return s
		}
		if s.o.isASCII(poller) {
			return r.substringASCII(sub, shareBacking, parentBackingLen)
		}
		n := end - start
		if len(sub) == n {
			return r.substringASCII(sub, shareBacking, parentBackingLen)
		}
		if cloned {
			v := r.newNonASCIIStringWithLength(sub, n)
			if len(sub) > shortstrings.MaxBytes && len(sub) < limits.MinDetachBackingBytes {
				v.o.flags |= objOwnedText
			}
			return v
		}
		if len(sub) > shortstrings.MaxBytes {
			detachLarge := limits.ShouldDetach(len(sub), parentBackingLen)
			if len(sub) <= maxInlineDetachBytes || (!shareBacking && len(sub) <= maxDetachBytes) || detachLarge {
				v := r.newNonASCIIStringWithLength(wtf8.Clone(poller, sub), n)
				if len(sub) < limits.MinDetachBackingBytes {
					v.o.flags |= objOwnedText
				}
				return v
			}
			if parentBackingLen > len(sub) && parentBackingLen >= limits.MinDetachBackingBytes {
				return r.newSlicedNonASCIIStringWithLength(sub, n, parentBackingLen)
			}
		}
		v := r.newNonASCIIStringWithLength(sub, n)
		if shareBacking && len(sub) > shortstrings.MaxBytes {
			v.o.flags |= objOwnedText
		}
		return v
	}
	if start == end {
		return EmptyString()
	}
	data, n := shortstrings.Slice(math.Float64bits(s.n), start, end)
	if n == 1 && byte(data) < 0x80 {
		return Character(byte(data))
	}
	return Value{
		n: math.Float64frombits(data),
		o: shortStringSentinels[n],
	}
}

// ValueKnownArrayIndex returns the array index that the string v stands for, if it is known already.
// It reports false otherwise, even when v is an array index. v must be a string.
func ValueKnownArrayIndex(v Value) (uint32, bool) {
	if ValidateExec && (v.o == nil || v.o.kind != KindString) {
		panic("storage: Value.KnownArrayIndex on non-string")
	}
	return v.o.length - 1, v.o.length != 0
}

// StringByteLength returns the byte length of the string's canonical WTF-8 encoding.
func (v Value) StringByteLength() int {
	return len(ObjectRawString(v.o))
}

// UnitIndexOf returns the first UTF-16 index of sub at or after from, or -1.
// Both values must be strings, and from must be nonnegative. poller, which may be nil, is called
// now and then during a long search.
func (v Value) UnitIndexOf(poller poll.Poller, sub Value, from int) int {
	if len(ObjectRawString(v.o)) > shortstrings.MaxBytes && (len(ObjectRawString(sub.o)) > shortstrings.MaxBytes || sub.o.flags&objInterned != 0) {
		return v.o.unitIndexOf(poller, sub.o.String(), from)
	}
	return v.shortStringIndex(poller, sub, from, false)
}

// UnitLastIndexOf returns the last UTF-16 index of sub at or before from, or -1.
// Both values must be strings, and from must be nonnegative. poller is as for [Value.UnitIndexOf].
func (v Value) UnitLastIndexOf(poller poll.Poller, sub Value, from int) int {
	if len(ObjectRawString(v.o)) > shortstrings.MaxBytes && (len(ObjectRawString(sub.o)) > shortstrings.MaxBytes || sub.o.flags&objInterned != 0) {
		return v.o.unitLastIndexOf(poller, sub.o.String(), from)
	}
	return v.shortStringIndex(poller, sub, from, true)
}

func (v Value) shortStringIndex(poller poll.Poller, sub Value, from int, backward bool) int {
	n, subN := v.StringByteLength(), sub.StringByteLength()
	if n > shortstrings.MaxBytes {
		// The dispatch requires a packed operand, so sub is packed here.
		data := shortstrings.Bytes(math.Float64bits(sub.n))
		//ekuma:bounded-wtf8 packed canonical WTF-8 short string bytes
		text := wtf8.String(data[:subN])
		if backward {
			return v.o.unitLastIndexOf(poller, text, from)
		}
		return v.o.unitIndexOf(poller, text, from)
	}
	if subN > shortstrings.MaxBytes {
		return -1
	}
	data, pattern := math.Float64bits(v.n), math.Float64bits(sub.n)
	if backward {
		return shortstrings.LastIndex(data, n, pattern, subN, from)
	}
	return shortstrings.Index(data, n, pattern, subN, from)
}

// IsASCII reports whether s contains only ASCII code units, polling poller when scanning an
// uncached string. s must be a string.
func (s Value) IsASCII(poller poll.Poller) bool {
	if s.o.flags&objASCIIKnown != 0 {
		return s.o.flags&objASCII != 0
	}
	return s.isASCIISlow(poller)
}

func (s Value) isASCIISlow(poller poll.Poller) bool {
	// The bits of a short string tell whether it is ASCII. An interned one has an object of its
	// own instead of a length sentinel, so its flags can cache the answer.
	if len(ObjectRawString(s.o)) <= shortstrings.MaxBytes && s.o.flags&objInterned == 0 {
		return shortstrings.IsASCII(math.Float64bits(s.n))
	}
	return s.o.isASCII(poller)
}

// AppendStringBytes appends the string value's canonical WTF-8 bytes to dst.
func (v Value) AppendStringBytes(dst []byte) []byte {
	if ValueIsShortString(v) {
		data := shortstrings.Bytes(math.Float64bits(v.n))
		return append(dst, data[:len(ObjectRawString(v.o))]...)
	}
	//ekuma:bounded-alloc JSON and collection callers check shortstrings.MaxBytes or shortKeyBytes and reserve space
	return append(dst, v.o.String()...)
}

// TextIsASCII reports whether text, which is the content of v converted to a string, consists of
// ASCII characters only, polling poller when scanning an uncached string.
func TextIsASCII(poller poll.Poller, v Value, text wtf8.String) bool {
	if v.IsString() && !ValueIsShortString(v) {
		return v.o.isASCII(poller)
	}
	if len(text) <= shortstrings.MaxBytes {
		return wtf8.IsASCII(text)
	}
	return scanASCII(poller, text)
}

// SmallIndexString returns the canonical decimal string for i < 100.
func SmallIndexString(i uint32) Value {
	return smallIndexStrings[i]
}

var smallIndexStrings = func() [100]Value {
	var out [100]Value
	for i := range 10 {
		out[i] = Character('0' + byte(i))
	}
	for i := 10; i < 100; i++ {
		out[i] = Value{
			n: math.Float64frombits(numconv.DecimalPair(uint32(i))),
			o: shortStringSentinels[2],
		}
	}
	return out
}()

// shortStringSentinelObjs backs [shortStringSentinels] in static package storage.
var shortStringSentinelObjs [shortstrings.MaxBytes + 1]textObject

// shortStringSentinels are immutable process-wide sentinels for packed short strings.
var shortStringSentinels = newShortStringSentinels()

func newShortStringSentinels() [shortstrings.MaxBytes + 1]*Object {
	var out [shortstrings.MaxBytes + 1]*Object
	for i := range shortStringSentinelObjs {
		shortStringSentinelObjs[i] = textObject{
			kind:  KindString,
			flags: objShortPlaceholder,
			shape: sharedStringShape,
			text:  wtf8.String("\x00\x00\x00\x00\x00\x00\x00\x00")[:i],
		}
		out[i] = newText(&shortStringSentinelObjs[i])
	}
	return out
}
