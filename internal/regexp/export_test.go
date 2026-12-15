// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

import "github.com/hajimehoshi/ekuma/internal/poll"

var ErrSyntax = errSyntax

type Error = syntaxError

const (
	MaxDepth  = maxDepth
	PollSteps = pollSteps
)

func SortStringsNodeForTest(poller poll.Poller, strs [][]rune) {
	p := parser{
		poller: poller,
	}
	p.stringsNode(strs, nil)
}
