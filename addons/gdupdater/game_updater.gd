# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

extends Node
## GameUpdater autoload. The game owns all UI, consent and shutdown decisions.

## The local helper agreed on identity and protocol. No network check was made.
signal helper_ready(helper_version: String)
## The helper accepted the startup acknowledgment or found no active trial.
signal startup_confirmed
## A newer build is available. Call download() when appropriate.
signal update_available(release: GDUpdateRelease)
## The current installation has no eligible update.
signal up_to_date
## Compressed package bytes received and authenticated total length.
signal download_progress(received: int, total: int)
## A verified package awaits an explicit restart decision.
signal update_ready(release: GDUpdateRelease)
## The game should now save and quit. The helper waits for actual process exit.
signal handoff_ready
## A request failed or was refused. Inspect problem.code before retrying.
signal failed(problem: GDUpdateError)
## A check or download was cancelled. The state and the selected release are
## what they were before that operation began.
signal cancelled
## The state changed on the main thread.
signal state_changed(state: State)
## A failed trial was rolled back to the last confirmed build.
signal recovered(failed_build: int, restored_build: int)

## Lifecycle of an update in this game instance.
enum State { DISABLED, IDLE, CHECKING, AVAILABLE, DOWNLOADING, VERIFYING, READY, HANDOFF }

## JSON Lines transport used by this autoload.
const PipeClient = preload("pipe_client.gd")
const _VERSION: String = "0.1.0-dev"
const _HELLO_TIMEOUT_MS: int = 10000
const _UNAVAILABLE: String = "The update helper is unavailable."

var _state: State = State.DISABLED
var _safe_state: State = State.IDLE
var _release: GDUpdateRelease
var _identity: Dictionary[String, Variant]
var _agent: String
var _linux_lease: String
var _client: PipeClient
var _closing_pid: int
var _connected: bool
var _confirm_pending: bool
var _confirmed: bool
var _suppressed_build: int
var _sequence: int
var _operation: String
var _request: String
var _id: String
var _cancel_id: String
var _deadline: int


func _ready() -> void:
	process_mode = Node.PROCESS_MODE_ALWAYS
	set_process(false)
	if OS.has_feature("editor"):
		return
	if OS.get_name() == "macOS":
		if not OS.has_feature("arm64"):
			return
	elif OS.get_name() not in ["Linux", "Windows"] or not OS.has_feature("x86_64"):
		return
	if not ProjectSettings.has_setting("gdupdater/enabled"):
		return
	if ProjectSettings.get_setting_with_override("gdupdater/enabled") != true:
		return
	_detect_installation(OS.get_executable_path())


func _detect_installation(executable: String) -> void:
	var folder: String = executable.get_base_dir()
	if OS.get_name() == "Linux":
		# Protect the inherited lock before any other autoload can open a URL,
		# even when the helper or release metadata needs repair.
		_linux_lease = OS.get_environment("GDUPDATER_LEASE")
		if _linux_lease.is_empty():
			return
		var path: String = folder.path_join("gdupdater-lease.gdextension")
		var status := GDExtensionManager.load_extension(path)
		OS.unset_environment("GDUPDATER_LEASE")
		if status != GDExtensionManager.LOAD_STATUS_OK:
			return
	var suffix: String = ".exe" if OS.get_name() == "Windows" else ""
	_agent = folder.path_join("gdupdater-agent" + suffix)
	var target: String = OS.get_name().to_lower() + "-x86_64"
	if OS.get_name() == "macOS":
		var contents: String = folder.get_base_dir()
		_agent = contents.path_join("Helpers/gdupdater-agent")
		folder = contents.path_join("Resources/gdupdater")
		target = "macos-arm64"
	var record: String = folder.path_join("release.json")
	if not FileAccess.file_exists(record) or not FileAccess.file_exists(_agent):
		return
	if not FileAccess.file_exists(folder.path_join("root.json")):
		return
	var file: FileAccess = FileAccess.open(record, FileAccess.READ)
	if file == null or file.get_length() > 65536:
		return
	var local: Variant = JSON.parse_string(file.get_as_text())
	if not local is Dictionary:
		return
	for key: String in local:
		_identity[key] = local[key]
	if (
			_identity.get("schema") == 1
			and _identity.get("bootstrap_protocol") == 1
			and _identity.get("target") == target
			and _identity.get("entrypoint") == executable.get_file()
			and _identity.get("game_id") is String
			and _identity.get("channel") is String
			and _whole_number(_identity.get("build"), 1, 2147483647)
	):
		_state = State.IDLE


## False outside a prepared direct-download build. Disabled instances are inert.
func is_enabled() -> bool:
	return _state != State.DISABLED


## The current local build number, or zero when updates are disabled.
func get_build() -> int:
	return _identity["build"] if is_enabled() else 0


