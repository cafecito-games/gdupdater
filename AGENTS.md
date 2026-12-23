# Repository Guidelines

## Project Structure

- Edit the Godot runtime and editor plugin in `addons/gdupdater/`. The Orchard sample in `examples/game/` links to this addon.
- `cmd/` contains the publisher CLI, update agent, offline launcher and deployment tool. Shared Go packages in `internal/` handle feeds, archives, installation and recovery.
- `tests/` holds exported-game scenarios, native extensions and platform fixtures. `packaging/` builds manual downloads and GPM slices.
- `skills/gdupdater/` is the agent skill game developers install with `npx skills`. Update it with any change to setup steps, the runtime API, CLI flags or messages it quotes.
- Keep integration guides in `docs/` and artwork such as Patchy in `docs/assets/`. Generated binaries and archives belong in `out/` and `dist/`.

## Build and Development

Use Go 1.27, Task 3, stock Godot 4.7.2 with matching export templates and Cafecito Games gdkit 0.17.0. Follow the [Linux setup](README.md#try-the-exported-game) for pinned tools.

- `task build` builds host tools in `out/bin/`.
- `task format` applies gofmt, gdkit formatting and managed license headers.
- `task check` runs formatting checks, vet, Go tests, race detection, Godot diagnostics and the build.
- `task dist && task test:dist` builds and installs the manual and GPM packages on Linux. Use GPM 0.6.0.

## Coding Style

Use tabs for indentation in Go and GDScript. Follow Go naming conventions and document exported identifiers. Use strictly typed GDScript, PascalCase class names and snake_case methods and files. Document public methods, signals and properties with `##` comments. Run `task godot` to check lint, formatting, UIDs, scenes and architecture.

## Testing

Place Go tests beside the code in `*_test.go` files. Name cases `TestBehavior` and run `task test` or a focused command such as `go test ./internal/agent`.

For updater changes, run `task test:e2e:linux` under the documented Xvfb setup. Expect Orchard to launch **41 → 42 → 42 offline → 43 → 42** with its save intact. Use `task test:editor` for editor changes. Follow the [Windows](tests/windows/README.md) and [macOS](tests/macos/README.md) procedures for native changes.

## Commits and Pull Requests

Use short imperative subjects such as “Verify staged archives before restart”. Describe the behavior change, link relevant issues and list tests and platforms exercised. Include screenshots for visible editor changes. Keep signing keys out of commits and logs. Report security issues privately through [SECURITY.md](SECURITY.md).
