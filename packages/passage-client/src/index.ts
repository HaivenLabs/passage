/** Public, product-facing Passage integration types. */
export type Product = "passage" | "qurl" | "heard" | (string & {});

export interface PassageUser {
  id: string;
  email: string;
  emailVerified: boolean;
  displayName?: string;
  createdAt?: string;
}

export interface PassageOrganization {
  id: string;
  name: string;
  slug?: string;
  role?: string;
}

export interface PassageSession {
  id?: string;
  user: PassageUser;
  organization?: PassageOrganization;
  organizations?: PassageOrganization[];
  product?: Product;
  permissions?: string[];
  expiresAt?: string;
}

export interface PassageAccount {
  userId: string;
  email: string;
  emailVerified: boolean;
  activeOrganizationId?: string | null;
  roles: string[];
}

export interface RegisterResult {
  userId: string;
  email: string;
  emailVerified: boolean;
}
export interface LoginResult {
  userId: string;
  email: string;
}
export interface ProductToken {
  accessToken: string;
  tokenType: "Bearer";
  expiresIn: number;
}
export interface PKCEPair {
  codeVerifier: string;
  codeChallenge: string;
}
export interface ProductHandoffOptions {
  redirectUri?: string;
  state: string;
  codeChallenge: string;
}
export type ExternalIdentityProvider = "google" | "apple" | "github" | "linkedin" | "microsoft";
export interface AuthorizationCallback {
  code: string;
  state: string;
}

export interface PassageErrorPayload {
  code: string;
  message: string;
  details?: unknown;
  correlation_id?: string;
  field_errors?: Record<string, string[]>;
}

export class PassageError extends Error {
  readonly status: number;
  readonly payload: PassageErrorPayload;

  constructor(status: number, payload: PassageErrorPayload) {
    super(payload.message);
    this.name = "PassageError";
    this.status = status;
    this.payload = payload;
  }
}

export interface PassageClientOptions {
  baseUrl: string;
  /** Product identifier sent to Passage for access checks and callbacks. */
  product: Product;
  /** Optional browser cookie/session transport. */
  fetch?: typeof globalThis.fetch;
  /** Optional token for server-to-server calls. Never expose this in a browser bundle. */
  serviceToken?: string;
  /** Optional default request timeout. */
  timeoutMs?: number;
  /** Exact callback URI registered for this product in Passage. */
  callbackUri?: string;
}

export interface RegisterInput {
  email: string;
  password: string;
}

export interface LoginInput {
  email: string;
  password: string;
}

export interface AuthResult {
  session: PassageSession;
  redirectTo?: string;
}

export interface MutationOptions {
  csrfToken?: string;
  idempotencyKey?: string;
}

export interface OrganizationInput {
  name: string;
}

/**
 * Fetch-based Passage client. It intentionally has no framework or cookie
 * dependency, so it can be used by Next.js, Go-backed products, or workers.
 */
export class PassageClient {
  private readonly baseUrl: string;
  private readonly product: Product;
  private readonly requestFetch: typeof globalThis.fetch;
  private readonly serviceToken?: string;
  private readonly timeoutMs: number;
  private readonly callbackUri?: string;

  constructor(options: PassageClientOptions) {
    if (!options.baseUrl) throw new Error("Passage baseUrl is required");
    this.baseUrl = options.baseUrl.replace(/\/+$/, "");
    this.product = options.product;
    this.requestFetch = options.fetch ?? globalThis.fetch;
    this.serviceToken = options.serviceToken;
    this.timeoutMs = options.timeoutMs ?? 10000;
    this.callbackUri = options.callbackUri;
  }

  /** Build a hosted auth URL for frictionless product onboarding. */
  authUrl(action: "login" | "register", returnTo: string, state?: string): string {
    const url = new URL(`/${action === "register" ? "signup" : "login"}`, `${this.baseUrl}/`);
    url.searchParams.set("product", this.product);
    url.searchParams.set("return_to", returnTo);
    if (state) url.searchParams.set("state", state);
    return url.toString();
  }

  /** Build a one-time, PKCE-bound product handoff URL. */
  productHandoffUrl(options: ProductHandoffOptions): string {
    const redirectUri = options.redirectUri ?? this.callbackUri;
    validatePKCEInputs(redirectUri, options.state, options.codeChallenge);
    const url = new URL("/api/v1/oauth/authorize", `${this.baseUrl}/`);
    url.searchParams.set("client_id", this.product);
    url.searchParams.set("redirect_uri", redirectUri!);
    url.searchParams.set("state", options.state);
    url.searchParams.set("code_challenge", options.codeChallenge);
    url.searchParams.set("code_challenge_method", "S256");
    return url.toString();
  }

  /**
   * Start a provider-backed, PKCE-bound product handoff. Products render their
   * own button and wording; Passage remains the headless identity boundary.
   */
  externalProviderHandoffUrl(
    provider: ExternalIdentityProvider,
    options: ProductHandoffOptions,
  ): string {
    const authorization = new URL(this.productHandoffUrl(options));
    const url = new URL(`/api/v1/auth/external/${provider}/start`, `${this.baseUrl}/`);
    url.searchParams.set("return_to", `${authorization.pathname}${authorization.search}`);
    return url.toString();
  }

