// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#pragma once

#include <godot_cpp/variant/dictionary.hpp>
#include <godot_cpp/variant/string.hpp>

namespace gdupdater {

// Called once at startup, before any other autoload can spawn processes.
bool prepare();
godot::Dictionary start_agent(const godot::String &path);

} // namespace gdupdater
