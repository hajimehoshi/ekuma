// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Strings that all VMs share read String.prototype and Object.prototype of the realm whose code reads them"
---*/

const other = $262.createRealm();
String.prototype.realmName = "main";
String.prototype.toRealmName = function () { return "main"; };
other.evalScript('String.prototype.realmName = "other";');
other.evalScript('String.prototype.toRealmName = function () { return "other"; };');

const readHere = (s) => s.realmName;
const callHere = (s) => s.toRealmName();
const chainHere = (o) => o.s.realmName;
const missHere = (s) => s.realmOnly;
const readThere = other.evalScript("(s) => s.realmName");
const callThere = other.evalScript("(s) => s.toRealmName()");
const chainThere = other.evalScript("(o) => o.s.realmName");
const missThere = other.evalScript("(s) => s.realmOnly");

// The empty string, one-character strings, common keys and typeof results are shared by all VMs.
// The others belong to a realm, so the same sites see both kinds.
const strings = ["", "a", "0", "length", "constructor", typeof 1, "ab", "a longer string", other.evalScript('"o" + "k"')];
for (let i = 0; i < 3; i++) {
	for (const s of strings) {
		assert.sameValue(readHere(s), "main", "[" + s + "]");
		assert.sameValue(callHere(s), "main", "[" + s + "]");
		assert.sameValue(chainHere({ s }), "main", "[" + s + "]");
		assert.sameValue(missHere(s), undefined, "[" + s + "]");
		assert.sameValue(readThere(s), "other", "[" + s + "]");
		assert.sameValue(callThere(s), "other", "[" + s + "]");
		assert.sameValue(chainThere({ s }), "other", "[" + s + "]");
		assert.sameValue(missThere(s), undefined, "[" + s + "]");
	}
}

// A miss is remembered for each realm on its own.
other.global.Object.prototype.realmOnly = "other";
for (const s of strings) {
	assert.sameValue(missHere(s), undefined, "[" + s + "]");
	assert.sameValue(missThere(s), "other", "[" + s + "]");
}

delete String.prototype.realmName;
delete String.prototype.toRealmName;
