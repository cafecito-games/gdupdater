// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package testkit builds fixtures shared by tests on every host platform.
package testkit

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// LinuxExecutable returns the smallest file the publisher accepts as a Linux
// x86-64 program. Packaging inspects the header and never runs the file, so
// tests on Windows and macOS need no real Linux binary.
func LinuxExecutable() []byte {
	header := elf.Header64{
		Type: uint16(elf.ET_DYN), Machine: uint16(elf.EM_X86_64), Version: uint32(elf.EV_CURRENT),
		Entry: 0x1000, Ehsize: uint16(binary.Size(elf.Header64{})),
	}
	copy(header.Ident[:], elf.ELFMAG)
	header.Ident[elf.EI_CLASS] = byte(elf.ELFCLASS64)
	header.Ident[elf.EI_DATA] = byte(elf.ELFDATA2LSB)
	header.Ident[elf.EI_VERSION] = byte(elf.EV_CURRENT)
	var data bytes.Buffer
	if err := binary.Write(&data, binary.LittleEndian, header); err != nil {
		panic(err)
	}
	return data.Bytes()
}

// WriteLinuxExecutable stores LinuxExecutable in a new temporary directory
// and returns its path.
func WriteLinuxExecutable(t testing.TB) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(path, LinuxExecutable(), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}
