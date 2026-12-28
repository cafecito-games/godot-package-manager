package manifest

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/stretchr/testify/require"
)

func TestValidateRejectsBadSource(t *testing.T) {
	m := &Manifest{Addons: map[string]AddonSpec{"x": {Name: "x", Source: "ftp"}}}
	err := m.Validate()
	require.Error(t, err)
	var me *output.ManifestError
	require.True(t, errors.As(err, &me))
}

func TestValidateRejectsMissingFields(t *testing.T) {
	cases := []struct {
		name  string
		addon AddonSpec
	}{
		{
			name:  "git missing version",
			addon: AddonSpec{Name: "x", Source: SourceGit, URL: "u"},
		},
		{
			name:  "git missing url",
			addon: AddonSpec{Name: "x", Source: SourceGit, Version: "v1"},
		},
		{
			name:  "github-release missing repo",
			addon: AddonSpec{Name: "x", Source: SourceGitHubRelease, Version: "1.0"},
		},
		{
			name:  "github-release missing version",
			addon: AddonSpec{Name: "x", Source: SourceGitHubRelease, Repo: "o/r"},
		},
		{
			name:  "archive missing url",
			addon: AddonSpec{Name: "x", Source: SourceArchive},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &Manifest{Addons: map[string]AddonSpec{"x": tc.addon}}
			require.Error(t, m.Validate())
		})
	}
}

func TestValidateAcceptsValidManifest(t *testing.T) {
	m := &Manifest{Addons: map[string]AddonSpec{
		"g": {Name: "g", Source: SourceGit, URL: "https://github.com/o/r.git", Version: "v1"},
		"r": {Name: "r", Source: SourceGitHubRelease, Repo: "o/r", Version: "1.0"},
		"a": {Name: "a", Source: SourceArchive, URL: "https://example.com/a.zip"},
	}}
	require.NoError(t, m.Validate())
}

func TestValidateRejectsDotDotAddonName(t *testing.T) {
	m := &Manifest{Addons: map[string]AddonSpec{
		"..": {Name: "..", Source: SourceGit, URL: "u", Version: "v1"},
	}}
	err := m.Validate()
	require.Error(t, err)
	var me *output.ManifestError
	require.True(t, errors.As(err, &me))
}

func TestValidateRejectsDotDotInstallAs(t *testing.T) {
	m := &Manifest{Addons: map[string]AddonSpec{
		"dialogue_manager": {
			Name:      "dialogue_manager",
			Source:    SourceGit,
			URL:       "u",
			Version:   "v1",
			InstallAs: "..",
		},
	}}
	err := m.Validate()
	require.Error(t, err)
	var me *output.ManifestError
	require.True(t, errors.As(err, &me))
}

func TestValidateRejectsInstallAsWithSeparator(t *testing.T) {
	m := &Manifest{Addons: map[string]AddonSpec{
		"dialogue_manager": {
			Name:      "dialogue_manager",
			Source:    SourceGit,
			URL:       "u",
			Version:   "v1",
			InstallAs: "foo/bar",
		},
	}}
	err := m.Validate()
	require.Error(t, err)
	var me *output.ManifestError
	require.True(t, errors.As(err, &me))
}

func TestValidateRejectsEscapingSourcePath(t *testing.T) {
	m := &Manifest{Addons: map[string]AddonSpec{
		"dialogue_manager": {
			Name:       "dialogue_manager",
			Source:     SourceGit,
			URL:        "u",
			Version:    "v1",
			SourcePath: "../escape",
		},
	}}
	err := m.Validate()
	require.Error(t, err)
	var me *output.ManifestError
	require.True(t, errors.As(err, &me))
}

func TestValidateRejectsEscapingExclude(t *testing.T) {
	path := filepath.Join(t.TempDir(), "addons.toml")
	require.NoError(t, os.WriteFile(path, []byte(`
[addons]
[addons.dialogue_manager]
source = "archive"
url = "https://example.com/dialogue.zip"
exclude = ["../outside"]
`), 0o644))

	m, err := Load(path)
	require.NoError(t, err)

	err = m.Validate()
	require.Error(t, err)
	var me *output.ManifestError
	require.True(t, errors.As(err, &me))
	require.Contains(t, err.Error(), "exclude")
}

func TestValidateAcceptsNormalAddon(t *testing.T) {
	m := &Manifest{Addons: map[string]AddonSpec{
		"dialogue_manager": {
			Name:       "dialogue_manager",
			Source:     SourceGit,
			URL:        "https://github.com/owner/dialogue.git",
			Version:    "v1",
			InstallAs:  "dialogue_manager",
			SourcePath: "addons/dialogue_manager",
		},
	}}
	require.NoError(t, m.Validate())
}

