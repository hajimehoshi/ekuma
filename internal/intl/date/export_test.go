// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date

// Pattern returns the pattern of f.
func (f *Format) Pattern() string {
	return f.items.String()
}
