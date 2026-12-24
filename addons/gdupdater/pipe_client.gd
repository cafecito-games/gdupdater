# gdkit:license:begin
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# gdkit:license:end

extends RefCounted
## Main-thread, bounded, nonblocking JSON Lines transport for one helper.

## One complete decoded frame received on stdout.
signal message(fields: Dictionary[String, Variant])
## The helper exited, stalled, or sent a malformed frame.
signal disconnected

## Platform-specific launch support for prepared exports.
const RuntimePlatform = preload("runtime_platform.gd")
const _MAX_LINE: int = 65536
const _WRITE_TIMEOUT_MS: int = 5000

var _retry_writes: bool
var _pid: int
var _pipe: FileAccess
var _stderr: FileAccess
var _partial: PackedByteArray
var _pending: Array[PackedByteArray]
var _deadline: int


## Attach the nonblocking transport to the platform's update helper.
func start(platform: RuntimePlatform) -> bool:
	var handles: Dictionary[String, Variant] = platform.start_agent()
	_retry_writes = platform.retry_writes
	if handles.is_empty():
		return false
	_pid = handles["pid"]
	_pipe = handles["stdio"]
	_stderr = handles["stderr"]
	return true


## Queue one small pipe write. Only cancellation can overlap.
func send(fields: Dictionary[String, Variant]) -> void:
	var line: PackedByteArray = (JSON.stringify(fields) + "\n").to_utf8_buffer()
	if line.size() > 4096 or _pending.size() >= 2:
		_fail()
		return
	if _pending.is_empty():
		_deadline = Time.get_ticks_msec() + _WRITE_TIMEOUT_MS
	_pending.append(line)


## Drain both streams and retry backpressured writes without stalling a frame.
func poll() -> void:
	var available: int = mini(_stderr.get_length(), _MAX_LINE)
	if available > 0:
		_stderr.get_buffer(available)
	available = mini(_pipe.get_length(), _MAX_LINE)
	if available > 0:
		_receive(_pipe.get_buffer(available))
	if _pipe == null:
		return
	if not OS.is_process_running(_pid) and _pipe.get_length() == 0:
		_fail()
	elif not _pending.is_empty():
		if _pipe.store_buffer(_pending[0]):
			_pending.pop_front()
		elif not _retry_writes or Time.get_ticks_msec() >= _deadline:
			_fail()


## Close both pipes and return the PID for nonblocking reaping. Never kill a supervisor.
func close() -> int:
	if _pipe != null:
		_pipe.close()
		_stderr.close()
		_pipe = null
		_stderr = null
	return _pid


func _fail() -> void:
	close()
	_partial.clear()
	_pending.clear()
	disconnected.emit()


func _receive(chunk: PackedByteArray) -> void:
	_partial.append_array(chunk)
	var start: int = 0
	var end: int = _partial.find(10)
	while end >= 0 and end - start < _MAX_LINE:
		var frame: PackedByteArray = _partial.slice(start, end)
		var line: String = frame.get_string_from_utf8()
		var parsed: Variant = JSON.parse_string(line)
		if not parsed is Dictionary or line.to_utf8_buffer() != frame:
			_fail()
			return
		var fields: Dictionary[String, Variant]
		for key: String in parsed:
			fields[key] = parsed[key]
		message.emit(fields)
		start = end + 1
		# A handler closed the pipe. Anything buffered after its frame belongs
		# to a helper nobody is listening to any more.
		if _pipe == null:
			_partial.clear()
			return
		end = _partial.find(10, start)
	_partial = _partial.slice(start)
	if _partial.size() >= _MAX_LINE:
		_fail()
