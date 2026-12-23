// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build e2e

package bundle

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// Use an existing, embedded Authenticode signature on a trusted host tool.
// No keys, fabricated certificates, root store changes or unsigned fallback.
func TestAuthenticodePublisher(t *testing.T) {
	script := `
$paths = @((Get-Process -Id $PID).Path, (Get-Command node.exe -ErrorAction SilentlyContinue).Source,
  "$env:ProgramFiles\Microsoft\Edge\Application\msedge.exe",
  "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe")
foreach ($path in $paths) {
  if (!$path -or !(Test-Path -LiteralPath $path)) { continue }
  $sig = Get-AuthenticodeSignature -LiteralPath $path
  if ($sig.Status -ne 'Valid' -or $sig.SignatureType -ne 'Authenticode') { continue }
  $hash = $sig.SignerCertificate.GetCertHashString([Security.Cryptography.HashAlgorithmName]::SHA256)
  @{ Path=$path; Pin=$hash.ToLowerInvariant() } | ConvertTo-Json -Compress
}`
	cmd := exec.CommandContext(t.Context(), "pwsh.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	for line := range bytes.Lines(out) {
		var signed struct{ Path, Pin string }
		if err := json.Unmarshal(line, &signed); err != nil {
			t.Fatal(err)
		}
		if err := verifyPublisher(signed.Path, signed.Pin); err != nil {
			t.Logf("system verification unavailable: %v", err)
			continue
		}
		if err := verifyPublisher(signed.Path, strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "unexpected Authenticode publisher") {
			t.Fatalf("wrong publisher not rejected: %v", err)
		}
		return
	}
	t.Fatal("no embedded Authenticode signature verified on native Windows host")
}
