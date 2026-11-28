import test from "node:test";
import assert from "node:assert/strict";
import {
  PassageClient,
  PassageError,
  createPKCEPair,
  parseAuthorizationCallback,
} from "../src/index.js";

test("auth URL carries product and return destination", () => {
  const client = new PassageClient({ baseUrl: "http://localhost:8080/", product: "heard" });
  const url = new URL(client.authUrl("register", "http://localhost:3000/onboarding", "abc"));
  assert.equal(url.pathname, "/signup");
  assert.equal(url.searchParams.get("product"), "heard");
  assert.equal(url.searchParams.get("return_to"), "http://localhost:3000/onboarding");
  assert.equal(url.searchParams.get("state"), "abc");
});

test("normalizes structured API errors", async () => {
  const client = new PassageClient({
    baseUrl: "http://passage.test",
    product: "qurl",
    fetch: async () =>
      new Response(
        JSON.stringify({ code: "invalid_credentials", message: "Nope", correlation_id: "c1" }),
        { status: 401 },
      ),
  });
  await assert.rejects(
    () => client.login({ email: "x@example.com", password: "bad" }),
    (error: unknown) => {
      assert.ok(error instanceof PassageError);
      assert.equal(error.status, 401);
      assert.equal(error.payload.code, "invalid_credentials");
      assert.equal(error.payload.correlation_id, "c1");
      return true;
    },
  );
});

test("requires a session", async () => {
  const client = new PassageClient({
    baseUrl: "http://passage.test",
    product: "heard",
    fetch: async () => new Response("", { status: 404 }),
  });
  await assert.rejects(
    () => client.requireSession(),
    (error: unknown) => error instanceof PassageError && error.status === 401,
  );
});

test("creates a PKCE handoff URL with the registered callback", async () => {
  const pkce = await createPKCEPair();
  assert.equal(pkce.codeVerifier.length, 43);
  assert.equal(pkce.codeChallenge.length, 43);
  const client = new PassageClient({
    baseUrl: "http://passage.test",
    product: "heard",
    callbackUri: "http://localhost:3010/api/v1/auth/callback",
  });
  const url = new URL(
    client.productHandoffUrl({
      state: "state-with-at-least-16",
      codeChallenge: pkce.codeChallenge,
    }),
  );
  assert.equal(url.pathname, "/api/v1/oauth/authorize");
  assert.equal(url.searchParams.get("client_id"), "heard");
  assert.equal(url.searchParams.get("redirect_uri"), "http://localhost:3010/api/v1/auth/callback");
  assert.equal(url.searchParams.get("code_challenge_method"), "S256");
  assert.deepEqual(
    parseAuthorizationCallback("http://localhost/callback?code=once&state=state-with-at-least-16"),
    { code: "once", state: "state-with-at-least-16" },
  );
});

test("creates a headless Google handoff while Heard owns the visible UI", async () => {
  const pkce = await createPKCEPair();
  const client = new PassageClient({
    baseUrl: "https://identity.haiven.test",
    product: "heard",
    callbackUri: "https://heard.test/auth/callback",
  });
  const url = new URL(
    client.externalProviderHandoffUrl("google", {
      state: "state-with-at-least-16",
      codeChallenge: pkce.codeChallenge,
    }),
  );
  assert.equal(url.pathname, "/api/v1/auth/external/google/start");
  const continuation = new URL(url.searchParams.get("return_to")!, "https://identity.haiven.test");
  assert.equal(continuation.pathname, "/api/v1/oauth/authorize");
  assert.equal(continuation.searchParams.get("client_id"), "heard");
  assert.equal(continuation.searchParams.get("redirect_uri"), "https://heard.test/auth/callback");
});

test("exchanges a one-time code with the verifier and exact redirect URI", async () => {
  let request: Request | undefined;
  const client = new PassageClient({
    baseUrl: "http://passage.test",
    product: "qurl",
    callbackUri: "http://localhost:3000/api/v1/auth/passage/callback",
    fetch: async (_input, init) => {
      request = new Request("http://passage.test/api/v1/oauth/token", init);
      return new Response(
        JSON.stringify({ access_token: "jwt", token_type: "Bearer", expires_in: 300 }),
        { status: 200 },
      );
    },
  });
  const token = await client.exchangeProductAuthorizationCode({
    code: "once",
    codeVerifier: "a".repeat(43),
  });
  assert.equal(token.accessToken, "jwt");
  const body = JSON.parse(await request!.text()) as Record<string, string>;
  assert.equal(body.grant_type, "authorization_code");
  assert.equal(body.redirect_uri, "http://localhost:3000/api/v1/auth/passage/callback");
  await assert.rejects(() =>
    client.exchangeProductAuthorizationCode({ code: "replayed", codeVerifier: "short" }),
  );
});
