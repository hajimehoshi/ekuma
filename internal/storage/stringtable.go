// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"hash/maphash"
	"maps"
	"strconv"
	"sync/atomic"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// stringTable holds the dynamically interned strings of an agent.
type stringTable struct {
	shape *Shape

	// interned maps a string of at most largeInternedBytes bytes to its property key.
	interned sweptTable[wtf8.String, Object]

	// large indexes interned strings longer than largeInternedBytes bytes by content hash.
	large largeStringTable

	// keepNew is set while the agent and its built-in objects are created. The strings interned
	// meanwhile are kept alive with the agent.
	keepNew bool
}

var largeStringSeed = maphash.MakeSeed()

// largeStringBucket holds the entries of [largeStringTable] that share a content hash.
type largeStringBucket struct {
	only  sweptRef[Object]
	extra []sweptRef[Object]
}

// largeStringTable indexes large interned strings by content hash with weak targets so that
// collecting a string object releases its backing bytes without waiting for a sweep.
type largeStringTable struct {
	entries    map[uint64]largeStringBucket
	count      int
	sweepAt    int
	addedBytes int64
	inserts    uint32
	epoch      uint32
}

func hashLargeString(s wtf8.String) uint64 {
	return maphash.String(largeStringSeed, string(s))
}

func hashLargeStringPoller(p *Poller, s wtf8.String) uint64 {
	var h maphash.Hash
	h.SetSeed(largeStringSeed)
	for len(s) > poll.Chunk {
		h.WriteString(string(s[:poll.Chunk]))
		s = s[poll.Chunk:]
		p.Poll()
	}
	h.WriteString(string(s))
	return h.Sum64()
}

func equalLargeStringPoller(p *Poller, a, b wtf8.String) bool {
	if len(a) != len(b) {
		return false
	}
	for len(a) > poll.Chunk {
		if a[:poll.Chunk] != b[:poll.Chunk] {
			return false
		}
		a, b = a[poll.Chunk:], b[poll.Chunk:]
		p.Poll()
	}
	return a == b
}

func (t *largeStringTable) lookup(s wtf8.String) *Object {
	if len(t.entries) == 0 {
		return nil
	}
	return t.lookupHash(hashLargeString(s), s)
}

func (t *largeStringTable) lookupHash(h uint64, s wtf8.String) *Object {
	b, ok := t.entries[h]
	if !ok {
		return nil
	}
	if o := b.only.value(); o != nil && o.RawString() == s {
		return o
	}
	for _, r := range b.extra {
		if o := r.value(); o != nil && o.RawString() == s {
			return o
		}
	}
	return nil
}

func (t *largeStringTable) lookupHashPoller(p *Poller, h uint64, s wtf8.String) *Object {
	b, ok := t.entries[h]
	if !ok {
		return nil
	}
	if o := b.only.value(); o != nil && equalLargeStringPoller(p, o.RawString(), s) {
		return o
	}
	for _, r := range b.extra {
		if o := r.value(); o != nil && equalLargeStringPoller(p, o.RawString(), s) {
			return o
		}
	}
	return nil
}

func (t *largeStringTable) add(o *Object) bool {
	return t.addHash(hashLargeString(o.RawString()), o)
}

func (t *largeStringTable) addHash(h uint64, o *Object) bool {
	var byteSwept bool
	var swept bool
	t.addedBytes += int64(len(o.RawString()))
	if t.addedBytes >= internedBytesMinSweep {
		if currentGCEpoch() != t.epoch {
			t.addedBytes = 0
			t.sweep()
			byteSwept = true
			swept = true
		}
	}
	if !swept {
		if len(t.entries) >= max(t.sweepAt, largeInternedMinSweep) {
			t.sweep()
		} else if len(t.entries) >= largeInternedMinSweep {
			t.inserts++
			if t.inserts >= sweptMinInserts {
				t.inserts = 0
				if currentGCEpoch() != t.epoch {
					t.addedBytes = 0
					t.sweep()
				}
			}
		}
	}
	if t.entries == nil {
		t.entries = map[uint64]largeStringBucket{}
		t.epoch = currentGCEpoch()
	}
	var ref sweptRef[Object]
	if isKept(o) {
		ref = sweptRef[Object]{
			strong: o,
		}
	} else {
		ref = sweptRef[Object]{
			weak: weak.Make(o),
		}
	}
	b, ok := t.entries[h]
	if !ok {
		t.entries[h] = largeStringBucket{
			only: ref,
		}
		t.count++
		return byteSwept
	}
	if b.only.value() == nil {
		b.only = ref
		t.entries[h] = b
		return byteSwept
	}
	for i, r := range b.extra {
		if r.value() == nil {
			b.extra[i] = ref
			t.entries[h] = b
			return byteSwept
		}
	}
	b.extra = append(b.extra, ref)
	t.entries[h] = b
	t.count++
	return byteSwept
}

