// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Base64 and hex round trips preserve bytes and return transferable empty buffers"
---*/

for (const bytes of [Uint8Array.fromBase64(""), Uint8Array.fromHex("")]) {
	assert.sameValue(bytes.length, 0);
	assert.sameValue(bytes.buffer.byteLength, 0);
	assert.sameValue(bytes.buffer.detached, false);
	assert.sameValue(bytes.buffer.transfer().byteLength, 0);
	assert.sameValue(bytes.buffer.detached, true);
}

for (const n of [0, 1, 2, 3, 7, 16, 128, 129, 191, 192, 193, 300]) {
	const bytes = new Uint8Array(n);
	for (let i = 0; i < n; i++) bytes[i] = (i * 37 + 251) & 0xff;
	for (const options of [
		{},
		{alphabet: "base64", omitPadding: true},
		{alphabet: "base64url", omitPadding: false},
		{alphabet: "base64url", omitPadding: true},
	]) {
		const encoded = bytes.toBase64(options);
		if (options.omitPadding) assert.sameValue(encoded.includes("="), false);
		assert.compareArray(Uint8Array.fromBase64(encoded, {alphabet: options.alphabet}), bytes);
	}
	const hex = bytes.toHex();
	assert.sameValue(hex.length, n * 2);
	assert.compareArray(Uint8Array.fromHex(hex), bytes);
}
