<div align="center">

<a href="docs/assets/patchy.svg"><img src="docs/assets/patchy.svg" width="216" height="216" alt="Patchy, GDUpdater’s robotic flying squirrel mascot"></a>

# GDUpdater

**Signed, in-game updates for Godot desktop games.**

[![Linux](https://github.com/cafecito-games/gdupdater/actions/workflows/linux.yml/badge.svg)](https://github.com/cafecito-games/gdupdater/actions/workflows/linux.yml)
[![Windows](https://github.com/cafecito-games/gdupdater/actions/workflows/windows.yml/badge.svg)](https://github.com/cafecito-games/gdupdater/actions/workflows/windows.yml)
[![Apple Silicon](https://github.com/cafecito-games/gdupdater/actions/workflows/macos.yml/badge.svg)](https://github.com/cafecito-games/gdupdater/actions/workflows/macos.yml)
[![MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)

[Install](docs/install.md) · [Editor setup](docs/editor.md) · [Runtime API](docs/runtime.md) · [Publishing](docs/publishing.md) · [Releases](https://github.com/cafecito-games/gdupdater/releases)

</div>

Players download your game once. After that, they can download a new build
while they play and choose **Restart to update** at a safe point. If the new
build exits before it confirms startup, GDUpdater restores the last working
build and suppresses the failed update.

You own the UI and host the files on a [static HTTPS server](docs/hosting.md).
GDUpdater verifies signed metadata with The Update Framework (TUF) and
replaces the complete export, including the engine, PCK, native libraries
and updater helper. It leaves saves and downloaded content in place.
Players can launch offline and need neither Go nor the Godot editor.

## Install

From your game directory, use [GPM](https://github.com/cafecito-games/godot-package-manager)
0.6.0 or newer. Replace `<tag>` with a published
[release tag](https://github.com/cafecito-games/gdupdater/releases), including its `v`.

```sh
gpm init  # Only for projects without addons.toml
gpm add --name gdupdater --source github-release \
  --repo cafecito-games/gdupdater --version '<tag>'
```

GPM installs the shared scripts, the tools for your development machine
and the runtimes for your [export targets](docs/install.md#gpm-installation).
For a manual install, extract `gdupdater-<version>-manual.zip` beside
`project.godot`. [Builds from source](docs/install.md#build-from-source)
and verified CI downloads are also available.

### Install the agent skill

From your game directory, install the [gdupdater skill](skills/gdupdater/SKILL.md)
for your coding agent with the [Skills CLI](https://github.com/vercel-labs/skills).

```sh
npx skills add cafecito-games/gdupdater --skill gdupdater
```

The skill guides agents through project setup, the startup handshake and a
GitHub Actions release. It includes [workflow templates](skills/gdupdater/assets)
that sign with environment secrets and deploy the feed to an S3-compatible
bucket. Install the addon separately using the instructions above.

## Add updates to a game

1. Enable **GDUpdater** in **Project → Project Settings → Plugins**.
2. Open **Project → Tools → GDUpdater**, register the `GameUpdater`
   autoload and select the presets you distribute directly. Keep store
   and package manager builds disabled. Review the changes and reopen
   the editor after applying them.
3. Confirm startup after your first usable screen renders. Connect the
   update signals to your menu. This example checks once after the local
   startup handshake.

```gdscript
extends Control
## Startup screen for a prepared direct-download build.


func _ready() -> void:
	if not GameUpdater.is_enabled():
		return
	GameUpdater.update_available.connect(_offer_update)
	GameUpdater.startup_confirmed.connect(GameUpdater.check_for_updates, CONNECT_ONE_SHOT)
	await RenderingServer.frame_post_draw
	GameUpdater.confirm_startup()


func _offer_update(release: GDUpdateRelease) -> void:
	print("Build %d is available" % release.build)
```

Call `GameUpdater.download()` when the player accepts. After `update_ready`,
recheck that it is safe to restart, save progress and call
`GameUpdater.install_and_restart()`. Quit only after `handoff_ready`.
[Orchard](examples/game/orchard.gd) shows the complete button flow,
including progress, cancellation and recovery.

## Ship a build

Use the [editor panel](docs/editor.md) or [bundled CLI](docs/publishing.md)
to prepare the game, apply platform signatures, package it and publish a
signed feed. Give each build a higher integer even if the display version
stays the same. Distribute the initial archive to new players and
[deploy the feed](docs/hosting.md) for existing installations.

| Tested target | Initial download | Player entry point |
| --- | --- | --- |
| Linux x86-64 | `.tar.gz` | Game executable in the extracted folder |
| Windows x86-64 | `.zip` | Game-named GUI launcher in the extracted folder |
| macOS Apple Silicon | `.zip` | Developer ID signed and notarized `.app` on writable APFS |

On macOS, drag the app itself in Finder to a writable folder such as
`~/Applications` before launch. macOS can run a downloaded app from a
read-only location. See [platform test results](docs/validation.md) and
[offline recovery](docs/recovery.md) for installation limits.

## Try the exported game

The [Orchard sample](examples/game) runs an entire update and rollback on
Linux x86-64 with stock Godot 4.7.2, a local HTTPS feed and disposable
signing keys. Install Go 1.27, GCC and G++, Python 3 with venv and pip,
Xvfb, xauth, Mesa, curl, tar and unzip. From a fresh checkout, install
the pinned [native build dependencies](native/README.md) and tools.

```sh
git submodule update --init godot-cpp
python3 -m venv out/scons
out/scons/bin/python -m pip install --require-hashes -r native/requirements.txt
sh tests/install-linux-tools.sh "$PWD/out/tools"
export PATH="$PWD/out/scons/bin:$PWD/out/tools:$PATH"
export GODOT="$PWD/out/tools/godot"
export XDG_DATA_HOME="$PWD/out/tools/data"
task test:e2e:linux
```

Expect **41 → 42 → 42 offline → 43 → 42**. Build 41 shows an apple,
42 shows a pear, and the test driver makes 43 exit before confirmation.
The game returns to 42 with the original save and launcher intact.

Run `task --list` for development commands, `task check` for the Go and
typed GDScript checks, and `task test:editor` for editor and CLI parity.
Maintainers can [release GDUpdater and its GPM slices](docs/releases.md)
from GitHub Actions.

[MIT License](LICENSE) · Cafecito Games LLC · [Report a security issue](SECURITY.md)
