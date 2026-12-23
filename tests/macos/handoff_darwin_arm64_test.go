// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build macsigned

package macos_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/cafecito-games/gdupdater/internal/bundle"
	"github.com/cafecito-games/gdupdater/internal/macbundle"
	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/theupdateframework/go-tuf/v2/metadata"
	"github.com/theupdateframework/go-tuf/v2/metadata/trustedmetadata"
	"golang.org/x/sys/unix"
)

const descriptor = "releases/macos-arm64.json"

func readPublic(t *testing.T, base, name string) []byte {
	t.Helper()
	f, err := os.OpenInRoot(base, name)
	require(t, err)
	defer f.Close()
	st, err := f.Stat()
	require(t, err)
	if !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > 5_000_000 {
		t.Fatalf("unexpected metadata size or type: %s", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, st.Size()))
	require(t, err)
	return data
}

func writePublic(t *testing.T, base, name string, data []byte) {
	t.Helper()
	path := filepath.Join(base, name)
	require(t, os.MkdirAll(filepath.Dir(path), 0700))
	require(t, os.WriteFile(path, data, 0600))
}

func checkRelease(t *testing.T, r model.Release, id macbundle.Identity, build int) {
	t.Helper()
	require(t, r.Validate())
	if r.GameID != id.BundleID || r.Publisher != id.TeamID || r.Target != model.MacOS || r.Channel != "stable" ||
		r.Feed != feedURL || r.Build != build || r.Entrypoint != "Orchard" {
		t.Fatalf("fixture release does not identify the expected Orchard %d", build)
	}
}

// Establish trust from the expected Apple publisher before reading the app's
// embedded TUF root. A downloaded handoff cannot choose a new trust anchor.
func sealedRoot(t *testing.T, app string, id macbundle.Identity, build int) []byte {
	t.Helper()
	verify(t, app, strconv.Itoa(build), id)
	run(t, "/usr/bin/xcrun", "stapler", "validate", app)
	resources := filepath.Join(app, "Contents/Resources/gdupdater")
	var release model.Release
	require(t, model.Read(filepath.Join(resources, "release.json"), &release))
	checkRelease(t, release, id, build)
	return readPublic(t, resources, "root.json")
}

type signedBuild struct {
	release model.Release
	payload *metadata.TargetFiles
	files   map[string]string
}

// Compare every file and framework link in the live or retained app to an
// independently authenticated extraction. Quarantine remains in place.
func appFiles(t *testing.T, app string) map[string]string {
	t.Helper()
	files := map[string]string{}
	require(t, fs.WalkDir(os.DirFS(app), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			files[name] = "dir"
		case entry.Type() == fs.ModeSymlink:
			link, err := os.Readlink(filepath.Join(app, name))
			if err != nil {
				return err
			}
			files[name] = "link:" + link
		case entry.Type().IsRegular():
			f, err := os.OpenInRoot(app, name)
			if err != nil {
				return err
			}
			defer f.Close()
			hash := sha256.New()
			if _, err := io.Copy(hash, f); err != nil {
				return err
			}
			files[name] = hex.EncodeToString(hash.Sum(nil))
		default:
			return fmt.Errorf("unexpected file type at %s", name)
		}
		return nil
	}))
	return files
}

func (b signedBuild) check(t *testing.T, path string, id macbundle.Identity) {
	t.Helper()
	verify(t, path, strconv.Itoa(b.release.Build), id)
	if !maps.Equal(appFiles(t, path), b.files) {
		t.Fatalf("application bytes differ from signed target %d", b.release.Build)
	}
}

func objectPath(t *testing.T, info *metadata.TargetFiles, name string) string {
	t.Helper()
	if info == nil || len(info.Hashes["sha256"]) != sha256.Size || info.Length <= 0 || info.Length > model.MaxPackage {
		t.Fatalf("invalid signed target for %s", name)
	}
	return filepath.Join("targets", filepath.Dir(name), hex.EncodeToString(info.Hashes["sha256"])+"."+filepath.Base(name))
}

