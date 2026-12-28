package cli

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cafecito-games/godot-package-manager/internal/manifest"
	"github.com/cafecito-games/godot-package-manager/internal/output"
	"github.com/cafecito-games/godot-package-manager/internal/source"
	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
	"github.com/stretchr/testify/require"
)

// warningFetcher returns warnings for the addon named warned.
type warningFetcher struct{}

func (warningFetcher) Fetch(ctx context.Context, spec manifest.AddonSpec) (source.FetchResult, error) {
	fetched, err := fakeFetcher{version: "1.0"}.Fetch(ctx, spec)
	if spec.Name == "warned" {
		fetched.Warnings = []string{"first problem", "second problem"}
	}
	return fetched, err
}

// newWarningProject declares the named addons and serves them from warningFetcher.
func newWarningProject(t *testing.T, names ...string) string {
	t.Helper()
	testFetcherFor = func(manifest.AddonSpec) (source.Fetcher, error) { return warningFetcher{}, nil }
	t.Cleanup(func() { testFetcherFor = nil })
	directory := t.TempDir()
	content := "[addons]\n"
	for _, name := range names {
		content += "[addons." + name + "]\nsource = \"archive\"\nurl = \"https://example.com/addon.zip\"\n"
	}
	require.NoError(t, os.WriteFile(filepath.Join(directory, "project.godot"), nil, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "addons.toml"), []byte(content), 0o644))
	return directory
}

func TestCommandsReportWarnings(t *testing.T) {
	for _, command := range []string{"install", "update"} {
		t.Run(command, func(t *testing.T) {
			directory := newWarningProject(t, "clean", "warned")

			var stdout, stderr bytes.Buffer
			require.Zero(t, Execute([]string{command, "--dir", directory}, &stdout, &stderr))
			require.Equal(t, "warning: warned: first problem\nwarning: warned: second problem\n", stderr.String())
			require.NotContains(t, stdout.String(), "problem")
		})
		t.Run(command+" --quiet", func(t *testing.T) {
			directory := newWarningProject(t, "warned")

			var stdout, stderr bytes.Buffer
			require.Zero(t, Execute([]string{command, "--quiet", "--dir", directory}, &stdout, &stderr))
			require.Empty(t, stdout.String())
			require.Empty(t, stderr.String())
		})
		t.Run(command+" --json", func(t *testing.T) {
			directory := newWarningProject(t, "clean", "warned")

			var stdout, stderr bytes.Buffer
			require.Zero(t, Execute([]string{command, "--json", "--dir", directory}, &stdout, &stderr))
			require.Empty(t, stderr.String())
			var results []map[string]any
			require.NoError(t, json.Unmarshal(stdout.Bytes(), &results))
			require.Len(t, results, 2)
			require.NotContains(t, results[0], "warnings", "an addon without warnings omits the key")
			require.Equal(t, []any{"first problem", "second problem"}, results[1]["warnings"])
		})
	}
}

func TestWarningsSurviveALaterFailure(t *testing.T) {
	directory := newWarningProject(t, "warned", "zebra")
	testFetcherFor = func(spec manifest.AddonSpec) (source.Fetcher, error) {
		if spec.Name == "zebra" {
			return nil, errors.New("no fetcher")
		}
		return warningFetcher{}, nil
	}

	var stdout, stderr bytes.Buffer
	require.NotZero(t, Execute([]string{"install", "--dir", directory}, &stdout, &stderr))
	require.Contains(t, stderr.String(), "warning: warned: first problem\n")
}

func TestInstallCleansUpAStaleBackupOfASatisfiedAddon(t *testing.T) {
	directory := newWarningProject(t, "clean")
	var stdout, stderr bytes.Buffer
	require.Zero(t, Execute([]string{"install", "--dir", directory}, &stdout, &stderr))
	backup := filepath.Join(directory, "addons", "clean.gpm-backup")
	require.NoError(t, os.MkdirAll(backup, 0o755))
	testFetcherFor = func(manifest.AddonSpec) (source.Fetcher, error) {
		return nil, errors.New("a satisfied addon must not be fetched")
	}

	require.Zero(t, Execute([]string{"install", "--dir", directory}, &stdout, &stderr), stderr.String())

	require.NoDirExists(t, backup)
	require.Empty(t, stderr.String())
}

func TestInstallWarnsUntilALeftoverBackupIsDeleted(t *testing.T) {
	testsupport.RequirePermissionEnforcement(t)
	directory := newWarningProject(t, "clean")
	var stdout, stderr bytes.Buffer
	require.Zero(t, Execute([]string{"install", "--dir", directory}, &stdout, &stderr))
	// A read-only directory can be renamed along with its parent, but not emptied.
	protected := filepath.Join(directory, "addons", "clean", "protected")
	require.NoError(t, os.Mkdir(protected, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(protected, "file"), nil, 0o644))
	require.NoError(t, os.Chmod(protected, 0o555))
	backup := filepath.Join(directory, "addons", "clean.gpm-backup")
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(backup, "protected"), 0o755) })

	for _, command := range []string{"update", "install"} {
		stderr.Reset()
		require.Zero(t, Execute([]string{command, "--dir", directory}, &stdout, &stderr), stderr.String())
		require.Contains(t, stderr.String(), "warning: clean: could not delete the old copy in addons/clean.gpm-backup")
		require.DirExists(t, backup)
	}

	require.NoError(t, os.Chmod(filepath.Join(backup, "protected"), 0o755))
	stderr.Reset()
	require.Zero(t, Execute([]string{"install", "--dir", directory}, &stdout, &stderr))
	require.Empty(t, stderr.String())
	require.NoDirExists(t, backup)
}

// Without the reservation, installing the first addon again would delete the
// second as a stale backup.
func TestInstallRefusesAnAddonNamedLikeABackup(t *testing.T) {
	directory := newWarningProject(t, "dlg", `"dlg.gpm-backup"`)

	var stdout, stderr bytes.Buffer
	require.Equal(t, output.ExitManifest, Execute([]string{"install", "--dir", directory}, &stdout, &stderr))
	require.Contains(t, stderr.String(), `"dlg.gpm-backup"`)
	require.NoDirExists(t, filepath.Join(directory, "addons"))
}
