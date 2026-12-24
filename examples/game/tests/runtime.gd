# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

extends Node
## Focused checks for disabled launches, the native pipe boundary and the
## runtime's handling of helper failures.

## The same pipe implementation the runtime uses in an exported game.
const PipeClient = preload("res://addons/gdupdater/pipe_client.gd")
## The runtime script, instantiated apart from the disabled autoload.
const Updater = preload("res://addons/gdupdater/game_updater.gd")

var _errors: Array[String]
var _events: Array[String]
var _messages: Array[String]
var _disconnects: int


func _ready() -> void:
	GameUpdater.failed.connect(_on_error)
	assert(not GameUpdater.is_enabled())
	assert(GameUpdater.get_state() == GameUpdater.State.DISABLED)
	assert(GameUpdater.get_build() == 0 and GameUpdater.get_release() == null)
	GameUpdater.confirm_startup()
	GameUpdater.check_for_updates()
	GameUpdater.download()
	GameUpdater.install_and_restart()
	GameUpdater.cancel()
	assert(_errors == ["disabled", "disabled", "disabled"])
	assert(not GameUpdater.is_processing())

	var client: PipeClient = PipeClient.new()
	client.message.connect(_on_message)
	client.disconnected.connect(_on_disconnect)
	var frame: PackedByteArray = '{"event":"pêche"}\n'.to_utf8_buffer()
	# Split the frame between the two bytes of ê.
	client._receive(frame.slice(0, 12))
	assert(_messages.is_empty() and _disconnects == 0)
	client._receive(frame.slice(12))
	assert(_messages == ["pêche"])
	client._receive("[]\n".to_utf8_buffer())
	assert(_disconnects == 1)
	client._receive("x".repeat(65536).to_utf8_buffer())
	assert(_disconnects == 2)

	# Exercise actual nonblocking writes, a partial line and helper death.
	client = PipeClient.new()
	var platform := PipeClient.RuntimePlatform.new()
	platform._agent = ProjectSettings.globalize_path("res://tests/echo.sh")
	client.message.connect(_on_message)
	client.disconnected.connect(_on_disconnect)
	assert(client.start(platform))
	client.send({ "event": "pear" })
	for frame_index: int in range(240):
		client.poll()
		if _disconnects == 3:
			break
		await get_tree().process_frame
	assert(_disconnects == 3)
	assert(_messages == ["pêche", "pear", "apple"])

	# A handler that closes the pipe must not hear about the bytes behind its frame.
	client = PipeClient.new()
	assert(client.start(platform))
	client.message.connect(client.close.unbind(1))
	client.disconnected.connect(_on_disconnect)
	client._receive(("{}\n" + "x".repeat(65536)).to_utf8_buffer())
	assert(_disconnects == 3)

	# During a trial the helper refuses everything except the confirmation.
	# One queued behind such a refusal must still reach the helper.
	var updater: Updater = _start_updater("trial")
	updater.helper_ready.connect(updater.confirm_startup.unbind(1), CONNECT_DEFERRED)
	updater.check_for_updates()
	await _expect(updater, ["failed busy Another update is active.", "confirmed"])

	updater = _start_updater("refuse")
	updater.check_for_updates()
	await _expect(updater, ["failed not_writable Move the game to a writable directory."])

	# Nothing is owed after a local cancellation, so losing the helper is silent.
	updater = _start_updater("vanish")
	updater.check_for_updates()
	updater.cancel()
	assert(_events == ["cancelled"])
	while updater._client != null:
		await get_tree().process_frame
	await _expect(updater, ["cancelled"])

	print("GDUpdater runtime checks passed")
	get_tree().quit()


func _start_updater(mode: String) -> Updater:
	_events.clear()
	OS.set_environment("GDUPDATER_TEST_HELPER", mode)
	var updater: Updater = Updater.new()
	add_child(updater)
	updater._identity = {
		"game_id": "orchard",
		"channel": "stable",
		"target": "test",
		"build": 41.0,
	}
	updater._platform._agent = ProjectSettings.globalize_path("res://tests/helper.sh")
	updater._state = Updater.State.IDLE
	updater.failed.connect(_on_updater_error)
	updater.cancelled.connect(_events.append.bind("cancelled"))
	updater.startup_confirmed.connect(_events.append.bind("confirmed"))
	return updater


func _expect(updater: Updater, events: Array[String]) -> void:
	var deadline: int = Time.get_ticks_msec() + 5000
	while _events.size() < events.size() and Time.get_ticks_msec() < deadline:
		await get_tree().process_frame
	# Let a wrongly repeated failure arrive before comparing.
	for frame_index: int in range(3):
		await get_tree().process_frame
	assert(_events == events)
	assert(updater.get_state() == Updater.State.IDLE)
	updater.queue_free()


func _on_updater_error(problem: GDUpdateError) -> void:
	_events.append("failed %s %s" % [problem.code, problem.message])


func _on_message(fields: Dictionary[String, Variant]) -> void:
	_messages.append(str(fields["event"]))


func _on_error(problem: GDUpdateError) -> void:
	_errors.append(problem.code)


func _on_disconnect() -> void:
	_disconnects += 1
