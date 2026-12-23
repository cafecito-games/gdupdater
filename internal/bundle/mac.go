// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/cafecito-games/gdupdater/internal/model"
	"howett.net/plist"
)

// Inspect the arm64 executable header in a thin or universal Mach-O. Bound
// offsets and counts before reading fixed-size fields from a package.
func macExecutable(in io.ReaderAt) bool {
	thin := func(offset int64) bool {
		var h macho.FileHeader
		return binary.Read(io.NewSectionReader(in, offset, 32), binary.LittleEndian, &h) == nil &&
			h.Magic == macho.Magic64 && h.Cpu == macho.CpuArm64 && h.Type == macho.TypeExec
	}
	if thin(0) {
		return true
	}
	var header [8]byte
	if _, err := in.ReadAt(header[:], 0); err != nil {
		return false
	}
	be := binary.BigEndian
	width := 20
	switch be.Uint32(header[:]) {
	case macho.MagicFat:
	case 0xcafebabf:
		width = 32
	default:
		return false
	}
	count := be.Uint32(header[4:])
	if count > 32 {
		return false
	}
	for i := range count {
		var arch [32]byte
		if _, err := in.ReadAt(arch[:width], int64(8+int(i)*width)); err != nil {
			return false
		}
		if macho.Cpu(be.Uint32(arch[:])) != macho.CpuArm64 {
			continue
		}
		offset := uint64(be.Uint32(arch[8:]))
		if width == 32 {
			offset = be.Uint64(arch[8:])
		}
		return offset >= uint64(8+int(count)*width) && offset < maxFile && thin(int64(offset))
	}
	return false
}

func macEntry(app, gameID string) (string, error) {
	for _, dir := range []string{app, filepath.Join(app, "Contents"), filepath.Join(app, "Contents", "MacOS")} {
		if err := checkDir(dir); err != nil {
			return "", err
		}
	}
	path := filepath.Join(app, "Contents", "Info.plist")
	if err := checkFile(path, 1<<20); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var info struct {
		CFBundleIdentifier  string
		CFBundleExecutable  string
		CFBundlePackageType string
	}
	if _, err := plist.Unmarshal(data, &info); err != nil {
		return "", fmt.Errorf("Info.plist: %w", err)
	}
	if info.CFBundlePackageType != "APPL" || info.CFBundleIdentifier != gameID ||
		!validPath(info.CFBundleExecutable) || filepath.Base(info.CFBundleExecutable) != info.CFBundleExecutable {
		return "", errors.New("invalid or unexpected macOS bundle identity")
	}
	return info.CFBundleExecutable, nil
}

func checkMacGame(app string, r model.Release) error {
	entry, err := macEntry(app, r.GameID)
	if err != nil {
		return err
	}
	if entry != r.Entrypoint {
		return errors.New("CFBundleExecutable differs from the release entry point")
	}
	return executable(filepath.Join(app, "Contents", "MacOS", entry), model.MacOS, "")
}

func prepareMac(o Options, name string, r model.Release) error {
	if runtime.GOOS == "windows" {
		return errors.New("preparing macOS bundles requires a host preserving POSIX modes")
	}
	if err := checkStamp(o.Input, r.Target); err != nil {
		return err
	}
	source, err := os.OpenRoot(o.Input)
	if err != nil {
		return err
	}
	defer source.Close()
	idx, err := walkMac(source, true, nil)
	if err != nil {
		return err
	}
	if idx.app != name+".app" {
		return errors.New("exported application name does not match configuration")
	}
	app := filepath.Join(o.Input, idx.app)
	if err := checkMacGame(app, r); err != nil {
		return err
	}
	for _, reserved := range []string{"_CodeSignature", "Helpers/" + agent, "Resources/gdupdater"} {
		if _, err := os.Lstat(filepath.Join(app, "Contents", reserved)); !errors.Is(err, fs.ErrNotExist) {
			return errors.New("prepare requires an unsealed, unprepared export")
		}
	}
	root, err := readRoot(o.Root)
	if err != nil {
		return err
	}
	helper, err := companion(agent, r.Target)
	if err != nil || o.DryRun {
		return err
	}
	return stage(o.Output, func(tmp string) error {
		destination, err := os.OpenRoot(tmp)
		if err != nil {
			return err
		}
		defer destination.Close()
		idx, err := walkMac(source, true, func(path string, info fs.FileInfo) error {
			if info.IsDir() {
				return destination.Mkdir(path, 0755)
			}
			if info.Mode().Type() == fs.ModeSymlink {
				return nil
			}
			return copyFile(filepath.Join(o.Input, path), filepath.Join(tmp, path), info.Mode().Perm())
		})
		if err != nil {
			return err
		}
		if err := idx.finish(destination); err != nil {
			return err
		}
		contents := filepath.Join(tmp, idx.app, "Contents")
		helpers := filepath.Join(contents, "Helpers")
		if err := os.MkdirAll(helpers, 0755); err != nil {
			return err
		}
		if err := copyFile(helper, filepath.Join(helpers, agent), 0755); err != nil {
			return err
		}
		resources := filepath.Join(contents, "Resources", "gdupdater")
		if err := os.MkdirAll(resources, 0755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(resources, "root.json"), root, 0644); err != nil {
			return err
		}
		return model.Write(filepath.Join(resources, "release.json"), r)
	})
}

func checkMac(dir string) (model.Release, error) {
	var r model.Release
	root, err := os.OpenRoot(dir)
	if err != nil {
		return r, err
	}
	defer root.Close()
	idx, err := walkMac(root, false, nil)
	if err != nil {
		return r, err
	}
	app := filepath.Join(dir, idx.app)
	contents := filepath.Join(app, "Contents")
	resources := filepath.Join(contents, "Resources", "gdupdater")
	if err := readJSON(filepath.Join(resources, "release.json"), &r); err != nil {
		return r, err
	}
	if r.Target != model.MacOS {
		return r, errors.New("non-macOS release in application bundle")
	}
	if err := r.Validate(); err != nil {
		return r, err
	}
	if err := checkMacGame(app, r); err != nil {
		return r, err
	}
	if err := executable(filepath.Join(contents, "Helpers", agent), model.MacOS, ""); err != nil {
		return r, err
	}
	if _, err := readRoot(filepath.Join(resources, "root.json")); err != nil {
		return r, err
	}
	if err := checkFile(filepath.Join(contents, "_CodeSignature", "CodeResources"), maxFile); err != nil {
		return r, fmt.Errorf("missing macOS resource seal: %w", err)
	}
	if model.Target == model.MacOS {
		return r, checkAppleTrust(app, r)
	}
	// A publishing host can check the archive contract and TUF bytes.
	// Apple signature enforcement is mandatory for native activation.
	return r, nil
}
