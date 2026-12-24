// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cafecito-games/gdupdater/internal/macbundle"
	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

type parentHandle = int

func (s *session) input() io.Reader { return os.Stdin }

const trialEnv = "GDUPDATER_TRIAL"

func resources(app string) string {
	return filepath.Join(app, "Contents", "Resources", "gdupdater")
}

func applicationRelease(app string) (model.Release, error) {
	var r model.Release
	if err := model.Read(filepath.Join(resources(app), "release.json"), &r); err != nil {
		return r, err
	}
	if r.Target != model.MacOS || r.Validate() != nil {
		return r, invalidState
	}
	return r, nil
}

func attach() (*session, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	app := filepath.Dir(filepath.Dir(filepath.Dir(self)))
	if self != filepath.Join(app, "Contents", "Helpers", "gdupdater-agent") || os.Getppid() <= 1 {
		return nil, invalidState
	}
	current, err := applicationRelease(app)
	if err != nil {
		return nil, err
	}
	s := &session{game: app, root: filepath.Join(resources(app), "root.json"), current: current, pid: os.Getppid()}
	s.parentFD, err = watchExit(s.pid)
	if err != nil {
		return nil, err
	}
	if os.Getppid() != s.pid {
		s.close()
		return nil, invalidState
	}
	return s, nil
}

// Defer location and permission checks until hello so the game can offer
// actionable move instructions for a disk image or translocated launch.
func (s *session) prepareState() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	s.state, err = supportDir(home, s.game, s.current)
	if err != nil {
		return model.Error("not_writable", err)
	}
	if appProcess(s.game, s.current, s.pid) != nil || os.Getppid() != s.pid {
		return invalidState
	}
	return s.readPolicy()
}

// Keep one private directory per installation. A different channel or copy
// must never take over a pending transaction, even with the same bundle ID.
func supportDir(home, app string, r model.Release) (string, error) {
	if err := macbundle.CheckLocation(app); err != nil {
		return "", err
	}
	if !filepath.IsAbs(home) {
		return "", invalidState
	}
	parent := filepath.Join(home, "Library", "Application Support")
	for _, part := range []string{"GDUpdater", r.GameID, r.Channel, fmt.Sprintf("%x", sha256.Sum256([]byte(app)))} {
		parent = filepath.Join(parent, part)
		if err := os.Mkdir(parent, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		resolved, err := filepath.EvalSymlinks(parent)
		if err != nil || resolved != parent {
			return "", invalidState
		}
		info, err := os.Lstat(parent)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return "", invalidState
		}
	}
	var a, b unix.Stat_t
	if err := unix.Stat(app, &a); err != nil {
		return "", err
	}
	if err := unix.Stat(parent, &b); err != nil {
		return "", err
	}
	if a.Dev != b.Dev {
		return "", unix.EXDEV
	}
	return parent, nil
}

func (s *session) lock() error {
	f, err := os.Open(s.state)
	if err != nil {
		return err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return model.Error("busy", err)
	}
	s.lease = f
	return nil
}

func (s *session) close() {
	unix.Close(s.parentFD)
	if s.lease != nil {
		s.lease.Close()
	}
}

// LaunchServices does not pass a file descriptor from open(1) to an app.
// Match the executable vnode without reading arbitrary command lines.
// A zero expected PID requires no process to be using the executable.
func appProcess(app string, r model.Release, expected int) error {
	exe := filepath.Join(app, "Contents", "MacOS", r.Entrypoint)
	st, err := os.Lstat(exe)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return invalidState
	}
	// A loaded machine can take several seconds to list open files. With no
	// process expected, the supervisor has no game to return to if this check
	// times out. A live receipt must instead be judged well inside the five
	// seconds its helper waits for the commit.
	limit := 3 * time.Second
	if expected == 0 {
		limit = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-d", "txt", "-Fp", exe)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	output, err := cmd.CombinedOutput()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && len(output) == 0 && expected == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	found := false
	for line := range strings.SplitSeq(strings.TrimSpace(string(output)), "\n") {
		if line == "ftxt" {
			continue
		}
		if expected <= 1 || line != "p"+strconv.Itoa(expected) {
			return invalidState
		}
		found = true
	}
	if !found {
		return invalidState
	}
	return nil
}

// Subscribe before acknowledging handoff. A NOTE_EXIT notification belongs
// to the original kernel process, independent of numeric PID reuse.
func watchExit(pid int) (int, error) {
	q, err := unix.Kqueue()
	if err != nil {
		return -1, err
	}
	unix.CloseOnExec(q)
	var event unix.Kevent_t
	unix.SetKevent(&event, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ENABLE|unix.EV_ONESHOT)
	event.Fflags = unix.NOTE_EXIT
	if _, err = unix.Kevent(q, []unix.Kevent_t{event}, nil, nil); err != nil {
		unix.Close(q)
		return -1, err
	}
	return q, nil
}

func (s *session) waitForExit() bool {
	deadline := time.Now().Add(s.leave)
	for time.Now().Before(deadline) {
		timeout := unix.NsecToTimespec(time.Until(deadline).Nanoseconds())
		var events [1]unix.Kevent_t
		n, err := unix.Kevent(s.parentFD, nil, events[:], &timeout)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		e := events[0]
		return err == nil && n == 1 && e.Ident == uint64(s.pid) && e.Filter == unix.EVFILT_PROC &&
			e.Flags&unix.EV_ERROR == 0 && e.Fflags&unix.NOTE_EXIT != 0
	}
	return false
}

func openApp(app, trial string) (*exec.Cmd, error) {
	args := []string{"-n", "-W"}
	if trial != "" {
		args = append(args, "--env", trialEnv+"="+trial)
	}
	cmd := exec.Command("/usr/bin/open", append(args, app)...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}
