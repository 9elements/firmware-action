// SPDX-License-Identifier: MIT

//go:build go1.24

// Package recipes / coreboot
package recipes

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"dagger.io/dagger"
	"github.com/9elements/firmware-action/cmd/firmware-action/filesystem"
	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCorebootProcessBlobs(t *testing.T) {
	testCases := []struct {
		name            string
		corebootOptions map[string]string
		expected        []BlobDef
		wantErr         error
	}{
		{
			name:            "empty",
			corebootOptions: map[string]string{},
			expected:        []BlobDef{},
			wantErr:         nil,
		},
		{
			name: "payload exists",
			corebootOptions: map[string]string{
				"CONFIG_PAYLOAD_FILE": "dummy/path/to/payload.bin",
			},
			expected: []BlobDef{
				{
					Path:                "dummy/path/to/payload.bin",
					DestinationFilename: "payload.bin",
					KconfigKey:          "CONFIG_PAYLOAD_FILE",
				},
			},
			wantErr: nil,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			t.Chdir(tmpDir)

			for i := range tc.expected {
				// If we do not want error
				payloadFile := filepath.Join(tmpDir, tc.expected[i].Path)

				payloadDir := filepath.Dir(payloadFile)
				if tc.wantErr == nil {
					// Create the temp directory
					err := os.MkdirAll(payloadDir, 0o750)
					assert.NoError(t, err)
					// Create the temp file to act as payload
					err = os.WriteFile(payloadFile, []byte{}, 0o666)
					assert.NoError(t, err)
				}
			}

			opts := CorebootOpts{
				Blobs: tc.corebootOptions,
			}
			output, err := opts.ProcessBlobs()
			assert.ErrorIs(t, err, tc.wantErr)

			if err == nil {
				equal := cmp.Equal(tc.expected, output)
				if !equal {
					t.Log(cmp.Diff(tc.expected, output))
					assert.True(t, equal, "processing blob parameters failed")
				}
			}
		})
	}
}

type gitCloneOpts struct {
	projectName string
	dirName     string
	destination string
	branch      string
	tag         string
	depth       int
	url         string
	fetch       bool
}

// fetchAndCheckout fetches tags and checks out opts.tag in an existing git repository.
func fetchAndCheckout(dir string, opts *gitCloneOpts) error {
	cmds := [][]string{}
	if opts.fetch || opts.tag != "" {
		cmds = append(cmds, []string{"git", "fetch", "-a"}, []string{"git", "fetch", "-t"})
	}

	if opts.tag != "" {
		cmds = append(cmds, []string{"git", "checkout", opts.tag})
	}

	cmds = append(cmds, []string{"git", "submodule", "update", "--init", "--checkout"})

	for _, cmd := range cmds {
		if _, err := runCmd(dir, cmd...); err != nil {
			return err
		}
	}

	return nil
}

func gitCloneWithCache(tb testing.TB, opts *gitCloneOpts) {
	tb.Helper()

	repoPath := cacheDir(opts.dirName)

	check := func(dir string) error {
		return checkCheckout(dir, opts.tag)
	}

	populateCache(tb, repoPath, check, func(dir string) error {
		command := []string{"git", "clone"}
		if opts.branch != "" {
			command = append(command, "--branch", opts.branch)
		}

		if opts.depth != 0 {
			command = append(command, "--depth", strconv.Itoa(opts.depth))
		}

		command = append(command, opts.url, dir)
		if _, err := runCmd("", command...); err != nil {
			return err
		}

		return fetchAndCheckout(dir, opts)
	})

	copyFromCache(tb, repoPath, opts.destination)
}

