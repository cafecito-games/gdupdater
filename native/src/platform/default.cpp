// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#include "platform.h"

#include <godot_cpp/classes/os.hpp>

namespace gdupdater {

bool prepare() {
	return true;
}

godot::Dictionary start_agent(const godot::String &path) {
	return godot::OS::get_singleton()->execute_with_pipe(path, {}, false);
}

} // namespace gdupdater
