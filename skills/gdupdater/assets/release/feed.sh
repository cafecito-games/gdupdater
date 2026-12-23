#!/usr/bin/env bash
# Move the signed update feed between an S3-compatible bucket and a local
# working copy. The bucket is the only durable copy of the feed, so every
# write is conditional and nothing is ever deleted or overwritten in place.
#
#   feed.sh fetch  REPOSITORY STATE   Download the live feed into a new directory.
#   feed.sh push   REPOSITORY STATE   Upload what publish or renew added.
#   feed.sh create REPOSITORY          Upload a freshly initialized feed once.
#
# STATE is a scratch directory that carries the fetched fingerprint from
# fetch to push. Run both inside one serialized job. create refuses to touch
# a prefix that already holds a feed.
#
# Environment:
#   FEED_S3_BUCKET        Bucket name.
#   FEED_S3_PREFIX        Key prefix served at FEED_URL, without slashes at
#                         either end. Empty when the bucket root is the feed.
#   FEED_S3_ENDPOINT_URL  Endpoint for non-AWS providers. Empty for AWS S3.
#   FEED_URL              Public HTTPS feed base, ending in a slash (push only).
#   AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_DEFAULT_REGION
set -euo pipefail

command=${1:-}
repository=${2:-}
state=${3:-}
usage() {
	echo "usage: feed.sh fetch|push REPOSITORY STATE" >&2
	echo "       feed.sh create REPOSITORY" >&2
	exit 2
}
if [[ -z "$repository" || ( "$command" != create && -z "$state" ) ]]; then
	usage
fi
: "${FEED_S3_BUCKET:?set FEED_S3_BUCKET}"

