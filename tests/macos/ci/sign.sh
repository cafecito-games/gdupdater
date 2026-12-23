#!/bin/bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# Only for the protected, disposable GitHub macOS job.
set -euo pipefail
set +x
umask 077
[[ ${GITHUB_ACTIONS:-} == true && ${GITHUB_REF:-} == refs/heads/main &&
   ${GITHUB_REPOSITORY:-} == cafecito-games/gdupdater &&
   ${GITHUB_EVENT_NAME:-} == workflow_dispatch && ${RUNNER_OS:-} == macOS &&
   ${GDUPDATER_TEAM_ID:-} =~ ^[A-Z0-9]{10}$ ]] || exit 2

private="${RUNNER_TEMP:?}/orchard-private"
work=$(mktemp -d "$RUNNER_TEMP/orchard-submit.XXXXXXXX")
keychain="$work/signing.keychain-db"
existing=()
while IFS= read -r entry; do
    existing+=("$entry")
done < <(/usr/bin/security list-keychains -d user | sed -n 's/^[[:space:]]*"\(.*\)"$/\1/p')
[[ ${#existing[@]} -gt 0 ]] || exit 2
cleanup() {
    /usr/bin/security list-keychains -d user -s "${existing[@]}" || true
    /usr/bin/security delete-keychain "$keychain" >/dev/null 2>&1 || true
    rm -rf "$work" "$private"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

# Require the exact five inputs in the runner's private temp directory.
for name in identity.base64 password key-id issuer key.base64; do
    [[ -f "$private/$name" && ! -L "$private/$name" && -s "$private/$name" ]] || exit 2
done
nonce=$(/usr/bin/uuidgen)
echo "Importing the test signing identity"
/usr/bin/security create-keychain -p "$nonce" "$keychain"
/usr/bin/security set-keychain-settings -lut 3600 "$keychain"
/usr/bin/security unlock-keychain -p "$nonce" "$keychain"
/bin/bash tests/macos/ci/import.sh "$private" "$keychain"
rm "$private/identity.base64" "$private/password"
/usr/bin/security set-key-partition-list -S apple-tool:,apple: -s -k "$nonce" "$keychain" >/dev/null
unset nonce
# Even with codesign --keychain, certificate chain construction requires
# the standard user search list. Only change it on the disposable runner.
/usr/bin/security list-keychains -d user -s "$keychain" "${existing[@]}"
echo "Validating Developer ID for the expected team"
identity=$(/usr/bin/security find-identity -v -p codesigning "$keychain" |
    awk -v team="$GDUPDATER_TEAM_ID" '/"Developer ID Application: / && index($0, "(" team ")") {print $2}')
[[ "$identity" =~ ^[0-9A-Fa-f]{40}$ ]] || { echo "Expected one matching Developer ID Application." >&2; exit 1; }

sign() {
    echo "Signing ${1##*/}"
    /usr/bin/codesign --force --timestamp --options runtime --keychain "$keychain" --sign "$identity" "$1"
}
# Archive only the named Orchard apps. Never include the parent workspace
# (which also holds the isolated test publisher's private TUF keys).
mkdir "$work/apps"
apps=()
for build in 41 42 43; do
    app="${GDUPDATER_MAC_ORCHARD:?}/$build/Orchard.app"
    sign "$app/Contents/Frameworks/orchard_native.dylib"
    sign "$app/Contents/Helpers/gdupdater-agent"
    sign "$app"
    apps+=("$app")
done
for build in 41 42; do
    app="${GDUPDATER_MAC_FIXTURES:?}/$build/Orchard.app"
    sign "$app"
    apps+=("$app")
done
for index in "${!apps[@]}"; do
    app=${apps[$index]}
    /usr/bin/codesign --verify --deep --strict --all-architectures "$app"
    mkdir "$work/apps/$index"
    /usr/bin/ditto "$app" "$work/apps/$index/Orchard.app"
done
/usr/bin/ditto -c -k --keepParent "$work/apps" "$work/submit.zip"

/usr/bin/base64 -D -i "$private/key.base64" -o "$work/connect.p8"
echo "Submitting five sealed apps for notarization"
# The key and certificate passphrase are never passed on a command line.
# Apple's CLI requires the public key and issuer identifiers as arguments.
if ! /usr/bin/xcrun notarytool submit "$work/submit.zip" --wait --timeout 25m \
    --key "$work/connect.p8" --key-id "$(<"$private/key-id")" --issuer "$(<"$private/issuer")" \
    --output-format json >"$work/result.json" 2>"$work/notary.err" ||
    ! /usr/bin/plutil -extract status raw -o - "$work/result.json" | grep -qx Accepted; then
    echo "Apple did not confirm acceptance. Check the submission in the developer account." >&2
    exit 1
fi
for app in "${apps[@]}"; do
    /usr/bin/xcrun stapler staple "$app"
    /usr/bin/xcrun stapler validate "$app"
    /usr/sbin/spctl --assess --type execute "$app"
done