## Return the failed build suppressed by the last successful check, or zero.
func get_suppressed_build() -> int:
	return _suppressed_build


## Acknowledge once, after the first usable screen and essential resources load.
func confirm_startup() -> void:
	if not is_enabled() or _confirmed or _confirm_pending:
		return
	_confirm_pending = true
	_pump()


## Ask the helper to refresh metadata and select a release for this installation.
func check_for_updates() -> void:
	_begin("check", State.CHECKING)


## Stage the selected release. Progress counts bytes of the signed target.
func download() -> void:
	_begin("download", State.DOWNLOADING, State.AVAILABLE)


## Cancel only checking or staging. A committed handoff cannot be cancelled.
func cancel() -> void:
	if _operation not in ["check", "download"] or not _cancel_id.is_empty():
		return
	if _request != _operation:
		_operation = ""
		_set_state(_safe_state)
		cancelled.emit()
		return
	_cancel_id = _next_id()
	_client.send({ "v": 1, "id": _cancel_id, "op": "cancel" })


## Call at a safe point, then wait for handoff_ready before quitting the game.
func install_and_restart() -> void:
	_begin("install_and_restart", State.VERIFYING, State.READY)


## Return the current state so a recreated UI can reconnect.
func get_state() -> State:
	return _state


## Return the selected immutable release, or null if none is eligible.
func get_release() -> GDUpdateRelease:
	return _release


func _begin(operation: String, next: State, expected: State = State.IDLE) -> void:
	if not is_enabled():
		failed.emit(GDUpdateError.new("disabled", "Updates are disabled.", false))
		return
	if not _operation.is_empty() or operation != "check" and _state != expected:
		failed.emit(GDUpdateError.new("busy", "This action is unavailable right now.", true))
		return
	_safe_state = _state
	_operation = operation
	_set_state(next)
	_pump()


func _set_state(next: State) -> void:
	if _state != next:
		_state = next
		state_changed.emit(next)


func _next_id() -> String:
	_sequence += 1
	return str(_sequence)


func _whole_number(value: Variant, minimum: int, maximum: int) -> bool:
	# Godot decodes JSON numbers as floats. Never silently round IPC data.
	if not value is float and not value is int:
		return false
	var number: float = value
	return number >= minimum and number <= maximum and floorf(number) == number


func _pump() -> void:
	if not _request.is_empty() or _operation.is_empty() and not _confirm_pending:
		return
	if _client == null:
		if _closing_pid > 0:
			_confirm_pending = false
			_finish_error(GDUpdateError.new("busy", "The previous helper is closing.", true))
			return
		_client = PipeClient.new()
		_client.message.connect(_receive)
		_client.disconnected.connect(_disconnect_helper)
		if not _client.start(_agent, _linux_lease):
			_disconnect_helper()
			return
		set_process(true)
	if not _connected:
		_request = "hello"
	elif _confirm_pending:
		_request = "confirm_startup"
	else:
		_request = _operation
	_id = _next_id()
	var frame: Dictionary[String, Variant] = { "v": 1, "id": _id, "op": _request }
	if _request == "hello":
		for key: String in ["game_id", "channel", "target"]:
			frame[key] = _identity[key]
		frame["build"] = get_build()
		frame["capabilities"] = ["trial-v1"]
	_deadline = Time.get_ticks_msec() + _HELLO_TIMEOUT_MS
	_client.send(frame)


func _process(_delta: float) -> void:
	if _closing_pid > 0:
		if not OS.is_process_running(_closing_pid):
			_closing_pid = 0
			set_process(false)
		return
	_client.poll()
	if _request in ["hello", "confirm_startup"] and Time.get_ticks_msec() >= _deadline:
		_disconnect_helper()


func _exit_tree() -> void:
	if _client != null:
		_client.close()


func _disconnect_helper(problem: GDUpdateError = null) -> void:
	# The pipe can report its own failure after a handler already dropped it.
	if _client == null:
		return
	_closing_pid = _client.close()
	_client = null
	set_process(_closing_pid > 0)
	# Losing an idle helper breaks no promise to the game. The next request
	# starts a new one, so only a waiting caller hears about the failure.
	var owed: bool = _confirm_pending or not _operation.is_empty()
	_connected = false
	_confirm_pending = false
	_cancel_id = ""
	_release = null
	_safe_state = State.IDLE
	if not owed:
		_finish(State.IDLE)
	elif problem == null:
		_finish_error(GDUpdateError.new("helper_failed", _UNAVAILABLE, true))
	else:
		_finish_error(problem)


func _reject_helper() -> void:
	_disconnect_helper(GDUpdateError.new("incompatible", _UNAVAILABLE, false))