func TestValidateRejectsDangerousGitURLs(t *testing.T) {
	cases := []string{
		"ext::sh -c 'touch /tmp/pwned'",
		"-oProxyCommand=evil",
		"transport::address",
	}
	for _, badURL := range cases {
		t.Run(badURL, func(t *testing.T) {
			m := &Manifest{Addons: map[string]AddonSpec{
				"x": {Name: "x", Source: SourceGit, URL: badURL, Version: "v1"},
			}}
			require.Error(t, m.Validate())
		})
	}
}

func TestValidateAcceptsSafeGitURLs(t *testing.T) {
	cases := []string{
		"https://github.com/owner/repo.git",
		"ssh://git@github.com/owner/repo.git",
		"git://example.com/repo.git",
		"git@github.com:owner/repo.git",
		"file:///srv/repos/addon.git",
		"/local/path/repo",
	}
	for _, goodURL := range cases {
		t.Run(goodURL, func(t *testing.T) {
			m := &Manifest{Addons: map[string]AddonSpec{
				"x": {Name: "x", Source: SourceGit, URL: goodURL, Version: "v1"},
			}}
			require.NoError(t, m.Validate())
		})
	}
}

func TestValidateRejectsLeadingDashGitVersion(t *testing.T) {
	m := &Manifest{Addons: map[string]AddonSpec{
		"x": {Name: "x", Source: SourceGit, URL: "https://github.com/o/r.git", Version: "--upload-pack=evil"},
	}}
	require.Error(t, m.Validate())
}

func TestValidateRejectsNonHTTPArchiveURL(t *testing.T) {
	m := &Manifest{Addons: map[string]AddonSpec{
		"x": {Name: "x", Source: SourceArchive, URL: "file:///etc/passwd"},
	}}
	require.Error(t, m.Validate())
}

func TestValidateChecksumField(t *testing.T) {
	validDigest := "0000000000000000000000000000000000000000000000000000000000000000"

	t.Run("valid digest accepted", func(t *testing.T) {
		m := &Manifest{Addons: map[string]AddonSpec{
			"x": {Name: "x", Source: SourceArchive, URL: "https://example.com/a.zip", Checksum: validDigest},
		}}
		require.NoError(t, m.Validate())
	})
	t.Run("malformed digest rejected", func(t *testing.T) {
		m := &Manifest{Addons: map[string]AddonSpec{
			"x": {Name: "x", Source: SourceArchive, URL: "https://example.com/a.zip", Checksum: "abc123"},
		}}
		require.Error(t, m.Validate())
	})
	t.Run("checksum on git source rejected", func(t *testing.T) {
		m := &Manifest{Addons: map[string]AddonSpec{
			"x": {Name: "x", Source: SourceGit, URL: "https://github.com/o/r.git", Version: "v1", Checksum: validDigest},
		}}
		require.Error(t, m.Validate())
	})
}

