// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build gdupdater_testca && (windows || darwin)

package feed

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
)

// Only the isolated Mac and Windows GUI
// fixture build trusts this single temporary CA. TLS verification stays on.
func init() {
	cert, err := os.ReadFile(os.Getenv("SSL_CERT_FILE"))
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(cert) {
		panic("missing test CA")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	http.DefaultTransport = transport
}
