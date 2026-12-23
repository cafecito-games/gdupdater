# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

class_name GDUpdateRelease
extends RefCounted
## A read-only snapshot of a signed release selected by the helper.

## Monotonic build number in the configured channel and target.
var build: int:
	get:
		return _fields["build"]

## Human-facing label. Multiple builds can share a label.
var version: String:
	get:
		return str(_fields["version"])

## Distribution channel, fixed for an installation.
var channel: String:
	get:
		return str(_fields["channel"])

## Authenticated package length, also used for progress.
var size_bytes: int:
	get:
		return _fields["size_bytes"]

## True when the installed build is below this release's minimum.
var required: bool:
	get:
		return _fields["required"] == true

## Optional untrusted text. Never render as rich text or executable markup.
var notes: String:
	get:
		return str(_fields.get("notes", ""))

var _fields: Dictionary[String, Variant]


func _init(fields: Dictionary[String, Variant]) -> void:
	_fields = fields.duplicate()
	_fields.make_read_only()
