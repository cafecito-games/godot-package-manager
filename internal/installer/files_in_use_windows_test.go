package installer

import (
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/cafecito-games/godot-package-manager/internal/filesystem"
	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
	"github.com/stretchr/testify/require"
)

func TestInstallSurvivesAnAddonFileHeldOpen(t *testing.T) {
	scenario := newInstallScenario(t)
	writeTree(t, scenario.destination, map[string]string{"library.dll": "old binary"})
	release := testsupport.HoldFileOpen(t, filepath.Join(scenario.destination, "library.dll"))

	synctest.Test(t, func(t *testing.T) {
		_, err := scenario.install()
		requireInstallError(t, err)
		require.True(t, filesystem.IsInUse(err), "install returned %v", err)
	})
	requirePlugin(t, scenario.destination, "old")
	require.FileExists(t, filepath.Join(scenario.destination, "library.dll"))
	requireEntries(t, scenario.addonsDir, "dlg")

	release()
	result, err := scenario.install()
	require.NoError(t, err)
	require.Empty(t, result.Warnings)
	requirePlugin(t, scenario.destination, "new")
	require.NoFileExists(t, filepath.Join(scenario.destination, "library.dll"))
	requireEntries(t, scenario.addonsDir, "dlg")
}
