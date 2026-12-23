// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build macsigned

package macos_test

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

type orchardEvent struct {
	Build, PID, Candidate           int
	Event, Code, Sentinel, Resource string
	Native                          int    `json:"native_build"`
	Helper                          string `json:"helper_version"`
	Failed                          int    `json:"failed_build"`
	Restored                        int    `json:"restored_build"`
	Exit                            int    `json:"exit_code"`
}

type orchard struct {
	*testing.T
	data     string
	offset   int
	offline  atomic.Bool
	requests atomic.Int64
}

func (f *orchard) serve(repo string) {
	f.Helper()
	cert := loopbackCertificate(f.T, filepath.Join(f.data, "origin.pem"))
	files := http.FileServer(http.Dir(repo))
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.requests.Add(1)
			if f.offline.Load() {
				http.Error(w, "offline", http.StatusServiceUnavailable)
				return
			}
			files.ServeHTTP(w, r)
		}),
	}
	listener, err := tls.Listen("tcp4", listenAddress, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	require(f.T, err)
	f.Cleanup(func() { server.Close() })
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			f.Errorf("fixture server: %v", err)
		}
	}()
}

func (f *orchard) send(name string) {
	f.Helper()
	tmp := filepath.Join(f.data, "next")
	require(f.T, os.WriteFile(tmp, []byte(name), 0600))
	require(f.T, unix.RenamexNp(tmp, filepath.Join(f.data, "command"), unix.RENAME_EXCL))
}

