// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#include "platform.h"

#include <godot_cpp/classes/os.hpp>
#include <godot_cpp/classes/ref_counted.hpp>
#include <godot_cpp/core/class_db.hpp>
#include <godot_cpp/godot.hpp>

using namespace godot;

// Keep the executable fixed. Callers must never be able to pass the launcher's
// installation lock to an arbitrary program.
class GDUpdaterNative : public RefCounted {
	GDCLASS(GDUpdaterNative, RefCounted)

	String agent;

protected:
	static void _bind_methods() {
		ClassDB::bind_method(D_METHOD("prepare"), &GDUpdaterNative::prepare);
		ClassDB::bind_method(D_METHOD("start_agent"), &GDUpdaterNative::start_agent);
	}

public:
	String prepare() {
		OS *os = OS::get_singleton();
		if (os->get_thread_caller_id() != os->get_main_thread_id()) {
			return {};
		}
		if (agent.is_empty() && gdupdater::prepare()) {
			const String dir = os->get_executable_path().get_base_dir();
#ifdef MACOS_ENABLED
			agent = dir.get_base_dir().path_join("Helpers/gdupdater-agent");
#elif defined(WINDOWS_ENABLED)
			agent = dir.path_join("gdupdater-agent.exe");
#else
			agent = dir.path_join("gdupdater-agent");
#endif
		}
		return agent;
	}

	Dictionary start_agent() const {
		OS *os = OS::get_singleton();
		if (os->get_thread_caller_id() != os->get_main_thread_id() || agent.is_empty()) {
			return {};
		}
		return gdupdater::start_agent(agent);
	}
};

static void initialize(ModuleInitializationLevel level) {
	if (level == MODULE_INITIALIZATION_LEVEL_SCENE) {
		GDREGISTER_CLASS(GDUpdaterNative);
	}
}

extern "C" GDExtensionBool GDE_EXPORT gdupdater_library_init(
		GDExtensionInterfaceGetProcAddress get_proc_address,
		GDExtensionClassLibraryPtr library, GDExtensionInitialization *initialization) {
	GDExtensionBinding::InitObject init(get_proc_address, library, initialization);
	init.register_initializer(initialize);
	init.set_minimum_library_initialization_level(MODULE_INITIALIZATION_LEVEL_SCENE);
	return init.init();
}
