# Releasing from Godot

Install the complete GDUpdater addon at `res://addons/gdupdater/`. Open
**Project → Project Settings → Plugins**, enable **GDUpdater**, then open
**Project → Tools → GDUpdater**. The editor checks the bundled CLI when
you open the panel. Opening a project, running the game and exporting
never start a release command.

## Set up direct downloads

1. Create the desktop presets in **Project → Export**. Give store builds
   and direct downloads separate presets.
2. On **Project**, choose **Register GameUpdater as a singleton** if needed.
   An existing registration is preserved. Resolve a conflicting name or
   duplicate script in **Project Settings → Globals → Autoload**.
3. Select only the direct-download presets. Choose **Review project changes**,
   inspect the proposed settings and apply them. If the project changed
   during review, inspect the refreshed selections and try again.
4. **Reopen the editor after changing presets**, before editing presets or
   exporting. Godot 4.7.2 exposes custom features as read-only in the
   editor scripting API. The panel saves the reviewed changes to
   `export_presets.cfg` with Godot's ConfigFile writer. Reopening loads
   those changes into Godot's export dialog. Review the diff in version
   control as Godot may normalize formatting and remove comments.

Export the game normally to a new directory outside the project. The
plugin writes `gdupdater-export.json` beside the executable or app for
opted-in presets, including headless exports. Disabling the plugin removes
the panel, menu and export hook. The reviewed project settings and autoload
remain in place. See [integrating a game](runtime.md) for the startup
handshake and runtime API.

## Prepare a build

Use the **Prepare** tab. Select the release TOML used by CI, the fresh
export directory and the **public** `root.json` for the channel. Choose
the target and enter the channel, increasing build number, display version
and new output directories. Relative paths start at the project directory.
Keep all release inputs and outputs outside your game's exported resources.

Choose **Validate and preview**. Review the CLI's dry run, including the
game identity, feed and output path. Choose **Prepare** to revalidate
and write the prepared copy with the native runtime. Before **Package**,
complete any Windows signing or macOS signing, notarization and stapling
on that copy. Follow the [platform instructions](publishing.md), including
the macOS signing requirements. Review the initial archive, update payload
and `record.json`. You can hand the package directory to CI at this point.

## Publish and verify

To publish locally, initialize the channel's repository and signing setup
outside Godot. Set `GDUPDATER_KEYS_DIR` to the absolute signing directory
before launching the editor. Keep private keys out of the project, panel
and command line. Use CI instead if the editor environment should have no
access to signing credentials.

On **Publish and verify**, choose the local repository and minimum build.
Leave the minimum empty to keep the one already published for the target.
The CLI refuses to lower it without `--allow-lower-minimum`, which the
panel does not pass.
Choose **Preview publication**, then **Review and publish**. Confirm the
destination, channel, target, build, minimum build and digest. The panel
repeats the dry run before writing. Changed inputs require a fresh preview.
Closing the panel leaves a publication in progress running. Keep the editor
open until the CLI completes.

Choose **Verify** to check the local repository with the public root from
**Prepare**. [Deploy separately](publishing.md#hosting-and-trust), then
enter the public HTTPS feed URL and verify again. Use **Copy CI command**
to copy the last release command for a shell in the project directory.
The wrapper uses the pinned tool and reads signing configuration from the
environment. Adjust absolute paths for the CI machine.

## Repair missing tools

The panel runs `res://addons/gdupdater/bin/<host>/gdupdater` (with
`.exe` on Windows) directly by absolute path. It checks `version --json`
against `plugin.cfg` and the host before each operation. A global CLI
on PATH is ignored. If the check fails, reinstall the matching addon
bundle including the indicated host directory, restore executable
permissions and reopen the panel. Cross-exports also require the
[matching target runtime](publishing.md#preparing-for-a-different-platform).
Setup, game editing and ordinary exports remain available without a CLI.

## Manual workflow without the plugin

Merge these entries into `project.godot` while the editor is closed.
Keep any existing registration of the same singleton.

```ini
[autoload]
GameUpdater="*res://addons/gdupdater/game_updater.gd"

[gdupdater]
enabled=false
enabled.gdupdater_direct=true
```

Add `gdupdater_direct` to **Custom Features** on each direct-download
preset. For every preset, retain the runtime scripts and append these
patterns to the export exclusion filter.

```text
addons/gdupdater/editor/*,addons/gdupdater/bin/*,addons/gdupdater/gdupdater,addons/gdupdater/gdupdater.cmd,addons/gdupdater/plugin.cfg
```

After each direct export, create a sibling `gdupdater-export.json` in the
fresh export directory. Use the installed version from `plugin.cfg`, the
actual preset name and its target (`linux-x86_64`, `windows-x86_64` or
`macos-arm64`). For example, Orchard's Linux export uses this stamp.

```json
{"version":"0.1.0-dev","preset":"Linux","target":"linux-x86_64"}
```

Keep the stamp outside the PCK and app bundle. Use
[the publisher CLI](publishing.md) to prepare and package the export.
Distribute the generated initial archive. The stamp and developer tools
stay on the publishing machine.
