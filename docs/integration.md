# Product integration

Passage is the shared identity boundary for qurl and Heard. Products must use
the HTTP API or one of the clients in `packages/`; they must not read Passage
tables directly.

## TypeScript

```ts
import {
  createProductPassageClient,
  createPKCEPair,
  parseAuthorizationCallback,
} from "@haiven/passage-client";

const passage = createProductPassageClient({
  baseUrl: process.env.PASSAGE_URL!,
  product: "heard",
  callbackUri: "http://localhost:3010/api/v1/auth/callback",
});

const account = await passage.requireSession();
const token = await passage.issueProductToken({ csrfToken });
// Send token.accessToken to the product API as Authorization: Bearer ...
```

For a browser onboarding link, use `passage.authUrl("register", returnTo)`.
The client sends `product`, `return_to`, and optional `state` to the hosted
Passage auth surface so a product can onboard without an unnecessary
walkthrough step.

## Go

```go
client, _ := passage.NewClient(passage.ClientOptions{
    BaseURL: os.Getenv("PASSAGE_URL"),
    Product: passage.ProductHeard,
})
account, err := client.SessionFromRequest(r)
```

`RequireSession` only establishes identity. Heard and qurl must still enforce
their own resource-level permissions and tenant boundaries.

To obtain a product-scoped token after the browser session is authenticated:

```go
token, err := client.IssueProductToken(r.Context(), r.Cookies(), passage.MutationOptions{CSRFToken: csrfToken})
```

The token is an EdDSA JWT valid for five minutes. Its issuer is the configured
Passage issuer, its audience is exactly `heard` or `qurl`, and it contains the
user UUID (`sub`), active organization UUID (`org_id`), roles, products, `iat`,
`exp`, and `kid=passage-ed25519-1`. Products verify the signature using
`/.well-known/jwks.json`; they must reject a wrong issuer, audience, expiry, or
missing organization claim.

## Cookie and token boundaries

Web products use the secure, HTTP-only Passage session cookie plus the
non-HTTP-only `passage_csrf` cookie for the `X-CSRF-Token` header. Server-side
service calls may use `Authorization: Bearer <service-token>`; service tokens
must be scoped, rotated, and kept out of browser bundles. Products should not
copy or persist session secrets.

## qurl and QR generation

qurl may create direct QR codes anonymously. When a user chooses to save a
project, qurl redirects to Passage and returns to qurl with the authenticated
session. qurl still owns destination URLs and QR payloads; Passage only owns
identity and access.

## Heard onboarding

Heard redirects a new restaurant operator to Passage registration, then uses
the returned organization context to create its product-owned restaurant and
location records. Guest feedback routes never require Passage authentication.

When an authenticated user reaches product authorization without an active
organization or grant, Passage redirects to its hosted product-onboarding
screen. A user with no memberships may atomically create exactly one first
organization, become its owner, activate it, and grant the requesting product.
An existing active organization may self-enable a product only when the caller
is an owner or admin. Users with memberships but no active organization must
select an existing organization; the bootstrap path cannot be reused to create
arbitrary additional tenants. Products never write Passage tables or accept an
organization identifier supplied by the browser: they consume only the signed
`org_id`, role, and product claims returned by the normal PKCE flow.

## One-time PKCE product handoff

For an already-authenticated user saving work in qurl or entering Heard admin,
generate a verifier/challenge pair and redirect to Passage:

```ts
const pkce = await createPKCEPair();
const url = passage.productHandoffUrl({
  state: crypto.randomUUID() + crypto.randomUUID(),
  codeChallenge: pkce.codeChallenge,
});
```

The client ID is the configured product (`heard` or `qurl`). Passage requires
the callback URI to be an exact registered match, returns only a short-lived
one-time `code` and the unchanged `state`, and binds the code to the S256
challenge. At the callback, verify the stored state before exchanging:

```ts
const callback = parseAuthorizationCallback(request.url);
// Compare callback.state with the state kept in the initiating session.
const token = await passage.exchangeProductAuthorizationCode({
  code: callback.code,
  codeVerifier: pkce.codeVerifier,
});
```

The authorization code expires after two minutes and is consumed atomically;
replay, a wrong verifier, a changed redirect URI, or a wrong client ID must be
treated as an invalid grant. Never treat `state` as authorization.

The Go client exposes the same flow through `GeneratePKCE`,
`ProductHandoffURL`, and `ExchangeProductAuthorizationCode`.

### Headless Google handoff

Heard owns the visible sign-in/sign-up button, copy, loading state, and errors.
After generating the same PKCE pair and storing the verifier/state in Heard's
server-side session, redirect the browser to:

```ts
const url = passage.externalProviderHandoffUrl("google", {
  state: crypto.randomUUID() + crypto.randomUUID(),
  codeChallenge: pkce.codeChallenge,
});
```

Passage handles Google and returns to Heard's existing exact callback with the
normal one-time code. Heard verifies state and exchanges it exactly as above;
Google tokens never enter Heard. Do not use a Passage-hosted page in Heard's
normal customer journey. First-time organization provisioning is tracked in
`external-identity-plan.md` and must be completed before treating the full
white-label signup journey as production-ready.

Registered local callbacks are configured as comma-separated
`PASSAGE_HEARD_CALLBACK_URIS` and `PASSAGE_QURL_CALLBACK_URIS` values in
`.env.example`; migration `000002_product_handoffs` registers the same defaults in the
`applications` table. Production deployments must register their exact HTTPS
callback URI in Passage before shipping the product.
