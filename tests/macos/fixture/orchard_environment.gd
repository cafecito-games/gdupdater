# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

extends Node
## Gives the signed Orchard fixture its private transport files on every launch.
## LaunchServices starts a new environment after each whole-app exchange.


func _enter_tree() -> void:
	var directory: String = OS.get_user_data_dir().path_join("run")
	OS.set_environment("XDG_DATA_HOME", directory)
	OS.set_environment("SSL_CERT_FILE", directory.path_join("origin.pem"))
