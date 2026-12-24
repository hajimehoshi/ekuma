// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package suitecheckout

import "context"

var ErrRevision = errRevision

func (s Suite) FindForTest(ctx context.Context) (string, error) {
	c, err := s.find(ctx)
	return c.dir, err
}
