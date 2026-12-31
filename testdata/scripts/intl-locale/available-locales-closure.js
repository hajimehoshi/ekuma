// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Available locales include missing language prefixes (bal, suz) and language-region forms (bal-PK, ku-IQ, suz-NP) per ECMA-402"
---*/

for (const matcher of ["lookup", "best fit"]) {
	for (const tag of ["bal", "bal-PK", "ku-IQ", "suz", "suz-NP"]) {
		assert.compareArray(
			Intl.NumberFormat.supportedLocalesOf([tag], {localeMatcher: matcher}),
			[tag],
			"supportedLocalesOf " + tag + " (" + matcher + ")"
		);
		assert.sameValue(
			new Intl.NumberFormat(tag, {localeMatcher: matcher}).resolvedOptions().locale,
			tag,
			"resolvedOptions " + tag + " (" + matcher + ")"
		);
	}
}
