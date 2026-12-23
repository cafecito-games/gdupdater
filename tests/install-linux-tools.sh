#!/bin/sh
# Install only into the specified fresh tool directory. No changes to login PATH.
set -eu
dest=${1:?usage: install-linux-tools.sh NEW_DIR}
. "$(dirname "$0")/tools.lock"
mkdir "$dest"
cd "$dest"
templates="data/godot/export_templates/$GODOT_VERSION.stable"
mkdir -p "$templates"
fetch() {
    curl --fail --show-error --location --retry 3 --output "$1" "$2/$1"
    printf '%s  %s\n' "${3:?missing checksum for $1}" "$1" | "$4" --check
}
godot=https://github.com/godotengine/godot/releases/download/$GODOT_VERSION-stable
editor=Godot_v$GODOT_VERSION-stable_linux.x86_64
fetch "$editor.zip" "$godot" "$GODOT_LINUX_X86_64_SHA512" sha512sum
fetch "Godot_v$GODOT_VERSION-stable_export_templates.tpz" "$godot" "$GODOT_EXPORT_TEMPLATES_SHA512" sha512sum
fetch "gdkit_${GDKIT_VERSION}_Linux_x86_64.tar.gz" \
    "https://github.com/cafecito-games/gdkit/releases/download/v$GDKIT_VERSION" "$GDKIT_LINUX_X86_64_SHA256" sha256sum
fetch task_linux_amd64.tar.gz \
    "https://github.com/go-task/task/releases/download/v$TASK_VERSION" "$TASK_LINUX_AMD64_SHA256" sha256sum
tar -xzf task_linux_amd64.tar.gz task
unzip -q "$editor.zip"
mv "$editor" godot
unzip -qj "Godot_v$GODOT_VERSION-stable_export_templates.tpz" templates/linux_release.x86_64 templates/version.txt \
    -d "$templates"
tar -xzf "gdkit_${GDKIT_VERSION}_Linux_x86_64.tar.gz" gdkit
./godot --version
./gdkit version
fetch "gpm_${GPM_VERSION}_linux_amd64.tar.gz" \
    "https://github.com/cafecito-games/godot-package-manager/releases/download/v$GPM_VERSION" "$GPM_LINUX_AMD64_SHA256" sha256sum
tar -xzf "gpm_${GPM_VERSION}_linux_amd64.tar.gz" gpm
./gpm --version
