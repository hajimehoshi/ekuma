// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin

import (
	"encoding/binary"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/quiet"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/unorm"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	"github.com/hajimehoshi/ekuma/internal/xstrings"
)

// thisStringValue converts a String.prototype receiver to a string value.
func thisStringValue(cx *engine.ExecutionContext, this storage.Value, what string) storage.Value {
	if this.IsString() {
		return this
	}
	cx.RequireObjectCoercible(this, "String.prototype."+what)
	return cx.ToStringValue(this)
}

func requireThisString(cx *engine.ExecutionContext, this storage.Value, what string) storage.Value {
	if this.IsString() {
		return this
	}
	return requireThisStringObject(cx, this, what)
}

// requireThisStringObject is requireThisString for a receiver that is not a string.
func requireThisStringObject(cx *engine.ExecutionContext, this storage.Value, what string) storage.Value {
	s, ok := storage.ThisStringValue(this)
	if !ok {
		cx.ThrowTypeError("String.prototype." + what + " requires that 'this' be a String")
	}
	return s
}

// rejectRegExp throws a TypeError when the argument v of the method what is a regular expression.
func rejectRegExp(cx *engine.ExecutionContext, v storage.Value, what string) {
	if v.IsObject() {
		rejectRegExpObject(cx, v, what)
	}
}

func rejectRegExpObject(cx *engine.ExecutionContext, v storage.Value, what string) {
	if isRegExp(cx, v) {
		cx.ThrowTypeError("first argument to String.prototype." + what + " must not be a regular expression")
	}
}

var (
	// The kernel converts a number or a string, which needs no code to run and cannot throw.
	nativeStringConstructor = engine.RegisterNativeWithKernels(stringConstructor, engine.Kernels{
		Method1:  quiet.StringConstructorKernel,
		Contract: shortContract,
	})
	nativeStringFromCharCode = engine.RegisterNativeWithKernels(stringFromCharCode, engine.Kernels{
		Method1:  quiet.StringFromCharCodeKernel,
		Contract: shortContract,
	})
	nativeStringFromCodePoint = engine.RegisterNative(stringFromCodePoint)
	nativeStringRaw           = engine.RegisterNative(stringRaw)
	nativeStringToString      = engine.RegisterNative(stringToString)
	nativeStringValueOf       = engine.RegisterNative(stringValueOf)
	// The kernels of the methods below are the methods for a string and arguments whose
	// conversions run no code.
	nativeStringCharAt = engine.RegisterNativeWithKernels(stringCharAt, engine.Kernels{
		Method1:  quiet.StringCharAtKernel,
		Contract: polledContract,
	})
	nativeStringAt         = engine.RegisterNative(stringAt)
	nativeStringCharCodeAt = engine.RegisterNativeWithKernels(stringCharCodeAt, engine.Kernels{
		Method1:  quiet.StringCharCodeAtKernel,
		Contract: polledContract,
	})
	nativeStringCodePointAt = engine.RegisterNative(stringCodePointAt)
	nativeStringIndexOf     = engine.RegisterNativeWithKernels(stringIndexOf, engine.Kernels{
		Method1:  quiet.StringIndexOfKernel,
		Contract: polledContract,
	})
	nativeStringLastIndexOf = engine.RegisterNative(stringLastIndexOf)
	nativeStringIncludes    = engine.RegisterNativeWithKernels(stringIncludes, engine.Kernels{
		Method1:  quiet.StringIncludesKernel,
		Contract: polledContract,
	})
	nativeStringStartsWith = engine.RegisterNative(stringStartsWith)
	nativeStringEndsWith   = engine.RegisterNative(stringEndsWith)
	nativeStringSlice      = engine.RegisterNativeWithKernels(stringSlice, engine.Kernels{
		Method1:  quiet.StringSliceKernel1,
		Method2:  quiet.StringSliceKernel2,
		Contract: polledContract,
	})
	nativeStringSubstring = engine.RegisterNativeWithKernels(stringSubstring, engine.Kernels{
		Method1:  quiet.StringSubstringKernel1,
		Method2:  quiet.StringSubstringKernel2,
		Contract: polledContract,
	})
	nativeStringSubstr        = engine.RegisterNative(stringSubstr)
	nativeStringConcat        = engine.RegisterNative(stringConcat)
	nativeStringRepeat        = engine.RegisterNative(stringRepeat)
	nativeStringLocaleCompare = engine.RegisterNative(stringLocaleCompare)
	nativeStringNormalize     = engine.RegisterNative(stringNormalize)
	nativeStringIsWellFormed  = engine.RegisterNative(stringIsWellFormed)
	nativeStringToWellFormed  = engine.RegisterNative(stringToWellFormed)
	nativeStringSplit         = engine.RegisterNativeWithKernels(stringSplit, engine.Kernels{
		Method1:  quiet.StringSplitKernel,
		Contract: polledContract,
	})
	nativeStringIteratorMethod = engine.RegisterNative(stringIteratorMethod)
)

