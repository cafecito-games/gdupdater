# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

@tool
extends Node
## One editor operation, guarded by a fresh version probe of the bundled CLI.

## Includes compatibility independently of whether the release action succeeded.
signal finished(compatible: bool, result: Dictionary[String, Variant], problem: String)

const _LIMIT: int = 1024 * 1024

var _host: String
var _version: String
var _executable: String
var _arguments: PackedStringArray
var _probing: bool = true
var _pid: int
var _pipe: FileAccess
var _stderr: FileAccess
var _out: PackedByteArray
var _err: PackedByteArray
var _oversize: bool


## Run with separate arguments. An empty argument list requests only a tool check.
func run(arguments: PackedStringArray) -> void:
	_arguments = arguments
	var platform: String = OS.get_name().to_lower()
	_host = platform + "-" + Engine.get_architecture_name()
	_version = plugin_version()
	if _version.is_empty():
		_finish({}, "Missing plugin.cfg. Reinstall the complete GDUpdater addon.")
		return
	var path: String = "res://addons/gdupdater/bin/" + _host + "/gdupdater"
	if OS.get_name() == "Windows":
		path += ".exe"
	_executable = ProjectSettings.globalize_path(path)
	_launch(PackedStringArray(["version", "--json"]))


func _launch(args: PackedStringArray) -> void:
	var handles: Dictionary[String, Variant]
	if FileAccess.file_exists(_executable):
		handles.assign(OS.execute_with_pipe(_executable, args, false))
	if handles.is_empty():
		_probing = true
		_finish({}, _repair())
		return
	_pid = handles["pid"]
	_pipe = handles["stdio"]
	_stderr = handles["stderr"]
	_out.clear()
	_err.clear()


func _repair() -> String:
	return "GDUpdater needs CLI %s for %s. Reinstall the matching addon bundle, " % [
		_version,
		_host,
	] + "including its native tools, and check execute permissions. Expected " + _executable


func _process(_delta: float) -> void:
	# Observe exit before draining: a child can write and exit between a read
	# and the status check. Drain oversized replies too so the CLI can finish.
	var running: bool = OS.is_process_running(_pid)
	var out_chunk: PackedByteArray = _pipe.get_buffer(65536)
	var err_chunk: PackedByteArray = _stderr.get_buffer(65536)
	if _out.size() + _err.size() + out_chunk.size() + err_chunk.size() <= _LIMIT:
		_out.append_array(out_chunk)
		_err.append_array(err_chunk)
	else:
		_oversize = true
	if running or not out_chunk.is_empty() or not err_chunk.is_empty():
		return
	_pipe.close()
	_stderr.close()
	var code: int = OS.get_process_exit_code(_pid)
	var raw: PackedByteArray = _out if code == 0 else _err
	var data: Variant = JSON.parse_string(raw.get_string_from_utf8()) if not _oversize else null
	var result: Dictionary[String, Variant]
	if data is Dictionary:
		for key: String in data:
			result[key] = data[key]
	if _probing:
		if (
				code != 0
				or result.get("command") != "version"
				or result.get("version") != _version
				or result.get("host") != _host
		):
			_finish({}, _repair())
			return
		_probing = false
		if not _arguments.is_empty():
			_launch(_arguments)
			return
	if result.is_empty():
		_finish({}, "CLI returned unreadable or oversized diagnostics. Run the copied command.")
	elif code != 0:
		_finish({}, "%s — %s" % [result.get("code", "error"), result.get("message", "Retry.")])
	elif not _arguments.is_empty() and result.get("command") != _arguments[0]:
		_finish({}, "Unexpected CLI reply. Reinstall the matching GDUpdater bundle.")
	else:
		_finish(result, "")


func _finish(result: Dictionary[String, Variant], problem: String) -> void:
	set_process(false)
	finished.emit(not _probing, result, problem)
	queue_free()


## Return the installed addon version, or an empty string without a readable plugin.cfg.
static func plugin_version() -> String:
	var config: ConfigFile = ConfigFile.new()
	if config.load("res://addons/gdupdater/plugin.cfg") != OK:
		return ""
	return str(config.get_value("plugin", "version", ""))


## Render a copyable wrapper invocation for the project directory, never for execution.
static func command(args: PackedStringArray) -> String:
	var windows: bool = OS.get_name() == "Windows"
	var text: String = "./addons/gdupdater/gdupdater"
	if windows:
		text = "& '.\\addons\\gdupdater\\gdupdater.cmd'"
	for arg: String in args:
		var value: String = arg
		if "://" in value and ("@" in value or "?" in value or "#" in value):
			value = "<public feed URL>"
		var escaped: String = value.replace("'", "''" if windows else "'\\''")
		text += " '" + escaped + "'"
	return text
