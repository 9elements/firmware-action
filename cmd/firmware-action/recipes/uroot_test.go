// SPDX-License-Identifier: MIT

//go:build go1.24

// Package recipes / uroot
package recipes

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"dagger.io/dagger"
	"github.com/9elements/firmware-action/cmd/firmware-action/filesystem"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestURoot(t *testing.T) {
	// This test is a slow (like 200 seconds)
	if testing.Short() {
		t.Skip("skipping test in short mode")
	}

	URootOpts := URootOpts{
		CommonOpts: CommonOpts{
			OutputDir: "output",
			ContainerOutputFiles: []string{
				"initramfs.cpio",
			},
		},
	}

	testCases := []struct {
		name         string
		uRootVersion string
		arch         string
		wantErr      error
	}{
		{
			name:         "normal build v0.15 in v1.x",
			uRootVersion: "0.15.0",
			arch:         "amd64",
			wantErr:      nil,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			client, err := dagger.Connect(ctx, dagger.WithLogOutput(os.Stdout))
			require.NoError(t, err, "failed to connect to dagger")

			defer client.Close()

			// Prepare options
			tmpDir := t.TempDir()

			myURootOpts := URootOpts
			myURootOpts.SdkURL = fmt.Sprintf("ghcr.io/9elements/firmware-action/uroot_%s:main", tc.uRootVersion)
			myURootOpts.BuildCommand = fmt.Sprintf("set -Eeuo pipefail; go build; GOARCH=%s ./u-root -o initramfs.cpio core boot", tc.arch)
			myURootOpts.RepoPath = filepath.Join(tmpDir, "u-root")

			// Change current working directory
			t.Chdir(tmpDir)

			// Clone u-root repo
			_, err = runCmd(tmpDir, "git", "clone", "--branch", fmt.Sprintf("v%s", tc.uRootVersion), "--depth", "1", "https://github.com/u-root/u-root.git")
			require.NoError(t, err)

			// Artifacts
			outputPath := filepath.Join(tmpDir, myURootOpts.OutputDir)
			err = os.MkdirAll(outputPath, os.ModePerm)
			require.NoError(t, err)

			myURootOpts.OutputDir = outputPath

			// Try to build u-root initramfs
			err = myURootOpts.buildFirmware(ctx, client)
			require.ErrorIs(t, err, tc.wantErr, "u-root build returned an unexpected result")

			// Check artifacts
			assert.ErrorIs(t, filesystem.CheckFileExists(filepath.Join(outputPath, "initramfs.cpio")), os.ErrExist)
		})
	}
}
