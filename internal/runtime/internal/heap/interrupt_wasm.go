// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"runtime"
	"sync/atomic"
)

// yieldTicks is the number of ticks between two yields.
const yieldTicks = 1 << 12

// attentionFlag is the atomic bitmask of pending poller attention conditions.
// Each ticked load counts a tick and yields every yieldTicks ticks.
type attentionFlag struct {
	v     atomic.Uint32
	ticks uint32
}

func (f *attentionFlag) Or(mask uint32) uint32 {
	return f.v.Or(mask)
}

func (f *attentionFlag) And(mask uint32) uint32 {
	return f.v.And(mask)
}

// yield lets the other goroutines run, and starts counting the ticks again.
func (f *attentionFlag) yield() {
	f.ticks = 0
	runtime.Gosched()
}

func (p *Poller) loadAttentionTick() uint32 {
	p.attention.ticks++
	if p.attention.ticks >= yieldTicks {
		p.attention.yield()
	}
	return p.attention.v.Load()
}

func (p *Poller) loadAttentionRaw() uint32 {
	return p.attention.v.Load()
}

// PollerPollYield yields at each call of agent.Poll and [Poller.Poll], as their callers call them only
// between runs of many steps. The goroutines that request an interruption may need more than one
// yield to run.
func PollerPollYield(p *Poller) {
	p.attention.yield()
}