func (t *largeStringTable) keepHash(h uint64, o *Object) {
	b, ok := t.entries[h]
	if !ok {
		return
	}
	if b.only.value() == o {
		b.only = sweptRef[Object]{
			strong: o,
		}
		t.entries[h] = b
		return
	}
	for i, r := range b.extra {
		if r.value() == o {
			b.extra[i] = sweptRef[Object]{
				strong: o,
			}
			t.entries[h] = b
			return
		}
	}
}

func (t *largeStringTable) keep(o *Object) {
	t.keepHash(hashLargeString(o.RawString()), o)
}

func (t *largeStringTable) sweep() {
	n := len(t.entries)
	var liveCount int
	for h, b := range t.entries {
		changed := false
		if len(b.extra) > 0 {
			var w int
			for i, r := range b.extra {
				if r.value() != nil {
					if w != i {
						b.extra[w] = r
						b.extra[i] = sweptRef[Object]{}
					}
					w++
				} else {
					b.extra[i] = sweptRef[Object]{}
				}
			}
			if w < len(b.extra) {
				if w == 0 {
					b.extra = nil
				} else {
					b.extra = b.extra[:w]
				}
				changed = true
			}
		}
		if b.only.value() == nil {
			if len(b.extra) == 0 {
				delete(t.entries, h)
				continue
			}
			last := len(b.extra) - 1
			b.only = b.extra[last]
			b.extra[last] = sweptRef[Object]{}
			if last == 0 {
				b.extra = nil
			} else {
				b.extra = b.extra[:last]
			}
			changed = true
		}
		if changed {
			t.entries[h] = b
		}
		liveCount += 1 + len(b.extra)
	}
	if len(t.entries) < n/2 {
		if len(t.entries) == 0 {
			t.entries = nil
		} else {
			m := make(map[uint64]largeStringBucket, len(t.entries))
			maps.Copy(m, t.entries)
			t.entries = m
		}
	}
	n = len(t.entries)
	t.count = liveCount
	t.sweepAt = n + n/2
	t.inserts = 0
	t.epoch = currentGCEpoch()
}

// sharedStringTable holds the interned strings that every agent has. They are shared by all agents
// and belong to none of them.
type sharedStringTable struct {
	empty   Value
	ascii   [128]Value
	common  [commonKeyCount]*Object
	typeofs [typeofCount]Value
}

// sharedStringObjects are the objects of the strings of a sharedStringTable.
type sharedStringObjects struct {
	empty  textObject
	ascii  [128]textObject
	common [commonKeyCount]textObject
	typeof [typeofCount]textObject
}

// sharedStringShape is the shape of the strings of sharedStrings. It belongs to no agent and no
// realm: the lookup of a property of such a string continues at the String.prototype of the realm
// that looks it up.
var sharedStringShape = newSharedStringShape(nil)

func newSharedStringShape(sp *Space) *Shape {
	s := &Shape{
		space:     sp,
		family:    primitiveStringRoot,
		small:     []shapeEntry{},
		plainData: true,
	}
	s.root = s
	return s
}

// sharedStrings is the table of the strings that all agents share. Its entries are at fixed
// addresses.
var sharedStrings = newSharedStringTable()

