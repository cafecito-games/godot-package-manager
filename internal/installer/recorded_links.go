package installer

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cafecito-games/godot-package-manager/internal/source"
	"github.com/cafecito-games/godot-package-manager/internal/symlink"
)

// recordedLinks holds the symlinks a fetch reported because they are not
// symlinks on disk. The installer treats them as though they were, so that an
// addon is accepted or refused alike on every host. It is keyed by linkKey.
type recordedLinks map[string]symlink.Entry

// linkKey ignores case, as the filesystem of a machine that reports these links
// normally does, and as symlink.Tree does everywhere.
func linkKey(relativePath string) string {
	return strings.ToLower(relativePath)
}

func newRecordedLinks(fetched source.FetchResult) recordedLinks {
	links := recordedLinks{}
	for _, reported := range []map[string]string{fetched.PlaceholderSymlinks, fetched.UncreatedSymlinks} {
		for linkPath, target := range reported {
			links[linkKey(linkPath)] = symlink.Entry{Path: linkPath, Target: target}
		}
	}
	return links
}

func (l recordedLinks) contains(relativePath string) bool {
	_, found := l[linkKey(relativePath)]
	return found
}

func (l recordedLinks) sorted() []symlink.Entry {
	sorted := make([]symlink.Entry, 0, len(l))
	for _, key := range slices.Sorted(maps.Keys(l)) {
		sorted = append(sorted, l[key])
	}
	return sorted
}

// beneath returns the links inside directory with paths relative to it. The
// links of l must be relative to root, which contains directory.
func (l recordedLinks) beneath(root, directory string) (recordedLinks, error) {
	relative, err := filepath.Rel(root, directory)
	if err != nil {
		return nil, err
	}
	if relative == "." {
		return l, nil
	}
	prefix := filepath.ToSlash(relative) + "/"
	depth := strings.Count(prefix, "/")
	links := recordedLinks{}
	for key, link := range l {
		if !strings.HasPrefix(key, linkKey(prefix)) {
			continue
		}
		// Counted in components because changing case can change a name's length.
		remainder := strings.SplitN(link.Path, "/", depth+1)[depth]
		links[linkKey(remainder)] = symlink.Entry{Path: remainder, Target: link.Target}
	}
	return links, nil
}
