// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"testing"
	"unicode"

	"github.com/hajimehoshi/ekuma"
	_ "github.com/hajimehoshi/ekuma/intl"
)

func evalScriptString(t *testing.T, vm *ekuma.VM, src string) string {
	t.Helper()
	ctx := context.Background()
	s, err := vm.ParseScript(ctx, "test.js", src)
	if err != nil {
		t.Fatalf("ParseScript(%q): %v", src, err)
	}
	v, err := s.Evaluate(ctx)
	if err != nil {
		t.Fatalf("Evaluate(%q): %v", src, err)
	}
	return v.String()
}

func TestUnicodeVersionText(t *testing.T) {
	t.Parallel()

	var zero ekuma.UnicodeVersion
	if got := zero.String(); got != "" {
		t.Errorf("zero.String() = %q, want %q", got, "")
	}
	if b, err := zero.MarshalText(); err != nil || len(b) != 0 {
		t.Errorf("zero.MarshalText() = (%q, %v), want (\"\", nil)", b, err)
	}
	if b, err := zero.AppendText([]byte("pre:")); err != nil || string(b) != "pre:" {
		t.Errorf("zero.AppendText(\"pre:\") = (%q, %v), want (\"pre:\", nil)", b, err)
	}

	// Empty / nil text resets a non-zero value to zero.
	for _, input := range [][]byte{nil, []byte("")} {
		v := ekuma.UnicodeVersion{
			Major:  17,
			Minor:  0,
			Update: 0,
		}
		if err := v.UnmarshalText(input); err != nil {
			t.Errorf("UnmarshalText(%q) = %v, want nil", input, err)
		}
		if v != (ekuma.UnicodeVersion{}) {
			t.Errorf("UnmarshalText(%q) left %+v, want zero", input, v)
		}
	}

	// Valid round-trips including toolchain unicode.Version and bounds.
	validCases := []struct {
		text string
		want ekuma.UnicodeVersion
	}{
		{
			text: "1.0.0",
			want: ekuma.UnicodeVersion{
				Major:  1,
				Minor:  0,
				Update: 0,
			},
		},
		{
			text: "255.255.255",
			want: ekuma.UnicodeVersion{
				Major:  255,
				Minor:  255,
				Update: 255,
			},
		},
	}
	for _, tc := range validCases {
		var got ekuma.UnicodeVersion
		if err := got.UnmarshalText([]byte(tc.text)); err != nil {
			t.Errorf("UnmarshalText(%q) = %v, want nil", tc.text, err)
			continue
		}
		if got != tc.want {
			t.Errorf("UnmarshalText(%q) = %+v, want %+v", tc.text, got, tc.want)
		}
		if s := got.String(); s != tc.text {
			t.Errorf("%+v.String() = %q, want %q", got, s, tc.text)
		}
		if b, err := got.MarshalText(); err != nil || string(b) != tc.text {
			t.Errorf("%+v.MarshalText() = (%q, %v), want (%q, nil)", got, b, err, tc.text)
		}
		if b, err := got.AppendText([]byte("v=")); err != nil || string(b) != "v="+tc.text {
			t.Errorf("%+v.AppendText(\"v=\") = (%q, %v), want (%q, nil)", got, b, err, "v="+tc.text)
		}
	}

	// Round-trip the build toolchain's unicode.Version.
	var toolchain ekuma.UnicodeVersion
	if err := toolchain.UnmarshalText([]byte(unicode.Version)); err != nil {
		t.Errorf("UnmarshalText(unicode.Version=%q) = %v, want nil", unicode.Version, err)
	} else if got := toolchain.String(); got != unicode.Version {
		t.Errorf("toolchain.String() = %q, want %q", got, unicode.Version)
	}

	// Out-of-range fields fail AppendText and MarshalText.
	invalidValues := []ekuma.UnicodeVersion{
		{
			Major:  0,
			Minor:  1,
			Update: 0,
		},
		{
			Major:  256,
			Minor:  0,
			Update: 0,
		},
		{
			Major:  -1,
			Minor:  0,
			Update: 0,
		},
		{
			Major:  17,
			Minor:  -1,
			Update: 0,
		},
		{
			Major:  17,
			Minor:  0,
			Update: 256,
		},
	}
	for _, v := range invalidValues {
		if _, err := v.MarshalText(); err == nil {
			t.Errorf("%+v.MarshalText() = nil, want error", v)
		}
		if _, err := v.AppendText(nil); err == nil {
			t.Errorf("%+v.AppendText(nil) = nil, want error", v)
		}
	}

	// Invalid text inputs fail UnmarshalText without mutating the receiver.
	invalidTexts := []string{
		"0.0.0",
		"0.1.0",
		"256.0.0",
		"17",
		"17.0",
		"17.0.0.0",
		"-1.0.0",
		"+17.0.0",
		"17.0.0 ",
		" 17.0.0",
		"17.a.0",
		"018.0.0",
		"18.00.0",
		"18.0.00",
	}
	orig := ekuma.UnicodeVersion{
		Major:  17,
		Minor:  0,
		Update: 0,
	}
	for _, s := range invalidTexts {
		v := orig
		if err := v.UnmarshalText([]byte(s)); err == nil {
			t.Errorf("UnmarshalText(%q) = nil, want error", s)
		}
		if v != orig {
			t.Errorf("UnmarshalText(%q) mutated receiver to %+v, want %+v", s, v, orig)
		}
	}
}

