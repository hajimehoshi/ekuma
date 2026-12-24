// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: Classes that a case-insensitive pattern repeats keep their own characters
---*/

// Neighboring classes are built from the same properties and match different characters.
const upper = "\u00C9", lower = "\u00E9", digit = "\u0661", han = "\u6F22";
for (const flags of ["iu", "iv"]) {
  const re = new RegExp("^" + "\\p{Lu}\\p{Nd}[\\p{Lu}][^\\p{Lu}][\\p{Lu}\\p{Nd}][^\\p{Lu}\\p{Nd}]".repeat(3) + "$", flags);
  const text = lower + digit + upper + digit + digit + han;
  assert.sameValue(re.test(text.repeat(3)), true, flags);
  assert.sameValue(re.test(text.repeat(2) + lower + digit + upper + digit + digit + lower), false, flags);
  assert.sameValue(re.test(text.repeat(2) + han + digit + upper + digit + digit + han), false, flags);
}

// Without the v flag, \P is complemented before it is closed over case equivalence. With the v
// flag, it is complemented after that.
assert.sameValue(/^\P{Lu}\P{Lu}\p{Lu}$/iu.test(upper + lower + lower), true);
assert.sameValue(/^\P{Lu}/iv.test(upper), false);
assert.sameValue(/^\P{Lu}\P{Lu}\p{Lu}$/iv.test(han + digit + lower), true);
