// Copyright (c) 2015-2021 MinIO, Inc.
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
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	jsoniter "github.com/json-iterator/go"
	miniogopolicy "github.com/minio/minio-go/v7/pkg/policy"
	"github.com/minio/minio-go/v7/pkg/tags"
	"github.com/minio/minio/internal/auth"
	"github.com/minio/minio/internal/handlers"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/minio/internal/logger"
	"github.com/minio/pkg/v3/policy"
)

// PolicySys - policy subsystem.
type PolicySys struct{}

// Get returns stored bucket policy
func (sys *PolicySys) Get(bucket string) (*policy.BucketPolicy, error) {
	policy, _, err := globalBucketMetadataSys.GetPolicyConfig(bucket)
	return policy, err
}

// IsAllowed - checks given policy args is allowed to continue the Rest API.
func (sys *PolicySys) IsAllowed(args policy.BucketPolicyArgs) bool {
	p, err := sys.Get(args.BucketName)
	if err == nil {
		return p.IsAllowed(args)
	}

	// Log unhandled errors.
	if _, ok := err.(BucketPolicyNotFound); !ok {
		internalLogIf(GlobalContext, err, logger.WarningKind)
	}

	// As policy is not available for given bucket name, returns IsOwner i.e.
	// operation is allowed only for owner.
	return args.IsOwner
}

// NewPolicySys - creates new policy system.
func NewPolicySys() *PolicySys {
	return &PolicySys{}
}

func getSTSConditionValues(r *http.Request, lc string, cred auth.Credentials) map[string][]string {
	m := make(map[string][]string)
	if d := r.Form.Get("DurationSeconds"); d != "" {
		m["DurationSeconds"] = []string{d}
	}
	return m
}

// Headers the server sets on a request after its own checks; a request
// carrying any X-Minio-Internal- header is refused before that
// (setRequestLimitMiddleware), so their values come from the server only
// (fork note 132).
var (
	// The object's stored tags, for conditions on existing tags.
	storedObjectTagsHeader = ReservedMetadataPrefix + "Stored-Object-Tagging"
	// The age of a presigned request's signature.
	signatureAgeHeader = ReservedMetadataPrefix + "Signature-Age"
	// The prefix and delimiter of a whole-bucket listing check.
	listPrefixHeader    = ReservedMetadataPrefix + "List-Prefix"
	listDelimiterHeader = ReservedMetadataPrefix + "List-Delimiter"
	// The tags and the storage class the request stores, set by the
	// handlers that store them (setUploadSettings); empty: none.
	requestTaggingHeader      = ReservedMetadataPrefix + "Request-Tagging"
	requestStorageClassHeader = ReservedMetadataPrefix + "Request-Storage-Class"
	// The version a check is about, when it is not the request's own
	// versionId: a copy's source.
	requestVersionIDHeader = ReservedMetadataPrefix + "Request-Version-Id"
	// The legal hold status from a PutObjectLegalHold body.
	requestLegalHoldHeader = ReservedMetadataPrefix + "Request-Legal-Hold"
)

// setListConditionValues sets the s3:prefix and s3:delimiter values a
// handler checks s3:ListBucket with for a whole bucket: an empty prefix
// and "/". They travel in server-only headers: condition values take the
// prefix and delimiter from the query otherwise, and r.Form is rebuilt
// from the URL on every authorization (getRequestAuthType), so it cannot
// carry them (fork note 132).
func setListConditionValues(r *http.Request) {
	r.Header.Set(listPrefixHeader, "")
	r.Header.Set(listDelimiterHeader, SlashSeparator)
}

// postFormFieldsKey is the request context key under which a POST policy
// upload passes its form fields (http.Header, canonical names): its
// x-amz-* settings come from them, so conditions read them in place of the
// POST's HTTP headers (fork note 132).
type postFormFieldsKey struct{}

// setStoredObjectTags makes the object's stored tags what policy conditions
// on existing object tags see. A handler that does not call it gets no
// existing tags, so such a condition does not hold.
func setStoredObjectTags(r *http.Request, userTags string) {
	r.Header.Set(storedObjectTagsHeader, userTags)
}

