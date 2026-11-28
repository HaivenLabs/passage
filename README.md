# Passage

Registration, identity, and access for products that should feel effortless
from the first click.

Passage is Haiven's shared identity platform for qurl, Heard, and future
products. It owns accounts, sessions, organizations, memberships, roles, and
product access; product services own their domain data and authorization.

## Start locally

```sh
cp .env.example .env
docker compose up --build -d
```

See [local development](docs/local-development.md) for prerequisites, fake
email inspection, seed data, and troubleshooting. See
[product integration](docs/integration.md) for TypeScript and Go clients.
The local API is available at `http://localhost:8081`; the hosted account UI
is available at `http://localhost:3020`.

The API applies embedded, forward-only PostgreSQL migrations on every startup and records versions in `schema_migrations`. This upgrades existing named volumes; Docker initdb scripts are not used as a migration mechanism. See [local development](docs/local-development.md) for legacy-volume adoption and coordinated down-migration behavior.

Runtime modes fail closed: `PASSAGE_ENV`, the email provider, and the rate-limit
backend must be explicit. Production uses TLS SMTP, PostgreSQL-backed shared
rate limits, keyed idempotency fingerprints, and a signed HTTPS event webhook.
See [local development and production controls](docs/local-development.md#production-delivery-and-abuse-controls).

## Packages

- `packages/passage-client`: dependency-light TypeScript product client.
- `packages/passage-go`: dependency-free Go HTTP client and session middleware.
- `docs/config.schema.json`: versioned environment/config contract.

## External identity

Google OIDC is the first external provider foundation. Product applications
render their own sign-in/sign-up controls and use the TypeScript or Go SDK's
headless, PKCE-bound provider handoff; provider tokens remain inside Passage.
Google is disabled until its client ID and secret are configured. Apple,
GitHub, LinkedIn, and Microsoft are planned, and the remaining Heard
white-label onboarding requirements are tracked in
[`docs/external-identity-plan.md`](docs/external-identity-plan.md).
