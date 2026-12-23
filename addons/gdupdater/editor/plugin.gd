# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

@tool
extends EditorPlugin
## Registers the direct-download export hook without changing project settings.

## Export hook class installed while the plugin is enabled.
const ExportStamp = preload("export_stamp.gd")

var _stamp: ExportStamp


func _enter_tree() -> void:
	_stamp = ExportStamp.new()
	add_export_plugin(_stamp)


func _exit_tree() -> void:
	remove_export_plugin(_stamp)
	_stamp = null
