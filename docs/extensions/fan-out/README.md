# Fan-Out Uploads

## Overview

MinIO implements an S3 extension to perform multiple concurrent fan-out upload operations. A perfect use case scenario for performing fan-out operations of incoming TSB (Time Shift Buffer's). TSBs are a method of facilitating time-shifted playback of television signaling, and media content.

MinIO implements an S3 extension to the PostUpload where in a special fan-out list is sent along with the TSB's for MinIO make multiple uploads from a single source stream. Each entry can carry its own metadata and tags; the bucket's default retention (Object Lock) applies to every entry, a retention of the entry's own does not (see the limits below). All objects are also readable independently once upload is completed via the regular S3 [GetObject](https://docs.aws.amazon.com/AmazonS3/latest/API/API_GetObject.html) API.

## How to enable Fan-Out Uploads ?

A POST form carries a fan-out list in its `x-minio-fanout-list` field. The list is a form field like any other: the signed POST policy must name it, and every entry's key must meet the policy's `$key` conditions. A policy that allows fan-out to keys under `uploads/` looks like this:

```
{"expiration": "...",
 "conditions": [
   ["eq", "$bucket", "mybucket"],
   ["starts-with", "$key", "uploads/"],
   ["starts-with", "$x-minio-fanout-list", ""],
   ...
 ]}
```

`["eq", "$x-minio-fanout-list", "<the list>"]` pins the list itself. A form whose policy does not name the list, or with an entry whose key does not meet a `$key` condition, is refused with `AccessDenied` before anything is written.

The `minio-go` SDK's `PutObjectFanOut` signs a policy that pins one generated key and does not name the list, so this server refuses its requests; build the policy as above and send the form yourself.

## Limits of a fan-out request

- **Metadata.** The `metadata` of an entry takes user metadata (`x-amz-meta-*`, `x-minio-meta-*`) and the headers `Content-Type`, `Cache-Control`, `Content-Language`, `Content-Encoding`, `Content-Disposition` and `Expires`. Any other key refuses the whole request with `InvalidArgument`, before any object is written. So does a key that is not a valid HTTP header name, a user metadata prefix without a name after it, and two keys that differ only in case (`X-Amz-Meta-Role` and `x-amz-meta-role`).
- **Permissions.** The signer of the POST policy needs `s3:PutObjectFanOut` on the form's `key` and on the key of every entry; one key without it refuses the whole request with `AccessDenied`. The entries are read only after the signature and the permission for the form's `key` are checked.
- **Size.** One `x-minio-fanout-list` per request, of at most about 20 MiB (the memory a form field may take), with at most 10000 entries; a list with more refuses the request with `MalformedPOSTRequest`, and so does any text in the list that is not an entry (`[]` included). `null` and `{}` are read as one entry with an empty key: a signer allowed to write to it gets 200 with that entry's error (`Object name invalid`), any other `AccessDenied`. A blank `x-minio-fanout-list` (empty or white space only) is not a fan-out: the request is a plain upload of the form's `key`, which needs `s3:PutObject`.
- **Not applied:** the entry fields `retention` and `retainUntil`; set retention with `PutObjectRetention` after the upload. The conditions of the POST policy constrain the form's own fields and the entries' keys, not the entries' metadata.
