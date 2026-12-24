# GDUpdater native runtime

The extension follows the [Godot C++ template](https://github.com/godotengine/godot-cpp-template)
and uses the stock 4.7 API. The repository pins godot-cpp 10.0.0-stable
as a submodule. Only GDUpdater contributors need to build it.

## Build and test

Run these commands from the repository root after the
[Linux setup](../README.md#try-the-exported-game). For Windows or macOS,
initialize the same submodule, install [SCons](requirements.txt) in a Python
virtual environment, and put its executables on PATH. Use MSVC on Windows
x86-64 or Xcode Command Line Tools on Apple Silicon. Set `GODOT` to the
stock editor executable, using the console executable on Windows.

```sh
task build:native
task test:native
```

The [SConstruct](../SConstruct) selects the host implementation, uses
[build_profile.json](build_profile.json) to limit generated bindings, and
writes the library and [manifest](../internal/bundle/gdupdater-native.gdextension)
to `out/bin`. On Linux, `task build` and `task dist` both use the same
`scons target=template_release arch=x86_64` build. The publisher embeds the
manifest in the CLI and installs it beside the library only during `prepare`.
Keeping the manifest outside the addon prevents automatic loading in the editor.

## Runtime boundary

[RuntimePlatform](../addons/gdupdater/runtime_platform.gd) resolves the
installation layout and exposes the same helper launch to the autoload and
pipe transport. On Linux it loads `GDUpdaterNative` before inspecting release
metadata. The native interface has two main-thread operations.

- `prepare()` validates the launcher's open directory against the running
  executable, marks the descriptor close-on-exec and returns the fixed agent
  path. An invalid or missing descriptor leaves the updater disabled.
- `start_agent()` takes no path or arguments. It opens nonblocking Godot
  pipes to that agent and returns the handles and process ID. A thread-local
  flag permits descriptor inheritance in this fork alone. Other children,
  including browsers, cannot retain the lock.

Windows and macOS use Godot's regular pipe API. Their native implementations
build and run in the host smoke tests. They stay out of release packages
until a feature needs them. Keep new platform code in [src/platform](src/platform),
register bindings in [register_types.cpp](src/register_types.cpp), and add
any required Godot classes to the build profile. The update protocol, state
machine and game-facing signals remain in GDScript.
