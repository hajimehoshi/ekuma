// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Conjunctions and disjunctions depend on the following word"
---*/

assert.sameValue(new Intl.ListFormat("es").format(["agua", "iglesia"]), "agua e iglesia");
const disjunction = new Intl.ListFormat("es", {type: "disjunction"});
assert.sameValue(disjunction.format(["siete", "ocho"]), "siete u ocho");
assert.sameValue(new Intl.ListFormat("he").format(["שלום", "abc"]), "שלום ו-abc");