func TestNewVMOptions(t *testing.T) {
	t.Parallel()

	for _, opts := range []*ekuma.VMOptions{nil, {}} {
		vm, err := ekuma.NewVM(opts)
		if err != nil {
			t.Fatalf("NewVM(%+v): %v", opts, err)
		}
		if got := evalScriptString(t, vm, "String(1 + 2)"); got != "3" {
			t.Errorf("NewVM(%+v) eval = %q, want %q", opts, got, "3")
		}
	}

	supported := ekuma.SupportedUnicodeVersions()
	if len(supported) == 0 {
		t.Fatal("SupportedUnicodeVersions() returned empty slice")
	}
	for _, v := range supported {
		vm, err := ekuma.NewVM(&ekuma.VMOptions{
			UnicodeVersion: v,
		})
		if err != nil {
			t.Fatalf("NewVM(%s): %v", v, err)
		}
		if got := evalScriptString(t, vm, "String(2 + 3)"); got != "5" {
			t.Errorf("NewVM(%s) eval = %q, want %q", v, got, "5")
		}
	}

	// Mutating VMOptions after NewVM has no effect.
	opts := &ekuma.VMOptions{
		UnicodeVersion: supported[0],
	}
	vm, err := ekuma.NewVM(opts)
	if err != nil {
		t.Fatalf("NewVM(%s): %v", supported[0], err)
	}
	opts.UnicodeVersion = ekuma.UnicodeVersion{
		Major: 99,
	}
	if got := evalScriptString(t, vm, "String(4 + 5)"); got != "9" {
		t.Errorf("eval after mutating VMOptions = %q, want %q", got, "9")
	}

	// Unsupported or invalid versions return an error.
	badVersions := []ekuma.UnicodeVersion{
		{
			Major: 16,
		},
		{
			Major: 99,
		},
		{
			Major: 0,
			Minor: 1,
		},
	}
	for _, v := range badVersions {
		if _, err := ekuma.NewVM(&ekuma.VMOptions{
			UnicodeVersion: v,
		}); err == nil {
			t.Errorf("NewVM(%+v) = nil error, want error", v)
		}
	}
}

