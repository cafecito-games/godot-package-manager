package packager

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
)

func TestPortablePathWarnings(t *testing.T) {
	cases := []struct {
		name  string
		paths []string
		want  []string
	}{
		{"ordinary paths", []string{"addon.gdextension", "bin/addon.so", "docs/bin/addon.so", ".gdignore"}, nil},
		{
			"a reserved file name", []string{"scripts/aux.gd"},
			[]string{`Windows cannot extract "scripts/aux.gd": the name "aux.gd" is reserved by Windows for a device`},
		},
		{
			"a forbidden character", []string{"what?.png"},
			[]string{`Windows cannot extract "what?.png": the name "what?.png" must not contain '?', which Windows does not allow in a file name`},
		},
		{
			"a folder is reported once", []string{"docs./a.md", "docs./nested/b.md", "docs./nested/con"},
			[]string{
				`Windows cannot extract "docs.": the name "docs." must not end with a dot or a space, which Windows removes`,
				`Windows cannot extract "docs./nested/con": the name "con" is reserved by Windows for a device`,
			},
		},
		{
			"paths differing by case", []string{"Icons/Star.svg", "README.md", "icons/STAR.svg", "icons/star.svg"},
			[]string{`"Icons/Star.svg", "icons/STAR.svg" and "icons/star.svg" differ only in letter case, so gpm refuses, on every host, to install slices that together contain more than one of them`},
		},
		{
			"case beyond ASCII", []string{"É.gd", "é.gd"},
			[]string{`"É.gd" and "é.gd" differ only in letter case, so gpm refuses, on every host, to install slices that together contain more than one of them`},
		},
		{"letters that gpm does not fold together", []string{"s.gd", "ſ.gd"}, nil},
		{"folders differing by case hold different files", []string{"Icons/a.svg", "icons/b.svg"}, nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			require.Equal(t, testCase.want, portablePathWarnings(testCase.paths))
		})
	}
}

func TestRequireDistinctCorePaths(t *testing.T) {
	require.NoError(t, requireDistinctCorePaths([]string{"Icons/a.svg", "icons/b.svg", "plugin.gd"}))

	err := requireDistinctCorePaths([]string{"Icon.svg", "Plugin.gd", "icon.svg", "plugin.gd"})
	require.Equal(t, output.ExitManifest, output.CodeFor(err))
	require.ErrorContains(t, err, `"Icon.svg" and "icon.svg"`)
	require.ErrorContains(t, err, `"Plugin.gd" and "plugin.gd"`)
}

func TestPackageRefusesCorePathsThatDifferOnlyByCase(t *testing.T) {
	if testsupport.IgnoresFileNameCase(t, t.TempDir()) {
		t.Skip("this filesystem cannot hold two names that differ by case")
	}
	root := writeRepository(t, "", map[string]string{"Icon.svg": "first", "icon.svg": "second"})

	_, err := Package(Options{Directory: root})
	require.Equal(t, output.ExitManifest, output.CodeFor(err))
	require.NoDirExists(t, filepath.Join(root, "dist"))
}

func TestPackageWarnsAboutPathsWindowsCannotExtract(t *testing.T) {
	testsupport.RequireNonWindowsFileNames(t)
	root := writeRepository(t, "", map[string]string{"aux.gd": "extends Node\n", "plugin.gd": "extends Node\n"})

	result, err := Package(Options{Directory: root})
	require.NoError(t, err)
	require.Equal(t, []string{
		`Windows cannot extract "aux.gd": the name "aux.gd" is reserved by Windows for a device`,
	}, result.Warnings)
}
