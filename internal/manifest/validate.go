package manifest

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/slice"
)

// Validate checks every addon entry for required and consistent fields.
// It returns an *output.ManifestError describing the first problem found.
func (m *Manifest) Validate() error {
	// The project platform list is checked on its own rather than only
	// through the addons that inherit it, so a typo is reported even in a
	// manifest that declares no addons yet.
	if err := validateDeclaredPlatforms(m.Project.Platforms); err != nil {
		return &output.ManifestError{Err: fmt.Errorf("[project]: %w", err)}
	}
	// Sorted so a manifest with several problems always reports the same one.
	names := slices.Sorted(maps.Keys(m.Addons))
	for _, name := range names {
		if err := validateSpec(name, m.Addons[name]); err != nil {
			return &output.ManifestError{Err: err}
		}
	}
	if err := m.validateInstallNames(names); err != nil {
		return &output.ManifestError{Err: err}
	}
	return nil
}

// validateInstallNames rejects two addons that would install into one folder.
// Case is ignored because Windows and default macOS volumes ignore it, and a
// manifest is shared between hosts. names holds the sorted keys of m.Addons.
func (m *Manifest) validateInstallNames(names []string) error {
	installName := func(name string) string {
		addon := m.Addons[name]
		addon.Name = name
		return addon.InstallName()
	}
	for index, first := range names {
		for _, second := range names[index+1:] {
			if strings.EqualFold(installName(first), installName(second)) {
				return fmt.Errorf(
					"addons %q and %q install as %q and %q, which are the same folder when case is ignored; set a different install_as on one of them",
					first, second, installName(first), installName(second))
			}
		}
	}
	return nil
}

// WindowsForbiddenCharacters are the characters, besides path separators and
// control characters, that Windows does not allow in a file name.
const WindowsForbiddenCharacters = `<>:"|?*`

// The installer puts folders with these names beside the addons, so no addon may
// use one: it would be deleted or replaced as though it were such a folder.
const (
	// BackupSuffix follows the install name of an addon whose previous version
	// is kept while the new one is moved into place.
	BackupSuffix = ".gpm-backup"
	// StagingPrefix begins the name of a folder an addon is assembled in.
	StagingPrefix = ".gpm-staging-"
)

// ValidateAddonName rejects names that could escape the addons directory when
// used as a single path segment, and names Windows cannot use for a folder.
// The rules are the same on every host because addons.toml is shared: a name
// that works only on Linux would break a teammate on Windows.
//
// It is exported because internal/packager validates an addon name too, and an
// addon name is a manifest concept: one validator shared from here is what keeps
// the producer and the consumer agreeing on which names are packageable.
func ValidateAddonName(name string) error {
	if name == "" {
		return fmt.Errorf("addon name must not be empty")
	}
	if strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("addon name %q must not contain path separators", name)
	}
	if name == "." || name == ".." {
		return fmt.Errorf("addon name %q is not a valid directory name", name)
	}
	if err := ValidateWindowsFileName(name); err != nil {
		return fmt.Errorf("addon name %q %w", name, err)
	}
	return nil
}