func newSharedStringTable() sharedStringTable {
	objs := new(sharedStringObjects)
	var t sharedStringTable
	newString := func(o *textObject, s wtf8.String) *Object {
		*o = textObject{
			kind:       KindString,
			flags:      objInterned | objASCIIKnown | objASCII,
			shape:      sharedStringShape,
			text:       s,
			objectTail: &zeroTail,
		}
		// The array index is known from the start, so that no agent writes it.
		if i, ok := StringIndex(s); ok {
			o.length = i + 1
		}
		return newText(o)
	}
	t.empty = ObjectValue(newString(&objs.empty, ""))
	for i := range objs.ascii {
		t.ascii[i] = ObjectValue(newString(&objs.ascii[i], asciiChars[i:i+1]))
	}
	for i, name := range commonKeyNames {
		t.common[i] = newString(&objs.common[i], name)
	}
	for i, name := range typeofNames {
		t.typeofs[i] = ObjectValue(newString(&objs.typeof[i], name))
	}
	return t
}

// IsSharedString reports whether o is a string shared across realms.
func (o *Object) IsSharedString() bool {
	return o.kind == KindString && o.IsInterned()
}

type localShortStrings struct {
	empty atomic.Pointer[Object]
	ascii [128]atomic.Pointer[Object]
}

func (r *RealmPart) ensureLocalShort() *localShortStrings {
	if ls := r.localShort.Load(); ls != nil {
		return ls
	}
	ls := &localShortStrings{}
	if r.localShort.CompareAndSwap(nil, ls) {
		return ls
	}
	return r.localShort.Load()
}

// LocalString returns v with shared strings localized to r.
func (r *RealmPart) LocalString(v Value) Value {
	if v.o == nil || !v.o.IsSharedString() {
		return v
	}
	s := v.o.RawString()
	if len(s) == 0 {
		ls := r.ensureLocalShort()
		if o := ls.empty.Load(); o != nil {
			return ObjectValue(o)
		}
		o := newText(&textObject{
			kind:       KindString,
			flags:      v.o.flags & (objASCIIKnown | objASCII | objOwnedText),
			shape:      r.shapes.str,
			text:       "",
			objectTail: &zeroTail,
		})
		if ls.empty.CompareAndSwap(nil, o) {
			return ObjectValue(o)
		}
		return ObjectValue(ls.empty.Load())
	}
	if len(s) == 1 && s[0] < 0x80 {
		ls := r.ensureLocalShort()
		b := s[0]
		if o := ls.ascii[b].Load(); o != nil {
			return ObjectValue(o)
		}
		o := newText(&textObject{
			kind:       KindString,
			flags:      v.o.flags & (objASCIIKnown | objASCII | objOwnedText),
			shape:      r.shapes.str,
			text:       asciiChars[b : b+1],
			objectTail: &zeroTail,
		})
		if ls.ascii[b].CompareAndSwap(nil, o) {
			return ObjectValue(o)
		}
		return ObjectValue(ls.ascii[b].Load())
	}
	// The empty string and the strings of one character are never short strings of a realm.
	if len(s) > 1 && len(s) <= shortstrings.MaxBytes {
		return r.ShortString(s)
	}
	return ObjectValue(newText(&textObject{
		kind:       KindString,
		flags:      v.o.flags & (objASCIIKnown | objASCII | objOwnedText),
		shape:      r.shapes.str,
		text:       s,
		objectTail: &zeroTail,
	}))
}

const asciiChars wtf8.String = "" +
	"\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f" +
	"\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f" +
	"\x20\x21\x22\x23\x24\x25\x26\x27\x28\x29\x2a\x2b\x2c\x2d\x2e\x2f" +
	"\x30\x31\x32\x33\x34\x35\x36\x37\x38\x39\x3a\x3b\x3c\x3d\x3e\x3f" +
	"\x40\x41\x42\x43\x44\x45\x46\x47\x48\x49\x4a\x4b\x4c\x4d\x4e\x4f" +
	"\x50\x51\x52\x53\x54\x55\x56\x57\x58\x59\x5a\x5b\x5c\x5d\x5e\x5f" +
	"\x60\x61\x62\x63\x64\x65\x66\x67\x68\x69\x6a\x6b\x6c\x6d\x6e\x6f" +
	"\x70\x71\x72\x73\x74\x75\x76\x77\x78\x79\x7a\x7b\x7c\x7d\x7e\x7f"

