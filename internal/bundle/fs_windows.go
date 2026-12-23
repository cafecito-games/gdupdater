// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

func reparse(info fs.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func checkLinks(root *os.Root, name string, info fs.FileInfo) error {
	if reparse(info) {
		return fmt.Errorf("reparse point at %q", name)
	}
	if info.IsDir() {
		return nil
	}
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	var data windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &data); err != nil {
		return err
	}
	if data.NumberOfLinks != 1 {
		return fmt.Errorf("hard link at %q", name)
	}
	return nil
}

// CheckSpace checks that size additional bytes can be written on dir's volume.
func CheckSpace(dir string, size int64) error {
	ptr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	var free uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &free, nil, nil); err != nil {
		return err
	}
	if uint64(size) > free {
		return syscall.ENOSPC
	}
	return nil
}
