// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	_ "github.com/hajimehoshi/ekuma/intl"
)

func TestSubChunkWorkBudget(t *testing.T) {
	ctx := t.Context()

	const maxAllocGapBudget = 4 << 20
	maxFirstPollDuration := 5 * time.Second
	if raceEnabled || runtime.GOARCH == "wasm" {
		maxFirstPollDuration = 15 * time.Second
	}

	sizes := []int{128, 512, 1024, 4096, 16384}
	if testing.Short() || limits.SmallAddressSpace {
		sizes = []int{128, 1024, 4096}
	}

	// itersFor returns an iteration count whose cumulative byte/element work
	// exceeds poll.Interval several times over without relying on huge loops.
	itersFor := func(size int) int {
		return max(32, (8*poll.Interval)/size)
	}

	type kernelCase struct {
		name  string
		build func(size, iters int) (setup, run string)
	}

	cases := []kernelCase{
		// RegExp family: miss paths, sticky/global literal scans, short-capture
		// replaces, and duplicate named-capture backreferences.
		{
			name: "RegExp_MissLiteral",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d) + "b";
					const re = new RegExp("a".repeat(%d) + "c");
				`, size-1, size-1)
				run := fmt.Sprintf(`
					let hits = 0;
					for (let i = 0; i < %d; i++) {
						if (re.test(s)) hits++;
					}
					hits;
				`, iters)
				return setup, run
			},
		},
		{
			name: "RegExp_StickyLiteralScan",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d) + "b";
					const re = new RegExp("a".repeat(%d) + "c", "y");
				`, size-1, size-1)
				run := fmt.Sprintf(`
					let hits = 0;
					for (let i = 0; i < %d; i++) {
						re.lastIndex = 0;
						if (re.test(s)) hits++;
					}
					hits;
				`, iters)
				return setup, run
			},
		},
		{
			name: "RegExp_GlobalLiteralScan",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d);
					const re = /z/g;
				`, size)
				run := fmt.Sprintf(`
					let hits = 0;
					for (let i = 0; i < %d; i++) {
						re.lastIndex = 0;
						if (re.exec(s) !== null) hits++;
					}
					hits;
				`, iters)
				return setup, run
			},
		},
		{
			name: "RegExp_ShortCaptureReplace",
			build: func(size, iters int) (string, string) {
				reps := max(1, size/4)
				setup := fmt.Sprintf(`
					const s = "ab12".repeat(%d);
					const re = /(ab)(\d\d)/g;
				`, reps)
				run := fmt.Sprintf(`
					let total = 0;
					for (let i = 0; i < %d; i++) {
						total += s.replace(re, "$2$1").length;
					}
					total;
				`, iters)
				return setup, run
			},
		},
		{
			name: "RegExp_DupNamedBackref",
			build: func(size, iters int) (string, string) {
				half := max(16, size/2)
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d) + "b";
					const re = new RegExp("(?<a>" + "x".repeat(%d) + ")\\k<a>|(?<a>" + "a".repeat(%d) + ")\\k<a>");
				`, 2*half-1, half, half)
				run := fmt.Sprintf(`
					let hits = 0;
					for (let i = 0; i < %d; i++) {
						if (re.test(s)) hits++;
					}
					hits;
				`, iters)
				return setup, run
			},
		},

		// String family: indexOf, includes, replace, replaceAll, split, localeCompare.
		{
			name: "String_IndexOf",
			build: func(size, iters int) (string, string) {
				needleLen := max(16, size/2)
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d);
					const needle = "a".repeat(%d) + "b";
				`, size, needleLen-1)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.indexOf(needle);
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_Includes",
			build: func(size, iters int) (string, string) {
				needleLen := max(16, size/2)
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d);
					const needle = "a".repeat(%d) + "b";
				`, size, needleLen-1)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						if (s.includes(needle)) acc++;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_Replace",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d);
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.replace("z", "y").length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_ReplaceAll",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d);
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.replaceAll("z", "y").length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_Split",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d);
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.split("z").length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_LocaleCompare",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const a = "a".repeat(%d) + "b";
					const b = "a".repeat(%d) + "c";
				`, size-1, size-1)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += a.localeCompare(b);
					}
					acc;
				`, iters)
				return setup, run
			},
		},

		// Array and TypedArray family: copyWithin, slice, join, concat, unshift, splice.
		{
			name: "Array_CopyWithin",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const arr = new Array(%d);
					for (let i = 0; i < arr.length; i++) arr[i] = i;
				`, size)
				run := fmt.Sprintf(`
					for (let i = 0; i < %d; i++) {
						arr.copyWithin(1, 0, arr.length - 1);
					}
					arr[arr.length - 1];
				`, iters)
				return setup, run
			},
		},
		{
			name: "Array_Slice",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const arr = new Array(%d);
					for (let i = 0; i < arr.length; i++) arr[i] = i;
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += arr.slice().length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Array_Join",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const arr = new Array(%d).fill("a");
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += arr.join(",").length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Array_Concat",
			build: func(size, iters int) (string, string) {
				half := max(16, size/2)
				setup := fmt.Sprintf(`
					const a = new Array(%d).fill(1);
					const b = new Array(%d).fill(2);
				`, half, half)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += a.concat(b).length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Array_Unshift",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const arr = new Array(%d).fill(1);
				`, size)
				run := fmt.Sprintf(`
					for (let i = 0; i < %d; i++) {
						arr.unshift(i);
						arr.pop();
					}
					arr.length;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Array_Splice",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const arr = new Array(%d).fill(1);
				`, size)
				run := fmt.Sprintf(`
					for (let i = 0; i < %d; i++) {
						arr.splice(0, 1, i);
						arr.splice(1, 0, i);
						arr.pop();
					}
					arr.length;
				`, iters)
				return setup, run
			},
		},
		{
			name: "TypedArray_CopyWithin",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const ta = new Uint8Array(%d);
					for (let i = 0; i < ta.length; i++) ta[i] = i & 0xff;
				`, size+1)
				run := fmt.Sprintf(`
					for (let i = 0; i < %d; i++) {
						ta.copyWithin(1, 0, %d);
					}
					ta[ta.length - 1];
				`, iters, size)
				return setup, run
			},
		},
		{
			name: "TypedArray_Slice",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const ta = new Uint8Array(%d);
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += ta.slice().length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "TypedArray_Join",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const ta = new Uint8Array(%d);
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += ta.join(",").length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},

		// Large-key property lookups and Map/Set string lookups.
		{
			name: "Prop_InLookup",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const prefix = "k" + "a".repeat(%d);
					const k1 = prefix + "1";
					const k2 = prefix + "2";
					const o = { [k1]: 1 };
				`, size-2)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						if (k2 in o) acc++;
						if (k1 in o) acc++;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Prop_GetLookup",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const prefix = "k" + "a".repeat(%d);
					const k1 = prefix + "1";
					const k2 = prefix + "2";
					const o = { [k1]: 1 };
				`, size-2)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += (o[k1] | 0) + (o[k2] | 0);
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Map_StringLookup",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const prefix = "m" + "a".repeat(%d);
					const k1 = prefix + "1";
					const k2 = prefix + "2";
					const m = new Map([[k1, 1]]);
				`, size-2)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						if (m.has(k2)) acc++;
						acc += m.get(k1);
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Set_StringLookup",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const prefix = "s" + "a".repeat(%d);
					const k1 = prefix + "1";
					const k2 = prefix + "2";
					const s = new Set([k1]);
				`, size-2)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						if (s.has(k2)) acc++;
						if (s.has(k1)) acc++;
					}
					acc;
				`, iters)
				return setup, run
			},
		},

		// BigInt family: arithmetic, comparison, and string conversion.
		{
			name: "BigInt_Arith",
			build: func(size, iters int) (string, string) {
				bits := size * 8
				setup := fmt.Sprintf(`
					const a = (1n << %dn) + 12345n;
					const b = (1n << %dn) + 67890n;
				`, bits, bits)
				run := fmt.Sprintf(`
					let c = 0n;
					for (let i = 0; i < %d; i++) {
						c = (a + b) ^ a;
					}
					c;
				`, iters)
				return setup, run
			},
		},
		{
			name: "BigInt_Compare",
			build: func(size, iters int) (string, string) {
				bits := size * 8
				setup := fmt.Sprintf(`
					const a = (1n << %dn) + 1n;
					const b = (1n << %dn) + 2n;
				`, bits, bits)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						if (a < b && a !== b) acc++;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "BigInt_ToString",
			build: func(size, iters int) (string, string) {
				bits := size * 8
				setup := fmt.Sprintf(`
					const a = (1n << %dn) + 123456789n;
				`, bits)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += a.toString(16).length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},

		// JSON family: JSON.stringify and JSON.parse on sub-chunk objects/arrays.
		{
			name: "JSON_Stringify",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const obj = { s: "a".repeat(%d), arr: [1, 2, 3, 4] };
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += JSON.stringify(obj).length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "JSON_Parse",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const raw = JSON.stringify({ s: "a".repeat(%d), arr: [1, 2, 3, 4] });
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += JSON.parse(raw).s.length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "JSON_ParseMalformed",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const raw = '"' + "a".repeat(%d);
				`, size)
				run := fmt.Sprintf(`
					let errs = 0;
					for (let i = 0; i < %d; i++) {
						try {
							JSON.parse(raw);
						} catch {
							errs++;
						}
					}
					errs;
				`, iters)
				return setup, run
			},
		},

		// Surrogate-splitting String slice, substring, indexOf, includes, lastIndexOf.
		{
			name: "String_SurrogateSlice",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "😀" + "a".repeat(%d) + "😀";
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.slice(1).length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_SurrogateSubstring",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "😀" + "a".repeat(%d) + "😀";
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.substring(1, s.length - 1).length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_SurrogateIndexOf",
			build: func(size, iters int) (string, string) {
				reps := max(32, size/2)
				setup := fmt.Sprintf(`
					const s = "😀".repeat(%d);
					const needle = "\uDC00" + "a".repeat(32);
				`, reps)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.indexOf(needle);
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_SurrogateIncludes",
			build: func(size, iters int) (string, string) {
				reps := max(32, size/2)
				setup := fmt.Sprintf(`
					const s = "😀".repeat(%d);
					const needle = "\uDC00" + "a".repeat(32);
				`, reps)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						if (s.includes(needle)) acc++;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_SurrogateLastIndexOf",
			build: func(size, iters int) (string, string) {
				reps := max(32, size/2)
				setup := fmt.Sprintf(`
					const s = "😀".repeat(%d);
					const needle = "\uDC00" + "a".repeat(32);
				`, reps)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.lastIndexOf(needle);
					}
					acc;
				`, iters)
				return setup, run
			},
		},

		// Uint8Array Base64 and Hex encode/decode.
		{
			name: "Uint8Array_ToBase64",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const ta = new Uint8Array(%d);
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += ta.toBase64().length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Uint8Array_ToHex",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const ta = new Uint8Array(%d);
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += ta.toHex().length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Uint8Array_FromBase64",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "AAAA".repeat(%d);
				`, max(1, size/4))
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += Uint8Array.fromBase64(s).length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Uint8Array_FromHex",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "ab".repeat(%d);
				`, max(1, size/2))
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += Uint8Array.fromHex(s).length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},

		// String padStart, repeat, case mapping, isWellFormed, normalize.
		{
			name: "String_PadStart",
			build: func(size, iters int) (string, string) {
				// Use 2*size so size=4096 exercises the 4096 < need < 65536 band even under -short.
				target := 2 * size
				setup := `const s = "x";`
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.padStart(%d, "ab").length;
					}
					acc;
				`, iters, target)
				return setup, run
			},
		},
		{
			name: "String_Repeat",
			build: func(size, iters int) (string, string) {
				setup := `const s = "abcd";`
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.repeat(%d).length;
					}
					acc;
				`, iters, max(1, size/4))
				return setup, run
			},
		},
		{
			name: "String_ToUpperCaseASCII",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const lower = "a".repeat(%d);
					const upper = "A".repeat(%d);
				`, size, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += lower.toUpperCase().length + upper.toUpperCase().length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_ToLowerCaseNonASCII",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "É".repeat(%d);
				`, max(1, size/2))
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.toLowerCase().length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Error_ToString",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const e = new Error("e".repeat(%d));
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += e.toString().length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_IsWellFormed",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "é".repeat(%d);
				`, max(1, size/2))
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						if (s.isWellFormed()) acc++;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_NormalizeNFC",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "é".repeat(%d);
				`, max(1, size/2))
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.normalize("NFC").length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "URI_Encode",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d);
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += encodeURI(s).length + encodeURIComponent(s).length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "NumConv_ParseIntFloat",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "0".repeat(%d) + "42";
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += parseInt(s, 10) + parseFloat(s);
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_StartsWithEndsWith",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d);
					const p = "a".repeat(%d);
				`, size, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						if (s.startsWith(p) && s.endsWith(p)) acc++;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_TrimSubChunk",
			build: func(size, iters int) (string, string) {
				ws := min(size, 12000)
				setup := fmt.Sprintf(`
					const sStart = " ".repeat(%d) + "x";
					const sEnd = "x" + " ".repeat(%d);
				`, ws, ws)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += sStart.trimStart().length + sEnd.trimEnd().length + sStart.trim().length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Symbol_And_Object_ToString",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const sym = Symbol("a".repeat(%d));
					const tagged = { [Symbol.toStringTag]: "a".repeat(%d) };
				`, size, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += sym.toString().length + Object.prototype.toString.call(tagged).length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_HTMLWrapper",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "a".repeat(%d);
				`, size)
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.bold().length + "x".link(s).length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "String_ToWellFormed",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const s = "\uD800".repeat(%d);
				`, max(1, (size+2)/3))
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += s.toWellFormed().length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
		{
			name: "Intl_ListFormatFormat",
			build: func(size, iters int) (string, string) {
				setup := fmt.Sprintf(`
					const lf = new Intl.ListFormat("en");
					const items = ["a".repeat(%d), "b".repeat(%d)];
				`, max(1, size/2), max(1, size/2))
				run := fmt.Sprintf(`
					let acc = 0;
					for (let i = 0; i < %d; i++) {
						acc += lf.format(items).length;
					}
					acc;
				`, iters)
				return setup, run
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, size := range sizes {
				iters := itersFor(size)
				t.Run(fmt.Sprintf("size=%d", size), func(t *testing.T) {
					setup, run := tc.build(size, iters)
					var vm ekuma.VM
					if setup != "" {
						if _, err := runScript(ctx, &vm, "setup.js", setup); err != nil {
							t.Fatalf("setup failed: %v", err)
						}
					}
					script, err := vm.ParseScript(ctx, tc.name+".js", run)
					if err != nil {
						t.Fatalf("ParseScript failed: %v", err)
					}
					start := time.Now()
					var evalErr error
					polls, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
						_, evalErr = script.Evaluate(ctx)
					})
					elapsed := time.Since(start)
					if size >= poll.WorkThreshold {
						if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
							t.Errorf("size=%d iters=%d: error = %v (polls=%d, elapsed=%v), want %v",
								size, iters, evalErr, polls, elapsed, ekuma.ErrPollBudgetExceeded)
						}
					} else if evalErr != nil && !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
						t.Errorf("size=%d iters=%d: unexpected error = %v (polls=%d, elapsed=%v)",
							size, iters, evalErr, polls, elapsed)
					}
					if !raceEnabled && !validateEnabled && gap > maxAllocGapBudget {
						t.Errorf("size=%d iters=%d: maxAllocGap = %d MiB (%d), want <= %d MiB",
							size, iters, gap>>20, gap, maxAllocGapBudget>>20)
					}
					if elapsed > maxFirstPollDuration {
						t.Errorf("size=%d iters=%d: first poll took %v, want <= %v",
							size, iters, elapsed, maxFirstPollDuration)
					}
				})
			}
		})
	}
}

