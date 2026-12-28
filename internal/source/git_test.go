package source

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cafecito-games/godot-package-manager/internal/manifest"
	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/stretchr/testify/require"
)

func gitTestEnv() []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, value := range os.Environ() {
		if strings.HasPrefix(value, "GIT_") {
			continue
		}
		env = append(env, value)
	}
	return append(env,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
}

func makeLocalRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = gitTestEnv()
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	run("init", "-q")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "plugin.cfg"), []byte("[plugin]"), 0o644))
	run("add", ".")
	run("commit", "-q", "-m", "init")
	run("tag", "v1.0")
	return dir
}

func TestGitFetchChecksOutTag(t *testing.T) {
	repo := makeLocalRepo(t)
	f := &GitFetcher{}
	res, err := f.Fetch(context.Background(), manifest.AddonSpec{
		Source: manifest.SourceGit, URL: repo, Version: "v1.0",
	})
	require.NoError(t, err)
	defer os.RemoveAll(res.Dir)
	require.Len(t, res.ResolvedVersion, 40) // full SHA
	_, err = os.Stat(filepath.Join(res.Dir, "plugin.cfg"))
	require.NoError(t, err)
}

func TestGitFetchBadRef(t *testing.T) {
	repo := makeLocalRepo(t)
	f := &GitFetcher{}
	_, err := f.Fetch(context.Background(), manifest.AddonSpec{
		Source: manifest.SourceGit, URL: repo, Version: "v9.9",
	})
	require.Error(t, err)
	var fetchError *output.FetchError
	require.ErrorAs(t, err, &fetchError)
}

func TestCheckoutSettings(t *testing.T) {
	everywhere := []string{"-c", "core.autocrlf=false", "-c", "core.eol=lf"}
	cases := []struct {
		operatingSystem string
		want            []string
	}{
		{"linux", everywhere},
		{"darwin", everywhere},
		{"windows", append(slices.Clone(everywhere), "-c", "core.longpaths=true")},
	}
	for _, testCase := range cases {
		t.Run(testCase.operatingSystem, func(t *testing.T) {
			require.Equal(t, testCase.want, checkoutSettings(testCase.operatingSystem))
		})
	}
}

func TestGitFetchIgnoresUserLineEndingSettings(t *testing.T) {
	repository := t.TempDir()
	run := func(arguments ...string) {
		t.Helper()
		command := exec.Command("git", append([]string{"-c", "core.autocrlf=false"}, arguments...)...)
		command.Dir = repository
		command.Env = gitTestEnv()
		combined, err := command.CombinedOutput()
		require.NoError(t, err, string(combined))
	}
	files := map[string]string{
		".gitattributes": "*.gd text\n*.bat text eol=crlf\n",
		"plugin.cfg":     "[plugin]\nname=\"x\"\n",
		"plugin.gd":      "extends Node\npass\n",
		"build.bat":      "echo one\necho two\n",
	}
	run("init", "-q")
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(repository, name), []byte(content), 0o644))
	}
	run("add", ".")
	run("commit", "-q", "-m", "init")
	run("tag", "v1.0")

	configurations := map[string]string{
		"autocrlf": "[core]\n\tautocrlf = true\n",
		"eol":      "[core]\n\tautocrlf = false\n\teol = crlf\n",
	}
	for name, configuration := range configurations {
		t.Run(name, func(t *testing.T) {
			configurationPath := filepath.Join(t.TempDir(), "gitconfig")
			require.NoError(t, os.WriteFile(configurationPath, []byte(configuration), 0o644))
			t.Setenv("GIT_CONFIG_GLOBAL", configurationPath)

			result, err := (&GitFetcher{}).Fetch(t.Context(), manifest.AddonSpec{
				Source: manifest.SourceGit, URL: repository, Version: "v1.0",
			})
			require.NoError(t, err)
			defer os.RemoveAll(result.Dir)

			want := map[string]string{
				"plugin.cfg": files["plugin.cfg"],
				"plugin.gd":  files["plugin.gd"],
				"build.bat":  "echo one\r\necho two\r\n",
			}
			for fileName, wantContent := range want {
				content, err := os.ReadFile(filepath.Join(result.Dir, fileName))
				require.NoError(t, err)
				require.Equal(t, wantContent, string(content), fileName)
			}
		})
	}
}
