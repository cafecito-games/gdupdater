// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"unicode/utf8"

	"github.com/cafecito-games/gdupdater/internal/model"
)

type request struct {
	V            int      `json:"v"`
	ID           string   `json:"id"`
	Op           string   `json:"op"`
	GameID       string   `json:"game_id,omitempty"`
	Channel      string   `json:"channel,omitempty"`
	Build        int      `json:"build,omitempty"`
	Target       string   `json:"target,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

type message map[string]any

var invalidState = model.Error("busy", errors.New("operation not available in this state"))

func event(name string) message { return message{"event": name} }

func failure(err error) message {
	code := model.Code(err)
	text := map[string]string{
		"busy":            "Another update or game instance is active.",
		"incompatible":    "The installed components are incompatible. Reinstall the game.",
		"expired":         "Update metadata has expired. Check your clock or try later.",
		"untrusted":       "The release could not be authenticated.",
		"invalid_package": "The game package is invalid.",
		"offline":         "The update service is unavailable.",
		"no_space":        "Free disk space before updating.",
		"not_writable":    "Move the game to a writable directory.",
		"launch_failed":   "The new game failed to start. Use the previous installation.",
		"handoff_timeout": "The game stayed open. Restart was cancelled.",
	}[code]
	if code == "not_writable" && model.Target == model.MacOS {
		text = "Quit the game, drag the app in Finder to a writable folder such as ~/Applications, then reopen it."
	}
	if text == "" {
		text = "The update helper could not complete this operation."
	}
	return message{"event": "failed", "code": code, "message": text, "retryable": code != "incompatible" && code != "untrusted"}
}

func (s *session) hello(q request) (message, error) {
	r := s.current
	if q.Op != "hello" || q.GameID != r.GameID || q.Channel != r.Channel || q.Target != r.Target || q.Build != r.Build || !slices.Contains(q.Capabilities, "trial-v1") {
		return nil, model.Error("incompatible", errors.New("identity mismatch"))
	}
	if err := s.reconcile(); err != nil {
		return nil, err
	}
	reply := message{"event": "hello", "game_id": r.GameID, "target": r.Target, "build": r.Build, "channel": r.Channel, "capabilities": []string{"trial-v1"}, "helper_version": model.Version}
	if s.tx.Phase == "failed" {
		reply["failed_build"] = s.tx.Next
		reply["restored_build"] = r.Build
	}
	return reply, nil
}

func (s *session) handle(ctx context.Context, op string, send func(message)) (message, error) {
	if s.tx.Phase == "trial" && op != "confirm_startup" {
		return nil, invalidState
	}
	switch op {
	case "confirm_startup":
		return event("confirmed"), s.confirm(ctx)
	case "check":
		return s.check(ctx)
	case "download":
		return s.download(ctx, send)
	case "install_and_restart":
		return s.arm(ctx)
	default:
		return nil, model.Error("incompatible", errors.New("unknown operation"))
	}
}

const maxLine = 65536

func scan(reader io.Reader, ch chan<- request) {
	defer close(ch)
	sc := bufio.NewScanner(reader)
	sc.Buffer(make([]byte, 4096), maxLine)
	for sc.Scan() {
		data := sc.Bytes()
		var q request
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if !utf8.Valid(data) || !json.Valid(data) || dec.Decode(&q) != nil || q.V != 1 || q.ID == "" || len(q.ID) > 128 {
			return
		}
		if q.Op != "hello" && (q.GameID != "" || q.Channel != "" || q.Target != "" || q.Build != 0 || q.Capabilities != nil) {
			return
		}
		ch <- q
	}
}

func send(out io.Writer, id string, m message) error {
	m["v"] = 1
	m["id"] = id
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(data) >= maxLine {
		return errors.New("oversize reply")
	}
	_, err = out.Write(append(data, '\n'))
	return err
}

// Serve binds stdin/stdout to the parent game. One operation owns all mutable
// session state. The reader can still dispatch cancellation while IO is pending.
func Serve() error {
	s, err := attach()
	if err != nil {
		return err
	}
	defer s.close()
	return s.serve(s.input(), os.Stdout)
}

func (s *session) serve(in io.Reader, out io.Writer) error {
	requests := make(chan request)
	go scan(in, requests)
	q, ok := <-requests
	if !ok {
		return io.ErrUnexpectedEOF
	}
	hello, err := s.hello(q)
	if err != nil {
		return send(out, q.ID, failure(err))
	}
	if err := send(out, q.ID, hello); err != nil {
		return err
	}
	if s.tx.Phase == "failed" {
		if err := s.save("reported"); err != nil {
			return err
		}
	}
	seen := map[string]bool{q.ID: true}
	for q := range requests {
		if seen[q.ID] || len(seen) >= 65536 {
			return invalidState
		}
		seen[q.ID] = true
		if q.Op == "cancel" {
			if err := send(out, q.ID, event("cancel_ack")); err != nil {
				return err
			}
			continue
		}
		if err := s.run(q, requests, out, seen); err != nil {
			return err
		}
		if s.tx.Phase == "confirmed" && s.current.Build != s.tx.Next || s.tx.Phase == "failed" {
			return nil
		}
	}
	return nil
}

type result struct {
	reply message
	err   error
}

func (s *session) run(q request, requests <-chan request, out io.Writer, seen map[string]bool) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan result, 1)
	updates := make(chan message)
	go func() {
		m, err := s.handle(ctx, q.Op, func(m message) {
			select {
			case updates <- m:
			case <-ctx.Done():
			}
		})
		done <- result{m, err}
	}()
	abort := func(err error) error {
		cancel()
		<-done
		return err
	}
	for {
		select {
		case req, ok := <-requests:
			if !ok {
				return abort(io.ErrUnexpectedEOF)
			}
			if seen[req.ID] || len(seen) >= 65536 {
				return abort(invalidState)
			}
			seen[req.ID] = true
			reply := failure(invalidState)
			if req.Op == "cancel" {
				if q.Op == "check" || q.Op == "download" {
					cancel()
				}
				reply = event("cancel_ack")
			}
			if err := send(out, req.ID, reply); err != nil {
				return abort(err)
			}
		case update := <-updates:
			if err := send(out, q.ID, update); err != nil {
				return abort(err)
			}
		case r := <-done:
			if r.err != nil {
				if errors.Is(ctx.Err(), context.Canceled) {
					return send(out, q.ID, event("cancelled"))
				}
				switch model.Code(r.err) {
				case "expired", "untrusted", "invalid_package", "incompatible":
					s.selected = nil
					s.ready = false
				}
				return send(out, q.ID, failure(r.err))
			}
			if err := send(out, q.ID, r.reply); err != nil {
				return err
			}
			if r.reply["event"] == "handoff_ready" {
				if err := s.supervise(); err != nil {
					if model.Code(err) == "handoff_timeout" {
						return send(out, q.ID, failure(err))
					}
					return err
				}
			}
			return nil
		}
	}
}