func TestCorebootBuild(t *testing.T) {
	// This test is really slow (like 100 seconds)
	if testing.Short() {
		t.Skip("skipping test in short mode")
	}

	common := CommonOpts{
		OutputDir: "output",
		ContainerOutputFiles: []string{
			"build/coreboot.rom",
			"defconfig",
		},
	}
	// The universal module is used in this test to check version of compiled coreboot binary
	optionsUniversal := UniversalOpts{
		CommonOpts: CommonOpts{
			OutputDir: "output-universal",
			ContainerOutputFiles: []string{
				"build_info.txt",
			},
			ContainerInputDir: "input",
		},
		UniversalSpecific: UniversalSpecific{
			BuildCommands: []string{
				"cbfstool coreboot.rom extract -n build_info -f build_info.txt",
			},
		},
	}

	testCases := []struct {
		name             string
		corebootVersion  string
		corebootOptions  CorebootOpts
		universalOptions UniversalOpts
		cmds             [][]string
		versionRegex     string
		wantErr          error
	}{
		{
			name:            "normal build for QEMU",
			corebootVersion: "4.19",
			corebootOptions: CorebootOpts{
				CommonOpts:    common,
				DefconfigPath: "seabios_defconfig",
			},
			universalOptions: optionsUniversal,
			versionRegex:     `4\.19`,
			wantErr:          nil,
		},
		{
			name:            "binary payload - file does not exists",
			corebootVersion: "4.19",
			corebootOptions: CorebootOpts{
				CommonOpts:    common,
				DefconfigPath: "seabios_defconfig",
				Blobs: map[string]string{
					"CONFIG_PAYLOAD_FILE": "my_payload",
				},
			},
			universalOptions: optionsUniversal,
			wantErr:          os.ErrNotExist,
		},
		{
			name:            "binary payload - file exists but empty",
			corebootVersion: "4.19",
			corebootOptions: CorebootOpts{
				CommonOpts:    common,
				DefconfigPath: "seabios_defconfig",
				Blobs: map[string]string{
					"CONFIG_ME_BIN_PATH": "intel_me.bin",
				},
			},
			universalOptions: optionsUniversal,
			cmds: [][]string{
				{"touch", "intel_me.bin"},
			},
			versionRegex: `4\.19`,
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
			// Prepare options - coreboot
			tc.corebootOptions.SdkURL = fmt.Sprintf("ghcr.io/9elements/firmware-action/coreboot_%s:main", tc.corebootVersion)
			tc.corebootOptions.RepoPath = filepath.Join(tmpDir, "coreboot")
			// Prepare options - universal module
			tc.universalOptions.SdkURL = fmt.Sprintf("ghcr.io/9elements/firmware-action/coreboot_%s:main", tc.corebootVersion)
			tc.universalOptions.RepoPath = filepath.Join(tmpDir, tc.corebootOptions.OutputDir)

			// Change current working directory
			pwd, err := os.Getwd()
			require.NoError(t, err)
			t.Chdir(tmpDir)

			// Clone coreboot repo
			opts := gitCloneOpts{
				dirName:     fmt.Sprintf("coreboot-%s", tc.corebootVersion),
				destination: filepath.Join(tmpDir, "coreboot"),
				tag:         tc.corebootVersion,
				url:         "https://review.coreboot.org/coreboot",
				fetch:       true,
			}
			gitCloneWithCache(t, &opts)

			// Copy over defconfig file into tmpDir
			repoRootPath, err := filepath.Abs(filepath.Join(pwd, "../../.."))
			require.NoError(t, err)
			//   repoPath = path to end user repository (in this case somewhere in /tmp)
			//   repoRootPath    = path to our repository with this code (contains configuration files for testing)
			err = filesystem.CopyFile(
				filepath.Join(repoRootPath, fmt.Sprintf("tests/coreboot_%s/seabios.defconfig", tc.corebootVersion)),
				filepath.Join(tmpDir, tc.corebootOptions.DefconfigPath),
			)
			require.NoError(t, err, "failed to copy defconfig")

			// Artifacts
			outputPath := filepath.Join(tmpDir, tc.corebootOptions.OutputDir)
			err = os.MkdirAll(outputPath, os.ModePerm)
			require.NoError(t, err)

			tc.corebootOptions.OutputDir = outputPath
			outputPathUniversal := filepath.Join(tmpDir, tc.universalOptions.OutputDir)
			tc.universalOptions.OutputDir = outputPathUniversal

			// Prep
			for _, cmd := range tc.cmds {
				_, err = runCmd(tmpDir, cmd...)
				require.NoError(t, err)
			}
			// Try to build coreboot
			err = tc.corebootOptions.buildFirmware(ctx, client)
			require.ErrorIs(t, err, tc.wantErr, "coreboot build returned an unexpected result")

			if tc.wantErr != nil {
				return
			}

			// Check artifacts
			assert.ErrorIs(t, filesystem.CheckFileExists(filepath.Join(outputPath, "coreboot.rom")), os.ErrExist)
			assert.ErrorIs(t, filesystem.CheckFileExists(filepath.Join(outputPath, "defconfig")), os.ErrExist)

			// Check coreboot version
			err = tc.universalOptions.buildFirmware(ctx, client)
			require.NoError(t, err, "failed to extract build_info from coreboot.rom")

			checkCorebootVersion(t, filepath.Join(outputPathUniversal, "build_info.txt"), tc.versionRegex)
		})
	}
}

