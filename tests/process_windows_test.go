// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build amd64 && e2e

package tests

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const (
	cliPath       = "../out/fixture-tools/gdupdater.exe"
	launcherName  = "Orchard.exe"
	gameName      = "orchard.exe"
	presetName    = "Windows"
	archiveSuffix = "zip"
	nativeName    = "orchard_native.dll"
)

func (f *fixture) owns(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	path := make([]uint16, 32768)
	n := uint32(len(path))
	if windows.QueryFullProcessImageName(h, 0, &path[0], &n) != nil {
		return false
	}
	directory := strings.ToLower(filepath.Join(f.game, "versions")) + "\\"
	state, err := windows.WaitForSingleObject(h, 0)
	return err == nil && state == uint32(windows.WAIT_TIMEOUT) && strings.HasPrefix(strings.ToLower(windows.UTF16ToString(path[:n])), directory)
}
