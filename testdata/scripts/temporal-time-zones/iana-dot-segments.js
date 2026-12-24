// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "TimeZoneIANANameComponent allows components that consist of dots or start with one"
---*/

const types = [
  { name: "PlainDate", from: Temporal.PlainDate.from, base: "2020-01-01" },
  { name: "PlainTime", from: Temporal.PlainTime.from, base: "12:34:56" },
  { name: "PlainDateTime", from: Temporal.PlainDateTime.from, base: "2020-01-01T12:34:56" },
  { name: "PlainMonthDay", from: Temporal.PlainMonthDay.from, base: "01-01" },
  { name: "PlainYearMonth", from: Temporal.PlainYearMonth.from, base: "2020-01" },
  { name: "Instant", from: Temporal.Instant.from, base: "2020-01-01T00:00:00Z" },
  { name: "ZonedDateTime", from: Temporal.ZonedDateTime.from, base: "2020-01-01T00:00:00Z" },
];

const dotSegments = [
  "[.]",
  "[..]",
  "[...]",
  "[!..]",
  "[./a]",
  "[a/..]",
  "[a/./b]",
  "[.a]",
  "[a/.b]",
];

// A dot is a TZLeadingChar. The annotation is accepted at parse time and names no time zone, which
// only ZonedDateTime looks up.
for (const { name, from, base } of types) {
  for (const tz of dotSegments) {
    if (name === "ZonedDateTime") {
      assert.throws(RangeError, () => from(base + tz), `${name}.from(${base + tz}) unknown zone`);
    } else {
      assert.sameValue(typeof from(base + tz), "object", `${name}.from(${base + tz})`);
    }
  }
}
