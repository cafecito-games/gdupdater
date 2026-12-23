// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"golang.org/x/sys/unix"
	"os/exec"
	"testing"
	"time"
)

func TestWaitForRealExit(t *testing.T) {
	s := installed(t)
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Process.Kill()
	fd, err := unix.PidfdOpen(child.Process.Pid, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	s.parentFD = fd
	s.leave = 15 * time.Millisecond
	if s.waitForExit() {
		t.Fatal("living process treated as exited")
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	s.leave = time.Second
	if !s.waitForExit() {
		t.Fatal("missed actual exit")
	}
}
