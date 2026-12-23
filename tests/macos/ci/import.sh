#!/bin/bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# Import only into the caller's existing, unlocked file keychain.
set -euo pipefail
set +x
umask 077
private=${1:?missing signing input directory}
keychain=${2:?missing disposable keychain}
[[ "$keychain" == /* && -f "$keychain" && ! -L "$keychain" ]] || exit 2
for name in identity.base64 password; do
    [[ -f "$private/$name" && ! -L "$private/$name" && -s "$private/$name" ]] || exit 2
done

# The passphrase is read from a file. The unwrapped PEM travels only through
# an anonymous pipe to security, never via a file or the job's stdout.
# -x prevents key export. Only codesign needs noninteractive access.
if ! {
    /usr/bin/base64 -D -i "$private/identity.base64" |
        /usr/bin/openssl pkcs12 -passin "file:$private/password" -nodes |
        /usr/bin/security import /dev/stdin -f pemseq -k "$keychain" -x -T /usr/bin/codesign
} >/dev/null 2>&1; then
    echo "Cannot import the dedicated signing identity." >&2
    exit 1
fi

# Count distinct fingerprints across the matching and valid lists. sign.sh
# additionally enforces the issuing authority, trust and expected team.
/usr/bin/security find-identity -p codesigning "$keychain" |
    awk '$1 ~ /^[0-9]+\)$/ && !seen[$2]++ { n++ } END { exit n != 1 }' ||
    { echo "Expected one signing identity in the disposable keychain." >&2; exit 1; }
