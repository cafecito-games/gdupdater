<p align="center">
  <a href="docs/assets/patchy.svg"><img src="docs/assets/patchy.svg" width="192" height="192" alt="Patchy, GDUpdater’s robotic flying squirrel mascot, gliding with a game controller"></a>
</p>

<h1 align="center">GDUpdater</h1>

GDUpdater lets a directly distributed Godot game check a signed HTTPS feed,
download a complete build and restart at a safe point chosen by the game.
The player starts the same executable after every update. An unsuccessful
trial leaves the previous game selected.

**Development preview for Godot 4.7.2.** The publisher signs releases
with The Update Framework (TUF). The player needs neither Go nor the
Godot editor. Keep production signing credentials away from the fixtures.

| Target | Format | Verified behavior |
| --- | --- | --- |
| Linux x86-64 | Folder in a tar.gz | Signed update, offline reopen and rollback with embedded and external PCKs |
| Windows x86-64 | Folder in a ZIP | Signed GUI update, native DLL replacement and rollback from a Unicode path |
| macOS arm64 | Application bundle in a ZIP | Developer ID, notarization, Gatekeeper launch, in-game update, automatic rollback and offline restore on APFS |

On macOS, drag the extracted app in Finder to a writable folder such as
`~/Applications` before the first launch. If macOS launched the app from a
read-only location, quit the game, move it in Finder and reopen it.

[Install with GPM or manually](docs/install.md) · [Configure the editor](docs/editor.md) ·
[Integrate the runtime](docs/runtime.md) · [Publish](docs/publishing.md) ·
[Host a feed](docs/hosting.md) · [Recover offline](docs/recovery.md)

## Run the Linux demonstration

Use Linux x86-64 with Go 1.26, Task 3, stock Godot 4.7.2 and its matching
Linux release template, Cafecito Games gdkit 0.17, GCC, Xvfb, xauth, Mesa and tar.
The optional installer below uses curl and unzip and puts pinned tools in a
new local directory. It leaves other Godot installations alone.

```sh
mkdir -p out
sh tests/install-linux-tools.sh "$PWD/out/tools"
export PATH="$PWD/out/tools:$PATH"
export GODOT="$PWD/out/tools/godot"
export XDG_DATA_HOME="$PWD/out/tools/data"

task check
task test:e2e:linux
```

The second command runs the exported game under Xvfb, using local HTTPS,
per-run TUF keys, isolated player data and a moved installation. Expect
**41 → 42 → 42 → 43 → 42**. The middle 42 is an offline reopen. The test
also rejects a different root, corrupted download and changed staged archive,
cancels an active transfer, and verifies the original save and launcher.
On failure, inspect the test output and `out/e2e-linux-failure.log`.

## Work on the project

- `task build` puts the CLI, supervisor and offline launcher in `out/bin`.
- `task test`, `task race` and `task vet` check the Go code.
- `task godot` checks strict GDScript, licensing, runtime and export behavior.
- `task format` runs gofmt and gdkit's managed header and formatting commands.
- `task test:editor` compares a real editor release to the headless CLI.
- `task dist` builds all desktop tools, checksums, the manual archive and
  GPM 0.6.0 slices on Linux. `task test:dist` installs them and runs Beacon,
  a separate game that uses a required update on a preview channel.
- `out/bin/gdupdater --help` lists publisher commands. Use `--json` for automation.

**[Orchard](examples/game)** is the tiny Godot game that exercises the
[addon](addons/gdupdater). It shows an apple in build 41 and a pear in
build 42, even though the version label stays the same. Only the test
exports contain the driver that makes build 43 exit before confirmation.
The updater treats the export's PCK and libraries as opaque files.
The [example configuration](orchard.toml) uses a placeholder HTTPS feed.

See [native test evidence and limitations](docs/validation.md) and
[private security reporting](SECURITY.md).

Licensed under the [MIT License](LICENSE) by Cafecito Games LLC.
