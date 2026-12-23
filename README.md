# GDUpdater

GDUpdater lets a directly distributed Godot game check a signed HTTPS feed,
download a complete build and restart at a safe point chosen by the game.
The player starts the same executable after every update. An unsuccessful
trial leaves the previous game selected.

**Development preview.** A stock Linux x86-64 GUI export has completed a
signed upgrade, offline reopen and rollback. Windows and Apple Silicon have
separate native test probes. Neither is a supported distribution target yet.
Keep signing credentials and production feeds away from the test fixtures.

## Run the Linux demonstration

Use Linux x86-64 with Go 1.26, Task 3, stock Godot 4.7.2 and its matching
Linux release template, Cafecito Games gdkit 0.17, Xvfb, xauth, Mesa and tar.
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
- `out/bin/gdupdater --help` lists publisher commands. Use `--json` for automation.

The [Orchard sample](examples/game) links to the canonical [addon](addons/gdupdater).
The updater treats the export's PCK and libraries as opaque files.
The [example configuration](orchard.toml) uses a placeholder HTTPS feed.

Read the [integration guide and API](docs/runtime.md), [publisher
instructions](docs/publishing.md) and [native test evidence](docs/validation.md).

Licensed under the [MIT License](LICENSE) by Cafecito Games LLC.
