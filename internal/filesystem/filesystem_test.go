package filesystem

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// operations runs each exported function against the same injected failure.
var operations = map[string]func() error{
	"Rename":    func() error { return Rename("old", "new") },
	"RemoveAll": func() error { return RemoveAll("old") },
}

// replaceOperations makes both operations call attempt, on a host where open
// files do or do not block changes.
func replaceOperations(t *testing.T, blocksChanges bool, attempt func() error) {
	t.Helper()
	previousBlocks, previousRename, previousRemove := openFilesBlockChanges, renamePath, removePath
	t.Cleanup(func() {
		openFilesBlockChanges, renamePath, removePath = previousBlocks, previousRename, previousRemove
	})
	openFilesBlockChanges = blocksChanges
	renamePath = func(string, string) error { return attempt() }
	removePath = func(string) error { return attempt() }
}

func TestRetriesUntilTheFileIsReleased(t *testing.T) {
	for name, operation := range operations {
		for _, code := range []syscall.Errno{errorAccessDenied, errorSharingViolation} {
			t.Run(fmt.Sprintf("%s after error %d", name, int(code)), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					attempts := 0
					replaceOperations(t, true, func() error {
						attempts++
						if attempts < 4 {
							return &fs.PathError{Op: "operation", Path: "old", Err: code}
						}
						return nil
					})
					require.NoError(t, operation())
					require.Equal(t, 4, attempts)
				})
			})
		}
	}
}

func TestGivesUpAfterTwoSecondsAndKeepsTheCause(t *testing.T) {
	for name, operation := range operations {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				attempts := 0
				cause := &fs.PathError{Op: "operation", Path: "old", Err: errorSharingViolation}
				replaceOperations(t, true, func() error {
					attempts++
					return cause
				})
				started := time.Now()
				err := operation()

				require.Equal(t, 2*time.Second, time.Since(started))
				require.Greater(t, attempts, 5)
				require.Less(t, attempts, 30, "the wait between attempts must grow")
				require.True(t, IsInUse(fmt.Errorf("wrapped: %w", err)))
				require.ErrorIs(t, err, errorSharingViolation)
				require.ErrorIs(t, err, cause)
				require.EqualError(t, err, cause.Error())
			})
		})
	}
}

func TestDoesNotRetryOtherFailures(t *testing.T) {
	cases := []struct {
		name          string
		blocksChanges bool
		err           error
	}{
		{"another error on Windows", true, errors.New("disk full")},
		{"a missing file on Windows", true, fs.ErrNotExist},
		{"the same error number elsewhere", false, errorAccessDenied},
	}
	for _, testCase := range cases {
		for name, operation := range operations {
			t.Run(testCase.name+" "+name, func(t *testing.T) {
				attempts := 0
				replaceOperations(t, testCase.blocksChanges, func() error {
					attempts++
					return testCase.err
				})
				err := operation()
				require.Equal(t, testCase.err, err)
				require.Equal(t, 1, attempts)
				require.False(t, IsInUse(err))
			})
		}
	}
}

func TestRenameAndRemoveAllChangeRealFiles(t *testing.T) {
	directory := t.TempDir()
	oldPath, newPath := filepath.Join(directory, "old"), filepath.Join(directory, "new")
	require.NoError(t, os.MkdirAll(filepath.Join(oldPath, "nested"), 0o755))

	require.NoError(t, Rename(oldPath, newPath))
	require.NoDirExists(t, oldPath)
	require.DirExists(t, filepath.Join(newPath, "nested"))

	require.NoError(t, RemoveAll(newPath))
	require.NoDirExists(t, newPath)
	require.NoError(t, RemoveAll(newPath), "removing a missing path is not an error")
}
