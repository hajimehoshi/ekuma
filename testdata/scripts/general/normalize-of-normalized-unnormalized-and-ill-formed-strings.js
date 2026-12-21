// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "normalize of normalized, unnormalized and ill-formed strings"
flags: [noStrict]
---*/

function check(s, nfc, nfd, nfkc) {
	assert.sameValue(s.normalize("NFC"), nfc);
	assert.sameValue(s.normalize("NFD"), nfd);
	assert.sameValue(s.normalize("NFKC"), nfkc);
}
check("é日", "é日", "e\u0301日", "é日");
check("e\u0301", "é", "e\u0301", "é");
check("\uD800e\u0301\uDC00", "\uD800é\uDC00", "\uD800e\u0301\uDC00", "\uD800é\uDC00");
check("ẛ\u0323", "ẛ\u0323", "ſ\u0323\u0307", "ṩ");
