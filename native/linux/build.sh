#!/bin/sh
# Build the Linux runtime against the same stock API as the exported tests.
set -eu
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
(cd "$work" && "${GODOT:-godot}" --headless --dump-gdextension-interface)
gcc -std=c11 -shared -fPIC -O2 -Wall -Wextra -Werror -pthread -I"$work" \
    -o "$1/gdupdater-lease.so" native/linux/lease.c
