// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package feed

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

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

func read(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	must(t, err)
	return data
}

func fixture(t *testing.T, root string, release model.Release, resource string) model.Record {
	t.Helper()
	// Exercise both archive and ELF validation without starting a process.
	executable := testkit.LinuxExecutable()
	identity, err := json.Marshal(release)
	must(t, err)
	var payload bytes.Buffer
	zip := gzip.NewWriter(&payload)
	archive := tar.NewWriter(zip)
	for _, item := range []struct {
		name string
		data []byte
	}{
		{"release.json", identity}, {"root.json", read(t, root)},
		{release.Entrypoint, executable}, {"gdupdater-agent", executable}, {"game.pck", []byte(resource)},
	} {
		must(t, archive.WriteHeader(&tar.Header{Name: item.name, Mode: 0755, Size: int64(len(item.data))}))
		_, err := archive.Write(item.data)
		must(t, err)
	}
	must(t, archive.Close())
	must(t, zip.Close())
	name := filepath.Join(t.TempDir(), "payload.tar.gz")
	must(t, os.WriteFile(name, payload.Bytes(), 0600))
	sum := sha256.Sum256(payload.Bytes())
	digest := hex.EncodeToString(sum[:])
	return model.Record{
		Release: release, Payload: name, Initial: name, SHA256: digest, InitialSHA256: digest,
		Size: int64(payload.Len()), InitialSize: int64(payload.Len()), Notes: "trial",
	}
}

func sample(origin string) model.Release {
	return model.Release{GameID: "org.example.orchard", Channel: "stable", Schema: 1, Target: model.Linux,
		Entrypoint: "orchard", Version: "0.6.0", Feed: origin + "/", BootstrapProtocol: 1, Build: 42}
}

func serve(t *testing.T, h http.Handler) string {
	t.Helper()
	server := httptest.NewTLSServer(h)
	transport := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { server.Close(); http.DefaultTransport = transport })
	return server.URL
}

