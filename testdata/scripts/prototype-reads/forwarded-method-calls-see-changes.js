// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: >
  A method that returns the result of a method of a property of this sees changes to the property,
  the method, and the arguments after calls of the same site.
---*/

function List(items) {
  this.items = items;
}
List.prototype.size = function () { return this.items.length; };
List.prototype.at = function (i, j) { return this.items[i]; };
List.prototype.second = function (i, j) { return this.items[j]; };
List.prototype.all = function () { return this.items; };

function View(list) {
  this.list = list;
}
View.prototype.size = function () { return this.list.size(); };
View.prototype.at = function (i) { return this.list.at(i); };
View.prototype.second = function (i) { return this.list.second(i); };
View.prototype.all = function () { return this.list.all(); };

function sizeOf(v) { return v.size(); }
function atOf(v, i) { return v.at(i); }
function secondOf(v) { return v.second(0, 1); }
function allOf(v) { return v.all(); }

var items = [1, "two", 3.5];
var view = new View(new List(items));
for (var i = 0; i < 5; i++) {
  assert.sameValue(sizeOf(view), 3);
  assert.sameValue(atOf(view, 1), "two");
  assert.sameValue(atOf(view, 7), undefined);
  assert.sameValue(view.at(), undefined, "missing argument");
  assert.sameValue(secondOf(view), undefined, "an argument that is not forwarded");
  assert.sameValue(allOf(view), items);
}

// The array is replaced by an object that is not an array.
view.list.items = { length: "long", 1: "one" };
assert.sameValue(sizeOf(view), "long");
assert.sameValue(atOf(view, 1), "one");
view.list.items = items;
assert.sameValue(sizeOf(view), 3);

// A view of a view forwards twice, and a method that needs a frame gets one.
var outer = new View(view);
for (var i = 0; i < 5; i++) {
  assert.sameValue(sizeOf(outer), 3);
  assert.sameValue(atOf(outer, 2), 3.5);
}
var counter = {
  calls: 0,
  size: function () { this.calls++; return this.calls; },
};
var counted = new View(counter);
for (var i = 1; i <= 5; i++) {
  assert.sameValue(sizeOf(counted), i);
  assert.sameValue(sizeOf(view), 3);
}

// The method changes on the prototype and then on the object.
List.prototype.at = function (i) { return "prototype " + i; };
assert.sameValue(atOf(view, 1), "prototype 1");
view.list.at = function () { return this.items; };
assert.sameValue(atOf(view, 1), items);

// An accessor replaces the property that holds the object.
var reads = 0;
Object.defineProperty(view, "list", {
  get: function () { reads++; return { size: function () { return -1; } }; },
});
assert.sameValue(sizeOf(view), -1);
assert.sameValue(reads, 1);

// The object has no such method, or is missing.
assert.throws(TypeError, function () { sizeOf(new View({})); });
assert.throws(TypeError, function () { sizeOf(new View(undefined)); });
