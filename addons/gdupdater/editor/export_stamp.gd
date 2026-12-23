# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

@tool
extends EditorExportPlugin
## Writes the external compatibility stamp for opted-in direct desktop exports.

## Owner of the addon version lookup shared with the release panel.
const CLI = preload("cli.gd")


func _get_name() -> String:
	return "GDUpdater"


func _export_begin(features: PackedStringArray, _is_debug: bool, path: String, _flags: int) -> void:
	var preset: EditorExportPreset = get_export_preset()
	if preset == null:
		return
	var target: String = ""
	if (
			features.has("macos")
			and str(preset.get("binary_format/architecture")) in ["universal", "arm64"]
	):
		target = "macos-arm64"
	elif features.has("x86_64") and features.has("windows"):
		target = "windows-x86_64"
	elif features.has("x86_64") and features.has("linux"):
		target = "linux-x86_64"
	else:
		return
	var direct: bool = false
	for feature: String in preset.get_custom_features().split(","):
		if feature.strip_edges() == "gdupdater_direct":
			direct = true
	if not direct:
		return
	var version: String = CLI.plugin_version()
	if version.is_empty():
		push_error("Missing GDUpdater plugin.cfg. Reinstall the addon.")
		return
	var stamp: Dictionary[String, String] = {
		"version": version,
		"preset": preset.get_preset_name(),
		"target": target,
	}
	var file: FileAccess = FileAccess.open(
			path.get_base_dir().path_join("gdupdater-export.json"),
			FileAccess.WRITE
	)
	if file == null or not file.store_line(JSON.stringify(stamp)):
		push_error("GDUpdater could not write the export stamp. Check export permissions.")


func _export_file(path: String, _type: String, _features: PackedStringArray) -> void:
	var relative: String = path.trim_prefix("res://addons/gdupdater/")
	if (
			relative.begins_with("editor/")
			or relative.begins_with("bin/")
			or relative in ["plugin.cfg", "gdupdater", "gdupdater.cmd"]
	):
		skip()
