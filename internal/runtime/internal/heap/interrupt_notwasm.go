// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !wasm

package heap

import (
	"sync/atomic"
)

// attentionFlag is the atomic bitmask of pending poller attention conditions.
type attentionFlag = atomic.Uint32

func (p *Poller) loadAttentionTick() uint32 {
	return p.attention.Load()
}

func (p *Poller) loadAttentionRaw() uint32 {
	return p.attention.Load()
}

// PollerPollYield does nothing, as the other goroutines run without waiting for a yield.
func PollerPollYield(p *Poller) {}
