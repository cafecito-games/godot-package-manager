package symlink

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
)

var generousBudget = Budget{Entries: 1000, Bytes: 1 << 20}

// newTreeOnDisk stages files and links in a tree and writes the files.
func newTreeOnDisk(t *testing.T, files map[string]string, links ...Entry) (*Tree, string) {
	t.Helper()
	tree, root := NewTree(), t.TempDir()
	for name, content := range files {
		destination := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(destination), 0o755))
		require.NoError(t, os.WriteFile(destination, []byte(content), 0o644))
		require.NoError(t, tree.AddFile(name))
	}
	for _, link := range links {
		require.NoError(t, tree.AddSymlink(link.Path, link.Target))
	}
	return tree, root
}

// readTree returns every file's content by path, failing on anything that is
// neither a regular file nor a directory.
func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		require.True(t, entry.Type().IsRegular(), path)
		content, err := os.ReadFile(path)
		require.NoError(t, err)
		relative, err := filepath.Rel(root, path)
		require.NoError(t, err)
		files[filepath.ToSlash(relative)] = string(content)
		return nil
	}))
	return files
}

func refuseLinks(t *testing.T) {
	t.Helper()
	testsupport.Replace(t, &CreateLink, testsupport.RefuseSymlink)
}

func linkPaths(links []Entry) []string {
	var paths []string
	for _, link := range links {
		paths = append(paths, link.Path)
	}
	return paths
}

func TestMaterializeCopies(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string
		links   []Entry
		want    map[string]string // files besides the original ones
		skipped []string
	}{
		{
			name:  "framework layout",
			files: map[string]string{"F.framework/Versions/A/F": "binary", "F.framework/Versions/A/Headers/F.h": "header"},
			links: []Entry{
				{"F.framework/F", "Versions/Current/F"},
				{"F.framework/Headers", "Versions/Current/Headers"},
				{"F.framework/Versions/Current", "A"},
			},
			want: map[string]string{
				"F.framework/F":                            "binary",
				"F.framework/Headers/F.h":                  "header",
				"F.framework/Versions/Current/F":           "binary",
				"F.framework/Versions/Current/Headers/F.h": "header",
			},
		},
		{
			name:  "a link beneath a linked directory",
			files: map[string]string{"z/file": "content"},
			links: []Entry{{"a", "z"}, {"z/inner", "file"}},
			want:  map[string]string{"a/file": "content", "a/inner": "content", "z/inner": "content"},
		},
		{
			name:  "a link beneath the directory another link on its way leads to",
			files: map[string]string{"A/file": "content"},
			links: []Entry{{"Current", "A"}, {"A/alias", "../Current/file"}},
			want:  map[string]string{"A/alias": "content", "Current/file": "content", "Current/alias": "content"},
		},
		{
			name:  "a parent component after a link leads to the target's parent",
			files: map[string]string{"far/away/deep/file": "deep", "far/away/wanted": "right", "near/wanted": "wrong"},
			links: []Entry{{"near/jump", "../far/away/deep"}, {"near/link", "jump/../wanted"}},
			want:  map[string]string{"near/jump/file": "deep", "near/link": "right"},
		},
		{
			name:    "missing targets",
			files:   map[string]string{"dir/file": "content"},
			links:   []Entry{{"alias", "dir"}, {"dir/broken", "missing"}, {"chained", "dir/broken"}, {"beneath", "dir/file/x"}, {"odd", "a?b:c"}},
			want:    map[string]string{"alias/file": "content"},
			skipped: []string{"beneath", "chained", "dir/broken", "odd"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			refuseLinks(t)
			tree, root := newTreeOnDisk(t, testCase.files, testCase.links...)

			fallback, err := tree.Materialize(root, generousBudget)

			require.NoError(t, err)
			for name, content := range testCase.files {
				testCase.want[name] = content
			}
			require.Equal(t, testCase.want, readTree(t, root))
			require.Equal(t, testCase.skipped, linkPaths(fallback.Skipped))
			require.Len(t, fallback.Copied, len(testCase.links)-len(testCase.skipped))
		})
	}
}

