// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl

// SetMaxStringLengthForTest overrides the string length limit for testing and returns a
// function that restores the previous limit.
func SetMaxStringLengthForTest(n int) func() {
	prev := maxStringLength
	maxStringLength = n
	return func() {
		maxStringLength = prev
	}
}
