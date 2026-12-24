// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package version_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/unicode/version"
)

func TestAllAndSupported(t *testing.T) {
	all := version.All()
	supported := version.Supported()
	if len(all) != int(version.Count) {
		t.Fatalf("len(All()) = %d, want %d", len(all), version.Count)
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
	if version.Count.Valid() {
		t.Errorf("Count.Valid() = true, want false")
	}
	if got := version.Latest(); got != all[len(all)-1] {
		t.Errorf("Latest() = %v, want %v", got, all[len(all)-1])
	}
}

func TestParseAndResolve(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  version.Version
		ok    bool
	}{
		{
			input: "17.0.0",
			want:  version.V17_0_0,
			ok:    true,
		},
		{
			input: "18.0.0",
			want:  version.V18_0_0,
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
		got, ok := version.Parse(tc.input)
		if ok != tc.ok || got != tc.want {
			t.Errorf("Parse(%q) = (%v, %v), want (%v, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}

	gotDef, err := version.Resolve("")
	if err != nil {
		t.Errorf("Resolve(\"\") err = %v, want nil", err)
	}
	if gotDef != version.Default() {
		t.Errorf("Resolve(\"\") = %v, want Default() (%v)", gotDef, version.Default())
	}

	gotExplicit, err := version.Resolve("18.0.0")
	if err != nil {
		t.Errorf("Resolve(\"18.0.0\") err = %v, want nil", err)
	}
	if gotExplicit != version.V18_0_0 {
		t.Errorf("Resolve(\"18.0.0\") = %v, want %v", gotExplicit, version.V18_0_0)
	}

	if _, err := version.Resolve("99.0.0"); !errors.Is(err, version.ErrUnsupported) {
		t.Errorf("Resolve(\"99.0.0\") err = %v, want %v", err, version.ErrUnsupported)
	}
}

func TestDefaultAndResolveToolchain(t *testing.T) {
	if !version.Default().Valid() {
		t.Errorf("Default() = %v, want valid version", version.Default())
	}
	if !slices.Contains(version.All(), version.Default()) {
		t.Errorf("Default() = %v, not in All()", version.Default())
	}

	for _, tc := range []struct {
		toolchain string
		want      version.Version
	}{
		{
			toolchain: "17.0.0",
			want:      version.V17_0_0,
		},
		{
			toolchain: "18.0.0",
			want:      version.V18_0_0,
		},
		{
			toolchain: "18.0.1",
			want:      version.Latest(),
		},
		{
			toolchain: "19.0.0",
			want:      version.Latest(),
		},
		{
			toolchain: "100.0.0",
			want:      version.Latest(),
		},
		{
			toolchain: "17.1.0",
			want:      version.V17_0_0,
		},
		{
			toolchain: "16.0.0",
			want:      version.V17_0_0,
		},
		{
			toolchain: "9.0.0",
			want:      version.V17_0_0,
		},
		{
			toolchain: "invalid",
			want:      version.Latest(),
		},
	} {
		if got := version.ResolveToolchain(tc.toolchain); got != tc.want {
			t.Errorf("ResolveToolchain(%q) = %v, want %v", tc.toolchain, got, tc.want)
		}
	}
}
