# 193 — Config help: AMQP `mandatory` and the OpenID user claims

Date: 2026-12-19. Found by Karl in the docs audit R1 (aursu/docs PR #50,
docs note 48). Both problems came from upstream.

## Why

- **`notify_amqp mandatory`.** The help said "quietly ignore undelivered
  messages when set to 'off', default is 'on'". The default is `off`
  (`DefaultAMQPKVS`). The flag is only passed to `ch.Publish`
  (`internal/event/target/amqp.go`). Nothing subscribes to `NotifyReturn`, so
  the server never reads a message the broker returns. With publisher confirms
  a returned message is still acked. Either way, an event no queue takes is not
  reported as an error.
- **`identity_openid user_readable_claim` and `user_id_claim`.** Both keys are
  in `DefaultKVS`, are read into the provider config, and are used by the
  OpenID access key listing and access key details. `user_id_claim` falls back
  to `sub`. Neither had a help entry, so
  `mc admin config set <alias> identity_openid` and `--env` did not list them.

## What

- The AMQP help gives the default `off` and says what `on` does and what it
  does not do.
- The OpenID help gets both keys: `user_readable_claim` names the user in
  access key listings and details; `user_id_claim` is the user ID there, the
  listing filters by it, and it is `sub` when not set.

## Alternatives rejected

- **Read returned messages (`NotifyReturn`) and count a return as a failed
  delivery.** That changes the event queue's behaviour, not its help: an event
  no queue takes would be retried and stored. It needs its own decision.

## Tests

- `internal/config/notify/help_test.go`: a default a help text names in single
  quotes must match the target's default, for every notify target. A
  `queue_limit` of `0` stands for the store's 100000. On `master` it fails only
  on `amqp mandatory`.
- `internal/config/identity/openid/help_test.go`: every key in `DefaultKVS`
  except `enable` has help. On `master` it fails on the two claims.
- Live: the aursu.18 image and this branch with `mc admin config set l
  notify_amqp`, `… identity_openid` and `… identity_openid --env`. On aursu.18
  the old `mandatory` text shows and neither claim is listed; on this branch
  the new text shows and both claims are listed in both outputs.
