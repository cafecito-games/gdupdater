# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

class_name GDUpdateError
extends RefCounted
## A failed operation, suitable for localization by code.

## Stable machine-readable error code.
var code: String
## Safe fallback text for the player.
var message: String
## Whether repeating the operation may succeed.
var retryable: bool


func _init(error_code: String, description: String, may_retry: bool) -> void:
	code = error_code
	message = description
	retryable = may_retry