func copyPayload(t *testing.T, src, name, dest string, info *metadata.TargetFiles) {
	t.Helper()
	f, err := os.OpenInRoot(src, name)
	require(t, err)
	defer f.Close()
	st, err := f.Stat()
	require(t, err)
	if !st.Mode().IsRegular() || st.Size() != info.Length {
		t.Fatalf("invalid artifact size or type: %s", name)
	}
	require(t, os.MkdirAll(filepath.Dir(dest), 0700))
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	require(t, err)
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, digest), io.LimitReader(f, info.Length+1))
	require(t, errors.Join(err, out.Close()))
	if n != info.Length || !bytes.Equal(digest.Sum(nil), info.Hashes["sha256"]) {
		t.Fatalf("unexpected payload for %s", name)
	}
}

// Each fresh seed starts at version 1. The three publications must advance
// timestamp, snapshot and targets together through versions 2, 3 and 4.
// Only authenticated, explicitly selected public objects enter the next repo.
func advance(t *testing.T, source, dest string, root []byte, id macbundle.Identity, build int, prior map[int]signedBuild) {
	t.Helper()
	if build != 41+len(prior) {
		t.Fatal("unexpected handoff order")
	}
	repo := filepath.Join(source, "repo")
	published := filepath.Join(dest, "repo")
	if build == 41 {
		if !bytes.Equal(root, readPublic(t, source, "root.json")) || !bytes.Equal(root, readPublic(t, repo, "metadata/1.root.json")) {
			t.Fatal("handoff does not match the signed application's TUF root")
		}
		writePublic(t, dest, "root.json", root)
		writePublic(t, published, "metadata/1.root.json", root)
	}
	trusted, err := trustedmetadata.New(root)
	require(t, err)
	version := int64(build - 39)
	stampName := fmt.Sprintf("timestamps/%d.json", build)
	stampBytes := readPublic(t, source, stampName)
	if build == 43 && !bytes.Equal(stampBytes, readPublic(t, repo, "metadata/timestamp.json")) {
		t.Fatal("handoff does not end at the published timestamp")
	}
	stamp, err := trusted.UpdateTimestamp(stampBytes)
	require(t, err)
	if stamp.Signed.Version != version || stamp.Signed.Meta["snapshot.json"] == nil {
		t.Fatal("unexpected timestamp version or missing snapshot")
	}
	snapshotName := fmt.Sprintf("metadata/%d.snapshot.json", version)
	snapshotBytes := readPublic(t, repo, snapshotName)
	snapshot, err := trusted.UpdateSnapshot(snapshotBytes, false)
	require(t, err)
	if snapshot.Signed.Version != version || snapshot.Signed.Meta["targets.json"] == nil {
		t.Fatal("unexpected snapshot version or missing targets")
	}
	targetsName := fmt.Sprintf("metadata/%d.targets.json", version)
	targetsBytes := readPublic(t, repo, targetsName)
	targets, err := trusted.UpdateTargets(targetsBytes)
	require(t, err)
	objects := targets.Signed.Targets
	if targets.Signed.Version != version || len(objects) != len(prior)+2 {
		t.Fatal("unexpected release set")
	}
	for _, old := range prior {
		current := objects[old.release.Package()]
		if current == nil || !old.payload.Equal(*current) {
			t.Fatal("previous payload changed across snapshots")
		}
	}
	desc := objects[descriptor]
	descPath := objectPath(t, desc, descriptor)
	data := readPublic(t, repo, descPath)
	require(t, desc.VerifyLengthHashes(data))
	var d struct {
		model.Release
		Package string `json:"package"`
	}
	require(t, json.Unmarshal(data, &d))
	checkRelease(t, d.Release, id, build)
	if d.Package != d.Release.Package() {
		t.Fatal("unexpected payload path")
	}
	payload := objects[d.Package]
	name := objectPath(t, payload, d.Package)
	archive := filepath.Join(published, name)
	copyPayload(t, repo, name, archive, payload)
	if build == 41 {
		var initial struct {
			Digest string `json:"initial_sha256"`
			Length int64  `json:"initial_size"`
		}
		if payload.Custom == nil || json.Unmarshal(*payload.Custom, &initial) != nil ||
			initial.Digest != hex.EncodeToString(payload.Hashes["sha256"]) || initial.Length != payload.Length {
			t.Fatal("first-install and update ZIPs must be identical on macOS")
		}
		copyPayload(t, source, "initial.zip", filepath.Join(dest, "initial.zip"), payload)
	}
	scratch, err := filepath.EvalSymlinks(t.TempDir())
	require(t, err)
	reference := filepath.Join(scratch, "unpacked")
	require(t, bundle.ExtractVerified(t.Context(), archive, reference, d.Release, payload.Length, hex.EncodeToString(payload.Hashes["sha256"])))
	app := filepath.Join(reference, "Orchard.app")
	if !bytes.Equal(root, sealedRoot(t, app, id, build)) {
		t.Fatal("target carries a foreign root")
	}
	prior[build] = signedBuild{d.Release, payload, appFiles(t, app)}
	writePublic(t, published, descPath, data)
	writePublic(t, published, targetsName, targetsBytes)
	writePublic(t, published, snapshotName, snapshotBytes)
	writePublic(t, dest, stampName, stampBytes)
	tmp := filepath.Join(dest, "next-timestamp")
	writePublic(t, dest, "next-timestamp", stampBytes)
	require(t, model.Replace(tmp, filepath.Join(published, "metadata/timestamp.json")))
	t.Logf("verified Orchard %d snapshot %d and payload sha256=%s", build, version, hex.EncodeToString(payload.Hashes["sha256"]))
}

