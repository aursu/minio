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

package cmd

import (
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// Keys of the Console sessions and of the SSO login state (CVE-2026-113466).
// The deployment ID is sent to every client as HostID in error responses, so
// it is public and cannot be a key input on its own. The keys derive from
// the root credentials, which only the operator knows, through Argon2id
// (a guess costs 64 MiB and about 100 ms) and HKDF (one key per purpose).
// With the default credentials the keys are public again; the server warns
// about it at start.
const (
	consoleKeySaltPrefix   = "minio-console-v1|"
	consoleArgonTime       = 3
	consoleArgonMemoryKiB  = 64 * 1024
	consoleArgonThreads    = 4
	consoleKeyLen          = 32
	consoleInfoPassphrase  = "minio-console-session-passphrase-v1"
	consoleInfoSalt        = "minio-console-session-salt-v1"
	consoleInfoStatePrefix = "minio-console-sso-state-v1|"
)

var (
	errConsoleKeyNoDeploymentID = errors.New("console keys: deployment ID is not known yet")
	errConsoleKeyNoSecret       = errors.New("console keys: root secret key is empty")
)

// consoleMasterCache holds the last master key. The id is a hash of the
// inputs, so the raw secret is not stored a second time.
var consoleMasterCache struct {
	sync.Mutex
	id     [sha256.Size]byte
	master []byte
}

// consoleMasterKey returns the Argon2id master key of the root credentials
// and the deployment ID. It runs Argon2 once per distinct input.
func consoleMasterKey(accessKey, secretKey, deploymentID string) ([]byte, error) {
	if deploymentID == "" {
		return nil, errConsoleKeyNoDeploymentID
	}
	if secretKey == "" {
		return nil, errConsoleKeyNoSecret
	}
	id := sha256.Sum256([]byte(strconv.Itoa(len(accessKey)) + ":" + accessKey + strconv.Itoa(len(secretKey)) + ":" + secretKey + deploymentID))

	consoleMasterCache.Lock()
	defer consoleMasterCache.Unlock()
	if consoleMasterCache.master != nil && consoleMasterCache.id == id {
		return consoleMasterCache.master, nil
	}
	password := append(append([]byte(accessKey), 0), secretKey...)
	master := argon2.IDKey(password, []byte(consoleKeySaltPrefix+deploymentID), consoleArgonTime, consoleArgonMemoryKiB, consoleArgonThreads, consoleKeyLen)
	consoleMasterCache.id, consoleMasterCache.master = id, master
	return master, nil
}

func consoleHKDF(secret []byte, deploymentID, info string) (string, error) {
	k, err := hkdf.Key(sha256.New, secret, []byte(deploymentID), info, consoleKeyLen)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(k), nil
}

// consoleSessionKeys returns the passphrase and the salt of the Console
// session token key for the given root credentials and deployment.
func consoleSessionKeys(accessKey, secretKey, deploymentID string) (passphrase, salt string, err error) {
	master, err := consoleMasterKey(accessKey, secretKey, deploymentID)
	if err != nil {
		return "", "", err
	}
	if passphrase, err = consoleHKDF(master, deploymentID, consoleInfoPassphrase); err != nil {
		return "", "", err
	}
	if salt, err = consoleHKDF(master, deploymentID, consoleInfoSalt); err != nil {
		return "", "", err
	}
	return passphrase, salt, nil
}

// consoleStateKey returns the passphrase of the SSO state HMAC of one
// OpenID provider. Provider name and client ID are length-prefixed, so
// their bytes cannot shift into each other.
func consoleStateKey(accessKey, secretKey, deploymentID, provider, clientID, clientSecret string) (string, error) {
	master, err := consoleMasterKey(accessKey, secretKey, deploymentID)
	if err != nil {
		return "", err
	}
	secret := append(append([]byte{}, master...), clientSecret...)
	info := consoleInfoStatePrefix + strconv.Itoa(len(provider)) + ":" + provider + "|" + strconv.Itoa(len(clientID)) + ":" + clientID
	return consoleHKDF(secret, deploymentID, info)
}

// envWithoutConsoleKeys returns env without the Console session key
// variables. A restarted server derives them again; the process image that
// replaces this one must not inherit them.
func envWithoutConsoleKeys(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "CONSOLE_PBKDF_PASSPHRASE=") || strings.HasPrefix(kv, "CONSOLE_PBKDF_SALT=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// restartEnviron is the environment of the restarted process.
func restartEnviron() []string {
	return envWithoutConsoleKeys(os.Environ())
}
