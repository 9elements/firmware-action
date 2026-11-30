// SPDX-License-Identifier: MIT

//go:build go1.24

// Package recipes / edk2
package recipes

import (
	"os"
	"path/filepath"
	"testing"

	"dagger.io/dagger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEdk2(t *testing.T) {
	// This test is really slow (like 100 seconds)
	if testing.Short() {
		t.Skip("skipping test in short mode")
	}

	common := CommonOpts{
		SdkURL:              "ghcr.io/9elements/firmware-action/edk2-stable202105:main",
		OutputDir:           "output",
		ContainerOutputDirs: []string{"Build/"},
	}

	testCases := []struct {
		name        string
		edk2Options Edk2Opts
		version     string
		gccVersion  string
		wantErr     error
	}{
		{
			name: "normal build",
			edk2Options: Edk2Opts{
				CommonOpts:    common,
				DefconfigPath: "defconfig",
				Edk2Specific: Edk2Specific{
					BuildCommand: "set -Eeo pipefail; source ./edksetup.sh; build -a X64 -p UefiPayloadPkg/UefiPayloadPkg.dsc -b DEBUG -t GCC5",
				},
			},
			version:    "edk2-stable202105",
			gccVersion: "GCC5",
			wantErr:    nil,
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
			tc.edk2Options.RepoPath = filepath.Join(tmpDir, "Edk2")

			// Clone edk2 repo
			cachePath := gitCloneToCache(t, tc.version, "https://github.com/tianocore/edk2.git", tc.version)
			copyFromCache(t, cachePath, tc.edk2Options.RepoPath)

			// Change current working directory
			t.Chdir(tmpDir)

			// Create "defconfig_path" file
			err = os.WriteFile(tc.edk2Options.DefconfigPath, []byte("-D BOOTLOADER=COREBOOT"), 0o644)
			require.NoError(t, err)

			// Artifacts
			outputPath := filepath.Join(tmpDir, tc.edk2Options.OutputDir)
			err = os.MkdirAll(outputPath, os.ModePerm)
			require.NoError(t, err)

			tc.edk2Options.OutputDir = outputPath

			// Try to build edk2
			err = tc.edk2Options.buildFirmware(ctx, client)
			require.NoError(t, err, "edk2 build failed")

			// Check artifacts
			_, err = os.Stat(outputPath)
			assert.NoError(t, err)
			fileInfo, err := os.Stat(filepath.Join(outputPath, "Build"))
			assert.NoError(t, err)
			assert.True(t, fileInfo.IsDir())
		})
	}
}
