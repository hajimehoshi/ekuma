// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Date.parse and new Date accept legacy hyphenated month dates, two-part slash dates with year, three-digit legacy offsets, and space-separated date-time strings with legacy zones"
---*/

for (const [input, want] of [
  // Space-separated date-time with legacy time zones and offsets.
  ["1979-01-11 08:00 GMT", Date.UTC(1979, 0, 11, 8, 0, 0)],
  ["2005-05-05 05:05:05 GMT", Date.UTC(2005, 4, 5, 5, 5, 5)],
  ["2005-05-05 05:05:05 UT", Date.UTC(2005, 4, 5, 5, 5, 5)],
  ["2005-05-05 05:05:05 UTC-05:00", Date.UTC(2005, 4, 5, 10, 5, 5)],
  ["2005-05-05 05:05:05 GMT-123", Date.UTC(2005, 4, 5, 6, 28, 5)],
  ["2005-05-05 05:05:05 PST", Date.UTC(2005, 4, 5, 13, 5, 5)],
  ["2005-05-05 05:05:05 +0900", Date.UTC(2005, 4, 4, 20, 5, 5)],

  // Three-digit legacy numeric UTC offsets.
  ["2016/01/02 10:00 GMT-123", Date.UTC(2016, 0, 2, 11, 23, 0)],
  ["Sat, 01-Jan-2000 08:00:00 GMT+000", Date.UTC(2000, 0, 1, 8, 0, 0)],

  // Hyphenated month dates (RFC 850 / HTTP-date forms).
  ["Sat, 01-Jan-2000 08:00:00 UT", Date.UTC(2000, 0, 1, 8, 0, 0)],
  ["Saturday, 01-Jan-00 08:00:00 UT", Date.UTC(2000, 0, 1, 8, 0, 0)],
  ["Sat, 01-Jan-2000 08:00 PM UT", Date.UTC(2000, 0, 1, 20, 0, 0)],
  ["Sat, 01-Jan-2000 PST", Date.UTC(2000, 0, 1, 8, 0, 0)],
  ["Jan-01-2000 08:00:00 UT", Date.UTC(2000, 0, 1, 8, 0, 0)],
  ["2000-Jan-01 08:00:00 UT", Date.UTC(2000, 0, 1, 8, 0, 0)],

  // Two-part slash dates with separate year.
  ["Sat, 01/01 2000 08:00:00 UT", Date.UTC(2000, 0, 1, 8, 0, 0)],
  ["01/01 00 08:00 UT", Date.UTC(2000, 0, 1, 8, 0, 0)],

  // Space-separated negative year remains distinct from hyphenated date separator.
  ["1 January -1 UTC", Date.parse("-000001-01-01T00:00:00.000Z")],
]) {
  assert.sameValue(Date.parse(input), want, `Date.parse(${input})`);
  assert.sameValue(new Date(input).getTime(), want, `new Date(${input})`);
}

for (const invalid of [
  // Strict ISO 'T' form does not accept trailing space + zone.
  "2005-05-05T05:05:05 GMT",
  "2005-05-05 05:05:05 ",
  "2005-05-05 05:05:05 GMT ",
  "2005-05-05 05:05:05 EST+0500",
  "2005-05-05 05:05:05 GMT-160",

  // Invalid legacy offset widths and out-of-range minutes.
  "2016/01/02 10:00 GMT-160",
  "2016/01/02 10:00 GMT-08000",

  // Invalid hyphenated month dates.
  "01-Jan--2000",
  "-1-Jan-2000",
  "01-Jan-2000-",
  "01-Jan-2000 08:00:00 GMT garbage",

  // Incomplete or extra-number slash dates.
  "01/01",
  "01/01/",
  "01/01 2000 2001",
  "13/01 2000",
  "01/32 2000",
]) {
  assert.sameValue(Number.isNaN(Date.parse(invalid)), true, `Date.parse(${invalid})`);
  assert.sameValue(Number.isNaN(new Date(invalid).getTime()), true, `new Date(${invalid})`);
}
