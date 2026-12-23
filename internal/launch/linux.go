// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux && amd64

package launch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

// Acquire locks the game directory independently of its mutable contents.
// Children keep this same open file description across exec and handoff.
func Acquire(game string) (*os.File, error) {
	if err := Directory(game); err != nil {
		return nil, err
	}
	f, err := os.Open(game)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, model.Error("busy", err)
	}
	return f, nil
}

// Inherited returns the launcher lease only when it refers to this same install.
func Inherited(game string) (*os.File, error) {
	fd, err := strconv.Atoi(os.Getenv(LeaseEnv))
	if err != nil || fd < 3 {
		return nil, errors.New("missing launcher lease")
	}
	f := os.NewFile(uintptr(fd), "lease")
	if f == nil {
		return nil, errors.New("invalid launcher lease")
	}
	st, err := f.Stat()
	want, statErr := os.Stat(game)
	if err != nil || statErr != nil || !os.SameFile(st, want) {
		return nil, errors.New("wrong launcher lease")
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return nil, model.Error("busy", err)
	}
	unix.CloseOnExec(fd)
	return f, nil
}

func linked(st os.FileInfo) bool { return st.Mode()&os.ModeSymlink != 0 }

func executable(path string, st os.FileInfo) bool {
	resolved, err := filepath.EvalSymlinks(path)
	return err == nil && resolved == path && st.Mode().Perm()&0100 != 0 && st.Mode()&(os.ModeSetuid|os.ModeSetgid) == 0
}

func initial(exe string, args []string, lease *os.File) error {
	fd := int(lease.Fd())
	if _, err := unix.FcntlInt(lease.Fd(), unix.F_SETFD, 0); err != nil {
		return err
	}
	if err := os.Setenv(LeaseEnv, strconv.Itoa(fd)); err != nil {
		return err
	}
	return unix.Exec(exe, append([]string{exe}, args...), os.Environ())
}

// DesktopEnv carries only the desktop session, user data and system trust settings
// into a supervised launch. No previous launch arguments or loader overrides survive.
func DesktopEnv() []string {
	env := []string{LeaseEnv + "=3"}
	for _, key := range strings.Fields("HOME USER LOGNAME LANG LC_ALL LC_CTYPE PATH DISPLAY XAUTHORITY XDG_DATA_HOME XDG_CONFIG_HOME XDG_CACHE_HOME XDG_RUNTIME_DIR XDG_SESSION_TYPE WAYLAND_DISPLAY DBUS_SESSION_BUS_ADDRESS PULSE_SERVER SSL_CERT_FILE SSL_CERT_DIR") {
		if v, ok := os.LookupEnv(key); ok {
			env = append(env, fmt.Sprintf("%s=%s", key, v))
		}
	}
	return env
}

// Restart starts a supervised game without replaying the user's arguments.
func Restart(exe string, lease *os.File) (*exec.Cmd, error) {
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = DesktopEnv()
	cmd.ExtraFiles = []*os.File{lease}
	return cmd, cmd.Start()
}