func initString(cx *engine.ExecutionContext) {
	proto := cx.Intrinsic(storage.IntrinsicStringPrototype)
	ctor := lazyConstructor(cx, "String", 1, storage.IntrinsicStringPrototype, nativeStringConstructor)
	method(cx, ctor, "fromCharCode", 1, nativeStringFromCharCode)
	method(cx, ctor, "fromCodePoint", 1, nativeStringFromCodePoint)
	method(cx, ctor, "raw", 1, nativeStringRaw)

	method(cx, proto, "toString", 0, nativeStringToString)
	method(cx, proto, "valueOf", 0, nativeStringValueOf)
	method(cx, proto, "charAt", 1, nativeStringCharAt)
	method(cx, proto, "at", 1, nativeStringAt)
	method(cx, proto, "charCodeAt", 1, nativeStringCharCodeAt)
	method(cx, proto, "codePointAt", 1, nativeStringCodePointAt)
	method(cx, proto, "indexOf", 1, nativeStringIndexOf)
	method(cx, proto, "lastIndexOf", 1, nativeStringLastIndexOf)
	method(cx, proto, "includes", 1, nativeStringIncludes)
	method(cx, proto, "startsWith", 1, nativeStringStartsWith)
	method(cx, proto, "endsWith", 1, nativeStringEndsWith)
	method(cx, proto, "slice", 2, nativeStringSlice)
	method(cx, proto, "substring", 2, nativeStringSubstring)
	method(cx, proto, "substr", 2, nativeStringSubstr)
	cx.SetIntrinsic(storage.IntrinsicStringPrototypeConcat, method(cx, proto, "concat", 1, nativeStringConcat))
	method(cx, proto, "repeat", 1, nativeStringRepeat)
	method(cx, proto, "padStart", 1, nativeStringPadStart)
	method(cx, proto, "padEnd", 1, nativeStringPadEnd)
	method(cx, proto, "trim", 0, nativeStringTrim)
	trimStart := method(cx, proto, "trimStart", 0, nativeStringTrimStart)
	trimEnd := method(cx, proto, "trimEnd", 0, nativeStringTrimEnd)
	cx.Define(proto, cx.Intern("trimLeft"), storage.ObjectValue(trimStart), storage.FlagsHidden)
	cx.Define(proto, cx.Intern("trimRight"), storage.ObjectValue(trimEnd), storage.FlagsHidden)
	// The HTML methods of Annex B.
	method(cx, proto, "anchor", 1, nativeStringAnchor)
	method(cx, proto, "big", 0, nativeStringBig)
	method(cx, proto, "blink", 0, nativeStringBlink)
	method(cx, proto, "bold", 0, nativeStringBold)
	method(cx, proto, "fixed", 0, nativeStringFixed)
	method(cx, proto, "fontcolor", 1, nativeStringFontcolor)
	method(cx, proto, "fontsize", 1, nativeStringFontsize)
	method(cx, proto, "italics", 0, nativeStringItalics)
	method(cx, proto, "link", 1, nativeStringLink)
	method(cx, proto, "small", 0, nativeStringSmall)
	method(cx, proto, "strike", 0, nativeStringStrike)
	method(cx, proto, "sub", 0, nativeStringSub)
	method(cx, proto, "sup", 0, nativeStringSup)

	method(cx, proto, "toUpperCase", 0, nativeStringToUpperCase)
	method(cx, proto, "toLowerCase", 0, nativeStringToLowerCase)
	toLocaleUpper := method(cx, proto, "toLocaleUpperCase", 0, nativeStringToLocaleUpperCase)
	toLocaleLower := method(cx, proto, "toLocaleLowerCase", 0, nativeStringToLocaleLowerCase)
	method(cx, proto, "localeCompare", 1, nativeStringLocaleCompare)
	if intlHooks.InitStringLocale != nil {
		intlHooks.InitStringLocale(cx, proto, toLocaleUpper, toLocaleLower)
	}
	method(cx, proto, "normalize", 0, nativeStringNormalize)
	method(cx, proto, "isWellFormed", 0, nativeStringIsWellFormed)
	method(cx, proto, "toWellFormed", 0, nativeStringToWellFormed)
	// split, replace, replaceAll, match and search borrow the RegExp object of a literal separator
	// or pattern. RegExp.prototype[@@split] and the others reach it only through UnmodifiedRegExpMatcher,
	// and run no script code before the last use of it, except the conversions of the other
	// arguments, which the conditions below rule out, and the replacer function, which runs last
	// and is not passed the object.
	cx.LendRegExpLiterals(method(cx, proto, "split", 2, nativeStringSplit))
	cx.LendRegExpLiterals(method(cx, proto, "replace", 2, nativeStringReplace))
	cx.LendRegExpLiterals(method(cx, proto, "replaceAll", 2, nativeStringReplaceAll))
	cx.LendRegExpLiterals(method(cx, proto, "match", 1, nativeStringMatch))
	method(cx, proto, "matchAll", 1, nativeStringMatchAll)
	cx.LendRegExpLiterals(method(cx, proto, "search", 1, nativeStringSearch))
	cx.SetIntrinsic(storage.IntrinsicStringPrototypeIterator, symMethod(cx, proto, cx.WellKnownSymbol(storage.SymbolIterator), "[Symbol.iterator]", 0, nativeStringIteratorMethod))
}

func stringConstructor(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := cx.NewString("")
	if len(args) > 0 {
		if cx.GetNewTarget() == nil && args[0].IsSymbol() {
			sym, _ := storage.ThisSymbolValue(args[0])
			desc, _ := storage.SymbolDescription(sym)
			checkStringLength(cx, len(desc)+8)
			return cx.NewString("Symbol(" + desc + ")")
		}
		s = cx.ToStringValue(args[0])
	}
	if nt := cx.GetNewTarget(); nt != nil {
		return storage.ObjectValue(cx.NewStringObject(s, cx.GetPrototypeFromConstructor(nt, storage.IntrinsicStringPrototype)))
	}
	return s
}

func stringFromCharCode(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	if len(args) == 0 {
		return cx.NewString("")
	}
	if len(args) == 1 {
		a := args[0]
		var u uint16
		if a.IsNumber() {
			n := a.Number()
			if n >= 0 && n < 0x10000 && n == math.Trunc(n) {
				u = uint16(n)
			} else {
				u = uint16(cx.ToUint32(a))
			}
		} else {
			u = uint16(cx.ToUint32(a))
		}
		return cx.UnitString(u)
	}
	var asciiBuf [256]byte
	ascii := asciiBuf[:0]
	if len(args) > len(asciiBuf) {
		ascii = make([]byte, 0, min(len(args), storage.PollInterval))
	}
	for i, a := range args {
		cx.PollAt(int64(i))
		var u uint16
		if a.IsNumber() {
			n := a.Number()
			if n >= 0 && n < 0x10000 && n == math.Trunc(n) {
				u = uint16(n)
			} else {
				u = uint16(cx.ToUint32(a))
			}
		} else {
			u = uint16(cx.ToUint32(a))
		}
		if u >= 0x80 {
			var ubuf [charactersOnStack]uint16
			units := ubuf[:0]
			if len(args) > len(ubuf) {
				units = make([]uint16, 0, min(len(args), storage.PollInterval))
			}
			for j := range i {
				cx.PollAt(int64(j))
				units = append(units, uint16(ascii[j]))
			}
			units = append(units, u)
			for j, b := range args[i+1:] {
				cx.PollAt(int64(j))
				units = append(units, uint16(cx.ToUint32(b)))
			}
			s := cx.StringFromCodeUnits(units)
			checkStringLength(cx, s.StringByteLength())
			return s
		}
		ascii = append(ascii, byte(u))
	}
	return cx.NewASCIIStringBytes(ascii)
}

func stringFromCodePoint(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	var buf [charactersOnStack]rune
	points := buf[:0]
	if len(args) > len(buf) {
		points = make([]rune, 0, min(len(args), storage.PollInterval))
	}
	for i, a := range args {
		cx.PollAt(int64(i))
		n := cx.ToNumber(a)
		if n != math.Trunc(n) || n < 0 || n > 0x10FFFF {
			cx.ThrowRangeError("invalid code point " + string(numconv.NumberToString(n)))
		}
		points = append(points, rune(n))
	}
	s := cx.CodePointsToString(points)
	checkStringLength(cx, s.StringByteLength())
	return s
}

