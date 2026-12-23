# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

@tool
extends EditorPlugin
## Enabled as a second plugin only in the isolated editor test project.

var _panel: AcceptDialog
var _fixture: String = OS.get_environment("GDUPDATER_EDITOR_TEST_DIR")


func _enter_tree() -> void:
	_run.call_deferred()


func _run() -> void:
	await get_tree().create_timer(1.2).timeout
	var original: String = str(ProjectSettings.get_setting("autoload/GameUpdater"))
	assert(original == "*res://addons/gdupdater/game_updater.gd")
	assert(_menu(false) == 1)
	EditorInterface.set_plugin_enabled("gdupdater", false)
	await get_tree().process_frame
	assert(_menu(false) == 0)
	assert(ProjectSettings.get_setting("autoload/GameUpdater") == original)
	EditorInterface.set_plugin_enabled("gdupdater", true)
	await get_tree().process_frame
	assert(_menu(true) == 1)
	_panel = EditorInterface.get_base_control().find_child(
			"GDUpdaterPanel",
			true,
			false
	) as AcceptDialog
	assert(_panel != null and _panel.visible)
	await _done()
	assert(_button("Register").disabled)
	await _setup_checks(original)
	var config: ConfigFile = ConfigFile.new()
	assert(config.load("res://addons/gdupdater/plugin.cfg") == OK)
	var version: String = str(config.get_value("plugin", "version", ""))
	assert(not version.strip_edges().is_empty())
	var status: Label = _panel.find_child("ToolStatus", true, false) as Label
	if _fixture.is_empty():
		assert(status.text.begins_with("GDUpdater needs CLI %s for " % version))
		assert("Reinstall" in status.text)
		assert(_button("check_prepare").disabled and not _button("ReviewSetup").disabled)
		await _register_checks()
	else:
		await _done()
		assert(status.text.begins_with("GDUpdater %s  •  " % version))
		await _release_checks()
	var registered: String = str(ProjectSettings.get_setting("autoload/GameUpdater"))
	assert(registered.begins_with("*"))
	var path: String = registered.trim_prefix("*")
	if path.begins_with("uid://"):
		path = ResourceUID.uid_to_path(path)
	assert(path == original.trim_prefix("*"))
	EditorInterface.set_plugin_enabled("gdupdater", false)
	await get_tree().process_frame
	assert(not is_instance_valid(_panel))
	assert(_menu(false) == 0 and ProjectSettings.get_setting("autoload/GameUpdater") == registered)
	print("GDUpdater editor checks passed")
	get_tree().quit()


func _menu(activate: bool) -> int:
	var count: int = 0
	for node: Node in get_tree().root.find_children("*", "PopupMenu", true, false):
		var menu: PopupMenu = node as PopupMenu
		for index: int in range(menu.item_count):
			if menu.get_item_text(index) == "GDUpdater":
				count += 1
				if activate:
					menu.index_pressed.emit(index)
	return count


func _button(id: String) -> Button:
	return _panel.find_child(id, true, false) as Button


func _field(id: String, value: String) -> void:
	var field: LineEdit = _panel.find_child(id, true, false) as LineEdit
	field.text = value
	field.text_changed.emit(value)


func _dialog(id: String) -> ConfirmationDialog:
	return _panel.find_child(id, true, false) as ConfirmationDialog


func _result() -> String:
	var field: TextEdit = _panel.find_child("Result", true, false) as TextEdit
	return field.text


func _done() -> void:
	var progress: ProgressBar = _panel.find_child("OperationProgress", true, false) as ProgressBar
	while progress.visible:
		await get_tree().process_frame
	print(_result().get_slice("\n", 0))


