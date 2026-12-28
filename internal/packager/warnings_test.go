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
