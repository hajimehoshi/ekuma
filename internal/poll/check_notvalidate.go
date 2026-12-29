// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !ekumavalidate

package poll

func (boundedPoller) Poll() {}

func checkSpan[T any]([]T) {}

func checkBoundedWork(int) {}

func checkBoundedAllocBytes(int64) {}

func checkBoundedAllocElems(int64, int) {}

func checkBoundedChunk(int, int) {}

func checkBoundedStringCompare(int) {}
