// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "labelled continue"
flags: [noStrict]
---*/

var visited = [];
a: for (var i = 0; i < 3; i++) {
	for (var j = 0; j < 3; j++) {
		if (j == 1) continue a;
		visited.push(i, j);
	}
}
assert.compareArray(visited, [0, 0, 1, 0, 2, 0]);