  exchangeProductAuthorizationCode(input: {
    code: string;
    redirectUri?: string;
    codeVerifier: string;
  }): Promise<ProductToken> {
    const redirectUri = input.redirectUri ?? this.callbackUri;
    if (!redirectUri)
      return Promise.reject(new Error("Passage callbackUri or redirectUri is required"));
    if (!isPKCEVerifier(input.codeVerifier))
      return Promise.reject(new Error("codeVerifier must be 43-128 RFC 7636 characters"));
    return this.post<Record<string, unknown>>("/api/v1/oauth/token", {
      grant_type: "authorization_code",
      code: input.code,
      client_id: this.product,
      redirect_uri: redirectUri,
      code_verifier: input.codeVerifier,
    }).then(normalizeProductToken);
  }

  register(input: RegisterInput, options?: MutationOptions): Promise<RegisterResult> {
    return this.post<Record<string, unknown>>("/api/v1/auth/register", input, options).then(
      normalizeRegister,
    );
  }

  verifyEmail(token: string): Promise<void> {
    return this.post<void>("/api/v1/auth/verify-email", { token });
  }

  login(input: LoginInput): Promise<LoginResult> {
    return this.post<Record<string, unknown>>("/api/v1/auth/login", input).then(normalizeLogin);
  }

  logout(options?: MutationOptions): Promise<void> {
    return this.request<void>("/api/v1/auth/logout", this.mutation("POST", options));
  }

  account(): Promise<PassageAccount | null> {
    return this.request<Record<string, unknown>>("/api/v1/account", { method: "GET" }, true).then(
      (value) => (value ? normalizeAccount(value) : null),
    );
  }

  /** Backwards-compatible identity name for product integrations. */
  currentSession(): Promise<PassageAccount | null> {
    return this.account();
  }

  async listOrganizations(): Promise<PassageOrganization[]> {
    const result = await this.request<{ organizations: PassageOrganization[] }>(
      "/api/v1/organizations",
      { method: "GET" },
    );
    return result.organizations;
  }

  createOrganization(
    input: OrganizationInput,
    options?: MutationOptions,
  ): Promise<PassageOrganization> {
    return this.post<PassageOrganization>("/api/v1/organizations", input, options);
  }

  activateOrganization(
    organizationId: string,
    options?: MutationOptions,
  ): Promise<{ activeOrganizationId: string }> {
    return this.request<Record<string, unknown>>(
      `/api/v1/organizations/${encodeURIComponent(organizationId)}/activate`,
      this.mutation("POST", options),
    ).then((value) => ({
      activeOrganizationId: String(value.active_organization_id ?? value.activeOrganizationId),
    }));
  }

  async listProducts(): Promise<Array<{ key: string; name: string }>> {
    const result = await this.request<{ products: Array<{ key: string; name: string }> }>(
      "/api/v1/products",
      { method: "GET" },
    );
    return result.products;
  }

  grantProductAccess(
    organizationId: string,
    productKey: Product,
    options?: MutationOptions,
  ): Promise<{ organizationId: string; productKey: string }> {
    return this.request<Record<string, unknown>>(
      `/api/v1/organizations/${encodeURIComponent(organizationId)}/product-access/${encodeURIComponent(productKey)}`,
      this.mutation("PUT", options),
    ).then((value) => ({
      organizationId: String(value.organization_id ?? value.organizationId),
      productKey: String(value.product_key ?? value.productKey),
    }));
  }

  issueProductToken(options?: MutationOptions): Promise<ProductToken> {
    return this.post<Record<string, unknown>>(
      "/api/v1/product-token",
      { audience: this.product },
      options,
    ).then(normalizeProductToken);
  }

  jwks(): Promise<unknown> {
    return this.request("/.well-known/jwks.json", { method: "GET" });
  }

  async checkProductAccess(
    organizationId: string,
    options?: MutationOptions,
  ): Promise<{ allowed: boolean; product: Product; organizationId: string }> {
    const account = await this.account();
    if (!account || account.activeOrganizationId !== organizationId) {
      return { allowed: false, product: this.product, organizationId };
    }
    try {
      await this.issueProductToken(options);
      return { allowed: true, product: this.product, organizationId };
    } catch (error) {
      if (error instanceof PassageError && error.status === 403) {
        return { allowed: false, product: this.product, organizationId };
      }
      throw error;
    }
  }

  /** Resolve a session and fail with a machine-readable error when unauthenticated. */
  async requireSession(): Promise<PassageAccount> {
    const session = await this.currentSession();
    if (!session) {
      throw new PassageError(401, {
        code: "unauthenticated",
        message: "A valid Passage session is required",
      });
    }
    return session;
  }

  private post<T>(path: string, body: unknown, options?: MutationOptions): Promise<T> {
    return this.request<T>(path, this.mutation("POST", options, body));
  }

