export type Product = "qurl" | "heard" | "passage";

export type User = {
  id: string;
  email: string;
  name?: string;
  emailVerified?: boolean;
};

export type Organization = {
  id: string;
  name: string;
  slug?: string;
  role?: string;
  productAccess?: Product[];
};

export type Session = {
  user: User;
  activeOrganization?: Organization;
  organizations?: Organization[];
};
type AccountResponse = {
  user_id: string;
  email: string;
  email_verified: boolean;
  active_organization_id: string | null;
  roles: string[];
};

type RequestOptions = Omit<RequestInit, "body"> & { body?: unknown };

export class PassageApiError extends Error {
  status: number;
  code?: string;
  constructor(message: string, status: number, code?: string) {
    super(message);
    this.name = "PassageApiError";
    this.status = status;
    this.code = code;
  }
}

const baseUrl = process.env.NEXT_PUBLIC_PASSAGE_API_URL ?? "";

async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const mutating = ["POST", "PUT", "PATCH", "DELETE"].includes(
    (options.method ?? "GET").toUpperCase(),
  );
  const csrf =
    typeof document !== "undefined"
      ? document.cookie
          .split("; ")
          .find((cookie) => cookie.startsWith("passage_csrf="))
          ?.slice("passage_csrf=".length)
      : undefined;
  const idempotency =
    mutating &&
    ([
      "/api/v1/auth/register",
      "/api/v1/organizations",
      "/api/v1/onboarding/product-access",
    ].includes(path) ||
      path.includes("/members") ||
      path.includes("/product-access/"))
      ? typeof crypto !== "undefined" && crypto.randomUUID
        ? crypto.randomUUID()
        : `${Date.now()}-${Math.random()}`
      : undefined;
  const response = await fetch(`${baseUrl}${path}`, {
    ...options,
    credentials: "include",
    headers: {
      "Content-Type": "application/json",
      Accept: "application/json",
      ...(mutating && csrf ? { "X-CSRF-Token": csrf } : {}),
      ...(idempotency ? { "Idempotency-Key": idempotency } : {}),
      ...(options.headers ?? {}),
    },
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
  });
  if (response.ok) {
    if (response.status === 204) return undefined as T;
    return response.json() as Promise<T>;
  }
  let message = "Something went wrong. Please try again.";
  let code: string | undefined;
  try {
    const payload = (await response.json()) as {
      error?: { message?: string; code?: string };
      message?: string;
      code?: string;
    };
    message = payload.error?.message ?? payload.message ?? message;
    code = payload.error?.code ?? payload.code;
  } catch {
    /* preserve the user-safe default */
  }
  throw new PassageApiError(message, response.status, code);
}

export const passageApi = {
  register: (body: { email: string; password: string }) =>
    request<{ user_id: string; email: string; email_verified: boolean }>("/api/v1/auth/register", {
      method: "POST",
      body,
    }),
  login: (body: { email: string; password: string }) =>
    request<{ user_id: string; email: string }>("/api/v1/auth/login", { method: "POST", body }),
  logout: () => request<void>("/api/v1/auth/logout", { method: "POST" }),
  verifyEmail: (body: { token: string }) =>
    request<void>("/api/v1/auth/verify-email", { method: "POST", body }),
  resendVerification: (body: { email: string }) =>
    request<void>("/api/v1/auth/verification/resend", { method: "POST", body }),
  requestPasswordReset: (body: { email: string }) =>
    request<void>("/api/v1/auth/password-reset/request", { method: "POST", body }),
  resetPassword: (body: { token: string; password: string }) =>
    request<void>("/api/v1/auth/password-reset/confirm", { method: "POST", body }),
  me: async () => {
    const account = await request<AccountResponse>("/api/v1/account", { method: "GET" });
    const result = await request<{ organizations: Organization[] }>("/api/v1/organizations", {
      method: "GET",
    });
    const activeOrganization = result.organizations.find(
      (org) => org.id === account.active_organization_id,
    );
    return {
      user: { id: account.user_id, email: account.email, emailVerified: account.email_verified },
      activeOrganization,
      organizations: result.organizations,
    } satisfies Session;
  },
  createOrganization: (body: { name: string }) =>
    request<Organization>("/api/v1/organizations", { method: "POST", body }),
  provisionProductAccess: (body: { product_key: "heard" | "qurl"; organization_name?: string }) =>
    request<{
      organization_id: string;
      organization_name: string;
      role: string;
      product_key: string;
    }>("/api/v1/onboarding/product-access", { method: "POST", body }),
  switchOrganization: async (organizationId: string) => {
    await request<{ active_organization_id: string }>(
      `/api/v1/organizations/${encodeURIComponent(organizationId)}/activate`,
      { method: "POST" },
    );
    return { organizationId };
  },
  organizations: () =>
    request<{ organizations: Organization[] }>("/api/v1/organizations", { method: "GET" }),
  productAccess: async () => {
    const result = await request<{ products: Array<{ key: Product; name: string }> }>(
      "/api/v1/products",
      { method: "GET" },
    );
    const products = await Promise.all(
      result.products.map(async (product) => {
        if (product.key === "passage")
          return { ...product, description: "Manage your secure Haiven identity.", granted: true };
        try {
          await request<{ access_token: string }>("/api/v1/product-token", {
            method: "POST",
            body: { audience: product.key },
          });
          return {
            ...product,
            description:
              product.key === "qurl"
                ? "Create and manage beautiful QR experiences."
                : "Turn guest feedback into loyalty.",
            granted: true,
          };
        } catch {
          return {
            ...product,
            description:
              product.key === "qurl"
                ? "Create and manage beautiful QR experiences."
                : "Turn guest feedback into loyalty.",
            granted: false,
          };
        }
      }),
    );
    return { products };
  },
  issueProductToken: (audience: "heard" | "qurl") =>
    request<{ access_token: string; token_type: string; expires_in: number }>(
      "/api/v1/product-token",
      { method: "POST", body: { audience } },
    ),
};

