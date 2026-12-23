// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/cafecito-games/gdupdater/internal/launch"
	"golang.org/x/sys/unix"
)

type parentHandle = int

func (s *session) bind(exe string) (*session, error) {
	var err error
	if s.lease, err = launch.Inherited(s.game); err != nil {
		return nil, err
	}
	if s.parentFD, err = unix.PidfdOpen(s.pid, 0); err != nil {
		s.lease.Close()
		return nil, err
	}
	parent, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", s.pid))
	if err != nil || os.Getppid() != s.pid || parent != exe {
		s.close()
		return nil, errors.New("unexpected game process")
	}
	return s, nil
}

func (s *session) close() {
	unix.Close(s.parentFD)
	s.lease.Close()
}

// waitForExit uses the original kernel process handle even after pipe EOF,
// parent reparenting, or numeric PID reuse.
func (s *session) waitForExit() bool {
	deadline := time.Now().Add(s.leave)
	for time.Now().Before(deadline) {
		poll := []unix.PollFd{{Fd: int32(s.parentFD), Events: unix.POLLIN}}
		n, err := unix.Poll(poll, int(time.Until(deadline).Milliseconds())+1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return err == nil && n == 1 && poll[0].Revents&unix.POLLIN != 0
	}
	return false
}

func writable(dir string) error { return unix.Access(dir, unix.W_OK) }

// install moves the staged build into place without replacing anything.
// Filesystems without RENAME_NOREPLACE, such as NTFS and exFAT mounts, get an
// ordinary rename. The lease holder already found the destination absent.
func install(stage, dest string) error {
	err := unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, dest, unix.RENAME_NOREPLACE)
	if !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.ENOTSUP) {
		return err
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		return unix.EEXIST
	}
	return os.Rename(stage, dest)
}
