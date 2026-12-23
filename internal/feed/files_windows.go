// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package feed

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/windows"
)

type lock windows.Handle

func (l lock) Close() error { return windows.CloseHandle(windows.Handle(l)) }

// Use a kernel object named by volume and file ID. Its existence, rather
// than goroutine-to-thread affinity, determines exclusive ownership.
func lockDirectory(dir string) (lock, error) {
	d, err := os.Open(dir)
	if err != nil {
		return 0, err
	}
	defer d.Close()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(d.Fd()), &info); err != nil {
		return 0, err
	}
	name, err := windows.UTF16PtrFromString(fmt.Sprintf(`Global\GDUpdater-%08x-%08x%08x`, info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow))
	if err != nil {
		return 0, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return 0, model.Error("busy", err)
	}
	return lock(h), err
}

// Lock takes the exclusive single-writer lease on a repository or cache
// directory. A second holder fails immediately with the busy code.
func Lock(dir string) (io.Closer, error) { return lockDirectory(dir) }
