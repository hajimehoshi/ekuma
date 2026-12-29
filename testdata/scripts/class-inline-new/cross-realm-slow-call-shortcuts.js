// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: Cross-realm prototype mutations invalidate warmed ReturnedProperty, SimpleNewWrapper, SimpleCtor, and ForwardCtor slow-call shortcuts.
---*/

const other = $262.createRealm();
const ForeignCtor = other.evalScript(`
	function ForeignCtor(x) {
		this.x = x;
	}
	ForeignCtor.prototype.kind = "initial";
	ForeignCtor;
`);
const foreignObj = other.evalScript(`({ own: 1 })`);
const foreignStr = other.evalScript(`new String("abc")`);

function readInherited(o) {
	return o.fromProto;
}

function readStringTag(s) {
	return s.strTag;
}

function wrapForeign(x) {
	return new ForeignCtor(x);
}

class LocalDerived extends ForeignCtor {
	constructor(x) {
		super(x);
	}
}

// Warm all four shortcut shapes before mutating cross-realm prototypes.
for (let i = 0; i < 20; i++) {
	assert.sameValue(readInherited(foreignObj), undefined);
	assert.sameValue(readStringTag(foreignStr), undefined);
	const w = wrapForeign(i);
	assert.sameValue(w.x, i);
	assert.sameValue(w.kind, "initial");
	assert.sameValue(w.fromProto, undefined);
	const direct = new ForeignCtor(i);
	assert.sameValue(direct.x, i);
	assert.sameValue(direct.kind, "initial");
	const derived = new LocalDerived(i);
	assert.sameValue(derived.x, i);
	assert.sameValue(derived.kind, "initial");
}

// Mutate prototypes in the foreign realm.
other.global.Object.prototype.fromProto = "mutated-obj-proto";
other.global.String.prototype.strTag = "mutated-str-proto";
ForeignCtor.prototype.kind = "mutated-ctor-proto";

for (let i = 0; i < 10; i++) {
	assert.sameValue(readInherited(foreignObj), "mutated-obj-proto");
	assert.sameValue(readStringTag(foreignStr), "mutated-str-proto");

	const w = wrapForeign(i);
	assert.sameValue(w.x, i);
	assert.sameValue(w.kind, "mutated-ctor-proto");
	assert.sameValue(w.fromProto, "mutated-obj-proto");

	const direct = new ForeignCtor(i);
	assert.sameValue(direct.x, i);
	assert.sameValue(direct.kind, "mutated-ctor-proto");
	assert.sameValue(direct.fromProto, "mutated-obj-proto");

	const derived = new LocalDerived(i);
	assert.sameValue(derived.x, i);
	assert.sameValue(derived.kind, "mutated-ctor-proto");
	assert.sameValue(derived.fromProto, "mutated-obj-proto");
}

// Replace ForeignCtor.prototype completely and verify SimpleNewWrapper / SimpleCtor / ForwardCtor.
ForeignCtor.prototype = {
	kind: "replaced-proto",
};

for (let i = 0; i < 10; i++) {
	const w = wrapForeign(i);
	assert.sameValue(w.x, i);
	assert.sameValue(w.kind, "replaced-proto");
	assert.sameValue(w.fromProto, undefined);

	const direct = new ForeignCtor(i);
	assert.sameValue(direct.x, i);
	assert.sameValue(direct.kind, "replaced-proto");

	const derived = new LocalDerived(i);
	assert.sameValue(derived.x, i);
	assert.sameValue(derived.kind, "mutated-ctor-proto");
}
