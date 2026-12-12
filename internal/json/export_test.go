// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package json

import (
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func StringifyLimit(cx *engine.ExecutionContext, v, space storage.Value, limit int) storage.Value {
	var s Stringifier
	return s.stringify(cx, v, storage.Undefined, space, limit)
}
