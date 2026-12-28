package installer

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/cafecito-games/godot-package-manager/internal/filesystem"
	"github.com/cafecito-games/godot-package-manager/internal/manifest"
	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/source"
	"github.com/cafecito-games/godot-package-manager/internal/symlink"
)

// These are variables so tests can make changes to the addons directory fail.
var (
	rename    = filesystem.Rename
	removeAll = filesystem.RemoveAll
)

// Result describes a completed installation.
type Result struct {
	// Warnings are problems the user should know about that did not prevent the
	// installation. The caller adds which addon they concern.
	Warnings []string
}

// Install resolves the source subtree within fetched.Dir and copies it into
// <addonsDir>/<spec.InstallName()>, replacing any existing directory atomically.
// If it fails, the existing addon is left in place or moved back. The one
// exception is a failure to move it back, whose error says where it is.
//
// Where the machine does not allow symlinks, the addon gets copies of their
// targets instead. limits bounds those copies, and nothing else.
func Install(fetched source.FetchResult, spec manifest.AddonSpec, addonsDir string, limits source.Limits) (result Result, err error) {
	links, err := newRecordedLinks(fetched)
	if err != nil {
		return Result{}, wrapInstallError(err)
	}
	sourceFolder, err := resolveSourcePath(fetched.Dir, spec.SourcePath, links)
	if err != nil {
		return Result{}, wrapInstallError(err)
	}
	sourceRoot := filepath.Join(fetched.Dir, filepath.FromSlash(sourceFolder))

	if err := os.MkdirAll(addonsDir, 0o755); err != nil {
		return Result{}, &output.InstallError{Err: err}
	}

	addon, err := locateAddon(spec, addonsDir)
	if err != nil {
		return Result{}, err
	}
	if err := addon.recoverBackup(); err != nil {
		return Result{}, err
	}

	// Copy into a staging directory on the same filesystem so the final rename is atomic.
	staging, err := os.MkdirTemp(addonsDir, manifest.StagingPrefix+"*")
	if err != nil {
		return Result{}, &output.InstallError{Err: err}
	}
	defer func() {
		if err != nil {
			_ = removeAll(staging)
		}
	}()

	budget := limits.CopyBudget()
	if fetched.CopyBudget != nil {
		budget = *fetched.CopyBudget
	}
	fallback, err := copyTree(sourceRoot, staging, spec.Exclude, links.beneath(sourceFolder), budget)
	if err != nil {
		return Result{}, wrapInstallError(err)
	}
	if err := addon.replaceWith(staging); err != nil {
		return Result{}, err
	}
	result.Warnings = append(fallback.Warnings(), addon.discardBackup()...)
	return result, nil
}

// Remove deletes an installed addon and any backup of it. If it fails partway,
// calling it again finishes the job.
func Remove(spec manifest.AddonSpec, addonsDir string) error {
	addon, err := locateAddon(spec, addonsDir)
	if err != nil {
		return err
	}
	// The backup goes first. Were it the one left behind, the next installation
	// would take it for the only surviving copy and restore it.
	for _, path := range []string{addon.backup, addon.destination} {
		if err := removeAll(path); err != nil {
			return addon.changeError("remove", "could not remove "+addon.displayPath, err)
		}
	}
	return nil
}

// DiscardStaleBackup retries deleting a backup that an earlier installation had
// to leave behind. The caller must know that the installed addon is complete,
// because the backup may otherwise be the only good copy.
func DiscardStaleBackup(spec manifest.AddonSpec, addonsDir string) (Result, error) {
	addon, err := locateAddon(spec, addonsDir)
	if err != nil {
		return Result{}, err
	}
	return Result{Warnings: addon.discardBackup()}, nil
}

// addonLocation holds the paths one addon occupies.
type addonLocation struct {
	destination string
	backup      string
	displayPath string // destination relative to the project, for messages
}

func locateAddon(spec manifest.AddonSpec, addonsDir string) (addonLocation, error) {
	destination := filepath.Join(addonsDir, spec.InstallName())
	if err := containmentCheck(addonsDir, destination); err != nil {
		return addonLocation{}, err
	}
	return addonLocation{
		destination: destination,
		backup:      destination + manifest.BackupSuffix,
		displayPath: path.Join(filepath.Base(addonsDir), spec.InstallName()),
	}, nil
}

