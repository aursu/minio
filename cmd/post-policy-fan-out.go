// Copyright (c) 2015-2023 MinIO, Inc.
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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/tags"
	"github.com/minio/minio/internal/crypto"
	"github.com/minio/minio/internal/hash"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/minio/internal/kms"
	"golang.org/x/net/http/httpguts"
)

// maxFanOutEntries bounds the entries of one fan-out request (note 106).
// Each entry is an upload of the same data; the list's bytes alone (about
// 20 MiB) allowed some 1.7 million of them.
const maxFanOutEntries = 10000

// parseFanOutList decodes the entries of an x-minio-fanout-list, at most
// maxFanOutEntries, and checks each entry's metadata (fanOutMetadata). It
// runs after the signature and the signer's fan-out permission for the
// form's key are checked: decoded entries take several times the list's
// bytes, and one entry's metadata map can take the whole list.
//
// The list is decoded to its end: a list with no entry is refused, so that
// a request with a fan-out list is never taken for a plain upload, whose
// key needs s3:PutObject (note 113).
func parseFanOutList(list string) ([]minio.PutObjectFanOutEntry, APIError) {
	var entries []minio.PutObjectFanOutEntry
	dec := json.NewDecoder(strings.NewReader(list))
	for {
		var e minio.PutObjectFanOutEntry
		err := dec.Decode(&e)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			apiErr := errorCodes.ToAPIErr(ErrMalformedPOSTRequest)
			apiErr.Description = fmt.Sprintf("%s (%v)", apiErr.Description, err)
			return nil, apiErr
		}
		if len(entries) == maxFanOutEntries {
			apiErr := errorCodes.ToAPIErr(ErrMalformedPOSTRequest)
			apiErr.Description = fmt.Sprintf("%s (more than %d fan-out entries)", apiErr.Description, maxFanOutEntries)
			return nil, apiErr
		}
		// As the form's key (fork note 215). A key ending in "/" has only the
		// null version, which fan-out does not write (fork note 229).
		if containsDirSuffix(e.Key) || strings.HasSuffix(e.Key, SlashSeparator) {
			apiErr := errorCodes.ToAPIErr(ErrInvalidObjectName)
			apiErr.Description = fmt.Sprintf("%s (fan-out key %q)", apiErr.Description, fanOutErrorKey(e.Key))
			return nil, apiErr
		}
		stored, refused, ok := fanOutMetadata(e.UserMetadata)
		if !ok {
			apiErr := errorCodes.ToAPIErr(ErrUnsupportedMetadata)
			apiErr.Description = fmt.Sprintf("%s (fan-out metadata key %q)", apiErr.Description, fanOutErrorKey(refused))
			return nil, apiErr
		}
		e.UserMetadata = stored
		entries = append(entries, e)
	}
	if len(entries) == 0 {
		apiErr := errorCodes.ToAPIErr(ErrMalformedPOSTRequest)
		apiErr.Description = fmt.Sprintf("%s (no fan-out entries)", apiErr.Description)
		return nil, apiErr
	}
	return entries, APIError{}
}

type fanOutOptions struct {
	Kind     crypto.Type
	KeyID    string
	Key      []byte
	KmsCtx   kms.Context
	Checksum *hash.Checksum
	MD5Hex   string
	// Retention is the object-lock metadata of the bucket's default
	// retention, set on every entry (postPolicyDefaultRetention).
	Retention map[string]string
}

// fanOutMetadataHeaders are the headers besides user metadata that a
// fan-out entry may set: the entity headers a plain POST stores from its
// form (supportedHeaders), without the x-amz- ones, which a plain PUT
// checks on their own.
var fanOutMetadataHeaders = []string{
	"content-type",
	"cache-control",
	"content-language",
	"content-encoding",
	"content-disposition",
	"expires",
}

