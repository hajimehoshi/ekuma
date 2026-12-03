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
				_ = newSegmentsData(cx, sd, str, str.Str())
				return storage.Undefined
			})
			_, err := cx.HostCall(fn, storage.Undefined, nil)
			if !errors.Is(err, cause) {
				t.Errorf("got %v, want %v", err, cause)
			}
		})
	}
}
