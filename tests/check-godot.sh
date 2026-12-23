#!/bin/sh
# Check the complete addon as ordinary project files. gdkit does not apply
# every check to symlinked scripts and Orchard links to the canonical addon.
set -eu
cd "$(dirname "$0")/.."
case "${1:-}" in
    ""|--format) ;;
    *) echo "Usage: $0 [--format]" >&2; exit 2 ;;
esac
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
project="$work/project"
addon=addons/gdupdater
mkdir -p "$project/$addon" "$project/tests"
cp -R examples/game/.gdkit "$project"
cp examples/game/project.godot examples/game/export_presets.cfg examples/game/fruit.txt examples/game/icon.png \
    examples/game/orchard.* "$project"
cp examples/game/tests/* "$project/tests/"
cp tests/orchard_driver.gd* "$project/"
cp -R "$addon"/editor "$addon"/*.gd "$addon"/*.gd.uid "$addon"/plugin.cfg "$project/$addon"

if [ "${1:-}" = --format ]; then
    for root in "$project" tests/macos/fixture tests/windows/game; do
        gdkit license write "$root"
        gdkit format write "$root"
    done
    for source in "$addon"/*.gd "$addon"/editor/*.gd examples/game/*.gd examples/game/tests/*.gd; do
        cp "$project/${source#examples/game/}" "$source"
    done
    cp "$project/orchard_driver.gd" tests/orchard_driver.gd
    exit
fi

for root in "$project" tests/macos/fixture tests/windows/game; do
    gdkit license check --diff "$root"
    gdkit format check --diff --minimum-version 0.17.0 "$root"
    gdkit lint check "$root"
    gdkit uid check "$root"
    gdkit scene check --diff "$root"
    gdkit arch check "$root"
done

# Some Godot script errors still return exit status zero. Fail on diagnostics.
run_godot() {
    if ! "${GODOT:-godot}" --headless --path "$project" "$@" >"$work/output" 2>&1 ||
        grep -Eq 'ERROR:|WARNING:' "$work/output"; then
        cat "$work/output" >&2
        exit 1
    fi
}
export XDG_DATA_HOME="$work/data"
export XDG_CONFIG_HOME="$work/config"
export XDG_CACHE_HOME="$work/cache"
run_godot --import
run_godot --quit-after 300 res://tests/runtime.tscn
grep -F 'GDUpdater runtime checks passed' "$work/output"

# Exercise the actual editor hook and preset. No templates needed for PCKs.
rm "$project/orchard_driver.gd" "$project/orchard_driver.gd.uid"
for preset in Linux Windows macOS; do
    target=$(printf '%s' "$preset" | tr '[:upper:]' '[:lower:]')
    target="$target-x86_64"
    if [ "$preset" = macOS ]; then target=macos-arm64; fi
    mkdir "$work/$preset"
    run_godot --export-pack "$preset" "$work/$preset/direct.pck"
    printf '{"preset":"%s","target":"%s","version":"0.1.0-dev"}\n' "$preset" "$target" |
        cmp - "$work/$preset/gdupdater-export.json"
done
sed -i 's/^custom_features=.*/custom_features=""/' "$project/export_presets.cfg"
for preset in Linux Windows macOS; do
    mkdir "$work/$preset/ordinary"
    run_godot --export-pack "$preset" "$work/$preset/ordinary/game.pck"
    test ! -e "$work/$preset/ordinary/gdupdater-export.json"
done
echo 'GDUpdater export checks passed'
