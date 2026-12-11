# Policy condition values: where each one comes from

A `Condition` in an IAM policy or a bucket policy compares a key, such as
`aws:SourceIp` or `s3:prefix`, with a value the server supplies for the
request being checked. This page lists where the server takes each value
from. It describes the server from aursu.14 on.

A key the server supplies no value for is absent. A plain condition on an
absent key (`StringEquals`, `IpAddress`, …) is false; a negated one
(`StringNotEquals`, `NotIpAddress`, …) is true. So a condition on
`s3:ExistingObjectTag/<key>` in a statement for an operation that does not
load the object's tags (listed below) never matches as `StringEquals`.

## Values the server sets

The client cannot supply any of these, other than by how it connects and
signs.

| Key | Value |
|---|---|
| `aws:SourceIp` | The address of the connection peer. When the peer is a trusted proxy, the client address taken from its forwarding header: see [Client address behind a proxy](../config/README.md#client-address-behind-a-proxy). |
| `aws:SecureTransport` | `true` when the connection to MinIO itself is TLS. Behind a proxy that terminates TLS it is `false`. |
| `aws:CurrentTime`, `aws:EpochTime` | The server's clock. |
| `aws:username`, `aws:userid` | The user's access key. For a temporary credential or an access key, its parent user. |
| `aws:principaltype` | `Account` for root, `Anonymous` without credentials; otherwise `AssumedRole` when the credential carries claims, `User` when it does not. |
| `aws:groups`, `jwt:groups` | The groups claim of the credential; without one, the user's groups. |
| `jwt:*`, `ldap:*` | The string claims of the credential, set when it was issued (OpenID token claims, LDAP user name and DN). |
| `s3:signatureversion`, `s3:authType` | From how the request is authenticated (`AWS`/`AWS4-HMAC-SHA256`; `REST-HEADER`, `REST-QUERY-STRING`, `POST`). |
| `s3:signatureAge` | The age of a presigned signature, in milliseconds, from the signed `X-Amz-Date`. |
| `s3:LocationConstraint` | The region of a CreateBucket request. |
| `s3:versionid` | The `versionId` query parameter. For CopyObject and UploadPartCopy, the version of the copy source (`X-Amz-Copy-Source`), not the parameter. |
| `s3:ExistingObjectTag/<key>` | The tags stored on the object, for the operations listed below. |

`aws:UserAgent` and `aws:Referer` are the `User-Agent` and `Referer`
headers as the client sends them; the client can write anything there.

### Operations that load the stored tags

`s3:ExistingObjectTag/<key>` has a value for:

- GetObject, HeadObject, GetObjectTagging, PutObjectTagging,
  DeleteObjectTagging, GetObjectAttributes, SelectObjectContent,
  GetObjectLambda;
- CopyObject and UploadPartCopy: the tags of the copy **source**, checked
  against `s3:GetObject` on the source;
- GET and HEAD of an entry inside a zip archive (`X-Minio-Extract`): the
  tags of the archive;
- ListObjects with `metadata=true`: the tags of each object or version
  listed.

An object that cannot be read gives no tags; the operation then reports
its own error after the permission check.

## Values taken from the request

Only these parts of a request become condition values. When a header or a
query parameter is repeated, only its first value counts: that is the
value the server acts on.

| Key | Taken from |
|---|---|
| `s3:x-amz-server-side-encryption`, `s3:x-amz-server-side-encryption-aws-kms-key-id`, `s3:x-amz-server-side-encryption-customer-algorithm`, `s3:x-amz-copy-source`, `s3:x-amz-metadata-directive`, `s3:x-amz-content-sha256` | The `X-Amz-*` request header of the same name. |
| `s3:x-amz-storage-class` | The storage class the request stores: the `X-Amz-Storage-Class` header when present (even empty), otherwise the query parameter of that name in any letter case. |
| `s3:RequestObjectTag/<key>`, `s3:RequestObjectTagKeys` | The tags the request stores. PutObject and CreateMultipartUpload: the `X-Amz-Tagging` header when present (even empty), otherwise the query parameter of that name in any letter case. CopyObject: the header, only with `X-Amz-Tagging-Directive: REPLACE`. PutObjectTagging: the request body. PutObjectExtract: each entry's PAX records. |
| `s3:prefix`, `s3:delimiter`, `s3:max-keys` | The query parameters `prefix`, `delimiter` and `max-keys`. ListBuckets, AccountInfo and the speedtest check a whole bucket with the empty prefix and the delimiter `/`, which the server sets. |
| `s3:object-lock-mode`, `s3:object-lock-retain-until-date`, `s3:object-lock-remaining-retention-days` | The retention the request sets: the `X-Amz-Object-Lock-*` headers of an upload or copy; the request body of PutObjectRetention. |
| `s3:object-lock-legal-hold` | The `X-Amz-Object-Lock-Legal-Hold` header of an upload or copy; the request body of PutObjectLegalHold. |

A POST upload (browser form) takes these values from the form fields, not
from the HTTP headers of the POST; its request tags are the `tagging`
field.

### Settings given twice are refused

An upload that gives its tags or its storage class more than once is
refused with `400 InvalidArgument`. This applies to PutObject and
CreateMultipartUpload:

- the `X-Amz-Tagging` or `X-Amz-Storage-Class` header repeated;
- the query parameter repeated, or given in two letter cases
  (`x-amz-tagging=…&X-Amz-Tagging=…`).

The upload and the permission check could otherwise each act on another
value. A header together with one query parameter is not refused: the
header is used.

## Nothing else is a condition value

Any other header and any other query parameter is ignored by the policy
check.

## Upgrading from aursu.13 or upstream MinIO

Before aursu.14, as in upstream MinIO, the policy check also took a value
from **any** header or query parameter named like a condition key. A
client could set the value a condition compared against. From aursu.14 on,
such requests are checked with the server's value:

| Request part | Before aursu.14 | From aursu.14 |
|---|---|---|
| Header `SourceIp: 10.0.0.1`, query `?SourceIp=10.0.0.1` | replaced or added to `aws:SourceIp` | ignored |
| Header `Username:`, `Groups:`; query `?username=`, `?groups=`, `?preferred_username=` | replaced or added to `aws:username`, `aws:groups`, `jwt:preferred_username`, including the policy variables `${aws:username}`, `${jwt:preferred_username}` in `Resource` | ignored |
| Query `?ExistingObjectTag/<key>=` on GET, HEAD or a tagging request | taken as the object's stored tag | ignored; the stored tags are used |
| Header `X-Amz-Tagging` on GET, HEAD, SelectObjectContent, DeleteObjectTagging, or on the source of a copy | taken as the object's stored tags; a key such as `../username` reached other keys | ignored there; it is only the tags an upload stores |
| Query `?RequestObjectTag/<key>=` on an upload | taken as a request tag | ignored |
| Header `Prefix:` on a listing | replaced `s3:prefix` | ignored; the `prefix` query parameter is used |
| A tag or storage-class setting given twice on an upload | the upload and the check could act on different values | `400 InvalidArgument` |

Two more changes reach clients that send everything in the standard
places (measured with boto3 against aursu.13):

- A POST upload whose form carries `x-amz-server-side-encryption`, by a
  user whose IAM policy requires that setting (a condition on
  `s3:x-amz-server-side-encryption`): refused with `403` before, accepted
  now. The condition now sees the form field.
- PutObjectTagging on an object whose stored tags a `Deny` matches
  (`s3:ExistingObjectTag/<key>`): accepted before, refused with `403` now.
  PutObjectTagging now loads the stored tags.

What this means for clients:

- `mc`, the console, boto3 and the AWS CLI were run against aursu.13 and
  aursu.14 side by side. Apart from the two changes above, none of their
  requests got another decision from a condition.
- A client that relied on one of the rows above, on purpose or not, now
  gets the decision for the server's value, usually `403 AccessDenied`
  where it was allowed before. The audit log records each request's query
  parameters and headers: requests with a header or a parameter from the
  table show which clients did.
- A policy that compares `aws:SourceIp` behind a proxy needs the proxy in
  `trusted_proxies` (`MINIO_API_TRUSTED_PROXIES`). Otherwise the value is
  the proxy's address: see
  [Client address behind a proxy](../config/README.md#client-address-behind-a-proxy).
