// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package icutest

func ParseExpectations(data []byte) (map[string]map[string]string, map[string]map[int]string, error) {
	return parseExpectations(data)
}

func CountExpectationsBySubtest(locales map[string]map[string]string, fixtures map[string]map[int]string) map[string]int {
	return countExpectationsBySubtest(locales, fixtures)
}

func ReadExpectationCounts(path string) (map[string]int, error) {
	return readExpectationCounts(path)
}
