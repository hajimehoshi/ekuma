// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !ekumavalidate

package heap

type pollerValidateHook struct{}

func (p *Poller) checkValidateHook() {}
