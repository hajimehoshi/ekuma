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

// Pacer calls a [Poller] every interval steps.
// A zero Pacer is a no-op.
type Pacer struct {
	poller   Poller
	interval int
	steps    int
}

// NewPacer returns a [Pacer] that calls poller every interval steps.
// If poller is nil, the returned Pacer is a no-op.
func NewPacer(poller Poller, interval int) Pacer {
	if poller != nil && interval <= 0 {
		panic("poll: NewPacer requires a positive interval")
	}
	return Pacer{
		poller:   poller,
		interval: interval,
	}
}

// Poller returns the underlying [Poller], or nil for a zero [Pacer].
func (p *Pacer) Poller() Poller {
	return p.poller
}

// Step advances p by n steps and polls when the interval is reached.
func (p *Pacer) Step(n int) {
	if p.poller == nil {
		return
	}
	p.steps += n
	if p.steps >= p.interval {
		p.steps = 0
		p.poller.Poll()
	}
}
