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

// Interval is the number of steps between two polls of a [Pacer].
const Interval = 1 << 16

// Pacer counts steps of a loop and polls every [Interval] steps.
// The zero value is ready to use.
type Pacer struct {
	steps int
}

// Step counts one step and polls poller when a check is due.
// A nil poller is ignored.
func (p *Pacer) Step(poller Poller) {
	p.steps++
	if p.steps >= Interval {
		p.steps = 0
		if poller != nil {
			poller.Poll()
		}
	}
}

// Steps counts n steps and polls poller when a check is due.
// A nil poller is ignored.
func (p *Pacer) Steps(poller Poller, n int) {
	p.steps += n
	if p.steps >= Interval {
		p.steps = 0
		if poller != nil {
			poller.Poll()
		}
	}
}
