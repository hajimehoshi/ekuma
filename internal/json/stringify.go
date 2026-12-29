// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package json

import (
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	rtvalue "github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const maxPooledBuffer = 8 << 20

// arrayPollWeight advances a [poll.Pacer] so array loops poll every 1 << 10 elements.
const arrayPollWeight = poll.Interval / (1 << 10)

// Large outputs can be reused across realms without keeping them alive with an idle realm.
var outputBuffers sync.Pool

// writer is the state of one call of Stringify.
type writer struct {
	cx       *engine.ExecutionContext
	buf      []byte
	small    []byte
	largeBuf bool
	limit    int
	lastPoll int

	keyToJSON     rtvalue.PropKey
	keyRawJSON    rtvalue.PropKey
	hasKeyRawJSON bool

	replacer *rtvalue.Object

	// props is the property list of a replacer array, and hasProps says whether there is one.
	props    []rtvalue.PropKey
	hasProps bool

	gap wtf8.String

	// gapJoins says whether two copies of gap next to each other form a surrogate pair.
	gapJoins bool

	// indent caches a newline followed by indentDepth copies of gap.
	indent      []byte
	indentDepth int

	// stack holds the objects being serialized, to detect cycles.
	stack []*rtvalue.Object

	// stackSet mirrors stack once nesting exceeds stackSetThreshold, for O(1) cycle checks.
	stackSet       map[*rtvalue.Object]struct{}
	useStackSet    bool
	maxStackSetLen int

	// keys is scratch storage for the keys of the objects being serialized.
	// keysDirty is true while an external call may have written into keys's spare capacity
	// without updating w.keys's length yet.
	keys      []rtvalue.PropKey
	keysDirty bool

	// getCaches are the caches for reading the properties whose keys are in keys, by index in keys.
	// Objects of the same layout that are serialized one after another take the same indices.
	getCaches []engine.PropertyCache

	// toJSONCaches are the caches for looking up toJSON, by nesting depth.
	toJSONCaches []engine.PropertyCache
}

// cacheAt returns the cache i of caches, growing caches as needed.
func cacheAt(caches *[]engine.PropertyCache, i int) *engine.PropertyCache {
	//ekuma:bounded-loop index is bounded by nesting depth <= maxDepth or cacheIdx < maxRetainedScratch
	for len(*caches) <= i {
		*caches = append(*caches, engine.PropertyCache{})
	}
	return &(*caches)[i]
}

// Stringifier converts values to JSON text. The zero value is ready to use.
// A Stringifier keeps its output buffer and scratch storage between calls but no references to values.
type Stringifier struct {
	out  []byte
	busy bool

	// The scratch storage of the writer, kept without references between calls.
	stack                   []*rtvalue.Object
	stackSet                map[*rtvalue.Object]struct{}
	keys                    []rtvalue.PropKey
	getCaches, toJSONCaches []engine.PropertyCache
	indent                  []byte
}

// Stringify implements JSON.stringify.
func (s *Stringifier) Stringify(cx *engine.ExecutionContext, value, replacer, space rtvalue.Value) rtvalue.Value {
	return s.stringify(cx, value, replacer, space, limits.StringLength())
}

func (s *Stringifier) stringify(cx *engine.ExecutionContext, value, replacer, space rtvalue.Value, limit int) rtvalue.Value {
	savedDepth := cx.JSONDepth()
	defer cx.SetJSONDepth(savedDepth)
	if !cx.EnterJSON(limits.MaxJSONDepth + 1) {
		cx.ThrowRangeError("maximum call stack size exceeded")
	}
	w := &writer{
		limit:     limit,
		cx:        cx,
		keyToJSON: rtvalue.NamedKey(cx.Key(rtvalue.KeyToJSON)),
	}
	defer func() {
		if cap(w.buf) > maxRetainedBuffer && cap(w.buf) <= maxPooledBuffer {
			outputBuffers.Put(w.buf[:0])
		}
	}()
	// A call from a toJSON method or a replacer during another call uses storage of its own.
	if !s.busy {
		s.busy = true
		w.buf = s.out[:0:min(limit, cap(s.out))]
		w.stack = s.stack[:0]
		w.stackSet = s.stackSet
		w.keys = s.keys[:0]
		w.getCaches = s.getCaches[:0]
		w.toJSONCaches = s.toJSONCaches[:0]
		w.indent = s.indent[:0]
		defer func() {
			s.busy = false
			if !w.largeBuf && cap(w.buf) <= maxRetainedBuffer {
				s.out = w.buf[:0]
			} else {
				s.out = w.small
			}
			s.stack = releaseScratch(w.stack, maxRetainedPtrs)
			if s.stack == nil || w.maxStackSetLen > 256 || len(w.stackSet) > 256 {
				s.stackSet = nil
			} else {
				if len(w.stackSet) > 0 {
					//ekuma:bounded-bulk defer cleanup when cap(w.stack) <= maxRetainedScratch (1<<16)
					clear(w.stackSet)
				}
				s.stackSet = w.stackSet
			}
			if w.keysDirty {
				w.keys = w.keys[:cap(w.keys)]
			}
			s.keys = releaseScratch(w.keys, maxRetainedKeys)
			s.getCaches = releaseScratch(w.getCaches, maxRetainedCaches)
			s.toJSONCaches = releaseScratch(w.toJSONCaches, maxRetainedCaches)
			if cap(w.indent) <= maxRetainedBuffer {
				s.indent = w.indent[:0]
			} else {
				s.indent = nil
			}
		}()
	}

	if replacer.IsCallable() {
		w.replacer = replacer.Object()
	} else if cx.IsArray(replacer) {
		w.hasProps = true
		r := replacer.Object()
		n := cx.LengthOfArrayLike(r)
		limit := int64(rtvalue.MaxCollectionEntries())
		seen := map[rtvalue.PropKey]bool{}
		for i := range n {
			cx.PollStep()
			var v rtvalue.Value
			if e, ok := rtvalue.Element(r, i); ok {
				v = e
			} else {
				v = cx.Get(r, indexKey(cx, i))
			}
			var item rtvalue.PropKey
			switch {
			case v.IsString():
				item = cx.ToPropertyKey(v)
			case v.IsNumber():
				item = cx.ToPropertyKey(cx.ToStringValue(v))
			case v.IsObject():
				if _, ok := rtvalue.ThisStringValue(v); ok {
					item = cx.ToPropertyKey(cx.ToStringValue(v))
				} else if _, ok := rtvalue.ThisNumberValue(v); ok {
					item = cx.ToPropertyKey(cx.ToStringValue(v))
				} else {
					continue
				}
			default:
				continue
			}
			if !seen[item] {
				if len(w.props) == cap(w.props) || int64(len(w.props)) >= limit {
					w.props = engine.GrowList(cx, w.props, limit)
				}
				poll.BeforeAllocFor[struct {
					key rtvalue.PropKey
					val bool
				}](cx, 1)
				seen[item] = true
				w.props = append(w.props, item)
			}
		}
		w.syncLimit()
	}

	if space.IsObject() {
		if _, ok := rtvalue.ThisNumberValue(space); ok {
			space = rtvalue.Number(cx.ToNumber(space))
		} else if _, ok := rtvalue.ThisStringValue(space); ok {
			space = cx.ToStringValue(space)
		}
		w.syncLimit()
	}
	if space.IsNumber() {
		n := min(10, numconv.ToIntegerOrInfinity(space.Number()))
		if n >= 1 {
			//ekuma:bounded-stdlib strings.Repeat bounded to maxGap (10 spaces)
			w.gap = wtf8.FromASCII(strings.Repeat(" ", int(n)))
		}
	} else if space.IsString() {
		w.gap = space.Substring(cx, 0, min(10, space.StringLength()))
		w.gapJoins = wtf8.JoinsPair(w.gap, w.gap)
	}

	var holder *rtvalue.Object
	emptyKey := rtvalue.NamedKey(cx.Intern(""))
	if w.replacer != nil {
		holder = cx.NewOrdinaryObject()
		cx.CreateDataPropertyOrThrow(holder, emptyKey, value)
	}
	if !w.serialize(holder, emptyKey, value) {
		return rtvalue.Undefined
	}
	if len(w.buf) >= rtvalue.PollChunk {
		cx.Poll()
	} else if len(w.buf) >= poll.WorkThreshold {
		poll.Work(cx, len(w.buf))
	}
	w.syncLimit()
	if len(w.buf) > limits.StringLength() {
		cx.ThrowRangeError("invalid string length")
	}
	return cx.NewStringBytes(w.buf)
}

// syncLimit tightens w.limit to the active string length limit, clamping w.buf's capacity
// so fast paths assuming cap(w.buf) <= w.limit remain valid, and throws RangeError if
// len(w.buf) already exceeds the active limit.
func (w *writer) syncLimit() {
	limit := min(w.limit, limits.StringLength())
	if limit == w.limit {
		return
	}
	if len(w.buf) > limit {
		w.cx.ThrowRangeError("invalid string length")
	}
	w.limit = limit
	if cap(w.buf) > limit {
		w.buf = w.buf[:len(w.buf):limit]
	}
}

// Buffer capacity never exceeds the limit, so only growth needs a length check.
func (w *writer) reserve(n int) {
	if n > cap(w.buf)-len(w.buf) {
		w.grow(n)
	}
}

func (w *writer) grow(n int) {
	if n > w.limit-len(w.buf) {
		w.cx.ThrowRangeError("invalid string length")
	}
	size := min(w.limit, max(len(w.buf)+n, cap(w.buf)+cap(w.buf)/2+64))
	var dst []byte
	if size > maxRetainedBuffer && cap(w.buf) <= maxRetainedBuffer {
		w.small = w.buf[:0]
		w.largeBuf = true
		if size <= maxPooledBuffer {
			if buf, ok := outputBuffers.Get().([]byte); ok && cap(buf) >= size {
				dst = buf[:len(w.buf):min(cap(buf), w.limit)]
			}
		}
	}
	if dst == nil {
		dst = poll.MakeSliceCap[byte](w.cx, len(w.buf), size)
	}
	engine.Copy(w.cx, dst, w.buf)
	w.buf = dst
}

func (w *writer) token(s string) {
	if len(s) > cap(w.buf)-len(w.buf) {
		w.grow(len(s))
	}
	w.buf = append(w.buf, s...)
}

func (w *writer) pollOutput() {
	if len(w.buf)-w.lastPoll >= rtvalue.PollChunk {
		w.poll()
	}
}

func (w *writer) poll() {
	w.cx.Poll()
	w.lastPoll = len(w.buf)
}

const quoteChunk = rtvalue.PollChunk / 8

// appendQuote is [appendQuote] to the output.
func (w *writer) appendQuote(s wtf8.String) {
	if len(s) <= quoteChunk {
		need := len(s)*6 + 2
		if need <= cap(w.buf)-len(w.buf) {
			w.buf = appendQuote(w.buf, s)
			w.pollOutput()
			return
		}
		if need <= w.limit-len(w.buf) {
			w.grow(need)
			w.buf = appendQuote(w.buf, s)
			w.pollOutput()
			return
		}
	}
	if len(s)+2 > cap(w.buf)-len(w.buf) {
		w.grow(len(s) + 2)
	}
	w.token("\"")
	var scratch []byte
	for len(s) > 0 {
		n := wtf8.ChunkEnd(s, quoteChunk)
		if n*6 <= cap(w.buf)-len(w.buf) {
			w.buf = appendEscaped(w.buf, s[:n])
		} else {
			scratch = appendEscaped(scratch[:0], s[:n])
			w.reserve(len(scratch))
			w.buf = append(w.buf, scratch...)
		}
		s = s[n:]
		w.pollOutput()
	}
	w.token("\"")
}

// appendNumber appends the JSON text of a number to w.buf.
func (w *writer) appendNumber(n float64) {
	if n-n != 0 { // NaN or ±Inf
		w.token("null")
		return
	}
	if cap(w.buf)-len(w.buf) < 32 && (cap(w.buf) >= poll.Interval || w.limit != limits.MaxStringLength) {
		var buf [32]byte
		w.token(string(numconv.AppendNumber(buf[:0], n)))
		return
	}
	w.buf = numconv.AppendNumber(w.buf, n)
}

// appendString appends a JSON-quoted string value to w.buf.
func (w *writer) appendString(value rtvalue.Value) {
	var buf [shortstrings.MaxBytes]byte
	var s wtf8.String
	if value.StringByteLength() <= shortstrings.MaxBytes {
		//ekuma:bounded-wtf8 canonical WTF-8 bytes from Value.AppendStringBytes
		s = wtf8.String(value.AppendStringBytes(buf[:0]))
	} else {
		s = value.String()
	}
	w.appendQuote(s)
}

// serialize implements SerializeJSONProperty for the value of the property key of holder,
// which is value. It reports false, having written nothing, when the result is undefined.
func (w *writer) serialize(holder *rtvalue.Object, key rtvalue.PropKey, value rtvalue.Value) bool {
	resolved, raw, isRaw, ok := w.resolveValue(holder, key, value)
	if !ok {
		return false
	}
	w.writeResolved(resolved, raw, isRaw)
	return true
}

// resolveValue resolves a property value per SerializeJSONProperty before any output bytes are
// written: it runs toJSON, replacer, rawJSON extraction, wrapper unboxing, and the BigInt check.
// It reports ok=false when the property is omitted (undefined, Symbol, or callable).
func (w *writer) resolveValue(holder *rtvalue.Object, key rtvalue.PropKey, value rtvalue.Value) (resolved rtvalue.Value, raw wtf8.String, isRaw bool, ok bool) {
	cx := w.cx
	if value.IsObject() || value.IsBigInt() {
		cx.PollStep()
		if f := cx.GetVCached(value, w.keyToJSON, cacheAt(&w.toJSONCaches, len(w.stack))); f.IsCallable() {
			value = cx.Call(f.Object(), value, cx.KeyValue(key))
		}
		w.syncLimit()
	}
	if w.replacer != nil {
		value = cx.Call(w.replacer, rtvalue.ObjectValue(holder), cx.KeyValue(key), value)
		w.syncLimit()
	}
	if value.IsObject() {
		o := value.Object()
		switch {
		case o.IsRawJSON():
			if !w.hasKeyRawJSON {
				w.keyRawJSON = rtvalue.NamedKey(cx.Intern("rawJSON"))
				w.hasKeyRawJSON = true
			}
			raw := cx.ToString(cx.Get(o, w.keyRawJSON))
			w.syncLimit()
			return rtvalue.Value{}, raw, true, true
		case isClass(rtvalue.ThisNumberValue(value)):
			value = rtvalue.Number(cx.ToNumber(value))
			w.syncLimit()
		case isClass(rtvalue.ThisStringValue(value)):
			value = cx.ToStringValue(value)
			w.syncLimit()
		case isClass(rtvalue.ThisBooleanValue(value)):
			b, _ := rtvalue.ThisBooleanValue(value)
			value = rtvalue.Bool(b)
		case isClass(rtvalue.ThisBigIntValue(value)):
			value, _ = rtvalue.ThisBigIntValue(value)
		}
	}
	switch {
	case value.IsNull(), value.IsBool(), value.IsString(), value.IsNumber():
		return value, "", false, true
	case value.IsBigInt():
		cx.ThrowTypeError("do not know how to serialize a BigInt")
		return rtvalue.Value{}, "", false, false
	case value.IsObject() && !value.IsCallable():
		return value, "", false, true
	default:
		return rtvalue.Value{}, "", false, false
	}
}

// writeResolved appends a value returned by [writer.resolveValue] to w.buf.
func (w *writer) writeResolved(value rtvalue.Value, raw wtf8.String, isRaw bool) {
	if isRaw {
		w.reserve(len(raw))
		for len(raw) > rtvalue.PollChunk {
			//ekuma:bounded-alloc reserves the full raw JSON length and copies at most PollChunk bytes per step
			w.buf = append(w.buf, raw[:rtvalue.PollChunk]...)
			raw = raw[rtvalue.PollChunk:]
			w.pollOutput()
		}
		//ekuma:bounded-alloc reserves the full raw JSON length and copies at most PollChunk bytes per step
		w.buf = append(w.buf, raw...)
		w.pollOutput()
		return
	}
	switch {
	case value.IsNull():
		w.token("null")
	case value.IsBool():
		if rtvalue.ToBoolean(value) {
			w.token("true")
		} else {
			w.token("false")
		}
	case value.IsString():
		w.appendString(value)
	case value.IsNumber():
		w.appendNumber(value.Number())
	default:
		o := value.Object()
		w.enter(o)
		if w.cx.IsArray(value) {
			w.serializeArray(o)
		} else {
			w.serializeObject(o)
		}
		w.leave()
	}
}

func isClass[T any](_ T, ok bool) bool {
	return ok
}

// stackSetThreshold is the nesting depth above which writer maintains stackSet for O(1) cycle checks.
const stackSetThreshold = 128

// enter pushes o on the stack of objects being serialized, and throws for a cycle or too deep a nesting.
func (w *writer) enter(o *rtvalue.Object) {
	cx := w.cx
	if w.useStackSet {
		if _, ok := w.stackSet[o]; ok {
			cx.ThrowTypeError("converting circular structure to JSON")
		}
	} else {
		//ekuma:bounded-loop linear cycle scan and stackSet migration only run while !useStackSet with len(w.stack) <= stackSetThreshold+1 (129)
		for _, s := range w.stack {
			if s == o {
				cx.ThrowTypeError("converting circular structure to JSON")
			}
		}
	}
	if !cx.EnterJSON(limits.MaxJSONDepth + 1) {
		cx.ThrowRangeError("maximum call stack size exceeded")
	}
	w.stack = append(w.stack, o)
	if w.useStackSet {
		w.stackSet[o] = struct{}{}
		if n := len(w.stackSet); n > w.maxStackSetLen {
			w.maxStackSetLen = n
		}
	} else if len(w.stack) > stackSetThreshold {
		if w.stackSet == nil {
			w.stackSet = poll.MakeMap[*rtvalue.Object, struct{}](cx, len(w.stack)*2)
		}
		//ekuma:bounded-loop linear cycle scan and stackSet migration only run while !useStackSet with len(w.stack) <= stackSetThreshold+1 (129)
		for _, s := range w.stack {
			w.stackSet[s] = struct{}{}
		}
		if n := len(w.stackSet); n > w.maxStackSetLen {
			w.maxStackSetLen = n
		}
		w.useStackSet = true
	}
}

// leave pops the top object from the stack of objects being serialized.
func (w *writer) leave() {
	last := len(w.stack) - 1
	if w.useStackSet {
		delete(w.stackSet, w.stack[last])
	}
	w.stack[last] = nil
	w.stack = w.stack[:last]
	w.cx.LeaveJSON()
}

// newlineLen returns the byte length of a newline indented for nesting depth n.
func (w *writer) newlineLen(n int) int {
	need := 1 + n*len(w.gap)
	if w.gapJoins && n > 1 {
		need -= 2 * (n - 1)
	}
	return need
}

// newline starts a new line indented for the nesting depth n, when there is a gap.
func (w *writer) newline(n int) {
	need := w.newlineLen(n)
	w.reserve(need)
	if len(w.indent) == 0 {
		w.indent = append(w.indent, '\n')
	}
	for w.indentDepth < n {
		if w.gapJoins && w.indentDepth > 0 {
			w.indent = wtf8.AppendJoinedPair(poll.Bounded, w.indent, w.gap)
		} else {
			//ekuma:bounded-alloc at most 30 bytes per gap times MaxJSONDepth plus one newline, with output reserved
			w.indent = append(w.indent, w.gap...)
		}
		w.indentDepth++
	}
	if w.gapJoins && n > 0 && n < w.indentDepth {
		// The cached high surrogate at this depth joined the next copy's low surrogate.
		//ekuma:bounded-alloc at most 30 bytes per gap times MaxJSONDepth plus one newline, with output reserved
		w.buf = append(w.buf, w.indent[:need-3]...)
		//ekuma:bounded-alloc at most 30 bytes per gap times MaxJSONDepth plus one newline, with output reserved
		w.buf = append(w.buf, w.gap[len(w.gap)-3:]...)
	} else {
		//ekuma:bounded-alloc at most 30 bytes per gap times MaxJSONDepth plus one newline, with output reserved
		w.buf = append(w.buf, w.indent[:need]...)
	}
	w.pollOutput()
}

// serializeObject implements SerializeJSONObject. o is on the stack.
func (w *writer) serializeObject(o *rtvalue.Object) {
	cx := w.cx
	depth := len(w.stack)
	base := len(w.keys)
	var count int
	if w.hasProps {
		count = len(w.props)
	} else {
		w.keysDirty = true
		w.keys = cx.EnumerableOwnKeys(o, w.keys)
		w.keysDirty = false
		count = len(w.keys) - base
		w.syncLimit()
	}
	w.token("{")
	empty := true
	for j := range count {
		cx.PollStep()
		var k rtvalue.PropKey
		var cacheIdx int
		if w.hasProps {
			k = w.props[j]
			cacheIdx = j
		} else {
			cacheIdx = base + j
			k = w.keys[cacheIdx]
		}
		var v rtvalue.Value
		if cacheIdx < maxRetainedCaches {
			v = cx.GetVCached(rtvalue.ObjectValue(o), k, cacheAt(&w.getCaches, cacheIdx))
		} else {
			v = cx.Get(o, k)
		}
		w.syncLimit()
		if w.replacer == nil && !v.IsObject() && !v.IsBigInt() {
			if v.IsUndefined() || v.IsSymbol() {
				continue
			}
			w.appendObjectKey(k, depth, empty)
			switch {
			case v.IsNull():
				w.token("null")
			case v.IsBool():
				if rtvalue.ToBoolean(v) {
					w.token("true")
				} else {
					w.token("false")
				}
			case v.IsString():
				w.appendString(v)
			case v.IsNumber():
				w.appendNumber(v.Number())
			}
			empty = false
			continue
		}
		resolved, raw, isRaw, ok := w.resolveValue(o, k, v)
		if !ok {
			continue
		}
		w.appendObjectKey(k, depth, empty)
		w.writeResolved(resolved, raw, isRaw)
		empty = false
	}
	if !w.hasProps {
		engine.Clear(w.cx, w.keys[base:base+count])
		w.keys = w.keys[:base]
	}
	if !empty && w.gap != "" {
		w.newline(depth - 1)
	}
	w.token("}")
}

// appendObjectKey appends the separator, indentation, quoted key, and colon for an object member.
func (w *writer) appendObjectKey(k rtvalue.PropKey, depth int, first bool) {
	if !first {
		w.token(",")
	}
	if w.gap != "" {
		w.newline(depth)
	}
	w.appendQuote(w.cx.KeyString(k))
	w.token(":")
	if w.gap != "" {
		w.token(" ")
	}
}

// appendPrimitives writes the dense prefix that needs no property lookup or
// JavaScript call. A large output continues through the bounded writer.
func (w *writer) appendPrimitives(o *rtvalue.Object, n int64) int64 {
	buf := w.buf
	cx := w.cx
	var pacer poll.Pacer
	var i int64
	for ; i < n && cap(buf) < limits.MaxStringLength/2; i++ {
		e, ok := rtvalue.Element(o, i)
		if !ok || e.IsObject() || e.IsBigInt() {
			break
		}
		// Leave room for the comma and any single primitive token.
		if cap(buf)-len(buf) < 32 && cap(buf) >= poll.Interval {
			w.buf = buf
			w.grow(32)
			buf = w.buf
		}
		poll.Steps(&pacer, cx, arrayPollWeight)
		if i > 0 {
			buf = append(buf, ',')
		}
		switch {
		case e.IsNumber():
			v := e.Number()
			if v-v != 0 {
				buf = append(buf, "null"...)
			} else {
				buf = numconv.AppendNumber(buf, v)
			}
		case e.IsString():
			switch size := e.StringByteLength(); {
			case size <= shortstrings.MaxBytes:
				// Packed strings can be copied directly when all bytes are plain.
				start := len(buf)
				buf = append(buf, '"')
				buf = e.AppendStringBytes(buf)
				plainText := true
				//ekuma:bounded-loop inner byte scan only runs on packed strings of length <= shortstrings.MaxBytes (15)
				for _, c := range buf[start+1:] {
					if !plain[c] {
						plainText = false
						break
					}
				}
				if plainText {
					buf = append(buf, '"')
					continue
				}
				buf = buf[:start]
			case size <= quoteChunk && (cap(buf) < poll.Interval || size*6+2 <= cap(buf)-len(buf)):
				buf = appendQuote(buf, e.String())
				if len(buf)-w.lastPoll >= rtvalue.PollChunk {
					w.cx.Poll()
					w.lastPoll = len(buf)
				}
				continue
			}
			w.buf = buf
			w.appendString(e)
			buf = w.buf
		case e.IsBool():
			if rtvalue.ToBoolean(e) {
				buf = append(buf, "true"...)
			} else {
				buf = append(buf, "false"...)
			}
		default:
			buf = append(buf, "null"...)
		}
	}
	w.buf = buf
	poll.Flush(&pacer, cx)
	return i
}

// serializeArray implements SerializeJSONArray. o is on the stack.
func (w *writer) serializeArray(o *rtvalue.Object) {
	cx := w.cx
	depth := len(w.stack)
	n := cx.LengthOfArrayLike(o)
	w.syncLimit()
	if n > 0 {
		// Every array element emits at least 1 byte, plus "[", n-1 commas, and "]".
		avail := int64(w.limit - len(w.buf))
		if w.gap == "" {
			if avail < 3 || n > (avail-1)/2 {
				cx.ThrowRangeError("invalid string length")
			}
		} else {
			elemIndent := int64(w.newlineLen(depth))
			closeIndent := int64(w.newlineLen(depth - 1))
			fixed := 1 + closeIndent
			perElem := 2 + elemIndent
			if avail < fixed+perElem || n > (avail-fixed)/perElem {
				cx.ThrowRangeError("invalid string length")
			}
		}
	}
	w.token("[")
	var start int64
	// Allow 32 bytes per number including its comma and room for slice growth.
	if w.replacer == nil && w.gap == "" && w.limit == limits.MaxStringLength &&
		cap(w.buf) < limits.MaxStringLength/2 && n < limits.MaxStringLength/128 {
		switch buf, res := cx.Quiet().AppendPackedJSONNumbers(w.buf, o, n); res {
		case rtvalue.FastOverflow:
			w.buf = buf
			cx.ThrowRangeError("invalid string length")
		case rtvalue.FastOK:
			w.buf = buf
			w.token("]")
			return
		}
		start = w.appendPrimitives(o, n)
	}
	var pacer poll.Pacer
	for i := start; i < n; i++ {
		poll.Steps(&pacer, cx, arrayPollWeight)
		if i > 0 {
			w.token(",")
		}
		if w.gap != "" {
			w.newline(depth)
		}
		if e, ok := rtvalue.Element(o, i); ok {
			// Without a replacer, primitives other than BigInt cannot have toJSON looked up
			// and never observe the property key.
			if w.replacer == nil {
				switch {
				case e.IsNumber():
					w.appendNumber(e.Number())
					continue
				case e.IsString():
					w.appendString(e)
					continue
				case e.IsBool():
					if rtvalue.ToBoolean(e) {
						w.token("true")
					} else {
						w.token("false")
					}
					continue
				case !e.IsObject() && !e.IsBigInt():
					w.token("null")
					continue
				}
			}
			if !w.serialize(o, indexKey(cx, i), e) {
				w.token("null")
			}
			continue
		}
		cx.PollStep()
		k := indexKey(cx, i)
		v := cx.Get(o, k)
		w.syncLimit()
		if !w.serialize(o, k, v) {
			w.token("null")
		}
	}
	// Flush only on normal return so a canceled context cannot replace an unwinding panic.
	poll.Flush(&pacer, cx)
	if n > 0 && w.gap != "" {
		w.newline(depth - 1)
	}
	w.token("]")
}
