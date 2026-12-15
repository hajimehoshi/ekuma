// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package datetime_test

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/datetime"
)

func buildTZifWithFooter(version byte, footer string) []byte {
	be := binary.BigEndian
	var b []byte
	for range 2 {
		b = append(b, 'T', 'Z', 'i', 'f', version)
		b = append(b, make([]byte, 15+3*4)...)
		b = be.AppendUint32(b, 0) // tzh_timecnt
		b = be.AppendUint32(b, 1) // tzh_typecnt
		b = be.AppendUint32(b, 4) // tzh_charcnt
		b = be.AppendUint32(b, 0) // tt_utoff
		b = append(b, 0, 0)       // tt_isdst, tt_desigidx
		b = append(b, "UTC\x00"...)
	}
	b = append(b, "\n"+footer+"\n"...)
	return b
}

func TestParseTZifRuleTimeBounds(t *testing.T) {
	tests := []struct {
		name   string
		footer string
		wantV2 bool
		wantV3 bool
	}{
		{
			name:   "v2 max 24h",
			footer: "EST5EDT,M3.2.0/0,M11.1.0/24",
			wantV2: true,
			wantV3: true,
		},
		{
			name:   "v2 24:59:59",
			footer: "EST5EDT,M3.2.0/24:59:59,M11.1.0/2",
			wantV2: true,
			wantV3: true,
		},
		{
			name:   "negative rule time",
			footer: "EST5EDT,M3.2.0/-2,M11.1.0/2",
			wantV2: false,
			wantV3: true,
		},
		{
			name:   "explicit positive rule time",
			footer: "EST5EDT,M3.2.0/+2,M11.1.0/2",
			wantV2: false,
			wantV3: true,
		},
		{
			name:   "year-spanning J365/25",
			footer: "EST5EDT,0/0,J365/25",
			wantV2: false,
			wantV3: true,
		},
		{
			name:   "hour 25 on M rule",
			footer: "EST5EDT,M3.2.0/25,M11.1.0/2",
			wantV2: false,
			wantV3: true,
		},
		{
			name:   "3-digit leading-zero hour",
			footer: "EST5EDT,M3.2.0/002,M11.1.0/2",
			wantV2: false,
			wantV3: true,
		},
		{
			name:   "v3 max +167h",
			footer: "EST5EDT,M3.2.0/167,M11.1.0/2",
			wantV2: false,
			wantV3: true,
		},
		{
			name:   "v3 max -167h",
			footer: "EST5EDT,M3.2.0/-167,M11.1.0/2",
			wantV2: false,
			wantV3: true,
		},
		{
			name:   "above v3 max 168h",
			footer: "EST5EDT,M3.2.0/168,M11.1.0/2",
			wantV2: false,
			wantV3: false,
		},
		{
			name:   "4-digit hour",
			footer: "EST5EDT,M3.2.0/0100,M11.1.0/2",
			wantV2: false,
			wantV3: false,
		},
		{
			name:   "3-digit minutes",
			footer: "EST5EDT,M3.2.0/2:000,M11.1.0/2",
			wantV2: false,
			wantV3: false,
		},
		{
			name:   "3-digit seconds",
			footer: "EST5EDT,M3.2.0/2:00:000,M11.1.0/2",
			wantV2: false,
			wantV3: false,
		},
	}
	for _, tc := range tests {
		for _, v := range []struct {
			ver  byte
			want bool
		}{
			{
				ver:  '2',
				want: tc.wantV2,
			},
			{
				ver:  '3',
				want: tc.wantV3,
			},
		} {
			t.Run(tc.name+"/v"+string(v.ver), func(t *testing.T) {
				_, err := datetime.ParseTZif(buildTZifWithFooter(v.ver, tc.footer))
				if v.want {
					if err != nil {
						t.Errorf("ParseTZif(v%c, %q) failed: %v", v.ver, tc.footer, err)
					}
				} else if !errors.Is(err, datetime.ErrInvalidTZif) {
					t.Errorf("ParseTZif(v%c, %q) err = %v, want ErrInvalidTZif", v.ver, tc.footer, err)
				}
			})
		}
	}
}
