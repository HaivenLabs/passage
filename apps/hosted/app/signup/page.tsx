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
} from "../../lib/api";

export const dynamic = "force-dynamic";

export default function SignupPage() {
  const [returnTo, setReturnTo] = useState("/product");
  const [loginHref, setLoginHref] = useState("/login");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [product, setProduct] = useState<Product | null>(null);
  useEffect(() => {
    setReturnTo(returnToFromSearch(window.location.search));
    setLoginHref(authContinuationHref("login", window.location.search));
    setProduct(authorizationClientFromSearch(window.location.search));
  }, []);
  async function submit(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await passageApi.register({ email: email.trim(), password });
      const authorization = authorizationRequestFromSearch(window.location.search);
      const continuation = authorization
        ? `&authorize_url=${encodeURIComponent(authorization)}`
        : "";
      window.location.assign(
        `/verify?email=${encodeURIComponent(email.trim())}&returnTo=${encodeURIComponent(returnTo)}${continuation}`,
      );
    } catch (e) {
      setError(
        e instanceof PassageApiError
          ? e.message
          : "We could not create your account. Please try again.",
      );
      setBusy(false);
    }
  }
  return (
    <AuthFrame
      product={product}
      title={product === "heard" ? "Create your heard account" : product === "qurl" ? "Start creating with qurl" : "Create your account"}
      description={
        product === "heard"
          ? "Verify your email, then return directly to the restaurant workspace you just named."
          : product === "qurl"
            ? "Create your account, verify your email, and get straight to your QR studio."
            : "Create your Haiven account once. We will take you right back to the product you came from."
      }
    >
      <h2>Create an account</h2>
      <p className="subtitle">
        Already have one?{" "}
        <Link className="small-link" href={loginHref as Route}>
          Sign in
        </Link>
      </p>
      <form className="form-stack" onSubmit={submit}>
        <AuthError message={error} />
        <div className="field">
          <label htmlFor="email">{product === "heard" ? "Work email" : "Email address"}</label>
          <input
            id="email"
            type="email"
            required
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            autoComplete="email"
            placeholder={product === "heard" ? "you@restaurant.com" : "you@example.com"}
          />
        </div>
        <div className="field">
          <label htmlFor="password">Password</label>
          <input
            id="password"
            type="password"
            required
            minLength={12}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoComplete="new-password"
            placeholder="At least 12 characters"
          />
          <span className="field-help">
            Use 12 or more characters. A passphrase is easiest to remember.
          </span>
        </div>
        <button className="button full" disabled={busy}>
          {busy ? "Creating your account…" : "Create account"}
        </button>
        <div className="form-footer">
          {product === "heard" ? "Your identity is secured by Haiven and your restaurant experience stays heard-branded." : product === "qurl" ? "Your account stays connected to your qurl workspace." : "One secure account for your Haiven products."}
        </div>
      </form>
    </AuthFrame>
  );
}
