// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build windows && amd64 && e2e

package windows_test

import (
	"context"
	"debug/pe"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/cafecito-games/gdupdater/internal/wintrial"
	"golang.org/x/sys/windows"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, cmd string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, cmd, args...).CombinedOutput()
	if err != nil || strings.Contains(string(out), "ERROR:") {
		t.Fatalf("%s failed: %v\n%s", cmd, err, out)
	}
	return strings.TrimSpace(string(out))
}

func assertGUI(t *testing.T, name string) {
	t.Helper()
	image, err := pe.Open(name)
	must(t, err)
	defer image.Close()
	if image.OptionalHeader.(*pe.OptionalHeader64).Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		t.Fatal("console subsystem:", name)
	}
}

func prepare(t *testing.T) string {
	root := t.TempDir()
	game := filepath.Join(root, "Installed Games", "Orchard 果樹園", "game")
	project := filepath.Join(root, "project")
	helper := filepath.Join(root, "helper.exe")
	must(t, os.CopyFS(project, os.DirFS("game")))
	// Re-export for Vulkan so the PCK includes the correct renderer settings.
	var vulkan []byte
	if driver := os.Getenv("GDUPDATER_SWIFTSHADER"); driver != "" {
		var err error
		vulkan, err = os.ReadFile(driver)
		must(t, err)
		name := filepath.Join(project, "project.godot")
		data, err := os.ReadFile(name)
		must(t, err)
		prefix, _, ok := strings.Cut(string(data), "[rendering]")
		if !ok {
			t.Fatal("missing rendering section")
		}
		must(t, os.WriteFile(name, []byte(prefix+`[rendering]

renderer/rendering_method="mobile"
rendering_device/driver.windows="vulkan"
rendering_device/fallback_to_d3d12=false
rendering_device/fallback_to_opengl3=false
`), 0600))
	}
	godot := os.Getenv("GODOT")
	version := run(t, godot, "--version")
	if !strings.HasPrefix(version, "4.7.2.stable.official.") {
		t.Fatal("expected stock Godot 4.7.2, got", version)
	}
	t.Log(version, run(t, "gdkit", "version"))
	for _, check := range []string{"license", "format", "lint", "uid", "scene", "arch"} {
		run(t, "gdkit", check, "check", project)
	}
	run(t, "go", "build", "-ldflags=-H=windowsgui", "-o", helper, "./helper")
	assertGUI(t, helper)
	helperBytes, err := os.ReadFile(helper)
	must(t, err)
	run(t, godot, "--headless", "--path", project, "--import")
	for _, build := range []string{"41", "42", "43"} {
		dir := filepath.Join(game, "versions", build)
		must(t, os.MkdirAll(dir, 0700))
		must(t, os.WriteFile(filepath.Join(project, "build.txt"), []byte(build), 0600))
		exe := filepath.Join(dir, "Orchard.exe")
		run(t, godot, "--headless", "--path", project, "--export-release", "Windows", exe)
		assertGUI(t, exe)
		_, err := os.Stat(filepath.Join(dir, "Orchard.pck"))
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, "helper.exe"), helperBytes, 0700))
		if vulkan != nil {
			must(t, os.WriteFile(filepath.Join(dir, "vulkan-1.dll"), vulkan, 0600))
		}
	}
	// A private copy of an actual system DLL remains open during both trials,
	// independent of which OpenGL implementation the host uses.
	system, err := windows.GetSystemDirectory()
	must(t, err)
	data, err := os.ReadFile(filepath.Join(system, "version.dll"))
	must(t, err)
	must(t, os.WriteFile(filepath.Join(game, "versions", "41", "previous.dll"), data, 0600))
	return game
}

func hold(t *testing.T, path string) windows.Handle {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	must(t, err)
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	must(t, err)
	return h
}

// The driver owns exactly the processes descended from this test's first
// GUI. Never look up or terminate a process by name or a stale PID.
func fixtureJob(t *testing.T) windows.Handle {
	t.Helper()
	job, err := windows.CreateJobObject(nil, nil)
	must(t, err)
	t.Cleanup(func() { windows.CloseHandle(job) })
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	must(t, err)
	return job
}

func diagnostics(t *testing.T, game string) {
	t.Helper()
	entries, _ := os.ReadDir(game)
	for _, entry := range entries {
		t.Log("fixture entry:", entry.Name())
	}
	for _, version := range []string{"41", "42", "43"} {
		data, err := os.ReadFile(filepath.Join(game, "versions", version, "trial.log"))
		if err == nil {
			t.Logf("Godot %s log tail:\n%s", version, data[max(0, len(data)-4096):])
		}
	}
}

