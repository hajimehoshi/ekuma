// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package datetime

import (
	"strings"
	"sync"
	"syscall/js"
	"time"
	_ "time/tzdata" // Supply zone rules on hosts without a zoneinfo filesystem.
)

// intlZone holds the rules of a zone identified by the JavaScript host.
type intlZone struct {
	locationZone
}

func (z intlZone) Offset(t float64) (float64, string) {
	off, _ := z.locationZone.Offset(t)
	// Wasm Date strings omit the zone abbreviation.
	return off, ""
}

// hostZoneID resolves name through Intl.DateTimeFormat, or the host's default zone if name is empty.
func hostZoneID(name string) (id string) {
	intl := js.Global().Get("Intl")
	if intl.Type() != js.TypeObject {
		return ""
	}
	f := intl.Get("DateTimeFormat")
	if f.Type() != js.TypeFunction {
		return ""
	}
	opts := map[string]any{}
	if name != "" {
		opts["timeZone"] = name
	}
	// Intl.DateTimeFormat throws for an unrecognized identifier.
	defer func() {
		if recover() != nil {
			id = ""
		}
	}()
	v := f.New("en-US", opts).Call("resolvedOptions").Get("timeZone")
	if v.Type() != js.TypeString {
		return ""
	}
	return v.String()
}

// findZone looks an allowlisted IANA identifier id up in the time zones of the JavaScript host.
func findZone(id string) loadedZone {
	hostID := hostZoneID(id)
	if hostID == "" || hostID == "Local" {
		return loadedZone{}
	}
	primary := hostID
	// JavaScript hosts backed by ICU/CLDR can resolve IANA zones to legacy link names such as
	// Asia/Calcutta. Resolve those links to their IANA primary identifier.
	if target, ok := zoneLinks[primary]; ok {
		primary = target
	}
	// Offsets and the boundaries of their periods must come from the same rules.
	loc, err := time.LoadLocation(primary)
	if err != nil && hostID != primary {
		loc, err = time.LoadLocation(hostID)
	}
	if err != nil {
		return loadedZone{}
	}
	return loadedZone{
		id:      id,
		primary: primaryOfUTC(primary),
		zone: intlZone{
			locationZone: locationZone{
				loc: loc,
			},
		},
		ok: true,
	}
}

// addPlatformZoneIDs adds the time zone identifiers reported by the JavaScript host's
// Intl.supportedValuesOf("timeZone") to ids.
func addPlatformZoneIDs(ids map[string]string) {
	intl := js.Global().Get("Intl")
	if intl.Type() == js.TypeObject && intl.Get("supportedValuesOf").Type() == js.TypeFunction {
		list := intl.Call("supportedValuesOf", "timeZone")
		for i := range list.Length() {
			id := list.Index(i).String()
			ids[strings.ToLower(id)] = id
		}
	}
}

// localZoneName returns the IANA time zone identifier of time.Local, which is not the
// zone of the host on GOOS=js.
func localZoneName() string {
	return "UTC"
}

var (
	defaultHostZoneOnce sync.Once
	defaultHostZoneID   string
)

func platformZoneName(tz TimeZone) string {
	switch z := tz.(type) {
	case intlZone:
		return z.loc.String()
	case jsZone:
		defaultHostZoneOnce.Do(func() {
			defaultHostZoneID = hostZoneID("")
		})
		return defaultHostZoneID
	}
	return ""
}
