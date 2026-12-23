// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux && amd64

// Package launch resolves installed releases without any network or update logic.
package launch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

// LeaseEnv indicates the descriptor inherited from the stable launcher.
const LeaseEnv = "GDUPDATER_LEASE"

// Directory returns a real directory, refusing links even to another installation.
func Directory(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("invalid installation directory")
	}
	return nil
}

// BuildDir locates a single version under game.
func BuildDir(game string, build int) string {
	return filepath.Join(game, "versions", strconv.Itoa(build))
}

// Resolve checks all path components before returning an executable path.
func Resolve(game string, selector model.Selector) (model.Release, string, error) {
	var r model.Release
	if err := selector.Validate(); err != nil {
		return r, "", err
	}
	dir := BuildDir(game, selector.Build)
	for _, d := range []string{game, filepath.Dir(dir), dir} {
		if err := Directory(d); err != nil {
			return r, "", err
		}
	}
	if err := model.Read(filepath.Join(dir, "release.json"), &r); err != nil {
		return r, "", err
	}
	if r.Validate() != nil || r.Selector() != selector {
		return r, "", errors.New("release disagrees with installation")
	}
	exe := filepath.Join(dir, r.Entrypoint)
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil || resolved != exe {
		return r, "", errors.New("unresolved or linked executable")
	}
	st, err := os.Lstat(exe)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0100 == 0 || st.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return r, "", errors.New("invalid game executable")
	}
	return r, exe, nil
}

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

// Start replaces the offline launcher with the last confirmed game.
func Start(game string, args []string) error {
	lease, err := Acquire(game)
	if err != nil {
		return err
	}
	defer lease.Close()
	var s model.Selector
	if err := model.Read(filepath.Join(game, "current.json"), &s); err != nil {
		return err
	}
	_, exe, err := Resolve(game, s)
	if err != nil {
		return err
	}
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
