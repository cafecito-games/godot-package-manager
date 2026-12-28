package installer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cafecito-games/godot-package-manager/internal/manifest"
	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/source"
	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
	"github.com/stretchr/testify/require"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		path := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	}
}

// installOnly is Install for tests that do not look at the warnings.
func installOnly(fetched source.FetchResult, spec manifest.AddonSpec, addonsDir string) error {
	_, err := Install(fetched, spec, addonsDir, source.Limits{})
	return err
}

func TestInstallExplicitSourcePath(t *testing.T) {
	fetched := t.TempDir()
	writeTree(t, fetched, map[string]string{"addons/dlg/plugin.cfg": "[plugin]"})
	addonsDir := t.TempDir()

	_, err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{
		Name: "dlg", SourcePath: "addons/dlg",
	}, addonsDir, source.Limits{})
	require.NoError(t, err)
	got, err := os.ReadFile(filepath.Join(addonsDir, "dlg", "plugin.cfg"))
	require.NoError(t, err)
	require.Equal(t, "[plugin]", string(got))
}

func TestInstallAutoDetectsSingleAddonsDir(t *testing.T) {
	fetched := t.TempDir()
	writeTree(t, fetched, map[string]string{"addons/dlg/plugin.cfg": "x"})
	addonsDir := t.TempDir()
	require.NoError(t, installOnly(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir))
	_, err := os.Stat(filepath.Join(addonsDir, "dlg", "plugin.cfg"))
	require.NoError(t, err)
}

func TestInstallUsesRootWhenNoAddonsDir(t *testing.T) {
	fetched := t.TempDir()
	writeTree(t, fetched, map[string]string{"plugin.cfg": "x"})
	addonsDir := t.TempDir()
	require.NoError(t, installOnly(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir))
	_, err := os.Stat(filepath.Join(addonsDir, "dlg", "plugin.cfg"))
	require.NoError(t, err)
}

func TestInstallAmbiguousFails(t *testing.T) {
	fetched := t.TempDir()
	writeTree(t, fetched, map[string]string{"addons/a/x": "1", "addons/b/y": "2"})
	_, err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, t.TempDir(), source.Limits{})
	require.Error(t, err)
	var installErr *output.InstallError
	require.ErrorAs(t, err, &installErr)
}

func TestInstallReturnsErrorWhenAddonsPathCannotBeRead(t *testing.T) {
	fetched := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(fetched, "addons"), []byte("not a directory"), 0o644))

	_, err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, t.TempDir(), source.Limits{})
	require.Error(t, err)
	var installErr *output.InstallError
	require.ErrorAs(t, err, &installErr)
	require.Contains(t, err.Error(), "reading addons directory")
}

func TestInstallBadExplicitSourcePath(t *testing.T) {
	fetched := t.TempDir()
	writeTree(t, fetched, map[string]string{"addons/dlg/plugin.cfg": "[plugin]"})
	_, err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{
		Name: "dlg", SourcePath: "addons/does_not_exist",
	}, t.TempDir(), source.Limits{})
	require.Error(t, err)
	var installErr *output.InstallError
	require.ErrorAs(t, err, &installErr)
}

func TestInstallReplacesStaleFiles(t *testing.T) {
	addonsDir := t.TempDir()
	stale := filepath.Join(addonsDir, "dlg", "old.gd")
	require.NoError(t, os.MkdirAll(filepath.Dir(stale), 0o755))
	require.NoError(t, os.WriteFile(stale, []byte("old"), 0o644))

	fetched := t.TempDir()
	writeTree(t, fetched, map[string]string{"plugin.cfg": "new"})
	require.NoError(t, installOnly(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir))
	_, err := os.Stat(stale)
	require.True(t, os.IsNotExist(err))
}

func TestInstallRejectsEscapingInstallName(t *testing.T) {
	// Place a sentinel file in the parent of addonsDir to verify it survives.
	projectDir := t.TempDir()
	addonsDir := filepath.Join(projectDir, "addons")
	require.NoError(t, os.MkdirAll(addonsDir, 0o755))
	sentinelPath := filepath.Join(projectDir, "project.godot")
	require.NoError(t, os.WriteFile(sentinelPath, []byte("sentinel"), 0o644))

	fetched := t.TempDir()
	writeTree(t, fetched, map[string]string{"plugin.cfg": "x"})

	spec := manifest.AddonSpec{Name: "dlg", InstallAs: ".."}
	_, err := Install(source.FetchResult{Dir: fetched}, spec, addonsDir, source.Limits{})
	require.Error(t, err)
	var installErr *output.InstallError
	require.ErrorAs(t, err, &installErr)

	// Sentinel must still exist — the parent directory must not have been deleted.
	_, statErr := os.Stat(sentinelPath)
	require.NoError(t, statErr, "sentinel file was deleted; Install escaped addonsDir")
}

