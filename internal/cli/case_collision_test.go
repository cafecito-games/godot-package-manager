package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/packager"
	"github.com/cafecito-games/godot-package-manager/internal/slice"
	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
)

// TestInstallRefusesPathsThatDifferOnlyByCaseWhenItNeedsBoth pins the behavior
// that the `gpm package` warning describes to authors.
func TestInstallRefusesPathsThatDifferOnlyByCaseWhenItNeedsBoth(t *testing.T) {
	cases := []struct {
		name string
		// second collides with bin/data.txt, which is in the linux slice.
		second    string
		sliceID   string
		arguments []string
		refused   bool
	}{
		{"both in the host's slice", "bin/DATA.txt", "linux.x86_64", nil, true},
		{"one in core", "bin/DATA.txt", "", nil, true},
		{"one in a slice that is not installed", "bin/DATA.txt", "windows.x86_64", nil, false},
		{"in two slices that are both installed", "bin/DATA.txt", "windows.x86_64", []string{"--all-platforms"}, true},
		{"only the folder differs", "BIN/other.txt", "", nil, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			withHost(t, hostB)
			repository := t.TempDir()
			if testsupport.IgnoresFileNameCase(t, repository) {
				t.Skip("this filesystem cannot hold two names that differ by case")
			}
			extras := map[string]string{"linux.x86_64": `"bin/data.txt"`}
			if testCase.sliceID != "" {
				if extras[testCase.sliceID] != "" {
					extras[testCase.sliceID] += ", "
				}
				extras[testCase.sliceID] += `"` + testCase.second + `"`
			}
			config := "[package]\nname = \"sliced\"\naddon_path = \"addons/sliced\"\nversion = \"1.2.3\"\nexecutable = []\n\n[package.slices]\n"
			for sliceID, patterns := range extras {
				config += `"` + sliceID + `" = [` + patterns + "]\n"
			}
			writeTestFile(t, repository, packager.ConfigFileName, config)
			addonRoot := filepath.Join(repository, "addons", slicedAddonName)
			writeTestFile(t, addonRoot, "plugin.cfg", "[plugin]\n")
			writeTestFile(t, addonRoot, "bin/data.txt", "first")
			writeTestFile(t, addonRoot, testCase.second, "second")

			result, err := packager.Package(packager.Options{Directory: repository})
			require.NoError(t, err)
			fixture := slicedFixture{assets: map[string][]byte{}}
			distribution := filepath.Dir(result.Index)
			entries, err := os.ReadDir(distribution)
			require.NoError(t, err)
			for _, entry := range entries {
				fixture.assets[entry.Name()] = readFileBytes(t, filepath.Join(distribution, entry.Name()))
			}
			fixture.indexBytes = fixture.assets[slice.IndexFileName]
			project := newSlicedProject(t, servePublisher(t, fixture))

			var stdout, stderr bytes.Buffer
			code := Execute(append([]string{"install", "--dir", project}, testCase.arguments...), &stdout, &stderr)
			if testCase.refused {
				require.Equal(t, output.ExitFetch, code, stderr.String())
				require.Contains(t, stderr.String(), "case-insensitive")
				return
			}
			require.Equal(t, output.ExitOK, code, stderr.String())
		})
	}
}