// ValidateWindowsFileName rejects a single path segment that Windows cannot use
// as the name of a file or folder. The error reads as the rest of a sentence
// about the name, so the caller says which name it is.
func ValidateWindowsFileName(name string) error {
	if strings.Contains(name, `\`) {
		return errors.New("must not contain a backslash, which Windows reads as a path separator")
	}
	if strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New("must not contain a control character")
	}
	if index := strings.IndexAny(name, WindowsForbiddenCharacters); index >= 0 {
		return fmt.Errorf("must not contain %q, which Windows does not allow in a file name", rune(name[index]))
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return errors.New("must not end with a dot or a space, which Windows removes")
	}
	if isWindowsDeviceName(name) {
		return errors.New("is reserved by Windows for a device")
	}
	if isInstallerName(name) {
		return fmt.Errorf("addon name %q is reserved by gpm, which uses names ending in %q or beginning with %q for its own folders",
			name, BackupSuffix, StagingPrefix)
	}
	return nil
}

// isInstallerName ignores case because some filesystems do. It compares whole
// characters, since folding can change how many bytes one takes.
func isInstallerName(name string) bool {
	characters := []rune(name)
	return len(characters) >= len(BackupSuffix) &&
		strings.EqualFold(string(characters[len(characters)-len(BackupSuffix):]), BackupSuffix) ||
		len(characters) >= len(StagingPrefix) &&
			strings.EqualFold(string(characters[:len(StagingPrefix)]), StagingPrefix)
}

// isWindowsDeviceName reports whether Windows may open a device instead of a
// file for name. An extension does not change that, nor do spaces before it.
//
// The superscript digits and the two console names are the less known members
// of the set filepath.IsLocal refuses on Windows.
func isWindowsDeviceName(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	number, found := strings.CutPrefix(base, "COM")
	if !found {
		number, found = strings.CutPrefix(base, "LPT")
	}
	return found && utf8.RuneCountInString(number) == 1 && strings.Contains("123456789¹²³", number)
}

// validateSourcePath rejects source_path values that could escape the fetched
// source root or that mean different paths on different hosts.
func validateSourcePath(sourcePath string) error {
	if strings.Contains(sourcePath, `\`) {
		return fmt.Errorf("source_path %q must use \"/\" separators", sourcePath)
	}
	if strings.HasPrefix(sourcePath, "/") {
		return fmt.Errorf("source_path %q must not be an absolute path", sourcePath)
	}
	if hasWindowsDrivePrefix(sourcePath) {
		return fmt.Errorf("source_path %q must not begin with a drive letter", sourcePath)
	}
	cleaned := path.Clean(sourcePath)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("source_path %q must not escape the source root", sourcePath)
	}
	return nil
}

// validateExcludePath rejects exclude values that do not identify a directory
// below the selected install root.
func validateExcludePath(excludePath string) error {
	if excludePath == "" {
		return fmt.Errorf("exclude path must not be empty")
	}
	normalized := strings.ReplaceAll(excludePath, `\`, `/`)
	if filepath.IsAbs(excludePath) || strings.HasPrefix(normalized, "/") || hasWindowsDrivePrefix(normalized) {
		return fmt.Errorf("exclude path %q must not be an absolute path", excludePath)
	}
	for _, component := range strings.Split(normalized, "/") {
		if component == ".." {
			return fmt.Errorf("exclude path %q must not escape the install root", excludePath)
		}
	}
	if path.Clean(normalized) == "." {
		return fmt.Errorf("exclude path %q must name a directory below the install root", excludePath)
	}
	return nil
}

func hasWindowsDrivePrefix(value string) bool {
	if len(value) < 2 || value[1] != ':' {
		return false
	}
	first := value[0]
	return (first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z')
}

// validateDeclaredPlatforms checks every entry of a manifest platforms list.
// Platform, architecture, and build-target vocabulary is owned entirely by
// internal/slice; this package names no platform of its own and defers to
// ParseDeclaredPlatform, which also rejects the implicit core slice.
func validateDeclaredPlatforms(platforms []string) error {
	for _, platform := range platforms {
		if _, err := slice.ParseDeclaredPlatform(platform); err != nil {
			return fmt.Errorf("invalid platforms entry: %w", err)
		}
	}
	return nil
}

// validateChecksum rejects checksum values that are not a bare SHA-256 digest.
// The format rule itself lives in internal/slice, the lowest layer that needs
// it, so the repository holds exactly one SHA-256 pattern.
func validateChecksum(checksum string) error {
	return slice.ValidateChecksum(checksum)
}

// scpLikeGitURL reports whether s is a git SCP-style location ([user@]host:path)
// rather than a scheme URL. It is identified by a colon that precedes the first
// slash, with no "://" present.
func scpLikeGitURL(s string) bool {
	if strings.Contains(s, "://") {
		return false
	}
	colon := strings.IndexByte(s, ':')
	slash := strings.IndexByte(s, '/')
	return colon > 0 && (slash == -1 || colon < slash)
}

// validateGitURL allows only URL forms that are safe to hand to the system git
// binary. It rejects the "transport::address" remote-helper syntax (e.g.
// "ext::sh -c ...", which would execute arbitrary commands) and values that
// could be misparsed as command-line flags. A scheme-less value is treated as
// a local filesystem path, which git can clone and which grants no access the
// user does not already have.
func validateGitURL(rawURL string) error {
	if strings.HasPrefix(rawURL, "-") {
		return fmt.Errorf("url %q must not begin with '-'", rawURL)
	}
	if strings.Contains(rawURL, "::") {
		return fmt.Errorf("url %q uses a disallowed git remote-helper syntax", rawURL)
	}
	if scpLikeGitURL(rawURL) {
		return nil
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("url %q is not a valid URL: %w", rawURL, err)
	}
	switch parsed.Scheme {
	case "https", "http", "ssh", "git", "file", "":
		return nil
	default:
		return fmt.Errorf("url %q uses unsupported scheme %q (allowed: https, http, ssh, git, file)", rawURL, parsed.Scheme)
	}
}

// validateArchiveURL allows only plain HTTP(S) archive URLs.
func validateArchiveURL(rawURL string) error {
	if strings.HasPrefix(rawURL, "-") {
		return fmt.Errorf("url %q must not begin with '-'", rawURL)
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("url %q is not a valid URL: %w", rawURL, err)
	}
	switch parsed.Scheme {
	case "http", "https":
		return nil
	case "":
		return fmt.Errorf("url %q must include an http:// or https:// scheme", rawURL)
	default:
		return fmt.Errorf("url %q uses unsupported scheme %q (allowed: http, https)", rawURL, parsed.Scheme)
	}
}

// validateGitVersion rejects refs that could be misparsed as git command-line
// flags when passed positionally to git fetch/checkout.
func validateGitVersion(version string) error {
	if strings.HasPrefix(version, "-") {
		return fmt.Errorf("version %q must not begin with '-'", version)
	}
	return nil
}

// validateSpec checks one addon entry's required fields for its source type.
func validateSpec(name string, addon AddonSpec) error {
	if err := ValidateAddonName(name); err != nil {
		return err
	}
	if addon.InstallAs != "" {
		if err := ValidateAddonName(addon.InstallAs); err != nil {
			return fmt.Errorf("addon %q: invalid install_as: %w", name, err)
		}
	}
	if addon.SourcePath != "" {
		if err := validateSourcePath(addon.SourcePath); err != nil {
			return fmt.Errorf("addon %q: invalid source_path: %w", name, err)
		}
	}
	for _, excludePath := range addon.Exclude {
		if err := validateExcludePath(excludePath); err != nil {
			return fmt.Errorf("addon %q: invalid exclude: %w", name, err)
		}
	}
	if err := validateDeclaredPlatforms(addon.Platforms); err != nil {
		return fmt.Errorf("addon %q: %w", name, err)
	}
	if addon.Index != "" {
		// Slices are published artifacts, so an index only makes sense for a
		// bare archive URL. A git source is a checkout with no published
		// artifacts, and a github-release source discovers its index from the
		// release asset list, so an index field there would be a second,
		// conflicting source of truth.
		if addon.Source != SourceArchive {
			return fmt.Errorf("addon %q: index is only supported for archive sources, not %q", name, addon.Source)
		}
		if err := validateArchiveURL(addon.Index); err != nil {
			return fmt.Errorf("addon %q: invalid index: %w", name, err)
		}
	}
	if addon.Checksum != "" {
		if addon.Source == SourceGit {
			return fmt.Errorf("addon %q: checksum is not supported for git sources", name)
		}
		if err := validateChecksum(addon.Checksum); err != nil {
			return fmt.Errorf("addon %q: invalid checksum: %w", name, err)
		}
	}

	switch addon.Source {
	case SourceGit:
		if addon.URL == "" || addon.Version == "" {
			return fmt.Errorf("addon %q: git source requires url and version", name)
		}
		if err := validateGitURL(addon.URL); err != nil {
			return fmt.Errorf("addon %q: %w", name, err)
		}
		if err := validateGitVersion(addon.Version); err != nil {
			return fmt.Errorf("addon %q: %w", name, err)
		}
	case SourceGitHubRelease:
		if addon.Repo == "" || addon.Version == "" {
			return fmt.Errorf("addon %q: github-release source requires repo and version", name)
		}
	case SourceArchive:
		if addon.URL == "" {
			return fmt.Errorf("addon %q: archive source requires url", name)
		}
		if err := validateArchiveURL(addon.URL); err != nil {
			return fmt.Errorf("addon %q: %w", name, err)
		}
	default:
		return fmt.Errorf("addon %q: unknown source %q (want git, github-release, or archive)", name, addon.Source)
	}
	return nil
}
