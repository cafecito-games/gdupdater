// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"errors"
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
