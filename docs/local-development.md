# Local development

Prerequisites: Docker Desktop, Node 20+, pnpm 10+, and Go 1.22+.

```sh
cp .env.example .env
docker compose up --build -d
pnpm install
pnpm check
```

The API is exposed at `http://localhost:${PASSAGE_PORT:-8081}` and PostgreSQL at
`localhost:${PASSAGE_DB_PORT:-5433}`. The one-shot `migrate` Compose service waits for PostgreSQL
health and runs the embedded, forward-only migrations before the API starts. It can also be run
independently for an existing deployment with `docker compose run --rm migrate`. The runner uses a
PostgreSQL advisory lock and records applied versions in `schema_migrations`, so existing volumes
are upgraded and repeated runs are idempotent. Migration `000001` creates the Slice 1 account
foundation; `000002` adds the qurl/Heard application registry and one-time product-handoff codes;
and `000003` adds shared rate-limit persistence and durable outbox replay/dead-letter fields.
Migration `000004` adds external identities and one-time external-auth requests. A
legacy volume created before migration tracking is adopted as version 1 only after the runner
verifies the complete expected Slice 1 schema. Partial schemas fail closed.

Down migrations are intentionally operator-driven and are never run during startup. Roll them back
in reverse version order, stop Passage traffic, and back up PostgreSQL first. Roll back `000004`
before `000003` by running its down migration transactionally and removing version 4 from
`schema_migrations` in the same transaction. To roll back `000003`,
execute `backend/migrations/000003_reliability_controls.down.sql` transactionally and remove version
3 from `schema_migrations` in the same transaction; then do the same for `000002` before `000001`.
The `000001` rollback deliberately fails if later tables still exist instead of cascading into them.
These operations are destructive and should only be used during a coordinated rollback. To re-run a clean
bootstrap, stop the stack and remove only the named local volume with
`docker compose down -v`.

The hosted Passage account UI runs at `http://localhost:${PASSAGE_HOSTED_PORT:-3020}`.
It proxies `/api/*` to the API container so browser cookies remain on the
hosted UI origin; this avoids a cross-origin cookie/CORS dependency during
local development. The authorize flow redirects to this UI through
`PASSAGE_HOSTED_URL` and returns to the exact registered Heard or qurl callback.

## Fake email provider

The default `PASSAGE_EMAIL_PROVIDER=fake` never sends email. Verification and
password-reset messages are kept in memory by the development process. Inspect
them with:

```sh
curl 'http://localhost:8081/api/v1/dev/emails?email=you@example.com'
```

The fake provider is available only when `PASSAGE_ENV` is `development` or
`test`; production rejects `fake` during configuration validation. The
inspection endpoint is registered only when
`PASSAGE_ENABLE_DEV_EMAIL_API=true` is also explicit. Local Compose publishes
PostgreSQL, the API, and the hosted UI on `127.0.0.1` by default so tokens are
not exposed to the LAN. Set `PASSAGE_BIND_ADDRESS` deliberately if another
machine must connect.

## Google identity provider

Google is disabled until Heard configures its application-owned provider
connection through Passage's protected configuration API. Heard reads
`HEARD_GOOGLE_CLIENT_ID`, `HEARD_GOOGLE_CLIENT_SECRET`, and
`HEARD_GOOGLE_REDIRECT_URL` from Heard's environment and sends them once from
its backend during startup. Passage requires the same 32+-character
`PASSAGE_PROVIDER_CONFIGURATION_TOKEN` as the backend-to-backend credential,
encrypts the Google secret before persistence, and never returns it.

Create a Google OAuth web application and register the exact local redirect
`http://localhost:3020/api/v1/auth/external/google/callback`. The hosted origin
proxies the callback to Passage so its HTTP-only session cookie remains
first-party to the identity origin.

Products should not send customers to Passage's login page for this flow.
Render the provider button in the product and use the SDK's
`externalProviderHandoffUrl` / `ExternalProviderHandoffURL` helper.

## Production delivery and abuse controls

Production requires `PASSAGE_EMAIL_PROVIDER=smtp`, a TLS SMTP URL and sender,
`PASSAGE_RATE_LIMIT_BACKEND=postgres`, a 32-byte-or-longer
`PASSAGE_IDEMPOTENCY_SECRET`, an Ed25519 signing key, and a signed event webhook.
`smtp://` requires STARTTLS and `smtps://` uses implicit TLS. Passage never
follows event-webhook redirects. Configure `PASSAGE_TRUSTED_PROXY_CIDRS` only
for proxy networks you operate; forwarding headers from all other peers are
ignored. PostgreSQL rate-limit buckets are shared by every API replica and are
expired automatically.

Event delivery retries with exponential backoff and moves an event to the
dead-letter set after eight failures. Inspect and replay without changing
business data:

```sh
passage outbox list-dead
passage outbox replay 00000000-0000-4000-8000-000000000000
```

If no webhook is configured in development, the worker stays disabled and
events remain queued; they are never marked published merely because they were
logged.

## Seed/bootstrap

`scripts/bootstrap.ps1` (PowerShell) and `scripts/bootstrap.sh` (POSIX) create
`.env` from the example, start the full local runtime, and show service status.
The backend migrations seed the qurl and Heard product registrations. They do
not create a shared development password; register a local account and use
the fake verification message above. No seed credentials exist outside local
development.

Stop the runtime with `./scripts/bootstrap.sh down` or
`./scripts/bootstrap.ps1 -Down`.