func TestInstallRollbackOnCopyFailure(t *testing.T) {
	addonsDir := t.TempDir()

	// First install: put a known file in place.
	firstFetched := t.TempDir()
	writeTree(t, firstFetched, map[string]string{"plugin.cfg": "original"})
	require.NoError(t, installOnly(source.FetchResult{Dir: firstFetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir))
	originalFile := filepath.Join(addonsDir, "dlg", "plugin.cfg")
	content, err := os.ReadFile(originalFile)
	require.NoError(t, err)
	require.Equal(t, "original", string(content))

	// Second install: fetched tree contains a symlink, which copyTree must reject.
	badFetched := t.TempDir()
	writeTree(t, badFetched, map[string]string{"plugin.cfg": "new"})
	symlinkPath := filepath.Join(badFetched, "evil_link")
	testsupport.Symlink(t, "/etc/passwd", symlinkPath)

	_, err = Install(source.FetchResult{Dir: badFetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir, source.Limits{})
	require.Error(t, err)
	var installErr *output.InstallError
	require.ErrorAs(t, err, &installErr)

	// Original addon must still be present (rollback worked).
	content, err = os.ReadFile(originalFile)
	require.NoError(t, err)
	require.Equal(t, "original", string(content), "rollback failed: original file was lost")
}

func TestInstallRejectsSymlink(t *testing.T) {
	t.Run("absolute target", func(t *testing.T) {
		addonsDir := t.TempDir()
		fetched := t.TempDir()
		writeTree(t, fetched, map[string]string{"plugin.cfg": "x"})
		testsupport.Symlink(t, "/etc/passwd", filepath.Join(fetched, "link_to_secret"))

		_, err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir, source.Limits{})
		require.Error(t, err)
		var installErr *output.InstallError
		require.ErrorAs(t, err, &installErr)
	})

	t.Run("parent traversal escape", func(t *testing.T) {
		addonsDir := t.TempDir()
		fetched := t.TempDir()
		writeTree(t, fetched, map[string]string{"plugin.cfg": "x"})
		testsupport.Symlink(t, "../../secret", filepath.Join(fetched, "evil"))

		_, err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir, source.Limits{})
		require.Error(t, err)
		var installErr *output.InstallError
		require.ErrorAs(t, err, &installErr)
	})

	t.Run("escape out of source_path into fetched root", func(t *testing.T) {
		addonsDir := t.TempDir()
		fetched := t.TempDir()
		writeTree(t, fetched, map[string]string{
			"outside.txt":           "secret",
			"addons/dlg/plugin.cfg": "x",
		})
		testsupport.Symlink(t, "../../outside.txt", filepath.Join(fetched, "addons", "dlg", "leak"))

		_, err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir, source.Limits{})
		require.Error(t, err)
		var installErr *output.InstallError
		require.ErrorAs(t, err, &installErr)
	})

	t.Run("chained escape across two individually contained links", func(t *testing.T) {
		addonsDir := t.TempDir()
		fetched := t.TempDir()
		writeTree(t, fetched, map[string]string{"plugin.cfg": "x"})
		require.NoError(t, os.MkdirAll(filepath.Join(fetched, "a", "b"), 0o755))
		testsupport.Symlink(t, "../..", filepath.Join(fetched, "a", "b", "up"))
		testsupport.Symlink(t, "up/../secret", filepath.Join(fetched, "a", "b", "escape"))

		_, err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir, source.Limits{})
		require.Error(t, err)
		var installErr *output.InstallError
		require.ErrorAs(t, err, &installErr)
	})

	t.Run("source_path traversing a symlinked directory", func(t *testing.T) {
		addonsDir := t.TempDir()
		outside := t.TempDir()
		writeTree(t, outside, map[string]string{"dlg/plugin.cfg": "secret"})
		fetched := t.TempDir()
		testsupport.Symlink(t, outside, filepath.Join(fetched, "addons"))

		_, err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{
			Name: "dlg", SourcePath: "addons/dlg",
		}, addonsDir, source.Limits{})
		require.Error(t, err)
		var installErr *output.InstallError
		require.ErrorAs(t, err, &installErr)
	})
}

