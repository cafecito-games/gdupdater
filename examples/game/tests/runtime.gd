# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

extends Node
## Focused checks for disabled launches and the native pipe boundary.

## The same pipe implementation the runtime uses in an exported game.
const PipeClient = preload("res://addons/gdupdater/pipe_client.gd")

var _errors: Array[String]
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
	client.message.connect(_on_message)
	client.disconnected.connect(_on_disconnect)
	assert(client.start(ProjectSettings.globalize_path("res://tests/echo.sh")))
	client.send({ "event": "pear" })
	for frame_index: int in range(240):
		client.poll()
		if _disconnects == 3:
			break
		await get_tree().process_frame
	assert(_disconnects == 3)
	assert(_messages == ["pêche", "pear", "apple"])
	print("GDUpdater runtime checks passed")
	get_tree().quit()


func _on_message(fields: Dictionary[String, Variant]) -> void:
	_messages.append(str(fields["event"]))


func _on_error(problem: GDUpdateError) -> void:
	_errors.append(problem.code)


func _on_disconnect() -> void:
	_disconnects += 1
