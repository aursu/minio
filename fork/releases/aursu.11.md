Credentials issued through OpenID keep working while its provider is down; PostPolicy uploads obey the bucket's quota and default retention; an unauthenticated POST form no longer holds 1 GB; reading the configuration no longer risks the server

aursu.10 plus:

**Fixed**

- **Credentials issued through OpenID keep working on a server restarted while the OpenID provider is down** (#166, #172). In aursu.10 such a server refused, with 403 `AccessDenied`, STS credentials with a role policy and the service accounts created from them, and — with IAM on etcd, once the login's session had expired — service accounts created from claim-based logins. The server signed these credentials and needs the provider only to issue new ones: it now reads the role ARNs and the policy claim name from its configuration while the provider is down. New OpenID logins still answer 503 `STSIAMNotInitialized` until the provider answers.
- **OpenID configured by environment variables could be lost until a restart** (#174). While the provider had not answered since the server started, an administrator's configuration command (`mc admin config set`, `import`, `restore`, `mc admin idp openid add`/`update`/`rm`) could leave OpenID "initialized" with no provider: logins then failed with 400 until the server restarted. Where the environment overrides stored OpenID settings, the stored ones (for example another role policy) could take effect instead. The server now fixes OpenID's values from the environment when IAM starts.
- **Reading the server configuration through the admin API could end the server process** (#171). `mc admin config get`, `mc admin idp openid ls`/`info` and similar requests read the configuration while a dynamic configuration change could write it; Go stops a process on such a concurrent map access. Upstream MinIO has the same code.

**Security**

- **An unauthenticated POST form no longer makes the server hold about 1 GB** (#168). The server reads a PostPolicy form's fields before it checks the signature, and every field had its own 20 MiB budget: a form of up to 1000 fields of 1 MiB was held in memory, one request added about 1 GB, and four in parallel got a server limited to 2 GB OOM-killed. The fields of a form now share one budget of 20 MiB (measured: about 25 MB per request), and a larger form is refused with `MalformedPOSTRequest`. The fan-out list keeps its own limit. Upstream MinIO has the same code.
- **PostPolicy uploads obey the bucket's hard quota** (#169). A plain POST (up to 5 GiB) or a fan-out (up to 10000 copies of 16 MiB) was stored past a hard quota that refused the same PUT. Upstream MinIO has the same code.
- **PostPolicy uploads get the bucket's default retention (Object Lock)** (#170). On a bucket with a default retention a PUT version was locked, a POST version (plain or fan-out) was not, and could be deleted at once without the governance bypass. Upstream MinIO has the same code.

**Changes you may notice**

- ~~**A POST to a bucket with a default retention needs `s3:PutObjectRetention`** on the keys it writes, as a PUT to such a bucket already does (#170); without it the request gets 403 `AccessDenied`.~~ **Corrected:** a PUT that only gets the bucket's default retention does not need that permission, and from aursu.13 a POST does not either; in this release the POST is refused with 403 without it.
- **A POST over a bucket's hard quota** gets `XMinioAdminBucketQuotaExceeded`, as a PUT does (#169).
- **"Unsupported vendor"** in an OpenID configuration error names the configured vendor (#175).

**Upgrade notes**

- ~~**Browser upload forms and clients using PostPolicy on Object Lock buckets with a default retention:** grant `s3:PutObjectRetention` on the keys they write.~~ **Corrected:** do not grant `s3:PutObjectRetention` for this; it also lets the uploader set its own retention on new versions. Upgrade to aursu.13, where a POST needs no extra permission for the default retention.
- **PostPolicy forms whose fields, without the file and the fan-out list, exceed about 20 MiB** are refused with `MalformedPOSTRequest`; a form usually takes a few kilobytes.

**Documentation**

- The aursu.10 release text was corrected: credentials issued through OpenID with a policy claim kept working while the provider was down (#167), except service accounts with IAM on etcd (#172). The fan-out documentation says that a blank `x-minio-fanout-list` is a plain upload (#175).

**Dependencies**

- Unchanged since aursu.10; the console is aursu/console `35e17aadd7bfc5f034900ff5b0fc5613795a06c1`, the bundled `mc` is `RELEASE.2026-12-05T17-47-52Z.aursu.5`.