func TestValidatePlatformsAndIndexFailClosed(t *testing.T) {
	cases := []struct {
		name          string
		manifest      *Manifest
		wantError     bool
		errorContains string
	}{
		{
			name: "valid declared platforms accepted",
			manifest: &Manifest{
				Project: ProjectConfig{Platforms: []string{"ios.arm64", "macos"}},
				Addons: map[string]AddonSpec{
					"x": {Name: "x", Source: SourceArchive, URL: "https://example.com/a.zip", Platforms: []string{"ios.arm64", "macos"}},
				},
			},
		},
		{
			name: "project platforms absent accepted",
			manifest: &Manifest{Addons: map[string]AddonSpec{
				"x": {Name: "x", Source: SourceArchive, URL: "https://example.com/a.zip"},
			}},
		},
		{
			name: "project platforms empty accepted",
			manifest: &Manifest{
				Project: ProjectConfig{Platforms: []string{}},
				Addons: map[string]AddonSpec{
					"x": {Name: "x", Source: SourceArchive, URL: "https://example.com/a.zip", Platforms: []string{}},
				},
			},
		},
		{
			name: "duplicate platforms accepted",
			manifest: &Manifest{Addons: map[string]AddonSpec{
				"x": {Name: "x", Source: SourceArchive, URL: "https://example.com/a.zip", Platforms: []string{"macos", "macos"}},
			}},
		},
		{
			name:          "unknown project platform rejected",
			manifest:      &Manifest{Project: ProjectConfig{Platforms: []string{"solaris"}}},
			wantError:     true,
			errorContains: "unknown platform",
		},
		{
			name:          "core in project platforms rejected",
			manifest:      &Manifest{Project: ProjectConfig{Platforms: []string{"core"}}},
			wantError:     true,
			errorContains: "implicit",
		},
		{
			name: "core in per-addon platforms rejected",
			manifest: &Manifest{Addons: map[string]AddonSpec{
				"x": {Name: "x", Source: SourceArchive, URL: "https://example.com/a.zip", Platforms: []string{"core"}},
			}},
			wantError:     true,
			errorContains: "implicit",
		},
		{
			name: "unknown per-addon platform rejected",
			manifest: &Manifest{Addons: map[string]AddonSpec{
				"x": {Name: "x", Source: SourceArchive, URL: "https://example.com/a.zip", Platforms: []string{"macos.sparc"}},
			}},
			wantError:     true,
			errorContains: "architecture",
		},
		{
			name: "index on archive accepted",
			manifest: &Manifest{Addons: map[string]AddonSpec{
				"x": {Name: "x", Source: SourceArchive, URL: "https://example.com/a.zip", Index: "https://example.com/gpm-index.toml"},
			}},
		},
		{
			name: "index on git rejected",
			manifest: &Manifest{Addons: map[string]AddonSpec{
				"x": {Name: "x", Source: SourceGit, URL: "https://example.com/r.git", Version: "v1", Index: "https://example.com/gpm-index.toml"},
			}},
			wantError:     true,
			errorContains: "index",
		},
		{
			name: "index on github-release rejected",
			manifest: &Manifest{Addons: map[string]AddonSpec{
				"x": {Name: "x", Source: SourceGitHubRelease, Repo: "o/r", Version: "1.0", Index: "https://example.com/gpm-index.toml"},
			}},
			wantError:     true,
			errorContains: "index",
		},
		{
			name: "relative index URL rejected",
			manifest: &Manifest{Addons: map[string]AddonSpec{
				"x": {Name: "x", Source: SourceArchive, URL: "https://example.com/a.zip", Index: "gpm-index.toml"},
			}},
			wantError:     true,
			errorContains: "scheme",
		},
		{
			name: "non-http index URL rejected",
			manifest: &Manifest{Addons: map[string]AddonSpec{
				"x": {Name: "x", Source: SourceArchive, URL: "https://example.com/a.zip", Index: "file:///etc/passwd"},
			}},
			wantError:     true,
			errorContains: "scheme",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.manifest.Validate()
			if !testCase.wantError {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			var manifestError *output.ManifestError
			require.True(t, errors.As(err, &manifestError))
			require.Equal(t, output.ExitCode(3), output.CodeFor(err))
			require.Contains(t, err.Error(), testCase.errorContains)
		})
	}
}

func TestValidateAddonName(t *testing.T) {
	accepted := []string{
		"dialogue_manager", "Foo", "foo.bar", ".hidden", "with space", "diálogo", "console",
		"com", "com0", "com10", "lpt", "null", "auxiliary", "x.con",
		"gpm-backup", "dlg.gpm-backup.old", "gpm-staging-1", "dlg.gpm-staging-1",
	}
	for _, name := range accepted {
		t.Run("accepts "+name, func(t *testing.T) {
			require.NoError(t, ValidateAddonName(name))
		})
	}

	rejected := []struct {
		name          string
		errorContains string
	}{
		{"", "empty"},
		{".", "directory name"},
		{"..", "directory name"},
		{"/absolute", "path separators"},
		{"a/b", "path separators"},
		{`a\b`, "path separators"},
		{`C:\addon`, "path separators"},
		{"C:addon", "':'"},
		{"a<b", "'<'"},
		{"a>b", "'>'"},
		{`a"b`, `'"'`},
		{"a|b", "'|'"},
		{"a?b", "'?'"},
		{"a*b", "'*'"},
		{"a\x00b", "control character"},
		{"a\nb", "control character"},
		{"a\x7fb", "control character"},
		{"trailing.", "end with"},
		{"trailing ", "end with"},
		{"CON", "reserved"},
		{"prn", "reserved"},
		{"Aux", "reserved"},
		{"nul.txt", "reserved"},
		{"NUL.tar.gz", "reserved"},
		{"con .txt", "reserved"},
		{"COM1", "reserved"},
		{"com9.cfg", "reserved"},
		{"LPT1", "reserved"},
		{"lpt9", "reserved"},
		{"COM¹", "reserved"},
		{"conin$", "reserved"},
		{"CONOUT$", "reserved"},
		{"dlg.gpm-backup", "reserved by gpm"},
		{"dlg.GPM-Backup", "reserved by gpm"},
		{"dlg.gpm-bac\u212aup", "reserved by gpm"}, // the Kelvin sign folds to k
		{".gpm-backup", "reserved by gpm"},
		{".gpm-staging-123", "reserved by gpm"},
		{".GPM-Staging-", "reserved by gpm"},
	}
	for _, testCase := range rejected {
		t.Run("rejects "+strconv.Quote(testCase.name), func(t *testing.T) {
			err := ValidateAddonName(testCase.name)
			require.Error(t, err)
			require.Contains(t, err.Error(), testCase.errorContains)
			if testCase.name != "" {
				require.Contains(t, err.Error(), strconv.Quote(testCase.name))
			}
		})
	}
}