// checkCorebootVersion checks that COREBOOT_VERSION in build_info.txt matches versionRegex.
func checkCorebootVersion(tb testing.TB, buildInfoPath, versionRegex string) {
	tb.Helper()

	content, err := os.ReadFile(buildInfoPath)
	require.NoError(tb, err, "failed to read build_info extracted from coreboot.rom")

	match := regexp.MustCompile(`COREBOOT_VERSION: (.*)`).FindSubmatch(content)
	require.Lenf(tb, match, 2, "no 'COREBOOT_VERSION' entry in '%s':\n%s", buildInfoPath, content)

	version := string(match[1])
	assert.Regexpf(tb, versionRegex, version, "found version '%s' does not match expected regex '%s'", version, versionRegex)
}

func gitCloneAsSubmoduleWithCache(tb testing.TB, opts *gitCloneOpts) {
	tb.Helper()

	repoPath := cacheDir(opts.projectName)

	check := func(dir string) error {
		return checkCheckout(filepath.Join(dir, opts.dirName), opts.tag)
	}

	populateCache(tb, repoPath, check, func(dir string) error {
		// Make empty repository and add coreboot as git submodule
		cmds := [][]string{
			{"git", "init"},
			{"git", "submodule", "add", opts.url, opts.dirName},
			{"git", "submodule", "update", "--init", "--checkout"},
		}
		for _, cmd := range cmds {
			if _, err := runCmd(dir, cmd...); err != nil {
				return err
			}
		}

		return fetchAndCheckout(filepath.Join(dir, opts.dirName), opts)
	})

	copyFromCache(tb, repoPath, opts.destination)
}

