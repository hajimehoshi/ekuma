// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package locale

import "strings"

func localeFromConfig(config string) string {
	values := map[string]string{}
	//ekuma:bounded-loop parses host locale configuration file and checks 3 fixed env keys
	for line := range strings.SplitSeq(config, "\n") {
		//ekuma:bounded-stdlib trims host config locale string
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		//ekuma:bounded-stdlib trims host config locale string
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		values[strings.TrimSpace(key)] = value
	}
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if value := values[key]; value != "" {
			return value
		}
	}
	return ""
}
