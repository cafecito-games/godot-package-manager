package packager

import (
	"fmt"
	"strings"

	"github.com/cafecito-games/godot-package-manager/internal/manifest"
)

// portablePathWarnings describes the packaged paths that do not survive
// extraction on every host: names Windows does not allow, and paths a volume
// that ignores letter case merges into one.
//
// paths are relative to the addon root, use "/" separators, and are in ascending
// order. They span every archive, because a consumer merges archives into one
// folder.
//
// These are warnings rather than errors because the addon still works on the
// hosts its author tested.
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

	pathsByFoldedPath := map[string][]string{}
	for _, filePath := range paths {
		folded := foldCase(filePath)
		pathsByFoldedPath[folded] = append(pathsByFoldedPath[folded], filePath)
	}
	for _, filePath := range paths {
		matching := pathsByFoldedPath[foldCase(filePath)]
		if len(matching) > 1 && matching[0] == filePath {
			warnings = append(warnings, fmt.Sprintf(
				"%s differ only in letter case, so Windows and most macOS volumes keep only one of them",
				describePaths(matching),
			))
		}
	}
	return warnings
}

// foldCase maps paths that differ only in letter case to one string. Going
// through upper case first unites letters that have several lower-case forms.
func foldCase(value string) string {
	return strings.ToLower(strings.ToUpper(value))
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
