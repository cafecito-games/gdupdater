# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

@tool
extends AcceptDialog
## Nonblocking project setup and release panel for the pinned CLI.

## One short-lived, nonblocking CLI operation.
const CLI = preload("cli.gd")
## Setup page for reviewed project mutations.
const Setup = preload("setup.gd")

var _setup: Setup = Setup.new()
var _tabs: TabContainer = TabContainer.new()
var _target: OptionButton = OptionButton.new()
var _fields: Dictionary[String, LineEdit]
var _actions: Dictionary[String, Button]
var _preview: Dictionary[String, String]
var _confirm: ConfirmationDialog = ConfirmationDialog.new()
var _result: TextEdit = TextEdit.new()
var _progress: ProgressBar = ProgressBar.new()
var _tool: Label = Label.new()
var _copy: Button = Button.new()
var _command: String
var _compatible: bool
var _busy: bool
var _revision: int


func _ready() -> void:
	name = "GDUpdaterPanel"
	title = "GDUpdater"
	get_ok_button().text = "Close"
	var body: VBoxContainer = VBoxContainer.new()
	add_child(body)
	_tool.name = "ToolStatus"
	_tool.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
	body.add_child(_tool)
	_tabs.size_flags_vertical = Control.SIZE_EXPAND_FILL
	body.add_child(_tabs)
	var setup: VBoxContainer = _tab("Project")
	setup.add_child(_setup)
	_prepare_tab()
	_publish_tab()
	_progress.indeterminate = true
	_progress.name = "OperationProgress"
	_progress.show_percentage = false
	_progress.custom_minimum_size.y = 5 * EditorInterface.get_editor_scale()
	_progress.visible = false
	body.add_child(_progress)
	_result.name = "Result"
	_result.editable = false
	_result.wrap_mode = TextEdit.LINE_WRAPPING_BOUNDARY
	_result.custom_minimum_size.y = 154 * EditorInterface.get_editor_scale()
	body.add_child(_result)
	_copy.text = "Copy CI command"
	_copy.name = "CopyCommand"
	_copy.disabled = true
	_copy.pressed.connect(_copy_command)
	body.add_child(_copy)
	_confirm.name = "ConfirmPublication"
	_confirm.title = "Publish to the local repository?"
	_confirm.ok_button_text = "Publish"
	_confirm.confirmed.connect(_authorize.bind("publish"))
	add_child(_confirm)
	_update_buttons()


## Show project status and check the native tool only after explicit menu invocation.
func open_for(plugin: EditorPlugin) -> void:
	_setup.refresh(plugin)
	popup_centered_clamped(Vector2i(Vector2(760, 740) * EditorInterface.get_editor_scale()), 0.9)
	if not _busy:
		if not _result.text.begins_with("Completed "):
			_edited()
		_dispatch("version")


func _tab(label: String) -> VBoxContainer:
	var scroll: ScrollContainer = ScrollContainer.new()
	scroll.name = label
	scroll.horizontal_scroll_mode = ScrollContainer.SCROLL_MODE_DISABLED
	_tabs.add_child(scroll)
	var stack: VBoxContainer = VBoxContainer.new()
	stack.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	scroll.add_child(stack)
	return stack


func _note(stack: VBoxContainer, value: String) -> void:
	var note: Label = Label.new()
	note.text = value
	note.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
	stack.add_child(note)


func _row(stack: VBoxContainer, caption: String) -> HBoxContainer:
	var row: HBoxContainer = HBoxContainer.new()
	stack.add_child(row)
	var label: Label = Label.new()
	label.text = caption
	label.custom_minimum_size.x = 164 * EditorInterface.get_editor_scale()
	row.add_child(label)
	return row


func _field(
		stack: VBoxContainer,
		key: String,
		caption: String,
		value: String = "",
		browse: String = ""
) -> void:
	var row: HBoxContainer = _row(stack, caption)
	var field: LineEdit = LineEdit.new()
	field.name = key
	field.text = value
	field.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	field.text_changed.connect(_edited.unbind(1))
	row.add_child(field)
	_fields[key] = field
	if not browse.is_empty():
		var button: Button = Button.new()
		button.text = "Browse…"
		button.pressed.connect(_browse.bind(field, browse))
		row.add_child(button)


