// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Use the signer selected by WinVerifyTrust, never a certificate selected
// from the unverified PKCS#7 bag or a display-name string.
func verifyPublisher(path, publisher string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(absolute)
	if err != nil {
		return err
	}
	file := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: name}
	trust := windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		UnionChoice:                     windows.WTD_CHOICE_FILE,
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
		RevocationChecks:                windows.WTD_REVOKE_WHOLECHAIN,
		ProvFlags:                       windows.WTD_REVOCATION_CHECK_CHAIN_EXCLUDE_ROOT | windows.WTD_DISABLE_MD2_MD4,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
	}
	err = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &trust)
	defer func() {
		trust.StateAction = windows.WTD_STATEACTION_CLOSE
		windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &trust)
	}()
	if err != nil {
		return fmt.Errorf("Authenticode verification of %s: %w", filepath.Base(path), err)
	}
	digest, err := signingCertificate(trust.StateData)
	if err != nil {
		return err
	}
	if digest != publisher {
		return errors.New("unexpected Authenticode publisher")
	}
	return nil
}

func signingCertificate(state windows.Handle) (string, error) {
	dll := windows.NewLazySystemDLL("wintrust.dll")
	data := dll.NewProc("WTHelperProvDataFromStateData")
	signer := dll.NewProc("WTHelperGetProvSignerFromChain")
	certificate := dll.NewProc("WTHelperGetProvCertFromChain")
	for _, proc := range []*windows.LazyProc{data, signer, certificate} {
		if err := proc.Find(); err != nil {
			return "", err
		}
	}
	provider, _, _ := data.Call(uintptr(state))
	if provider == 0 {
		return "", errors.New("missing WinTrust provider")
	}
	primary, _, _ := signer.Call(provider, 0, 0, 0)
	if primary == 0 {
		return "", errors.New("missing Authenticode signer")
	}
	leaf, _, _ := certificate.Call(primary, 0)
	if leaf == 0 {
		return "", errors.New("missing Authenticode certificate")
	}
	// Copy the fixed prefix of our own CRYPT_PROVIDER_CERT while the
	// WinTrust state is alive, without converting a uintptr to a Go pointer.
	var cert struct {
		Size    uint32
		Context *windows.CertContext
	}
	if err := windows.ReadProcessMemory(windows.CurrentProcess(), leaf, (*byte)(unsafe.Pointer(&cert)), unsafe.Sizeof(cert), nil); err != nil {
		return "", err
	}
	c := cert.Context
	if uintptr(cert.Size) < unsafe.Sizeof(cert) || c == nil || c.EncodedCert == nil || c.Length == 0 || c.Length > 1<<20 {
		return "", errors.New("invalid Authenticode certificate")
	}
	sum := sha256.Sum256(unsafe.Slice(c.EncodedCert, c.Length))
	return hex.EncodeToString(sum[:]), nil
}
