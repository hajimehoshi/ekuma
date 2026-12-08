// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"encoding/binary"
	"math"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func (v Value) IsShortString() bool {
	return v.IsString() && len(v.O.Text()) <= shortstrings.MaxBytes
}

// PackedShortString returns the bytes and byte length of v, if it is a short string.
// The first byte occupies the low bits.
func (v Value) PackedShortString() (uint64, int, bool) {
	if v.IsString() {
		if n := len(v.O.Text()); n <= shortstrings.MaxBytes {
			return math.Float64bits(v.N), n, true
		}
	}
	return 0, 0, false
}

func (r *RealmPart) ShortString(s wtf8.String) Value {
	// The immutable sentinel carries the byte length and the originating realm.
	return Value{
		N: math.Float64frombits(shortstrings.Pack(s)),
		O: r.Shapes.ShortStrings[len(s)],
	}
}

// NewString returns the string s as a value.
func (r *RealmPart) NewString(s wtf8.String) Value {
	switch len(s) {
	case 0:
		return EmptyString()
	case 1:
		if s[0] < 0x80 {
			return Character(s[0])
		}
	}
	if len(s) <= shortstrings.MaxBytes {
		return r.ShortString(s)
	}
	return Value{
		O: newText(&textObject{
			Kind:       KindString,
			shape:      r.Shapes.String,
			text:       s,
			objectTail: &zeroTail,
		}),
	}
}

// SharedString returns the string s as a value that may be the same object as a property key
// with the same contents.
func (r *RealmPart) SharedString(s wtf8.String) Value {
	if o := r.lookupInterned(s); o != nil {
		return ObjectValue(o)
	}
	return r.NewString(s)
}

// UnitString returns the string that consists of the code unit u.
func (r *RealmPart) UnitString(u uint16) Value {
	if u < 0x80 {
		return Character(byte(u))
	}
	var buf [utf8.UTFMax]byte
	return r.ShortString(wtf8.String(wtf8.AppendRune(buf[:0], rune(u))))
}

// StringFromCodeUnits returns the string value whose code units are units.
func (r *RealmPart) StringFromCodeUnits(units []uint16) Value {
	// Every code unit takes at least one byte.
	if len(units) > shortstrings.MaxBytes {
		return r.NewString(wtf8.FromUTF16(units))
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
		var b wtf8.Buffer
		for _, c := range points {
			b.WriteRune(c)
		}
		return r.NewString(b.String())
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
		return r.NewString(b.String())
	}
	if n == 0 {
		return EmptyString()
	}
	if n == 1 && byte(data) < 0x80 {
		return Character(byte(data))
	}
	return Value{
		N: math.Float64frombits(data),
		O: r.Shapes.ShortStrings[n],
	}
}

// NewASCIIString returns the string value for the ASCII string s.
func (r *RealmPart) NewASCIIString(s wtf8.String) Value {
	switch len(s) {
	case 0:
		return EmptyString()
	case 1:
		return Character(s[0])
	}
	if len(s) <= shortstrings.MaxBytes {
		return r.ShortString(s)
	}
	return r.newLongASCIIString(s)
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
	case n <= 32:
		a := &asciiText32{
			Kind:       KindString,
			flags:      ObjASCIIKnown | ObjASCII,
			shape:      r.Shapes.String,
			objectTail: &zeroTail,
		}
		copy(a.buf[:], b)
		a.text = wtf8.String(unsafe.String(&a.buf[0], n))
		return Value{O: newText(&a.textObject)}
	case n <= 64:
		a := &asciiText64{
			Kind:       KindString,
			flags:      ObjASCIIKnown | ObjASCII,
			shape:      r.Shapes.String,
			objectTail: &zeroTail,
		}
		copy(a.buf[:], b)
		a.text = wtf8.String(unsafe.String(&a.buf[0], n))
		return Value{O: newText(&a.textObject)}
	case n <= 128:
		a := &asciiText128{
			Kind:       KindString,
			flags:      ObjASCIIKnown | ObjASCII,
			shape:      r.Shapes.String,
			objectTail: &zeroTail,
		}
		copy(a.buf[:], b)
		a.text = wtf8.String(unsafe.String(&a.buf[0], n))
		return Value{O: newText(&a.textObject)}
	case n <= 256:
		a := &asciiText256{
			Kind:       KindString,
			flags:      ObjASCIIKnown | ObjASCII,
			shape:      r.Shapes.String,
			objectTail: &zeroTail,
		}
		copy(a.buf[:], b)
		a.text = wtf8.String(unsafe.String(&a.buf[0], n))
		return Value{O: newText(&a.textObject)}
	}
	return r.newLongASCIIString(wtf8.String(b))
}

