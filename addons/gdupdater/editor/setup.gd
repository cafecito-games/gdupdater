# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

@tool
extends VBoxContainer
## Explicit, reviewed project changes. Existing autoloads are never removed.

const _AUTOLOAD: String = "autoload/GameUpdater"
const _SCRIPT: String = "res://addons/gdupdater/game_updater.gd"
const _BASE: String = "gdupdater/enabled"
const _FEATURE: String = "gdupdater_direct"
const _OVERRIDE: String = _BASE + "." + _FEATURE
const _PRESETS: String = "res://export_presets.cfg"

var _plugin: EditorPlugin
var _status: Label = Label.new()
var _register: CheckBox = CheckBox.new()
var _list: VBoxContainer = VBoxContainer.new()
var _review: Button = Button.new()
var _changes: ConfirmationDialog = ConfirmationDialog.new()
var _message: Label = Label.new()
var _presets: ConfigFile
var _options: Dictionary[String, CheckBox]
var _snapshot: String
var _settle: Timer = Timer.new()


func _ready() -> void:
	_settle.one_shot = true
	_settle.timeout.connect(_ready_for_review)
	add_child(_settle)
	_status.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
	_status.name = "AutoloadStatus"
	add_child(_status)
	_register.name = "Register"
	_register.text = "Register GameUpdater as a singleton"
	add_child(_register)
	var heading: Label = Label.new()
	heading.text = "Enable updates only on selected direct-download presets"
	add_child(heading)
	add_child(_list)
	_review.name = "ReviewSetup"
	_review.text = "Review project changes…"
	_review.pressed.connect(_preview)
	add_child(_review)
	_message.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
	add_child(_message)
	_changes.name = "ConfirmSetup"
	_changes.title = "Review project changes"
	_changes.ok_button_text = "Apply changes"
	_changes.confirmed.connect(_apply)
	add_child(_changes)


func _ready_for_review() -> void:
	_review.disabled = false
	_review.text = "Review project changes…"


func _autoload() -> String:
	return str(ProjectSettings.get_setting(_AUTOLOAD, ""))


func _matches(path: String) -> bool:
	var script_path: String = path.trim_prefix("*")
	if script_path.begins_with("uid://"):
		script_path = ResourceUID.uid_to_path(script_path)
	return script_path == _SCRIPT


func _fingerprint() -> String:
	var autoloads: PackedStringArray
	for entry: Dictionary[String, Variant] in ProjectSettings.get_property_list():
		var key: String = str(entry["name"])
		if key.begins_with("autoload/"):
			autoloads.append(key + "=" + str(ProjectSettings.get_setting(key)))
	return JSON.stringify(
			[
				autoloads,
				FileAccess.get_sha256("res://project.godot"),
				ProjectSettings.get_setting(_BASE, null),
				ProjectSettings.get_setting(_OVERRIDE, null),
				FileAccess.get_sha256(_PRESETS) if FileAccess.file_exists(_PRESETS) else "",
			]
	)


## Rebuild the review from current settings each time the panel is opened.
func refresh(plugin: EditorPlugin) -> void:
	_plugin = plugin
	_snapshot = _fingerprint()
	_message.text = ""
	_options.clear()
	for child: Node in _list.get_children():
		child.free()
	var current: String = _autoload()
	_register.button_pressed = false
	_register.disabled = not current.is_empty()
	_settle.stop()
	_ready_for_review()
	if current.is_empty():
		_status.text = "GameUpdater is not registered."
	elif _matches(current):
		_status.text = "Existing autoload will be preserved — " + current
	else:
		_status.text = "Name conflict. GameUpdater already points to " + current
		_review.disabled = true
	_find_duplicate()
	_presets = ConfigFile.new()
	if FileAccess.file_exists(_PRESETS) and _presets.load(_PRESETS) != OK:
		_message.text = "Cannot read export_presets.cfg. Repair it before changing setup."
		_review.disabled = true
		return
	for section: String in _presets.get_sections():
		var platform: String = str(_presets.get_value(section, "platform", ""))
		if (
				not section.begins_with("preset.")
				or platform not in ["Linux", "Windows Desktop", "macOS"]
		):
			continue
		var option: CheckBox = CheckBox.new()
		option.text = "%s (%s)" % [_presets.get_value(section, "name", section), platform]
		option.name = "Direct" + section.get_slice(".", 1)
		option.button_pressed = _features(section).has(_FEATURE)
		_options[section] = option
		_list.add_child(option)
	if _options.is_empty():
		_message.text = "Add a desktop export preset and reopen this panel to opt in."
	elif not _review.disabled:
		# EditorExport defers preset saves by 0.8 s in Godot 4.7. Let pending
		# saves finish before comparing the modal panel's snapshot for review.
		_review.disabled = true
		_review.text = "Waiting for pending preset saves…"
		_settle.start(1.0)


