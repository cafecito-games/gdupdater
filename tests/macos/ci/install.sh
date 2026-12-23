#!/bin/bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# Install only in the current hosted job. Do this before requesting secrets.
set -euo pipefail
umask 077
base="${RUNNER_TEMP:?}/orchard-tools"
mkdir "$base"
cd "$base"

fetch() {
    local name=$1 url=$2 bits=$3 digest=$4
    curl --fail --silent --show-error --location --retry 3 --output "$name" "$url"
    printf '%s  %s\n' "$digest" "$name" | shasum -a "$bits" -c -
}

godot=https://github.com/godotengine/godot/releases/download/4.7.2-stable/Godot_v4.7.2-stable
fetch editor.zip "${godot}_macos.universal.zip" 512 \
    38aa16e5bba2083941fc5b3e54be0089bd4cc35e32415f5b9fd9a8a6a7b9818255d44532ea8ef94b5aef56c4b407c2d634fa4f657e4ebe681ebbf59b7bac69ca
fetch templates.tpz "${godot}_export_templates.tpz" 512 \
    ca4d71c4d7b81dfc15d1a98baa07534aa95b03fdda78a0075b06672e1648d2e5f40980c9adc28d23e1b92e732ee7bf3461997aa804af74ec2fcd7a93ccb84079
fetch gdkit.tgz https://github.com/cafecito-games/gdkit/releases/download/v0.17.0/gdkit_0.17.0_Darwin_arm64.tar.gz 256 \
    ece2a793da97c96cc122da52db88f88989e0b9951e1be94e595a03d0a99f4310
fetch task.tgz https://github.com/go-task/task/releases/download/v3.54.0/task_darwin_arm64.tar.gz 256 \
    12a69fcf37bb8d5bc9150c44f9a936775b73e59ff044c2c245232f198c135637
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
