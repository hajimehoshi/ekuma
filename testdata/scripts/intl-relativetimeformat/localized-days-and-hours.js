// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Relative time uses named days and the requested numbering system"
---*/

assert.sameValue(new Intl.RelativeTimeFormat("ja", {numeric: "auto"}).format(-1, "day"), "昨日");
assert.sameValue(new Intl.RelativeTimeFormat("ar-u-nu-arab").format(3, "hours"), "خلال ٣ ساعات");
