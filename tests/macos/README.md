# Apple Silicon exchange probe

Use a Mac with a desktop session, Go 1.27, Task and Xcode. The exchange
primitive requires canonical paths on writable local APFS. It refuses
read-only volumes, Downloads, known AppTranslocation locations and symlinks.
These heuristics cannot positively identify every translocation.

Run `go test -v ./internal/macbundle` for disposable directory exchanges,
invalid locations and unsigned app rejection. This needs no signing identity.

## Signed test handoff
See [CI signing and Bóveda provisioning](../../docs/macos-signing.md) for the protected workflow.

1. Produce the two fixtures with `sh tests/macos/export.sh "$PWD/out/mac"`
   using the stock 4.7.2 editor and matching macOS template. The unsigned
   fixtures can also be exported on Linux. Transfer both complete .app
   directories preserving executable bits and the bundle structure. Stock
   templates supply a universal executable with an arm64 slice. For a thin
   build, run `lipo -thin arm64` on a fresh copy of each game executable,
   replacing the unsigned executable before any signing step.
2. On an authorized signing Mac, sign any nested code first, then sign each
   Orchard.app with a Developer ID Application identity, hardened runtime
   and a secure timestamp. Verify the identity and bundle seal. Archive each
   with `ditto -c -k --keepParent`. Submit each archive with
   `xcrun notarytool submit` using an existing Keychain profile and wait for
   acceptance. Staple each app and validate with `xcrun stapler validate`.
   Recreate the final ZIPs with the stapled apps. Never commit credentials.
3. Download both ZIPs through the actual distribution path with a browser,
   expand them in Finder and move the downloaded apps into separate folders
   named 41 and 42 under a disposable test folder. Retain quarantine.
   Inspect the signatures and confirm the expected team and bundle ID
   `org.example.gdupdater.OrchardTrial`. Do not disable system policy.
4. Set `GDUPDATER_MAC_FIXTURES` to that test folder and
   `GDUPDATER_TEAM_ID` to the expected publisher's team. Run
   `task test:trial:macos`. Observe normal Gatekeeper prompts. The test uses
   its own copies, validates sealed code and stapling and uses Launch Services
   to render 41. It interrupts a child immediately after exchanging bundles,
   validates both sides, runs broken 42, restores the old app and renders 41.
5. Record the macOS version, CPU, launch results, Gatekeeper observations,
   original app location and any recovery needed. Redact local identities.

The signed probe has no network update path. It cannot substitute for a full
signed game upgrade, crash before addon initialization, and an offline repair
test with a retained signed backup. A failed exchange with ErrExchanged
requires checking both paths before deciding which app is active. Never
blindly repeat a swap after a sync failure.

## Signed Orchard update and rollback

This separate acceptance test uses the production agent, signed TUF metadata,
a fresh HTTPS server on `127.0.0.1:45141` and three real Godot exports.
Use a disposable desktop account on Apple Silicon with a writable home on
local APFS. Allow several GB for copies and archives. Check out the same
commit used by the signing job. The fixture tools trust a temporary loopback certificate
through the `gdupdater_testca` build tag. No Keychain changes are needed.
Keep these diagnostic apps and their disposable signing keys out of releases.

### Prepare the unsigned bundles

Install Go 1.27, Task, Xcode tools, gdkit 0.17.0 and the official stock
Godot 4.7.2 editor. Extract `templates/macos.zip` from its matching export
templates archive. The template override leaves existing editor templates
alone. Set the publisher's ten-character Apple Team ID and select a fresh,
absent directory outside Downloads and the checkout.

```sh
export GDUPDATER_TEAM_ID='YOURTEAMID'
export GDUPDATER_MAC_ORCHARD="$HOME/GDUpdater Orchard acceptance"
export GODOT='/Applications/Godot.app/Contents/MacOS/Godot'
export GDUPDATER_MAC_TEMPLATE="$HOME/stock-4.7.2/macos.zip"
task prepare:e2e:macos
```

Preparation copies the clean Orchard sample, its typed driver and the updater
into a temporary project. It runs gdkit, dumps the stock engine's GDExtension
interface and compiles `tests/extension/orchard.c` with the matching build
number for each export. It thins the stock executable to arm64 before
`gdupdater prepare`. The workspace contains `41/Orchard.app`,
`42/Orchard.app`, `43/Orchard.app`, a pristine `seed/` repository and
private TUF `keys/`. Keep the latter two directories on the test Mac.

### Publisher handoff

The authorized signing job or local publisher signs the native extension
in `Contents/Frameworks` and the agent in `Contents/Helpers` before sealing
each whole app with the expected Developer ID Application identity,
hardened runtime and timestamp. Preserve the bundle ID
`org.example.gdupdater.SignedOrchard` and build numbers. Notarize, staple
and validate all three apps using the process described above. Place the
final stapled apps back in the three numbered folders. Do not run
`prepare` again on sealed apps.