func _setup_checks(original: String) -> void:
	await get_tree().create_timer(1.1).timeout
	var source: String = "res://export_presets.cfg"
	var before: String = FileAccess.get_sha256(source)
	var option: Button = _button("Direct0")
	var enabled: bool = not option.button_pressed
	option.button_pressed = enabled
	_button("ReviewSetup").pressed.emit()
	var confirm: ConfirmationDialog = _dialog("ConfirmSetup")
	assert(confirm.visible and FileAccess.get_sha256(source) == before)
	# A conflicting manual autoload appeared between preview and confirmation.
	ProjectSettings.set_setting("autoload/GameUpdater", "*res://orchard.gd")
	confirm.hide()
	confirm.confirmed.emit()
	assert(ProjectSettings.get_setting("autoload/GameUpdater") == "*res://orchard.gd")
	assert(_button("ReviewSetup").disabled and FileAccess.get_sha256(source) == before)
	ProjectSettings.set_setting("autoload/GameUpdater", original)
	ProjectSettings.clear("gdupdater/enabled")
	ProjectSettings.clear("gdupdater/enabled.gdupdater_direct")
	assert(ProjectSettings.save() == OK)
	_panel.hide()
	assert(_menu(true) == 1)
	await get_tree().create_timer(1.1).timeout
	_button("Direct0").button_pressed = enabled
	_button("ReviewSetup").pressed.emit()
	assert(confirm.visible)
	confirm.hide()
	confirm.confirmed.emit()
	var config: ConfigFile = ConfigFile.new()
	assert(config.load(source) == OK)
	assert(("gdupdater_direct" in str(config.get_value("preset.0", "custom_features"))) == enabled)
	assert(ProjectSettings.get_setting("autoload/GameUpdater") == original)
	assert(ProjectSettings.get_setting("gdupdater/enabled") == false)
	assert(ProjectSettings.get_setting("gdupdater/enabled.gdupdater_direct") == true)
	await get_tree().create_timer(1.1).timeout


func _register_checks() -> void:
	# Only the disposable test project exercises a first registration.
	remove_autoload_singleton("GameUpdater")
	assert(ProjectSettings.save() == OK)
	_panel.hide()
	assert(_menu(true) == 1)
	await get_tree().create_timer(1.1).timeout
	assert(not _button("Register").disabled)
	_button("Register").button_pressed = true
	_button("ReviewSetup").pressed.emit()
	var confirm: ConfirmationDialog = _dialog("ConfirmSetup")
	assert(confirm.visible and not ProjectSettings.has_setting("autoload/GameUpdater"))
	confirm.hide()
	confirm.confirmed.emit()
	assert(_button("Register").disabled)
	assert(ProjectSettings.has_setting("autoload/GameUpdater"))


func _release_checks() -> void:
	_field("Config", _fixture.path_join("orchard.toml"))
	_field("Export", _fixture.path_join("export"))
	_field("Root", _fixture.path_join("keys/root.json"))
	_field("Build", "42")
	_field("Version", "0.6.0")
	_field("Prepared", _fixture.path_join("prepared"))
	_field("Packages", _fixture.path_join("packages"))
	_field("Repository", _fixture.path_join("repository"))
	_field("Minimum", "40")
	assert(_button("prepare").disabled and not _button("check_prepare").disabled)
	_button("check_prepare").pressed.emit()
	await _done()
	assert(not _button("prepare").disabled and "feed" in _result())
	assert(not DirAccess.dir_exists_absolute(_fixture.path_join("prepared")))
	_button("prepare").pressed.emit()
	await _done()
	assert("Completed prepare" in _result())
	_button("package").pressed.emit()
	await _done()
	assert("Completed package" in _result() and "initial.tar.gz" in _result())
	assert(_button("publish").disabled)
	_button("check_publish").pressed.emit()
	await _done()
	assert(not _button("publish").disabled)
	_field("Minimum", "39")
	assert(_button("publish").disabled)
	# An empty minimum leaves the choice to the publisher.
	_field("Minimum", "")
	_button("check_publish").pressed.emit()
	await _done()
	assert(not _button("publish").disabled)
	_field("Minimum", "40")
	var timestamp: String = _fixture.path_join("repository/metadata/timestamp.json")
	var before: String = FileAccess.get_sha256(timestamp)
	_button("check_publish").pressed.emit()
	await _done()
	_button("publish").pressed.emit()
	var confirm: ConfirmationDialog = _dialog("ConfirmPublication")
	assert(confirm.visible and "build 42" in confirm.dialog_text)
	assert(FileAccess.get_sha256(timestamp) == before)
	confirm.hide()
	confirm.confirmed.emit()
	while _result().begins_with("Running check publish"):
		await get_tree().process_frame
	assert(_result().begins_with("Running publish"))
	_panel.hide()
	await _done()
	assert("Completed publish" in _result() and FileAccess.get_sha256(timestamp) != before)
	assert(_menu(true) == 1)
	await _done()
	assert("Completed publish" in _result())
	_field("Remote", "https://hidden@example.com/download")
	_button("verify").pressed.emit()
	assert("credentials" in _result() and "hidden" not in _result())
	_field("Remote", "")
	_button("verify").pressed.emit()
	await _done()
	assert("Completed verify" in _result())
