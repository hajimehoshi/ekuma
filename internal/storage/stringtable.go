// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// stringTable holds the dynamically interned strings of an agent.
type stringTable struct {
	// interned maps a string to its property key.
	interned sweptTable[wtf8.String, Object]

	// addedBytes tracks key bytes added since the last byte-triggered sweep.
	addedBytes int

	// keepNew is set while the agent and its built-in objects are created. The strings interned
	// meanwhile are kept alive with the agent.
	keepNew bool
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
var sharedStringShape = newSharedStringShape()

func newSharedStringShape() *Shape {
	s := &Shape{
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

// IsSharedString reports whether o is a string shared by all agents, which belongs to no realm.
func (o *Object) IsSharedString() bool {
	return o.shape == sharedStringShape
}

// LocalString returns v, or a copy that belongs to the realm r when v is a string shared by all
// agents.
func (r *RealmPart) LocalString(v Value) Value {
	if v.o == nil || !v.o.IsSharedString() {
		return v
	}
	// The empty string and the strings of one character are never short strings of a realm.
	if s := v.o.RawString(); len(s) > 1 && len(s) <= shortstrings.MaxBytes {
		return r.ShortString(s)
	}
	return ObjectValue(newText(&textObject{
		kind:       KindString,
		flags:      objASCIIKnown | objASCII,
		shape:      r.shapes.str,
		text:       v.o.RawString(),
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

var fixedStringMap = func() map[wtf8.String]fixedStringRef {
	m := make(map[wtf8.String]fixedStringRef, int(commonKeyCount)+int(typeofCount))
	for i, name := range commonKeyNames {
		m[name] = fixedStringRef{kind: fixedCommonKey, idx: uint8(i)}
	}
	for i, name := range typeofNames {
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
	return t.interned.get(s)
}

// add creates the property key of the string s, which must not be interned, with the shape
// stringShape.
func (t *stringTable) add(s wtf8.String, stringShape *Shape) *Object {
	flags := objInterned
	if len(s) > shortstrings.MaxBytes {
		s = wtf8.Clone(s)
		if len(s) < minDetachParentBytes {
			flags |= objOwnedText
		}
	}
	o := newText(&textObject{
		kind:       KindString,
		flags:      flags,
		shape:      stringShape,
		text:       s,
		objectTail: &zeroTail,
	})
	if t.keepNew {
		o.flags |= objKept
	}
	t.addedBytes += len(s)
	if t.addedBytes >= internedBytesMinSweep {
		t.interned.sweep(isKept)
		t.addedBytes = 0
	}
	t.interned.put(s, o, internedMinSweep, len(s) > 1024, isKept)
	return o
}

const (
	// internedMinSweep is the minSweep with which strings are put into the table. Below it, the
	// table is swept only when internedBytesMinSweep bytes of strings were added.
	internedMinSweep = 1 << 10

	// internedBytesMinSweep is the accumulated key byte budget that triggers a sweep of dead
	// interned strings even when the entry count is below internedMinSweep.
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
	if ref, ok := fixedStringMap[s]; ok {
		if ref.kind == fixedCommonKey {
			return sharedStrings.common[ref.idx]
		}
		return sharedStrings.typeofs[ref.idx].o
	}
	return nil
}

// Intern returns the string s as a property key.
func (r *RealmPart) Intern(s wtf8.String) *Object {
	if o := r.lookupInterned(s); o != nil {
		return o
	}
	return r.strings.add(s, r.shapes.str)
}

// isKept reports whether the interned string o is kept alive with its agent.
func isKept(o *Object) bool {
	return o.flags&objKept != 0
}
