package source

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/cafecito-games/godot-package-manager/internal/manifest"
	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/slice"
	"github.com/cafecito-games/godot-package-manager/internal/symlink"
)

const (
	// defaultMaxDownloadBytes caps the size of a downloaded (compressed) payload.
	defaultMaxDownloadBytes int64 = 512 << 20
	// maxSymlinkTargetBytes bounds an archive symlink entry's target string.
	maxSymlinkTargetBytes int64 = 4096
	// httpTimeout bounds a single HTTP request.
	httpTimeout = 60 * time.Second
)

// Extraction limits guard against decompression-bomb disk exhaustion. They are
// variables rather than constants only so tests can exercise the limits cheaply.
var (
	// maxExtractedBytes caps the total uncompressed size of an extracted archive.
	maxExtractedBytes int64 = 1 << 30
	// maxExtractedFiles caps the number of entries an archive may contain.
	maxExtractedFiles = 20000
)

// defaultHTTPClient is the shared client used when a fetcher does not provide
// its own. It is treated as immutable.
var defaultHTTPClient = &http.Client{Timeout: httpTimeout}

// ArchiveFetcher downloads and extracts a plain zip or tarball URL.
type ArchiveFetcher struct {
	// client overrides the HTTP client; nil uses defaultHTTPClient.
	client *http.Client
	// maxBytes overrides the download size cap; 0 uses defaultMaxDownloadBytes.
	maxBytes int64
	// maxExtracted overrides the extracted size cap; 0 uses maxExtractedBytes.
	maxExtracted int64
	// selectionMode is passed through to the sliced path; the zero value is the
	// declared-platforms default.
	selectionMode slice.SelectionMode
}

// Fetch downloads spec.URL, extracts it into a new temp directory, and reports
// the archive's SHA-256 checksum.
//
// When the manifest sets `index` the addon is sliced instead: the index names
// the archives, only the slices this project needs are downloaded, and the
// merged tree is still one directory, so nothing downstream changes.
func (f *ArchiveFetcher) Fetch(ctx context.Context, spec manifest.AddonSpec) (FetchResult, error) {
	resolve := archiveSliceResolver(spec.Index)
	if indexURL, sliced := slicedIndexURL(spec, resolve); sliced {
		fetcher := &slicedFetcher{
			client:         f.client,
			maxBytes:       f.maxBytes,
			maxExtracted:   f.maxExtracted,
			resolve:        resolve,
			stagingPattern: "gpm-archive-*",
			diagnostics:    archiveSlicedDiagnostics(spec),
			selectionMode:  f.selectionMode,
		}
		return fetcher.fetch(ctx, spec, indexURL)
	}

	archivePath, checksum, err := downloadToFile(ctx, f.client, spec.URL, nil, f.maxBytes)
	if err != nil {
		return FetchResult{}, err
	}
	defer func() { _ = os.Remove(archivePath) }()

	dir, err := os.MkdirTemp("", "gpm-archive-*")
	if err != nil {
		return FetchResult{}, &output.FetchError{Err: err}
	}
	guard := newExtractGuard(f.maxExtracted)
	if err := extractArchive(spec.URL, archivePath, dir, guard); err != nil {
		_ = os.RemoveAll(dir)
		return FetchResult{}, err
	}
	result := FetchResult{
		Dir:             dir,
		ResolvedVersion: spec.Version,
		Checksum:        checksum,
	}
	guard.reportSymlinks(&result)
	return result, nil
}

// httpGet issues a GET request and returns the response on a 200 status. The
// caller must close the response body. header, if non-nil, is applied to the
// request.
func httpGet(ctx context.Context, client *http.Client, rawURL string, header http.Header) (*http.Response, error) {
	if client == nil {
		client = defaultHTTPClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, &output.FetchError{Err: err}
	}
	for key, values := range header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, &output.FetchError{Err: fmt.Errorf("downloading %s: %w", rawURL, err)}
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, &output.FetchError{Err: fmt.Errorf("downloading %s: HTTP %d", rawURL, resp.StatusCode)}
	}
	return resp, nil
}

