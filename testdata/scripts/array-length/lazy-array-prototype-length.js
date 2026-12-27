// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Reading Array.prototype.length before materializing Array.prototype succeeds"
flags: [noRepeat]
noRepeatReason: "must read Array.prototype.length before Array.prototype is materialized"
---*/

function getLen(x) {
	return x.length;
}

const ap = Object.getPrototypeOf([]);
assert.sameValue(ap.length, 0);
assert.sameValue(getLen(ap), 0);
