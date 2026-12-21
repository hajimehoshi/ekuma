// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "RegExp results retain independent captures and indices"
flags: [noStrict]
---*/

const re = new RegExp("(?<first>a)" + "(a)".repeat(16 - 1) + "(z)?", "dg");
const input = "a".repeat(16);
const first = re.exec(input);
re.lastIndex = 0;
const second = re.exec(input);
second[1] = "changed";
second.indices[1][0] = 99;
first.push("tail");
first.indices.push([7, 8]);
for (let i = 0; i < 10; i++) first["extra" + i] = i;
assert.sameValue(first[0] === input, true);
assert.sameValue(first[1], "a");
assert.sameValue(first[16 + 1] === undefined, true);
assert.sameValue(first.at(-1), "tail");
assert.sameValue(first.index, 0);
assert.sameValue(first.input === input, true);
assert.sameValue(first.groups.first, "a");
assert.compareArray(first.indices[1], [0, 1]);
assert.sameValue(first.indices.groups.first === first.indices[1], true);
assert.sameValue(first.indices[16 + 1] === undefined, true);
assert.compareArray(first.indices.at(-1), [7, 8]);
