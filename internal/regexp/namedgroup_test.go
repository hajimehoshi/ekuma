// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestDeepNestedNamedCaptureGroups(t *testing.T) {
	const (
		depth  = limits.MaxRegExpDepth / 2
		groups = 4000
	)
	buildDeep := func(inner string) wtf8.String {
		var b strings.Builder
		for range depth {
			b.WriteString("(?:")
		}
		b.WriteString(inner)
		for range depth {
			b.WriteByte(')')
		}
		return wtf8.String(b.String())
	}

	// Thousands of duplicate named groups across sibling alternatives at deep nesting.
	var dupAlts strings.Builder
	for i := range groups {
		if i > 0 {
			dupAlts.WriteByte('|')
		}
		dupAlts.WriteString("(?<x>a)")
	}
	validDup := buildDeep(dupAlts.String())
	if err := regexp.Validate(nil, unicodeversion.Default(), validDup, ""); err != nil {
		t.Fatalf("Validate(deep duplicate alts): %v", err)
	}

	// Thousands of distinct named groups in the same alternative at deep nesting.
	var distinct strings.Builder
	for i := range groups {
		fmt.Fprintf(&distinct, "(?<g%d>a)", i)
	}
	if err := regexp.Validate(nil, unicodeversion.Default(), buildDeep(distinct.String()), ""); err != nil {
		t.Fatalf("Validate(deep distinct groups): %v", err)
	}

	// Duplicate name in the same alternative at deep nesting must fail.
	invalidDup := buildDeep(dupAlts.String() + "(?<x>b)")
	if err := regexp.Validate(nil, unicodeversion.Default(), invalidDup, ""); err == nil {
		t.Error("Validate(deep duplicate in same alt) succeeded, want error")
	}

	// Verify prompt cancellation via poller during validation.
	type stopSignal struct{}
	var polls int
	stopped := false
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stopSignal); ok {
					stopped = true
					return
				}
				panic(r)
			}
		}()
		poller := poll.Func(func() {
			polls++
			panic(stopSignal{})
		})
		_ = regexp.Validate(poller, unicodeversion.Default(), validDup, "")
	}()
	if !stopped {
		t.Errorf("Validate did not stop on poller signal (polls=%d)", polls)
	}
}

func TestDuplicateNamedCaptureGroupSemantics(t *testing.T) {
	testCases := []struct {
		pattern string
		valid   bool
	}{
		{
			pattern: `(?<a>x)|(?<a>y)`,
			valid:   true,
		},
		{
			pattern: `((?<a>x))|((?<a>y))`,
			valid:   true,
		},
		{
			pattern: `(?<a>x)(?<a>y)`,
			valid:   false,
		},
		{
			pattern: `(?<a>(?<a>x))`,
			valid:   false,
		},
		{
			pattern: `((?<a>x)|(?<a>y))(?<a>z)`,
			valid:   false,
		},
		{
			pattern: `(?<a>z)((?<a>x)|(?<a>y))`,
			valid:   false,
		},
		{
			pattern: `((?<a>)|(?<a>))((?<a>)|(?<a>))`,
			valid:   false,
		},
		{
			pattern: `(?<=(?<a>x))(?<a>y)`,
			valid:   false,
		},
	}

	for _, tc := range testCases {
		err := regexp.Validate(nil, unicodeversion.Default(), wtf8.String(tc.pattern), "")
		if tc.valid && err != nil {
			t.Errorf("Validate(%q) = %v, want nil", tc.pattern, err)
		}
		if !tc.valid && err == nil {
			t.Errorf("Validate(%q) = nil, want error", tc.pattern)
		}
	}
}

func TestHugeNamedCaptureGroupPolling(t *testing.T) {
	// Exceed poll.Interval so group name hashing and comparison take the polled large-key path.
	hugeName := wtf8.String(strings.Repeat("a", 2*poll.Interval+17))
	pat := wtf8.String(`(?:(?<` + string(hugeName) + `>x)|(?<` + string(hugeName) + `>y))\k<` + string(hugeName) + `>`)

	var compilePolls int
	re, err := regexp.Compile(poll.Func(func() { compilePolls++ }), unicodeversion.Default(), pat, 0)
	if err != nil {
		t.Fatalf("Compile(huge named group): %v", err)
	}
	if compilePolls == 0 {
		t.Error("Compile(huge named group) polls = 0, want > 0")
	}
	if !re.HasDuplicateNames() {
		t.Error("HasDuplicateNames() = false, want true")
	}
	if got := re.GroupNameID(1); got != 0 {
		t.Errorf("GroupNameID(1) = %d, want 0", got)
	}
	if got := re.GroupNameID(2); got != 0 {
		t.Errorf("GroupNameID(2) = %d, want 0", got)
	}

	var lookupPolls int
	idxs := re.GroupIndices(poll.Func(func() { lookupPolls++ }), hugeName)
	if len(idxs) != 2 || idxs[0] != 1 || idxs[1] != 2 {
		t.Errorf("GroupIndices(hugeName) = %v, want [1 2]", idxs)
	}
	if lookupPolls == 0 {
		t.Error("GroupIndices(hugeName) polls = 0, want > 0")
	}

	// Verify cancellation during GroupIndices lookup on a huge name.
	type stopSignal struct{}
	canceled := false
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(stopSignal); ok {
					canceled = true
					return
				}
				panic(r)
			}
		}()
		_ = re.GroupIndices(poll.Func(func() { panic(stopSignal{}) }), hugeName)
	}()
	if !canceled {
		t.Error("GroupIndices(hugeName) did not cancel on poller signal")
	}

	// Verify matching with huge named backreference works.
	var m regexp.Matcher
	if got, err := re.Match(nil, &m, "yy", 0); err != nil || len(got) < 6 || got[0] != 0 || got[1] != 2 || got[4] != 0 || got[5] != 1 {
		t.Errorf("Match(\"yy\") = (%v, %v), want match with group 2 = [0 1]", got, err)
	}

	// Duplicate huge name in the same alternative must still fail validation.
	invalid := wtf8.String(`(?<` + string(hugeName) + `>x)(?<` + string(hugeName) + `>y)`)
	if err := regexp.Validate(nil, unicodeversion.Default(), invalid, ""); err == nil {
		t.Error("Validate(duplicate huge name in same alt) = nil, want error")
	}
}
