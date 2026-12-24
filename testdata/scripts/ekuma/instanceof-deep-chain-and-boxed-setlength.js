// Deep prototype chains (> 32 hops) and boxed array length truncations (>= 1024)
// must preserve exact semantics across execFast and slow-path fallbacks.

function Base() {}
function Other() {}

let deepMatch = new Base();
let deepMiss = {};
for (let i = 0; i < 40; i++) {
  deepMatch = Object.create(deepMatch);
  deepMiss = Object.create(deepMiss);
}

function checkLocal(x, c) {
  return x instanceof c;
}
function checkGlobal(x) {
  return x instanceof Base;
}

// Warm the inline caches with shallow objects first.
assert.sameValue(checkLocal(new Base(), Base), true);
assert.sameValue(checkGlobal(new Base()), true);

// Deep chains exceeding execFast's inline hop cap.
assert.sameValue(checkLocal(deepMatch, Base), true);
assert.sameValue(checkLocal(deepMiss, Base), false);
assert.sameValue(checkLocal(deepMatch, Other), false);
assert.sameValue(checkGlobal(deepMatch), true);
assert.sameValue(checkGlobal(deepMiss), false);

// Proxy placed beyond hop 32 must still trigger its getPrototypeOf trap.
let proxyHits = 0;
let chain = new Proxy(new Base(), {
  getPrototypeOf(target) {
    proxyHits++;
    return Reflect.getPrototypeOf(target);
  },
});
for (let i = 0; i < 35; i++) {
  chain = Object.create(chain);
}
assert.sameValue(checkGlobal(chain), true);
assert.sameValue(proxyHits, 1);

// Boxed array truncation across and above poll.WorkThreshold (1024).
const a = [];
for (let i = 0; i < 2050; i++) {
  a.push({ i });
}
a.length = 1000;
assert.sameValue(a.length, 1000);
assert.sameValue(a[999].i, 999);
assert.sameValue(a[1000], undefined);
assert.sameValue(1000 in a, false);
