// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "The stack message preserves a lone surrogate"
---*/

assert.sameValue(new Error("\uD800").stack.charCodeAt(7), 0xd800);
