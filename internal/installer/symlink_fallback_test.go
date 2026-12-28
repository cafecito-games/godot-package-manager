package installer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/godot-package-manager/internal/manifest"
	"github.com/cafecito-games/godot-package-manager/internal/source"
	"github.com/cafecito-games/godot-package-manager/internal/symlink"
	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
)

// fetchedWithoutLinks returns two equivalent fetches of the same files and
// links: one from git, with placeholder files, and one from an archive.
func fetchedWithoutLinks(t *testing.T, files, links map[string]string) map[string]source.FetchResult {
	t.Helper()
	checkout, extracted := t.TempDir(), t.TempDir()
	writeTree(t, checkout, files)
	writeTree(t, checkout, links)
	writeTree(t, extracted, files)
	return map[string]source.FetchResult{
		"git":     {Dir: checkout, PlaceholderSymlinks: links},
		"archive": {Dir: extracted, UncreatedSymlinks: links},
	}
}

func requireContent(t *testing.T, path, want string) {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	require.True(t, info.Mode().IsRegular(), path)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, want, string(content))
}

func TestInstallCopiesLinksOfTheInstalledFolderOnly(t *testing.T) {
	files := map[string]string{
		"addons/dlg/plugin.cfg":  "[plugin]",
		"addons/dlg/lib/A/file":  "content",
		"addons/dlg/docs/readme": "excluded",
		"demo/project":           "outside",
	}
	links := map[string]string{
		"addons/dlg/lib/Current": "A",
		"addons/dlg/lib/file":    "Current/file",
		"addons/dlg/broken":      "docs/readme",
		"addons/dlg/docs/link":   "/absolute",
		"demo/self":              "..",
	}
	for name, fetched := range fetchedWithoutLinks(t, files, links) {
		for _, sourcePath := range []string{"", "addons/dlg"} {
			t.Run(name+" source_path="+sourcePath, func(t *testing.T) {
				testsupport.Replace(t, &symlink.CreateLink, testsupport.RefuseSymlink)
				addonsDir := t.TempDir()

				result, err := Install(fetched, manifest.AddonSpec{
					Name: "dlg", SourcePath: sourcePath, Exclude: []string{"docs"},
				}, addonsDir, source.Limits{})

				require.NoError(t, err)
				installed := filepath.Join(addonsDir, "dlg")
				requireContent(t, filepath.Join(installed, "lib", "file"), "content")
				requireContent(t, filepath.Join(installed, "lib", "Current", "file"), "content")
				requireEntries(t, installed, "plugin.cfg", "lib")
				require.Equal(t, symlink.Fallback{
					Copied:  []symlink.Entry{{Path: "lib/Current"}, {Path: "lib/file"}},
					Skipped: []symlink.Entry{{Path: "broken"}},
				}.Warnings(), result.Warnings)
			})
		}
	}
}

func TestInstallCreatesReportedLinksWhereItCan(t *testing.T) {
	testsupport.RequireSymlinks(t)
	for name, fetched := range fetchedWithoutLinks(t, map[string]string{"plugin.cfg": "x"}, map[string]string{"link": "plugin.cfg"}) {
		t.Run(name, func(t *testing.T) {
			addonsDir := t.TempDir()
			result, err := Install(fetched, manifest.AddonSpec{Name: "dlg"}, addonsDir, source.Limits{})
			require.NoError(t, err)
			require.Empty(t, result.Warnings)
			target, err := os.Readlink(filepath.Join(addonsDir, "dlg", "link"))
			require.NoError(t, err)
			require.Equal(t, "plugin.cfg", target)
		})
	}
}

