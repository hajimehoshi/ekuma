// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package json

import (
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func StringifyLimit(cx *engine.ExecutionContext, v, space storage.Value, limit int) storage.Value {
	var s Stringifier
	return s.stringify(cx, v, storage.Undefined, space, limit)
}

var (
	AppendQuote = appendQuote
	ScanNumber  = scanNumber
	ScanString  = scanString
	Valid       = valid
)

const MaxDepth = maxDepth

func (s *Stringifier) ScratchCaps() (keysCap, getCachesCap int) {
	return cap(s.keys), cap(s.getCaches)
}

// ParseWithRecord is like [Parser.Parse], and also returns the parse record of the value.
func (p *Parser) ParseWithRecord(cx *engine.ExecutionContext, src wtf8.String) (storage.Value, *record) {
	return p.parse(cx, src, storage.Value{}, true)
}

// ObjectRecordStats returns the key slice length, entry slice length, and index map length of r.
func (r *record) ObjectRecordStats() (keysLen, entriesLen, indexLen int) {
	return len(r.keys), len(r.entries), len(r.index)
}