# The functions below change directory, and fetch names a directory that does
# not exist yet, which only GNU realpath can resolve.
absolute_path() {
	case "$1" in
	/*) printf '%s\n' "$1" ;;
	*) printf '%s/%s\n' "$PWD" "$1" ;;
	esac
}
repository=$(absolute_path "$repository")
if [[ "$command" == create ]]; then
	state=$(mktemp -d)
	trap 'rm -rf "$state"' EXIT
else
	state=$(absolute_path "$state")
fi

prefix=${FEED_S3_PREFIX:-}
key_prefix=${prefix:+$prefix/}
timestamp=metadata/timestamp.json
immutable_cache="public, max-age=31536000, immutable"
timestamp_cache="no-cache, max-age=0, must-revalidate"

# Expanded as ${endpoint[@]+"${endpoint[@]}"} because bash 3.2, the macOS
# default, treats a plain expansion of an empty array as an unset variable.
endpoint=()
if [[ -n "${FEED_S3_ENDPOINT_URL:-}" ]]; then
	endpoint=(--endpoint-url "$FEED_S3_ENDPOINT_URL")
	# Several S3-compatible providers reject the optional integrity trailers
	# that recent AWS CLI releases add to every request.
	export AWS_REQUEST_CHECKSUM_CALCULATION=when_required
	export AWS_RESPONSE_CHECKSUM_VALIDATION=when_required
fi

s3api() {
	aws ${endpoint[@]+"${endpoint[@]}"} s3api "$@"
}

s3_sync_down() {
	local sub_path=$1
	mkdir -p "$repository/$sub_path"
	aws ${endpoint[@]+"${endpoint[@]}"} s3 sync "s3://$FEED_S3_BUCKET/$key_prefix$sub_path" "$repository/$sub_path" \
		--only-show-errors --no-progress
}

file_digest() {
	sha256sum "$1" | cut -d' ' -f1
}

# List feed objects other than the timestamp in upload order: payloads and
# descriptors, then targets metadata, then the remaining metadata.
#
# The publisher takes N.targets.json as the proof that version N is used up
# and signs the next free version. An upload that stops early must therefore
# never leave N.snapshot.json in the bucket without N.targets.json, or every
# later run would sign a different snapshot for the same immutable key.
list_objects() {
	(
		cd "$repository"
		if [[ -d targets ]]; then
			find targets -type f | LC_ALL=C sort
		fi
		find metadata -type f -name '*.targets.json' | LC_ALL=C sort
		find metadata -type f ! -name '*.targets.json' ! -path "$timestamp" | LC_ALL=C sort
	)
}

fetch() {
	if [[ -e "$repository" ]]; then
		echo "feed.sh: $repository already exists; fetch needs a new directory" >&2
		exit 1
	fi
	mkdir -p "$repository" "$state"

	local etag problem
	if ! etag=$(s3api head-object --bucket "$FEED_S3_BUCKET" --key "$key_prefix$timestamp" \
		--query ETag --output text 2>"$state/head-error"); then
		problem=$(<"$state/head-error")
		if grep -q -E '404|Not Found|NoSuchKey' <<<"$problem"; then
			echo "feed.sh: s3://$FEED_S3_BUCKET/$key_prefix$timestamp does not exist." >&2
			echo "Upload the repository made by 'gdupdater init' once with 'feed.sh create'." >&2
		else
			echo "$problem" >&2
		fi
		exit 1
	fi
	printf '%s' "$etag" >"$state/timestamp.etag"

	s3_sync_down metadata
	s3_sync_down targets/releases
	# Publishing and local verification read only the payload that each
	# target's signed descriptor currently points at. Older builds stay in
	# the bucket and are never downloaded.
	local version targets_metadata descriptors descriptor_name descriptor_digest package payload_digest payload_path
	version=$(jq -r '.signed.version' "$repository/$timestamp")
	targets_metadata="$repository/metadata/$version.targets.json"
	descriptors=$(jq -r '(.signed.targets // {}) | to_entries[]
		| select(.key | startswith("releases/")) | "\(.key) \(.value.hashes.sha256)"' "$targets_metadata")
	while read -r descriptor_name descriptor_digest; do
		if [[ -z "$descriptor_name" ]]; then
			continue
		fi
		if [[ ! "$descriptor_name" =~ ^releases/[a-z0-9_-]+\.json$ ||
			! "$descriptor_digest" =~ ^[0-9a-f]{64}$ ]]; then
			echo "feed.sh: unexpected release descriptor entry: $descriptor_name" >&2
			exit 1
		fi
		package=$(jq -r '.package' \
			"$repository/targets/releases/$descriptor_digest.${descriptor_name#releases/}")
		payload_digest=$(jq -r --arg package "$package" \
			'.signed.targets[$package].hashes.sha256' "$targets_metadata")
		if [[ ! "$package" =~ ^builds/[a-z0-9_-]+/[0-9]+/payload\.(tar\.gz|zip)$ ||
			! "$payload_digest" =~ ^[0-9a-f]{64}$ ]]; then
			echo "feed.sh: unexpected release descriptor for $descriptor_name" >&2
			exit 1
		fi
		payload_path="targets/$(dirname "$package")/$payload_digest.$(basename "$package")"
		mkdir -p "$(dirname "$repository/$payload_path")"
		aws ${endpoint[@]+"${endpoint[@]}"} s3 cp "s3://$FEED_S3_BUCKET/$key_prefix$payload_path" \
			"$repository/$payload_path" --only-show-errors --no-progress
	done <<<"$descriptors"

	file_digest "$repository/$timestamp" >"$state/timestamp.sha256"
	list_objects | (cd "$repository" && xargs -r -d '\n' sha256sum) >"$state/fetched.sha256"
	echo "Fetched $(wc -l <"$state/fetched.sha256") feed objects from s3://$FEED_S3_BUCKET/$key_prefix"
}

content_type() {
	case "$1" in
	*.json) echo application/json ;;
	*) echo application/octet-stream ;;
	esac
}

# Create an object only when its key is free. A key that is already taken
# must hold exactly the same bytes, which makes a retried deployment safe.
create_object() {
	local object_path=$1 problem
	if problem=$(s3api put-object --bucket "$FEED_S3_BUCKET" --key "$key_prefix$object_path" \
		--body "$repository/$object_path" --if-none-match '*' \
		--cache-control "$immutable_cache" --content-type "$(content_type "$object_path")" \
		2>&1 >/dev/null); then
		echo "created $object_path"
		return
	fi
	if ! grep -q -E 'PreconditionFailed|412' <<<"$problem"; then
		echo "$problem" >&2
		exit 1
	fi
	s3api get-object --bucket "$FEED_S3_BUCKET" --key "$key_prefix$object_path" "$state/existing" >/dev/null
	if ! cmp -s "$state/existing" "$repository/$object_path"; then
		echo "feed.sh: $object_path already exists in the bucket with different bytes." >&2
		echo "Another writer advanced the feed. Start a new run from the current state." >&2
		exit 1
	fi
	echo "already present $object_path"
}

public_digest() {
	curl --fail --silent --show-error --proto '=https' --retry 3 "$FEED_URL$1" | sha256sum | cut -d' ' -f1
}

push() {
	: "${FEED_URL:?set FEED_URL}"
	if [[ "$FEED_URL" != https://*/ ]]; then
		echo "feed.sh: FEED_URL must be an HTTPS URL ending in a slash" >&2
		exit 1
	fi

	# Objects that were live before this job are immutable. A local change to
	# one of them means the working copy cannot be trusted.
	(cd "$repository" && sha256sum --check --quiet --strict "$state/fetched.sha256")

	local next_digest
	next_digest=$(file_digest "$repository/$timestamp")
	if [[ "$next_digest" == "$(<"$state/timestamp.sha256")" ]]; then
		echo "The feed did not change. Nothing to deploy."
		return
	fi

	local object_path
	local -a added=()
	while IFS= read -r object_path; do
		if [[ ! "$object_path" =~ ^[A-Za-z0-9._/-]+$ ]]; then
			echo "feed.sh: unexpected object name: $object_path" >&2
			exit 1
		fi
		if ! grep -q -F -x "$object_path" "$state/fetched-names"; then
			added+=("$object_path")
		fi
	done < <(list_objects)

	for object_path in ${added[@]+"${added[@]}"}; do
		create_object "$object_path"
	done

	# Players fetch through the public URL, so prove that every new object is
	# readable there before the timestamp starts pointing at it.
	for object_path in ${added[@]+"${added[@]}"}; do
		if [[ "$(public_digest "$object_path")" != "$(file_digest "$repository/$object_path")" ]]; then
			echo "feed.sh: $FEED_URL$object_path does not serve the uploaded bytes." >&2
			echo "The live timestamp is unchanged. Check the bucket prefix, routing and caches." >&2
			exit 1
		fi
	done

	# The timestamp is the single commit point. Replacing it only while it
	# still has the ETag seen by fetch turns a concurrent writer into an
	# error instead of a lost update.
	local problem
	if ! problem=$(s3api put-object --bucket "$FEED_S3_BUCKET" --key "$key_prefix$timestamp" \
		--body "$repository/$timestamp" --if-match "$(<"$state/timestamp.etag")" \
		--cache-control "$timestamp_cache" --content-type application/json 2>&1 >/dev/null); then
		echo "$problem" >&2
		if grep -q -E 'PreconditionFailed|412' <<<"$problem"; then
			echo "feed.sh: the live timestamp changed during this job. Nothing was switched." >&2
			echo "Start a new run so it rebuilds from the current feed." >&2
		fi
		exit 1
	fi
	echo "switched $timestamp"

	local _attempt
	for _attempt in {1..12}; do
		if [[ "$(public_digest "$timestamp" || true)" == "$next_digest" ]]; then
			echo "The public feed serves the new timestamp."
			return
		fi
		sleep 10
	done
	echo "feed.sh: $FEED_URL$timestamp still serves an older timestamp after 2 minutes." >&2
	echo "Do not restore the old timestamp. Check CDN caching for this path, then rerun." >&2
	exit 1
}

