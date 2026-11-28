"use client";

import Link from "next/link";
import type { Route } from "next";
import type { FormEvent } from "react";
import { useEffect, useState } from "react";
import { AuthError, AuthFrame } from "../../components/AuthFrame";
import type { Product } from "../../lib/api";
import {
  authContinuationHref,
  authorizationClientFromSearch,
  authorizationRequestFromSearch,
  passageApi,
  PassageApiError,
  returnToFromSearch,
  safeReturnTo,
} from "../../lib/api";

export const dynamic = "force-dynamic";

export default function LoginPage() {
  const [returnTo, setReturnTo] = useState("/product");
  const [signupHref, setSignupHref] = useState("/register");
  const [resetHref, setResetHref] = useState("/reset");
  const [product, setProduct] = useState<Product | null>(null);
  useEffect(() => {
    setReturnTo(returnToFromSearch(window.location.search));
    setSignupHref(authContinuationHref("signup", window.location.search));
    const authorization = authorizationRequestFromSearch(window.location.search);
    setProduct(authorizationClientFromSearch(window.location.search));
    if (authorization) {
      const hint = new URL(authorization, window.location.origin).searchParams.get("login_hint");
      if (hint) setEmail(hint);
    }
    setResetHref(
      authorization ? `/reset?authorize_url=${encodeURIComponent(authorization)}` : "/reset",
    );
  }, []);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function submit(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await passageApi.login({ email: email.trim(), password });
      const authorization = authorizationRequestFromSearch(window.location.search);
      window.location.assign(authorization ?? safeReturnTo(returnTo));
    } catch (e) {
      setError(
        e instanceof PassageApiError
          ? e.message
          : "We could not sign you in. Check your details and try again.",
      );
      setBusy(false);
    }
  }
  return (
    <AuthFrame
      product={product}
      title="Welcome back"
      description={
        product === "heard"
          ? "Sign in securely and return directly to your heard workspace."
          : product === "qurl"
            ? "Sign in securely and return to your QR studio."
            : "Sign in once and keep your work moving across Haiven."
      }
    >
      <h2>Sign in</h2>
      <p className="subtitle">
        New here?{" "}
        <Link className="small-link" href={signupHref as Route}>
          Create an account
        </Link>
      </p>
      <form className="form-stack" onSubmit={submit}>
        <AuthError message={error} />
        <div className="field">
          <label htmlFor="email">Email address</label>
          <input
            id="email"
            type="email"
            required
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            autoComplete="email"
            autoFocus
            placeholder="you@company.com"
          />
        </div>
        <div className="field">
          <div className="inline-row">
            <label htmlFor="password">Password</label>
            <Link className="small-link" href={resetHref as Route}>
              Forgot password?
            </Link>
          </div>
          <input
            id="password"
            type="password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoComplete="current-password"
          />
        </div>
        <button className="button full" disabled={busy}>
          {busy ? "Signing you in…" : "Sign in"}
        </button>
      </form>
    </AuthFrame>
  );
}
