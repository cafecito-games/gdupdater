#!/usr/bin/env bash
# Install the pinned release tools on a Linux x86-64 CI runner.
#
#   install-tools.sh NEW_DIR [--godot]
#
# GPM always goes into NEW_DIR. With --godot, the stock Godot editor and the
# Linux and Windows release templates are installed too. Every download is
# checked against a pinned digest before use.
set -euo pipefail

destination=${1:?usage: install-tools.sh NEW_DIR [--godot]}
with_godot=${2:-}

godot_version=4.7.2
gpm_version=0.6.0

fetch() {
	local name=$1 base_url=$2 digest=$3 checker=$4
	curl --fail --silent --show-error --location --retry 3 --output "$name" "$base_url/$name"
	printf '%s  %s\n' "$digest" "$name" | "$checker" --check --quiet
}

mkdir -p "$destination"
cd "$destination"

fetch "gpm_${gpm_version}_linux_amd64.tar.gz" \
	"https://github.com/cafecito-games/godot-package-manager/releases/download/v${gpm_version}" \
	7de5f1f721312a697ede46b4ff8454d0759261b6fe2f6a8b66cba3c1a809a5ad sha256sum
tar -xzf "gpm_${gpm_version}_linux_amd64.tar.gz" gpm
./gpm --version

if [[ "$with_godot" == --godot ]]; then
	godot_url="https://github.com/godotengine/godot/releases/download/${godot_version}-stable"
	fetch "Godot_v${godot_version}-stable_linux.x86_64.zip" "$godot_url" \
		9aa00f7a605200940bce3027a567b782f49bd8e940dd06ae9e987bd65aee1b1467edd56ed84fcdcbdd44354bf613bdbb4e5d2913e925850368e150c59ed54c65 sha512sum
	fetch "Godot_v${godot_version}-stable_export_templates.tpz" "$godot_url" \
		ca4d71c4d7b81dfc15d1a98baa07534aa95b03fdda78a0075b06672e1648d2e5f40980c9adc28d23e1b92e732ee7bf3461997aa804af74ec2fcd7a93ccb84079 sha512sum
	unzip -q "Godot_v${godot_version}-stable_linux.x86_64.zip"
	mv "Godot_v${godot_version}-stable_linux.x86_64" godot
	# Godot looks for templates under XDG_DATA_HOME, which the workflow points here.
	templates="data/godot/export_templates/${godot_version}.stable"
	mkdir -p "$templates"
	unzip -qj "Godot_v${godot_version}-stable_export_templates.tpz" \
		templates/version.txt \
		templates/linux_release.x86_64 \
		templates/windows_release_x86_64.exe \
		templates/windows_release_x86_64_console.exe \
		-d "$templates"
	rm "Godot_v${godot_version}-stable_export_templates.tpz"
	./godot --version
fi
