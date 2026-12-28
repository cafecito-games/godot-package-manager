package source

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/godot-package-manager/internal/manifest"
	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/symlink"
	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
)

// linkedZip returns a zip of one five-byte file and the given links.
func linkedZip(t *testing.T, links map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entry, err := writer.Create("lib/file")
	require.NoError(t, err)
	_, err = entry.Write([]byte("12345"))
	require.NoError(t, err)
	for name, target := range links {
		header := &zip.FileHeader{Name: name}
		header.SetMode(os.ModeSymlink | 0o777)
		entry, err := writer.CreateHeader(header)
		require.NoError(t, err)
		_, err = entry.Write([]byte(target))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return buffer.Bytes()
}

func linkedTarball(t *testing.T, links map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	compressor := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(compressor)
	require.NoError(t, writer.WriteHeader(&tar.Header{Name: "lib/file", Typeflag: tar.TypeReg, Mode: 0o644, Size: 5}))
	_, err := writer.Write([]byte("12345"))
	require.NoError(t, err)
	for name, target := range links {
		require.NoError(t, writer.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: target}))
	}
	require.NoError(t, writer.Close())
	require.NoError(t, compressor.Close())
	return buffer.Bytes()
}

func TestArchiveFetchReportsLinksItMayNotCreate(t *testing.T) {
	links := map[string]string{"alias": "lib", "demo/self": "../demo"}
	for name, content := range map[string][]byte{"x.zip": linkedZip(t, links), "x.tar.gz": linkedTarball(t, links)} {
		t.Run(name, func(t *testing.T) {
			testsupport.Replace(t, &symlink.CreateLink, testsupport.RefuseSymlink)
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				_, _ = writer.Write(content)
			}))
			defer server.Close()

			result, err := (&ArchiveFetcher{maxExtracted: 1000}).Fetch(t.Context(), manifest.AddonSpec{
				Source: manifest.SourceArchive, URL: server.URL + "/" + name,
			})

			require.NoError(t, err)
			defer os.RemoveAll(result.Dir)
			require.Equal(t, links, result.UncreatedSymlinks)
			require.Equal(t, []string{"lib/file"}, treeFiles(t, result.Dir))
			used := int64(len("12345") + len("lib") + len("../demo"))
			require.Equal(t, &symlink.Budget{Entries: maxExtractedFiles - 3, Bytes: 1000 - used}, result.CopyBudget)
			require.Empty(t, result.PlaceholderSymlinks)
			require.Empty(t, result.Warnings)
		})
	}
}

func TestReleaseFetchReportsLinksItMayNotCreate(t *testing.T) {
	testsupport.Replace(t, &symlink.CreateLink, testsupport.RefuseSymlink)
	content := linkedZip(t, map[string]string{"alias": "lib"})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/asset" {
			_, _ = writer.Write(content)
			return
		}
		_, _ = fmt.Fprintf(writer, `{"assets":[{"name":"x.zip","url":"http://%s/asset"}]}`, request.Host)
	}))
	defer server.Close()

	result, err := (&GitHubReleaseFetcher{APIBase: server.URL}).Fetch(t.Context(), manifest.AddonSpec{
		Source: manifest.SourceGitHubRelease, Repo: "owner/repo", Version: "v1",
	})

	require.NoError(t, err)
	defer os.RemoveAll(result.Dir)
	require.Equal(t, map[string]string{"alias": "lib"}, result.UncreatedSymlinks)
	require.NotNil(t, result.CopyBudget)
}

func TestSlicedFetchReportsLinksItMayNotCreate(t *testing.T) {
	testsupport.Replace(t, &symlink.CreateLink, testsupport.RefuseSymlink)
	fixture := craftFixture(t, map[string]craftedSlice{
		"core":  {files: map[string]string{"plugin.cfg": "[plugin]"}},
		"macos": {body: linkedZip(t, map[string]string{"alias": "lib", "configuration": "plugin.cfg"})},
	})
	withHost(t, macOSHost)

	result, _, err := fetchSlicedRelease(t, fixture, manifest.AddonSpec{}, nil)

	require.NoError(t, err)
	require.Equal(t, map[string]string{"alias": "lib", "configuration": "plugin.cfg"}, result.UncreatedSymlinks)
	require.Equal(t, maxExtractedFiles-4, result.CopyBudget.Entries, "the budget is shared by every slice")
}

func TestLimitsCopyBudget(t *testing.T) {
	require.Equal(t, symlink.Budget{Entries: maxExtractedFiles, Bytes: maxExtractedBytes}, Limits{}.CopyBudget())
	require.Equal(t, symlink.Budget{Entries: maxExtractedFiles, Bytes: 7}, Limits{MaxExtractedBytes: 7}.CopyBudget())
}

// makeRepositoryWithLinks writes the links straight into the index, so it needs
// no symlink support.
func makeRepositoryWithLinks(t *testing.T, links map[string]string) string {
	t.Helper()
	repository := makeLocalRepo(t)
	run := func(input string, arguments ...string) string {
		t.Helper()
		command := exec.Command("git", arguments...)
		command.Dir = repository
		command.Env = gitTestEnv()
		command.Stdin = strings.NewReader(input)
		result, err := command.Output()
		require.NoError(t, err)
		return strings.TrimSpace(string(result))
	}
	for name, target := range links {
		objectID := run(target, "hash-object", "-w", "--stdin")
		run("", "update-index", "--add", "--cacheinfo", "120000,"+objectID+","+name)
	}
	run("", "commit", "-q", "-m", "links")
	run("", "tag", "links")
	return repository
}