// download performs an HTTP GET and returns the response body fully in memory.
// It is intended for small payloads such as API JSON. maxBytes <= 0 uses the
// default cap.
func download(ctx context.Context, client *http.Client, rawURL string, header http.Header, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = defaultMaxDownloadBytes
	}
	resp, err := httpGet(ctx, client, rawURL, header)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, &output.FetchError{Err: err}
	}
	if int64(len(body)) > maxBytes {
		return nil, &output.FetchError{Err: fmt.Errorf(
			"downloading %s: response exceeds maximum download size of %d bytes", rawURL, maxBytes)}
	}
	return body, nil
}

// downloadToFile streams an HTTP GET response to a temporary file, computing
// its SHA-256 along the way. It returns the file path and the hex-encoded
// checksum; the caller is responsible for removing the file. maxBytes <= 0 uses
// the default cap.
func downloadToFile(ctx context.Context, client *http.Client, rawURL string, header http.Header, maxBytes int64) (string, string, error) {
	if maxBytes <= 0 {
		maxBytes = defaultMaxDownloadBytes
	}
	resp, err := httpGet(ctx, client, rawURL, header)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()

	tmp, err := os.CreateTemp("", "gpm-download-*")
	if err != nil {
		return "", "", &output.FetchError{Err: err}
	}
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, maxBytes+1))
	closeErr := tmp.Close()
	if copyErr != nil {
		_ = os.Remove(tmp.Name())
		return "", "", &output.FetchError{Err: copyErr}
	}
	if closeErr != nil {
		_ = os.Remove(tmp.Name())
		return "", "", &output.FetchError{Err: closeErr}
	}
	if written > maxBytes {
		_ = os.Remove(tmp.Name())
		return "", "", &output.FetchError{Err: fmt.Errorf(
			"downloading %s: response exceeds maximum download size of %d bytes", rawURL, maxBytes)}
	}
	return tmp.Name(), hex.EncodeToString(hasher.Sum(nil)), nil
}

// extractArchive extracts the only archive of an unsliced fetch into dir. guard
// must not have been used for anything else.
func extractArchive(nameHint, archivePath, dir string, guard *extractGuard) error {
	if err := extractArchiveInto(nameHint, archivePath, dir, guard, nil); err != nil {
		return err
	}
	return guard.finalize(dir)
}

// extractArchiveInto extracts the archive at archivePath into dir, choosing zip
// vs tar.gz based on nameHint's file extension.
//
// The guard is the caller's rather than this function's, so several archives
// merged into one directory share one budget and the extracted-size cap means
// what the flag says instead of being multiplied by the number of archives.
//
// claim, when non-nil, is called with each regular file's path relative to dir
// before that file is written. A merge uses it to refuse two archives shipping
// one path rather than letting the last one extracted win, and because the check
// happens before the write, the refusal leaves the earlier archive's file as it
// was.
func extractArchiveInto(nameHint, archivePath, dir string, guard *extractGuard, claim claimFunc) error {
	archiveName := archiveNameForDetection(nameHint)
	switch {
	case strings.HasSuffix(archiveName, ".zip"):
		return extractZip(archivePath, dir, guard, claim)
	case strings.HasSuffix(archiveName, ".tar.gz"), strings.HasSuffix(archiveName, ".tgz"):
		return extractTarGz(archivePath, dir, guard, claim)
	default:
		return &output.FetchError{Err: fmt.Errorf("unsupported archive type: %s", nameHint)}
	}
}

func archiveNameForDetection(nameHint string) string {
	if parsed, err := url.Parse(nameHint); err == nil && parsed.Path != "" {
		return strings.ToLower(parsed.Path)
	}
	return strings.ToLower(nameHint)
}

