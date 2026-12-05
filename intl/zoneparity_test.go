// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma"
	_ "github.com/hajimehoshi/ekuma/intl"
)

// TestTimeZoneAllowlistParity checks that unlisted / auxiliary time zone names are rejected
// consistently across both native and GOOS=js builds, and never appear in
// Intl.supportedValuesOf("timeZone").
func TestTimeZoneAllowlistParity(t *testing.T) {
	var vm ekuma.VM
	got := evalLocale(t, vm.InitialRealm(), `
		const supported = new Set(Intl.supportedValuesOf("timeZone"));
		const bad = ["Factory", "factory", "US/Pacific-New", "SystemV/AST4", "posixrules", "localtime"];
		const errs = [];
		for (const z of bad) {
			if (supported.has(z)) {
				errs.push("supported:" + z);
			}
			try {
				new Intl.DateTimeFormat("en", { timeZone: z });
				errs.push("dtf-accepted:" + z);
			} catch (e) {
				if (!(e instanceof RangeError)) {
					errs.push("dtf-wrong-err:" + z + ":" + e.name);
				}
			}
			try {
				Temporal.ZonedDateTime.from("2024-01-01T00:00:00Z[" + z + "]");
				errs.push("temporal-accepted:" + z);
			} catch (e) {
				if (!(e instanceof RangeError)) {
					errs.push("temporal-wrong-err:" + z + ":" + e.name);
				}
			}
		}
		if (!supported.has("UTC") && !supported.has("Etc/UTC") && !supported.has("America/New_York")) {
			errs.push("missing-basic-zones");
		}
		errs.join(",");
	`)
	if got != "" {
		t.Errorf("time zone allowlist parity failures: %s", got)
	}
}
