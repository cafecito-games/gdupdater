#!/bin/bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# Exercise the real importer with an untrusted, one-day local test identity.
set -euo pipefail
umask 077
script=$(cd "$(dirname "$0")" && pwd -P)/import.sh
work=$(mktemp -d "${TMPDIR:-/tmp}/Orchard import.XXXXXXXX")
keychain="$work/test.keychain-db"
cleanup() {
    /usr/bin/security delete-keychain "$keychain" >/dev/null 2>&1 || true
    rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
nonce=$(/usr/bin/uuidgen)
/usr/bin/security create-keychain -p "$nonce" "$keychain"
/usr/bin/security unlock-keychain -p "$nonce" "$keychain"

# Use the system's LibreSSL and a passphrase containing shell metacharacters.
printf '%s %s' "$(/usr/bin/uuidgen)" ' $!*"\end' >"$work/valid"
/usr/bin/openssl req -new -newkey rsa:2048 -x509 -days 1 -nodes \
    -subj '/CN=Orchard CI Test/' -addext 'extendedKeyUsage=codeSigning' \
    -addext 'basicConstraints=critical,CA:FALSE' \
    -keyout "$work/test.key" -out "$work/test.pem" 2>/dev/null
/usr/bin/openssl pkcs12 -export -in "$work/test.pem" -inkey "$work/test.key" \
    -passout "file:$work/valid" | /usr/bin/base64 >"$work/identity.base64"
rm "$work/test.key" "$work/test.pem"

printf 'invalid' >"$work/password"
if /bin/bash "$script" "$work" "$keychain" >"$work/log" 2>&1; then
    echo "Unexpected import with an incorrect password." >&2
    exit 1
fi
[[ $(<"$work/log") == 'Cannot import the dedicated signing identity.' ]]
mv "$work/valid" "$work/password"
/bin/bash "$script" "$work" "$keychain" >"$work/log" 2>&1
[[ ! -s "$work/log" ]]
/usr/bin/security set-key-partition-list -S apple-tool:,apple: -s -k "$nonce" "$keychain" >/dev/null
# Inspect matching identities without trusting the synthetic issuer.
/usr/bin/security find-identity -p codesigning "$keychain" | grep -q '"Orchard CI Test"'
echo "Disposable identity import and password rejection passed."
