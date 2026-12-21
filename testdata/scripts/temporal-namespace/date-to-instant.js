// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "date to instant"
flags: [noStrict]
---*/

const instant = new Date(0).toTemporalInstant();
assert.sameValue(instant instanceof Temporal.Instant, true);
assert.sameValue(instant.toLocaleString("en-US", {timeZone: "UTC"}), "1/1/1970, 12:00:00 AM");
