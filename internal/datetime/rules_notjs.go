// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !js

package datetime

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// zoneDirs are the directories of the time zone database that the time package reads too.
var zoneDirs = [...]string{
	"/usr/share/zoneinfo/",
	"/usr/share/lib/zoneinfo/",
	"/usr/lib/locale/TZ/",
	"/etc/zoneinfo/",
}

func addPlatformZoneIDs(ids map[string]string) {}

// findZone loads the rules for an allowlisted IANA identifier in its database spelling.
func findZone(id string) loadedZone {
	target, isLink := zoneLinks[id]
	if !isLink {
		target = id
	}
	z, ok := findZoneInSources(target)
	if !ok && isLink {
		// An older database may have rules only under the link name.
		z, ok = findZoneInSources(id)
	}
	if !ok {
		return loadedZone{}
	}
	return loadedZone{
		id:      id,
		primary: primaryOfUTC(target),
		zone:    z,
		ok:      true,
	}
}

// findZoneInSources looks up the rules for name in zoneinfo directories and Go's time sources.
func findZoneInSources(name string) (Zone, bool) {
	if dir := os.Getenv("ZONEINFO"); dir != "" {
		if z, ok := findZoneInZip(dir, name); ok {
			return z, true
		}
		if runtime.GOOS != "windows" {
			if z, ok := findZoneInDir(dir, name); ok {
				return z, true
			}
		}
	}
	if runtime.GOOS != "windows" {
		for _, dir := range zoneDirs {
			if z, ok := findZoneInDir(dir, name); ok {
				return z, true
			}
		}
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return locationZone{
			loc: loc,
		}, true
	}
	return nil, false
}

// findZoneInZip loads rules for name from a zoneinfo zip archive at zipPath.
func findZoneInZip(zipPath, name string) (Zone, bool) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, false
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				return nil, false
			}
			defer rc.Close()
			data, err := io.ReadAll(rc)
			if err != nil {
				return nil, false
			}
			z, err := parseTZif(name, data)
			if err != nil {
				return nil, false
			}
			return z, true
		}
	}
	return nil, false
}

// findZoneInDir loads rules from dir, matching path components without regard to ASCII case.
func findZoneInDir(dir, name string) (Zone, bool) {
	if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
		if z, err := parseTZif(name, data); err == nil {
			return z, true
		}
	}
	path := dir
	for elem := range strings.SplitSeq(name, "/") {
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, false
		}
		found := ""
		for _, e := range entries {
			if e.Name() == elem {
				found = elem
				break
			}
			if found == "" && strings.EqualFold(e.Name(), elem) {
				found = e.Name()
			}
		}
		if found == "" {
			return nil, false
		}
		path = filepath.Join(path, found)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	z, err := parseTZif(name, data)
	if err != nil {
		return nil, false
	}
	return z, true
}

var (
	systemZoneOnce sync.Once
	systemZoneID   string
)

// localZoneName returns the IANA time zone identifier of [time.Local], or an empty string
// when it is not known.
func localZoneName() string {
	tz, ok := os.LookupEnv("TZ")
	if ok {
		tz = strings.TrimPrefix(tz, ":")
		if tz == "" {
			return "UTC"
		}
		if !filepath.IsAbs(tz) {
			return tz
		}
		return zoneNameFromPath(tz)
	}
	systemZoneOnce.Do(func() {
		systemZoneID = systemZoneName()
	})
	return systemZoneID
}

// zoneNameFromPath returns the identifier of the time zone file at path, which is the part
// after a directory named zoneinfo.
func zoneNameFromPath(path string) string {
	path = filepath.ToSlash(path)
	i := strings.LastIndex(path, "zoneinfo/")
	if i < 0 {
		return ""
	}
	return path[i+len("zoneinfo/"):]
}

func platformZoneName(tz TimeZone) string {
	return ""
}