export function safeReturnTo(value: string | null | undefined, fallback = "/product") {
  if (!value || !value.startsWith("/") || value.startsWith("//") || value.includes("\\"))
    return fallback;
  return value;
}

export function returnToFromSearch(search: string) {
  const query = new URLSearchParams(search);
  return safeReturnTo(query.get("returnTo") ?? query.get("return_to"));
}

const requiredOAuthKeys = [
  "client_id",
  "redirect_uri",
  "state",
  "code_challenge",
  "code_challenge_method",
] as const;
const optionalOAuthKeys = ["intent", "organization_name", "login_hint"] as const;

/**
 * Preserve the OAuth authorize request while a user moves through login,
 * signup, and email verification. Only Passage's own authorize path is
 * accepted; arbitrary return URLs are never turned into navigation targets.
 */
export function authorizationRequestFromSearch(search: string): string | null {
  const query = new URLSearchParams(search);
  const encoded = query.get("authorize_url") ?? query.get("return_to");
  const currentOrigin = typeof window === "undefined" ? "" : window.location.origin;
  let source: URL | null = null;
  if (encoded) {
    try {
      source = new URL(encoded, currentOrigin || "http://passage.invalid");
    } catch {
      return null;
    }
  }
  if (
    source &&
    (!currentOrigin ||
      source.origin !== currentOrigin ||
      source.pathname !== "/api/v1/oauth/authorize")
  )
    return null;
  const values = source ? source.searchParams : query;
  if (requiredOAuthKeys.some((key) => !values.get(key))) return null;
  const target = new URL(
    "/api/v1/oauth/authorize",
    typeof window === "undefined" ? "http://passage.invalid" : window.location.origin,
  );
  requiredOAuthKeys.forEach((key) => target.searchParams.set(key, values.get(key)!));
  optionalOAuthKeys.forEach((key) => {
    const value = values.get(key);
    if (value) target.searchParams.set(key, value);
  });
  return `${target.pathname}?${target.searchParams.toString()}`;
}

export function authorizationClientFromSearch(search: string): Product | null {
  const authorization = authorizationRequestFromSearch(search);
  if (!authorization) {
    const product = new URLSearchParams(search).get("product");
    return product === "qurl" || product === "heard" ? product : null;
  }
  const client = new URL(authorization, "http://passage.invalid").searchParams.get("client_id");
  return client === "heard" || client === "qurl" ? client : null;
}

export function authContinuationHref(action: "login" | "signup", search: string): string {
  const authorization = authorizationRequestFromSearch(search);
  const route = action === "signup" ? "register" : action;
  if (authorization) return `/${route}?authorize_url=${encodeURIComponent(authorization)}`;
  const query = new URLSearchParams(search);
  const continuation = new URLSearchParams();
  const returnTo = query.get("returnTo") ?? query.get("return_to");
  if (returnTo) continuation.set("returnTo", safeReturnTo(returnTo));
  const product = query.get("product");
  if (product === "qurl" || product === "heard") continuation.set("product", product);
  const suffix = continuation.toString();
  return `/${route}${suffix ? `?${suffix}` : ""}`;
}

export function productName(product: Product) {
  return product === "qurl" ? "qurl" : product === "heard" ? "Heard" : "Passage";
}
