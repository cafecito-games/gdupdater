# Windows native trial

Run `task test:trial:windows` from the repository root on x86-64 Windows with a desktop session. Install Go 1.26, Task 3, gdkit 0.17.0 and the stock Godot 4.7.2 editor with matching Windows export templates. Put Task and gdkit on PATH. Set `GODOT` to the absolute path of the editor's `_console.exe` wrapper. The player exports and supervisor both use the Windows GUI subsystem.

The [Windows native trial workflow](../../.github/workflows/windows-trial.yml) installs pinned downloads on a fresh hosted runner. For software rendering it sets `GALLIUM_DRIVER=llvmpipe` and points `GDUPDATER_MESA` at a directory containing only the x64 Mesa `opengl32.dll` and `libgallium_wgl.dll`. Omit these variables on a machine with working OpenGL 3.3. The test copies any files from this directory beside each temporary executable, so use a trusted installation.

## What a passing run establishes

- The probe exports three separate PCKs. Each running game reads its own build from an exported resource and writes a process-specific marker after a rendered frame on the Windows display server.
- The installation path contains spaces and Japanese characters. A real DLL in 41 remains open without delete sharing. A separate blocked selector replacement exhausts bounded retries and leaves the old selector intact.
- The game starts the GUI helper through Godot's nonblocking pipe API. The helper takes an exclusive file handle, checks the launching process image and waits for the original process handle to signal. Another supervisor cannot enter during handoff.
- Build 42 acknowledges the random trial token after rendering. Only then does the helper replace the flushed selector through `MoveFileExW` on the same volume. Build 43 exits with code 43 before acknowledging. The supervisor observes that exit, leaves 42 selected and starts 42 once. The test logs the process IDs and checks the frame counts.

This is a local milestone 2 probe. The test driver supplies the install layout and consent markers. It exercises native operations independently of the signed feed. The helper understands only these three builds. Production packaging, the full addon protocol, Authenticode continuity, durable recovery after power loss, and player-facing shortcuts still require separate Windows acceptance tests. Do not ship this fixture with a game.
