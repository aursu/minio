/// Copyright (c) 2015-2021 MinIO, Inc.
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

// Helpers of TestIdentityProviderChecks: requests, probe rows, users,
// STS calls (fork note 135). Written for the independent review of the
// code scan; a row's verdict is OK, BYPASS (the server did what the
// policy forbids) or BROKEN (it refused what the policy allows).

package cmd

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/minio/madmin-go/v3"
	minio "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/signer"
)

type scEnv struct {
	s    *TestSuiteIAM
	c    *check
	t    *testing.T
	rows []string
}

type scReq struct {
	method, path, rawQuery string
	headers                map[string][]string
	body                   []byte
	accessKey, secretKey   string // empty: anonymous
	sessionToken           string
	sts                    bool // sign for service "sts"
}

func (e *scEnv) do(p scReq) (int, string, http.Header) {
	target := e.s.endPoint + p.path
	if p.rawQuery != "" {
		target += "?" + p.rawQuery
	}
	req, err := http.NewRequest(p.method, target, bytes.NewReader(p.body))
	if err != nil {
		e.c.Fatalf("request %s: %v", target, err)
	}
	for k, vs := range p.headers {
		req.Header[k] = append([]string(nil), vs...)
	}
	if p.accessKey != "" {
		sum := sha256.Sum256(p.body)
		req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(sum[:]))
		if p.sts {
			req = signer.SignV4STS(*req, p.accessKey, p.secretKey, "us-east-1")
		} else {
			req = signer.SignV4(*req, p.accessKey, p.secretKey, p.sessionToken, "us-east-1")
		}
	}
	resp, err := e.s.TestSuiteCommon.client.Do(req)
	if err != nil {
		e.c.Fatalf("do %s: %v", target, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), resp.Header
}

func scCode(body string) string {
	if i := strings.Index(body, "<Code>"); i >= 0 {
		if j := strings.Index(body[i:], "</Code>"); j > 0 {
			code := body[i+6 : i+j]
			if code != "AccessDenied" {
				if k := strings.Index(body, "<Message>"); k >= 0 {
					if l := strings.Index(body[k:], "</Message>"); l > 0 {
						msg := body[k+9 : k+l]
						if len(msg) > 110 {
							msg = msg[:110]
						}
						code += ": " + msg
					}
				}
			}
			return code
		}
	}
	if i := strings.Index(body, `"Code":"`); i >= 0 {
		if j := strings.Index(body[i+8:], `"`); j > 0 {
			return body[i+8 : i+8+j]
		}
	}
	return ""
}

func (e *scEnv) line(id, what, want string, code int, verdict, detail string) {
	l := fmt.Sprintf("PROBE %-4s | %-110s | want %-5s | got %d | %-6s", id, what, want, code, verdict)
	if detail != "" {
		l += " | " + detail
	}
	e.rows = append(e.rows, l)
}

func (e *scEnv) info(id, what, detail string) {
	e.rows = append(e.rows, fmt.Sprintf("PROBE %-4s | %-110s | INFO | %s", id, what, detail))
}

// probe: wantDenied says what the policy or rule under test asks for.
func (e *scEnv) probe(id, what string, wantDenied bool, p scReq) (int, string, http.Header) {
	code, body, hdr := e.do(p)
	want, verdict := "allow", "OK"
	if wantDenied {
		want = "deny"
		if code/100 == 2 {
			verdict = "BYPASS"
		}
	} else if code/100 != 2 {
		verdict = "BROKEN"
	}
	detail := ""
	if code/100 != 2 {
		detail = scCode(body)
	}
	e.line(id, what, want, code, verdict, detail)
	return code, body, hdr
}

func (e *scEnv) put(bucket, object string, content []byte, opts minio.PutObjectOptions) minio.UploadInfo {
	ui, err := e.s.client.PutObject(context.Background(), bucket, object, bytes.NewReader(content), int64(len(content)), opts)
	if err != nil {
		e.c.Fatalf("put %s: %v", object, err)
	}
	return ui
}

func (e *scEnv) policy(ctx context.Context, policyName, policyJSON string) {
	if err := e.s.adm.AddCannedPolicy(ctx, policyName, []byte(policyJSON)); err != nil {
		e.c.Fatalf("policy %s: %v", policyName, err)
	}
}

func (e *scEnv) user(ctx context.Context, name, secret, policyName, policyJSON string) {
	if policyJSON != "" {
		e.policy(ctx, policyName, policyJSON)
	}
	if err := e.s.adm.SetUser(ctx, name, secret, madmin.AccountEnabled); err != nil {
		e.c.Fatalf("user %s: %v", name, err)
	}
	if policyName != "" {
		if _, err := e.s.adm.AttachPolicy(ctx, madmin.PolicyAssociationReq{Policies: []string{policyName}, User: name}); err != nil {
			e.c.Fatalf("attach %s: %v", name, err)
		}
	}
}

