#!/bin/sh
# Check the complete addon as ordinary project files. gdkit does not apply
# every check to symlinked scripts and Orchard links to the canonical addon.
set -eu
cd "$(dirname "$0")/.."
case "${1:-}" in
    ""|--format|--editor) ;;
    *) echo "Usage: $0 [--format|--editor]" >&2; exit 2 ;;
esac
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
project="$work/project"
addon=addons/gdupdater
version=$(sed -n 's/^version="\([^"[:space:]]*\)"$/\1/p' "$addon/plugin.cfg")
if [ -z "$version" ]; then
    echo "Expected a nonempty version in $addon/plugin.cfg" >&2
    exit 1
fi
mkdir -p "$project/$addon" "$project/tests"
cp -R examples/game/.gdkit "$project"
cp examples/game/project.godot examples/game/export_presets.cfg examples/game/fruit.txt examples/game/icon.png \
    examples/game/orchard.* "$project"
cp examples/game/tests/* "$project/tests/"
cp tests/orchard_driver.gd* "$project/"
cp -R "$addon"/editor "$addon"/*.gd "$addon"/*.gd.uid "$addon"/plugin.cfg "$project/$addon"

if [ "${1:-}" = --format ]; then
    for root in "$project" tests/macos/fixture tests/windows/game packaging/consumer; do
        gdkit license write "$root"
        gdkit format write "$root"
    done
    for source in "$addon"/*.gd "$addon"/editor/*.gd examples/game/*.gd examples/game/tests/*.gd; do
        cp "$project/${source#examples/game/}" "$source"
    done
    cp "$project/orchard_driver.gd" tests/orchard_driver.gd
    exit
fi

for root in "$project" tests/macos/fixture tests/windows/game packaging/consumer; do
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
if [ "${1:-}" != --editor ]; then export XDG_DATA_HOME="$work/data"; fi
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
    printf '{"preset":"%s","target":"%s","version":"%s"}\n' "$preset" "$target" "$version" |
        cmp - "$work/$preset/gdupdater-export.json"
done
sed -i 's/^custom_features=.*/custom_features=""/' "$project/export_presets.cfg"
for preset in Linux Windows macOS; do
    mkdir "$work/$preset/ordinary"
    run_godot --export-pack "$preset" "$work/$preset/ordinary/game.pck"
    test ! -e "$work/$preset/ordinary/gdupdater-export.json"
done
echo 'GDUpdater export checks passed'

# Activate a throwaway test plugin after the ordinary export checks. The
# default invocation exercises repair instructions with no bundled tools.
if [ "${1:-}" = --editor ]; then
    fixture="$work/release inputs"
    export GDUPDATER_EDITOR_TEST_DIR="$fixture"
    export GDUPDATER_KEYS_DIR="$fixture/keys"
    mkdir -p "$fixture/export" "$fixture/examples/game" "$project/$addon/bin/linux-x86_64"
    cp orchard.toml "$fixture"
    cp examples/game/icon.png "$fixture/examples/game/"
    cp examples/game/export_presets.cfg "$project/"
    cp out/bin/gdupdater out/bin/gdupdater-agent out/bin/gdupdater-boot "$project/$addon/bin/linux-x86_64/"
    cp "$addon/gdupdater" "$addon/gdupdater.cmd" "$project/$addon/"
    cli="$project/$addon/gdupdater"
    "$cli" init --repository "$fixture/repository" --keys "$fixture/keys"
    run_godot --export-release Linux "$fixture/export/orchard.x86_64"
    "$cli" prepare --config "$fixture/orchard.toml" --target linux-x86_64 --channel stable \
        --build 42 --version 0.6.0 --root "$fixture/keys/root.json" --input "$fixture/export" \
        --output "$fixture/cli-prepared"
    "$cli" package --input "$fixture/cli-prepared" --output "$fixture/cli-packages"
fi
mkdir "$work/conflict" "$project/addons/editor_test"
printf '#!/bin/sh\nexit 99\n' > "$work/conflict/gdupdater"
chmod +x "$work/conflict/gdupdater"
export PATH="$work/conflict:$PATH"
cp "$project/tests/editor.gd" "$project/addons/editor_test/plugin.gd"
printf '[plugin]\nname="Editor test"\ndescription="GDUpdater smoke test"\nauthor="Tests"\nversion="1"\nscript="plugin.gd"\n' > "$project/addons/editor_test/plugin.cfg"
sed -i 's|"res://addons/gdupdater/plugin.cfg"|"res://addons/gdupdater/plugin.cfg", "res://addons/editor_test/plugin.cfg"|' "$project/project.godot"
run_godot --editor --max-fps 60 --quit-after 3000
grep -F 'GDUpdater editor checks passed' "$work/output" || { tail -30 "$work/output"; exit 1; }
if [ "${1:-}" = --editor ]; then
    diff -qr "$fixture/prepared" "$fixture/cli-prepared"
    diff -qr "$fixture/packages" "$fixture/cli-packages"
    "$cli" verify --repository "$fixture/repository" --root "$fixture/keys/root.json"
    echo 'Headless and editor package contents match'
fi
