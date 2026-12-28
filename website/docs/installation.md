---
title: Installation
description: Install the gpm CLI.
---

# Installation

`gpm` is distributed as a single Go binary. It also shells out to the system
`git` binary for Git sources, so keep `git` on `PATH`.

## Homebrew

On macOS:

```bash
brew install --cask cafecito-games/tap/gpm
```

If a new release is not visible yet, refresh the tap:

```bash
brew untap cafecito-games/tap
brew tap cafecito-games/tap
brew install --cask cafecito-games/tap/gpm
```

Verify:

```bash
gpm --version
```

## Windows

Download the zip for your processor from the
[releases page](https://github.com/cafecito-games/godot-package-manager/releases/latest):

| Processor | File |
| --- | --- |
| Intel or AMD, 64-bit | `gpm_<version>_windows_amd64.zip` |
| ARM, 64-bit | `gpm_<version>_windows_arm64.zip` |

Extract it to a folder you will keep, from PowerShell:

```powershell
Expand-Archive -Path .\gpm_<version>_windows_amd64.zip -DestinationPath "$env:LOCALAPPDATA\Programs\gpm" -Force
```

Then add that folder to `PATH`:

1. Open the Start menu and search for "Edit environment variables for your
   account".
2. Select `Path` under your user variables and choose **Edit**.
3. Choose **New** and enter `%LOCALAPPDATA%\Programs\gpm`.
4. Save, then open a new terminal.

Verify:

```powershell
gpm --version
```

To upgrade, extract the newer zip over the same folder.

`gpm` does not need administrator rights or Developer Mode. Without Developer
Mode, symbolic links inside addons are installed as copies. See
[Symbolic Links](sources.md#symbolic-links).

:::warning

Do not run `gpm package` on Windows yet. The archives it writes there may be
wrong. Package addons on macOS or Linux.

:::

### SmartScreen Warning

The Windows binary is not code-signed, so Microsoft Defender SmartScreen may
block it the first time it runs. First check that the zip matches its entry in
`checksums.txt` on the releases page:

```powershell
Get-FileHash .\gpm_<version>_windows_amd64.zip -Algorithm SHA256
```

If the hashes match, choose **More info**, then **Run anyway**. You can also
clear the download mark from PowerShell:

```powershell
Unblock-File "$env:LOCALAPPDATA\Programs\gpm\gpm.exe"
```

## Go Install

Requires Go 1.27 or newer:

```bash
go install github.com/cafecito-games/godot-package-manager/cmd/gpm@latest
```

Go installs the binary into `$GOPATH/bin`. Add that directory to `PATH` if
needed:

```bash
export PATH="$(go env GOPATH)/bin:$PATH"
which gpm
```

On Windows, the Go installer normally adds `%USERPROFILE%\go\bin` to `PATH`.
Check from PowerShell:

```powershell
Get-Command gpm
```

## Build From A Checkout

```bash
git clone https://github.com/cafecito-games/godot-package-manager
cd godot-package-manager
go build ./cmd/gpm
```

The local binary is written to the current directory as `gpm`, or `gpm.exe` on
Windows.

## Required Tools By Source

| Workflow | Required tools |
| --- | --- |
| Git source | `gpm`, `git` |
| GitHub release source | `gpm`, network access to the GitHub API |
| Archive source | `gpm`, network access to the archive URL |
| Repository development | Go 1.27+, golangci-lint for local linting |