func scHdr(kv ...string) map[string][]string {
	m := map[string][]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = append(m[kv[i]], kv[i+1])
	}
	return m
}

func scMD5(body []byte) string {
	sum := md5.Sum(body)
	return base64.StdEncoding.EncodeToString(sum[:])
}

type scCreds struct{ ak, sk, token string }

var scCredRe = regexp.MustCompile(`(?s)<AccessKeyId>([^<]+)</AccessKeyId>.*<SecretAccessKey>([^<]+)</SecretAccessKey>.*<SessionToken>([^<]+)</SessionToken>`)

func scParseCreds(body string) (scCreds, bool) {
	m := scCredRe.FindStringSubmatch(body)
	if m == nil {
		// The order of the fields is not fixed.
		get := func(tag string) string {
			r := regexp.MustCompile(`<` + tag + `>([^<]+)</` + tag + `>`).FindStringSubmatch(body)
			if r == nil {
				return ""
			}
			return r[1]
		}
		c := scCreds{get("AccessKeyId"), get("SecretAccessKey"), get("SessionToken")}
		return c, c.ak != "" && c.sk != "" && c.token != ""
	}
	return scCreds{m[1], m[2], m[3]}, true
}

// assumeRole: STS AssumeRole signed by an internal user.
func (e *scEnv) assumeRole(ak, sk string, extra url.Values) (int, string, scCreds, bool) {
	form := url.Values{"Action": {"AssumeRole"}, "Version": {"2011-06-15"}}
	for k, v := range extra {
		form[k] = v
	}
	code, body, _ := e.do(scReq{
		method: "POST", path: "/", body: []byte(form.Encode()),
		headers:   scHdr("Content-Type", "application/x-www-form-urlencoded"),
		accessKey: ak, secretKey: sk, sts: true,
	})
	cr, ok := scParseCreds(body)
	return code, body, cr, ok
}

// stsForm: an unsigned STS request (web identity, client grants).
func (e *scEnv) stsForm(form url.Values) (int, string, scCreds, bool) {
	form.Set("Version", "2011-06-15")
	code, body, _ := e.do(scReq{
		method: "POST", path: "/", body: []byte(form.Encode()),
		headers: scHdr("Content-Type", "application/x-www-form-urlencoded"),
	})
	cr, ok := scParseCreds(body)
	return code, body, cr, ok
}

func (c scCreds) req(method, path, rawQuery string, headers map[string][]string, body []byte) scReq {
	return scReq{method: method, path: path, rawQuery: rawQuery, headers: headers, body: body, accessKey: c.ak, secretKey: c.sk, sessionToken: c.token}
}

// postPolicy sends a browser-style POST upload. conds are the policy's
// conditions besides the signature fields, fields the form fields besides
// them (in order), file the content.
func (e *scEnv) postPolicy(bucket, ak, sk string, conds [][]string, fields [][2]string, file []byte) (int, string) {
	now := time.Now().UTC()
	date := now.Format("20060102T150405Z")
	cred := fmt.Sprintf("%s/%s/us-east-1/s3/aws4_request", ak, now.Format("20060102"))
	var cb strings.Builder
	for _, c := range conds {
		fmt.Fprintf(&cb, `["%s","%s","%s"],`, c[0], c[1], c[2])
	}
	policyJSON := fmt.Sprintf(`{"expiration":"%s","conditions":[%s["eq","$x-amz-algorithm","AWS4-HMAC-SHA256"],["eq","$x-amz-date","%s"],["eq","$x-amz-credential","%s"]]}`,
		now.Add(10*time.Minute).Format("2006-01-02T15:04:05.000Z"), cb.String(), date, cred)
	policyB64 := base64.StdEncoding.EncodeToString([]byte(policyJSON))
	signature := getSignature(getSigningKey(sk, now, "us-east-1", serviceS3), policyB64)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, f := range fields {
		_ = mw.WriteField(f[0], f[1])
	}
	_ = mw.WriteField("policy", policyB64)
	_ = mw.WriteField("x-amz-algorithm", "AWS4-HMAC-SHA256")
	_ = mw.WriteField("x-amz-date", date)
	_ = mw.WriteField("x-amz-credential", cred)
	_ = mw.WriteField("x-amz-signature", signature)
	fw, _ := mw.CreateFormFile("file", "upload.bin")
	_, _ = fw.Write(file)
	_ = mw.Close()

	req, err := http.NewRequest("POST", e.s.endPoint+"/"+bucket, &buf)
	if err != nil {
		e.c.Fatalf("post: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.s.TestSuiteCommon.client.Do(req)
	if err != nil {
		e.c.Fatalf("post do: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func (e *scEnv) exists(ctx context.Context, bucket, object string) string {
	oi, err := newObjectLayerFn().GetObjectInfo(ctx, bucket, object, ObjectOptions{})
	if err != nil {
		return "absent"
	}
	return fmt.Sprintf("present (%d bytes)", oi.Size)
}
