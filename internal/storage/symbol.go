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
	desc = wtf8.Clone(&sp.Poller, desc)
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

const (
	symbolRegistryMinSweep      = 64
	symbolRegistryBytesMinSweep = 4 << 20
)

// symbolRegistry holds the GlobalSymbolRegistry List, indexing registered symbols weakly so
// unreachable registered symbols and their key strings are reclaimed after GC.
type symbolRegistry struct {
	table      sweptTable[wtf8.String, Object]
	addedBytes int
}

func (r *symbolRegistry) get(key wtf8.String) *Object {
	return r.table.get(key)
}

func (r *symbolRegistry) put(key wtf8.String, sym *Object) {
	r.addedBytes += len(key)
	if r.addedBytes >= symbolRegistryBytesMinSweep {
		r.addedBytes = 0
		if currentGCEpoch() != r.table.epoch {
			r.table.sweep(nil)
		}
	}
	r.table.put(key, sym, symbolRegistryMinSweep, true, nil)
}

func (r *symbolRegistry) hasEntries() bool {
	return len(r.table.entries) > 0
}

func (r *symbolRegistry) sweepIfNewEpoch(ep uint32) {
	if len(r.table.entries) > 0 && ep != r.table.epoch {
		r.addedBytes = 0
		r.table.sweep(nil)
	}
}

// RegisteredSymbol returns the symbol of the GlobalSymbolRegistry List with the key key,
// which it adds when there is none.
func (sp *Space) RegisteredSymbol(key wtf8.String) *Object {
	if s := sp.symbolRegistry.get(key); s != nil {
		return s
	}
	s := sp.NewSymbol(key, true)
	sp.symbolRegistry.put(s.RawString(), s)
	return s
}

// KeyForSymbol implements KeyForSymbol: it returns the key of the symbol sym in the
// GlobalSymbolRegistry List, and reports whether sym is in it.
func (sp *Space) KeyForSymbol(sym *Object) (wtf8.String, bool) {
	if sp.symbolRegistry.get(sym.RawString()) != sym {
		return "", false
	}
	return sym.RawString(), true
}

// SymbolDescription returns the description of the symbol sym and whether it has one.
func SymbolDescription(sym *Object) (wtf8.String, bool) {
	return sym.RawString(), sym.ExtState() != nil
}
