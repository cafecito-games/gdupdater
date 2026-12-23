// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build (linux || windows) && amd64 && e2e

package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/model"
)

const isWindows = runtime.GOOS == "windows"

type fixture struct {
	*testing.T
	*origin
	dir, data, project, launcher, game, cli, godot string
	playerEnv                                      []string
	offset                                         int
	sequence, states                               []string
	evidence                                       strings.Builder
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) assert(ok bool, format string, args ...any) {
	f.Helper()
	if !ok {
		f.Fatalf(format, args...)
	}
}

func (f *fixture) record(format string, args ...any) {
	f.Helper()
	line := fmt.Sprintf(format, args...)
	f.Log(line)
	f.evidence.WriteString(line + "\n")
}

func (f *fixture) run(name string, args ...string) string {
	f.Helper()
	ctx, cancel := context.WithTimeout(f.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = f.dir
	cmd.Env = append(os.Environ(), "SSL_CERT_FILE="+f.ca, "XDG_CONFIG_HOME="+f.path("editor/config"), "XDG_CACHE_HOME="+f.path("editor/cache"))
	out, err := cmd.CombinedOutput()
	if err != nil || bytes.Contains(out, []byte("SCRIPT ERROR")) || bytes.Contains(out, []byte("ERROR:")) {
		f.record("%s %s failed (%v)", filepath.Base(name), args[0], err)
		f.Fatalf("command diagnostic: %s", out)
	}
	return strings.TrimSpace(string(out))
}

func (f *fixture) path(name string) string { return filepath.Join(f.dir, name) }

func (f *fixture) write(path, content string) {
	f.Helper()
	must(f.T, os.MkdirAll(filepath.Dir(path), 0700))
	must(f.T, os.WriteFile(path, []byte(content), 0600))
}

func (f *fixture) copy(src, dst string) {
	f.Helper()
	data, err := os.ReadFile(src)
	must(f.T, err)
	f.write(dst, string(data))
}

func setup(t *testing.T) *fixture {
	dir := filepath.Join(t.TempDir(), "Orchard test with spaces")
	must(t, os.Mkdir(dir, 0700))
	f := &fixture{T: t, origin: localHTTPS(t, dir), dir: dir}
	f.cli, _ = filepath.Abs(cliPath)
	f.godot = os.Getenv("GODOT")
	if f.godot == "" {
		f.godot = "godot"
	}
	godot, err := exec.LookPath(f.godot)
	must(t, err)
	f.godot, err = filepath.Abs(godot)
	must(t, err)
	version := f.run(f.godot, "--version")
	f.assert(strings.HasPrefix(version, "4.7.2.stable.official."), "use stock Godot 4.7.2 with matching templates, got %s", version)
	f.record("Godot %s, GUI on %s, ephemeral HTTPS CA", version, runtime.GOOS)
	f.project = f.path("project")
	f.data = f.path("player/data")
	f.game = f.path("Installed Games 果樹園/Orchard/game")
	f.launcher = filepath.Join(filepath.Dir(f.game), launcherName)
	f.playerEnv = append(os.Environ(), "HOME="+f.path("player"), "APPDATA="+f.data, "LOCALAPPDATA="+f.path("player/local"), "XDG_DATA_HOME="+f.data, "XDG_CONFIG_HOME="+f.path("player/config"),
		"XDG_CACHE_HOME="+f.path("player/cache"), "SSL_CERT_FILE="+f.ca)
	f.write(filepath.Join(f.data, "godot/app_userdata/Orchard/save.txt"), "saved-41")
	t.Cleanup(func() {
		if t.Failed() {
			// Retain only controlled diagnostic fields, never the fixture or player log.
			name := "../out/e2e-" + runtime.GOOS + "-failure.log"
			if err := os.WriteFile(name, []byte(f.evidence.String()), 0600); err != nil {
				t.Log(err)
			} else {
				t.Log("sanitized diagnostics:", name)
			}
			raw, _ := os.ReadFile(f.path("game.log"))
			t.Logf("GUI diagnostics: %s", raw[max(0, len(raw)-3000):])
		}
	})
	files, err := os.ReadDir("../examples/game")
	must(t, err)
	for _, file := range files {
		if file.Type().IsRegular() {
			f.copy(filepath.Join("../examples/game", file.Name()), filepath.Join(f.project, file.Name()))
		}
	}
	must(t, os.CopyFS(filepath.Join(f.project, "addons/gdupdater"), os.DirFS("../addons/gdupdater")))
	f.copy("orchard_driver.gd", filepath.Join(f.project, "orchard_driver.gd"))
	project := filepath.Join(f.project, "project.godot")
	cfg, err := os.ReadFile(project)
	must(t, err)
	f.write(project, string(cfg)+"\n[audio]\n\ndriver/driver=\"Dummy\"\n")
	f.run(f.godot, "--headless", "--dump-gdextension-interface")
	f.copy("extension/orchard.gdextension", filepath.Join(f.project, "orchard.gdextension"))
	f.native(41)
	f.run(f.godot, "--headless", "--path", f.project, "--import")
	f.copy("../examples/game/icon.png", f.path("examples/game/icon.png"))
	sample, err := os.ReadFile("../orchard.toml")
	must(t, err)
	f.write(f.path("orchard.toml"), strings.Replace(string(sample), "https://downloads.example.org/orchard/stable/", f.URL+"/", 1))
	for _, repo := range []string{"repo", "foreign"} {
		f.run(f.cli, "init", "--repository", repo, "--keys", repo+"-keys")
	}
	return f
}

func (f *fixture) native(build int) {
	source, err := filepath.Abs("extension/orchard.c")
	must(f.T, err)
	args := []string{"-std=c11", "-shared", "-O2", "-I.", "-DORCHARD_BUILD=" + strconv.Itoa(build), "-o", filepath.Join(f.project, nativeName), source}
	if !isWindows {
		args = append(args, "-fPIC")
	}
	f.run("gcc", args...)
}

func (f *fixture) export(build int, fruit string) {
	f.native(build)
	n := strconv.Itoa(build)
	f.write(filepath.Join(f.project, "fruit.txt"), fruit+"\n")
	// Alternate formats to prove each release is self-contained. Only the
	// isolated test copy changes. No publisher tooling touches the PCK.
	preset, err := os.ReadFile("../examples/game/export_presets.cfg")
	must(f.T, err)
	embedded := !isWindows && build != 42
	f.write(filepath.Join(f.project, "export_presets.cfg"), strings.Replace(string(preset),
		"binary_format/embed_pck=true", "binary_format/embed_pck="+strconv.FormatBool(embedded), 1))
	dir := f.path("export" + n)
	must(f.T, os.Mkdir(dir, 0700))
	f.run(f.godot, "--headless", "--path", f.project, "--export-release", presetName, filepath.Join(dir, gameName))
	// The publisher stops shipping this native sidecar after the first
	// version. The old directory remains intact for a possible restore.
	if build == 41 {
		f.copy(filepath.Join(dir, nativeName), filepath.Join(dir, "retired-"+nativeName))
	}
	_, err = os.Stat(filepath.Join(dir, "orchard.pck"))
	f.assert((embedded && os.IsNotExist(err)) || (!embedded && err == nil), "wrong PCK layout for %d", build)
	args := []string{"prepare", "--config", "orchard.toml", "--target", model.Target, "--channel", "stable",
		"--build", n, "--version", "0.6.0", "--root", "repo-keys/root.json", "--input", dir, "--output", "prepared" + n}
	tool := f.cli
	if build == 42 {
		// Rebuild the compatible helper in an isolated tool directory with
		// a distinct build ID. No in-place write to the installed helper.
		tools := f.path("tools-42")
		must(f.T, os.CopyFS(tools, os.DirFS(filepath.Dir(f.cli))))
		tool = filepath.Join(tools, filepath.Base(f.cli))
		root, err := filepath.Abs("..")
		must(f.T, err)
		flags := "-s -w -buildid=orchard-42"
		if isWindows {
			flags += " -H=windowsgui"
		}
		f.run("go", "-C", root, "build", "-tags=gdupdater_testca", "-trimpath", "-ldflags="+flags, "-o", tools+string(filepath.Separator), "./cmd/gdupdater-agent")
	}
	f.run(tool, append(args, "--dry-run")...)
	_, err = os.Stat(f.path("prepared" + n))
	f.assert(os.IsNotExist(err), "prepare preview wrote output")
	f.run(tool, args...)
	f.run(f.cli, "package", "--input", "prepared"+n, "--output", "packages"+n)
	f.record("exported and packaged build %d • 0.6.0 • %s • embedded PCK=%t", build, fruit, embedded)
}

func (f *fixture) publish(repo string, build int) {
	args := []string{"publish", "--repository", repo, "--keys", repo + "-keys", "--input", "packages" + strconv.Itoa(build), "--minimum-build", "40"}
	before, err := os.ReadFile(f.path(repo + "/metadata/timestamp.json"))
	must(f.T, err)
	f.run(f.cli, append(args, "--dry-run")...)
	after, err := os.ReadFile(f.path(repo + "/metadata/timestamp.json"))
	must(f.T, err)
	f.assert(bytes.Equal(before, after), "publication preview advanced timestamp")
	f.run(f.cli, args...)
	f.run(f.cli, "verify", "--repository", repo, "--root", repo+"-keys/root.json")
	f.record("signed and independently verified %s build %d", repo, build)
}

func (f *fixture) install() [32]byte {
	f.run("tar", "-xf", "packages41/initial."+archiveSuffix)
	must(f.T, os.Mkdir(filepath.Dir(filepath.Dir(f.game)), 0700))
	must(f.T, os.Rename(f.path("Orchard"), filepath.Dir(f.launcher)))
	return f.entryDigest()
}

func (f *fixture) entryDigest() [32]byte {
	buf, err := os.ReadFile(f.launcher)
	must(f.T, err)
	return sha256.Sum256(buf)
}

func (f *fixture) selected(build int) {
	f.Helper()
	var selector model.Selector
	must(f.T, model.Read(filepath.Join(f.game, "current.json"), &selector))
	f.assert(selector.Build == build, "expected selector %d, got %d", build, selector.Build)
}

func (f *fixture) launch() *exec.Cmd {
	log, err := os.OpenFile(f.path("game.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	must(f.T, err)
	defer log.Close()
	cmd := exec.Command(f.launcher)
	cmd.Dir = f.dir
	cmd.Env = f.playerEnv
	cmd.Stdout = log
	cmd.Stderr = log
	must(f.T, cmd.Start())
	f.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return cmd
}

func (f *fixture) command(name string) {
	f.Helper()
	tmp := filepath.Join(f.data, "next")
	f.write(tmp, name)
	must(f.T, os.Rename(tmp, filepath.Join(f.data, "command")))
}

type observation struct {
	Event, Code, State, Resource, Sentinel string
	Build, PID, Candidate, Received, Total int
	Required                               bool
	Version                                string `json:"helper_version"`
	Failed                                 int    `json:"failed_build"`
	Restored                               int    `json:"restored_build"`
	NativeBuild                            int    `json:"native_build"`
	Exit                                   int    `json:"exit_code"`
}

func (f *fixture) next() observation {
	f.Helper()
	for deadline := time.Now().Add(35 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		buf, err := os.ReadFile(filepath.Join(f.data, "events.jsonl"))
		if os.IsNotExist(err) {
			continue
		}
		must(f.T, err)
		line, _, ok := bytes.Cut(buf[f.offset:], []byte("\n"))
		if !ok {
			continue
		}
		f.offset += len(line) + 1
		var e observation
		must(f.T, json.Unmarshal(line, &e))
		f.assert(e.NativeBuild == e.Build, "GDExtension build %d in game %d", e.NativeBuild, e.Build)
		f.assert(e.Sentinel == "saved-41", "lost save sentinel in build %d", e.Build)
		expected := map[int]string{41: "apple", 42: "pear", 43: "crash"}
		f.assert(e.Resource == expected[e.Build], "resource mismatch in %d", e.Build)
		if e.Event == "startup" {
			f.sequence = append(f.sequence, strconv.Itoa(e.Build))
			// Hold a kernel process handle for cleanup, never a recycled numeric PID.
			proc, err := os.FindProcess(e.PID)
			if err == nil {
				if f.owns(e.PID) {
					f.Cleanup(func() { _ = proc.Kill(); _ = proc.Release() })
				} else {
					_ = proc.Release()
				}
			}
		}
		detail := e.Code + e.State + e.Version
		if e.Event == "progress" {
			detail = fmt.Sprintf("%d/%d", e.Received, e.Total)
		}
		if e.Event == "quit" {
			detail = fmt.Sprintf("exit %d", e.Exit)
		}
		if e.Event == "startup" {
			detail = fmt.Sprintf("%s native=%d", e.Resource, e.NativeBuild)
		}
		f.record("%d pid=%d %s %s", e.Build, e.PID, e.Event, detail)
		return e
	}
	f.Fatal("timed out waiting for scene event")
	return observation{}
}

func (f *fixture) expect(build int, event string) observation {
	f.Helper()
	for {
		e := f.next()
		f.assert(e.Build == build, "expected build %d for %s, got %d", build, event, e.Build)
		if e.Event == "state" {
			f.states = append(f.states, e.State)
			continue
		}
		if e.Event == "progress" && event == "ready" {
			continue
		}
		f.assert(e.Event == event, "expected %s, got %s (%s)", event, e.Event, e.Code)
		return e
	}
}

func (f *fixture) startup(build int, recovered bool) int {
	f.Helper()
	pid := f.expect(build, "startup").PID
	f.expect(build, "usable")
	f.assert(f.expect(build, "hello").Version == model.Version, "helper mismatch")
	if recovered {
		e := f.expect(build, "recovered")
		f.assert(e.Failed == 43 && e.Restored == 42, "wrong recovery identity")
	}
	f.expect(build, "confirmed")
	f.selected(build)
	return pid
}

func (f *fixture) alive(pid int) {
	f.Helper()
	f.assert(f.owns(pid), "unexpected or exited game process %d", pid)
}
