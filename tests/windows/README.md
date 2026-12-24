# Windows native trial

Run `task test:trial:windows` from the repository root on x86-64 Windows with a desktop session. Install Go 1.27, Task 3, gdkit 0.17.0 and the stock Godot 4.7.2 editor with matching Windows export templates. Put Task and gdkit on PATH. Set `GODOT` to the absolute path of the editor's `_console.exe` wrapper. The player exports and supervisor both use the Windows GUI subsystem.

The [Windows workflow](../../.github/workflows/windows.yml) installs pinned downloads on a fresh hosted runner. This probe requests Godot's built-in ANGLE driver because hosted native OpenGL failed to create a window. The [Windows Direct3D software adapter](https://learn.microsoft.com/en-us/windows/win32/direct3d11/direct3d-11-1-features) can render on machines without a GPU. The test logs the adapter and driver reported by Godot.

If the first window fails to initialize, CI can run the entire test again with a fresh export for Vulkan. To reproduce this fallback, set `GDUPDATER_SWIFTSHADER` to the absolute path of a trusted x64 `vk_swiftshader.dll` from Chrome. The fixture copies it beside each executable as `vulkan-1.dll`. Both paths require a Windows display and a real rendered frame. Only the editor runs headless. A private Windows job object bounds cleanup to the test's descendants. Failed runs print the tail of their temporary engine logs.

## What a passing run establishes

- The probe exports three separate PCKs. Each running game reads its own build from an exported resource and writes a process-specific marker after a rendered frame on the Windows display server.
- The installation path contains spaces and Japanese characters. A real DLL in 41 remains open without delete sharing. A separate blocked selector replacement exhausts bounded retries and leaves the old selector intact.
- The game starts the GUI helper through Godot's nonblocking pipe API. The helper takes an exclusive file handle, checks the launching process image and waits for the original process handle to signal. Another supervisor cannot enter during handoff.
- Build 42 acknowledges the random trial token after rendering. Only then does the helper replace the flushed selector through `MoveFileExW` on the same volume. Build 43 exits with code 43 before acknowledging. The supervisor observes that exit, leaves 42 selected and starts 42 once. The test logs the process IDs and checks the frame counts.

This is a local milestone 2 probe. The test driver supplies the install layout and consent markers. It exercises native operations independently of the signed feed. The helper understands only these three builds. For the [native extension build](../../native/README.md), initialize godot-cpp and install SCons first. Use `task test:e2e:windows` for production packaging, the addon protocol, Authenticode checks and the full TUF-signed game scenario. See [validation](../../docs/validation.md) for the boundary between these tests and a publisher-signed distribution. Do not ship this fixture with a game.
