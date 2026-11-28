import { afterEach, describe, expect, it, vi } from "vitest";
import {
  authorizationRequestFromSearch,
  passageApi,
  returnToFromSearch,
  safeReturnTo,
} from "../lib/api";

const jsonResponse = (payload: unknown, status = 200) => ({
  ok: status >= 200 && status < 300,
  status,
  json: async () => payload,
});

afterEach(() => vi.unstubAllGlobals());

describe("hosted auth contract journeys", () => {
  it("registers with the OpenAPI payload and preserves a safe callback in the browser", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(
        jsonResponse({ user_id: "u-1", email: "alex@example.com", email_verified: false }, 201),
      );
    vi.stubGlobal("fetch", fetchMock);
    await passageApi.register({ email: "alex@example.com", password: "a-long-passphrase" });
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/auth/register",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({ email: "alex@example.com", password: "a-long-passphrase" }),
      }),
    );
    expect(safeReturnTo("/heard/onboarding?step=1")).toBe("/heard/onboarding?step=1");
    expect(safeReturnTo("https://evil.example")).toBe("/product");
    expect(returnToFromSearch("?return_to=%2Fqurl%2Fsave%3Fdraft%3D1")).toBe("/qurl/save?draft=1");
  });

  it("uses the exact organization activation path and product token contract", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ active_organization_id: "org-1" }))
      .mockResolvedValueOnce(
        jsonResponse({ access_token: "token", token_type: "Bearer", expires_in: 300 }),
      );
    vi.stubGlobal("fetch", fetchMock);
    await passageApi.switchOrganization("org-1");
    await passageApi.issueProductToken("heard");
    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/organizations/org-1/activate");
    expect(fetchMock.mock.calls[0][1]).toEqual(expect.objectContaining({ method: "POST" }));
    expect(fetchMock.mock.calls[1][0]).toBe("/api/v1/product-token");
    expect(fetchMock.mock.calls[1][1]).toEqual(
      expect.objectContaining({ body: JSON.stringify({ audience: "heard" }) }),
    );
  });

  it("uses non-enumerating verification resend and idempotent product onboarding contracts", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce({ ok: true, status: 202, json: async () => ({}) })
      .mockResolvedValueOnce(
        jsonResponse(
          {
            organization_id: "org-1",
            organization_name: "Acme",
            role: "owner",
            product_key: "heard",
          },
          201,
        ),
      );
    vi.stubGlobal("fetch", fetchMock);
    await passageApi.resendVerification({ email: "alex@example.com" });
    await passageApi.provisionProductAccess({ product_key: "heard", organization_name: "Acme" });
    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/auth/verification/resend");
    expect(fetchMock.mock.calls[0][1]).toEqual(
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({ email: "alex@example.com" }),
      }),
    );
    expect(fetchMock.mock.calls[1][0]).toBe("/api/v1/onboarding/product-access");
    expect(fetchMock.mock.calls[1][1].headers["Idempotency-Key"]).toBeTruthy();
  });

  it("surfaces structured API errors without leaking implementation details", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        jsonResponse(
          {
            code: "invalid_credentials",
            message: "Email or password is incorrect.",
            correlation_id: "req-1",
          },
          401,
        ),
      ),
    );
    await expect(
      passageApi.login({ email: "alex@example.com", password: "wrong" }),
    ).rejects.toMatchObject({
      status: 401,
      code: "invalid_credentials",
      message: "Email or password is incorrect.",
    });
  });

  it("preserves the allowlisted signup intent and workspace across hosted auth pages", () => {
    const query =
      "?client_id=heard&redirect_uri=https%3A%2F%2Fheard.example%2Fauth%2Fcallback&state=state-1&code_challenge=challenge-1&code_challenge_method=S256&intent=register&organization_name=Nom&login_hint=owner%40nom.com";
    const authorization = authorizationRequestFromSearch(query);
    expect(authorization).toContain("/api/v1/oauth/authorize?");
    expect(authorization).toContain("intent=register");
    expect(authorization).toContain("organization_name=Nom");
    expect(authorization).toContain("login_hint=owner%40nom.com");
    expect(
      authorizationRequestFromSearch(
        "?authorize_url=https%3A%2F%2Fevil.example%2Fapi%2Fv1%2Foauth%2Fauthorize%3Fclient_id%3Dheard",
      ),
    ).toBeNull();
  });

  it("recovers the full authorize request from Passage's unauthenticated return_to redirect", () => {
    vi.stubGlobal("window", { location: { origin: "https://auth.example" } });
    const authorize =
      "https://auth.example/api/v1/oauth/authorize?client_id=heard&redirect_uri=https%3A%2F%2Fheard.example%2Fauth%2Fcallback&state=s1&code_challenge=c1&code_challenge_method=S256";
    expect(authorizationRequestFromSearch(`?return_to=${encodeURIComponent(authorize)}`)).toContain(
      "client_id=heard",
    );
  });

  it("recovers a strict relative authorize continuation when issuer and hosted origins differ", () => {
    vi.stubGlobal("window", { location: { origin: "https://accounts.example" } });
    const authorize =
      "/api/v1/oauth/authorize?client_id=heard&redirect_uri=https%3A%2F%2Fheard.example%2Fauth%2Fcallback&state=s1&code_challenge=c1&code_challenge_method=S256";
    expect(authorizationRequestFromSearch(`?return_to=${encodeURIComponent(authorize)}`)).toContain(
      "client_id=heard",
    );
  });
});
