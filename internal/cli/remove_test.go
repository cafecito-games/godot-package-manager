package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cafecito-games/godot-package-manager/internal/manifest"
	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
	"github.com/stretchr/testify/require"
)

func TestRemoveDeletesAddon(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "project.godot"), nil, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "addons.toml"),
		[]byte("[addons]\n[addons.x]\nsource = \"archive\"\nurl = \"https://example.com/x.zip\"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "addons.lock"),
		[]byte("[addons]\n[addons.x]\nresolved_version = \"abc\"\nsource_path = \"\"\nspec_hash = \"h\"\n"), 0o644))
	installed := filepath.Join(dir, "addons", "x")
	require.NoError(t, os.MkdirAll(installed, 0o755))

	cmd := newRemoveCommand(&Options{})
	cmd.SetArgs([]string{"x", "--dir", dir})
	require.NoError(t, cmd.Execute())

	_, err := os.Stat(installed)
	require.True(t, os.IsNotExist(err))
	data, _ := os.ReadFile(filepath.Join(dir, "addons.toml"))
	require.NotContains(t, string(data), "addons.x")

	lock, err := manifest.LoadLock(filepath.Join(dir, "addons.lock"))
	require.NoError(t, err)
	_, present := lock.Addons["x"]
	require.False(t, present, "lock entry for x should have been removed")
}

func TestRemoveUnknownAddon(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "project.godot"), nil, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "addons.toml"), []byte("[addons]\n"), 0o644))
	cmd := newRemoveCommand(&Options{})
	cmd.SetArgs([]string{"nope", "--dir", dir})
	err := cmd.Execute()
	require.Error(t, err)
	var usageErr *UsageError
	require.ErrorAs(t, err, &usageErr)
}

func TestRemoveKeepsTheManifestWhenFilesCannotBeDeleted(t *testing.T) {
	testsupport.RequirePermissionEnforcement(t)
	dir := t.TempDir()
	declared := []byte("[addons]\n[addons.x]\nsource = \"archive\"\nurl = \"https://example.com/x.zip\"\n")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "project.godot"), nil, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "addons.toml"), declared, 0o644))
	installed := filepath.Join(dir, "addons", "x")
	require.NoError(t, os.MkdirAll(installed, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(installed, "plugin.cfg"), nil, 0o644))
	require.NoError(t, os.Chmod(installed, 0o555))
	t.Cleanup(func() { _ = os.Chmod(installed, 0o755) })

	remove := func() error {
		cmd := newRemoveCommand(&Options{Quiet: true})
		cmd.SetArgs([]string{"x", "--dir", dir})
		return cmd.Execute()
	}
	require.Equal(t, output.ExitInstall, output.CodeFor(remove()))
	content, err := os.ReadFile(filepath.Join(dir, "addons.toml"))
	require.NoError(t, err)
	require.Equal(t, string(declared), string(content))

	require.NoError(t, os.Chmod(installed, 0o755))
	require.NoError(t, remove())
	require.NoDirExists(t, installed)
}