func (r *RealmPart) shortStringBytes(b []byte) Value {
	var data [shortstrings.MaxBytes]byte
	copy(data[:], b)
	return Value{
		N: math.Float64frombits(binary.LittleEndian.Uint64(data[:])),
		O: r.Shapes.ShortStrings[len(b)],
	}
}

type nonASCIIText struct {
	textObject
	tail objectTail
	meta ObjectMeta
}

func (r *RealmPart) newNonASCIIStringWithLength(s wtf8.String, unitLen int) Value {
	if len(s) <= shortstrings.MaxBytes {
		return r.ShortString(s)
	}
	if len(s) > maxUncachedLength && len(s) <= MaxStringLength {
		a := &nonASCIIText{
			Kind:  KindString,
			flags: ObjASCIIKnown,
			shape: r.Shapes.String,
			text:  s,
			meta: ObjectMeta{
				Length: int32(unitLen),
			},
		}
		a.tail.Ext = &a.meta
		a.textObject.objectTail = &a.tail
		return Value{O: newText(&a.textObject)}
	}
	return Value{
		O: newText(&textObject{
			Kind:       KindString,
			flags:      ObjASCIIKnown,
			shape:      r.Shapes.String,
			text:       s,
			objectTail: &zeroTail,
		}),
	}
}

func (r *RealmPart) newLongASCIIString(s wtf8.String) Value {
	return Value{
		O: newText(&textObject{
			Kind:       KindString,
			flags:      ObjASCIIKnown | ObjASCII,
			shape:      r.Shapes.String,
			text:       s,
			objectTail: &zeroTail,
		}),
	}
}

// NumberToString is quiet.Context.NumberToString.
func (r *RealmPart) NumberToString(n float64) Value {
	if i := int64(n); i >= -9_999_999 && i <= 99_999_999 && float64(i) == n {
		if uint64(i) < 10 {
			return Character('0' + byte(i))
		}
		negative := i < 0
		if negative {
			i = -i
		}
		var data uint64
		var length int
		for i != 0 {
			data = data<<8 | uint64('0'+i%10)
			length++
			i /= 10
		}
		if negative {
			data = data<<8 | '-'
			length++
		}
		return Value{
			N: math.Float64frombits(data),
			O: r.Shapes.ShortStrings[length],
		}
	}
	var buf [32]byte
	b := numconv.AppendNumber(buf[:0], n)
	return r.NewASCIIStringBytes(b)
}

func (v Value) ShortText() wtf8.String {
	return shortstrings.String(math.Float64bits(v.N), len(v.O.Text()))
}

// Str returns the content of the string value.
func (v Value) Str() wtf8.String {
	// Keep the cached-text path small enough to inline.
	if v.O.flags&ObjInterned != 0 {
		return v.O.Text()
	}
	return v.stringSlow()
}

func (v Value) stringSlow() wtf8.String {
	if v.IsShortString() {
		return v.ShortText()
	}
	return v.O.Str()
}

func (v Value) RawString() wtf8.String {
	if v.IsShortString() && v.O.flags&ObjInterned == 0 {
		return v.ShortText()
	}
	return v.O.Text()
}

// StringLength returns the number of UTF-16 code units in the string value.
func (v Value) StringLength() int {
	if v.O.flags&(ObjASCIIKnown|ObjASCII) == ObjASCIIKnown|ObjASCII {
		return len(v.O.Text())
	}
	return v.stringLengthSlow()
}

func (v Value) stringLengthSlow() int {
	if v.IsShortString() {
		// Interned objects own the text used by this cache.
		if v.O.flags&(ObjInterned|ObjASCIIKnown) == ObjInterned {
			v.O.classifyASCII()
		}
		return shortstrings.Len(math.Float64bits(v.N), len(v.O.Text()))
	}
	return v.O.StringLength()
}