func FuzzPollWorkAccounting(f *testing.F) {
	// Seeds covering each sub-chunk operation family and multi-op combinations.
	seeds := [][]byte{
		{0, 64, 0, 1, 2},     // RegExp miss & sticky
		{1, 128, 2, 3, 4},    // RegExp global & capture replace
		{2, 200, 5, 6, 7},    // String indexOf / includes / replace
		{3, 96, 8, 9, 10},    // String replaceAll / split / localeCompare
		{4, 160, 11, 12, 13}, // Array copyWithin / slice / join
		{5, 110, 14, 15, 16}, // Array concat / unshift / splice
		{6, 220, 17, 18, 19}, // TypedArray copyWithin / slice / join
		{7, 140, 20, 21, 22}, // Large-key property & Map/Set lookups
		{8, 180, 23, 24, 25}, // BigInt arith / compare / toString
		{9, 150, 26, 27, 4},  // JSON stringify / parse / backref
	}
	for _, s := range seeds {
		f.Add(s)
	}

	const maxAllocGapBudget = 8 << 20
	maxElapsed := 5 * time.Second
	if raceEnabled || runtime.GOARCH == "wasm" {
		maxElapsed = 15 * time.Second
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 3 {
			return
		}
		if len(data) > 16 {
			data = data[:16]
		}

		ctx := context.Background()
		setup, run, size := buildPollWorkFuzzScript(data)

		var vm ekuma.VM
		if _, err := runScript(ctx, &vm, "setup.js", setup); err != nil {
			t.Fatalf("setup failed: %v\nsetup:\n%s", err, setup)
		}
		script, err := vm.ParseScript(ctx, "pollwork.js", run)
		if err != nil {
			t.Fatalf("ParseScript failed: %v\nrun:\n%s", err, run)
		}

		start := time.Now()
		var evalErr error
		_, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
			_, evalErr = script.Evaluate(ctx)
		})
		elapsed := time.Since(start)

		if evalErr != nil && !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
			if _, ok := errors.AsType[*ekuma.ScriptError](evalErr); !ok {
				t.Errorf("unexpected error %T: %v\nsetup:\n%s\nrun:\n%s", evalErr, evalErr, setup, run)
			}
		}
		if size >= poll.WorkThreshold && evalErr == nil {
			t.Errorf("size=%d completed without polling\nsetup:\n%s\nrun:\n%s", size, setup, run)
		}
		if errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
			checkUnusable(t, func() {
				_ = vm.Global()
			})
		}
		if !raceEnabled && !validateEnabled && gap > maxAllocGapBudget {
			t.Errorf("maxAllocGap = %d MiB (%d), want <= %d MiB\nsetup:\n%s\nrun:\n%s",
				gap>>20, gap, maxAllocGapBudget>>20, setup, run)
		}
		if elapsed > maxElapsed {
			t.Errorf("elapsed = %v, want <= %v\nsetup:\n%s\nrun:\n%s", elapsed, maxElapsed, setup, run)
		}
	})
}

