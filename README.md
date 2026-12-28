<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="website/static/img/wordmark-dark.svg">
  <img src="website/static/img/wordmark-light.svg" alt="gpm, the Godot Package Manager" width="440">
</picture>

### Reproducible addons for Godot projects

Declare your addons once. Get the same `addons/` on every machine.

[![CI](https://github.com/cafecito-games/godot-package-manager/actions/workflows/ci.yml/badge.svg)](https://github.com/cafecito-games/godot-package-manager/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/cafecito-games/godot-package-manager?display_name=tag&sort=semver&color=3E9BE0)](https://github.com/cafecito-games/godot-package-manager/releases/latest)
[![Go version](https://img.shields.io/github/go-mod/go-version/cafecito-games/godot-package-manager?color=3E9BE0)](go.mod)
[![License: MIT](https://img.shields.io/github/license/cafecito-games/godot-package-manager?color=3E9BE0)](LICENSE)

[Quickstart](https://cafecito-games.github.io/godot-package-manager/docs/quickstart) ·
[Documentation](https://cafecito-games.github.io/godot-package-manager/) ·
[Commands](https://cafecito-games.github.io/godot-package-manager/docs/commands) ·
[Releases](https://github.com/cafecito-games/godot-package-manager/releases)

</div>

---

`gpm` installs the addons listed in `addons.toml` and pins exactly what it
installed in `addons.lock`. Commit both files, and teammates and CI get the same
addons you have.

```console
$ gpm assetlib add 2598
added and installed dialogue_engine from AssetLib asset 2598

$ gpm list
[x] dialogue_engine      archive          1.6.0
```

## Why gpm?

- **Same addons everywhere.** Git addons are pinned to a commit, and downloads to
  a SHA-256 checksum.
- **Works with addons as they are.** Install from the Godot Asset Library, a Git
  repository, a GitHub release, or any zip or tar URL.
- **Only the platforms you need.** Addons published as
  [platform slices](https://cafecito-games.github.io/godot-package-manager/docs/slices)
  download just the binaries your project targets.
- **Careful with your project.** Each addon is swapped into place whole, and
  archives that try to write outside their own directory are rejected.
- **Made for CI.** One binary, `--json` output, and a distinct exit code for each
  kind of failure.

## Install

**Homebrew (macOS)**

```bash
brew install --cask cafecito-games/tap/gpm
```

**Go 1.27 or newer**

```bash
go install github.com/cafecito-games/godot-package-manager/cmd/gpm@latest
```

**Windows**

Download the `windows_amd64` or `windows_arm64` zip from the
[releases page](https://github.com/cafecito-games/godot-package-manager/releases/latest),
extract it, and add the folder to your `PATH`. The binary is not code-signed, so
SmartScreen may warn the first time you run it. See the
[installation guide](https://cafecito-games.github.io/godot-package-manager/docs/installation).

**Prebuilt binaries** for macOS and Linux are on the same releases page.

Addons that come from Git also need `git` on your `PATH`.

## Quick start

Run these next to your `project.godot`:

```bash
gpm init        # create addons.toml
gpm assetlib    # browse the Asset Library and pick an addon
git add addons.toml addons.lock
```

On any other machine, or in CI:

```bash
gpm install
```

To move to newer versions, edit `addons.toml` and run `gpm update`.

## The manifest

`gpm add` and `gpm assetlib` write `addons.toml` for you, and it is easy to edit
by hand:

```toml
[addons.dialogue_manager]
source = "git"
url = "https://github.com/nathanhoad/godot_dialogue_manager.git"
version = "v3.4.0"
source_path = "addons/dialogue_manager"

[addons.dialogue_engine]
source = "archive"
url = "https://github.com/Rubonnek/dialogue-engine/releases/download/v1.6.0/dialogue-engine_v1.6.0.zip"
version = "1.6.0"
```

| Source | Fetches |
| --- | --- |
| `git` | A repository at a tag, branch, or commit |
| `github-release` | An asset from a GitHub release, including private repositories |
| `archive` | A zip or tar file from an HTTP(S) URL |

The [manifest reference](https://cafecito-games.github.io/godot-package-manager/docs/manifest)
covers every field, including `exclude` and `install_as`.

## Commands

| Command | What it does |
| --- | --- |
| `gpm init` | Create a starter `addons.toml` |
| `gpm assetlib` | Search the Godot Asset Library and add from it |
| `gpm add` | Add an addon from Git, a GitHub release, or an archive |
| `gpm install` | Install everything in `addons.toml`, honoring `addons.lock` |
| `gpm update [addon...]` | Resolve again and rewrite the pins |
| `gpm list` | Show declared addons and whether they are installed |
| `gpm remove <addon>` | Remove an addon from the manifest, the lock, and disk |
| `gpm package` | Split your own addon into per-platform archives (not on Windows yet) |

Run `gpm <command> --help` for flags.

## Why a bird?

The satin bowerbird collects blue things and arranges them around the bower it
builds from twigs. `gpm` does the same with your addons.

## Contributing

Issues and pull requests are welcome. You need Go 1.27 and
[golangci-lint](https://golangci-lint.run):

```bash
go build ./cmd/gpm
go test ./...
golangci-lint run ./...
```

The [development guide](https://cafecito-games.github.io/godot-package-manager/docs/development)
covers the repository layout and the docs site.

## License

[MIT](LICENSE) © [Cafecito Games](https://www.cafecito.games/)
