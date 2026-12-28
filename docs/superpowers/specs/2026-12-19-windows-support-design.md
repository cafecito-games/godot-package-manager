# Windows Support

Date: 2026-12-19
Revised: 2026-12-28
Status: approved

## Problem

`gpm` cross-compiles for Windows and already maps Windows hosts to addon slices, but no Windows
binary is released, no test runs on Windows, and several code paths assume Unix filesystem
behavior. A Windows user can build it with `go install` and then hit failures that are hard to
diagnose, or get an addon that differs from what a macOS or Linux machine installs.

## Goals

- Released `gpm.exe` binaries for Windows amd64 and arm64.
- Every command works on Windows without Developer Mode or administrator rights.
- The same manifest and lock install the same file contents on every host, except where a symlink
  is replaced by a copy of its target.
- `gpm package` on Windows either produces a correct archive, or says what may be wrong with it.
- CI runs the test suite on Windows.

## Not included

- **Scoop and winget packages.** Windows users install from the release zip or with `go install`.
  A package manager entry needs its own repository or submission process and is a separate change.
- **Code signing.** The binaries are unsigned, so SmartScreen may warn. The docs say so.
- **arm64 test runs.** CI builds arm64 but runs tests on amd64 only.
- **32-bit Windows.**
- **A command that previews an install.** Useful on every host, so it is a separate feature.

## Evidence so far

Building for both architectures and `go vet` (which type-checks the tests) pass with `GOOS=windows`.
The test suite, once made portable, passes on GitHub's `windows-latest` runner with Go 1.27, symlink
tests included. The tests that provoke failures through permission bits skip there.

That run does not cover a machine without the symlink privilege, files held open by another program,
or names Windows reserves. The behavior described for those still comes from reading this repository
and the Go standard library, so the tests listed below take precedence over this document.

## Design

### 1. Symlinks on install

Creating a symlink on Windows needs Developer Mode or a privilege ordinary users lack. Addons
contain them mainly inside macOS `.framework` bundles.

**Copy fallback.** `symlink.Tree.Materialize` still tries to create links. If Windows refuses
because the privilege is missing (`ERROR_PRIVILEGE_NOT_HELD`), it removes any links it already
created and copies each link's target to the link's path instead. Any other error still fails the
install. All existing containment and cycle validation runs first and is unchanged.

**Only the installer copies.** An archive is extracted to a temporary directory before the installer
copies the addon out of it. When extraction may not create links, the fetcher leaves them out and
returns them in `FetchResult.UncreatedSymlinks`, a map of path to target. Copying during extraction
would have these problems:

- A link outside the installed folder or under an `exclude` path, such as `demo/project -> ..`, would
  use up the budget or fail the install.
- The warnings would name links that are not part of the installed addon.
- A copy would no longer look like a link to the installer, which rejects links in `source_path` and
  links that leave the installed folder. An addon could then install on Windows and fail elsewhere.

Rules for copying:

- It uses the same `os.Root` handle as link creation, so a copy cannot read or write outside the
  addon.
- The path a link leads to is worked out by following every link on the way, so the copy always
  comes from real content. A `..` after a link therefore means the parent of that link's target.
- A link is copied only after every link beneath its target directory. Links it only passes through
  do not affect the order. Requiring them first would reject `A/alias -> ../Current/file` beside
  `Current -> A`, which has a finite copy.
- A link whose target contains the link itself, or a cycle between directories that contain links
  to each other, is an install error because it has no finite copy.
- A link whose target is missing from the installed addon is skipped with a warning.
- Copied files, directories, and bytes count against the existing entry limit and `--max-extract-size`. Without
  this, nested links could expand a small archive without bound.

`Materialize` therefore takes a budget and returns the links it copied and skipped. For an archive
whose links were left out, the fetcher returns what remains in its `extractGuard` as
`FetchResult.CopyBudget`. Otherwise the installer uses a new budget with the same limits, which only
the copies count against, because the size of a Git checkout itself has never been limited.

