// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

func pinTestParent(t *testing.T, s *session) {
	t.Helper()
	fd, err := unix.PidfdOpen(s.pid, 0)
	requireOK(t, err)
	s.parentFD = fd
	t.Cleanup(func() { unix.Close(fd) })
}

func TestUnwritableJournal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write through ordinary permission bits")
	}
	s := fixture(t, false)
	requireOK(t, os.Chmod(s.state, 0500))
	defer os.Chmod(s.state, 0700)
	if err := s.begin(t.Context()); model.Code(err) != "not_writable" {
		t.Fatalf("journal denial: %v", err)
	}
	checkRestart(t, s, 41, "")
}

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

func TestGameInputStopsAtParentExitWithWriterStillOpen(t *testing.T) {
	child := exec.Command("sleep", "30")
	requireOK(t, child.Start())
	defer child.Process.Kill()
	fd, err := unix.PidfdOpen(child.Process.Pid, 0)
	requireOK(t, err)
	defer unix.Close(fd)
	r, w, err := os.Pipe()
	requireOK(t, err)
	defer r.Close()
	defer w.Close()
	in := gameInput{r, fd}
	_, err = w.WriteString("a")
	requireOK(t, err)
	var buf [1]byte
	if n, err := in.Read(buf[:]); n != 1 || err != nil || buf[0] != 'a' {
		t.Fatalf("read from live game: n=%d, err=%v, data=%q", n, err, buf)
	}
	done := make(chan error, 1)
	go func() {
		_, err := in.Read(buf[:])
		done <- err
	}()
	requireOK(t, child.Process.Kill())
	_ = child.Wait()
	select {
	case err := <-done:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("expected EOF after game exit, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("helper waited for an inherited writer after game exit")
	}
}
