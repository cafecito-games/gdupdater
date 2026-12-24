// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build amd64 && e2e

package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/launch"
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

// A browser opened for sign-in can outlive both the game and its helper.
func TestRelaunchWithBrowserOpen(t *testing.T) {
	f := setup(t)
	f.export(41, "apple")
	f.install()

	opener := f.path("bin/xdg-open")
	f.write(opener, `#!/bin/sh
echo "${GDUPDATER_LEASE-unset}" > "$XDG_DATA_HOME/browser.lease"
echo $$ > "$XDG_DATA_HOME/browser.pid"
exec sleep 90
`)
	must(t, os.Chmod(opener, 0700))
	f.playerEnv = append(f.playerEnv, "PATH="+filepath.Dir(opener)+":"+os.Getenv("PATH"))
	first := f.launch()
	f.startup(41, false)
	f.command("open_browser")
	var browser *os.Process
	for range 200 {
		data, err := os.ReadFile(filepath.Join(f.data, "browser.pid"))
		if err == nil && len(data) > 0 {
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			must(t, err)
			browser, err = os.FindProcess(pid)
			must(t, err)
			defer browser.Release()
			defer browser.Kill()
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	f.assert(browser != nil, "xdg-open did not start")
	marker, err := os.ReadFile(filepath.Join(f.data, "browser.lease"))
	must(t, err)
	f.assert(string(marker) == "unset\n", "xdg-open inherited the launcher environment")
	dir := fmt.Sprintf("/proc/%d/fd", browser.Pid)
	fds, err := os.ReadDir(dir)
	must(t, err)
	for _, fd := range fds {
		target, _ := os.Readlink(filepath.Join(dir, fd.Name()))
		f.assert(target != f.game, "xdg-open inherited the game directory as fd %s", fd.Name())
	}
	if lease, err := launch.Acquire(f.game); err == nil {
		lease.Close()
		t.Fatal("browser start released the running game's lease")
	}
	f.command("quit")
	f.expect(41, "quit")
	must(t, first.Wait())
	f.waitUnlocked()
	second := f.launch()
	f.startup(41, false)
	must(t, browser.Signal(syscall.Signal(0)))
	f.command("quit")
	f.expect(41, "quit")
	must(t, second.Wait())
	f.waitUnlocked()
}
