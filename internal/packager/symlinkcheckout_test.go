package packager

import (
	"fmt"
	"os"
	slashpath "path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/godot-package-manager/internal/gitcommand"
	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
)

// runGit runs git in directory with input on its standard input, and returns
// what it printed.
func runGit(t *testing.T, directory, input string, arguments ...string) string {
	t.Helper()
	command := gitcommand.Command(t.Context(), directory, arguments...)
	command.Stdin = strings.NewReader(input)
	printed, err := command.CombinedOutput()
	require.NoError(t, err, "git %v: %s", arguments, printed)
	return strings.TrimSpace(string(printed))
}

// initializeRepository makes root a git repository that checks symlinks out as
// plain files, which is how git sets one up on Windows without the privilege.
// It also converts line endings, as Git for Windows does by default.
func initializeRepository(t *testing.T, root, objectFormat string) {
	t.Helper()
	runGit(t, root, "", "init", "-q", "--object-format="+objectFormat)
	runGit(t, root, "", "config", "core.symlinks", "false")
	runGit(t, root, "", "config", "core.autocrlf", "true")
}

// recordInIndex records content in the repository's index at a path relative to
// the addon subtree, without touching the working tree.
func recordInIndex(t *testing.T, root, mode string, stage int, path, content string) {
	t.Helper()
	objectID := runGit(t, root, content, "hash-object", "-w", "--no-filters", "--stdin")
	runGit(t, root, fmt.Sprintf("%s %s %d\t%s\n", mode, objectID, stage, slashpath.Join("addons/addon", path)),
		"update-index", "--index-info")
}

const noExecutables = "executable = []"

func TestPackageRejectsASymlinkCheckedOutAsAPlainFile(t *testing.T) {
	for _, objectFormat := range []string{"sha1", "sha256"} {
		t.Run(objectFormat, func(t *testing.T) {
			packageAsOnWindows(t, true)
			root := writeRepository(t, noExecutables, map[string]string{"bin/library": "library"})
			initializeRepository(t, root, objectFormat)
			recordInIndex(t, root, gitcommand.SymlinkMode, 0, "bin/current", "library")
			recordInIndex(t, root, gitcommand.SymlinkMode, 0, "bin/ä link", "line\nending")
			runGit(t, root, "", "checkout-index", "--all")

			_, err := Package(Options{Directory: root})
			require.Equal(t, output.ExitManifest, output.CodeFor(err))
			require.ErrorContains(t, err, `"bin/current"`)
			require.ErrorContains(t, err, `"bin/ä link"`)
			require.ErrorContains(t, err, "Developer Mode")
			require.ErrorContains(t, err, "git config core.symlinks true")
			require.ErrorContains(t, err, "git checkout")
			require.NoDirExists(t, filepath.Join(root, "dist"))
		})
	}
}

func TestPackageFindsPlaceholdersRecordedInADifferentCase(t *testing.T) {
	for _, recorded := range []string{"bin/Current", "Bin/current", "../Addon/bin/current", "../../Addons/ADDON/Bin/CURRENT"} {
		t.Run(recorded, func(t *testing.T) {
			packageAsOnWindows(t, true)
			root := writeRepository(t, noExecutables, map[string]string{
				"bin/current": "library",
				"bin/library": "library",
			})
			initializeRepository(t, root, "sha1")
			recordInIndex(t, root, gitcommand.SymlinkMode, 0, recorded, "library")

			_, err := Package(Options{Directory: root})
			if !testsupport.IgnoresFileNameCase(t, root) {
				require.NoError(t, err, "a file whose name differs by case is another file")
				return
			}
			require.Equal(t, output.ExitManifest, output.CodeFor(err))
			// Git finds only the recorded spelling when asked to restore the file.
			require.ErrorContains(t, err, fmt.Sprintf(`"bin/current" (recorded as %q)`, recorded))
		})
	}
}

func TestPackageIgnoresAnotherFileWhoseNameDiffersByCase(t *testing.T) {
	packageAsOnWindows(t, true)
	// The two files are in different slices, because core may not hold both.
	root := writeRepository(t, noExecutables+"\n[package.slices]\n\"linux.x86_64\" = [\"current\"]",
		map[string]string{"current": "library"})
	if testsupport.IgnoresFileNameCase(t, root) {
		t.Skip("this filesystem cannot hold two names that differ by case")
	}
	require.NoError(t, os.MkdirAll(filepath.Join(root, "addons", "Addon"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "addons", "Addon", "current"), []byte("library"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "addons", "addon", "Current"), []byte("content"), 0o644))
	initializeRepository(t, root, "sha1")
	recordInIndex(t, root, gitcommand.SymlinkMode, 0, "Current", "library")
	recordInIndex(t, root, gitcommand.SymlinkMode, 0, "../Addon/current", "library")

	_, err := Package(Options{Directory: root})
	require.NoError(t, err)
}

func TestPackageChecksSymlinksWhenTheUserSetsLiteralPathspecs(t *testing.T) {
	packageAsOnWindows(t, true)
	root := writeRepository(t, noExecutables, map[string]string{"current": "library"})
	initializeRepository(t, root, "sha1")
	recordInIndex(t, root, gitcommand.SymlinkMode, 0, "current", "library")
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")

	_, err := Package(Options{Directory: root})
	require.Equal(t, output.ExitManifest, output.CodeFor(err))
	require.ErrorContains(t, err, `"current"`)
}

