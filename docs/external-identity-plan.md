# External identity provider rollout

Status: Google platform sign-in and explicit Heard-branded Google signup are
implemented. Apple, GitHub, LinkedIn, and Microsoft remain planned.

## Goal and user story

Passage provides Google, Apple, GitHub, LinkedIn, and Microsoft sign-in and
sign-up as a platform capability. A Heard customer sees Heard's interface and
copy throughout; Passage remains the identity, account, session, and claims
boundary and does not become a visible step in Heard's customer experience.

## Platform contract

Products render provider controls themselves and use the TypeScript or Go SDK
to create a PKCE-bound external-provider handoff. Passage validates the
application and exact callback, performs the provider exchange, resolves a
Passage-owned user ID from `(provider, subject)`, and returns the normal
one-time product authorization code. Products never receive provider tokens or
read Passage tables.

The external provider handoff preserves an explicit `login` or `register`
intent from the product. A previously unknown `(provider, subject)` is rejected
with `identity_not_registered` during sign-in; Passage never turns sign-in into
signup or links by matching email. During explicit signup, a verified provider
identity may create a new Passage user only when its email is not already in
use, after which the requested product organization, owner membership, active
context, and grant are created atomically and audited.

Provider credentials, consent-screen branding, allowed callback URIs, and
enabled providers must ultimately be application-scoped. This allows Heard to
present Heard branding without coupling Passage domain code to Heard.

## Google slice

Implemented:

- Google OIDC authorization-code flow using `openid email profile` only.
- Cryptographic ID-token verification for signature, issuer, audience,
  expiration, issued-at time, nonce, stable `sub`, and verified email.
- One-time, expiring server-side state and nonce records.
- External identities stored separately from Passage user IDs.
- Verified-email identity validation, pre-linked identity resolution, session
  creation, rate limiting, provider-failure logging, and configuration that
  fails closed. Sign-in never provisions or links an unknown identity; signup
  never links to an existing account merely because email matches.
- Headless TypeScript and Go SDK URL builders so Heard owns the visible UI.
- Application-scoped Google credentials configured by the owning product over
  a service-authenticated API. Passage encrypts client secrets before database
  persistence and never returns them.
- Heard-branded Google controls that hand off directly to Google through a
  Heard-owned auth origin, without rendering Passage UI.
- Full product authorization validation before Google, with cancellation and
  provider errors returned to Heard's exact registered callback.
- Explicit Heard registration intent that creates the new provider identity and
  product owner organization without a Passage-branded screen.
- OpenAPI, config, migrations, contract tests, and local setup documentation.

Remaining production work:

- Replace database-encrypted application credentials with the production
  secret-provider abstraction before adding a second customer.
- Deferred secret-manager wiring note (2026-08-20): Heard's Google OAuth client
  secret has been created in Google Secret Manager as
  `heard-secret-google-oauth`. Do not copy its value into this repository or
  Passage's database. When production deployment is selected, grant Passage's
  runtime identity least-privilege accessor rights to that secret and store an
  application-scoped secret reference for the `heard` + `google` provider
  connection. The GCP project ID, Google OAuth client ID, runtime target, and
  version policy still need to be supplied.
- Extend the cross-repository acceptance suite beyond the current explicit
  Google signup, returning-user, unknown-identity rejection, organization
  provisioning, PKCE, tenant-isolation, and no-Passage-screen coverage to add
  cancellation, provider outage, state replay, and authenticated account linking.
- Add Cross-Account Protection handling when production operations require it.

## Provider sequence

1. Google — finish the Heard headless onboarding acceptance criteria above.
2. Microsoft — OIDC for work/school and personal Microsoft accounts; tenant
   policy is application configuration.
3. GitHub — OAuth authorization code plus verified primary-email lookup.
4. Apple — OIDC with signed client-secret rotation and first-consent name
   capture; account for Apple's relay addresses.
5. LinkedIn — OIDC where available for the application, requesting only basic
   identity and email scopes.

Each provider must implement the same provider interface and pass shared
contract tests for state, nonce where supported, issuer/audience, stable
subject mapping, verified-email policy, timeout, cancellation, replay, key
rotation, and provider outage.

## Data, events, permissions, and isolation

- Passage UUIDs remain canonical; external subjects are unique only with their
  provider.
- Provider credentials and configuration are application-scoped. One Passage
  customer cannot use or observe another application's provider setup.
- `external_identity.linked` version 1 is emitted without provider tokens or
  unnecessary profile data. Authentication and linking are audit-visible.
- Linking an external identity to an already-authenticated account will require
  recent authentication and CSRF protection when an account-settings API is
  added.

## Failure modes and observability

Passage returns structured, non-sensitive failures for disabled providers,
invalid product requests, cancellation, expired/replayed state, invalid ID
tokens, identity conflicts, and upstream unavailability. Logs include request
ID and provider but never codes, tokens, nonce, subject, email, or secrets.
Metrics should count start/success/cancel/failure by provider and application;
traces should cover the exchange without recording sensitive values.

When an external provider callback carries a known but expired, unused state,
Passage consumes that state and returns `provider_session_expired` through the
original product callback. The consumer can present its own retry screen. A
missing, replayed, or otherwise untrusted state remains a safe hosted error.

## Definition of done

All five providers are not “provided” until their application-scoped config,
headless SDK flow, account linking, tests, docs, failure handling, audit/event
coverage, and Heard-style white-label acceptance test pass. Google is the first
implemented provider and Heard is the first white-label consumer.