// TestExportMacHandoff assembles the public artifact without launching a game.
// It consumes sealed, stapled applications and the disposable test repository.
func TestExportMacHandoff(t *testing.T) {
	dir, id := workspace(t)
	exportHandoff(t, dir, filepath.Join(dir, "handoff"), id)
}

func exportHandoff(t *testing.T, dir, dest string, id macbundle.Identity) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(dir)
	require(t, err)
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refusing to replace a previous handoff")
	}
	temp, err := os.MkdirTemp(filepath.Dir(dest), ".handoff-work-")
	require(t, err)
	defer os.RemoveAll(temp)
	cli := filepath.Join(temp, "gdupdater")
	run(t, "go", "build", "-trimpath", "-o", cli, "../../cmd/gdupdater")
	source := filepath.Join(temp, "source")
	repo := filepath.Join(source, "repo")
	keys := filepath.Join(dir, "keys")
	// Never copy a publisher directory wholesale into an uploadable tree.
	for _, file := range []string{"1.root.json", "1.snapshot.json", "1.targets.json", "timestamp.json"} {
		name := "metadata/" + file
		writePublic(t, repo, name, readPublic(t, filepath.Join(dir, "seed"), name))
	}
	root := readPublic(t, repo, "metadata/1.root.json")
	writePublic(t, source, "root.json", root)
	output := filepath.Join(temp, "public")
	prior := map[int]signedBuild{}
	for _, build := range []int{41, 42, 43} {
		n := strconv.Itoa(build)
		app := filepath.Join(dir, n, "Orchard.app")
		if !bytes.Equal(sealedRoot(t, app, id, build), root) {
			t.Fatal("publisher root differs from app")
		}
		input := filepath.Join(temp, "input-"+n)
		require(t, os.Mkdir(input, 0700))
		run(t, "/usr/bin/ditto", app, filepath.Join(input, "Orchard.app"))
		packages := filepath.Join(temp, "packages-"+n)
		run(t, cli, "package", "--input", input, "--output", packages)
		run(t, cli, "publish", "--repository", repo, "--keys", keys, "--input", packages)
		if build == 41 {
			require(t, os.Rename(filepath.Join(packages, "initial.zip"), filepath.Join(source, "initial.zip")))
		}
		writePublic(t, source, "timestamps/"+n+".json", readPublic(t, repo, "metadata/timestamp.json"))
		advance(t, source, output, root, id, build, prior)
		prior[build].check(t, app, id)
		run(t, cli, "verify", "--repository", filepath.Join(output, "repo"), "--root", filepath.Join(output, "root.json"))
	}
	require(t, unix.RenamexNp(output, dest, unix.RENAME_EXCL))
}