func TestPublicationAndReplay(t *testing.T) {
	repo, keys, cache := t.TempDir(), t.TempDir(), t.TempDir()
	must(t, Init(repo, keys))
	root := filepath.Join(keys, "root.json")
	feed := serve(t, http.FileServer(http.Dir(repo)))
	release := sample(feed)
	records := []model.Record{fixture(t, root, release, "apples")}
	stamp := filepath.Join(repo, "metadata", "timestamp.json")
	initial := read(t, stamp)
	must(t, Publish(repo, keys, records, 42, true))
	if !bytes.Equal(initial, read(t, stamp)) {
		t.Fatal("dry run changed metadata")
	}
	must(t, Publish(repo, keys, records, 42, false))
	published := read(t, stamp)
	must(t, Publish(repo, keys, records, 42, false))
	if !bytes.Equal(published, read(t, stamp)) {
		t.Fatal("duplicate publication changed metadata")
	}
	must(t, Verify(t.Context(), repo, root))
	must(t, Verify(t.Context(), feed, root))
	otherKeys := t.TempDir()
	must(t, Init(t.TempDir(), otherKeys))
	if err := Verify(t.Context(), repo, filepath.Join(otherKeys, "root.json")); model.Code(err) != "untrusted" {
		t.Fatalf("signed metadata accepted with unrelated root: %v", err)
	}
	current := release
	current.Build = 39
	candidate, err := Check(t.Context(), current, root, cache)
	must(t, err)
	if candidate.Release != release || candidate.Minimum != 42 || candidate.Notes != "trial" || candidate.SHA256 != records[0].SHA256 {
		t.Fatalf("wrong candidate: %+v", candidate)
	}
	dest := filepath.Join(t.TempDir(), "download")
	var progress int64
	must(t, candidate.Download(t.Context(), dest, func(n int64) { progress = n }))
	if progress < 1 || !bytes.Equal(read(t, dest), read(t, records[0].Payload)) {
		t.Fatal("missing progress or wrong bytes")
	}
	// Keep the TLS feed live but replay a properly signed old timestamp.
	must(t, writeAtomic(stamp, initial))
	if _, err := Check(t.Context(), current, root, cache); model.Code(err) != "untrusted" {
		t.Fatalf("accepted replay: %v", err)
	}
	must(t, writeAtomic(stamp, published))
	if err := Publish(repo, keys, []model.Record{fixture(t, root, release, "oranges")}, 42, false); err == nil {
		t.Fatal("same-build replacement accepted")
	}
	repackaged := records[0]
	other := fixture(t, root, release, "different launcher")
	repackaged.Initial, repackaged.InitialSize, repackaged.InitialSHA256 = other.Initial, other.InitialSize, other.InitialSHA256
	if err := Publish(repo, keys, []model.Record{repackaged}, 42, false); err == nil {
		t.Fatal("same-build initial archive replacement accepted")
	}
	if err := Publish(repo, keys, []model.Record{fixture(t, root, current, "pears")}, 39, false); err == nil {
		t.Fatal("build downgrade accepted")
	}
	if err := Publish(repo, keys, records, 43, false); err == nil {
		t.Fatal("impossible minimum accepted")
	}
	if !bytes.Equal(read(t, stamp), published) {
		t.Fatal("failed publication changed timestamp")
	}
	wrong := current
	wrong.Channel = "preview"
	if _, err := Check(t.Context(), wrong, root, t.TempDir()); model.Code(err) != "untrusted" {
		t.Fatalf("mixed channel: %v", err)
	}
	_, err = Check(t.Context(), release, root, cache)
	must(t, err)
	if err := remember(filepath.Join(cache, "highest.json"), &Candidate{Release: release, SHA256: "replacement"}); err == nil {
		t.Fatal("accepted reused build in local history")
	}
	if err := remember(filepath.Join(cache, "highest.json"), &Candidate{Release: current}); err == nil {
		t.Fatal("accepted decreasing build in local history")
	}
	// Replacing the actual target after a successful check must fail closed.
	payload := filepath.Join(repo, candidate.address[len(feed)+1:])
	corrupt := read(t, payload)
	corrupt[0] ^= 1
	must(t, os.WriteFile(payload, corrupt, 0600))
	bad := dest + ".corrupt"
	if err := candidate.Download(t.Context(), bad, nil); model.Code(err) != "untrusted" {
		t.Fatalf("corrupt download: %v", err)
	}
	if _, err := os.Stat(bad); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial file remains")
	}
	if err := Verify(t.Context(), repo, root); model.Code(err) != "untrusted" {
		t.Fatalf("invalid local package: %v", err)
	}
}

func TestInterruptedPublication(t *testing.T) {
	repo, keys := t.TempDir(), t.TempDir()
	must(t, Init(repo, keys))
	root := filepath.Join(keys, "root.json")
	release := sample("https://downloads.example.org")
	must(t, Publish(repo, keys, []model.Record{fixture(t, root, release, "fruit")}, 0, false))
	// Simulate interruption after writing versioned metadata but before the
	// timestamp switch. Retries must leave every immutable object untouched.
	stray := filepath.Join(repo, "metadata", "3.targets.json")
	must(t, writeAtomic(stray, []byte("orphan")))
	must(t, Verify(t.Context(), repo, root))
	release.Build = 43
	must(t, Publish(repo, keys, []model.Record{fixture(t, root, release, "more fruit")}, 0, false))
	must(t, Verify(t.Context(), repo, root))
	stamp, err := metadata.Timestamp().FromFile(filepath.Join(repo, "metadata", "timestamp.json"))
	must(t, err)
	if stamp.Signed.Version != 4 || string(read(t, stray)) != "orphan" {
		t.Fatal("reused uncommitted version")
	}
	// A forged timestamp must never be re-signed into a legitimate release.
	stamp.Signed.Version++
	must(t, stamp.ToFile(filepath.Join(repo, "metadata", "timestamp.json"), false))
	if err := Publish(repo, keys, nil, 0, false); err == nil {
		t.Fatal("renewed untrusted metadata")
	}
}