// loadStoredObjectTags sets the object's stored tags as condition values
// (setStoredObjectTags) for a handler that checks before it reads the
// object, so that a Deny on an existing tag applies there as on GET (fork
// note 132). An object that cannot be read gives none: the handler's own
// read reports the error after its checks, as before.
func loadStoredObjectTags(ctx context.Context, r *http.Request, objAPI ObjectLayer, bucket, object string, opts ObjectOptions) {
	userTags := ""
	if bucket == "" || object == "" {
		setStoredObjectTags(r, userTags)
		return
	}
	if oi, err := objAPI.GetObjectInfo(ctx, bucket, object, opts); err == nil {
		userTags = oi.UserTags
	}
	setStoredObjectTags(r, userTags)
}

// mayLearnObjectAbsence reports whether the caller may be told that an
// object or version does not exist, by a handler that looks it up before it
// checks the caller's permission (fork note 134): when the caller may do
// action on it without regard to its tags, or may list the bucket, as
// GetObject decides. Others get AccessDenied, so that the lookup does not
// tell them which keys exist. The request must be authenticated.
func mayLearnObjectAbsence(ctx context.Context, r *http.Request, action policy.Action) bool {
	setStoredObjectTags(r, "")
	if authorizeRequest(ctx, r, action) == ErrNone {
		return true
	}
	reqInfo := logger.GetReqInfo(ctx)
	if reqInfo == nil {
		return false
	}
	object := reqInfo.ObjectName
	reqInfo.ObjectName = ""
	defer func() { reqInfo.ObjectName = object }()
	return authorizeRequest(ctx, r, policy.ListBucketAction) == ErrNone
}

// checkCopySourceAuth checks action on a copy source with the source's
// version and stored tags as condition values, and clears both, so that
// the checks on the destination see neither (fork note 132).
func checkCopySourceAuth(ctx context.Context, r *http.Request, objAPI ObjectLayer, action policy.Action, bucket, object, versionID string) APIErrorCode {
	loadStoredObjectTags(ctx, r, objAPI, bucket, object, ObjectOptions{
		VersionID: versionID,
		Versioned: globalBucketVersioningSys.PrefixEnabled(bucket, object),
	})
	r.Header.Set(requestVersionIDHeader, versionID)
	defer r.Header.Del(storedObjectTagsHeader)
	defer r.Header.Del(requestVersionIDHeader)
	return checkRequestAuthTypeWithVID(ctx, r, action, bucket, object, versionID)
}