func stringRaw(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	cooked := cx.ToObject(arg(args, 0))
	raw := cx.ToObject(cx.GetV(storage.ObjectValue(cooked), cx.Key(storage.KeyRaw)))
	n := cx.LengthOfArrayLike(raw)
	var buf [stringPartsOnStack]storage.Value
	parts := buf[:0]
	var length int
	for i := range n {
		parts, length = appendStringPart(cx, parts, length, cx.ToStringValue(getAt(cx, raw, i)))
		if i+1 < n && i+1 < int64(len(args)) {
			parts, length = appendStringPart(cx, parts, length, cx.ToStringValue(args[i+1]))
		}
	}
	return cx.ConcatStrings(parts)
}

func stringToString(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return requireThisString(cx, this, "toString")
}

func stringValueOf(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return requireThisString(cx, this, "valueOf")
}

func stringCharAt(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "charAt")
	return quiet.UnitStringAt(cx.Quiet(), s, cx.ToIntegerOrInfinity(arg(args, 0)))
}

func stringAt(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "at")
	n := float64(s.StringLength())
	i := cx.ToIntegerOrInfinity(arg(args, 0))
	if i < 0 {
		i += n
	}
	if i < 0 || i >= n {
		return storage.Undefined
	}
	return cx.UnitString(s.UnitAt(int(i)))
}

func stringCharCodeAt(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "charCodeAt")
	return quiet.CodeUnitAt(s, cx.ToIntegerOrInfinity(arg(args, 0)))
}

func stringCodePointAt(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "codePointAt")
	i := cx.ToIntegerOrInfinity(arg(args, 0))
	n := s.StringLength()
	if i < 0 || i >= float64(n) {
		return storage.Undefined
	}
	return storage.Number(float64(s.CodePointAt(int(i))))
}

func stringIndexOf(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "indexOf")
	sub := cx.ToStringValue(arg(args, 0))
	from := numconv.RelativeIndex(math.Max(cx.ToIntegerOrInfinity(arg(args, 1)), 0), s.StringLength())
	return storage.Number(float64(s.UnitIndexOf(sub, from, cx.Poll)))
}

func stringLastIndexOf(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "lastIndexOf")
	sub := cx.ToStringValue(arg(args, 0))
	n := s.StringLength()
	from := n
	if p := cx.ToNumber(arg(args, 1)); p == p {
		from = numconv.RelativeIndex(math.Max(numconv.ToIntegerOrInfinity(p), 0), n)
	}
	return storage.Number(float64(s.UnitLastIndexOf(sub, from, cx.Poll)))
}

func stringIncludes(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "includes")
	rejectRegExp(cx, arg(args, 0), "includes")
	sub := cx.ToStringValue(arg(args, 0))
	from := numconv.RelativeIndex(math.Max(cx.ToIntegerOrInfinity(arg(args, 1)), 0), s.StringLength())
	return storage.Bool(s.UnitIndexOf(sub, from, cx.Poll) >= 0)
}

func stringStartsWith(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "startsWith")
	rejectRegExp(cx, arg(args, 0), "startsWith")
	sub := cx.ToStringValue(arg(args, 0))
	n := s.StringLength()
	from := numconv.RelativeIndex(math.Max(cx.ToIntegerOrInfinity(arg(args, 1)), 0), n)
	end := from + sub.StringLength()
	return storage.Bool(end <= n && s.SubstringEquals(from, end, sub))
}

func stringEndsWith(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "endsWith")
	rejectRegExp(cx, arg(args, 0), "endsWith")
	sub := cx.ToStringValue(arg(args, 0))
	n := s.StringLength()
	end := n
	if e := arg(args, 1); !e.IsUndefined() {
		end = numconv.RelativeIndex(math.Max(cx.ToIntegerOrInfinity(e), 0), n)
	}
	start := end - sub.StringLength()
	return storage.Bool(start >= 0 && s.SubstringEquals(start, end, sub))
}

func stringSlice(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "slice")
	start, end := cx.ToIntegerOrInfinity(arg(args, 0)), math.Inf(1)
	if e := arg(args, 1); !e.IsUndefined() {
		end = cx.ToIntegerOrInfinity(e)
	}
	return quiet.SliceString(cx.Quiet(), s, start, end)
}

func stringSubstring(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "substring")
	start, end := cx.ToIntegerOrInfinity(arg(args, 0)), math.Inf(1)
	if e := arg(args, 1); !e.IsUndefined() {
		end = cx.ToIntegerOrInfinity(e)
	}
	return quiet.SubstringOf(cx.Quiet(), s, start, end)
}

func stringSubstr(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "substr")
	n := s.StringLength()
	start := numconv.RelativeIndex(cx.ToIntegerOrInfinity(arg(args, 0)), n)
	length := float64(n)
	if l := arg(args, 1); !l.IsUndefined() {
		length = cx.ToIntegerOrInfinity(l)
	}
	end := int(math.Min(float64(start)+math.Max(length, 0), float64(n)))
	if start >= end {
		return cx.NewString("")
	}
	return cx.Substring(s, start, end)
}

func stringConcat(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	cx.RequireObjectCoercible(this, "String.prototype.concat")
	s := cx.ToStringValue(this)
	if len(args) == 0 {
		return s
	}
	if len(args) == 1 {
		return cx.Concat(s, cx.ToStringValue(args[0]))
	}
	var buf [stringPartsOnStack]storage.Value
	parts, length := append(buf[:0], s), s.StringByteLength()
	for i, a := range args {
		cx.PollAt(int64(i))
		parts, length = appendStringPart(cx, parts, length, cx.ToStringValue(a))
	}
	return cx.ConcatStrings(parts)
}

func stringRepeat(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "repeat")
	n := cx.ToIntegerOrInfinity(arg(args, 0))
	if n < 0 || math.IsInf(n, 0) {
		cx.ThrowRangeError("invalid count value: " + string(numconv.NumberToString(n)))
	}
	if n == 0 {
		return cx.NewString("")
	}
	byteLength := s.StringByteLength()
	if byteLength == 0 {
		return cx.NewString("")
	}
	if n > storage.MaxStringLength {
		cx.ThrowRangeError("invalid string length")
	}
	if n == 1 {
		return s
	}
	if repeated, ok := cx.RepeatShort(s, int(n)); ok {
		return repeated
	}
	text := s.String()
	if wtf8.JoinsPair(text, text) {
		b := wtf8.LimitedBuffer{Limit: storage.MaxStringLength}
		if !b.TryWriteRepeated(text, int(n), cx.Poll) {
			cx.ThrowRangeError("invalid string length")
		}
		return cx.NewBufferString(&b.Buffer)
	}
	if int64(int(n))*int64(byteLength) > storage.MaxStringLength {
		cx.ThrowRangeError("invalid string length")
	}
	return cx.NewOwnedString(repeatString(cx, text, int(n)))
}

var (
	nativeStringPadStart = engine.RegisterNative(stringPadNative("padStart", true))
	nativeStringPadEnd   = engine.RegisterNative(stringPadNative("padEnd", false))
)