var commonKeyNames = [commonKeyCount]wtf8.String{
	KeyLength: "length", KeyPrototype: "prototype", KeyConstructor: "constructor", KeyName: "name",
	KeyMessage: "message", KeyStack: "stack", KeyCause: "cause", KeyErrors: "errors",
	KeyError: "error", KeySuppressed: "suppressed",
	KeyToString: "toString", KeyValueOf: "valueOf", KeyToJSON: "toJSON",
	keyCall: "call", KeyApply: "apply", keyBind: "bind",
	KeyGet: "get", KeySet: "set", KeyValue: "value", KeyWritable: "writable",
	KeyEnumerable: "enumerable", KeyConfigurable: "configurable",
	KeyNext: "next", KeyDone: "done", KeyReturn: "return", KeyThrow: "throw", KeyThen: "then",
	KeyCallee: "callee", keyCaller: "caller", keyArguments: "arguments",
	KeyIndex: "index", keyInput: "input", KeyGroups: "groups", KeyLastIndex: "lastIndex",
	KeyRaw: "raw", KeySource: "source", KeyFlags: "flags", keyDefault: "default",
	KeyGetPrototypeOf: "getPrototypeOf", KeySetPrototypeOf: "setPrototypeOf",
	KeyIsExtensible: "isExtensible", KeyPreventExtensions: "preventExtensions",
	KeyGetOwnPropertyDescriptor: "getOwnPropertyDescriptor", KeyDefineProperty: "defineProperty",
	KeyHas: "has", KeyDeleteProperty: "deleteProperty", KeyOwnKeys: "ownKeys", KeyConstruct: "construct",
	KeyAdd: "add", KeyKeys: "keys", KeySize: "size", KeyStatus: "status", KeyReason: "reason",
	KeyMode: "mode", KeyPadding: "padding",
	KeyToLocaleString: "toLocaleString", KeyToISOString: "toISOString",
	KeyHasIndices: "hasIndices", KeyGlobal: "global", KeyIgnoreCase: "ignoreCase",
	KeyMultiline: "multiline", KeyDotAll: "dotAll", KeyUnicode: "unicode",
	KeyUnicodeSets: "unicodeSets", KeySticky: "sticky",
	KeyExec: "exec",
}

var typeofNames = [typeofCount]wtf8.String{
	typeofUndefined: "undefined",
	typeofNumber:    "number",
	typeofBoolean:   "boolean",
	typeofString:    "string",
	typeofSymbol:    "symbol",
	typeofBigInt:    "bigint",
	typeofFunction:  "function",
	typeofObject:    "object",
}

var wellKnownSymbolNames = [wellKnownSymbolCount]wtf8.String{
	SymbolIterator: "Symbol.iterator", SymbolAsyncIterator: "Symbol.asyncIterator",
	SymbolHasInstance: "Symbol.hasInstance", SymbolToPrimitive: "Symbol.toPrimitive",
	SymbolToStringTag: "Symbol.toStringTag", SymbolSpecies: "Symbol.species",
	SymbolIsConcatSpreadable: "Symbol.isConcatSpreadable", SymbolUnscopables: "Symbol.unscopables",
	SymbolMatch: "Symbol.match", SymbolMatchAll: "Symbol.matchAll", SymbolReplace: "Symbol.replace",
	SymbolSearch: "Symbol.search", SymbolSplit: "Symbol.split",
	SymbolDispose: "Symbol.dispose", SymbolAsyncDispose: "Symbol.asyncDispose",
	SymbolMetadata: "Symbol.metadata",
}

const (
	fixedCommonKey uint8 = 1
	fixedTypeof    uint8 = 2
)

type fixedStringRef struct {
	kind uint8
	idx  uint8
}

// maxFixedStringLen is the maximum byte length of any entry in fixedStringMap.
const maxFixedStringLen = 24

var fixedStringMap = func() map[wtf8.String]fixedStringRef {
	m := make(map[wtf8.String]fixedStringRef, int(commonKeyCount)+int(typeofCount))
	for i, name := range commonKeyNames {
		if len(name) > maxFixedStringLen {
			panic("storage: fixed string exceeds maxFixedStringLen: " + string(name))
		}
		m[name] = fixedStringRef{kind: fixedCommonKey, idx: uint8(i)}
	}
	for i, name := range typeofNames {
		if len(name) > maxFixedStringLen {
			panic("storage: fixed string exceeds maxFixedStringLen: " + string(name))
		}
		if _, dup := m[name]; dup {
			panic("storage: duplicate fixed interned string " + string(name))
		}
		m[name] = fixedStringRef{kind: fixedTypeof, idx: uint8(i)}
	}
	return m
}()