func TestValidateWindowsFileName(t *testing.T) {
	for _, name := range []string{"plugin.gd", ".gdignore", "with space.txt", "diálogo.gd", "console.gd", "com10"} {
		t.Run("accepts "+name, func(t *testing.T) {
			require.NoError(t, ValidateWindowsFileName(name))
		})
	}
	rejected := []struct{ name, want string }{
		{"aux.gd", "is reserved by Windows for a device"},
		{"what?.png", "must not contain '?', which Windows does not allow in a file name"},
		{"a\nb", "must not contain a control character"},
		{`a\b`, "must not contain a backslash, which Windows reads as a path separator"},
		{"notes.", "must not end with a dot or a space, which Windows removes"},
		{"notes ", "must not end with a dot or a space, which Windows removes"},
	}
	for _, testCase := range rejected {
		t.Run("rejects "+strconv.Quote(testCase.name), func(t *testing.T) {
			require.EqualError(t, ValidateWindowsFileName(testCase.name), testCase.want)
		})
	}
}

func TestValidateAppliesNameRulesToInstallAs(t *testing.T) {
	m := &Manifest{Addons: map[string]AddonSpec{
		"x": {Name: "x", Source: SourceGit, URL: "u", Version: "v1", InstallAs: "nul"},
	}}
	err := m.Validate()
	require.Equal(t, output.ExitManifest, output.CodeFor(err))
	require.ErrorContains(t, err, "install_as")
	require.ErrorContains(t, err, `"nul"`)
}

func TestValidateSourcePath(t *testing.T) {
	for _, sourcePath := range []string{".", "addons/x", "./addons/x/", "addons/../x", "..x"} {
		t.Run("accepts "+sourcePath, func(t *testing.T) {
			require.NoError(t, validateSourcePath(sourcePath))
		})
	}
	rejected := []struct {
		sourcePath    string
		errorContains string
	}{
		{"..", "escape"},
		{"addons/../../x", "escape"},
		{"/addons/x", "absolute"},
		{"C:/addons", "drive"},
		{"c:addons", "drive"},
		{`addons\x`, "separators"},
		{`\addons`, "separators"},
		{`..\x`, "separators"},
	}
	for _, testCase := range rejected {
		t.Run("rejects "+testCase.sourcePath, func(t *testing.T) {
			err := validateSourcePath(testCase.sourcePath)
			require.ErrorContains(t, err, testCase.errorContains)
			require.ErrorContains(t, err, strconv.Quote(testCase.sourcePath))
		})
	}
}

func TestValidateRejectsCollidingInstallNames(t *testing.T) {
	archive := func(installAs string) AddonSpec {
		return AddonSpec{Source: SourceArchive, URL: "https://example.com/a.zip", InstallAs: installAs}
	}
	cases := []struct {
		name   string
		addons map[string]AddonSpec
		want   []string
	}{
		{"different names", map[string]AddonSpec{"a": archive(""), "b": archive("")}, nil},
		{"install_as avoids a collision", map[string]AddonSpec{"Foo": archive(""), "foo": archive("bar")}, nil},
		{"names differ by case", map[string]AddonSpec{"foo": archive(""), "Foo": archive("")}, []string{`"Foo"`, `"foo"`}},
		{"install_as equals a name", map[string]AddonSpec{"a": archive("b"), "b": archive("")}, []string{`"a"`, `"b"`}},
		{"identical install_as", map[string]AddonSpec{"a": archive("x"), "b": archive("x")}, []string{`"a"`, `"b"`}},
		{"non-ASCII case", map[string]AddonSpec{"a": archive("ÉΣ"), "b": archive("éς")}, []string{`"a"`, `"b"`}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := (&Manifest{Addons: testCase.addons}).Validate()
			if testCase.want == nil {
				require.NoError(t, err)
				return
			}
			require.Equal(t, output.ExitManifest, output.CodeFor(err))
			for _, want := range testCase.want {
				require.ErrorContains(t, err, want)
			}
		})
	}
}

func TestValidateReportsTheSameProblemEveryTime(t *testing.T) {
	addon := AddonSpec{Source: SourceArchive, URL: "https://example.com/a.zip"}
	broken := AddonSpec{Source: "ftp"}
	colliding := &Manifest{Addons: map[string]AddonSpec{
		"b": addon, "B": addon, "a": addon, "A": addon, "c": addon, "C": addon,
	}}
	invalid := &Manifest{Addons: map[string]AddonSpec{"d": broken, "a": broken, "c": broken, "b": broken}}
	// Map iteration order is random, so one run could pass by luck.
	for range 50 {
		require.ErrorContains(t, colliding.Validate(), `"A" and "a"`)
		require.ErrorContains(t, invalid.Validate(), `addon "a"`)
	}
}
