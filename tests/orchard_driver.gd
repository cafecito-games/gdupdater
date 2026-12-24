# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

extends Node
## Copied only into isolated test exports. Drives the actual public runtime API.

var _directory: String = OS.get_environment("XDG_DATA_HOME").replace("\\", "/")
var _fruit: String = FileAccess.get_file_as_string("res://fruit.txt").strip_edges()
var _native_build: int = OS.get_environment("ORCHARD_NATIVE_BUILD").to_int()
var _hold: bool


func _ready() -> void:
	set_process(false)
	# A new supervisor or child must never inherit a prior library's result.
	OS.unset_environment("ORCHARD_NATIVE_BUILD")
	_record("startup")
	if _native_build <= 0 or _native_build != GameUpdater.get_build():
		_quit(26)
		return
	if _fruit == "crash":
		_quit(23)
		return
	GameUpdater.state_changed.connect(_on_state)
	GameUpdater.helper_ready.connect(_on_hello)
	GameUpdater.startup_confirmed.connect(_record.bind("confirmed"))
	GameUpdater.update_available.connect(_on_release.bind("available"))
	GameUpdater.download_progress.connect(_on_progress)
	GameUpdater.update_ready.connect(_on_release.bind("ready"))
	GameUpdater.failed.connect(_on_failure)
	GameUpdater.cancelled.connect(_record.bind("cancelled"))
	GameUpdater.up_to_date.connect(_on_current)
	GameUpdater.recovered.connect(_on_recovered)
	GameUpdater.handoff_ready.connect(_on_handoff)
	# A hosted Windows desktop can minimize the game before its first frame.
	RenderingServer.force_draw.call_deferred()
	await RenderingServer.frame_post_draw
	_record("usable")
	GameUpdater.confirm_startup()
	set_process(true)


func _process(_delta: float) -> void:
	var path: String = _directory.path_join("command")
	if not FileAccess.file_exists(path):
		return
	var command: String = FileAccess.get_file_as_string(path).strip_edges()
	# Another process can briefly hold a file that was just moved into place.
	# An unreadable command is read again on the next frame.
	if command.is_empty():
		return
	if DirAccess.remove_absolute(path) != OK:
		_quit(24)
		return
	match command:
		"open_browser":
			if OS.shell_open("https://example.invalid/sign-in") != OK:
				_quit(27)
		"check":
			GameUpdater.check_for_updates()
		"download":
			GameUpdater.download()
		"cancel":
			GameUpdater.cancel()
		"hold_handoff", "install_and_restart":
			_hold = command == "hold_handoff"
			GameUpdater.install_and_restart()
		"quit":
			_quit(0)
		_:
			_quit(25)


func _on_state(state: GameUpdater.State) -> void:
	_record("state", { "state": GameUpdater.State.keys()[state] })


func _on_hello(version: String) -> void:
	_record("hello", { "helper_version": version })


func _on_release(release: GDUpdateRelease, event: String) -> void:
	_record(event, { "candidate": release.build, "required": release.required })


func _on_progress(received: int, total: int) -> void:
	_record("progress", { "received": received, "total": total })


func _on_failure(problem: GDUpdateError) -> void:
	_record("failed", { "code": problem.code })


func _on_current() -> void:
	_record("up_to_date", { "candidate": GameUpdater.get_suppressed_build() })


func _on_recovered(broken: int, restored: int) -> void:
	_record("recovered", { "failed_build": broken, "restored_build": restored })


func _on_handoff() -> void:
	_record("handoff_ready")
	if not _hold:
		_quit(0)


func _quit(code: int) -> void:
	_record("quit", { "exit_code": code })
	get_tree().quit(code)


func _record(event: String, extra: Dictionary[String, Variant] = {}) -> void:
	var fields: Dictionary[String, Variant] = {
		"event": event,
		"pid": OS.get_process_id(),
		"build": GameUpdater.get_build(),
		"native_build": _native_build,
		"resource": _fruit,
		"sentinel": FileAccess.get_file_as_string("user://save.txt").strip_edges(),
		"time_ms": int(Time.get_unix_time_from_system() * 1000),
	}
	fields.merge(extra)
	var path: String = _directory.path_join("events.jsonl")
	var mode: FileAccess.ModeFlags = FileAccess.READ_WRITE if FileAccess.file_exists(
			path
	) else FileAccess.WRITE
	var log_file: FileAccess = FileAccess.open(path, mode)
	log_file.seek_end()
	log_file.store_line(JSON.stringify(fields))
	log_file.close()
