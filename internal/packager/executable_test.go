package packager_test

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/packager"
	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
)

// executableConfig is a config whose [package] table ends with line.
func executableConfig(line string) string {
	return `
[package]
name       = "addon"
addon_path = "addons/addon"
version    = "1.2.3"
` + line + "\n"
}

// packagedModes maps every entry of every archive in a run to its mode.
func packagedModes(t *testing.T, result *packager.Result) map[string]os.FileMode {
	t.Helper()
	var archives []string
	for _, published := range result.Slices {
		archives = append(archives, published.File)
	}
	for _, published := range result.Artifacts {
		archives = append(archives, published.File)
	}
	modes := map[string]os.FileMode{}
	for _, archive := range archives {
		reader, err := zip.OpenReader(filepath.Join(filepath.Dir(result.Index), archive))
		require.NoError(t, err)
		for _, entry := range reader.File {
			modes[entry.Name] = entry.Mode()
		}
		require.NoError(t, reader.Close())
	}
	return modes
}

func TestPackageDecidesWhichFilesAreExecutable(t *testing.T) {
	const (
		regular    = os.FileMode(0o644)
		executable = os.FileMode(0o755)
	)
	cases := []struct {
		name string
		line string
		// Only the helper has the executable bit set on disk.
		wantHelper, wantScript, wantNested, wantExtension os.FileMode
	}{
		{"absent", "", testsupport.PackagedExecutableMode(), regular, regular, regular},
		{"empty", `executable = []`, regular, regular, regular, regular},
		{"a file without the bit", `executable = ["tools/build.sh"]`, regular, executable, regular, regular},
		{"a recursive pattern", `executable = ["**/*.sh"]`, regular, executable, executable, regular},
		{"a folder", `executable = ["tools"]`, regular, executable, executable, regular},
		{"a partitioned file", `executable = ["addon.gdextension"]`, regular, regular, regular, executable},
		{"overlapping patterns", `executable = ["bin/helper", "bin/*"]`, executable, regular, regular, regular},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			root := writeAddon(t, executableConfig(testCase.line), map[string]string{
				"addons/addon/addon.gdextension":   "[configuration]\n\nentry_symbol = \"addon_main\"\n",
				"addons/addon/bin/helper":          "helper",
				"addons/addon/tools/build.sh":      "build",
				"addons/addon/tools/deep/clean.sh": "clean",
			})
			require.NoError(t, os.Chmod(filepath.Join(root, "addons", "addon", "bin", "helper"), 0o755))

			result, err := packager.Package(packager.Options{Directory: root})
			require.NoError(t, err)
			require.Equal(t, map[string]os.FileMode{
				"addon.gdextension":   testCase.wantExtension,
				"bin/helper":          testCase.wantHelper,
				"tools/build.sh":      testCase.wantScript,
				"tools/deep/clean.sh": testCase.wantNested,
			}, packagedModes(t, result))
		})
	}
}

func TestPackageProducesTheSameArchivesWhateverTheExecutableBitOnDisk(t *testing.T) {
	root := writeAddon(t, executableConfig(`executable = ["bin/helper"]`), map[string]string{
		"addons/addon/bin/helper": "helper",
		"addons/addon/plugin.gd":  "extends Node\n",
	})
	checksums := map[string]bool{}
	for _, modes := range [][2]os.FileMode{{0o644, 0o644}, {0o755, 0o644}, {0o644, 0o755}, {0o755, 0o755}} {
		require.NoError(t, os.Chmod(filepath.Join(root, "addons", "addon", "bin", "helper"), modes[0]))
		require.NoError(t, os.Chmod(filepath.Join(root, "addons", "addon", "plugin.gd"), modes[1]))
		result, err := packager.Package(packager.Options{Directory: root})
		require.NoError(t, err)
		require.Len(t, result.Slices, 1)
		checksums[result.Slices[0].SHA256] = true
	}
	require.Len(t, checksums, 1)
}

func TestPackageAppliesTheExecutableListToFannedOutFiles(t *testing.T) {
	root := writeAddon(t, executableConfig(`executable = ["bin/editor.dylib"]`), map[string]string{
		"addons/addon/addon.gdextension": `[configuration]

entry_symbol = "addon_main"

[libraries]

macos.editor = "bin/editor.dylib"
macos.template_release.arm64 = "bin/arm64.dylib"
macos.template_release.x86_64 = "bin/x86_64.dylib"
`,
		"addons/addon/bin/editor.dylib": "editor",
		"addons/addon/bin/arm64.dylib":  "arm64",
		"addons/addon/bin/x86_64.dylib": "x86_64",
	})

	result, err := packager.Package(packager.Options{Directory: root})
	require.NoError(t, err)
	require.Len(t, result.Artifacts, 1)
	modes := packagedModes(t, result)
	require.Equal(t, os.FileMode(0o755), modes["bin/editor.dylib"])
	require.Equal(t, os.FileMode(0o644), modes["bin/arm64.dylib"])
	require.Equal(t, os.FileMode(0o644), modes["bin/x86_64.dylib"])
}

func TestPackageRejectsAnExecutablePatternThatMatchesNoRegularFile(t *testing.T) {
	files := map[string]string{"addons/addon/bin/helper": "helper"}
	t.Run("no file", func(t *testing.T) {
		root := writeAddon(t, executableConfig(`executable = ["bin/helper", "bin/helpr"]`), files)

		_, err := packager.Package(packager.Options{Directory: root})
		require.Equal(t, output.ExitManifest, output.CodeFor(err))
		require.ErrorContains(t, err, `"bin/helpr"`)
		require.NoDirExists(t, filepath.Join(root, "dist"))
	})
	t.Run("only a symlink", func(t *testing.T) {
		root := writeAddon(t, executableConfig(`executable = ["bin/alias"]`), files)
		testsupport.Symlink(t, "helper", filepath.Join(root, "addons", "addon", "bin", "alias"))

		_, err := packager.Package(packager.Options{Directory: root})
		require.Equal(t, output.ExitManifest, output.CodeFor(err))
		require.ErrorContains(t, err, `"bin/alias"`)
		require.ErrorContains(t, err, "symbolic link")
	})
}

func TestPackageKeepsAMatchedSymlinkALink(t *testing.T) {
	root := writeAddon(t, executableConfig(`executable = ["bin/*"]`), map[string]string{
		"addons/addon/bin/helper": "helper",
	})
	testsupport.Symlink(t, "helper", filepath.Join(root, "addons", "addon", "bin", "alias"))

	result, err := packager.Package(packager.Options{Directory: root})
	require.NoError(t, err)
	require.Equal(t, map[string]os.FileMode{
		"bin/alias":  os.ModeSymlink | 0o777,
		"bin/helper": 0o755,
	}, packagedModes(t, result))
}
