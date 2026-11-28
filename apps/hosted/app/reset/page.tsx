"use client";

import type { FormEvent } from "react";
import { useEffect, useState } from "react";
import { AuthError, AuthFrame } from "../../components/AuthFrame";
import { authContinuationHref, passageApi, PassageApiError } from "../../lib/api";
import Link from "next/link";
import type { Route } from "next";

export const dynamic = "force-dynamic";

export default function ResetPage() {
  const [token, setToken] = useState<string | null>(null);
  const [loginHref, setLoginHref] = useState("/login");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [done, setDone] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const query = new URLSearchParams(window.location.search);
    setToken(query.get("token"));
    setLoginHref(authContinuationHref("login", window.location.search));
  }, []);
  async function submit(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      if (token) {
        await passageApi.resetPassword({ token, password });
        setDone(true);
      } else {
        await passageApi.requestPasswordReset({ email: email.trim() });
        setDone(true);
      }
    } catch (e) {
      setError(
        e instanceof PassageApiError
          ? e.message
          : "We could not complete that request. Please try again.",
      );
      setBusy(false);
    }
  }
  return (
    <AuthFrame
      eyebrow="Account recovery"
      title={token ? "Set a new password" : "Find your way back in"}
      description={
        token
          ? "Choose a new password, then sign in with your updated details."
          : "Enter your email and we will send a secure password reset link."
      }
    >
      <h2>{token ? "New password" : "Reset your password"}</h2>
      {done ? (
        <>
          <div className="notice success">
            {token
              ? "Your password has been updated."
              : "If an account exists for that email, a reset link is on its way."}
          </div>
          <p className="subtitle" style={{ marginTop: 22 }}>
            <Link className="button full" href={loginHref as Route}>
              Back to sign in
            </Link>
          </p>
        </>
      ) : (
        <form className="form-stack" onSubmit={submit}>
          <AuthError message={error} />
          {token ? (
            <div className="field">
              <label htmlFor="password">New password</label>
              <input
                id="password"
                type="password"
                minLength={12}
                required
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                autoComplete="new-password"
                placeholder="At least 12 characters"
              />
            </div>
          ) : (
            <div className="field">
              <label htmlFor="email">Email address</label>
              <input
                id="email"
                type="email"
                required
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                autoComplete="email"
                placeholder="you@company.com"
              />
            </div>
          )}
          <button className="button full" disabled={busy}>
            {busy ? "Sending…" : token ? "Update password" : "Email me a reset link"}
          </button>
          <div className="form-footer">
            <Link href={loginHref as Route}>Back to sign in</Link>
          </div>
        </form>
      )}
    </AuthFrame>
  );
}
