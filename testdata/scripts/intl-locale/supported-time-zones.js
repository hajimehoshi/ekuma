// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Every time zone reported for a region is supported by Intl"
---*/

const supported = new Set(Intl.supportedValuesOf("timeZone"));
for (const region of ["CL", "MX", "UA", "US", "ZZ"]) {
	for (const zone of new Intl.Locale("en-" + region).getTimeZones()) {
		assert.sameValue(supported.has(zone), true, zone);
	}
}
