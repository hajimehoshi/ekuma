// CreateDataProperty on non-extensible or frozen-length dense arrays must
// refuse the definition (throwing TypeError via CreateDataPropertyOrThrow)
// rather than failing with a RangeError.

class NonExtensibleSpeciesArray extends Array {
  static get [Symbol.species]() {
    return function () {
      const a = [];
      Object.preventExtensions(a);
      return a;
    };
  }
}

assert.throws(TypeError, () => NonExtensibleSpeciesArray.of(1).map((x) => x));

class FrozenLengthSpeciesArray extends Array {
  static get [Symbol.species]() {
    return function () {
      const a = [];
      Object.defineProperty(a, "length", { writable: false });
      return a;
    };
  }
}

assert.throws(TypeError, () => FrozenLengthSpeciesArray.of(1).map((x) => x));

const nonExt = [1, 2];
Object.preventExtensions(nonExt);
assert.sameValue(Reflect.defineProperty(nonExt, 2, { value: 3, writable: true, enumerable: true, configurable: true }), false);

const frozenLen = [1, 2];
Object.defineProperty(frozenLen, "length", { writable: false });
assert.sameValue(Reflect.defineProperty(frozenLen, 2, { value: 3, writable: true, enumerable: true, configurable: true }), false);
