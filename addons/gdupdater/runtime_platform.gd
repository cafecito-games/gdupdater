# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

extends RefCounted
## The installed game's platform-specific helper and release location.

## Target expected in the local release record.
var target: String
## Directory containing the release record and trust root.
var directory: String
## A failed Windows byte-pipe write may have sent part of a frame.
var retry_writes: bool = true

var _native: RefCounted
var _agent: String


## Initialize before any other autoload can open a URL or start a process.
func prepare(executable: String) -> bool:
	directory = executable.get_base_dir()
	if OS.get_name() == "Linux" and OS.has_feature("x86_64"):
		target = "linux-x86_64"
		var path: String = directory.path_join("gdupdater-native.gdextension")
		if not FileAccess.file_exists(path):
			return false
		if GDExtensionManager.load_extension(path) != GDExtensionManager.LOAD_STATUS_OK:
			return false
		# The editor and unprepared exports do not have this class.
		var instance: Variant = ClassDB.instantiate(&"GDUpdaterNative")
		if not instance is RefCounted:
			return false
		_native = instance
		_agent = _native.call(&"prepare")
	elif OS.get_name() == "Windows" and OS.has_feature("x86_64"):
		target = "windows-x86_64"
		_agent = directory.path_join("gdupdater-agent.exe")
		retry_writes = false
	elif OS.get_name() == "macOS" and OS.has_feature("arm64"):
		target = "macos-arm64"
		var contents: String = directory.get_base_dir()
		_agent = contents.path_join("Helpers/gdupdater-agent")
		directory = contents.path_join("Resources/gdupdater")
	else:
		return false
	return not _agent.is_empty() and FileAccess.file_exists(_agent)


## Return the agent's nonblocking pipes and PID, or an empty dictionary on failure.
func start_agent() -> Dictionary[String, Variant]:
	var handles: Dictionary[String, Variant]
	if _native != null:
		var result: Variant = _native.call(&"start_agent")
		if result is Dictionary:
			for key: String in result:
				handles[key] = result[key]
	elif not _agent.is_empty():
		handles.assign(OS.execute_with_pipe(_agent, PackedStringArray(), false))
	return handles
