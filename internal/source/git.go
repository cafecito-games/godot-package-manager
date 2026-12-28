package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/cafecito-games/godot-package-manager/internal/gitcommand"
	"github.com/cafecito-games/godot-package-manager/internal/manifest"
	"github.com/cafecito-games/godot-package-manager/internal/output"
)

// GitFetcher clones a git ref using the system `git` binary, inheriting the
// user's existing SSH and credential-helper configuration.
type GitFetcher struct{}

// Fetch clones spec.URL at spec.Version into a temp directory and reports the
// resolved commit SHA. It first attempts a shallow fetch of the ref; if that
// fails (e.g. when Version is a bare commit SHA that the server cannot resolve
// via smart-fetch), it falls back to a full fetch and then checks out the
// exact SHA or ref.
func (f *GitFetcher) Fetch(ctx context.Context, spec manifest.AddonSpec) (result FetchResult, err error) {
	// Defense in depth: the manifest validator already rejects these, but the
	// fetcher must not pass a value that git could parse as a command-line flag.
	if strings.HasPrefix(spec.URL, "-") {
		return FetchResult{}, &output.FetchError{Err: fmt.Errorf("git url %q must not begin with '-'", spec.URL)}
	}
	if strings.HasPrefix(spec.Version, "-") {
		return FetchResult{}, &output.FetchError{Err: fmt.Errorf("git version %q must not begin with '-'", spec.Version)}
	}
	if _, err := exec.LookPath("git"); err != nil {
		return FetchResult{}, &output.FetchError{Err: fmt.Errorf("git binary not found on PATH")}
	}
	dir, err := os.MkdirTemp("", "gpm-git-*")
	if err != nil {
		return FetchResult{}, &output.FetchError{Err: err}
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()

	if err := runGit(ctx, dir, "init", "-q"); err != nil {
		return FetchResult{}, err
	}
	if err := runGit(ctx, dir, "remote", "add", "origin", spec.URL); err != nil {
		return FetchResult{}, err
	}

	shallowErr := runGit(ctx, dir, "fetch", "-q", "--depth", "1", "origin", spec.Version)
	if shallowErr == nil {
		if err := runGit(ctx, dir, "-c", "advice.detachedHead=false", "checkout", "-q", "FETCH_HEAD"); err != nil {
			return FetchResult{}, err
		}
	} else {
		// Shallow fetch failed — fall back to a full fetch so that bare commit
		// SHAs and other refs not served by the shallow protocol still work.
		if err := runGit(ctx, dir, "fetch", "-q", "origin"); err != nil {
			return FetchResult{}, err
		}
		if err := runGit(ctx, dir, "-c", "advice.detachedHead=false", "checkout", "-q", spec.Version); err != nil {
			return FetchResult{}, err
		}
	}

	stdout, err := gitOutput(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return FetchResult{}, err
	}
	placeholders, err := placeholderSymlinks(ctx, dir)
	if err != nil {
		return FetchResult{}, err
	}
	return FetchResult{
		Dir:                 dir,
		ResolvedVersion:     strings.TrimSpace(stdout),
		PlaceholderSymlinks: placeholders,
	}, nil
}

// placeholderSymlinks finds the symlinks that git checked out as regular files
// holding the target, which it does where core.symlinks is false. Git for
// Windows sets that when the user may not create symlinks.
func placeholderSymlinks(ctx context.Context, directory string) (map[string]string, error) {
	listing, err := gitOutput(ctx, directory, "ls-files", "-s", "-z")
	if err != nil {
		return nil, err
	}
	entries, err := gitcommand.ParseIndexEntries([]byte(listing))
	if err != nil {
		return nil, &output.FetchError{Err: err}
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, &output.FetchError{Err: err}
	}
	defer func() { _ = root.Close() }()

	var placeholders map[string]string
	information := map[string]fs.FileInfo{}
	for _, entry := range entries {
		if entry.Mode != gitcommand.SymlinkMode {
			continue
		}
		localPath := filepath.FromSlash(entry.Path)
		info, err := root.Lstat(localPath)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, &output.FetchError{Err: err}
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if info.Size() > maxSymlinkTargetBytes {
			return nil, &output.FetchError{Err: fmt.Errorf(
				"symbolic link %q in the repository has a target longer than %d bytes", entry.Path, maxSymlinkTargetBytes)}
		}
		target, err := root.ReadFile(localPath)
		if err != nil {
			return nil, &output.FetchError{Err: err}
		}
		if placeholders == nil {
			placeholders = map[string]string{}
		}
		placeholders[entry.Path] = string(target)
		information[entry.Path] = info
	}
	if err := requireUnsharedPlaceholders(root, entries, information); err != nil {
		return nil, err
	}
	return placeholders, nil
}

// requireUnsharedPlaceholders refuses a checkout in which a symlink's placeholder
// and another entry are one file, as happens where the filesystem equates their
// names. The file may then hold the other entry's content rather than the link's
// target.
//
// Files are compared by identity, because no rule for folding names matches every
// filesystem. Grouping placeholders by size and modification time, which are
// equal for one file, avoids comparing every placeholder with every entry.
func requireUnsharedPlaceholders(
	root *os.Root, entries []gitcommand.IndexEntry, placeholders map[string]fs.FileInfo,
) error {
	if len(placeholders) == 0 {
		return nil
	}
	type signature struct {
		size     int64
		modified int64
	}
	signatureOf := func(info fs.FileInfo) signature {
		return signature{size: info.Size(), modified: info.ModTime().UnixNano()}
	}
	candidates := map[signature][]string{}
	for _, entry := range entries {
		if info, found := placeholders[entry.Path]; found {
			candidates[signatureOf(info)] = append(candidates[signatureOf(info)], entry.Path)
		}
	}
	for _, entry := range entries {
		info, err := root.Lstat(filepath.FromSlash(entry.Path))
		if err != nil {
			continue
		}
		for _, linkPath := range candidates[signatureOf(info)] {
			if linkPath != entry.Path && os.SameFile(placeholders[linkPath], info) {
				return &output.InstallError{Err: fmt.Errorf(
					"the repository contains symbolic link %q and %q, which are one file on this machine",
					linkPath, entry.Path)}
			}
		}
	}
	return nil
}

func runGit(ctx context.Context, directory string, args ...string) error {
	cmd := fetchCommand(ctx, directory, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return &output.FetchError{Err: fmt.Errorf("git %s: %v: %s",
			strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))}
	}
	return nil
}

