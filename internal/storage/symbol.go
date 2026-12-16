// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// NewSymbol returns a new symbol. desc is its description when hasDesc is set.
func (sp *Space) NewSymbol(desc wtf8.String, hasDesc bool) *Object {
	// Detach desc so the symbol and Space.symbolRegistry never retain a foreign realm's
	// inline text object or a larger parent string backing buffer.
	desc = wtf8.ClonePoll(&sp.Poller, desc)
	if hasDesc {
		return (&textTailObject{
			kind:  KindSymbol,
			shape: sp.symbolShape,
			text:  desc,
			tail:  objectTail{ext: true},
		}).init()
	}
	return newText(&textObject{
		kind:       KindSymbol,
		shape:      sp.symbolShape,
		text:       desc,
		objectTail: &zeroTail,
	})
}

// NewPrivateName returns a new private name whose description is desc.
func NewPrivateName(desc wtf8.String) *Object {
	return newText(&textObject{
		kind:       KindSymbol,
		class:      ClassPrivateName,
		text:       desc,
		objectTail: &zeroTail,
	})
}

// RegisteredSymbol returns the symbol of the GlobalSymbolRegistry List with the key key,
// which it adds when there is none.
func (sp *Space) RegisteredSymbol(key wtf8.String) *Object {
	if s, ok := sp.symbolRegistry[key]; ok {
		return s
	}
	if sp.symbolRegistry == nil {
		sp.symbolRegistry = map[wtf8.String]*Object{}
	}
	s := sp.NewSymbol(key, true)
	sp.symbolRegistry[s.RawString()] = s
	return s
}

// KeyForSymbol implements KeyForSymbol: it returns the key of the symbol sym in the
// GlobalSymbolRegistry List, and reports whether sym is in it.
func (sp *Space) KeyForSymbol(sym *Object) (wtf8.String, bool) {
	if r, ok := sp.symbolRegistry[sym.RawString()]; !ok || r != sym {
		return "", false
	}
	return sym.RawString(), true
}

// SymbolDescription returns the description of the symbol sym and whether it has one.
func SymbolDescription(sym *Object) (wtf8.String, bool) {
	return sym.RawString(), sym.ExtState() != nil
}
