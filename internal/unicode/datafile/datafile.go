// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package datafile reads the Unicode and ICU release files used by Ekuma's generators.
package datafile

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
)

var (
	// ErrInvalidSHA256 reports a malformed or empty expected SHA-256 digest.
	ErrInvalidSHA256 = errors.New("datafile: invalid SHA-256 digest")
	// ErrHTTPStatus reports a non-200 HTTP response status.
	ErrHTTPStatus = errors.New("datafile: unexpected HTTP status")
	// ErrChecksumMismatch reports a response body whose SHA-256 digest does not match.
	ErrChecksumMismatch = errors.New("datafile: SHA-256 mismatch")
)

// UnicodeVersion is the Unicode version shipped by the Go release in go.mod.
const UnicodeVersion = "17.0.0"

// ICUVersion is the ICU4C release used for dictionaries and calendar data.
const ICUVersion = "79.1"

var icuChecksums = map[string]string{
	"icu4c/source/data/brkitr/dictionaries/burmesedict.txt": "61d8abc3d9102b2f9bf0c9f44db0d7ab89b18172d8cd26832e4c83174bd8673b",
	"icu4c/source/data/brkitr/dictionaries/cjdict.txt":      "e73fd72048981d0cc13e9dc436a7eaba07ffb6eff58c8a59dc75c1df746663a0",
	"icu4c/source/data/brkitr/dictionaries/khmerdict.txt":   "87bee2d17cd5148aa36957eb05409eefc124de8ad519b81b789298ef3e60b5d9",
	"icu4c/source/data/brkitr/dictionaries/thaidict.txt":    "3166abde40c0f44ab91c28f5ce96d7d1472cb7882e1c0bda0a72f8f69dba4274",
	"icu4c/source/i18n/persncal.cpp":                        "31e7e93bb7dc1e4436c58ffd44fd1ed2686ceb79228b8d989f6573ec15ed5f45",
}

// ReadICU returns a source file from the pinned ICU release.
func ReadICU(path string) ([]byte, error) {
	want, ok := icuChecksums[path]
	if !ok {
		return nil, fmt.Errorf("no ICU checksum for %s", path)
	}
	url := "https://raw.githubusercontent.com/unicode-org/icu/release-" + ICUVersion + "/" + path
	return ReadURL(url, want)
}

