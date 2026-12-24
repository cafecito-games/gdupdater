# Project setup

## Contents

- [Install the addon](#install-the-addon)
- [Project settings](#project-settings)
- [Export presets](#export-presets)
- [Release configuration](#release-configuration)
- [Trust root](#trust-root)

## Install the addon

Find the newest release tag that carries `gpm-index.toml`.

```sh
gh release list --repo cafecito-games/gdupdater --limit 5
gh release view <tag> --repo cafecito-games/gdupdater --json assets --jq '.assets[].name'
```

Run `gpm init` only when `addons.toml` is missing. Before adding the addon,
declare the export targets in a `[project]` table in `addons.toml`.

```toml
[project]
platforms = ["linux.x86_64", "windows.x86_64"]
```

Then add the addon with the exact tag, including its leading `v`.
`gpm add` rewrites `addons.toml` and drops its comments.

```sh
gpm add --name gdupdater --source github-release \
  --repo cafecito-games/gdupdater --version '<tag>'
./addons/gdupdater/gdupdater version --json
```

GPM installs the shared scripts, the CLI for the host and a runtime for each
listed platform. A Linux machine that exports for Windows needs both slices.
The slice names are `linux.x86_64`, `windows.x86_64` and `macos.arm64`.

Commit `addons.toml` and `addons.lock`. Add any of these lines that
`.gitignore` lacks.

```gitignore
/addons/gdupdater/
.gpm-state.toml
*.key
```

Without GPM, extract `gdupdater-<version>-manual.zip` from the same release
beside `project.godot` and commit the addon. Never mix files from two
releases. The export stamp, the CLI and the runtimes must share one version.

## Project settings

Edit `project.godot` while the editor is closed. Merge these entries into
the existing sections and keep any entries already there.

```ini
[autoload]

GameUpdater="*res://addons/gdupdater/game_updater.gd"

[editor_plugins]

enabled=PackedStringArray("res://addons/gdupdater/plugin.cfg")

[gdupdater]

enabled=false
enabled.gdupdater_direct=true
```

On Linux, order `GameUpdater` before any autoload that opens URLs or starts
other processes. It protects the launcher's lock from those children.

The plugin entry is required for CI. Its export hook writes
`gdupdater-export.json` beside each opted-in export, including headless
ones, and `prepare` rejects an export without that stamp. If
`editor_plugins/enabled` already lists other plugins, append to the array.

`enabled=false` with the `gdupdater_direct` override keeps the updater off
everywhere except presets that carry the feature.

## Export presets

Edit `export_presets.cfg` while the editor is closed. Keep store builds and
direct downloads in separate presets.

For each **direct-download** preset, append `gdupdater_direct` to
`custom_features`. Values are comma-separated.

For **every** preset, append these patterns to `exclude_filter`. They keep
developer tools out of player builds, and `prepare` refuses an export that
contains them.

```text
addons/gdupdater/editor/*,addons/gdupdater/bin/*,addons/gdupdater/gdupdater,addons/gdupdater/gdupdater.cmd,addons/gdupdater/plugin.cfg
```

Leave the runtime scripts in the export. Each preset needs an entry point
with a stable file name, because the release configuration names it. The
release workflow passes that path to Godot, so `export_path` can stay empty.

Godot writes a `.gd.uid` file beside each of the game's scripts on its first
import. Commit the ones it creates for the game's own scripts.

Local export checks need stock Godot 4.7.2. If `godot --version` reports a
custom build, skip them, say so, and rely on the workflow's `dry_run`.

## Release configuration

Keep release inputs in a directory Godot ignores. Create `release/.gdignore`
as an empty file so nothing in it is imported or exported.

```toml
# release/<game>.toml
game_id = "com.example.mygame"
name = "MyGame"

[channels.stable]
feed = "https://downloads.example.com/mygame/stable/"

[targets.linux-x86_64]
entrypoint = "mygame.x86_64"

[targets.windows-x86_64]
entrypoint = "mygame.exe"
```

| Key | Rule |
| --- | --- |
| `game_id` | Reverse-DNS identity. Permanent. On macOS it equals the bundle identifier. |
| `name` | Folder and launcher name players see. No slashes, not `game`, no leading dot. |
| `icon` | Optional launcher icon, relative to the TOML. |
| `channels.<name>.feed` | Final public HTTPS base with a trailing slash. Permanent once shipped. |
| `targets.<target>.entrypoint` | File name the preset exports, directly inside the export directory. |
| `targets.<target>.publisher` | Optional. Windows certificate SHA-256 or macOS Team ID. Pins the code signer. |

Unknown keys are rejected. Each channel has its own feed URL, repository
and trust root.

## Trust root

The developer creates the feed and its keys once, outside the game
repository. Give them these commands with the paths filled in.

```sh
./addons/gdupdater/gdupdater init \
  --repository ~/mygame-feed/repository --keys ~/mygame-feed/private
mkdir -p release/stable
cp ~/mygame-feed/private/root.json release/stable/root.json
chmod 644 release/stable/root.json
```

`init` needs two empty directories. It writes `root.json` and four 32-byte
key files into the keys directory.

| File | Where it belongs |
| --- | --- |
| `root.json` | Public. Commit it as `release/stable/root.json`. Every build embeds it. |
| `targets.key`, `snapshot.key`, `timestamp.key` | Online keys. CI secrets, plus an offline backup. |
| `root.key` | Offline only. Never in CI or the repository. |

Tell the developer about these limits when handing over the commands.

- The root expires after 365 days, or after the `--root-days` (30 to 1095)
  given to `init` or `rotate-root`. `publish` and `renew` warn
  from 60 days before that date. The developer then renews it offline with
  `gdupdater rotate-root`, as described under
  [root renewal](#root-renewal). An expired root stops every update.
- `rotate-root` keeps the existing keys. Changing to new keys or a hardware
  signer is not supported, so a lost root key means every player reinstalls.
- The CLI's signer keeps one unencrypted key per role. A studio with
  stricter needs should review the
  [trust guidance](https://github.com/cafecito-games/gdupdater/blob/main/docs/publishing.md#hosting-and-trust)
  before the first public release.

To try `prepare --dry-run` before the developer has created the real root,
run `init` yourself in a temporary directory, pass its `root.json` with
`--root` and delete the directory afterwards. Never commit that root.

### Root renewal

This is the developer's work, because it needs `root.key`. Hand over these
commands. They run on the system that holds the offline keys directory,
against a fresh copy of the live feed. With the S3 workflow, export the same
`FEED_S3_*` variables, bucket credentials and `FEED_URL` that CI uses.
`feed.sh fetch` and `push` need the AWS CLI, `jq`, `curl` and GNU coreutils,
so use Linux or a Linux container. `fetch` needs two directories that do
not exist yet.

```sh
release/feed.sh fetch ~/mygame-feed/live ~/mygame-feed/live-state
./addons/gdupdater/gdupdater rotate-root \
  --repository ~/mygame-feed/live --keys ~/mygame-feed/private --dry-run
./addons/gdupdater/gdupdater rotate-root \
  --repository ~/mygame-feed/live --keys ~/mygame-feed/private
release/feed.sh push ~/mygame-feed/live ~/mygame-feed/live-state
cp ~/mygame-feed/private/root.json release/stable/root.json
```

`rotate-root` signs the next root version with the existing root key for
another 365 days, writes `metadata/N.root.json`, replaces `root.json` in the
keys directory and re-signs the online roles. Run it while no release or
renewal workflow is in progress, since `push` refuses to switch a feed
that changed after `fetch`. Commit the new `release/stable/root.json`
afterwards. The publisher in CI refuses an expired root, and later builds
should embed the new one. Installed games reach it through the numbered
roots, which stay in the feed permanently.