// fanOutMetadata returns the metadata of a fan-out entry as the server
// stores it, or, with ok false, the first key in sorted order that the entry
// may not set. User metadata ("x-amz-meta-", "x-minio-meta-", compared
// without case) is kept as given; the headers of fanOutMetadataHeaders are
// stored under their lower-case names, as extractMetadataFromMime stores
// them; every other key is refused. So are a user metadata key without a
// name after its prefix, a key that is not a valid header field name (GET
// and HEAD could not send it back), and a key that differs from another
// only in case (a plain request cannot send both; stored, GET and HEAD
// would return either value).
//
// fanOutPutObject stores what this returns as the object's metadata. The
// server reads "x-minio-internal-*" (encryption, compression, archive index)
// and "x-amz-object-lock-*" (retention, legal hold) from there as its own
// state, and GET and HEAD send every key without such a prefix back as a
// response header (setObjectHeaders): a plain PUT never stores either kind
// from a client.
func fanOutMetadata(metadata map[string]string) (stored map[string]string, refused string, ok bool) {
	if len(metadata) == 0 {
		return nil, "", true
	}
	stored = make(map[string]string, len(metadata))
	seen := make(map[string]struct{}, len(metadata))
	for _, k := range slices.Sorted(maps.Keys(metadata)) {
		h := strings.ToLower(k)
		if _, twin := seen[h]; twin || !httpguts.ValidHeaderFieldName(k) {
			return nil, k, false
		}
		seen[h] = struct{}{}
		if strings.HasPrefix(h, "x-amz-meta-") || strings.HasPrefix(h, "x-minio-meta-") {
			if h == "x-amz-meta-" || h == "x-minio-meta-" {
				return nil, k, false
			}
			stored[k] = metadata[k]
			continue
		}
		if !slices.Contains(fanOutMetadataHeaders, h) {
			return nil, k, false
		}
		stored[h] = metadata[k]
	}
	return stored, "", true
}

// checkPostPolicyEntry checks a fan-out entry's own settings against the
// signed policy's conditions on the form fields they stand for. An entry
// stores its metadata and tags, not the form's, so a condition on such a
// field must hold for the entry's value, as checkPostPolicyKey holds the
// entry's key to $key (fork note 184). A setting the entry does not give is
// checked as empty, as a form without the field is. stored is the entry's
// metadata as fanOutMetadata returns it.
//
// What the entry gives must also be named by a condition, as each field of a
// form must: a policy that names none of the entry's metadata keys or its
// tags does not let it store them (fork note 216).
func checkPostPolicyEntry(postPolicyForm PostPolicyForm, stored map[string]string, entryTags *tags.Tags) error {
	values := make(map[string]string, len(stored))
	for k, v := range stored {
		values[http.CanonicalHeaderKey(k)] = v
	}
	named := make(map[string]struct{}, len(postPolicyForm.Conditions.Policies))
	for _, cond := range postPolicyForm.Conditions.Policies {
		named[http.CanonicalHeaderKey(strings.TrimPrefix(cond.Key, "$"))] = struct{}{}
	}
	unnamed := make([]string, 0, len(values)+1)
	for name := range values {
		if _, ok := named[name]; !ok {
			unnamed = append(unnamed, name)
		}
	}
	if _, ok := named["Tagging"]; !ok && entryTags != nil && entryTags.Count() > 0 {
		unnamed = append(unnamed, "Tagging")
	}
	if len(unnamed) > 0 {
		slices.Sort(unnamed)
		return fmt.Errorf("Each form field that you specify in a form must appear in the list of policy conditions. %q of a fan-out entry not specified in the policy.", strings.Join(unnamed, ", "))
	}
	for _, cond := range postPolicyForm.Conditions.Policies {
		name := http.CanonicalHeaderKey(strings.TrimPrefix(cond.Key, "$"))
		failed := false
		switch {
		case name == "Tagging":
			// Only "eq" (startsWithConds); compared as tag sets, since the
			// entry gives a map and the form an XML document.
			want, err := tags.ParseObjectXML(strings.NewReader(cond.Value))
			failed = err != nil || want.String() != entryTags.String()
		case fanOutEntryField(name):
			failed = !checkPolicyCond(cond.Operator, values[name], cond.Value)
		}
		if failed {
			return fmt.Errorf("Invalid according to Policy: Policy Condition failed: [%s, %s, %s]", cond.Operator, cond.Key, cond.Value)
		}
	}
	return nil
}

