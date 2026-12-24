// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package jstest

import (
	"slices"

	"github.com/hajimehoshi/ekuma"
)

type ExpectationMode = expectationMode

const (
	ExpectFail       = expectFail
	ExpectSkip       = expectSkip
	ExpectPassOrFail = expectPassOrFail
)

type ExpectationList struct {
	list expectationList
}

func ParseExpectations(data []byte, archBits int, unicodeVersion ekuma.UnicodeVersion) (ExpectationList, error) {
	list, err := parseExpectations(data, archBits, unicodeVersion)
	if err != nil {
		return ExpectationList{}, err
	}
	return ExpectationList{
		list: list,
	}, nil
}

func ReadExpectations(name string, unicodeVersion ekuma.UnicodeVersion) (ExpectationList, error) {
	list, err := readExpectations(name, unicodeVersion)
	if err != nil {
		return ExpectationList{}, err
	}
	return ExpectationList{
		list: list,
	}, nil
}

func (l ExpectationList) Match(file string) (ExpectationMode, string, bool) {
	e := l.list.match(file)
	if e == nil {
		return 0, "", false
	}
	return e.mode, e.reason, true
}

func (l ExpectationList) Unseen() []string {
	return slices.Sorted(l.list.unseen)
}
