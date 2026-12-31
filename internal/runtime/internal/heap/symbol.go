// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"sync/atomic"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// privateNameKeyIDBit separates process-wide private name key IDs from shared and per-Space IDs.
const privateNameKeyIDBit uint64 = 1 << 63

var nextPrivateNameID atomic.Uint64

// NewSymbol returns a new symbol. desc is its description when hasDesc is set.
func (sp *Space) NewSymbol(desc wtf8.String, hasDesc bool) *Object {
	// Detach desc so the symbol and Space.symbolRegistry never retain a foreign realm's
	// inline text object or a larger parent string backing buffer.
	desc = wtf8.Clone(&sp.Poller, desc)
	keyID := sp.strings.allocKeyID()
	if hasDesc {
		return (&keyTextTailObject{
			kind:  KindSymbol,
			shape: sp.symbolShape,
			text:  desc,
			keyID: keyID,
			tail:  objectTail{ext: true},
		}).init()
	}
	o := &keyTextObject{
		kind:  KindSymbol,
		shape: sp.symbolShape,
		text:  desc,
		keyID: keyID,
	}
	return newText(&o.textObject)
}

// NewPrivateName returns a new private name whose description is desc.
func NewPrivateName(desc wtf8.String) *Object {
	o := &keyTextObject{
		kind:  KindSymbol,
		class: ClassPrivateName,
		text:  desc,
		keyID: privateNameKeyIDBit | nextPrivateNameID.Add(1),
	}
	return newText(&o.textObject)
}

const symbolRegistryMinSweep = 64

// symbolRegistry holds the GlobalSymbolRegistry List, indexing registered symbols weakly so
// unreachable registered symbols and their key strings are reclaimed after GC.
type symbolRegistry struct {
	table sweptTable[wtf8.String, Object]
	large *largeStringTable
}

func (r *symbolRegistry) lookup(p *Poller, key wtf8.String) (*Object, uint64) {
	if len(key) <= largeInternedBytes {
		return r.table.get(key), 0
	}
	if r.large == nil || len(r.large.entries) == 0 {
		return nil, 0
	}
	h := hashLargeStringMode(p, key)
	return largeStringLookupHash(r.large, p, h, key), h
}

func (r *symbolRegistry) hasEntries() bool {
	return len(r.table.entries) > 0 || r.large != nil && len(r.large.entries) > 0
}

func (r *symbolRegistry) sweepIfNewEpoch(p poll.Poller, ep uint32) {
	if len(r.table.entries) > 0 && gcCyclesElapsedAt(r.table.epoch, ep) {
		r.table.sweep(p, nil)
	}
	if r.large != nil && len(r.large.entries) > 0 && gcCyclesElapsedAt(r.large.epoch, ep) {
		r.large.addedBytes = 0
		largeStringSweep(r.large, poll.Active{Poller: p})
		if len(r.large.entries) == 0 {
			r.large = nil
		}
	}
}

// RegisteredSymbol returns the symbol of the GlobalSymbolRegistry List with the key key,
// which it adds when there is none.
func (sp *Space) RegisteredSymbol(key wtf8.String) *Object {
	s, h := sp.symbolRegistry.lookup(&sp.Poller, key)
	if s != nil {
		return s
	}
	s = sp.NewSymbol(key, true)
	if len(key) > largeInternedBytes {
		if sp.symbolRegistry.large == nil {
			sp.symbolRegistry.large = new(largeStringTable)
		}
		if len(sp.symbolRegistry.large.entries) == 0 {
			h = hashLargeStringMode(&sp.Poller, key)
		}
		largeStringAddHash(sp.symbolRegistry.large, &sp.Poller, h, s)
	} else {
		sweptTablePut(&sp.symbolRegistry.table, &sp.Poller, ObjectRawString(s), s, symbolRegistryMinSweep, true, nil)
	}
	return s
}

// KeyForSymbol implements KeyForSymbol: it returns the key of the symbol sym in the
// GlobalSymbolRegistry List, and reports whether sym is in it.
func (sp *Space) KeyForSymbol(sym *Object) (wtf8.String, bool) {
	if s, _ := sp.symbolRegistry.lookup(&sp.Poller, ObjectRawString(sym)); s != sym {
		return "", false
	}
	return ObjectRawString(sym), true
}

// SymbolDescription returns the description of the symbol sym and whether it has one.
func SymbolDescription(sym *Object) (wtf8.String, bool) {
	return ObjectRawString(sym), ObjectExtState(sym) != nil
}
