// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package datetime

import (
	"math"
	"sync"
	"syscall/js"
	"time"
)

// Local returns the time zone of the JavaScript host.
func Local() TimeZone {
	return localZone()
}

var localZone = sync.OnceValue(func() TimeZone {
	id := hostZoneID("")
	sc := scanner{
		s: id,
	}
	if offset, ok := sc.utcOffset(true); ok && sc.done() {
		if offMs, ok := ExactOffsetMsFromFloat(offset); ok {
			if sec, ok := offMs.TruncateToSeconds(); ok {
				return intlZone{
					locationZone: locationZone{
						loc: time.FixedZone(id, sec.Seconds()),
					},
				}
			}
		}
	}
	return jsZone{
		id: id,
	}
})

// jsZone is the time zone of the Date objects of the JavaScript host.
type jsZone struct {
	id string
}

var jsDate = js.Global().Get("Date")

func (jsZone) Offset(t float64) (float64, string) {
	t = math.Trunc(math.Max(-maxTime, math.Min(maxTime, t))) + 0
	d := jsDate.New(t)
	local := MakeDate(
		MakeDay(
			d.Call("getFullYear").Float(),
			d.Call("getMonth").Float(),
			d.Call("getDate").Float(),
		),
		MakeTime(
			d.Call("getHours").Float(),
			d.Call("getMinutes").Float(),
			d.Call("getSeconds").Float(),
			d.Call("getMilliseconds").Float(),
		),
	)
	off, ok := ExactOffsetMsFromFloat(local - t + 0)
	if !ok {
		return 0, ""
	}
	return off.Milliseconds(), ""
}
