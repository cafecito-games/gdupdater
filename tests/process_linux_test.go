// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build amd64 && e2e

package tests

import (
	"fmt"
	"os"
	"strings"
)

const (
	cliPath       = "../out/bin/gdupdater"
	launcherName  = "Orchard"
	gameName      = "orchard.x86_64"
	presetName    = "Linux"
	archiveSuffix = "tar.gz"
	nativeName    = "orchard_native.so"
)

func (f *fixture) owns(pid int) bool {
	exe, _ := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	return strings.HasPrefix(exe, f.game+"/versions/")
}
