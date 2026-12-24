// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#include "platform.h"

#include <godot_cpp/classes/os.hpp>

#include <climits>
#include <cstdlib>
#include <fcntl.h>
#include <libgen.h>
#include <pthread.h>
#include <sys/stat.h>
#include <unistd.h>

namespace gdupdater {

static constexpr char LEASE_ENV[] = "GDUPDATER_LEASE";
static int lease = -1;
static thread_local bool launching_agent = false;

// Stock Godot forks synchronously in execute_with_pipe. Clear close-on-exec
// only in that child. Never change the parent's descriptor flags to spawn.
static void after_fork_child() {
	if (launching_agent && fcntl(lease, F_SETFD, 0) < 0) {
		_exit(1);
	}
}

static int launcher_fd() {
	const char *value = getenv(LEASE_ENV);
	if (!value || *value < '0' || *value > '9') {
		return -1;
	}
	char *end;
	const long fd = strtol(value, &end, 10);
	return *end || fd < 3 || fd > INT_MAX ? -1 : static_cast<int>(fd);
}

bool prepare() {
	if (lease >= 0) {
		return true;
	}
	const int fd = launcher_fd();
	unsetenv(LEASE_ENV);
	if (fd < 0) {
		return false;
	}

	// Validate the directory against game/versions/<build>/<executable>
	// before touching a descriptor named by the environment.
	char path[PATH_MAX];
	const ssize_t n = readlink("/proc/self/exe", path, sizeof(path));
	if (n < 0 || n == static_cast<ssize_t>(sizeof(path))) {
		return false;
	}
	path[n] = 0;
	struct stat held, game;
	if (fstat(fd, &held) || stat(dirname(dirname(dirname(path))), &game) ||
			!S_ISDIR(held.st_mode) || held.st_dev != game.st_dev || held.st_ino != game.st_ino) {
		return false;
	}
	if (fcntl(fd, F_SETFD, FD_CLOEXEC) || pthread_atfork(nullptr, nullptr, after_fork_child)) {
		return false;
	}
	lease = fd;
	return true;
}

godot::Dictionary start_agent(const godot::String &path) {
	if (lease < 0 || setenv(LEASE_ENV, godot::String::num_int64(lease).utf8().get_data(), 1) != 0) {
		return {};
	}
	launching_agent = true;
	godot::Dictionary handles = godot::OS::get_singleton()->execute_with_pipe(path, {}, false);
	launching_agent = false;
	unsetenv(LEASE_ENV);
	return handles;
}

} // namespace gdupdater
