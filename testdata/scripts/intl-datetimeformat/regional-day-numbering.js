// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A regional date style clears inherited day numbering for the Chinese calendar"
---*/

const format = new Intl.DateTimeFormat("zh-Hant-MO", {
	calendar: "chinese",
	dateStyle: "long",
	timeZone: "UTC",
});
const day = format.formatToParts(Date.UTC(2020, 4, 23)).find(part => part.type === "day");
assert.sameValue(day.value, "1");
