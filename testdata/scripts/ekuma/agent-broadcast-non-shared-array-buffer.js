// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "$262.agent.broadcast throws TypeError for missing or non-SharedArrayBuffer arguments"
---*/

assert.throws(TypeError, () => {
  $262.agent.broadcast();
});

assert.throws(TypeError, () => {
  $262.agent.broadcast({});
});

assert.throws(TypeError, () => {
  $262.agent.broadcast(new ArrayBuffer(4));
});

assert.sameValue($262.agent.broadcast(new SharedArrayBuffer(4)), undefined);
