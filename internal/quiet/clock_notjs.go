// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !js

package quiet

import (
	"github.com/hajimehoshi/ekuma/internal/datetime"
)

// defaultTimeZone returns the local time zone when it can be used without running host code.
func (q Context) defaultTimeZone() (datetime.TimeZone, bool) {
	if q.realm.HasHostTimeZone() {
		return nil, false
	}
	return datetime.Local(), true
}
