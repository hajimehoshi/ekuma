// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !ekumavalidate

package collection

// validateGenerations is a no-op outside the ekumavalidate build.
func (t *Table) validateGenerations() {}
