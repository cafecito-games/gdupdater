// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package macbundle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// ErrExchanged marks a failure to confirm persistence after a successful
// exchange. Inspect both paths and the transaction journal before recovery.
var ErrExchanged = errors.New("exchange completed but its durability is uncertain")

type location struct {
	path string
	info unix.Stat_t
}

func restricted(path string) bool {
	for part := range strings.SplitSeq(path, "/") {
		if strings.EqualFold(part, "AppTranslocation") || strings.EqualFold(part, "Downloads") {
			return true
		}
	}
	return false
}

func inspect(path string) (location, error) {
	if err := appPath(path); err != nil {
		return location{}, err
	}
	var volume unix.Statfs_t
	if err := unix.Statfs(path, &volume); err != nil {
		return location{}, err
	}
	// Apple offers no supported translocation detection API. Refuse known
	// paths as well as restricted mounts, without locating the original app.
	if restricted(path) || restricted(unix.ByteSliceToString(volume.Mntonname[:])) {
		return location{}, errors.New("move the app to ~/Applications in Finder before updating")
	}
	if volume.Flags&(unix.MNT_RDONLY|unix.MNT_NOEXEC) != 0 || volume.Flags&unix.MNT_LOCAL == 0 ||
		unix.ByteSliceToString(volume.Fstypename[:]) != "apfs" {
		return location{}, errors.New("move the app to a writable local APFS volume")
	}
	l := location{path: path}
	if err := unix.Lstat(path, &l.info); err != nil {
		return location{}, err
	}
	if l.info.Uid != uint32(os.Geteuid()) || l.info.Flags&(unix.UF_IMMUTABLE|unix.SF_IMMUTABLE) != 0 {
		return location{}, errors.New("application must be unlocked and owned by this user")
	}
	if err := unix.Access(filepath.Dir(path), unix.W_OK|unix.X_OK); err != nil {
		return location{}, fmt.Errorf("move the app into a writable folder: %w", err)
	}
	return l, nil
}

// CheckLocation checks a canonical absolute .app path and its enclosing
// volume and directory for suitability for a user-level bundle exchange.
func CheckLocation(path string) error {
	_, err := inspect(path)
	return err
}

// Exchange validates both installed and staged apps and atomically trades
// their paths. The previous installation remains intact at staged. The caller
// must hold the install lock and wait for the old game to exit first.
func Exchange(installed, staged string, id Identity) error {
	return replace(installed, staged, id, false)
}

// Restore exchanges a failed, stopped trial with the retained previous app.
// The previous app must validate. The failed trial can have a broken seal.
func Restore(installed, previous string, id Identity) error {
	return replace(installed, previous, id, true)
}

func replace(installed, replacement string, id Identity, recovery bool) error {
	a, err := inspect(installed)
	if err != nil {
		return err
	}
	b, err := inspect(replacement)
	if err != nil {
		return err
	}
	if !recovery {
		if err := Validate(installed, id); err != nil {
			return fmt.Errorf("installed application: %w", err)
		}
	}
	if err := Validate(replacement, id); err != nil {
		return fmt.Errorf("replacement application: %w", err)
	}
	return swap(a, b)
}

// Open the original parent without following links and compare the
// directory's identity to the one inspected before code verification.
func (l location) parent() (int, error) {
	fd, err := unix.Open(filepath.Dir(l.path), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY, 0)
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(fd, filepath.Base(l.path), &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		unix.Close(fd)
		return -1, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Dev != l.info.Dev || st.Ino != l.info.Ino {
		unix.Close(fd)
		return -1, errors.New("bundle directory changed during validation")
	}
	return fd, nil
}

func swap(a, b location) error {
	if a.info.Dev != b.info.Dev {
		return unix.EXDEV
	}
	if a.info.Ino == b.info.Ino || strings.HasPrefix(a.path, b.path+"/") || strings.HasPrefix(b.path, a.path+"/") {
		return errors.New("exchange requires two independent application bundles")
	}
	left, err := a.parent()
	if err != nil {
		return err
	}
	defer unix.Close(left)
	right, err := b.parent()
	if err != nil {
		return err
	}
	defer unix.Close(right)
	if err := unix.RenameatxNp(left, filepath.Base(a.path), right, filepath.Base(b.path), unix.RENAME_SWAP|unix.RENAME_NOFOLLOW_ANY); err != nil {
		return fmt.Errorf("atomic application exchange: %w", err)
	}
	if err := errors.Join(unix.Fsync(left), unix.Fsync(right)); err != nil {
		return errors.Join(ErrExchanged, err)
	}
	return nil
}
