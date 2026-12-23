# Install GDUpdater

Use one version for the addon scripts, the publishing CLI and every target
runtime. This is a development preview. Test in a disposable project before
integrating a production game. The source checkout omits compiled tools.

## Build the preview

On Linux x86-64 install Go 1.26, Task 3 and Cafecito Games GPM 0.6.0.
The [development toolchain](../README.md) includes GPM and the stock engine.
Run these commands in a fresh checkout.

```sh
task dist
task test:dist
cd dist/0.1.0-dev
sha256sum -c SHA256SUMS
```

The output directory must be absent before the build. Move an earlier build
aside before rebuilding. GPM reads a temporary copy of the addon with
matching binaries. The manual archive contains all supported tool layouts.
Each standalone CLI has the same bytes as the matching bundled copy.
Standalone Linux and Mac downloads may need `chmod +x` after verification.

The main branch workflow also produces a preview artifact named
`gdupdater-<commit>`. Choose a passing commit and verify the provenance
of its manifest independently before checking the files it lists.

```sh
gh attestation verify SHA256SUMS --repo cafecito-games/gdupdater
sha256sum --check --strict SHA256SUMS
```

Confirm the attested workflow and commit match the build you selected.
A checksum file from an untrusted download site cannot authenticate itself.
Build provenance applies to GDUpdater's tools. The game publisher separately
authenticates the first download and controls its own TUF repository.

## Manual installation

Extract `gdupdater-0.1.0-dev-manual.zip` in the directory containing
`project.godot`. Preserve Unix execute permissions. Replace an existing
installation as a unit, keeping any local changes separately. Test with
`./addons/gdupdater/gdupdater version --json` on Linux or macOS, or
`addons\gdupdater\gdupdater.cmd version --json` on Windows.

## GPM installation

For a release, serve `gpm-index.toml` and the four slice ZIPs side by side.
The [distribution test](../packaging/install_test.go) installs from an isolated
local copy. For your own HTTPS mirror, put this in a fresh project's
`addons.toml` after replacing the example URLs. Keep only the platforms
you intend to build.

```toml
[project]
platforms = ["linux.x86_64", "windows.x86_64", "macos.arm64"]

[addons.gdupdater]
source = "archive"
url = "https://downloads.example.org/gdupdater/0.1.0-dev/gdupdater-0.1.0-dev-manual.zip"
index = "https://downloads.example.org/gdupdater/0.1.0-dev/gpm-index.toml"
```

Run `gpm install`. Commit the manifest and generated `addons.lock` to the
game's repository. Keep `.gpm-state.toml` local. Use `gpm update gdupdater`
when changing pins and review the lockfile. Do not edit its digests manually.
GPM also selects the host platform automatically. A release on GitHub can
carry the same index and archives next to each other. Only use the
`github-release` source with a published tag that actually carries the index.

| Machine | GPM platform | Tool directory under `addons/gdupdater/bin/` |
| --- | --- | --- |
| Linux x86-64 | `linux.x86_64` | `linux-x86_64/` |
| Windows x86-64 | `windows.x86_64` | `windows-x86_64/` |
| macOS Apple Silicon | `macos.arm64` | `macos-arm64/` |

The native tools never download replacement binaries. If the editor reports
a version mismatch, reinstall the complete addon and required slices.
Keep the wrappers and `bin/` out of game exports. Only the matching
runtime enters the prepared game. Continue with the [editor guide](editor.md)
or [headless publishing](publishing.md).
