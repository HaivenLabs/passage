# Passage integration contract

The OpenAPI 3.1 document is the canonical HTTP contract. Browser clients authenticate with an opaque `passage_session` cookie. Passage stores only SHA-256 hashes of session values. State-changing cookie-authenticated calls require the double-submit `passage_csrf` cookie value in `X-CSRF-Token`.

Products obtain a 5-minute EdDSA JWT from `POST /api/v1/product-token` and verify it offline with `/.well-known/jwks.json`. Required verification: EdDSA algorithm only; `iss` exactly the configured Passage issuer; `aud` exactly `heard` or `qurl`; unexpired `exp`; present `sub`, `org_id`, `roles`, and `products`; requested audience must appear in `products`. `sub` and `org_id` are UUID strings. Tokens are not browser sessions and must never be accepted by Passage cookie endpoints.

Cross-domain browser handoff uses `GET /api/v1/oauth/authorize` and `POST /api/v1/oauth/token`. Callback URIs are exact registered values. Authorize returns a random two-minute code plus caller state; state is preserved but never trusted. Passage stores only the code SHA-256 hash. Exchange requires the original client, redirect URI, and S256 PKCE verifier, atomically consumes the code, and only then issues the product JWT. JWTs and verifiers never appear in browser redirect URLs.

External identity starts through `GET /api/v1/auth/external/{provider}/start`
with a relative product-authorization continuation. Products own the visible
UI and use the SDK helper; Passage exchanges provider codes, validates identity
assertions, establishes its session, and resumes the existing PKCE handoff.
Provider access and ID tokens never cross into product applications.

Mutating create/grant endpoints accept `Idempotency-Key`; product onboarding requires it. Passage serializes a principal/operation/key inside the business transaction, so concurrent retries cannot commit duplicate state. Request fingerprints are keyed HMACs rather than fast password-derived hashes. Reusing a key for a different request is rejected. All errors use the documented error shape and echo `X-Request-ID` as `correlation_id`.

Fake email delivery is allowed only with an explicit development/test environment and provider selection. Its token-inspection API additionally requires `PASSAGE_ENABLE_DEV_EMAIL_API=true`; production rejects either fake delivery or the inspection flag. SMTP delivery requires TLS. Verification resend always returns `202` to avoid account enumeration.

Outbox events use the version-1 envelope schemas in this directory and are delivered as signed HTTPS webhooks. `event_id` is also the receiver idempotency key. Redirects are rejected, delivery is retried with bounded exponential backoff, and events move to a dead-letter state after eight failures. Operators can inspect or replay them with `passage outbox list-dead` and `passage outbox replay <event-id>...`.
