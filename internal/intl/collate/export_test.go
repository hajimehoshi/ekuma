// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package collate

import (
	"slices"

	"github.com/hajimehoshi/ekuma/internal/unicode/collation"
)

type TailoringEntry = tailoringEntry

func (e *tailoringEntry) Load(compressed string) { e.get(compressed) }

func ClearTailoringMRU() {
	tailoringMRUMu.Lock()
	defer tailoringMRUMu.Unlock()
	clear(tailoringMRU[:])
}

func TailoringCached(key string) bool {
	i, ok := slices.BinarySearch(collation.TailoringKeys, key)
	if !ok {
		return false
	}
	return tailorings[i].peek() != nil
}
