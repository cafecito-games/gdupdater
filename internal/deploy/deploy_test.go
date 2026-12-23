// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux && amd64

package deploy

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/cafecito-games/gdupdater/internal/bundle"
	"github.com/cafecito-games/gdupdater/internal/feed"
	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/cafecito-games/gdupdater/internal/testkit"
	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(file)
	must(t, err)
	return data
}

func fixture(t *testing.T) Options {
	t.Helper()
	keys, repo, web := t.TempDir(), t.TempDir(), t.TempDir()
	must(t, feed.Init(repo, keys))
	server := httptest.NewTLSServer(http.FileServer(http.Dir(web)))
	transport := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { server.Close(); http.DefaultTransport = transport })
	return Options{
		Repository: repo, Webroot: web, Origin: server.URL + "/",
		Root: filepath.Join(keys, "root.json"), Expected: "empty",
	}
}

func publish(t *testing.T, o Options, build int) {
	t.Helper()
	publishTarget(t, o, build, model.Linux, testkit.WriteLinuxExecutable(t))
}

func publishTarget(t *testing.T, o Options, build int, target, executable string) {
	t.Helper()
	suffix := ""
	if target == model.Windows {
		suffix = ".exe"
	}
	release := model.Release{GameID: "org.example.orchard", Channel: "stable", Schema: 1,
		Target: target, Entrypoint: "orchard" + suffix, Version: "0.6.0", Feed: o.Origin, BootstrapProtocol: 1, Build: build}
	prepared := t.TempDir()
	base := filepath.Join(prepared, "Orchard")
	game := filepath.Join(base, "game")
	version := filepath.Join(game, "versions", strconv.Itoa(build))
	must(t, os.MkdirAll(version, 0755))
	must(t, os.MkdirAll(filepath.Join(game, "state"), 0700))
	must(t, model.Write(filepath.Join(game, "current.json"), release.Selector()))
	must(t, model.Write(filepath.Join(version, "release.json"), release))
	must(t, os.WriteFile(filepath.Join(version, "root.json"), read(t, o.Root), 0644))
	for _, name := range []string{filepath.Join(base, "Orchard"), filepath.Join(version, "orchard"), filepath.Join(version, "gdupdater-agent")} {
		must(t, os.WriteFile(name+suffix, read(t, executable), 0755))
	}
	packages := filepath.Join(t.TempDir(), "packages")
	_, err := bundle.Package(prepared, packages, "")
	must(t, err)
	record, err := bundle.ReadRecord(packages)
	must(t, err)
	must(t, feed.Publish(o.Repository, filepath.Dir(o.Root), []model.Record{record}, 0, false))
}

func stamp(t *testing.T, dir string) string {
	t.Helper()
	return digest(read(t, filepath.Join(dir, timestamp)))
}

func retained(t *testing.T, o Options) func() {
	t.Helper()
	files := map[string]string{}
	must(t, filepath.WalkDir(o.Webroot, func(file string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && file != filepath.Join(o.Webroot, timestamp) {
			files[file] = digest(read(t, file))
		}
		return err
	}))
	return func() {
		t.Helper()
		for name, want := range files {
			if digest(read(t, name)) != want {
				t.Fatalf("changed retained object %s", name)
			}
		}
	}
}