func gitOutput(ctx context.Context, directory string, args ...string) (string, error) {
	cmd := fetchCommand(ctx, directory, args...)
	stdout, err := cmd.Output()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return "", &output.FetchError{Err: fmt.Errorf("git %s: %w: %s",
				strings.Join(args, " "), err, strings.TrimSpace(string(exitErr.Stderr)))}
		}
		return "", &output.FetchError{Err: fmt.Errorf("git %s: %w", strings.Join(args, " "), err)}
	}
	return string(stdout), nil
}

// fetchCommand builds a git invocation carrying the settings that make a
// checkout hold the same bytes on every host.
func fetchCommand(ctx context.Context, directory string, args ...string) *exec.Cmd {
	command := gitcommand.Command(ctx, directory, append(checkoutSettings(runtime.GOOS), args...)...)
	// The system-wide attributes file has no setting that turns it off.
	command.Env = append(command.Env, "GIT_ATTR_NOSYSTEM=1")
	return command
}

// checkoutSettings returns options that override the user's own git
// configuration. A repository's .gitattributes still takes precedence over the
// line-ending settings, so a file marked eol=crlf is CRLF everywhere.
func checkoutSettings(operatingSystem string) []string {
	settings := []string{
		"-c", "core.autocrlf=false",
		"-c", "core.eol=lf",
		// Empty rather than unset, because git reads a default file when it is unset.
		"-c", "core.attributesFile=",
	}
	if operatingSystem == "windows" {
		// Without this, Git for Windows cannot create paths over 260 characters.
		settings = append(settings, "-c", "core.longpaths=true")
	}
	return settings
}