// extractGuard enforces limits on entry count and total uncompressed size over
// everything extracted under it. One guard covers one archive for an unsliced
// fetch and every merged archive for a sliced one.
type extractGuard struct {
	files    int
	bytes    int64
	maxBytes int64
	symlinks *symlink.Tree
	// symlinksRefused is set by finalize when this machine does not allow
	// creating symlinks, so none of them are on disk.
	symlinksRefused bool
	// overBudget builds the error reported when a limit is exceeded. It exists
	// because the answer depends on what the budget bounds: one archive the
	// installer is unpacking, or a set of remote archives an index asked the
	// project to download.
	overBudget func(error) error
}

func newExtractGuard(maxBytes int64) *extractGuard {
	if maxBytes <= 0 {
		maxBytes = maxExtractedBytes
	}
	return &extractGuard{
		maxBytes:   maxBytes,
		symlinks:   symlink.NewTree(),
		overBudget: func(err error) error { return &output.InstallError{Err: err} },
	}
}

// newMergeExtractGuard builds the single guard a sliced merge shares across
// every slice archive it extracts. It reports a limit as an *output.FetchError
// rather than an *output.InstallError: the budget bounds the merged tree the
// index asked the project to download, so exceeding it says the publisher ships
// more than the project allows rather than that the local filesystem refused a
// write.
func newMergeExtractGuard(maxBytes int64) *extractGuard {
	guard := newExtractGuard(maxBytes)
	guard.overBudget = func(err error) error { return &output.FetchError{Err: err} }
	return guard
}

func (g *extractGuard) addFile() error {
	g.files++
	if g.files > maxExtractedFiles {
		return g.overBudget(fmt.Errorf("archive contains more than %d entries", maxExtractedFiles))
	}
	return nil
}

func (g *extractGuard) addBytes(n int64) error {
	g.bytes += n
	if g.bytes > g.maxBytes {
		return g.overBudget(fmt.Errorf(
			"archive expands beyond the maximum extracted size of %d bytes", g.maxBytes))
	}
	return nil
}

// finalize creates the symlinks of everything extracted under the guard. Not
// being allowed to is not a failure: the installer copies the targets instead.
// Copying here would also expand, or fail on, links outside the installed addon.
func (g *extractGuard) finalize(dir string) error {
	err := g.symlinks.Create(dir)
	if errors.Is(err, symlink.ErrNotAllowed) {
		g.symlinksRefused = true
		return nil
	}
	if _, unsupported := errors.AsType[*symlink.Error](err); unsupported {
		return unsupportedArchiveSymlinkError("", err)
	}
	if err != nil {
		return &output.InstallError{Err: fmt.Errorf("creating the archive's symbolic links: %w", err)}
	}
	return nil
}

func (g *extractGuard) remaining() symlink.Budget {
	return symlink.Budget{Entries: maxExtractedFiles - g.files, Bytes: g.maxBytes - g.bytes}
}

// reportSymlinks records in result the symlinks finalize could not create.
func (g *extractGuard) reportSymlinks(result *FetchResult) {
	if !g.symlinksRefused {
		return
	}
	result.UncreatedSymlinks = map[string]string{}
	for _, link := range g.symlinks.Links() {
		result.UncreatedSymlinks[link.Path] = link.Target
	}
	budget := g.remaining()
	result.CopyBudget = &budget
}

func unsupportedArchiveSymlinkError(fallbackName string, err error) error {
	if symlinkErr, ok := errors.AsType[*symlink.Error](err); ok {
		name := symlinkErr.Path
		if fallbackName != "" {
			name = fallbackName
		}
		return &output.InstallError{Err: fmt.Errorf(
			"archive contains an unsupported symlink entry: %s (%s)", name, symlinkErr.Reason)}
	}
	return &output.InstallError{Err: fmt.Errorf(
		"archive contains an unsupported symlink entry: %s (%v)", fallbackName, err)}
}

// extractDisposition is what a claim callback decides about one archive entry.
// Its zero value writes the entry, which is what every unclaimed path gets.
type extractDisposition struct {
	// shared says another archive already extracted this path and shipping it
	// twice is intended, so the entry is accepted only if it is byte-identical to
	// what is already there, and is then discarded rather than rewritten.
	shared bool

	// mismatch builds the error reported when a shared entry's bytes differ from
	// what is already extracted. The claim callback supplies it because only the
	// caller knows which archives the two copies came from.
	mismatch func() error
}