// replaceWith moves staging to the destination, first moving an existing addon
// to the backup path so it can be moved back if that fails.
func (a addonLocation) replaceWith(staging string) error {
	_, statErr := os.Stat(a.destination)
	destinationExists := statErr == nil
	if destinationExists {
		if err := rename(a.destination, a.backup); err != nil {
			return a.changeError("replace", "could not back up existing addon", err)
		}
	}
	err := rename(staging, a.destination)
	if err == nil {
		return nil
	}
	failure := a.changeError("replace", "could not move staged addon into place", err)
	if !destinationExists {
		return failure
	}
	if restoreErr := rename(a.backup, a.destination); restoreErr != nil {
		return &output.InstallError{Err: fmt.Errorf(
			"%w; the previous version could not be restored and is in %s: %w", failure, a.backup, restoreErr)}
	}
	return failure
}

// recoverBackup repairs the state left by a process that crashed mid-swap, or
// that could not delete its backup. A leftover backup is restored when the
// destination is missing (the backup is the only surviving copy) or removed when
// the destination is present (the backup is stale).
//
// Failing to remove a stale backup is an error here although it is only a
// warning after an installation. The backup path must be free before the
// installed addon can be moved there, so continuing could only fail later, and
// using a different path would leave two backups with no record of which one to
// restore after a crash.
func (a addonLocation) recoverBackup() error {
	if _, err := os.Lstat(a.backup); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return &output.InstallError{Err: err}
	}
	_, err := os.Stat(a.destination)
	if errors.Is(err, fs.ErrNotExist) {
		if err := rename(a.backup, a.destination); err != nil {
			return a.changeError("restore", "restoring interrupted addon backup", err)
		}
		return nil
	}
	if err != nil {
		// Without knowing whether the addon is there, the backup may be the only copy.
		return &output.InstallError{Err: err}
	}
	if err := removeAll(a.backup); err != nil {
		return a.changeError("replace", "could not remove the old backup "+a.backup, err)
	}
	return nil
}

// discardBackup deletes the backup, if any, and returns a warning if it cannot.
func (a addonLocation) discardBackup() []string {
	err := removeAll(a.backup)
	if err == nil {
		return nil
	}
	backup := a.displayPath + manifest.BackupSuffix
	if filesystem.IsInUse(err) {
		return []string{fmt.Sprintf("could not delete the old copy in %s: a file in it may be in use. "+
			"Close the Godot editor; the next install tries again (%v)", backup, err)}
	}
	return []string{fmt.Sprintf("could not delete the old copy in %s; the next install tries again: %v", backup, err)}
}

// changeError explains a failure to change the addon's directory. verb completes
// "could not ..." when a file may be in use; otherwise describes any other
// failure.
func (a addonLocation) changeError(verb, otherwise string, err error) error {
	if filesystem.IsInUse(err) {
		return &output.InstallError{Err: fmt.Errorf(
			"could not %s %s: a file in it may be in use. Close the Godot editor and try again (%w)",
			verb, a.displayPath, err)}
	}
	return &output.InstallError{Err: fmt.Errorf("%s: %w", otherwise, err)}
}

// containmentCheck returns an error if destination is not strictly inside
// addonsDir, preventing path-traversal via crafted install_as values.
func containmentCheck(addonsDir, destination string) error {
	cleanAddons := filepath.Clean(addonsDir)
	cleanDestination := filepath.Clean(destination)
	if !strings.HasPrefix(cleanDestination, cleanAddons+string(os.PathSeparator)) {
		return &output.InstallError{Err: fmt.Errorf(
			"install destination %q escapes addons directory %q", destination, addonsDir)}
	}
	return nil
}