func TestUnboundUnicodeVersion(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	supported := ekuma.SupportedUnicodeVersions()
	if len(supported) == 0 {
		t.Fatal("SupportedUnicodeVersions() returned empty slice")
	}

	for _, v := range supported {
		opts := &ekuma.ParseOptions{
			UnicodeVersion: v,
		}
		us, err := ekuma.ParseUnboundScriptWithOptions(ctx, "s.js", "40 + 2", opts)
		if err != nil {
			t.Fatalf("ParseUnboundScriptWithOptions(%s): %v", v, err)
		}
		um, err := ekuma.ParseUnboundModuleWithOptions(ctx, "m.mjs", "export const x = 42;", opts)
		if err != nil {
			t.Fatalf("ParseUnboundModuleWithOptions(%s): %v", v, err)
		}
		vm, err := ekuma.NewVM(&ekuma.VMOptions{
			UnicodeVersion: v,
		})
		if err != nil {
			t.Fatalf("NewVM(%s): %v", v, err)
		}
		s := vm.BindScript(us)
		val, err := s.Evaluate(ctx)
		if err != nil {
			t.Fatalf("Evaluate(%s): %v", v, err)
		}
		if val.Int() != 42 {
			t.Errorf("BindScript(%s) = %d, want 42", v, val.Int())
		}
		m := vm.BindModule(um)
		if _, err := m.Evaluate(ctx); err != nil {
			t.Fatalf("Module.Evaluate(%s): %v", v, err)
		}
	}

	// Invalid / unsupported ParseOptions return an error.
	badOpts := &ekuma.ParseOptions{
		UnicodeVersion: ekuma.UnicodeVersion{
			Major: 99,
		},
	}
	if _, err := ekuma.ParseUnboundScriptWithOptions(ctx, "s.js", "1", badOpts); err == nil {
		t.Error("ParseUnboundScriptWithOptions(99.0.0) = nil, want error")
	}
	if _, err := ekuma.ParseUnboundModuleWithOptions(ctx, "m.mjs", "export default 1;", badOpts); err == nil {
		t.Error("ParseUnboundModuleWithOptions(99.0.0) = nil, want error")
	}

	// Mismatched Unicode version panics on BindScript and BindModule.
	if len(supported) >= 2 {
		v0, v1 := supported[0], supported[1]
		us, err := ekuma.ParseUnboundScriptWithOptions(ctx, "s.js", "1", &ekuma.ParseOptions{
			UnicodeVersion: v0,
		})
		if err != nil {
			t.Fatalf("ParseUnboundScriptWithOptions(%s): %v", v0, err)
		}
		um, err := ekuma.ParseUnboundModuleWithOptions(ctx, "m.mjs", "export default 1;", &ekuma.ParseOptions{
			UnicodeVersion: v0,
		})
		if err != nil {
			t.Fatalf("ParseUnboundModuleWithOptions(%s): %v", v0, err)
		}
		vm1, err := ekuma.NewVM(&ekuma.VMOptions{
			UnicodeVersion: v1,
		})
		if err != nil {
			t.Fatalf("NewVM(%s): %v", v1, err)
		}
		assertPanics := func(name string, f func()) {
			t.Helper()
			defer func() {
				if r := recover(); r == nil {
					t.Errorf("%s did not panic on Unicode version mismatch", name)
				}
			}()
			f()
		}
		assertPanics("VM.BindScript", func() {
			vm1.BindScript(us)
		})
		assertPanics("VM.BindModule", func() {
			vm1.BindModule(um)
		})
		r1 := vm1.NewRealm()
		assertPanics("Realm.BindScript", func() {
			r1.BindScript(us)
		})
		assertPanics("Realm.BindModule", func() {
			r1.BindModule(um)
		})
	}
}

