#!/bin/sh
# Install only into the specified fresh tool directory. No changes to login PATH.
set -eu
dest=${1:?usage: install-linux-tools.sh NEW_DIR}
mkdir "$dest"
cd "$dest"
mkdir -p data/godot/export_templates/4.7.2.stable
fetch() {
    curl --fail --show-error --location --retry 3 --output "$1" "$2/$1"
    printf '%s  %s\n' "$3" "$1" | "$4" --check
}
godot=https://github.com/godotengine/godot/releases/download/4.7.2-stable
fetch Godot_v4.7.2-stable_linux.x86_64.zip "$godot" \
  9aa00f7a605200940bce3027a567b782f49bd8e940dd06ae9e987bd65aee1b1467edd56ed84fcdcbdd44354bf613bdbb4e5d2913e925850368e150c59ed54c65 sha512sum
fetch Godot_v4.7.2-stable_export_templates.tpz "$godot" \
  ca4d71c4d7b81dfc15d1a98baa07534aa95b03fdda78a0075b06672e1648d2e5f40980c9adc28d23e1b92e732ee7bf3461997aa804af74ec2fcd7a93ccb84079 sha512sum
fetch gdkit_0.17.0_Linux_x86_64.tar.gz https://github.com/cafecito-games/gdkit/releases/download/v0.17.0 \
  72923cbbcbad122823a4852f85c2b078c2f3cd9b09f12259278453b6562cd5fa sha256sum
fetch task_linux_amd64.tar.gz https://github.com/go-task/task/releases/download/v3.54.0 \
  680859dbb4d881a9c72d4d9a8f510825450849af8567deacd7302c01124416fb sha256sum
tar -xzf task_linux_amd64.tar.gz task
unzip -q Godot_v4.7.2-stable_linux.x86_64.zip
mv Godot_v4.7.2-stable_linux.x86_64 godot
unzip -qj Godot_v4.7.2-stable_export_templates.tpz templates/linux_release.x86_64 templates/version.txt \
  -d data/godot/export_templates/4.7.2.stable
tar -xzf gdkit_0.17.0_Linux_x86_64.tar.gz gdkit
./godot --version
./gdkit version
fetch gpm_0.6.0_linux_amd64.tar.gz https://github.com/cafecito-games/godot-package-manager/releases/download/v0.6.0 \
  7de5f1f721312a697ede46b4ff8454d0759261b6fe2f6a8b66cba3c1a809a5ad sha256sum
tar -xzf gpm_0.6.0_linux_amd64.tar.gz gpm
./gpm --version