func TestGUITrial(t *testing.T) {
	game := prepare(t)
	path := func(name string) string { return filepath.Join(game, name) }
	read := func(name string) string { data, _ := os.ReadFile(path(name)); return string(data) }
	mark := func(name string) { must(t, os.WriteFile(path(name), []byte("yes"), 0600)) }
	wait := func(name string) string {
		t.Helper()
		for deadline := time.Now().Add(65 * time.Second); time.Now().Before(deadline); {
			if strings.HasPrefix(name, "frame-41-") {
				log := read("versions/41/trial.log")
				if strings.Contains(log, "ERROR: Failed to create") || strings.Contains(log, "ERROR: Could not initialize") {
					t.Fatal("initial renderer failed before handoff")
				}
			}
			if msg := read("error"); msg != "" {
				t.Fatal(msg)
			}
			if data := read(name); data != "" {
				return data
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("timeout:", name)
		return ""
	}
	frames := func(build string) int {
		files, err := filepath.Glob(path("frame-" + build + "-*"))
		must(t, err)
		return len(files)
	}
	selector := func(build int) string { return fmt.Sprintf(`{"schema":1,"build":%d}`, build) }
	guard, err := wintrial.Acquire(game)
	must(t, err)
	must(t, guard.Commit([]byte(selector(41))))
	// Sharing violations must be bounded and preserve the original selector.
	locked := hold(t, path("current.json"))
	err = guard.Commit([]byte(selector(42)))
	must(t, windows.CloseHandle(locked))
	if err == nil || read("current.json") != selector(41) {
		t.Fatal("locked selector changed")
	}
	must(t, guard.Close())
	dll := path("versions/41/previous.dll")
	held := hold(t, dll)
	defer windows.CloseHandle(held)
	if err := os.Remove(dll); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatal("DLL lock ineffective:", err)
	}
	job := fixtureJob(t)
	first, err := wintrial.Start(path("versions/41/Orchard.exe"))
	must(t, err)
	defer first.Close()
	must(t, first.AssignToJob(job))
	defer func() {
		if t.Failed() {
			_ = windows.TerminateJobObject(job, 1)
			_, _, _ = first.Wait(5 * time.Second)
			diagnostics(t, game)
		}
	}()
	pid := int(first.PID)
	t.Logf("launched Windows GUI build=41 pid=%d", pid)
	for _, build := range []int{41, 42} {
		if wait(fmt.Sprintf("frame-%d-%d", build, pid)) != "Windows" {
			t.Fatal("no rendered Windows frame")
		}
		t.Logf("build=%d GUI renderer=%s", build, wait(fmt.Sprintf("renderer-%d-%d", build, pid)))
		mark(fmt.Sprintf("start-%d", pid))
		if wait(fmt.Sprintf("armed-%d", build)) != strconv.Itoa(pid) {
			t.Fatal("supervisor attached to wrong parent")
		}
		if other, err := wintrial.Acquire(game); err == nil {
			other.Close()
			t.Fatal("second supervisor entered")
		}
		if read("current.json") != selector(build) || frames(strconv.Itoa(build+1)) != 0 {
			t.Fatal("premature activation")
		}
		t.Logf("Windows GUI build=%d pid=%d armed, selector unchanged, second supervisor blocked", build, pid)
		mark(fmt.Sprintf("quit-%d", pid))
		if build == 41 {
			exited, code, err := first.Wait(30 * time.Second)
			must(t, err)
			if !exited || code != 0 {
				t.Fatal("old game failed to exit cleanly")
			}
			pid, err = strconv.Atoi(wait("confirmed"))
			must(t, err)
			if read("current.json") != selector(42) {
				t.Fatal("missing confirmed selector")
			}
			t.Logf("confirmed 42 pid=%d after 41 exited with code 0, DLL held", pid)
		}
	}
	var failed, code, restored int
	_, err = fmt.Sscan(wait("restored"), &failed, &code, &restored)
	must(t, err)
	if code != 43 || wait(fmt.Sprintf("frame-43-%d", failed)) != "Windows" || wait(fmt.Sprintf("frame-42-%d", restored)) != "Windows" {
		t.Fatal("failed trial or restoration missing")
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(restored))
	must(t, err)
	defer windows.CloseHandle(h)
	mark(fmt.Sprintf("quit-%d", restored))
	state, err := windows.WaitForSingleObject(h, 30000)
	must(t, err)
	if state != windows.WAIT_OBJECT_0 || frames("41") != 1 || frames("42") != 2 || frames("43") != 1 || read("current.json") != selector(42) {
		t.Fatal("wrong launch sequence or selector")
	}
	if _, err := os.Stat(dll); err != nil {
		t.Fatal("lost old DLL:", err)
	}
	t.Logf("41 -> 42 -> 43 (pid=%d exit=%d before ack) -> 42 (pid=%d), one recovery, Unicode path with spaces, held DLL preserved", failed, code, restored)
}
