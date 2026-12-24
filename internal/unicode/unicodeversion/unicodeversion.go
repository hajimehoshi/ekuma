// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package unicodeversion identifies the Unicode releases supported by Ekuma.
package unicodeversion

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// Version identifies a Unicode release supported by Ekuma.
type Version uint8

const (
	V17_0_0 Version = iota
	V18_0_0
	Count
)

// ErrUnsupported reports a Unicode version string that Ekuma does not support.
var ErrUnsupported = errors.New("unicodeversion: unsupported Unicode version")

var names = [Count]string{
	V17_0_0: "17.0.0",
	V18_0_0: "18.0.0",
}

// Valid reports whether v is a supported Unicode version.
func (v Version) Valid() bool {
	return v < Count
}

// String returns the dotted release string for v.
func (v Version) String() string {
	if v.Valid() {
		return names[v]
	}
	return fmt.Sprintf("Version(%d)", v)
}

// Latest returns the newest supported Unicode version.
func Latest() Version {
	return Count - 1
}

// Default returns the default Unicode version for the build toolchain.
func Default() Version {
	return resolveToolchain(unicode.Version)
}

// All returns all supported Unicode versions in ascending order.
func All() []Version {
	out := make([]Version, Count)
	for v := range Count {
		out[v] = v
	}
	return out
}

// Supported returns all supported Unicode version strings in ascending order.
func Supported() []string {
	out := make([]string, Count)
	for v := range Count {
		out[v] = names[v]
	}
	return out
}

// Parse returns the supported Version matching s.
func Parse(s string) (Version, bool) {
	for v := range Count {
		if names[v] == s {
			return v, true
		}
	}
	return 0, false
}

// Resolve parses s as a supported Unicode version, returning Default when s is empty.
func Resolve(s string) (Version, error) {
	if s == "" {
		return Default(), nil
	}
	if v, ok := Parse(s); ok {
		return v, nil
	}
	return 0, fmt.Errorf("%w: %q", ErrUnsupported, s)
}

func resolveToolchain(s string) Version {
	if v, ok := Parse(s); ok {
		return v
	}
	maj, min, pat, ok := parseTriple(s)
	if !ok {
		return Latest()
	}
	var best Version
	for v := range Count {
		vMaj, vMin, vPat, _ := parseTriple(names[v])
		if compareTriple(maj, min, pat, vMaj, vMin, vPat) >= 0 {
			best = v
		}
	}
	return best
}

func parseTriple(s string) (major, minor, patch int, ok bool) {
	a, rest, ok1 := strings.Cut(s, ".")
	if !ok1 {
		return 0, 0, 0, false
	}
	b, c, ok2 := strings.Cut(rest, ".")
	if !ok2 || strings.ContainsRune(c, '.') {
		return 0, 0, 0, false
	}
	major, ok1 = parseNonNegInt(a)
	minor, ok2 = parseNonNegInt(b)
	patch, ok3 := parseNonNegInt(c)
	if !ok1 || !ok2 || !ok3 {
		return 0, 0, 0, false
	}
	return major, minor, patch, true
}

func parseNonNegInt(s string) (int, bool) {
	if len(s) == 0 {
		return 0, false
	}
	var n int
	for i := range len(s) {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		if n > (1<<30)/10 {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

func compareTriple(aMaj, aMin, aPat, bMaj, bMin, bPat int) int {
	if aMaj != bMaj {
		return aMaj - bMaj
	}
	if aMin != bMin {
		return aMin - bMin
	}
	return aPat - bPat
}
