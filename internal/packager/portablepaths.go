package packager

import (
	"fmt"
	"strings"

	"github.com/cafecito-games/godot-package-manager/internal/manifest"
)

// portablePathWarnings describes the packaged paths that some or all consumers
// cannot install: names Windows does not allow, and paths that differ only in
// letter case, which the sliced fetcher refuses to merge on any host.
//
// paths are relative to the addon root, use "/" separators, and are in ascending
// order. They span every archive, because a consumer merges archives into one
// folder.
//
// These are warnings rather than errors because some consumers may be unaffected:
// those not on Windows, and those who install only one of the colliding slices.
func portablePathWarnings(paths []string) []string {
	var warnings []string
	reported := map[string]bool{}
	for _, filePath := range paths {
		prefix := ""
		for component := range strings.SplitSeq(filePath, "/") {
			prefix += component
			// Reported at the component, so a badly named folder yields one
			// warning rather than one for each file in it.
			if err := manifest.ValidateWindowsFileName(component); err != nil && !reported[prefix] {
				reported[prefix] = true
				warnings = append(warnings, fmt.Sprintf("Windows cannot extract %q: the name %q %s", prefix, component, err))
			}
			prefix += "/"
		}
	}

	for _, matching := range pathsDifferingByCase(paths) {
		warnings = append(warnings, fmt.Sprintf(
			"%s differ only in letter case, so gpm refuses, on every host, to install slices that together contain more than one of them",
			describePaths(matching),
		))
	}
	return warnings
}

// requireDistinctCorePaths refuses core files whose paths differ only in letter
// case. Every consumer installs core, so nobody could install the release.
func requireDistinctCorePaths(paths []string) error {
	collisions := pathsDifferingByCase(paths)
	if len(collisions) == 0 {
		return nil
	}
	descriptions := make([]string, 0, len(collisions))
	for _, matching := range collisions {
		descriptions = append(descriptions, describePaths(matching))
	}
	return manifestErrorf(
		"the core slice holds files whose paths differ only in letter case: %s; every project installs core, and gpm refuses to install such files together, so rename them",
		strings.Join(descriptions, "; "),
	)
}

// pathsDifferingByCase groups the paths that differ only in letter case, in the
// order given. A path that matches no other is left out.
func pathsDifferingByCase(paths []string) [][]string {
	pathsByFoldedPath := map[string][]string{}
	for _, filePath := range paths {
		folded := foldCase(filePath)
		pathsByFoldedPath[folded] = append(pathsByFoldedPath[folded], filePath)
	}
	var groups [][]string
	for _, filePath := range paths {
		matching := pathsByFoldedPath[foldCase(filePath)]
		if len(matching) > 1 && matching[0] == filePath {
			groups = append(groups, matching)
		}
	}
	return groups
}

// foldCase maps paths that differ only in letter case to one string, by the same
// rule the sliced fetcher uses to refuse them.
func foldCase(value string) string {
	return strings.ToLower(value)
}

// describePaths lists paths for a diagnostic, in the order given.
func describePaths(paths []string) string {
	quoted := make([]string, 0, len(paths))
	for _, filePath := range paths {
		quoted = append(quoted, fmt.Sprintf("%q", filePath))
	}
	return joinDescriptions(quoted)
}

// joinDescriptions joins one or more descriptions into a list for a sentence.
func joinDescriptions(descriptions []string) string {
	last := len(descriptions) - 1
	if last == 0 {
		return descriptions[0]
	}
	return strings.Join(descriptions[:last], ", ") + " and " + descriptions[last]
}
