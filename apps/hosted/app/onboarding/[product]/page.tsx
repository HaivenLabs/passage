"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import type { FormEvent } from "react";
import { useEffect, useState } from "react";
import { AuthError, AuthFrame } from "../../../components/AuthFrame";
import { Loading } from "../../../components/Loading";
import type { Product, Session } from "../../../lib/api";
import {
  authorizationRequestFromSearch,
  passageApi,
  PassageApiError,
  productName,
} from "../../../lib/api";

export const dynamic = "force-dynamic";

export default function ProductOnboardingPage() {
  const params = useParams<{ product: string }>();
  const product = params.product as Product;
  const [session, setSession] = useState<Session | null>(null);
  const [organizationName, setOrganizationName] = useState("");
  const [authorization, setAuthorization] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setAuthorization(authorizationRequestFromSearch(window.location.search));
    passageApi
      .me()
      .then(setSession)
      .catch((e) =>
        setError(e instanceof PassageApiError ? e.message : "We could not load your account."),
      );
  }, []);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if ((product !== "heard" && product !== "qurl") || !authorization) {
      setError("This product continuation is no longer valid. Start again from the product.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await passageApi.provisionProductAccess({
        product_key: product,
        ...(session?.activeOrganization ? {} : { organization_name: organizationName.trim() }),
      });
      window.location.assign(authorization);
    } catch (e) {
      setError(e instanceof PassageApiError ? e.message : "We could not prepare this workspace.");
      setBusy(false);
    }
  }

  if (!session && !error)
    return (
      <AuthFrame
        eyebrow="Product setup"
        title="Preparing your workspace"
        description="Passage is checking your account context."
      >
        <Loading />
      </AuthFrame>
    );
  const hasInactiveOrganizations =
    !session?.activeOrganization && (session?.organizations?.length ?? 0) > 0;
  return (
    <AuthFrame
      eyebrow="Product setup"
      title={`Continue to ${productName(product)}`}
      description="Passage keeps organization ownership and product access together, so the product can stay focused on your work."
    >
      <form className="form-stack" onSubmit={submit}>
        <AuthError message={error} />
        {session?.activeOrganization ? (
          <div className="notice success">
            <strong>{session.activeOrganization.name}</strong> will be enabled for{" "}
            {productName(product)}.
          </div>
        ) : hasInactiveOrganizations ? (
          <>
            <div className="notice error">
              Choose an existing workspace before enabling another product.
            </div>
            <Link className="button secondary full" href="/organizations">
              Choose a workspace
            </Link>
          </>
        ) : (
          <div className="field">
            <label htmlFor="organization-name">Organization name</label>
            <input
              id="organization-name"
              required
              maxLength={120}
              autoFocus
              value={organizationName}
              onChange={(event) => setOrganizationName(event.target.value)}
              placeholder={product === "heard" ? "Your restaurant group" : "Your team"}
            />
            <span className="field-help">
              You will be the owner. Passage shares only the resulting organization and access
              claims with {productName(product)}.
            </span>
          </div>
        )}
        {!hasInactiveOrganizations && (
          <button className="button full" disabled={busy || !authorization}>
            {busy ? "Preparing workspace…" : `Enable ${productName(product)} and continue`}
          </button>
        )}
        <div className="form-footer">
          <Link href="/account">Cancel and return to account</Link>
        </div>
      </form>
    </AuthFrame>
  );
}
