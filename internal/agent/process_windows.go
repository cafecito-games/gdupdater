// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"errors"
	"io"
	"os"
	"time"

	"github.com/cafecito-games/gdupdater/internal/launch"
	"github.com/cafecito-games/gdupdater/internal/wintrial"
	"golang.org/x/sys/windows"
)

type parentHandle = *wintrial.Process

func (s *session) input() io.Reader { return os.Stdin }

func (s *session) bind(exe string) (*session, error) {
	parent, err := wintrial.Parent(exe)
	if err != nil {
		return nil, err
	}
	if int(parent.PID) != s.pid {
		parent.Close()
		return nil, errors.New("unexpected parent game")
	}
	s.parentFD = parent
	s.lease, err = launch.Inherited(s.game)
	if err != nil {
		parent.Close()
		return nil, err
	}
	return s, nil
}

func (s *session) close() {
	s.parentFD.Close()
	s.lease.Close()
}

func (s *session) waitForExit() bool {
	exited, _, err := s.parentFD.Wait(s.leave)
	return exited && err == nil
}

// Test the actual permissions of the destination. A directory's read-only
// attribute does not tell us whether this user may add a subdirectory.
func writable(dir string) error {
	probe, err := os.MkdirTemp(dir, ".install-probe-")
	if err != nil {
		return err
	}
	return os.Remove(probe)
}

// Move to a new build directory without replacing any existing contents.
func install(stage, dest string) error {
	src, err := windows.UTF16PtrFromString(stage)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(dest)
	if err != nil {
		return err
	}
	for range 10 {
		err = windows.MoveFileEx(src, dst, windows.MOVEFILE_WRITE_THROUGH)
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}
