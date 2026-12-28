// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestClassNameConcatLimit(t *testing.T) {
	prev := limits.SetStringLength(16)
	defer limits.SetStringLength(prev)

	cases := []struct {
		name    string
		src     string
		wantErr bool
	}{
		{
			name:    "PrivateFieldFits",
			src:     `class C { #` + strings.Repeat("a", 15) + ` = 1; }`,
			wantErr: false,
		},
		{
			name:    "PrivateFieldExceeds",
			src:     `class C { #` + strings.Repeat("a", 16) + ` = 1; }`,
			wantErr: true,
		},
		{
			name:    "PrivateGetterFits",
			src:     `class C { get #` + strings.Repeat("a", 11) + `() {} }`,
			wantErr: false,
		},
		{
			name:    "PrivateGetterExceeds",
			src:     `class C { get #` + strings.Repeat("a", 12) + `() {} }`,
			wantErr: true,
		},
		{
			name:    "PrivateSetterExceeds",
			src:     `class C { set #` + strings.Repeat("a", 12) + `(v) {} }`,
			wantErr: true,
		},
		{
			name:    "DecoratedGetterExceeds",
			src:     `const d = v => v; class C { @d get ` + strings.Repeat("a", 13) + `() {} }`,
			wantErr: true,
		},
		{
			name:    "DecoratedPrivateSetterExceeds",
			src:     `const d = v => v; class C { @d set #` + strings.Repeat("a", 12) + `(v) {} }`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.ParseScript(wtf8.String(tc.src), parser.Options{})
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			_, err = compiler.CompileScript(nil, prog, "class-limit.js")
			if tc.wantErr {
				if _, ok := errors.AsType[*compiler.Error](err); !ok {
					t.Errorf("CompileScript error = %v, want *compiler.Error", err)
				}
				return
			}
			if err != nil {
				t.Errorf("CompileScript unexpected error: %v", err)
			}
		})
	}
}
