// SPDX-License-Identifier: MIT

//go:build go1.24

// Package recipes / test cache helpers
package recipes

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// cacheDir returns the path of a cache entry shared between test runs.
// The cache saves bandwidth and time in repeated local runs and in CI.
func cacheDir(name string) string {
	return filepath.Join(os.TempDir(), "__firmware-action_tmp_files__", name)
}

// runCmd runs a command in dir and returns its combined output.
// The error holds the full command and its output.
func runCmd(dir string, args ...string) (string, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir

	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("command '%s' in '%s' failed: %w\n%s", strings.Join(args, " "), dir, err, output)
	}

	return strings.TrimSpace(string(output)), nil
}

// checkCheckout returns an error if dir is not the top of a complete git checkout:
// HEAD must point to tag (if set), no tracked file may be missing or changed,
// and all submodules must be checked out at the recorded commit.
func checkCheckout(dir, tag string) error {
	// Without this check, git uses a parent repository if dir is not one
	topLevel, err := runCmd(dir, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}

	wantTopLevel, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}

	if topLevel != wantTopLevel {
		return fmt.Errorf("'%s' is not the top of a git repository (top is '%s')", dir, topLevel)
	}

	head, err := runCmd(dir, "git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}

	if tag != "" {
		want, err := runCmd(dir, "git", "rev-parse", tag+"^{commit}")
		if err != nil {
			return err
		}

		if head != want {
			return fmt.Errorf("HEAD is '%s', but tag '%s' is '%s'", head, tag, want)
		}
	}

	status, err := runCmd(dir, "git", "status", "--porcelain", "--untracked-files=no", "--ignore-submodules=all")
	if err != nil {
		return err
	}

	if status != "" {
		return fmt.Errorf("tracked files are missing or changed:\n%s", status)
	}

	submodules, err := runCmd(dir, "git", "submodule", "status", "--recursive")
	if err != nil {
		return err
	}

	// Prefix '-' = not checked out, '+' = wrong commit, 'U' = merge conflict
	for _, line := range strings.Split(submodules, "\n") {
		if strings.HasPrefix(line, "-") || strings.HasPrefix(line, "+") || strings.HasPrefix(line, "U") {
			return fmt.Errorf("submodule is not checked out at the recorded commit: %s", line)
		}
	}

	return nil
}

// populateCache makes sure that cachePath passes check.
// If check fails, populateCache removes the cache and makes it again with fill.
// fill works in a staging directory, which moves to cachePath only when check passes,
// so an interrupted run never leaves a partial cache behind.
func populateCache(tb testing.TB, cachePath string, check, fill func(dir string) error) {
	tb.Helper()

	err := check(cachePath)
	if err == nil {
		return
	}

	tb.Logf("cache '%s' is not usable, removing and populating it again: %s", cachePath, err)
	require.NoError(tb, os.RemoveAll(cachePath), "failed to remove cache")

	parent := filepath.Dir(cachePath)
	require.NoError(tb, os.MkdirAll(parent, 0o750), "failed to create cache directory")

	staging, err := os.MkdirTemp(parent, filepath.Base(cachePath)+".partial-")
	require.NoError(tb, err, "failed to create staging directory")

	defer os.RemoveAll(staging)

	if err := fill(staging); err != nil {
		tb.Fatalf("failed to populate cache '%s': %s", cachePath, err)
	}

	if err := check(staging); err != nil {
		tb.Fatalf("cache '%s' is not usable right after populating it: %s", cachePath, err)
	}

	if err := os.Rename(staging, cachePath); err != nil {
		if check(cachePath) == nil {
			// A parallel run populated the cache first
			return
		}

		tb.Fatalf("failed to move staging directory into cache '%s': %s", cachePath, err)
	}
}

// gitCloneToCache makes sure that the cache entry name holds a complete clone of url at tag.
// It uses a shallow clone, so tag must be a branch or tag name. It returns the cache path.
func gitCloneToCache(tb testing.TB, name, url, tag string) string {
	tb.Helper()

	cachePath := cacheDir(name)

	populateCache(tb, cachePath,
		func(dir string) error {
			return checkCheckout(dir, tag)
		},
		func(dir string) error {
			command := []string{"git", "clone", "--recurse-submodules", "--depth", "1"}
			if tag != "" {
				command = append(command, "--branch", tag)
			}

			_, err := runCmd("", append(command, url, dir)...)

			return err
		},
	)

	return cachePath
}

// copyFromCache copies a cached directory to destination, which must not exist yet.
// 'cp -a' keeps symlinks, file modes and timestamps.
func copyFromCache(tb testing.TB, cachePath, destination string) {
	tb.Helper()

	if _, err := os.Lstat(destination); err == nil {
		tb.Fatalf("failed to copy '%s': destination '%s' already exists", cachePath, destination)
	}

	if _, err := runCmd("", "cp", "-a", "--", cachePath, destination); err != nil {
		tb.Fatalf("failed to copy cache (check free disk space and quota in '%s'): %s", os.TempDir(), err)
	}
}