func TestMaterializeCopiesTheTargetOfTheSameCase(t *testing.T) {
	if testsupport.IgnoresCase(t, t.TempDir()) {
		t.Skip("this volume ignores case")
	}
	refuseLinks(t)
	tree, root := newTreeOnDisk(t, map[string]string{"File": "upper", "file": "lower"},
		Entry{"a", "File"}, Entry{"b", "file"}, Entry{"c", "FILE"})

	fallback, err := tree.Materialize(root, generousBudget)

	require.NoError(t, err)
	require.Equal(t, map[string]string{"File": "upper", "file": "lower", "a": "upper", "b": "lower"}, readTree(t, root))
	require.Equal(t, []string{"c"}, linkPaths(fallback.Skipped))
}

func TestMaterializeCopyKeepsTheExecutableBit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no executable bit")
	}
	refuseLinks(t)
	tree, root := newTreeOnDisk(t, map[string]string{"tool": "x", "text": "x"}, Entry{"tool-link", "tool"}, Entry{"text-link", "text"})
	require.NoError(t, os.Chmod(filepath.Join(root, "tool"), 0o755))

	_, err := tree.Materialize(root, generousBudget)

	require.NoError(t, err)
	for name, want := range map[string]os.FileMode{"tool-link": 0o755, "text-link": 0o644} {
		info, err := os.Lstat(filepath.Join(root, name))
		require.NoError(t, err)
		require.Equal(t, want, info.Mode())
	}
}

func TestMaterializeCopiesEverythingWhenRefusedPartway(t *testing.T) {
	testsupport.RequireSymlinks(t)
	created := 0
	testsupport.Replace(t, &CreateLink, func(root *os.Root, target, link string) error {
		if created == 2 {
			return testsupport.RefuseSymlink(root, target, link)
		}
		created++
		return root.Symlink(target, link)
	})
	tree, root := newTreeOnDisk(t, map[string]string{"A/file": "content"},
		Entry{"Current", "A"}, Entry{"first", "Current"}, Entry{"second", "Current/file"}, Entry{"third", "second"})

	fallback, err := tree.Materialize(root, generousBudget)

	require.NoError(t, err)
	require.Equal(t, 2, created)
	require.Equal(t, []string{"Current", "first", "second", "third"}, linkPaths(fallback.Copied))
	require.Equal(t, map[string]string{
		"A/file": "content", "Current/file": "content", "first/file": "content", "second": "content", "third": "content",
	}, readTree(t, root))
}

func TestCreateLeavesNoLinksWhenRefused(t *testing.T) {
	refuseLinks(t)
	tree, root := newTreeOnDisk(t, map[string]string{"file": "x"}, Entry{"only/links/here", "../../file"})

	require.ErrorIs(t, tree.Create(root), ErrNotAllowed)

	require.Equal(t, map[string]string{"file": "x"}, readTree(t, root))
	require.DirExists(t, filepath.Join(root, "only", "links"))
}

func TestMaterializeRejectsLinksWithoutAFiniteCopy(t *testing.T) {
	cases := map[string][]Entry{
		"link to its own directory":   {{"dir/self", "."}},
		"link to the root":            {{"dir/self", ".."}},
		"link to a farther ancestor":  {{"dir/nested/self", "../../dir"}},
		"link through another link":   {{"alias", "dir"}, {"dir/self", "../alias"}},
		"two directories":             {{"dir/other", "../peer"}, {"peer/back", "../dir"}},
		"three directories, one deep": {{"dir/b", "../b"}, {"b/x/c", "../../c"}, {"c/back", "../dir"}},
	}
	for name, links := range cases {
		t.Run(name, func(t *testing.T) {
			refuseLinks(t)
			tree, root := newTreeOnDisk(t, map[string]string{"dir/file": "x"}, links...)

			_, err := tree.Materialize(root, generousBudget)

			var linkError *Error
			require.ErrorAs(t, err, &linkError)
			require.ErrorContains(t, err, "contain")
			require.Equal(t, map[string]string{"dir/file": "x"}, readTree(t, root))
		})
	}
}

