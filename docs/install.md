# Install GDUpdater

Use a single release for the Godot addon, editor CLI and target runtimes.
Choose a tag on [GitHub Releases](https://github.com/cafecito-games/gdupdater/releases)
that has a `gpm-index.toml` and a manual ZIP. If you are testing an
unreleased commit, [download its CI build or build it locally](#build-from-source).
The GitHub source archive omits compiled tools.

## GPM installation

Use [GPM](https://github.com/cafecito-games/godot-package-manager) 0.6.0 or
newer. From the directory containing `project.godot`, run `gpm init` if
you have no `addons.toml`. Replace `<tag>` with the exact published tag,
including the leading `v`.

```sh
gpm add --name gdupdater --source github-release \
  --repo cafecito-games/gdupdater --version '<tag>'
```

GPM discovers `gpm-index.toml` on the release. It installs the core scripts
and the tools for your host automatically. It also installs runtimes for
the platforms in your project manifest. For example, a Linux developer
exporting for Windows needs both the Linux and Windows slices.

To specify GDUpdater’s targets independently of the rest of the project,
use this entry in `addons.toml`. Replace `<tag>`, remove any unneeded
platforms and run `gpm install`.

```toml
[addons.gdupdater]
source = "github-release"
repo = "cafecito-games/gdupdater"
version = "<tag>"
platforms = ["linux.x86_64", "windows.x86_64", "macos.arm64"]
```

Commit `addons.toml` and `addons.lock`. Keep `.gpm-state.toml` local. Run
`gpm install` in CI. When changing pins, run `gpm update gdupdater` and
review the lockfile.

| Machine | GPM slice | Directory under `addons/gdupdater/bin/` |
| --- | --- | --- |
| Linux x86-64 | `linux.x86_64` | `linux-x86_64/` |
| Windows x86-64 | `windows.x86_64` | `windows-x86_64/` |
| Apple Silicon | `macos.arm64` | `macos-arm64/` |

## Manual installation

Download `gdupdater-<version>-manual.zip` from the same release as
`SHA256SUMS`. Filenames omit the leading `v`. [Verify the download](#verify-downloads)
and extract the archive beside `project.godot`. It contains the addon
and all three platform directories. Preserve Unix execute permissions
and replace older installs as a unit.

Run `./addons/gdupdater/gdupdater version --json` on Linux or macOS, or
`addons\gdupdater\gdupdater.cmd version --json` on Windows. Check that the
reported host and version match the distribution.

[Enable the plugin](editor.md) or use [headless publishing](publishing.md).
Keep the wrappers and `bin/` out of player exports. The prepare step adds
the matching runtime to each game.

## Verify downloads

Use GitHub CLI to verify the provenance of the checksum manifest. Check
the source commit against the tag you selected. From a directory containing
the manifest and the manual ZIP, run the following on Linux.

```sh
gh attestation verify SHA256SUMS --repo cafecito-games/gdupdater
grep -- '-manual.zip$' SHA256SUMS | sha256sum --check --strict
```

With all nine assets present, use `sha256sum --check --strict SHA256SUMS`.
On macOS use `shasum -a 256 -c` in place of `sha256sum --check --strict`.
Build provenance covers GDUpdater’s tools. Game publishers authenticate
their initial game downloads and control their own TUF repositories.

## Build from source

For a prebuilt development snapshot, open a passing
[Linux main run](https://github.com/cafecito-games/gdupdater/actions/workflows/linux.yml)
and download `gdupdater-<commit>`. Extract it and verify the manifest
against that commit. Choose a normal main push for an attested snapshot.

For a local build, use Linux x86-64 with Go 1.27, Task 3 and GPM 0.6.0.
Follow the [Linux setup](../README.md#try-the-exported-game) first.
It initializes the pinned godot-cpp submodule and installs SCons for the
[native extension](../native/README.md). The distribution tests also use the
stock Godot 4.7.2 editor and export template. Prebuilt addons include the
compiled runtime, so game developers need no C++ tools.

```sh
task dist
task test:dist
cd dist/0.1.0-dev
sha256sum --check --strict SHA256SUMS
```

Move an earlier build aside before rebuilding. Standalone Linux and Mac
executables may need `chmod +x` after verification.

## Mirror a release

Serve the index, all four slice ZIPs and the manual ZIP side by side.
Keep their original names and bytes. Configure the mirror in `addons.toml`
using its actual HTTPS URLs.

```toml
[addons.gdupdater]
source = "archive"
url = "https://downloads.example.org/gdupdater/0.1.0/gdupdater-0.1.0-manual.zip"
index = "https://downloads.example.org/gdupdater/0.1.0/gpm-index.toml"
```
