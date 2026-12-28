package packager

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cafecito-games/godot-package-manager/internal/gitcommand"
)

// maximumLinkTargetLength is the longest target, in bytes, that git writes out
// for a symlink. It is PATH_MAX on the hosts that can record longer ones.
const maximumLinkTargetLength = 4096

// checkSymlinkCheckout refuses an addon in which git wrote a symlink as a plain
// file holding the link target, as it does on Windows when it may not create
// links. Such a file would be packaged as an ordinary file with a path in it.
//
// It returns a warning instead when it cannot ask git. An addon does not have to
// be in a repository, and git does not have to be installed.
func checkSymlinkCheckout(tree *addonTree) (warning string, err error) {
	entries, err := indexEntries(tree.path)
	if err != nil {
		return fmt.Sprintf(
			"could not check for broken symbolic links, because %s; if the addon contains symbolic links, make sure they are not plain files",
			err,
		), nil
	}
	placeholders, err := placeholderSymlinks(tree, entries)
	if err != nil {
		return "", err
	}
	if len(placeholders) == 0 {
		return "", nil
	}
	descriptions := make([]string, 0, len(placeholders))
	for _, found := range placeholders {
		descriptions = append(descriptions, found.describe())
	}
	return "", manifestErrorf(
		"git recorded %s in %s as a symbolic link, but checked it out as a plain file holding the link's target, so the archive would be wrong; turn on Developer Mode in the Windows settings, run `git config core.symlinks true` in the repository, then in that folder delete each such file and restore it with `git checkout -- <file>`, using the recorded spelling if it differs",
		joinDescriptions(descriptions), tree.path,
	)
}

// indexEntries returns what the index of directory's repository records, with
// paths relative to directory. Its error completes a sentence that begins with
// "because".
//
// The ":/" pathspec lists the whole repository. Git compares paths with case, so
// listing only directory would return nothing if the index spells it
// differently, which a rename that changes only case leaves behind. A user can
// set GIT_LITERAL_PATHSPECS, which would make ":/" an ordinary file name that
// matches nothing, so the command turns that off.
func indexEntries(directory string) ([]gitcommand.IndexEntry, error) {
	listing, err := gitcommand.Command(
		context.Background(), directory, "--no-literal-pathspecs", "ls-files", "-s", "-z", "--", ":/",
	).Output()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("git was not found")
	}
	if exitError, ok := errors.AsType[*exec.ExitError](err); ok {
		reason, _, _ := strings.Cut(strings.TrimSpace(string(exitError.Stderr)), "\n")
		return nil, fmt.Errorf("git failed in %s: %s", directory, strings.TrimSpace(reason))
	}
	if err != nil {
		return nil, fmt.Errorf("git could not be run in %s: %w", directory, err)
	}
	return gitcommand.ParseIndexEntries(listing)
}

// placeholder is a file git wrote in place of a symlink.
type placeholder struct {
	// path is the file's path on disk, relative to the addon root.
	path string

	// recordedPath is git's spelling of the same path, relative to the addon
	// root. It can differ from path in letter case.
	recordedPath string
}

// describe names the file for a diagnostic. It includes git's own spelling when
// that differs, because git finds the entry by no other.
func (file placeholder) describe() string {
	if file.path == file.recordedPath {
		return fmt.Sprintf("%q", file.path)
	}
	return fmt.Sprintf("%q (recorded as %q)", file.path, file.recordedPath)
}

// placeholderSymlinks returns the files recorded as symlinks that are regular
// files on disk still holding the recorded target.
//
// A path the tree does not hold was deleted or became a folder, and has nothing
// to be wrong. During an unresolved merge a path is recorded once per side, and
// the file may hold any side's target.
func placeholderSymlinks(tree *addonTree, entries []gitcommand.IndexEntry) ([]placeholder, error) {
	var placeholders []placeholder
	found := map[string]bool{}
	for _, entry := range entries {
		if entry.Mode != gitcommand.SymlinkMode {
			continue
		}
		relativePath, walked := walkedPathOf(tree, entry.Path)
		if !walked || found[relativePath] || tree.files[tree.positions[relativePath]].isSymlink {
			continue
		}
		isPlaceholder, err := holdsLinkTarget(tree.sourceAt(relativePath), entry.ObjectID)
		if err != nil {
			return nil, err
		}
		if isPlaceholder {
			found[relativePath] = true
			placeholders = append(placeholders, placeholder{path: relativePath, recordedPath: entry.Path})
		}
	}
	return placeholders, nil
}

// walkedPathOf returns the walked file that an index entry names.
//
// A rename that changes only case can leave the index with the old spelling of a
// file, of a folder, or of the addon root itself, which then appears here as
// "../Addon/file". Such an entry matches only if the filesystem opens the walked
// file under the recorded spelling, so on a case-sensitive one a different file
// is never mistaken for it.
func walkedPathOf(tree *addonTree, indexPath string) (string, bool) {
	if _, walked := tree.positions[indexPath]; walked {
		return indexPath, true
	}
	recorded := filepath.Join(tree.path, filepath.FromSlash(indexPath))
	recordedInfo, err := os.Lstat(recorded)
	if err != nil {
		return "", false
	}
	for _, file := range tree.files {
		if !strings.EqualFold(tree.describe(file.relativePath), recorded) {
			continue
		}
		info, err := tree.root.Lstat(file.relativePath)
		if err == nil && os.SameFile(info, recordedInfo) {
			return file.relativePath, true
		}
	}
	return "", false
}

// holdsLinkTarget reports whether a file's content is the link target recorded
// as objectID.
//
// The bytes are compared as they are: git converts line endings only in regular
// files, never in the file it writes in place of a link.
//
// Content that cannot be a link target is accepted even when git records exactly
// that content. Where git cannot create links it keeps an entry's symlink mode
// when the author stages a real file over it.
func holdsLinkTarget(source fileSource, objectID string) (bool, error) {
	info, err := source.root.Lstat(source.name)
	if err != nil {
		return false, installErrorf("reading %s: %s", source.displayPath, err)
	}
	if info.Size() == 0 || info.Size() > maximumLinkTargetLength {
		return false, nil
	}
	content, err := readRegularFile(source)
	if err != nil {
		return false, err
	}
	return !bytes.ContainsRune(content, 0) && blobID(content, len(objectID)) == objectID, nil
}

// blobID returns the object ID git gives content, in the repository's object
// format, which the length of its IDs identifies.
func blobID(content []byte, length int) string {
	var digest hash.Hash
	if length == hex.EncodedLen(sha256.Size) {
		digest = sha256.New()
	} else {
		digest = sha1.New()
	}
	_, _ = fmt.Fprintf(digest, "blob %d\x00", len(content))
	_, _ = digest.Write(content)
	return hex.EncodeToString(digest.Sum(nil))
}
