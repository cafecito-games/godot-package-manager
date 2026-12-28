// Package testsupport holds helpers for tests that depend on behavior that
// differs between operating systems. Only test files import it.
package testsupport

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

// errorPrivilegeNotHeld is Windows' ERROR_PRIVILEGE_NOT_HELD, which is what
// creating a symlink returns without Developer Mode or administrator rights.
const errorPrivilegeNotHeld = syscall.Errno(1314)

// Symlink creates a symlink at link pointing to target.
//
// A Windows machine that may not create symlinks skips the test, except in CI,
// where it fails: a skip there would remove the coverage without anyone noticing.
func Symlink(t *testing.T, target, link string) {
	t.Helper()
	err := os.Symlink(target, link)
	if err == nil {
		return
	}
	if canSkipSymlinkFailure(err, runtime.GOOS, os.Getenv("CI") != "") {
		t.Skipf("this machine does not allow creating symlinks: %v", err)
	}
	t.Fatalf("creating symlink %s: %v", link, err)
}

// RequireSymlinks applies the same rule as Symlink to a test whose links are
// created by the code under test rather than by the test itself.
func RequireSymlinks(t *testing.T) {
	t.Helper()
	Symlink(t, "target", filepath.Join(t.TempDir(), "probe"))
}

func canSkipSymlinkFailure(err error, operatingSystem string, continuousIntegration bool) bool {
	return operatingSystem == "windows" && !continuousIntegration && errors.Is(err, errorPrivilegeNotHeld)
}

// RequirePermissionEnforcement skips a test that provokes a failure by removing
// permission bits, which neither Windows nor the root user enforces.
func RequirePermissionEnforcement(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not enforce permission bits")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses permission bits")
	}
}

// SetTemporaryDirectory points os.TempDir at directory for the rest of the test.
// Unix reads TMPDIR; Windows reads TMP and then TEMP.
func SetTemporaryDirectory(t *testing.T, directory string) {
	t.Helper()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, directory)
	}
}

// PackagedExecutableMode is the archive mode of a file whose executable bit was
// set on disk. Windows has no such bit, so the packager records a plain file.
func PackagedExecutableMode() os.FileMode {
	if runtime.GOOS == "windows" {
		return 0o644
	}
	return 0o755
}