func TestPackageDoesNotCheckSymlinksOnOtherHosts(t *testing.T) {
	packageAsOnWindows(t, false)
	root := writeRepository(t, noExecutables, map[string]string{"current": "library"})
	initializeRepository(t, root, "sha1")
	recordInIndex(t, root, gitcommand.SymlinkMode, 0, "current", "library")

	result, err := Package(Options{Directory: root})
	require.NoError(t, err)
	require.Empty(t, result.Warnings)
}

func TestPackageAcceptsRecordedSymlinksThatAreNotPlaceholders(t *testing.T) {
	cases := []struct {
		name string
		// prepare changes a repository whose index records "current" as a symlink
		// to "library", and whose working tree does not contain it.
		prepare func(t *testing.T, root, current string)
	}{
		{"deleted", func(*testing.T, string, string) {}},
		{"replaced with real content", func(t *testing.T, _, current string) {
			require.NoError(t, os.WriteFile(current, []byte("content"), 0o644))
		}},
		{"replaced with empty content", func(t *testing.T, _, current string) {
			require.NoError(t, os.WriteFile(current, nil, 0o644))
		}},
		{"replaced with a folder", func(t *testing.T, _, current string) {
			require.NoError(t, os.Mkdir(current, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(current, "file"), []byte("library"), 0o644))
		}},
		{"replaced and staged with empty content", func(t *testing.T, root, current string) {
			require.NoError(t, os.WriteFile(current, nil, 0o644))
			runGit(t, root, "", "add", "addons/addon/current")
		}},
		{"replaced and staged with binary content", func(t *testing.T, root, current string) {
			require.NoError(t, os.WriteFile(current, []byte("real\x00binary"), 0o644))
			runGit(t, root, "", "add", "addons/addon/current")
			require.True(t, strings.HasPrefix(
				runGit(t, root, "", "ls-files", "-s", "addons/addon/current"), gitcommand.SymlinkMode,
			), "git keeps the symlink mode")
		}},
		{"replaced and staged with content too long for a link", func(t *testing.T, root, current string) {
			require.NoError(t, os.WriteFile(current, []byte(strings.Repeat("a", 5000)), 0o644))
			runGit(t, root, "", "add", "addons/addon/current")
		}},
		{"a real symlink", func(t *testing.T, _, current string) {
			testsupport.Symlink(t, "library", current)
		}},
		{"recorded as a regular file", func(t *testing.T, root, current string) {
			require.NoError(t, os.WriteFile(current, []byte("library"), 0o644))
			recordInIndex(t, root, "100644", 0, "current", "library")
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			packageAsOnWindows(t, true)
			root := writeRepository(t, noExecutables, map[string]string{"library": "library"})
			initializeRepository(t, root, "sha1")
			recordInIndex(t, root, gitcommand.SymlinkMode, 0, "current", "library")
			testCase.prepare(t, root, filepath.Join(root, "addons", "addon", "current"))

			result, err := Package(Options{Directory: root})
			require.NoError(t, err)
			require.Empty(t, result.Warnings)
		})
	}
}

func TestPackageChecksEveryStageOfAnUnresolvedMerge(t *testing.T) {
	cases := []struct {
		name     string
		content  string
		rejected bool
	}{
		{"one side's target", "theirs", true},
		{"the target both sides changed", "base", true},
		{"resolved with real content", "content", false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			packageAsOnWindows(t, true)
			root := writeRepository(t, noExecutables, map[string]string{"current": testCase.content})
			initializeRepository(t, root, "sha1")
			for stage, target := range []string{"base", "theirs", "theirs"} {
				recordInIndex(t, root, gitcommand.SymlinkMode, stage+1, "current", target)
			}

			_, err := Package(Options{Directory: root})
			if !testCase.rejected {
				require.NoError(t, err)
				return
			}
			require.Equal(t, output.ExitManifest, output.CodeFor(err))
			require.Equal(t, 1, strings.Count(err.Error(), `"current"`), err.Error())
		})
	}
}

func TestPackageWarnsWhenSymlinksCannotBeChecked(t *testing.T) {
	t.Run("not a repository", func(t *testing.T) {
		// Git translates its messages.
		t.Setenv("LC_ALL", "C")
		packageAsOnWindows(t, true)
		root := writeRepository(t, noExecutables, map[string]string{"plugin.gd": "extends Node\n"})

		result, err := Package(Options{Directory: root})
		require.NoError(t, err)
		require.Len(t, result.Warnings, 1)
		require.Contains(t, result.Warnings[0], "symbolic links")
		require.Contains(t, result.Warnings[0], "not a git repository")
	})
	t.Run("git is missing", func(t *testing.T) {
		packageAsOnWindows(t, true)
		root := writeRepository(t, noExecutables, map[string]string{"plugin.gd": "extends Node\n"})
		initializeRepository(t, root, "sha1")
		t.Setenv("PATH", t.TempDir())

		result, err := Package(Options{Directory: root})
		require.NoError(t, err)
		require.Len(t, result.Warnings, 1)
		require.Contains(t, result.Warnings[0], "symbolic links")
		require.Contains(t, result.Warnings[0], "git was not found")
	})
}