func checkOutLinksAsFiles(t *testing.T) {
	t.Helper()
	configuration := filepath.Join(t.TempDir(), "gitconfig")
	require.NoError(t, os.WriteFile(configuration, []byte("[core]\n\tsymlinks = false\n"), 0o644))
	t.Setenv("GIT_CONFIG_GLOBAL", configuration)
}

func TestGitFetchReportsPlaceholderSymlinks(t *testing.T) {
	links := map[string]string{"dir/näme with space": "../plugin.cfg", "escape": "../../outside", "missing": `a\b`}
	repository := makeRepositoryWithLinks(t, links)
	spec := manifest.AddonSpec{Source: manifest.SourceGit, URL: repository, Version: "links"}

	t.Run("without symlink support", func(t *testing.T) {
		checkOutLinksAsFiles(t)
		result, err := (&GitFetcher{}).Fetch(t.Context(), spec)
		require.NoError(t, err)
		defer os.RemoveAll(result.Dir)
		require.Equal(t, links, result.PlaceholderSymlinks)
	})
	t.Run("with symlink support", func(t *testing.T) {
		testsupport.RequireSymlinks(t)
		result, err := (&GitFetcher{}).Fetch(t.Context(), spec)
		require.NoError(t, err)
		defer os.RemoveAll(result.Dir)
		for linkPath := range result.PlaceholderSymlinks {
			info, err := os.Lstat(filepath.Join(result.Dir, filepath.FromSlash(linkPath)))
			require.NoError(t, err)
			require.True(t, info.Mode().IsRegular())
		}
	})
}

func TestGitFetchRejectsAPlaceholderTooLargeToBeATarget(t *testing.T) {
	temporaryRoot := t.TempDir()
	repository := makeRepositoryWithLinks(t, map[string]string{"huge": strings.Repeat("a", int(maxSymlinkTargetBytes)+1)})
	checkOutLinksAsFiles(t)
	testsupport.SetTemporaryDirectory(t, temporaryRoot)

	_, err := (&GitFetcher{}).Fetch(t.Context(), manifest.AddonSpec{
		Source: manifest.SourceGit, URL: repository, Version: "links",
	})

	require.Equal(t, output.ExitFetch, output.CodeFor(err))
	require.ErrorContains(t, err, "huge")
	requireTemporaryRootEmpty(t, temporaryRoot)
}

func TestGitFetchDoesNotMistakeAFileForAPlaceholder(t *testing.T) {
	repository := makeRepositoryWithLinks(t, map[string]string{"PLUGIN.CFG": "elsewhere"})
	checkOutLinksAsFiles(t)
	temporaryRoot := t.TempDir()
	ignoresCase := testsupport.IgnoresCase(t, temporaryRoot)
	testsupport.SetTemporaryDirectory(t, temporaryRoot)

	result, err := (&GitFetcher{}).Fetch(t.Context(), manifest.AddonSpec{
		Source: manifest.SourceGit, URL: repository, Version: "links",
	})

	if ignoresCase {
		require.Equal(t, output.ExitInstall, output.CodeFor(err))
		require.ErrorContains(t, err, "PLUGIN.CFG")
		require.ErrorContains(t, err, "plugin.cfg")
		requireTemporaryRootEmpty(t, temporaryRoot)
		return
	}
	require.NoError(t, err)
	require.Equal(t, map[string]string{"PLUGIN.CFG": "elsewhere"}, result.PlaceholderSymlinks)
}

// Go lowercases neither of these names to the other, yet a macOS volume that
// ignores case opens one file for both.
func TestGitFetchRejectsAPlaceholderSharingAFileUnderAnotherUnicodeSpelling(t *testing.T) {
	const longS = "\u017fource.gd"
	require.NotEqual(t, strings.ToLower("source.gd"), strings.ToLower(longS))

	repository := makeRepositoryWithLinks(t, map[string]string{"source.gd": "elsewhere", longS: "another"})
	checkOutLinksAsFiles(t)
	temporaryRoot := t.TempDir()
	probe := filepath.Join(temporaryRoot, "source.gd")
	require.NoError(t, os.WriteFile(probe, nil, 0o644))
	_, statErr := os.Lstat(filepath.Join(temporaryRoot, longS))
	require.NoError(t, os.Remove(probe))
	testsupport.SetTemporaryDirectory(t, temporaryRoot)

	result, err := (&GitFetcher{}).Fetch(t.Context(), manifest.AddonSpec{
		Source: manifest.SourceGit, URL: repository, Version: "links",
	})

	if statErr == nil {
		require.Equal(t, output.ExitInstall, output.CodeFor(err))
		require.ErrorContains(t, err, "one file on this machine")
		requireTemporaryRootEmpty(t, temporaryRoot)
		return
	}
	require.NoError(t, err)
	require.Len(t, result.PlaceholderSymlinks, 2)
}