func buildPollWorkFuzzScript(data []byte) (setup, run string, size int) {
	// Payload size in [64, 8192] bytes.
	size = 64 + (int(data[1])%128)*64
	// Choose 1..3 operations from the sub-chunk families.
	opCount := 1 + int(data[0])%3
	// Enough iterations so cumulative work exceeds poll.Interval.
	iters := min(max(16, (4*poll.Interval)/(size*opCount)), 2048)

	var sb strings.Builder
	var rb strings.Builder
	rb.WriteString("let __acc = 0;\n")
	fmt.Fprintf(&rb, "for (let __i = 0; __i < %d; __i++) {\n", iters)

	for idx := range opCount {
		op := int(data[(2+idx)%len(data)]) % 28
		tag := fmt.Sprintf("_%d", idx)
		switch op {
		case 0:
			// RegExp literal miss.
			fmt.Fprintf(&sb, "const s%s = 'a'.repeat(%d) + 'b';\n", tag, size-1)
			fmt.Fprintf(&sb, "const re%s = new RegExp('a'.repeat(%d) + 'c');\n", tag, size-1)
			fmt.Fprintf(&rb, "  if (re%s.test(s%s)) __acc++;\n", tag, tag)
		case 1:
			// RegExp sticky literal scan.
			fmt.Fprintf(&sb, "const s%s = 'a'.repeat(%d) + 'b';\n", tag, size-1)
			fmt.Fprintf(&sb, "const re%s = new RegExp('a'.repeat(%d) + 'c', 'y');\n", tag, size-1)
			fmt.Fprintf(&rb, "  re%s.lastIndex = 0; if (re%s.test(s%s)) __acc++;\n", tag, tag, tag)
		case 2:
			// RegExp global literal scan.
			fmt.Fprintf(&sb, "const s%s = 'a'.repeat(%d);\n", tag, size)
			fmt.Fprintf(&sb, "const re%s = /z/g;\n", tag)
			fmt.Fprintf(&rb, "  re%s.lastIndex = 0; if (re%s.exec(s%s) !== null) __acc++;\n", tag, tag, tag)
		case 3:
			// RegExp short-capture replace.
			fmt.Fprintf(&sb, "const s%s = 'ab12'.repeat(%d);\n", tag, max(1, size/4))
			fmt.Fprintf(&sb, "const re%s = /(ab)(\\d\\d)/g;\n", tag)
			fmt.Fprintf(&rb, "  __acc += s%s.replace(re%s, '$2$1').length;\n", tag, tag)
		case 4:
			// RegExp duplicate named-capture backref.
			half := max(16, size/2)
			fmt.Fprintf(&sb, "const s%s = 'a'.repeat(%d) + 'b';\n", tag, 2*half-1)
			fmt.Fprintf(&sb, "const re%s = new RegExp('(?<a>' + 'x'.repeat(%d) + ')\\\\k<a>|(?<a>' + 'a'.repeat(%d) + ')\\\\k<a>');\n", tag, half, half)
			fmt.Fprintf(&rb, "  if (re%s.test(s%s)) __acc++;\n", tag, tag)
		case 5:
			// String indexOf.
			fmt.Fprintf(&sb, "const s%s = 'a'.repeat(%d);\n", tag, size)
			fmt.Fprintf(&sb, "const n%s = 'a'.repeat(%d) + 'b';\n", tag, max(8, size/2-1))
			fmt.Fprintf(&rb, "  __acc += s%s.indexOf(n%s);\n", tag, tag)
		case 6:
			// String includes.
			fmt.Fprintf(&sb, "const s%s = 'a'.repeat(%d);\n", tag, size)
			fmt.Fprintf(&sb, "const n%s = 'a'.repeat(%d) + 'b';\n", tag, max(8, size/2-1))
			fmt.Fprintf(&rb, "  if (s%s.includes(n%s)) __acc++;\n", tag, tag)
		case 7:
			// String replace.
			fmt.Fprintf(&sb, "const s%s = 'a'.repeat(%d);\n", tag, size)
			fmt.Fprintf(&rb, "  __acc += s%s.replace('z', 'y').length;\n", tag)
		case 8:
			// String replaceAll.
			fmt.Fprintf(&sb, "const s%s = 'a'.repeat(%d);\n", tag, size)
			fmt.Fprintf(&rb, "  __acc += s%s.replaceAll('z', 'y').length;\n", tag)
		case 9:
			// String split.
			fmt.Fprintf(&sb, "const s%s = 'a'.repeat(%d);\n", tag, size)
			fmt.Fprintf(&rb, "  __acc += s%s.split('z').length;\n", tag)
		case 10:
			// String localeCompare.
			fmt.Fprintf(&sb, "const a%s = 'a'.repeat(%d) + 'b';\n", tag, size-1)
			fmt.Fprintf(&sb, "const b%s = 'a'.repeat(%d) + 'c';\n", tag, size-1)
			fmt.Fprintf(&rb, "  __acc += a%s.localeCompare(b%s);\n", tag, tag)
		case 11:
			// Array copyWithin.
			fmt.Fprintf(&sb, "const arr%s = new Array(%d).fill(1);\n", tag, size)
			fmt.Fprintf(&rb, "  arr%s.copyWithin(1, 0, arr%s.length - 1);\n", tag, tag)
		case 12:
			// Array slice.
			fmt.Fprintf(&sb, "const arr%s = new Array(%d).fill(1);\n", tag, size)
			fmt.Fprintf(&rb, "  __acc += arr%s.slice().length;\n", tag)
		case 13:
			// Array join.
			fmt.Fprintf(&sb, "const arr%s = new Array(%d).fill('a');\n", tag, size)
			fmt.Fprintf(&rb, "  __acc += arr%s.join(',').length;\n", tag)
		case 14:
			// Array concat.
			half := max(16, size/2)
			fmt.Fprintf(&sb, "const a%s = new Array(%d).fill(1);\n", tag, half)
			fmt.Fprintf(&sb, "const b%s = new Array(%d).fill(2);\n", tag, half)
			fmt.Fprintf(&rb, "  __acc += a%s.concat(b%s).length;\n", tag, tag)
		case 15:
			// Array unshift + pop.
			fmt.Fprintf(&sb, "const arr%s = new Array(%d).fill(1);\n", tag, size)
			fmt.Fprintf(&rb, "  arr%s.unshift(__i); arr%s.pop();\n", tag, tag)
		case 16:
			// Array splice.
			fmt.Fprintf(&sb, "const arr%s = new Array(%d).fill(1);\n", tag, size)
			fmt.Fprintf(&rb, "  arr%s.splice(0, 1, __i); arr%s.splice(1, 0, __i); arr%s.pop();\n", tag, tag, tag)
		case 17:
			// TypedArray copyWithin.
			fmt.Fprintf(&sb, "const ta%s = new Uint8Array(%d);\n", tag, size+1)
			fmt.Fprintf(&rb, "  ta%s.copyWithin(1, 0, %d);\n", tag, size)
		case 18:
			// TypedArray slice.
			fmt.Fprintf(&sb, "const ta%s = new Uint8Array(%d);\n", tag, size)
			fmt.Fprintf(&rb, "  __acc += ta%s.slice().length;\n", tag)
		case 19:
			// TypedArray join.
			fmt.Fprintf(&sb, "const ta%s = new Uint8Array(%d);\n", tag, size)
			fmt.Fprintf(&rb, "  __acc += ta%s.join(',').length;\n", tag)
		case 20:
			// Large-key property in lookup.
			fmt.Fprintf(&sb, "const p%s = 'k' + 'a'.repeat(%d);\n", tag, size-2)
			fmt.Fprintf(&sb, "const k1%s = p%s + '1', k2%s = p%s + '2';\n", tag, tag, tag, tag)
			fmt.Fprintf(&sb, "const o%s = { [k1%s]: 1 };\n", tag, tag)
			fmt.Fprintf(&rb, "  if (k2%s in o%s) __acc++;\n", tag, tag)
		case 21:
			// Large-key property get lookup.
			fmt.Fprintf(&sb, "const p%s = 'k' + 'a'.repeat(%d);\n", tag, size-2)
			fmt.Fprintf(&sb, "const k1%s = p%s + '1', k2%s = p%s + '2';\n", tag, tag, tag, tag)
			fmt.Fprintf(&sb, "const o%s = { [k1%s]: 1 };\n", tag, tag)
			fmt.Fprintf(&rb, "  __acc += (o%s[k1%s] | 0) + (o%s[k2%s] | 0);\n", tag, tag, tag, tag)
		case 22:
			// Map string lookup.
			fmt.Fprintf(&sb, "const p%s = 'm' + 'a'.repeat(%d);\n", tag, size-2)
			fmt.Fprintf(&sb, "const k1%s = p%s + '1', k2%s = p%s + '2';\n", tag, tag, tag, tag)
			fmt.Fprintf(&sb, "const m%s = new Map([[k1%s, 1]]);\n", tag, tag)
			fmt.Fprintf(&rb, "  if (m%s.has(k2%s)) __acc++; __acc += m%s.get(k1%s);\n", tag, tag, tag, tag)
		case 23:
			// Set string lookup.
			fmt.Fprintf(&sb, "const p%s = 's' + 'a'.repeat(%d);\n", tag, size-2)
			fmt.Fprintf(&sb, "const k1%s = p%s + '1', k2%s = p%s + '2';\n", tag, tag, tag, tag)
			fmt.Fprintf(&sb, "const st%s = new Set([k1%s]);\n", tag, tag)
			fmt.Fprintf(&rb, "  if (st%s.has(k2%s)) __acc++;\n", tag, tag)
		case 24:
			// BigInt arithmetic.
			bits := size * 8
			fmt.Fprintf(&sb, "const biA%s = (1n << %dn) + 123n, biB%s = (1n << %dn) + 456n;\n", tag, bits, tag, bits)
			fmt.Fprintf(&rb, "  if (((biA%s + biB%s) & 1n) === 1n) __acc++;\n", tag, tag)
		case 25:
			// BigInt comparison.
			bits := size * 8
			fmt.Fprintf(&sb, "const biA%s = (1n << %dn) + 1n, biB%s = (1n << %dn) + 2n;\n", tag, bits, tag, bits)
			fmt.Fprintf(&rb, "  if (biA%s < biB%s) __acc++;\n", tag, tag)
		case 26:
			// BigInt toString.
			bits := size * 8
			fmt.Fprintf(&sb, "const biA%s = (1n << %dn) + 987654321n;\n", tag, bits)
			fmt.Fprintf(&rb, "  __acc += biA%s.toString(16).length;\n", tag)
		case 27:
			// JSON stringify and parse.
			fmt.Fprintf(&sb, "const jObj%s = { s: 'a'.repeat(%d), n: 42 };\n", tag, size)
			fmt.Fprintf(&sb, "const jRaw%s = JSON.stringify(jObj%s);\n", tag, tag)
			fmt.Fprintf(&rb, "  __acc += JSON.stringify(jObj%s).length + JSON.parse(jRaw%s).s.length;\n", tag, tag)
		}
	}

	rb.WriteString("}\n__acc;\n")
	return sb.String(), rb.String(), size
}