func TestCancelInFlight(t *testing.T) {
	origin := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
			t.Error("cancellation did not reach origin")
		}
	}))
	s, err := repositorySource(origin, false)
	must(t, err)
	c := Candidate{source: s, address: origin + "/payload", Size: 1024}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dest := filepath.Join(t.TempDir(), "payload")
	err = c.Download(ctx, dest, func(int64) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation error: %v", err)
	}
	if string(read(t, dest)) != "partial" {
		t.Fatal("cancelled download discarded its resumable prefix")
	}
}

func payload(t *testing.T, size int) ([]byte, string) {
	t.Helper()
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i * 31)
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

// An interrupted transfer continues from its verified prefix. Origins without
// range support and prefixes that fail the final digest restart from zero.
func TestResumeDownload(t *testing.T) {
	data, digest := payload(t, 200_000)
	var ranges []string
	ranged := true
	origin := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		if !ranged {
			r.Header.Del("Range")
		}
		http.ServeContent(w, r, "payload", time.Time{}, bytes.NewReader(data))
	}))
	s, err := repositorySource(origin, false)
	must(t, err)
	c := Candidate{source: s, address: origin + "/payload", Size: int64(len(data)), SHA256: digest}
	dest := filepath.Join(t.TempDir(), "payload")

	must(t, os.WriteFile(dest, data[:70_000], 0600))
	var last int64
	must(t, c.Download(t.Context(), dest, func(n int64) { last = n }))
	if !bytes.Equal(read(t, dest), data) || last != c.Size || ranges[0] != "bytes=70000-" {
		t.Fatalf("did not resume: ranges %q, progress %d", ranges, last)
	}

	ranged, ranges = false, nil
	must(t, os.WriteFile(dest, data[:70_000], 0600))
	must(t, c.Download(t.Context(), dest, nil))
	if !bytes.Equal(read(t, dest), data) {
		t.Fatal("restart without range support produced wrong bytes")
	}

	ranged = true
	must(t, os.WriteFile(dest, bytes.Repeat([]byte{1}, 70_000), 0600))
	if err := c.Download(t.Context(), dest, nil); model.Code(err) != "untrusted" {
		t.Fatalf("accepted a foreign prefix: %v", err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rejected download remains")
	}
	must(t, c.Download(t.Context(), dest, nil))
	if !bytes.Equal(read(t, dest), data) {
		t.Fatal("clean retry produced wrong bytes")
	}
}

// A dropped connection is a retryable outage that keeps its prefix, and a
// silent one ends at the stall timeout instead of holding the game forever.
func TestInterruptedDownload(t *testing.T) {
	data, digest := payload(t, 200_000)
	mode := "drop"
	origin := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "drop":
			w.Header().Set("Content-Length", "200000")
			_, _ = w.Write(data[:50_000])
			w.(http.Flusher).Flush()
			connection, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				connection.Close()
			}
		case "stall":
			_, _ = w.Write(data[:10])
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		default:
			http.ServeContent(w, r, "payload", time.Time{}, bytes.NewReader(data))
		}
	}))
	s, err := repositorySource(origin, false)
	must(t, err)
	c := Candidate{source: s, address: origin + "/payload", Size: int64(len(data)), SHA256: digest}
	dest := filepath.Join(t.TempDir(), "payload")
	if err := c.Download(t.Context(), dest, nil); model.Code(err) != "offline" {
		t.Fatalf("dropped connection: %v", err)
	}
	if kept := read(t, dest); len(kept) == 0 || !bytes.HasPrefix(data, kept) {
		t.Fatalf("dropped connection kept %d unusable bytes", len(kept))
	}
	mode = "stall"
	must(t, os.Remove(dest))
	previous := stallTimeout
	stallTimeout = 200 * time.Millisecond
	started := time.Now()
	err = c.Download(t.Context(), dest, nil)
	stallTimeout = previous
	if model.Code(err) != "offline" || time.Since(started) > 3*time.Second {
		t.Fatalf("stalled connection: %v after %v", err, time.Since(started))
	}
	mode = "serve"
	must(t, c.Download(t.Context(), dest, nil))
	if !bytes.Equal(read(t, dest), data) {
		t.Fatal("recovery after outage produced wrong bytes")
	}
}

