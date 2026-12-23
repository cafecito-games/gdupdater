// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

func installed(t *testing.T) *session {
	t.Helper()
	game := t.TempDir()
	state := filepath.Join(game, "state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	r := model.Release{Schema: 1, GameID: "org.example.orchard", Channel: "stable", Target: model.Target, Build: 41, Version: "0.6.0", Feed: "https://example.org/", Entrypoint: "orchard", BootstrapProtocol: 1}
	s := &session{game: game, state: state, current: r}
	if err := model.Write(s.selector(), r.Selector()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLocalPolicy(t *testing.T) {
	s := installed(t)
	if err := s.readPolicy(); err != nil || s.leave != 30*time.Second || s.trial != 90*time.Second {
		t.Fatalf("default policy: %v", err)
	}
	file := filepath.Join(s.state, "policy.json")
	for _, policy := range []string{`{"trial_seconds":0}`, `{"leave_seconds":901}`, `{"feed":"https://other/"}`} {
		if err := os.WriteFile(file, []byte(policy), 0600); err != nil {
			t.Fatal(err)
		}
		if s.readPolicy() == nil {
			t.Fatalf("accepted %s", policy)
		}
	}
	if err := os.WriteFile(file, []byte(`{"trial_seconds":180}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.readPolicy(); err != nil || s.leave != 30*time.Second || s.trial != 180*time.Second {
		t.Fatal("incorrect override")
	}
}

func TestInterruptedTransaction(t *testing.T) {
	for _, test := range []struct {
		phase string
		build int
		want  string
	}{
		{"armed", 41, "disarmed"}, {"starting", 41, "failed"}, {"trial", 41, "failed"},
		{"trial", 42, "confirmed"}, {"confirmed", 42, "confirmed"}, {"failed", 41, "failed"},
		{"reported", 41, "reported"}, {"disarmed", 41, "disarmed"},
	} {
		t.Run(test.phase+"-"+test.want, func(t *testing.T) {
			s := installed(t)
			s.tx = transaction{Protocol: 1, ID: "attempt", Previous: s.current.Selector(), Next: 42, Digest: strings.Repeat("a", 64)}
			if err := s.save(test.phase); err != nil {
				t.Fatal(err)
			}
			s.current.Build = test.build
			if err := model.Write(s.selector(), s.current.Selector()); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := s.reconcile(); err != nil {
					t.Fatal(err)
				}
				if s.tx.Phase != test.want {
					t.Fatalf("recovered as %s", s.tx.Phase)
				}
			}
		})
	}
}

func TestNoFalseConfirmation(t *testing.T) {
	for _, problem := range []string{"stale", "pid", "expired", "wrong_build"} {
		t.Run(problem, func(t *testing.T) {
			s := installed(t)
			s.pid = 123
			s.tx = transaction{Protocol: 1, ID: "new", Previous: s.current.Selector(), Next: 42, Digest: strings.Repeat("b", 64), Deadline: time.Now().Add(time.Minute).UnixMilli(), PID: s.pid}
			s.current.Build = 42
			switch problem {
			case "expired":
				s.tx.Deadline = time.Now().Add(-time.Second).UnixMilli()
			case "pid":
				s.pid++
			case "wrong_build":
				s.current.Build++
			}
			if err := s.save("trial"); err != nil {
				t.Fatal(err)
			}
			if problem == "stale" {
				s.tx.ID = "old"
			}
			if s.confirm(t.Context()) == nil {
				t.Fatal("false confirmation")
			}
			if _, err := os.Lstat(s.receipt()); !os.IsNotExist(err) {
				t.Fatal("wrote invalid receipt")
			}
		})
	}
}

func TestWaitForRealExit(t *testing.T) {
	s := installed(t)
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Process.Kill()
	fd, err := unix.PidfdOpen(child.Process.Pid, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	s.parentFD = fd
	s.leave = 15 * time.Millisecond
	if s.waitForExit() {
		t.Fatal("living process treated as exited")
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	s.leave = time.Second
	if !s.waitForExit() {
		t.Fatal("missed actual exit")
	}
}

func TestProtocolBoundaries(t *testing.T) {
	for _, data := range []string{
		`{"v":1,"id":"1","op":"check","url":"https://unexpected.org/"}`,
		`{"v":1,"id":"1","op":"download","build":42}`,
		`{"v":2,"id":"2","op":"hello"}`, `{"v":1,"op":"hello"}`, `{}`, strings.Repeat("x", maxLine),
	} {
		ch := make(chan request, 1)
		scan(strings.NewReader(data+"\n"), ch)
		if _, ok := <-ch; ok {
			t.Errorf("accepted %.100s", data)
		}
	}
	if send(new(bytes.Buffer), "1", message{"notes": strings.Repeat("a", maxLine)}) == nil {
		t.Fatal("unbounded reply")
	}
	s := installed(t)
	q := request{V: 1, ID: "1", Op: "hello", GameID: s.current.GameID, Target: model.Target, Channel: "preview", Build: 41, Capabilities: []string{"trial-v1"}}
	if _, err := s.hello(q); model.Code(err) != "incompatible" {
		t.Fatal("accepted wrong channel")
	}
	q.Channel = "stable"
	if _, err := s.hello(q); err != nil {
		t.Fatal(err)
	}
}