func getConditionValues(r *http.Request, lc string, cred auth.Credentials) map[string][]string {
	currTime := UTCNow()

	var (
		username = cred.AccessKey
		claims   = cred.Claims
		groups   = cred.Groups
	)

	if cred.IsTemp() || cred.IsServiceAccount() {
		// For derived credentials, check the parent user's permissions.
		username = cred.ParentUser
	}

	principalType := "Anonymous"
	if username != "" {
		principalType = "User"
		if len(claims) > 0 {
			principalType = "AssumedRole"
		}
		if username == globalActiveCred.AccessKey {
			principalType = "Account"
		}
	}

	// A copy's versionId parameter names the destination's version; the
	// source's comes in requestVersionIDHeader (checkCopySourceAuth).
	// A POST upload acts on its form only, not on the query
	// (postFormFieldsKey, fork note 178).
	postForm, isPostForm := r.Context().Value(postFormFieldsKey{}).(http.Header)
	var query url.Values
	if !isPostForm {
		query = r.Form
	}
	vid := query.Get(xhttp.VersionID)
	if values := r.Header.Values(requestVersionIDHeader); len(values) > 0 {
		vid = values[0]
	}

	authType := getRequestAuthType(r)
	var signatureVersion string
	switch authType {
	case authTypeSignedV2, authTypePresignedV2:
		signatureVersion = signV2Algorithm
	case authTypeSigned, authTypePresigned, authTypeStreamingSigned, authTypeStreamingSignedTrailer, authTypePostPolicy:
		signatureVersion = signV4Algorithm
	case authTypeStreamingUnsignedTrailer:
		if isRequestSignatureV4(r) {
			signatureVersion = signV4Algorithm
		}
	}

	var authtype string
	switch authType {
	case authTypePresignedV2, authTypePresigned:
		authtype = "REST-QUERY-STRING"
	case authTypeSignedV2, authTypeSigned, authTypeStreamingSigned, authTypeStreamingSignedTrailer:
		authtype = "REST-HEADER"
	case authTypeStreamingUnsignedTrailer:
		if isRequestSignatureV4(r) {
			authtype = "REST-HEADER"
		}
	case authTypePostPolicy:
		authtype = "POST"
	}

	args := map[string][]string{
		"CurrentTime":      {currTime.Format(time.RFC3339)},
		"EpochTime":        {strconv.FormatInt(currTime.Unix(), 10)},
		"SecureTransport":  {strconv.FormatBool(r.TLS != nil)},
		"SourceIp":         {handlers.GetSourceIPRaw(r)},
		"UserAgent":        {r.UserAgent()},
		"Referer":          {r.Referer()},
		"principaltype":    {principalType},
		"userid":           {username},
		"username":         {username},
		"versionid":        {vid},
		"signatureversion": {signatureVersion},
		"authType":         {authtype},
	}

	if lc != "" {
		args["LocationConstraint"] = []string{lc}
	}

	age := r.Header.Get(signatureAgeHeader)
	if age == "" && authType == authTypePresigned {
		// The upload handlers check the policy before they verify the
		// signature, which sets signatureAgeHeader. The date is part of
		// what the signature covers, so a date that is not the signer's
		// fails that verification (fork note 132).
		if signed, err := time.Parse(iso8601Format, r.Form.Get(xhttp.AmzDate)); err == nil {
			age = strconv.FormatInt(UTCNow().Sub(signed).Milliseconds(), 10)
		}
	}
	if age != "" {
		args["signatureAge"] = []string{age}
	}

	// Values from the request itself, each from where the server takes the
	// value it acts on: x-amz-* settings from headers, the listing's prefix,
	// delimiter and max-keys from the query. Nothing else from the request
	// is a condition value. The policy engine looks a key up in its header
	// spelling first, so any other header or parameter could replace or add
	// to a value the server sets (SourceIp, username, groups, claims, tags)
	// or one taken from the other source (fork note 132). No x-amz-* name
	// and none of the three parameters is a key the server sets.
	// Only the first value of a repeated header or parameter: the one the
	// server acts on.
	// A POST upload acts on its form's fields, not on the HTTP headers of
	// the POST (postFormFieldsKey).
	amzHeaders := r.Header
	if isPostForm {
		amzHeaders = postForm
	}
	for key, values := range amzHeaders {
		if !strings.HasPrefix(key, "X-Amz-") || key == xhttp.AmzObjectTagging || len(values) == 0 {
			continue
		}
		switch key {
		case xhttp.AmzObjectLockMode, xhttp.AmzObjectLockLegalHold, xhttp.AmzObjectLockRetainUntilDate:
			// Under the names the policy engine reads last, so that the
			// values a handler takes from the body replace the header's
			// (isPutRetentionAllowed, requestLegalHoldHeader).
			key = strings.ToLower(strings.TrimPrefix(key, "X-Amz-"))
		}
		args[key] = values[:1]
	}
	for _, key := range []string{"prefix", "delimiter", "max-keys"} {
		if value, ok := query[key]; ok && len(value) > 0 {
			args[key] = value[:1]
		}
	}
	// The prefix and delimiter a handler checks a whole bucket with
	// (setListConditionValues) replace the query's.
	for key, header := range map[string]string{"prefix": listPrefixHeader, "delimiter": listDelimiterHeader} {
		if values := r.Header.Values(header); len(values) > 0 {
			args[key] = values[:1]
		}
	}
	// The storage class and the request tags are what the request stores:
	// a handler that takes them from elsewhere than its X-Amz-* header
	// (the query, the tagging directive, an archive entry) passes them in
	// requestStorageClassHeader and requestTaggingHeader (setUploadSettings).
	if values := r.Header.Values(requestLegalHoldHeader); len(values) > 0 {
		args["object-lock-legal-hold"] = values[:1]
	}
	if values := r.Header.Values(requestStorageClassHeader); len(values) > 0 {
		key := http.CanonicalHeaderKey(xhttp.AmzStorageClass)
		delete(args, key)
		if values[0] != "" {
			args[key] = values[:1]
		}
	}
	// Request tags are the tags the request sets; existing tags are only
	// the object's stored tags, which a handler passes in
	// storedObjectTagsHeader (setStoredObjectTags). A tag key is any
	// string: it is concatenated, not path-joined, so that it stays inside
	// its prefix.
	userTags := r.Header.Get(xhttp.AmzObjectTagging)
	if values := r.Header.Values(requestTaggingHeader); len(values) > 0 {
		userTags = values[0]
	}
	if userTags != "" {
		if tag, _ := tags.ParseObjectTags(userTags); tag != nil {
			tagMap := tag.ToMap()
			keys := make([]string, 0, len(tagMap))
			for k, v := range tagMap {
				args["RequestObjectTag/"+k] = []string{v}
				keys = append(keys, k)
			}
			args["RequestObjectTagKeys"] = keys
		}
	}
	if storedTags := r.Header.Get(storedObjectTagsHeader); storedTags != "" {
		if tag, _ := tags.ParseObjectTags(storedTags); tag != nil {
			for k, v := range tag.ToMap() {
				args["ExistingObjectTag/"+k] = []string{v}
			}
		}
	}

	// JWT specific values
	//
	// Add all string claims
	for k, v := range claims {
		vStr, ok := v.(string)
		if ok {
			// Trim any LDAP specific prefix
			args[strings.ToLower(strings.TrimPrefix(k, "ldap"))] = []string{vStr}
		}
	}

	// Add groups claim which could be a list. This will ensure that the claim
	// `jwt:groups` works.
	if grpsVal, ok := claims["groups"]; ok {
		if grpsIs, ok := grpsVal.([]any); ok {
			grps := []string{}
			for _, gI := range grpsIs {
				if g, ok := gI.(string); ok {
					grps = append(grps, g)
				}
			}
			if len(grps) > 0 {
				args["groups"] = grps
			}
		}
	}

	// if not claim groups are available use the one with auth.Credentials
	if _, ok := args["groups"]; !ok {
		if len(groups) > 0 {
			args["groups"] = groups
		}
	}

	return args
}

