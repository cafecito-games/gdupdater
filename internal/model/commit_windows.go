// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Replace uses write-through on the same volume and bounds transient retries
// when scanners or a concurrent reader temporarily block replacement.
func Replace(tmp, dest string) error {
	src, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(dest)
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 10; attempt++ {
		err = windows.MoveFileEx(src, dst, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

// SyncDir needs no separate action on Windows. Writers flush each file and
// commit replacements with MOVEFILE_WRITE_THROUGH. Directories cannot be
// flushed with an ordinary unprivileged handle on this platform.
func SyncDir(string) error { return nil }

// A reader can collide with the brief exclusive window of a concurrent
// Replace. Bound the same transient retries that writers already use.
func openForRead(path string) (*os.File, error) {
	var f *os.File
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		f, err = os.Open(path)
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return f, err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, err
}

// volumeFull reports the native errors that Go does not map to ENOSPC.
func volumeFull(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL)
}
