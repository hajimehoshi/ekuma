// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package xerrors carries failures that cannot be handled by JavaScript.
package xerrors

import "sync/atomic"

// InternalError is a failure of an engine operation.
type InternalError struct {
	Op    string
	Err   error
	owner atomic.Pointer[any]
}

// Claim assigns owner to e if it has no owner yet, and reports whether owner owns e.
func (e *InternalError) Claim(owner any) bool {
	if e == nil {
		return false
	}
	if cur := e.owner.Load(); cur != nil {
		return *cur == owner
	}
	if owner == nil {
		return true
	}
	box := new(any)
	*box = owner
	if e.owner.CompareAndSwap(nil, box) {
		return true
	}
	return *e.owner.Load() == owner
}

func (e *InternalError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Err == nil {
		if e.Op == "" {
			return "ekuma: internal error"
		}
		return "ekuma: " + e.Op
	}
	return "ekuma: " + e.Op + ": " + e.Err.Error()
}

func (e *InternalError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}