func (v Value) StringObject() *Object {
	if !v.IsShortString() || v.O.flags&ObjInterned != 0 {
		return v.O
	}
	return newText(&textObject{
		Kind:       KindString,
		shape:      v.O.shape,
		text:       v.ShortText(),
		objectTail: &zeroTail,
	})
}

// WriteStringTo appends the string value to b.
func (v Value) WriteStringTo(b *wtf8.Buffer) {
	if v.IsShortString() {
		data := shortstrings.Bytes(math.Float64bits(v.N))
		b.WriteStringBytes(data[:len(v.O.Text())])
		return
	}
	b.WriteString(v.O.Str())
}

// TryWriteStringTo appends the string value to b when it fits within b.Limit.
func (v Value) TryWriteStringTo(b *wtf8.LimitedBuffer) bool {
	if v.IsShortString() {
		data := shortstrings.Bytes(math.Float64bits(v.N))
		return b.TryWriteStringBytes(data[:len(v.O.Text())])
	}
	return b.TryWriteString(v.O.Str())
}

// UnitAt returns the code unit at i in the string value. i must be in range.
func (v Value) UnitAt(i int) uint16 {
	if !v.IsShortString() {
		return v.O.UnitAt(i)
	}
	return shortstrings.UnitAt(math.Float64bits(v.N), i)
}

// CodePointAt returns the code point starting at UTF-16 index i. i must be in range.
func (v Value) CodePointAt(i int) rune {
	if !v.IsShortString() {
		return v.O.CodePointAt(i)
	}
	return shortstrings.CodePointAt(math.Float64bits(v.N), i)
}

// Substring returns the string's code units from start up to end, which must be in range and in order.
func (v Value) Substring(start, end int) wtf8.String {
	if v.O.flags&(ObjASCIIKnown|ObjASCII|ObjReversed) == ObjASCIIKnown|ObjASCII {
		return v.O.Text()[start:end]
	}
	return v.substringSlow(start, end)
}

func (v Value) substringSlow(start, end int) wtf8.String {
	if !v.IsShortString() {
		return v.O.Substring(start, end)
	}
	data, n := shortstrings.Slice(math.Float64bits(v.N), start, end)
	return shortstrings.String(data, n)
}

// SubstringEquals reports whether the substring from start up to end equals other.
// Both values must be strings, and the UTF-16 indices must be in range and in order.
func (v Value) SubstringEquals(start, end int, other Value) bool {
	if !v.IsShortString() {
		part := v.O.Substring(start, end)
		if other.IsShortString() {
			return len(part) == len(other.O.Text()) && shortstrings.Pack(part) == math.Float64bits(other.N)
		}
		return part == other.O.Str()
	}
	data, n := shortstrings.Slice(math.Float64bits(v.N), start, end)
	if other.IsShortString() {
		return n == len(other.O.Text()) && data == math.Float64bits(other.N)
	}
	return false
}

func (v Value) WriteShortString(b *strings.Builder) {
	data := shortstrings.Bytes(math.Float64bits(v.N))
	b.Write(data[:len(v.O.Text())])
}

const (
	// maxInlineDetachBytes is the byte length up to which an ASCII slice is copied inline
	// into its textObject unconditionally so chained cuts cannot pin a large backing string.
	maxInlineDetachBytes = 64

	// maxDetachBytes is the maximum byte length of a slice detached from a large parent.
	maxDetachBytes = 256

	// minDetachParentBytes is the minimum parent byte length for detaching a slice that
	// maxInlineDetachBytes does not cover.
	minDetachParentBytes = 4096
)

// DetachSlice returns a standalone copy of piece when it is longer than shortstrings.MaxBytes,
// at most maxDetachBytes, and holds at most a quarter of a parent string of at least
// minDetachParentBytes, so small slices do not pin large source strings.
func DetachSlice(parentLen int, piece wtf8.String) wtf8.String {
	if len(piece) > shortstrings.MaxBytes && len(piece) <= maxDetachBytes && parentLen >= minDetachParentBytes && len(piece) <= parentLen/4 {
		return wtf8.String(strings.Clone(string(piece)))
	}
	return piece
}

