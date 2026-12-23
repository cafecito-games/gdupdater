# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

extends Control
## Orchard's first usable screen. The sample has no remote startup dependencies.

const _DRIVER: String = "res://orchard_driver.gd"

var _automated: bool

@onready var _status: Label = %UpdateLabel
@onready var _progress: ProgressBar = %Progress
@onready var _download: Button = %Download
@onready var _check: Button = %Check
@onready var _cancel: Button = %Cancel
@onready var _restart: Button = %Restart


func _ready() -> void:
	var fruit: String = FileAccess.get_file_as_string("res://fruit.txt").strip_edges()
	var title: Label = %Title
	title.text = "Orchard  /  %s" % fruit
	if GameUpdater.is_enabled():
		title.text += "  /  Build %d" % GameUpdater.get_build()
	GameUpdater.update_available.connect(_offer)
	GameUpdater.download_progress.connect(_show_progress)
	GameUpdater.update_ready.connect(_show_restart)
	GameUpdater.failed.connect(_show_failure)
	GameUpdater.handoff_ready.connect(_quit_for_update)
	GameUpdater.state_changed.connect(_refresh_buttons)
	GameUpdater.cancelled.connect(_show_cancelled)
	GameUpdater.up_to_date.connect(_show_current)
	GameUpdater.recovered.connect(_show_recovery)
	_refresh_buttons(GameUpdater.get_state())
	# Only isolated exports made by the integration test contain this script.
	_automated = ResourceLoader.exists(_DRIVER)
	if _automated:
		var driver: Node = Node.new()
		driver.set_script(load(_DRIVER))
		add_child(driver)
		return
	if not GameUpdater.is_enabled():
		_status.text = "Updates disabled for this build"
		return
	await RenderingServer.frame_post_draw
	GameUpdater.confirm_startup()


func _refresh_buttons(state: GameUpdater.State) -> void:
	_check.visible = state in [GameUpdater.State.IDLE, GameUpdater.State.AVAILABLE]
	_download.visible = state == GameUpdater.State.AVAILABLE
	_restart.visible = state == GameUpdater.State.READY
	_cancel.visible = state in [GameUpdater.State.CHECKING, GameUpdater.State.DOWNLOADING]
	_progress.visible = state == GameUpdater.State.DOWNLOADING
	match state:
		GameUpdater.State.CHECKING:
			_status.text = "Checking for updates…"
		GameUpdater.State.DOWNLOADING:
			_progress.value = 0
			_status.text = "Downloading…"
		GameUpdater.State.VERIFYING:
			_status.text = "Verifying update…"
		GameUpdater.State.HANDOFF:
			_status.text = "Restarting…"


func _offer(release: GDUpdateRelease) -> void:
	var policy: String = "required" if release.required else "available"
	_status.text = "Build %d %s" % [release.build, policy]


func _show_progress(received: int, total: int) -> void:
	_progress.value = 100.0 * received / total


func _show_restart(release: GDUpdateRelease) -> void:
	_status.text = "Build %d ready. Restart now or keep playing." % release.build


func _show_failure(problem: GDUpdateError) -> void:
	_status.text = problem.message


func _show_cancelled() -> void:
	_status.text = "Cancelled"


func _show_current() -> void:
	var suppressed: int = GameUpdater.get_suppressed_build()
	if suppressed > 0:
		_status.text = "Skipping build %d after a failed start." % suppressed
	else:
		_status.text = "You're up to date"


func _show_recovery(broken: int, restored: int) -> void:
	_status.text = "Build %d failed to start. Restored build %d." % [broken, restored]


func _on_check_pressed() -> void:
	GameUpdater.check_for_updates()


func _on_download_pressed() -> void:
	GameUpdater.download()


func _on_cancel_pressed() -> void:
	GameUpdater.cancel()


func _on_restart_pressed() -> void:
	# This screen is always safe. A game with sessions should recheck here.
	GameUpdater.install_and_restart()


func _quit_for_update() -> void:
	if not _automated:
		get_tree().quit(0)
