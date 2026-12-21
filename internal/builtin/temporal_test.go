// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func BenchmarkTemporalPrepareCalendarFields(b *testing.B) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "PlainDateTimeFrom",
			src:  `Temporal.PlainDateTime.from({year: 2025, month: 6, day: 15, hour: 10, minute: 30, second: 45})`,
		},
		{
			name: "ZonedDateTimeFrom",
			src:  `Temporal.ZonedDateTime.from({year: 2025, month: 6, day: 15, hour: 10, minute: 30, timeZone: "UTC"})`,
		},
		{
			name: "ZonedDateTimeWith",
			src:  `zdt.with({hour: 12, minute: 15})`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(`var zdt = Temporal.ZonedDateTime.from("2025-06-15T10:30:00Z[UTC]");`))
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				b.Fatal(err)
			}
			fnScript, err := cx.ParseScript(nil, "bench.js", wtf8.String(`(function() { return `+tc.src+`; })`))
			if err != nil {
				b.Fatal(err)
			}
			fnVal, _, err := fnScript.ScriptEvaluation()
			if err != nil {
				b.Fatal(err)
			}
			fnObj := fnVal.Object()
			b.ReportAllocs()
			for b.Loop() {
				_ = cx.Call(fnObj, value.Undefined)
			}
		})
	}
}

func BenchmarkTemporalAllocOptimizations(b *testing.B) {
	for _, tc := range []struct {
		name  string
		setup string
		src   string
	}{
		{
			name:  "InstantEpochNsRoundTrip",
			setup: `var inst = Temporal.Instant.fromEpochNanoseconds(1700000000123456789n);`,
			src:   `Temporal.Instant.fromEpochNanoseconds(inst.epochNanoseconds)`,
		},
		{
			name:  "DurationTotal",
			setup: `var dur = Temporal.Duration.from({hours: 2, minutes: 30, seconds: 45});`,
			src:   `dur.total("hours")`,
		},
		{
			name:  "PlainDateFrom",
			setup: `var pdBag = {year: 2025, month: 6, day: 15};`,
			src:   `Temporal.PlainDate.from(pdBag)`,
		},
		{
			name:  "InstantToString",
			setup: `var inst = Temporal.Instant.fromEpochNanoseconds(1700000000123456789n);`,
			src:   `inst.toString()`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			if tc.setup != "" {
				setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(tc.setup))
				if err != nil {
					b.Fatal(err)
				}
				if _, _, err := setup.ScriptEvaluation(); err != nil {
					b.Fatal(err)
				}
			}
			fnScript, err := cx.ParseScript(nil, "bench.js", wtf8.String(`(function() { return `+tc.src+`; })`))
			if err != nil {
				b.Fatal(err)
			}
			fnVal, _, err := fnScript.ScriptEvaluation()
			if err != nil {
				b.Fatal(err)
			}
			fnObj := fnVal.Object()
			b.ReportAllocs()
			for b.Loop() {
				_ = cx.Call(fnObj, value.Undefined)
			}
		})
	}
}
