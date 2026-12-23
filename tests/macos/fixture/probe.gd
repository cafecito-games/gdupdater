# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

extends Label
## Records which bundle rendered, then simulates a startup failure for build 42.


func _ready() -> void:
	var build: String = FileAccess.get_file_as_string("res://build.txt").strip_edges()
	if build not in ["41", "42"]:
		get_tree().quit(24)
		return
	text = "Orchard  /  Build %s" % build
	await RenderingServer.frame_post_draw
	print("GDUPDATER_PROBE_%s" % build)
	get_tree().quit(23 if build == "42" else 0)
