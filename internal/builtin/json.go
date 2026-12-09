// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin

import (
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/json"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

var (
	nativeJsonParse     = engine.RegisterNative(jsonParse)
	nativeJsonStringify = engine.RegisterNative(jsonStringify)
	nativeJsonRawJSON   = engine.RegisterNative(jsonRawJSON)
	nativeJsonIsRawJSON = engine.RegisterNative(jsonIsRawJSON)
)

func initJSON(cx *engine.ExecutionContext) {
	j := cx.NewOrdinaryObject()
	cx.FillBuiltinGlobal("JSON", storage.ObjectValue(j))
	cx.Define(j, cx.WellKnownSymbol(storage.SymbolToStringTag), cx.SharedString("JSON"), storage.FlagConfigurable)

	parse := methodWithState(cx, j, "parse", 2, nativeJsonParse, &json.Parser{})
	cx.SetIntrinsic(storage.IntrinsicJSONParse, parse)

	methodWithState(cx, j, "stringify", 3, nativeJsonStringify, &json.Stringifier{})

	method(cx, j, "rawJSON", 1, nativeJsonRawJSON)

	method(cx, j, "isRawJSON", 1, nativeJsonIsRawJSON)
}

func jsonParse(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	textVal := cx.ToStringValue(arg(args, 0))
	reviver := arg(args, 1)
	parser := cx.ActiveNativeState().(*json.Parser)
	if !reviver.IsCallable() {
		return parser.ParseValue(cx, textVal)
	}
	v, rec := parser.ParseValueWithRecord(cx, textVal)
	return json.Revive(cx, textVal, v, rec, reviver.Object())
}

func jsonStringify(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return cx.ActiveNativeState().(*json.Stringifier).Stringify(cx, arg(args, 0), arg(args, 1), arg(args, 2))
}

func jsonRawJSON(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return json.RawJSON(cx, arg(args, 0))
}

func jsonIsRawJSON(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return storage.Bool(json.IsRawJSON(arg(args, 0)))
}

func parseJSONText(cx *engine.ExecutionContext, text wtf8.String) storage.Value {
	p, _ := cx.JSONParserState().(*json.Parser)
	if p == nil {
		p = &json.Parser{}
		cx.SetJSONParserState(p)
	}
	return p.Parse(cx, text)
}
