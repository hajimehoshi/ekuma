// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl

import (
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/intl/list"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// listFormatData holds the internal slots of an Intl.ListFormat object.
type listFormatData struct {
	locale string
	typ    string
	style  string
	f      *list.Formatter
}

// getOptionsObject implements GetOptionsObject, returning nil when v is undefined.
func getOptionsObject(cx *engine.ExecutionContext, v storage.Value, name string) *storage.Object {
	switch {
	case v.IsUndefined():
		return nil
	case v.IsObject():
		return v.Object()
	}
	cx.ThrowTypeError("the options of " + name + " must be an object")
	return nil
}

// newListFormat implements the Intl.ListFormat constructor.
func newListFormat(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	nt := cx.GetNewTarget()
	if nt == nil {
		cx.ThrowTypeError("constructor Intl.ListFormat requires 'new'")
	}
	proto := cx.GetPrototypeFromConstructor(nt, storage.IntrinsicIntlListFormatPrototype)
	requested := canonicalizeLocaleList(cx, arg(args, 0))
	options := getOptionsObject(cx, arg(args, 1), "Intl.ListFormat")
	bestFit := localeMatcher(cx, options)
	res := locale.ResolveLocalePolled(requested, defaultLocale(cx), bestFit, nil, cx.Poll)
	lf := &listFormatData{
		locale: res.Locale,
		typ:    getStringOption(cx, options, "type", "conjunction", "conjunction", "disjunction", "unit"),
		style:  getStringOption(cx, options, "style", "long", "long", "short", "narrow"),
	}
	lf.f = list.NewFormatter(res.DataLocale, lf.typ, lf.style)
	return storage.ObjectValue(cx.NewIntlObject(proto, lf))
}

// thisListFormat implements RequireInternalSlot for an Intl.ListFormat.
func thisListFormat(cx *engine.ExecutionContext, this storage.Value, name string) *listFormatData {
	lf, ok := storage.IntlData(this).(*listFormatData)
	if !ok {
		cx.ThrowTypeError("Intl.ListFormat.prototype." + name + " called on an object that is not an Intl.ListFormat")
	}
	return lf
}

// stringListFromIterable implements StringListFromIterable.
func stringListFromIterable(cx *engine.ExecutionContext, v storage.Value) []wtf8.String {
	if v.IsUndefined() {
		return nil
	}
	it, next := cx.GetIterator(v)
	var out []wtf8.String
	for {
		e, ok := cx.IteratorStepValue(it, next)
		if !ok {
			return out
		}
		if !e.IsString() {
			cx.IfAbruptCloseIterator(it, func() {
				cx.ThrowTypeError("an element of the list is not a string: " + cx.DisplayString(e))
			})
		}
		// The formatter copies the elements into its parts as they are, lone surrogates included.
		out = append(out, cx.ToString(e))
	}
}

var (
	nativeNewListFormat             = engine.RegisterNative(newListFormat)
	nativeListFormatFormat          = engine.RegisterNative(listFormatFormat)
	nativeListFormatFormatToParts   = engine.RegisterNative(listFormatFormatToParts)
	nativeListFormatResolvedOptions = engine.RegisterNative(listFormatResolvedOptions)
)

// initListFormat defines Intl.ListFormat.
func initListFormat(cx *engine.ExecutionContext, ns *storage.Object) {
	ctor, proto := constructor(cx, ns, "ListFormat", 0, storage.IntrinsicIntlListFormatPrototype, nativeNewListFormat)

	method(cx, ctor, "supportedLocalesOf", 1, nativeSupportedLocalesOf)
	method(cx, proto, "format", 1, nativeListFormatFormat)
	method(cx, proto, "formatToParts", 1, nativeListFormatFormatToParts)
	method(cx, proto, "resolvedOptions", 0, nativeListFormatResolvedOptions)
	cx.Define(proto, cx.WellKnownSymbol(storage.SymbolToStringTag), cx.SharedString("Intl.ListFormat"), storage.FlagConfigurable)
}

func listFormatFormat(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	lf := thisListFormat(cx, this, "format")
	parts := lf.f.FormatPolled(stringListFromIterable(cx, arg(args, 0)), cx.Poll)
	var n int
	var previous wtf8.String
	for i, p := range parts {
		cx.PollAt(int64(i))
		v := p.Value
		if v == "" {
			continue
		}
		n += len(v)
		if wtf8.JoinsPair(previous, v) {
			// Two three-byte surrogates form a four-byte code point.
			n -= 2
		}
		checkStringLength(cx, n)
		previous = v
	}
	b := wtf8.LimitedBuilder{Limit: storage.MaxStringLength}
	b.Grow(n)
	for i, p := range parts {
		cx.PollAt(int64(i))
		if !b.TryWriteString(p.Value) {
			cx.ThrowRangeError("invalid string length")
		}
	}
	return cx.NewString(b.String())
}

func listFormatFormatToParts(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	lf := thisListFormat(cx, this, "formatToParts")
	parts := lf.f.FormatPolled(stringListFromIterable(cx, arg(args, 0)), cx.Poll)
	return partsArray(cx, len(parts), func(i int) (string, wtf8.String, string) {
		return parts[i].Type, parts[i].Value, ""
	})
}

func listFormatResolvedOptions(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	lf := thisListFormat(cx, this, "resolvedOptions")
	return resolvedOptions(cx, "locale", lf.locale, "type", lf.typ, "style", lf.style)
}

// resolvedOptions returns a new object with the string properties of the pairs of names and
// values kv, in order, leaving out the empty values.
func resolvedOptions(cx *engine.ExecutionContext, kv ...string) storage.Value {
	var keyStorage [32]storage.PropKey
	var valueStorage [32]storage.Value
	keys := keyStorage[:0]
	vals := valueStorage[:0]
	for i := 0; i < len(kv); i += 2 {
		if kv[i+1] != "" {
			keys = append(keys, storage.NamedKey(cx.Intern(wtf8.String(kv[i]))))
			vals = append(vals, cx.NewString(wtf8.String(kv[i+1])))
		}
	}
	return storage.ObjectValue(cx.NewObjectFromProperties(keys, vals))
}
