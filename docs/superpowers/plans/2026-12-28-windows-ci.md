# Windows CI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers-extended-cc:subagent-driven-development (recommended) or superpowers-extended-cc:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Run the test suite on Windows in CI, so the rest of the Windows work is based on real failures.

**Architecture:** This is the first of three pull requests in `docs/superpowers/specs/2026-12-19-windows-support-design.md`. A `.gitattributes` file makes checkouts identical, a small `internal/testsupport` package absorbs the operating system differences in test setup, and a `windows-latest` job runs the suite. The other two pull requests are planned after this one shows what fails.

**Tech Stack:** Go 1.27, testify, GitHub Actions.

**Branch:** `ci/windows`, created from `docs/windows-support-design` so the design and this plan ship with it: `git switch -c ci/windows` in `.worktrees/windows-support-design`.

**Already checked:** Tasks 0 and 1 were dry-run on macOS in a separate clone. Tests, lint, and `go vet` for Windows passed. Nothing has run on Windows yet.

---

### Task 0: Check text out identically on every host

**Goal:** Every checkout holds LF text, and fixtures keep their exact bytes.

**Files:**
- Create: `.gitattributes`

**Acceptance Criteria:**
- [ ] Text files check out with LF on every host
- [ ] Files under any `testdata/` folder are never converted
- [ ] No tracked file changes content

**Verify:** `git check-attr text -- internal/slice/testdata/synthetic/crlf_bom.gdextension && go test ./internal/slice` → `text: unset`, then `ok`

**Steps:**

- [ ] **Step 1: Create `.gitattributes`**

```gitattributes
# Check text out with LF on every host, so a file holds the same bytes everywhere.
* text=auto eol=lf

# Some fixtures use CRLF or a byte-order mark deliberately, so never convert them.
**/testdata/** -text
```

- [ ] **Step 2: Check that no tracked file is rewritten**

Run: `git add .gitattributes && git add --renormalize . && git status --short`
Expected: only `A  .gitattributes`

- [ ] **Step 3: Check the CRLF fixture**

Run: `git check-attr text -- internal/slice/testdata/synthetic/crlf_bom.gdextension && go test ./internal/slice`
Expected: `text: unset`, then `ok`

- [ ] **Step 4: Commit**

```bash
git commit -m "build: check text out with LF on every host

Claude-Session: https://claude.ai/code/session_012ikkXGFzojcp2KtGLVtjjo"
```

### Task 1: Make the test suite portable to Windows

**Goal:** Tests stop assuming Unix permissions, executable bits, temporary directory variables, and path separators.

**Files:**
- Create: `internal/testsupport/testsupport.go`
- Create: `internal/testsupport/testsupport_test.go`
- Modify: `internal/cli/e2e_test.go`
- Modify: `internal/cli/framework_roundtrip_test.go`
- Modify: `internal/cli/init_test.go`
- Modify: `internal/cli/install_reproducible_test.go`
- Modify: `internal/cli/state_test.go`
- Modify: `internal/installer/installer_test.go`
- Modify: `internal/manifest/spec_test.go`
- Modify: `internal/manifest/state_test.go`
- Modify: `internal/packager/archive_test.go`
- Modify: `internal/packager/failclosed_test.go`
- Modify: `internal/packager/packager_test.go`
- Modify: `internal/packager/tree_test.go`
- Modify: `internal/source/sliced_failclosed_test.go`

**Acceptance Criteria:**
- [ ] Symlink tests skip only on a Windows machine that lacks the privilege, and never in CI
- [ ] Tests relying on permission bits skip on Windows and for root
- [ ] No test runs `grep`, and every opened addon tree is closed
- [ ] No production code changes

**Verify:** `go test ./... && GOOS=windows go vet ./... && golangci-lint run ./...` → all packages `ok`, no vet output, `0 issues.`

**Steps:**

- [ ] **Step 1: Write the failing helper tests**

Create `internal/testsupport/testsupport_test.go`:

```go
package testsupport

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCanSkipSymlinkFailure(t *testing.T) {
	missingPrivilege := &os.LinkError{Op: "symlink", Old: "target", New: "link", Err: errorPrivilegeNotHeld}
	cases := []struct {
		name                  string
		err                   error
		operatingSystem       string
		continuousIntegration bool
		want                  bool
	}{
		{"missing privilege on a Windows machine", missingPrivilege, "windows", false, true},
		{"missing privilege in Windows CI", missingPrivilege, "windows", true, false},
		{"another error on Windows", errors.New("disk full"), "windows", false, false},
		{"the same error number elsewhere", missingPrivilege, "linux", false, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			require.Equal(t, testCase.want,
				canSkipSymlinkFailure(testCase.err, testCase.operatingSystem, testCase.continuousIntegration))
		})
	}
}

func TestSymlinkCreatesALink(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link")
	Symlink(t, "target", link)
	target, err := os.Readlink(link)
	require.NoError(t, err)
	require.Equal(t, "target", target)
}

func TestSetTemporaryDirectoryRedirectsNewTemporaryFiles(t *testing.T) {
	directory := t.TempDir()
	SetTemporaryDirectory(t, directory)
	created, err := os.MkdirTemp("", "probe-*")
	require.NoError(t, err)
	require.Equal(t, filepath.Clean(directory), filepath.Dir(created))
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/testsupport`
Expected: FAIL with `undefined: errorPrivilegeNotHeld`

- [ ] **Step 3: Write the helpers**

Create `internal/testsupport/testsupport.go`:

