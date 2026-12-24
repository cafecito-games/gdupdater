#!/bin/bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
# Rehearse the release on Linux without touching the development version.
set -euo pipefail
# The rehearsal builds committed HEAD, so it would not cover local changes.
if [[ -n "$(git status --porcelain)" ]]; then
    echo "Commit or remove local changes before rehearsing a release. HEAD does not include:" >&2
    git status --short >&2
    exit 1
fi
version=$(task release:version BUMP="${RELEASE_BUMP:-patch}")
dest="$PWD/dist/$version"
if [[ -e "$dest" || -L "$dest" ]]; then
    echo "Move the existing $dest aside before rebuilding." >&2
    exit 1
fi
mkdir -p dist
work=$(mktemp -d "$PWD/dist/.release.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
git archive HEAD | tar -xf - -C "$work"
git -C godot-cpp archive "$(git rev-parse HEAD:godot-cpp)" | tar -xf - -C "$work/godot-cpp"
cd "$work"
go run ./packaging/release stamp "$version"
task check
task test:e2e:linux
task test:editor:only
task dist
task test:dist
mv -T "dist/$version" "$dest"
echo "Verified v$version in $dest"
