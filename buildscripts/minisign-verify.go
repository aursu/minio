//go:build ignore
// +build ignore

// Copyright (c) 2015-2026 MinIO, Inc.
//
// This file is part of MinIO Object Storage stack
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>.

// minisign-verify checks a downloaded release file against its minisign
// signature, for the build scripts (fork/notes/226-kes-signed-release.md).
//
// Usage: go run buildscripts/minisign-verify.go <public-key> <file> <signature-file> <trusted-comment>
//
// It exits 0 only when the signature is valid for the key and its signed
// trusted comment is exactly <trusted-comment> ("<asset> <release tag>" for
// the fork's releases), so a signed file of another asset or release is
// refused, as the server's own update check does (cmd/update-security.go).
package main

import (
	"fmt"
	"os"
	"strings"

	"aead.dev/minisign"
)

func main() {
	if len(os.Args) != 5 {
		fail("usage: minisign-verify <public-key> <file> <signature-file> <trusted-comment>")
	}
	var pk minisign.PublicKey
	if err := pk.UnmarshalText([]byte(strings.TrimSpace(os.Args[1]))); err != nil {
		fail("invalid public key: %v", err)
	}
	data, err := os.ReadFile(os.Args[2])
	if err != nil {
		fail("%v", err)
	}
	sigText, err := os.ReadFile(os.Args[3])
	if err != nil {
		fail("%v", err)
	}
	var sig minisign.Signature
	if err := sig.UnmarshalText(sigText); err != nil {
		fail("malformed signature %s: %v", os.Args[3], err)
	}
	if !minisign.Verify(pk, data, sigText) {
		fail("signature verification failed for %s", os.Args[2])
	}
	if sig.TrustedComment != os.Args[4] {
		fail("%s is signed as %q, want %q", os.Args[2], sig.TrustedComment, os.Args[4])
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "minisign-verify: "+format+"\n", args...)
	os.Exit(1)
}