```go
// Package testsupport holds helpers for tests that depend on behavior that
// differs between operating systems. Only test files import it.
package testsupport

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"testing"
)

// errorPrivilegeNotHeld is Windows' ERROR_PRIVILEGE_NOT_HELD, which is what
// creating a symlink returns without Developer Mode or administrator rights.
const errorPrivilegeNotHeld = syscall.Errno(1314)

// Symlink creates a symlink at link pointing to target.
//
// A Windows machine that may not create symlinks skips the test, except in CI,
// where it fails: a skip there would remove the coverage without anyone noticing.
func Symlink(t *testing.T, target, link string) {
	t.Helper()
	err := os.Symlink(target, link)
	if err == nil {
		return
	}
	if canSkipSymlinkFailure(err, runtime.GOOS, os.Getenv("CI") != "") {
		t.Skipf("this machine does not allow creating symlinks: %v", err)
	}
	t.Fatalf("creating symlink %s: %v", link, err)
}

func canSkipSymlinkFailure(err error, operatingSystem string, continuousIntegration bool) bool {
	return operatingSystem == "windows" && !continuousIntegration && errors.Is(err, errorPrivilegeNotHeld)
}

// RequirePermissionEnforcement skips a test that provokes a failure by removing
// permission bits, which neither Windows nor the root user enforces.
func RequirePermissionEnforcement(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not enforce permission bits")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses permission bits")
	}
}

// SetTemporaryDirectory points os.TempDir at directory for the rest of the test.
// Unix reads TMPDIR; Windows reads TMP and then TEMP.
func SetTemporaryDirectory(t *testing.T, directory string) {
	t.Helper()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, directory)
	}
}

// PackagedExecutableMode is the archive mode of a file whose executable bit was
// set on disk. Windows has no such bit, so the packager records a plain file.
func PackagedExecutableMode() os.FileMode {
	if runtime.GOOS == "windows" {
		return 0o644
	}
	return 0o755
}
```

- [ ] **Step 4: Run the helper tests again**

Run: `go test ./internal/testsupport`
Expected: `ok`

- [ ] **Step 5: Use the helpers in the existing tests**

Save this patch outside the repository and run `git apply --check <file> && git apply <file>`. Blank
context lines have no trailing space here; `git apply` accepts that.

```diff
diff --git a/internal/cli/e2e_test.go b/internal/cli/e2e_test.go
index d12b468..0e30d6f 100644
--- a/internal/cli/e2e_test.go
+++ b/internal/cli/e2e_test.go
@@ -46,7 +46,7 @@ func TestEndToEndInstallGitAddon(t *testing.T) {
 	repo := gitInitRepo(t)
 	proj := t.TempDir()
 	require.NoError(t, os.WriteFile(filepath.Join(proj, "project.godot"), nil, 0o644))
-	manifestBody := "[addons]\n[addons.dlg]\nsource = \"git\"\nurl = \"" + repo + "\"\nversion = \"v1.0\"\n"
+	manifestBody := "[addons]\n[addons.dlg]\nsource = \"git\"\nurl = \"" + filepath.ToSlash(repo) + "\"\nversion = \"v1.0\"\n"
 	require.NoError(t, os.WriteFile(filepath.Join(proj, "addons.toml"), []byte(manifestBody), 0o644))

 	cmd := NewRootCommand()
diff --git a/internal/cli/framework_roundtrip_test.go b/internal/cli/framework_roundtrip_test.go
index 6509157..8cb1c12 100644
--- a/internal/cli/framework_roundtrip_test.go
+++ b/internal/cli/framework_roundtrip_test.go
@@ -16,6 +16,7 @@ import (

 	"github.com/cafecito-games/godot-package-manager/internal/output"
 	"github.com/cafecito-games/godot-package-manager/internal/slice"
+	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
 )

 const frameworkInfoPlist = `<?xml version="1.0" encoding="UTF-8"?>
@@ -71,10 +72,10 @@ macos.template_release.arm64 = "res://addons/SwiftGodot/bin/macos_arm64/SwiftGod
 	binaryPath := filepath.Join(versionADir, "SwiftGodot")
 	signedFramework := buildAndSignTestFrameworkIfDarwin(t, frameworkDir, binaryPath)