// A cancelled HTTP response may end with ordinary EOF. A short local file
// produces that same result without depending on transport scheduling.
func TestCancellationAtEOF(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "source"), []byte("partial"), 0600))
	s, err := repositorySource(dir, true)
	must(t, err)
	c := Candidate{source: s, address: s.base + "source", Size: 1024}
	dest := filepath.Join(dir, "payload")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := c.Download(ctx, dest, func(int64) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation before length check, got %v", err)
	}
	if err := c.Download(t.Context(), dest, nil); model.Code(err) != "untrusted" {
		t.Fatalf("uncancelled short payload: %v", err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed download left partial data")
	}
}

func TestRotationAndExpiry(t *testing.T) {
	repo, keys, cache := t.TempDir(), t.TempDir(), t.TempDir()
	must(t, Init(repo, keys))
	rootPath := filepath.Join(keys, "root.json")
	feed := serve(t, http.FileServer(http.Dir(repo)))
	release := sample(feed)
	must(t, Publish(repo, keys, []model.Record{fixture(t, rootPath, release, "apples")}, 0, false))
	_, err := Check(t.Context(), release, rootPath, cache)
	must(t, err)
	root, err := metadata.Root().FromFile(rootPath)
	must(t, err)
	newPublic, newPrivate, err := ed25519.GenerateKey(nil)
	must(t, err)
	nextKey, err := metadata.KeyFromPublicKey(newPublic)
	must(t, err)
	must(t, root.Signed.RevokeKey(root.Signed.Roles["root"].KeyIDs[0], "root"))
	must(t, root.Signed.AddKey(nextKey, "root"))
	root.Signed.Version++
	root.ClearSignatures()
	old := ed25519.NewKeyFromSeed(read(t, filepath.Join(keys, "root.key")))
	for _, key := range []ed25519.PrivateKey{old, newPrivate} {
		signer, err := signature.LoadSigner(key, crypto.Hash(0))
		must(t, err)
		_, err = root.Sign(signer)
		must(t, err)
	}
	rotated := filepath.Join(repo, "metadata", "2.root.json")
	must(t, root.ToFile(rotated, false))
	_, err = Check(t.Context(), release, rootPath, cache)
	must(t, err)
	must(t, os.Remove(rotated))
	_, err = Check(t.Context(), release, rootPath, cache)
	must(t, err)
	cached, err := metadata.Root().FromFile(filepath.Join(cache, "root.json"))
	must(t, err)
	if cached.Signed.Version != 2 {
		t.Fatal("old bundled root replaced rotated root")
	}
	stampPath := filepath.Join(repo, "metadata", "timestamp.json")
	stamp, err := metadata.Timestamp().FromFile(stampPath)
	must(t, err)
	stamp.Signed.Expires = time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	data, err := sign(publisher{root: root, keys: keys}, metadata.TIMESTAMP, stamp)
	must(t, err)
	must(t, writeAtomic(stampPath, data))
	if _, err := Check(t.Context(), release, rootPath, t.TempDir()); model.Code(err) != "expired" {
		t.Fatalf("expired timestamp: %v", err)
	}
	must(t, Publish(repo, keys, nil, 0, false))
	_, err = Check(t.Context(), release, rootPath, cache)
	must(t, err)
	// Restore the bridge for fresh installations. An older installation must
	// also accept an actual release after crossing the root boundary.
	must(t, root.ToFile(rotated, false))
	must(t, root.ToFile(rootPath, false))
	must(t, os.Remove(filepath.Join(keys, "root.key")))
	next := release
	next.Build += 3
	must(t, Publish(repo, keys, []model.Record{fixture(t, rootPath, next, "pears")}, 43, false))
	bundled := filepath.Join(repo, "metadata", "1.root.json")
	for _, state := range []string{cache, t.TempDir()} {
		got, err := Check(t.Context(), release, bundled, state)
		must(t, err)
		if got.Release != next || got.Minimum != 43 {
			t.Fatalf("post-rotation candidate: %+v", got)
		}
	}
	must(t, Verify(t.Context(), repo, bundled))
}

