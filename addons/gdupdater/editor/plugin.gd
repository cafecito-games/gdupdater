# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

@tool
extends EditorPlugin
## Registers the export hook and opens the release workflow on explicit request.

## Export hook class installed while the plugin is enabled.
const ExportStamp = preload("export_stamp.gd")
## Project setup and release UI, created only from the Tools menu.
const ReleasePanel = preload("panel.gd")

var _stamp: ExportStamp
var _panel: ReleasePanel


func _enter_tree() -> void:
	_stamp = ExportStamp.new()
	add_export_plugin(_stamp)
	add_tool_menu_item("GDUpdater", _open)


func _open() -> void:
	if _panel == null:
		_panel = ReleasePanel.new()
		EditorInterface.get_base_control().add_child(_panel)
	_panel.open_for(self)


func _exit_tree() -> void:
	remove_tool_menu_item("GDUpdater")
	if _panel != null:
		_panel.queue_free()
		_panel = null
	remove_export_plugin(_stamp)
	_stamp = null
