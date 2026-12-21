// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "template literal and tagged template"
flags: [noStrict]
---*/

function tag(s, ...v) {
	assert.compareArray(s.raw, ["x", "y", "z"]);
	assert.compareArray(v, [1, 2]);
}
assert.sameValue(`a${1 + 1}b`, "a2b");
tag`x${1}y${2}z`;
