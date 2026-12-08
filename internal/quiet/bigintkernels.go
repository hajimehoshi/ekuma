// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"github.com/hajimehoshi/ekuma/internal/numconv"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func BigIntConstructorKernel(q Context, this, x storage.Value) (storage.Value, bool) {
	if x.IsNumber() && q.Realm.MaxBigIntResultBits() >= storage.MaxBigInt64Bits {
		if i, ok := numconv.ExactInt64(x.Number()); ok {
			return storage.BigIntFromInt64(i), true
		}
	}
	return storage.Undefined, false
}
