package installer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/godot-package-manager/internal/filesystem"
	"github.com/cafecito-games/godot-package-manager/internal/manifest"
	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/source"
	"github.com/stretchr/testify/require"
)

var errHeldOpen = errors.New("sharing violation")

// installScenario is an installed addon and a fetched replacement for it.
type installScenario struct {
	addonsDir, destination, backup string
	fetched                        source.FetchResult
	spec                           manifest.AddonSpec
}

func newInstallScenario(t *testing.T) installScenario {
	t.Helper()
	addonsDir := filepath.Join(t.TempDir(), "addons")
	scenario := installScenario{
		addonsDir:   addonsDir,
		destination: filepath.Join(addonsDir, "dlg"),
		backup:      filepath.Join(addonsDir, "dlg.gpm-backup"),
		fetched:     source.FetchResult{Dir: t.TempDir()},
		spec:        manifest.AddonSpec{Name: "dlg"},
	}
	writeTree(t, scenario.destination, map[string]string{"plugin.cfg": "old"})
	writeTree(t, scenario.fetched.Dir, map[string]string{"plugin.cfg": "new"})
	return scenario
}

func (s installScenario) install() (Result, error) {
	return Install(s.fetched, s.spec, s.addonsDir, source.Limits{})
}

func requirePlugin(t *testing.T, directory, want string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(directory, "plugin.cfg"))
	require.NoError(t, err)
	require.Equal(t, want, string(content))
}

func requireEntries(t *testing.T, directory string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(directory)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	require.ElementsMatch(t, want, names)
}

func requireInstallError(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	require.Equal(t, output.ExitInstall, output.CodeFor(err))
}

// failRename makes renames that match fail as though a file were in use. The
// returned function restores the real behavior.
func failRename(t *testing.T, matches func(oldPath, newPath string) bool) (restore func()) {
	t.Helper()
	previous := rename
	restore = func() { rename = previous }
	t.Cleanup(restore)
	rename = func(oldPath, newPath string) error {
		if matches(oldPath, newPath) {
			return &filesystem.InUseError{Err: errHeldOpen}
		}
		return previous(oldPath, newPath)
	}
	return restore
}

// failRemoval makes deleting path fail with err.
func failRemoval(t *testing.T, path string, err error) (restore func()) {
	t.Helper()
	previous := removeAll
	restore = func() { removeAll = previous }
	t.Cleanup(restore)
	removeAll = func(candidate string) error {
		if candidate == path {
			return err
		}
		return previous(candidate)
	}
	return restore
}

func isStaging(path string) bool {
	return strings.HasPrefix(filepath.Base(path), ".gpm-staging-")
}

func TestInstallLeavesAnAddonInUseUntouched(t *testing.T) {
	scenario := newInstallScenario(t)
	restore := failRename(t, func(oldPath, _ string) bool { return oldPath == scenario.destination })

	_, err := scenario.install()

	requireInstallError(t, err)
	require.ErrorIs(t, err, errHeldOpen)
	require.ErrorContains(t, err,
		"could not replace addons/dlg: a file in it may be in use. Close the Godot editor and try again")
	requirePlugin(t, scenario.destination, "old")
	requireEntries(t, scenario.addonsDir, "dlg")

	restore()
	_, err = scenario.install()
	require.NoError(t, err)
	requirePlugin(t, scenario.destination, "new")
}

func TestInstallRestoresTheAddonWhenTheNewOneCannotBeMovedIn(t *testing.T) {
	scenario := newInstallScenario(t)
	failRename(t, func(oldPath, _ string) bool { return isStaging(oldPath) })

	_, err := scenario.install()

	requireInstallError(t, err)
	require.ErrorIs(t, err, errHeldOpen)
	requirePlugin(t, scenario.destination, "old")
	requireEntries(t, scenario.addonsDir, "dlg")
}

