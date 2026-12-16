// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date

import (
	"slices"
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

// localeData looks up the CLDR data of a locale, inheriting it from its ancestors.
type localeData struct {
	// chain is the CLDR locale whose data applies, followed by its ancestors.
	chain []locale.CLDR
	// calendars are the tables of the calendar, the first one that has a field winning.
	calendars []cldr.Map
	iso8601   bool
}

// calendarTables returns the tables of the data of the calendar cal, each falling back to the
// ones after it.
func calendarTables(cal string) []cldr.Map {
	common := []cldr.Map{cldr.GenericData, cldr.GregorianData}
	switch cal {
	case "buddhist":
		return append([]cldr.Map{cldr.BuddhistData}, common...)
	case "chinese":
		return append([]cldr.Map{cldr.ChineseData}, common...)
	case "coptic":
		return append([]cldr.Map{cldr.CopticData}, common...)
	case "dangi":
		return append([]cldr.Map{cldr.DangiData, cldr.ChineseData}, common...)
	case "ethioaa":
		return append([]cldr.Map{cldr.EthioaaData, cldr.EthiopicData}, common...)
	case "ethiopic":
		return append([]cldr.Map{cldr.EthiopicData}, common...)
	case "hebrew":
		return append([]cldr.Map{cldr.HebrewData}, common...)
	case "indian":
		return append([]cldr.Map{cldr.IndianData}, common...)
	case "islamic-civil":
		return append([]cldr.Map{cldr.IslamicCivilData, cldr.IslamicData}, common...)
	case "islamic-tbla":
		return append([]cldr.Map{cldr.IslamicTblaData, cldr.IslamicData}, common...)
	case "islamic-umalqura":
		return append([]cldr.Map{cldr.IslamicUmalquraData, cldr.IslamicData}, common...)
	case "japanese":
		return append([]cldr.Map{cldr.JapaneseData}, common...)
	case "persian":
		return append([]cldr.Map{cldr.PersianData}, common...)
	case "roc":
		return append([]cldr.Map{cldr.ROCData}, common...)
	}
	return []cldr.Map{cldr.GregorianData}
}

type localeDataKey struct {
	locale   locale.CLDR
	calendar string
}

const maxLocaleDataCache = 256

var (
	localeDataMu    sync.RWMutex
	localeDataCache = map[localeDataKey]*localeData{}
)

func lookupLocaleData(k localeDataKey) (*localeData, bool) {
	localeDataMu.RLock()
	defer localeDataMu.RUnlock()
	d, ok := localeDataCache[k]
	return d, ok
}

func storeLocaleData(k localeDataKey, d *localeData) *localeData {
	localeDataMu.Lock()
	defer localeDataMu.Unlock()
	if existing, ok := localeDataCache[k]; ok {
		return existing
	}
	if len(localeDataCache) >= maxLocaleDataCache {
		clear(localeDataCache)
	}
	localeDataCache[k] = d
	return d
}

// localeDataFor returns the cached immutable data of the CLDR locale l for the calendar cal.
func localeDataFor(l locale.CLDR, cal string) *localeData {
	k := localeDataKey{
		locale:   l,
		calendar: cal,
	}
	if d, ok := lookupLocaleData(k); ok {
		return d
	}
	k.locale = locale.CLDR(strings.Clone(string(k.locale)))
	k.calendar = strings.Clone(k.calendar)
	return storeLocaleData(k, newLocaleData(k.locale, k.calendar))
}

// newLocaleData returns the data of the CLDR locale l for the calendar cal.
func newLocaleData(l locale.CLDR, cal string) *localeData {
	var chain []locale.CLDR
	for c, ok := l, true; ok; c, ok = locale.Parent(c) {
		chain = append(chain, c)
	}
	return &localeData{
		chain:     chain,
		calendars: calendarTables(cal),
		iso8601:   cal == "iso8601",
	}
}

// lookupStatus returns the field key of the records in m for the locale and its three-state
// status.
func (d *localeData) lookupStatus(m cldr.Map, key string) (string, cldr.FieldStatus) {
	for _, l := range d.chain {
		r, ok := m.Lookup(string(l))
		if !ok {
			continue
		}
		if v, st := cldr.Field(r, key); st != cldr.FieldMissing {
			return v, st
		}
	}
	return "", cldr.FieldMissing
}

// lookup returns the field key of the records in m for the locale.
func (d *localeData) lookup(m cldr.Map, key string) (string, bool) {
	v, st := d.lookupStatus(m, key)
	return v, st == cldr.FieldPresent
}

// tables returns the calendar tables supplying the field key or prefix.
func (d *localeData) tables(key string) []cldr.Map {
	// ISO 8601 has its own patterns and inherits names and append items from Gregorian.
	if d.iso8601 && strings.ContainsRune("FTCASIN", rune(key[0])) {
		return []cldr.Map{cldr.ISO8601Patterns}
	}
	return d.calendars
}

// calendar returns the field key of the calendar data.
func (d *localeData) calendar(key string) (string, bool) {
	for _, m := range d.tables(key) {
		switch v, st := d.lookupStatus(m, key); st {
		case cldr.FieldPresent:
			return v, true
		case cldr.FieldBlocked:
			return "", false
		}
	}
	return "", false
}

// calendarFields returns the fields of the calendar data whose keys start with prefix, by
// their keys without the prefix.
func (d *localeData) calendarFields(prefix string) map[string]string {
	out := map[string]string{}
	var blocked map[string]bool
	for _, m := range d.tables(prefix) {
		for _, l := range d.chain {
			r, ok := m.Lookup(string(l))
			if !ok {
				continue
			}
			for k, fv := range cldr.RecordFields(r) {
				k, ok := strings.CutPrefix(k, prefix)
				if !ok || blocked[k] {
					continue
				}
				if _, ok := out[k]; ok {
					continue
				}
				if fv.Blocked {
					if blocked == nil {
						blocked = map[string]bool{}
					}
					blocked[k] = true
				} else {
					out[k] = fv.Value
				}
			}
		}
	}
	return out
}

// sortedKeys returns the keys of m sorted.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// numberSymbol returns the number symbol of the locale for the numbering system nu, with the
// key of the records of cldr.NumberData.
func (d *localeData) numberSymbol(nu, key string) string {
	if v, ok := d.lookup(cldr.NumberData, nu+"."+key); ok {
		return v
	}
	v, _ := d.lookup(cldr.NumberData, "latn."+key)
	return v
}

// allowedHours returns the hour formats that the locale tag t allows, most preferred first,
// and its preferred hour letter.
func allowedHours(t locale.Tag) (allowed []string, preferred byte) {
	lang := t.Language
	r := t.EffectiveRegion()
	if t.Language == "" || t.Language == "und" || t.Region == "" {
		if max, ok := locale.AddLikelySubtags(t.LanguageID); ok {
			lang = max.Language
		}
	}
	a, ok := cldr.AllowedHours.Lookup(lang + "-" + r)
	p, _ := cldr.PreferredHours.Lookup(lang + "-" + r)
	if !ok {
		a, ok = cldr.AllowedHours.Lookup(r)
		p, _ = cldr.PreferredHours.Lookup(r)
	}
	if !ok {
		return []string{"H"}, 'H'
	}
	if p == "" {
		p = "H"
	}
	return strings.Fields(a), p[0]
}