// newInlineASCIIString allocates an ASCII string of length > shortstrings.MaxBytes and <= 256
// with its bytes copied inline into the textObject in a single allocation.
func (r *RealmPart) newInlineASCIIString(s wtf8.String) Value {
	n := len(s)
	switch {
	case n <= 32:
		a := &asciiText32{
			Kind:       KindString,
			flags:      ObjASCIIKnown | ObjASCII,
			shape:      r.Shapes.String,
			objectTail: &zeroTail,
		}
		copy(a.buf[:], s)
		a.text = wtf8.String(unsafe.String(&a.buf[0], n))
		return Value{O: newText(&a.textObject)}
	case n <= 64:
		a := &asciiText64{
			Kind:       KindString,
			flags:      ObjASCIIKnown | ObjASCII,
			shape:      r.Shapes.String,
			objectTail: &zeroTail,
		}
		copy(a.buf[:], s)
		a.text = wtf8.String(unsafe.String(&a.buf[0], n))
		return Value{O: newText(&a.textObject)}
	case n <= 128:
		a := &asciiText128{
			Kind:       KindString,
			flags:      ObjASCIIKnown | ObjASCII,
			shape:      r.Shapes.String,
			objectTail: &zeroTail,
		}
		copy(a.buf[:], s)
		a.text = wtf8.String(unsafe.String(&a.buf[0], n))
		return Value{O: newText(&a.textObject)}
	default:
		a := &asciiText256{
			Kind:       KindString,
			flags:      ObjASCIIKnown | ObjASCII,
			shape:      r.Shapes.String,
			objectTail: &zeroTail,
		}
		copy(a.buf[:], s)
		a.text = wtf8.String(unsafe.String(&a.buf[0], n))
		return Value{O: newText(&a.textObject)}
	}
}

// Substring returns the code units of s from start up to end, which must be in range and in order.
func (r *RealmPart) Substring(s Value, start, end int) Value {
	if !s.IsShortString() {
		parentLen := len(s.O.Text())
		sub := s.O.Substring(start, end)
		if s.O.IsASCII() {
			if len(sub) > shortstrings.MaxBytes && (len(sub) <= maxInlineDetachBytes || (len(sub) <= maxDetachBytes && parentLen >= minDetachParentBytes)) {
				return r.newInlineASCIIString(sub)
			}
			return r.NewASCIIString(sub)
		}
		n := end - start
		if len(sub) == n {
			if len(sub) > shortstrings.MaxBytes && (len(sub) <= maxInlineDetachBytes || (len(sub) <= maxDetachBytes && parentLen >= minDetachParentBytes)) {
				return r.newInlineASCIIString(sub)
			}
			return r.NewASCIIString(sub)
		}
		sub = DetachSlice(parentLen, sub)
		return r.newNonASCIIStringWithLength(sub, n)
	}
	if start == end {
		return EmptyString()
	}
	data, n := shortstrings.Slice(math.Float64bits(s.N), start, end)
	if n == 1 && byte(data) < 0x80 {
		return Character(byte(data))
	}
	return Value{
		N: math.Float64frombits(data),
		O: r.Shapes.ShortStrings[n],
	}
}

// SubstringShared is like [RealmPart.Substring], but keeps slices sharing the parent's backing
// storage.
func (r *RealmPart) SubstringShared(s Value, start, end int) Value {
	if !s.IsShortString() {
		sub := s.O.Substring(start, end)
		if s.O.IsASCII() {
			return r.NewASCIIString(sub)
		}
		n := end - start
		if len(sub) == n {
			return r.NewASCIIString(sub)
		}
		return r.newNonASCIIStringWithLength(sub, n)
	}
	if start == end {
		return EmptyString()
	}
	data, n := shortstrings.Slice(math.Float64bits(s.N), start, end)
	if n == 1 && byte(data) < 0x80 {
		return Character(byte(data))
	}
	return Value{
		N: math.Float64frombits(data),
		O: r.Shapes.ShortStrings[n],
	}
}

// StringByteLength returns the byte length of the string's canonical WTF-8 encoding.
func (v Value) StringByteLength() int {
	return len(v.O.Text())
}

