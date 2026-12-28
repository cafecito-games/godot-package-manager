package testsupport

import (
	"sync"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

// HoldFileOpen opens path without FILE_SHARE_DELETE, which is how a program that
// loaded a library holds it, so Windows refuses to rename or delete the file.
// The returned function closes it; the end of the test does so otherwise.
func HoldFileOpen(t *testing.T, path string) (release func()) {
	t.Helper()
	name, err := syscall.UTF16PtrFromString(path)
	require.NoError(t, err)
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil,
		syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	require.NoError(t, err)
	release = sync.OnceFunc(func() { _ = syscall.CloseHandle(handle) })
	t.Cleanup(release)
	return release
}
