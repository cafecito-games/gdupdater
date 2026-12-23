// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"bytes"
	"debug/macho"
	"encoding/binary"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cafecito-games/gdupdater/internal/model"
	"howett.net/plist"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestMacApplicationIdentity(t *testing.T) {
	app := filepath.Join(t.TempDir(), "Orchard.app")
	check(t, os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0755))
	for _, format := range []int{plist.XMLFormat, plist.BinaryFormat} {
		info := map[string]string{"CFBundleIdentifier": "org.example.orchard", "CFBundleExecutable": "Orchard", "CFBundlePackageType": "APPL"}
		data, err := plist.Marshal(info, format)
		check(t, err)
		check(t, os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), data, 0644))
		name, err := macEntry(app, "org.example.orchard")
		check(t, err)
		if name != "Orchard" {
			t.Fatal("wrong executable")
		}
		if _, err := macEntry(app, "org.example.other"); err == nil {
			t.Fatal("accepted wrong bundle ID")
		}
	}
	var thin bytes.Buffer
	check(t, binary.Write(&thin, binary.LittleEndian, macho.FileHeader{Magic: macho.Magic64, Cpu: macho.CpuArm64, Type: macho.TypeExec}))
	var universal bytes.Buffer
	check(t, binary.Write(&universal, binary.BigEndian, []uint32{macho.MagicFat, 1, uint32(macho.CpuArm64), 0, 28, 32, 0}))
	universal.Write(thin.Bytes())
	if !macExecutable(bytes.NewReader(thin.Bytes())) || !macExecutable(bytes.NewReader(universal.Bytes())) {
		t.Fatal("rejected arm64 Mach-O")
	}
	if macExecutable(bytes.NewReader(universal.Bytes()[:30])) {
		t.Fatal("accepted truncated universal binary")
	}
}

func TestMacArchiveFrameworkLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX symlinks and mode bits")
	}
	src := t.TempDir()
	framework := "Orchard.app/Contents/Frameworks/Fruit.framework"
	path := filepath.Join(src, framework)
	check(t, os.MkdirAll(filepath.Join(path, "Versions/A"), 0755))
	check(t, os.WriteFile(filepath.Join(path, "Versions/A/Fruit"), []byte("framework bytes"), 0755))
	check(t, os.Symlink("A", filepath.Join(path, "Versions/Current")))
	check(t, os.Symlink("Versions/Current/Fruit", filepath.Join(path, "Fruit")))
	payload := filepath.Join(t.TempDir(), "payload.zip")
	_, _, err := archive(src, payload, model.Release{Target: model.MacOS}, false)
	check(t, err)
	in, err := os.Open(payload)
	check(t, err)
	defer in.Close()
	dest := t.TempDir()
	check(t, unpackZIP(t.Context(), in, dest, true))
	file := filepath.Join(dest, framework, "Fruit")
	target, err := os.Readlink(file)
	check(t, err)
	content, err := os.ReadFile(file)
	check(t, err)
	info, err := os.Stat(file)
	check(t, err)
	if target != "Versions/Current/Fruit" || string(content) != "framework bytes" || info.Mode()&0100 == 0 {
		t.Fatal("damaged framework")
	}
	if _, err := checkMac(dest); err == nil {
		t.Fatal("unsigned incomplete app passed inspection")
	}
}

func TestMacRejectsInvalidLinksAndAliases(t *testing.T) {
	const framework = "Game.app/Contents/Frameworks/Example.framework"
	for _, target := range []string{"../Escape", "/etc/passwd", "Other", "Missing", "Link", "."} {
		t.Run(target, func(t *testing.T) {
			idx := new(appIndex)
			for _, d := range []string{"Game.app", "Game.app/Contents", "Game.app/Contents/Frameworks", framework} {
				check(t, idx.add(d, fs.ModeDir, ""))
			}
			if err := idx.add(framework+"/Link", fs.ModeSymlink, target); err != nil {
				return
			}
			check(t, idx.add(framework+"/Other", fs.ModeSymlink, "Link"))
			if idx.finish(nil) == nil {
				t.Fatalf("accepted invalid link to %q", target)
			}
		})
	}
	idx := new(appIndex)
	check(t, idx.add("Game.app", fs.ModeDir, ""))
	check(t, idx.add("Game.app/Contents", fs.ModeDir, ""))
	check(t, idx.add("Game.app/Contents/café", 0644, ""))
	for _, name := range []string{"Second.app", "Game.app/Contents/Café", "Game.app/Contents/cafe\u0301", "Game.app/Contents/../outside"} {
		if idx.add(name, 0644, "") == nil {
			t.Fatalf("accepted alias or escape %q", name)
		}
	}
	if idx.add("Game.app/Contents/link", fs.ModeSymlink, "café") == nil {
		t.Fatal("accepted link outside frameworks")
	}
}