func TestCorebootSubmodule(t *testing.T) {
	// This test is really slow (like 100 seconds)
	if testing.Short() {
		t.Skip("skipping test in short mode")
	}

	common := CommonOpts{
		OutputDir: "output",
		ContainerOutputFiles: []string{
			"build/coreboot.rom",
			"defconfig",
		},
	}
	// The universal module is used in this test to check version of compiled coreboot binary
	optionsUniversal := UniversalOpts{
		CommonOpts: CommonOpts{
			OutputDir: "output-universal",
			ContainerOutputFiles: []string{
				"build_info.txt",
			},
			ContainerInputDir: "input",
		},
		UniversalSpecific: UniversalSpecific{
			BuildCommands: []string{
				"cbfstool coreboot.rom extract -n build_info -f build_info.txt",
			},
		},
	}

	testCases := []struct {
		name               string
		corebootVersion    string
		corebootOptions    CorebootOpts
		universalOptions   UniversalOpts
		envVars            map[string]string
		versionFileContent string
		dirty              bool
		versionRegex       string
		wantErr            error
	}{
		{
			name:            "normal build for QEMU with user-defined KERNELVERSION",
			corebootVersion: "4.19",
			corebootOptions: CorebootOpts{
				CommonOpts:    common,
				DefconfigPath: "seabios_defconfig",
			},
			universalOptions: optionsUniversal,
			envVars: map[string]string{
				"KERNELVERSION": "0.1.2",
			},
			versionFileContent: "",
			versionRegex:       `0\.1\.2`,
			wantErr:            nil,
		},
		{
			name:            "normal build for QEMU with user-created .coreboot-version",
			corebootVersion: "4.19",
			corebootOptions: CorebootOpts{
				CommonOpts:    common,
				DefconfigPath: "seabios_defconfig",
			},
			universalOptions:   optionsUniversal,
			versionFileContent: "0.1.3",
			versionRegex:       `0\.1\.3`,
			wantErr:            nil,
		},
		{
			name:            "normal build for QEMU with auto-generated KERNELVERSION",
			corebootVersion: "4.19",
			corebootOptions: CorebootOpts{
				CommonOpts:    common,
				DefconfigPath: "seabios_defconfig",
			},
			universalOptions:   optionsUniversal,
			versionFileContent: "",
			versionRegex:       `^4\.19$`,
			wantErr:            nil,
		},
		{
			name:            "normal build for QEMU with auto-generated dirty KERNELVERSION",
			corebootVersion: "4.19",
			corebootOptions: CorebootOpts{
				CommonOpts:    common,
				DefconfigPath: "seabios_defconfig",
			},
			universalOptions:   optionsUniversal,
			versionFileContent: "",
			dirty:              true,
			versionRegex:       `^4\.19-dirty$`,
			wantErr:            nil,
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
			projectName := fmt.Sprintf("coreboot-as-submodule-%s", tc.corebootVersion)
			dirName := "coreboot"
			// Prepare options - coreboot
			tc.corebootOptions.SdkURL = fmt.Sprintf("ghcr.io/9elements/firmware-action/coreboot_%s:main", tc.corebootVersion)
			tc.corebootOptions.RepoPath = filepath.Join(tmpDir, projectName, dirName)
			// Prepare options - universal module
			tc.universalOptions.SdkURL = fmt.Sprintf("ghcr.io/9elements/firmware-action/coreboot_%s:main", tc.corebootVersion)
			tc.universalOptions.RepoPath = filepath.Join(tmpDir, tc.corebootOptions.OutputDir)

			// Change current working directory
			pwd, err := os.Getwd()
			require.NoError(t, err)
			t.Chdir(tmpDir)

			// Clone coreboot repo
			opts := gitCloneOpts{
				projectName: projectName,
				dirName:     dirName,
				destination: filepath.Join(tmpDir, projectName),
				tag:         tc.corebootVersion,
				url:         "https://review.coreboot.org/coreboot",
				fetch:       true,
			}
			gitCloneAsSubmoduleWithCache(t, &opts)

			// Copy over defconfig file into tmpDir
			repoRootPath, err := filepath.Abs(filepath.Join(pwd, "../../.."))
			require.NoError(t, err)
			//   repoPath = path to end user repository (in this case somewhere in /tmp)
			//   repoRootPath    = path to our repository with this code (contains configuration files for testing)
			err = filesystem.CopyFile(
				filepath.Join(repoRootPath, fmt.Sprintf("tests/coreboot_%s/seabios.defconfig", tc.corebootVersion)),
				filepath.Join(tmpDir, tc.corebootOptions.DefconfigPath),
			)
			require.NoError(t, err, "failed to copy defconfig")

			// Artifacts
			outputPath := filepath.Join(tmpDir, tc.corebootOptions.OutputDir)
			err = os.MkdirAll(outputPath, os.ModePerm)
			require.NoError(t, err)

			tc.corebootOptions.OutputDir = outputPath
			outputPathUniversal := filepath.Join(tmpDir, tc.universalOptions.OutputDir)
			tc.universalOptions.OutputDir = outputPathUniversal

			// Prep - environment variables
			for key, value := range tc.envVars {
				t.Setenv(key, value)
				t.Logf("Setting %s = %s\n", key, value)
			}

			// Make version file if required
			if tc.versionFileContent != "" {
				require.NoError(t, os.WriteFile(filepath.Join(projectName, dirName, ".coreboot-version"), []byte(tc.versionFileContent), 0o666))
			}

			// Change a tracked file, so that 'git describe --dirty' reports a dirty tree
			if tc.dirty {
				readme, err := os.OpenFile(filepath.Join(projectName, dirName, "README.md"), os.O_APPEND|os.O_WRONLY, 0)
				require.NoError(t, err)
				_, err = readme.WriteString("\ndirty\n")
				require.NoError(t, errors.Join(err, readme.Close()))
			}

			// Try to build coreboot
			err = tc.corebootOptions.buildFirmware(ctx, client)
			require.ErrorIs(t, err, tc.wantErr, "coreboot build returned an unexpected result")

			if tc.wantErr != nil {
				return
			}

			// Check artifacts
			assert.ErrorIs(t, filesystem.CheckFileExists(filepath.Join(outputPath, "coreboot.rom")), os.ErrExist)
			assert.ErrorIs(t, filesystem.CheckFileExists(filepath.Join(outputPath, "defconfig")), os.ErrExist)

			// Check coreboot version
			err = tc.universalOptions.buildFirmware(ctx, client)
			require.NoError(t, err, "failed to extract build_info from coreboot.rom")

			checkCorebootVersion(t, filepath.Join(outputPathUniversal, "build_info.txt"), tc.versionRegex)
		})
	}
}
