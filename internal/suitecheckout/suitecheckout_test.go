// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package suitecheckout_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/suitecheckout"
)

func TestFind(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(name, home)
	}
	t.Setenv("EKUMA_SOME_SUITE", "")
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cache, "ekuma", "some-suite")
	suite := suitecheckout.Suite{
		Name:         "some-suite",
		RevisionFile: filepath.Join(home, "revision.txt"),
	}
	check := func(name, revision, wantDir string, wantErr error) {
		t.Helper()
		if err := os.WriteFile(suite.RevisionFile, []byte(revision+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := suite.FindForTest(t.Context())
		if got != wantDir || !errors.Is(err, wantErr) {
			t.Errorf("%s: got %q, %v, want %q, %v", name, got, err, wantDir, wantErr)
		}
	}
	other := strings.Repeat("0", 40)

	check("no checkout", other, "", nil)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	check("no repository", other, dir, nil)

	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "test")
	check("expected revision", git("rev-parse", "HEAD"), dir, nil)
	check("another revision", other, "", suitecheckout.ErrRevision)
	t.Setenv("EKUMA_SOME_SUITE", dir)
	check("another revision by the environment variable", other, dir, nil)
}
