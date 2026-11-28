"use client";

import type { FormEvent } from "react";
import { useEffect, useState } from "react";
import { AuthError, AuthFrame } from "../../components/AuthFrame";
import {
  authContinuationHref,
  authorizationRequestFromSearch,
  passageApi,
  PassageApiError,
  returnToFromSearch,
  safeReturnTo,
} from "../../lib/api";
import Link from "next/link";
import type { Route } from "next";

export const dynamic = "force-dynamic";

export default function VerifyPage() {
  const [email, setEmail] = useState("your email");
  const [returnTo, setReturnTo] = useState("/account");
  const [loginHref, setLoginHref] = useState("/login");
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [resendBusy, setResendBusy] = useState(false);
  const [cooldown, setCooldown] = useState(0);
  const [notice, setNotice] = useState("");
  useEffect(() => {
    const query = new URLSearchParams(window.location.search);
    const nextReturnTo = returnToFromSearch(window.location.search);
    const linkToken = query.get("token");
    setEmail(query.get("email") ?? "your email");
    setReturnTo(nextReturnTo);
    setLoginHref(authContinuationHref("login", window.location.search));
    const complete = () =>
      authorizationRequestFromSearch(window.location.search) ?? safeReturnTo(nextReturnTo);
    if (!linkToken) return;
    setToken(linkToken);
    setBusy(true);
    passageApi
      .verifyEmail({ token: linkToken })
      .then(() => window.location.assign(complete()))
      .catch((e) => {
        setError(
          e instanceof PassageApiError ? e.message : "That verification link is no longer valid.",
        );
        setBusy(false);
      });
  }, []);
  useEffect(() => {
    if (cooldown <= 0) return;
    const timer = window.setTimeout(() => setCooldown((value) => Math.max(0, value - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [cooldown]);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!token.trim()) {
      setError("Paste the verification token from your email.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await passageApi.verifyEmail({ token: token.trim() });
      window.location.assign(
        authorizationRequestFromSearch(window.location.search) ?? safeReturnTo(returnTo),
      );
    } catch (e) {
      setError(
        e instanceof PassageApiError ? e.message : "That token did not work. Try the latest email.",
      );
      setBusy(false);
    }
  }
  async function resend() {
    if (resendBusy || cooldown > 0 || email === "your email") return;
    setResendBusy(true);
    setError("");
    setNotice("");
    try {
      await passageApi.resendVerification({ email });
      setNotice("If this account still needs verification, a new email is on its way.");
      setCooldown(30);
    } catch (e) {
      setError(
        e instanceof PassageApiError
          ? e.message
          : "We could not request another email. Please try again.",
      );
    }
    setResendBusy(false);
  }
  return (
    <AuthFrame
      eyebrow="Just one more step"
      title="Check your inbox"
      description="A quick verification keeps your account and every connected Haiven workspace safe."
    >
      <h2>Verify your email</h2>
      <p className="subtitle">
        We sent a verification email to <strong>{email}</strong>. Paste the secure token from that
        email below.
      </p>
      <form className="form-stack" onSubmit={submit}>
        <AuthError message={error} />
        {notice && <div className="notice success">{notice}</div>}
        <div className="field">
          <label htmlFor="token">Verification token</label>
          <input
            id="token"
            required
            value={token}
            onChange={(e) => setToken(e.target.value)}
            autoComplete="one-time-code"
            placeholder="Paste your token"
          />
        </div>
        <button className="button full" disabled={busy}>
          {busy ? "Verifying…" : "Verify email"}
        </button>
        <button
          className="button secondary full"
          type="button"
          onClick={resend}
          disabled={resendBusy || cooldown > 0 || email === "your email"}
        >
          {resendBusy
            ? "Requesting another email…"
            : cooldown > 0
              ? `Resend available in ${cooldown}s`
              : "Resend verification email"}
        </button>
        <div className="form-footer">
          <Link href={loginHref as Route}>Use a different account</Link>
        </div>
      </form>
    </AuthFrame>
  );
}
