# Integrating a game

Use stock Godot 4.7.2. Copy `addons/gdupdater` into the project and register
`res://addons/gdupdater/game_updater.gd` as **GameUpdater** under Project
Settings → Globals → Autoload. Keep one registration. Enable the plugin
for the export stamp, set the base setting to false and enable only the
intended direct-download export preset.

```ini
[gdupdater]
enabled=false
enabled.gdupdater_direct=true
```

Add the custom feature `gdupdater_direct` to that preset. Keep it off in
store and package-manager builds. Keep the addon runtime in the PCK. Exclude
`addons/gdupdater/editor/*`, `addons/gdupdater/bin/*`, the developer
wrappers and `plugin.cfg`. See [Orchard's preset](../examples/game/export_presets.cfg).
The export plugin writes a sibling `gdupdater-export.json`. A publisher
using a different export system can create the equivalent stamp on an
opted-in export with the exact shipped addon version.

```json
{"version":"0.1.0-dev","target":"linux-x86_64","preset":"Linux"}
```

Prepare the export with the [publisher CLI](publishing.md). Ship the whole
initial archive. Players start the game-named outer executable on Linux and
Windows, or the signed app on macOS.
Running from the editor, an ordinary unprepared export or an externally
managed build leaves the addon disabled.

On Linux, put **GameUpdater** before any autoload that starts subprocesses
or opens URLs. The [native extension](../native/README.md) marks the
launcher's directory lock close-on-exec at startup. Only the update helper
inherits the lock, so a browser can stay open across game launches. The helper
also watches the game process in case a child inherits a copy of the helper's
input pipe.

## GameUpdater

Connect signals from a persistent startup coordinator before making requests.
Keep buttons and session state in the game. [Orchard](../examples/game/orchard.gd)
shows a complete typed example. All methods below are synchronous entry
points. Background operations complete through main-thread signals.

| Method | Purpose |
| --- | --- |
| `is_enabled() -> bool` | Check whether this export is prepared and enabled. |
| `get_suppressed_build() -> int` | On `up_to_date`, identify a failed release withheld by the last successful check. Zero means no release was suppressed. |
| `get_build() -> int` | Get the local build number, or 0 while disabled. |
| `confirm_startup() -> void` | Call once after essential resources, extensions and the first usable frame. Idempotent and independent of login and network availability. |
| `check_for_updates() -> void` | Refresh signed metadata and select a candidate. |
| `download() -> void` | Download and stage the selected build. Continues an interrupted download where it stopped. |
| `cancel() -> void` | Cancel a check or download. An armed switch continues. |
| `install_and_restart() -> void` | Authorize the switch. Save and block new sessions before calling. Quit only on handoff_ready. |
| `get_state() -> State` | Read DISABLED, IDLE, CHECKING, AVAILABLE, DOWNLOADING, VERIFYING, READY or HANDOFF. |
| `get_release() -> GDUpdateRelease` | Read the selected immutable snapshot, or null. |

| Signal | Meaning |
| --- | --- |
| `helper_ready(helper_version: String)` | Local protocol and identity checks succeeded. |
| `startup_confirmed` | The local startup handshake completed. |
| `state_changed(state: State)` | Rebuild the visible actions from the current state. |
| `up_to_date` | There is no eligible newer release. Includes a suppressed failed trial. |
| `update_available(release: GDUpdateRelease)` | Show an offer or apply the game's download policy. |
| `download_progress(received: int, total: int)` | Compressed bytes received and authenticated total. |
| `update_ready(release: GDUpdateRelease)` | Offer restart or keep playing. A future check can reuse this download. |
| `handoff_ready` | The journal is armed. The game should quit itself. |
| `recovered(failed_build: int, restored_build: int)` | Acknowledge the rollback in the game's UI. |
| `cancelled` | A check or download was cancelled. The state and the selected release are what they were before that operation. |
| `failed(problem: GDUpdateError)` | Display a localized message and offer suitable recovery. |

The first launch of a newly installed build is a trial. Until that launch
is confirmed, the helper answers every operation except `confirm_startup()`
with `busy`. Call `confirm_startup()` first and start the first check from
`startup_confirmed`. A confirmation requested while another request is in
flight is still delivered when that request ends, even if it fails.

`failed` reports a request the game made. When the helper stops while
nothing is pending, the state returns to IDLE without a failure and the
next request starts a new helper.

A download has no overall time limit. It fails when no data arrives for 60
seconds. An interrupted download keeps its partial file, and the next
`download()` asks the host for the remaining bytes with an HTTP Range
request. If the host ignores the range, the download starts over. Either
way the complete package is verified against its signed length and digest.

`GDUpdateRelease` contains `build: int`, `version: String`, `channel: String`,
`size_bytes: int`, `required: bool` and `notes: String`. Render notes as
plain text. Required means the installed build is below the signed minimum.
The game decides which actions to block. Avoid starting or switching a
release during an active session. Recheck the safe point before authorizing.

`GDUpdateError` contains `code: String`, `message: String` and `retryable: bool`.

| Code | Suggested action |
| --- | --- |
| disabled | Hide update controls. |
| busy | Finish the existing operation, confirm startup or close another instance. |
| offline | Keep playing and retry later. |
| untrusted | Discard the candidate. Check the publisher's feed. |
| expired | Check system time and ask the publisher to renew metadata. |
| incompatible | Reinstall matching components from the publisher. |
| invalid_package | Request a corrected build. |
| no_space | Free local disk space. |
| not_writable | Move the whole game to a user-owned local directory. On macOS, quit and drag the app itself in Finder to `~/Applications`, then reopen it. |
| helper_failed | Relaunch the game or reinstall if the helper is missing. |
| handoff_timeout | The game stayed open too long. Retry at a safe point. |
| launch_failed | Use the retained confirmed build and contact the publisher. |

## Recovery

See [offline recovery](recovery.md) for each platform, including a Mac
that cannot start after an interrupted exchange.

The helper waits up to 30 seconds for actual old-process exit. After starting
a candidate it allows 90 seconds to confirm. It never force-quits the game.
To adjust these values, put `{"leave_seconds":30,"trial_seconds":90}` in
`game/state/policy.json` while the game is closed. Each value accepts an
integer from 1 through 900. Omitted fields use the defaults.
A late trial must exit before recovery can relaunch the previous game. A
successful trial updates `game/current.json` only after the process-bound
receipt. If the supervisor dies first, close the running copy and use the
stable entry point again. The next local handshake reconciles the journal.
A failed digest stays suppressed. Publish a higher build to offer a fix.

If the selector is corrupt, preserve the complete installation and save
data. With all processes closed, an administrator of that installation can
restore a known-good previous selector from `game/previous.json` only after
checking its identity and verifying the corresponding retained directory
against a trusted release. If uncertain, reinstall a verified current download
to a fresh location. Never reset trust history to force a downgrade. Do not
copy a pending transaction between installations. The updater leaves
`user://` untouched. Delay incompatible save migrations until acceptance.
