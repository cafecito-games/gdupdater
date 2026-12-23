// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Compiled for each test export against the stock editor's generated header.
// The build comes from this native library, independently of the PCK.
#define _POSIX_C_SOURCE 200809L
#include <stdlib.h>
#include "gdextension_interface.h"

#ifdef _WIN32
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#define EXPORT __declspec(dllexport)
#else
#define EXPORT __attribute__((visibility("default")))
#endif

#if !defined(ORCHARD_BUILD) || ORCHARD_BUILD < 1
#error "Define ORCHARD_BUILD with the numeric build of this export."
#endif
#define STRINGIFY(n) #n
#define BUILD_STRING(n) STRINGIFY(n)

static void initialize(void *data, GDExtensionInitializationLevel level) {
    (void)data;
    if (level != GDEXTENSION_INITIALIZATION_SCENE) {
        return;
    }
#ifdef _WIN32
    SetEnvironmentVariableA("ORCHARD_NATIVE_BUILD", BUILD_STRING(ORCHARD_BUILD));
#else
    setenv("ORCHARD_NATIVE_BUILD", BUILD_STRING(ORCHARD_BUILD), 1);
#endif
}

static void deinitialize(void *data, GDExtensionInitializationLevel level) {
    (void)data;
    (void)level;
}

// orchard_init registers the scene initialization callback with Godot.
EXPORT GDExtensionBool orchard_init(GDExtensionInterfaceGetProcAddress lookup,
                                    GDExtensionClassLibraryPtr library,
                                    GDExtensionInitialization *init) {
    (void)lookup;
    (void)library;
    init->minimum_initialization_level = GDEXTENSION_INITIALIZATION_SCENE;
    init->userdata = NULL;
    init->initialize = initialize;
    init->deinitialize = deinitialize;
    return 1;
}