// stringPadNative returns the method name of String.prototype, which pads a string at its start with
// atStart and at its end otherwise.
//
//go:noinline
func stringPadNative(name string, atStart bool) engine.NativeFunc {
	return func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		s := thisStringValue(cx, this, name)
		target := numconv.ToLength(cx.ToNumber(arg(args, 0)))
		n := int64(s.StringLength())
		if target <= n {
			return s
		}
		fill := cx.NewString(" ")
		if f := arg(args, 1); !f.IsUndefined() {
			fill = cx.ToStringValue(f)
		}
		if fill.StringByteLength() == 0 {
			return s
		}
		if target > storage.MaxStringLength {
			cx.ThrowRangeError("invalid string length")
		}
		need := target - n
		if padded, ok := cx.PadShort(s, fill, int(target), int(need), atStart); ok {
			return padded
		}
		if need == int64(fill.StringLength()) {
			if atStart {
				return cx.Concat(fill, s)
			}
			return cx.Concat(s, fill)
		}
		if s.IsASCII() && fill.IsASCII() {
			return padASCIIString(cx, s, fill, int(target), int(need), atStart)
		}
		text := fill.String()
		fl := int64(fill.StringLength())
		reps := need / fl
		if int64(int(reps)) != reps {
			cx.ThrowRangeError("invalid string length")
		}
		rem := int(need % fl)
		var remSub wtf8.String
		if rem != 0 {
			remSub = fill.Substring(0, rem)
		}
		b := wtf8.LimitedBuffer{Limit: storage.MaxStringLength}
		if est := int64(s.StringByteLength()) + reps*int64(len(text)) + int64(len(remSub)); est <= storage.MaxStringLength {
			b.Grow(min(int(est), storage.PollInterval))
		}
		if !atStart && !b.TryWriteRepeated(s.String(), 1, cx.Poll) {
			cx.ThrowRangeError("invalid string length")
		}
		if !b.TryWriteRepeated(text, int(reps), cx.Poll) {
			cx.ThrowRangeError("invalid string length")
		}
		if rem != 0 && !b.TryWriteRepeated(remSub, 1, cx.Poll) {
			cx.ThrowRangeError("invalid string length")
		}
		if atStart && !b.TryWriteRepeated(s.String(), 1, cx.Poll) {
			cx.ThrowRangeError("invalid string length")
		}
		return cx.NewBufferString(&b.Buffer)
	}
}

func copyASCIIString(dst []byte, s storage.Value) int {
	if data, n, ok := s.PackedShortString(); ok {
		b := shortstrings.Bytes(data)
		return copy(dst, b[:n])
	}
	return copy(dst, s.String())
}

func fillASCIIBytes(dst []byte, fill storage.Value) {
	if len(dst) == 0 {
		return
	}
	n := copyASCIIString(dst, fill)
	for k := n; k < len(dst); k *= 2 {
		copy(dst[k:], dst[:k])
	}
}

func writeStringChunks(b *strings.Builder, text string, poll func()) {
	for len(text) > storage.PollInterval {
		b.WriteString(text[:storage.PollInterval])
		text = text[storage.PollInterval:]
		poll()
	}
	b.WriteString(text)
}

func writeRepeatedASCII(b *strings.Builder, fill storage.Value, need int, poll func()) {
	const chunkSize = 4096
	const pollChunk = 1 << 16
	if need <= chunkSize {
		var chunk [chunkSize]byte
		fillASCIIBytes(chunk[:need], fill)
		b.Write(chunk[:need])
		return
	}
	fl := fill.StringByteLength()
	if fl >= chunkSize {
		text := fill.String()
		written := 0
		for written < need {
			if written > 0 && written%pollChunk < fl {
				poll()
			}
			take := min(fl, need-written)
			writeStringChunks(b, string(text[:take]), poll)
			written += take
		}
		return
	}
	// Build a chunk whose length is a multiple of fl so repeating it preserves fill alignment.
	unit := (chunkSize / fl) * fl
	var chunk [chunkSize]byte
	fillASCIIBytes(chunk[:unit], fill)
	written := 0
	for written+unit <= need {
		if written > 0 && written&(pollChunk-1) < unit {
			poll()
		}
		b.Write(chunk[:unit])
		written += unit
	}
	if rem := need - written; rem > 0 {
		b.Write(chunk[:rem])
	}
}

func padASCIIString(cx *engine.ExecutionContext, s, fill storage.Value, target, need int, atStart bool) storage.Value {
	if target <= 256 {
		var buf [256]byte
		if atStart {
			fillASCIIBytes(buf[:need], fill)
			copyASCIIString(buf[need:target], s)
		} else {
			sn := copyASCIIString(buf[:target], s)
			fillASCIIBytes(buf[sn:target], fill)
		}
		return cx.NewASCIIStringBytes(buf[:target])
	}
	var b strings.Builder
	b.Grow(min(target, storage.PollInterval))
	writeASCII := func(v storage.Value) {
		if data, n, ok := v.PackedShortString(); ok {
			buf := shortstrings.Bytes(data)
			b.Write(buf[:n])
			return
		}
		writeStringChunks(&b, string(v.String()), cx.Poll)
	}
	if !atStart {
		writeASCII(s)
	}
	writeRepeatedASCII(&b, fill, need, cx.Poll)
	if atStart {
		writeASCII(s)
	}
	return cx.NewASCIIBuilderString(&b)
}

var (
	nativeStringTrim      = engine.RegisterNative(stringTrimNative("trim", true, true))
	nativeStringTrimStart = engine.RegisterNative(stringTrimNative("trimStart", true, false))
	nativeStringTrimEnd   = engine.RegisterNative(stringTrimNative("trimEnd", false, true))
)

// stringTrimNative returns the method name of String.prototype, which trims a string at its start
// with start and at its end with end.
//
//go:noinline
func stringTrimNative(name string, start, end bool) engine.NativeFunc {
	return func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		s := thisStringValue(cx, this, name)
		return cx.TrimString(s, start, end)
	}
}

var (
	nativeStringAnchor    = engine.RegisterNative(stringHTMLNative("anchor", "a", "name"))
	nativeStringBig       = engine.RegisterNative(stringHTMLNative("big", "big", ""))
	nativeStringBlink     = engine.RegisterNative(stringHTMLNative("blink", "blink", ""))
	nativeStringBold      = engine.RegisterNative(stringHTMLNative("bold", "b", ""))
	nativeStringFixed     = engine.RegisterNative(stringHTMLNative("fixed", "tt", ""))
	nativeStringFontcolor = engine.RegisterNative(stringHTMLNative("fontcolor", "font", "color"))
	nativeStringFontsize  = engine.RegisterNative(stringHTMLNative("fontsize", "font", "size"))
	nativeStringItalics   = engine.RegisterNative(stringHTMLNative("italics", "i", ""))
	nativeStringLink      = engine.RegisterNative(stringHTMLNative("link", "a", "href"))
	nativeStringSmall     = engine.RegisterNative(stringHTMLNative("small", "small", ""))
	nativeStringStrike    = engine.RegisterNative(stringHTMLNative("strike", "strike", ""))
	nativeStringSub       = engine.RegisterNative(stringHTMLNative("sub", "sub", ""))
	nativeStringSup       = engine.RegisterNative(stringHTMLNative("sup", "sup", ""))
)

