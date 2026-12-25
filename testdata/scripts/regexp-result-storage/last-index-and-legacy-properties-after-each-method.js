// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "match, replace, replaceAll, exec, test, search and split return their results, and leave lastIndex and the legacy properties of RegExp as the last match does"
---*/

assert.compareArray((function() {
	const r = /([a-z]+)(\d+)/g;
	const m = "a1 b22 c333".match(r);
	return [m, r.lastIndex, RegExp.$1, RegExp.$2, RegExp.lastMatch, RegExp.leftContext, RegExp.rightContext];
})().flat(), [
	"a1", "b22", "c333",
	0, "c", "333", "c333", "a1 b22 ", "",
]);

assert.compareArray((function() {
	const r = /ab/y;
	r.lastIndex = 2;
	const m1 = "xxab".match(r);
	const li1 = r.lastIndex;
	const m2 = "xxab".match(r);
	return [m1 ? m1[0] : null, li1, m2, r.lastIndex];
})().flat(), [
	"ab", 4, null, 0,
]);

assert.compareArray((function() {
	const r1 = /(a)(b)(c)(d)(e)(f)(g)(h)(i)(j)/g;
	const s1 = "0abcdefghij1".replace(r1, "$$|$&|$`|$'|$1|$9|$10|$11|$0|$x");
	const r2 = /(?<first>[a-z]+)-(?<second>\d+)/g;
	const s2 = "foo-12 bar-34".replace(r2, "$<second>:$<first>:$<missing>:$<unclosed");
	return [s1, s2, RegExp.$1, RegExp.$2, r1.lastIndex, r2.lastIndex];
})().flat(), [
	"0$|abcdefghij|0|1|a|i|j|a1|$0|$x1", "12:foo::$<unclosed 34:bar::$<unclosed", "bar", "34", 0, 0,
]);

assert.compareArray((function() {
	const r = /a*/g;
	const s = "bab".replace(r, "[$&]");
	const r2 = /foo/g;
	const s2 = "foo bar foo".replace(r2, "baz");
	return [s, s2, r.lastIndex, r2.lastIndex, RegExp.lastMatch];
})().flat(), [
	"[]b[a][]b[]", "baz bar baz", 0, 0, "foo",
]);

assert.compareArray((function() {
	const r = /(\w+)=(\d+)/g;
	const e1 = r.exec("a=1 b=2");
	const li1 = r.lastIndex;
	const t1 = r.test("a=1 b=2");
	const li2 = r.lastIndex;
	const srch = "hello world".search(/wor/);
	const sp = "a1b22c333d".split(/(\d+)/, 5);
	return [e1 ? [e1[0], e1[1], e1[2], e1.index] : null, li1, t1, li2, srch, sp, RegExp.$1, RegExp.$2];
})().flat(), [
	"a=1", "a", "1", 0,
	3, true, 7, 6,
	"a", "1", "b", "22", "c",
	"333", "",
]);

assert.compareArray((function() {
	const r = /([a-z]+)(\d+)/g;
	const s = "a1-b22-c333".replaceAll(r, "[$2:$1]");
	const r2 = /(?<k>[a-z]+)=(?<v>\d+)/g;
	const s2 = "x=10 y=20".replaceAll(r2, "$<v>/$<k>");
	return [s, s2, r.lastIndex, r2.lastIndex, RegExp.$1, RegExp.$2, RegExp.lastMatch];
})().flat(), [
	"[1:a]-[22:b]-[333:c]", "10/x 20/y", 0, 0, "y", "20", "y=20",
]);
