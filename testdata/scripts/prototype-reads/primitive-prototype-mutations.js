// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Primitive property reads invalidate inline caches on mutations to any primitive prototype"
---*/

function testPrimitiveProto(proto, sample) {
	function read(v) {
		return v.primCacheTest;
	}

	assert.sameValue(read(sample), undefined);
	assert.sameValue(read(sample), undefined);

	proto.primCacheTest = 1;
	assert.sameValue(read(sample), 1);
	assert.sameValue(read(sample), 1);

	Object.defineProperty(proto, "primCacheTest", {
		configurable: true,
		get() { return 2; }
	});
	assert.sameValue(read(sample), 2);
	assert.sameValue(read(sample), 2);

	delete proto.primCacheTest;
	assert.sameValue(read(sample), undefined);
	assert.sameValue(read(sample), undefined);
}

testPrimitiveProto(String.prototype, "hello");
testPrimitiveProto(Number.prototype, 42);
testPrimitiveProto(Boolean.prototype, true);
testPrimitiveProto(Symbol.prototype, Symbol("s"));
testPrimitiveProto(BigInt.prototype, 123n);
