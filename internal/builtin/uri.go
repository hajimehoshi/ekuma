// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin

import (
	"strings"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const (
	uriReserved  = ";/?:@&=+$,"
	uriUnescaped = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'()"

	// escapeUnescaped is the set of characters that escape leaves as they are.
	escapeUnescaped = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789@*_+-./"

	upperHex = "0123456789ABCDEF"
)

func byteSet(chars string) [256]bool {
	var set [256]bool
	//ekuma:bounded-loop package init helper over small ASCII constant strings (<= 80 bytes)
	for i := range len(chars) {
		set[chars[i]] = true
	}
	return set
}

var (
	uriEncodeSet    = byteSet(uriReserved + uriUnescaped + "#")
	uriComponentSet = byteSet(uriUnescaped)
	escapeSet       = byteSet(escapeUnescaped)
)

var (
	nativeGlobalDecodeURI          = engine.RegisterNative(globalDecodeURI)
	nativeGlobalDecodeURIComponent = engine.RegisterNative(globalDecodeURIComponent)
	nativeGlobalEncodeURI          = engine.RegisterNative(globalEncodeURI)
	nativeGlobalEncodeURIComponent = engine.RegisterNative(globalEncodeURIComponent)
	nativeGlobalEscape             = engine.RegisterNative(globalEscape)
	nativeGlobalUnescape           = engine.RegisterNative(globalUnescape)
)

// initURIFunctions defines the URI handling functions and the Annex B functions escape and
// unescape on the global object.
func initURIFunctions(cx *engine.ExecutionContext) {
	lazyGlobalMethod(cx, "decodeURI", 1, nativeGlobalDecodeURI)
	lazyGlobalMethod(cx, "decodeURIComponent", 1, nativeGlobalDecodeURIComponent)
	lazyGlobalMethod(cx, "encodeURI", 1, nativeGlobalEncodeURI)
	lazyGlobalMethod(cx, "encodeURIComponent", 1, nativeGlobalEncodeURIComponent)
	lazyGlobalMethod(cx, "escape", 1, nativeGlobalEscape)
	lazyGlobalMethod(cx, "unescape", 1, nativeGlobalUnescape)
}

func globalDecodeURI(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	s := cx.ToStringValue(arg(args, 0))
	if decoded, changed := uriDecode(cx, s.String(), uriReserved+"#"); changed {
		return decoded
	}
	return s
}

func globalDecodeURIComponent(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	s := cx.ToStringValue(arg(args, 0))
	if decoded, changed := uriDecode(cx, s.String(), ""); changed {
		return decoded
	}
	return s
}

func globalEncodeURI(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	s := cx.ToStringValue(arg(args, 0))
	if encoded, changed := uriEncode(cx, s.String(), &uriEncodeSet); changed {
		return encoded
	}
	return s
}

func globalEncodeURIComponent(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	s := cx.ToStringValue(arg(args, 0))
	if encoded, changed := uriEncode(cx, s.String(), &uriComponentSet); changed {
		return encoded
	}
	return s
}

func globalEscape(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	return escape(cx, cx.ToString(arg(args, 0)))
}

func globalUnescape(cx *engine.ExecutionContext, this value.Value, args []value.Value) value.Value {
	s := cx.ToStringValue(arg(args, 0))
	if unescaped, changed := unescape(cx, s.String()); changed {
		return unescaped
	}
	return s
}

func throwURIError(cx *engine.ExecutionContext, msg string) {
	cx.Throw(cx.NewError(engine.ErrorKindURI, msg))
}

// chargeBuilderGrowth accounts for a strings.Builder reallocation when need bytes exceed
// its remaining capacity.
func chargeBuilderGrowth(poller poll.Poller, b *strings.Builder, need int) {
	if need > b.Cap()-b.Len() {
		poll.BeforeAllocBytes(poller, int64(b.Cap())*2+int64(need))
	}
}

// chargeWTF8BuilderGrowth accounts for a wtf8.Builder reallocation when need bytes exceed
// its remaining capacity.
func chargeWTF8BuilderGrowth(poller poll.Poller, b *wtf8.Builder, need int) {
	if need > b.Cap()-b.Len() {
		poll.BeforeAllocBytes(poller, int64(b.Cap())*2+int64(need))
	}
}

// uriEncode implements Encode. The ASCII characters in extraUnescaped are not escaped.
func uriEncode(cx *engine.ExecutionContext, s wtf8.String, extraUnescaped *[256]bool) (value.Value, bool) {
	var i int
	var polled bool
	for {
		end := min(len(s), i+uriRun)
		i += unescapedLen(s[i:end], extraUnescaped)
		if i < end || i == len(s) {
			break
		}
		cx.Poll()
		polled = true
	}
	if i == len(s) {
		if !polled && len(s) >= poll.WorkThreshold {
			poll.Work(cx, len(s))
		}
		return value.Undefined, false
	}
	growCap := min(len(s), uriRun)
	if !polled && growCap >= poll.WorkThreshold {
		poll.BeforeAllocBytes(cx, int64(growCap))
	}
	var b strings.Builder
	b.Grow(growCap)
	for off := 0; off < i; {
		end := min(i, off+uriRun)
		chunk := string(s[off:end])
		chargeBuilderGrowth(cx, &b, len(chunk))
		b.WriteString(chunk)
		off = end
		if off < i {
			cx.Poll()
		}
	}
	for i < len(s) {
		n := wtf8.ChunkEnd(s, i+uriRun)
		uriEncodeRun(cx, &b, s[i:n], extraUnescaped)
		checkStringLength(cx, b.Len())
		i = n
		cx.Poll()
	}
	return cx.NewASCIIBuilderString(&b), true
}

// uriRun is the number of bytes of a string that the URI functions convert between two checks
// for an interruption.
const uriRun = 1 << 16

// unescapedLen returns the length of the longest prefix of s of the ASCII characters in
// extraUnescaped.
func unescapedLen(s wtf8.String, extraUnescaped *[256]bool) int {
	var i int
	//ekuma:bounded-loop caller uriEncode chunks len(s) <= uriRun and calls cx.Poll() between chunks
	for i < len(s) && extraUnescaped[s[i]] {
		i++
	}
	return i
}

// uriEncodeRun writes s to b as uriEncode encodes it.
func uriEncodeRun(cx *engine.ExecutionContext, b *strings.Builder, s wtf8.String, extraUnescaped *[256]bool) {
	var buf [utf8.UTFMax]byte
	//ekuma:bounded-loop caller uriEncode chunks len(s) <= uriRun with polling; inner loop bounded by utf8.UTFMax (4)
	for i := 0; i < len(s); {
		if c := s[i]; extraUnescaped[c] {
			chargeBuilderGrowth(cx, b, 1)
			b.WriteByte(c)
			i++
			continue
		}
		r, size := wtf8.DecodeRune(s[i:])
		i += size
		if wtf8.IsHighSurrogate(r) || wtf8.IsLowSurrogate(r) {
			throwURIError(cx, "URI malformed")
		}
		n := utf8.EncodeRune(buf[:], r)
		chargeBuilderGrowth(cx, b, 3*n)
		//ekuma:bounded-loop caller uriEncode chunks len(s) <= uriRun with polling; inner loop bounded by utf8.UTFMax (4)
		for _, o := range buf[:n] {
			b.WriteByte('%')
			b.WriteByte(upperHex[o>>4])
			b.WriteByte(upperHex[o&0xF])
		}
	}
}

// hexByte returns the byte that the two hexadecimal digits at s[i:i+2] denote.
func hexByte(s wtf8.String, i int) (byte, bool) {
	if i+2 > len(s) {
		return 0, false
	}
	hi, ok1 := hexDigit(s[i])
	lo, ok2 := hexDigit(s[i+1])
	return hi<<4 | lo, ok1 && ok2
}

func hexDigit(c byte) (byte, bool) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', true
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, true
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// uriDecode implements Decode. Escapes of the ASCII characters in preserveEscapeSet are kept.
func uriDecode(cx *engine.ExecutionContext, s wtf8.String, preserveEscapeSet string) (value.Value, bool) {
	if wtf8.IndexByte(cx, s, '%') < 0 {
		return value.Undefined, false
	}
	growCap := min(len(s), uriRun)
	if growCap >= poll.WorkThreshold {
		poll.BeforeAllocBytes(cx, int64(growCap))
	}
	b := wtf8.LimitedBuilder{Limit: limits.MaxStringLength}
	b.Grow(growCap)
	for i := 0; i < len(s); {
		chargeWTF8BuilderGrowth(cx, &b.Builder, min(len(s)-i, uriRun+2*utf8.UTFMax))
		i = uriDecodeRun(cx, &b.Builder, s, i, i+uriRun, preserveEscapeSet)
		cx.Poll()
	}
	return cx.NewBuilderString(&b.Builder), true
}

// uriDecodeRun writes s to b from the index i on as uriDecode decodes it, up to about the index
// stop, and returns the index after the part it decoded.
func uriDecodeRun(cx *engine.ExecutionContext, b *wtf8.Builder, s wtf8.String, i, stop int, preserveEscapeSet string) int {
	var octets [utf8.UTFMax]byte
	limit := wtf8.ChunkEnd(s, stop)
	//ekuma:bounded-loop caller uriDecode chunks stop - i <= uriRun with polling; inner loop bounded by utf8.UTFMax (4)
	for i < limit {
		//ekuma:bounded-stdlib chunked to uriRun (64 KiB) by uriDecode
		j := strings.IndexByte(string(s[i:limit]), '%')
		if j < 0 {
			b.WriteString(s[i:limit])
			return limit
		}
		b.WriteString(s[i : i+j])
		i += j
		o, ok := hexByte(s, i+1)
		if !ok {
			throwURIError(cx, "URI malformed")
		}
		if o < 0x80 {
			//ekuma:bounded-stdlib chunked to uriRun (64 KiB) by uriDecode
			if strings.IndexByte(preserveEscapeSet, o) >= 0 {
				b.WriteString(s[i : i+3])
			} else {
				_ = b.WriteByte(o)
			}
			i += 3
			continue
		}
		var n int
		switch {
		case o&0xE0 == 0xC0:
			n = 2
		case o&0xF0 == 0xE0:
			n = 3
		case o&0xF8 == 0xF0:
			n = 4
		default:
			throwURIError(cx, "URI malformed")
		}
		octets[0] = o
		i += 3
		//ekuma:bounded-loop caller uriDecode chunks stop - i <= uriRun with polling; inner loop bounded by utf8.UTFMax (4)
		for k := 1; k < n; k++ {
			if i >= len(s) || s[i] != '%' {
				throwURIError(cx, "URI malformed")
			}
			o, ok := hexByte(s, i+1)
			if !ok || o&0xC0 != 0x80 {
				throwURIError(cx, "URI malformed")
			}
			octets[k] = o
			i += 3
		}
		r, size := utf8.DecodeRune(octets[:n])
		if r == utf8.RuneError && size <= 1 {
			throwURIError(cx, "URI malformed")
		}
		b.WriteRune(r)
	}
	return i
}

// escape implements the Annex B function escape.
func escape(cx *engine.ExecutionContext, s wtf8.String) value.Value {
	growCap := min(len(s), escapeRun)
	if growCap >= poll.WorkThreshold {
		poll.BeforeAllocBytes(cx, int64(growCap))
	}
	var b strings.Builder
	b.Grow(growCap)
	var units []uint16
	for len(s) > 0 {
		n := wtf8.ChunkEnd(s, escapeRun)
		units = wtf8.AppendUTF16(units[:0], s[:n])
		escapeUnits(cx, &b, units)
		checkStringLength(cx, b.Len())
		s = s[n:]
		cx.Poll()
	}
	return cx.NewASCIIBuilderString(&b)
}

// escapeRun is the number of bytes of a string that escape converts between two checks for an
// interruption.
const escapeRun = 1 << 16

// escapeUnits writes the escapes of the code units us to b.
func escapeUnits(cx *engine.ExecutionContext, b *strings.Builder, us []uint16) {
	//ekuma:bounded-loop caller escape chunks len(us) <= escapeRun and calls cx.Poll() between chunks
	for _, u := range us {
		switch {
		case u < 0x80 && escapeSet[u]:
			chargeBuilderGrowth(cx, b, 1)
			b.WriteByte(byte(u))
		case u < 0x100:
			chargeBuilderGrowth(cx, b, 3)
			b.WriteByte('%')
			b.WriteByte(upperHex[u>>4])
			b.WriteByte(upperHex[u&0xF])
		default:
			chargeBuilderGrowth(cx, b, 6)
			b.WriteString("%u")
			b.WriteByte(upperHex[u>>12])
			b.WriteByte(upperHex[u>>8&0xF])
			b.WriteByte(upperHex[u>>4&0xF])
			b.WriteByte(upperHex[u&0xF])
		}
	}
}

// unescape implements the Annex B function unescape.
func unescape(cx *engine.ExecutionContext, s wtf8.String) (value.Value, bool) {
	if wtf8.IndexByte(cx, s, '%') < 0 {
		return value.Undefined, false
	}
	growCap := min(len(s), uriRun)
	if growCap >= poll.WorkThreshold {
		poll.BeforeAllocBytes(cx, int64(growCap))
	}
	b := wtf8.LimitedBuilder{Limit: limits.MaxStringLength}
	b.Grow(growCap)
	for i := 0; i < len(s); {
		chargeWTF8BuilderGrowth(cx, &b.Builder, min(len(s)-i, uriRun+2*utf8.UTFMax))
		i = unescapeRun(&b.Builder, s, i, i+uriRun)
		cx.Poll()
	}
	return cx.NewBuilderString(&b.Builder), true
}

// unescapeRun writes s to b from the index i on as unescape converts it, up to about the index
// stop, and returns the index after the part it converted.
func unescapeRun(b *wtf8.Builder, s wtf8.String, i, stop int) int {
	limit := wtf8.ChunkEnd(s, stop)
	//ekuma:bounded-loop caller unescape chunks stop - i <= uriRun with polling; inner loop bounded by utf8.UTFMax (4)
	for i < limit {
		//ekuma:bounded-stdlib chunked to uriRun (64 KiB) by unescape
		j := strings.IndexByte(string(s[i:limit]), '%')
		if j < 0 {
			b.WriteString(s[i:limit])
			return limit
		}
		b.WriteString(s[i : i+j])
		i += j
		if i+1 < len(s) && s[i+1] == 'u' {
			hi, ok1 := hexByte(s, i+2)
			lo, ok2 := hexByte(s, i+4)
			if ok1 && ok2 {
				b.WriteUnit(uint16(hi)<<8 | uint16(lo))
				i += 6
				continue
			}
		}
		if o, ok := hexByte(s, i+1); ok {
			b.WriteUnit(uint16(o))
			i += 3
			continue
		}
		_ = b.WriteByte('%')
		i++
	}
	return i
}
