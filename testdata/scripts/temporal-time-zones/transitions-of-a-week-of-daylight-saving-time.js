// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "The transitions of America/Boa_Vista, which observed daylight saving time for one week in October 2000"
---*/

function transition(instant, direction) {
	const z = Temporal.Instant.from(instant).toZonedDateTimeISO("America/Boa_Vista");
	const change = z.getTimeZoneTransition(direction);
	return change && change.toInstant();
}
assert.sameValue(transition("2000-10-01T00:00Z", "next").equals("2000-10-08T04:00:00Z"), true, "the next transition");
assert.sameValue(transition("2000-10-20T00:00Z", "previous").equals("2000-10-15T03:00:00Z"), true, "the previous transition");
assert.sameValue(Temporal.ZonedDateTime.from("2000-10-08T12:00[America/Boa_Vista]").toInstant().equals("2000-10-08T15:00:00Z"), true, "local noon");