On the publishing Mac, run the following after notarization and stapling.
The task consumes the same workspace and expected Team ID. It neither
submits code to Apple nor opens any game.

```sh
go test -v -count=1 -tags=macsigned -timeout=20m \
  -run '^TestExportMacHandoff$' ./tests/macos
```

The test packages and publishes builds 41, 42 and 43 in order. It verifies
each signed snapshot and its payload against the sealed source before
creating `$GDUPDATER_MAC_ORCHARD/handoff/`. Only this directory belongs in
the desktop artifact. Never upload `keys/`, the parent workspace, a
Keychain, signing credentials, temporary signing files or the private seed.

```text
handoff/
  initial.zip
  root.json
  timestamps/
    41.json
    42.json
    43.json
  repo/
    metadata/
    targets/
```

The timestamp signatures expire after one day. Run the desktop test before
the first expiry. For an expired artifact, export a fresh handoff from the
signed fixtures and their original test keys. Move the old handoff aside
first. A fresh CI job can also build a new complete set. Keep the matching
initial app, root, repository and timestamps together.

### Desktop run with a public artifact

Use the expected Team ID from the publisher and a private directory outside
Downloads. The desktop needs Go 1.27, Task, Xcode tools and an interactive
Apple Silicon session. It needs no Apple or TUF signing keys, Godot editor,
template, signing service access or system trust changes.

```sh
export GDUPDATER_TEAM_ID='YOURTEAMID'
mkdir -p "$HOME/Applications"
export GDUPDATER_MAC_ORCHARD="$(mktemp -d "$HOME/Applications/Orchard acceptance.XXXXXXXX")"
mkdir -m 700 "$GDUPDATER_MAC_ORCHARD/installed"
open "$GDUPDATER_MAC_ORCHARD/installed"
```

Download the public artifact in a browser and use Finder to extract it.
Arrange it as shown above under `$GDUPDATER_MAC_ORCHARD/handoff/`.
Keep the original `handoff/initial.zip` intact. In Finder expand the
browser-delivered `initial.zip`. **Drag Orchard.app itself** to the open
`installed` folder in Finder. Leave it closed. The harness updates that
disposable application in place. Use only the dedicated signed Orchard
fixture. A scripted move or a subsequent copy can result in a read-only
[translocated launch](https://developer.apple.com/documentation/fileprovider/nsfileprovidererror/providertranslocated).
Check for a real quarantine
attribute with `xattr -p com.apple.quarantine` on that app. If it is absent,
download the original build 41 ZIP directly through an approved browser
delivery path. Never create, strip or edit quarantine attributes for a test.

For a local run with no `handoff/` directory, the harness can also generate
a temporary handoff from the numbered signed apps, `seed/` and `keys/`.
This path still requires the browser-downloaded quarantined build 41 in
`installed/`. Observe Gatekeeper in the interactive session. Stop if macOS
blocks or translocates the test application.

```sh
task test:e2e:macos
```

The harness checks Developer ID, stapling and the downloaded app's seal
before trusting its embedded root. The public root must match. It checks
the signed timestamp, snapshot and targets versions 2, 3 and 4 for builds
41, 42 and 43 respectively. It checks every app file and framework link
against independently verified payloads, including the initial ZIP and
retained apps. Each transition serves only verified repository objects
from a disposable directory over loopback HTTPS. The CLI independently
verifies each transition. During automatic updates and recovery, only the
first game is opened by the harness. The agent must launch each subsequent
game through Launch Services. Each update runs with the origin unavailable after
handoff. The test requires zero requests during activation and recovery.

Expected evidence is a rendered and confirmed 41, a rendered and confirmed
42, a deliberate exit 23 before 43 confirms, then a rendered 42 reporting
recovery exactly once and suppressing 43. Every launch must see its matching
GDExtension build, resource and original save. The journal must record
`exit_before_confirmation`. The test verifies both the previous signed 41
and the retained failed 43. In a separate exercise it exchanges the sealed
apps again with no supervisor and the feed offline. A deliberately invalid
display driver causes Godot to abort before any autoload can run. The test
checks Godot's diagnostic and the lack of game events, moves the failed
bundle aside, restores the verified 42 at the original location and checks
that it renders again with the same save. This simulates a fatal startup
error without altering signed code or corrupting the runtime.

Success removes the temporary run, its installation-specific support state,
and the harness's own `run/` and `save.txt` in
`~/Library/Application Support/org.example.gdupdater.SignedOrchard/`.
The disposable `installed/Orchard.app` remains at build 42 for inspection.
Failure preserves evidence. Close the fixture normally, inspect its
`run/events.jsonl` and the transaction under
`~/Library/Application Support/GDUpdater/org.example.gdupdater.SignedOrchard/stable/`,
then move the failed test's files aside before retrying. The harness refuses
to overwrite a prior save or run directory. Retain the OS version, CPU,
quarantine and Gatekeeper observations, and the redacted event sequence.
Unsigned preparation and cross-compilation alone do not establish support.
