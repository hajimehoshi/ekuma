// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package datafile

import (
	"maps"

	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
)

func UnicodeChecksums(ver unicodeversion.Version) map[string]string {
	return maps.Clone(unicodeChecksums[ver])
}

var ValidSHA256 = validSHA256