func TestInstallMaterializesContainedFrameworkSymlinks(t *testing.T) {
	addonsDir := t.TempDir()
	fetched := t.TempDir()
	frameworkPath := filepath.Join(fetched, "addons", "SwiftGodot", "bin", "SwiftGodot.framework")
	writeTree(t, fetched, map[string]string{
		"addons/SwiftGodot/plugin.cfg":                                         "[plugin]",
		"addons/SwiftGodot/bin/SwiftGodot.framework/Versions/A/SwiftGodot":     "binary",
		"addons/SwiftGodot/bin/SwiftGodot.framework/Versions/A/Resources/Info": "plist",
	})
	testsupport.Symlink(t, "A", filepath.Join(frameworkPath, "Versions", "Current"))
	testsupport.Symlink(t, "Versions/Current/SwiftGodot", filepath.Join(frameworkPath, "SwiftGodot"))
	testsupport.Symlink(t, "Versions/Current/Resources", filepath.Join(frameworkPath, "Resources"))
	testsupport.Symlink(t, "Versions/Current/Headers", filepath.Join(frameworkPath, "Headers"))

	require.NoError(t, installOnly(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "SwiftGodot"}, addonsDir))

	installedFramework := filepath.Join(addonsDir, "SwiftGodot", "bin", "SwiftGodot.framework")
	for linkName, wantTarget := range map[string]string{
		filepath.Join(installedFramework, "Versions", "Current"): "A",
		filepath.Join(installedFramework, "SwiftGodot"):          "Versions/Current/SwiftGodot",
		filepath.Join(installedFramework, "Resources"):           "Versions/Current/Resources",
		filepath.Join(installedFramework, "Headers"):             "Versions/Current/Headers",
	} {
		info, err := os.Lstat(linkName)
		require.NoError(t, err)
		require.NotZero(t, info.Mode()&os.ModeSymlink)
		gotTarget, err := os.Readlink(linkName)
		require.NoError(t, err)
		require.Equal(t, filepath.FromSlash(wantTarget), gotTarget)
	}
	content, err := os.ReadFile(filepath.Join(installedFramework, "SwiftGodot"))
	require.NoError(t, err)
	require.Equal(t, "binary", string(content))
}

func TestInstallRecoversInterruptedBackup(t *testing.T) {
	fetched := t.TempDir()
	writeTree(t, fetched, map[string]string{"plugin.cfg": "new"})
	addonsDir := t.TempDir()

	// Simulate a crash mid-swap: the destination is gone and only the
	// .gpm-backup copy survives.
	writeTree(t, filepath.Join(addonsDir, "dlg.gpm-backup"), map[string]string{"plugin.cfg": "old"})

	require.NoError(t, installOnly(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir))

	got, err := os.ReadFile(filepath.Join(addonsDir, "dlg", "plugin.cfg"))
	require.NoError(t, err)
	require.Equal(t, "new", string(got))

	_, err = os.Stat(filepath.Join(addonsDir, "dlg.gpm-backup"))
	require.True(t, os.IsNotExist(err), "leftover backup should be consumed")
}

func TestInstallDiscardsStaleBackupWhenDestinationPresent(t *testing.T) {
	fetched := t.TempDir()
	writeTree(t, fetched, map[string]string{"plugin.cfg": "new"})
	addonsDir := t.TempDir()

	writeTree(t, filepath.Join(addonsDir, "dlg"), map[string]string{"plugin.cfg": "current"})
	writeTree(t, filepath.Join(addonsDir, "dlg.gpm-backup"), map[string]string{"plugin.cfg": "stale"})

	require.NoError(t, installOnly(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir))

	got, err := os.ReadFile(filepath.Join(addonsDir, "dlg", "plugin.cfg"))
	require.NoError(t, err)
	require.Equal(t, "new", string(got))

	_, err = os.Stat(filepath.Join(addonsDir, "dlg.gpm-backup"))
	require.True(t, os.IsNotExist(err), "stale backup should be removed")
}