// claimFunc records one extracted path and decides how the entry is handled. A
// nil claim means nothing is tracked and every entry is written.
type claimFunc func(relative string) (extractDisposition, error)

func extractZip(archivePath, dir string, guard *extractGuard, claim claimFunc) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return &output.InstallError{Err: err}
	}
	defer func() { _ = reader.Close() }()

	for _, zipFile := range reader.File {
		dest, err := safeJoin(dir, zipFile.Name)
		if err != nil {
			return err
		}
		relative, err := relativeExtractedPath(dir, dest)
		if err != nil {
			return err
		}
		if zipFile.Mode()&os.ModeSymlink != 0 {
			target, err := readZipSymlinkTarget(zipFile, guard)
			if err != nil {
				return err
			}
			if err := stageExtractedSymlink(zipFile.Name, relative, target, dir, dest, guard, claim); err != nil {
				return err
			}
			continue
		}
		if zipFile.FileInfo().IsDir() {
			if err := guard.symlinks.AddDirectory(relative); err != nil {
				return unsupportedArchiveSymlinkError(relative, err)
			}
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return &output.InstallError{Err: err}
			}
			continue
		}
		disposition, err := claimExtractedPath(claim, dir, dest)
		if err != nil {
			return err
		}
		if err := guard.addFile(); err != nil {
			return err
		}
		if disposition.shared {
			readCloser, err := zipFile.Open()
			if err != nil {
				return &output.InstallError{Err: err}
			}
			err = verifySharedEntry(dest, relative, readCloser, disposition, guard)
			_ = readCloser.Close()
			if err != nil {
				return err
			}
			continue
		}
		if err := guard.symlinks.AddFile(relative); err != nil {
			return unsupportedArchiveSymlinkError(relative, err)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return &output.InstallError{Err: err}
		}
		readCloser, err := zipFile.Open()
		if err != nil {
			return &output.InstallError{Err: err}
		}
		err = writeFile(dest, readCloser, zipFile.Mode(), guard)
		_ = readCloser.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func extractTarGz(archivePath, dir string, guard *extractGuard, claim claimFunc) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return &output.InstallError{Err: err}
	}
	defer func() { _ = file.Close() }()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return &output.InstallError{Err: err}
	}
	defer func() { _ = gzipReader.Close() }()

	tarReader := tar.NewReader(gzipReader)
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return &output.InstallError{Err: err}
		}
		dest, err := safeJoin(dir, header.Name)
		if err != nil {
			return err
		}
		relative, err := relativeExtractedPath(dir, dest)
		if err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := guard.symlinks.AddDirectory(relative); err != nil {
				return unsupportedArchiveSymlinkError(relative, err)
			}
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return &output.InstallError{Err: err}
			}
		case tar.TypeReg:
			disposition, err := claimExtractedPath(claim, dir, dest)
			if err != nil {
				return err
			}
			if err := guard.addFile(); err != nil {
				return err
			}
			if disposition.shared {
				if err := verifySharedEntry(dest, relative, tarReader, disposition, guard); err != nil {
					return err
				}
				continue
			}
			if err := guard.symlinks.AddFile(relative); err != nil {
				return unsupportedArchiveSymlinkError(relative, err)
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return &output.InstallError{Err: err}
			}
			if err := writeFile(dest, tarReader, os.FileMode(header.Mode), guard); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := guard.addFile(); err != nil {
				return err
			}
			if err := guard.addBytes(int64(len(header.Linkname))); err != nil {
				return err
			}
			if int64(len(header.Linkname)) > maxSymlinkTargetBytes {
				return unsupportedArchiveSymlinkError(header.Name, fmt.Errorf(
					"symlink target exceeds %d bytes", maxSymlinkTargetBytes))
			}
			if err := stageExtractedSymlink(header.Name, relative, header.Linkname, dir, dest, guard, claim); err != nil {
				return err
			}
		case tar.TypeLink:
			return &output.InstallError{Err: fmt.Errorf(
				"archive contains an unsupported hard link entry: %s", header.Name)}
		}
	}
}

