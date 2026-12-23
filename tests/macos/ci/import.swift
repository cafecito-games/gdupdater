// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Import one PKCS#12 directly into the disposable CI keychain. The signing
// password and decoded certificate never appear in arguments or diagnostics.
import Foundation
import Security

func importIdentity(_ directory: URL, _ destination: String) -> Bool {
    guard let encoded = try? Data(contentsOf: directory.appendingPathComponent("identity.base64")),
          let bytes = Data(base64Encoded: encoded, options: .ignoreUnknownCharacters),
          let passphrase = try? String(contentsOf: directory.appendingPathComponent("password"), encoding: .utf8),
          !passphrase.isEmpty else { return false }

    var keychain: SecKeychain?
    guard SecKeychainOpen(destination, &keychain) == errSecSuccess,
          let keychain else { return false }
    // Equivalent to security import -T /usr/bin/codesign, without putting
    // the PKCS#12 password on the command line.
    var signer: SecTrustedApplication?
    var access: SecAccess?
    guard SecTrustedApplicationCreateFromPath("/usr/bin/codesign", &signer) == errSecSuccess,
          let signer,
          SecAccessCreate("Orchard CI" as CFString, [signer] as CFArray, &access) == errSecSuccess,
          let access else { return false }
    let options: [String: Any] = [
        kSecImportExportPassphrase as String: passphrase,
        kSecImportExportKeychain as String: keychain,
        kSecImportExportAccess as String: access,
    ]
    var items: CFArray?
    let status = SecPKCS12Import(bytes as CFData, options as CFDictionary, &items)
    guard status == errSecSuccess, let items else { return false }
    return CFArrayGetCount(items) == 1
}

guard CommandLine.arguments.count == 3,
      importIdentity(URL(fileURLWithPath: CommandLine.arguments[1]), CommandLine.arguments[2]) else {
    FileHandle.standardError.write(Data("Cannot import the dedicated Developer ID identity.\n".utf8))
    exit(1)
}