The installer reports at most two warnings for each addon, one for copied and one for skipped links.
Each gives the number of links and names the first three, since one macOS framework has four or more.

No state schema change is needed. `.gpm-state.toml` is measured from the installed tree, so copies
are recorded as ordinary files.

**Git sources.** Without symlink support, Git for Windows checks out each link as a text file
holding the target path. After checkout, the git fetcher reads `git ls-files -s -z`, finds entries
with mode `120000` that are regular files on disk, and returns them in a new
`FetchResult.PlaceholderSymlinks` map of path to target. The target is read from the file, and a file
over 4096 bytes is a fetch error. The installer treats those paths, and `UncreatedSymlinks`, as
symlinks in `copyTree` and in the checks on `source_path` and an auto-detected `addons/`. Links outside
the installed subtree stay ignored, as today.

An archive or a Git index may spell a path differently from the disk where the filesystem ignores
case. The installer changes each reported path to its spelling on disk, found by file identity, and
then compares exactly. Ignoring case instead would confuse separate files on a filesystem that
distinguishes it. If a link and another entry were checked out to one file, the fetch fails, because
the file may not hold the link's target.

### 2. Git checkout settings

The git fetcher passes these for every command, overriding user configuration:

- `core.autocrlf=false` and `core.eol=lf`, on all hosts. An addon's own `.gitattributes` still
  applies, so a file marked `eol=crlf` is CRLF everywhere.
- An empty `core.attributesFile` and `GIT_ATTR_NOSYSTEM=1`, on all hosts. The user's global and the
  system attributes files can also set line endings.
- `core.longpaths=true`, on Windows only.

This changes results on macOS or Linux only for users who set `core.autocrlf=true`, a non-default
`core.eol`, or attributes of their own.

### 3. Files in use

Renaming or deleting an addon folder can fail while the Godot editor has one of its DLLs open.
Antivirus scanners cause the same errors briefly.

A new `internal/filesystem` package provides `Rename` and `RemoveAll`. On Windows they retry
`ERROR_SHARING_VIOLATION` and `ERROR_ACCESS_DENIED` with backoff for up to two seconds, then return
an error that reads:

> could not replace addons/example: a file in it may be in use. Close the Godot editor and try
> again (*cause*)

On other hosts they call the `os` functions directly. The package imports only the standard
library, so any layer may use it. The callers are the installer swap, backup recovery, `gpm remove`,
and `internal/atomicfile`, which already performs the rename for the manifest, lock, state, index,
and archives. Those save paths need no changes of their own.

The message above is for addon folders. When `atomicfile` gives up, its error names the file it
could not replace and says that another program may have it open.

- If the first rename fails, the installed addon is untouched, as today.
- If the new addon is in place but its `.gpm-backup` cannot be deleted, the install succeeds with a
  warning. Every later `gpm install` retries the cleanup, even when the addon is up to date and nothing
  else has to be done for it, and repeats the warning if it fails.
- If a leftover backup still cannot be deleted when the addon has to be replaced again, the install
  fails and the installed addon is untouched. The backup path must be free for the swap, and a second
  backup path would leave no record of which one to restore after a crash.
- If `gpm remove` fails partway, some files may already be gone. The manifest and lock are not yet
  changed, so running it again after closing the editor finishes the job.

### 4. Names and paths

`ValidateAddonName` covers addon names, `install_as`, and the packager's `name`. On **every** host
it additionally rejects:

- control characters and any of `< > : " | ? *`
- a trailing dot or space
- reserved device names (`CON`, `PRN`, `AUX`, `NUL`, `COM1`-`COM9`, `LPT1`-`LPT9`), in any case
  and with any extension
- names ending in `.gpm-backup` or beginning with `.gpm-staging-`, in any case. The installer uses
  these for its own folders beside the addons: an addon named `dlg.gpm-backup` would be deleted as the
  stale backup of `dlg`.

