// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/storage"
)

func ReplacedBuilder(q Context, b *strings.Builder, ascii bool) storage.Value {
	return replacedBuilder(q, b, ascii)
}