func TestTransferLimits(t *testing.T) {
	origin := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "http://example.invalid/", http.StatusFound)
		case "/large":
			_, _ = io.WriteString(w, "too large")
		default:
			t.Errorf("unexpected request: %v", r.URL)
		}
	}))
	s, err := repositorySource(origin, false)
	must(t, err)
	f := fetcher{t.Context(), s}
	if _, err := f.DownloadFile(origin+"/redirect", 100, 0); model.Code(err) != "untrusted" {
		t.Fatalf("accepted downgrade redirect: %v", err)
	}
	if _, err := f.DownloadFile(origin+"/large", 2, 0); err == nil {
		t.Fatal("accepted oversized metadata")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := s.open(ctx, origin+"/cancel", 0); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, bad := range []string{"http://example.org", "https://user@example.org", "/tmp/untrusted"} {
		if _, err := repositorySource(bad, false); err == nil {
			t.Fatal("unsafe feed accepted")
		}
	}
}

func TestPublisherLockAndKeyLocation(t *testing.T) {
	repo, keys := t.TempDir(), t.TempDir()
	if err := Init(repo, filepath.Join(repo, "keys")); err == nil {
		t.Fatal("keys inside repository")
	}
	repo = t.TempDir()
	must(t, Init(repo, keys))
	lock, err := lockDirectory(repo)
	must(t, err)
	defer lock.Close()
	if err := Publish(repo, keys, nil, 0, false); model.Code(err) != "busy" {
		t.Fatalf("concurrent publication: %v", err)
	}
}

// Windows uses an independently authenticated per-architecture release. A
// single-platform publish must not remove or repoint a sibling architecture.
func TestIndependentTargets(t *testing.T) {
	repo, keys := t.TempDir(), t.TempDir()
	must(t, Init(repo, keys))
	root := filepath.Join(keys, "root.json")
	linux := sample("https://example.org")
	win := linux
	win.Target = model.Windows
	win.Entrypoint = "orchard.exe"
	win.Build = 17
	dir := t.TempDir()
	exe := filepath.Join(dir, "gui.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-ldflags=-s -w -H=windowsgui", "-o", exe, "../../cmd/gdupdater-boot")
	build.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build GUI: %v %s", err, out)
	}
	binary := read(t, exe)
	data, err := json.Marshal(win)
	must(t, err)
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, member := range []struct {
		name string
		data []byte
	}{
		{"release.json", data}, {"root.json", read(t, root)}, {"orchard.exe", binary}, {"gdupdater-agent.exe", binary},
	} {
		w, err := z.Create(member.name)
		must(t, err)
		_, err = w.Write(member.data)
		must(t, err)
	}
	must(t, z.Close())
	archive := filepath.Join(dir, "payload.zip")
	must(t, os.WriteFile(archive, buf.Bytes(), 0600))
	sum := sha256.Sum256(buf.Bytes())
	digest := hex.EncodeToString(sum[:])
	record := model.Record{Release: win, Initial: archive, Payload: archive, SHA256: digest, InitialSHA256: digest, Size: int64(buf.Len()), InitialSize: int64(buf.Len())}
	must(t, Publish(repo, keys, []model.Record{record, fixture(t, root, linux, "apple")}, 10, false))
	linux.Build = 56
	must(t, Publish(repo, keys, []model.Record{fixture(t, root, linux, "pear")}, 52, false))
	must(t, Verify(t.Context(), repo, root))
	src, err := repositorySource(repo, true)
	must(t, err)
	c, err := refresh(t.Context(), src, root, "")
	must(t, err)
	for _, tc := range []struct {
		release model.Release
		minimum int
	}{{win, 10}, {linux, 52}} {
		candidate, err := c.candidate(descriptorName(tc.release.Target))
		must(t, err)
		if candidate.Release != tc.release || candidate.Minimum != tc.minimum {
			t.Fatalf("wrong release: %+v", candidate)
		}
	}
}

