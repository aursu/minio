IAM, the console and built-in users stay up while the OpenID provider is down; servers restarted together serve again in seconds, not 15 s; fan-out lists are read after authentication

aursu.9 plus:

**Fixed**

- **A server started while its OpenID provider did not answer kept all of IAM waiting for it** (#159). Until the provider answered, built-in users and service accounts got 503 on every S3 request, `/minio/health/cluster` answered 503, and the console did not listen; only the root user worked through S3. If every server restarted during a provider outage, that was the whole deployment. Now OpenID is tried once at startup; if the provider is down, the server comes up without it and retries OpenID in the background. Until the provider answers, `AssumeRoleWithWebIdentity` and `AssumeRoleWithClientGrants` answer 503 `STSIAMNotInitialized` ("OpenID is being initialized, please try again"), and credentials issued through OpenID earlier are refused; everything else works. When the provider answers, OpenID logins are served again, and the console's login page offers SSO without a restart (with aursu/console #38). LDAP and the AuthN and AuthZ plugins still have to load before IAM starts.
- **When every server of a deployment restarted at once, some servers answered `503 SlowDownRead` / `SlowDownWrite` for about 15 s** (#160), while `/minio/health/cluster` already reported the cluster healthy. A server that started before some of its peers listened did not use their drives until its next 15 s drive check; an upload through it was acknowledged with its parity raised for the drives it did not see. Now a server checks a peer's drives as soon as its connection to that peer comes up. Measured on 4 servers restarted together: no server stuck, the last failed request 0–3.3 s after the restart (up to 16.6 s before). A rolling restart was not affected.
- **A server could exit at startup when a peer stopped or restarted while it started** (#157). aursu.9 retried such a peer's error, except when the peer reported a cancellation, which still ended in `Unable to initialize backend`. Now it retries that too.

**Security**

- **PostPolicy fan-out: the list of entries is read after the request is authenticated** (#155). aursu.9 decoded `x-minio-fanout-list` before checking the policy signature, with no limit on the number of entries, so any client could make the server decode it: one unauthenticated request of 20 MiB (1.75 million entries) added about 1 GB to the server's memory, and four in parallel got a server limited to 2 GB OOM-killed. Upstream MinIO has the same code. Now the field is read as bytes within the same budget, and decoded only after the signature and `s3:PutObjectFanOut` are checked, with at most 10000 entries. An entry's metadata is also refused when a key is not a valid HTTP header name, when it is a user metadata prefix with no name (`x-amz-meta-`), or when two keys differ only in case (`X-Amz-Meta-Role` and `x-amz-meta-role`): before, both were stored and GET returned either. See [Fan-Out Uploads](https://github.com/aursu/minio/blob/master/docs/extensions/fan-out/README.md#limits-of-a-fan-out-request).
- **A shared login limit batch from another server is counted while it is decoded** (#156). A server decoded the whole message before checking that it held at most 10000 events; 16 MiB of empty events made it allocate about 1.3 GB. Now it refuses the batch at the event past 10000. Sending such a message needs the internode credentials.
- **The check that refuses `X-Minio-Internal-*` request headers stopped at the first of the five internal keys it allows** (#158), so a request with one of them and another internal key passed or failed by map order. It now checks every key. Nothing copies such a request header into stored metadata, so no stored object was affected; the check is a guard in front of that.

**Changes you may notice**

- **`/minio/health/cluster` answers 200 while the OpenID provider is down** (#159), as the server serves everything except OpenID logins. A readiness probe on it no longer keeps a pod out of service during a provider outage.

**Upgrade notes**

- **Fan-out clients** that send more than 10000 entries now get `MalformedPOSTRequest`; those whose entry metadata has invalid names or keys that differ only in case get `InvalidArgument`. Split the list, or send one key per name.

**Dependencies**

- `github.com/tinylib/msgp` is replaced by `github.com/aursu/msgp v1.6.5-aursu.3` and `github.com/minio/madmin-go/v3` by `github.com/aursu/minio-madmin-go/v3 v3.0.110-aursu.2` (#161): the msgpack generator no longer reserves memory per nesting level for types that contain themselves. The server's generated code is unchanged; in madmin-go it changes `RPCMetrics`.
- The console is aursu/console `35e17aadd7bfc5f034900ff5b0fc5613795a06c1` (#159): the server can hand the console its SSO providers while serving (aursu/console #38). The console's UI is unchanged.
