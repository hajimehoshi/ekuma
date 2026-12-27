// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package suitecheckout finds the checkouts of the external test suites.
package suitecheckout

import (
	"context"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

//go:embed revisions.json
var revisionsJSON []byte

var parseRevisions = sync.OnceValues(func() (map[string]string, error) {
	var revs map[string]string
	if err := json.Unmarshal(revisionsJSON, &revs); err != nil {
		return nil, fmt.Errorf("suitecheckout: parse revisions.json: %w", err)
	}
	return revs, nil
})

func isCommitSHA(s string) bool {
	if len(s) != 40 {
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

// Revision returns the pinned commit SHA for the named suite.
func Revision(name string) (string, error) {
	revs, err := parseRevisions()
	if err != nil {
		return "", err
	}
	rev, ok := revs[name]
	if !ok {
		return "", fmt.Errorf("suitecheckout: unknown suite %q", name)
	}
	if !isCommitSHA(rev) {
		return "", fmt.Errorf("suitecheckout: invalid revision %q for %s", rev, name)
	}
	return rev, nil
}

// errRevision is the error for a default checkout that is not at the revision of its suite.
var errRevision = errors.New("suitecheckout: wrong revision")

// Suite is an external test suite.
type Suite struct {
	// Name is the name of the suite's directory under ekuma in the user cache directory.
	Name string

	// UpdateScript is the path of a script to run with the checkout's path after changing its
	// commit, or empty.
	UpdateScript string
}

// Dir returns the directory of the suite's checkout, or an empty string if there is none.
// The environment variable named by EnvName selects a checkout at any revision.
// Without it, Dir stops the test if the default checkout is not at the suite's revision.
func (s Suite) Dir(t *testing.T) string {
	t.Helper()
	c, err := s.find(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if c.dir == "" {
		t.Logf("no %s checkout; see docs/testing.md or set %s", s.Name, s.EnvName())
		return ""
	}
	head := c.head
	if head == "" {
		head = "unavailable"
	}
	t.Logf("%s suite %q (Git HEAD: %s, expected: %s)", s.Name, c.dir, head, c.want)
	return c.dir
}

// EnvName returns the name of the environment variable that selects a checkout of the suite.
func (s Suite) EnvName() string {
	return "EKUMA_" + strings.ToUpper(strings.ReplaceAll(s.Name, "-", "_"))
}

type checkout struct {
	dir  string // Empty if there is no checkout.
	head string // Empty if Git cannot tell the commit.
	want string
}

func (s Suite) find(ctx context.Context) (checkout, error) {
	want, err := Revision(s.Name)
	if err != nil {
		return checkout{}, err
	}
	return s.findRevision(ctx, want)
}

func (s Suite) findRevision(ctx context.Context, want string) (checkout, error) {
	if dir := os.Getenv(s.EnvName()); dir != "" {
		return checkout{
			dir:  dir,
			head: headCommit(ctx, dir),
			want: want,
		}, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		// Without a cache directory there is no default checkout.
		return checkout{}, nil
	}
	dir := filepath.Join(cache, "ekuma", s.Name)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return checkout{}, nil
	} else if err != nil {
		return checkout{}, err
	}
	head := headCommit(ctx, dir)
	if head != "" && head != want {
		return checkout{}, s.revisionError(dir, head, want)
	}
	return checkout{
		dir:  dir,
		head: head,
		want: want,
	}, nil
}

func (s Suite) revisionError(dir, head, want string) error {
	var script string
	if s.UpdateScript != "" {
		script = fmt.Sprintf("\n\tbash %s \"%s\"", s.UpdateScript, dir)
	}
	return fmt.Errorf(`%w: the %s checkout is at %s, but the tests expect %s. Update it from the repository root:
	git -C "%s" fetch --depth 1 origin %s
	git -C "%s" checkout --detach %s%s
or set %s to a checkout to test against another revision`,
		errRevision, s.Name, head, want, dir, want, dir, want, script, s.EnvName())
}

// headCommit returns the commit that the checkout dir is at, or an empty string if Git cannot tell.
func headCommit(ctx context.Context, dir string) string {
	// The directory can be inside another repository. Read only its own HEAD.
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "--git-dir=.git", "rev-parse", "--verify", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
