# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

extends SceneTree
## Load the host extension in a stock editor process without starting a helper.


func _initialize() -> void:
	quit(1)
	var path := ProjectSettings.globalize_path("res://out/bin/gdupdater-native.gdextension")
	if GDExtensionManager.load_extension(path) != GDExtensionManager.LOAD_STATUS_OK:
		return
	var platform: Variant = ClassDB.instantiate(&"GDUpdaterNative")
	if not platform is RefCounted or platform.call(&"start_agent") != {}:
		return
	var agent: String = platform.call(&"prepare")
	var folder: String = OS.get_executable_path().get_base_dir()
	match OS.get_name():
		"Linux":
			# The editor was started without a launcher, so preparation must fail closed.
			if not agent.is_empty() or platform.call(&"start_agent") != {}:
				return
		"Windows":
			if agent != folder.path_join("gdupdater-agent.exe"):
				return
		"macOS":
			if agent != folder.get_base_dir().path_join("Helpers/gdupdater-agent"):
				return
		_:
			return
	print("GDUpdater native checks passed")
	quit(0)
