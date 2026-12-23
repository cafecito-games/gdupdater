#!/bin/sh
# Stand in for the update helper. GDUPDATER_TEST_HELPER selects how it treats
# the game: "trial" refuses a check until startup is confirmed, "refuse"
# rejects the handshake and "vanish" exits without answering it.
set -eu
field() {
	printf '%s' "$1" | sed -n "s/.*\"$2\":\"\([^\"]*\)\".*/\1/p"
}
reply() {
	printf '{"v":1,"id":"%s","event":"%s"%s}\n' "$id" "$1" "${2:-}"
}
while IFS= read -r request; do
	id=$(field "$request" id)
	case "$GDUPDATER_TEST_HELPER:$(field "$request" op)" in
	vanish:hello) exit 0 ;;
	refuse:hello)
		reply failed ',"code":"not_writable","message":"Move the game to a writable directory.","retryable":true'
		exit 0
		;;
	*:hello)
		reply hello ',"game_id":"orchard","channel":"stable","target":"test","build":41,"capabilities":["trial-v1"],"helper_version":"0.1.0-dev"'
		;;
	*:check) reply failed ',"code":"busy","message":"Another update is active.","retryable":true' ;;
	*:confirm_startup) reply confirmed ;;
	esac
done
