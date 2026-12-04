// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/intl/duration"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

func TestDurationDisplayKeys(t *testing.T) {
	for i, unit := range duration.Units {
		if got, want := durationDisplayKeys[i], unit+"Display"; got != want {
			t.Errorf("durationDisplayKeys[%d] = %q, want %q", i, got, want)
		}
	}
}

func BenchmarkDurationFormatCreate(b *testing.B) {
	cx, _ := engine.NewExecutionContext(nil)
	locales := cx.NewString("en")
	opts := cx.NewOrdinaryObject()
	cx.CreateDataPropertyOrThrow(opts, storage.NamedKey(cx.Intern("style")), cx.NewString("long"))
	optsVal := storage.ObjectValue(opts)
	b.ReportAllocs()
	for b.Loop() {
		_ = createDurationFormat(cx, locales, optsVal)
	}
}

func BenchmarkDurationFormatResolvedOptions(b *testing.B) {
	cx, _ := engine.NewExecutionContext(nil)
	df := createDurationFormat(cx, cx.NewString("en"), storage.Undefined)
	this := storage.ObjectValue(cx.NewIntlObject(cx.Intrinsic(storage.IntrinsicObjectPrototype), df))
	b.ReportAllocs()
	for b.Loop() {
		_ = durationFormatResolvedOptions(cx, this, nil)
	}
}
