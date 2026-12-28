package filesystem

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
	"github.com/stretchr/testify/require"
)

func TestAnOpenFileBlocksItsDirectoryUntilReleased(t *testing.T) {
	directory := t.TempDir()
	oldPath, newPath := filepath.Join(directory, "old"), filepath.Join(directory, "new")
	require.NoError(t, os.Mkdir(oldPath, 0o755))
	library := filepath.Join(oldPath, "library.dll")
	require.NoError(t, os.WriteFile(library, []byte("binary"), 0o644))
	release := testsupport.HoldFileOpen(t, library)

	synctest.Test(t, func(t *testing.T) {
		err := Rename(oldPath, newPath)
		require.True(t, IsInUse(err), "rename returned %v", err)
		err = RemoveAll(oldPath)
		require.True(t, IsInUse(err), "remove returned %v", err)
	})
	require.FileExists(t, library)

	release()
	require.NoError(t, Rename(oldPath, newPath))
	require.NoError(t, RemoveAll(newPath))
	require.NoDirExists(t, newPath)
}
