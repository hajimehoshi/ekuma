// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl

import (
	"errors"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestNewSegmentsDataInterrupt(t *testing.T) {
	cause := errors.New("segmenter-stop")
	for _, tc := range []struct {
		name  string
		text  wtf8.String
		known bool
	}{
		{
			name:  "known ASCII",
			text:  wtf8.String(strings.Repeat("a", 4*storage.PollInterval)),
			known: true,
		},
		{
			name:  "unknown ASCII",
			text:  wtf8.String(strings.Repeat("a", 4*storage.PollInterval)),
			known: false,
		},
		{
			name:  "non-ASCII",
			text:  wtf8.String(strings.Repeat("あ", 2*storage.PollInterval)),
			known: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			str := cx.NewString(tc.text)
			if tc.known {
				_ = str.IsASCII()
			}
			sd := &segmenterData{locale: "en", granularity: "word"}
			fn := cx.NewFunction("seg", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
				cx.Interrupt(cause)
				_ = newSegmentsData(cx, sd, str, str.String())
				return storage.Undefined
			})
			_, err := cx.HostCall(fn, storage.Undefined, nil)
			if !errors.Is(err, cause) {
				t.Errorf("got %v, want %v", err, cause)
			}
		})
	}
}

func TestSegmentsDataASCIIFastPath(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	sd := &segmenterData{locale: "en", granularity: "word"}

	for _, tc := range []struct {
		name      string
		text      wtf8.String
		wantASCII bool
		wantLen   int
	}{
		{"empty", "", true, 0},
		{"short ASCII", "hi there", true, 8},
		{"medium ASCII", "The quick brown fox jumps over the lazy dog.", true, 44},
		{"long ASCII", wtf8.String(strings.Repeat("ab ", storage.PollInterval)), true, 3 * storage.PollInterval},
		{"long ASCII prefix then non-ASCII", wtf8.String(strings.Repeat("a", storage.PollInterval+10) + "😀"), false, storage.PollInterval + 12},
		{"non-ASCII", "hello 世界!", false, 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			str := cx.NewString(tc.text)
			d := newSegmentsData(cx, sd, str, str.String())
			if got := d.units == nil; got != tc.wantASCII {
				t.Errorf("units == nil: got %v, want %v", got, tc.wantASCII)
			}
			if got := d.bytes == nil; got != tc.wantASCII {
				t.Errorf("bytes == nil: got %v, want %v", got, tc.wantASCII)
			}
			if tc.wantASCII && d.runes != nil {
				t.Errorf("runes eagerly materialized for ASCII input")
			}
			if got := d.length(cx); got != tc.wantLen {
				t.Errorf("length(): got %d, want %d", got, tc.wantLen)
			}
			if tc.wantLen > 0 {
				k := d.segmentAt(cx, 0)
				if k != 0 {
					t.Errorf("segmentAt(0): got %d, want 0", k)
				}
				if d.runes != nil {
					t.Errorf("runes retained after boundaries computed")
				}
			} else if bs := d.boundaries(cx); bs != nil {
				t.Errorf("boundaries for empty string: got %v, want nil", bs)
			}
		})
	}
}

func TestSegmentsDataLargeLazyWindow(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	for _, granularity := range []string{"grapheme", "word", "sentence"} {
		t.Run(granularity, func(t *testing.T) {
			sd := &segmenterData{
				locale:      "en",
				granularity: granularity,
			}
			// > segmentLargeThreshold (128 KiB) with non-ASCII and surrogate pairs.
			unit := "Hello 😀 world!\n"
			text := wtf8.String(strings.Repeat(unit, 10000))
			str := cx.NewString(text)
			d := newSegmentsData(cx, sd, str, str.String())
			if !d.large {
				t.Fatalf("expected large=true for len=%d", len(text))
			}
			if d.runes != nil || d.units != nil || d.bytes != nil || d.bounds != nil {
				t.Error("expected no eager rune/index/boundary materialization for large string")
			}
			wantUnits := 10000 * wtf8.Len(nil, wtf8.String(unit))
			if got := d.length(cx); got != wantUnits {
				t.Errorf("length = %d, want %d", got, wantUnits)
			}
			// Exercise containingLarge near start and middle without materializing full bounds.
			_ = d.containingLarge(cx, 0)
			_ = d.containingLarge(cx, wantUnits/2)
			if d.bounds != nil {
				t.Error("expected d.bounds to remain nil for large string")
			}
		})
	}
}