// resolveSourcePath returns the directory within root to install, relative to
// root, spelled as on disk, and with "/" separators. When sourcePath is set it is
// used directly. Otherwise a single addons/<name>/ directory is auto-detected; if
// no addons/ dir exists, root is used. links are refused in the same places as
// symlinks on disk.
func resolveSourcePath(root, sourcePath string, links recordedLinks) (string, error) {
	cleanRoot := filepath.Clean(root)
	if sourcePath != "" {
		resolved := filepath.Join(cleanRoot, sourcePath)
		cleanResolved := filepath.Clean(resolved)
		if cleanResolved != cleanRoot && !strings.HasPrefix(cleanResolved, cleanRoot+string(os.PathSeparator)) {
			return "", &output.InstallError{Err: fmt.Errorf("source_path %q escapes the fetched source root", sourcePath)}
		}
		folder, err := spellWithoutSymlinks(cleanRoot, cleanResolved, sourcePath, links)
		if err != nil {
			return "", err
		}
		info, err := os.Lstat(cleanResolved)
		if err != nil {
			return "", &output.InstallError{Err: fmt.Errorf("source_path %q in fetched source: %w", sourcePath, err)}
		}
		if !info.IsDir() {
			return "", &output.InstallError{Err: fmt.Errorf("source_path %q is not a directory", sourcePath)}
		}
		return folder, nil
	}
	addonsName, isLink, err := links.lookUp("", "addons")
	if err != nil {
		return "", err
	}
	if isLink {
		return "", unsupportedLinkError(addonsName)
	}
	addonsDir := filepath.Join(cleanRoot, addonsName)
	addonsInfo, err := os.Lstat(addonsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// No addons/ directory: install from the fetched root.
			return ".", nil
		}
		return "", &output.InstallError{Err: fmt.Errorf("reading addons directory: %w", err)}
	}
	if addonsInfo.Mode()&os.ModeSymlink != 0 {
		return "", unsupportedLinkError(addonsName)
	}
	for _, link := range links.beneath(addonsName) {
		// Checked apart from the entries because a link that was not created is not
		// one of them.
		if path.Dir(link.Path) == "." {
			return "", unsupportedLinkError(path.Join(addonsName, link.Path))
		}
	}
	entries, err := os.ReadDir(addonsDir)
	if err != nil {
		return "", &output.InstallError{Err: fmt.Errorf("reading addons directory: %w", err)}
	}
	var directories []string
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			return "", unsupportedLinkError(path.Join(addonsName, entry.Name()))
		}
		if entry.IsDir() {
			directories = append(directories, entry.Name())
		}
	}
	switch len(directories) {
	case 1:
		return path.Join(addonsName, directories[0]), nil
	case 0:
		return ".", nil
	default:
		return "", &output.InstallError{Err: fmt.Errorf(
			"fetched source has multiple directories under addons/; set source_path explicitly")}
	}
}

func unsupportedLinkError(name string) error {
	return &output.InstallError{Err: fmt.Errorf("addon source contains an unsupported symlink: %s", name)}
}

// spellWithoutSymlinks returns cleanTarget relative to cleanRoot, spelled as on
// disk, and refuses it if any component is a symlink.
func spellWithoutSymlinks(cleanRoot, cleanTarget, rawSourcePath string, links recordedLinks) (string, error) {
	relative, err := filepath.Rel(cleanRoot, cleanTarget)
	if err != nil || relative == "." {
		return ".", nil
	}
	traversed := cleanRoot
	walked := ""
	for component := range strings.SplitSeq(relative, string(os.PathSeparator)) {
		spelled, isLink, err := links.lookUp(walked, component)
		if err != nil {
			return "", err
		}
		walked = path.Join(walked, spelled)
		if isLink {
			return "", unsupportedLinkError(walked)
		}
		traversed = filepath.Join(traversed, spelled)
		info, err := os.Lstat(traversed)
		if err != nil {
			return "", &output.InstallError{Err: fmt.Errorf("source_path %q in fetched source: %w", rawSourcePath, err)}
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", unsupportedLinkError(walked)
		}
	}
	return walked, nil
}

