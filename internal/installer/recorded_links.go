package installer

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cafecito-games/godot-package-manager/internal/source"
	"github.com/cafecito-games/godot-package-manager/internal/symlink"
)

// recordedLinks holds the symlinks a fetch reported because they are not
// symlinks on disk. The installer treats them as though they were, so that an
// addon is accepted or refused alike on every host.
//
// An archive or a git index may spell a path differently from the disk where
// the filesystem ignores case. Every path is therefore changed to its spelling
// on disk first, and only compared exactly after that. Comparing without regard
// to case instead would confuse separate files on other filesystems.
type recordedLinks struct {
	disk    *diskSpelling
	entries []recordedLink // sorted by path
}

// recordedLink is one symlink that a fetch reported.
type recordedLink struct {
	symlink.Entry

	// hasPlaceholder is whether the file at the link's path only holds the link's
	// target. Any other file there is part of the addon and collides with the link.
	hasPlaceholder bool
}

func newRecordedLinks(fetched source.FetchResult) (recordedLinks, error) {
	links := recordedLinks{disk: &diskSpelling{root: fetched.Dir, listings: map[string]map[string]string{}}}
	for _, reported := range []struct {
		links          map[string]string
		hasPlaceholder bool
	}{
		{fetched.PlaceholderSymlinks, true},
		{fetched.UncreatedSymlinks, false},
	} {
		for linkPath, target := range reported.links {
			spelled, err := links.disk.spellPath(linkPath)
			if err != nil {
				return recordedLinks{}, err
			}
			links.entries = append(links.entries, recordedLink{
				Entry:          symlink.Entry{Path: spelled, Target: target},
				hasPlaceholder: reported.hasPlaceholder,
			})
		}
	}
	slices.SortFunc(links.entries, func(left, right recordedLink) int {
		return strings.Compare(left.Path+"\x00"+left.Target, right.Path+"\x00"+right.Target)
	})
	return links, nil
}

// contains reports whether relativePath, spelled as on disk, is a link.
func (l recordedLinks) contains(relativePath string) bool {
	_, found := slices.BinarySearchFunc(l.entries, relativePath, func(entry recordedLink, wanted string) int {
		return strings.Compare(entry.Path, wanted)
	})
	return found
}

// lookUp finds name in directory the way the filesystem would if the links
// existed. It returns the spelling on disk, and whether that is a link.
func (l recordedLinks) lookUp(directory, name string) (spelled string, isLink bool, err error) {
	spelled, exists, err := l.disk.spell(directory, name)
	if err != nil {
		return "", false, err
	}
	if exists {
		return spelled, l.contains(path.Join(directory, spelled)), nil
	}
	if l.contains(path.Join(directory, name)) {
		return name, true, nil
	}
	// A link that was not created has no file whose identity could be compared.
	for _, link := range l.entries {
		if path.Dir(link.Path) != path.Clean(directory) || !strings.EqualFold(path.Base(link.Path), name) {
			continue
		}
		folds, err := ignoresCase(filepath.Join(l.disk.root, filepath.FromSlash(directory)))
		if err != nil {
			return "", false, err
		}
		if folds {
			return path.Base(link.Path), true, nil
		}
	}
	return name, false, nil
}

// beneath returns the links inside directory with paths relative to it.
// directory is relative to the root and spelled as on disk.
func (l recordedLinks) beneath(directory string) []recordedLink {
	if directory == "." {
		return l.entries
	}
	var links []recordedLink
	for _, link := range l.entries {
		if remainder, inside := strings.CutPrefix(link.Path, directory+"/"); inside {
			link.Path = remainder
			links = append(links, link)
		}
	}
	return links
}

// diskSpelling finds how the paths beneath root are spelled on disk. Paths are
// relative to root and use "/" separators.
type diskSpelling struct {
	root string
	// listings holds, for each directory, the spelling on disk by every spelling
	// known to refer to it.
	listings map[string]map[string]string
}

// spellPath returns relativePath as it is spelled on disk. Components that do
// not exist keep their spelling.
func (d *diskSpelling) spellPath(relativePath string) (string, error) {
	spelledPath := ""
	for component := range strings.SplitSeq(relativePath, "/") {
		spelled, _, err := d.spell(spelledPath, component)
		if err != nil {
			return "", err
		}
		spelledPath = path.Join(spelledPath, spelled)
	}
	return spelledPath, nil
}

// spell returns the name on disk of the entry that name refers to in directory,
// and whether there is one.
func (d *diskSpelling) spell(directory, name string) (string, bool, error) {
	names, err := d.list(directory)
	if err != nil {
		return "", false, err
	}
	if spelled, found := names[name]; found {
		return spelled, true, nil
	}
	location := filepath.Join(d.root, filepath.FromSlash(directory))
	wanted, err := os.Lstat(filepath.Join(location, name))
	if err != nil {
		// Also a name that this filesystem does not allow, so nothing can have it.
		return name, false, nil
	}
	for _, candidate := range names {
		info, err := os.Lstat(filepath.Join(location, candidate))
		if err != nil {
			return "", false, err
		}
		if os.SameFile(wanted, info) {
			names[name] = candidate
			return candidate, true, nil
		}
	}
	return name, true, nil
}

func (d *diskSpelling) list(directory string) (map[string]string, error) {
	if names, listed := d.listings[directory]; listed {
		return names, nil
	}
	entries, err := os.ReadDir(filepath.Join(d.root, filepath.FromSlash(directory)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	names := make(map[string]string, len(entries))
	for _, entry := range entries {
		names[entry.Name()] = entry.Name()
	}
	d.listings[directory] = names
	return names, nil
}

// ignoresCase reports whether names in directory that differ only in case refer
// to one file. That depends on the volume, or even the directory, so it is
// found out by creating a file.
func ignoresCase(directory string) (bool, error) {
	probe, err := os.CreateTemp(directory, "gpm-case-probe-*")
	if err != nil {
		return false, err
	}
	closeErr := probe.Close()
	_, statErr := os.Lstat(filepath.Join(directory, strings.ToUpper(filepath.Base(probe.Name()))))
	return statErr == nil, errors.Join(closeErr, removeAll(probe.Name()))
}
