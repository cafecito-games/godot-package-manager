package atomicfile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/cafecito-games/godot-package-manager/internal/filesystem"
	"github.com/stretchr/testify/require"
)

func requireOnlyEntry(t *testing.T, directory, name string) {
	t.Helper()
	entries, err := os.ReadDir(directory)
	require.NoError(t, err)
	require.Len(t, entries, 1, "no temporary file may be left behind")
	require.Equal(t, name, entries[0].Name())
}

func TestWriteReplacesExistingContent(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "addons.lock")
	require.NoError(t, os.WriteFile(path, []byte("previous content"), 0o600))

	require.NoError(t, Write(path, ".test-*.tmp", func(writer io.Writer) error {
		_, err := io.WriteString(writer, "new")
		return err
	}))

	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "new", string(content))
	requireOnlyEntry(t, directory, "addons.lock")
}

func TestWriteFailureKeepsExistingContentAndReturnsTheCallbackError(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "addons.lock")
	require.NoError(t, os.WriteFile(path, []byte("previous content"), 0o600))
	failure := errors.New("encoder failed")

	err := Write(path, ".test-*.tmp", func(writer io.Writer) error {
		_, writeErr := io.WriteString(writer, "partial")
		require.NoError(t, writeErr)
		return failure
	})

	require.Equal(t, failure, err, "the callback's error must arrive unwrapped")
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "previous content", string(content))
	requireOnlyEntry(t, directory, "addons.lock")
}

func TestWriteRemovesTemporaryFileWhenReplacementFails(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "occupied")
	require.NoError(t, os.Mkdir(path, 0o755))
	replaceRename(t, os.Rename)

	err := Write(path, ".test-*.tmp", func(io.Writer) error { return nil })

	require.ErrorContains(t, err, "replacing file")
	requireOnlyEntry(t, directory, "occupied")
}

func TestWriteNamesTheFileAnotherProgramHasOpen(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "addons.lock")
	require.NoError(t, os.WriteFile(path, []byte("previous content"), 0o600))
	cause := errors.New("sharing violation")
	replaceRename(t, func(string, string) error { return &filesystem.InUseError{Err: cause} })

	err := Write(path, ".test-*.tmp", func(io.Writer) error { return nil })

	require.ErrorContains(t, err, path)
	require.ErrorContains(t, err, "another program may have it open")
	require.ErrorIs(t, err, cause)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "previous content", string(content))
	requireOnlyEntry(t, directory, "addons.lock")
}

func replaceRename(t *testing.T, replacement func(string, string) error) {
	t.Helper()
	previous := rename
	t.Cleanup(func() { rename = previous })
	rename = replacement
}
