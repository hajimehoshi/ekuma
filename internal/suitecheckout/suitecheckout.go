// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package suitecheckout finds the checkouts of the external test suites.
package suitecheckout

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// errRevision is the error for a default checkout that is not at the revision of its suite.
var errRevision = errors.New("suitecheckout: wrong revision")

// Suite is an external test suite.
type Suite struct {
	// Name is the name of the suite's directory under ekuma in the user cache directory.
	Name string

	// RevisionFile is the path of the file that holds the commit to test against.
	RevisionFile string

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
	b, err := os.ReadFile(s.RevisionFile)
	if err != nil {
		return checkout{}, err
	}
	want := strings.TrimSpace(string(b))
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