// TestUnicodeVersion17Vs18 exercises end-to-end JavaScript differences between
// Unicode 17.0.0 and 18.0.0 VMs running side by side in the same process.
func TestUnicodeVersion17Vs18(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	vm17, err := ekuma.NewVM(&ekuma.VMOptions{
		UnicodeVersion: ekuma.UnicodeVersion{
			Major: 17,
		},
	})
	if err != nil {
		t.Fatalf("NewVM(17.0.0): %v", err)
	}
	vm18, err := ekuma.NewVM(&ekuma.VMOptions{
		UnicodeVersion: ekuma.UnicodeVersion{
			Major: 18,
		},
	})
	if err != nil {
		t.Fatalf("NewVM(18.0.0): %v", err)
	}

	// Identifiers: U+0558 (ID_Start) and U+05C8 (ID_Continue) added in Unicode 18.0.0.
	for _, src := range []string{
		"let \u0558 = 1; \u0558",
		"let a\u05c8 = 2; a\u05c8",
	} {
		if _, err := vm17.ParseScript(ctx, "id.js", src); err == nil {
			t.Errorf("vm17.ParseScript(%q) = nil, want syntax error", src)
		}
		if _, err := vm18.ParseScript(ctx, "id.js", src); err != nil {
			t.Errorf("vm18.ParseScript(%q) = %v, want nil", src, err)
		}
	}

	modSrc := "export const \u0558 = 3;"
	if _, err := vm17.ParseModule(ctx, "id.mjs", modSrc); err == nil {
		t.Error("vm17.ParseModule(U+0558) = nil, want syntax error")
	}
	if _, err := vm18.ParseModule(ctx, "id.mjs", modSrc); err != nil {
		t.Errorf("vm18.ParseModule(U+0558) = %v, want nil", err)
	}

	// RegExp literal validation for new script Jurchen in 18.0.0.
	if _, err := vm17.ParseScript(ctx, "re.js", `/\p{sc=Jurchen}/u`); err == nil {
		t.Error("vm17.ParseScript(/\\p{sc=Jurchen}/u) = nil, want syntax error")
	}
	if _, err := vm18.ParseScript(ctx, "re.js", `/\p{sc=Jurchen}/u`); err != nil {
		t.Errorf("vm18.ParseScript(/\\p{sc=Jurchen}/u) = %v, want nil", err)
	}

	// Runtime behavioral differences evaluated side by side.
	cases := []struct {
		name   string
		expr   string
		want17 string
		want18 string
	}{
		{
			name:   "eval ID_Start",
			expr:   `(() => { try { return String(eval("let \u0558 = 4; \u0558")); } catch (e) { return e.name; } })()`,
			want17: "SyntaxError",
			want18: "4",
		},
		{
			name:   "new Function ID_Start",
			expr:   `(() => { try { return String(new Function("\u0558", "return \u0558")(5)); } catch (e) { return e.name; } })()`,
			want17: "SyntaxError",
			want18: "5",
		},
		{
			name:   "ShadowRealm.evaluate ID_Start",
			expr:   `(() => { try { return String(new ShadowRealm().evaluate("let \u0558 = 6; \u0558")); } catch (e) { return e.name; } })()`,
			want17: "SyntaxError",
			want18: "6",
		},
		{
			name:   "RegExp literal Assigned property",
			expr:   `String(/^\p{Assigned}$/u.test("\u0558"))`,
			want17: "false",
			want18: "true",
		},
		{
			name:   "new RegExp new script",
			expr:   `(() => { try { return String(new RegExp("\\p{sc=Jurchen}", "u").test("a")); } catch (e) { return e.name; } })()`,
			want17: "SyntaxError",
			want18: "false",
		},
		{
			name:   "new RegExp v-mode RGI_Emoji",
			expr:   `String(new RegExp("^\\p{RGI_Emoji}$", "v").test("\u{1F6D9}"))`,
			want17: "false",
			want18: "true",
		},
		{
			name:   "RegExp non-u ignoreCase",
			expr:   `String(/^\u0277$/i.test("\uA7DD"))`,
			want17: "false",
			want18: "true",
		},
		{
			name:   "String.prototype.toUpperCase",
			expr:   `"\u0277".toUpperCase()`,
			want17: "\u0277",
			want18: "\uA7DD",
		},
		{
			name:   "String.prototype.toLowerCase",
			expr:   `"\uA7DD".toLowerCase()`,
			want17: "\uA7DD",
			want18: "\u0277",
		},
		{
			name:   "String.prototype.toLocaleUpperCase",
			expr:   `"\u0277".toLocaleUpperCase("tr")`,
			want17: "\u0277",
			want18: "\uA7DD",
		},
		{
			name:   "String.prototype.toLocaleLowerCase",
			expr:   `"\uA7DD".toLocaleLowerCase("tr")`,
			want17: "\uA7DD",
			want18: "\u0277",
		},
		{
			name:   "String.prototype.normalize NFC",
			expr:   `"a\u05c8\u0301".normalize("NFC")`,
			want17: "a\u05c8\u0301",
			want18: "\u00e1\u05c8",
		},
		{
			name:   "Intl.Segmenter grapheme",
			expr:   `String([...new Intl.Segmenter("en", {granularity: "grapheme"}).segment("a\u05c8")].length)`,
			want17: "2",
			want18: "1",
		},
		{
			name:   "Intl.Segmenter word",
			expr:   `String([...new Intl.Segmenter("en", {granularity: "word"}).segment("a\u05c8")].length)`,
			want17: "2",
			want18: "1",
		},
		{
			name:   "Intl.Segmenter sentence",
			expr:   `String([...new Intl.Segmenter("en", {granularity: "sentence"}).segment("a.\u05c8 B")].map(s => s.segment).join("|"))`,
			want17: "a.|\u05c8 B",
			want18: "a.\u05c8 |B",
		},
	}

	for _, tc := range cases {
		if got17 := evalScriptString(t, vm17, tc.expr); got17 != tc.want17 {
			t.Errorf("%s (17.0.0) = %q, want %q", tc.name, got17, tc.want17)
		}
		if got18 := evalScriptString(t, vm18, tc.expr); got18 != tc.want18 {
			t.Errorf("%s (18.0.0) = %q, want %q", tc.name, got18, tc.want18)
		}
	}
}