# Upload a new feed. The create-only timestamp write goes last, so a prefix
# that already serves a feed is left exactly as it was.
create() {
	if [[ ! -s "$repository/$timestamp" || ! -s "$repository/metadata/1.root.json" ]]; then
		echo "feed.sh: $repository is not a repository made by 'gdupdater init'" >&2
		exit 1
	fi
	if s3api head-object --bucket "$FEED_S3_BUCKET" --key "$key_prefix$timestamp" >/dev/null 2>&1; then
		echo "feed.sh: s3://$FEED_S3_BUCKET/$key_prefix already holds a feed. Nothing was uploaded." >&2
		exit 1
	fi
	local object_path problem
	while IFS= read -r object_path; do
		create_object "$object_path"
	done < <(list_objects)
	if ! problem=$(s3api put-object --bucket "$FEED_S3_BUCKET" --key "$key_prefix$timestamp" \
		--body "$repository/$timestamp" --if-none-match '*' \
		--cache-control "$timestamp_cache" --content-type application/json 2>&1 >/dev/null); then
		echo "$problem" >&2
		exit 1
	fi
	echo "created $timestamp"
}

case "$command" in
create) create ;;
fetch) fetch ;;
push)
	cut -d' ' -f3- "$state/fetched.sha256" >"$state/fetched-names"
	push
	;;
*) usage ;;
esac
