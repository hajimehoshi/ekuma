// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !js

package datetime_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma/internal/datetime"
)

func TestLoadZoneFromZip(t *testing.T) {
	if runtime.GOOS == "wasip1" || runtime.GOOS == "ios" {
		t.Skip("requires a subprocess to isolate the time zone caches")
	}
	const name = "America/New_York"
	if os.Getenv("EKUMA_TEST_ZONEINFO_ZIP") == "1" {
		_, _, z, ok := datetime.LoadZone("america/new_york")
		if !ok {
			t.Fatalf("LoadZone(%q) failed", name)
		}
		if got := z.OffsetSeconds(0); got != 0 {
			t.Errorf("%s offset at the Unix epoch = %d seconds, want 0", name, got)
		}
		return
	}

	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	entry, err := w.CreateHeader(&zip.FileHeader{
		Name:   name,
		Method: zip.Store,
	})
	if err != nil {
		t.Fatal(err)
	}
	// A TZif v1 file with one UTC time type and no transitions.
	data := make([]byte, 50)
	copy(data, "TZif")
	data[39] = 1 // Number of local time types.
	data[43] = 4 // Number of bytes in the abbreviation table.
	data = append(data, "UTC\x00"...)
	if _, err := entry.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "zoneinfo.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	// Go records ZONEINFO on first use, and Ekuma caches each loaded zone.
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "ZONEINFO="+path, "EKUMA_TEST_ZONEINFO_ZIP=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("test with ZONEINFO zip: %v\n%s", err, output)
	}
}

// TestLoadZone checks the identifiers of the time zones of the system's time zone database:
// a name in any case finds the zone in the case of the database, a link has the zone it
// resolves to as its primary identifier, and an identifier in zone.tab is primary.
func TestLoadZone(t *testing.T) {
	if _, _, _, ok := datetime.LoadZone("Asia/Kolkata"); !ok {
		t.Skip("no time zone database")
	}
	for _, c := range []struct {
		name string
		want string
	}{
		{
			name: "Africa/CAIRO",
			want: "Africa/Cairo",
		},
		{
			// A zone whose primary identifier is UTC.
			name: "etc/UTC",
			want: "Etc/UTC",
		},
	} {
		if id, _, _, ok := datetime.LoadZone(c.name); !ok || id != c.want {
			t.Errorf("LoadZone(%q): got %q, %v, want %q, true", c.name, id, ok, c.want)
		}
	}
	if id, primary, _, ok := datetime.LoadZone("asia/CALCUTTA"); !ok || id != "Asia/Calcutta" || primary != "Asia/Kolkata" {
		t.Errorf("LoadZone(asia/CALCUTTA): got %q, %q, %v, want Asia/Calcutta, Asia/Kolkata, true", id, primary, ok)
	}
	// The link resolves to Europe/Oslo in the database, but Jan Mayen is in Svalbard and Jan
	// Mayen, whose only zone in zone.tab is Arctic/Longyearbyen.
	if _, primary, _, ok := datetime.LoadZone("Atlantic/Jan_Mayen"); !ok || primary != "Arctic/Longyearbyen" {
		t.Errorf("LoadZone(Atlantic/Jan_Mayen): got the primary identifier %q, %v, want Arctic/Longyearbyen, true", primary, ok)
	}
	if _, oslo, _, ok := datetime.LoadZone("Europe/Oslo"); ok && oslo != "Europe/Oslo" {
		t.Errorf("LoadZone(Europe/Oslo): got the primary identifier %q, want Europe/Oslo", oslo)
	}
	if _, utc, _, ok := datetime.LoadZone("Etc/UTC"); ok && utc != "UTC" {
		t.Errorf("LoadZone(Etc/UTC): got the primary identifier %q, want UTC", utc)
	}
	if _, _, _, ok := datetime.LoadZone("Asia/Nowhere"); ok {
		t.Errorf("LoadZone(Asia/Nowhere): got true, want false")
	}
	for _, bad := range []string{"Factory", "factory"} {
		if _, _, _, ok := datetime.LoadZone(bad); ok {
			t.Errorf("LoadZone(%q): got true, want false", bad)
		}
	}
}

func TestLocationZoneExtremeSeconds(t *testing.T) {
	_, _, z, ok := datetime.LoadZone("America/New_York")
	if !ok {
		t.Skip("no time zone database")
	}
	if tr, ok := z.Transition(math.MinInt64, false); ok {
		t.Errorf("Transition(MinInt64, false) = (%d, true), want (_, false)", tr)
	}
	if tr, ok := z.Transition(math.MaxInt64, true); ok {
		t.Errorf("Transition(MaxInt64, true) = (%d, true), want (_, false)", tr)
	}
	const maxSec = 8.64e12
	if got, want := z.IsDST(math.MinInt64), z.IsDST(-maxSec); got != want {
		t.Errorf("IsDST(MinInt64) = %v, want %v", got, want)
	}
	if got, want := z.IsDST(math.MaxInt64), z.IsDST(maxSec); got != want {
		t.Errorf("IsDST(MaxInt64) = %v, want %v", got, want)
	}
}

func TestLocationZoneFooterTransitions(t *testing.T) {
	be := binary.BigEndian
	var data []byte
	for range 2 {
		data = append(data, "TZif2"...)
		data = append(data, make([]byte, 15+3*4)...)
		data = be.AppendUint32(data, 0)
		data = be.AppendUint32(data, 1)
		data = be.AppendUint32(data, 4)
		data = be.AppendUint32(data, 0)
		data = append(data, 0, 0)
		data = append(data, "LMT\x00"...)
	}
	data = append(data, "\nEST5EDT,M3.2.0,M11.1.0\n"...)
	loc, err := time.LoadLocationFromTZData("America/New_York", data)
	if err != nil {
		t.Fatal(err)
	}
	_, z, ok := datetime.ZoneOf(datetime.LocationZone(loc))
	if !ok {
		t.Fatal("ZoneOf(LocationZone(loc)) failed")
	}

	for _, tc := range []struct {
		name string
		from time.Time
		to   time.Time
	}{
		{
			name: "pre-1970 leap year 1968",
			from: time.Date(1967, 1, 1, 0, 0, 0, 0, time.UTC),
			to:   time.Date(1971, 1, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name: "post-table leap year 2040",
			from: time.Date(2039, 1, 1, 0, 0, 0, 0, time.UTC),
			to:   time.Date(2043, 1, 1, 0, 0, 0, 0, time.UTC),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var forward []int64
			for cur := tc.from.Unix(); ; {
				tr, ok := z.Transition(cur, true)
				if !ok || tr >= tc.to.Unix() {
					break
				}
				forward = append(forward, tr)
				cur = tr
			}
			var backward []int64
			for cur := tc.to.Unix(); ; {
				tr, ok := z.Transition(cur, false)
				if !ok || tr <= tc.from.Unix() {
					break
				}
				backward = append(backward, tr)
				cur = tr
			}
			slices.Reverse(backward)
			if len(forward) == 0 {
				t.Fatalf("no forward transitions found in [%s, %s)", tc.from.Format(time.RFC3339), tc.to.Format(time.RFC3339))
			}
			if !slices.Equal(forward, backward) {
				t.Errorf("forward transitions (%d) != backward transitions (%d)\nforward:  %v\nbackward: %v", len(forward), len(backward), forward, backward)
			}
		})
	}
}
