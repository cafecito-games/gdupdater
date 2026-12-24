// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"debug/elf"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/theupdateframework/go-tuf/v2/metadata/trustedmetadata"
)

func binaryName(name, target string) string {
	if target == model.Windows {
		return name + ".exe"
	}
	return name
}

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
	if !info.IsDir() || reparse(info) {
		return fmt.Errorf("expected directory at %q", dir)
	}
	return nil
}

func checkFile(path string, limit int64) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || reparse(info) || info.Size() <= 0 || info.Size() > limit {
		return fmt.Errorf("invalid file or size at %q", path)
	}
	return nil
}

// readFile returns the contents of a regular, non-empty file of at most
// limit bytes. The bound holds even if the file grows after it is checked.
func readFile(path string, limit int64) ([]byte, error) {
	if err := checkFile(path, limit); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file grew beyond %d bytes at %q", limit, path)
	}
	return data, nil
}

// Inspect only fixed-size ELF and PE headers. Never execute packaged code or
// allocate buffers based on lengths declared in the executable.
func executable(path, target, publisher string) error {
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
	if target == model.MacOS {
		if (runtime.GOOS != "windows" && info.Mode()&0100 == 0) || !macExecutable(f) {
			return fmt.Errorf("expected arm64 Mach-O executable at %q", path)
		}
		return nil
	}
	if target == model.Windows {
		if !strings.EqualFold(filepath.Ext(path), ".exe") || !windowsPath(filepath.Base(path)) || !guiPE(f) {
			return fmt.Errorf("expected Windows x86-64 GUI executable at %q", path)
		}
		if publisher != "" {
			return verifyPublisher(path, publisher)
		}
		return nil
	}
	h, ok := linuxHeader(f)
	if target != model.Linux || (runtime.GOOS != "windows" && info.Mode()&0100 == 0) || !ok ||
		(h.Type != uint16(elf.ET_EXEC) && h.Type != uint16(elf.ET_DYN)) || h.Entry == 0 {
		return fmt.Errorf("expected executable Linux x86-64 ELF at %q", path)
	}
	return nil
}

func linuxHeader(f io.Reader) (elf.Header64, bool) {
	var h elf.Header64
	ok := binary.Read(f, binary.LittleEndian, &h) == nil &&
		string(h.Ident[:4]) == elf.ELFMAG && h.Ident[elf.EI_CLASS] == byte(elf.ELFCLASS64) &&
		h.Ident[elf.EI_DATA] == byte(elf.ELFDATA2LSB) && h.Machine == uint16(elf.EM_X86_64)
	return h, ok
}

func checkNativeLibrary(path string) error {
	if err := checkFile(path, maxFile); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if h, ok := linuxHeader(f); !ok || h.Type != uint16(elf.ET_DYN) || h.Entry != 0 {
		return fmt.Errorf("expected Linux x86-64 shared library at %q", path)
	}
	return nil
}

func guiPE(file io.ReaderAt) bool {
	var dos [64]byte
	if _, err := file.ReadAt(dos[:], 0); err != nil || string(dos[:2]) != "MZ" {
		return false
	}
	offset := binary.LittleEndian.Uint32(dos[60:])
	var header struct {
		Signature [4]byte
		COFF      pe.FileHeader
		Optional  pe.OptionalHeader64
	}
	if offset < 64 || binary.Read(io.NewSectionReader(file, int64(offset), 512), binary.LittleEndian, &header) != nil {
		return false
	}
	c, o := header.COFF, header.Optional
	return string(header.Signature[:]) == "PE\x00\x00" && c.Machine == pe.IMAGE_FILE_MACHINE_AMD64 &&
		c.Characteristics&(pe.IMAGE_FILE_EXECUTABLE_IMAGE|pe.IMAGE_FILE_DLL) == pe.IMAGE_FILE_EXECUTABLE_IMAGE &&
		c.NumberOfSections > 0 && int(c.SizeOfOptionalHeader) >= binary.Size(o) &&
		o.Magic == 0x20b && o.AddressOfEntryPoint > 0 && o.AddressOfEntryPoint < o.SizeOfImage && o.Subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_GUI
}

func readRoot(path string) (data []byte, err error) {
	const maxRoot = 512000 // Match go-tuf's RootMaxLength.
	data, err = readFile(path, maxRoot)
	if err != nil {
		return nil, err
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
	name = strings.ToLower(name)
	switch filepath.Base(name) {
	case "gdupdater", "gdupdater.exe", "gdupdater.cmd", stamp, boot, boot + ".exe":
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
	if expected.Target == model.Windows && (!windowsPath(expected.Entrypoint) || !strings.EqualFold(filepath.Ext(expected.Entrypoint), ".exe")) {
		return errors.New("invalid Windows entry point")
	}
	if err := checkDir(dir); err != nil {
		return err
	}
	if expected.Target == model.MacOS {
		actual, err := checkMac(dir)
		if err != nil {
			return err
		}
		if actual != expected {
			return errors.New("unexpected packaged app identity")
		}
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	names := windowsNames{}
	err = walk(root, func(name string, info fs.FileInfo) error {
		if !info.IsDir() && developerFile(name) {
			return fmt.Errorf("unexpected developer file %q", name)
		}
		if expected.Target == model.Windows {
			return names.add(name)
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
	helper := binaryName(agent, actual.Target)
	if expected != actual || strings.EqualFold(actual.Entrypoint, helper) {
		return errors.New("unexpected packaged release identity")
	}
	if err := executable(filepath.Join(dir, actual.Entrypoint), actual.Target, actual.Publisher); err != nil {
		return err
	}
	if err := executable(filepath.Join(dir, helper), actual.Target, actual.Publisher); err != nil {
		return err
	}
	_, err = readRoot(filepath.Join(dir, "root.json"))
	return err
}
