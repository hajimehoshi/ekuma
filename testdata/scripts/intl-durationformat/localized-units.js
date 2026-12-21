// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Duration formatting uses localized units and time separators"
---*/

const arabic = new Intl.DurationFormat("ar", {style: "long"});
assert.sameValue(arabic.format({years: 1, months: 2}), "سنة وشهران");
const time = {hours: 1, minutes: 2, seconds: 3};
assert.sameValue(new Intl.DurationFormat("sr", {style: "digital"}).format(time), "1.02.03");
const french = new Intl.DurationFormat("fr", {style: "long"});
assert.sameValue(french.format(time), "1\u00a0heure, 2 minutes et 3\u00a0secondes");
assert.sameValue(Temporal.Duration.from("PT1H30M").toLocaleString("de", {style: "long"}), "1 Stunde, 30 Minuten");
