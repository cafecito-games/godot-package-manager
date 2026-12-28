// Package atomicfile replaces files so that a reader, or a crash, only ever
// observes the previous content or the complete new content.
package atomicfile

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/cafecito-games/godot-package-manager/internal/filesystem"
)

// rename is a variable so tests can make the replacement fail.
var rename = filesystem.Rename

// Write replaces the file at path with whatever write produces.
//
// The content is built in a temporary file beside path, synced, and renamed over
// it, so a failure at any point leaves an existing file untouched and removes
// the temporary one. temporaryPattern is an os.CreateTemp pattern; it should
// identify the kind of file, so one orphaned by a killed process is
// recognizable.
//
// An error returned by write is returned unchanged, which lets a caller carry
// its own error taxonomy through. Every other error names the operation that
// failed.
func Write(path, temporaryPattern string, write func(io.Writer) error) (err error) {
	temporary, err := os.CreateTemp(filepath.Dir(path), temporaryPattern)
	if err != nil {
		return fmt.Errorf("creating temporary file: %w", err)
	}
	defer func() {
		if err != nil {
			// Closing twice is harmless: the write already failed, and that is the
			// error worth reporting.
			_ = temporary.Close()
			_ = os.Remove(temporary.Name())
		}
	}()

	if err := write(temporary); err != nil {
		return err
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("syncing temporary file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("closing temporary file: %w", err)
	}
	if err := rename(temporary.Name(), path); err != nil {
		if filesystem.IsInUse(err) {
			return fmt.Errorf("could not replace %s: another program may have it open (%w)", path, err)
		}
		return fmt.Errorf("replacing file: %w", err)
	}
	return nil
}
