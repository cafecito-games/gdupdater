# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

## Test-only first-frame and helper lifetime probe for Windows GUI exports.
extends Label

var _game: String
var _build: String
var _pipe: Dictionary[String, Variant] = {}
var _active: bool = false


func _ready() -> void:
	if OS.has_feature("editor") or DisplayServer.get_name() != "Windows":
		get_tree().quit(2)
		return
	var dir: String = OS.get_executable_path().get_base_dir()
	_game = dir.get_base_dir().get_base_dir()
	_build = FileAccess.get_file_as_string("res://build.txt").strip_edges()
	print("Windows trial ready build=", _build, " pid=", OS.get_process_id())
	if _build != dir.get_file():
		_write("error", "Build resource and running directory disagree")
		get_tree().quit(5)
		return
	text = "Orchard build " + _build
	# Unattended desktops can minimize a window before the first swap.
	# Request a real draw and still require Godot's renderer callback.
	RenderingServer.force_draw.call_deferred()
	await RenderingServer.frame_post_draw
	print("Windows trial frame rendered")
	var suffix: String = "%s-%d" % [_build, OS.get_process_id()]
	var renderer: String = RenderingServer.get_current_rendering_driver_name()
	_write("renderer-" + suffix, renderer + " " + RenderingServer.get_video_adapter_name())
	_write("frame-" + suffix, DisplayServer.get_name())
	if _build == "43":
		get_tree().quit(43)
		return
	var trial: String = _game.path_join("trial")
	if FileAccess.file_exists(trial):
		_write("ack-" + suffix, FileAccess.get_file_as_string(trial))
	_active = true


func _process(_delta: float) -> void:
	if not _active:
		return
	if (
			_pipe.is_empty()
			and FileAccess.file_exists(_game.path_join("start-%d" % OS.get_process_id()))
	):
		var dir: String = OS.get_executable_path().get_base_dir()
		_pipe.assign(OS.execute_with_pipe(dir.path_join("helper.exe"), PackedStringArray(), false))
		if _pipe.is_empty():
			get_tree().quit(3)
			return
	if FileAccess.file_exists(_game.path_join("quit-%d" % OS.get_process_id())):
		get_tree().quit(0)


func _write(name: String, value: String) -> void:
	var file: FileAccess = FileAccess.open(_game.path_join(name), FileAccess.WRITE)
	if file == null:
		get_tree().quit(4)
		return
	file.store_string(value)
	file.close()
