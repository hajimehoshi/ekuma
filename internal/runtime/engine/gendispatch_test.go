// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"os/exec"
	"runtime"
	"testing"
)

func TestGeneratedDispatchUpToDate(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("go tool unavailable on wasm")
	}
	gocmd, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("no go command: %v", err)
	}
	cmd := exec.Command(gocmd, "run", "gendispatch.go", "-check")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("gendispatch.go -check failed: %v\n%s", err, out)
	}
}
