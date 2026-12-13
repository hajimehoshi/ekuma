// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package poll defines the cooperative interruption polling interface used by
// long-running operations across Ekuma.
package poll

// Poller checks whether a long-running operation should stop.
// Poll may panic with an interruption signal.
type Poller interface {
	Poll()
}

// Func adapts a function to [Poller]. A nil Func is a no-op.
type Func func()

// Poll calls f when f is non-nil.
func (f Func) Poll() {
	if f != nil {
		f()
	}
}
