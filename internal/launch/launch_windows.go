// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build windows && amd64

package launch

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/windows"
)

func linked(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func executable(path string, _ os.FileInfo) bool {
	return filepath.IsLocal(filepath.Base(path)) && strings.EqualFold(filepath.Ext(path), ".exe")
}

func leasePath(game string) string {
	return filepath.Join(game, "state", "instance.lock")
}

// Acquire denies competing writers and deletes until the last process holding
// this file object exits. No stale lock file can prevent a subsequent launch.
func Acquire(game string) (*os.File, error) {
	for _, dir := range []string{game, filepath.Join(game, "state")} {
		if err := Directory(dir); err != nil {
			return nil, err
		}
	}
	name := leasePath(game)
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil, model.Error("busy", err)
	}
	if err != nil {
		return nil, err
	}
	return checkedLease(name, h)
}

func checkedLease(name string, h windows.Handle) (*os.File, error) {
	file := os.NewFile(uintptr(h), name)
	if file == nil {
		windows.CloseHandle(h)
		return nil, errors.New("invalid installation lease")
	}
	st, err := file.Stat()
	var data windows.ByHandleFileInformation
	if err != nil || !st.Mode().IsRegular() || linked(st) ||
		windows.GetFileInformationByHandle(h, &data) != nil || data.NumberOfLinks != 1 || !sameLease(name, data) {
		file.Close()
		return nil, errors.New("wrong installation lease")
	}
	return file, nil
}

// Open the expected file with sharing compatible with the writer. A normal
// data open would contend with the lease we are validating.
func sameLease(name string, held windows.ByHandleFileInformation) bool {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return false
	}
	ref, err := windows.CreateFile(path, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(ref)
	var want windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(ref, &want) == nil && want.VolumeSerialNumber == held.VolumeSerialNumber &&
		want.FileIndexHigh == held.FileIndexHigh && want.FileIndexLow == held.FileIndexLow
}

// Inherited takes a reference to the installation lease held by the verified
// parent game. Godot's execute_with_pipe passes only the three standard handles,
// so the game cannot directly pass its lease through to the agent.
func Inherited(game string) (*os.File, error) {
	value, err := strconv.ParseUint(os.Getenv(LeaseEnv), 10, 64)
	if err != nil || value == 0 {
		return nil, errors.New("missing launcher lease")
	}
	parent, err := windows.OpenProcess(windows.PROCESS_DUP_HANDLE, false, uint32(os.Getppid()))
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(parent)
	var h windows.Handle
	if err := windows.DuplicateHandle(parent, windows.Handle(value), windows.CurrentProcess(), &h, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return nil, err
	}
	return checkedLease(leasePath(game), h)
}

func initial(exe string, args []string, lease *os.File) error {
	cmd, err := start(exe, args, os.Environ(), lease)
	if err != nil {
		return err
	}
	return cmd.Wait()
}

// Restart starts a supervised game with a clean argument list. Only desktop,
// user-profile and certificate locations are carried over from the old game.
func Restart(exe string, lease *os.File) (*exec.Cmd, error) {
	var env []string
	for _, key := range strings.Fields("SystemRoot SystemDrive WINDIR APPDATA LOCALAPPDATA PROGRAMDATA ProgramFiles ProgramFiles(x86) CommonProgramFiles USERPROFILE HOMEDRIVE HOMEPATH USERNAME USERDOMAIN TEMP TMP PATH XDG_DATA_HOME SSL_CERT_FILE SSL_CERT_DIR") {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return start(exe, nil, env, lease)
}

// Pass only a temporary inheritable copy, not the supervisor's original handle.
// Go's CreateProcess wrapper uses an explicit list of inherited handles.
func start(exe string, args, env []string, lease *os.File) (*exec.Cmd, error) {
	var inherited windows.Handle
	self := windows.CurrentProcess()
	if err := windows.DuplicateHandle(self, windows.Handle(lease.Fd()), self, &inherited, 0, true, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return nil, err
	}
	defer windows.CloseHandle(inherited)
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = append(env, LeaseEnv+"="+strconv.FormatUint(uint64(inherited), 10))
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags:              windows.CREATE_NO_WINDOW,
		AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(inherited)},
	}
	return cmd, cmd.Start()
}
