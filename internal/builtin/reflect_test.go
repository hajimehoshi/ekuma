// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func BenchmarkReflectApplyPackedArray(b *testing.B) {
	cases := []struct {
		name  string
		setup string
		src   string
	}{
		{
			name: "ClosurePackedInts",
			setup: `
				const arr = [];
				for (let i = 0; i < 200; i++) arr.push(i);
				function sum() {
					let s = 0;
					for (let i = 0; i < arguments.length; i++) s += arguments[i];
					return s;
				}
			`,
			src: `var r = 0; for (var i = 0; i < 100; i++) r += Reflect.apply(sum, null, arr); r;`,
		},
		{
			name: "ClosurePackedNums",
			setup: `
				const arr = [];
				for (let i = 0; i < 200; i++) arr.push(i + 0.5);
				function sum() {
					let s = 0;
					for (let i = 0; i < arguments.length; i++) s += arguments[i];
					return s;
				}
			`,
			src: `var r = 0; for (var i = 0; i < 100; i++) r += Reflect.apply(sum, null, arr); r;`,
		},
		{
			name: "NativePackedInts",
			setup: `
				const arr = [];
				for (let i = 0; i < 200; i++) arr.push(i);
			`,
			src: `var r = 0; for (var i = 0; i < 100; i++) r += Reflect.apply(Math.max, null, arr); r;`,
		},
		{
			name: "ClosureBoxedDense",
			setup: `
				const arr = [];
				for (let i = 0; i < 200; i++) arr.push(i % 2 === 0 ? i : "x");
				function count() { return arguments.length; }
			`,
			src: `var r = 0; for (var i = 0; i < 100; i++) r += Reflect.apply(count, null, arr); r;`,
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(tc.setup))
			if err != nil {
				b.Fatal(err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				b.Fatal(err)
			}
			s, err := cx.ParseScript(nil, "bench.js", wtf8.String(tc.src))
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if _, _, err := s.ScriptEvaluation(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
