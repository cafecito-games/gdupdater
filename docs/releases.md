# Release GDUpdater

Maintainers use the [Release workflow](https://github.com/cafecito-games/gdupdater/actions/workflows/release.yml)
to ship the addon and tools. Game developers use [publishing](publishing.md)
to ship builds of their own games.

## Pick a version

Open **Actions → Release → Run workflow**. Select `main` and choose the
component to increment. The workflow uses the highest stable
`vMAJOR.MINOR.PATCH` tag, comparing the components numerically. It starts at
`v0.0.0` when no stable tags exist.

| Bump | First release | After v1.7.12 |
| --- | --- | --- |
| patch | v0.0.1 | v1.7.13 |
| minor | v0.1.0 | v1.8.0 |
| major | v1.0.0 | v2.0.0 |

Check **dry_run** for a rehearsal. To publish, run the workflow
with **dry_run** unchecked. The default is to publish. A dry run still
builds the downloads, runs the platform checks and verifies the asset set.
It skips the attestation, tag and release. The selected version appears in
the workflow summary. A later run recalculates the version from current tags.

```sh
# Rehearse a minor release on GitHub
gh workflow run release.yml --ref main -f bump=minor -f dry_run=true
```

## What gets published

The workflow sets the version in disposable checkouts of the same commit.
It updates the Go tools, Godot runtime, editor plugin and GPM package
metadata together. The source branch retains its development version.
Download the release assets for the versioned binaries.

- `gpm-index.toml` and four ZIPs for `core`, `linux.x86_64`,
  `windows.x86_64` and `macos.arm64`
- `gdupdater-<version>-manual.zip` with all three targets
- Three standalone publisher CLIs for Linux, Windows and macOS
- `SHA256SUMS` for the nine downloads

The native workflows test the stamped checkouts on Linux, Windows and
Apple Silicon. Linux runs the editor and distribution checks, including
a real GPM install. Each slice must match the file name, size and SHA-256
digest in the index. The protected [Orchard signing job](macos-signing.md)
runs separately. Releasing GDUpdater does not use game signing keys or
submit anything to Apple.

The release tags the commit on `main` when you started the run. Later
pushes to `main` do not interrupt the run or change what it ships. If the
set of `v*` tag names changes during testing, the workflow stops. Start a
new run to recalculate the version.

For a public run, CI attests the tested assets and rechecks their manifest.
It passes the tested commit and all ten files to
[GitHub CLI](https://cli.github.com/manual/gh_release_create), which stages
the assets in a draft before publishing. If upload fails, inspect drafts
and tags before starting a new run. Never replace a published slice under
an existing version.

## Rehearse locally

Use the [Linux toolchain](../README.md#try-the-exported-game) with absolute
paths. Refresh tags, calculate the version, then run the Linux release checks
on a temporary copy of committed HEAD.

```sh
git fetch origin --tags
task release:version BUMP=minor
task release:check BUMP=minor
```

The rehearsal leaves the verified downloads under `dist/<version>/`.
Move existing output aside before repeating the same version. It makes
no commit, tag, upload or change to the source checkout.
