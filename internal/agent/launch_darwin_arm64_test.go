// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/model"
)

const launchProbe = "GDUpdater Launch Probe"

// TestMain dispatches a local Go subprocess for the LaunchServices transport
// check. This fixture has no release metadata and never enters the updater.
func TestMain(m *testing.M) {
	self, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	if filepath.Base(self) != launchProbe {
		os.Exit(m.Run())
	}
	dir := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(self))))
	if err := model.Write(filepath.Join(dir, "probe.json"), launchInfo{os.Getenv(trialEnv), os.Getpid()}); err != nil {
		os.Exit(1)
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(dir, "finish")); err == nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
}

type launchInfo struct {
	ID  string
	PID int
}

func TestLaunchServicesTransport(t *testing.T) {
	if os.Getenv("GDUPDATER_TEST_LAUNCH_SERVICES") != "1" {
		t.Skip("requires an interactive macOS desktop")
	}
	s := macSession(t)
	s.current.Entrypoint = launchProbe
	contents := filepath.Join(s.game, "Contents")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contents, "MacOS", launchProbe), data, 0700); err != nil {
		t.Fatal(err)
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>org.example.gdupdater.probe-%s</string>
<key>CFBundleExecutable</key><string>%s</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>`, rand.Text(), launchProbe)
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0600); err != nil {
		t.Fatal(err)
	}
	opener, err := openApp(s.game, s.tx.ID)
	if err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- opener.Wait() }()
	dir := filepath.Dir(s.game)
	deadline := time.Now().Add(10 * time.Second)
	var info launchInfo
	for model.Read(filepath.Join(dir, "probe.json"), &info) != nil {
		select {
		case err := <-exited:
			t.Fatalf("open exited before delivering launch: %v", err)
		case <-time.After(25 * time.Millisecond):
			if time.Now().After(deadline) {
				t.Fatal("launch deadline")
			}
		}
	}
	if info.ID != s.tx.ID || info.PID == opener.Process.Pid || info.PID <= 1 {
		t.Error("launch marker or PID mismatch")
	}
	if err := appProcess(s.game, s.current, info.PID); err != nil {
		t.Error(err)
	}
	select {
	case err := <-exited:
		t.Fatalf("open failed to wait for launched process: %v", err)
	default:
	}
	if err := os.WriteFile(filepath.Join(dir, "finish"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exited:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("open failed to return after process exit")
	}
}
