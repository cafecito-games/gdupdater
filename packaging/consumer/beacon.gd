# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

extends Label
## Standalone smoke game used with the downloaded addon in a clean project.


func _ready() -> void:
	text = "Beacon"
	if OS.has_feature("editor") or not GameUpdater.is_enabled():
		GameUpdater.confirm_startup()
		print("BEACON_INACTIVE")
		get_tree().quit()
		return
	if (
			FileAccess.file_exists("res://addons/gdupdater/bin/linux-x86_64/gdupdater")
			or ResourceLoader.exists("res://addons/gdupdater/editor/plugin.gd")
	):
		get_tree().quit(14)
		return
	GameUpdater.startup_confirmed.connect(_on_confirmed)
	GameUpdater.failed.connect(_on_failure)
	GameUpdater.update_available.connect(_offer)
	GameUpdater.update_ready.connect(_restart)
	GameUpdater.handoff_ready.connect(_leave)
	text = "Beacon %d" % GameUpdater.get_build()
	await RenderingServer.frame_post_draw
	GameUpdater.confirm_startup()


func _on_confirmed() -> void:
	var build: int = GameUpdater.get_build()
	var record: FileAccess = FileAccess.open("user://confirmed-%d" % build, FileAccess.WRITE)
	if record == null or not record.store_line("confirmed"):
		get_tree().quit(12)
		return
	record.close()
	if build == 8:
		GameUpdater.check_for_updates()
	else:
		_leave()


func _offer(release: GDUpdateRelease) -> void:
	if release.build != 15 or not release.required:
		get_tree().quit(13)
		return
	GameUpdater.download()


func _restart(_release: GDUpdateRelease) -> void:
	GameUpdater.install_and_restart()


func _leave() -> void:
	get_tree().quit()


func _on_failure(problem: GDUpdateError) -> void:
	print("BEACON_FAILURE ", problem.code)
	get_tree().quit(11)
