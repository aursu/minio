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
	"bytes"
	"context"
	"io"
	"net/http"

	"github.com/dustin/go-humanize"
	"github.com/minio/minio/internal/etag"
	"github.com/minio/minio/internal/hash"
)

const (
	// maxRequestDocumentSize bounds the XML or JSON document of a request
	// that has no limit of its own: bucket and object configuration, ACLs,
	// tags, Select and heal requests.
	maxRequestDocumentSize = 4 * humanize.MiByte

	// maxCompleteMultipartUploadSize bounds a CompleteMultipartUpload body:
	// at most globalMaxPartID parts of up to 2 KiB each (number, ETag and
	// every checksum).
	maxCompleteMultipartUploadSize = globalMaxPartID * 2 * humanize.KiByte
)

// readRequestBody reads the whole request body, at most limit bytes, and
// returns it. The payload hash and Content-MD5 readers that authentication
// put over the body compare their sums only when the body is read to its
// end; a decoder stops at the end of its document and never gets there.
// Reading here, before anything parses the body, makes a body its signature
// does not cover an error (fork note 205). A body longer than limit is
// refused, never cut, since a cut body is not read to its end either.
//
// The body is then put back as the verified bytes: a handler that checks a
// permission again later (DeleteObjects, per object) authenticates again,
// and authentication cannot wrap a hash reader that has been read.
func readRequestBody(r *http.Request, limit int64) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	buf, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > limit {
		return nil, hash.SizeTooLarge{Want: limit, Got: int64(len(buf))}
	}
	r.Body = io.NopCloser(bytes.NewReader(buf))
	return buf, nil
}

// checkContentMD5V2 puts a Content-MD5 check over the body of a request
// signed with Signature V2. V2 signs Content-MD5 but, unlike
// isReqAuthenticated for V4, never compared it with the body, so a captured
// V2 request could be replayed with another body (fork note 205).
func checkContentMD5V2(ctx context.Context, r *http.Request) APIErrorCode {
	clientETag, err := etag.FromContentMD5(r.Header)
	if err != nil {
		return ErrInvalidDigest
	}
	if clientETag == nil || r.Body == nil {
		return ErrNone
	}
	reader, err := hash.NewReader(ctx, r.Body, -1, clientETag.String(), "", -1)
	if err != nil {
		return toAPIErrorCode(ctx, err)
	}
	r.Body = reader
	return ErrNone
}