var unicodeChecksums = [unicodeversion.Count]map[string]string{
	unicodeversion.V17_0_0: {
		"emoji/emoji-sequences.txt":                 "12cc8267dc33cbd11ed32bcf6fc5dc2ad9c7a77bae1bdfba2f41b1b9b3ead8dd",
		"emoji/emoji-zwj-sequences.txt":             "5b25441daed2322b068c5e70cda522946a4f0274df864445a1965a92e5fc5cad",
		"ucd/CaseFolding.txt":                       "ff8d8fefbf123574205085d6714c36149eb946d717a0c585c27f0f4ef58c4183",
		"ucd/DerivedCoreProperties.txt":             "24c7fed1195c482faaefd5c1e7eb821c5ee1fb6de07ecdbaa64b56a99da22c08",
		"ucd/DerivedNormalizationProps.txt":         "71fd6a206a2c0cdd41feb6b7f656aa31091db45e9cedc926985d718397f9e488",
		"ucd/LineBreak.txt":                         "e6a18fa91f8f6a6f8e534b1d3f128c21ada45bfe152eb6b1bcc5e15fd8ac92e6",
		"ucd/PropList.txt":                          "130dcddcaadaf071008bdfce1e7743e04fdfbc910886f017d9f9ac931d8c64dd",
		"ucd/PropertyValueAliases.txt":              "64e9a5f76f7a1e8b5a47d6a1f9a26522a251208f5276bdfa1559dac7cf2e827a",
		"ucd/ScriptExtensions.txt":                  "ec2107e58825a1586acee8e0911ce18260394ac8b87e535ca325f1ccbeb06bc6",
		"ucd/Scripts.txt":                           "9f5e50d3abaee7d6ce09480f325c706f485ae3240912527e651954d2d6b035bf",
		"ucd/SpecialCasing.txt":                     "efc25faf19de21b92c1194c111c932e03d2a5eaf18194e33f1156e96de4c9588",
		"ucd/UnicodeData.txt":                       "2e1efc1dcb59c575eedf5ccae60f95229f706ee6d031835247d843c11d96470c",
		"ucd/auxiliary/GraphemeBreakProperty.txt":   "d6b51d1d2ae5c33b451b7ed994b48f1f4dc62b2272a5831e7fd418514a6bae89",
		"ucd/auxiliary/SentenceBreakProperty.txt":   "871c0c985ad95125e25b302414065a10839d068970bceb383ecec138f22a0a18",
		"ucd/auxiliary/WordBreakProperty.txt":       "72274cac1e6b919507db35655c3e175aa27274668a1ece95c28d2069f2ad9852",
		"ucd/emoji/emoji-data.txt":                  "2cb2bb9455cda83e8481541ecf5b6dfda66a3bb89efa3fa7c5297eccf607b72b",
		"ucd/extracted/DerivedBinaryProperties.txt": "13dd09d35a9377e33eb388a01e6581d4bfec6b2685316078c341982fa444071a",
		"ucd/extracted/DerivedGeneralCategory.txt":  "d62e5bab70ca74f099343f71224fa051cb1fdd61a1ab45c0488c44cfc0b6102e",
	},
	unicodeversion.V18_0_0: {
		"emoji/emoji-sequences.txt":                 "1823dce71f3dd9cb0ad1976797baee4ffbdc1909756f43af8ce4c57f732843a4",
		"emoji/emoji-zwj-sequences.txt":             "f61b5213bdf85a57741a9f903cb38d0f39a3d13be6ff4aca3b39857e859a9191",
		"ucd/CaseFolding.txt":                       "a004797658a457bec4dc11683e39f69249ea3b595b752dbea6721c4c9f587b0d",
		"ucd/DerivedCoreProperties.txt":             "09c928886a178fcafd93c29e4bd59073a058e5a100b716d425cb563ab50f68c9",
		"ucd/DerivedNormalizationProps.txt":         "98ac7f67d985fe781e317f6182e885e94cabb0c314769e6dd73e48b226931ccd",
		"ucd/LineBreak.txt":                         "ae8cf1970c73f3f1a12d77852df96c4b2b1723ca8b388e36bb5739250c6849de",
		"ucd/PropList.txt":                          "f438f532e8737bb8a2702126cdf9c4af5e357c58c7acf9d9eb2fc7c1a1d955d6",
		"ucd/PropertyValueAliases.txt":              "06c4c8eaf7b0bf34abe73b113da1215bd784ac254d4c223600b90267caa4bbbd",
		"ucd/ScriptExtensions.txt":                  "5c9d34a922f687726f2a8bcf57d49f905987e51f1b21b58c95a00fbe255cec23",
		"ucd/Scripts.txt":                           "0071fd81b6aeae25f6e8bce8efec3066a6476a91b49bdb2f52dc76e817862a6a",
		"ucd/SpecialCasing.txt":                     "8538dea57c184f1ef3783885ea79677b10f6efa06423717157e63712f14d1ad2",
		"ucd/UnicodeData.txt":                       "0736451de439ae7baf1425136617da495e09ee5afbe6e394374db7009ea08950",
		"ucd/auxiliary/GraphemeBreakProperty.txt":   "0839dcb79e4ac639ecd538b1abf7c9d22e3f9dd265b7e182d33627aa4d75b45a",
		"ucd/auxiliary/SentenceBreakProperty.txt":   "0ac10c9d6dca3b33ac695ff0968f26356465a51626950c463b3dce8fa07e61cc",
		"ucd/auxiliary/WordBreakProperty.txt":       "8dbfa17063e11084201f33c3e76d485d3b9166930c71db8e39ed1c9234171aec",
		"ucd/emoji/emoji-data.txt":                  "80d00f8e616a0ef27fd6b8de3b758c06383b5d917e2977709578e68baf733bf1",
		"ucd/extracted/DerivedBinaryProperties.txt": "f4336d325727d94c31f06b660488f5213a5b6f6cf8bb55b090f87bac704805a5",
		"ucd/extracted/DerivedGeneralCategory.txt":  "d6b151d2d40ee9b1876d26f417980f45ffae47b6055ccf7203cb31f07a030f94",
	},
}

// ReadUnicodeVersion returns a data file from the given Unicode release.
func ReadUnicodeVersion(ver unicodeversion.Version, path string) ([]byte, error) {
	if !ver.Valid() {
		return nil, fmt.Errorf("%w: %s", unicodeversion.ErrUnsupported, ver)
	}
	want, ok := unicodeChecksums[ver][path]
	if !ok {
		return nil, fmt.Errorf("no Unicode %s checksum for %s", ver, path)
	}
	return ReadURL("https://www.unicode.org/Public/"+ver.String()+"/"+path, want)
}

// ReadUnicode returns a data file from Unicode 17.0.0.
func ReadUnicode(path string) ([]byte, error) {
	return ReadUnicodeVersion(unicodeversion.V17_0_0, path)
}

func validSHA256(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// ReadURL fetches url over HTTP and verifies its body against wantSHA256.
func ReadURL(url, wantSHA256 string) ([]byte, error) {
	if !validSHA256(wantSHA256) {
		return nil, fmt.Errorf("%s: %w %q", url, ErrInvalidSHA256, wantSHA256)
	}
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %w: %s", url, ErrHTTPStatus, resp.Status)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(b)
	got := hex.EncodeToString(sum[:])
	if got != wantSHA256 {
		return nil, fmt.Errorf("%s: %w: got %s, want %s", url, ErrChecksumMismatch, got, wantSHA256)
	}
	return b, nil
}
