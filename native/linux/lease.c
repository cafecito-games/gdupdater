// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// The launcher execs Godot with the installation lease open. GDScript cannot
// set FD_CLOEXEC and Godot 4.7's execute_with_pipe has no pass-fds argument.
#define _POSIX_C_SOURCE 200809L
#include <fcntl.h>
#include <libgen.h>
#include <limits.h>
#include <pthread.h>
#include <stdlib.h>
#include <sys/stat.h>
#include <unistd.h>
#include "gdextension_interface.h"

static int lease;
static pthread_t main_thread;
static _Thread_local int pass_lease;

static int launcher_fd(void) {
    const char *value = getenv("GDUPDATER_LEASE");
    if (!value || *value < '0' || *value > '9') {
        return -1;
    }
    char *end;
    long fd = strtol(value, &end, 10);
    return *end || fd < 3 || fd > INT_MAX ? -1 : (int)fd;
}

// Only PipeClient restores GDUPDATER_LEASE, around the synchronous fork on
// the main thread. Never open an inheritance window in the parent process.
static void before_fork(void) {
    pass_lease = pthread_equal(pthread_self(), main_thread) && launcher_fd() == lease;
}

static void after_fork_child(void) {
    if (pass_lease && fcntl(lease, F_SETFD, 0) < 0) {
        _exit(1);
    }
}

static void noop(void *data, GDExtensionInitializationLevel level) {
    (void)data;
    (void)level;
}

GDExtensionBool gdupdater_lease_init(GDExtensionInterfaceGetProcAddress lookup,
                                     GDExtensionClassLibraryPtr library,
                                     GDExtensionInitialization *init) {
    (void)lookup;
    (void)library;
    int fd = launcher_fd();
    if (fd < 0) {
        return 0;
    }

    // Validate the directory against game/versions/<build>/<executable>
    // before touching an fd named by the environment.
    char path[PATH_MAX];
    ssize_t n = readlink("/proc/self/exe", path, sizeof(path));
    if (n < 0 || n == sizeof(path)) {
        return 0;
    }
    path[n] = 0;
    struct stat held, game;
    if (fstat(fd, &held) || stat(dirname(dirname(dirname(path))), &game) ||
        !S_ISDIR(held.st_mode) || held.st_dev != game.st_dev || held.st_ino != game.st_ino) {
        return 0;
    }
    lease = fd;
    main_thread = pthread_self();
    if (fcntl(lease, F_SETFD, FD_CLOEXEC) || pthread_atfork(before_fork, NULL, after_fork_child)) {
        return 0;
    }
    init->minimum_initialization_level = GDEXTENSION_INITIALIZATION_SCENE;
    init->userdata = NULL;
    init->initialize = noop;
    init->deinitialize = noop;
    return 1;
}
