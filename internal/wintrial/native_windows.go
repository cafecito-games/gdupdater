// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package wintrial implements Windows process and file operations for the
// native trial probe. It receives paths from a validated installation layout.
package wintrial

import (
	"errors"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Process owns a single kernel handle bound to the original process.
type Process struct {
	PID    uint32
	handle windows.Handle
}

// Parent pins the still-running game that launched this helper.
func Parent(expected string) (*Process, error) {
	pid := uint32(os.Getppid())
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return nil, err
	}
	path := make([]uint16, 32768)
	n := uint32(len(path))
	if err := windows.QueryFullProcessImageName(h, 0, &path[0], &n); err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	// GetModuleFileName and QueryFullProcessImageName can disagree on
	// short aliases such as RUNNER~1 even for the very same executable.
	parentInfo, parentErr := os.Stat(windows.UTF16ToString(path[:n]))
	gameInfo, gameErr := os.Stat(expected)
	if parentErr != nil || gameErr != nil || !os.SameFile(parentInfo, gameInfo) {
		windows.CloseHandle(h)
		return nil, errors.New("unexpected parent process")
	}
	return &Process{pid, h}, nil
}

// Start launches the exact GUI executable without a shell, a console,
// inherited handles or a copy of the previous command line.
func Start(executable string) (*Process, error) {
	if !filepath.IsAbs(executable) {
		return nil, errors.New("executable must be absolute")
	}
	app, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return nil, err
	}
	// These fixed probe flags leave the Windows display server and real
	// renderer enabled. Hosted runners lack a default audio endpoint.
	args := []string{executable, "--audio-driver", "Dummy", "--verbose",
		"--log-file", filepath.Join(filepath.Dir(executable), "trial.log")}
	// Keep the release preset independent of the CI renderer choice.
	if os.Getenv("GDUPDATER_SWIFTSHADER") == "" {
		args = append(args, "--rendering-driver", "opengl3_angle")
	}
	cmd, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return nil, err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(executable))
	if err != nil {
		return nil, err
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(app, cmd, nil, nil, false, windows.CREATE_NO_WINDOW, nil, dir, &si, &pi); err != nil {
		return nil, err
	}
	windows.CloseHandle(pi.Thread)
	return &Process{pi.ProcessId, pi.Process}, nil
}

// AssignToJob places the process and its future descendants under a caller's
// job object, allowing the test harness to clean up only its own fixtures.
func (p *Process) AssignToJob(job windows.Handle) error {
	return windows.AssignProcessToJobObject(job, p.handle)
}

// Close releases a process handle without terminating the game.
func (p *Process) Close() error { return windows.CloseHandle(p.handle) }

// Wait reports exit and the exit code, or false on timeout.
func (p *Process) Wait(timeout time.Duration) (bool, uint32, error) {
	if timeout < 0 || timeout > time.Hour {
		return false, 0, errors.New("invalid wait timeout")
	}
	result, err := windows.WaitForSingleObject(p.handle, uint32(timeout.Milliseconds()))
	if err != nil {
		return false, 0, err
	}
	if result == uint32(windows.WAIT_TIMEOUT) {
		return false, 0, nil
	}
	if result != windows.WAIT_OBJECT_0 {
		return false, 0, errors.New("unexpected process wait result")
	}
	var code uint32
	err = windows.GetExitCodeProcess(p.handle, &code)
	return true, code, err
}

// Guard holds the exclusive writer lease on a single installation.
type Guard struct {
	dir    string
	handle windows.Handle
}

// Acquire fails immediately while a different supervisor owns the lease.
func Acquire(dir string) (*Guard, error) {
	name, err := windows.UTF16PtrFromString(filepath.Join(dir, "install.lock"))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return &Guard{dir, h}, nil
}

// Close disarms this writer and releases the lease.
func (g *Guard) Close() error {
	h := g.handle
	g.handle = windows.InvalidHandle
	return windows.CloseHandle(h)
}

// Commit flushes a complete selector and replaces it on the same volume.
// No live executable, DLL, or game data is overwritten during the switch.
func (g *Guard) Commit(selector []byte) error {
	if g.handle == windows.InvalidHandle {
		return errors.New("writer lease closed")
	}
	f, err := os.CreateTemp(g.dir, ".current-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(selector); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(f.Name())
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(filepath.Join(g.dir, "current.json"))
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 10; attempt++ {
		err = windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}
