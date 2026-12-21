// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !ekumavalidate

package limits

func checkNarrowInt[T ~int64 | ~uint64 | ~uint32](T) {}

func checkClampBounds(int, int) {}
