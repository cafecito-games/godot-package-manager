// Package filesystem renames and removes files on hosts where another program
// can block that by holding one of them open.
//
// Windows refuses to rename or delete a file, or a directory containing one,
// while a program such as the Godot editor has it open. Antivirus scanners cause
// the same failure for a moment after a file is written.
package filesystem

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"time"
)

const (
	// Windows reports a file held open by another program as either of these.
	errorAccessDenied     = syscall.Errno(5)
	errorSharingViolation = syscall.Errno(32)

	retryLimit  = 2 * time.Second
	firstWait   = 10 * time.Millisecond
	longestWait = 250 * time.Millisecond
)

// These are variables so tests can reproduce Windows' behavior on every host.
var (
	openFilesBlockChanges = runtime.GOOS == "windows"
	renamePath            = os.Rename
	removePath            = os.RemoveAll
)

// InUseError reports that an operation kept failing in the way an open file
// makes it fail. Windows reports a lack of permission the same way, so a message
// built from it should say that a file may be in use, not that it is.
type InUseError struct{ Err error }

func (e *InUseError) Error() string { return e.Err.Error() }
func (e *InUseError) Unwrap() error { return e.Err }

// IsInUse reports whether err came from giving up on a file that may be in use.
func IsInUse(err error) bool {
	_, ok := errors.AsType[*InUseError](err)
	return ok
}

// Rename is os.Rename, except that on Windows it waits up to two seconds for a
// file in use to be released before returning an *InUseError.
func Rename(oldPath, newPath string) error {
	return retryWhileInUse(func() error { return renamePath(oldPath, newPath) })
}

// RemoveAll is os.RemoveAll, except that on Windows it waits up to two seconds
// for a file in use to be released before returning an *InUseError. As with
// os.RemoveAll, a failure may leave part of the tree removed.
func RemoveAll(path string) error {
	return retryWhileInUse(func() error { return removePath(path) })
}

func retryWhileInUse(operation func() error) error {
	deadline := time.Now().Add(retryLimit)
	wait := firstWait
	for {
		err := operation()
		if !openFilesBlockChanges || !suggestsOpenFile(err) {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return &InUseError{Err: err}
		}
		time.Sleep(min(wait, remaining))
		wait = min(wait*2, longestWait)
	}
}

func suggestsOpenFile(err error) bool {
	return errors.Is(err, errorAccessDenied) || errors.Is(err, errorSharingViolation)
}
