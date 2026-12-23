---
name: gdupdater
description: Add GDUpdater's signed in-game updates to a Godot 4 desktop game and ship them from GitHub Actions. Use when installing or configuring the gdupdater addon, wiring the GameUpdater autoload or its signals, choosing which export presets update themselves, writing the release TOML, running gdupdater prepare, package, publish, renew, rotate-root or verify, adding a release or feed renewal workflow, storing feed signing keys as CI secrets, or debugging an expired, untrusted or rolled-back update.
---

# GDUpdater for Godot games

GDUpdater replaces a whole exported game with a newer signed build and rolls
back if the new build fails to start. The game owns the UI. A static HTTPS
server hosts the feed. Supported targets are `linux-x86_64`, `windows-x86_64`
and `macos-arm64` with stock Godot 4.7.2.

This skill supplies instructions and templates. The addon and its CLI come
from a [GDUpdater release](https://github.com/cafecito-games/gdupdater/releases)
through [GPM](https://github.com/cafecito-games/godot-package-manager) 0.6.0
or newer. Work from the directory that contains `project.godot`.

## Order of work

Each step depends on the one before it. Read the guide for a step before
starting it.

| Step | Guide | Done when |
| --- | --- | --- |
| 1. Install the addon and configure the project | [Project setup](references/project-setup.md) | `./addons/gdupdater/gdupdater version --json` reports the pinned release |
| 2. Confirm startup and offer updates in the game | [Runtime integration](references/runtime-integration.md) | The first usable screen calls `confirm_startup()` and handles every signal it connects |
| 3. Describe the release and create its trust root | [Project setup](references/project-setup.md#release-configuration) | `gdupdater prepare --dry-run` accepts a fresh export |
| 4. Ship from GitHub Actions | [GitHub Actions](references/github-actions.md) | A `dry_run` release passes and the renewal workflow has run once |

Renewing the root before its yearly expiry is covered under
[root renewal](references/project-setup.md#root-renewal). For a task outside
these steps, such as macOS signing, changing to new signing keys or
recovering a broken installation, use the
[GDUpdater documentation](https://github.com/cafecito-games/gdupdater/tree/main/docs).

## Work the developer must do

Hand these to the developer with the exact commands from the guides. Finish
everything else first and list them at the end.

- **Create the signing keys.** `gdupdater init` writes private keys. Run it
  yourself only for a disposable test feed. Production keys created in an
  agent session pass through its working directory and transcript.
- **Store secrets and bucket credentials** in the GitHub environment.
- **Renew the root every year.** `gdupdater rotate-root` needs the offline
  `root.key`. The CLI warns from 60 days before the root expires.
- **Open the project in the Godot editor once** to check the placement of
  the update controls.

If the releases page has no tag carrying `gpm-index.toml`, the addon cannot
be installed yet. Complete the remaining configuration, say so plainly and
leave the `gpm add` command for the developer.

## Rules that are easy to get wrong

- **Only direct-download presets update themselves.** Add the
  `gdupdater_direct` feature to those presets alone. Steam, itch.io app and
  package-manager builds are updated by their store and must stay disabled.
- **Confirm startup after the first usable frame, never before.** A build
  that exits before `confirm_startup()` is rolled back. Calling it early
  turns off the protection. Calling it behind a login or a network request
  rolls back healthy builds when the player is offline.
- **Confirm before checking.** On the first launch of a new build every
  other call fails with `busy` until startup is confirmed. Start the first
  check from `startup_confirmed`.
- **Quit only on `handoff_ready`.** Quitting straight after
  `install_and_restart()` can end the game before the switch is armed.
- **A build number is used once.** It must rise with every release on a
  channel, including a fix that restores older content. The display version
  may repeat.
- **The minimum build is sticky.** `publish` without `--minimum-build` keeps
  the minimum already published for each target. It refuses a lower value
  unless `--allow-lower-minimum` is given.
- **The feed URL is permanent.** It is embedded in every build with a
  trailing slash. Changing it strands installed players.
- **The feed expires without renewal.** The signed timestamp lasts 24 hours.
  A game that ships updates needs the scheduled renewal workflow from the
  first release.
- **Never delete or overwrite feed objects.** No `aws s3 sync --delete`, no
  restoring an older `timestamp.json`. Fix a bad release with a higher build.
- **Keep the root key out of CI.** Publishing and renewal need `root.json`
  and the three online keys only.

## Check the result

```sh
./addons/gdupdater/gdupdater version --json
./addons/gdupdater/gdupdater prepare --dry-run --config release/<game>.toml \
  --target linux-x86_64 --channel stable --root release/stable/root.json \
  --version 1.0.0 --build 1 --input <fresh export dir> --output <new dir>
./addons/gdupdater/gdupdater verify --repository <feed URL> --root release/stable/root.json
```

Every command accepts `--json` and exits 0 on success, 1 on failure and 2 on
a usage error. State which of these checks ran and which could not.