// A ceremony with the original root key extends the chain for installed
// games, including after the root expired, and survives an interruption.
func TestRotateRoot(t *testing.T) {
	repo, keys, cache := t.TempDir(), t.TempDir(), t.TempDir()
	must(t, Init(repo, keys))
	bundled := filepath.Join(t.TempDir(), "root.json")
	must(t, os.WriteFile(bundled, read(t, filepath.Join(keys, "root.json")), 0600))
	feed := serve(t, http.FileServer(http.Dir(repo)))
	release := sample(feed)
	must(t, Publish(repo, keys, []model.Record{fixture(t, bundled, release, "apples")}, 0, false))
	_, err := Check(t.Context(), release, bundled, cache)
	must(t, err)

	before := read(t, filepath.Join(repo, "metadata", "timestamp.json"))
	must(t, RotateRoot(repo, keys, true))
	if _, err := os.Stat(filepath.Join(repo, "metadata", "2.root.json")); !errors.Is(err, os.ErrNotExist) ||
		!bytes.Equal(before, read(t, filepath.Join(repo, "metadata", "timestamp.json"))) {
		t.Fatal("dry run wrote a root or metadata")
	}
	first, err := RootExpiry(keys)
	must(t, err)
	must(t, RotateRoot(repo, keys, false))
	rotated, err := metadata.Root().FromFile(filepath.Join(keys, "root.json"))
	must(t, err)
	if rotated.Signed.Version != 2 || !bytes.Equal(read(t, filepath.Join(keys, "root.json")), read(t, filepath.Join(repo, "metadata", "2.root.json"))) {
		t.Fatal("rotation did not publish and adopt version 2")
	}
	if second, err := RootExpiry(keys); err != nil || second.Before(first) {
		t.Fatalf("expiry did not advance: %v %v", second, err)
	}

	// Expire version 3 as time would, then recover by rotating again.
	rotated.Signed.Version = 3
	rotated.Signed.Expires = time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	expired, err := sign(publisher{root: rotated, keys: keys}, metadata.ROOT, rotated)
	must(t, err)
	must(t, writeAtomic(filepath.Join(repo, "metadata", "3.root.json"), expired))
	must(t, writeAtomic(filepath.Join(keys, "root.json"), expired))
	if err := Publish(repo, keys, nil, 0, false); err == nil {
		t.Fatal("published under an expired root")
	}
	if _, err := Check(t.Context(), release, bundled, cache); model.Code(err) != "expired" {
		t.Fatalf("client accepted an expired root: %v", err)
	}
	must(t, RotateRoot(repo, keys, false))

	// A rotation interrupted after publishing its link resumes from that link.
	must(t, writeAtomic(filepath.Join(keys, "root.json"), expired))
	must(t, RotateRoot(repo, keys, false))
	if got, err := metadata.Root().FromFile(filepath.Join(keys, "root.json")); err != nil || got.Signed.Version != 4 {
		t.Fatalf("interrupted rotation was not adopted: %v", err)
	}

	next := release
	next.Build++
	must(t, Publish(repo, keys, []model.Record{fixture(t, bundled, next, "pears")}, 0, false))
	for _, state := range []string{cache, t.TempDir()} {
		got, err := Check(t.Context(), release, bundled, state)
		must(t, err)
		if got.Release != next {
			t.Fatalf("candidate after rotation: %+v", got)
		}
	}
	must(t, Verify(t.Context(), repo, bundled))

	// A working copy that lost the newest link must not sign past the gap.
	link := filepath.Join(repo, "metadata", "4.root.json")
	held := read(t, link)
	must(t, os.Remove(link))
	if err := RotateRoot(repo, keys, false); err == nil {
		t.Fatal("rotated past a missing root link")
	}
	if _, err := os.Stat(filepath.Join(repo, "metadata", "5.root.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("published a root beyond a gap in the chain")
	}
	must(t, os.WriteFile(link, held, 0600))

	must(t, os.Remove(filepath.Join(keys, "root.key")))
	if err := RotateRoot(repo, keys, false); err == nil {
		t.Fatal("rotated without the root key")
	}
	if _, err := os.Stat(filepath.Join(repo, "metadata", "5.root.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed rotation published a root")
	}
}

// The minimum build is carried forward and only drops on explicit request.
func TestMinimumBuildIsSticky(t *testing.T) {
	repo, keys := t.TempDir(), t.TempDir()
	must(t, Init(repo, keys))
	root := filepath.Join(keys, "root.json")
	feed := serve(t, http.FileServer(http.Dir(repo)))
	release := sample(feed)
	must(t, Publish(repo, keys, []model.Record{fixture(t, root, release, "apples")}, 41, false))
	minimum := func() int {
		t.Helper()
		current := release
		current.Build = 1
		c, err := Check(t.Context(), current, root, t.TempDir())
		must(t, err)
		return c.Minimum
	}
	next := release
	next.Build++
	record := []model.Record{fixture(t, root, next, "pears")}
	must(t, PublishWith(repo, keys, record, Options{Minimum: InheritMinimum}))
	// Repeating a publication still checks both local archives.
	damaged := record[0]
	damaged.Initial = filepath.Join(t.TempDir(), "initial.tar.gz")
	must(t, os.WriteFile(damaged.Initial, bytes.Repeat([]byte{0}, int(damaged.InitialSize)), 0600))
	if err := PublishWith(repo, keys, []model.Record{damaged}, Options{Minimum: InheritMinimum, DryRun: true}); err == nil {
		t.Fatal("repeated publication accepted a damaged initial archive")
	}
	if minimum() != 41 {
		t.Fatalf("inherited minimum %d", minimum())
	}
	if err := Publish(repo, keys, record, 40, false); err == nil || minimum() != 41 {
		t.Fatal("silently lowered the minimum build")
	}
	must(t, PublishWith(repo, keys, record, Options{Minimum: 40, AllowLowerMinimum: true}))
	if minimum() != 40 {
		t.Fatalf("explicit lower minimum %d", minimum())
	}
}

// An upload interrupted after a snapshot leaves no targets file for that
// version. The publisher must still skip it instead of overwriting it.
func TestSkipsOrphanedSnapshot(t *testing.T) {
	repo, keys := t.TempDir(), t.TempDir()
	must(t, Init(repo, keys))
	orphan := filepath.Join(repo, "metadata", "2.snapshot.json")
	must(t, os.WriteFile(orphan, []byte("orphan"), 0600))
	must(t, Publish(repo, keys, nil, 0, false))
	if string(read(t, orphan)) != "orphan" {
		t.Fatal("overwrote an orphaned snapshot")
	}
	if _, err := os.Stat(filepath.Join(repo, "metadata", "3.targets.json")); err != nil {
		t.Fatal("did not advance past the orphaned version")
	}
}

// A publisher may trade fewer ceremonies for a longer-lived root, within bounds.
func TestRootLifetime(t *testing.T) {
	for _, days := range []int{0, 29, 1096} {
		if err := InitFor(t.TempDir(), t.TempDir(), days); err == nil {
			t.Fatalf("accepted a root lifetime of %d days", days)
		}
	}
	repo, keys := t.TempDir(), t.TempDir()
	must(t, InitFor(repo, keys, 730))
	lifetime := func() time.Duration {
		t.Helper()
		expires, err := RootExpiry(keys)
		must(t, err)
		return time.Until(expires).Round(24 * time.Hour)
	}
	if lifetime() != 730*24*time.Hour {
		t.Fatalf("initial root lifetime %v", lifetime())
	}
	if err := RotateRootFor(repo, keys, 2000, false); err == nil {
		t.Fatal("accepted an unbounded renewal")
	}
	must(t, RotateRootFor(repo, keys, 1095, false))
	if lifetime() != 1095*24*time.Hour {
		t.Fatalf("renewed root lifetime %v", lifetime())
	}
}