func TestSurrogateSplittingSlicePollBudget(t *testing.T) {
	ctx := t.Context()

	largeLen := 16 << 20
	if limits.SmallAddressSpace {
		largeLen = 4 << 20
	}
	const maxAllocGapBudget = 4 << 20

	cases := []struct {
		name  string
		setup string
		run   string
	}{
		{
			name:  "Large_SliceLeading",
			setup: fmt.Sprintf(`const s = "😀" + "a".repeat(%d);`, largeLen),
			run:   `s.slice(1).length;`,
		},
		{
			name:  "Large_SliceTrailing",
			setup: fmt.Sprintf(`const s = "a".repeat(%d) + "😀";`, largeLen),
			run:   `s.slice(0, s.length - 1).length;`,
		},
		{
			name:  "Large_SubstringLeading",
			setup: fmt.Sprintf(`const s = "😀" + "a".repeat(%d);`, largeLen),
			run:   `s.substring(1).length;`,
		},
		{
			name:  "Loop32K_SliceLeading",
			setup: `const s = "😀" + "a".repeat(32768);`,
			run: `
				let acc = 0;
				for (let i = 0; i < 16; i++) acc += s.slice(1).length;
				acc;
			`,
		},
		{
			name:  "Loop32K_SliceTrailing",
			setup: `const s = "a".repeat(32768) + "😀";`,
			run: `
				let acc = 0;
				for (let i = 0; i < 16; i++) acc += s.slice(0, s.length - 1).length;
				acc;
			`,
		},
		{
			name:  "Loop32K_SubstringLeading",
			setup: `const s = "😀" + "a".repeat(32768);`,
			run: `
				let acc = 0;
				for (let i = 0; i < 16; i++) acc += s.substring(1).length;
				acc;
			`,
		},
		{
			name:  "RegExp_ExecSurrogateCapture",
			setup: fmt.Sprintf(`const lead = "😀" + "a".repeat(%d); const re = /\uDE00a+/;`, largeLen),
			run:   `re.exec(lead)[0].length;`,
		},
		{
			name:  "Loop16x_SurrogateIndexOf",
			setup: `const s = "😀".repeat(16000); const needle = "\uDC00" + "a".repeat(32);`,
			run: `
				let acc = 0;
				for (let i = 0; i < 16; i++) acc += s.indexOf(needle);
				acc;
			`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var vm ekuma.VM
			if _, err := runScript(ctx, &vm, "setup.js", tc.setup); err != nil {
				t.Fatalf("setup failed: %v", err)
			}
			script, err := vm.ParseScript(ctx, tc.name+".js", tc.run)
			if err != nil {
				t.Fatalf("ParseScript failed: %v", err)
			}
			var evalErr error
			polls, gap := ekuma.MeasureVMPoll(&vm, 1, func() {
				_, evalErr = script.Evaluate(ctx)
			})
			if !errors.Is(evalErr, ekuma.ErrPollBudgetExceeded) {
				t.Errorf("error = %v (polls=%d, gap=%d), want %v", evalErr, polls, gap, ekuma.ErrPollBudgetExceeded)
			}
			if !raceEnabled && !validateEnabled && gap > maxAllocGapBudget {
				t.Errorf("maxAllocGap = %d MiB (%d), want <= %d MiB", gap>>20, gap, maxAllocGapBudget>>20)
			}
		})
	}
}