func TestMaterializeDoesNotCopyAfterOtherErrors(t *testing.T) {
	failure := &os.LinkError{Op: "symlinkat", Err: fs.ErrPermission}
	testsupport.Replace(t, &CreateLink, func(*os.Root, string, string) error { return failure })
	tree, root := newTreeOnDisk(t, map[string]string{"file": "x"}, Entry{"link", "file"})

	_, err := tree.Materialize(root, generousBudget)

	require.ErrorIs(t, err, failure)
	require.Equal(t, map[string]string{"file": "x"}, readTree(t, root))
}

func TestMaterializeEnforcesTheBudget(t *testing.T) {
	files := map[string]string{"dir/one": "12345", "dir/two": "12345"}
	cases := []struct {
		name   string
		budget Budget
		want   error
	}{
		{"exactly enough", Budget{Entries: 3, Bytes: 10}, nil},
		{"one entry short", Budget{Entries: 2, Bytes: 10}, ErrTooManyEntries},
		{"one byte short", Budget{Entries: 3, Bytes: 9}, ErrTooManyBytes},
		{"nothing left", Budget{}, ErrTooManyEntries},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			refuseLinks(t)
			tree, root := newTreeOnDisk(t, files, Entry{"link", "dir"})
			_, err := tree.Materialize(root, testCase.budget)
			if testCase.want == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, testCase.want)
		})
	}
}

// Each level holds two links to the level below, so level n holds 2^n copies.
func TestMaterializeStopsExponentialExpansion(t *testing.T) {
	for name, content := range map[string]string{"by entries": "", "by bytes": "0123456789"} {
		t.Run(name, func(t *testing.T) {
			refuseLinks(t)
			var links []Entry
			for level := 1; level <= 60; level++ {
				for _, side := range []string{"left", "right"} {
					links = append(links, Entry{fmt.Sprintf("level%d/%s", level, side), fmt.Sprintf("../level%d", level-1)})
				}
			}
			tree, root := newTreeOnDisk(t, map[string]string{"level0/file": content}, links...)
			budget, want := Budget{Entries: 200, Bytes: 1 << 20}, ErrTooManyEntries
			if content != "" {
				budget, want = Budget{Entries: 1 << 20, Bytes: 1000}, ErrTooManyBytes
			}

			_, err := tree.Materialize(root, budget)

			require.ErrorIs(t, err, want)
			var written int
			for _, copied := range readTree(t, root) {
				written += len(copied)
			}
			require.LessOrEqual(t, written, 1000+len(content))
		})
	}
}

func TestMaterializeCopiesWithinTheRoot(t *testing.T) {
	testsupport.RequireSymlinks(t)
	refuseLinks(t)
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o644))
	tree, root := newTreeOnDisk(t, nil, Entry{"link", "dir/secret"})
	// The tree believes dir is a directory of the addon; the disk disagrees.
	require.NoError(t, tree.AddFile("dir/secret"))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "dir")))

	_, err := tree.Materialize(root, generousBudget)

	require.Error(t, err)
	require.NoFileExists(t, filepath.Join(root, "link"))
}

func TestFallbackWarnings(t *testing.T) {
	require.Empty(t, Fallback{}.Warnings())
	require.Equal(t, []string{
		`installed copies of 1 symbolic link, because this machine does not allow creating them: "a"`,
		`skipped 1 symbolic link with a target that is not in the installed addon: "b"`,
	}, Fallback{Copied: []Entry{{"a", "x"}}, Skipped: []Entry{{"b", "y"}}}.Warnings())
	require.Equal(t, []string{
		`installed copies of 5 symbolic links, because this machine does not allow creating them: "a", "b", "c", and 2 more`,
	}, Fallback{Copied: []Entry{{Path: "a"}, {Path: "b"}, {Path: "c"}, {Path: "d"}, {Path: "e"}}}.Warnings())
}

func TestMissingPrivilegeIsRecognizedWhenWrapped(t *testing.T) {
	require.True(t, isMissingPrivilege(testsupport.RefuseSymlink(nil, "target", "link")))
	require.False(t, isMissingPrivilege(errors.New("disk full")))
}