// PolicyToBucketAccessPolicy converts a MinIO policy into a minio-go policy data structure.
func PolicyToBucketAccessPolicy(bucketPolicy *policy.BucketPolicy) (*miniogopolicy.BucketAccessPolicy, error) {
	// Return empty BucketAccessPolicy for empty bucket policy.
	if bucketPolicy == nil {
		return &miniogopolicy.BucketAccessPolicy{Version: policy.DefaultVersion}, nil
	}

	data, err := json.Marshal(bucketPolicy)
	if err != nil {
		// This should not happen because bucketPolicy is valid to convert to JSON data.
		return nil, err
	}

	var policyInfo miniogopolicy.BucketAccessPolicy
	json := jsoniter.ConfigCompatibleWithStandardLibrary
	if err = json.Unmarshal(data, &policyInfo); err != nil {
		// This should not happen because data is valid to JSON data.
		return nil, err
	}

	return &policyInfo, nil
}

// BucketAccessPolicyToPolicy - converts minio-go/policy.BucketAccessPolicy to policy.BucketPolicy.
func BucketAccessPolicyToPolicy(policyInfo *miniogopolicy.BucketAccessPolicy) (*policy.BucketPolicy, error) {
	data, err := json.Marshal(policyInfo)
	if err != nil {
		// This should not happen because policyInfo is valid to convert to JSON data.
		return nil, err
	}

	var bucketPolicy policy.BucketPolicy
	json := jsoniter.ConfigCompatibleWithStandardLibrary
	if err = json.Unmarshal(data, &bucketPolicy); err != nil {
		// This should not happen because data is valid to JSON data.
		return nil, err
	}

	return &bucketPolicy, nil
}