func readZipSymlinkTarget(zipFile *zip.File, guard *extractGuard) (string, error) {
	if err := guard.addFile(); err != nil {
		return "", err
	}
	readCloser, err := zipFile.Open()
	if err != nil {
		return "", &output.InstallError{Err: err}
	}
	defer func() { _ = readCloser.Close() }()

	limit := maxSymlinkTargetBytes
	if remaining := guard.maxBytes - guard.bytes; remaining < limit {
		limit = remaining
	}
	if limit < 0 {
		limit = 0
	}
	targetBytes, err := io.ReadAll(io.LimitReader(readCloser, limit+1))
	if err != nil {
		return "", &output.InstallError{Err: err}
	}
	if err := guard.addBytes(int64(len(targetBytes))); err != nil {
		return "", err
	}
	if int64(len(targetBytes)) > maxSymlinkTargetBytes {
		return "", unsupportedArchiveSymlinkError(zipFile.Name, fmt.Errorf(
			"symlink target exceeds %d bytes", maxSymlinkTargetBytes))
	}
	return string(targetBytes), nil
}

func stageExtractedSymlink(
	rawName, relative, target, dir, dest string,
	guard *extractGuard,
	claim claimFunc,
) error {
	if strings.ContainsRune(rawName, '\\') || strings.HasSuffix(rawName, "/") {
		return unsupportedArchiveSymlinkError(rawName, fmt.Errorf(
			"symlink entry name must be a relative slash-separated path without trailing '/'"))
	}
	if relative == "." {
		return unsupportedArchiveSymlinkError(rawName, fmt.Errorf(
			"symlink entry cannot replace the archive root"))
	}
	if err := symlink.ValidateRelativeTarget(relative, target); err != nil {
		return unsupportedArchiveSymlinkError(rawName, err)
	}
	disposition, err := claimExtractedPath(claim, dir, dest)
	if err != nil {
		return err
	}
	if disposition.shared {
		found, matches := guard.symlinks.SharedSymlinkMatches(relative, target)
		if !found || !matches {
			return disposition.mismatch()
		}
		return nil
	}
	if err := guard.symlinks.AddSymlink(relative, target); err != nil {
		return unsupportedArchiveSymlinkError(rawName, err)
	}
	return nil
}

func relativeExtractedPath(dir, dest string) (string, error) {
	relative, err := filepath.Rel(filepath.Clean(dir), dest)
	if err != nil {
		return "", &output.InstallError{Err: err}
	}
	return filepath.ToSlash(relative), nil
}

// safeJoin joins base and name, returning an error if the result would escape
// base (zip-slip path traversal guard). On Windows it also refuses names that
// would open a device or an alternate data stream instead of a file.
func safeJoin(base, name string) (string, error) {
	return safeJoinOn(runtime.GOOS, base, name)
}

func safeJoinOn(operatingSystem, base, name string) (string, error) {
	dest := filepath.Join(base, name)
	if !strings.HasPrefix(dest, filepath.Clean(base)+string(os.PathSeparator)) && dest != filepath.Clean(base) {
		return "", &output.InstallError{Err: fmt.Errorf("archive entry escapes target dir: %s", name)}
	}
	// Elsewhere such names are ordinary files, so refusing them would break
	// addons that install correctly today.
	if operatingSystem == "windows" && !filepath.IsLocal(name) {
		return "", &output.InstallError{Err: fmt.Errorf("archive entry %q is not a path Windows can extract safely", name)}
	}
	return dest, nil
}

// claimExtractedPath offers one entry's destination to the merge's claim hook as
// a path relative to the extraction directory, which is the identity two
// archives would collide on. A nil hook is the single-archive case, where there
// is nothing to collide with.
func claimExtractedPath(claim claimFunc, dir, dest string) (extractDisposition, error) {
	if claim == nil {
		return extractDisposition{}, nil
	}
	relative, err := filepath.Rel(filepath.Clean(dir), dest)
	if err != nil {
		return extractDisposition{}, &output.InstallError{Err: err}
	}
	return claim(filepath.ToSlash(relative))
}