// UnitIndexOf returns the first UTF-16 index of sub at or after from, or -1.
// Both values must be strings, and from must be nonnegative. poll, which may be nil, is called
// now and then during a long search.
func (v Value) UnitIndexOf(sub Value, from int, poll func()) int {
	if len(v.O.Text()) > shortstrings.MaxBytes && (len(sub.O.Text()) > shortstrings.MaxBytes || sub.O.flags&ObjInterned != 0) {
		return v.O.UnitIndexOf(sub.O.Str(), from, poll)
	}
	return v.shortStringIndex(sub, from, false, poll)
}

// UnitLastIndexOf returns the last UTF-16 index of sub at or before from, or -1.
// Both values must be strings, and from must be nonnegative. poll is as for [Value.UnitIndexOf].
func (v Value) UnitLastIndexOf(sub Value, from int, poll func()) int {
	if len(v.O.Text()) > shortstrings.MaxBytes && (len(sub.O.Text()) > shortstrings.MaxBytes || sub.O.flags&ObjInterned != 0) {
		return v.O.UnitLastIndexOf(sub.O.Str(), from, poll)
	}
	return v.shortStringIndex(sub, from, true, poll)
}

func (v Value) shortStringIndex(sub Value, from int, backward bool, poll func()) int {
	n, subN := v.StringByteLength(), sub.StringByteLength()
	if n > shortstrings.MaxBytes {
		// The dispatch requires a packed operand, so sub is packed here.
		data := shortstrings.Bytes(math.Float64bits(sub.N))
		text := wtf8.String(data[:subN])
		if backward {
			return v.O.UnitLastIndexOf(text, from, poll)
		}
		return v.O.UnitIndexOf(text, from, poll)
	}
	if subN > shortstrings.MaxBytes {
		return -1
	}
	data, pattern := math.Float64bits(v.N), math.Float64bits(sub.N)
	if backward {
		return shortstrings.LastIndex(data, n, pattern, subN, from)
	}
	return shortstrings.Index(data, n, pattern, subN, from)
}

// IsASCII reports whether s contains only ASCII code units. s must be a string.
func (s Value) IsASCII() bool {
	if s.O.flags&ObjASCIIKnown != 0 {
		return s.O.flags&ObjASCII != 0
	}
	return s.isASCIISlow()
}

func (s Value) isASCIISlow() bool {
	// The bits of a short string tell whether it is ASCII. An interned one has an object of its
	// own instead of a length sentinel, so its flags can cache the answer.
	if len(s.O.Text()) <= shortstrings.MaxBytes && s.O.flags&ObjInterned == 0 {
		return shortstrings.IsASCII(math.Float64bits(s.N))
	}
	return s.O.IsASCII()
}

// IsWellFormed reports whether the string value contains no lone surrogates.
func (v Value) IsWellFormed() bool {
	if v.IsShortString() {
		return shortstrings.IsWellFormed(math.Float64bits(v.N))
	}
	return wtf8.IsWellFormed(v.O.Str())
}

// AppendStringBytes appends the string value's canonical WTF-8 bytes to dst.
func (v Value) AppendStringBytes(dst []byte) []byte {
	if v.IsShortString() {
		data := shortstrings.Bytes(math.Float64bits(v.N))
		return append(dst, data[:len(v.O.Text())]...)
	}
	return append(dst, v.O.Str()...)
}

// IsASCII reports whether s, which is the [Value.RawString] of v when v is a string, consists of
// ASCII characters only.
func IsASCII(v Value, s wtf8.String) bool {
	if v.IsString() && !v.IsShortString() {
		return v.O.IsASCII()
	}
	return wtf8.IsASCII(s)
}

// InitShortStrings creates the sentinels of short strings with the shape of strings.
func (r *RealmPart) InitShortStrings() {
	sentinels := new([shortstrings.MaxBytes + 1]textObject)
	r.Shapes.ShortStrings = new([shortstrings.MaxBytes + 1]*Object)
	for i := range sentinels {
		sentinels[i] = textObject{
			Kind:       KindString,
			shape:      r.Shapes.String,
			objectTail: &zeroTail,
			text:       wtf8.String("\x00\x00\x00\x00\x00\x00\x00\x00")[:i],
		}
		r.Shapes.ShortStrings[i] = newText(&sentinels[i])
	}
}