// stringHTMLNative returns the method name of String.prototype, which makes an element tag of a
// string. The argument of the method is the value of the attribute attr, unless attr is empty.
//
//go:noinline
func stringHTMLNative(name string, tag, attr wtf8.String) engine.NativeFunc {
	return func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		// CreateHTML.
		s := thisStringValue(cx, this, name)
		b := wtf8.LimitedBuffer{Limit: storage.MaxStringLength}
		b.WriteString("<" + tag)
		if attr != "" {
			v := cx.ToString(arg(args, 0))
			b.WriteString(" " + attr + "=\"")
			var pacer engine.Pacer
			for i := 0; i < len(v); {
				pacer.Step(cx)
				end := wtf8.ChunkEnd(v, i+min(mapChunk, len(v)-i))
				j := strings.IndexByte(string(v[i:end]), '"')
				if j < 0 {
					if !b.TryWriteString(v[i:end]) {
						cx.ThrowRangeError("invalid string length")
					}
					i = end
					if i < len(v) {
						cx.Poll()
					}
					continue
				}
				if !b.TryWriteString(v[i:i+j]) || !b.TryWriteString("&quot;") {
					cx.ThrowRangeError("invalid string length")
				}
				i += j + 1
			}
			if !b.TryWriteString("\"") {
				cx.ThrowRangeError("invalid string length")
			}
		}
		if b.Len()+1+s.StringByteLength()+2+len(tag)+1 > storage.MaxStringLength {
			cx.ThrowRangeError("invalid string length")
		}
		if !b.TryWriteString(">") || !s.TryWriteStringTo(&b) || !b.TryWriteString("</"+tag+">") {
			cx.ThrowRangeError("invalid string length")
		}
		return cx.NewBufferString(&b.Buffer)
	}
}

func stringLocaleCompare(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "localeCompare")
	that := cx.ToStringValue(arg(args, 0))
	if s.IsASCII() && that.IsASCII() {
		// An ASCII string is in every normalization form.
		if min(s.StringByteLength(), that.StringByteLength()) <= storage.PollInterval {
			return storage.Number(float64(storage.CompareStrings(s, that)))
		}
		return storage.Number(float64(wtf8.ComparePoll(s.String(), that.String(), cx.Poll)))
	}
	return storage.Number(float64(wtf8.ComparePoll(mapLimited(cx, s.String(), normalizations[unorm.NFC]), mapLimited(cx, that.String(), normalizations[unorm.NFC]), cx.Poll)))
}

func stringNormalize(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "normalize")
	form := unorm.NFC
	if f := arg(args, 0); !f.IsUndefined() {
		switch cx.ToString(f) {
		case "NFC":
		case "NFD":
			form = unorm.NFD
		case "NFKC":
			form = unorm.NFKC
		case "NFKD":
			form = unorm.NFKD
		default:
			cx.ThrowRangeError("the normalization form should be one of NFC, NFD, NFKC, NFKD")
		}
	}
	if s.IsASCII() {
		return s
	}
	str := s.String()
	if wtf8.IsWellFormedPoll(str, cx.Poll) && unorm.QuickCheck(form, string(str), cx.Poll) {
		return s
	}
	return cx.NewString(mapLimited(cx, str, normalizations[form]))
}

func stringIsWellFormed(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return storage.Bool(cx.IsWellFormed(thisStringValue(cx, this, "isWellFormed")))
}

func stringToWellFormed(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return cx.ToWellFormed(thisStringValue(cx, this, "toWellFormed"))
}

func stringSplit(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	cx.RequireObjectCoercible(this, "String.prototype.split")
	sepArg, limArg := arg(args, 0), arg(args, 1)
	if !this.IsString() || limArg.IsObject() {
		sepArg = cx.OwnRegExp(sepArg)
	}
	// Follow ECMA-262 #3009: only Objects consult @@split, not non-nullish primitives.
	if sepArg.IsObject() {
		if this.IsString() && limArg.IsUndefined() && this.StringByteLength() <= storage.PollInterval {
			if re := cx.Quiet().UnmodifiedRegExpMatcher(sepArg.Object()); re != nil {
				if v, ok := quiet.SplitUnmodified(cx.Quiet(), sepArg.Object(), re, this, math.MaxUint32, re.Flags()&(regexp.FlagUnicode|regexp.FlagUnicodeSets) != 0); ok {
					return v
				}
			}
		}
		if m := cx.GetMethod(sepArg, cx.WellKnownSymbol(storage.SymbolSplit)); m != nil {
			return cx.Call(m, sepArg, this, limArg)
		}
	}
	s := cx.ToStringValue(this)
	limit := uint32(math.MaxUint32)
	if !limArg.IsUndefined() {
		limit = cx.ToUint32(limArg)
	}
	sep := cx.ToStringValue(sepArg)
	if limit == 0 {
		return storage.ObjectValue(cx.NewArray(nil))
	}
	if sepArg.IsUndefined() {
		return storage.ObjectValue(cx.NewArray([]storage.Value{s}))
	}
	if sep.StringByteLength() == 0 {
		n64 := min(uint64(s.StringLength()), uint64(limit))
		if n64 > uint64(storage.MaxValueSliceLen()) {
			cx.ThrowRangeError("invalid array length")
		}
		n := int(n64)
		out := make([]storage.Value, 0, min(n, storage.PollInterval))
		for len(out) < n {
			i := len(out)
			if i > 0 {
				cx.Poll()
			}
			if i == cap(out) {
				out = engine.GrowList(cx, out, int64(n))
			}
			out = out[:min(cap(out), i+storage.PollInterval)]
			unitStrings(cx, out[i:], s, i)
		}
		return storage.ObjectValue(cx.NewArray(out))
	}
	var pacer engine.Pacer
	if cx.IsWellFormed(sep) && cx.IsWellFormed(s) {
		sStr, sepStr := s.String(), sep.String()
		sepBytes := len(sepStr)
		initCap := min(int64(limit), 16, storage.MaxValueSliceLen())
		out := make([]storage.Value, 0, int(initCap))
		var start int
		for uint32(len(out)) < limit {
			idx := xstrings.Index(sStr[start:], sepStr, cx.Poll)
			if idx < 0 {
				var ok bool
				if out, ok = storage.AppendValue(out, cx.SliceString(s, sStr[start:])); !ok {
					cx.ThrowRangeError("invalid array length")
				}
				break
			}
			var ok bool
			if out, ok = storage.AppendValue(out, cx.SliceString(s, sStr[start:start+idx])); !ok {
				cx.ThrowRangeError("invalid array length")
			}
			pacer.Steps(cx, idx+sepBytes)
			start += idx + sepBytes
		}
		return storage.ObjectValue(cx.NewArray(out))
	}
	var out []storage.Value
	sepLen := sep.StringLength()
	var start int
	for uint32(len(out)) < limit {
		pos := s.UnitIndexOf(sep, start, cx.Poll)
		if pos < 0 {
			var ok bool
			if out, ok = storage.AppendValue(out, cx.Substring(s, start, s.StringLength())); !ok {
				cx.ThrowRangeError("invalid array length")
			}
			break
		}
		var ok bool
		if out, ok = storage.AppendValue(out, cx.Substring(s, start, pos)); !ok {
			cx.ThrowRangeError("invalid array length")
		}
		// The search read what precedes the separator.
		pacer.Steps(cx, pos+sepLen-start)
		start = pos + sepLen
	}
	return storage.ObjectValue(cx.NewArray(out))
}

