// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma

import (
	"bytes"
	"encoding"
	"fmt"
	"strconv"

	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// UnicodeVersion identifies a Unicode Standard version (Major.Minor.Update),
// following Unicode Core Specification Section 3.1.2 (Major 1..255, Minor 0..255,
// Update 0..255). The zero value represents the default Unicode version (the build
// toolchain's unicode.Version, clamped to Ekuma's highest supported version).
type UnicodeVersion struct {
	Major  int
	Minor  int
	Update int
}

var (
	_ encoding.TextAppender    = UnicodeVersion{}
	_ encoding.TextMarshaler   = UnicodeVersion{}
	_ encoding.TextUnmarshaler = (*UnicodeVersion)(nil)
)

func (v UnicodeVersion) validNonZero() bool {
	return v.Major >= 1 && v.Major <= 255 &&
		v.Minor >= 0 && v.Minor <= 255 &&
		v.Update >= 0 && v.Update <= 255
}

// String returns the dotted version string for v, or "" for the zero value.
func (v UnicodeVersion) String() string {
	if v == (UnicodeVersion{}) {
		return ""
	}
	return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) + "." + strconv.Itoa(v.Update)
}

// AppendText appends the textual representation of v to b.
// The zero value appends nothing. Non-zero values must have Major in 1..255
// and Minor and Update in 0..255.
func (v UnicodeVersion) AppendText(b []byte) ([]byte, error) {
	if v == (UnicodeVersion{}) {
		return b, nil
	}
	if !v.validNonZero() {
		return b, fmt.Errorf("ekuma: invalid Unicode version %d.%d.%d", v.Major, v.Minor, v.Update)
	}
	b = strconv.AppendInt(b, int64(v.Major), 10)
	b = append(b, '.')
	b = strconv.AppendInt(b, int64(v.Minor), 10)
	b = append(b, '.')
	b = strconv.AppendInt(b, int64(v.Update), 10)
	return b, nil
}

// MarshalText implements [encoding.TextMarshaler].
func (v UnicodeVersion) MarshalText() ([]byte, error) {
	return v.AppendText(nil)
}

// UnmarshalText implements [encoding.TextUnmarshaler].
// An empty text resets v to the zero value. Otherwise text must be a strict
// "Major.Minor.Update" decimal triple with Major in 1..255 and Minor and Update in 0..255.
func (v *UnicodeVersion) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		*v = UnicodeVersion{}
		return nil
	}
	if len(text) > len("255.255.255") {
		return fmt.Errorf("ekuma: invalid Unicode version %q", wtf8.DisplayUTF8(string(text[:min(len(text), 1025)])))
	}
	a, rest, ok := bytes.Cut(text, []byte{'.'})
	if !ok {
		return fmt.Errorf("ekuma: invalid Unicode version %q", string(text))
	}
	//ekuma:bounded-stdlib len(text) <= len("255.255.255") (11 bytes)
	b, c, ok := bytes.Cut(rest, []byte{'.'})
	//ekuma:bounded-stdlib len(text) <= len("255.255.255") (11 bytes)
	if !ok || bytes.IndexByte(c, '.') >= 0 {
		return fmt.Errorf("ekuma: invalid Unicode version %q", string(text))
	}
	major, ok1 := parseUnicodeField(a)
	minor, ok2 := parseUnicodeField(b)
	update, ok3 := parseUnicodeField(c)
	if !ok1 || !ok2 || !ok3 || major < 1 {
		return fmt.Errorf("ekuma: invalid Unicode version %q", string(text))
	}
	*v = UnicodeVersion{
		Major:  major,
		Minor:  minor,
		Update: update,
	}
	return nil
}

func parseUnicodeField(b []byte) (int, bool) {
	if len(b) == 0 || (len(b) > 1 && b[0] == '0') {
		return 0, false
	}
	var n int
	//ekuma:bounded-loop rejects values > 255 after at most 3 digits
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
		if n > 255 {
			return 0, false
		}
	}
	return n, true
}

// SupportedUnicodeVersions returns all Unicode Standard versions supported by this
// Ekuma release in ascending order.
func SupportedUnicodeVersions() []UnicodeVersion {
	supported := unicodeversion.Supported()
	//ekuma:bounded-alloc bounded by unicodeversion.Count supported Unicode versions
	out := make([]UnicodeVersion, 0, len(supported))
	//ekuma:bounded-loop iterates over unicodeversion.Count supported Unicode versions
	for _, s := range supported {
		var v UnicodeVersion
		if err := v.UnmarshalText([]byte(s)); err != nil {
			//ekuma:bounded-alloc built-in Unicode version string from unicodeversion.Supported
			panic("ekuma: invalid built-in Unicode version " + s)
		}
		out = append(out, v)
	}
	return out
}

func resolveUnicodeVersion(v UnicodeVersion) (unicodeversion.Version, error) {
	if v == (UnicodeVersion{}) {
		return unicodeversion.Default(), nil
	}
	if !v.validNonZero() {
		return 0, fmt.Errorf("ekuma: invalid Unicode version %d.%d.%d", v.Major, v.Minor, v.Update)
	}
	ver, err := unicodeversion.Resolve(v.String())
	if err != nil {
		return 0, fmt.Errorf("ekuma: unsupported Unicode version %s", v.String())
	}
	return ver, nil
}