func TestInstallSaysWhereTheBackupIsWhenItCannotBeRestored(t *testing.T) {
	scenario := newInstallScenario(t)
	restore := failRename(t, func(_, newPath string) bool { return newPath == scenario.destination })

	_, err := scenario.install()

	requireInstallError(t, err)
	require.ErrorIs(t, err, errHeldOpen)
	require.ErrorContains(t, err, scenario.backup)
	requirePlugin(t, scenario.backup, "old")
	requireEntries(t, scenario.addonsDir, "dlg.gpm-backup")

	restore()
	_, err = scenario.install()
	require.NoError(t, err)
	requirePlugin(t, scenario.destination, "new")
	requireEntries(t, scenario.addonsDir, "dlg")
}

func TestInstallWarnsAboutABackupItCannotDelete(t *testing.T) {
	cases := map[string]error{
		"a file in it may be in use": &filesystem.InUseError{Err: errHeldOpen},
		"disk failure":               errors.New("disk failure"),
	}
	for want, failure := range cases {
		t.Run(want, func(t *testing.T) {
			scenario := newInstallScenario(t)
			restore := failRemoval(t, scenario.backup, failure)

			result, err := scenario.install()

			require.NoError(t, err)
			require.Len(t, result.Warnings, 1)
			require.Contains(t, result.Warnings[0], "addons/dlg.gpm-backup")
			require.Contains(t, result.Warnings[0], want)
			requirePlugin(t, scenario.destination, "new")

			restore()
			result, err = scenario.install()
			require.NoError(t, err)
			require.Empty(t, result.Warnings)
			requireEntries(t, scenario.addonsDir, "dlg")
		})
	}
}

func TestInstallKeepsTheAddonWhenAStaleBackupCannotBeDeleted(t *testing.T) {
	scenario := newInstallScenario(t)
	writeTree(t, scenario.backup, map[string]string{"plugin.cfg": "stale"})
	failRemoval(t, scenario.backup, &filesystem.InUseError{Err: errHeldOpen})

	_, err := scenario.install()

	requireInstallError(t, err)
	require.ErrorIs(t, err, errHeldOpen)
	require.ErrorContains(t, err, "Close the Godot editor")
	requirePlugin(t, scenario.destination, "old")
	requireEntries(t, scenario.addonsDir, "dlg", "dlg.gpm-backup")
}

func TestDiscardStaleBackup(t *testing.T) {
	scenario := newInstallScenario(t)
	writeTree(t, scenario.backup, map[string]string{"plugin.cfg": "stale"})
	restore := failRemoval(t, scenario.backup, &filesystem.InUseError{Err: errHeldOpen})

	result, err := DiscardStaleBackup(scenario.spec, scenario.addonsDir)
	require.NoError(t, err)
	require.Len(t, result.Warnings, 1)

	restore()
	result, err = DiscardStaleBackup(scenario.spec, scenario.addonsDir)
	require.NoError(t, err)
	require.Empty(t, result.Warnings)
	requirePlugin(t, scenario.destination, "old")
	requireEntries(t, scenario.addonsDir, "dlg")
}

func TestRemoveDeletesTheAddonAndItsBackup(t *testing.T) {
	scenario := newInstallScenario(t)
	writeTree(t, scenario.backup, map[string]string{"plugin.cfg": "stale"})
	restore := failRemoval(t, scenario.destination, &filesystem.InUseError{Err: errHeldOpen})

	err := Remove(scenario.spec, scenario.addonsDir)
	requireInstallError(t, err)
	require.ErrorIs(t, err, errHeldOpen)
	require.ErrorContains(t, err, "could not remove addons/dlg: a file in it may be in use")

	restore()
	require.NoError(t, Remove(scenario.spec, scenario.addonsDir))
	requireEntries(t, scenario.addonsDir)
}

func TestRemoveRejectsEscapingInstallName(t *testing.T) {
	addonsDir := t.TempDir()
	requireInstallError(t, Remove(manifest.AddonSpec{Name: "dlg", InstallAs: "../outside"}, addonsDir))
}