  private mutation(method: string, options?: MutationOptions, body?: unknown): RequestInit {
    const headers = new Headers();
    if (options?.csrfToken) headers.set("x-csrf-token", options.csrfToken);
    if (options?.idempotencyKey) headers.set("idempotency-key", options.idempotencyKey);
    return { method, headers, body: body === undefined ? undefined : JSON.stringify(body) };
  }

  private async request<T>(path: string, init: RequestInit, allowEmpty = false): Promise<T> {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), this.timeoutMs);
    try {
      const headers = new Headers(init.headers);
      headers.set("accept", "application/json");
      if (init.body) headers.set("content-type", "application/json");
      if (this.serviceToken) headers.set("authorization", `Bearer ${this.serviceToken}`);
      const response = await this.requestFetch(`${this.baseUrl}${path}`, {
        ...init,
        headers,
        credentials: init.credentials ?? "include",
        signal: controller.signal,
      });
      if (
        response.status === 204 ||
        (allowEmpty && (response.status === 401 || response.status === 404))
      )
        return null as T;
      const text = await response.text();
      let payload: unknown = undefined;
      if (text) {
        try {
          payload = JSON.parse(text);
        } catch {
          payload = { message: text };
        }
      }
      if (!response.ok) {
        const error = (
          payload && typeof payload === "object" ? payload : {}
        ) as Partial<PassageErrorPayload>;
        throw new PassageError(response.status, {
          code: error.code ?? `http_${response.status}`,
          message: error.message ?? "Passage request failed",
          details: error.details,
          correlation_id: error.correlation_id,
          field_errors: error.field_errors,
        });
      }
      return payload as T;
    } finally {
      clearTimeout(timer);
    }
  }
}

export interface ProductIntegrationOptions extends PassageClientOptions {
  product: "qurl" | "heard";
}

/** Product-specific factory used by qurl and Heard. */
export function createProductPassageClient(options: ProductIntegrationOptions): PassageClient {
  return new PassageClient(options);
}

export function createPassageAuthRedirect(options: {
  baseUrl: string;
  product: "qurl" | "heard";
  action?: "login" | "register";
  returnTo: string;
  state?: string;
}): string {
  return new PassageClient({ baseUrl: options.baseUrl, product: options.product }).authUrl(
    options.action ?? "login",
    options.returnTo,
    options.state,
  );
}

/** Generate an RFC 7636 S256 verifier/challenge pair using Web Crypto. */
export async function createPKCEPair(): Promise<PKCEPair> {
  const bytes = new Uint8Array(32);
  globalThis.crypto.getRandomValues(bytes);
  const codeVerifier = base64url(bytes);
  const digest = await globalThis.crypto.subtle.digest(
    "SHA-256",
    new TextEncoder().encode(codeVerifier),
  );
  return { codeVerifier, codeChallenge: base64url(new Uint8Array(digest)) };
}

export function parseAuthorizationCallback(rawUrl: string): AuthorizationCallback {
  const url = new URL(rawUrl);
  const code = url.searchParams.get("code");
  const state = url.searchParams.get("state");
  if (!code || !state) throw new Error("Passage callback must include code and state");
  return { code, state };
}

function normalizeRegister(value: Record<string, unknown>): RegisterResult {
  return {
    userId: String(value.user_id ?? value.userId),
    email: String(value.email),
    emailVerified: Boolean(value.email_verified ?? value.emailVerified),
  };
}

function normalizeLogin(value: Record<string, unknown>): LoginResult {
  return { userId: String(value.user_id ?? value.userId), email: String(value.email) };
}

function normalizeAccount(value: Record<string, unknown>): PassageAccount {
  return {
    userId: String(value.user_id ?? value.userId),
    email: String(value.email),
    emailVerified: Boolean(value.email_verified ?? value.emailVerified),
    activeOrganizationId: (value.active_organization_id ?? value.activeOrganizationId) as
      string | null | undefined,
    roles: (value.roles as string[] | undefined) ?? [],
  };
}

function normalizeProductToken(value: Record<string, unknown>): ProductToken {
  return {
    accessToken: String(value.access_token ?? value.accessToken),
    tokenType: (value.token_type ?? value.tokenType ?? "Bearer") as "Bearer",
    expiresIn: Number(value.expires_in ?? value.expiresIn),
  };
}

function base64url(bytes: Uint8Array): string {
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function isPKCEVerifier(value: string): boolean {
  return value.length >= 43 && value.length <= 128 && /^[A-Za-z0-9._~-]+$/.test(value);
}

function validatePKCEInputs(
  redirectUri: string | undefined,
  state: string,
  challenge: string,
): void {
  if (!redirectUri) throw new Error("Passage callbackUri or redirectUri is required");
  if (!isPKCEVerifier(challenge) || challenge.length !== 43)
    throw new Error("codeChallenge must be a 43-character S256 challenge");
  if (state.length < 16 || state.length > 512) throw new Error("state must be 16-512 characters");
}
