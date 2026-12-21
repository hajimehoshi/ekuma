// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ast

import "github.com/hajimehoshi/ekuma/internal/wtf8"

// Program is a parsed script or module.
type Program struct {
	Span

	// Source is the source text that all node offsets refer to.
	Source wtf8.String

	Module bool

	// Strict reports whether the top level code is strict mode code.
	Strict bool

	Body  []Stmt
	Scope *Scope
}

// Text returns the source text of n.
func (p *Program) Text(n Node) wtf8.String {
	return p.Source[n.Start():n.End()]
}