func TestInterruptionAfterEachWrite(t *testing.T) {
	for _, first := range []bool{true, false} {
		// A new payload, descriptor, two numbered roles and the timestamp.
		// The first deployment must also install the initial root.
		total := 5
		if first {
			total++
		}
		for stop := 1; stop <= total; stop++ {
			t.Run("first="+strconv.FormatBool(first)+"/write="+strconv.Itoa(stop), func(t *testing.T) {
				o := fixture(t)
				if !first {
					publish(t, o, 41)
					must(t, Run(t.Context(), o))
					o.Expected = stamp(t, o.Webroot)
				}
				checkRetained := retained(t, o)
				publish(t, o, 42)
				next := stamp(t, o.Repository)
				crash := errors.New("simulated interruption")
				count := 0
				err := deploy(t.Context(), o, func(name string) error {
					count++
					if (count == total) != (name == timestamp) {
						t.Fatalf("wrong write order at %d: %s", count, name)
					}
					if count == stop {
						return crash
					}
					return nil
				})
				if !errors.Is(err, crash) {
					t.Fatalf("did not interrupt at write %d: %v", stop, err)
				}
				checkRetained()
				if first && stop < total {
					if _, err := os.Stat(filepath.Join(o.Webroot, timestamp)); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("partial first deployment became visible")
					}
				} else {
					want := o.Expected
					if stop == total {
						want = next
					}
					if stamp(t, o.Webroot) != want {
						t.Fatal("unexpected published timestamp")
					}
					must(t, feed.Verify(t.Context(), o.Origin, o.Root))
				}
				must(t, Run(t.Context(), o))
				checkRetained()
				if stamp(t, o.Webroot) != next {
					t.Fatal("retry lost the proposed release")
				}
				must(t, deploy(t.Context(), o, func(name string) error {
					return errors.New("idempotent retry rewrote " + name)
				}))
			})
		}
	}
}

func TestStaleWriterAndRenewal(t *testing.T) {
	o := fixture(t)
	publish(t, o, 41)
	// The source may contain unrelated files outside the signed graph.
	must(t, os.WriteFile(filepath.Join(o.Repository, "targets", "private"), []byte("private"), 0600))
	must(t, Run(t.Context(), o))
	if _, err := os.Stat(filepath.Join(o.Webroot, "targets", "private")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("deployed an unsigned object")
	}
	o.Expected = stamp(t, o.Webroot)
	checkRetained := retained(t, o)
	publish(t, o, 42)
	guard, err := lock(o.Webroot)
	must(t, err)
	if err := Run(t.Context(), o); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("failed to reject concurrent publisher: %v", err)
	}
	must(t, guard.Close())
	must(t, Run(t.Context(), o))
	live := stamp(t, o.Webroot)
	must(t, feed.Publish(o.Repository, filepath.Dir(o.Root), nil, 0, false))
	if err := Run(t.Context(), o); err == nil || !strings.Contains(err.Error(), "stale") || stamp(t, o.Webroot) != live {
		t.Fatalf("failed to reject stale publisher: %v", err)
	}
	o.Expected = live
	var writes []string
	must(t, deploy(t.Context(), o, func(name string) error {
		writes = append(writes, name)
		return nil
	}))
	if len(writes) != 3 || writes[2] != timestamp || stamp(t, o.Webroot) == live {
		t.Fatalf("unexpected renewal writes: %v", writes)
	}
	checkRetained()
}

func TestRefuseImmutableCollision(t *testing.T) {
	o := fixture(t)
	publish(t, o, 41)
	must(t, Run(t.Context(), o))
	o.Expected = stamp(t, o.Webroot)
	publish(t, o, 42)
	name := filepath.Join(o.Webroot, "metadata", "3.targets.json")
	must(t, os.WriteFile(name, []byte("conflict"), 0644))
	if err := Run(t.Context(), o); err == nil || string(read(t, name)) != "conflict" || stamp(t, o.Webroot) != o.Expected {
		t.Fatalf("immutable collision not preserved: %v", err)
	}
	must(t, feed.Verify(t.Context(), o.Origin, o.Root))
}

func TestSingleTargetUpdate(t *testing.T) {
	o := fixture(t)
	win := filepath.Join(t.TempDir(), "game.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-ldflags=-s -w -H=windowsgui", "-o", win, "../../cmd/gdupdater-boot")
	build.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build Windows GUI: %v %s", err, output)
	}
	publishTarget(t, o, 39, model.Windows, win)
	publish(t, o, 41)
	must(t, Run(t.Context(), o))
	o.Expected = stamp(t, o.Webroot)
	checkRetained := retained(t, o)
	publish(t, o, 42)
	must(t, Run(t.Context(), o))
	checkRetained()
	root, err := os.OpenRoot(o.Webroot)
	must(t, err)
	defer root.Close()
	current, err := inspect(root, o.Root, o.Origin)
	must(t, err)
	for target, build := range map[string]int{model.Linux: 42, model.Windows: 39} {
		if current.releases["releases/"+target+".json"].Build != build {
			t.Fatalf("missing or incorrect public release for %s", target)
		}
	}
}

