// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package suitecheckout

import "context"

var ErrRevision = errRevision

func (s Suite) FindForTest(ctx context.Context, want string) (string, error) {
	c, err := s.findRevision(ctx, want)
	return c.dir, err
}

func AllRevisionsForTest() (map[string]string, error) {
	return parseRevisions()
}
