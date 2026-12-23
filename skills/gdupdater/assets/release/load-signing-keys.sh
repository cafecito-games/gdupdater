#!/usr/bin/env bash
# Write the online feed signing keys from CI secrets into a new private
# directory in the layout `gdupdater publish --keys` expects.
#
#   load-signing-keys.sh NEW_DIR
#
# TARGETS_KEY, SNAPSHOT_KEY and TIMESTAMP_KEY each hold one base64-encoded
# 32-byte Ed25519 seed. The offline root key is never needed here.
set -euo pipefail

keys=${1:?usage: load-signing-keys.sh NEW_DIR}
trusted_root=${TRUSTED_ROOT:-release/stable/root.json}

umask 077
mkdir "$keys"
write_key() {
	local role=$1 encoded=$2
	if [[ -z "$encoded" ]]; then
		echo "::error::The $role signing key secret is not set in this environment."
		exit 1
	fi
	printf '%s' "$encoded" | base64 --decode >"$keys/$role.key"
	if [[ "$(stat --format=%s "$keys/$role.key")" != 32 ]]; then
		echo "::error::The $role signing key secret must be the base64 of a 32-byte seed."
		exit 1
	fi
}
write_key targets "${TARGETS_KEY:-}"
write_key snapshot "${SNAPSHOT_KEY:-}"
write_key timestamp "${TIMESTAMP_KEY:-}"
cp "$trusted_root" "$keys/root.json"