`source_path` additionally rejects backslashes, a leading `/`, and drive prefixes on every host.

These apply everywhere because `addons.toml` is shared: a name that works only on Linux would break
a teammate on Windows. This is a compatibility break for any project already using such a name; the
error names the offending value.

`Manifest.Validate` also rejects two addons whose install names (`install_as`, or the addon name
without it) are the same when case is ignored, such as `Foo` and `foo`. They share one folder on
Windows and on default macOS volumes, so the second install would replace the first. The error names
both addons. Exact duplicates are rejected by the same check.

Archive entries are checked only on Windows, because an unusual filename inside a third-party addon
is harmless elsewhere. `safeJoin` rejects entries that fail `filepath.IsLocal`, which covers
reserved names and alternate data streams (`file.gd:stream`).

### 5. `gpm package` on Windows

**Executable files.** `gpm-package.toml` gains an optional key:

```toml
[package]
executable = ["bin/helper", "tools/**/*.sh"]
```

Patterns are relative to `addon_path` and use the same syntax and validation as `[package.slices]`.

| `executable` | Result |
| --- | --- |
| Absent | The executable bit on disk decides, as today. Windows adds a warning. |
| Present | The list alone decides, on every host. Files not listed are `0644`. |
| Empty list | No file is executable, and there is no warning. |

Making the list authoritative is what lets Windows and Linux produce the same archive. A pattern
that matches no regular file is a manifest error, since it is probably a typo. Most addons can use
an empty list: Godot loads shared libraries without needing the bit.

Older `gpm` versions reject unknown keys, so an author who adds this needs the new version. People
installing the addon are unaffected.

**Broken symlinks.** On Windows, packaging runs `git ls-files -s -z` in the addon folder. If an
entry recorded as a symlink is a regular file whose content is still the link target, packaging
stops with a manifest error (exit 3) naming the file and explaining how to enable symlinks and
check it out again. A link the author deliberately replaced with real content is accepted. If Git
is missing or the folder is not in a repository, the check is skipped with a warning.

A rename that changes only case can leave the index with another spelling of a file or folder,
including the addon folder. The listing therefore covers the whole repository, and an entry with no
exact match is compared with the file its path opens. The error gives both spellings, because
`git checkout` accepts only the recorded one.

Content that cannot be a link target, because it is empty, is over 4096 bytes, or contains a zero
byte, is accepted too. With `core.symlinks=false`, Git keeps the symlink mode when an author stages a real
file over a link, so the content can match the index without being a placeholder. Git does not
convert line endings in placeholders, so the bytes are compared unchanged. Submodules inside the
addon folder are not checked.

**Paths that cannot be installed.** On every host, packaging warns when a packaged file or folder
has a name Windows cannot use, by the rules in section 4, and when two packaged paths differ only by
case. The sliced fetcher already refuses such a pair on every host when the installed slices contain
both. These are warnings, not errors, because some consumers may be unaffected: those not on
Windows, and those who install only one of the colliding slices. The exception is a pair that is
entirely in `core`. Every project installs `core`, so nobody could install the addon, and packaging
stops with a manifest error (exit 3) before writing anything.

**Line endings.** The packager archives the bytes on disk. The docs recommend a `.gitattributes`
file so every machine checks out the same bytes.

### 6. Shared Git helper

The packager must not depend on the fetcher, and both now run Git. The existing environment
cleanup and hardened command construction move from `internal/source/git.go` into
`internal/gitcommand`, together with the `ls-files` parser.

### 7. Warnings

`verbosef` output appears only with `--verbose`, which is too quiet for "this archive may be
wrong". `AddonResult` and `packager.Result` gain an optional `warnings` list:

- Text mode prints each to stderr as `warning: <addon>: ...`, unless `--quiet` is set.
- JSON mode includes `"warnings": [...]`, omitted when empty.

