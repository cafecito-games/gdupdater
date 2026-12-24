# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

# Keep godot-cpp's platform toolchains and build just the API used by the addon.
if not File("godot-cpp/SConstruct").exists():
    print("Missing godot-cpp. Run git submodule update --init godot-cpp")
    Exit(1)

SConsignFile("out/.sconsign.dblite")
env = Environment(tools=["default"], PLATFORM="")
env["build_profile"] = File("native/build_profile.json").abspath
env = SConscript("godot-cpp/SConstruct", {"env": env, "api_version": "4.7"})

platform = env["platform"]
if (platform, env["arch"]) not in {("linux", "x86_64"), ("windows", "x86_64"), ("macos", "arm64")}:
    print("GDUpdater supports Linux and Windows x86_64, and macOS arm64.")
    Exit(1)

if platform == "linux":
    env.Append(CCFLAGS=["-pthread"], LINKFLAGS=["-pthread"])
elif platform == "macos":
    env.Replace(SHLIBSUFFIX=".dylib")

env.Append(CPPPATH=["native/src"])
variant = "out/native" + env["suffix"]
VariantDir(variant, "native/src", duplicate=False)
sources = Glob(variant + "/*.cpp")
implementation = "linux" if platform == "linux" else "default"
sources.append(f"{variant}/platform/{implementation}.cpp")
library = env.SharedLibrary(variant + "/gdupdater-native", sources, SHLIBPREFIX="")
Default(env.Install("out/bin", library))
Default(env.Install("out/bin", "internal/bundle/gdupdater-native.gdextension"))
