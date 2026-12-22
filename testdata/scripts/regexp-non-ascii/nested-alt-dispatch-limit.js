// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "nested alternations with overlapping lead bytes compile within limits and match accurately"
---*/

function hex2(n) {
  return (n < 16 ? "0" : "") + n.toString(16);
}

function amp(k, sub) {
  var parts = [];
  for (var i = 0; i < k; i++) {
    parts.push("\\x" + hex2(i) + "!");
  }
  parts.push("[\\x00-\\x" + hex2(k - 1) + "]" + sub);
  return "(?:" + parts.join("|") + ")";
}

var leaf = "(?:xy|zw)".repeat(10) + "END";
var re = new RegExp(amp(64, amp(64, leaf)));

var body = "xy".repeat(10) + "END";
assert.sameValue(re.exec("  " + body)[0], "  " + body);
assert.sameValue(re.exec("\x05!")[0], "\x05!");
assert.sameValue(re.exec("\x05\x06!")[0], "\x05\x06!");
assert.sameValue(re.exec("  nope"), null);
