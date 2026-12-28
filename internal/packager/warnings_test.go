package packager

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// writeRepository lays out an addon repository. The [package] table ends with
// line, and files maps paths relative to the addon subtree to their contents.
func writeRepository(t *testing.T, line string, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	config := "[package]\nname = \"addon\"\naddon_path = \"addons/addon\"\nversion = \"1.2.3\"\n" + line + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, ConfigFileName), []byte(config), 0o644))
	for path, content := range files {
		full := filepath.Join(root, "addons", "addon", filepath.FromSlash(path))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	}
	return root
}

// packageAsOnWindows makes Package behave as it does on a Windows host, or as it
// does elsewhere, for the rest of the test.
func packageAsOnWindows(t *testing.T, windows bool) {
	t.Helper()
	original := hostIsWindows
	t.Cleanup(func() { hostIsWindows = original })
	hostIsWindows = windows
}

func TestPackageWarnsOnWindowsWhenExecutableFilesAreNotDeclared(t *testing.T) {
	cases := []struct {
		name    string
		windows bool
		line    string
		warns   bool
	}{
		{"absent on Windows", true, "", true},
		{"empty on Windows", true, "executable = []", false},
		{"present on Windows", true, `executable = ["helper"]`, false},
		{"absent elsewhere", false, "", false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			packageAsOnWindows(t, testCase.windows)
			root := writeRepository(t, testCase.line, map[string]string{"helper": "helper"})
			initializeRepository(t, root, "sha1")

			result, err := Package(Options{Directory: root})
			require.NoError(t, err)
			if !testCase.warns {
				require.Empty(t, result.Warnings)
				return
			}
			require.Len(t, result.Warnings, 1)
			require.Contains(t, result.Warnings[0], "[package] executable")
			require.Contains(t, result.Warnings[0], ConfigFileName)
		})
	}
}
