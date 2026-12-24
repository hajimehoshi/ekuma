// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: A constructor site that already ran follows a replacement of the prototype property
---*/

const prototypes = {
  setter: () => ({ set x(v) { this.stored = v; } }),
  getter: () => ({ get x() { return 9; } }),
  readOnly: () => Object.defineProperty({}, "x", { value: 9 }),
  frozen: () => Object.freeze({ x: 9 }),
  proxy: () => Object.create(new Proxy({}, {
    set(target, key, value, receiver) {
      return Reflect.defineProperty(receiver, "stored", { value });
    },
  })),
  plain: () => ({}),
};

// The number of earlier calls decides which of the site's caches are filled.
for (const warm of [0, 1, 2, 3]) {
  for (const name of Object.keys(prototypes)) {
    // A new function has a new site.
    const [Point, make] = new Function(`
      function Point(x) { this.x = x; }
      return [Point, x => new Point(x)];
    `)();
    for (let i = 0; i < warm; i++) {
      assert.sameValue(make(i).x, i);
    }
    const prototype = Point.prototype = prototypes[name]();
    for (let i = 0; i < 3; i++) {
      const p = make(i);
      assert.sameValue(Object.getPrototypeOf(p), prototype, `${name}, ${warm} earlier calls, call ${i}`);
      assert.sameValue(Object.hasOwn(p, "x"), name === "plain");
      const stored = name === "setter" || name === "proxy" ? i : undefined;
      assert.sameValue(p.stored, stored);
    }
    // The site serves the original kind of prototype again.
    const restored = Point.prototype = {};
    for (let i = 0; i < 3; i++) {
      assert.sameValue(Object.getPrototypeOf(make(i)), restored);
    }
  }
}

// In strict mode, the assignment to a read-only property throws every time.
function Strict(x) { "use strict"; this.x = x; }
const makeStrict = x => new Strict(x);
makeStrict(0);
makeStrict(1);
Strict.prototype = Object.freeze({ x: 9 });
for (let i = 0; i < 3; i++) {
  assert.throws(TypeError, () => makeStrict(i));
}
