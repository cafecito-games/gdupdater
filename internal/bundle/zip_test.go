// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"archive/zip"
	"bytes"
	"debug/pe"
	"encoding/binary"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsNames(t *testing.T) {
	for _, name := range []string{"CON", "CONIN$", "NUL.txt", "AUX .txt", "prn", "Com1.txt", "lpt³.ps", "x/CLOCK$./abc", "hello.", "hello ", "../../escape", "a//b", "C:/temp", `\\server\share`, "file:stream", "orchard/FILE~1.dll", "b*", "e\u0301.dll", strings.Repeat("x", 256)} {
		if windowsPath(name) {
			t.Errorf("accepted Windows path %q", name)
		}
	}
	for _, name := range []string{"Orchard β/Été.dll", "orchard.exe", ".godot/file.pck", "COM11"} {
		if !windowsPath(name) {
			t.Errorf("refused Windows path %q", name)
		}
	}
}

func TestWindowsPEHeader(t *testing.T) {
	var image bytes.Buffer
	dos := [64]byte{'M', 'Z'}
	dos[60] = 64
	image.Write(dos[:])
	image.WriteString("PE\x00\x00")
	optional := pe.OptionalHeader64{Magic: 0x20b, AddressOfEntryPoint: 1, SizeOfImage: 4096, Subsystem: pe.IMAGE_SUBSYSTEM_WINDOWS_GUI}
	header := pe.FileHeader{Machine: pe.IMAGE_FILE_MACHINE_AMD64, NumberOfSections: 1, Characteristics: pe.IMAGE_FILE_EXECUTABLE_IMAGE, SizeOfOptionalHeader: uint16(binary.Size(optional))}
	for _, part := range []any{header, optional} {
		if err := binary.Write(&image, binary.LittleEndian, part); err != nil {
			t.Fatal(err)
		}
	}
	if !guiPE(bytes.NewReader(image.Bytes())) {
		t.Fatal("rejected GUI PE header")
	}
	for offset, mask := range map[int]byte{0: 1, 60: 1, 64: 1, 68: 1, 86: 2, 87: 0x20, 88: 1, 88 + 68: 1} {
		data := bytes.Clone(image.Bytes())
		data[offset] ^= mask
		if guiPE(bytes.NewReader(data)) {
			t.Errorf("accepted malformed PE byte at %d", offset)
		}
	}
}

func testZIP(t *testing.T, entries ...zip.FileHeader) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "payload")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	z := zip.NewWriter(f)
	for _, h := range entries {
		entry, err := z.CreateHeader(&h)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(h.Name, "/") {
			if _, err := entry.Write([]byte("resource")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestWindowsArchiveSafety(t *testing.T) {
	file := zip.FileHeader{Name: "game.pck", Method: zip.Deflate}
	dir := zip.FileHeader{Name: "Assets/"}
	linked := zip.FileHeader{Name: "linked"}
	linked.SetMode(fs.ModeSymlink | 0777)
	base := t.TempDir()
	sentinel := filepath.Join(base, "outside")
	if err := os.WriteFile(sentinel, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	for label, entries := range map[string][]zip.FileHeader{
		"device":         {{Name: "NUL.txt"}},
		"traversal":      {{Name: "../outside"}},
		"duplicate":      {file, file},
		"case":           {file, {Name: "GAME.PCK"}},
		"aliased-parent": {dir, {Name: "assets/image.png"}},
		"symlink":        {linked},
		"reparse":        {{Name: "junction", ExternalAttrs: 0x400}},
		"unc":            {{Name: `\\server\test`}},
		"stream":         {{Name: "data:name"}},
	} {
		t.Run(label, func(t *testing.T) {
			out, err := os.MkdirTemp(base, "extract")
			if err != nil {
				t.Fatal(err)
			}
			if err := unpackZIP(t.Context(), testZIP(t, entries...), out, false); err == nil {
				t.Fatal("accepted invalid zip")
			}
		})
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "untouched" {
		t.Fatal("changed outside file")
	}
	if err := unpackZIP(t.Context(), testZIP(t, dir, file, zip.FileHeader{Name: "Assets/猫.txt"}), t.TempDir(), false); err != nil {
		t.Fatal(err)
	}
}