func _receive(fields: Dictionary[String, Variant]) -> void:
	var event: String = str(fields.get("event", ""))
	if fields.get("v") != 1 or not fields.get("id") is String:
		_disconnect_helper()
	elif event == "cancel_ack" and not _cancel_id.is_empty() and fields["id"] == _cancel_id:
		_cancel_id = ""
	elif fields["id"] != _id or _request.is_empty():
		_disconnect_helper()
	elif event == "failed":
		_accept_failure(fields)
	elif _request == "hello":
		_accept_hello(fields)
	elif _request == "confirm_startup" and event == "confirmed":
		_confirm_pending = false
		_confirmed = true
		_request = ""
		startup_confirmed.emit()
		_pump()
	elif _request == _operation:
		_handle_event(event, fields)
	else:
		_disconnect_helper()


func _accept_failure(fields: Dictionary[String, Variant]) -> void:
	if (
			not fields.get("code") is String
			or not fields.get("message") is String
			or not fields.get("retryable") is bool
	):
		_disconnect_helper()
		return
	var may_retry: bool = fields["retryable"]
	var problem: GDUpdateError = GDUpdateError.new(
			str(fields["code"]),
			str(fields["message"]),
			may_retry
	)
	# A refused handshake terminates the helper. Close immediately so EOF
	# cannot produce a second failure for the same request.
	if _request == "hello":
		_disconnect_helper(problem)
		return
	# A confirmation queued behind another request is still owed to the helper.
	# Dropping it here would let a healthy trial build be rolled back.
	if _request == "confirm_startup":
		_confirm_pending = false
	_finish_error(problem)


func _accept_hello(fields: Dictionary[String, Variant]) -> void:
	var capabilities: Variant = fields.get("capabilities")
	if (
			fields.get("event") != "hello"
			or fields.get("helper_version") != _VERSION
			or not capabilities is Array
			or "trial-v1" not in capabilities
	):
		_reject_helper()
		return
	for key: String in ["game_id", "build", "channel", "target"]:
		if fields.get(key) != _identity[key]:
			_reject_helper()
			return
	var has_recovery: bool = fields.has("failed_build") or fields.has("restored_build")
	if (
			has_recovery
			and (
					not _whole_number(fields.get("failed_build"), get_build() + 1, 2147483647)
					or fields.get("restored_build") != get_build()
			)
	):
		_reject_helper()
		return
	_connected = true
	_request = ""
	helper_ready.emit(_VERSION)
	if has_recovery:
		var failed_build: int = fields["failed_build"]
		recovered.emit(failed_build, get_build())
	_pump()


func _handle_event(event: String, fields: Dictionary[String, Variant]) -> void:
	if (
			event == "progress"
			and _request == "download"
			and fields.get("total") == _release.size_bytes
			and _whole_number(fields.get("received"), 0, _release.size_bytes)
	):
		var received: int = fields["received"]
		download_progress.emit(received, _release.size_bytes)
	elif event == "verifying" and _request == "download":
		_set_state(State.VERIFYING)
	elif event == "handoff_ready" and _request == "install_and_restart" and _state != State.HANDOFF:
		_set_state(State.HANDOFF)
		handoff_ready.emit()
	elif event == "cancelled" and _request in ["check", "download"]:
		_finish(_safe_state)
		cancelled.emit()
	elif event == "up_to_date" and _request == "check":
		if (
				fields.has("suppressed_build")
				and not _whole_number(fields["suppressed_build"], get_build() + 1, 2147483647)
		):
			_disconnect_helper()
			return
		_suppressed_build = fields.get("suppressed_build", 0)
		_release = null
		_finish(State.IDLE)
		up_to_date.emit()
	elif (
			event == "available" and _request == "check"
			or event == "ready" and _request in ["download", "check"]
	):
		_accept_release(event, fields)
	else:
		_disconnect_helper()


func _accept_release(event: String, fields: Dictionary[String, Variant]) -> void:
	if (
			not _whole_number(fields.get("build"), get_build() + 1, 2147483647)
			or not _whole_number(fields.get("size_bytes"), 1, 4 << 30)
			or fields.get("channel") != _identity["channel"]
			or not fields.get("version") is String
			or not fields.get("required") is bool
			or not fields.get("notes", "") is String
	):
		_disconnect_helper()
		return
	_suppressed_build = 0
	_release = GDUpdateRelease.new(fields)
	if event == "available":
		_finish(State.AVAILABLE)
		update_available.emit(_release)
	else:
		_finish(State.READY)
		update_ready.emit(_release)


func _finish_error(problem: GDUpdateError) -> void:
	if problem.code in ["untrusted", "expired", "incompatible", "invalid_package"]:
		_release = null
		_safe_state = State.IDLE
	_finish(_safe_state)
	failed.emit(problem)


func _finish(next: State) -> void:
	_request = ""
	_operation = ""
	_safe_state = next
	_set_state(next)
	_pump()
