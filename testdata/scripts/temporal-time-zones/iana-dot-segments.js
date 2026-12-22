// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "RFC 9557 rejects '.' and '..' IANA time zone name segments while allowing other dot-containing segments"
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

const invalidSegments = [
  "[.]",
  "[..]",
  "[./a]",
  "[a/..]",
  "[a/./b]",
];

for (const { name, from, base } of types) {
  for (const tz of invalidSegments) {
    assert.throws(RangeError, () => from(base + tz), `${name}.from(${base + tz})`);
  }
}

// Critical flag with '.' or '..' segments must also be rejected.
for (const tz of ["[!.]", "[!..]", "[!./a]", "[!a/..]"]) {
  assert.throws(RangeError, () => Temporal.PlainDate.from("2020-01-01" + tz), `PlainDate.from critical ${tz}`);
  assert.throws(RangeError, () => Temporal.ZonedDateTime.from("2020-01-01T00:00:00Z" + tz), `ZonedDateTime.from critical ${tz}`);
}

// Syntactically valid dot-containing segments are accepted at parse time on non-ZonedDateTime types,
// and rejected only during time zone lookup on ZonedDateTime.
const validDotSegments = [
  "[...]",
  "[.a]",
  "[..a]",
  "[a/...]",
  "[a/.b]",
];

for (const { name, from, base } of types) {
  for (const tz of validDotSegments) {
    if (name === "ZonedDateTime") {
      assert.throws(RangeError, () => from(base + tz), `${name}.from(${base + tz}) unknown zone`);
    } else {
      assert.sameValue(typeof from(base + tz), "object", `${name}.from(${base + tz})`);
    }
  }
}