// verifySharedEntry accepts a second copy of an already-extracted path only when
// its bytes match, and writes nothing either way.
//
// The bytes are compared rather than trusted: a producer whose two archives
// share a path but disagree about its contents is reported instead of installing
// whichever archive happened to be extracted first.
//
// The reader is charged to the guard exactly as a write would be. A duplicate
// adds nothing to the merged tree, but it is still bytes the archive asked gpm
// to decompress, and leaving it uncharged would let one path repeated across
// slices expand past the cap the project set.
func verifySharedEntry(
	dest, relative string,
	reader io.Reader,
	disposition extractDisposition,
	guard *extractGuard,
) error {
	remaining := guard.maxBytes - guard.bytes
	if guard.symlinks.HasSymlink(relative) {
		written, err := io.Copy(io.Discard, io.LimitReader(reader, remaining+1))
		if err != nil {
			return &output.InstallError{Err: err}
		}
		if err := guard.addBytes(written); err != nil {
			return err
		}
		return disposition.mismatch()
	}

	existing, err := os.Open(dest)
	if err != nil {
		return &output.InstallError{Err: err}
	}
	defer func() { _ = existing.Close() }()

	counted := &countingReader{reader: io.LimitReader(reader, remaining+1)}
	identical, err := readersMatch(existing, counted)
	if err != nil {
		return &output.InstallError{Err: err}
	}
	if err := guard.addBytes(counted.count); err != nil {
		return err
	}
	if !identical {
		return disposition.mismatch()
	}
	return nil
}

// countingReader records how many bytes were read through it, so a comparison
// that stops early still charges the guard for what it consumed.
type countingReader struct {
	reader io.Reader
	count  int64
}

func (r *countingReader) Read(buffer []byte) (int, error) {
	read, err := r.reader.Read(buffer)
	r.count += int64(read)
	return read, err
}

// readersMatch reports whether two readers yield the same bytes to EOF.
func readersMatch(first, second io.Reader) (bool, error) {
	firstBuffered := bufio.NewReader(first)
	secondBuffered := bufio.NewReader(second)
	firstBuffer := make([]byte, 32*1024)
	secondBuffer := make([]byte, 32*1024)
	for {
		firstRead, firstErr := io.ReadFull(firstBuffered, firstBuffer)
		secondRead, secondErr := io.ReadFull(secondBuffered, secondBuffer)
		if firstRead != secondRead || !bytes.Equal(firstBuffer[:firstRead], secondBuffer[:secondRead]) {
			return false, nil
		}
		for _, err := range []error{firstErr, secondErr} {
			if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
				return false, err
			}
		}
		if firstErr != nil || secondErr != nil {
			// Both readers ended at the same length, which the length check above
			// already established, so they ended together.
			return true, nil
		}
	}
}

// writeFile writes reader into dest, enforcing the guard's total-size cap so a
// single entry cannot expand the archive past the guard's maximum.
func writeFile(dest string, reader io.Reader, mode os.FileMode, guard *extractGuard) error {
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode|0o200)
	if err != nil {
		return &output.InstallError{Err: err}
	}
	defer func() { _ = out.Close() }()
	remaining := guard.maxBytes - guard.bytes
	written, err := io.Copy(out, io.LimitReader(reader, remaining+1))
	if err != nil {
		return &output.InstallError{Err: err}
	}
	return guard.addBytes(written)
}

// archiveSlicedDiagnostics reports the manifest fields a sliced archive source
// ignores. A sliced addon's archives are named by its index, so `url` names no
// archive gpm downloads; the manifest still requires it for every archive
// source, so saying so is better than letting a stale URL look load-bearing.
func archiveSlicedDiagnostics(spec manifest.AddonSpec) []string {
	if spec.URL == "" {
		return nil
	}
	return []string{fmt.Sprintf(
		"addon %q is sliced, so its archives are named by %s and `url` (%s) is not downloaded",
		spec.Name, spec.Index, spec.URL)}
}
