#!/bin/sh
# Saturate stderr before answering. Failing to drain both pipes deadlocks.
set -eu
IFS= read -r request
dd if=/dev/zero bs=65536 count=2 >&2 2>/dev/null
printf '%s\n%s' "$request" '{"eve'
sleep 0.03
printf '%s\n' 'nt":"apple"}'
