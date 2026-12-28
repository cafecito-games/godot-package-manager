package gitcommand

import (
	"context"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	firstObjectID  = "257cc5642cb1a054f08cc83f2d943e56fd3ebe99"
	secondObjectID = "5716ca5987cbf97d6bb54920bea6adde242d87e6"
)

func TestCleanEnvironmentRemovesRepositoryVariables(t *testing.T) {
	environment := []string{
		"PATH=/usr/bin",
		"GIT_DIR=/elsewhere/.git",
		"Git_Work_Tree=/elsewhere",
		"git_config_key_0=core.autocrlf",
		"GIT_CONFIG_VALUE_0=true",
		"GIT_SSH_COMMAND=ssh -i key",
		"GIT_CONFIG_GLOBAL=/home/me/.gitconfig",
		`=C:=C:\project`,
	}
	cases := []struct {
		operatingSystem string
		want            []string
	}{
		{"linux", []string{
			"PATH=/usr/bin",
			"Git_Work_Tree=/elsewhere",
			"git_config_key_0=core.autocrlf",
			"GIT_SSH_COMMAND=ssh -i key",
			"GIT_CONFIG_GLOBAL=/home/me/.gitconfig",
			`=C:=C:\project`,
		}},
		{"windows", []string{
			"PATH=/usr/bin",
			"GIT_SSH_COMMAND=ssh -i key",
			"GIT_CONFIG_GLOBAL=/home/me/.gitconfig",
			`=C:=C:\project`,
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.operatingSystem, func(t *testing.T) {
			require.Equal(t, testCase.want, cleanEnvironment(environment, testCase.operatingSystem))
		})
	}
}

func TestCommandIsHardened(t *testing.T) {
	t.Setenv("GIT_DIR", "/elsewhere/.git")
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	directory := t.TempDir()

	command := Command(context.Background(), directory, "fetch", "origin")

	require.Equal(t, []string{"git", "-c", "protocol.ext.allow=never", "fetch", "origin"}, command.Args)
	require.Equal(t, directory, command.Dir)
	environment := command.Environ()
	require.Contains(t, environment, "GIT_TERMINAL_PROMPT=0")
	require.NotContains(t, environment, "GIT_TERMINAL_PROMPT=1")
	require.NotContains(t, environment, "GIT_DIR=/elsewhere/.git")
}

func TestParseIndexEntries(t *testing.T) {
	cases := []struct {
		name   string
		output string
		want   []IndexEntry
	}{
		{"empty index", "", nil},
		{
			"files, symlinks, and unusual names",
			"100644 " + firstObjectID + " 0\tplugin.cfg\x00" +
				"120000 " + secondObjectID + " 0\tbin/with space\tand tab\nand newline\x00",
			[]IndexEntry{
				{Mode: "100644", ObjectID: firstObjectID, Path: "plugin.cfg"},
				{Mode: SymlinkMode, ObjectID: secondObjectID, Path: "bin/with space\tand tab\nand newline"},
			},
		},
		{
			"an unresolved merge lists each stage",
			"100644 " + firstObjectID + " 2\tplugin.cfg\x00100644 " + secondObjectID + " 3\tplugin.cfg\x00",
			[]IndexEntry{
				{Mode: "100644", ObjectID: firstObjectID, Stage: 2, Path: "plugin.cfg"},
				{Mode: "100644", ObjectID: secondObjectID, Stage: 3, Path: "plugin.cfg"},
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			entries, err := ParseIndexEntries([]byte(testCase.output))
			require.NoError(t, err)
			require.Equal(t, testCase.want, entries)
		})
	}
}

func TestParseIndexEntriesRejectsMalformedOutput(t *testing.T) {
	cases := []struct {
		name   string
		output string
	}{
		{"unterminated entry", "100644 " + firstObjectID + " 0\tplugin.cfg"},
		{"no path separator", "100644 " + firstObjectID + " 0 plugin.cfg\x00"},
		{"empty path", "100644 " + firstObjectID + " 0\t\x00"},
		{"missing field", "100644 " + firstObjectID + "\tplugin.cfg\x00"},
		{"stage is not a number", "100644 " + firstObjectID + " x\tplugin.cfg\x00"},
		{"empty entry", "\x00"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := ParseIndexEntries([]byte(testCase.output))
			require.Error(t, err)
		})
	}
}

// The symlink entry is written straight into the index, so this needs no
// symlink support from the machine running it.
func TestParseIndexEntriesReadsRealGitOutput(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	directory := t.TempDir()
	run := func(workingDirectory, input string, arguments ...string) []byte {
		t.Helper()
		command := Command(t.Context(), workingDirectory, arguments...)
		command.Stdin = strings.NewReader(input)
		result, err := command.Output()
		require.NoError(t, err, "git %v", arguments)
		return result
	}
	run(directory, "", "init", "-q")
	objectID := strings.TrimSpace(string(run(directory, "target file", "hash-object", "-w", "--stdin")))
	run(directory, "", "update-index", "--add", "--cacheinfo", SymlinkMode+","+objectID+",addon/näme with space")
	run(directory, "", "update-index", "--add", "--cacheinfo", "100755,"+objectID+",outside")
	subdirectory := filepath.Join(directory, "addon")
	require.NoError(t, os.Mkdir(subdirectory, 0o755))

	entries, err := ParseIndexEntries(run(subdirectory, "", "ls-files", "-s", "-z"))

	require.NoError(t, err)
	require.Equal(t, []IndexEntry{{Mode: SymlinkMode, ObjectID: objectID, Path: "näme with space"}}, entries)
}

func TestImportsNoOtherInternalPackage(t *testing.T) {
	parsed, err := parser.ParseFile(token.NewFileSet(), "gitcommand.go", nil, parser.ImportsOnly)
	require.NoError(t, err)
	for _, declaredImport := range parsed.Imports {
		path, err := strconv.Unquote(declaredImport.Path.Value)
		require.NoError(t, err)
		require.NotContains(t, path, ".", "%s is not in the standard library", path)
	}
}
