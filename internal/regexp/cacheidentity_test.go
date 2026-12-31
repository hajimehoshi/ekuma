// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2027 Hajime Hoshi

package regexp_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestMatcherCacheUsesPointerIdentity(t *testing.T) {
	t.Parallel()

	re, err := regexp.Compile(nil, unicodeversion.Latest(), "^a", 0)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	// Larger than scanChunk (1<<18) so m.isASCII polls when the ASCII cache misses.
	const size = 1 << 19
	s1 := wtf8.FromASCII(strings.Repeat("a", size))
	s2 := wtf8.FromASCII(strings.Clone(string(s1)))

	var m regexp.Matcher
	// Warm up m.steps so a single O(1) match does not trigger the initial step-budget poll.
	if _, err := re.Match(nil, &m, "a", 0); err != nil {
		t.Fatalf("warmup Match: %v", err)
	}
	var polls int
	poller := poll.Func(func() {
		polls++
	})

	// Same backing string hits the SetASCII cache in O(1) without scanning.
	m.SetASCII(s1, true)
	got, err := re.Match(poller, &m, s1, 0)
	if err != nil {
		t.Fatalf("Match(s1): %v", err)
	}
	if len(got) < 2 || got[0] != 0 || got[1] != 1 {
		t.Errorf("Match(s1) = %v, want [0 1]", got)
	}
	if polls != 0 {
		t.Errorf("Match(s1) with cached SetASCII polled %d times, want 0", polls)
	}

	// Distinct backing string with identical contents misses the cache and runs polled isASCII
	// instead of unpolled string content equality.
	m.SetASCII(s1, true)
	got, err = re.Match(poller, &m, s2, 0)
	if err != nil {
		t.Fatalf("Match(s2): %v", err)
	}
	if len(got) < 2 || got[0] != 0 || got[1] != 1 {
		t.Errorf("Match(s2) = %v, want [0 1]", got)
	}
	if polls == 0 {
		t.Error("Match(s2) with distinct backing string did not recompute isASCII with polling")
	}

	// SetPosition cache also keys on pointer identity, ignoring a stale position from a
	// distinct backing string with identical bytes.
	nonASCII1 := wtf8.FromValidUTF8(nil, "é"+strings.Repeat("a", 32)+"b")
	nonASCII2 := wtf8.FromValidUTF8(nil, strings.Clone(string(nonASCII1)))
	reB, err := regexp.Compile(nil, unicodeversion.Latest(), "b", 0)
	if err != nil {
		t.Fatalf("Compile(b): %v", err)
	}
	// Deliberately bogus cached position on nonASCII1.
	m.SetPosition(nonASCII1, wtf8.Pos{
		Unit: 10,
		Byte: 2,
	})
	got, err = reB.Match(poller, &m, nonASCII2, 0)
	if err != nil {
		t.Fatalf("Match(nonASCII2): %v", err)
	}
	if len(got) < 2 || got[0] != 33 || got[1] != 34 {
		t.Errorf("Match(nonASCII2) = %v, want [33 34]", got)
	}
}
