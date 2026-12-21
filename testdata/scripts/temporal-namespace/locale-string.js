// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Temporal dates and zoned date-times use the requested locale and time zone"
---*/

assert.sameValue(new Temporal.PlainDate(2024, 3, 1).toLocaleString("de"), "1.3.2024");
const paris = Temporal.ZonedDateTime.from("2024-03-01T10:00[Europe/Paris]");
assert.sameValue(paris.toLocaleString("en-US"), "3/1/2024, 10:00:00 AM GMT+1");