func _browse(field: LineEdit, mode: String) -> void:
	var picker: EditorFileDialog = EditorFileDialog.new()
	picker.access = EditorFileDialog.ACCESS_FILESYSTEM
	if mode == "directory":
		picker.file_mode = EditorFileDialog.FILE_MODE_OPEN_DIR
		picker.dir_selected.connect(_selected.bind(picker, field))
	else:
		picker.file_mode = EditorFileDialog.FILE_MODE_OPEN_FILE
		picker.add_filter("*." + mode)
		picker.file_selected.connect(_selected.bind(picker, field))
	picker.canceled.connect(picker.queue_free)
	add_child(picker)
	picker.popup_centered_ratio(0.7)


func _selected(path: String, picker: EditorFileDialog, field: LineEdit) -> void:
	field.text = path
	_edited()
	picker.queue_free()


func _action(row: HBoxContainer, action: String, label: String) -> void:
	var button: Button = Button.new()
	button.name = action
	button.text = label
	button.pressed.connect(_pressed.bind(action))
	row.add_child(button)
	_actions[action] = button


func _prepare_tab() -> void:
	var stack: VBoxContainer = _tab("Prepare")
	_note(stack, "Export to an empty folder first. Relative paths start at the project directory.")
	_field(stack, "Config", "Project TOML", "", "toml")
	_field(stack, "Export", "Fresh export", "", "directory")
	_field(stack, "Root", "Trusted public root", "", "json")
	_target.name = "Target"
	for target: String in ["linux-x86_64", "windows-x86_64", "macos-arm64"]:
		_target.add_item(target)
	_target.item_selected.connect(_edited.unbind(1))
	_row(stack, "Target").add_child(_target)
	_field(stack, "Channel", "Channel", "stable")
	_field(stack, "Build", "Build number")
	_field(stack, "Version", "Display version")
	_field(stack, "Prepared", "Prepared directory")
	var row: HBoxContainer = HBoxContainer.new()
	stack.add_child(row)
	_action(row, "check_prepare", "Validate and preview")
	_action(row, "prepare", "Prepare")
	_note(
			stack,
			"Sign prepared Windows binaries or sign, notarize and staple the prepared Mac app before packaging."
	)
	_field(stack, "Packages", "Packages directory")
	var package_row: HBoxContainer = HBoxContainer.new()
	stack.add_child(package_row)
	_action(package_row, "package", "Package")


func _publish_tab() -> void:
	var stack: VBoxContainer = _tab("Publish and verify")
	_note(
			stack,
			"Use the packaging output from Prepare, or hand its archives and record to CI. Configure signing outside Godot with GDUPDATER_KEYS_DIR."
	)
	_field(stack, "Repository", "Local repository", "", "directory")
	_field(stack, "Minimum", "Minimum build")
	_fields["Minimum"].placeholder_text = "Keep the published minimum"
	var row: HBoxContainer = HBoxContainer.new()
	stack.add_child(row)
	_action(row, "check_publish", "Preview publication")
	_action(row, "publish", "Review and publish…")
	_note(
			stack,
			"Deployment is separate. Verify the local repository or enter a public HTTPS base URL. Both use the public root from Prepare."
	)
	_field(stack, "Remote", "Public feed (optional)")
	var verify_row: HBoxContainer = HBoxContainer.new()
	stack.add_child(verify_row)
	_action(verify_row, "verify", "Verify")


func _path(key: String) -> String:
	var path: String = _fields[key].text
	if path.is_empty() or path.is_absolute_path() and not path.begins_with("res://"):
		return path
	return ProjectSettings.globalize_path("res://".path_join(path.trim_prefix("res://")))


func _args(action: String) -> PackedStringArray:
	var args: PackedStringArray
	match action.trim_prefix("check_"):
		"prepare":
			args = PackedStringArray(
					[
						"prepare",
						"--config",
						_path("Config"),
						"--target",
						_target.get_item_text(_target.selected),
						"--channel",
						_fields["Channel"].text,
						"--build",
						_fields["Build"].text,
						"--version",
						_fields["Version"].text,
						"--root",
						_path("Root"),
						"--input",
						_path("Export"),
						"--output",
						_path("Prepared"),
					]
			)
		"package":
			args = PackedStringArray(
					["package", "--input", _path("Prepared"), "--output", _path("Packages")]
			)
		"publish":
			args = PackedStringArray(
					["publish", "--repository", _path("Repository"), "--input", _path("Packages")]
			)
			# Without the flag the publisher keeps each target's published minimum.
			if not _fields["Minimum"].text.is_empty():
				args.append_array(["--minimum-build", _fields["Minimum"].text])
		"verify":
			var repo: String = _fields["Remote"].text
			if repo.is_empty():
				repo = _path("Repository")
			args = PackedStringArray(["verify", "--repository", repo, "--root", _path("Root")])
	if action.begins_with("check_"):
		args.append("--dry-run")
	if not args.is_empty():
		args.append("--json")
	return args