It carries the copied and skipped links, leftover backups, and the packaging warnings above.
Existing `--verbose` diagnostics do not change. Warnings never change the exit code.

### 8. Release and CI

- `.goreleaser.yaml` adds `windows` to `goos` and packages it as a zip. The Homebrew cask must
  still contain only macOS and Linux, which a local snapshot release confirms.
- `ci.yml` adds a `windows-latest` job that builds, vets, and tests. It omits `-race`, which the
  Linux job covers. Making it a required check is a repository setting you change by hand.
- A root `.gitattributes` uses LF for text and marks `testdata` as `-text`, so fixtures with
  deliberate CRLF or byte-order marks survive checkout.

### 9. Documentation

- `installation.md` and `README.md`: Windows install steps, `PATH`, and the SmartScreen warning.
- `sources.md` and `project-layout.md`: copied symlinks. Because a copied `.framework` no longer
  has its original structure, export macOS and iOS builds from a machine with symlinks enabled.
- `slices.md`: the `executable` key and `.gitattributes` advice.
- `json-output.md`: `warnings`.
- `manifest.md`: the stricter names and paths.
- `troubleshooting.md`: files in use, symlinks, and long paths.

Only `website/docs` changes. Versioned snapshots stay as they are.

## Testing

GitHub's Windows runners can usually create symlinks, so they will not exercise the fallback by
themselves. Package-level variables for link creation and for recognizing the privilege error let
tests force it on every host.

- **Symlinks:** framework layout copied correctly; link inside a linked directory; self-containing
  and mutually containing links rejected; missing target skipped; byte and entry limits enforced;
  other errors not treated as a missing privilege.
- **Git:** LF content with `core.autocrlf=true` or a global attributes file configured; a repository
  checked out with `core.symlinks=false` installs the link targets' content.
- **Files in use:** injected failures cover retry, rollback, and leftover backups. A Windows-only
  test holds a real file open during an install and checks that the old addon survives.
- **Names:** table tests for each rejected form, and for install names that collide exactly or by
  case, run on every host.
- **Packaging:** each row of the `executable` table; a listed file produces the same archive bytes
  whether or not its disk bit is set; unmatched pattern; placeholder symlink rejected; a warning for
  each kind of path that cannot be installed. A package-level variable for the host check lets
  the Windows behavior run on every host.
- **Existing tests:** those using `chmod` to force failures skip on Windows. The one running
  `grep` is rewritten in Go. Tests that write a local repository path into TOML use forward slashes,
  because a backslash starts an escape sequence there. Symlink tests go through a helper that skips when links are
  unavailable locally but fails in CI, so coverage cannot disappear unnoticed.

Before the first Windows release, someone should check on a real Windows machine, without Developer
Mode: install from each source type, update with the Godot editor open, and run the interactive
`add` screens. `gpm package` gets the same check before the third pull request is released.

## Delivery

Three pull requests, each planned separately. What the first one finds may change the other two.

1. **Windows CI.** `.gitattributes`, the Windows CI job, and test fixes. A small product fix needed
   to make an existing test pass belongs here; anything larger moves to the second pull request, and
   its test is skipped on Windows with a reason until then.
2. **Consuming addons.** Sections 1 to 4, 6 and 7, then GoReleaser and the documentation. The
   release configuration is the last change, so no binary ships before the fixes. The docs warn
   against running `gpm package` on Windows.
3. **Packaging addons.** Section 5 and its documentation, which removes that warning.

## Alternatives considered

- **Require Developer Mode.** Simpler, but a Windows user would need a system setting changed to
  install an addon whose symlinks they never use.
- **Skip symlinks on Windows.** Avoids copying, but leaves incomplete addons with no clear failure.
- **Block `gpm package` on Windows.** Safe, but most addons package correctly there.
- **Read executable bits from Git.** Needs no configuration, but misses compiled files, which are
  often not committed.