-	require.NoError(t, os.Symlink("A", filepath.Join(frameworkDir, "Versions", "Current")))
-	require.NoError(t, os.Symlink("Versions/Current/SwiftGodot", filepath.Join(frameworkDir, "SwiftGodot")))
-	require.NoError(t, os.Symlink("Versions/Current/Resources", filepath.Join(frameworkDir, "Resources")))
-	require.NoError(t, os.Symlink("Versions/Current/Headers", filepath.Join(frameworkDir, "Headers")))
+	testsupport.Symlink(t, "A", filepath.Join(frameworkDir, "Versions", "Current"))
+	testsupport.Symlink(t, "Versions/Current/SwiftGodot", filepath.Join(frameworkDir, "SwiftGodot"))
+	testsupport.Symlink(t, "Versions/Current/Resources", filepath.Join(frameworkDir, "Resources"))
+	testsupport.Symlink(t, "Versions/Current/Headers", filepath.Join(frameworkDir, "Headers"))

 	if signedFramework {
 		runCodesign(t, "--force", "-s", "-", frameworkDir)
@@ -178,7 +179,7 @@ version = "1.0.0"
 	requestsBeforeEscapeRepair := requests.Load()
 	currentVersionLink := filepath.Join(installedFramework, "Versions", "Current")
 	require.NoError(t, os.Remove(currentVersionLink))
-	require.NoError(t, os.Symlink("/etc", currentVersionLink))
+	testsupport.Symlink(t, "/etc", currentVersionLink)

 	stdout.Reset()
 	stderr.Reset()
diff --git a/internal/cli/init_test.go b/internal/cli/init_test.go
index 3dafc5f..2bd2b0c 100644
--- a/internal/cli/init_test.go
+++ b/internal/cli/init_test.go
@@ -7,6 +7,7 @@ import (

 	"github.com/cafecito-games/godot-package-manager/internal/output"
 	"github.com/cafecito-games/godot-package-manager/internal/project"
+	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
 	"github.com/stretchr/testify/require"
 )

@@ -105,7 +106,7 @@ func TestInitRefusesToWriteThroughAGitignoreSymlink(t *testing.T) {
 	dir := t.TempDir()
 	outside := filepath.Join(t.TempDir(), "outside.conf")
 	require.NoError(t, os.WriteFile(outside, []byte("do not touch\n"), 0o644))
-	require.NoError(t, os.Symlink(outside, filepath.Join(dir, ".gitignore")))
+	testsupport.Symlink(t, outside, filepath.Join(dir, ".gitignore"))

 	cmd := newInitCommand(&Options{})
 	cmd.SetArgs([]string{"--dir", dir})
diff --git a/internal/cli/install_reproducible_test.go b/internal/cli/install_reproducible_test.go
index 9a3559b..3ced510 100644
--- a/internal/cli/install_reproducible_test.go
+++ b/internal/cli/install_reproducible_test.go
@@ -51,7 +51,7 @@ func TestInstallReproducible(t *testing.T) {
 	// Set up a project directory.
 	proj := t.TempDir()
 	require.NoError(t, os.WriteFile(filepath.Join(proj, "project.godot"), nil, 0o644))
-	manifestBody := "[addons]\n[addons.myaddon]\nsource = \"git\"\nurl = \"" + repo + "\"\nversion = \"main\"\n"
+	manifestBody := "[addons]\n[addons.myaddon]\nsource = \"git\"\nurl = \"" + filepath.ToSlash(repo) + "\"\nversion = \"main\"\n"
 	require.NoError(t, os.WriteFile(filepath.Join(proj, "addons.toml"), []byte(manifestBody), 0o644))

 	lockPath := filepath.Join(proj, "addons.lock")
diff --git a/internal/cli/state_test.go b/internal/cli/state_test.go
index 113081e..01d60e4 100644
--- a/internal/cli/state_test.go
+++ b/internal/cli/state_test.go
@@ -15,6 +15,7 @@ import (
 	"github.com/cafecito-games/godot-package-manager/internal/project"
 	"github.com/cafecito-games/godot-package-manager/internal/slice"
 	"github.com/cafecito-games/godot-package-manager/internal/source"
+	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
 )

 // countingFetcher wraps fakeFetcher with a call count, so a test can assert
@@ -205,9 +206,7 @@ func TestSymlinkedAddonDevelopmentCheckoutIsNotReplaced(t *testing.T) {
 	installRoot := filepath.Join(addonsDir, "dlg")
 	developmentRoot := filepath.Join(projectRoot, "dlg-development")
 	require.NoError(t, os.Rename(installRoot, developmentRoot))
-	if err := os.Symlink(developmentRoot, installRoot); err != nil {
-		t.Skipf("creating a directory symlink is not supported: %v", err)
-	}
+	testsupport.Symlink(t, developmentRoot, installRoot)
 	require.NoError(t, os.WriteFile(filepath.Join(developmentRoot, "plugin.cfg"), []byte("development edit"), 0o644))

 	_, err = runner.InstallAddons(context.Background(), addonManifest, nil, ModeInstall)
@@ -376,9 +375,7 @@ func TestAFailedLockWriteLeavesNothingVouchedFor(t *testing.T) {
 // its caller. A merged slice set or a git checkout can be large, and leaving one
 // in the system temporary directory is a leak the user never sees.
 func TestAFailedStateInvalidationRemovesTheFetchedTree(t *testing.T) {
-	if os.Geteuid() == 0 {
-		t.Skip("a read-only directory does not constrain root")
-	}
+	testsupport.RequirePermissionEnforcement(t)
 	projectRoot := t.TempDir()
 	stateDir := filepath.Join(projectRoot, "state")
 	require.NoError(t, os.MkdirAll(stateDir, 0o755))
diff --git a/internal/installer/installer_test.go b/internal/installer/installer_test.go
index 468250c..646adfe 100644
--- a/internal/installer/installer_test.go
+++ b/internal/installer/installer_test.go
@@ -8,6 +8,7 @@ import (
 	"github.com/cafecito-games/godot-package-manager/internal/manifest"
 	"github.com/cafecito-games/godot-package-manager/internal/output"
 	"github.com/cafecito-games/godot-package-manager/internal/source"
+	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
 	"github.com/stretchr/testify/require"
 )

@@ -134,7 +135,7 @@ func TestInstallRollbackOnCopyFailure(t *testing.T) {
 	badFetched := t.TempDir()
 	writeTree(t, badFetched, map[string]string{"plugin.cfg": "new"})
 	symlinkPath := filepath.Join(badFetched, "evil_link")
-	require.NoError(t, os.Symlink("/etc/passwd", symlinkPath))
+	testsupport.Symlink(t, "/etc/passwd", symlinkPath)

 	err = Install(source.FetchResult{Dir: badFetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir)
 	require.Error(t, err)
@@ -152,7 +153,7 @@ func TestInstallRejectsSymlink(t *testing.T) {
 		addonsDir := t.TempDir()
 		fetched := t.TempDir()
 		writeTree(t, fetched, map[string]string{"plugin.cfg": "x"})
-		require.NoError(t, os.Symlink("/etc/passwd", filepath.Join(fetched, "link_to_secret")))
+		testsupport.Symlink(t, "/etc/passwd", filepath.Join(fetched, "link_to_secret"))

 		err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir)
 		require.Error(t, err)
@@ -164,7 +165,7 @@ func TestInstallRejectsSymlink(t *testing.T) {
 		addonsDir := t.TempDir()
 		fetched := t.TempDir()
 		writeTree(t, fetched, map[string]string{"plugin.cfg": "x"})
-		require.NoError(t, os.Symlink("../../secret", filepath.Join(fetched, "evil")))
+		testsupport.Symlink(t, "../../secret", filepath.Join(fetched, "evil"))

 		err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir)
 		require.Error(t, err)
@@ -179,7 +180,7 @@ func TestInstallRejectsSymlink(t *testing.T) {
 			"outside.txt":           "secret",
 			"addons/dlg/plugin.cfg": "x",
 		})
-		require.NoError(t, os.Symlink("../../outside.txt", filepath.Join(fetched, "addons", "dlg", "leak")))
+		testsupport.Symlink(t, "../../outside.txt", filepath.Join(fetched, "addons", "dlg", "leak"))

 		err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir)
 		require.Error(t, err)
@@ -192,8 +193,8 @@ func TestInstallRejectsSymlink(t *testing.T) {
 		fetched := t.TempDir()
 		writeTree(t, fetched, map[string]string{"plugin.cfg": "x"})
 		require.NoError(t, os.MkdirAll(filepath.Join(fetched, "a", "b"), 0o755))
-		require.NoError(t, os.Symlink("../..", filepath.Join(fetched, "a", "b", "up")))
-		require.NoError(t, os.Symlink("up/../secret", filepath.Join(fetched, "a", "b", "escape")))
+		testsupport.Symlink(t, "../..", filepath.Join(fetched, "a", "b", "up"))
+		testsupport.Symlink(t, "up/../secret", filepath.Join(fetched, "a", "b", "escape"))

 		err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "dlg"}, addonsDir)
 		require.Error(t, err)
@@ -206,7 +207,7 @@ func TestInstallRejectsSymlink(t *testing.T) {
 		outside := t.TempDir()
 		writeTree(t, outside, map[string]string{"dlg/plugin.cfg": "secret"})
 		fetched := t.TempDir()
-		require.NoError(t, os.Symlink(outside, filepath.Join(fetched, "addons")))
+		testsupport.Symlink(t, outside, filepath.Join(fetched, "addons"))

 		err := Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{
 			Name: "dlg", SourcePath: "addons/dlg",
@@ -226,10 +227,10 @@ func TestInstallMaterializesContainedFrameworkSymlinks(t *testing.T) {
 		"addons/SwiftGodot/bin/SwiftGodot.framework/Versions/A/SwiftGodot":     "binary",
 		"addons/SwiftGodot/bin/SwiftGodot.framework/Versions/A/Resources/Info": "plist",
 	})
-	require.NoError(t, os.Symlink("A", filepath.Join(frameworkPath, "Versions", "Current")))
-	require.NoError(t, os.Symlink("Versions/Current/SwiftGodot", filepath.Join(frameworkPath, "SwiftGodot")))
-	require.NoError(t, os.Symlink("Versions/Current/Resources", filepath.Join(frameworkPath, "Resources")))
-	require.NoError(t, os.Symlink("Versions/Current/Headers", filepath.Join(frameworkPath, "Headers")))
+	testsupport.Symlink(t, "A", filepath.Join(frameworkPath, "Versions", "Current"))
+	testsupport.Symlink(t, "Versions/Current/SwiftGodot", filepath.Join(frameworkPath, "SwiftGodot"))
+	testsupport.Symlink(t, "Versions/Current/Resources", filepath.Join(frameworkPath, "Resources"))
+	testsupport.Symlink(t, "Versions/Current/Headers", filepath.Join(frameworkPath, "Headers"))

 	require.NoError(t, Install(source.FetchResult{Dir: fetched}, manifest.AddonSpec{Name: "SwiftGodot"}, addonsDir))

diff --git a/internal/manifest/spec_test.go b/internal/manifest/spec_test.go
index 21127ca..970850a 100644
--- a/internal/manifest/spec_test.go
+++ b/internal/manifest/spec_test.go
@@ -1,9 +1,9 @@
 package manifest

 import (
-	"os/exec"
+	"go/parser"
+	"go/token"
 	"regexp"
-	"strings"
 	"testing"

 	"github.com/stretchr/testify/require"
@@ -71,9 +71,11 @@ func TestAddonSpecHashGolden(t *testing.T) {
 // guarantee: the host is excluded structurally, not by a code path that could
 // regress.
 func TestSpecHashingDoesNotReadTheHost(t *testing.T) {
-	output, err := exec.Command("grep", "-n", "runtime\\.", "spec.go").CombinedOutput()
-	require.Error(t, err, "spec.go must not reference the runtime package: %s", output)
-	require.Empty(t, strings.TrimSpace(string(output)))
+	parsed, err := parser.ParseFile(token.NewFileSet(), "spec.go", nil, parser.ImportsOnly)
+	require.NoError(t, err)
+	for _, declaredImport := range parsed.Imports {
+		require.NotEqual(t, `"runtime"`, declaredImport.Path.Value, "spec.go must not import the runtime package")
+	}
 }

 func TestAddonSpecHashNormalizesPlatforms(t *testing.T) {
diff --git a/internal/manifest/state_test.go b/internal/manifest/state_test.go
index 216fdd1..b78523d 100644
--- a/internal/manifest/state_test.go
+++ b/internal/manifest/state_test.go
@@ -4,10 +4,10 @@ import (
 	"errors"
 	"os"
 	"path/filepath"
-	"runtime"
 	"testing"

 	"github.com/cafecito-games/godot-package-manager/internal/output"
+	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
 	"github.com/stretchr/testify/require"
 )

@@ -78,7 +78,7 @@ func TestLoadStateCorruptIsEmptyAndNonFatal(t *testing.T) {
 }

 func TestLoadStateUnreadableIsAnError(t *testing.T) {
-	requireNonRoot(t)
+	testsupport.RequirePermissionEnforcement(t)
 	dir := t.TempDir()
 	path := filepath.Join(dir, ".gpm-state.toml")
 	require.NoError(t, os.WriteFile(path, []byte("[addons]\n"), 0o200))
@@ -154,7 +154,7 @@ func TestStateSaveReplayIsAByteIdenticalNoOp(t *testing.T) {
 }

 func TestStateSaveLeavesNothingBehindOnFailure(t *testing.T) {
-	requireNonRoot(t)
+	testsupport.RequirePermissionEnforcement(t)
 	state := &State{Addons: map[string]StateEntry{
 		"limboai": {ResolvedVersion: "v1.4.0", Slices: []string{"core"}},
 	}}
@@ -199,15 +199,3 @@ func TestStateSaveLeavesNothingBehindOnFailure(t *testing.T) {
 		require.Empty(t, leftovers)
 	})
 }
-
-// requireNonRoot skips a test that depends on filesystem permissions being
-// enforced, which they are not for root or on Windows.
-func requireNonRoot(t *testing.T) {
-	t.Helper()
-	if runtime.GOOS == "windows" {
-		t.Skip("directory permission bits are not enforced the same way on Windows")
-	}
-	if os.Geteuid() == 0 {
-		t.Skip("running as root bypasses the directory permission bits this test relies on")
-	}
-}
diff --git a/internal/packager/archive_test.go b/internal/packager/archive_test.go
index 80bf993..2c097d8 100644
--- a/internal/packager/archive_test.go
+++ b/internal/packager/archive_test.go
@@ -11,6 +11,8 @@ import (
 	"time"

 	"github.com/stretchr/testify/require"
+
+	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
 )

 func TestWriteArchiveEmitsOneSortedEntryPerRegularFile(t *testing.T) {
@@ -42,7 +44,7 @@ func TestWriteArchiveEmitsOneSortedEntryPerRegularFile(t *testing.T) {
 		require.Equal(t, uint16(zip.Deflate), entry.Method)
 	}
 	require.Equal(t, []string{"bin/library.so", "generated.gdextension", "plugin.gd"}, names)
-	require.Equal(t, os.FileMode(0o755), reader.File[0].Mode().Perm())
+	require.Equal(t, testsupport.PackagedExecutableMode(), reader.File[0].Mode().Perm())
 	require.Equal(t, os.FileMode(0o644), reader.File[1].Mode().Perm())
 	require.Equal(t, os.FileMode(0o644), reader.File[2].Mode().Perm())
 }
@@ -103,7 +105,7 @@ func TestWriteArchiveRefusesASourceReplacedByASymlink(t *testing.T) {
 	outside := filepath.Join(t.TempDir(), "secret")
 	require.NoError(t, os.WriteFile(outside, []byte("secret"), 0o644))
 	require.NoError(t, os.Remove(source))
-	require.NoError(t, os.Symlink(outside, source))
+	testsupport.Symlink(t, outside, source)

 	archivePath := filepath.Join(t.TempDir(), "addon-core.zip")
 	err = writeArchive(archivePath, []archiveFile{tree.archiveFileAt("plugin.gd")})
@@ -118,8 +120,8 @@ func TestWriteArchiveEmitsContainedSymlinkEntriesReproducibly(t *testing.T) {
 	frameworkPath := filepath.Join(directory, "SwiftGodot.framework")
 	require.NoError(t, os.MkdirAll(filepath.Join(frameworkPath, "Versions", "A"), 0o755))
 	require.NoError(t, os.WriteFile(filepath.Join(frameworkPath, "Versions", "A", "SwiftGodot"), []byte("macho"), 0o755))
-	require.NoError(t, os.Symlink("A", filepath.Join(frameworkPath, "Versions", "Current")))
-	require.NoError(t, os.Symlink("Versions/Current/SwiftGodot", filepath.Join(frameworkPath, "SwiftGodot")))
+	testsupport.Symlink(t, "A", filepath.Join(frameworkPath, "Versions", "Current"))
+	testsupport.Symlink(t, "Versions/Current/SwiftGodot", filepath.Join(frameworkPath, "SwiftGodot"))

 	tree, err := walkAddonTree(directory, ".")
 	require.NoError(t, err)
diff --git a/internal/packager/failclosed_test.go b/internal/packager/failclosed_test.go
index ae3fbec..9f784a1 100644
--- a/internal/packager/failclosed_test.go
+++ b/internal/packager/failclosed_test.go
@@ -9,6 +9,7 @@ import (

 	"github.com/cafecito-games/godot-package-manager/internal/output"
 	"github.com/cafecito-games/godot-package-manager/internal/packager"
+	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
 )

 // validConfig is the config every fail-closed case starts from, so each case
@@ -130,7 +131,7 @@ func TestPackageFailClosedContract(t *testing.T) {
 			files:  minimalFiles(),
 			setup: func(t *testing.T, root string) {
 				require.NoError(t, os.Rename(filepath.Join(root, "addons"), filepath.Join(root, "real")))
-				require.NoError(t, os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "addons")))
+				testsupport.Symlink(t, filepath.Join(root, "real"), filepath.Join(root, "addons"))
 			},
 			wantCode: output.ExitManifest,
 			wantText: "symlink",
@@ -399,10 +400,10 @@ ios.template_release.arm64 = { "bin/libsupport.a" : "res://Frameworks" }
 			config: validConfig,
 			files:  minimalFiles(),
 			setup: func(t *testing.T, root string) {
-				require.NoError(t, os.Symlink(
+				testsupport.Symlink(t,
 					filepath.Join(root, "addons", "addon", "plugin.gd"),
 					filepath.Join(root, "addons", "addon", "alias.gd"),
-				))
+				)
 			},
 			wantCode: output.ExitManifest,
 			wantText: "alias.gd is a symlink",
@@ -412,10 +413,10 @@ ios.template_release.arm64 = { "bin/libsupport.a" : "res://Frameworks" }
 			config: validConfig,
 			files:  minimalFiles(),
 			setup: func(t *testing.T, root string) {
-				require.NoError(t, os.Symlink(
+				testsupport.Symlink(t,
 					"../../../outside.gd",
 					filepath.Join(root, "addons", "addon", "alias.gd"),
-				))
+				)
 			},
 			wantCode: output.ExitManifest,
 			wantText: "alias.gd is a symlink",
@@ -429,10 +430,10 @@ ios.template_release.arm64 = { "bin/libsupport.a" : "res://Frameworks" }
 				"addons/addon/bin/addon_mac.so": "binary",
 			},
 			setup: func(t *testing.T, root string) {
-				require.NoError(t, os.Symlink(
+				testsupport.Symlink(t,
 					"real.extension",
 					filepath.Join(root, "addons", "addon", "addon.gdextension"),
-				))
+				)
 			},
 			wantCode: output.ExitManifest,
 			wantText: "not a regular file",
@@ -452,6 +453,7 @@ ios.template_release.arm64 = { "bin/libsupport.a" : "res://Frameworks" }
 				return packager.Options{Directory: root, OutputDirectory: filepath.Join(root, "locked", "dist")}
 			},
 			setup: func(t *testing.T, root string) {
+				testsupport.RequirePermissionEnforcement(t)
 				locked := filepath.Join(root, "locked")
 				require.NoError(t, os.Mkdir(locked, 0o555))
 				t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
@@ -565,7 +567,7 @@ func TestPackageRefusesAnOutputDirectoryInsideTheAddonSubtree(t *testing.T) {
 func TestPackageRefusesAnOutputDirectorySymlinkedIntoTheAddonSubtree(t *testing.T) {
 	root := writeAddon(t, validConfig, minimalFiles())
 	outputDirectory := filepath.Join(t.TempDir(), "dist")
-	require.NoError(t, os.Symlink(filepath.Join(root, "addons", "addon"), outputDirectory))
+	testsupport.Symlink(t, filepath.Join(root, "addons", "addon"), outputDirectory)

 	_, err := packager.Package(packager.Options{Directory: root, OutputDirectory: outputDirectory})
 	require.Error(t, err)
@@ -574,6 +576,7 @@ func TestPackageRefusesAnOutputDirectorySymlinkedIntoTheAddonSubtree(t *testing.
 }

 func TestPackageRemovesAStaleIndexBeforeWritingAnyArchive(t *testing.T) {
+	testsupport.RequirePermissionEnforcement(t)
 	root := writeAddon(t, validConfig, minimalFiles())
 	outputDirectory := t.TempDir()
 	stale := filepath.Join(outputDirectory, packager.IndexFileName)
@@ -669,7 +672,7 @@ func TestPackageRefusesAnOutputDirectorySymlinkedToADescendantOfTheAddonSubtree(
 		"addons/addon/bin/addon_linux.so": "linux",
 	})
 	outputDirectory := filepath.Join(t.TempDir(), "dist")
-	require.NoError(t, os.Symlink(filepath.Join(root, "addons", "addon", "bin"), outputDirectory))
+	testsupport.Symlink(t, filepath.Join(root, "addons", "addon", "bin"), outputDirectory)

 	_, err := packager.Package(packager.Options{Directory: root, OutputDirectory: outputDirectory})
 	require.Error(t, err)
diff --git a/internal/packager/packager_test.go b/internal/packager/packager_test.go
index 6c7c8c4..091c1b6 100644
--- a/internal/packager/packager_test.go
+++ b/internal/packager/packager_test.go
@@ -16,6 +16,7 @@ import (
 	"github.com/cafecito-games/godot-package-manager/internal/output"
 	"github.com/cafecito-games/godot-package-manager/internal/packager"
 	"github.com/cafecito-games/godot-package-manager/internal/slice"
+	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
 )

 // multiPlatformExtension is a synthetic .gdextension covering the shapes the
@@ -397,7 +398,7 @@ version    = "1.2.3"
 	require.NoError(t, err)
 	defer func() { require.NoError(t, reader.Close()) }()
 	require.Len(t, reader.File, 1)
-	require.Equal(t, os.FileMode(0o755), reader.File[0].Mode().Perm())
+	require.Equal(t, testsupport.PackagedExecutableMode(), reader.File[0].Mode().Perm())
 }

 func TestPackagePlacesExtrasInTheNamedSlice(t *testing.T) {
@@ -548,6 +549,7 @@ version    = "1.2.3"
 }

 func TestPackageWritesTheIndexOnlyAfterEveryArchiveExists(t *testing.T) {
+	testsupport.RequirePermissionEnforcement(t)
 	root := writeAddon(t, `
 [package]
 name       = "addon"
diff --git a/internal/packager/tree_test.go b/internal/packager/tree_test.go
index c5095ed..b9f0e70 100644
--- a/internal/packager/tree_test.go
+++ b/internal/packager/tree_test.go
@@ -3,11 +3,13 @@ package packager
 import (
 	"os"
 	"path/filepath"
+	"runtime"
 	"testing"

 	"github.com/stretchr/testify/require"

 	"github.com/cafecito-games/godot-package-manager/internal/output"
+	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
 )

 func TestWalkAddonTreeCollectsRegularFilesInOrder(t *testing.T) {
@@ -20,8 +22,9 @@ func TestWalkAddonTreeCollectsRegularFilesInOrder(t *testing.T) {

 	tree, err := walkAddonTree(root, ".")
 	require.NoError(t, err)
+	defer func() { require.NoError(t, tree.close()) }()
 	require.Equal(t, []string{"bin/library.so", "bin/nested/data.bin", "plugin.gd"}, tree.paths())
-	require.True(t, tree.files[0].executable)
+	require.Equal(t, runtime.GOOS != "windows", tree.files[0].executable, "Windows has no executable bit")
 	require.False(t, tree.files[1].executable)
 }

@@ -29,7 +32,7 @@ func TestWalkAddonTreeRejectsASymlink(t *testing.T) {
 	t.Run("absolute target", func(t *testing.T) {
 		root := t.TempDir()
 		require.NoError(t, os.WriteFile(filepath.Join(root, "plugin.gd"), []byte("a"), 0o644))
-		require.NoError(t, os.Symlink(filepath.Join(root, "plugin.gd"), filepath.Join(root, "alias.gd")))
+		testsupport.Symlink(t, filepath.Join(root, "plugin.gd"), filepath.Join(root, "alias.gd"))

 		_, err := walkAddonTree(root, ".")
 		require.Error(t, err)
@@ -42,7 +45,7 @@ func TestWalkAddonTreeRejectsASymlink(t *testing.T) {
 	t.Run("parent traversal escape", func(t *testing.T) {
 		root := t.TempDir()
 		require.NoError(t, os.WriteFile(filepath.Join(root, "plugin.gd"), []byte("a"), 0o644))
-		require.NoError(t, os.Symlink("../secret", filepath.Join(root, "escape")))
+		testsupport.Symlink(t, "../secret", filepath.Join(root, "escape"))

 		_, err := walkAddonTree(root, ".")
 		require.Error(t, err)
@@ -55,8 +58,8 @@ func TestWalkAddonTreeRejectsASymlink(t *testing.T) {
 		root := t.TempDir()
 		require.NoError(t, os.MkdirAll(filepath.Join(root, "a", "b"), 0o755))
 		require.NoError(t, os.WriteFile(filepath.Join(root, "plugin.gd"), []byte("a"), 0o644))
-		require.NoError(t, os.Symlink("../..", filepath.Join(root, "a", "b", "up")))
-		require.NoError(t, os.Symlink("up/../secret", filepath.Join(root, "a", "b", "escape")))
+		testsupport.Symlink(t, "../..", filepath.Join(root, "a", "b", "up"))
+		testsupport.Symlink(t, "up/../secret", filepath.Join(root, "a", "b", "escape"))

 		_, err := walkAddonTree(root, ".")
 		require.Error(t, err)
@@ -72,10 +75,10 @@ func TestWalkAddonTreeAcceptsContainedRelativeSymlinks(t *testing.T) {
 	require.NoError(t, os.MkdirAll(filepath.Join(frameworkPath, "Versions", "A", "Resources"), 0o755))
 	require.NoError(t, os.WriteFile(filepath.Join(frameworkPath, "Versions", "A", "addon"), []byte("binary"), 0o755))
 	require.NoError(t, os.WriteFile(filepath.Join(frameworkPath, "Versions", "A", "Resources", "Info.plist"), []byte("plist"), 0o644))
-	require.NoError(t, os.Symlink("A", filepath.Join(frameworkPath, "Versions", "Current")))
-	require.NoError(t, os.Symlink("Versions/Current/addon", filepath.Join(frameworkPath, "addon")))
-	require.NoError(t, os.Symlink("Versions/Current/Resources", filepath.Join(frameworkPath, "Resources")))
-	require.NoError(t, os.Symlink("Versions/Current/Headers", filepath.Join(frameworkPath, "Headers")))
+	testsupport.Symlink(t, "A", filepath.Join(frameworkPath, "Versions", "Current"))
+	testsupport.Symlink(t, "Versions/Current/addon", filepath.Join(frameworkPath, "addon"))
+	testsupport.Symlink(t, "Versions/Current/Resources", filepath.Join(frameworkPath, "Resources"))
+	testsupport.Symlink(t, "Versions/Current/Headers", filepath.Join(frameworkPath, "Headers"))

 	tree, err := walkAddonTree(root, ".")
 	require.NoError(t, err)
@@ -112,6 +115,7 @@ func TestAddonTreeResolvesADirectoryBundleToItsFiles(t *testing.T) {

 	tree, err := walkAddonTree(root, ".")
 	require.NoError(t, err)
+	defer func() { require.NoError(t, tree.close()) }()
 	require.Equal(t,
 		[]string{"bin/addon.framework/Info.plist", "bin/addon.framework/Versions/A/addon"},
 		tree.resolve("bin/addon.framework"),
@@ -124,7 +128,7 @@ func TestAddonTreeResolvesADirectoryBundleToItsFiles(t *testing.T) {
 func TestOpenAddonRootRefusesASymlinkedComponent(t *testing.T) {
 	repository := t.TempDir()
 	require.NoError(t, os.MkdirAll(filepath.Join(repository, "real", "addon"), 0o755))
-	require.NoError(t, os.Symlink(filepath.Join(repository, "real"), filepath.Join(repository, "addons")))
+	testsupport.Symlink(t, filepath.Join(repository, "real"), filepath.Join(repository, "addons"))

 	_, err := openAddonRoot(repository, "addons/addon")
 	require.Error(t, err)
diff --git a/internal/source/sliced_failclosed_test.go b/internal/source/sliced_failclosed_test.go
index f5aecd0..e20c62d 100644
--- a/internal/source/sliced_failclosed_test.go
+++ b/internal/source/sliced_failclosed_test.go
@@ -21,6 +21,7 @@ import (
 	"github.com/cafecito-games/godot-package-manager/internal/manifest"
 	"github.com/cafecito-games/godot-package-manager/internal/output"
 	"github.com/cafecito-games/godot-package-manager/internal/slice"
+	"github.com/cafecito-games/godot-package-manager/internal/testsupport"
 )

 // craftedSlice is one slice of a hand-built fixture, for the fail-closed cases a
@@ -169,7 +170,7 @@ func fetchSlicedRelease(
 ) (FetchResult, string, error) {
 	t.Helper()
 	temporaryRoot := t.TempDir()
-	t.Setenv("TMPDIR", temporaryRoot)
+	testsupport.SetTemporaryDirectory(t, temporaryRoot)
 	server := fixture.serveRelease(t)
 	fetcher := &GitHubReleaseFetcher{APIBase: server.URL}
 	if configure != nil {
@@ -222,7 +223,7 @@ func requireTemporaryRootEmpty(t *testing.T, temporaryRoot string) {

 func TestSlicedFetchIndexDownloadFailureIsFatal(t *testing.T) {
 	temporaryRoot := t.TempDir()
-	t.Setenv("TMPDIR", temporaryRoot)
+	testsupport.SetTemporaryDirectory(t, temporaryRoot)
 	mux := http.NewServeMux()
 	mux.HandleFunc("/repos/owner/repo/releases/tags/1.0", func(w http.ResponseWriter, r *http.Request) {
 		_, _ = fmt.Fprintf(w, `{"assets":[{"name":%q,"url":"http://%s/assets/index"}]}`,
@@ -814,7 +815,7 @@ func TestSlicedFetchRejectsManifestArchiveChecksum(t *testing.T) {
 	t.Run("archive", func(t *testing.T) {
 		withHost(t, macOSHost)
 		temporaryRoot := t.TempDir()
-		t.Setenv("TMPDIR", temporaryRoot)
+		testsupport.SetTemporaryDirectory(t, temporaryRoot)
 		fixture := packFixture(t)
 		server := fixture.serveArchiveHost(t)
 		_, err := (&ArchiveFetcher{}).Fetch(context.Background(), manifest.AddonSpec{
```

- [ ] **Step 6: Run everything**

Run: `go test ./... && GOOS=windows go vet ./... && golangci-lint run ./...`
Expected: all packages `ok`, no vet output, `0 issues.`

- [ ] **Step 7: Commit**

```bash
git add internal
git commit -m "test: make the test suite portable to Windows

Claude-Session: https://claude.ai/code/session_012ikkXGFzojcp2KtGLVtjjo"
```

### Task 2: Add the Windows CI job

**Goal:** CI builds, vets, and tests on Windows amd64, and builds for arm64.

**Files:**
- Modify: `.github/workflows/ci.yml` (append a job)
- Modify: `CLAUDE.md` (Architecture list)

**Acceptance Criteria:**
- [ ] A `windows` job builds amd64 and arm64, vets, and tests
- [ ] The existing Linux jobs are unchanged

**Verify:** `prek run check-yaml --files .github/workflows/ci.yml` → `Passed`

**Steps:**

- [ ] **Step 1: Append the job to the end of `.github/workflows/ci.yml`**, inside `jobs:`

```yaml

  windows:
    runs-on: windows-latest
    steps:
      - uses: actions/checkout@v4

      - name: Set up Go
        uses: actions/setup-go@v5
        with:
          go-version-file: go.mod

      - name: Build
        run: go build ./...

      - name: Build for arm64
        env:
          GOARCH: arm64
        run: go build ./...

      - name: Vet
        run: go vet ./...

      # The race detector needs cgo and a C compiler; the Linux job covers it.
      - name: Test
        run: go test ./...
```

- [ ] **Step 2: Describe the helper package in `CLAUDE.md`**, after the `internal/atomicfile` entry

```markdown
- **`internal/testsupport`** — helpers for tests whose setup differs between operating systems
  (symlinks, permission bits, the temporary directory). Only test files import it.
```

- [ ] **Step 3: Check the workflow syntax**

Run: `prek run check-yaml --files .github/workflows/ci.yml`
Expected: `Passed`

- [ ] **Step 4: Commit**

```bash
git add .github/workflows/ci.yml CLAUDE.md
git commit -m "ci: build and test on Windows

Claude-Session: https://claude.ai/code/session_012ikkXGFzojcp2KtGLVtjjo"
```

### Task 3: Run on Windows and resolve what fails

**Goal:** The Windows job passes, and every failure it exposed is fixed or recorded.

**Files:**
- Modify: whichever files the Windows run shows are wrong
- Modify: `docs/superpowers/specs/2026-12-19-windows-support-design.md` (Evidence so far)

**Acceptance Criteria:**
- [ ] The `windows`, `build-and-test`, and `lint` jobs all pass
- [ ] No Windows test skips because symlinks are unavailable
- [ ] Each skip added for a product bug names the spec section that will remove it
- [ ] The spec records what the run found

**Verify:** `gh pr checks --watch` → every check passes

**Steps:**

- [ ] **Step 1: Push and open a draft pull request**

```bash
git push -u origin ci/windows
gh pr create --draft --title "ci: build and test on Windows" --body "Adds a Windows CI job and makes the test suite portable to it. Includes the Windows support design; later pull requests implement the rest of it.

https://claude.ai/code/session_012ikkXGFzojcp2KtGLVtjjo"
```

- [ ] **Step 2: Read the Windows result**

Run: `gh pr checks --watch`, then for a failure:

```bash
gh run view "$(gh run list --branch ci/windows --workflow ci.yml --limit 1 --json databaseId --jq '.[0].databaseId')" --log-failed
```

- [ ] **Step 3: Resolve each failure by its cause**

Find the cause before editing. Then:

| Cause | Action |
| --- | --- |
| The test assumes Unix behavior | Fix the test, using `internal/testsupport` where a helper fits |
| A small product bug, fixable without new behavior | Fix it here with a test that fails without the fix |
| A product bug that a spec section covers | Skip on Windows: `t.Skip("fails on Windows until section 3 of the Windows support design is implemented")`, with the real section number |
| A product bug the spec does not cover | Stop and ask the user where it belongs |

Do not weaken an assertion on other hosts to make Windows pass. Run `go test ./...` locally, commit
each cause separately, push, and return to Step 2 until every check passes.

- [ ] **Step 4: Record the evidence**

In the spec's "Evidence so far", replace the sentence saying nothing has been run on Windows with
what the run showed: which tests failed, why, and which are still skipped. If a finding contradicts
a later section, correct that section too.

- [ ] **Step 5: Commit, push, and mark ready**

```bash
git add docs/superpowers/specs/2026-12-19-windows-support-design.md
git commit -m "docs: record the first Windows test results

Claude-Session: https://claude.ai/code/session_012ikkXGFzojcp2KtGLVtjjo"
git push
gh pr checks --watch
gh pr ready
```

Merging, and making `windows` a required check, are left to the user.