func _find_duplicate() -> void:
	for entry: Dictionary[String, Variant] in ProjectSettings.get_property_list():
		var key: String = str(entry["name"])
		if key.begins_with("autoload/") and key != _AUTOLOAD:
			if _matches(str(ProjectSettings.get_setting(key))):
				_status.text = "Already registered as %s. Resolve this manually." % key
				_review.disabled = true
				_register.disabled = true


func _features(section: String) -> PackedStringArray:
	var result: PackedStringArray
	for item: String in str(_presets.get_value(section, "custom_features", "")).split(","):
		if not item.strip_edges().is_empty():
			result.append(item.strip_edges())
	return result


func _preset_changes() -> Dictionary[String, String]:
	var changes: Dictionary[String, String]
	for section: String in _options:
		var features: PackedStringArray = _features(section)
		if features.has(_FEATURE) == _options[section].button_pressed:
			continue
		if _options[section].button_pressed:
			features.append(_FEATURE)
		else:
			while features.has(_FEATURE):
				features.remove_at(features.find(_FEATURE))
		changes[section] = ",".join(features)
	return changes


func _stale() -> bool:
	if _snapshot == _fingerprint() and not _review.disabled:
		return false
	refresh(_plugin)
	_message.text = "Project settings changed. Review the refreshed selections before applying."
	return true


func _settings_changed() -> bool:
	return (
			not _options.is_empty()
			and (
					ProjectSettings.get_setting(_BASE, null) != false
					or ProjectSettings.get_setting(_OVERRIDE, null) != true
			)
	)


func _preview() -> void:
	if _review.disabled or _stale():
		return
	var summary: PackedStringArray
	if _register.button_pressed:
		summary.append("Register GameUpdater → " + _SCRIPT)
	if _settings_changed():
		summary.append("Set %s = false and %s = true." % [_BASE, _OVERRIDE])
	var changes: Dictionary[String, String] = _preset_changes()
	for section: String in changes:
		var action: String = "Enable" if _options[section].button_pressed else "Disable"
		summary.append("%s %s on %s" % [action, _FEATURE, _options[section].text])
	if summary.is_empty():
		_message.text = "No changes selected."
		return
	if not changes.is_empty():
		summary.append("Save export_presets.cfg and reopen the editor before exporting.")
	_changes.dialog_text = "\n".join(summary)
	_changes.popup_centered()


func _save_presets(changes: Dictionary[String, String]) -> Error:
	# Godot 4.7 exposes get_custom_features() but no setter. Keep the existing
	# preset file intact until a complete replacement is ready on the same disk.
	for section: String in changes:
		_presets.set_value(section, "custom_features", changes[section])
	var temp: String = "res://.gdupdater-%d.tmp" % Time.get_ticks_usec()
	var result: Error = _presets.save(temp)
	if result == OK:
		var saved: ConfigFile = ConfigFile.new()
		if saved.load(temp) != OK or saved.encode_to_text() != _presets.encode_to_text():
			result = ERR_FILE_CORRUPT
	if result == OK and _snapshot != _fingerprint():
		result = ERR_BUSY
	if result == OK:
		result = DirAccess.rename_absolute(temp, _PRESETS)
	if result != OK and FileAccess.file_exists(temp):
		DirAccess.remove_absolute(temp)
	return result


func _apply() -> void:
	if _stale():
		return
	var changes: Dictionary[String, String] = _preset_changes()
	if not changes.is_empty() and _save_presets(changes) != OK:
		refresh(_plugin)
		_message.text = "Could not save export_presets.cfg. Check permissions and review again."
		return
	var register: bool = _register.button_pressed and _autoload().is_empty()
	var settings: bool = _settings_changed()
	if register:
		_plugin.add_autoload_singleton("GameUpdater", _SCRIPT)
	if settings:
		ProjectSettings.set_setting(_BASE, false)
		ProjectSettings.set_setting(_OVERRIDE, true)
	var result: Error = ProjectSettings.save() if register or settings else OK
	refresh(_plugin)
	if result != OK:
		_message.text = "Could not save project.godot. Check permissions and both project files."
	elif changes.is_empty():
		_message.text = "Project settings saved."
	else:
		_message.text = "Saved. Reopen the editor before editing presets or exporting."
