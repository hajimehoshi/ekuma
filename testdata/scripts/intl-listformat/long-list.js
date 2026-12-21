// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A long English list includes every element and separator"
---*/

assert.sameValue(new Intl.ListFormat("en").format(Array(100000).fill("a")).length, 300002);
