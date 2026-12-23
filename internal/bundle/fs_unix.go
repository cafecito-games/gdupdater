// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build !windows

package bundle

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

func reparse(info fs.FileInfo) bool { return info.Mode()&fs.ModeSymlink != 0 }

func checkLinks(_ *os.Root, name string, info fs.FileInfo) error {
	if !info.IsDir() && info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return fmt.Errorf("hard link at %q", name)
	}
	return nil
}

// CheckSpace checks that size additional bytes can be written on dir's volume.
func CheckSpace(dir string, size int64) error {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return err
	}
	if uint64(size) > stat.Bavail*uint64(stat.Bsize) {
		return syscall.ENOSPC
	}
	return nil
}

func verifyPublisher(path, publisher string) error {
	return fmt.Errorf("checking Authenticode for %q requires a Windows host", path)
}
