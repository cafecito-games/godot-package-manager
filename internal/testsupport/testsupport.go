// Package testsupport holds helpers for tests that depend on behavior that
// differs between operating systems. Only test files import it.
package testsupport

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

// RefuseSymlink has the signature of os.Root.Symlink and fails the way that
// does on a Windows machine without the privilege. A test puts it in place of
// symlink.CreateLink with Replace.
func RefuseSymlink(_ *os.Root, target, link string) error {
	return &os.LinkError{Op: "symlinkat", Old: target, New: link, Err: errorPrivilegeNotHeld}
}

// Replace sets a package-level variable for the rest of the test.
func Replace[Value any](t *testing.T, variable *Value, value Value) {
	t.Helper()
	previous := *variable
	t.Cleanup(func() { *variable = previous })
	*variable = value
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

// RequireNonWindowsFileNames skips a test that creates files whose names Windows
// does not allow.
func RequireNonWindowsFileNames(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot create files with these names")
	}
}

// IgnoresFileNameCase reports whether the filesystem holding directory treats
// names that differ only by case as one file, which macOS and Windows do by
// default.
func IgnoresFileNameCase(t *testing.T, directory string) bool {
	t.Helper()
	probe, err := os.MkdirTemp(directory, "case-probe-")
	if err != nil {
		t.Fatalf("creating a probe folder: %v", err)
	}
	defer func() { _ = os.Remove(probe) }()
	_, err = os.Stat(filepath.Join(directory, strings.ToUpper(filepath.Base(probe))))
	return err == nil
}

// SetTemporaryDirectory points os.TempDir at directory for the rest of the test.
// Unix reads TMPDIR; Windows reads TMP and then TEMP.
func SetTemporaryDirectory(t *testing.T, directory string) {
	t.Helper()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, directory)
	}
}

// IgnoresCase reports whether names in directory that differ only in case are
// one file, which depends on the volume rather than on the operating system.
func IgnoresCase(t *testing.T, directory string) bool {
	t.Helper()
	probe := filepath.Join(directory, "case-probe")
	if err := os.WriteFile(probe, nil, 0o644); err != nil {
		t.Fatalf("creating case probe: %v", err)
	}
	_, err := os.Lstat(filepath.Join(directory, "CASE-PROBE"))
	if removeErr := os.Remove(probe); removeErr != nil {
		t.Fatalf("removing case probe: %v", removeErr)
	}
	return err == nil
}

// PackagedExecutableMode is the archive mode of a file whose executable bit was
// set on disk. Windows has no such bit, so the packager records a plain file.
func PackagedExecutableMode() os.FileMode {
	if runtime.GOOS == "windows" {
		return 0o644
	}
	return 0o755
}
