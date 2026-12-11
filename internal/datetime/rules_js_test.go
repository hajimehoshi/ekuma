// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package datetime_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/datetime"
)

// TestLoadZoneIdentifier checks that a time zone of the JavaScript host has the given name in
// the case of the database as its identifier and the IANA primary identifier, not a legacy link
// name that the host resolves it to.
func TestLoadZoneIdentifier(t *testing.T) {
	if _, _, _, ok := datetime.LoadZone("Asia/Kolkata"); !ok {
		t.Skip("the host has no time zones")
	}
	for _, c := range []struct {
		name        string
		wantID      string
		wantPrimary string
	}{
		{
			// A zone that some hosts resolve to its former name, Asia/Calcutta.
			name:        "Asia/Kolkata",
			wantID:      "Asia/Kolkata",
			wantPrimary: "Asia/Kolkata",
		},
		{
			name:        "asia/CALCUTTA",
			wantID:      "Asia/Calcutta",
			wantPrimary: "Asia/Kolkata",
		},
		{
			name:        "us/PACIFIC",
			wantID:      "US/Pacific",
			wantPrimary: "America/Los_Angeles",
		},
	} {
		if id, primary, _, ok := datetime.LoadZone(c.name); !ok || id != c.wantID || primary != c.wantPrimary {
			t.Errorf("LoadZone(%q): got %q, %q, %v, want %q, %q, true", c.name, id, primary, ok, c.wantID, c.wantPrimary)
		}
	}
}

// TestLoadZoneRejectsUnlisted checks that non-IANA / auxiliary zone names are rejected on
// both native and GOOS=js builds.
func TestLoadZoneRejectsUnlisted(t *testing.T) {
	for _, bad := range []string{"Factory", "factory", "US/Pacific-New", "SystemV/AST4", "posixrules", "localtime"} {
		if id, _, _, ok := datetime.LoadZone(bad); ok {
			t.Errorf("LoadZone(%q): got (%q, true), want false", bad, id)
		}
	}
}
