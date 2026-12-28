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

// installWithoutLinks installs fetched on a machine that refuses symlinks.
func installWithoutLinks(t *testing.T, fetched source.FetchResult, spec manifest.AddonSpec) (string, Result, error) {
	t.Helper()
	testsupport.Replace(t, &symlink.CreateLink, testsupport.RefuseSymlink)
	spec.Name = "dlg"
	addonsDir := t.TempDir()
	result, err := Install(fetched, spec, addonsDir, source.Limits{})
	return filepath.Join(addonsDir, "dlg"), result, err
}

func requireCaseSensitive(t *testing.T, directory string) {
	t.Helper()
	if testsupport.IgnoresCase(t, directory) {
		t.Skip("this volume ignores case")
	}
}

func requireCaseInsensitive(t *testing.T, directory string) {
	t.Helper()
	if !testsupport.IgnoresCase(t, directory) {
		t.Skip("this volume distinguishes case")
	}
}

func TestInstallRejectsAPlaceholderBesideAFileOfAnotherCase(t *testing.T) {
	fetched := t.TempDir()
	requireCaseSensitive(t, fetched)
	writeTree(t, fetched, map[string]string{"plugin.cfg": "[plugin]", "PLUGIN.CFG": "readme", "readme": "x"})

	_, _, placeholderErr := installWithoutLinks(t, source.FetchResult{
		Dir: fetched, PlaceholderSymlinks: map[string]string{"PLUGIN.CFG": "readme"},
	}, manifest.AddonSpec{})

	require.NoError(t, os.Remove(filepath.Join(fetched, "PLUGIN.CFG")))
	testsupport.Symlink(t, "readme", filepath.Join(fetched, "PLUGIN.CFG"))
	_, _, linkErr := installWithoutLinks(t, source.FetchResult{Dir: fetched}, manifest.AddonSpec{})

	requireInstallError(t, placeholderErr)
	require.ErrorContains(t, placeholderErr, `collides with regular file "plugin.cfg"`)
	require.EqualError(t, linkErr, placeholderErr.Error())
}

// A filesystem can open an existing file under a name that the archive used for a
// link, as Windows does for "plugin.cfg." and "plugin.cfg".
func TestInstallKeepsAFileAtThePathOfALinkThatWasNotCreated(t *testing.T) {
	fetched := t.TempDir()
	writeTree(t, fetched, map[string]string{"plugin.cfg": "[plugin]", "other.cfg": "other"})

	_, _, err := installWithoutLinks(t, source.FetchResult{
		Dir: fetched, UncreatedSymlinks: map[string]string{"plugin.cfg": "other.cfg"},
	}, manifest.AddonSpec{})

	requireInstallError(t, err)
	require.ErrorContains(t, err, "collides")
}

func TestInstallRejectsLinksThatDifferOnlyInCase(t *testing.T) {
	_, _, err := installWithoutLinks(t, source.FetchResult{
		Dir: t.TempDir(), UncreatedSymlinks: map[string]string{"link": "a", "LINK": "b"},
	}, manifest.AddonSpec{})
	requireInstallError(t, err)
	require.ErrorContains(t, err, "collides")
}

func TestInstallFindsAPlaceholderSpelledDifferentlyOnDisk(t *testing.T) {
	fetched := t.TempDir()
	requireCaseInsensitive(t, fetched)
	writeTree(t, fetched, map[string]string{"Docs/readme": "text", "Docs/Link": "readme"})

	installed, _, err := installWithoutLinks(t, source.FetchResult{
		Dir: fetched, PlaceholderSymlinks: map[string]string{"docs/link": "readme"},
	}, manifest.AddonSpec{})

	require.NoError(t, err)
	requireContent(t, filepath.Join(installed, "Docs", "Link"), "text")
	requireEntries(t, installed, "Docs")
	requireEntries(t, filepath.Join(installed, "Docs"), "readme", "Link")
}

func TestInstallIgnoresLinksUnderExcludedFoldersHoweverTheyAreSpelled(t *testing.T) {
	for _, exclude := range []string{"Docs", "docs"} {
		t.Run("exclude "+exclude, func(t *testing.T) {
			fetched := t.TempDir()
			ignoresCase := testsupport.IgnoresCase(t, fetched)
			writeTree(t, fetched, map[string]string{"plugin.cfg": "x", "Docs/readme": "x"})
			require.NoError(t, os.MkdirAll(filepath.Join(fetched, "docs"), 0o755))

			installed, result, err := installWithoutLinks(t, source.FetchResult{
				Dir: fetched, UncreatedSymlinks: map[string]string{"docs/self": "."},
			}, manifest.AddonSpec{Exclude: []string{exclude}})

			// exclude matches the spelling on disk: one folder named Docs where case is
			// ignored, two folders elsewhere.
			if ignoresCase == (exclude == "Docs") {
				require.NoError(t, err)
				require.Empty(t, result.Warnings)
				if ignoresCase {
					requireEntries(t, installed, "plugin.cfg")
				} else {
					requireEntries(t, installed, "plugin.cfg", "Docs")
				}
				return
			}
			requireInstallError(t, err)
			require.ErrorContains(t, err, "contains the link itself")
		})
	}
}

func TestInstallComparesSourcePathsWithLinksAsTheFilesystemDoes(t *testing.T) {
	cases := []struct {
		name       string
		sourcePath string
		files      map[string]string
		link       string
	}{
		{"source_path", "Pack/dlg", map[string]string{"Pack/dlg/plugin.cfg": "x"}, "pack"},
		{"nested source_path", "Pack/Dlg", map[string]string{"Pack/Dlg/plugin.cfg": "x"}, "Pack/dlg"},
		{"auto-detected addons", "", map[string]string{"addons/dlg/plugin.cfg": "x"}, "Addons"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name+" beside a separate link", func(t *testing.T) {
			fetched := t.TempDir()
			requireCaseSensitive(t, fetched)
			writeTree(t, fetched, testCase.files)
			writeTree(t, fetched, map[string]string{testCase.link: "elsewhere"})

			installed, result, err := installWithoutLinks(t, source.FetchResult{
				Dir: fetched, PlaceholderSymlinks: map[string]string{testCase.link: "elsewhere"},
			}, manifest.AddonSpec{SourcePath: testCase.sourcePath})

			require.NoError(t, err)
			require.Empty(t, result.Warnings)
			requireEntries(t, installed, "plugin.cfg")
		})
	}

	for name, sourcePath := range map[string]string{"source_path": "ADDONS", "auto-detected addons": ""} {
		for _, onDisk := range []bool{true, false} {
			t.Run(name+" naming the link itself", func(t *testing.T) {
				fetched := source.FetchResult{Dir: t.TempDir()}
				ignoresCase := testsupport.IgnoresCase(t, fetched.Dir)
				links := map[string]string{"Addons": "plugin.cfg"}
				writeTree(t, fetched.Dir, map[string]string{"plugin.cfg": "x"})
				if onDisk {
					writeTree(t, fetched.Dir, links)
					fetched.PlaceholderSymlinks = links
				} else {
					fetched.UncreatedSymlinks = links
				}

				installed, _, err := installWithoutLinks(t, fetched, manifest.AddonSpec{SourcePath: sourcePath})

				switch {
				case ignoresCase:
					requireInstallError(t, err)
					require.ErrorContains(t, err, "unsupported symlink: Addons")
				case sourcePath != "":
					require.ErrorIs(t, err, os.ErrNotExist)
				default:
					require.NoError(t, err)
					requireContent(t, filepath.Join(installed, "Addons"), "x")
				}
			})
		}
	}
}
