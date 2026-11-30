// SPDX-License-Identifier: MIT

//go:build go1.24

// Package recipes / linux
package recipes

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"dagger.io/dagger"
	"github.com/9elements/firmware-action/cmd/firmware-action/filesystem"
	"github.com/Masterminds/semver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLinux(t *testing.T) {
	// This test is really slow (like 100 seconds)
	if testing.Short() {
		t.Skip("skipping test in short mode")
	}

	pwd, err := os.Getwd()
	require.NoError(t, err)

	linuxOpts := LinuxOpts{
		CommonOpts: CommonOpts{
			OutputDir: "output",
			ContainerOutputFiles: []string{
				"vmlinux",
				"defconfig",
			},
		},
		DefconfigPath: "custom_defconfig",
	}

	testCases := []struct {
		name         string
		linuxVersion string
		arch         string
		wantErr      error
	}{
		{
			name:         "normal build for x86 64bit",
			linuxVersion: "6.1.127",
			arch:         "amd64",
			wantErr:      nil,
		},
		{
			name:         "normal build for x86 32bit",
			linuxVersion: "6.1.127",
			arch:         "i386",
			wantErr:      nil,
		},
		{
			name:         "normal build for arm64",
			linuxVersion: "6.1.127",
			arch:         "arm64",
			wantErr:      nil,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			linuxVersion, err := semver.NewVersion(tc.linuxVersion)
			require.NoError(t, err)
			ctx := t.Context()
			client, err := dagger.Connect(ctx, dagger.WithLogOutput(os.Stdout))
			require.NoError(t, err, "failed to connect to dagger")

			defer client.Close()

			// Prepare options
			tmpDir := t.TempDir()

			myLinuxOpts := linuxOpts
			myLinuxOpts.SdkURL = fmt.Sprintf("ghcr.io/9elements/firmware-action/linux_%d.%d:main", linuxVersion.Major(), linuxVersion.Minor())
			myLinuxOpts.Arch = tc.arch
			myLinuxOpts.RepoPath = filepath.Join(tmpDir, "linux")

			// Extract Linux Kernel sources from the cached tarball
			tarball := linuxTarballToCache(t, linuxVersion, tc.linuxVersion)
			require.NoError(t, os.MkdirAll(myLinuxOpts.RepoPath, 0o750))
			_, err = runCmd(myLinuxOpts.RepoPath, "tar", "--extract", "--strip-components=1", "--file", tarball)
			require.NoError(t, err, "failed to extract Linux Kernel sources (check free disk space and quota in '%s')", os.TempDir())

			t.Chdir(myLinuxOpts.RepoPath)

			// Copy over defconfig file into tmpDir/linux
			defconfigPath := filepath.Join(myLinuxOpts.RepoPath, myLinuxOpts.DefconfigPath)
			repoRootPath, err := filepath.Abs(filepath.Join(pwd, "../../.."))
			require.NoError(t, err)
			//   common.RepoPath = path to end user repository (in this case somewhere in /tmp)
			//   repoRootPath    = path to our repository with this code (contains configuration files for testing)
			defconfigLocalPath, err := filepath.Abs(filepath.Join(
				repoRootPath,
				fmt.Sprintf("tests/linux_%d.%d/linux.defconfig", linuxVersion.Major(), linuxVersion.Minor()),
			))
			require.NoErrorf(t, err, "encountered issue with missing files, is '%s' the root of the repo?", repoRootPath)
			err = filesystem.CopyFile(
				defconfigLocalPath,
				defconfigPath,
			)
			require.NoError(t, err, "failed to copy defconfig")

			// Artifacts
			outputPath := filepath.Join(tmpDir, myLinuxOpts.OutputDir)
			err = os.MkdirAll(outputPath, os.ModePerm)
			require.NoError(t, err)

			myLinuxOpts.OutputDir = outputPath

			// Try to build linux kernel
			err = myLinuxOpts.buildFirmware(ctx, client)
			require.ErrorIs(t, err, tc.wantErr, "Linux Kernel build returned an unexpected result")

			// Check artifacts
			if tc.wantErr == nil {
				assert.ErrorIs(t, filesystem.CheckFileExists(filepath.Join(outputPath, "vmlinux")), os.ErrExist)
				assert.ErrorIs(t, filesystem.CheckFileExists(filepath.Join(outputPath, "defconfig")), os.ErrExist)
			}
		})
	}
}

// linuxTarballToCache makes sure that the cache holds a GPG-verified tarball of the Linux Kernel.
// The cache also holds the SHA-256 of the tarball, so later runs check its integrity offline.
// It returns the path to the tarball.
func linuxTarballToCache(tb testing.TB, version *semver.Version, versionString string) string {
	tb.Helper()

	name := fmt.Sprintf("linux-%s", versionString)
	tarName := name + ".tar"
	cachePath := cacheDir(name)

	populateCache(tb, cachePath,
		func(dir string) error {
			return checkSha256(filepath.Join(dir, tarName))
		},
		func(dir string) error {
			url := fmt.Sprintf("https://cdn.kernel.org/pub/linux/kernel/v%d.x/%s", version.Major(), name)
			cmds := [][]string{
				{"wget", "--quiet", url + ".tar.xz"},
				{"wget", "--quiet", url + ".tar.sign"},
				// The signature covers the uncompressed tarball
				{"unxz", tarName + ".xz"},
				{"gpg2", "--locate-keys", "torvalds@kernel.org", "gregkh@kernel.org"},
				{"gpg2", "--verify", name + ".tar.sign", tarName},
			}
			for _, cmd := range cmds {
				if _, err := runCmd(dir, cmd...); err != nil {
					return err
				}
			}

			return writeSha256(filepath.Join(dir, tarName))
		},
	)

	return filepath.Join(cachePath, tarName)
}

func fileSha256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

// writeSha256 writes the SHA-256 of path into path.sha256.
func writeSha256(path string) error {
	sum, err := fileSha256(path)
	if err != nil {
		return err
	}

	return os.WriteFile(path+".sha256", []byte(sum), 0o600)
}

// checkSha256 returns an error if path does not match the SHA-256 in path.sha256.
func checkSha256(path string) error {
	want, err := os.ReadFile(path + ".sha256")
	if err != nil {
		return err
	}

	got, err := fileSha256(path)
	if err != nil {
		return err
	}

	if got != string(want) {
		return fmt.Errorf("SHA-256 of '%s' is '%s', expected '%s'", path, got, want)
	}

	return nil
}
