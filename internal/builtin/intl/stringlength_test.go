// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/builtin/intl"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	_ "github.com/hajimehoshi/ekuma/intl"
)

func evalRangeError(t *testing.T, cx *engine.ExecutionContext, src string) {
	t.Helper()
	script, err := cx.ParseScript("test.js", wtf8.String("(() => { try { "+src+"; return 'no error'; } catch (e) { return e instanceof RangeError ? 'ok' : String(e); } })()"), nil)
	if err != nil {
		t.Fatalf("ParseScript(%s): %v", src, err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation(%s): %v", src, err)
	}
	if !v.IsString() || v.Str() != "ok" {
		t.Errorf("%s got %s, want RangeError", src, storage.DisplayString(v))
	}
}

func TestMaxStringLengthEnforcement(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	t.Run("Intl.Locale options exceed limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(24)()
		evalRangeError(t, cx, `new Intl.Locale("en", { calendar: "gregory", collation: "unicode", numberingSystem: "latn" })`)
	})

	t.Run("Intl.Locale maximize exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(5)()
		evalRangeError(t, cx, `new Intl.Locale("en").maximize()`)
	})

	t.Run("Intl.getCanonicalLocales alias growth exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(18)()
		evalRangeError(t, cx, `Intl.getCanonicalLocales("en-u-ca-islamicc")`)
	})

	t.Run("Intl.DisplayNames.prototype.of exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(5)()
		evalRangeError(t, cx, `new Intl.DisplayNames("en", { type: "language" }).of("en")`)
	})

	t.Run("Intl.NumberFormat.prototype.format exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(16)()
		evalRangeError(t, cx, `new Intl.NumberFormat("en", { useGrouping: false }).format(12345678901234567890n)`)
	})

	t.Run("Intl.NumberFormat.prototype.formatRange exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(16)()
		evalRangeError(t, cx, `new Intl.NumberFormat("en", { useGrouping: false }).formatRange(123456789n, 987654321n)`)
	})

	t.Run("Intl.NumberFormat.prototype.formatRangeToParts exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(16)()
		evalRangeError(t, cx, `new Intl.NumberFormat("en", { useGrouping: false }).formatRangeToParts(123456789n, 987654321n)`)
	})

	t.Run("Intl.NumberFormat.prototype.formatToParts exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(16)()
		evalRangeError(t, cx, `new Intl.NumberFormat("en", { useGrouping: false }).formatToParts(12345678901234567890n)`)
	})

	t.Run("Number.prototype.toLocaleString exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(8)()
		evalRangeError(t, cx, `(123456789).toLocaleString("en")`)
		evalRangeError(t, cx, `(123456789).toLocaleString("en")`)
		evalRangeError(t, cx, `(123456789).toLocaleString("en", { useGrouping: false })`)
	})

	t.Run("BigInt.prototype.toLocaleString exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(16)()
		evalRangeError(t, cx, `(12345678901234567890n).toLocaleString("en-u-nu-mathbold")`)
		evalRangeError(t, cx, `(12345678901234567890n).toLocaleString("en-u-nu-mathbold")`)
		evalRangeError(t, cx, `(12345678901234567890n).toLocaleString("en-u-nu-mathbold", { useGrouping: true })`)
	})

	t.Run("Intl.RelativeTimeFormat.prototype.format exceeds limit", func(t *testing.T) {
		defer intl.SetMaxStringLengthForTest(8)()
		evalRangeError(t, cx, `new Intl.RelativeTimeFormat("en").format(12345, "second")`)
	})
}
