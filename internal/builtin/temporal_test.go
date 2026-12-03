// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/intl/calendar"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/temporal"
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
			setup, err := cx.ParseScript("setup.js", wtf8.String(`var zdt = Temporal.ZonedDateTime.from("2025-06-15T10:30:00Z[UTC]");`))
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				b.Fatal(err)
			}
			fnScript, err := cx.ParseScript("bench.js", wtf8.String(`(function() { return `+tc.src+`; })`))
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
				_ = cx.Call(fnObj, storage.Undefined)
			}
		})
	}
}

func TestTemporalPrepareCalendarFieldsOrder(t *testing.T) {
	temporal.SetCalendars(calendar.Temporal)
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	s, err := cx.ParseScript("order.js", wtf8.String(`
		function recordOrder(cal, fn) {
			const seen = [];
			const bag = new Proxy({year: 2025, month: 6, day: 15, hour: 10, minute: 30, timeZone: "UTC", calendar: cal}, {
				get(target, prop, receiver) {
					seen.push(String(prop));
					return Reflect.get(target, prop, receiver);
				},
			});
			fn(bag);
			return seen.join(",");
		}
		[
			recordOrder("iso8601", b => Temporal.PlainDateTime.from(b)),
			recordOrder("gregory", b => Temporal.PlainDateTime.from(b)),
			recordOrder("iso8601", b => Temporal.ZonedDateTime.from(b)),
			recordOrder("gregory", b => Temporal.ZonedDateTime.from(b)),
		].join("|");
	`))
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := s.ScriptEvaluation()
	if err != nil {
		t.Fatal(err)
	}
	want := "calendar,day,hour,microsecond,millisecond,minute,month,monthCode,nanosecond,second,year|" +
		"calendar,day,era,eraYear,hour,microsecond,millisecond,minute,month,monthCode,nanosecond,second,year|" +
		"calendar,day,hour,microsecond,millisecond,minute,month,monthCode,nanosecond,offset,second,timeZone,year|" +
		"calendar,day,era,eraYear,hour,microsecond,millisecond,minute,month,monthCode,nanosecond,offset,second,timeZone,year"
	if got := string(v.Str()); got != want {
		t.Errorf("field order:\ngot  %q\nwant %q", got, want)
	}
}