func TestPublicCheckRequiresProposedTimestamp(t *testing.T) {
	o := fixture(t)
	publish(t, o, 41)
	must(t, Run(t.Context(), o))
	publish(t, o, 42)
	// Simulate a distribution still serving its previous, fully valid feed.
	o.Expected = stamp(t, o.Webroot)
	stale := o.Webroot
	o.Webroot = t.TempDir()
	must(t, os.CopyFS(o.Webroot, os.DirFS(stale)))
	if err := Run(t.Context(), o); err == nil || !strings.Contains(err.Error(), "public verification failed") {
		t.Fatalf("stale public feed accepted: %v", err)
	}
	if stamp(t, o.Webroot) != stamp(t, o.Repository) {
		t.Fatal("expected committed timestamp to remain after verification failure")
	}
}

func TestRetainEveryRootAcrossInterruptedRotation(t *testing.T) {
	o := fixture(t)
	publish(t, o, 41)
	must(t, Run(t.Context(), o))
	o.Expected = stamp(t, o.Webroot)
	publish(t, o, 42)
	root, err := metadata.Root().FromFile(o.Root)
	must(t, err)
	key := ed25519.NewKeyFromSeed(read(t, filepath.Join(filepath.Dir(o.Root), "root.key")))
	signer, err := signature.LoadSigner(key, crypto.Hash(0))
	must(t, err)
	for _, name := range []string{"2.root.json", "3.root.json"} {
		root.Signed.Version++
		root.ClearSignatures()
		_, err := root.Sign(signer)
		must(t, err)
		must(t, root.ToFile(filepath.Join(o.Repository, "metadata", name), false))
	}
	stop := errors.New("interrupted between roots")
	err = deploy(t.Context(), o, func(name string) error {
		if name == "metadata/2.root.json" {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || stamp(t, o.Webroot) != o.Expected {
		t.Fatalf("unexpected result during root rotation: %v", err)
	}
	must(t, feed.Verify(t.Context(), o.Origin, o.Root))
	must(t, Run(t.Context(), o))
	for _, name := range []string{"1.root.json", "2.root.json", "3.root.json"} {
		src := read(t, filepath.Join(o.Repository, "metadata", name))
		dst := read(t, filepath.Join(o.Webroot, "metadata", name))
		if digest(dst) != digest(src) {
			t.Fatalf("missing or changed intermediate root %q", name)
		}
	}
}

func TestRejectSignedForkWithOlderBuild(t *testing.T) {
	o := fixture(t)
	publish(t, o, 41)
	fork := t.TempDir()
	must(t, os.CopyFS(fork, os.DirFS(o.Repository)))
	publish(t, o, 42)
	must(t, Run(t.Context(), o))
	o.Expected = stamp(t, o.Webroot)
	o.Repository = fork
	// Even a validly signed higher metadata version must retain live builds.
	for range 2 {
		must(t, feed.Publish(fork, filepath.Dir(o.Root), nil, 0, false))
	}
	if err := Run(t.Context(), o); err == nil || !strings.Contains(err.Error(), "decreasing") || stamp(t, o.Webroot) != o.Expected {
		t.Fatalf("failed to reject older build in a signed fork: %v", err)
	}
}

func TestPermissionsIgnoreUmask(t *testing.T) {
	o := fixture(t)
	publish(t, o, 41)
	previous := syscall.Umask(0077)
	err := Run(t.Context(), o)
	syscall.Umask(previous)
	must(t, err)
	must(t, filepath.WalkDir(o.Webroot, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || file == o.Webroot {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		want := fs.FileMode(0644)
		if entry.IsDir() {
			want = 0755
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s has mode %v, want %v", file, info.Mode().Perm(), want)
		}
		return nil
	}))
}

func TestRemoveInterruptedWrites(t *testing.T) {
	o := fixture(t)
	publish(t, o, 41)
	must(t, Run(t.Context(), o))
	o.Expected = stamp(t, o.Webroot)
	builds := filepath.Join(o.Webroot, "targets", "builds", model.Linux, "41")
	stale := []string{
		filepath.Join(o.Webroot, "metadata", ".gdupdater-INTERRUPTED"),
		filepath.Join(o.Webroot, "targets", "releases", ".gdupdater-INTERRUPTED"),
		filepath.Join(builds, ".gdupdater-INTERRUPTED"),
	}
	// Only regular files in the directories a deployment writes are its own.
	kept := []string{
		filepath.Join(o.Webroot, ".gdupdater-unrelated"),
		filepath.Join(o.Webroot, "metadata", "gdupdater-notes"),
	}
	for _, name := range append(stale, kept...) {
		must(t, os.WriteFile(name, []byte("partial"), 0644))
	}
	directory := filepath.Join(o.Webroot, "metadata", ".gdupdater-directory")
	must(t, os.Mkdir(directory, 0755))
	kept = append(kept, directory)
	publish(t, o, 42)
	must(t, Run(t.Context(), o))
	for _, name := range stale {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("left interrupted write %s", name)
		}
	}
	for _, name := range kept {
		if _, err := os.Lstat(name); err != nil {
			t.Errorf("removed unrelated %s", name)
		}
	}
}

func TestDeployedObjectIsNotHashedAgain(t *testing.T) {
	o := fixture(t)
	publish(t, o, 41)
	must(t, Run(t.Context(), o))
	o.Expected = stamp(t, o.Webroot)
	matches, err := filepath.Glob(filepath.Join(o.Webroot, "targets", "builds", model.Linux, "41", "*.payload.tar.gz"))
	must(t, err)
	if len(matches) != 1 {
		t.Fatalf("deployed payloads: %v", matches)
	}
	payload := matches[0]
	original := read(t, payload)
	// A same-sized change is visible only to a reader of the whole file.
	altered := bytes.Repeat([]byte{0}, len(original))
	must(t, os.WriteFile(payload, altered, 0644))
	publish(t, o, 42)
	must(t, Run(t.Context(), o))
	if !bytes.Equal(read(t, payload), altered) {
		t.Fatal("rewrote an object of the deployed release")
	}
	o.Expected = stamp(t, o.Webroot)

	must(t, os.WriteFile(payload, original[:len(original)-1], 0644))
	publish(t, o, 43)
	if err := Run(t.Context(), o); err == nil || !strings.Contains(err.Error(), "length") || stamp(t, o.Webroot) != o.Expected {
		t.Fatalf("accepted a deployed object of the wrong length: %v", err)
	}
	must(t, os.Remove(payload))
	must(t, Run(t.Context(), o))
	if !bytes.Equal(read(t, payload), original) {
		t.Fatal("did not restore a missing deployed object")
	}
}

type cancelOnWrite struct {
	cancel  context.CancelFunc
	written int
}

func (c *cancelOnWrite) Write(data []byte) (int, error) {
	c.cancel()
	c.written += len(data)
	return len(data), nil
}

func TestCancellationStopsObjectCopy(t *testing.T) {
	dir := t.TempDir()
	data := bytes.Repeat([]byte("payload"), 1<<18)
	must(t, os.WriteFile(filepath.Join(dir, "object"), data, 0644))
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer root.Close()
	obj := document("object", data)
	must(t, checkObject(t.Context(), root, obj, new(bytes.Buffer)))
	ctx, cancel := context.WithCancel(t.Context())
	out := &cancelOnWrite{cancel: cancel}
	if err := checkObject(ctx, root, obj, out); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if out.written == 0 || out.written >= len(data) {
		t.Fatalf("copied %d of %d bytes after cancellation", out.written, len(data))
	}
}
