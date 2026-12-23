// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build (linux || windows) && amd64 && e2e

package tests

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type origin struct {
	*httptest.Server
	ca       string
	mode     atomic.Int32
	requests atomic.Int64
	blocked  atomic.Bool
}

const (
	normal int32 = iota
	offline
	foreign
	corrupt
	slow
)

func localHTTPS(t *testing.T, dir string) *origin {
	t.Helper()
	// A fresh CA and leaf for each test. Only subprocesses in this fixture
	// receive the CA file. The system and user's trust stores are untouched.
	caKey, priv, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, caKey, priv)
	must(t, err)
	o := &origin{ca: filepath.Join(dir, "origin.pem")}
	must(t, os.WriteFile(o.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600))
	leafKey, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	cert := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	leaf, err := x509.CreateCertificate(rand.Reader, cert, ca, leafKey, priv)
	must(t, err)
	primary := http.FileServer(http.Dir(filepath.Join(dir, "repo")))
	other := http.FileServer(http.Dir(filepath.Join(dir, "foreign")))
	o.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.requests.Add(1)
		switch o.mode.Load() {
		case offline:
			http.Error(w, "offline", 503)
			return
		case foreign:
			other.ServeHTTP(w, r)
			return
		case slow:
			if strings.HasSuffix(r.URL.Path, "payload."+archiveSuffix) {
				o.blocked.Store(true)
				select {
				case <-r.Context().Done():
				case <-time.After(20 * time.Second):
				}
				return
			}
		case corrupt:
			if strings.HasSuffix(r.URL.Path, "payload."+archiveSuffix) {
				// Mutate one byte without changing the signed length.
				primary.ServeHTTP(&mutatingWriter{ResponseWriter: w}, r)
				return
			}
		}
		primary.ServeHTTP(w, r)
	}))
	o.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leaf}, PrivateKey: key}}}
	o.StartTLS()
	t.Cleanup(o.Close)
	return o
}

type mutatingWriter struct {
	http.ResponseWriter
	changed bool
}

func (w *mutatingWriter) Write(b []byte) (int, error) {
	if !w.changed && len(b) > 0 {
		b = append([]byte(nil), b...)
		b[0] ^= 1
		w.changed = true
	}
	return w.ResponseWriter.Write(b)
}
