// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// stringTable holds the strings that are shared.
type stringTable struct {
	// Interned maps a string to its property key.
	Interned sweptTable[wtf8.String, Object]

	// keepNew is set while the agent and its built-in objects are created. The strings interned
	// meanwhile are kept alive with the agent.
	keepNew bool

	// Ascii are the strings of one ASCII character.
	Ascii [128]Value

	// Empty is the empty string.
	Empty Value
}

// fixedInterns holds the agent's built-in interned strings and well-known symbols in one allocation.
type fixedInterns struct {
	empty     textObject
	ascii     [128]textObject
	common    [CommonKeyCount]textObject
	typeofs   [TypeofCount]textObject
	wellKnown [WellKnownSymbolCount]textTailObject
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

var commonKeyNames = [CommonKeyCount]wtf8.String{
	KeyLength: "length", KeyPrototype: "prototype", KeyConstructor: "constructor", KeyName: "name",
	KeyMessage: "message", KeyStack: "stack", KeyCause: "cause", KeyErrors: "errors",
	KeyError: "error", KeySuppressed: "suppressed",
	KeyToString: "toString", KeyValueOf: "valueOf", KeyToJSON: "toJSON",
	KeyCall: "call", KeyApply: "apply", KeyBind: "bind",
	KeyGet: "get", KeySet: "set", KeyValue: "value", KeyWritable: "writable",
	KeyEnumerable: "enumerable", KeyConfigurable: "configurable",
	KeyNext: "next", KeyDone: "done", KeyReturn: "return", KeyThrow: "throw", KeyThen: "then",
	KeyCallee: "callee", KeyCaller: "caller", KeyArguments: "arguments",
	KeyIndex: "index", KeyInput: "input", KeyGroups: "groups", KeyLastIndex: "lastIndex",
	KeyRaw: "raw", KeySource: "source", KeyFlags: "flags", KeyDefault: "default",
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

var typeofNames = [TypeofCount]wtf8.String{
	TypeofUndefined: "undefined",
	TypeofNumber:    "number",
	TypeofBoolean:   "boolean",
	TypeofString:    "string",
	TypeofSymbol:    "symbol",
	TypeofBigInt:    "bigint",
	TypeofFunction:  "function",
	TypeofObject:    "object",
}

var wellKnownSymbolNames = [WellKnownSymbolCount]wtf8.String{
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
	m := make(map[wtf8.String]fixedStringRef, int(CommonKeyCount)+int(TypeofCount))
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

// InitFixedInterns creates the fixed interned strings (empty, single-byte ASCII, common keys,
// typeof results) and well-known symbols of sp in a single allocation without populating the
// dynamic interning map.
func (sp *Space) InitFixedInterns(stringShape *Shape) {
	f := &fixedInterns{}
	const fixedFlags = ObjInterned | objKept | ObjASCIIKnown | ObjASCII

	f.empty = textObject{
		Kind:       KindString,
		flags:      fixedFlags,
		shape:      stringShape,
		objectTail: &zeroTail,
	}
	sp.Strings.Empty = ObjectValue(newText(&f.empty))

	for i := range f.ascii {
		t := &f.ascii[i]
		*t = textObject{
			Kind:       KindString,
			flags:      fixedFlags,
			shape:      stringShape,
			text:       asciiChars[i : i+1],
			objectTail: &zeroTail,
		}
		sp.Strings.Ascii[i] = ObjectValue(newText(t))
	}

	for i, name := range commonKeyNames {
		t := &f.common[i]
		*t = textObject{
			Kind:       KindString,
			flags:      fixedFlags,
			shape:      stringShape,
			text:       name,
			objectTail: &zeroTail,
		}
		sp.Keys.Common[i] = newText(t)
	}

	for i, name := range typeofNames {
		t := &f.typeofs[i]
		*t = textObject{
			Kind:       KindString,
			flags:      fixedFlags,
			shape:      stringShape,
			text:       name,
			objectTail: &zeroTail,
		}
		sp.Typeofs[i] = ObjectValue(newText(t))
	}

	symShape := sp.SymbolShape
	for i, name := range wellKnownSymbolNames {
		t := &f.wellKnown[i]
		*t = textTailObject{
			Kind:  KindSymbol,
			shape: symShape,
			text:  name,
			tail:  objectTail{Ext: true},
		}
		sp.Keys.WellKnown[i] = t.Init()
	}
}

// StartKeeping starts keeping newly interned strings alive with the agent, which EndKeeping ends.
func (t *stringTable) StartKeeping() {
	t.keepNew = true
}

// EndKeeping ends what StartKeeping started. The strings interned in between stay alive.
func (t *stringTable) EndKeeping() {
	t.keepNew = false
}

// Character returns the string of the ASCII character c.
func (t *stringTable) Character(c byte) Value {
	return t.Ascii[c]
}

// lookup returns the property key of the string s, or nil if s is not interned.
func (t *stringTable) lookup(s wtf8.String) *Object {
	return t.Interned.get(s)
}

// add creates the property key of the string s, which must not be interned, with the shape
// stringShape.
func (t *stringTable) add(s wtf8.String, stringShape *Shape) *Object {
	o := newText(&textObject{
		Kind:       KindString,
		flags:      ObjInterned,
		shape:      stringShape,
		text:       s,
		objectTail: &zeroTail,
	})
	if t.keepNew {
		o.flags |= objKept
	}
	t.Interned.put(s, o, internedMinSweep, isKept)
	return o
}

// internedMinSweep is the number of interned strings below which they are kept alive with the
// agent.
const internedMinSweep = 1 << 10

// lookupInterned returns the interned property key for s, or nil if s is not interned.
func (sp *Space) lookupInterned(s wtf8.String) *Object {
	if len(s) == 0 {
		return sp.Strings.Empty.O
	}
	if len(s) == 1 && s[0] < 0x80 {
		return sp.Strings.Ascii[s[0]].O
	}
	if o := sp.Strings.lookup(s); o != nil {
		return o
	}
	if ref, ok := fixedStringMap[s]; ok {
		if ref.kind == fixedCommonKey {
			return sp.Keys.Common[ref.idx]
		}
		return sp.Typeofs[ref.idx].O
	}
	return nil
}

// Intern returns the string s as a property key.
func (r *RealmPart) Intern(s wtf8.String) *Object {
	if o := r.lookupInterned(s); o != nil {
		return o
	}
	return r.Strings.add(s, r.Shapes.String)
}

// isKept reports whether the interned string o is kept alive with its agent.
func isKept(o *Object) bool {
	return o.flags&objKept != 0
}
