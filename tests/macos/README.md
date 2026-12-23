# Apple Silicon exchange probe

Use a Mac with a desktop session, Go 1.26, Task and Xcode. The exchange
primitive requires canonical paths on writable local APFS. It refuses
read-only volumes, Downloads, known AppTranslocation locations and symlinks.
These heuristics cannot positively identify every translocation.

Run `go test -v ./internal/macbundle` for disposable directory exchanges,
invalid locations and unsigned app rejection. This needs no signing identity.

## Signed test handoff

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
local APFS. Allow several GB for copies and archives. Use the same checkout
for both tasks. The fixture tools trust a temporary loopback certificate
through the `gdupdater_testca` build tag. No Keychain changes are needed.
Keep these diagnostic apps and their disposable signing keys out of releases.

### Prepare the unsigned bundles

Install Go 1.26, Task, Xcode tools, gdkit 0.17.0 and the official stock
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

### Publisher handoff and Gatekeeper

Wait for separate authorization before any Apple signing, submission or
external delivery. An authorized publisher signs the native extension
in `Contents/Frameworks` and the agent in `Contents/Helpers` before sealing
each whole app with the expected Developer ID Application identity,
hardened runtime and timestamp. Preserve the bundle ID
`org.example.gdupdater.SignedOrchard` and build numbers. Notarize, staple
and validate all three apps using the process described above. Place the
final stapled apps back in the three numbered folders. Do not run
`prepare` again on sealed apps.

Through the approved distribution path, download the final ZIP of build 41
in a browser. Expand it in Finder and move the quarantined app into
`$GDUPDATER_MAC_ORCHARD/downloaded/Orchard.app`. Keep quarantine intact.
Use an interactive session to observe the Gatekeeper assessment. Stop if
macOS blocks or translocates the test application.

```sh
task test:e2e:macos
```

The task uses disposable copies. It checks Developer ID, stapling, the
downloaded app's resource seal and executable, and the embedded TUF root.
It packages, publishes and independently verifies each build. Only the first
game is opened by the harness. The agent must launch all subsequent games
through LaunchServices. Each update runs with the origin unavailable after
handoff. The test requires zero requests during activation and recovery.

Expected evidence is a rendered and confirmed 41, a rendered and confirmed
42, a deliberate exit 23 before 43 confirms, then a rendered 42 reporting
recovery exactly once and suppressing 43. Every launch must see its matching
GDExtension build, resource and original save. The journal must record
`exit_before_confirmation`, and the prior signed 41 and failed 43 must
remain independently verifiable until test cleanup. This exercises an early
game exit through the driver. A native crash before addon initialization is
still a distinct scenario.

Success removes the temporary run, its installation-specific support state,
and the harness's own `run/` and `save.txt` in
`~/Library/Application Support/org.example.gdupdater.SignedOrchard/`.
Failure preserves evidence. Close the fixture normally, inspect its
`run/events.jsonl` and the transaction under
`~/Library/Application Support/GDUpdater/org.example.gdupdater.SignedOrchard/stable/`,
then move the failed test's files aside before retrying. The harness refuses
to overwrite a prior save or run directory. Retain the OS version, CPU,
quarantine and Gatekeeper observations, and the redacted event sequence.
Unsigned preparation and cross-compilation alone do not establish support.
