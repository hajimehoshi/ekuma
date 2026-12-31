// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package json

import (
	"slices"
	"strconv"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// maxRetainedBuffer is the largest capacity, in bytes, of a buffer that a [Parser] or [Stringifier] keeps between calls.
const maxRetainedBuffer = 1 << 18

// record is a JSON Parse record: what a part of the text produced, for [Revive].
type record struct {
	value value.Value

	// source is the text of a primitive value.
	source wtf8.String

	// elems are the records of the elements of an array.
	elems []*record

	// keys and entries are the deduplicated records of the properties of a small object.
	keys    []value.PropKey
	entries []*record

	// index maps each unique key to its last record for objects with many member tokens.
	index map[value.PropKey]*record
}

// element returns the record of the element i of an array, or nil when there is none.
func (r *record) element(i int64) *record {
	if i < int64(len(r.elems)) {
		return r.elems[i]
	}
	return nil
}

// entry returns the record of the property k of an object, or nil when there is none.
func (r *record) entry(k value.PropKey) *record {
	if r.index != nil {
		return r.index[k]
	}
	//ekuma:bounded-loop linear scan only runs when r.index is nil, which holds at most 16 keys
	for i, v := range r.keys {
		if v == k {
			return r.entries[i]
		}
	}
	return nil
}

// frame is an array or object whose members are being parsed.
type frame struct {
	array bool

	// base is the index in vals of the first member, and keyBase the index in keys of its key.
	base, keyBase int
}

// Parser parses JSON text into JavaScript values. The zero value is ready to use.
// A Parser keeps scratch storage between calls but no references to values.
type Parser struct {
	cx          *engine.ExecutionContext
	src         wtf8.String
	srcVal      value.Value
	pos         int
	lastPollPos int

	frames []frame
	vals   []value.Value
	keys   []value.PropKey

	// recs runs parallel to vals when the parse records are wanted.
	recs []*record

	buf wtf8.Buffer
}

// Parse parses the JSON text src into a value of cx. It throws a SyntaxError when src is not a JSON text.
func (p *Parser) Parse(cx *engine.ExecutionContext, src wtf8.String) value.Value {
	v, _ := p.parse(cx, src, cx.NewString(src), false)
	return v
}

// ParseValue parses the JSON string value src into a value of cx.
func (p *Parser) ParseValue(cx *engine.ExecutionContext, src value.Value) value.Value {
	v, _ := p.parse(cx, src.String(), src, false)
	return v
}

// ParseValueWithRecord is like [Parser.ParseValue], and also returns the parse record of the value.
func (p *Parser) ParseValueWithRecord(cx *engine.ExecutionContext, src value.Value) (value.Value, *record) {
	return p.parse(cx, src.String(), src, true)
}

func (p *Parser) parse(cx *engine.ExecutionContext, src wtf8.String, srcVal value.Value, withRecords bool) (value.Value, *record) {
	p.cx = cx
	p.src = src
	p.srcVal = srcVal
	p.pos = 0
	p.lastPollPos = 0
	defer p.release()
	v, rec := p.parseText(withRecords)
	if rem := p.pos - p.lastPollPos; rem >= poll.WorkThreshold {
		p.lastPollPos = p.pos
		poll.Work(cx, rem)
	}
	return v, rec
}

// release drops the references that the scratch storage holds, and the storage itself when it grew large.
func (p *Parser) release() {
	p.cx = nil
	p.src = ""
	p.srcVal = value.Value{}
	p.vals = releaseScratch(p.vals, maxRetainedValues)
	p.keys = releaseScratch(p.keys, maxRetainedKeys)
	if p.recs != nil {
		p.recs = releaseScratch(p.recs, maxRetainedPtrs)
	}
	if cap(p.frames) > maxRetainedFrames {
		p.frames = nil
	}
	p.frames = p.frames[:0]
	p.buf.Release(maxRetainedBuffer)
}

// Per-type scratch capacity limits derived from maxRetainedBuffer (256 KiB) so large element types
// such as engine.PropertyCache do not pin megabytes per Realm.
const (
	maxRetainedPtrs   = maxRetainedBuffer / 8
	maxRetainedValues = maxRetainedBuffer / 16
	maxRetainedKeys   = maxRetainedBuffer / 16
	maxRetainedFrames = maxRetainedBuffer / 24
	maxRetainedCaches = maxRetainedBuffer / 128
)

// releaseScratch clears the active elements of s and returns s[:0], or nil when cap(s)
// exceeds maxCap. Callers must clear any elements dropped by reslicing s before
// calling releaseScratch so that s[len(s):cap(s)] is already zero.
func releaseScratch[S ~[]E, E any](s S, maxCap int) S {
	if cap(s) > maxCap {
		return nil
	}
	//ekuma:bounded-bulk guarded by cap(s) <= maxRetainedScratch (1<<16 << PollChunk)
	clear(s)
	return s[:0]
}

func (p *Parser) fail() {
	cx := p.cx
	if rem := p.pos - p.lastPollPos; rem >= poll.WorkThreshold {
		p.lastPollPos = p.pos
		poll.Work(cx, rem)
	}
	if p.pos >= len(p.src) {
		cx.ThrowSyntaxError("unexpected end of JSON input")
	}
	pos := wtf8.Len(cx, p.src[:p.pos])
	c := p.src[p.pos]
	if c >= 0x20 && c < 0x7f {
		cx.ThrowSyntaxError("unexpected character '" + string(rune(c)) + "' in JSON at position " + strconv.Itoa(pos))
	}
	cx.ThrowSyntaxError("unexpected character in JSON at position " + strconv.Itoa(pos))
}

func (p *Parser) skipSpace() {
	s := p.src
	i := p.pos
	for {
		if i-p.lastPollPos >= scanStep {
			p.pos = i
			p.lastPollPos = i
			p.cx.Poll()
		}
		end := i + min(scanStep-(i-p.lastPollPos), len(s)-i)
		//ekuma:bounded-chunk scans at most scanStep bytes between cumulative polls, with remainder flushed on exit
		for i < end && isSpace(s[i]) {
			i++
		}
		if i < end || i == len(s) {
			p.pos = i
			return
		}
		p.pos = i
		p.lastPollPos = i
		p.cx.Poll()
	}
}

// parseString parses a string, whose opening quote is at the current position, and returns its
// contents and whether they are a sub-slice of the source text.
func (p *Parser) parseString() (wtf8.String, bool) {
	str, end, lastPoll, sliced, overflow, ok := scanString(p.cx, p.src, p.pos, p.lastPollPos, &p.buf, limits.StringLength())
	p.pos = end
	p.lastPollPos = lastPoll
	if !ok {
		p.fail()
	}
	if overflow {
		p.cx.ThrowRangeError("invalid string length")
	}
	return str, sliced
}

func (p *Parser) literal(word wtf8.String) {
	end, ok := scanLiteral(p.src, p.pos, word)
	p.pos = end
	if !ok {
		p.fail()
	}
}

// parseKey parses the key of an object member and the colon after it.
func (p *Parser) parseKey() {
	if p.pos >= len(p.src) || p.src[p.pos] != '"' {
		p.fail()
	}
	key, _ := p.parseString()
	p.keys = appendMember(p.cx, p.keys, p.cx.KeyOfString(key))
	p.skipSpace()
	if p.pos >= len(p.src) || p.src[p.pos] != ':' {
		p.fail()
	}
	p.pos++
}

// appendMember bounds both live members and scratch capacity, including after a limit change.
func appendMember[T any](cx *engine.ExecutionContext, s []T, v T) []T {
	limit := value.MaxValueSliceLen()
	if int64(len(s)) >= limit {
		cx.ThrowRangeError("invalid array length")
	}
	if len(s) == cap(s) && (len(s) >= poll.Interval || int64(cap(s))*2+8 > limit) {
		s = engine.GrowList(cx, s, limit)
	}
	return append(s, v)
}

func (p *Parser) parseText(withRecords bool) (value.Value, *record) {
	cx := p.cx
	src := p.src
	var pacer poll.Pacer
	defer pacer.Flush(cx)
	const parsePollWeight = poll.Interval / (1 << 10)
	var v value.Value
	var rec *record
	for {
		// A value starts here.
		p.skipSpace()
		if p.pos >= len(src) {
			p.fail()
		}
		start := p.pos
		switch c := src[p.pos]; c {
		case '{', '[':
			if len(p.frames) >= limits.MaxJSONDepth {
				cx.ThrowRangeError("maximum call stack size exceeded")
			}
			p.pos++
			p.skipSpace()
			array := c == '['
			if p.pos < len(src) && (array && src[p.pos] == ']' || !array && src[p.pos] == '}') {
				p.pos++
				if array {
					v = value.ObjectValue(cx.NewArray(nil))
				} else {
					v = value.ObjectValue(cx.NewOrdinaryObject())
				}
				if withRecords {
					poll.BeforeAllocFor[record](cx, 1)
					rec = &record{value: v}
				}
				break
			}
			p.frames = poll.Append(cx, p.frames, frame{
				array:   array,
				base:    len(p.vals),
				keyBase: len(p.keys),
			})
			pacer.Steps(cx, parsePollWeight)
			if !array {
				p.skipSpace()
				p.parseKey()
			}
			continue
		case '"':
			str, sliced := p.parseString()
			if sliced {
				v = cx.SliceString(p.srcVal, str)
			} else {
				v = cx.NewOwnedString(str)
			}
		case 't':
			p.literal("true")
			v = value.True
		case 'f':
			p.literal("false")
			v = value.False
		case 'n':
			p.literal("null")
			v = value.Null
		default:
			n, end, lastPoll, ok := scanNumber(cx, src, p.pos, p.lastPollPos)
			p.pos = end
			p.lastPollPos = lastPoll
			if !ok {
				p.fail()
			}
			v = value.Number(n)
		}
		if withRecords && rec == nil {
			poll.BeforeAllocFor[record](cx, 1)
			rec = &record{
				value:  v,
				source: src[start:p.pos],
			}
		}

		// v is complete. Add it to the enclosing arrays and objects that it completes.
		for {
			if len(p.frames) == 0 {
				p.skipSpace()
				if p.pos != len(src) {
					p.fail()
				}
				return v, rec
			}
			p.vals = appendMember(cx, p.vals, v)
			pacer.Steps(cx, parsePollWeight)
			if withRecords {
				p.recs = appendMember(cx, p.recs, rec)
				rec = nil
			}
			p.skipSpace()
			if p.pos >= len(src) {
				p.fail()
			}
			f := &p.frames[len(p.frames)-1]
			c := src[p.pos]
			p.pos++
			if c == ',' {
				if !f.array {
					p.skipSpace()
					p.parseKey()
				}
				break
			}
			if f.array && c != ']' || !f.array && c != '}' {
				p.pos--
				p.fail()
			}
			v, rec = p.close(f, withRecords)
			p.frames = p.frames[:len(p.frames)-1]
		}
	}
}

// close creates the array or object of the frame f from its members, and removes them from the scratch value.
func (p *Parser) close(f *frame, withRecords bool) (value.Value, *record) {
	cx := p.cx
	vals := p.vals[f.base:]
	var o *value.Object
	if f.array {
		o = cx.NewArrayCopy(vals)
	} else {
		o = cx.NewObjectFromProperties(p.keys[f.keyBase:], vals)
	}
	v := value.ObjectValue(o)
	var rec *record
	if withRecords {
		rec = &record{value: v}
		rawRecs := p.recs[f.base:]
		if f.array {
			recs := poll.MakeSlice[*record](cx, len(vals))
			engine.Copy(cx, recs, rawRecs)
			rec.elems = recs
		} else {
			keys := p.keys[f.keyBase:]
			if len(keys) > 16 {
				index := poll.MakeMap[value.PropKey, *record](cx, len(keys))
				for i, k := range keys {
					cx.PollAt(int64(i))
					index[k] = rawRecs[i]
				}
				cx.FinishPollAt(int64(len(keys)))
				rec.index = index
			} else {
				ukeys := poll.MakeSliceCap[value.PropKey](cx, 0, len(keys))
				uentries := poll.MakeSliceCap[*record](cx, 0, len(keys))
				for i, k := range keys {
					//ekuma:bounded-stdlib len(keys) <= 16 in small-object branch
					if pos := slices.Index(ukeys, k); pos >= 0 {
						uentries[pos] = rawRecs[i]
					} else {
						ukeys = append(ukeys, k)
						uentries = append(uentries, rawRecs[i])
					}
				}
				rec.keys = ukeys
				rec.entries = uentries
			}
		}
		engine.Clear(p.cx, rawRecs)
		p.recs = p.recs[:f.base]
	}
	engine.Clear(p.cx, vals)
	p.vals = p.vals[:f.base]
	engine.Clear(p.cx, p.keys[f.keyBase:])
	p.keys = p.keys[:f.keyBase]
	return v, rec
}
