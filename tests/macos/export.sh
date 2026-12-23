#!/bin/sh
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Build unsigned stock Godot fixtures. Only the Mac-side test may sign them.
set -eu
if [ "$#" -ne 1 ]; then
    echo "Usage: $0 OUTPUT_DIRECTORY" >&2
    exit 2
fi
mkdir -p "$1"
output=$(cd "$1" && pwd)
fixture=$(cd "$(dirname "$0")/fixture" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp "$fixture"/project.godot "$fixture"/probe.* "$work/"
. "$fixture/../../tools.lock"
gdkit license check "$fixture"
gdkit format check --diff --minimum-version "$GDKIT_VERSION" "$fixture"
gdkit lint check "$fixture"
gdkit uid check "$fixture"
gdkit scene check --diff "$fixture"
gdkit arch check "$fixture"

for build in 41 42; do
    mkdir "$output/$build"
    printf '%s\n' "$build" > "$work/build.txt"
    sed "s|^application/version=.*|application/version=\"$build\"|" \
        "$fixture/export_presets.cfg" > "$work/export_presets.cfg"
    if [ -n "${GDUPDATER_MAC_TEMPLATE:-}" ]; then
        printf '\ncustom_template/release="%s"\n' "$GDUPDATER_MAC_TEMPLATE" >> "$work/export_presets.cfg"
    fi
    app="$output/$build/Orchard.app"
    if ! "${GODOT:-godot}" --headless --path "$work" --export-release macOS "$app" \
        >"$work/export.log" 2>&1 || grep -q 'ERROR:' "$work/export.log"; then
        cat "$work/export.log" >&2
        exit 1
    fi
    test -x "$app/Contents/MacOS/Orchard"
    test -s "$app/Contents/Resources/Orchard.pck"
    test ! -e "$app/Contents/_CodeSignature"
    echo "$app"
done