// fanOutEntryField reports whether a form field (canonical name) is one an
// entry gives for its own object: an entity header of fanOutMetadataHeaders
// or user metadata.
func fanOutEntryField(name string) bool {
	h := strings.ToLower(name)
	return slices.Contains(fanOutMetadataHeaders, h) ||
		strings.HasPrefix(h, "x-amz-meta-") || strings.HasPrefix(h, "x-minio-meta-")
}

// fanOutErrorKey shortens a key named in an error description: the key comes
// from the request and may take most of the list.
func fanOutErrorKey(k string) string {
	const maxLen = 64
	if len(k) > maxLen {
		return k[:maxLen] + "..."
	}
	return k
}

// fanOutPutObject takes an input source reader and fans out multiple PUT operations
// based on the incoming fan-out request, a context cancellation by the caller
// would ensure all fan-out operations are canceled.
func fanOutPutObject(ctx context.Context, bucket string, objectAPI ObjectLayer, fanOutEntries []minio.PutObjectFanOutEntry, fanOutBuf []byte, opts fanOutOptions) ([]ObjectInfo, []error) {
	errs := make([]error, len(fanOutEntries))
	objInfos := make([]ObjectInfo, len(fanOutEntries))

	var wg sync.WaitGroup
	for i, req := range fanOutEntries {
		wg.Add(1)
		go func(idx int, req minio.PutObjectFanOutEntry) {
			defer wg.Done()

			objInfos[idx] = ObjectInfo{Name: req.Key}

			hopts := hash.Options{
				Size:       int64(len(fanOutBuf)),
				MD5Hex:     opts.MD5Hex,
				SHA256Hex:  "",
				ActualSize: -1,
				DisableMD5: true,
			}
			hr, err := hash.NewReaderWithOpts(ctx, bytes.NewReader(fanOutBuf), hopts)
			if err != nil {
				errs[idx] = err
				return
			}

			reader := NewPutObjReader(hr)
			defer func() {
				if err := reader.Close(); err != nil {
					errs[idx] = err
				}
				if err := hr.Close(); err != nil {
					errs[idx] = err
				}
			}()

			userDefined := make(map[string]string, len(req.UserMetadata)+len(opts.Retention))
			maps.Copy(userDefined, req.UserMetadata)
			maps.Copy(userDefined, opts.Retention)

			tgs, err := tags.NewTags(req.UserTags, true)
			if err != nil {
				errs[idx] = err
				return
			}

			userDefined[xhttp.AmzObjectTagging] = tgs.String()

			if opts.Kind != nil {
				encrd, objectEncryptionKey, err := newEncryptReader(ctx, hr, opts.Kind, opts.KeyID, opts.Key, bucket, req.Key, userDefined, opts.KmsCtx)
				if err != nil {
					errs[idx] = err
					return
				}

				// do not try to verify encrypted content/
				hr, err = hash.NewReader(ctx, encrd, -1, "", "", -1)
				if err != nil {
					errs[idx] = err
					return
				}

				reader, err = reader.WithEncryption(hr, &objectEncryptionKey)
				if err != nil {
					errs[idx] = err
					return
				}
			}

			objInfo, err := objectAPI.PutObject(ctx, bucket, req.Key, reader, ObjectOptions{
				Versioned:        globalBucketVersioningSys.PrefixEnabled(bucket, req.Key),
				VersionSuspended: globalBucketVersioningSys.PrefixSuspended(bucket, req.Key),
				UserDefined:      userDefined,
			})
			if err != nil {
				errs[idx] = err
				return
			}
			objInfos[idx] = objInfo
		}(i, req)
	}
	wg.Wait()

	return objInfos, errs
}