var (
	nativeStringReplace = engine.RegisterNativeWithKernels(stringReplaceNative("replace", false), engine.Kernels{
		Method2:  quiet.StringReplaceKernel,
		Contract: polledContract,
	})
	nativeStringReplaceAll = engine.RegisterNative(stringReplaceNative("replaceAll", true))
)

// stringReplaceNative returns the method name of String.prototype, which replaces all matches with
// all and the first one otherwise.
//
//go:noinline
func stringReplaceNative(name string, all bool) engine.NativeFunc {
	fullName := "String.prototype." + name
	return func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		cx.RequireObjectCoercible(this, fullName)
		pat, rep := arg(args, 0), arg(args, 1)
		if !this.IsString() || rep.IsObject() && !rep.IsCallable() {
			pat = cx.OwnRegExp(pat)
		}
		// Follow ECMA-262 #3009: only Objects consult @@replace, not non-nullish primitives.
		if pat.IsObject() {
			if all {
				requireGlobalRegExp(cx, pat.Object(), "replaceAll")
			}
			// Where it runs no JavaScript and cannot throw but for a too long result, the original
			// @@replace is done without a native frame.
			if this.IsString() && rep.IsString() {
				if v, ok := replaceUnmodified(cx, pat.Object(), this, rep.String()); ok {
					return v
				}
			}
			if m := cx.GetMethod(pat, cx.WellKnownSymbol(storage.SymbolReplace)); m != nil {
				return cx.Call(m, pat, this, rep)
			}
		}
		s := cx.ToStringValue(this)
		search := cx.ToStringValue(pat)
		functional := rep.IsCallable()
		var repStr wtf8.String
		var hasDollar bool
		if !functional {
			repStr = cx.ToString(rep)
			hasDollar = wtf8.IndexBytePoll(repStr, '$', cx.Poll) >= 0
		}
		n := s.StringLength()
		searchLen := search.StringLength()
		advance := max(1, searchLen)
		if !functional {
			pos := s.UnitIndexOf(search, 0, cx.Poll)
			if pos < 0 {
				return s
			}
			if all && !hasDollar && searchLen == 0 && len(repStr) > 0 {
				minRep := len(repStr)
				if r, _ := wtf8.DecodeRune(repStr); wtf8.IsLowSurrogate(r) {
					minRep -= 2
				}
				if r, _ := wtf8.DecodeLastRune(repStr); wtf8.IsHighSurrogate(r) {
					minRep -= 2
				}
				if minRep > 0 && int64(minRep) > (storage.MaxStringLength-int64(s.StringByteLength()))/int64(n+1) {
					cx.ThrowRangeError("invalid string length")
				}
			}
			b := wtf8.LimitedBuilder{Limit: storage.MaxStringLength}
			if !all {
				b.Grow(min(storage.PollInterval, replacementCapacity(s.StringByteLength(), search.StringByteLength(), len(repStr), 1)))
			} else if len(repStr) <= search.StringByteLength() {
				b.Grow(min(storage.PollInterval, s.StringByteLength()))
			}
			subst := substitution{
				str:      s,
				length:   n,
				template: repStr,
			}
			end := 0
			for {
				subst.pacer.Steps(cx, pos+advance-end)
				writeLimited(cx, &b, s.Substring(end, pos))
				if !hasDollar {
					writeLimited(cx, &b, repStr)
				} else {
					subst.write(cx, &b, search.String(), pos, pos+searchLen, substCaptures{}, storage.Undefined)
				}
				end = pos + searchLen
				from := pos + advance
				if !all || from > n {
					break
				}
				pos = s.UnitIndexOf(search, from, cx.Poll)
				if pos < 0 {
					break
				}
			}
			if end < n {
				writeLimited(cx, &b, s.Substring(end, n))
			}
			return cx.NewBuilderString(&b.Builder)
		}
		var pacer engine.Pacer
		// Both strings are immutable. Calling the replacer cannot change the remaining matches.
		pos := s.UnitIndexOf(search, 0, cx.Poll)
		if pos < 0 {
			return s
		}
		b := wtf8.LimitedBuilder{Limit: storage.MaxStringLength}
		var end int
		for pos >= 0 {
			pacer.Steps(cx, pos+advance-end)
			replacement := cx.ToString(cx.Call(rep.Object(), storage.Undefined, search, storage.Number(float64(pos)), s))
			writeLimited(cx, &b, s.Substring(end, pos))
			writeLimited(cx, &b, replacement)
			end = pos + searchLen
			from := pos + advance
			if !all || from > n {
				break
			}
			pos = s.UnitIndexOf(search, from, cx.Poll)
		}
		if end < n {
			writeLimited(cx, &b, s.Substring(end, n))
		}
		return cx.NewBuilderString(&b.Builder)
	}
}

var (
	nativeStringMatch = engine.RegisterNativeWithKernels(stringMatchNative("match", storage.SymbolMatch), engine.Kernels{
		Method1:  quiet.StringMatchKernel,
		Contract: polledContract,
	})
	nativeStringMatchAll = engine.RegisterNative(stringMatchNative("matchAll", storage.SymbolMatchAll))
	nativeStringSearch   = engine.RegisterNative(stringMatchNative("search", storage.SymbolSearch))
)