// InitWellKnownSymbols creates the well-known symbols of sp.
func (sp *Space) InitWellKnownSymbols() {
	// A well-known symbol can be a weak collection key, which writes to it, so each agent has
	// its own.
	wellKnown := new([wellKnownSymbolCount]textTailObject)
	symShape := sp.symbolShape
	for i, name := range wellKnownSymbolNames {
		t := &wellKnown[i]
		*t = textTailObject{
			kind:  KindSymbol,
			shape: symShape,
			text:  name,
			tail:  objectTail{ext: true},
		}
		sp.keys.wellKnown[i] = t.init()
	}
}

// startKeeping starts keeping newly interned strings alive with the agent, which endKeeping ends.
func (t *stringTable) startKeeping() {
	t.keepNew = true
}

// endKeeping ends what startKeeping started. The strings interned in between stay alive.
func (t *stringTable) endKeeping() {
	t.keepNew = false
}

// Character returns the string of the ASCII character c.
func Character(c byte) Value {
	return sharedStrings.ascii[c]
}

// EmptyString returns the empty string.
func EmptyString() Value {
	return sharedStrings.empty
}

// lookup returns the property key of the string s, or nil if s is not interned.
func (t *stringTable) lookup(s wtf8.String) *Object {
	if len(s) > largeInternedBytes {
		return t.large.lookup(s)
	}
	return t.interned.get(s)
}

func (t *stringTable) keep(o *Object) {
	o.flags |= objKept
	s := o.RawString()
	if len(s) > largeInternedBytes {
		t.large.keep(o)
		return
	}
	t.interned.keep(s, o)
}

func (t *stringTable) keepLargeHash(h uint64, o *Object) {
	o.flags |= objKept
	t.large.keepHash(h, o)
}

func (t *stringTable) newInternedObject(s wtf8.String) *Object {
	flags := objInterned
	if len(s) < minDetachParentBytes {
		flags |= objOwnedText
	}
	if t.keepNew {
		flags |= objKept
	}
	return newText(&textObject{
		kind:       KindString,
		flags:      flags,
		shape:      t.shape,
		text:       s,
		objectTail: &zeroTail,
	})
}

// add creates the property key of the detached string s, which must not be interned.
func (t *stringTable) add(s wtf8.String) *Object {
	o := t.newInternedObject(s)
	if len(s) > largeInternedBytes {
		if t.large.add(o) && len(t.interned.entries) < internedMinSweep && currentGCEpoch() != t.interned.epoch {
			t.interned.sweep(isKept)
		}
		return o
	}
	t.interned.put(s, o, internedMinSweep, false, isKept)
	return o
}

func (t *stringTable) addLargeHash(h uint64, s wtf8.String) *Object {
	o := t.newInternedObject(s)
	if t.large.addHash(h, o) && len(t.interned.entries) < internedMinSweep && currentGCEpoch() != t.interned.epoch {
		t.interned.sweep(isKept)
	}
	return o
}

func (t *stringTable) count() int {
	return len(t.interned.entries) + t.large.count
}

func (t *stringTable) hasEntries() bool {
	return len(t.interned.entries) > 0 || len(t.large.entries) > 0
}

func (t *stringTable) sweepIfNewEpoch(ep uint32) {
	if len(t.interned.entries) > 0 && ep != t.interned.epoch {
		t.interned.sweep(isKept)
	}
	if len(t.large.entries) > 0 && ep != t.large.epoch {
		t.large.addedBytes = 0
		t.large.sweep()
	}
}

const (
	// largeInternedBytes is the byte length above which interned strings are indexed in
	// [stringTable.large] by content hash.
	largeInternedBytes = 1024

	// largeInternedMinSweep is the minimum number of buckets in [largeStringTable] before
	// count-based sweeping runs.
	largeInternedMinSweep = 64

	// internedMinSweep is the minSweep with which strings are put into the table.
	internedMinSweep = 1 << 10

	// internedBytesMinSweep is the accumulated key byte budget that triggers a sweep of dead
	// large interned strings even when the bucket count is below largeInternedMinSweep.
	internedBytesMinSweep = 4 << 20
)