func (f *orchard) expect(build int, event string) orchardEvent {
	f.Helper()
	for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		buf, err := os.ReadFile(filepath.Join(f.data, "events.jsonl"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		require(f.T, err)
		if len(buf) < f.offset {
			f.Fatal("event log truncated")
		}
		line, _, ok := bytes.Cut(buf[f.offset:], []byte("\n"))
		if !ok {
			continue
		}
		f.offset += len(line) + 1
		var e orchardEvent
		require(f.T, json.Unmarshal(line, &e))
		if e.Build != build || e.Native != build || e.Resource != fruit[build] || e.Sentinel != "saved-41" || e.PID <= 1 {
			f.Fatalf("mixed build, invalid PID or lost save while expecting %d %s: %+v", build, event, e)
		}
		if e.Event == "state" || event == "ready" && e.Event == "progress" {
			continue
		}
		if e.Event != event {
			f.Fatalf("expected %d %s, got %s (%s)", build, event, e.Event, e.Code)
		}
		f.Logf("Orchard %d pid %d %s, native %d, resource %s", e.Build, e.PID, event, e.Native, e.Resource)
		return e
	}
	f.Fatalf("timed out waiting for %d %s", build, event)
	return orchardEvent{}
}

func (f *orchard) startup(build int, recovered bool) {
	f.Helper()
	f.expect(build, "startup")
	f.expect(build, "usable")
	if f.expect(build, "hello").Helper != model.Version {
		f.Fatal("unexpected helper version")
	}
	if recovered {
		if e := f.expect(build, "recovered"); e.Failed != 43 || e.Restored != 42 {
			f.Fatal("bad recovery notification")
		}
	}
	f.expect(build, "confirmed")
}

// TestSignedMacOrchard requires the real publisher-sealed fixtures, a fresh
// downloaded initial application, an interactive desktop and platform trust.
func TestSignedMacOrchard(t *testing.T) {
	dir, id := workspace(t)
	runDir, err := os.MkdirTemp(dir, "Trial 果樹園 ")
	require(t, err)
	runDir, err = filepath.EvalSymlinks(runDir)
	require(t, err)
	cli := filepath.Join(runDir, "gdupdater")
	run(t, "go", "build", "-trimpath", "-tags=gdupdater_testca", "-o", cli, "../../cmd/gdupdater")
	repo, keys := filepath.Join(runDir, "repo"), filepath.Join(dir, "keys")
	require(t, os.CopyFS(repo, os.DirFS(filepath.Join(dir, "seed"))))
	app := filepath.Join(runDir, "Orchard.app")
	home, err := os.UserHomeDir()
	require(t, err)
	support := filepath.Join(home, "Library", "Application Support")
	user := filepath.Join(support, orchardID)
	// Headless editor import may already have created objectdb_snapshots.
	if err := os.Mkdir(user, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(user)
	require(t, err)
	if resolved != user {
		t.Fatal("refusing linked user data directory")
	}
	f := &orchard{T: t, data: filepath.Join(user, "run")}
	state := filepath.Join(support, "GDUpdater", orchardID, "stable", fmt.Sprintf("%x", sha256.Sum256([]byte(app))))
	if _, err := os.Lstat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refusing to reuse existing updater state")
	}
	// Refuse a previous run or pre-existing game data. Preserve all evidence
	// on failure, including the application and its possible live supervisor.
	require(t, os.Mkdir(f.data, 0700))
	save := filepath.Join(user, "save.txt")
	file, err := os.OpenFile(save, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	require(t, err)
	_, err = file.WriteString("saved-41")
	require(t, err)
	require(t, file.Close())
	f.serve(repo)
	root := filepath.Join(keys, "root.json")
	rootBytes, err := os.ReadFile(root)
	require(t, err)
	check := func(path string, build int) {
		t.Helper()
		verify(t, path, strconv.Itoa(build), id)
		resources := filepath.Join(path, "Contents/Resources/gdupdater")
		var r model.Release
		require(t, model.Read(filepath.Join(resources, "release.json"), &r))
		require(t, r.Validate())
		if r.GameID != orchardID || r.Publisher != id.TeamID || r.Target != model.MacOS || r.Channel != "stable" || r.Feed != feedURL || r.Build != build {
			t.Fatal("fixture release belongs to a different install")
		}
		b, err := os.ReadFile(filepath.Join(resources, "root.json"))
		require(t, err)
		if !bytes.Equal(b, rootBytes) {
			t.Fatal("different TUF root")
		}
	}
	for _, build := range []int{41, 42, 43} {
		n := strconv.Itoa(build)
		source := filepath.Join(dir, n, "Orchard.app")
		check(source, build)
		run(t, "/usr/bin/xcrun", "stapler", "validate", source)
		input := filepath.Join(runDir, "input-"+n)
		require(t, os.Mkdir(input, 0700))
		run(t, "/usr/bin/ditto", source, filepath.Join(input, "Orchard.app"))
		run(t, cli, "package", "--input", input, "--output", filepath.Join(runDir, "packages-"+n))
	}
	publish := func(build int) {
		t.Helper()
		run(t, cli, "publish", "--repository", repo, "--keys", keys, "--input", filepath.Join(runDir, "packages-"+strconv.Itoa(build)))
		run(t, cli, "verify", "--repository", feedURL, "--root", root)
	}
	publish(41)
	downloaded := filepath.Join(dir, "downloaded/Orchard.app")
	run(t, "/usr/bin/xattr", "-p", "com.apple.quarantine", downloaded)
	run(t, "/usr/bin/ditto", "--qtn", downloaded, app)
	run(t, "/usr/bin/xattr", "-p", "com.apple.quarantine", app)
	run(t, "/usr/bin/xcrun", "stapler", "validate", app)
	check(app, 41)
	// Compare the exact signed app with its independently downloaded copy.
	for _, path := range []string{"Contents/_CodeSignature/CodeResources", "Contents/MacOS/Orchard"} {
		expected, err := os.ReadFile(filepath.Join(dir, "41/Orchard.app", path))
		require(t, err)
		actual, err := os.ReadFile(filepath.Join(app, path))
		require(t, err)
		if !bytes.Equal(actual, expected) {
			t.Fatal("download differs from the published 41")
		}
	}
	count := f.requests.Load()
	first := exec.Command("/usr/bin/open", "-n", "-W", app)
	require(t, first.Start())
	done := make(chan error, 1)
	go func() { done <- first.Wait() }()
	t.Cleanup(func() {
		if t.Failed() {
			// Request a normal quit only in this fixture. Do not kill by PID.
			_ = os.WriteFile(filepath.Join(f.data, "command"), []byte("quit"), 0600)
			t.Log("close any remaining trial window and inspect the preserved run directory before retrying")
		}
	})
	f.startup(41, false)
	if f.requests.Load() != count {
		t.Fatal("network dependency during startup")
	}
	var previous string
	for _, next := range []int{42, 43} {
		old := next - 1
		publish(next)
		f.send("check")
		if f.expect(old, "available").Candidate != next {
			t.Fatal("wrong candidate")
		}
		f.send("download")
		f.expect(old, "progress")
		if f.expect(old, "ready").Candidate != next {
			t.Fatal("wrong stage")
		}
		check(app, old)
		f.send("hold_handoff")
		f.expect(old, "handoff_ready")
		count = f.requests.Load()
		f.offline.Store(true)
		f.send("quit")
		f.expect(old, "quit")
		if next == 42 {
			select {
			case err := <-done:
				require(t, err)
			case <-time.After(time.Minute):
				t.Fatal("LaunchServices did not observe 41 exit")
			}
			f.startup(42, false)
		} else {
			f.expect(43, "startup")
			if f.expect(43, "quit").Exit != 23 {
				t.Fatal("wrong trial failure")
			}
			f.startup(42, true)
		}
		if f.requests.Load() != count {
			t.Fatal("network dependency during activation or recovery")
		}
		check(app, 42)
		var tx struct {
			ID, Phase, Reason string
			Previous          model.Selector
			Next              int
		}
		data, err := os.ReadFile(filepath.Join(state, "transaction.json"))
		require(t, err)
		require(t, json.Unmarshal(data, &tx))
		if !filepath.IsLocal(tx.ID) || filepath.Base(tx.ID) != tx.ID || tx.ID == "." || tx.Next != next || tx.Previous.Build != old {
			t.Fatal("invalid attempt journal")
		}
		retained := filepath.Join(state, "attempts", tx.ID, "previous", "Orchard.app")
		if next == 42 {
			if tx.Phase != "confirmed" {
				t.Fatal("42 unconfirmed")
			}
			previous = retained
			check(previous, 41)
		} else {
			if tx.Phase != "reported" || tx.Reason != "exit_before_confirmation" {
				t.Fatalf("unexpected recovery: %s %s", tx.Phase, tx.Reason)
			}
			check(retained, 43)
			check(previous, 41)
		}
		f.offline.Store(false)
	}
	f.send("check")
	if f.expect(42, "up_to_date").Candidate != 43 {
		t.Fatal("failed release was not suppressed")
	}
	f.send("quit")
	f.expect(42, "quit")
	lock, err := os.Open(state)
	require(t, err)
	defer lock.Close()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("helper still owns the installation")
		}
	}
	// The game can finish shutting down a few frames after closing its pipes.
	exe := filepath.Join(app, "Contents/MacOS/Orchard")
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		out, err := exec.Command("/usr/sbin/lsof", "-nP", "-a", "-d", "txt", "-Fp", exe).CombinedOutput()
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 && len(out) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("game still active")
		}
	}
	require(t, os.RemoveAll(state))
	require(t, os.RemoveAll(runDir))
	require(t, os.RemoveAll(f.data))
	require(t, os.Remove(save))
	t.Log("observed 41 → 42 → failed 43 → restored 42 with the native extension, save and trusted bundles intact")
}