func _edited() -> void:
	_revision += 1
	_preview.clear()
	_confirm.hide()
	_copy.disabled = true
	if not _busy:
		_result.text = ""
	_update_buttons()


func _update_buttons() -> void:
	for key: String in _actions:
		var needs_preview: bool = key in ["prepare", "publish"] and not _preview.has(key)
		_actions[key].disabled = _busy or not _compatible or needs_preview
	_progress.visible = _busy


func _pressed(action: String) -> void:
	if _actions[action].disabled:
		return
	if action == "verify":
		var url: String = _fields["Remote"].text
		if "@" in url or "?" in url or "#" in url:
			_result.text = "Use a public feed without credentials, query or fragment."
			return
	if action == "publish":
		_confirm.dialog_text = _publication(_preview["publish"])
		_confirm.popup_centered_clamped(Vector2i.ZERO, 0.8)
	elif action == "prepare":
		_authorize(action)
	else:
		_dispatch(action)


func _publication(preview: String) -> String:
	var value: Variant = JSON.parse_string(preview)
	# The publisher reports a minimum only when this publication sets one.
	var minimum: String = "Minimum build unchanged"
	if "minimum_build" in value:
		var build_floor: int = value["minimum_build"]
		minimum = "Minimum build %d" % build_floor
	var lines: PackedStringArray = PackedStringArray([str(value["repository"]), minimum])
	for record: Variant in value["records"]:
		var release: Variant = record["release"]
		var build: int = release["build"]
		lines.append(
				"%s • %s • %s • build %d" % [
					release["game_id"],
					release["channel"],
					release["target"],
					build,
				]
		)
		lines.append("SHA-256 " + str(record["sha256"]))
	return "\n".join(lines)


func _authorize(action: String) -> void:
	if not _busy and _compatible and _preview.has(action):
		_dispatch("check_" + action, _preview[action])


func _dispatch(action: String, approved: String = "") -> void:
	var args: PackedStringArray = _args(action)
	_busy = true
	_update_buttons()
	if action == "version":
		_tool.text = "Checking bundled CLI…"
	else:
		_result.text = "Running " + action.replace("_", " ") + "…"
		_command = CLI.command(args)
		_copy.disabled = false
	# The worker belongs to the editor, so closing the panel cannot stop a commit.
	var runner: CLI = CLI.new()
	EditorInterface.get_base_control().add_child(runner)
	runner.finished.connect(_finished.bind(action, approved, _revision))
	runner.run(args)


func _finished(
		compatible: bool,
		result: Dictionary[String, Variant],
		problem: String,
		action: String,
		approved: String,
		revision: int
) -> void:
	_busy = false
	_compatible = compatible
	_tool.text = "Pinned CLI ready" if compatible else problem
	var command: String = action.trim_prefix("check_")
	if action in ["prepare", "package", "publish"]:
		_preview.clear()
	else:
		_preview.erase(command)
	if not compatible or not problem.is_empty():
		_result.text = problem
	elif revision != _revision:
		_result.text = "Inputs changed. Review the previous command output and preview again."
	elif action == "version":
		_tool.text = "GDUpdater %s  •  %s" % [result["version"], result["host"]]
		if _result.text.is_empty():
			_result.text = "Choose Prepare to validate a fresh Godot export."
	elif action.begins_with("check_"):
		var snapshot: String = JSON.stringify(result)
		if not approved.is_empty() and snapshot == approved and visible:
			_dispatch(command)
			return
		_preview[command] = snapshot
		var heading: String = "Preview — no changes written\n"
		if not approved.is_empty():
			heading = "Preview changed or panel closed. Review again before writing.\n"
		_result.text = heading + JSON.stringify(result, "  ")
	else:
		_result.text = "Completed " + action + "\n" + JSON.stringify(result, "  ")
	_update_buttons()


func _copy_command() -> void:
	DisplayServer.clipboard_set(_command)