// stringMatchNative returns the method name of String.prototype, which calls the method key of a
// regular expression.
//
//go:noinline
func stringMatchNative(name string, key storage.WellKnownSymbol) engine.NativeFunc {
	fullName := "String.prototype." + name
	return func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		cx.RequireObjectCoercible(this, fullName)
		pat := arg(args, 0)
		if !this.IsString() {
			pat = cx.OwnRegExp(pat)
		}
		// Follow ECMA-262 #3009: only Objects consult @@match, @@matchAll and @@search, not
		// non-nullish primitives.
		if pat.IsObject() {
			if name == "matchAll" {
				requireGlobalRegExp(cx, pat.Object(), "matchAll")
			}
			if name == "match" && this.IsString() && this.StringByteLength() <= storage.PollInterval {
				if re := cx.Quiet().UnmodifiedRegExpMatcher(pat.Object()); re != nil {
					if v, ok := matchUnmodified(cx, pat.Object(), re, this); ok {
						return v
					}
				}
			}
			if m := cx.GetMethod(pat, cx.WellKnownSymbol(key)); m != nil {
				return cx.Call(m, pat, this)
			}
		}
		s := cx.ToStringValue(this)
		flags := storage.Undefined
		if name == "matchAll" {
			flags = cx.NewString("g")
		}
		rx := regExpCreate(cx, pat, flags)
		return cx.CallValue(cx.GetV(storage.ObjectValue(rx), cx.WellKnownSymbol(key)), storage.ObjectValue(rx), s)
	}
}

func stringIteratorMethod(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisStringValue(cx, this, "[Symbol.iterator]")
	return storage.ObjectValue(cx.NewIteratorObject(cx.Intrinsic(storage.IntrinsicStringIteratorPrototype), quiet.NewStringIterator(s.String())))
}

const (
	// charactersOnStack is the number of code units or code points a built-in collects without
	// allocating.
	charactersOnStack = 32

	// stringPartsOnStack is the number of strings a built-in collects for concatenation before
	// it joins them.
	stringPartsOnStack = 16
)

func replacementCapacity(inputBytes, searchBytes, replacementBytes, matches int) int {
	// A match can split a surrogate pair, so its standalone WTF-8 byte length
	// can overstate the bytes removed. Substitutions can also change the result size.
	size := int64(inputBytes) + int64(matches)*int64(replacementBytes-searchBytes)
	if size < 0 || size > storage.MaxStringLength {
		return 0
	}
	return int(size)
}

// checkStringLength throws a RangeError when n is more bytes than a string may have.
func checkStringLength(cx *engine.ExecutionContext, n int) {
	if n > storage.MaxStringLength {
		cx.ThrowRangeError("invalid string length")
	}
}

// appendStringPart appends the string s to parts, whose strings have length bytes in all, and
// returns the new parts and length. It throws a RangeError instead when the length would pass
// MaxStringLength. The strings of a full parts are first joined into one, so parts never grows
// beyond its capacity.
func appendStringPart(cx *engine.ExecutionContext, parts []storage.Value, length int, s storage.Value) ([]storage.Value, int) {
	n := s.StringByteLength()
	if n == 0 {
		return parts, length
	}
	if len(parts) > 0 && n >= 3 && !s.IsASCII() {
		prev := parts[len(parts)-1]
		if prev.StringByteLength() >= 3 && !prev.IsASCII() && wtf8.JoinsPair(prev.String(), s.String()) {
			length -= 2
		}
	}
	length += n
	checkStringLength(cx, length)
	if len(parts) == cap(parts) {
		parts = append(parts[:0], cx.ConcatStrings(parts))
	}
	return append(parts, s), length
}

// writeStringLimited writes ToString(v) to b, and throws a RangeError when b would get longer than
// MaxStringLength. A string v that would make b too long is not written.
func writeStringLimited(cx *engine.ExecutionContext, b *wtf8.LimitedBuffer, v storage.Value) {
	if !tryWriteString(cx, b, v) {
		cx.ThrowRangeError("invalid string length")
	}
}

// unitStrings sets the elements of out to the strings of the code units of s from the index start
// on.
func unitStrings(cx *engine.ExecutionContext, out []storage.Value, s storage.Value, start int) {
	for i := range out {
		out[i] = cx.UnitString(s.UnitAt(start + i))
	}
}

// stringMapping is a mapping of the well-formed strings.
type stringMapping struct {
	// f maps s[start:end], which begins and ends at boundaries, in the context of the rest of s.
	// poll is called now and then while f maps a long part.
	f func(s string, start, end int, poll func()) string

	// fLimited is like f, bounded to at most limit output bytes.
	fLimited func(s string, start, end, limit int, poll func()) (string, bool)

	// boundary returns the offset of the last boundary in s other than its start, or a number
	// below 1 when there is none. The parts of a string between boundaries map independently.
	boundary func(s string) int
}

// upperMapping is the uppercase mapping without a language, which maps each character on its own.
var upperMapping = stringMapping{
	f: func(s string, start, end int, poll func()) string {
		return xstrings.ToUpperCase(s[start:end], poll)
	},
	boundary: runeBoundary,
}

// lowerMapping is the lowercase mapping without a language.
var lowerMapping = stringMapping{
	f:        xstrings.ToLowerCase,
	boundary: runeBoundary,
}

func firstASCIICaseChange(cx *engine.ExecutionContext, src string, toUpper bool) int {
	n := len(src)
	pos := 0
	for pos < n {
		if pos > 0 {
			cx.Poll()
		}
		end := min(pos+mapChunk, n)
		i := pos
		if toUpper {
			for ; i+8 <= end; i += 8 {
				s := src[i : i+8]
				w := uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
					uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56
				if shortstrings.ToUpperASCII(w) != w {
					return i
				}
			}
			for ; i < end; i++ {
				if c := src[i]; c >= 'a' && c <= 'z' {
					return i
				}
			}
		} else {
			for ; i+8 <= end; i += 8 {
				s := src[i : i+8]
				w := uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
					uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56
				if shortstrings.ToLowerASCII(w) != w {
					return i
				}
			}
			for ; i < end; i++ {
				if c := src[i]; c >= 'A' && c <= 'Z' {
					return i
				}
			}
		}
		pos = end
	}
	return -1
}

func mapASCIICaseBytes(dst []byte, src string, toUpper bool) {
	i := 0
	if toUpper {
		for ; i+8 <= len(src); i += 8 {
			s := src[i : i+8]
			w := uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
				uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56
			binary.LittleEndian.PutUint64(dst[i:], shortstrings.ToUpperASCII(w))
		}
		for ; i < len(src); i++ {
			c := src[i]
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			}
			dst[i] = c
		}
	} else {
		for ; i+8 <= len(src); i += 8 {
			s := src[i : i+8]
			w := uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
				uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56
			binary.LittleEndian.PutUint64(dst[i:], shortstrings.ToLowerASCII(w))
		}
		for ; i < len(src); i++ {
			c := src[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			dst[i] = c
		}
	}
}

