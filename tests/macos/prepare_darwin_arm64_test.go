// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build macsigned

package macos_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/macbundle"
)

const (
	orchardID     = "org.example.gdupdater.SignedOrchard"
	listenAddress = "127.0.0.1:45141"
	feedURL       = "https://" + listenAddress + "/"
)

var fruit = map[int]string{41: "apple", 42: "pear", 43: "crash"}

func workspace(t *testing.T) (string, macbundle.Identity) {
	t.Helper()
	dir := os.Getenv("GDUPDATER_MAC_ORCHARD")
	id := macbundle.Identity{BundleID: orchardID, TeamID: os.Getenv("GDUPDATER_TEAM_ID")}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !regexp.MustCompile(`^[A-Z0-9]{10}$`).MatchString(id.TeamID) {
		t.Fatal("set GDUPDATER_MAC_ORCHARD to a private absolute path and GDUPDATER_TEAM_ID to the expected Developer ID team")
	}
	return dir, id
}

// Pin a fresh loopback certificate only in binaries built with the fixture
// tag. No keychain changes, persistent test CA or disabled TLS verification.
func loopbackCertificate(t *testing.T, path string) tls.Certificate {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	require(t, err)
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	require(t, err)
	require(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600))
	t.Setenv("SSL_CERT_FILE", path)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// TestPrepareMacOrchard stops at three unsealed exports. Signing, stapling
// and delivery through the browser are separate publisher-controlled steps.
func TestPrepareMacOrchard(t *testing.T) {
	dir, id := workspace(t)
	require(t, os.Mkdir(dir, 0700))
	work, err := filepath.EvalSymlinks(t.TempDir())
	require(t, err)
	project := filepath.Join(work, "project")
	require(t, os.Mkdir(project, 0700))
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		require(t, err)
		return string(b)
	}
	write := func(name, data string) {
		t.Helper()
		require(t, os.WriteFile(filepath.Join(project, name), []byte(data), 0600))
	}
	for _, name := range []string{"icon.png", "orchard.gd", "orchard.gd.uid", "orchard.tscn"} {
		write(name, read("../../examples/game/"+name))
	}
	for _, suffix := range []string{".gd", ".gd.uid"} {
		write("orchard_driver"+suffix, read("../orchard_driver"+suffix))
		write("orchard_environment"+suffix, read("fixture/orchard_environment"+suffix))
	}
	require(t, os.CopyFS(filepath.Join(project, "addons/gdupdater"), os.DirFS("../../addons/gdupdater")))
	require(t, os.CopyFS(filepath.Join(project, ".gdkit"), os.DirFS("../../examples/game/.gdkit")))
	cfg := read("../../examples/game/project.godot")
	cfg = strings.Replace(cfg, "[application]", "[application]\nconfig/use_custom_user_dir=true\nconfig/custom_user_dir_name=\""+orchardID+"\"", 1)
	cfg = strings.Replace(cfg, "[autoload]", "[autoload]\nFixtureEnvironment=\"*res://orchard_environment.gd\"", 1)
	write("project.godot", cfg)
	preset := strings.ReplaceAll(read("../../examples/game/export_presets.cfg"), "org.example.orchard", orchardID)
	if template := os.Getenv("GDUPDATER_MAC_TEMPLATE"); template != "" {
		if !filepath.IsAbs(template) {
			t.Fatal("GDUPDATER_MAC_TEMPLATE must be an absolute path to stock macos.zip")
		}
		if info, err := os.Stat(template); err != nil || !info.Mode().IsRegular() {
			t.Fatal("missing stock macos.zip")
		}
		preset = strings.Replace(preset, "[preset.2.options]", "[preset.2.options]\ncustom_template/release="+strconv.Quote(template), 1)
	}
	extension := read("../extension/orchard.gdextension")
	write("orchard.gdextension", strings.Replace(extension, "macos.arm64=", "macos=", 1))
	source, err := filepath.Abs("../extension/orchard.c")
	require(t, err)
	bin := filepath.Join(work, "bin")
	run(t, "go", "build", "-trimpath", "-tags=gdupdater_testca", "-o", bin+"/", "../../cmd/gdupdater", "../../cmd/gdupdater-agent")
	cli := filepath.Join(bin, "gdupdater")
	godot := os.Getenv("GODOT")
	if godot == "" {
		godot = "godot"
	}
	if !strings.HasPrefix(string(run(t, godot, "--version")), "4.7.2.stable.official.") {
		t.Fatal("use stock Godot 4.7.2 and its matching macOS template")
	}
	for _, check := range []string{"license", "format", "lint", "uid", "scene", "arch"} {
		run(t, "gdkit", check, "check", project)
	}
	config := filepath.Join(work, "orchard.toml")
	require(t, os.WriteFile(config, []byte(fmt.Sprintf(`game_id = %q
name = "Orchard"
[channels.stable]
feed = %q
[targets.macos-arm64]
publisher = %q
`, orchardID, feedURL, id.TeamID)), 0600))
	loopbackCertificate(t, filepath.Join(work, "origin.pem"))
	keys := filepath.Join(dir, "keys")
	run(t, cli, "init", "--repository", filepath.Join(dir, "seed"), "--keys", keys)
	t.Chdir(work)
	godotRun := func(args ...string) {
		t.Helper()
		if out := run(t, godot, append([]string{"--headless"}, args...)...); bytes.Contains(out, []byte("ERROR:")) {
			t.Fatalf("Godot export diagnostic: %s", out)
		}
	}
	godotRun("--dump-gdextension-interface")
	for _, build := range []int{41, 42, 43} {
		n := strconv.Itoa(build)
		write("fruit.txt", fruit[build]+"\n")
		write("export_presets.cfg", strings.Replace(preset, `application/version="41"`, `application/version="`+n+`"`, 1))
		run(t, "/usr/bin/xcrun", "clang", "-dynamiclib", "-arch", "arm64", "-arch", "x86_64", "-std=c11", "-O2", "-I"+work,
			"-DORCHARD_BUILD="+n, "-o", filepath.Join(project, "orchard_native.dylib"), source)
		godotRun("--path", project, "--import")
		input := filepath.Join(work, "export-"+n)
		require(t, os.Mkdir(input, 0700))
		app := filepath.Join(input, "Orchard.app")
		godotRun("--path", project, "--export-release", "macOS", app)
		executable := filepath.Join(app, "Contents/MacOS/Orchard")
		run(t, "/usr/bin/lipo", executable, "-thin", "arm64", "-output", executable+".arm64")
		require(t, os.Rename(executable+".arm64", executable))
		_, err := os.Stat(filepath.Join(app, "Contents/Frameworks/orchard_native.dylib"))
		require(t, err)
		run(t, cli, "prepare", "--config", config, "--target", "macos-arm64", "--channel", "stable", "--build", n,
			"--version", "0.6.0", "--root", filepath.Join(keys, "root.json"), "--input", input, "--output", filepath.Join(dir, n))
		t.Logf("prepared unsealed Orchard %s with native build %s", n, n)
	}
}
