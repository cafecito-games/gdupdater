// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/theupdateframework/go-tuf/v2/metadata/trustedmetadata"
)

const (
	agent = "gdupdater-agent"
	boot  = "gdupdater-boot"
	stamp = "gdupdater-export.json"
)

func checkDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected directory at %q", dir)
	}
	return nil
}

func checkFile(path string, limit int64) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return fmt.Errorf("invalid file or size at %q", path)
	}
	return nil
}

// Inspect only the fixed-size ELF header. Never execute packaged code or
// allocate buffers based on lengths declared in the executable.
func executable(path string) error {
	if err := checkFile(path, maxFile); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	var h elf.Header64
	if info.Mode()&0100 == 0 || binary.Read(f, binary.LittleEndian, &h) != nil ||
		string(h.Ident[:4]) != elf.ELFMAG || h.Ident[elf.EI_CLASS] != byte(elf.ELFCLASS64) ||
		h.Ident[elf.EI_DATA] != byte(elf.ELFDATA2LSB) || h.Machine != uint16(elf.EM_X86_64) ||
		(h.Type != uint16(elf.ET_EXEC) && h.Type != uint16(elf.ET_DYN)) || h.Entry == 0 {
		return fmt.Errorf("expected executable Linux x86-64 ELF at %q", path)
	}
	return nil
}

func readRoot(path string) (data []byte, err error) {
	const maxRoot = 512000 // Match go-tuf's RootMaxLength.
	if err := checkFile(path, maxRoot); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err = io.ReadAll(io.LimitReader(f, maxRoot+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxRoot {
		return nil, errors.New("trusted root too large")
	}
	// Some invalid JSON shapes (null role values) can cause the upstream
	// metadata decoder to panic. A malformed root never validates.
	defer func() {
		if recover() != nil {
			data, err = nil, errors.New("malformed TUF root")
		}
	}()
	trusted, err := trustedmetadata.New(data)
	if err != nil {
		return nil, fmt.Errorf("invalid TUF root: %w", err)
	}
	if !trusted.Root.Signed.ConsistentSnapshot || trusted.Root.Signed.Version < 1 {
		return nil, errors.New("expected versioned TUF root with consistent snapshots")
	}
	return data, nil
}

func developerFile(name string) bool {
	switch filepath.Base(name) {
	case "gdupdater", "gdupdater.exe", "gdupdater.cmd", stamp, boot:
		return true
	}
	return strings.HasPrefix(name, "addons/gdupdater/")
}

// CheckTree verifies the prepared version directory's structure, executables,
// TUF root format and identity. It does not authenticate the package bytes.
func CheckTree(dir string, expected model.Release) error {
	if err := expected.Validate(); err != nil {
		return err
	}
	if err := checkDir(dir); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	err = walk(root, func(name string, info fs.FileInfo) error {
		if !info.IsDir() && developerFile(name) {
			return fmt.Errorf("unexpected developer file %q", name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	var actual model.Release
	if err := model.Read(filepath.Join(dir, "release.json"), &actual); err != nil {
		return err
	}
	if expected != actual || actual.Entrypoint == agent {
		return errors.New("unexpected packaged release identity")
	}
	if err := executable(filepath.Join(dir, actual.Entrypoint)); err != nil {
		return err
	}
	if err := executable(filepath.Join(dir, agent)); err != nil {
		return err
	}
	_, err = readRoot(filepath.Join(dir, "root.json"))
	return err
}
