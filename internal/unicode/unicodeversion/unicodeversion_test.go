// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package unicodeversion_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
)

func TestAllAndSupported(t *testing.T) {
	all := unicodeversion.All()
	supported := unicodeversion.Supported()
	if len(all) != int(unicodeversion.Count) {
		t.Fatalf("len(All()) = %d, want %d", len(all), unicodeversion.Count)
	}
	if len(supported) != len(all) {
		t.Fatalf("len(Supported()) = %d, want %d", len(supported), len(all))
	}
	for i, v := range all {
		if !v.Valid() {
			t.Errorf("All()[%d] (%v) is not valid", i, v)
		}
		if got := v.String(); got != supported[i] {
			t.Errorf("All()[%d].String() = %q, want %q", i, got, supported[i])
		}
	}
	if unicodeversion.Count.Valid() {
		t.Errorf("Count.Valid() = true, want false")
	}
	if got := unicodeversion.Latest(); got != all[len(all)-1] {
		t.Errorf("Latest() = %v, want %v", got, all[len(all)-1])
	}
}

func TestParseAndResolve(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  unicodeversion.Version
		ok    bool
	}{
		{
			input: "17.0.0",
			want:  unicodeversion.V17_0_0,
			ok:    true,
		},
		{
			input: "18.0.0",
			want:  unicodeversion.V18_0_0,
			ok:    true,
		},
		{
			input: "",
			ok:    false,
		},
		{
			input: "16.0.0",
			ok:    false,
		},
		{
			input: "18.0",
			ok:    false,
		},
	} {
		got, ok := unicodeversion.Parse(tc.input)
		if ok != tc.ok || got != tc.want {
			t.Errorf("Parse(%q) = (%v, %v), want (%v, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}

	gotDef, err := unicodeversion.Resolve("")
	if err != nil {
		t.Errorf("Resolve(\"\") err = %v, want nil", err)
	}
	if gotDef != unicodeversion.Default() {
		t.Errorf("Resolve(\"\") = %v, want Default() (%v)", gotDef, unicodeversion.Default())
	}

	gotExplicit, err := unicodeversion.Resolve("18.0.0")
	if err != nil {
		t.Errorf("Resolve(\"18.0.0\") err = %v, want nil", err)
	}
	if gotExplicit != unicodeversion.V18_0_0 {
		t.Errorf("Resolve(\"18.0.0\") = %v, want %v", gotExplicit, unicodeversion.V18_0_0)
	}

	if _, err := unicodeversion.Resolve("99.0.0"); !errors.Is(err, unicodeversion.ErrUnsupported) {
		t.Errorf("Resolve(\"99.0.0\") err = %v, want %v", err, unicodeversion.ErrUnsupported)
	}
}

func TestDefaultAndResolveToolchain(t *testing.T) {
	if !unicodeversion.Default().Valid() {
		t.Errorf("Default() = %v, want valid version", unicodeversion.Default())
	}
	if !slices.Contains(unicodeversion.All(), unicodeversion.Default()) {
		t.Errorf("Default() = %v, not in All()", unicodeversion.Default())
	}

	for _, tc := range []struct {
		toolchain string
		want      unicodeversion.Version
	}{
		{
			toolchain: "17.0.0",
			want:      unicodeversion.V17_0_0,
		},
		{
			toolchain: "18.0.0",
			want:      unicodeversion.V18_0_0,
		},
		{
			toolchain: "18.0.1",
			want:      unicodeversion.Latest(),
		},
		{
			toolchain: "19.0.0",
			want:      unicodeversion.Latest(),
		},
		{
			toolchain: "100.0.0",
			want:      unicodeversion.Latest(),
		},
		{
			toolchain: "17.1.0",
			want:      unicodeversion.V17_0_0,
		},
		{
			toolchain: "16.0.0",
			want:      unicodeversion.V17_0_0,
		},
		{
			toolchain: "9.0.0",
			want:      unicodeversion.V17_0_0,
		},
		{
			toolchain: "invalid",
			want:      unicodeversion.Latest(),
		},
	} {
		if got := unicodeversion.ResolveToolchain(tc.toolchain); got != tc.want {
			t.Errorf("ResolveToolchain(%q) = %v, want %v", tc.toolchain, got, tc.want)
		}
	}
}
