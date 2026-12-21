// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Base64 methods observe option defaults, access order and invalid options"
---*/

const bytes = new Uint8Array([72, 101, 108, 108, 111, 251, 255]);
const encoded = bytes.toBase64();
const target = new Uint8Array(bytes.length);
const result = target.setFromBase64(encoded);
assert.compareArray(Uint8Array.fromBase64(encoded), bytes);
for (const options of [undefined, {}]) {
	assert.sameValue(bytes.toBase64(options), encoded);
	assert.compareArray(Uint8Array.fromBase64(encoded, options), bytes);
	const next = target.setFromBase64(encoded, options);
	assert.sameValue(next.read, result.read);
	assert.sameValue(next.written, result.written);
}

const methods = [
	[options => bytes.toBase64(options), "omitPadding"],
	[options => Uint8Array.fromBase64(encoded, options), "lastChunkHandling"],
	[options => target.setFromBase64(encoded, options), "lastChunkHandling"],
];

let hits = 0;
const keys = ["alphabet", "omitPadding", "lastChunkHandling"];
for (const key of keys) {
	Object.defineProperty(Object.prototype, key, {
		configurable: true,
		get() { hits++; },
	});
}
try {
	bytes.toBase64();
	Uint8Array.fromBase64(encoded);
	target.setFromBase64(encoded);
	for (const [method] of methods) method(undefined);
	assert.sameValue(hits, 0);
	for (const [method] of methods) method({});
	assert.sameValue(hits, 6);
} finally {
	for (const key of keys) delete Object.prototype[key];
}

for (const [method, secondKey] of methods) {
	const seen = [];
	method(new Proxy({}, {
		get(target, key) { seen.push(key); },
	}));
	assert.compareArray(seen, ["alphabet", secondKey]);
	for (const bad of [null, true, 123, "base64", Symbol()]) {
		assert.throws(TypeError, () => method(bad));
	}
}
assert.throws(TypeError, () => bytes.toBase64({alphabet: "invalid"}));
assert.throws(TypeError, () => Uint8Array.fromBase64(encoded, {alphabet: "invalid"}));
assert.throws(TypeError, () => Uint8Array.fromBase64(encoded, {lastChunkHandling: "invalid"}));
assert.throws(TypeError, () => target.setFromBase64(encoded, {lastChunkHandling: "invalid"}));
