# Runtime integration

`GameUpdater` is an autoload. It is disabled in the editor, in store builds
and in any export that was not prepared, so guard on `is_enabled()` and let
the game run normally without it. Calls return immediately. Results arrive
as signals on the main thread.

## Where the code goes

Put the startup handshake in the first screen a player can use, usually the
main menu. A splash or loading scene is too early. Keep update buttons and
session state in the game's own UI.

```gdscript
extends Control
## Main menu with an update prompt.

@onready var _update_status: Label = %UpdateStatus
@onready var _update_action: Button = %UpdateAction


func _ready() -> void:
	_update_status.hide()
	_update_action.hide()
	if not GameUpdater.is_enabled():
		return
	GameUpdater.state_changed.connect(_refresh_update_controls)
	GameUpdater.update_available.connect(_offer_update)
	GameUpdater.download_progress.connect(_show_download_progress)
	GameUpdater.update_ready.connect(_offer_restart)
	GameUpdater.failed.connect(_show_update_failure)
	GameUpdater.recovered.connect(_show_recovery)
	GameUpdater.handoff_ready.connect(_quit_for_update)
	GameUpdater.startup_confirmed.connect(GameUpdater.check_for_updates, CONNECT_ONE_SHOT)
	_update_action.pressed.connect(_on_update_action_pressed)
	# A build that never reaches this call is rolled back, so confirm only
	# once the menu has rendered.
	await RenderingServer.frame_post_draw
	GameUpdater.confirm_startup()


func _refresh_update_controls(state: GameUpdater.State) -> void:
	_update_action.visible = state in [
		GameUpdater.State.AVAILABLE,
		GameUpdater.State.DOWNLOADING,
		GameUpdater.State.READY,
	]
	match state:
		GameUpdater.State.AVAILABLE:
			_update_action.text = "Download update"
		GameUpdater.State.DOWNLOADING:
			_update_action.text = "Cancel download"
		GameUpdater.State.READY:
			_update_action.text = "Restart to update"


func _on_update_action_pressed() -> void:
	match GameUpdater.get_state():
		GameUpdater.State.AVAILABLE:
			GameUpdater.download()
		GameUpdater.State.DOWNLOADING:
			GameUpdater.cancel()
		GameUpdater.State.READY:
			# Save and end any running session before this call.
			GameUpdater.install_and_restart()


func _offer_update(release: GDUpdateRelease) -> void:
	var kind: String = "Required update" if release.required else "Update"
	_show_update_status("%s available: version %s" % [kind, release.version])


func _show_download_progress(received: int, total: int) -> void:
	if total > 0:
		_show_update_status("Downloading update… %d%%" % floori(100.0 * received / total))


func _offer_restart(release: GDUpdateRelease) -> void:
	_show_update_status("Version %s is ready. Restart now or keep playing." % release.version)


func _show_update_failure(problem: GDUpdateError) -> void:
	if problem.code == "offline":
		return
	_show_update_status(problem.message)


func _show_recovery(_failed_build: int, _restored_build: int) -> void:
	_show_update_status("The last update could not start. The previous version was restored.")


func _show_update_status(message: String) -> void:
	_update_status.text = message
	_update_status.show()


func _quit_for_update() -> void:
	get_tree().quit()
```

Merge this into the screen's existing script and keep the signals and
`_ready()` code already there. `confirm_startup()` goes last in `_ready()`.

Keep the first check connected to `startup_confirmed`. The first launch of
a newly installed build is a trial, and until it is confirmed every call
except `confirm_startup()` fails with `busy`.

Adapt the node paths, wording and layout to the game. When adding nodes to a
`.tscn` by hand, match the scene's existing layout containers and tell the
developer to check the placement in the editor.

## Decisions that belong to the game

- **When to offer a restart.** Only at a point with no unsaved progress.
  Recheck right before `install_and_restart()`, because the player may have
  started a session since `update_ready`.
- **Required updates.** `release.required` means the installed build is
  below the publisher's minimum. GDUpdater does not block play. Unless the
  developer has said otherwise, label the update as required, leave play
  unblocked and report that choice.
- **Automatic downloads.** Calling `download()` from `update_available`
  without asking is allowed. Restarting without asking is not.
- **Interrupted downloads.** A download fails when no data arrives for 60
  seconds and has no overall time limit. Calling `download()` again continues
  from the bytes already received when the host supports HTTP Range
  requests, and starts over otherwise. Offer a retry on a `retryable`
  failure instead of discarding the update.
- **Save migrations.** The updater leaves `user://` alone. A rollback
  returns the player to the older build with the same saves, so delay any
  migration an older build cannot read until the new build is confirmed.

## API

| Method | Purpose |
| --- | --- |
| `is_enabled() -> bool` | True only in a prepared direct-download build. |
| `get_build() -> int` | Installed build number, or 0 while disabled. |
| `confirm_startup() -> void` | Mark this build as working. Idempotent. |
| `check_for_updates() -> void` | Refresh signed metadata and pick a candidate. |
| `download() -> void` | Download and stage the candidate. Resumes an interrupted download. |
| `cancel() -> void` | Cancel a check or download. An armed switch continues. |
| `install_and_restart() -> void` | Authorize the switch. Quit on `handoff_ready`. |
| `get_state() -> State` | `DISABLED`, `IDLE`, `CHECKING`, `AVAILABLE`, `DOWNLOADING`, `VERIFYING`, `READY` or `HANDOFF`. |
| `get_release() -> GDUpdateRelease` | The selected release, or null. |
| `get_suppressed_build() -> int` | After `up_to_date`, a failed build being withheld. Zero for none. |

| Signal | Meaning |
| --- | --- |
| `helper_ready(helper_version: String)` | The local helper passed its identity checks. |
| `startup_confirmed` | The handshake finished. Safe to check for updates. |
| `state_changed(state: State)` | Rebuild the visible actions. |
| `up_to_date` | No newer eligible release. |
| `update_available(release: GDUpdateRelease)` | Offer it or apply the download policy. |
| `download_progress(received: int, total: int)` | Compressed bytes. |
| `update_ready(release: GDUpdateRelease)` | Staged. Offer the restart. |
| `handoff_ready` | The switch is armed. Quit now. |
| `recovered(failed_build: int, restored_build: int)` | A rollback happened. Tell the player. |
| `cancelled` | A check or download was cancelled. State and release are as before it. |
| `failed(problem: GDUpdateError)` | A request the game made failed. See the codes below. |

`GDUpdateRelease` has `build`, `version`, `channel`, `size_bytes`, `required`
and `notes`. Show notes as plain text. `GDUpdateError` has `code`, `message`
and `retryable`.

| Code | What the game should do |
| --- | --- |
| `disabled` | Hide update controls. |
| `busy` | Wait for the running operation or another instance. Before `startup_confirmed`, confirm startup first. |
| `offline` | Keep playing. Retry later without an alarm. |
| `untrusted`, `invalid_package` | Discard the candidate. The publisher must fix the feed. |
| `expired` | The feed was not renewed, or the system clock is wrong. |
| `incompatible` | Reinstall from the publisher. |
| `no_space` | Ask the player to free disk space. |
| `not_writable` | Ask the player to move the game to a folder they own. |
| `helper_failed`, `launch_failed` | Relaunch. Reinstall if it repeats. |
| `handoff_timeout` | The game stayed open too long after the handoff. Retry at a safe point. |

The helper waits 30 seconds for the old game to exit and gives the new build
90 seconds to confirm. A game with a long first load must still reach
`confirm_startup()` inside that window.
