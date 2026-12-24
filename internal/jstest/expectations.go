// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package jstest

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/hajimehoshi/ekuma"
)

type expectationMode int

const (
	expectFail expectationMode = iota
	expectSkip
	expectPassOrFail
)

type expectation struct {
	mode     expectationMode
	reason   string
	seen     bool
	inactive bool
}

type expectationList map[string]*expectation

func (l expectationList) match(file string) *expectation {
	// Visit directory prefixes and then the file, so the most specific entry wins.
	var end int
	var matched *expectation
	for part := range strings.SplitAfterSeq(file, "/") {
		end += len(part)
		if entry := l[file[:end]]; entry != nil {
			entry.seen = true
			if !entry.inactive {
				matched = entry
			}
		}
	}
	return matched
}

func (l expectationList) unseen(yield func(string) bool) {
	for name, entry := range l {
		if !entry.seen && !yield(name) {
			return
		}
	}
}

type expectationGroup struct {
	Skip    bool                  `json:"skip,omitempty"`
	Outcome string                `json:"outcome,omitempty"`
	When    *expectationCondition `json:"when,omitempty"`
	Reason  string                `json:"reason"`
	Comment string                `json:"comment,omitempty"`
	Paths   []string              `json:"paths"`
}

type expectationCondition struct {
	Arch    string `json:"arch,omitempty"`
	Unicode string `json:"unicode,omitempty"`
}

func readExpectations(name string, unicodeVersion ekuma.UnicodeVersion) (expectationList, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	list, err := parseExpectations(data, strconv.IntSize, unicodeVersion)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return list, nil
}

func parseExpectations(data []byte, archBits int, unicodeVersion ekuma.UnicodeVersion) (expectationList, error) {
	var groups []expectationGroup
	if err := json.Unmarshal(data, &groups, json.RejectUnknownMembers(true)); err != nil {
		return nil, err
	}
	if groups == nil {
		return nil, errors.New("expected a JSON array of expectation groups")
	}
	expectations := expectationList{}
	for i, group := range groups {
		mode, err := parseExpectationMode(group.Skip, group.Outcome)
		if err != nil {
			return nil, fmt.Errorf("group %d: %w", i, err)
		}
		if strings.TrimSpace(group.Reason) == "" {
			return nil, fmt.Errorf("group %d: reason must be non-empty", i)
		}
		active, err := matchExpectationCondition(group.When, archBits, unicodeVersion)
		if err != nil {
			return nil, fmt.Errorf("group %d: %w", i, err)
		}
		if len(group.Paths) == 0 {
			return nil, fmt.Errorf("group %d: paths must be non-empty", i)
		}
		seenInGroup := map[string]struct{}{}
		for _, p := range group.Paths {
			if p == "" || strings.TrimSpace(p) != p {
				return nil, fmt.Errorf("group %d: invalid path %q", i, p)
			}
			if _, dup := seenInGroup[p]; dup {
				return nil, fmt.Errorf("group %d: duplicate path %q", i, p)
			}
			seenInGroup[p] = struct{}{}

			entry := &expectation{
				mode:     mode,
				reason:   group.Reason,
				inactive: !active,
			}
			if existing := expectations[p]; existing != nil {
				if !existing.inactive && !entry.inactive {
					return nil, fmt.Errorf("group %d: duplicate active path %q", i, p)
				}
				if existing.inactive && !entry.inactive {
					expectations[p] = entry
				}
				continue
			}
			expectations[p] = entry
		}
	}
	return expectations, nil
}

func parseExpectationMode(skip bool, outcome string) (expectationMode, error) {
	if skip {
		if outcome != "" {
			return 0, fmt.Errorf("skip cannot be combined with outcome %q", outcome)
		}
		return expectSkip, nil
	}
	switch outcome {
	case "fail":
		return expectFail, nil
	case "pass/fail":
		return expectPassOrFail, nil
	case "":
		return 0, errors.New("outcome must be set when skip is false")
	default:
		return 0, fmt.Errorf("unknown outcome %q", outcome)
	}
}

func matchExpectationCondition(cond *expectationCondition, archBits int, unicodeVersion ekuma.UnicodeVersion) (bool, error) {
	if cond == nil {
		return true, nil
	}
	if cond.Arch == "" && cond.Unicode == "" {
		return false, errors.New("when condition must specify at least one field")
	}
	active := true
	if cond.Arch != "" {
		switch cond.Arch {
		case "64-bit":
			active = active && archBits == 64
		case "32-bit":
			active = active && archBits == 32
		default:
			return false, fmt.Errorf("unknown arch condition %q", cond.Arch)
		}
	}
	if cond.Unicode != "" {
		matched, err := matchUnicodePredicate(cond.Unicode, unicodeVersion)
		if err != nil {
			return false, err
		}
		active = active && matched
	}
	return active, nil
}

func matchUnicodePredicate(pred string, actual ekuma.UnicodeVersion) (bool, error) {
	op := "="
	verText := pred
	for _, prefix := range []string{"!=", "<=", ">=", "=", "<", ">"} {
		if rest, ok := strings.CutPrefix(pred, prefix); ok {
			op = prefix
			verText = rest
			break
		}
	}
	if verText == "" {
		return false, fmt.Errorf("invalid unicode condition %q", pred)
	}
	var target ekuma.UnicodeVersion
	if err := target.UnmarshalText([]byte(verText)); err != nil {
		return false, fmt.Errorf("invalid unicode condition %q: %w", pred, err)
	}
	c := compareUnicodeVersion(actual, target)
	switch op {
	case "=":
		return c == 0, nil
	case "!=":
		return c != 0, nil
	case "<":
		return c < 0, nil
	case "<=":
		return c <= 0, nil
	case ">":
		return c > 0, nil
	case ">=":
		return c >= 0, nil
	default:
		return false, fmt.Errorf("invalid unicode condition %q", pred)
	}
}

func compareUnicodeVersion(a, b ekuma.UnicodeVersion) int {
	if c := cmp.Compare(a.Major, b.Major); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Minor, b.Minor); c != 0 {
		return c
	}
	return cmp.Compare(a.Update, b.Update)
}
