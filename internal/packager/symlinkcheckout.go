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
	"os/exec"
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
	return "", manifestErrorf(
		"git records %s in %s as a symbolic link, but checked it out as a plain file holding the link's target, so the archive would be wrong; turn on Developer Mode in the Windows settings, run `git config core.symlinks true` in the repository, then in that folder delete each such file and restore it with `git checkout -- <file>`",
		describePaths(placeholders), tree.path,
	)
}

// indexEntries returns what git's index records beneath directory, with paths
// relative to it. Its error completes a sentence that begins with "because".
func indexEntries(directory string) ([]gitcommand.IndexEntry, error) {
	listing, err := gitcommand.Command(context.Background(), directory, "ls-files", "-s", "-z").Output()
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

// placeholderSymlinks returns the paths recorded as symlinks whose file on disk
// is a regular file still holding the recorded target.
//
// A path the tree does not hold was deleted or became a folder, and has nothing
// to be wrong. During an unresolved merge a path is recorded once per side, and
// the file may hold any side's target.
func placeholderSymlinks(tree *addonTree, entries []gitcommand.IndexEntry) ([]string, error) {
	var placeholders []string
	found := map[string]bool{}
	for _, entry := range entries {
		if entry.Mode != gitcommand.SymlinkMode || found[entry.Path] {
			continue
		}
		position, walked := tree.positions[entry.Path]
		if !walked || tree.files[position].isSymlink {
			continue
		}
		isPlaceholder, err := holdsLinkTarget(tree.sourceAt(entry.Path), entry.ObjectID)
		if err != nil {
			return nil, err
		}
		if isPlaceholder {
			found[entry.Path] = true
			placeholders = append(placeholders, entry.Path)
		}
	}
	return placeholders, nil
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
