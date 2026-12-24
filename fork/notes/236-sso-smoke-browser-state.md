# 236 — The SSO smoke test signs in as a browser does

Date: 2026-12-24. aursu.20; found by the image workflow of #296.

## What

`fork/test/bin/sso-smoke.sh`, the "Console login through Keycloak" step
of the release image workflow, in its browser part:

- keeps the console's cookies from `GET /api/v1/login` and sends them
  with `POST /api/v1/login/oauth2/auth`;
- percent-decodes the `code` and `state` it takes from the callback URL
  (`urldecode`), as the console's page does.

## Why

Since #286 the server builds the console at aursu/console `8e3e663ab`,
which has the SSO state of console note 34 (C5):

- `GET /api/v1/login` sets the `sso-state` cookie, and the callback is
  accepted only with it;
- the state is longer and its base64 can end in `=`, which arrives in the
  callback URL as `%3D`.

The script did neither. It failed with `oauth2/auth answered 500`:
- first "illegal base64 data at input byte 298", because the state was
  not decoded;
- with decoding but without the cookie, "SSO state was issued to another
  browser, sign in again".

#286 did not run this workflow: its path filter takes `install-mc.sh`
and the Dockerfile, not `go.mod`. #296 was the first run of the smoke
test against the new console. The tag push of aursu.20 runs it too, and
would have failed there.

## Alternatives rejected

- **Change the console to accept the state without the cookie.** That
  undoes C5: the cookie is what binds a sign-in to the browser that began
  it.
- **Drop the step.** It is the only end-to-end check of the console's
  SSO sign-in.

## Limits

- The console answers an invalid SSO state with 500, through its generic
  `ErrorWithContext`, as it did before C5. A 4xx would be more accurate.
  That is console backlog, not this test.

## Tests

The release image's server binary (this branch, console `8e3e663ab`)
over the aursu.19 image, `DOCKER_CONTEXT=media-gw`:

| Script | Result |
|---|---|
| as on `master` | `oauth2/auth answered 500` |
| cookies kept, not decoded | 500, "illegal base64 data at input byte 298" |
| decoded, without the cookie | 500, "SSO state was issued to another browser" |
| this change | PASS: `consoleAdmin` admin APIs 200, `readonly` 403, STS with the Keycloak token 200, forged HS256 token 400 |

`shfmt -s` is clean.
