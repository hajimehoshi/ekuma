// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "match results made in turn by two realms get the properties and the Array.prototype of the realm of exec"
flags: [noStrict]
---*/

var other = $262.createRealm().global;
function check(g, flags) {
	const m = g.RegExp.prototype.exec.call(new g.RegExp("(?<x>b)", flags), "ab");
	assert.sameValue(Object.getPrototypeOf(m), g.Array.prototype);
	const keys = ["0", "1", "index", "input", "groups"];
	if (flags === "d") keys.push("indices");
	assert.compareArray(Object.keys(m), keys);
}
check(globalThis, "");
check(other, "");
check(globalThis, "d");
check(other, "d");
check(globalThis, "");