// copyTree recursively copies source to destination, materializing relative
// symlinks whose targets stay within destination and rejecting symlinks whose
// targets are absolute or escape destination. links, relative to source and
// spelled as on disk, are treated as though they were symlinks on disk.
func copyTree(source, destination string, excludeDirs []string, links []recordedLink, budget symlink.Budget) (symlink.Fallback, error) {
	excludeSet := make(map[string]struct{}, len(excludeDirs))
	for _, excludeDir := range excludeDirs {
		excludeSet[cleanExcludeDir(excludeDir)] = struct{}{}
	}
	placeholders := map[string]struct{}{}
	for _, link := range links {
		if link.hasPlaceholder {
			placeholders[link.Path] = struct{}{}
		}
	}
	skippedDirectories := map[string]struct{}{}
	symlinks := symlink.NewTree()

	walkErr := filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		relative = filepath.Clean(relative)
		if relative == "." {
			if entry.Type()&os.ModeSymlink != 0 {
				return unsupportedSourceSymlinkError(entry.Name(), fmt.Errorf("addon root must not be a symlink"))
			}
			return os.MkdirAll(destination, 0o755)
		}
		relativeSlash := filepath.ToSlash(relative)
		if entry.IsDir() {
			if _, excluded := excludeSet[relative]; excluded {
				skippedDirectories[relativeSlash] = struct{}{}
				return filepath.SkipDir
			}
		}
		if entry.Type()&os.ModeSymlink != 0 {
			rawTarget, err := os.Readlink(path)
			if err != nil {
				return err
			}
			normalizedTarget, err := symlink.NormalizeFilesystemTarget(rawTarget)
			if err != nil {
				return unsupportedSourceSymlinkError(relativeSlash, err)
			}
			if err := symlinks.AddSymlink(relativeSlash, normalizedTarget); err != nil {
				return unsupportedSourceSymlinkError(relativeSlash, err)
			}
			return nil
		}
		if _, isPlaceholder := placeholders[relativeSlash]; isPlaceholder && entry.Type().IsRegular() {
			// The file only holds the link's target; the link is added below.
			return nil
		}
		target := filepath.Join(destination, relative)
		if entry.IsDir() {
			if err := symlinks.AddDirectory(relativeSlash); err != nil {
				return unsupportedSourceSymlinkError(relativeSlash, err)
			}
			return os.MkdirAll(target, 0o755)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return &output.InstallError{Err: fmt.Errorf(
				"addon source contains an unsupported file type: %s", relativeSlash)}
		}
		if err := symlinks.AddFile(relativeSlash); err != nil {
			return unsupportedSourceSymlinkError(relativeSlash, err)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return copyFile(path, target, info.Mode())
	})
	if walkErr != nil {
		return symlink.Fallback{}, walkErr
	}
	for _, link := range links {
		if isBeneathAny(link.Path, skippedDirectories) {
			continue
		}
		if err := symlinks.AddSymlink(link.Path, link.Target); err != nil {
			return symlink.Fallback{}, unsupportedSourceSymlinkError(link.Path, err)
		}
	}
	fallback, err := symlinks.Materialize(destination, budget)
	if _, unsupported := errors.AsType[*symlink.Error](err); unsupported {
		return symlink.Fallback{}, unsupportedSourceSymlinkError("", err)
	}
	return fallback, err
}

// isBeneathAny reports whether one of directories contains linkPath.
func isBeneathAny(linkPath string, directories map[string]struct{}) bool {
	for directory := path.Dir(linkPath); directory != "."; directory = path.Dir(directory) {
		if _, found := directories[directory]; found {
			return true
		}
	}
	return false
}

func unsupportedSourceSymlinkError(fallbackName string, err error) error {
	if symlinkErr, ok := errors.AsType[*symlink.Error](err); ok {
		name := symlinkErr.Path
		if name == "" {
			name = fallbackName
		}
		return &output.InstallError{Err: fmt.Errorf(
			"addon source contains an unsupported symlink: %s (%s)", name, symlinkErr.Reason)}
	}
	return &output.InstallError{Err: fmt.Errorf(
		"addon source contains an unsupported symlink: %s (%v)", fallbackName, err)}
}

func wrapInstallError(err error) error {
	if _, ok := errors.AsType[*output.InstallError](err); ok {
		return err
	}
	return &output.InstallError{Err: err}
}

func cleanExcludeDir(excludeDir string) string {
	return filepath.Clean(filepath.FromSlash(strings.ReplaceAll(excludeDir, `\`, `/`)))
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode|0o200)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	_, err = io.Copy(out, in)
	return err
}
