package cli

import (
	"archive/zip"
	"bytes"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/symlink"
	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
)

const fallbackWarning = `installed copies of 4 symbolic links, because this machine does not allow creating them: ` +
	`"F.framework/F", "F.framework/Headers", "F.framework/Versions/Current", and 1 more`

var (
	frameworkFiles = map[string]string{
		"addons/dlg/plugin.cfg":                       "[plugin]",
		"addons/dlg/F.framework/Versions/A/F":         "binary",
		"addons/dlg/F.framework/Versions/A/Headers/h": "header",
	}
	frameworkLinks = map[string]string{
		"addons/dlg/F.framework/F":                "Versions/Current/F",
		"addons/dlg/F.framework/Headers":          "Versions/Current/Headers",
		"addons/dlg/F.framework/Versions/Current": "A",
		"addons/dlg/F.framework/binary":           "F",
		"demo/project/addons":                     "../../addons",
		"demo/everything":                         "..",
	}
)

func serveFrameworkArchive(t *testing.T) (address string, requests *atomic.Int32) {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	add := func(name, content string, mode os.FileMode) {
		header := &zip.FileHeader{Name: name}
		header.SetMode(mode)
		entry, err := writer.CreateHeader(header)
		require.NoError(t, err)
		_, err = entry.Write([]byte(content))
		require.NoError(t, err)
	}
	for name, content := range frameworkFiles {
		add(name, content, 0o644)
	}
	for name, target := range frameworkLinks {
		add(name, target, os.ModeSymlink|0o777)
	}
	require.NoError(t, writer.Close())
	requests = &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = response.Write(buffer.Bytes())
	}))
	t.Cleanup(server.Close)
	return server.URL + "/addon.zip", requests
}

func makeFrameworkRepository(t *testing.T) string {
	t.Helper()
	repository := t.TempDir()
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
	run("", "init", "-q")
	for mode, entries := range map[string]map[string]string{"100644": frameworkFiles, "120000": frameworkLinks} {
		for name, content := range entries {
			run("", "update-index", "--add", "--cacheinfo", mode+","+run(content, "hash-object", "-w", "--stdin")+","+name)
		}
	}
	run("", "commit", "-q", "-m", "init")
	run("", "tag", "v1.0")
	return repository
}

func TestInstallWithoutSymlinkPrivilege(t *testing.T) {
	archiveURL, requests := serveFrameworkArchive(t)
	repository := makeFrameworkRepository(t)
	cases := []struct {
		name        string
		declaration string
		// tooSmall leaves room for what the source holds, but not for the copies.
		tooSmall string
	}{
		{"archive", "source = \"archive\"\nurl = \"" + archiveURL + "\"\n", "90"},
		{"git", "source = \"git\"\nversion = \"v1.0\"\nurl = \"" + filepath.ToSlash(repository) + "\"\n", "20"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			testsupport.Replace(t, &symlink.CreateLink, testsupport.RefuseSymlink)
			configuration := filepath.Join(t.TempDir(), "gitconfig")
			require.NoError(t, os.WriteFile(configuration, []byte("[core]\n\tsymlinks = false\n"), 0o644))
			t.Setenv("GIT_CONFIG_GLOBAL", configuration)
			project := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(project, "project.godot"), nil, 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(project, "addons.toml"), []byte("[addons.dlg]\n"+testCase.declaration), 0o644))

			var stdout, stderr bytes.Buffer
			require.Zero(t, Execute([]string{"install", "--dir", project}, &stdout, &stderr), stderr.String())
			require.Equal(t, "warning: dlg: "+fallbackWarning+"\n", stderr.String())
			framework := filepath.Join(project, "addons", "dlg", "F.framework")
			for path, want := range map[string]string{
				"F": "binary", "binary": "binary", "Headers/h": "header", "Versions/Current/F": "binary", "Versions/Current/Headers/h": "header",
			} {
				path = filepath.Join(framework, filepath.FromSlash(path))
				info, err := os.Lstat(path)
				require.NoError(t, err)
				require.True(t, info.Mode().IsRegular())
				require.Equal(t, want, string(readFileBytes(t, path)))
			}
			lock := readFileBytes(t, filepath.Join(project, "addons.lock"))

			// Neither source is reachable, so only an install that fetches nothing passes.
			requestsBefore := requests.Load()
			moved := repository + "-moved"
			require.NoError(t, os.Rename(repository, moved))
			stderr.Reset()
			code := Execute([]string{"install", "--dir", project}, &stdout, &stderr)
			require.NoError(t, os.Rename(moved, repository))
			require.Zero(t, code, stderr.String())
			require.Empty(t, stderr.String())
			require.Equal(t, requestsBefore, requests.Load())

			stdout.Reset()
			require.Zero(t, Execute([]string{"update", "--json", "--dir", project}, &stdout, &stderr), stderr.String())
			require.Empty(t, stderr.String())
			var results []AddonResult
			require.NoError(t, json.Unmarshal(stdout.Bytes(), &results))
			require.Len(t, results, 1)
			require.Equal(t, []string{fallbackWarning}, results[0].Warnings)
			require.Equal(t, lock, readFileBytes(t, filepath.Join(project, "addons.lock")))

			stderr.Reset()
			require.Equal(t, output.ExitInstall, Execute(
				[]string{"update", "--max-extract-size", testCase.tooSmall, "--dir", project}, &stdout, &stderr), stderr.String())
			require.Contains(t, stderr.String(), "copying symbolic links would exceed the maximum extracted size")
		})
	}
}