func mapASCIICase(cx *engine.ExecutionContext, s storage.Value, toUpper bool) storage.Value {
	str := string(s.String())
	first := firstASCIICaseChange(cx, str, toUpper)
	if first < 0 {
		return s
	}
	if len(str) <= 256 {
		var buf [256]byte
		copy(buf[:first], str[:first])
		mapASCIICaseBytes(buf[first:len(str)], str[first:], toUpper)
		return cx.NewASCIIStringBytes(buf[:len(str)])
	}
	var b strings.Builder
	b.Grow(min(len(str), mapChunk))
	b.WriteString(str[:first])
	var chunk [1024]byte
	nextPoll := ((first / mapChunk) + 1) * mapChunk
	for pos := first; pos < len(str); {
		if pos >= nextPoll {
			cx.Poll()
			nextPoll += mapChunk
		}
		end := min(pos+len(chunk), len(str))
		mapASCIICaseBytes(chunk[:end-pos], str[pos:end], toUpper)
		b.Write(chunk[:end-pos])
		pos = end
	}
	return cx.NewASCIIBuilderString(&b)
}

var (
	nativeStringToUpperCase       = engine.RegisterNative(stringCaseNative("toUpperCase", true, upperMapping))
	nativeStringToLowerCase       = engine.RegisterNative(stringCaseNative("toLowerCase", false, lowerMapping))
	nativeStringToLocaleUpperCase = engine.RegisterNative(stringCaseNative("toLocaleUpperCase", true, upperMapping))
	nativeStringToLocaleLowerCase = engine.RegisterNative(stringCaseNative("toLocaleLowerCase", false, lowerMapping))
)

// stringCaseNative returns the method name of String.prototype, which maps an ASCII string with
// mapASCIICase and other strings with m.
//
//go:noinline
func stringCaseNative(name string, toUpper bool, m stringMapping) engine.NativeFunc {
	return func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		s := thisStringValue(cx, this, name)
		if mapped, ok := cx.MapASCII(s, toUpper); ok {
			return mapped
		}
		if s.IsASCII() {
			return mapASCIICase(cx, s, toUpper)
		}
		return cx.NewString(mapLimited(cx, s.String(), m))
	}
}

// normalizations are the mappings to the normalization forms.
var normalizations = [...]stringMapping{
	unorm.NFC:  normalization(unorm.NFC),
	unorm.NFD:  normalization(unorm.NFD),
	unorm.NFKC: normalization(unorm.NFKC),
	unorm.NFKD: normalization(unorm.NFKD),
}

// normalization returns the mapping to the normalization form.
func normalization(form unorm.Form) stringMapping {
	return stringMapping{
		fLimited: func(s string, start, end, limit int, poll func()) (string, bool) {
			return unorm.StringLimited(form, s[start:end], limit, poll)
		},
		boundary: lastBoundary(form),
	}
}

// lastBoundary returns a boundary function for the normalization form: the parts of a string
// between its boundaries normalize independently.
func lastBoundary(form unorm.Form) func(s string) int {
	return func(s string) int {
		return unorm.LastBoundary(form, s)
	}
}

// runeBoundary returns the offset of the start of the last character of s, which may be cut
// short.
func runeBoundary(s string) int {
	i := len(s) - 1
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}

// mapChunk is the number of bytes of a string that a mapping maps between two checks for an
// interruption.
const mapChunk = 1 << 16

// mapInChunksLimited maps s with m, checking for an interruption between parts and enforcing limit.
func mapInChunksLimited(cx *engine.ExecutionContext, s string, limit int, m stringMapping) (string, bool) {
	apply := func(start, end, rem int) (string, bool) {
		if m.fLimited != nil {
			return m.fLimited(s, start, end, rem, cx.Poll)
		}
		out := m.f(s, start, end, cx.Poll)
		if len(out) > rem {
			return "", false
		}
		return out, true
	}
	if len(s) == 0 {
		return "", true
	}
	if limit <= 0 {
		return "", false
	}
	if len(s) <= mapChunk {
		return apply(0, len(s), limit)
	}
	var b strings.Builder
	b.Grow(min(len(s), limit, mapChunk))
	var start int
	for len(s)-start > mapChunk {
		rem := limit - b.Len()
		if rem <= 0 {
			return "", false
		}
		n := nextBoundary(s[start:], m.boundary)
		out, ok := apply(start, start+n, rem)
		if !ok || b.Len()+len(out) > limit {
			return "", false
		}
		b.WriteString(out)
		start += n
		cx.Poll()
	}
	if start < len(s) {
		rem := limit - b.Len()
		if rem <= 0 {
			return "", false
		}
		out, ok := apply(start, len(s), rem)
		if !ok || b.Len()+len(out) > limit {
			return "", false
		}
		b.WriteString(out)
	}
	return b.String(), true
}

// nextBoundary returns the offset of a boundary in s, which is longer than mapChunk, other than
// its start: one in the first mapChunk bytes, or else one at most about twice as far as the
// first one after them, or len(s).
func nextBoundary(s string, boundary func(s string) int) int {
	// A boundary function looks only near the end of the part that it is given.
	for n := mapChunk; n < len(s); n *= 2 {
		if i := boundary(s[:n]); i > 0 {
			return i
		}
	}
	return len(s)
}

// mapLimited is mapWellFormed, throwing a RangeError instead when the result would be longer than
// MaxStringLength.
func mapLimited(cx *engine.ExecutionContext, s wtf8.String, m stringMapping) wtf8.String {
	mapped, ok := wtf8.MapWellFormedLimitedPoll(s, storage.MaxStringLength, func(part string, remaining int) (string, bool) {
		return mapInChunksLimited(cx, part, remaining, m)
	}, cx.Poll)
	if !ok {
		cx.ThrowRangeError("invalid string length")
	}
	return mapped
}

// repeatChunk is the largest result repeatString builds without polling.
const repeatChunk = 1 << 20

// repeatString returns count copies of s, which does not join a surrogate pair with itself,
// checking for an interruption while it writes many bytes.
func repeatString(cx *engine.ExecutionContext, s wtf8.String, count int) wtf8.String {
	total := len(s) * count
	if total <= repeatChunk {
		return wtf8.String(strings.Repeat(string(s), count))
	}
	var b strings.Builder
	b.Grow(repeatChunk)
	for b.Len() < total {
		if b.Len() > 0 {
			cx.Poll()
		}
		if b.Len() == b.Cap() {
			// Double up to the exact result size so the discarded buffers
			// and a maximum-length result fit together in wasm memory.
			prefix := b.String()
			b.Reset()
			b.Grow(min(2*len(prefix), total))
			writeStringChunks(&b, prefix, cx.Poll)
			cx.Poll()
		}

		// Once a full copy is available, copy several repetitions at a time.
		// A chunk can start partway through a repetition.
		src := string(s)
		if b.Len() >= len(s) {
			src = b.String()
		}
		offset := b.Len() % len(s)
		n := min(len(src)-offset, total-b.Len(), b.Cap()-b.Len(), storage.PollInterval)
		b.WriteString(src[offset : offset+n])
	}
	return wtf8.String(b.String())
}
