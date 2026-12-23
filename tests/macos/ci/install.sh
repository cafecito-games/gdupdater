#!/bin/bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# Install only in the current hosted job. Do this before requesting secrets.
set -euo pipefail
umask 077
# shellcheck source=tests/tools.lock
source "$(dirname "$0")/../../tools.lock"
base="${RUNNER_TEMP:?}/orchard-tools"
mkdir "$base"
cd "$base"

fetch() {
    local name=$1 url=$2 bits=$3 digest=${4:?missing checksum for $1}
    curl --fail --silent --show-error --location --retry 3 --output "$name" "$url"
    printf '%s  %s\n' "$digest" "$name" | shasum -a "$bits" -c -
}

godot=https://github.com/godotengine/godot/releases/download/$GODOT_VERSION-stable/Godot_v$GODOT_VERSION-stable
fetch editor.zip "${godot}_macos.universal.zip" 512 "$GODOT_MACOS_UNIVERSAL_SHA512"
fetch templates.tpz "${godot}_export_templates.tpz" 512 "$GODOT_EXPORT_TEMPLATES_SHA512"
fetch gdkit.tgz "https://github.com/cafecito-games/gdkit/releases/download/v$GDKIT_VERSION/gdkit_${GDKIT_VERSION}_Darwin_arm64.tar.gz" \
    256 "$GDKIT_DARWIN_ARM64_SHA256"
fetch task.tgz "https://github.com/go-task/task/releases/download/v$TASK_VERSION/task_darwin_arm64.tar.gz" \
    256 "$TASK_DARWIN_ARM64_SHA256"
/usr/bin/ditto -x -k editor.zip .
unzip -qj templates.tpz templates/macos.zip
tar -xzf gdkit.tgz gdkit
tar -xzf task.tgz task
printf '%s\n' "$base" >> "${GITHUB_PATH:?}"
{
    echo "GODOT=$base/Godot.app/Contents/MacOS/Godot"
    echo "GDUPDATER_MAC_TEMPLATE=$base/macos.zip"
    echo "GDUPDATER_MAC_ORCHARD=$RUNNER_TEMP/signed-orchard"
    echo "GDUPDATER_MAC_FIXTURES=$RUNNER_TEMP/exchange-probe"
} >> "${GITHUB_ENV:?}"