func TestInstallCopiesRealLinksItMayNotCreate(t *testing.T) {
	fetched := t.TempDir()
	writeTree(t, fetched, map[string]string{"plugin.cfg": "x"})
	testsupport.Symlink(t, "plugin.cfg", filepath.Join(fetched, "link"))
	testsupport.Replace(t, &symlink.CreateLink, testsupport.RefuseSymlink)
	addonsDir := t.TempDir()

	result, err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir, source.Limits{})

	require.NoError(t, err)
	require.Len(t, result.Warnings, 1)
	requireContent(t, filepath.Join(addonsDir, "dlg", "link"), "x")
}

func TestInstallRefusesReportedLinksLikeRealOnes(t *testing.T) {
	cases := []struct {
		name       string
		links      map[string]string
		sourcePath string
		want       string
	}{
		{"absolute target", map[string]string{"addons/dlg/evil": "/etc/passwd"}, "", "evil"},
		{"drive target", map[string]string{"addons/dlg/evil": "C:/Windows"}, "", "evil"},
		{"backslash target", map[string]string{"addons/dlg/evil": `..\..\secret`}, "", "evil"},
		{"empty target", map[string]string{"addons/dlg/evil": ""}, "", "evil"},
		{"escaping target", map[string]string{"addons/dlg/evil": "../../demo/project"}, "", "evil"},
		{"self-containing target", map[string]string{"addons/dlg/evil": "."}, "", "evil"},
		{"link beside the addon", map[string]string{"addons/other": "dlg"}, "", "addons/other"},
		{"addons itself", map[string]string{"Addons": "demo"}, "", "Addons"},
		{"source_path is a link", map[string]string{"alias": "addons/dlg"}, "alias", "alias"},
		{"source_path passes through a link", map[string]string{"demo/alias": "../addons"}, "Demo/Alias/dlg", "Alias"},
	}
	for _, testCase := range cases {
		files := map[string]string{"addons/dlg/plugin.cfg": "x", "demo/project": "x"}
		if testCase.name == "addons itself" {
			delete(files, "addons/dlg/plugin.cfg")
		}
		for name, fetched := range fetchedWithoutLinks(t, files, testCase.links) {
			t.Run(testCase.name+" from "+name, func(t *testing.T) {
				testsupport.Replace(t, &symlink.CreateLink, testsupport.RefuseSymlink)
				addonsDir := t.TempDir()
				if testCase.name == "source_path passes through a link" {
					// The spelling differs, as it may where the filesystem ignores case.
					require.NoError(t, os.MkdirAll(filepath.Join(fetched.Dir, "Demo"), 0o755))
				}

				_, err := Install(fetched, manifest.AddonSpec{Name: "dlg", SourcePath: testCase.sourcePath}, addonsDir, source.Limits{})

				requireInstallError(t, err)
				require.ErrorContains(t, err, "unsupported symlink: "+testCase.want)
				requireEntries(t, addonsDir)
			})
		}
	}
}

func TestInstallBoundsCopies(t *testing.T) {
	files := map[string]string{"dir/file": "0123456789"}
	links := map[string]string{"link": "dir"}
	exhausted := &symlink.Budget{Entries: 10, Bytes: 9}
	for name, fetched := range fetchedWithoutLinks(t, files, links) {
		t.Run(name, func(t *testing.T) {
			testsupport.Replace(t, &symlink.CreateLink, testsupport.RefuseSymlink)
			addonsDir := t.TempDir()
			install := func(fetched source.FetchResult, limits source.Limits) error {
				_, err := Install(fetched, manifest.AddonSpec{Name: "dlg"}, addonsDir, limits)
				return err
			}

			err := install(fetched, source.Limits{MaxExtractedBytes: 9})
			requireInstallError(t, err)
			require.ErrorIs(t, err, symlink.ErrTooManyBytes)
			requireEntries(t, addonsDir)

			require.NoError(t, install(fetched, source.Limits{MaxExtractedBytes: 10}))

			fetched.CopyBudget = exhausted
			require.ErrorIs(t, install(fetched, source.Limits{}), symlink.ErrTooManyBytes,
				"what the fetch already extracted counts")
		})
	}
}