// lookupInterned returns the interned property key for s, or nil if s is not interned.
func (sp *Space) lookupInterned(s wtf8.String) *Object {
	if len(s) == 0 {
		return sharedStrings.empty.o
	}
	if len(s) == 1 && s[0] < 0x80 {
		return sharedStrings.ascii[s[0]].o
	}
	if o := sp.strings.lookup(s); o != nil {
		return o
	}
	if len(s) <= maxFixedStringLen {
		if ref, ok := fixedStringMap[s]; ok {
			if ref.kind == fixedCommonKey {
				return sharedStrings.common[ref.idx]
			}
			return sharedStrings.typeofs[ref.idx].o
		}
	}
	return nil
}

func (r *RealmPart) internLarge(p *Poller, s wtf8.String) *Object {
	h := hashLargeStringPoller(p, s)
	if len(r.strings.large.entries) > 0 {
		if o := r.strings.large.lookupHashPoller(p, h, s); o != nil {
			if r.strings.keepNew && !isKept(o) && o.shape == r.strings.shape {
				r.strings.keepLargeHash(h, o)
			}
			return o
		}
	}
	return r.strings.addLargeHash(h, wtf8.Clone(p, s))
}

// Intern returns the string s as a property key.
func (r *RealmPart) Intern(s wtf8.String) *Object {
	if len(s) > largeInternedBytes {
		return r.internLarge(&r.Poller, s)
	}
	if o := r.lookupInterned(s); o != nil {
		if r.strings.keepNew && !isKept(o) && o.shape == r.strings.shape {
			r.strings.keep(o)
		}
		return o
	}
	return r.strings.add(wtf8.Clone(&r.Poller, s))
}

// InternString returns the string s as a property key, polling poller on large uninterned strings.
func (r *RealmPart) InternString(poller poll.Poller, s wtf8.String) *Object {
	if len(s) > largeInternedBytes {
		var mh maphash.Hash
		mh.SetSeed(largeStringSeed)
		for rem := s; len(rem) > 0; {
			n := min(len(rem), poll.Chunk)
			mh.WriteString(string(rem[:n]))
			rem = rem[n:]
			if len(rem) > 0 && poller != nil {
				poller.Poll()
			}
		}
		h := mh.Sum64()
		if len(r.strings.large.entries) > 0 {
			if o := r.strings.large.lookupHash(h, s); o != nil {
				if r.strings.keepNew && !isKept(o) && o.shape == r.strings.shape {
					r.strings.keepLargeHash(h, o)
				}
				return o
			}
		}
		return r.strings.addLargeHash(h, wtf8.Clone(poller, s))
	}
	if o := r.lookupInterned(s); o != nil {
		if r.strings.keepNew && !isKept(o) && o.shape == r.strings.shape {
			r.strings.keep(o)
		}
		return o
	}
	return r.strings.add(wtf8.Clone(poller, s))
}

// InternUnpolled returns the string s as a property key without polling for interruptions.
func (r *RealmPart) InternUnpolled(s wtf8.String) *Object {
	if len(s) > largeInternedBytes {
		h := hashLargeString(s)
		if len(r.strings.large.entries) > 0 {
			if o := r.strings.large.lookupHash(h, s); o != nil {
				if r.strings.keepNew && !isKept(o) && o.shape == r.strings.shape {
					r.strings.keepLargeHash(h, o)
				}
				return o
			}
		}
		return r.strings.addLargeHash(h, wtf8.CloneUnpolled(s))
	}
	if o := r.lookupInterned(s); o != nil {
		if r.strings.keepNew && !isKept(o) && o.shape == r.strings.shape {
			r.strings.keep(o)
		}
		return o
	}
	return r.strings.add(wtf8.CloneUnpolled(s))
}

// InternIndexString returns the kept, realm-independent interned string for array index i.
func (sp *Space) InternIndexString(i uint32) Value {
	s := wtf8.String(strconv.FormatUint(uint64(i), 10))
	o := sp.lookupInterned(s)
	if o == nil {
		o = sp.strings.add(s)
	}
	if o.shape == sp.strings.shape {
		if !isKept(o) {
			sp.strings.keep(o)
		}
		o.SetArrayIndex(i)
	}
	return ObjectValue(o)
}

// isKept reports whether the interned string o is kept alive with its agent.
func isKept(o *Object) bool {
	return o.flags&objKept != 0
}
