Security release: policy conditions take values only from where the server reads them; no copy out of .minio.sys; site replication test endpoints need admin rights; S3, OpenID and access key permission fixes; Go 1.27.5

aursu.13 plus the following. **Every deployment should upgrade.** Read "Changes you may notice" and "Upgrade notes" first: several requests that aursu.13 allowed are now refused, on purpose.

**Security**

The first three were fixed in the closed MinIO AIStor and are open in upstream MinIO and in aursu.13. There is no public advisory for them.

- **A request could set the values that policy conditions compare** (#192). The policy check took a value from any header or query parameter named like a condition key, so a client could choose what a `Condition` saw:
  - a `SourceIp` header or `?SourceIp=` parameter passed an `aws:SourceIp` condition from any address;
  - `Username`, `Groups` or `?username=` changed the user that `${aws:username}` in a home-directory policy names;
  - an `X-Amz-Tagging` header with a key such as `../username` on a GET reached other users' prefixes, and `?ExistingObjectTag/<key>=` replaced an object's stored tags in the check;
  - a repeated tag or storage-class setting on an upload could be checked with one value and stored with another.

  Now each value comes only from where the server takes the value it acts on: the connection, the `X-Amz-*` headers, the `prefix`, `delimiter` and `max-keys` parameters, the object's stored tags, a POST form's fields, the request body. The full list is in [Policy condition values](https://github.com/aursu/minio/blob/master/docs/iam/policy-condition-values.md). AIStor fixed this in RELEASE.2026-05-28 and RELEASE.2026-08-07.
- **CopyObject, UploadPartCopy and batch jobs could read the server's internal bucket** (#192). A user allowed to copy from any bucket (`arn:aws:s3:::*`) could copy objects out of `.minio.sys`, which holds the server's configuration and IAM records; without KMS, other users' secret keys are stored there in clear. Batch replicate, expire and key rotation jobs accepted it too. `.minio.sys` and the reserved bucket `minio` are now refused as a copy source (`AllAccessDisabled`) and by batch jobs. AIStor fixed this in RELEASE.2026-07-24 and RELEASE.2026-09-07.
- **Two site replication test endpoints answered without authentication** (#193). `devnull` and `netperf` of the site replication admin API took any request: with site replication set up, an anonymous caller could make every site send traffic to its peers. They now require a signature with `admin:SiteReplicationOperation`. AIStor fixed this in RELEASE.2026-05-28.
- **S3 permission checks** (#196):
  - Releasing an active GOVERNANCE retention (removing it, shortening it, changing its mode) needs `s3:PutObjectRetention` **and** `s3:BypassGovernanceRetention` with the bypass header. Before, either permission alone was enough.
  - A request marked as a replica write (`X-Minio-Source-Replication-Request`) is refused with 403 unless the caller holds a replicate permission; before, any writer could store its write as a replica. Only the server sets the replica status.
  - GetObjectTagging, HEAD, DeleteObjectTagging and PutObjectRetention no longer tell a caller without access whether a key exists: such a caller gets `AccessDenied`, as GetObject answers.
  - Listing inside a zip archive needs `s3:GetObject` on the archive; an uploaded archive's entries are checked for retention and legal hold under their own keys.
  - A POST upload checks every condition of its policy (`x-minio-meta-*` and `content-language` were not compared), and a fan-out list must be named in the signed policy, each entry meeting its `$key` conditions.
- **OpenID** (#197, #200):
  - A token is checked only against the signing keys of the provider whose role it asks for; before, its signing key was looked up among the keys of every configured provider.
  - A token's `iss` must be the provider's issuer (see "Changes you may notice").
  - With `claim_userinfo=on`, the token is checked before userinfo is asked, and userinfo must name the token's subject and cannot supply `iss`, `sub`, `aud`, `exp` or similar claims.
  - A token without a valid `exp` is refused.
  - MinIO's own claim names (`sessionPolicy`, `parent`, `roleArn` and others) are removed from an external token before they are signed into a session.
  - Deleting a user, and the hourly purges of LDAP and OpenID users, now also remove the user's temporary credentials; before, they lived until they expired.
  - A provider without `vendor` no longer crashes the server in the hourly purge.
  - With `vendor=keycloak`, a Keycloak answer of 404 for a user removes the user's credentials only when the realm's user list answers; before, a wrong `keycloak_admin_url` or realm (Keycloak 17 and later answer 404 to the old `/auth/admin/` form) made every purge remove the access keys of every OpenID user, without a log line.
  - Certificate STS: a certificate whose common name has `,`, `/`, `\`, `..` or control characters is refused.
- **Access keys and admin API** (#199):
  - Only root creates, updates or removes access keys of root. Before, any user allowed to manage access keys, `consoleAdmin` included, could create a key of root and so act as root.
  - Creating or updating an access key of another user also needs `admin:AttachUserOrGroupPolicy`.
  - An update that sends no policy (`mc admin accesskey edit` without `--policy`, `disable`, `enable`) keeps the key's session policy. Before, it removed it, and the restricted key got its user's full rights.
  - Listing, reading and removing one's own keys and revoking one's own sessions honour the caller's restrictions: a restricted key or a user with an explicit `Deny` can no longer act on the user's other keys and sessions.
  - The object speedtest (`admin:HealthInfo`, policy `diagnostics`) wrote as root into any bucket named by `bucket`, deleted `speedtest/` there past object lock, and ran for as long as asked. It now needs read, write and delete rights on that bucket, refuses a bucket with object lock, allows `noclear` to root's own credentials only, and caps `duration` at 5 minutes.
  - Bucket metadata import refuses reserved and invalid bucket names and reads at most 64 MiB.
- **Go 1.27.5 and `golang.org/x/net` v0.64.0** (#198): six vulnerabilities in the Go standard library (GO-2026-7037, -7038, -7039, -7049, -7051, -7052: `net/http`, HTTP/2, `mime/multipart`, `encoding/json`) and two in x/net. The bundled `mc` and the console are built with the same versions (#202).

**Changes you may notice**

- **Requests that put condition values in other places get the server's value** (#192): see the table in [Policy condition values](https://github.com/aursu/minio/blob/master/docs/iam/policy-condition-values.md#upgrading-from-aursu13-or-upstream-minio). Standard clients (`mc`, the console, boto3, the AWS CLI) were run against aursu.13 and aursu.14 side by side; two of their requests get another answer:
  - a POST upload whose form carries `x-amz-server-side-encryption`, by a user whose policy requires it, was refused and is now accepted;
  - PutObjectTagging on an object whose stored tags a `Deny` matches was accepted and is now refused.
- **An upload that gives its tags or storage class twice** (repeated header, repeated parameter, a parameter in two letter cases) is refused with `400 InvalidArgument` (#192).
- **`X-Minio-Source-Replication-Request` needs a replicate permission** (#196). Bucket replication with the documented target policy is not affected. A batch replicate job whose target credentials have no replicate permission is now refused by an aursu.14 target. See [Bucket replication](https://github.com/aursu/minio/blob/master/docs/bucket/replication/README.md#the-replication-request-marker).
- **POST fan-out** (#196): minio-go's `PutObjectFanOut` does not name the fan-out list in its policy and is refused; a form must include `x-minio-fanout-list` in the signed policy ([fan-out](https://github.com/aursu/minio/blob/master/docs/extensions/fan-out/README.md)).
- **OpenID `issuer`** (#197): sign-ins through a provider whose tokens carry another `iss` than its discovery document (Keycloak reached through an internal host name while users sign in through the public one; Entra ID v1.0 tokens with a v2.0 document) are refused with 400 until the provider's new `issuer` setting lists that issuer. The message names both values. See [Token issuer](https://github.com/aursu/minio/blob/master/docs/sts/web-identity.md#token-issuer-issuer).
- **Access keys** (#199):
  - `consoleAdmin` users get "Access Denied" for root's access keys.
  - Users who manage other users' keys without `admin:AttachUserOrGroupPolicy` can no longer create, edit, disable or enable them; they can still list and remove them.
  - A restricted access key gets "Access Denied" for `mc admin user svcacct info` on itself; `mc admin accesskey info` still answers.
  - A user with no policy at all, its own or through a group, can no longer list or remove the keys an administrator made for it.
  - In the console's access key dialog, emptying the policy field no longer removes the key's restriction; to remove it, set the policy to `{}`.
  - See [whose access keys a caller may manage](https://github.com/aursu/minio/blob/master/docs/multi-user/admin/README.md#service-account-management-permissions).
- **Object speedtest** (#199): `--noclear` works only with root's own credentials, not with root's access keys or a console session of root; `mc` shows a refused speedtest as `{}`.
- **Bucket metadata import above 64 MiB** is refused with `EntityTooLarge` (#199); import such an export bucket by bucket.
- **The Keycloak admin URL example** is now `http://localhost:8080/admin/` (`/auth/admin/` before Keycloak 17) (#200).
- **The bundled `mc` is aursu/mc `RELEASE.2026-12-11T18-12-32Z.aursu.8`** (#202): Go 1.27.5 and x/net v0.64.0, no other change.

**Upgrade notes**

- **OpenID behind another host name: set `issuer` right after the upgrade**, for example `mc admin config set ALIAS identity_openid issuer="https://sso.example.com/realms/main"`, then restart. Until then those sign-ins fail.
- **Keycloak purge:** check that `keycloak_admin_url` and `keycloak_realm` are right (`/admin/` for Keycloak 17 and later). A wrong one now logs an error at each hourly purge and removes nobody.
- **Rolling back to aursu.13 or earlier after setting `issuer`:** those releases refuse a configuration that has it, and every OpenID sign-in fails with `503 STSIAMNotInitialized`. Before the rollback, while aursu.14 runs and the provider is reachable, clear it on each provider: `mc admin config set ALIAS identity_openid[:NAME] issuer=`. A configuration that never set it needs nothing.
- **Site replication: upgrade all sites in one window.** While sites run different versions:
  - an access key update without a policy still removes the key's session policy on the sites that run an older release, so the sites disagree afterwards; avoid such updates, and afterwards check keys with a session policy on every site (`mc admin accesskey info`);
  - `mc support perf site-replication` reports errors between the versions; replication itself works.
- **Access keys whose session policy an earlier release removed** keep their full rights after the upgrade: aursu.14 does not restore a policy. Check restricted keys that were edited, disabled or enabled before.
- **If you granted `admin:CreateServiceAccount` or `admin:UpdateServiceAccount` to delegate key management for other users,** add `admin:AttachUserOrGroupPolicy`, or let them manage only their own keys.

**Documentation**

- New: [Policy condition values](https://github.com/aursu/minio/blob/master/docs/iam/policy-condition-values.md), where the server takes the value of every condition key from (#201).
- The replication request marker, whose access keys a caller may manage, `aws:SourceIp` behind a proxy, and the OpenID token issuer, including the rollback step (#201, #202).
